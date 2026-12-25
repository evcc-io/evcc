package templates

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGridChargePower(t *testing.T) {
	tmpl, err := ByName(Meter, "youliq-one")
	require.NoError(t, err)

	for _, tc := range []struct {
		name                string
		grid                any
		setpoint, published string
	}{
		{"falls back to max charge power", nil, "4000", ""},
		{"configured", 2000, "2000", "2000"},
		{"not capped at max charge power", 9000, "9000", "9000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			values := map[string]any{"usage": "battery", "host": "foo", "maxchargepower": 4000}
			if tc.grid != nil {
				values["gridchargepower"] = tc.grid
			}

			b, _, err := tmpl.RenderResult(Meter, RenderModeInstance, values)
			require.NoError(t, err)
			require.Contains(t, string(b), `"inverter_manual_setpoint_w":`+tc.setpoint+`}`)
			require.Contains(t, string(b), "gridchargepower: "+tc.published+" # W")
		})
	}
}
