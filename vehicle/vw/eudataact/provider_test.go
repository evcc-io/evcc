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
	rng, ok := cruisingRange([]point{
		{Name: "battery_state_report.cruising_ranges.[0].range", Value: "500", Seq: 2},
		{Name: "battery_state_report.cruising_ranges.[0].engine_type", Value: "ENGINE_TYPE_PETROL_GASOLINE", Seq: 2},
		{Name: "battery_state_report.cruising_ranges.[1].range", Value: "226", Seq: 1},
		{Name: "battery_state_report.cruising_ranges.[1].engine_type", Value: EngineTypeElectric, Seq: 1},
		{Name: "battery_state_report.cruising_ranges.[1].unit", Value: "RANGE_UNIT_KM", Seq: 1},
	})
	assert.True(t, ok)
	assert.Equal(t, 226.0, rng)

	rng, ok = cruisingRange([]point{
		{Name: "battery_state_report.cruising_ranges.[0].range", Value: "100", Seq: 1},
		{Name: "battery_state_report.cruising_ranges.[0].engine_type", Value: EngineTypeElectric, Seq: 1},
		{Name: "battery_state_report.cruising_ranges.[0].unit", Value: "RANGE_UNIT_MILES", Seq: 1},
	})
	assert.True(t, ok)
	assert.InDelta(t, 160.93, rng, 0.01)

	_, ok = cruisingRange([]point{{Name: "battery_state_report.cruising_ranges.[0].range", Value: "100"}})
	assert.False(t, ok, "no engine type")
}
