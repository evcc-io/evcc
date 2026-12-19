package eudataact

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEnergySoc(t *testing.T) {
	soc, ok := energySoc([]point{
		{Name: FieldEnergyCurrent, Value: "245.0"},
		{Name: FieldEnergyMaximal, Value: "670.0"},
	})
	assert.True(t, ok)
	assert.InDelta(t, 36.57, soc, 0.01)

	_, ok = energySoc([]point{{Name: FieldEnergyCurrent, Value: "245.0"}})
	assert.False(t, ok)

	_, ok = energySoc([]point{
		{Name: FieldEnergyCurrent, Value: "700"},
		{Name: FieldEnergyMaximal, Value: "670"},
	})
	assert.False(t, ok)
}

func TestCruisingRange(t *testing.T) {
	const prefix = "battery_state_report.cruising_ranges."

	for _, tc := range []struct {
		name string
		data []point
		ok   bool
		rng  float64
	}{
		{"electric", []point{
			{Name: prefix + "[0].range", Value: "226"},
			{Name: prefix + "[0].engine_type", Value: EngineTypeElectric},
			{Name: prefix + "[0].unit", Value: "RANGE_UNIT_KM"},
		}, true, 226},
		{"not electric", []point{
			{Name: prefix + "[0].range", Value: "500"},
			{Name: prefix + "[0].engine_type", Value: "ENGINE_TYPE_PETROL_GASOLINE"},
		}, false, 0},
		{"index 1 ignored", []point{
			{Name: prefix + "[1].range", Value: "226"},
			{Name: prefix + "[1].engine_type", Value: EngineTypeElectric},
		}, false, 0},
		{"miles", []point{
			{Name: prefix + "[0].range", Value: "100"},
			{Name: prefix + "[0].engine_type", Value: EngineTypeElectric},
			{Name: prefix + "[0].unit", Value: "RANGE_UNIT_MILES"},
		}, true, 160.9344},
		{"no engine type", []point{
			{Name: prefix + "[0].range", Value: "100"},
		}, false, 0},
		{"not finite", []point{
			{Name: prefix + "[0].range", Value: "NaN"},
			{Name: prefix + "[0].engine_type", Value: EngineTypeElectric},
		}, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rng, ok := cruisingRange(tc.data)
			assert.Equal(t, tc.ok, ok)
			assert.InDelta(t, tc.rng, rng, 1e-9)
		})
	}
}
