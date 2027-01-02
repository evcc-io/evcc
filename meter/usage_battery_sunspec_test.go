package meter

import (
	"bytes"
	"encoding/binary"
	"net"
	"sync/atomic"
	"testing"

	"github.com/andig/gosunspec/memory"
	"github.com/andig/gosunspec/models/model124"
	"github.com/andig/gosunspec/models/model802"
	"github.com/andig/mbserver"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/plugin"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// sunspecHandler serves a SunSpec device
type sunspecHandler struct {
	mbserver.DummyHandler
	slab []byte
	fail atomic.Bool
}

func (h *sunspecHandler) HandleHoldingRegisters(req *mbserver.HoldingRegistersRequest) ([]uint16, error) {
	off := (int(req.Addr) - 40000) * 2
	if h.fail.Load() || off < 0 || off+int(req.Quantity)*2 > len(h.slab) {
		return nil, mbserver.ErrIllegalDataAddress
	}
	res := make([]uint16, req.Quantity)
	for i := range res {
		res[i] = binary.BigEndian.Uint16(h.slab[off+2*i:])
	}
	return res, nil
}

// serveSunspec serves a device with models 124 and 802
func serveSunspec(t *testing.T) (*sunspecHandler, string) {
	t.Helper()

	slab, err := memory.NewSlabBuilder().AddModel(model124.ModelID).AddModel(model802.ModelID).Build()
	require.NoError(t, err)

	l, err := net.Listen("tcp", "localhost:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })

	h := &sunspecHandler{slab: slab}
	srv, err := mbserver.New(h)
	require.NoError(t, err)
	require.NoError(t, srv.Start(l))
	t.Cleanup(func() { _ = srv.Stop() })

	return h, l.Addr().String()
}

// TestBatterySocLimitsSunspec ensures that only a missing model counts as limit not supported
func TestBatterySocLimitsSunspec(t *testing.T) {
	h, addr := serveSunspec(t)

	sunspec := func(value string) map[string]any {
		return map[string]any{"source": "sunspec", "uri": addr, "id": 1, "value": value}
	}
	limit := func(value string) map[string]any {
		return map[string]any{"source": "default", "default": sunspec(value)}
	}

	// missing model, both read directly and as template default
	for _, get := range []func(string) map[string]any{sunspec, limit} {
		cc := batterySocLimitsCtx{MinSoc: get("704:WMaxLimPct"), MaxSoc: get("704:WMaxLimPct")}

		limits, err := cc.Decorator(t.Context())
		require.NoError(t, err)

		minSoc, maxSoc, err := limits()
		require.NoError(t, err)
		require.Equal(t, 0.0, minSoc)
		require.Equal(t, 100.0, maxSoc)

		var written float64
		ctrl, err := cc.LimitController(t.Context(), nil, func(soc float64) error {
			written = soc
			return nil
		})
		require.NoError(t, err)
		require.NoError(t, ctrl(api.BatteryCharge))
		require.Equal(t, 100.0, written)
	}

	// the model exists but can't be read
	h.fail.Store(true)

	for _, get := range []func(string) map[string]any{sunspec, limit} {
		for _, cc := range []batterySocLimitsCtx{
			{MinSoc: get("802:SoCMin")},
			{MaxSoc: get("802:SoCMax")},
		} {
			_, err := cc.Decorator(t.Context())
			require.Error(t, err)
			require.NotErrorIs(t, err, plugin.ErrNoValue)
		}
	}
}

// TestSunspecBatteryControlSocLimits ensures that battery control writes the configured
// limits or else the limits of the device, never the reserve it has written before
func TestSunspecBatteryControlSocLimits(t *testing.T) {
	for _, tc := range []struct {
		name           string
		minSoc, maxSoc int    // configured
		rsvMax         uint16 // SocRsvMax
		min, max       float64
	}{
		{"device", 0, 0, 90, 10, 90},
		{"zero reserve max", 0, 0, 0, 10, 95},
		{"configured", 20, 80, 90, 20, 80},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, addr := serveSunspec(t)

			off := bytes.Index(h.slab, []byte{0x03, 0x22, 0, 62}) + 4 // model 802, length 62
			require.Greater(t, off, 4)
			for reg, val := range map[int]uint16{
				5: 95, // SoCMax
				6: 10, // SoCMin
				7: tc.rsvMax,
				8: 30, // SoCRsvMin, the previous reserve
			} {
				binary.BigEndian.PutUint16(h.slab[off+2*reg:], val)
			}

			tmpl, err := templates.ByName(templates.Meter, "sunspec-battery-control")
			require.NoError(t, err)
			host, port, err := net.SplitHostPort(addr)
			require.NoError(t, err)
			b, _, err := tmpl.RenderResult(templates.Meter, templates.RenderModeInstance, map[string]any{
				"usage": "battery", "modbus": "tcpip", "host": host, "port": port, "id": 1,
				"minsoc": tc.minSoc, "maxsoc": tc.maxSoc,
			})
			require.NoError(t, err)

			var conf map[string]any
			require.NoError(t, yaml.Unmarshal(b, &conf))
			cc := batterySocLimitsCtx{MinSoc: conf["minsoc"], MaxSoc: conf["maxsoc"]}

			limits, err := cc.Decorator(t.Context())
			require.NoError(t, err)
			minSoc, maxSoc, err := limits()
			require.NoError(t, err)
			require.Equal(t, tc.min, minSoc)
			require.Equal(t, tc.max, maxSoc)

			var written float64
			ctrl, err := cc.LimitController(t.Context(), nil, func(soc float64) error {
				written = soc
				return nil
			})
			require.NoError(t, err)
			require.NoError(t, ctrl(api.BatteryNormal))
			require.Equal(t, tc.min, written)
			require.NoError(t, ctrl(api.BatteryCharge))
			require.Equal(t, tc.max, written)
		})
	}
}
