package templates

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParamLogic(t *testing.T) {
	{
		p := Param{
			Advanced: true, // omitempty
			Required: true,
		}
		require.False(t, p.IsAdvanced(), "can't be advanced when required")

		{
			b, err := json.Marshal(p)
			require.NoError(t, err)
			assert.Equal(t, `{"Name":"","Description":"","Help":"","Required":true,"Type":"String"}`, string(b), "Marshal p advanced/required")
		}
		{
			b, err := json.Marshal(&p)
			require.NoError(t, err)
			assert.Equal(t, `{"Name":"","Description":"","Help":"","Required":true,"Type":"String"}`, string(b), "Marshal *p advanced/required")
		}
	}

	{
		p := Param{
			Deprecated: true,
			Required:   true, // omitempty
		}
		require.False(t, p.IsRequired(), "can't be required when deprecated")

		{
			b, err := json.Marshal(p)
			require.NoError(t, err)
			assert.Equal(t, `{"Name":"","Description":"","Help":"","Deprecated":true,"Type":"String"}`, string(b), "Marshal p deprecated/required")
		}
		{
			b, err := json.Marshal(&p)
			require.NoError(t, err)
			assert.Equal(t, `{"Name":"","Description":"","Help":"","Deprecated":true,"Type":"String"}`, string(b), "Marshal *p deprecated/required")
		}
	}

	b, err := json.Marshal(Param{
		Deprecated: true,
		Advanced:   true, // omitempty
		Required:   true, // omitempty
	})
	require.NoError(t, err)
	require.Equal(t, `{"Name":"","Description":"","Help":"","Deprecated":true,"Type":"String"}`, string(b))
}

func TestParamMarshal(t *testing.T) {
	{
		p := Param{
			Description: TextLanguage{Generic: "foo"},
		}

		{
			b, err := json.Marshal(p)
			require.NoError(t, err)
			assert.Equal(t, `{"Name":"","Description":"foo","Help":"","Type":"String"}`, string(b))
		}

		{
			b, err := json.Marshal(&p)
			require.NoError(t, err)
			assert.Equal(t, `{"Name":"","Description":"foo","Help":"","Type":"String"}`, string(b))
		}
	}
}

func TestTextInherit(t *testing.T) {
	base := Param{Description: TextLanguage{Generic: "Base"}, Help: TextLanguage{DE: "Basis.", EN: "Base."}}

	// append per language, plain text replaces
	p := Param{Description: TextLanguage{Generic: "... (more)"}, Help: TextLanguage{DE: "... Mehr.", EN: "Other."}}
	p.OverwriteProperties(base)
	require.Equal(t, TextLanguage{Generic: "Base (more)"}, p.Description)
	require.Equal(t, TextLanguage{DE: "Basis. Mehr.", EN: "Other."}, p.Help)

	// appended texts add up across levels
	p = Param{Help: TextLanguage{EN: "... Template."}}
	p.OverwriteProperties(Param{Help: TextLanguage{EN: "... Preset."}})
	p.OverwriteProperties(base)
	require.Equal(t, TextLanguage{DE: "Basis.", EN: "Base. Preset. Template."}, p.Help)
}

func TestTextInheritTemplate(t *testing.T) {
	ConfigDefaults.Load()

	parse := func(name string) (Template, error) {
		return fromBytes([]byte(`
template: test
protocols: []
params:
  - name: ` + name + `
    description:
      generic: Test
    help:
      de: ... Mehr.
      en: ... More.
render: ""
`))
	}

	tmpl, err := parse("maxchargepower")
	require.NoError(t, err)
	_, base := ConfigDefaults.ParamByName("maxchargepower")
	require.Equal(t, base.Help.EN+" More.", tmpl.Params[0].Help.EN)

	_, err = parse("unknown")
	require.ErrorContains(t, err, "no text to append to")
}
