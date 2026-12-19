package templates

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

func TestTimxonTemplate(t *testing.T) {
	for _, mode := range []int{RenderModeInstance, RenderModeDocs, RenderModeUnitTest} {
		for _, connector := range []int{1, 2} {
			t.Run(renderModeNames[mode]+"/"+strconv.Itoa(connector), func(t *testing.T) {
				tmpl, err := ByName(Charger, "timxon")
				require.NoError(t, err)
				index, _ := tmpl.ParamByName("registermap")
				assert.Equal(t, -1, index)
				values := map[string]any{
					"modbus": "tcpip", "host": "localhost", "port": 502, "connector": connector,
				}
				b, _, err := tmpl.RenderResult(Charger, mode, values)
				require.NoError(t, err)
				var config struct {
					Type      string
					Connector int
				}
				require.NoError(t, yaml.Unmarshal(b, &config))
				assert.Equal(t, "timxon", config.Type)
				assert.Equal(t, connector, config.Connector)
				assert.NotContains(t, string(b), "registermap")
				assert.NotContains(t, string(b), "transactionvalues")
			})
		}
	}
}

func TestTimxonTemplateRejectsPacked(t *testing.T) {
	tmpl, err := ByName(Charger, "timxon")
	require.NoError(t, err)
	_, _, err = tmpl.RenderResult(Charger, RenderModeInstance, map[string]any{
		"modbus": "tcpip", "host": "localhost", "port": 502, "connector": 1,
		"registermap": "packed",
	})
	assert.ErrorContains(t, err, "invalid key: registermap")
}
