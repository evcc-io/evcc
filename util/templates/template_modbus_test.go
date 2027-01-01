package templates

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

var renderModeNames = map[int]string{
	RenderModeInstance: "instance",
	RenderModeDocs:     "docs",
	RenderModeUnitTest: "unittest",
}

// TestModbusTemplateDefaultID verifies that a template-specific modbus id
// (e.g. Wallbe/Phoenix controllers using id 255) is rendered into the resulting
// instance config when the user did not supply an explicit id. See #29804.
func TestModbusTemplateDefaultID(t *testing.T) {
	for _, mode := range []int{RenderModeInstance, RenderModeDocs, RenderModeUnitTest} {
		t.Run(renderModeNames[mode], func(t *testing.T) {
			tmpl, err := ByName(Charger, "phoenix-ev-eth")
			require.NoError(t, err)

			_, values, err := tmpl.RenderResult(Meter, mode, map[string]any{
				"host": "192.168.0.8",
				"port": 502,
			})
			require.NoError(t, err)
			assert.Equal(t, "255", values["id"], "template-specific modbus id must be applied")
		})
	}
}

// TestModbusTemplateTLS verifies tls and insecure are only rendered for Modbus TCP,
// and insecure only together with tls.
func TestModbusTemplateTLS(t *testing.T) {
	for _, tc := range []struct {
		modbus        string
		tls, insecure bool
		want          []string
		not           []string
	}{
		{"tcpip", false, false, nil, []string{"tls:", "insecure:"}},
		{"tcpip", true, false, []string{"tls: true"}, []string{"insecure:"}},
		{"tcpip", true, true, []string{"tls: true", "insecure: true"}, nil},
		{"tcpip", false, true, nil, []string{"tls:", "insecure:"}},
		{"rs485tcpip", true, true, nil, []string{"tls:", "insecure:"}},
		{"rs485serial", true, true, nil, []string{"tls:", "insecure:"}},
	} {
		tmpl, err := ByName(Charger, "sungrow")
		require.NoError(t, err)

		b, _, err := tmpl.RenderResult(Charger, RenderModeInstance, map[string]any{
			"modbus": tc.modbus, "host": "192.168.0.8", "device": "/dev/ttyUSB0",
			"tls": tc.tls, "insecure": tc.insecure,
		})
		require.NoError(t, err)

		for _, s := range tc.want {
			assert.Contains(t, string(b), s, tc)
		}
		for _, s := range tc.not {
			assert.NotContains(t, string(b), s, tc)
		}
	}
}

// TestModbusTemplateClientCertificate verifies the PEM data survives rendering
func TestModbusTemplateClientCertificate(t *testing.T) {
	tmpl, err := ByName(Charger, "sungrow")
	require.NoError(t, err)

	values := map[string]any{
		"modbus": "tcpip", "host": "192.168.0.8", "tls": true,
		"clientcert": "subject=O = \"Foo\\bar\"\n-----BEGIN CERTIFICATE-----\nfoo\n", "clientkey": "-----BEGIN PRIVATE KEY-----\nbar\n",
	}

	b, _, err := tmpl.RenderResult(Charger, RenderModeInstance, values)
	require.NoError(t, err)

	var res map[string]any
	require.NoError(t, yaml.Unmarshal(b, &res))
	assert.Equal(t, values["clientcert"], res["clientcert"])
	assert.Equal(t, values["clientkey"], res["clientkey"])

	// incomplete configuration must not be dropped silently
	delete(values, "clientcert")
	b, _, err = tmpl.RenderResult(Charger, RenderModeInstance, values)
	require.NoError(t, err)
	assert.Contains(t, string(b), "clientkey:")
}

// TestModbusTemplateZeroID verifies that a template-specific modbus id of 0
// is not replaced by the global default of 1.
func TestModbusTemplateZeroID(t *testing.T) {
	for _, mode := range []int{RenderModeInstance, RenderModeDocs, RenderModeUnitTest} {
		t.Run(renderModeNames[mode], func(t *testing.T) {
			tmpl, err := ByName(Meter, "huawei-emma")
			require.NoError(t, err)

			b, values, err := tmpl.RenderResult(Meter, mode, map[string]any{
				"usage": "grid",
				"host":  "192.168.0.8",
				"port":  502,
			})
			require.NoError(t, err)
			assert.Equal(t, "0", values["id"], "template-specific modbus id 0 must be applied")
			assert.Contains(t, string(b), "id: 0")
			assert.NotContains(t, string(b), "id: 1")
		})
	}
}

func TestVictronVMUDPUsesMBAPFraming(t *testing.T) {
	for _, mode := range []int{RenderModeInstance, RenderModeDocs, RenderModeUnitTest} {
		t.Run(renderModeNames[mode], func(t *testing.T) {
			tmpl, err := ByName(Meter, "victron-vm-3p75ct")
			require.NoError(t, err)

			rendered, _, err := tmpl.RenderResult(Meter, mode, map[string]any{
				"usage": "grid",
				"host":  "192.168.0.8",
				"port":  502,
			})
			require.NoError(t, err)
			assert.Contains(t, string(rendered), "udp: true")
			assert.Contains(t, string(rendered), "rtu: false")
		})
	}

	tmpl, err := ByName(Meter, "victron-vm-3p75ct")
	require.NoError(t, err)
	doc, err := tmpl.RenderDocumentation(tmpl.Products[0], "en")
	require.NoError(t, err)
	assert.Contains(t, string(doc), "Modbus UDP")
	assert.Contains(t, string(doc), "This is not RTU over UDP")
}

// TestModbusTemplateUserIDOverridesTemplate ensures a user-supplied id wins
// over the template default in all render modes.
func TestModbusTemplateUserIDOverridesTemplate(t *testing.T) {
	for _, mode := range []int{RenderModeInstance, RenderModeDocs, RenderModeUnitTest} {
		t.Run(renderModeNames[mode], func(t *testing.T) {
			tmpl, err := ByName(Charger, "phoenix-ev-eth")
			require.NoError(t, err)

			_, values, err := tmpl.RenderResult(Meter, mode, map[string]any{
				"host": "192.168.0.8",
				"port": 502,
				"id":   42,
			})
			require.NoError(t, err)
			assert.Equal(t, "42", values["id"], "user-supplied modbus id must not be overwritten")
		})
	}
}

// TestWallbeTemplateCoveredByPhoenix verifies the BC migration: a config that
// still references the removed `wallbe` templates is transparently routed to
// the phoenix-ev-eth template via the `covers:` directive, while still
// producing the Wallbe controller's modbus slave id 255.
func TestWallbeTemplateCoveredByPhoenix(t *testing.T) {
	for _, name := range []string{"wallbe", "wallbe-meter", "wallbe-pre2019", "wallbe-pre2019-meter"} {
		t.Run(name, func(t *testing.T) {
			tmpl, err := ByName(Charger, name)
			require.NoError(t, err)
			assert.Equal(t, "phoenix-ev-eth", tmpl.Template)

			_, values, err := tmpl.RenderResult(Meter, RenderModeInstance, map[string]any{
				"host": "192.168.0.8",
				"port": 502,
			})
			require.NoError(t, err)
			assert.Equal(t, "255", values["id"])
		})
	}
}

// TestModbusTemplateUDPFraming covers both UDP choices: udp keeps RTU framing, udpmbap uses MBAP framing.
func TestModbusTemplateUDPFraming(t *testing.T) {
	for _, tc := range []struct {
		choice, rtu string
	}{
		{ModbusChoiceUDP, "rtu: true"},
		{ModbusChoiceUDPMBAP, "rtu: false"},
	} {
		for _, mode := range []int{RenderModeInstance, RenderModeDocs, RenderModeUnitTest} {
			t.Run(tc.choice+"/"+renderModeNames[mode], func(t *testing.T) {
				tmpl := &Template{
					Products: []Product{{Brand: "Test"}},
					Params:   []Param{{Name: ParamModbus, Choice: []string{tc.choice}}},
					Render:   `{{- include "modbus" . }}`,
				}
				require.NoError(t, tmpl.UpdateParamsWithDefaults())

				b, _, err := tmpl.RenderResult(Meter, mode, map[string]any{
					"host": "192.0.2.1",
					"port": 502,
				})
				require.NoError(t, err)
				assert.Contains(t, string(b), "udp: true")
				assert.Contains(t, string(b), tc.rtu)

				doc, err := tmpl.RenderDocumentation(tmpl.Products[0], "en")
				require.NoError(t, err)
				assert.Contains(t, string(doc), "modbus: "+tc.choice)
			})
		}
	}
}
