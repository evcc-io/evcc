package meter

import (
	"bytes"
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

func TestBatteryCapacity(t *testing.T) {
	ctx := context.TODO()

	// static value
	{
		var cc batteryCapacityCtx
		require.NoError(t, util.DecodeOther(map[string]any{"capacity": 10}, &cc))
		g, err := cc.Decorator(ctx)
		require.NoError(t, err)
		require.NotNil(t, g)
		v, err := g()
		require.NoError(t, err)
		require.Equal(t, 10.0, v)
	}

	// zero value is treated as not configured
	{
		var cc batteryCapacityCtx
		require.NoError(t, util.DecodeOther(map[string]any{"capacity": 0}, &cc))
		g, err := cc.Decorator(ctx)
		require.NoError(t, err)
		require.Nil(t, g)
	}

	// unset is not configured
	{
		var cc batteryCapacityCtx
		g, err := cc.Decorator(ctx)
		require.NoError(t, err)
		require.Nil(t, g)
	}

	// float plugin
	{
		var cc batteryCapacityCtx
		require.NoError(t, util.DecodeOther(map[string]any{
			"capacity": map[string]any{
				"source": "const",
				"value":  "12.5",
			},
		}, &cc))
		g, err := cc.Decorator(ctx)
		require.NoError(t, err)
		require.NotNil(t, g)
		v, err := g()
		require.NoError(t, err)
		require.Equal(t, 12.5, v)
	}

	// unavailable plugin is not configured
	{
		var cc batteryCapacityCtx
		require.NoError(t, util.DecodeOther(map[string]any{
			"capacity": map[string]any{
				"source": "invalid",
			},
		}, &cc))
		g, err := cc.Decorator(ctx)
		require.NoError(t, err)
		require.Nil(t, g)
	}
}

func TestBatteryCapacityUnavailable(t *testing.T) {
	zero := map[string]any{"source": "const", "value": "0"}
	failing := map[string]any{"source": "http", "uri": "http://127.0.0.1:1"}

	for _, c := range []struct {
		capacity    any
		unavailable bool
	}{
		{zero, true},
		{map[string]any{"source": "default", "default": zero}, true},
		{map[string]any{"source": "default", "default": failing}, false},
	} {
		g, err := (&batteryCapacityCtx{Capacity: c.capacity}).Decorator(t.Context())
		require.NoError(t, err)
		require.NotNil(t, g)

		_, err = g()
		require.Error(t, err)
		require.Equal(t, c.unavailable, errors.Is(err, api.ErrNotAvailable), "%v", err)
	}
}

func TestBatteryPowerLimitsPluginError(t *testing.T) {
	var cc batteryPowerLimitsCtx
	require.NoError(t, util.DecodeOther(map[string]any{
		"maxchargepower": 1000,
		"maxdischargepower": map[string]any{
			"source": "http",
			"uri":    "http://127.0.0.1:1",
		},
	}, &cc))
	g, err := cc.Decorator(context.TODO())
	require.NoError(t, err)
	require.NotNil(t, g)

	// a failed read must surface as error, not as a 0 limit
	_, _, err = g()
	require.Error(t, err)
}

func TestBatteryPowerLimitsUnavailable(t *testing.T) {
	var cc batteryPowerLimitsCtx
	require.NoError(t, util.DecodeOther(map[string]any{
		"maxchargepower":    map[string]any{"source": "invalid"},
		"maxdischargepower": map[string]any{"source": "invalid"},
	}, &cc))
	g, err := cc.Decorator(context.TODO())
	require.NoError(t, err)
	require.Nil(t, g)
}

func TestKeepOnce(t *testing.T) {
	var reads int
	g := keep(func() (float64, error) {
		reads++
		if reads == 1 {
			return 0, errors.New("read failed")
		}
		return 42, nil
	}, true)

	_, err := g()
	require.Error(t, err)

	for range 2 {
		v, err := g()
		require.NoError(t, err)
		require.Equal(t, 42.0, v)
	}
	require.Equal(t, 2, reads, "cached after first success")
}

func TestRatingUnavailableNotCached(t *testing.T) {
	var reads int
	g := keep(positiveFloat(func() (float64, error) {
		reads++
		if reads == 1 {
			return 0, nil // NaN register
		}
		return 12.5, nil
	}), true)

	_, err := g()
	require.ErrorIs(t, err, errRatingUnavailable)

	v, err := g()
	require.NoError(t, err)
	require.Equal(t, 12.5, v)
}

func TestRatingNotFinite(t *testing.T) {
	for _, v := range []float64{math.NaN(), math.Inf(1)} {
		_, err := positiveFloat(func() (float64, error) { return v, nil })()
		require.ErrorIs(t, err, errRatingUnavailable)
	}
}

func TestKeepLastGood(t *testing.T) {
	var fail bool
	g := keep(func() (float64, error) {
		if fail {
			return 0, errors.New("read failed")
		}
		return 42, nil
	}, false)

	v, err := g()
	require.NoError(t, err)
	require.Equal(t, 42.0, v)

	// a failed read keeps the last value
	fail = true
	v, err = g()
	require.NoError(t, err)
	require.Equal(t, 42.0, v)
}

func TestBatteryModes(t *testing.T) {
	require.Equal(t, []api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge}, batteryModes([]int64{1, 2}))

	require.Equal(t, []api.BatteryMode{api.BatteryNormal, api.BatteryHoldCharge, api.BatteryDischarge}, batteryModes([]int64{1, 4, 5}))

	// values that are not a mode are ignored
	require.Equal(t, []api.BatteryMode{api.BatteryNormal}, batteryModes([]int64{1, 99}))

	require.Empty(t, batteryModes([]int64{0}))
}

func TestDeclaredBatteryModes(t *testing.T) {
	modes, err := declaredBatteryModes([]string{"normal", "charge"})
	require.NoError(t, err)
	require.Equal(t, []api.BatteryMode{api.BatteryNormal, api.BatteryCharge}, modes)

	// nothing declared is nothing supported, the caller rejects it
	modes, err = declaredBatteryModes(nil)
	require.NoError(t, err)
	require.Empty(t, modes)

	_, err = declaredBatteryModes([]string{"invalid"})
	require.Error(t, err)

	// unknown parses as an enum value but is not a mode
	_, err = declaredBatteryModes([]string{"unknown"})
	require.Error(t, err)
}

// TestConfigurableBatteryModes covers where a configurable meter takes its modes from
func TestConfigurableBatteryModes(t *testing.T) {
	// a switch reports its cases, a default or a wrapping sequence hides them
	const readable = `
  source: switch
  switch:
  - case: 1
    set: {source: sleep, duration: 0s}
  - case: 2
    set: {source: sleep, duration: 0s}`

	const unreadable = `
  source: sequence
  set:
  - source: switch
    switch:
    - case: 1
      set: {source: sleep, duration: 0s}`

	const withDefault = readable + `
  default: {source: sleep, duration: 0s}`

	for _, tc := range []struct {
		name     string
		setter   string
		declared string
		modes    []api.BatteryMode
	}{
		{"keys", readable, "", []api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge}},
		{"keys win over declaration", readable, `["charge"]`, []api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge}},
		{"declaration for a hidden switch", unreadable, `["normal", "charge"]`, []api.BatteryMode{api.BatteryNormal, api.BatteryCharge}},
		{"declaration for a default", withDefault, `["normal"]`, []api.BatteryMode{api.BatteryNormal}},
		{"neither keys nor declaration", unreadable, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conf := "power: {source: const, value: 0}\nsoc: {source: const, value: 50}\nbatterymode:" + tc.setter + "\n"
			if tc.declared != "" {
				conf += "batterymodes: " + tc.declared + "\n"
			}

			var other map[string]any
			require.NoError(t, yaml.Unmarshal([]byte(conf), &other))

			m, err := NewConfigurableFromConfig(context.TODO(), other)
			if tc.modes == nil {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			ctrl, ok := api.Cap[api.BatteryController](m)
			require.True(t, ok)
			require.Equal(t, tc.modes, ctrl.BatteryModes())
		})
	}
}

func TestBatterySocLimits(t *testing.T) {
	other := map[string]any{
		"minsoc": 1,
		"maxsoc": 99,
	}

	expected := batterySocLimits{
		MinSoc: 1,
		MaxSoc: 99,
	}

	{
		var res batterySocLimits
		require.NoError(t, util.DecodeOther(other, &res))
		require.Equal(t, expected, res)
	}

	{
		var res struct {
			batterySocLimits `mapstructure:",squash"`
		}
		require.NoError(t, util.DecodeOther(other, &res))
		require.Equal(t, expected, res.batterySocLimits)
	}

	{
		var res struct {
			BatterySocLimits batterySocLimits `mapstructure:",squash"`
		}
		require.NoError(t, util.DecodeOther(other, &res))
		require.Equal(t, expected, res.BatterySocLimits)
	}

	{
		res := struct {
			batterySocLimits `mapstructure:",squash"`
		}{
			batterySocLimits: batterySocLimits{
				MinSoc: 20,
				MaxSoc: 95,
			},
		}
		require.NoError(t, util.DecodeOther(other, &res))
		require.Equal(t, expected, res.batterySocLimits)
	}

	{
		res := struct {
			pvMaxACPower     `mapstructure:",squash"`
			batterySocLimits `mapstructure:",squash"`
		}{
			batterySocLimits: batterySocLimits{
				MinSoc: 20,
				MaxSoc: 95,
			},
		}
		require.NoError(t, util.DecodeOther(other, &res))
		require.Equal(t, expected, res.batterySocLimits)
	}
}

func TestBatterySocLimitsFallback(t *testing.T) {
	// the default source has no value if the reading is zero
	unavailable := map[string]any{"source": "default", "default": map[string]any{"source": "const", "value": "0"}}

	for _, tc := range []struct {
		minSoc, maxSoc any
		min, max       float64
	}{
		{10, unavailable, 10, 100},
		{unavailable, 90, 0, 90},
		{unavailable, unavailable, 0, 100},
	} {
		cc := batterySocLimitsCtx{MinSoc: tc.minSoc, MaxSoc: tc.maxSoc}

		limits, err := cc.Decorator(t.Context())
		require.NoError(t, err)

		minSoc, maxSoc, err := limits()
		require.NoError(t, err)
		require.Equal(t, tc.min, minSoc)
		require.Equal(t, tc.max, maxSoc)
	}

	// read errors are returned
	failing := map[string]any{"source": "default", "default": map[string]any{"source": "error", "error": "ErrNotAvailable"}}
	for _, cc := range []batterySocLimitsCtx{
		{MinSoc: failing, MaxSoc: 90},
		{MinSoc: 10, MaxSoc: failing},
	} {
		limits, err := cc.Decorator(t.Context())
		require.NoError(t, err)

		_, _, err = limits()
		require.ErrorIs(t, err, api.ErrNotAvailable)
	}

	// an unavailable limit is written as 0 or 100, normal mode must be able to end a hold
	var written float64
	cc := batterySocLimitsCtx{MinSoc: unavailable, MaxSoc: unavailable}
	ctrl, err := cc.LimitController(t.Context(), func() (float64, error) { return 60, nil }, func(soc float64) error {
		written = soc
		return nil
	})
	require.NoError(t, err)
	for _, tc := range []struct {
		mode     api.BatteryMode
		expected float64
	}{
		{api.BatteryHoldDischarge, 60},
		{api.BatteryNormal, 0},
		{api.BatteryCharge, 100},
	} {
		require.NoError(t, ctrl(tc.mode))
		require.Equal(t, tc.expected, written)
	}

	// read errors must not write to the device
	cc = batterySocLimitsCtx{MinSoc: failing, MaxSoc: failing}
	ctrl, err = cc.LimitController(t.Context(), nil, func(float64) error {
		t.Error("unexpected write")
		return nil
	})
	require.NoError(t, err)
	require.ErrorIs(t, ctrl(api.BatteryNormal), api.ErrNotAvailable)
	require.ErrorIs(t, ctrl(api.BatteryCharge), api.ErrNotAvailable)
}

func TestBatterySocLimitsWarnOnce(t *testing.T) {
	unavailable := map[string]any{"source": "default", "default": map[string]any{"source": "const", "value": "0"}}

	log := util.NewLogger("soc-limits-warn-once")
	var out bytes.Buffer
	log.WARN.SetOutput(&out)
	ctx := util.WithLogger(t.Context(), log)

	cc := batterySocLimitsCtx{MinSoc: unavailable, MaxSoc: unavailable}
	limits, err := cc.Decorator(ctx)
	require.NoError(t, err)
	ctrl, err := cc.LimitController(ctx, nil, func(float64) error { return nil })
	require.NoError(t, err)

	_, _, err = limits()
	require.NoError(t, err)
	require.NoError(t, ctrl(api.BatteryCharge))
	require.Equal(t, 1, strings.Count(out.String(), "maxsoc"))
}

func TestBatterySocLimitsMaxSocZero(t *testing.T) {
	for _, maxSoc := range []any{nil, 0, map[string]any{"source": "const", "value": "0"}} {
		cc := batterySocLimitsCtx{MinSoc: 10, MaxSoc: maxSoc}

		limits, err := cc.Decorator(t.Context())
		require.NoError(t, err)

		minSoc, res, err := limits()
		require.NoError(t, err)
		require.Equal(t, 10.0, minSoc)
		require.Equal(t, 100.0, res)

		var limit float64
		ctrl, err := cc.LimitController(t.Context(), nil, func(soc float64) error {
			limit = soc
			return nil
		})
		require.NoError(t, err)
		require.NoError(t, ctrl(api.BatteryCharge))
		require.Equal(t, 100.0, limit)
	}
}

func TestBatteryPowerLimitsWithDefault(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		limits                   batteryPowerLimits
		power, charge, discharge float64
	}{
		{"unset", batteryPowerLimits{}, 3680, 3680, 3680},
		{"partial", batteryPowerLimits{MaxChargePower: 2000}, 3680, 2000, 3680},
		{"configured", batteryPowerLimits{MaxChargePower: 2000, MaxDischargePower: 5000}, 3680, 2000, 5000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			get := tc.limits.withDefault(tc.power).Decorator()
			require.NotNil(t, get)

			charge, discharge, err := get()
			require.NoError(t, err)
			require.Equal(t, tc.charge, charge)
			require.Equal(t, tc.discharge, discharge)
		})
	}

	// device without rating
	require.Nil(t, batteryPowerLimits{}.withDefault(0).Decorator())
}

func TestBatterySocLimitsDefault(t *testing.T) {
	for _, tc := range []struct {
		limits   batterySocLimits
		min, max float64
	}{
		{batterySocLimits{MinSoc: 20}, 20, 100},
		{batterySocLimits{MinSoc: 20, MaxSoc: 95}, 20, 95},
	} {
		minSoc, maxSoc, err := tc.limits.Decorator()()
		require.NoError(t, err)
		require.Equal(t, tc.min, minSoc)
		require.Equal(t, tc.max, maxSoc)

		var limit float64
		ctrl := tc.limits.LimitController(nil, func(soc float64) error {
			limit = soc
			return nil
		})
		require.NoError(t, ctrl(api.BatteryCharge))
		require.Equal(t, tc.max, limit)
	}

	// neutral defaults are no limits
	require.Nil(t, (&batterySocLimits{}).Decorator())
	require.Nil(t, (&batterySocLimits{MaxSoc: 100}).Decorator())
}

func TestBatteryHealth(t *testing.T) {
	decorate := func(soh any) func() (float64, error) {
		return (&batteryHealthCtx{Soh: soh}).Decorator(t.Context())
	}

	require.Nil(t, decorate(nil), "not configured")
	require.Nil(t, decorate(map[string]any{"source": "invalid"}), "not supported by the device")

	g := decorate(map[string]any{"source": "const", "value": "87.5"})
	require.NotNil(t, g)
	v, err := g()
	require.NoError(t, err)
	require.Equal(t, 87.5, v)

	g = decorate(map[string]any{"source": "const", "value": "0"})
	require.NotNil(t, g)
	_, err = g()
	require.ErrorIs(t, err, api.ErrNotAvailable)

	// unlike the capacity it is not read only once
	g = decorate(map[string]any{"source": "js", "script": "var soh = (typeof soh === 'undefined' ? 91 : soh) - 1; soh"})
	require.NotNil(t, g)
	for _, want := range []float64{90, 89} {
		v, err := g()
		require.NoError(t, err)
		require.Equal(t, want, v)
	}
}

func TestMeterBatteryHealth(t *testing.T) {
	konst := func(v string) map[string]any { return map[string]any{"source": "const", "value": v} }

	for _, soh := range []map[string]any{nil, konst("90")} {
		conf := map[string]any{"power": konst("0"), "soc": konst("50"), "capacity": 10}
		if soh != nil {
			conf["soh"] = soh
		}
		m, err := NewConfigurableFromConfig(t.Context(), conf)
		require.NoError(t, err)
		require.Equal(t, soh != nil, api.HasCap[api.BatteryHealth](m))
	}
}
