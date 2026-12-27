package templates

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParamOverride(t *testing.T) {
	params, presets := ConfigDefaults.Params, ConfigDefaults.Presets
	t.Cleanup(func() { ConfigDefaults.Params, ConfigDefaults.Presets = params, presets })

	ConfigDefaults.Params = append(slices.Clone(params), Param{
		Name:    "maxchargepower+test",
		Help:    TextLanguage{EN: "override"},
		Default: "1000",
	})
	ConfigDefaults.Presets = map[string][]Param{
		"power": {{Name: "maxchargepower", Default: "500"}},
	}

	_, base := ConfigDefaults.ParamByName("maxchargepower")

	for _, tc := range []struct {
		name, params, def string
	}{
		{"plain", "[{name: maxchargepower+test}]", "1000"},
		{"template wins", "[{name: maxchargepower+test, default: 2000}]", "2000"},
		{"after preset", "[{preset: power}, {name: maxchargepower+test}]", "1000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmpl, err := fromBytes([]byte("template: foo\nprotocols: []\nparams: " + tc.params + "\nrender: 'power: {{ .maxchargepower }}'"))
			require.NoError(t, err)
			require.Len(t, tmpl.Params, 1)

			p := tmpl.Params[0]
			require.Equal(t, "maxchargepower", p.Name)
			require.Equal(t, "override", p.Help.EN)
			require.Equal(t, base.Description, p.Description)
			require.Equal(t, base.Type, p.Type)
			require.Equal(t, tc.def, p.Default)

			b, _, err := tmpl.RenderResult(Meter, RenderModeInstance, map[string]any{"maxchargepower": 3000})
			require.NoError(t, err)
			require.Equal(t, "power: 3000", string(b))
		})
	}

	tmpl, err := fromBytes([]byte("template: foo\nprotocols: []\nparams: [{name: maxchargepower+test, help: {en: ... appended}}]"))
	require.NoError(t, err)
	require.Equal(t, "override appended", tmpl.Params[0].Help.EN)

	_, err = fromBytes([]byte("template: foo\nprotocols: []\nparams: [{name: maxchargepower+undefined}]"))
	require.ErrorContains(t, err, "maxchargepower+undefined")
}
