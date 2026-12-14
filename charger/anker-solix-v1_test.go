package charger

import (
	"context"
	"math"
	"net"
	"sync"
	"testing"

	"github.com/andig/mbserver"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type ankerWrite struct {
	addr  uint16
	value uint16
}

// ankerHandler mocks the charger's input and holding register space
type ankerHandler struct {
	mbserver.RequestHandler
	input   map[uint16]uint16
	holding map[uint16]uint16
	writes  []ankerWrite
}

func (h *ankerHandler) HandleInputRegisters(req *mbserver.InputRegistersRequest) ([]uint16, error) {
	res := make([]uint16, 0, req.Quantity)
	for i := range req.Quantity {
		v, ok := h.input[req.Addr+i]
		if !ok {
			return nil, mbserver.ErrIllegalDataAddress
		}
		res = append(res, v)
	}
	return res, nil
}

func (h *ankerHandler) HandleHoldingRegisters(req *mbserver.HoldingRegistersRequest) ([]uint16, error) {
	if req.IsWrite {
		for i, v := range req.Args {
			h.writes = append(h.writes, ankerWrite{req.Addr + uint16(i), v})
			h.holding[req.Addr+uint16(i)] = v
		}
		return req.Args, nil
	}

	res := make([]uint16, 0, req.Quantity)
	for i := range req.Quantity {
		res = append(res, h.holding[req.Addr+i])
	}
	return res, nil
}

// ankerInput returns the input registers read by Status and Enabled
func ankerInput(status, cp, pwm uint16) map[uint16]uint16 {
	return map[uint16]uint16{
		ankerSolixV1RegStatus:  status,
		ankerSolixV1RegCPState: cp,
		ankerSolixV1RegPWM:     pwm,
	}
}

// shared mock server: mbserver.Stop() races its accept goroutine, so the server
// is started once and never stopped; handler state is reset per test
var (
	ankerOnce sync.Once
	ankerURI  string
	ankerSrvH = &ankerHandler{RequestHandler: new(mbserver.DummyHandler)}
)

// ankerTestCharger connects a charger to the shared mock Modbus server
func ankerTestCharger(t *testing.T, input map[uint16]uint16, maxCurrent uint16) (*AnkerSolixV1, *ankerHandler) {
	t.Helper()

	ankerOnce.Do(func() {
		l, err := net.Listen("tcp", "localhost:0")
		require.NoError(t, err)

		srv, err := mbserver.New(ankerSrvH)
		require.NoError(t, err)
		require.NoError(t, srv.Start(l))

		ankerURI = l.Addr().String()
	})

	ankerSrvH.input = input
	ankerSrvH.holding = map[uint16]uint16{ankerSolixV1RegMaxCurrent: maxCurrent}
	ankerSrvH.writes = nil

	conn, err := modbus.NewConnection(context.Background(), ankerURI, "", "", 0, modbus.Tcp, 1)
	require.NoError(t, err)

	return &AnkerSolixV1{log: util.NewLogger("test"), conn: conn, curr: 80}, ankerSrvH
}

func TestAnkerSolixV1Status(t *testing.T) {
	tc := []struct {
		cp     uint16
		status api.ChargeStatus
		err    bool
	}{
		{0, api.StatusA, false},
		{3, api.StatusB, false},
		{4, api.StatusB, false},
		{5, api.StatusB, false}, // C1 without PWM
		{6, api.StatusC, false},
		{8, api.StatusB, false}, // D1 without PWM
		{9, api.StatusC, false},
		{7, api.StatusNone, true},
		{10, api.StatusNone, true},
		{11, api.StatusNone, true},
	}

	for _, tc := range tc {
		wb, _ := ankerTestCharger(t, ankerInput(0, tc.cp, 0), 0)

		status, err := wb.Status()
		assert.Equal(t, tc.err, err != nil, "cp %d", tc.cp)
		assert.Equal(t, tc.status, status, "cp %d", tc.cp)
	}
}

func TestAnkerSolixV1Enabled(t *testing.T) {
	tc := []struct {
		name       string
		status     uint16
		maxCurrent uint16
		pwm        uint16
		enabled    bool
	}{
		{"idle", 0, 160, 0, false},
		{"preparing waits for start", ankerSolixV1StatusPreparing, 160, 0, false},
		{"completed waits for start", ankerSolixV1StatusCompleted, 160, 0, false},
		{"charging", ankerSolixV1StatusCharging, 60, 1, true},
		{"paused by zero current", ankerSolixV1StatusChargerPaused, 0, 0, false},
		{"pwm still on after zero current", ankerSolixV1StatusCharging, 0, 1, true},
		{"vehicle paused", ankerSolixV1StatusVehiclePaused, 160, 1, true},
	}

	for _, tc := range tc {
		wb, _ := ankerTestCharger(t, ankerInput(tc.status, 0, tc.pwm), tc.maxCurrent)

		enabled, err := wb.Enabled()
		require.NoError(t, err, tc.name)
		assert.Equal(t, tc.enabled, enabled, tc.name)
	}
}

func TestAnkerSolixV1Enable(t *testing.T) {
	tc := []struct {
		name   string
		status uint16
		start  bool
	}{
		{"preparing", ankerSolixV1StatusPreparing, true},
		{"completed", ankerSolixV1StatusCompleted, true},
		{"charger paused", ankerSolixV1StatusChargerPaused, false},
		{"vehicle paused", ankerSolixV1StatusVehiclePaused, false},
		{"charging", ankerSolixV1StatusCharging, false},
	}

	for _, tc := range tc {
		wb, h := ankerTestCharger(t, ankerInput(tc.status, 0, 0), 0)

		require.NoError(t, wb.Enable(true), tc.name)

		expect := []ankerWrite{{ankerSolixV1RegMaxCurrent, 80}}
		if tc.start {
			expect = append(expect, ankerWrite{ankerSolixV1RegCommand, ankerSolixV1CmdStart})
		}
		assert.Equal(t, expect, h.writes, tc.name)
	}
}

func TestAnkerSolixV1Disable(t *testing.T) {
	wb, h := ankerTestCharger(t, ankerInput(ankerSolixV1StatusCharging, 6, 1), 80)

	require.NoError(t, wb.Enable(false))

	// pausing must not send a stop command, which would end the session
	assert.Equal(t, []ankerWrite{{ankerSolixV1RegMaxCurrent, 0}}, h.writes)
}

func TestAnkerSolixV1EnableStatusError(t *testing.T) {
	wb, h := ankerTestCharger(t, map[uint16]uint16{}, 0)

	assert.Error(t, wb.Enable(true))
	assert.Empty(t, h.writes)
}

func TestAnkerSolixV1MaxCurrent(t *testing.T) {
	wb, h := ankerTestCharger(t, ankerInput(ankerSolixV1StatusCharging, 6, 1), 160)

	require.NoError(t, wb.MaxCurrentMillis(8.5))
	assert.Equal(t, []ankerWrite{{ankerSolixV1RegMaxCurrent, 85}}, h.writes)

	current, err := wb.GetMaxCurrent()
	require.NoError(t, err)
	assert.Equal(t, 8.5, current)
}

func TestAnkerSolixV1InvalidCurrent(t *testing.T) {
	wb := new(AnkerSolixV1)

	for _, current := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 5.9, 6553.6} {
		assert.Error(t, wb.MaxCurrentMillis(current), current)
	}
}
