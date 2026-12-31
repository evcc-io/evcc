package measurement

import (
	"context"
	"maps"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/plugin"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func curtailer(t *testing.T, other map[string]any) Curtailer {
	t.Helper()
	var cc Curtailer
	require.NoError(t, util.DecodeOther(other, &cc))
	return cc
}

// read returns a global of the shared go vm, i.e. the last value written by a setter
func read(t *testing.T, vm, name string) float64 {
	t.Helper()
	cc := curtailer(t, map[string]any{
		"curtailedpercent": map[string]any{"source": "go", "vm": vm, "script": "float64(" + name + ")"},
	})
	g, err := cc.CurtailedPercent.FloatGetter(context.TODO())
	require.NoError(t, err)
	v, err := g()
	require.NoError(t, err)
	return v
}

func TestCurtailPowerWithSwitch(t *testing.T) {
	cc := curtailer(t, map[string]any{
		"curtailpercent": map[string]any{"source": "go", "vm": "switch", "script": "curtail"},
		"curtailpower":   map[string]any{"source": "go", "vm": "switch", "script": "curtailPower"},
		"curtailedpower": map[string]any{"source": "const", "value": "2500"},
		"nominalpower":   map[string]any{"source": "const", "value": "5000"},
	})

	set, get, err := cc.Configure(context.TODO())
	require.NoError(t, err)

	require.NoError(t, set(60))
	assert.Equal(t, 3000.0, read(t, "switch", "curtailPower"))
	assert.Equal(t, 60.0, read(t, "switch", "curtail"))

	// the switch disables the limit, the power limit is left as is
	require.NoError(t, set(100))
	assert.Equal(t, 3000.0, read(t, "switch", "curtailPower"))
	assert.Equal(t, 100.0, read(t, "switch", "curtail"))

	percent, err := get()
	require.NoError(t, err)
	assert.Equal(t, int64(50), percent)
}

func TestCurtailPowerWithoutSwitch(t *testing.T) {
	cc := curtailer(t, map[string]any{
		"curtailpower":   map[string]any{"source": "go", "vm": "noswitch", "script": "curtailPower"},
		"curtailedpower": map[string]any{"source": "const", "value": "0"},
		"nominalpower":   map[string]any{"source": "const", "value": "4000"},
	})

	set, _, err := cc.Configure(context.TODO())
	require.NoError(t, err)

	require.NoError(t, set(100))
	assert.Equal(t, 4000.0, read(t, "noswitch", "curtailPower"))

	require.NoError(t, set(0))
	assert.Equal(t, 0.0, read(t, "noswitch", "curtailPower"))
}

func TestCurtailedPower(t *testing.T) {
	for _, tc := range []struct {
		power   string
		percent int64
	}{
		{"2500", 50},
		{"0", 0},
		{"-1", 100},   // uncurtailed
		{"6000", 100}, // above nominal
	} {
		cc := curtailer(t, map[string]any{
			"curtailpower":   map[string]any{"source": "go", "script": "curtailPower"},
			"curtailedpower": map[string]any{"source": "const", "value": tc.power},
			"nominalpower":   map[string]any{"source": "const", "value": "5000"},
		})

		_, get, err := cc.Configure(context.TODO())
		require.NoError(t, err)

		percent, err := get()
		require.NoError(t, err)
		assert.Equal(t, tc.percent, percent, tc.power)
	}
}

func TestCurtailPowerNominal(t *testing.T) {
	base := map[string]any{
		"curtailpower":   map[string]any{"source": "go", "script": "curtailPower"},
		"curtailedpower": map[string]any{"source": "const", "value": "0"},
	}

	// no reference at all
	cc := curtailer(t, base)
	_, _, err := cc.Configure(context.TODO())
	require.ErrorIs(t, err, ErrMissingNominalPower)
}

func TestCurtailPowerNominalNumber(t *testing.T) {
	for _, nominal := range []any{5000, int64(5000), 5000.0, "5000", map[string]any{"source": "const", "value": 5000}} {
		cc := curtailer(t, map[string]any{
			"curtailpower":   map[string]any{"source": "go", "script": "curtailPower"},
			"curtailedpower": map[string]any{"source": "const", "value": "2500"},
			"nominalpower":   nominal,
		})

		_, get, err := cc.Configure(context.TODO())
		require.NoError(t, err)

		percent, err := get()
		require.NoError(t, err)
		assert.Equal(t, int64(50), percent, "%T", nominal)
	}
}

func TestCurtailPowerNominalUnavailable(t *testing.T) {
	cc := curtailer(t, map[string]any{
		"curtailpercent": map[string]any{"source": "go", "vm": "unavailable", "script": "curtail"},
		"curtailpower":   map[string]any{"source": "go", "vm": "unavailable", "script": "curtailPower"},
		"curtailedpower": map[string]any{"source": "const", "value": "2500"},
		"nominalpower":   map[string]any{"source": "go", "script": "0.0"},
	})

	set, get, err := cc.Configure(context.TODO())
	require.NoError(t, err)

	// partial curtailment falls back to 0 W and reports an error to be retried
	err = set(70)
	require.Error(t, err)
	require.NotErrorIs(t, err, api.ErrNotAvailable)
	assert.Equal(t, 0.0, read(t, "unavailable", "curtailPower"))

	// 0 % and releasing need no reference
	require.NoError(t, set(0))
	require.NoError(t, set(100))
	assert.Equal(t, 100.0, read(t, "unavailable", "curtail"))

	// intermediate limits cannot be converted, the state counts as unavailable
	_, err = get()
	require.ErrorIs(t, err, ErrMissingNominalPower)
	require.ErrorIs(t, err, api.ErrNotAvailable)
}

// without switch a limit could not be released again, i.e. nothing must be written until the reference is known
func TestCurtailPowerNominalUnavailableWithoutSwitch(t *testing.T) {
	const vm = "stuck"
	cc := curtailer(t, map[string]any{
		"curtailpower":   map[string]any{"source": "go", "vm": vm, "script": "written = curtailPower; written"},
		"curtailedpower": map[string]any{"source": "const", "value": "2500"},
		"nominalpower":   map[string]any{"source": "go", "vm": vm, "script": "rating"},
	})

	run := func(script string) {
		t.Helper()
		g, err := (&plugin.Config{Source: "go", Other: map[string]any{"vm": vm, "script": script}}).FloatGetter(context.TODO())
		require.NoError(t, err)
		_, err = g()
		require.NoError(t, err)
	}
	run("rating := 0.0; written := -1.0; written")

	set, _, err := cc.Configure(context.TODO())
	require.NoError(t, err)

	for _, percent := range []int64{70, 0, 100} {
		err := set(percent)
		require.ErrorContains(t, err, ErrMissingNominalPower.Error())
		require.NotErrorIs(t, err, api.ErrNotAvailable, "must be retried")
		assert.Equal(t, -1.0, read(t, vm, "written"), "%d %%", percent)
	}

	// applied once the rating is readable
	run("rating = 4000.0; rating")
	for percent, power := range map[int64]float64{70: 2800, 0: 0, 100: 4000} {
		require.NoError(t, set(percent))
		assert.Equal(t, power, read(t, vm, "written"), "%d %%", percent)
	}
}

func TestCurtailedPowerWithoutNominal(t *testing.T) {
	for _, tc := range []struct {
		power   string
		percent int64
	}{
		{"0", 0},
		{"-1", 100},
	} {
		cc := curtailer(t, map[string]any{
			"curtailpower":   map[string]any{"source": "go", "script": "curtailPower"},
			"curtailedpower": map[string]any{"source": "const", "value": tc.power},
			"nominalpower":   map[string]any{"source": "go", "script": "0.0"},
		})

		_, get, err := cc.Configure(context.TODO())
		require.NoError(t, err)

		percent, err := get()
		require.NoError(t, err)
		assert.Equal(t, tc.percent, percent, tc.power)
	}
}

func TestCurtailedPowerInvalid(t *testing.T) {
	for _, value := range []string{"NaN", "+Inf"} {
		cc := curtailer(t, map[string]any{
			"curtailpower":   map[string]any{"source": "go", "script": "curtailPower"},
			"curtailedpower": map[string]any{"source": "const", "value": value},
			"nominalpower":   map[string]any{"source": "const", "value": "5000"},
		})

		_, get, err := cc.Configure(context.TODO())
		require.NoError(t, err)

		_, err = get()
		require.ErrorContains(t, err, "invalid curtailed power", value)
	}
}

func TestCurtailPowerImplement(t *testing.T) {
	cc := curtailer(t, map[string]any{
		"curtailpower":   map[string]any{"source": "go", "script": "curtailPower"},
		"curtailedpower": map[string]any{"source": "const", "value": "2500"},
		"nominalpower":   map[string]any{"source": "const", "value": "5000"},
	})

	caps := implement.New()
	require.NoError(t, cc.Implement(context.TODO(), caps))

	c, ok := api.Cap[api.Curtailer](caps)
	require.True(t, ok)

	percent, err := c.CurtailedPercent()
	require.NoError(t, err)
	assert.Equal(t, 50, percent)
}

func TestCurtailerExclusiveGetters(t *testing.T) {
	cc := curtailer(t, map[string]any{
		"curtailpercent":   map[string]any{"source": "go", "script": "curtail"},
		"curtailedpercent": map[string]any{"source": "const", "value": "100"},
		"curtailedpower":   map[string]any{"source": "const", "value": "0"},
		"nominalpower":     map[string]any{"source": "const", "value": "5000"},
	})
	_, _, err := cc.Configure(context.TODO())
	require.Error(t, err)
}

func TestCurtailed(t *testing.T) {
	for _, tc := range []struct {
		name    string
		other   map[string]any
		enabled string
		percent int64
	}{
		{"percent disabled", map[string]any{"curtailedpercent": map[string]any{"source": "const", "value": "60"}}, "false", 100},
		{"percent enabled", map[string]any{"curtailedpercent": map[string]any{"source": "const", "value": "60"}}, "true", 60},
		{"power disabled", map[string]any{"curtailedpower": map[string]any{"source": "const", "value": "3000"}}, "false", 100},
		{"power enabled", map[string]any{"curtailedpower": map[string]any{"source": "const", "value": "3000"}}, "true", 60},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := map[string]any{
				"curtailpercent": map[string]any{"source": "go", "script": "curtail"},
				"curtailed":      map[string]any{"source": "const", "value": tc.enabled},
				"nominalpower":   map[string]any{"source": "const", "value": "5000"},
			}
			maps.Copy(other, tc.other)

			cc := curtailer(t, other)
			_, get, err := cc.Configure(context.TODO())
			require.NoError(t, err)

			percent, err := get()
			require.NoError(t, err)
			assert.Equal(t, tc.percent, percent)
		})
	}
}

func TestCurtailedRequiresGetter(t *testing.T) {
	cc := curtailer(t, map[string]any{
		"curtailpercent": map[string]any{"source": "go", "script": "curtail"},
		"curtailed":      map[string]any{"source": "const", "value": "true"},
	})
	_, _, err := cc.Configure(context.TODO())
	require.Error(t, err)
}

func TestCurtailPowerReleaseRetried(t *testing.T) {
	cc := curtailer(t, map[string]any{
		"curtailpower":   map[string]any{"source": "go", "script": "curtailPower"},
		"curtailedpower": map[string]any{"source": "const", "value": "-1"},
		"nominalpower":   map[string]any{"source": "error", "error": "ErrNotAvailable"},
	})

	set, _, err := cc.Configure(context.TODO())
	require.NoError(t, err)

	err = set(100)
	require.Error(t, err)
	require.NotErrorIs(t, err, api.ErrNotAvailable)
}

func TestCurtailEnable(t *testing.T) {
	for _, tc := range []struct {
		name, limit         string
		curtailed, released float64
	}{
		{"curtailpower", "curtailPower", 3000, 3000}, // the power limit is left as is
		{"curtailpercent", "curtail", 60, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vm := "enable-" + tc.name
			cc := curtailer(t, map[string]any{
				tc.name:          map[string]any{"source": "go", "vm": vm, "script": "limit := float64(" + tc.limit + "); limit"},
				"curtail":        map[string]any{"source": "go", "vm": vm + "-switch", "script": "enabled := 0; if curtail { enabled = 1 }; enabled"},
				"curtailedpower": map[string]any{"source": "const", "value": "2500"},
				"nominalpower":   5000,
			})

			set, _, err := cc.Configure(context.TODO())
			require.NoError(t, err)

			require.NoError(t, set(60))
			assert.Equal(t, tc.curtailed, read(t, vm, "limit"))
			assert.Equal(t, 1.0, read(t, vm+"-switch", "enabled"))

			require.NoError(t, set(100))
			assert.Equal(t, tc.released, read(t, vm, "limit"))
			assert.Equal(t, 0.0, read(t, vm+"-switch", "enabled"))
		})
	}
}

func TestCurtailEnableFailedLimit(t *testing.T) {
	cc := curtailer(t, map[string]any{
		"curtailpower":   map[string]any{"source": "go", "script": `panic("write failed")`},
		"curtail":        map[string]any{"source": "go", "vm": "failed", "script": "written := 1; written"},
		"curtailedpower": map[string]any{"source": "const", "value": "2500"},
		"nominalpower":   5000,
	})

	set, _, err := cc.Configure(context.TODO())
	require.NoError(t, err)
	require.ErrorContains(t, set(60), "write failed")

	g, err := (&plugin.Config{Source: "go", Other: map[string]any{"vm": "failed", "script": "float64(written)"}}).FloatGetter(context.TODO())
	require.NoError(t, err)
	_, err = g()
	require.Error(t, err, "limit must not be enabled")
}

func TestCurtailEnableUnavailableNominal(t *testing.T) {
	cc := curtailer(t, map[string]any{
		"curtailpower":   map[string]any{"source": "go", "vm": "unavailable", "script": "limit := curtailPower; limit"},
		"curtail":        map[string]any{"source": "go", "vm": "unavailable-switch", "script": "enabled := 0; if curtail { enabled = 1 }; enabled"},
		"curtailedpower": map[string]any{"source": "const", "value": "2500"},
		"nominalpower":   map[string]any{"source": "error", "error": "ErrNotAvailable"},
	})

	set, _, err := cc.Configure(context.TODO())
	require.NoError(t, err)

	// falls back to an enabled limit of 0 W
	require.Error(t, set(60))
	assert.Equal(t, 0.0, read(t, "unavailable", "limit"))
	assert.Equal(t, 1.0, read(t, "unavailable-switch", "enabled"))

	// releasing needs no reference
	require.NoError(t, set(100))
	assert.Equal(t, 0.0, read(t, "unavailable-switch", "enabled"))
}

func TestCurtailEnableRequiresLimit(t *testing.T) {
	src := map[string]any{"source": "go", "script": "curtail"}

	cc := curtailer(t, map[string]any{"curtail": src, "curtailed": map[string]any{"source": "const", "value": "100"}})
	_, _, err := cc.Configure(context.TODO())
	require.ErrorIs(t, err, ErrCurtailRenamed)

	cc = curtailer(t, map[string]any{"curtail": src, "curtailpercent": src, "curtailpower": src})
	_, _, err = cc.Configure(context.TODO())
	require.ErrorContains(t, err, "either curtailpercent or curtailpower")
}

func TestCurtailerIncomplete(t *testing.T) {
	for key, missing := range map[string]string{
		"curtailpercent":   "missing curtailedpercent or curtailedpower",
		"curtailpower":     "missing curtailedpercent or curtailedpower",
		"curtailedpercent": "missing curtailpercent or curtailpower",
		"curtailedpower":   "missing curtailpercent or curtailpower",
	} {
		cc := curtailer(t, map[string]any{key: map[string]any{"source": "go", "script": "1"}, "nominalpower": 5000})
		_, _, err := cc.Configure(context.TODO())
		require.EqualError(t, err, missing, key)
	}
}
