package plugin

import (
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/speedwire/measurement"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSMAValue(t *testing.T) {
	values := map[measurement.Value]float64{
		measurement.ActivePowerPlus: 1000,
		"GridMs.TotW":               1000,
	}

	for _, tc := range []struct {
		value measurement.Value
		res   float64
		err   error
	}{
		{measurement.ActivePowerPlus, 1, nil},
		{"GridMs.TotW", 1, nil},
		{measurement.PvPower, 0, nil},
		{measurement.ActiveEnergyPlusKWh, 0, api.ErrNotAvailable},
		{"PvGen.PvW", 0, api.ErrNotAvailable},
	} {
		p := &SMA{
			values: func() (map[measurement.Value]float64, error) { return values, nil },
			value:  tc.value,
			scale:  1e-3,
		}

		g, err := p.FloatGetter()
		require.NoError(t, err)

		f, err := g()
		assert.ErrorIs(t, err, tc.err, tc.value)
		assert.Equal(t, tc.res, f, tc.value)
	}
}

func TestSMAInvalidValue(t *testing.T) {
	_, err := NewSMAFromConfig(t.Context(), map[string]any{"uri": "127.0.0.1", "value": "GridMs.Foo"})
	assert.ErrorContains(t, err, "invalid value")
}
