package templates

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParamPluginDefault(t *testing.T) {
	const head = "template: foo\nprotocols: []\nparams:\n- name: modbus\n  choice: [tcpip]\n- name: maxacpower\n"

	tmpl, err := fromBytes([]byte(head + `  default:
    source: modbus
    register: {address: 5000, type: input, decode: uint16}
render: |
  maxacpower: {{ .maxacpower:default }}
`))
	require.NoError(t, err)

	_, p := tmpl.ParamByName("maxacpower")
	assert.True(t, p.Fallback)

	b, _, err := tmpl.RenderResult(Meter, RenderModeInstance, map[string]any{"host": "foo", "id": 5, "maxacpower": 4000})
	require.NoError(t, err)
	assert.YAMLEq(t, `
maxacpower:
  source: default
  value: 4000
  default:
    source: modbus
    id: 5
    uri: foo:502
    rtu: false
    register: {address: 5000, type: input, decode: uint16}
`, string(b))

	tmpl, err = fromBytes([]byte(strings.Replace(head, "[tcpip]", "[tcpip, rs485]", 1) + `  default:
    source: modbus
    register: {address: 5000, type: input, decode: uint16}
render: |
  maxacpower: {{ .maxacpower:default }}
`))
	require.NoError(t, err)

	b, _, err = tmpl.RenderResult(Meter, RenderModeInstance, map[string]any{"modbus": "rs485serial", "device": "/dev/foo", "baudrate": 9600, "comset": "8N1", "id": 5})
	require.NoError(t, err)
	assert.YAMLEq(t, `
maxacpower:
  source: default
  value: 0
  default:
    source: modbus
    id: 5
    device: /dev/foo
    baudrate: 9600
    comset: 8N1
    register: {address: 5000, type: input, decode: uint16}
`, string(b))

	_, err = fromBytes([]byte(head + "  service: foo\n  default: {source: const}\n"))
	require.ErrorContains(t, err, "mutually exclusive")

	_, err = fromBytes([]byte(head + "  foo: bar\n"))
	require.ErrorContains(t, err, "foo")
}

func TestParamSharedPluginDefault(t *testing.T) {
	params := ConfigDefaults.Params
	t.Cleanup(func() { ConfigDefaults.Params = params })
	ConfigDefaults.Params = append(slices.Clone(params), Param{
		Name:        "maxacpower+foo",
		DefaultFrom: map[string]any{"source": "sunspec", "value": "120:WRtg"},
	})

	tmpl, err := fromBytes([]byte(`
template: foo
protocols: []
params:
- name: modbus
  choice: [tcpip]
  id: 200
- name: maxacpower+foo
  default: {id: 1}
render: |
  maxacpower: {{ .maxacpower:default }}
`))
	require.NoError(t, err)

	b, _, err := tmpl.RenderResult(Meter, RenderModeInstance, map[string]any{"host": "foo", "id": 200})
	require.NoError(t, err)
	assert.YAMLEq(t, `
maxacpower:
  source: default
  value: 0
  default:
    source: sunspec
    id: 1
    uri: foo:502
    rtu: false
    value: 120:WRtg
`, string(b))

	// the shared definition is not modified
	_, p := ConfigDefaults.ParamByName("maxacpower+foo")
	assert.NotContains(t, p.DefaultFrom, "id")
}

// TestParamPluginDefaultInherited ensures that a non-zero shared default does not prevent reading the device
func TestParamPluginDefaultInherited(t *testing.T) {
	tmpl, err := fromBytes([]byte(`
template: foo
protocols: []
params:
- preset: battery-params
- name: maxsoc
  default: {source: const, value: 90}
render: |
  maxsoc: {{ .maxsoc:default }}
`))
	require.NoError(t, err)

	for value, expect := range map[any]string{nil: "0", 80: "80"} {
		values := make(map[string]any)
		if value != nil {
			values["maxsoc"] = value
		}

		b, _, err := tmpl.RenderResult(Meter, RenderModeInstance, values)
		require.NoError(t, err)
		assert.YAMLEq(t, "maxsoc: {source: default, value: "+expect+", default: {source: const, value: 90}}", string(b))
	}
}

func TestParamDefaultRequires(t *testing.T) {
	tmpl, err := fromBytes([]byte(`
template: foo
protocols: []
params:
- name: modbus
  choice: [tcpip]
- name: key
  description: {generic: key}
  required: true
- name: secret
  description: {generic: secret}
  required: true
- name: unit
  description: {generic: unit}
- name: maxacpower
  default: {source: modbus, register: {address: "{{ .key }}{{ or .unit 1 }}"}}
- name: capacity
  default: {source: http, uri: "http://{{ .key }}"}
- name: maxchargepower
  default: {source: const, value: 1}
render: ""
`))
	require.NoError(t, err)

	for name, requires := range map[string][]string{
		"maxacpower":     {"modbus", "key"},
		"capacity":       {"key"},
		"maxchargepower": nil,
	} {
		_, p := tmpl.ParamByName(name)
		assert.Equal(t, requires, p.Requires, name)
	}
}

func TestParamDefaultSpeedwire(t *testing.T) {
	tmpl, err := fromBytes([]byte(`
template: foo
protocols: []
params:
- name: host
- name: password
- name: capacity
  default: {source: sma, uri: "{{ .host }}", password: "{{ .password }}", value: BatteryCapacity, scale: 0.001}
render: |
  capacity: {{ .capacity:default }}
`))
	require.NoError(t, err)

	// the optional password does not block reading
	_, p := tmpl.ParamByName("capacity")
	assert.Equal(t, []string{"host"}, p.Requires)

	for password, expect := range map[string]string{
		"":       `null`,
		"0000":   `"0000"`,
		"foo: #": `"foo: #"`,
		"it's":   `"it's"`,
	} {
		b, _, err := tmpl.RenderResult(Meter, RenderModeInstance, map[string]any{"host": "192.0.2.2", "password": password})
		require.NoError(t, err, password)
		assert.YAMLEq(t, `
capacity:
  source: default
  value: null
  default: {source: sma, uri: 192.0.2.2, password: `+expect+`, value: BatteryCapacity, scale: 0.001}
`, string(b), password)
	}
}
