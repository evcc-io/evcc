package meter

import (
	"strings"
	"testing"

	"github.com/evcc-io/evcc/util/templates"
	"github.com/stretchr/testify/require"
)

func TestSmaXSetpointRegisters(t *testing.T) {
	tmpl, err := templates.ByName(templates.Meter, "sma-x")
	require.NoError(t, err)

	values := tmpl.Defaults(templates.RenderModeUnitTest)
	values["template"] = tmpl.Template
	values["usage"] = "battery"
	values["maxchargerate"] = 50
	tmpl.ModbusValues(templates.RenderModeUnitTest, values)

	rendered, _, err := tmpl.RenderResult(templates.Meter, templates.RenderModeInstance, values)
	require.NoError(t, err)

	config := string(rendered)
	for _, value := range []string{
		"address: 40210",
		"address: 41195",
		"address: 44029",
		"address: 44449",
		"count: 4",
		"SMA Modbus: Operating mode active power setpoint",
		"SMA Modbus: Timeout for external setpoint",
		"SMA Modbus: External active power setpoint, limitation of the ramp rate",
		"Maximum active power battery",
		"minimum active power battery (44451)",
		"0x00000000_FFFFD8F0",
		"0xFFFFEC78_FFFFEC78",
		"0x00002710_00000000",
	} {
		require.True(t, strings.Contains(config, value), "rendered config missing %q", value)
	}
}
