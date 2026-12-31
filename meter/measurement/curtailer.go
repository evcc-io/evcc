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
// With curtail the limit is enabled once written and only disabled at 100 %, without it 100 % is written as limit.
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
	if cc.CurtailPercent == nil && cc.CurtailPower == nil && cc.CurtailedPercent == nil && cc.CurtailedPower == nil {
		return nil, nil, nil
	}
	if (cc.CurtailPercent == nil) == (cc.CurtailPower == nil) {
		return nil, nil, errors.New("must have either curtailpercent or curtailpower")
	}
	if (cc.CurtailedPercent == nil) == (cc.CurtailedPower == nil) {
		return nil, nil, errors.New("must have either curtailedpercent or curtailedpower")
	}

	setPercent, err := cc.CurtailPercent.IntSetter(ctx, "curtail")
	if err != nil {
		return nil, nil, fmt.Errorf("curtailpercent: %w", err)
	}

	getPercent, err := cc.CurtailedPercent.IntGetter(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("curtailedpercent: %w", err)
	}

	if cc.CurtailPower != nil || cc.CurtailedPower != nil {
		nominalG, err := cc.nominalPower(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("nominalpower: %w", err)
		}

		powerS, err := cc.CurtailPower.FloatSetter(ctx, "curtailPower")
		if err != nil {
			return nil, nil, fmt.Errorf("curtailpower: %w", err)
		}
		if powerS != nil {
			setPercent = percentSetter(powerS, nominalG)
		}

		powerG, err := cc.CurtailedPower.FloatGetter(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("curtailedpower: %w", err)
		}
		if powerG != nil {
			getPercent = percentGetter(powerG, nominalG)
		}
	}

	enableS, err := cc.Curtail.BoolSetter(ctx, "curtail")
	if err != nil {
		return nil, nil, fmt.Errorf("curtail: %w", err)
	}

	enabledG, err := cc.Curtailed.BoolGetter(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("curtailed: %w", err)
	}

	return withEnable(enableS, setPercent), withEnabled(enabledG, getPercent), nil
}

// percentSetter converts percent of nominal power to W
func percentSetter(powerS func(float64) error, nominalG func() (float64, error)) func(int64) error {
	return func(percent int64) error {
		nominal, err := nominalG()
		if err != nil {
			// not wrapped, ErrNotAvailable would prevent the retry
			return fmt.Errorf("nominal power: %v", err)
		}
		return powerS(nominal * float64(max(min(percent, 100), 0)) / 100)
	}
}

// percentGetter converts W to percent of nominal power, negative is uncurtailed
func percentGetter(powerG, nominalG func() (float64, error)) func() (int64, error) {
	return func() (int64, error) {
		power, err := powerG()
		if err != nil {
			return 0, err
		}
		if !isFinite(power) {
			return 0, fmt.Errorf("invalid curtailed power: %v", power)
		}
		if power < 0 {
			return 100, nil
		}
		nominal, err := nominalG()
		if err != nil {
			// an unreadable state must not block the setter
			return 0, fmt.Errorf("%w: %w", api.ErrNotAvailable, err)
		}
		return int64(min(math.Round(power*100/nominal), 100)), nil
	}
}

// withEnable writes the limit before enabling it, 100 % only disables it
func withEnable(enableS func(bool) error, setPercent func(int64) error) func(int64) error {
	if enableS == nil {
		return setPercent
	}

	return func(percent int64) error {
		if percent >= 100 {
			return enableS(false)
		}
		if err := setPercent(percent); err != nil {
			return err
		}
		return enableS(true)
	}
}

// withEnabled reports 100 % without reading the limit while the limitation is disabled
func withEnabled(enabledG func() (bool, error), getPercent func() (int64, error)) func() (int64, error) {
	if enabledG == nil {
		return getPercent
	}

	return func() (int64, error) {
		if enabled, err := enabledG(); err != nil || !enabled {
			return 100, err
		}
		return getPercent()
	}
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// nominalPower returns the getter of the 100 % reference, a plain number is a const
func (cc *Curtailer) nominalPower(ctx context.Context) (func() (float64, error), error) {
	var conf plugin.Config

	switch v := cc.NominalPower.(type) {
	case nil:
		return nil, ErrMissingNominalPower
	case int, int64, float64, string:
		conf = plugin.Config{Source: "const", Other: map[string]any{"value": v}}
	default:
		if err := util.DecodeOther(v, &conf); err != nil {
			return nil, err
		}
	}

	nominalG, err := conf.FloatGetter(ctx)
	if err != nil {
		return nil, err
	}

	return func() (float64, error) {
		v, err := nominalG()
		if err == nil && (v <= 0 || !isFinite(v)) {
			err = ErrMissingNominalPower
		}
		return v, err
	}, nil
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
