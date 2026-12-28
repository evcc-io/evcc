package ocpp

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lorenzodonini/ocpp-go/ocpp1.6/core"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/remotetrigger"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/smartcharging"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/types"
	"github.com/samber/lo"
)

var setupConfigurationKeys = []string{
	KeyChargeProfileMaxStackLevel,
	KeyChargingScheduleAllowedChargingRateUnit,
	KeyConnectorSwitch3to1PhaseSupported,
	KeyChargeAmpsPhaseSwitchingSupported,
	KeyMaxChargingProfilesInstalled,
	KeyMeterValuesSampledData,
	KeyMeterValuesSampledDataMaxLength,
	KeyMeterValueSendTotalEnergy,
	KeyNumberOfConnectors,
	KeySupportedFeatureProfiles,
}

func (cp *CP) Setup(ctx context.Context, meterValues string, meterInterval time.Duration, forcePowerCtrl, noChangeAvailability bool) error {
	if !noChangeAvailability {
		if err := cp.ChangeAvailabilityRequest(0, core.AvailabilityTypeOperative); err != nil {
			cp.log.DEBUG.Printf("failed configuring availability: %v", err)
		}
	}

	// auto configuration
	desiredMeasurands := "Power.Active.Import,Energy.Active.Import.Register,Current.Import,Voltage,Current.Offered,Power.Offered,SoC"

	// remove offending measurands from desired values
	var excluded []string
	if remove, ok := strings.CutPrefix(meterValues, "-"); ok {
		excluded = splitMeasurands(remove)
		desiredMeasurands = strings.Join(withoutMeasurands(strings.Split(desiredMeasurands, ","), excluded), ",")
		meterValues = ""
	}

	meterValuesSampledDataMaxLength := len(strings.Split(desiredMeasurands, ","))

	resp, err := cp.GetConfigurationRequest()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		// some chargers never answer the unrestricted request but support key-based ones
		cp.log.DEBUG.Printf("failed getting configuration, retrying with specific keys: %v", err)
		if resp, err = cp.GetConfigurationRequest(setupConfigurationKeys...); err != nil {
			return err
		}
	}

	for _, opt := range resp.ConfigurationKey {
		if opt.Value == nil {
			continue
		}

		match := func(s string) bool {
			return strings.EqualFold(opt.Key, s)
		}

		switch {
		case match(KeyChargeProfileMaxStackLevel):
			if val, err := strconv.Atoi(*opt.Value); err == nil {
				cp.StackLevel = val
			}

		case match(KeyChargingScheduleAllowedChargingRateUnit):
			if *opt.Value == "Power" || *opt.Value == "W" { // "W" is not allowed by spec but used by some CPs
				cp.ChargingRateUnit = types.ChargingRateUnitWatts
				cp.PhaseSwitching = true // assume phase switching is available for power-based charging
			}

		case match(KeyConnectorSwitch3to1PhaseSupported) || match(KeyChargeAmpsPhaseSwitchingSupported):
			var val bool
			if val, err = strconv.ParseBool(*opt.Value); err == nil {
				cp.PhaseSwitching = val
			}

		case match(KeyMaxChargingProfilesInstalled):
			if val, err := strconv.Atoi(*opt.Value); err == nil {
				cp.ChargingProfileId = val
			}

		case match(KeyMeterValuesSampledData):
			if opt.Readonly {
				meterValuesSampledDataMaxLength = 0
			}
			cp.meterValuesSample = strings.Join(withoutMeasurands(lo.Map(strings.Split(*opt.Value, ","), func(s string, _ int) string {
				return strings.Trim(s, "' ")
			}), excluded), ",")

		case match(KeyMeterValuesSampledDataMaxLength):
			if val, err := strconv.Atoi(*opt.Value); err == nil {
				meterValuesSampledDataMaxLength = val
			}

		case match(KeyNumberOfConnectors):
			if val, err := strconv.Atoi(*opt.Value); err == nil {
				cp.NumberOfConnectors = val
			}

		case match(KeySupportedFeatureProfiles):
			if !hasProperty(*opt.Value, smartcharging.ProfileName) {
				cp.log.WARN.Printf("missing required SmartCharging profile")
			}
			// correct the availability assumption of RemoteTrigger only in case of a valid looking FeatureProfile list
			if hasProperty(*opt.Value, core.ProfileName) {
				cp.HasRemoteTriggerFeature = hasProperty(*opt.Value, remotetrigger.ProfileName)
			}

		// vendor-specific keys
		case match(KeyAlfenPlugAndChargeIdentifier):
			cp.IdTag = *opt.Value
			cp.log.DEBUG.Printf("overriding default `idTag` with Alfen-specific value: %s", cp.IdTag)

		case match(KeyEvBoxSupportedMeasurands):
			if meterValues == "" {
				meterValues = strings.Join(withoutMeasurands(splitMeasurands(*opt.Value), excluded), ",")
			}

		case match(KeyMeterValueSendTotalEnergy):
			if val, err := strconv.ParseBool(*opt.Value); err == nil {
				if !val {
					cp.log.WARN.Printf("%s is disabled, adding meterStart to the session-relative energy register", opt.Key)
				}
				cp.sessionEnergy.Store(!val)
			}
		}
	}

	// BootNotification is normally received before Setup runs (we wait for it
	// after WebSocket connect). Only trigger it as fallback for chargers that
	// didn't send it (e.g. timeout-based connection without reboot).
	cp.mu.RLock()
	hasBootResult := cp.BootNotificationResult != nil
	cp.mu.RUnlock()

	if !hasBootResult && cp.HasRemoteTriggerFeature {
		if err := cp.TriggerMessageRequest(0, core.BootNotificationFeatureName); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			cp.log.DEBUG.Printf("failed triggering BootNotification: %v", err)
		} else {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(Timeout):
				cp.log.DEBUG.Printf("BootNotification timeout")
			case res := <-cp.bootNotificationRequestC:
				cp.mu.Lock()
				cp.BootNotificationResult = res
				cp.mu.Unlock()
			}
		}
	}

	// autodetect measurands
	if meterValues == "" && meterValuesSampledDataMaxLength > 0 {
		sampledMeasurands := cp.tryMeasurands(desiredMeasurands, KeyMeterValuesSampledData)
		meterValues = strings.Join(sampledMeasurands[:min(len(sampledMeasurands), meterValuesSampledDataMaxLength)], ",")
	}

	// configure measurands
	if meterValues != "" {
		if err := cp.ChangeConfigurationRequest(KeyMeterValuesSampledData, meterValues); err != nil {
			cp.log.WARN.Printf("failed configuring %s: %v", KeyMeterValuesSampledData, err)
		}
		cp.meterValuesSample = meterValues
	}

	// trigger initial meter values
	if cp.HasRemoteTriggerFeature {
		if err := cp.TriggerMessageRequest(0, core.MeterValuesFeatureName); err == nil {
			// wait for meter values
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(Timeout):
				cp.log.WARN.Println("meter timeout")
			case <-cp.meterC:
			}
		}
	}

	// configure sample rate
	if meterInterval > 0 {
		if err := cp.ChangeConfigurationRequest(KeyMeterValueSampleInterval, strconv.Itoa(int(meterInterval.Seconds()))); err != nil {
			cp.log.WARN.Printf("failed configuring %s: %v", KeyMeterValueSampleInterval, err)
		}
	}

	// configure websocket ping interval
	if err := cp.ChangeConfigurationRequest(KeyWebSocketPingInterval, "30"); err != nil {
		cp.log.DEBUG.Printf("failed configuring %s: %v", KeyWebSocketPingInterval, err)
	}

	if forcePowerCtrl {
		cp.ChargingRateUnit = types.ChargingRateUnitWatts
		cp.PhaseSwitching = true // assume phase switching is available for power-based charging
	}

	return nil
}

// HasMeasurement checks if meterValuesSample contains given measurement
func splitMeasurands(s string) []string {
	return lo.Map(strings.Split(s, ","), func(s string, _ int) string {
		return strings.TrimSpace(s)
	})
}

// withoutMeasurands removes the excluded measurands including their phase-qualified variants
func withoutMeasurands(measurands, excluded []string) []string {
	return lo.Reject(measurands, func(m string, _ int) bool {
		return slices.ContainsFunc(excluded, func(e string) bool {
			return m == e || strings.HasPrefix(m, e+".")
		})
	})
}

// SessionEnergy reports whether the energy register counts per transaction instead of the meter total
func (cp *CP) SessionEnergy() bool {
	return cp.sessionEnergy.Load()
}

func (cp *CP) HasMeasurement(val types.Measurand) bool {
	return hasProperty(cp.meterValuesSample, string(val))
}

func (cp *CP) tryMeasurands(measurands string, key string) []string {
	var accepted []string
	for m := range strings.SplitSeq(measurands, ",") {
		if err := cp.ChangeConfigurationRequest(key, m); err == nil {
			accepted = append(accepted, m)
		}
	}
	return accepted
}
