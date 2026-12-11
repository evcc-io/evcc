package meter

import (
	"fmt"
	"math"
	"net"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/andig/mbserver"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/plugin"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

const (
	solarEdgeInvalidMultiLinkUnitID  = 2
	solarEdgeInvalidSingleLinkUnitID = 3
	solarEdgeFirstSoETestUnitID      = 4
)

var solarEdgeSoETests = []struct {
	value   float32
	wantErr bool
}{
	{-1, true},
	{0, false},
	{100, false},
	{101, true},
}

type solarEdgeTestRegisters struct {
	mbserver.DummyHandler
	regs           map[uint16]uint16
	overrides      map[uint8]map[uint16]uint16
	writeAttempted atomic.Bool
}

func (h *solarEdgeTestRegisters) HandleHoldingRegisters(req *mbserver.HoldingRegistersRequest) ([]uint16, error) {
	if req.IsWrite {
		h.writeAttempted.Store(true)
		return nil, mbserver.ErrIllegalFunction
	}
	result := make([]uint16, req.Quantity)
	for i := range result {
		addr := req.Addr + uint16(i)
		if word, ok := h.overrides[req.UnitId][addr]; ok {
			result[i] = word
			continue
		}
		word, ok := h.regs[addr]
		if !ok {
			return nil, mbserver.ErrIllegalDataAddress
		}
		result[i] = word
	}
	return result, nil
}

// Keep one server for the test process because mbserver.Stop races with Accept.
var solarEdgeTestServer = sync.OnceValues(func() (*solarEdgeTestRegisters, net.Addr) {
	h := &solarEdgeTestRegisters{
		regs: make(map[uint16]uint16),
		overrides: map[uint8]map[uint16]uint16{
			solarEdgeInvalidMultiLinkUnitID:  {},
			solarEdgeInvalidSingleLinkUnitID: {},
		},
	}
	put := func(regs map[uint16]uint16, addr uint16, value uint64, words uint16) {
		for i := range words {
			regs[addr+i] = uint16(value >> (16 * i))
		}
	}
	for i, base := range []uint16{0xE100, 0xE200, 0xE400} {
		put(h.regs, base+0x74, 0, 18)
		power := []float32{300, -100, 500}[i]
		soe := []float32{80, 0, 50}[i]
		put(h.regs, base+0x74, uint64(math.Float32bits(power)), 2)
		put(h.regs, base+0x76, uint64(1000*(i+1)), 4)
		put(h.regs, base+0x7A, uint64(2000*(i+1)), 4)
		put(h.regs, base+0x7E, uint64(math.Float32bits(float32(5000*(i+1)))), 2)
		put(h.regs, base+0x84, uint64(math.Float32bits(soe)), 2)
	}
	put(h.overrides[solarEdgeInvalidMultiLinkUnitID], 0xE474, uint64(math.Float32bits(-math.MaxFloat32)), 2)
	put(h.overrides[solarEdgeInvalidMultiLinkUnitID], 0xE476, math.MaxUint64, 4)
	put(h.overrides[solarEdgeInvalidSingleLinkUnitID], 0xE174, uint64(math.Float32bits(-math.MaxFloat32)), 2)
	put(h.overrides[solarEdgeInvalidSingleLinkUnitID], 0xE184, uint64(math.Float32bits(float32(math.NaN()))), 2)
	for i, tc := range solarEdgeSoETests {
		regs := make(map[uint16]uint16)
		put(regs, 0xE184, uint64(math.Float32bits(tc.value)), 2)
		h.overrides[solarEdgeFirstSoETestUnitID+uint8(i)] = regs
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	server, err := mbserver.New(h)
	if err != nil {
		panic(err)
	}
	if err := server.Start(listener); err != nil {
		panic(err)
	}
	return h, listener.Addr()
})

func requireSolarEdgeCap[T any](t *testing.T, m api.Meter) T {
	t.Helper()

	capability, ok := api.Cap[T](m)
	require.True(t, ok, "missing capability %T", capability)
	return capability
}

func TestSolarEdgeNexisBatteryLinks(t *testing.T) {
	h, addr := solarEdgeTestServer()
	host, port, err := net.SplitHostPort(addr.String())
	require.NoError(t, err)

	for _, tc := range []struct {
		links                        int
		power, soc, capacity, energy float64
	}{
		{1, -300, 80, 0, 1},
		{2, -200, 4000.0 / 150, 15, 3},
		{3, -700, 11500.0 / 300, 30, 6},
	} {
		t.Run(fmt.Sprint(tc.links), func(t *testing.T) {
			values := map[string]any{
				"template": "solaredge-nexis", "usage": "battery", "modbus": "tcpip", "host": host, "port": port,
			}
			if tc.links > 1 {
				values["batterylinks"] = tc.links
			}

			m, err := NewFromConfig(t.Context(), "template", values)
			require.NoError(t, err)
			assert.False(t, api.HasCap[api.BatteryController](m), "battery control must be unavailable")
			check := func(want float64, read func() (float64, error)) {
				t.Helper()
				value, err := read()
				require.NoError(t, err)
				assert.InDelta(t, want, value, 0.001)
			}
			check(tc.power, m.CurrentPower)
			check(tc.soc, requireSolarEdgeCap[api.Battery](t, m).Soc)
			check(tc.energy, requireSolarEdgeCap[api.MeterEnergy](t, m).TotalEnergy)
			check(2*tc.energy, requireSolarEdgeCap[api.MeterReturnEnergy](t, m).ReturnEnergy)
			capacity, ok := api.Cap[api.BatteryCapacity](m)
			if tc.links > 1 {
				require.True(t, ok)
				check(tc.capacity, capacity.Capacity)
			} else {
				assert.False(t, ok)
			}
		})
	}

	t.Run("invalid readings", func(t *testing.T) {
		m, err := NewFromConfig(t.Context(), "template", map[string]any{
			"template": "solaredge-nexis", "usage": "battery", "modbus": "tcpip", "host": host, "port": port,
			"batterylinks": 3, "id": solarEdgeInvalidMultiLinkUnitID, "capacity": 42,
		})
		require.NoError(t, err)
		_, err = m.CurrentPower()
		assert.ErrorContains(t, err, "Battery Link 3")
		_, err = requireSolarEdgeCap[api.MeterEnergy](t, m).TotalEnergy()
		assert.ErrorContains(t, err, "energy counter unavailable")
		capacity, err := requireSolarEdgeCap[api.BatteryCapacity](t, m).Capacity()
		require.NoError(t, err)
		assert.Equal(t, 42.0, capacity)
	})

	t.Run("invalid single-link readings", func(t *testing.T) {
		m, err := NewFromConfig(t.Context(), "template", map[string]any{
			"template": "solaredge-nexis", "usage": "battery", "modbus": "tcpip", "host": host, "port": port,
			"id": solarEdgeInvalidSingleLinkUnitID,
		})
		require.NoError(t, err)
		_, err = m.CurrentPower()
		assert.ErrorContains(t, err, "Battery Link 1: invalid value at 0xE174")
		_, err = requireSolarEdgeCap[api.Battery](t, m).Soc()
		assert.ErrorContains(t, err, "Battery Link 1: invalid value at 0xE184")
	})

	t.Run("single-link SoE range", func(t *testing.T) {
		for i, tc := range solarEdgeSoETests {
			t.Run(fmt.Sprint(tc.value), func(t *testing.T) {
				m, err := NewFromConfig(t.Context(), "template", map[string]any{
					"template": "solaredge-nexis", "usage": "battery", "modbus": "tcpip", "host": host, "port": port,
					"id": solarEdgeFirstSoETestUnitID + i,
				})
				require.NoError(t, err)
				value, err := requireSolarEdgeCap[api.Battery](t, m).Soc()
				if tc.wantErr {
					assert.ErrorContains(t, err, "Battery Link 1: state of energy outside 0–100%")
					return
				}
				require.NoError(t, err)
				assert.Equal(t, float64(tc.value), value)
			})
		}
	})

	t.Run("pv correction", func(t *testing.T) {
		tmpl, err := templates.ByName(templates.Meter, "solaredge-nexis")
		require.NoError(t, err)
		data, _, err := tmpl.RenderResult(templates.Meter, templates.RenderModeInstance, map[string]any{
			"usage": "pv", "modbus": "tcpip", "host": host, "port": port,
			"batterylinks": 3,
		})
		require.NoError(t, err)
		var cfg struct {
			Power, MaxACPower  plugin.Config
			Curtail, Curtailed *plugin.Config
		}
		require.NoError(t, yaml.Unmarshal(data, &cfg))
		assert.Nil(t, cfg.Curtail)
		assert.Nil(t, cfg.Curtailed)
		assert.Equal(t, "sunspec", cfg.MaxACPower.Source)
		assert.Equal(t, "702:WMaxRtg", cfg.MaxACPower.Other["value"])

		inputs := cfg.Power.Other["add"].([]any)
		require.Len(t, inputs, 4)
		assert.Equal(t, "sunspec", inputs[0].(map[string]any)["source"])
		inputs[0] = map[string]any{"source": "const", "value": 2000}
		read, err := cfg.Power.FloatGetter(t.Context())
		require.NoError(t, err)
		power, err := read()
		require.NoError(t, err)
		assert.Equal(t, 2700.0, power)
	})

	assert.False(t, h.writeAttempted.Load(), "unexpected Modbus register write")
}

func TestSolarEdgeNexisTemplateValidation(t *testing.T) {
	tmpl, err := templates.ByName(templates.Meter, "solaredge-nexis")
	require.NoError(t, err)

	_, param := tmpl.ParamByName("batterylinks")
	assert.Equal(t, []string{"1", "2", "3"}, param.Choice)

	for _, usage := range []string{"pv", "battery"} {
		for _, links := range []any{0, 2.5, 4, 5} {
			t.Run(fmt.Sprintf("%s/%v", usage, links), func(t *testing.T) {
				_, _, err := tmpl.RenderResult(templates.Meter, templates.RenderModeInstance, map[string]any{
					"usage": usage, "modbus": "tcpip", "host": "localhost", "batterylinks": links,
				})
				assert.ErrorContains(t, err, "batterylinks must be between 1 and 3")
			})
		}
	}

	for name, value := range map[string]any{"maxacpower": 6000, "watchdog": "60s"} {
		t.Run(name, func(t *testing.T) {
			_, _, err := tmpl.RenderResult(templates.Meter, templates.RenderModeInstance, map[string]any{
				"usage": "pv", "modbus": "tcpip", "host": "localhost", name: value,
			})
			assert.ErrorContains(t, err, "invalid key: "+name)
		})
	}
}
