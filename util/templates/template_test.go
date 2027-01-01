package templates

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPresets(t *testing.T) {
	ConfigDefaults.Presets = map[string][]Param{
		"preset": {
			{Name: "preset 1"},
			{Name: "preset 2"},
		},
	}

	tmpl := &Template{
		Params: []Param{
			{Name: "first"},
			{Preset: "preset"},
			{Name: "last"},
		},
	}

	require.NoError(t, tmpl.ResolvePresets())
	require.Equal(t, []Param{
		{Name: "first"},
		{Name: "preset 1"},
		{Name: "preset 2"},
		{Name: "last"},
	}, tmpl.Params)
}

func TestRequiredString(t *testing.T) {
	tmpl := &Template{
		Params: []Param{
			{
				Name:     "param",
				Required: true,
			},
		},
	}

	_, _, err := tmpl.RenderResult(Meter, RenderModeUnitTest, map[string]any{
		"Param": "foo",
	})
	assert.NoError(t, err, "test: required present")

	_, _, err = tmpl.RenderResult(Meter, RenderModeUnitTest, map[string]any{
		"Param": "",
	})
	assert.Error(t, err, "test: required present but empty")

	_, _, err = tmpl.RenderResult(Meter, RenderModeUnitTest, map[string]any{
		"Param": nil,
	})
	assert.Error(t, err, "test: required present but nil")

	_, _, err = tmpl.RenderResult(Meter, RenderModeDocs, map[string]any{
		"Param": nil,
	})
	assert.NoError(t, err, "docs: required present but nil")
}

func TestRequiredNumber(t *testing.T) {
	tmpl := &Template{
		Params: []Param{
			{
				Name:     "param",
				Type:     TypeInt,
				Required: true,
			},
		},
	}

	_, _, err := tmpl.RenderResult(Meter, RenderModeUnitTest, map[string]any{
		"Param": "1",
	})
	assert.NoError(t, err, "test: required present")

	_, _, err = tmpl.RenderResult(Meter, RenderModeUnitTest, map[string]any{
		"Param": "",
	})
	assert.Error(t, err, "test: required present but empty")

	_, _, err = tmpl.RenderResult(Meter, RenderModeUnitTest, map[string]any{
		"Param": "0",
	})
	assert.Error(t, err, "test: required present but zero value")

	_, _, err = tmpl.RenderResult(Meter, RenderModeUnitTest, map[string]any{
		"Param": nil,
	})
	assert.Error(t, err, "test: required present but nil")

	_, _, err = tmpl.RenderResult(Meter, RenderModeDocs, map[string]any{
		"Param": nil,
	})
	assert.NoError(t, err, "docs: required present but nil")
}

func TestRequiredDeprecated(t *testing.T) {
	tmpl := &Template{
		Params: []Param{
			{
				Name:       "param",
				Required:   true,
				Deprecated: true,
			},
		},
	}

	_, _, err := tmpl.RenderResult(Meter, RenderModeUnitTest, map[string]any{
		"Param": "foo",
	})
	assert.NoError(t, err, "test: required present")

	_, _, err = tmpl.RenderResult(Meter, RenderModeUnitTest, map[string]any{
		"Param": "",
	})
	assert.NoError(t, err, "test: required present but empty")

	_, _, err = tmpl.RenderResult(Meter, RenderModeUnitTest, map[string]any{
		"Param": nil,
	})
	assert.NoError(t, err, "test: required present but nil")

	_, _, err = tmpl.RenderResult(Meter, RenderModeDocs, map[string]any{
		"Param": nil,
	})
	assert.NoError(t, err, "docs: required present but nil")
}

func TestRequiredPerUsage(t *testing.T) {
	tmpl := &Template{
		Params: []Param{
			{
				Name: "usage",
			},
			{
				Name:     "param",
				Required: true,
				Usages:   []string{"battery"},
			},
		},
	}

	_, _, err := tmpl.RenderResult(Meter, RenderModeUnitTest, map[string]any{
		"Param": nil,
		"Usage": nil,
	})
	require.NoError(t, err)

	_, _, err = tmpl.RenderResult(Meter, RenderModeUnitTest, map[string]any{
		"Param": nil,
		"Usage": "pv",
	})
	require.NoError(t, err)

	_, _, err = tmpl.RenderResult(Meter, RenderModeUnitTest, map[string]any{
		"Param": nil,
		"Usage": "battery",
	})
	require.Error(t, err)

	_, _, err = tmpl.RenderResult(Meter, RenderModeUnitTest, map[string]any{
		"Param": "foo",
		"Usage": "battery",
	})
	require.NoError(t, err)
}

// TestRequiredPerClass guards that templates without usage param match param usages by class name
func TestRequiredPerClass(t *testing.T) {
	tmpl := &Template{
		Params: []Param{
			{
				Name:     "param",
				Required: true,
				Usages:   []string{"pv", "curtailer"},
			},
		},
	}

	_, _, err := tmpl.RenderResult(Curtailer, RenderModeUnitTest, map[string]any{
		"Param": nil,
	})
	require.Error(t, err)

	_, _, err = tmpl.RenderResult(Curtailer, RenderModeUnitTest, map[string]any{
		"Param": "foo",
	})
	require.NoError(t, err)

	_, _, err = tmpl.RenderResult(Hems, RenderModeUnitTest, map[string]any{
		"Param": nil,
	})
	require.NoError(t, err)
}

func TestValidateUsages(t *testing.T) {
	tmpl := func(usages ...string) *Template {
		return &Template{
			Params: []Param{{Name: "param", Usages: usages}},
		}
	}

	require.NoError(t, tmpl().ValidateUsages(Curtailer))
	require.NoError(t, tmpl("pv", "curtailer").ValidateUsages(Curtailer))
	require.Error(t, tmpl("pv").ValidateUsages(Curtailer), "usage never matches class")

	withUsage := &Template{
		Params: []Param{
			{Name: ParamUsage, Choice: []string{"grid", "pv"}},
			{Name: "param", Usages: []string{"battery"}},
		},
	}
	require.Error(t, withUsage.ValidateUsages(Meter), "usage never matches template usages")
}

// TestModbusHostPattern guards that the modbus host is validated like the plain host
// param instead of rendering invalid yaml (#34380)
func TestModbusHostPattern(t *testing.T) {
	tmpl, err := ByName(Meter, "fox-ess-avocado")
	require.NoError(t, err)

	_, _, err = tmpl.RenderResult(Meter, RenderModeInstance, map[string]any{
		"usage":  "battery",
		"modbus": "tcpip",
		"host":   " 192 . 168 . 178 . 51",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "host")
	assert.Contains(t, err.Error(), "does not match required pattern")

	_, _, err = tmpl.RenderResult(Meter, RenderModeInstance, map[string]any{
		"usage":  "battery",
		"modbus": "tcpip",
		"host":   "192.168.178.51",
	})
	require.NoError(t, err)
}

func TestValidatePattern(t *testing.T) {
	tmpl := &Template{
		Params: []Param{{Name: "host", Pattern: &Pattern{Regex: `^[^\\/\s]+(:[0-9]{1,5})?$`}}},
	}

	tests := []struct {
		host  string
		valid bool
	}{
		{"192.168.1.100", true},
		{"192.168.1.100:8080", true},
		{"example.com", true},
		{"http://192.168.1.100", false},
		{"192.168.1.100/admin", false},
		{"192.168.1.100 ", false},
	}

	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			_, _, err := tmpl.RenderResult(Meter, RenderModeInstance, map[string]any{"host": tt.host})
			if tt.valid {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "does not match required pattern")
			}
		})
	}
}

func TestValidateNumber(t *testing.T) {
	tmpl := &Template{
		Params: []Param{
			{Name: "int", Type: TypeInt},
			{Name: "float", Type: TypeFloat},
			{Name: "string"},
		},
	}

	tests := []struct {
		param string
		value any
		valid bool
	}{
		{"int", 50, true},
		{"int", "50", true},
		{"int", "", true},
		{"int", "50 A", false},
		{"float", 1.5, true},
		{"float", "1.5", true},
		{"float", "50", true},
		{"float", "1,5", false},
		{"float", "1.5 kWh", false},
		{"string", "50 A", true},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s=%v", tt.param, tt.value), func(t *testing.T) {
			_, _, err := tmpl.RenderResult(Meter, RenderModeInstance, map[string]any{tt.param: tt.value})
			if tt.valid {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "is not a valid "+tt.param)
			}
		})
	}
}

// bool params are passed to the template as real booleans so templates can use
// `{{ if .param }}` instead of comparing against the string "true"
func TestBoolParamRendersAsBool(t *testing.T) {
	tmpl := &Template{
		Params: []Param{{Name: "flag", Type: TypeBool}},
		Render: "flag: {{ if .flag }}on{{ else }}off{{ end }}\nvalue: {{ .flag }}",
	}

	for _, tc := range []struct {
		value any
		want  string
	}{
		{nil, "flag: off\nvalue: false"},     // unset
		{"true", "flag: on\nvalue: true"},    // string, as sent by the config ui
		{"false", "flag: off\nvalue: false"}, // string
		{true, "flag: on\nvalue: true"},      // yaml bool
		{false, "flag: off\nvalue: false"},   // yaml bool
	} {
		values := map[string]any{}
		if tc.value != nil {
			values["flag"] = tc.value
		}

		b, _, err := tmpl.RenderResult(Charger, RenderModeInstance, values)
		require.NoError(t, err, tc.value)
		assert.Equal(t, tc.want, string(b), "value: %v", tc.value)
	}
}

// a bool param default must be a valid bool, otherwise ui and rendering
// disagree. the example is the default in docs and unit test mode.
func TestValidateBoolParam(t *testing.T) {
	tmpl := func(def, example string) *Template {
		return &Template{
			Protocols: []Protocol{},
			Params: []Param{{
				Name: "flag", Type: TypeBool, Default: def, Example: example,
				Description: TextLanguage{DE: "Schalter", EN: "Flag"},
			}},
		}
	}

	for _, val := range []string{"", "true", "false"} {
		require.NoError(t, tmpl(val, "").Validate(), val)
		require.NoError(t, tmpl("", val).Validate(), val)
	}

	for _, val := range []string{"yes", "1", "True"} {
		require.Error(t, tmpl(val, "").Validate(), val)
		require.Error(t, tmpl("", val).Validate(), val)
	}
}

// every template must render with each of its bool params set to true and
// false in every usage and for every value of its other choice params -
// comparing a bool param against a string (e.g. `eq .flag "true"`) fails at
// execution time and would otherwise only show up at runtime
func TestAllTemplatesRenderWithBoolParams(t *testing.T) {
	for _, class := range ClassValues() {
		for _, tmpl := range ByClass(class, WithDeprecated()) {
			usages := []string{""}
			if i, p := tmpl.ParamByName(ParamUsage); i >= 0 && len(p.Choice) > 0 {
				usages = p.Choice
			}

			// `and`/`or` short-circuit, so a comparison behind another choice param
			// is only reached for the right value of it. Vary those one at a time,
			// usage stays crossed with them as it selects whole render sections.
			variants := []map[string]string{nil}
			for _, p := range tmpl.Params {
				if p.Name == ParamUsage {
					continue
				}
				for _, c := range p.Choice {
					variants = append(variants, map[string]string{p.Name: c})
				}
			}

			for _, p := range tmpl.Params {
				if p.Type != TypeBool {
					continue
				}

				for _, val := range []bool{true, false} {
					for _, usage := range usages {
						for _, variant := range variants {
							values := tmpl.Defaults(RenderModeUnitTest)
							values["template"] = tmpl.Template
							values[p.Name] = val
							if usage != "" {
								values[ParamUsage] = usage
							}
							for k, v := range variant {
								values[k] = v
							}

							_, _, err := tmpl.RenderResult(class, RenderModeInstance, values)
							assert.NoError(t, err, "%s/%s %s=%v usage=%q %v", class, tmpl.Template, p.Name, val, usage, variant)
						}
					}
				}
			}
		}
	}
}

func TestValidateDeviceParam(t *testing.T) {
	tmpl := func(class string) *Template {
		return &Template{
			Protocols: []Protocol{},
			Params: []Param{{
				Name: "boost", Type: TypeDevice, Class: class, Usage: "switch",
				Description: TextLanguage{DE: "Relais", EN: "Relay"},
			}},
		}
	}

	require.NoError(t, tmpl("charger").Validate())
	require.Error(t, tmpl("").Validate(), "missing class")
	require.Error(t, tmpl("foo").Validate(), "invalid class")
}

func TestDeviceParamRendersName(t *testing.T) {
	tmpl := &Template{
		Params: []Param{
			{Name: "boost", Type: TypeDevice, Class: "charger", Required: true},
			{Name: "dim", Type: TypeDevice, Class: "charger"},
		},
		Render: "boost: {{ .boost }}\n{{- if .dim }}\ndim: {{ .dim }}\n{{- end }}",
	}

	b, _, err := tmpl.RenderResult(Charger, RenderModeInstance, map[string]any{"boost": "db:12"})
	require.NoError(t, err)
	assert.Equal(t, "boost: db:12", string(b))

	// required validation is skipped in instance mode while testing
	_, _, err = tmpl.RenderResult(Charger, RenderModeUnitTest, map[string]any{})
	require.Error(t, err, "required device param")
}

func TestDeviceRefs(t *testing.T) {
	tmpl := &Template{
		Params: []Param{
			{Name: "host"},
			{Name: "boost", Type: TypeDevice, Class: "charger"},
			{Name: "dim", Type: TypeDevice, Class: "charger"},
			{Name: "meter", Type: TypeDevice, Class: "meter"},
		},
	}

	refs := tmpl.DeviceRefs(map[string]any{
		"host":  "db:1", // not a device param
		"boost": "db:2",
		"dim":   "",
		"meter": "db:3",
	})

	assert.Equal(t, map[Class][]string{
		Charger: {"db:2"},
		Meter:   {"db:3"},
	}, refs)
}

func TestRenderResultStaleKeys(t *testing.T) {
	tmpl := &Template{
		Params: []Param{{Name: "minCurrent", Type: TypeInt}},
		Render: "min: {{ .minCurrent }}",
	}

	b, _, err := tmpl.RenderResult(Vehicle, RenderModeInstance, map[string]any{"minCurrent": 12, "mincurrent": 6})
	require.NoError(t, err)
	assert.Equal(t, "min: 12", string(b))

	_, _, err = tmpl.RenderResult(Vehicle, RenderModeInstance, map[string]any{"MinCurrent": 12, "mincurrent": 6})
	require.Error(t, err)
}
