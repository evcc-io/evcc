package charger

import (
	"testing"

	"github.com/evcc-io/evcc/util/templates"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

func TestWallboxFW5Template(t *testing.T) {
	for _, tc := range []struct {
		name        string
		remotestart any
	}{
		{"omitted", nil},
		{"disabled", false},
		{"enabled", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmpl, err := templates.ByName(templates.Charger, "wallbox-fw5")
			require.NoError(t, err)
			params := map[string]any{"stationid": "EVB-P12354", "idtag": "test"}
			if tc.remotestart != nil {
				params["remotestart"] = tc.remotestart
			}
			rendered, _, err := tmpl.RenderResult(templates.Charger, templates.RenderModeInstance, params)
			require.NoError(t, err)

			var config map[string]any
			require.NoError(t, yaml.Unmarshal(rendered, &config))
			assert.Equal(t, "ocpp", config["type"])
			assert.Equal(t, "EVB-P12354", config["stationid"])
			assert.Equal(t, "test", config["idtag"])
			assert.Equal(t, true, config["remotestart"])
			assert.Equal(t, true, config["stacklevelzero"])
		})
	}
}
