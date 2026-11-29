package measurement

import (
	"context"
	"testing"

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
		"curtailed": map[string]any{"source": "go", "vm": vm, "script": "float64(" + name + ")"},
	})
	g, err := cc.Curtailed.FloatGetter(context.TODO())
	require.NoError(t, err)
	v, err := g()
	require.NoError(t, err)
	return v
}

func TestCurtailPowerWithSwitch(t *testing.T) {
	cc := curtailer(t, map[string]any{
		"curtail":        map[string]any{"source": "go", "vm": "switch", "script": "curtail"},
		"curtailpower":   map[string]any{"source": "go", "vm": "switch", "script": "curtailPower"},
		"curtailedpower": map[string]any{"source": "const", "value": "2500"},
		"nominalpower":   5000,
	})

	set, get, err := cc.Configure(context.TODO(), nil)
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
	})

	// nominal power defaults to the meter rating
	set, _, err := cc.Configure(context.TODO(), func() float64 { return 4000 })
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

		_, get, err := cc.Configure(context.TODO(), nil)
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
	_, _, err := cc.Configure(context.TODO(), nil)
	require.ErrorIs(t, err, ErrMissingNominalPower)

	// unavailable reference fails on use
	cc = curtailer(t, base)
	set, _, err := cc.Configure(context.TODO(), func() float64 { return 0 })
	require.NoError(t, err)
	require.ErrorIs(t, set(50), ErrMissingNominalPower)
}

func TestCurtailerExclusiveGetters(t *testing.T) {
	cc := curtailer(t, map[string]any{
		"curtail":        map[string]any{"source": "go", "script": "curtail"},
		"curtailed":      map[string]any{"source": "const", "value": "100"},
		"curtailedpower": map[string]any{"source": "const", "value": "0"},
		"nominalpower":   5000,
	})
	_, _, err := cc.Configure(context.TODO(), nil)
	require.Error(t, err)
}
