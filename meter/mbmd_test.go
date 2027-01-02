package meter

import (
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMbmdSinglePhaseTemplates(t *testing.T) {
	for _, tmpl := range []string{
		"ddm-18sd", "eastron-sdm120", "eastron-sdm220_230", "finder-7m24", "orno-we504", "orno-we514_515", "orno-we525_526",
	} {
		for _, usage := range []string{"pv", "charge"} {
			t.Run(tmpl+" "+usage, func(t *testing.T) {
				instance, err := templates.RenderInstance(templates.Meter, map[string]any{
					"template": tmpl,
					"usage":    usage,
					"modbus":   "rs485tcpip",
					"id":       1,
					"host":     "127.0.0.1",
					"port":     1,
				})
				require.NoError(t, err)
				require.Equal(t, "mbmd", instance.Type)

				// the meter does not connect before the first reading
				m, err := NewFromConfig(t.Context(), instance.Type, instance.Other)
				require.NoError(t, err)

				assert.True(t, api.HasCap[api.MeterCurrent](m), "current")
				assert.True(t, api.HasCap[api.MeterVoltage](m), "voltage")
				assert.False(t, api.HasCap[api.PhaseCurrents](m), "phase currents")
			})
		}
	}
}

func TestMbmdPhases(t *testing.T) {
	config := func(model string) map[string]any {
		return map[string]any{"model": model, "uri": "127.0.0.1:1", "id": 1}
	}

	c := config("sdm")
	c["currents"] = []string{"CurrentL1", "CurrentL2", "CurrentL3"}
	m, err := NewMbmdFromConfig(t.Context(), c)
	require.NoError(t, err)
	assert.True(t, api.HasCap[api.PhaseCurrents](m))
	assert.False(t, api.HasCap[api.MeterCurrent](m))

	c["current"] = "CurrentL1"
	_, err = NewMbmdFromConfig(t.Context(), c)
	require.Error(t, err, "single and per-phase currents")

	c = config("sdm220")
	c["current"] = "CurrentL1"
	_, err = NewMbmdFromConfig(t.Context(), c)
	require.Error(t, err, "unknown measurement")
}
