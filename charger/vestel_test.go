package charger

import (
	"net"
	"sync"
	"testing"

	"github.com/andig/mbserver"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type vestelWrite struct {
	addr, value uint16
}

// vestelHandler mocks the register space
type vestelHandler struct {
	mbserver.RequestHandler
	input        map[uint16]uint16
	holding      map[uint16]uint16
	writes       []vestelWrite
	rejectPhases bool
}

func (h *vestelHandler) HandleInputRegisters(req *mbserver.InputRegistersRequest) ([]uint16, error) {
	res := make([]uint16, 0, req.Quantity)
	for i := range req.Quantity {
		res = append(res, h.input[req.Addr+i])
	}
	return res, nil
}

func (h *vestelHandler) HandleHoldingRegisters(req *mbserver.HoldingRegistersRequest) ([]uint16, error) {
	if !req.IsWrite {
		return []uint16{h.holding[req.Addr]}, nil
	}
	if h.rejectPhases && req.Addr == vestelRegPhasesSwitch {
		return nil, mbserver.ErrIllegalDataValue
	}
	h.writes = append(h.writes, vestelWrite{req.Addr, req.Args[0]})
	h.holding[req.Addr] = req.Args[0]
	return req.Args, nil
}

// shared mock server: mbserver.Stop() races its accept goroutine, so the server
// is started once and never stopped; handler state is reset per test
var (
	vestelOnce sync.Once
	vestelURI  string
	vestelSrvH = &vestelHandler{RequestHandler: new(mbserver.DummyHandler)}
)

func vestelTestCharger(t *testing.T) (*Vestel, *vestelHandler) {
	t.Helper()

	vestelOnce.Do(func() {
		l, err := net.Listen("tcp", "localhost:0")
		require.NoError(t, err)

		srv, err := mbserver.New(vestelSrvH)
		require.NoError(t, err)
		require.NoError(t, srv.Start(l))

		vestelURI = l.Addr().String()
	})

	vestelSrvH.input = make(map[uint16]uint16)
	vestelSrvH.holding = make(map[uint16]uint16)
	vestelSrvH.writes = nil
	vestelSrvH.rejectPhases = false

	conn, err := modbus.TcpSettings{URI: vestelURI, ID: 255}.Connection(t.Context())
	require.NoError(t, err)

	return &Vestel{
		Caps:    implement.New(),
		log:     util.NewLogger("foo"),
		conn:    conn,
		current: 6,
	}, vestelSrvH
}

func TestVestelConfirmsPhasesOnEnable(t *testing.T) {
	wb, h := vestelTestCharger(t)

	require.NoError(t, wb.phases1p3p(1))

	// soft reset re-initializes the register
	h.holding[vestelRegPhasesSwitch] = 1
	phases, err := wb.getPhases()
	require.NoError(t, err)
	assert.Equal(t, 3, phases)

	h.writes = nil
	require.NoError(t, wb.MaxCurrent(16))
	assert.Empty(t, h.writes, "current must not be released before enabling")

	require.NoError(t, wb.Enable(true))
	assert.Equal(t, []vestelWrite{{vestelRegPhasesSwitch, 1}, {vestelRegMaxCurrent, 16}}, h.writes)

	h.writes = nil
	require.NoError(t, wb.MaxCurrent(10))
	require.NoError(t, wb.Enable(false))
	assert.Equal(t, []vestelWrite{{vestelRegMaxCurrent, 10}, {vestelRegMaxCurrent, 0}}, h.writes)
}

func TestVestelEnableWithoutPhases(t *testing.T) {
	t.Run("unknown", func(t *testing.T) {
		wb, h := vestelTestCharger(t)
		require.NoError(t, wb.Enable(true))
		assert.Equal(t, []vestelWrite{{vestelRegMaxCurrent, 6}}, h.writes)
	})

	t.Run("rejected", func(t *testing.T) {
		wb, h := vestelTestCharger(t)
		wb.phases = 3
		h.rejectPhases = true
		require.NoError(t, wb.Enable(true))
		assert.Equal(t, []vestelWrite{{vestelRegMaxCurrent, 6}}, h.writes)
	})
}

func TestVestelMaxCurrentWhileCharging(t *testing.T) {
	// charging without a preceding enable, e.g. after restart
	wb, h := vestelTestCharger(t)
	h.input[vestelRegCableStatus] = 2
	h.input[vestelRegChargeStatus] = 1

	require.NoError(t, wb.MaxCurrent(10))
	assert.Equal(t, []vestelWrite{{vestelRegMaxCurrent, 10}}, h.writes)
}
