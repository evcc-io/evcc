package smarest

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMeasurementsNonNumeric(t *testing.T) {
	var res []Measurements
	require.NoError(t, json.Unmarshal([]byte(`[
		{"channelId":"Measurement.GridMs.A.phsA","values":[{"value":-14.7}]},
		{"channelId":"Measurement.Operation.Evt.EvtNo","values":[{"value":"text"}]}
	]`), &res))

	assert.Equal(t, -14.7, float64(res[0].Values[0].Value))
	assert.True(t, math.IsNaN(float64(res[1].Values[0].Value)))
}

func TestNumberNull(t *testing.T) {
	var n Number
	require.NoError(t, json.Unmarshal([]byte("null"), &n))
	assert.True(t, math.IsNaN(float64(n)))
}
