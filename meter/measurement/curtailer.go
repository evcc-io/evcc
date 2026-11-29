package measurement

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync"

	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/plugin"
	"github.com/evcc-io/evcc/util"
)

// ErrMissingNominalPower is returned when a power based curtailment has no nominal power to refer to
var ErrMissingNominalPower = errors.New("curtailpower requires nominalpower or maxacpower")

// Curtailer configures EEG §9 curtailment, either as percent of nominal power or as power limit.
// With curtailPower the limit is written in W below 100 %, curtail then only enables or disables it.
type Curtailer struct {
	Curtail        *plugin.Config // optional, percent setter
	Curtailed      *plugin.Config // optional, percent getter
	CurtailPower   *plugin.Config // optional, power limit setter in W
	CurtailedPower *plugin.Config // optional, power limit getter in W, negative or at least nominal power is uncurtailed
	NominalPower   any            // optional, static W value or float plugin, defaults to maxacpower
}

// Configure returns the percent setter and getter. nominal is the reference power for
// curtailPower and curtailedPower if NominalPower is not configured.
func (cc *Curtailer) Configure(ctx context.Context, nominal func() float64) (
	func(int64) error,
	func() (int64, error),
	error,
) {
	curtailS, err := cc.Curtail.IntSetter(ctx, "curtail")
	if err != nil {
		return nil, nil, fmt.Errorf("curtail: %w", err)
	}

	curtailedG, err := cc.Curtailed.IntGetter(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("curtailed: %w", err)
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
		return nil, nil, errors.New("must have either curtailed or curtailedpower")
	}

	if (curtailS == nil && powerS == nil) != (curtailedG == nil && poweredG == nil) {
		return nil, nil, errors.New("must have curtail and curtailed or none of both")
	}

	if powerS == nil && poweredG == nil {
		return curtailS, curtailedG, nil
	}

	nominalG, err := cc.nominalPower(ctx, nominal)
	if err != nil {
		return nil, nil, fmt.Errorf("nominalpower: %w", err)
	}
	if nominalG == nil {
		return nil, nil, ErrMissingNominalPower
	}

	setPercent := curtailS
	if powerS != nil {
		setPercent = func(percent int64) error {
			// without enable switch the limit at 100 % is the nominal power
			if percent < 100 || curtailS == nil {
				nominal, err := nominalG()
				if err != nil {
					return err
				}
				if err := powerS(nominal * float64(max(min(percent, 100), 0)) / 100); err != nil {
					return err
				}
			}
			if curtailS != nil {
				return curtailS(percent)
			}
			return nil
		}
	}

	getPercent := curtailedG
	if poweredG != nil {
		getPercent = func() (int64, error) {
			power, err := poweredG()
			if err != nil {
				return 0, err
			}
			if power < 0 {
				return 100, nil
			}
			nominal, err := nominalG()
			if err != nil {
				return 0, err
			}
			return int64(min(math.Round(power*100/nominal), 100)), nil
		}
	}

	return setPercent, getPercent, nil
}

// nominalPower resolves the configured nominal power, falling back to nominal.
// The rating is static, the first valid reading is kept.
func (cc *Curtailer) nominalPower(ctx context.Context, nominal func() float64) (func() (float64, error), error) {
	var get func() (float64, error)

	switch v := cc.NominalPower.(type) {
	case nil:
		if nominal == nil {
			return nil, nil
		}
		get = func() (float64, error) { return nominal(), nil }
	case int:
		get = func() (float64, error) { return float64(v), nil }
	case float64:
		get = func() (float64, error) { return v, nil }
	case string:
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil, err
		}
		get = func() (float64, error) { return f, nil }
	default:
		var cfg plugin.Config
		if err := util.DecodeOther(v, &cfg); err != nil {
			return nil, err
		}
		g, err := cfg.FloatGetter(ctx)
		if err != nil {
			return nil, err
		}
		get = g
	}

	var (
		mu  sync.Mutex
		val float64
	)

	return func() (float64, error) {
		mu.Lock()
		defer mu.Unlock()

		if val > 0 {
			return val, nil
		}

		v, err := get()
		if err != nil {
			return 0, err
		}
		if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, ErrMissingNominalPower
		}

		val = v
		return val, nil
	}, nil
}

// Implement adds the curtailer capability. A power based curtailment without nominal power is skipped.
func (cc *Curtailer) Implement(ctx context.Context, i implement.Caps, nominal func() float64) error {
	curtailS, curtailedG, err := cc.Configure(ctx, nominal)
	if errors.Is(err, ErrMissingNominalPower) {
		util.ContextLoggerWithDefault(ctx, util.NewLogger("curtail")).WARN.Println(err)
		return nil
	}
	if err != nil {
		return err
	}

	if curtailS != nil {
		getPercent := func() (int, error) {
			percent, err := curtailedG()
			return int(percent), err
		}
		setPercent := func(percent int) error { return curtailS(int64(percent)) }
		implement.May(i, implement.Curtailer(getPercent, setPercent))
	}

	return nil
}
