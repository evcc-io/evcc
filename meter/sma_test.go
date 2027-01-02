package meter

import (
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/speedwire/measurement"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSMAGridPowers(t *testing.T) {
	values := map[measurement.Value]float64{
		"Metering.GridMs.WIn.phsA": 1000,
		"Metering.GridMs.W.phsA":   0,
		"Metering.GridMs.WIn.phsB": 0,
		"Metering.GridMs.W.phsB":   500,
		"Metering.GridMs.WIn.phsC": 0,
		"Metering.GridMs.W.phsC":   0,
	}

	p1, p2, p3, err := gridPowers(values)
	require.NoError(t, err)
	assert.Equal(t, []float64{1000, -500, 0}, []float64{p1, p2, p3})

	delete(values, "Metering.GridMs.W.phsC")
	_, _, _, err = gridPowers(values)
	assert.ErrorIs(t, err, api.ErrNotAvailable)
}
