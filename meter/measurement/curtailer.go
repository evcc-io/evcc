package measurement

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/plugin"
	"github.com/evcc-io/evcc/util"
)

// ErrMissingNominalPower is returned when a power based curtailment has no nominal power to refer to
var ErrMissingNominalPower = errors.New("curtailpower requires nominalpower")

// ErrCurtailRenamed is returned if curtail or curtailed, which were the percent keys before, are used on their own
var ErrCurtailRenamed = errors.New("curtail and curtailed only switch the limit on or off, the percent keys have been renamed to curtailpercent and curtailedpercent")

// Curtailer configures EEG §9 curtailment, either as percent of nominal power or as power limit.
// With curtail the limit is enabled once written and disabled at 100 %, where no power limit is written.
// Without it, curtailPercent releases the power limit at 100 % if both are configured.
type Curtailer struct {
	CurtailPercent   *plugin.Config // optional, percent setter
	CurtailedPercent *plugin.Config // optional, percent getter
	CurtailPower     *plugin.Config // optional, power limit setter in W
	CurtailedPower   *plugin.Config // optional, power limit getter in W, negative or at least nominal power is uncurtailed
	Curtail          *plugin.Config // optional, bool setter, enables or disables the limit
	Curtailed        *plugin.Config // optional, bool getter, denotes active limit
	NominalPower     any            // optional, W reference of 100 % as number or plugin, required with power based limits
}

// Configure returns the percent setter and getter
func (cc *Curtailer) Configure(ctx context.Context) (
	func(int64) error,
	func() (int64, error),
	error,
) {
	if cc.Curtail != nil && cc.CurtailPercent == nil && cc.CurtailPower == nil ||
		cc.Curtailed != nil && cc.CurtailedPercent == nil && cc.CurtailedPower == nil {
		return nil, nil, ErrCurtailRenamed
	}
	if cc.Curtail != nil && cc.CurtailPercent != nil && cc.CurtailPower != nil {
		return nil, nil, errors.New("curtail requires either curtailpercent or curtailpower")
	}

	enableS, err := cc.Curtail.BoolSetter(ctx, "curtail")
	if err != nil {
		return nil, nil, fmt.Errorf("curtail: %w", err)
	}

	curtailS, err := cc.CurtailPercent.IntSetter(ctx, "curtail")
	if err != nil {
		return nil, nil, fmt.Errorf("curtailpercent: %w", err)
	}

	curtailS = withEnable(enableS, curtailS)

	curtailedG, err := cc.CurtailedPercent.IntGetter(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("curtailedpercent: %w", err)
	}

	powerS, err := cc.CurtailPower.FloatSetter(ctx, "curtailPower")
	if err != nil {
		return nil, nil, fmt.Errorf("curtailpower: %w", err)
	}

	poweredG, err := cc.CurtailedPower.FloatGetter(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("curtailedpower: %w", err)
	}

	if curtailedG != nil && poweredG != nil {
		return nil, nil, errors.New("must have either curtailedpercent or curtailedpower")
	}

	enabledG, err := cc.Curtailed.BoolGetter(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("curtailed: %w", err)
	}

	hasSetter := curtailS != nil || powerS != nil
	hasGetter := curtailedG != nil || poweredG != nil
	if hasSetter && !hasGetter {
		return nil, nil, errors.New("missing curtailedpercent or curtailedpower")
	}
	if hasGetter && !hasSetter {
		return nil, nil, errors.New("missing curtailpercent or curtailpower")
	}

	if powerS == nil && poweredG == nil {
		return curtailS, withEnabled(enabledG, curtailedG), nil
	}

	nominalPower, err := cc.nominalPower()
	if err != nil {
		return nil, nil, fmt.Errorf("nominalpower: %w", err)
	}

	ratingG, err := nominalPower.FloatGetter(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("nominalpower: %w", err)
	}
	if ratingG == nil {
		return nil, nil, ErrMissingNominalPower
	}

	nominalG := func() (float64, error) {
		v, err := ratingG()
		if err == nil && (v <= 0 || !isFinite(v)) {
			err = ErrMissingNominalPower
		}
		return v, err
	}

	log := util.ContextLoggerWithDefault(ctx, util.NewLogger("curtail"))

	// without switch the limit is only released by writing the nominal power
	hasRelease := enableS != nil || curtailS != nil

	// limit converts percent to W, 0 % needs no reference if it can be released without
	limit := func(percent int64) (float64, error) {
		percent = max(min(percent, 100), 0)
		if percent == 0 && hasRelease {
			return 0, nil
		}

		nominal, err := nominalG()
		if err != nil {
			// not wrapped, ErrNotAvailable would prevent the retry
			return 0, fmt.Errorf("nominal power: %v", err)
		}
		return nominal * float64(percent) / 100, nil
	}

	setPercent := curtailS
	if powerS != nil {
		setPercent = func(percent int64) error {
			// disabling needs no reference
			if percent >= 100 && enableS != nil {
				return enableS(false)
			}

			var fallback error

			// without enable switch the limit at 100 % is the nominal power
			if percent < 100 || curtailS == nil {
				power, err := limit(percent)
				if err != nil {
					// a limit that cannot be released must not be written
					if !hasRelease {
						return err
					}
					// curtailing more than requested is compliant
					log.WARN.Printf("curtailing to 0 W: %v", err)
					fallback = fmt.Errorf("curtailed to 0 W: %w", err)
				}
				if err := powerS(power); err != nil {
					return err
				}
			}
			if enableS != nil {
				if err := enableS(true); err != nil {
					return err
				}
			}
			if curtailS != nil {
				if err := curtailS(percent); err != nil {
					return err
				}
			}
			return fallback
		}
	}

	getPercent := curtailedG
	if poweredG != nil {
		getPercent = func() (int64, error) {
			power, err := poweredG()
			if err != nil {
				return 0, err
			}
			if !isFinite(power) {
				return 0, fmt.Errorf("invalid curtailed power: %v", power)
			}
			if power < 0 {
				return 100, nil
			}
			if power == 0 {
				return 0, nil
			}
			// an unreadable state must not block the setter
			nominal, err := nominalG()
			if err != nil {
				return 0, fmt.Errorf("%w: %w", api.ErrNotAvailable, err)
			}
			return int64(min(math.Round(power*100/nominal), 100)), nil
		}
	}

	return setPercent, withEnabled(enabledG, getPercent), nil
}

// withEnable writes the limit first, then enables it below 100 % and disables it otherwise
func withEnable(enableS func(bool) error, setPercent func(int64) error) func(int64) error {
	if enableS == nil || setPercent == nil {
		return setPercent
	}

	return func(percent int64) error {
		if err := setPercent(percent); err != nil {
			return err
		}
		return enableS(percent < 100)
	}
}

// withEnabled reports 100 % without reading the limit while the limitation is disabled
func withEnabled(enabledG func() (bool, error), getPercent func() (int64, error)) func() (int64, error) {
	if enabledG == nil || getPercent == nil {
		return getPercent
	}

	return func() (int64, error) {
		enabled, err := enabledG()
		if err != nil {
			return 0, err
		}
		if !enabled {
			return 100, nil
		}
		return getPercent()
	}
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// nominalPower returns the plugin config, a plain number is a const
func (cc *Curtailer) nominalPower() (*plugin.Config, error) {
	switch v := cc.NominalPower.(type) {
	case nil:
		return nil, nil
	case int, int64, float64, string:
		return &plugin.Config{Source: "const", Other: map[string]any{"value": v}}, nil
	default:
		var res plugin.Config
		err := util.DecodeOther(v, &res)
		return &res, err
	}
}

// Implement adds the curtailer capability
func (cc *Curtailer) Implement(ctx context.Context, i implement.Caps) error {
	setPercent, getPercent, err := cc.Configure(ctx)
	if err != nil {
		return err
	}

	if setPercent != nil {
		implement.May(i, implement.Curtailer(
			func() (int, error) {
				percent, err := getPercent()
				return int(percent), err
			},
			func(percent int) error { return setPercent(int64(percent)) },
		))
	}

	return nil
}
