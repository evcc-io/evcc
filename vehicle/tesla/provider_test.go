package tesla

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProviderClimater(t *testing.T) {
	tests := []struct {
		name    string
		climate string
		want    bool
	}{
		{"inactive", `{"is_preconditioning":false,"battery_heater":false}`, false},
		{"cabin", `{"is_preconditioning":true,"battery_heater":false}`, true},
		{"battery heater", `{"is_preconditioning":false,"battery_heater":true}`, true},
		{"battery heater null", `{"is_preconditioning":false,"battery_heater":null}`, false},
		{"battery heater missing", `{"is_preconditioning":false}`, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var data VehicleData
			require.NoError(t, json.Unmarshal([]byte(`{"response":{"climate_state":`+tc.climate+`}}`), &data))

			v := &Provider{dataG: func() (*VehicleData, error) { return &data, nil }}

			active, err := v.Climater()
			require.NoError(t, err)
			assert.Equal(t, tc.want, active)
		})
	}
}
