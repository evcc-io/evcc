package meter

import (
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
	"github.com/stretchr/testify/require"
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

// TestBatterySocLimitsSunspec ensures that only a missing model counts as limit not supported
func TestBatterySocLimitsSunspec(t *testing.T) {
	slab, err := memory.NewSlabBuilder().AddModel(model124.ModelID).AddModel(model802.ModelID).Build()
	require.NoError(t, err)

	l, err := net.Listen("tcp", "localhost:0")
	require.NoError(t, err)
	defer l.Close()

	h := &sunspecHandler{slab: slab}
	srv, err := mbserver.New(h)
	require.NoError(t, err)
	require.NoError(t, srv.Start(l))
	defer func() { _ = srv.Stop() }()

	sunspec := func(value string) map[string]any {
		return map[string]any{"source": "sunspec", "uri": l.Addr().String(), "id": 1, "value": value}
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

			_, err = cc.LimitController(t.Context(), nil, nil)
			require.Error(t, err)
		}
	}
}
