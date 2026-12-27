package templates

import (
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
  maxacpower:
    {{- include "maxacpower+default" . | indent 2 }}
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

	_, err = fromBytes([]byte(head + "  service: foo\n  default: {source: const}\n"))
	require.ErrorContains(t, err, "mutually exclusive")

	_, err = fromBytes([]byte(head + "  foo: bar\n"))
	require.ErrorContains(t, err, "foo")
}
