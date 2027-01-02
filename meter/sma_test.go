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

func TestSMAValues(t *testing.T) {
	for _, tc := range []struct {
		usage    string
		dc       bool
		requests int
	}{
		{"pv", false, 4},
		{"battery", false, 7},
		{"grid", false, 5},
		{"pv", true, 7},
		{"battery", true, 7},
		{"grid", true, 5},
	} {
		requests := make(map[measurement.Request]struct{})
		for _, v := range (&SMA{usage: tc.usage, dc: tc.dc, scale: 1}).values() {
			assert.NotEmpty(t, v.Requests(), v)
			for _, r := range v.Requests() {
				requests[r] = struct{}{}
			}
		}
		assert.Len(t, requests, tc.requests, tc)
	}
}
