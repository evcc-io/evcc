package meter

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/plugin"
	"github.com/evcc-io/evcc/util"
)

var errRatingUnavailable = errors.New("rating unavailable")

type batteryCapacity struct {
	Capacity float64
}

// var _ api.BatteryCapacity = (*batteryCapacity)(nil)

// Decorator returns an api.BatteryCapacity decorator
func (m *batteryCapacity) Decorator() func() (float64, error) {
	return staticFloat(m.Capacity)
}

type batteryCapacityCtx struct {
	Capacity any // static kWh value or float plugin
}

// var _ api.BatteryCapacity = (*batteryCapacityCtx)(nil)

// Decorator returns an api.BatteryCapacity decorator. Capacity may be a static
// number or a float plugin config; nil/zero means not configured. A plugin
// capacity is read once, then cached.
func (m *batteryCapacityCtx) Decorator(ctx context.Context) (func() (float64, error), error) {
	get := resolveRating(ctx, "capacity", m.Capacity)
	if get == nil {
		return nil, nil
	}
	get = keep(get, true)

	return func() (float64, error) {
		v, err := get()
		if errors.Is(err, errRatingUnavailable) || errors.Is(err, plugin.ErrNoValue) {
			// a missing rating is no device failure
			return 0, api.ErrNotAvailable
		}
		return v, err
	}, nil
}

type batteryHealthCtx struct {
	Soh any // static % value or float plugin
}

// var _ api.BatteryHealth = (*batteryHealthCtx)(nil)

// Decorator returns an api.BatteryHealth decorator. Unlike the capacity it is read
// continuously, a later failure keeps the last value. Nil means not configured.
func (m *batteryHealthCtx) Decorator(ctx context.Context) func() (float64, error) {
	get, err := resolveFloatOpt(ctx, m.Soh, true)
	if err != nil {
		// templates always request it, but most devices do not have it
		util.ContextLoggerWithDefault(ctx, util.NewLogger("battery")).DEBUG.Printf("soh: %v", err)
		return nil
	}
	if get == nil {
		return nil
	}

	return func() (float64, error) {
		v, err := get()
		if errors.Is(err, errRatingUnavailable) {
			return 0, api.ErrNotAvailable
		}
		return v, err
	}
}

// keep serves the last successful read when get fails: the settings are semi-static,
// so a transient failure must not change them. Only a value never read errors.
// With once the first successful read is final and get is not called again.
func keep(get func() (float64, error), once bool) func() (float64, error) {
	var (
		mu   sync.Mutex
		val  float64
		read bool
	)
	return func() (float64, error) {
		mu.Lock()
		defer mu.Unlock()

		if read && once {
			return val, nil
		}
		v, err := get()
		if err == nil {
			val, read = v, true
		} else if read {
			return val, nil
		}
		return val, err
	}
}

// resolveFloat resolves a static number or float plugin config to a getter.
// nil/zero static returns a nil getter (not configured).
func resolveFloat(ctx context.Context, v any) (func() (float64, error), error) {
	return resolveFloatOpt(ctx, v, false)
}

// resolveFloatOpt is resolveFloat. With positive, a plugin reading <= 0 is an error.
func resolveFloatOpt(ctx context.Context, v any, positive bool) (func() (float64, error), error) {
	switch v := v.(type) {
	case nil:
		return nil, nil
	case int:
		return staticFloat(float64(v)), nil
	case int64:
		return staticFloat(float64(v)), nil
	case float64:
		return staticFloat(v), nil
	default:
		var cfg plugin.Config
		if err := util.DecodeOther(v, &cfg); err != nil {
			return nil, err
		}
		get, err := cfg.FloatGetter(ctx)
		if err != nil {
			return nil, err
		}
		if positive {
			get = positiveFloat(get)
		}
		return keep(get, false), nil
	}
}

// positiveFloat rejects readings that are not finite and > 0, so they are neither cached nor used as limit.
func positiveFloat(get func() (float64, error)) func() (float64, error) {
	return func() (float64, error) {
		v, err := get()
		if err == nil && (v <= 0 || math.IsNaN(v) || math.IsInf(v, 0)) {
			return 0, errRatingUnavailable
		}
		return v, err
	}
}

func staticFloat(f float64) func() (float64, error) {
	if f == 0 {
		return nil
	}
	return func() (float64, error) { return f, nil }
}

// floatOr0 evaluates g, returning 0 for a nil (unconfigured) getter.
func floatOr0(g func() (float64, error)) (float64, error) {
	if g == nil {
		return 0, nil
	}
	return g()
}

// floatPair joins two getters into one, a nil getter reads as 0 (not configured)
func floatPair(a, b func() (float64, error)) func() (float64, float64, error) {
	return func() (float64, float64, error) {
		x, err := floatOr0(a)
		if err != nil {
			return 0, 0, err
		}
		y, err := floatOr0(b)
		return x, y, err
	}
}

type batteryPowerLimits struct {
	MaxChargePower    float64
	MaxDischargePower float64
}

// withDefault returns the limits with unset values replaced by power
func (m batteryPowerLimits) withDefault(power float64) *batteryPowerLimits {
	return &batteryPowerLimits{
		MaxChargePower:    cmp.Or(m.MaxChargePower, power),
		MaxDischargePower: cmp.Or(m.MaxDischargePower, power),
	}
}

// var _ api.BatteryPowerLimiter = (*batteryPowerLimits)(nil)

// Decorator returns an api.BatteryPowerLimiter decorator
func (m *batteryPowerLimits) Decorator() func() (float64, float64, error) {
	if m.MaxChargePower == 0 && m.MaxDischargePower == 0 {
		return nil
	}
	if m.MaxChargePower == 0 || m.MaxDischargePower == 0 {
		warnPartialPowerLimits(context.Background())
		return nil
	}
	return func() (float64, float64, error) {
		return m.MaxChargePower, m.MaxDischargePower, nil
	}
}

type batteryPowerLimitsCtx struct {
	MaxChargePower    any // static W value or float plugin
	MaxDischargePower any // static W value or float plugin
}

// var _ api.BatteryPowerLimiter = (*batteryPowerLimitsCtx)(nil)

// Decorator returns an api.BatteryPowerLimiter decorator. Each limit may be a
// static number or a float plugin config; either unset or unavailable means not configured.
func (m *batteryPowerLimitsCtx) Decorator(ctx context.Context) (func() (float64, float64, error), error) {
	charge := resolveRating(ctx, "maxchargepower", m.MaxChargePower)
	discharge := resolveRating(ctx, "maxdischargepower", m.MaxDischargePower)
	if charge == nil && discharge == nil {
		return nil, nil
	}
	if charge == nil || discharge == nil {
		warnPartialPowerLimits(ctx)
		return nil, nil
	}
	return floatPair(charge, discharge), nil
}

type batteryGridChargePowerCtx struct {
	GridChargePower any // static W value or float plugin
}

// var _ api.BatteryGridChargeLimiter = (*batteryGridChargePowerCtx)(nil)

// Decorator returns the grid charge power decorator, nil if not configured
func (m *batteryGridChargePowerCtx) Decorator(ctx context.Context) (func() (float64, error), error) {
	return resolveFloat(ctx, m.GridChargePower)
}

// resolveRating resolves a device rating. Not all devices expose it, so a plugin
// that cannot be created is logged and treated as not configured. Modbus NaN decodes
// as 0, so a reading <= 0 is unavailable.
func resolveRating(ctx context.Context, name string, v any) func() (float64, error) {
	get, err := resolveFloatOpt(ctx, v, true)
	if err != nil {
		util.ContextLoggerWithDefault(ctx, util.NewLogger("battery")).WARN.Printf("%s: %v", name, err)
		return nil
	}
	return get
}

// warnPartialPowerLimits warns that a single power limit is ignored without the other
func warnPartialPowerLimits(ctx context.Context) {
	util.ContextLoggerWithDefault(ctx, util.NewLogger("battery")).WARN.Println("maxchargepower and maxdischargepower must both be configured, ignoring power limit")
}

type batterySocLimits struct {
	MinSoc, MaxSoc float64
}

// var _ api.BatterySocLimiter = (*batterySocLimits)(nil)

// Decorator returns an api.BatterySocLimiter decorator. The neutral defaults
// (0/0 or 0/100) mean no limits configured.
func (m *batterySocLimits) Decorator() func() (float64, float64, error) {
	if m.MinSoc == 0 && m.maxSoc() == 100 {
		return nil
	}
	return func() (float64, float64, error) {
		return m.MinSoc, m.maxSoc(), nil
	}
}

// maxSoc returns the max soc, 100 if not configured
func (m *batterySocLimits) maxSoc() float64 {
	return cmp.Or(m.MaxSoc, 100)
}

// batteryModesSocLimit are the modes implementable via soc limit
var batteryModesSocLimit = implement.BatteryModes(api.BatteryNormal, api.BatteryHoldDischarge, api.BatteryCharge)

// batteryModes converts the keys the battery mode setter switches on into modes.
// Keys that are not a battery mode are ignored.
func batteryModes(keys []int64) []api.BatteryMode {
	res := make([]api.BatteryMode, 0, len(keys))
	for _, v := range keys {
		if mode := api.BatteryMode(v); mode != api.BatteryUnknown && mode.IsABatteryMode() {
			res = append(res, mode)
		}
	}

	return res
}

// errInvalidBatteryMode reports a mode the setter does not implement. The
// controller announces its modes, so reaching a setter with any other is a bug.
func errInvalidBatteryMode(mode api.BatteryMode) error {
	return fmt.Errorf("invalid battery mode: %s", mode)
}

// declaredBatteryModes converts the mode names declared in the config into modes
func declaredBatteryModes(names []string) ([]api.BatteryMode, error) {
	res := make([]api.BatteryMode, 0, len(names))
	for _, name := range names {
		mode, err := api.BatteryModeString(strings.TrimSpace(name))
		if err != nil {
			return nil, err
		}
		if mode == api.BatteryUnknown {
			return nil, fmt.Errorf("invalid battery mode: %s", name)
		}
		res = append(res, mode)
	}

	return res, nil
}

// LimitController returns an api.BatteryController decorator
func (m *batterySocLimits) LimitController(socG func() (float64, error), limitSocS func(float64) error) func(api.BatteryMode) error {
	return func(mode api.BatteryMode) error {
		switch mode {
		case api.BatteryNormal:
			return limitSocS(m.MinSoc)

		case api.BatteryHoldDischarge:
			soc, err := socG()
			if err != nil {
				return err
			}
			return limitSocS(min(100, max(soc, m.MinSoc)))

		case api.BatteryCharge:
			return limitSocS(m.maxSoc())

		// BatteryHoldCharge implementable via limit soc
		default:
			return errInvalidBatteryMode(mode)
		}
	}
}

type batterySocLimitsCtx struct {
	MinSoc, MaxSoc any // static % value or float plugin

	minG, maxG func() (float64, error) // resolved once, shared by limiter and controller
}

// var _ api.BatterySocLimiter = (*batterySocLimitsCtx)(nil)

// getters return the soc limits. A limit the device has no value for does not
// restrict the battery, read errors are returned.
func (m *batterySocLimitsCtx) getters(ctx context.Context) (func() (float64, error), func() (float64, error), error) {
	if m.minG != nil && m.maxG != nil {
		return m.minG, m.maxG, nil
	}

	resolve := func(name string, v any) (func() (float64, error), error) {
		get, err := resolveFloat(ctx, v)
		if errors.Is(err, plugin.ErrNoValue) {
			// not all devices provide the limit
			util.ContextLoggerWithDefault(ctx, util.NewLogger("battery")).DEBUG.Printf("%s: %v", name, err)
			return nil, nil
		}
		return get, err
	}

	minG, err := resolve("minsoc", m.MinSoc)
	if err != nil {
		return nil, nil, err
	}
	maxG, err := resolve("maxsoc", m.MaxSoc)
	if err != nil {
		return nil, nil, err
	}

	log := util.ContextLoggerWithDefault(ctx, util.NewLogger("battery"))

	var warn sync.Once

	m.minG = func() (float64, error) {
		v, err := floatOr0(minG)
		if errors.Is(err, plugin.ErrNoValue) {
			// 0 is a valid min soc
			return 0, nil
		}
		return v, err
	}

	m.maxG = func() (float64, error) {
		v, err := floatOr0(maxG)
		if errors.Is(err, plugin.ErrNoValue) {
			warn.Do(func() { log.WARN.Printf("maxsoc: %v, using 100%%", err) })
			return 100, nil
		}
		if err != nil {
			return 0, err
		}
		// a max soc of 0 means no limit
		return cmp.Or(v, 100), nil
	}

	return m.minG, m.maxG, nil
}

// Decorator returns an api.BatterySocLimiter decorator. Each limit may be a
// static number or a float plugin config.
func (m *batterySocLimitsCtx) Decorator(ctx context.Context) (func() (float64, float64, error), error) {
	minG, maxG, err := m.getters(ctx)
	if err != nil {
		return nil, err
	}
	return floatPair(minG, maxG), nil
}

// LimitController returns an api.BatteryController decorator
func (m *batterySocLimitsCtx) LimitController(ctx context.Context, socG func() (float64, error), limitSocS func(float64) error) (func(api.BatteryMode) error, error) {
	minG, maxG, err := m.getters(ctx)
	if err != nil {
		return nil, err
	}
	return func(mode api.BatteryMode) error {
		switch mode {
		case api.BatteryNormal:
			minSoc, err := minG()
			if err != nil {
				return err
			}
			return limitSocS(minSoc)

		case api.BatteryHoldDischarge:
			soc, err := socG()
			if err != nil {
				return err
			}
			minSoc, err := minG()
			if err != nil {
				return err
			}
			return limitSocS(min(100, max(soc, minSoc)))

		case api.BatteryCharge:
			maxSoc, err := maxG()
			if err != nil {
				return err
			}
			return limitSocS(maxSoc)

		// BatteryHoldCharge not implementable via limit soc
		default:
			return errInvalidBatteryMode(mode)
		}
	}, nil
}
