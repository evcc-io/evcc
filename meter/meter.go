package meter

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/meter/measurement"
	"github.com/evcc-io/evcc/plugin"
	"github.com/evcc-io/evcc/util"
)

func init() {
	registry.AddCtx(api.Custom, NewConfigurableFromConfig)
}

// NewConfigurableFromConfig creates a new meter from config
func NewConfigurableFromConfig(ctx context.Context, other map[string]any) (api.Meter, error) {
	var cc struct {
		measurement.Energy `mapstructure:",squash"` // energy optional
		measurement.Phases `mapstructure:",squash"` // optional
		measurement.Dimmer `mapstructure:",squash"` // optional
		Current, Voltage   *plugin.Config           // optional, single phase meters only
		Curtail, Curtailed any                      // moved to curtailer devices

		// pv
		pvMaxACPowerCtx `mapstructure:",squash"`

		// battery
		batteryCapacityCtx        `mapstructure:",squash"`
		batterySocLimitsCtx       `mapstructure:",squash"`
		batteryPowerLimitsCtx     `mapstructure:",squash"`
		batteryGridChargePowerCtx `mapstructure:",squash"`
		Soc                       *plugin.Config // optional
		LimitSoc                  *plugin.Config // optional
		BatteryMode               *plugin.Config // optional
		BatteryModes              []string       // optional, modes supported by batteryMode if it cannot report them itself
		GridChargeExempt          bool           // optional, inverter limits its own grid import
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	if cc.Curtail != nil || cc.Curtailed != nil {
		return nil, errors.New("curtail and curtailed have moved to a curtailer device")
	}

	// default soc limits (nil-preset avoids mapstructure coercing plugin config into the default's type)
	if cc.batterySocLimitsCtx.MinSoc == nil {
		cc.batterySocLimitsCtx.MinSoc = 0
	}
	if cc.batterySocLimitsCtx.MaxSoc == nil {
		cc.batterySocLimitsCtx.MaxSoc = 100
	}

	powerG, energyG, returnG, err := cc.Energy.Configure(ctx)
	if err != nil {
		return nil, err
	}

	m, _ := NewConfigurable(powerG)
	implement.May(m, implement.MeterEnergy(energyG))
	implement.May(m, implement.MeterReturnEnergy(returnG))

	if err := cc.Dimmer.Implement(ctx, m); err != nil {
		return nil, err
	}

	// decorate soc
	socG, err := cc.Soc.FloatGetter(ctx)
	if err != nil {
		return nil, fmt.Errorf("battery soc: %w", err)
	}

	if socG != nil {
		capacity, err := cc.batteryCapacityCtx.Decorator(ctx)
		if err != nil {
			return nil, err
		}

		socLimiter, err := cc.batterySocLimitsCtx.Decorator(ctx)
		if err != nil {
			return nil, err
		}

		powerLimiter, err := cc.batteryPowerLimitsCtx.Decorator(ctx)
		if err != nil {
			return nil, err
		}

		gridChargeLimiter, err := cc.batteryGridChargePowerCtx.Decorator(ctx)
		if err != nil {
			return nil, err
		}

		implement.Has(m, implement.Battery(socG))
		implement.May(m, implement.BatteryCapacity(capacity))
		implement.May(m, implement.BatterySocLimiter(socLimiter))
		implement.May(m, implement.BatteryPowerLimiter(powerLimiter))
		if cc.GridChargeExempt {
			implement.Has(m, implement.BatteryGridChargeExempt(func() bool { return true }))
		}
		implement.May(m, implement.BatteryGridChargeLimiter(gridChargeLimiter))

		// limitSoc expresses normal/holddischarge/charge through the reserve soc (holddischarge uses the live soc),
		// batteryMode switches the device's operating mode. Configured together the limit is written first.
		var limitController func(api.BatteryMode) error
		if cc.LimitSoc != nil {
			limitSocS, err := cc.LimitSoc.FloatSetter(ctx, "limitSoc")
			if err != nil {
				return nil, fmt.Errorf("battery limit soc: %w", err)
			}

			if limitController, err = cc.batterySocLimitsCtx.LimitController(ctx, socG, limitSocS); err != nil {
				return nil, err
			}
		}

		switch {
		case cc.BatteryMode != nil:
			modeS, keys, err := cc.BatteryMode.IntSetterKeys(ctx, "batteryMode")
			if err != nil {
				return nil, fmt.Errorf("battery mode: %w", err)
			}

			// the keys the setter switches on are the modes the battery supports,
			// a setter that cannot report them must declare its modes
			var modes []api.BatteryMode
			if keys != nil {
				modes = batteryModes(keys)
			} else if modes, err = declaredBatteryModes(cc.BatteryModes); err != nil {
				return nil, fmt.Errorf("battery modes: %w", err)
			}

			if len(modes) == 0 {
				return nil, errors.New("battery mode: no supported modes, add batteryModes")
			}

			implement.Has(m, implement.BatteryController(implement.BatteryModes(modes...), func(mode api.BatteryMode) error {
				if limitController != nil && slices.Contains(batteryModesSocLimit(), mode) {
					if err := limitController(mode); err != nil {
						return err
					}
				}
				return modeS(int64(mode))
			}))

		case limitController != nil:
			implement.Has(m, implement.BatteryController(batteryModesSocLimit, limitController))
		}

		return m, nil
	}

	if cc.Current != nil && len(cc.Currents) > 0 || cc.Voltage != nil && len(cc.Voltages) > 0 {
		return nil, errors.New("cannot have both single phase and per-phase currents or voltages")
	}

	currentG, err := cc.Current.FloatGetter(ctx)
	if err != nil {
		return nil, fmt.Errorf("current: %w", err)
	}

	voltageG, err := cc.Voltage.FloatGetter(ctx)
	if err != nil {
		return nil, fmt.Errorf("voltage: %w", err)
	}

	implement.May(m, implement.MeterCurrent(currentG))
	implement.May(m, implement.MeterVoltage(voltageG))

	currentsG, voltagesG, powersG, err := cc.Phases.Configure(ctx)
	if err != nil {
		return nil, err
	}

	implement.May(m, implement.PhaseCurrents(currentsG))
	implement.May(m, implement.PhaseVoltages(voltagesG))
	implement.May(m, implement.PhasePowers(powersG))
	implement.May(m, implement.MaxACPowerGetter(cc.pvMaxACPowerCtx.Decorator(ctx)))

	return m, nil
}

// NewConfigurable creates a new meter
func NewConfigurable(currentPowerG func() (float64, error)) (*Meter, error) {
	m := &Meter{
		Caps:          implement.New(),
		currentPowerG: currentPowerG,
	}
	return m, nil
}

// Meter is an api.Meter implementation with configurable getters and setters.
type Meter struct {
	implement.Caps
	currentPowerG func() (float64, error)
}

// CurrentPower implements the api.Meter interface
func (m *Meter) CurrentPower() (float64, error) {
	return m.currentPowerG()
}
