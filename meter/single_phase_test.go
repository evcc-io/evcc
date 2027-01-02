package meter

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/andig/mbserver"
	"github.com/evcc-io/evcc/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// serveJSON serves canned responses by path, everything else is not found
func serveJSON(t *testing.T, responses map[string]string) string {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res, ok := responses[strings.TrimSuffix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, res)
	}))
	t.Cleanup(srv.Close)

	return srv.URL
}

func assertSinglePhase(t *testing.T, m any, current, voltage float64) {
	t.Helper()

	assert.False(t, api.HasCap[api.PhaseCurrents](m), "phase currents")
	assert.False(t, api.HasCap[api.PhaseVoltages](m), "phase voltages")
	assert.False(t, api.HasCap[api.PhasePowers](m), "phase powers")

	mc, ok := api.Cap[api.MeterCurrent](m)
	require.True(t, ok, "current")
	i, err := mc.Current()
	require.NoError(t, err)
	assert.Equal(t, current, i)

	mv, ok := api.Cap[api.MeterVoltage](m)
	require.True(t, ok, "voltage")
	u, err := mv.Voltage()
	require.NoError(t, err)
	assert.Equal(t, voltage, u)
}

func assertThreePhase(t *testing.T, m any, currents, voltages, powers []float64) {
	t.Helper()

	assert.False(t, api.HasCap[api.MeterCurrent](m), "current")
	assert.False(t, api.HasCap[api.MeterVoltage](m), "voltage")

	pc, ok := api.Cap[api.PhaseCurrents](m)
	require.True(t, ok, "phase currents")
	i1, i2, i3, err := pc.Currents()
	require.NoError(t, err)
	assert.Equal(t, currents, []float64{i1, i2, i3})

	pv, ok := api.Cap[api.PhaseVoltages](m)
	require.True(t, ok, "phase voltages")
	u1, u2, u3, err := pv.Voltages()
	require.NoError(t, err)
	assert.Equal(t, voltages, []float64{u1, u2, u3})

	pp, ok := api.Cap[api.PhasePowers](m)
	require.True(t, ok, "phase powers")
	p1, p2, p3, err := pp.Powers()
	require.NoError(t, err)
	assert.Equal(t, powers, []float64{p1, p2, p3})
}

func TestShellyPhases(t *testing.T) {
	newShelly := func(t *testing.T, methods string, responses map[string]string) api.Meter {
		t.Helper()
		responses["/shelly"] = `{"gen":3,"model":"S3"}`
		responses["/rpc/Shelly.ListMethods"] = `{"methods":[` + methods + `]}`
		m, err := NewShellyFromConfig(map[string]any{"uri": serveJSON(t, responses)})
		require.NoError(t, err)
		return m
	}

	t.Run("EM1", func(t *testing.T) {
		m := newShelly(t, `"EM1.GetStatus"`, map[string]string{
			"/rpc/EM1.GetStatus": `{"id":0,"current":1.473,"voltage":226.9,"act_power":-332.2}`,
		})
		assertSinglePhase(t, m, 1.473, 226.9)
	})

	t.Run("switch", func(t *testing.T) {
		m := newShelly(t, `"Switch.GetStatus"`, map[string]string{
			"/rpc/Switch.GetStatus": `{"id":0,"output":true,"apower":399.2,"voltage":240.8,"current":1.886}`,
		})
		assertSinglePhase(t, m, 1.886, 240.8)
	})

	t.Run("switch without metering", func(t *testing.T) {
		m := newShelly(t, `"Switch.GetStatus"`, map[string]string{
			"/rpc/Switch.GetStatus": `{"id":0,"output":true}`,
		})
		assert.False(t, api.HasCap[api.MeterCurrent](m))
		assert.False(t, api.HasCap[api.MeterVoltage](m))
		assert.False(t, api.HasCap[api.PhaseCurrents](m))
	})

	t.Run("EM", func(t *testing.T) {
		m := newShelly(t, `"EM.GetStatus"`, map[string]string{
			"/rpc/EM.GetStatus": `{"id":0,"a_current":1,"b_current":2,"c_current":3,"a_voltage":231,"b_voltage":232,"c_voltage":233,"a_act_power":100,"b_act_power":-200,"c_act_power":300}`,
		})
		assertThreePhase(t, m, []float64{1, 2, 3}, []float64{231, 232, 233}, []float64{100, -200, 300})
	})
}

func TestHomeWizardPhases(t *testing.T) {
	newHomeWizard := func(t *testing.T, usage, data string) api.Meter {
		t.Helper()
		m, err := NewHomeWizardFromConfig(map[string]any{"usage": usage, "uri": serveJSON(t, map[string]string{
			"/api":         `{"product_type":"HWE","api_version":"v1"}`,
			"/api/v1/data": data,
		})})
		require.NoError(t, err)
		return m
	}

	const kwh1 = `{"active_power_w":1381.396,"active_power_l1_w":1381.396,"active_voltage_v":228.641,"active_current_a":6.051}`

	t.Run("1p kWh meter", func(t *testing.T) {
		assertSinglePhase(t, newHomeWizard(t, "grid", kwh1), 6.051, 228.641)
	})

	t.Run("1p kWh meter pv", func(t *testing.T) {
		assertSinglePhase(t, newHomeWizard(t, "pv", kwh1), -6.051, 228.641)
	})

	t.Run("1p P1 meter", func(t *testing.T) {
		m := newHomeWizard(t, "grid", `{"active_power_w":-230,"active_power_l1_w":-230,"active_voltage_l1_v":230,"active_current_a":1,"active_current_l1_a":-1}`)
		assertSinglePhase(t, m, -1, 230)
	})

	t.Run("3p", func(t *testing.T) {
		m := newHomeWizard(t, "grid", `{"active_power_w":203,"active_power_l1_w":-21,"active_power_l2_w":57,"active_power_l3_w":168,"active_voltage_l1_v":228,"active_voltage_l2_v":226,"active_voltage_l3_v":225,"active_current_a":1.091,"active_current_l1_a":-0.092,"active_current_l2_a":0.252,"active_current_l3_a":0.747}`)
		assertThreePhase(t, m, []float64{-0.092, 0.252, 0.747}, []float64{228, 226, 225}, []float64{-21, 57, 168})
	})

	// e.g. P1 meter before its first telegram
	t.Run("no readings", func(t *testing.T) {
		m := newHomeWizard(t, "grid", `{}`)
		assertThreePhase(t, m, []float64{0, 0, 0}, []float64{0, 0, 0}, []float64{0, 0, 0})
	})
}

func TestCustomSinglePhase(t *testing.T) {
	constant := func(v string) map[string]any { return map[string]any{"source": "const", "value": v} }

	config := func() map[string]any {
		return map[string]any{"power": constant("2300"), "current": constant("10"), "voltage": constant("230")}
	}

	m, err := NewConfigurableFromConfig(t.Context(), config())
	require.NoError(t, err)
	assertSinglePhase(t, m, 10, 230)

	other := config()
	other["type"] = api.Custom
	m, err = NewMovingAverageFromConfig(t.Context(), map[string]any{"meter": other})
	require.NoError(t, err)
	assertSinglePhase(t, m, 10, 230)

	other = config()
	other["currents"] = []any{constant("1"), constant("2"), constant("3")}
	_, err = NewConfigurableFromConfig(t.Context(), other)
	require.Error(t, err)
}

func TestTasmotaSinglePhase(t *testing.T) {
	for _, tc := range []struct {
		name             string
		channel          int
		energy           string
		current, voltage float64
	}{
		{"scalar", 1, `{"Power":345,"Voltage":230,"Current":1.5}`, 1.5, 230},
		{"relay off", 1, `{"Power":0,"Voltage":0,"Current":0}`, 0, 0},
		{"shared voltage", 2, `{"Power":[0,345],"Voltage":230,"Current":[0,1.5]}`, 1.5, 230},
		{"voltage per channel", 2, `{"Power":[0,345],"Voltage":[229,230],"Current":[0,1.5]}`, 1.5, 230},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uri := serveJSON(t, map[string]string{"/cm": `{"StatusSNS":{"ENERGY":` + tc.energy + `}}`})

			m, err := NewTasmota(uri, "", "", "", "charge", []int{tc.channel}, 0)
			require.NoError(t, err)
			assertSinglePhase(t, m, tc.current, tc.voltage)
		})
	}

	for name, sns := range map[string]string{
		"no current": `{"ENERGY":{"Power":345}}`,
		"sml":        `{"SML":{"Power_curr":345},"ENERGY":{"Power":0,"Voltage":0,"Current":0}}`,
	} {
		t.Run(name, func(t *testing.T) {
			uri := serveJSON(t, map[string]string{"/cm": `{"StatusSNS":` + sns + `}`})

			m, err := NewTasmota(uri, "", "", "", "grid", []int{1}, 0)
			require.NoError(t, err)
			assert.False(t, api.HasCap[api.MeterCurrent](m))
			assert.False(t, api.HasCap[api.MeterVoltage](m))
		})
	}
}

func TestHomematicSinglePhase(t *testing.T) {
	member := func(name, value string) string {
		return "<member><name>" + name + "</name><value><double>" + value + "</double></value></member>"
	}
	body := func(members string) string {
		return `<?xml version="1.0" encoding="ISO-8859-1"?><methodResponse><params><param><value><struct>` + members + `</struct></value></param></params></methodResponse>`
	}

	uri := serveJSON(t, map[string]string{"": body(member("CURRENT", "1500.0") + member("VOLTAGE", "230.6"))})
	m, err := NewCCU(uri, "dev", "6", "3", "", "", "charge", 0)
	require.NoError(t, err)
	assertSinglePhase(t, m, 1.5, 230.6)

	// grid sensor without current and voltage
	uri = serveJSON(t, map[string]string{"": body(member("IEC_POWER", "100.0"))})
	m, err = NewCCU(uri, "dev", "1", "", "", "", "grid", 0)
	require.NoError(t, err)
	assert.False(t, api.HasCap[api.MeterCurrent](m))
	assert.False(t, api.HasCap[api.MeterVoltage](m))
}

func TestIammeterSinglePhase(t *testing.T) {
	for name, tc := range map[string]struct {
		channel int
		json    string
	}{
		"single channel": {1, `{"Data":[230.5,1.5,345,10,2]}`},
		"multi channel":  {2, `{"Datas":[[229,9,2000,1,1,50,1],[230.5,1.5,345,10,2,50,1]]}`},
	} {
		t.Run(name, func(t *testing.T) {
			uri := serveJSON(t, map[string]string{"/api/monitorjson": tc.json})

			m, err := NewFromConfig(t.Context(), "template", map[string]any{
				"template": "iammeter-1p",
				"usage":    "grid",
				"host":     strings.TrimPrefix(uri, "http://"),
				"channel":  tc.channel,
			})
			require.NoError(t, err)
			assertSinglePhase(t, m, 1.5, 230.5)
		})
	}
}

func TestModbusTemplatesSinglePhase(t *testing.T) {
	for name, usages := range map[string][]string{
		"bgetech-ws100":   {"grid", "pv", "charge"},
		"cg-emt1xx":       {"pv", "charge"},
		"enecess-ecomain": {"pv", "charge", "aux"},
	} {
		for _, usage := range usages {
			t.Run(name+" "+usage, func(t *testing.T) {
				config := map[string]any{"template": name, "usage": usage, "modbus": "tcpip", "host": "127.0.0.1", "id": 1}
				if name != "enecess-ecomain" {
					config = map[string]any{"template": name, "usage": usage, "modbus": "rs485tcpip", "host": "127.0.0.1", "port": 502, "id": 1}
				}

				m, err := NewFromConfig(t.Context(), "template", config)
				require.NoError(t, err)
				assert.True(t, api.HasCap[api.MeterCurrent](m), "current")
				assert.True(t, api.HasCap[api.MeterVoltage](m), "voltage")
				assert.False(t, api.HasCap[api.PhaseCurrents](m), "phase currents")
			})
		}
	}
}

// emt1xxHandler serves the input registers of a Carlo Gavazzi EM/ET100 meter, low word first
type emt1xxHandler struct {
	mbserver.RequestHandler
}

func (h *emt1xxHandler) HandleInputRegisters(req *mbserver.InputRegistersRequest) ([]uint16, error) {
	val, ok := map[uint16]int32{
		0x00: 2305,   // V*10
		0x02: -10000, // A*1000
		0x04: -23050, // W*10
		0x10: 700001, // kWh*10
		0x20: 800002, // kWh*10
	}[req.Addr]
	if !ok || req.Quantity != 2 {
		return nil, mbserver.ErrIllegalDataAddress
	}

	return []uint16{uint16(val), uint16(val >> 16)}, nil
}

func TestCarloGavazziWordOrder(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	// not stopped, mbserver.Stop() races its accept goroutine
	srv, err := mbserver.New(&emt1xxHandler{new(mbserver.DummyHandler)})
	require.NoError(t, err)
	require.NoError(t, srv.Start(l))

	host, port, err := net.SplitHostPort(l.Addr().String())
	require.NoError(t, err)

	for usage, expected := range map[string]struct{ power, energy float64 }{
		"charge": {-2305, 70000.1},
		"pv":     {2305, 80000.2},
	} {
		t.Run(usage, func(t *testing.T) {
			m, err := NewFromConfig(t.Context(), "template", map[string]any{
				"template": "cg-emt1xx",
				"usage":    usage,
				"modbus":   "tcpip",
				"host":     host,
				"port":     port,
				"id":       1,
			})
			require.NoError(t, err)

			power, err := m.CurrentPower()
			require.NoError(t, err)
			assert.InDelta(t, expected.power, power, 1e-6)

			me, ok := api.Cap[api.MeterEnergy](m)
			require.True(t, ok)
			energy, err := me.TotalEnergy()
			require.NoError(t, err)
			assert.InDelta(t, expected.energy, energy, 1e-6)

			assertSinglePhase(t, m, -10, 230.5)
		})
	}
}
