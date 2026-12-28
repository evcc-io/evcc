package templates

import (
	"strings"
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

func TestGridChargePowerDeviceDefault(t *testing.T) {
	const setpoint = "get: {source: const, value: 2000}"

	for template, writes := range map[string]int{
		"huawei-sun2000-hybrid": 2,
		"sma-hybrid":            2,
		"sma-si-modbus":         1,
		"solaredge-hybrid":      1,
		"sungrow-hybrid":        2,
	} {
		t.Run(template, func(t *testing.T) {
			tmpl, err := ByName(Meter, template)
			require.NoError(t, err)

			values := map[string]any{"usage": "battery", "modbus": "tcpip", "host": "foo", "maxchargepower": 4000}

			b, _, err := tmpl.RenderResult(Meter, RenderModeInstance, values)
			require.NoError(t, err)
			require.NotContains(t, string(b), setpoint)

			values["gridchargepower"] = 2000

			b, _, err = tmpl.RenderResult(Meter, RenderModeInstance, values)
			require.NoError(t, err)
			require.Equal(t, writes, strings.Count(string(b), setpoint))
			require.Contains(t, string(b), "gridchargepower: {source: const, value: 2000}")

			// capped at the device rating
			delete(values, "maxchargepower")

			const capped = "{source: default, value: 2000, limit: true, default: {"

			b, _, err = tmpl.RenderResult(Meter, RenderModeInstance, values)
			require.NoError(t, err)
			require.Equal(t, writes, strings.Count(string(b), "get: "+capped))
			require.Contains(t, string(b), "gridchargepower: "+capped)
		})
	}
}
