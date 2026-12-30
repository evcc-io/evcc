package measurement

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/plugin"
	"github.com/evcc-io/evcc/util"
)

// ErrMissingNominalPower is returned when a power based curtailment has no nominal power to refer to
var ErrMissingNominalPower = errors.New("curtailpower requires nominalpower")

// Curtailer configures EEG §9 curtailment, either as percent of nominal power or as power limit.
// With curtailPower the limit is written in W below 100 %, curtailPct then only enables or disables it.
type Curtailer struct {
	CurtailPct     *plugin.Config // optional, percent setter
	CurtailedPct   *plugin.Config // optional, percent getter
	CurtailPower   *plugin.Config // optional, power limit setter in W
	CurtailedPower *plugin.Config // optional, power limit getter in W, negative or at least nominal power is uncurtailed
	Curtailed      *plugin.Config // optional, limit getter is only read while true, uncurtailed otherwise
	NominalPower   any            // optional, static W value or float plugin
}

// Configure returns the percent setter and getter
func (cc *Curtailer) Configure(ctx context.Context) (
	func(int64) error,
	func() (int64, error),
	error,
) {
	curtailS, err := cc.CurtailPct.IntSetter(ctx, "curtail")
	if err != nil {
		return nil, nil, fmt.Errorf("curtailpct: %w", err)
	}

	curtailedG, err := cc.CurtailedPct.IntGetter(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("curtailedpct: %w", err)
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
		return nil, nil, errors.New("must have either curtailedpct or curtailedpower")
	}

	enabledG, err := cc.Curtailed.BoolGetter(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("curtailed: %w", err)
	}

	if enabledG != nil && curtailedG == nil && poweredG == nil {
		return nil, nil, errors.New("curtailed requires curtailedpct or curtailedpower")
	}

	if (curtailS == nil && powerS == nil) != (curtailedG == nil && poweredG == nil) {
		return nil, nil, errors.New("must have curtailpct and curtailedpct or none of both")
	}

	if powerS == nil && poweredG == nil {
		return curtailS, withEnabled(enabledG, curtailedG), nil
	}

	nominalG, err := cc.nominalPower(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("nominalpower: %w", err)
	}
	if nominalG == nil {
		return nil, nil, ErrMissingNominalPower
	}

	log := util.ContextLoggerWithDefault(ctx, util.NewLogger("curtail"))

	// limit converts percent to W, 0 % needs no reference
	limit := func(percent int64) (float64, error) {
		percent = max(min(percent, 100), 0)
		if percent == 0 {
			return 0, nil
		}

		nominal, err := nominalG()
		if err != nil {
			return 0, err
		}
		return nominal * float64(percent) / 100, nil
	}

	setPercent := curtailS
	if powerS != nil {
		// the power limit and the enable switch are written as one update
		var mu sync.Mutex

		setPercent = func(percent int64) error {
			mu.Lock()
			defer mu.Unlock()

			// below 100 % an unavailable reference falls back to 0 W, curtailing more than
			// requested is compliant. The error is not ErrNotAvailable so the request is retried.
			var fallback error

			// without enable switch the limit at 100 % is the nominal power
			if percent < 100 || curtailS == nil {
				power, err := limit(percent)
				if err != nil {
					// releasing must be retried, so it must not count as not available
					if percent >= 100 && errors.Is(err, api.ErrNotAvailable) {
						return fmt.Errorf("nominal power: %v", err)
					}
					if percent >= 100 {
						return err
					}
					log.WARN.Printf("curtailing to 0 W: %v", err)
					fallback = fmt.Errorf("curtailed to 0 W: %v", err)
				}
				if err := powerS(power); err != nil {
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

// nominalPower resolves the nominal power. A static value that is not positive means none.
// A plugin is read on use and its first valid reading is kept, the rating is static.
func (cc *Curtailer) nominalPower(ctx context.Context) (func() (float64, error), error) {
	var static float64

	switch v := cc.NominalPower.(type) {
	case nil:
		return nil, nil
	case int:
		static = float64(v)
	case int64:
		static = float64(v)
	case float64:
		static = v
	case string:
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil, err
		}
		static = f
	default:
		var cfg plugin.Config
		if err := util.DecodeOther(v, &cfg); err != nil {
			return nil, err
		}
		get, err := cfg.FloatGetter(ctx)
		if err != nil {
			return nil, err
		}
		return keepRating(get), nil
	}

	if static <= 0 || !isFinite(static) {
		return nil, nil
	}

	return func() (float64, error) { return static, nil }, nil
}

// keepRating keeps the first valid reading, failed or invalid readings are retried
func keepRating(get func() (float64, error)) func() (float64, error) {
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
		if v <= 0 || !isFinite(v) {
			return 0, ErrMissingNominalPower
		}

		val = v
		return val, nil
	}
}

// Implement adds the curtailer capability. A power based curtailment without nominal power is skipped.
func (cc *Curtailer) Implement(ctx context.Context, i implement.Caps) error {
	setPercent, getPercent, err := cc.Configure(ctx)
	if errors.Is(err, ErrMissingNominalPower) {
		util.ContextLoggerWithDefault(ctx, util.NewLogger("curtail")).WARN.Println(err)
		return nil
	}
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
