package homeassistant

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestToCelsius(t *testing.T) {
	for _, tc := range []struct {
		value float64
		unit  string
		want  float64
		err   bool
	}{
		{21.5, "°C", 21.5, false},
		{21.5, "", 21.5, false},
		{32, "°F", 0, false},
		{212, "°F", 100, false},
		{273.15, "K", 0, false},
		{50, "%", 0, true},
	} {
		got, err := toCelsius(tc.value, tc.unit)
		if tc.err {
			assert.Error(t, err, tc.unit)
			continue
		}
		assert.NoError(t, err, tc.unit)
		assert.InDelta(t, tc.want, got, 0.001, tc.unit)
	}
}

func TestScale(t *testing.T) {
	for _, tc := range []struct {
		unit string
		want float64
		err  bool
	}{
		{"", 1, false},
		{"A", 1, false},
		{"V", 1, false},
		{"%", 1, false},
		{"km", 1, false},
		{"W/m²", 1, false},
		{"W", 1, false},
		{"kW", 1e3, false},
		{"MW", 0, true},
		{"Wh", 1e-3, false},
		{"kWh", 1, false},
		{"MWh", 1e3, false},
		{"GWh", 0, true},
		{"EUR/kWh", 1, false},
		{"EUR/MWh", 1e-3, false},
		{"EUR/Wh", 1e3, false},
		{"€/kWh", 1, false},
		{"CHF/MWh", 1e-3, false},
		{"EUR/GWh", 0, true},
		{"/kWh", 0, true},
		{"ct/kWh", 0, true},
		{"¢/kWh", 0, true},
		{"p/kWh", 0, true},
		{"cent/kWh", 0, true},
		{"cents/kWh", 0, true},
		{"Cent/kWh", 0, true},
		{"CT/kWh", 0, true},
		{"KGS/kWh", 1, false},
		{"gCO2eq/kWh", 1, false},
		{"g/kWh", 1, false},
		{"kg/kWh", 0, true},
		{"kgCO2eq/kWh", 0, true},
		{"kgCO2/MWh", 0, true},
	} {
		var state StateResponse
		state.Attributes.UnitOfMeasurement = tc.unit

		got, err := state.scale()
		if tc.err {
			assert.Error(t, err, tc.unit)
			continue
		}
		assert.NoError(t, err, tc.unit)
		assert.InDelta(t, tc.want, got, 1e-9, tc.unit)
	}
}
