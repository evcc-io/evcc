package smarthome

import (
	"encoding/json"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUnitPowerEnergy(t *testing.T) {
	stats := `"statistics": {
		"powers": [{"period": "hour", "statisticsState": "valid", "values": [1680]}],
		"energies": [
			{"period": "day", "statisticsState": "valid", "values": [12, 10]},
			{"period": "month", "statisticsState": "valid", "values": [27, 64]}
		]
	}`

	for _, tc := range []struct {
		name          string
		json          string
		power, energy float64
	}{
		{"meter reading", `{
			"interfaces": {"multimeterInterface": {"state": "valid", "power": 2754950, "energy": 4702936}},
			` + stats + `}`, 2754.95, 4702.936},
		{"reduced resolution", `{
			"interfaces": {"multimeterInterface": {"state": "unknown"}},
			` + stats + `}`, 1.68, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var unit Unit
			require.NoError(t, json.Unmarshal([]byte(tc.json), &unit))

			power, err := unitPower(unit)
			require.NoError(t, err)
			assert.InDelta(t, tc.power, power, 1e-9)

			energy, err := unitEnergy(unit)
			if tc.energy == 0 {
				// statistics are no meter reading
				assert.ErrorIs(t, err, api.ErrNotAvailable)
				return
			}
			require.NoError(t, err)
			assert.InDelta(t, tc.energy, energy, 1e-9)
		})
	}

	_, err := unitEnergy(Unit{})
	assert.ErrorIs(t, err, api.ErrNotAvailable)
}
