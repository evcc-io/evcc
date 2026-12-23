package core

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/hems/hems"
	"github.com/evcc-io/evcc/util/config"
	"github.com/evcc-io/evcc/util/grid"
)

func batteryModeModified(mode api.BatteryMode) bool {
	return mode != api.BatteryUnknown && mode != api.BatteryNormal
}

func (site *Site) batteryConfigured() bool {
	return len(site.batteryMeters) > 0
}

func (site *Site) hasBatteryControl() bool {
	for _, dev := range site.batteryMeters {
		meter := dev.Instance()

		if api.HasCap[api.BatteryController](meter) {
			return true
		}
	}

	return false
}

// setBatteryMode sets the battery mode
func (site *Site) setBatteryMode(batMode api.BatteryMode) {
	site.batteryMode = batMode
	site.publish(keys.BatteryMode, batMode)
}

// SetBatteryMode sets the battery mode
func (site *Site) SetBatteryMode(batMode api.BatteryMode) {
	site.Lock()
	defer site.Unlock()

	site.log.DEBUG.Println("set battery mode:", batMode)

	if site.batteryMode != batMode {
		site.setBatteryMode(batMode)
	}

	if site.batteryModeExternal == api.BatteryUnknown {
		site.batteryModeExternalTimer = time.Time{}
	}
}

// batteryRampDuration is the time a battery may take to draw its grid charge power
const batteryRampDuration = time.Minute

// fromTo reports whether the battery is entering, holding or leaving mode m:
// either m is requested, or nothing is requested and the battery is already in m.
func (site *Site) fromTo(requested, m api.BatteryMode) bool {
	return requested == m || requested == api.BatteryUnknown && site.batteryMode == m
}

// updateBatteryMode applies the required battery mode and reports whether load managed grid charging started
func (site *Site) updateBatteryMode(batteryGridChargeActive, batteryGridDischargeActive bool, rate api.Rate) bool {
	site.expireBatteryModeExternal()

	previous := site.batteryMode
	batteryMode := site.requiredBatteryMode(batteryGridChargeActive, batteryGridDischargeActive, rate)

	// put battery into holddischarge mode when charging is active and HEMS dimmed
	if dimmed := hems.Dimmed(site.hems); site.fromTo(batteryMode, api.BatteryCharge) && dimmed != nil && *dimmed {
		site.log.DEBUG.Println("battery mode: HEMS dimmed")
		batteryMode = api.BatteryHoldDischarge
	}

	// stop discharging to grid when HEMS curtailed production, but keep self-consumption
	if curtailed := hems.Curtailed(site.hems); site.fromTo(batteryMode, api.BatteryDischarge) && curtailed != nil && *curtailed {
		site.log.DEBUG.Println("battery mode: HEMS curtailed")
		batteryMode = api.BatteryNormal
	}

	// load management: don't start grid charging without headroom, stop it when the circuit is over limit
	if !site.fromTo(batteryMode, api.BatteryCharge) {
		site.setBatteryDemand(api.CircuitDemand{}, api.CircuitDemand{})
	} else if site.batteryChargeExceedsCircuit() {
		batteryMode = api.BatteryHoldDischarge
	}

	applied := maps.Clone(site.batteryModeApplied)

	// called every cycle, even without a new mode, to validate max soc / min soc reserve and to repeat failed writes
	if err := site.applyBatteryMode(batteryMode); err != nil {
		site.log.ERROR.Println("battery mode:", err)
	}

	// store the requested mode even on error: applyBatteryMode tracks failed batteries and repeats the write
	if batteryMode != api.BatteryUnknown {
		site.SetBatteryMode(batteryMode)
	}

	// a pending battery starts charging later than the site mode changes
	started := site.batteryCircuitManaged() && site.batteryMode == api.BatteryCharge &&
		(previous != api.BatteryCharge || slices.ContainsFunc(site.batteryMeters, func(dev config.Device[api.Meter]) bool {
			name := dev.Config().Name
			return site.batteryModeApplied[name] == api.BatteryCharge && applied[name] != api.BatteryCharge
		}))
	if started {
		site.batteryChargeStarted = time.Now()
	}

	return started
}

// requiredBatteryMode determines required battery mode based on grid charge/discharge and rate
func (site *Site) requiredBatteryMode(batteryGridChargeActive, batteryGridDischargeActive bool, rate api.Rate) api.BatteryMode {
	var res api.BatteryMode
	batMode := site.GetBatteryMode()

	// mode and timer as one snapshot, a concurrent call sets both
	site.RLock()
	extMode := site.batteryModeExternal
	extModeReset := extMode == api.BatteryUnknown && !site.batteryModeExternalTimer.IsZero()
	site.RUnlock()

	keepUnlessModified := func(s api.BatteryMode) api.BatteryMode {
		return map[bool]api.BatteryMode{false: s, true: api.BatteryUnknown}[batMode == s]
	}

	switch {
	case !site.batteryConfigured():
		res = api.BatteryUnknown
	case extModeReset:
		// require normal mode to leave external control
		res = api.BatteryNormal
	case extMode != api.BatteryUnknown:
		// require external mode only once
		if extMode != batMode {
			res = extMode
		}
	case site.Automatic() && site.unmodelledCharging(rate):
		// the suggestion ignores loads the optimizer cannot model as storage;
		// grid charging cannot drain the battery into them, so only charge passes
		if mode, ok := site.batterySuggestionMode(); ok && mode == api.BatteryCharge {
			res = keepUnlessModified(mode)
		} else {
			res = keepUnlessModified(api.BatteryHoldDischarge)
		}
	case site.Automatic():
		// optimizer decides, replacing grid charge limit and discharge control
		if mode, ok := site.batterySuggestionMode(); ok {
			res = keepUnlessModified(mode)
		} else if batteryModeModified(batMode) {
			// no suggestion: release the battery
			res = api.BatteryNormal
		}
	case batteryGridChargeActive:
		// independent limits (buy vs feed-in rate) can both be active at once;
		// charge wins to avoid buying and immediately selling
		if batteryGridDischargeActive && batMode != api.BatteryCharge {
			site.log.WARN.Println("battery mode: grid charge and grid discharge both active, charge takes priority")
		}
		res = keepUnlessModified(api.BatteryCharge)
	case site.dischargeControlActive(rate) || (batteryGridDischargeActive && site.evFastChargingActive()):
		// holddischarge wins over feed-in discharge; fast charging holds even without
		// batteryDischargeControl, selling while an EV fast-charges is worse
		res = keepUnlessModified(api.BatteryHoldDischarge)
	case batteryGridDischargeActive:
		res = keepUnlessModified(api.BatteryDischarge)
	case batteryModeModified(batMode):
		res = api.BatteryNormal
	}

	return res
}

// unmodelledCharging reports a loadpoint charging at full power that the battery
// suggestion does not account for: a heater, a vehicle the request cannot model
// (see vehicleModelled), or min soc charging while only the
// battery is automatic. Like dischargeControlActive this includes charging on the
// smart cost limit, which is what keeps such a loadpoint running at cheap prices.
func (site *Site) unmodelledCharging(rate api.Rate) bool {
	for _, lp := range site.activeLoadpoints() {
		if lp.optimizerControlled() || lp.fixedDemandModelled() {
			continue
		}

		if lp.GetStatus() == api.StatusC && (site.smartCostActive(lp, rate) || lp.IsFastChargingActive()) {
			return true
		}
	}

	return false
}

// batterySuggestionMode returns the optimizer's mode for the first controllable battery.
// TODO apply per battery once the site tracks more than a single battery mode
func (site *Site) batterySuggestionMode() (api.BatteryMode, bool) {
	for _, dev := range site.batteryMeters {
		if dev == nil {
			continue
		}

		s := site.suggestion(batteryKey(dev.Config().Name), site.GetBatteryMode().String())
		if s == nil {
			continue
		}

		mode, err := api.BatteryModeString(s.Action)
		if err != nil {
			// unknown action, release the battery
			site.log.DEBUG.Printf("battery %s: cannot apply suggestion %s", deviceTitleOrName(dev), s.Action)
			return api.BatteryNormal, true
		}

		return mode, true
	}

	return api.BatteryUnknown, false
}

// batteryChargeExceedsCircuit reports whether grid charging exceeds the root circuit's limits: starting needs
// headroom for the batteries' charge limits, charging stops when over limit
func (site *Site) batteryChargeExceedsCircuit() bool {
	if !site.batteryCircuitManaged() {
		return false
	}

	maxPower, power := site.circuit.EffectiveMaxPower(), site.circuit.GetChargePower()
	maxCurrent, current := site.circuit.GetMaxCurrent(), site.circuit.GetMaxPhaseCurrent()
	if maxPower > 0 && power > maxPower || maxCurrent > 0 && current > maxCurrent {
		site.log.DEBUG.Printf("battery mode: circuit over limit (%.0fW/%.0fW, %.3gA/%.3gA), no charging", power, maxPower, current, maxCurrent)
		return true
	}

	if site.batteryMode == api.BatteryCharge {
		if site.batteryYields() {
			site.log.DEBUG.Println("battery mode: higher ranked load needs headroom, stop charging")

			// the stopping battery frees its charge power, lower ranked loadpoints don't shed that share too.
			// Battery power is negative when charging
			power := max(0, -site.battery.Power)
			site.setBatteryDemand(api.CircuitDemand{Pending: -power}, api.CircuitDemand{Pending: -grid.PowerToCurrent(power, 3)})

			return true
		}

		// the grant stays reserved until the battery draws it, a lower ranked loadpoint would take it back otherwise.
		// A battery waiting for headroom reserves its charge power
		site.reserveBatteryCharge(site.batteryWaitingPower(), site.batteryPending())

		return false
	}

	if site.phaseSwitching() {
		return true
	}

	chargePower, err := site.batteryGridChargePower()
	if err != nil {
		site.log.ERROR.Printf("battery mode: don't start charging: %v", err)
		site.setBatteryDemand(api.CircuitDemand{}, api.CircuitDemand{})
		return true
	}

	return !site.reserveBatteryCharge(chargePower, 0)
}

// reserveBatteryCharge reports whether the root circuit has headroom to start charging with the given power.
// Missing headroom is reserved together with the pending power of the batteries already charging.
func (site *Site) reserveBatteryCharge(chargePower, pending float64) bool {
	// assumes three-phase charging, battery phases are unknown
	powerDemand := api.CircuitDemand{Want: chargePower, Pending: pending}
	currentDemand := api.CircuitDemand{Want: grid.PowerToCurrent(chargePower, 3), Pending: grid.PowerToCurrent(pending, 3)}

	if chargePower == 0 {
		site.setBatteryDemand(powerDemand, currentDemand)
		return true
	}

	availablePower := site.circuit.ValidatePower(rankBattery, 0, chargePower)
	availableCurrent := site.circuit.ValidateCurrent(rankBattery, 0, currentDemand.Want)

	// reserve the charge power while headroom is missing, lower ranked loadpoints shed before charging starts.
	// The battery starts all or nothing and uses none of the headroom until then, so the full power is denied.
	// Nothing is reserved if shedding cannot free enough, the loadpoints would pause for a battery that never starts
	flexPower, flexCurrent := site.flexibleDraw()
	if availablePower+flexPower >= chargePower && availableCurrent+flexCurrent >= currentDemand.Want {
		if availablePower < chargePower {
			powerDemand.Denied = chargePower
		}
		if availableCurrent < currentDemand.Want {
			currentDemand.Denied = currentDemand.Want
		}
	}
	site.setBatteryDemand(powerDemand, currentDemand)

	if availablePower < chargePower {
		site.log.DEBUG.Printf("battery mode: circuit headroom %.0fW < %.0fW, don't start charging", availablePower, chargePower)
		return false
	}

	if availableCurrent < currentDemand.Want {
		site.log.DEBUG.Printf("battery mode: circuit headroom %.3gA < %.3gA, don't start charging", availableCurrent, currentDemand.Want)
		return false
	}

	return true
}

// phaseSwitching reports whether a loadpoint switches phases: it pauses and resumes at a different current,
// measured headroom is not available
func (site *Site) phaseSwitching() bool {
	for _, lp := range site.activeLoadpoints() {
		if !lp.phaseSwitchCompleted() {
			site.log.DEBUG.Printf("battery mode: %s switching phases, don't start charging", lp.GetTitle())
			return true
		}
	}

	return false
}

// batteryWaitingPower returns the grid charge power of the batteries waiting to start while others charge
func (site *Site) batteryWaitingPower() float64 {
	var res float64
	for _, dev := range site.batteryMeters {
		if site.batteryDevicePending(dev) {
			// a battery of unknown power is not started
			power, _ := batteryDeviceGridChargePower(dev)
			res += power
		}
	}

	return res
}

// setBatteryDemand reserves headroom for grid charging on the root circuit, zero releases it
func (site *Site) setBatteryDemand(power, current api.CircuitDemand) {
	if site.circuit != nil {
		site.circuit.SetDemand(site, rankBattery, power, current)
	}
}

// batteryChargeHeadroom reports whether the root circuit has headroom to start charging with the given power
func (site *Site) batteryChargeHeadroom(chargePower float64) bool {
	if chargePower == 0 {
		return true
	}

	if site.phaseSwitching() {
		return false
	}

	if available := site.circuit.ValidatePower(rankBattery, 0, chargePower); available < chargePower {
		site.log.DEBUG.Printf("battery mode: circuit headroom %.0fW < %.0fW, don't start charging", available, chargePower)
		return false
	}

	// assumes three-phase charging, battery phases are unknown
	chargeCurrent := grid.PowerToCurrent(chargePower, 3)
	if available := site.circuit.ValidateCurrent(rankBattery, 0, chargeCurrent); available < chargeCurrent {
		site.log.DEBUG.Printf("battery mode: circuit headroom %.3gA < %.3gA, don't start charging", available, chargeCurrent)
		return false
	}

	return true
}

// batteryYields reports whether a higher ranked load waits for more headroom than the lower ranked loadpoints
// can free: they shed first. Without such demand the slot budget of the grid peak limit stops nothing.
func (site *Site) batteryYields() bool {
	flexPower, flexCurrent := site.flexibleDraw()

	// old == new returns old plus the headroom left, below 1 iff more than old-1 is missing
	reservedPower, reservedCurrent := site.circuit.Reserved(rankBattery)
	return reservedPower > 0 && site.circuit.ValidatePower(rankBattery, flexPower+1, flexPower+1) < 1 ||
		reservedCurrent > 0 && site.circuit.ValidateCurrent(rankBattery, flexCurrent+1, flexCurrent+1) < 1
}

// flexibleDraw returns the power and current of the loadpoints that shed for the battery
func (site *Site) flexibleDraw() (float64, float64) {
	var power, current float64
	for _, lp := range site.activeLoadpoints() {
		// always charge keeps its min current, counted as not shed
		if lp.GetCircuit() != nil && lp.circuitRank(lp.effectiveMinCurrent()) < rankBattery {
			power += lp.GetChargePower()
			current += lp.GetMaxPhaseCurrent()
		}
	}

	return power, current
}

// batteryPending returns the grid charge power the battery does not draw yet after it started charging
func (site *Site) batteryPending() float64 {
	if time.Since(site.batteryChargeStarted) >= batteryRampDuration {
		return 0
	}

	chargePower, err := site.batteryGridChargePower()
	if err != nil {
		return 0
	}

	// battery power is negative when charging
	return max(0, chargePower+site.battery.Power)
}

// batteryCircuitManaged reports whether the root circuit sees the battery: a meterless circuit sums loadpoints only.
// Grid charging is only managed if a controllable battery is not exempt: the batteries share one mode,
// so an exempt battery is held like the others then, but needs no headroom to start.
func (site *Site) batteryCircuitManaged() bool {
	return site.circuit != nil && site.circuit.HasMeter() && slices.ContainsFunc(site.batteryMeters, func(dev config.Device[api.Meter]) bool {
		meter := dev.Instance()
		return api.HasCap[api.BatteryController](meter) && !batteryGridChargeExempt(meter)
	})
}

// batteryGridChargeExempt reports whether the battery's inverter limits its own grid import
func batteryGridChargeExempt(meter api.Meter) bool {
	e, ok := api.Cap[api.BatteryGridChargeExempt](meter)
	return ok && e.GridChargeExempt()
}

// batteryGridChargePower returns the summed grid charge power of the batteries, error if any is unknown
func (site *Site) batteryGridChargePower() (float64, error) {
	var res float64
	for _, dev := range site.batteryMeters {
		power, err := batteryDeviceGridChargePower(dev)
		if err != nil {
			return 0, err
		}
		res += power
	}

	return res, nil
}

// batteryDeviceGridChargePower returns the grid charge power if configured, otherwise the charge power limit.
// It is zero for a battery that is exempt or cannot be grid charged.
func batteryDeviceGridChargePower(dev config.Device[api.Meter]) (float64, error) {
	meter := dev.Instance()

	if ctrl, ok := api.Cap[api.BatteryController](meter); !ok || !slices.Contains(ctrl.BatteryModes(), api.BatteryCharge) || batteryGridChargeExempt(meter) {
		return 0, nil
	}

	var power float64
	var err error
	source := "charge power"
	if gcl, ok := api.Cap[api.BatteryGridChargeLimiter](meter); ok {
		source = "grid charge power"
		power, err = gcl.GetGridChargePower()
	} else if bpl, ok := api.Cap[api.BatteryPowerLimiter](meter); ok {
		power, _, err = bpl.GetPowerLimits()
	}

	if err != nil {
		return 0, fmt.Errorf("battery %s %s: %w", deviceTitleOrName(dev), source, err)
	}
	if power <= 0 {
		return 0, fmt.Errorf("battery %s %s unknown", deviceTitleOrName(dev), source)
	}

	return power, nil
}

// batterySocLimitReached reports whether the battery has reached the soc bound
// that should stop the requested mode: the max soc when charging, or the min
// soc reserve when discharging to grid. A configured limit of 0 disables the
// respective check (max is also disabled at 100). Soc and limits come from the
// cycle's measurement so the device is not read again.
func (site *Site) batterySocLimitReached(dev config.Device[api.Meter], m types.Measurement, discharge bool) (bool, error) {
	if _, ok := api.Cap[api.BatterySocLimiter](dev.Instance()); !ok {
		return false, nil
	}

	if m.Soc == nil || m.MinSoc == nil || m.MaxSoc == nil {
		return false, errors.New("battery soc or soc limits not available")
	}

	soc, minSoc, maxSoc := *m.Soc, *m.MinSoc, *m.MaxSoc

	if discharge {
		if minSoc > 0 && soc <= minSoc {
			site.log.DEBUG.Printf("battery %s: reserve soc reached (%.0f <= %.0f)", deviceTitleOrName(dev), soc, minSoc)
			return true, nil
		}
		return false, nil
	}

	if maxSoc > 0 && maxSoc < 100 && soc >= maxSoc {
		site.log.DEBUG.Printf("battery %s: limit soc reached (%.0f >= %.0f)", deviceTitleOrName(dev), soc, maxSoc)
		return true, nil
	}

	return false, nil
}

// batteryModeFallbacks lists the modes applied instead of an unsupported mode, most to least aligned with its intent
var batteryModeFallbacks = map[api.BatteryMode][]api.BatteryMode{
	api.BatteryCharge:        {api.BatteryHoldDischarge, api.BatteryNormal}, // keep the energy while grid power is cheap
	api.BatteryDischarge:     {api.BatteryHoldCharge, api.BatteryNormal},    // don't store pv, feed the house instead
	api.BatteryHoldDischarge: {api.BatteryNormal},
	api.BatteryHoldCharge:    {api.BatteryNormal},
}

// supportedBatteryMode returns the requested mode if supported, otherwise the first supported fallback or unknown
func supportedBatteryMode(supported []api.BatteryMode, mode api.BatteryMode) api.BatteryMode {
	for _, m := range append([]api.BatteryMode{mode}, batteryModeFallbacks[mode]...) {
		if slices.Contains(supported, m) {
			return m
		}
	}
	return api.BatteryUnknown
}

// batteryDevicePending reports whether the battery still needs the requested mode: the last write failed,
// its soc was not available or it waits for circuit headroom
func (site *Site) batteryDevicePending(dev config.Device[api.Meter]) bool {
	mode, ok := site.batteryModeApplied[dev.Config().Name]
	return ok && mode == api.BatteryUnknown
}

// batteryModePending reports whether any battery is pending
func (site *Site) batteryModePending() bool {
	return slices.ContainsFunc(site.batteryMeters, site.batteryDevicePending)
}

// revertBatteryMode returns the batteries to normal mode. A pending battery may still be in
// a modified mode although normal mode is already requested.
func (site *Site) revertBatteryMode() {
	if !batteryModeModified(site.GetBatteryMode()) && !site.batteryModePending() {
		return
	}

	if err := site.applyBatteryMode(api.BatteryNormal); err != nil {
		site.log.ERROR.Println("battery mode:", err)
	}
}

// applyBatteryMode applies the mode to each battery. A failed write may still have reached the battery,
// so its mode is unknown. It stays pending and the requested mode is written again on the next call.
//
// A battery that reached the soc bound of the requested mode is held instead:
// the max soc when charging, the min soc reserve when discharging to grid. This
// is decided per device, so one battery reaching its bound does not force the
// others into holddischarge.
//
// A pending battery that starts charging later than the others needs circuit headroom.
// It is held and stays pending until then, without affecting the batteries already charging.
func (site *Site) applyBatteryMode(mode api.BatteryMode) error {
	fromToCharge := site.fromTo(mode, api.BatteryCharge)
	fromToDischarge := site.fromTo(mode, api.BatteryDischarge)

	if site.batteryModeApplied == nil {
		site.batteryModeApplied = make(map[string]api.BatteryMode)
	}

	devices := site.state().battery.Devices

	var errs []error
	var startPower float64 // charge power of the pending batteries started in this cycle
	for i, dev := range site.batteryMeters {
		meter := dev.Instance()

		batCtrl, ok := api.Cap[api.BatteryController](meter)
		if !ok {
			continue
		}

		// per-device mode so one battery reaching its soc bound does not affect the others
		name := dev.Config().Name
		deviceMode := mode
		if mode == api.BatteryUnknown && site.batteryDevicePending(dev) {
			deviceMode = site.batteryMode
		}

		// hold at the soc bound of the requested mode (max soc for charge, min soc reserve for grid discharge)
		if (fromToCharge || fromToDischarge) && deviceMode != api.BatteryHoldDischarge {
			var m types.Measurement
			if i < len(devices) {
				m = devices[i]
			}

			hold, err := site.batterySocLimitReached(dev, m, fromToDischarge)
			if err != nil && !errors.Is(err, api.ErrNotAvailable) {
				errs = append(errs, err)
				if deviceMode != api.BatteryUnknown && deviceMode != site.batteryModeApplied[name] {
					site.batteryModeApplied[name] = api.BatteryUnknown
				}
				continue
			}
			if hold {
				deviceMode = api.BatteryHoldDischarge
			}
		}

		if deviceMode == api.BatteryUnknown {
			continue
		}

		// headroom was checked for all batteries if charging is requested anew, a full battery needs none
		var waiting bool
		if mode == api.BatteryUnknown && deviceMode == api.BatteryCharge && site.batteryCircuitManaged() {
			power, err := batteryDeviceGridChargePower(dev)
			if err != nil {
				errs = append(errs, err)
			}

			if err == nil && site.batteryChargeHeadroom(startPower+power) {
				startPower += power
			} else {
				waiting = true
				deviceMode = api.BatteryHoldDischarge
			}
		}

		// an unsupported mode falls back to the closest supported one instead of leaving the battery in the mode applied before
		applyMode := supportedBatteryMode(batCtrl.BatteryModes(), deviceMode)
		if applyMode == api.BatteryUnknown {
			continue
		}

		// don't re-apply the mode the battery is already in
		if applyMode == site.batteryModeApplied[name] {
			continue
		}

		if applyMode != deviceMode {
			site.log.WARN.Printf("battery %s does not support mode %s, using %s", deviceTitleOrName(dev), deviceMode, applyMode)
		}
		deviceMode = applyMode

		if err := batCtrl.SetBatteryMode(deviceMode); err != nil {
			if !errors.Is(err, api.ErrNotAvailable) {
				errs = append(errs, fmt.Errorf("battery %s: %w", deviceTitleOrName(dev), err))
				site.batteryModeApplied[name] = api.BatteryUnknown
			} else if site.batteryDevicePending(dev) {
				// don't repeat a rejected mode
				delete(site.batteryModeApplied, name)
			}
			continue
		}

		// a waiting battery stays pending
		if !waiting {
			site.batteryModeApplied[name] = deviceMode
		}
		site.log.DEBUG.Printf("set battery %s mode: %s", deviceTitleOrName(dev), deviceMode)
	}

	return errors.Join(errs...)
}

func (site *Site) tariffRates(usage api.TariffUsage) (api.Rates, error) {
	tariff := site.GetTariff(usage)
	if tariff == nil || tariff.Type() == api.TariffTypePriceStatic {
		return nil, nil
	}

	return tariff.Rates()
}

// smartCostActive reports whether the loadpoint charges on its smart cost limit.
// The limit only acts in smart mode (see Loadpoint.Update), other modes ignore it.
func (site *Site) smartCostActive(lp loadpoint.API, rate api.Rate) bool {
	if lp.GetMode() != api.ModeSmart {
		return false
	}
	limit := lp.GetSmartCostLimit()
	return limit != nil && !rate.IsZero() && rate.Value <= *limit
}

func (site *Site) batteryGridChargeActive(rate api.Rate) bool {
	limit := site.GetBatteryGridChargeLimit()
	return limit != nil && !rate.IsZero() && rate.Value <= *limit
}

// batteryGridDischargeActive reports whether the feed-in rate has reached the
// grid discharge limit; the opt-in gates both this and the optimizer's planning
func (site *Site) batteryGridDischargeActive(rate api.Rate) bool {
	if !site.GetBatteryGridDischarge() {
		return false
	}

	limit := site.GetBatteryGridDischargeLimit()
	return limit != nil && !rate.IsZero() && rate.Value >= *limit
}

func (site *Site) dischargeControlActive(rate api.Rate) bool {
	if !site.GetBatteryDischargeControl() {
		return false
	}

	for _, lp := range site.activeLoadpoints() {
		smartCostActive := site.smartCostActive(lp, rate)
		if lp.GetStatus() == api.StatusC && (smartCostActive || lp.IsFastChargingActive()) {
			return true
		}
	}

	return false
}

// evFastChargingActive reports whether any loadpoint is fast charging,
// regardless of the batteryDischargeControl opt-in
func (site *Site) evFastChargingActive() bool {
	for _, lp := range site.activeLoadpoints() {
		if lp.GetStatus() == api.StatusC && lp.IsFastChargingActive() {
			return true
		}
	}

	return false
}
