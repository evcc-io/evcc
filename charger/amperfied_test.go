package charger

import (
	"context"
	"net"
	"sync"
	"testing"

	"github.com/andig/mbserver"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ampHandler mocks the Amperfied register space, writes update the holding registers
type ampHandler struct {
	mbserver.RequestHandler
	mu      sync.Mutex
	input   map[uint16]uint16
	holding map[uint16]uint16
	writes  map[uint16][]uint16
}

func (h *ampHandler) HandleInputRegisters(req *mbserver.InputRegistersRequest) ([]uint16, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.read(h.input, req.Addr, req.Quantity)
}

func (h *ampHandler) HandleHoldingRegisters(req *mbserver.HoldingRegistersRequest) ([]uint16, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if !req.IsWrite {
		return h.read(h.holding, req.Addr, req.Quantity)
	}

	for i, v := range req.Args {
		h.holding[req.Addr+uint16(i)] = v
		h.writes[req.Addr+uint16(i)] = append(h.writes[req.Addr+uint16(i)], v)
	}
	return req.Args, nil
}

func (h *ampHandler) read(regs map[uint16]uint16, addr, qty uint16) ([]uint16, error) {
	res := make([]uint16, 0, qty)
	for i := range qty {
		v, ok := regs[addr+i]
		if !ok {
			return nil, mbserver.ErrIllegalDataAddress
		}
		res = append(res, v)
	}
	return res, nil
}

func (h *ampHandler) setInput(reg, val uint16) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.input[reg] = val
}

func (h *ampHandler) written(reg uint16) []uint16 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.writes[reg]
}

// shared mock server, mbserver.Stop() races its accept goroutine
var (
	ampOnce sync.Once
	ampURI  string
	ampSrvH = &ampHandler{RequestHandler: new(mbserver.DummyHandler)}
)

// ampTestCharger connects a charger in the given charging state with the given amps config
func ampTestCharger(t *testing.T, state, amps, phases uint16) (*Amperfied, *ampHandler) {
	t.Helper()

	ampOnce.Do(func() {
		l, err := net.Listen("tcp", "localhost:0")
		require.NoError(t, err)

		srv, err := mbserver.New(ampSrvH)
		require.NoError(t, err)
		require.NoError(t, srv.Start(l))

		ampURI = l.Addr().String()
	})

	ampSrvH.mu.Lock()
	ampSrvH.input = map[uint16]uint16{
		ampRegChargingState:    state,
		ampRegPhaseSwitchState: phases,
	}
	ampSrvH.holding = map[uint16]uint16{
		ampRegRemoteLock:          1,
		ampRegAmpsConfig:          amps,
		ampRegPhaseSwitchControl:  phases,
		ampRegPhaseSwitchDuration: 90,
	}
	ampSrvH.writes = make(map[uint16][]uint16)
	ampSrvH.mu.Unlock()

	conn, err := modbus.NewConnection(context.Background(), ampURI, "", "", 0, modbus.Tcp, 1)
	require.NoError(t, err)

	wb := &Amperfied{
		log:     util.NewLogger("test"),
		conn:    conn,
		current: 60,
		phases:  int(phases),
	}

	return wb, ampSrvH
}

func TestAmperfiedPhasesWhileCharging(t *testing.T) {
	wb, h := ampTestCharger(t, 7, 60, 3)

	require.NoError(t, wb.phases1p3p(1))
	assert.Equal(t, []uint16{1}, h.written(ampRegPhaseSwitchControl))

	// charger still reports the previous phases before it starts switching
	phases, err := wb.getPhases()
	require.NoError(t, err)
	assert.Equal(t, 1, phases)
}

func TestAmperfiedPhasesDeferredUntilEnabled(t *testing.T) {
	wb, h := ampTestCharger(t, 5, 0, 3)

	require.NoError(t, wb.phases1p3p(1))
	assert.Empty(t, h.written(ampRegPhaseSwitchControl))

	phases, err := wb.getPhases()
	require.NoError(t, err)
	assert.Equal(t, 1, phases)

	require.NoError(t, wb.Enable(true))
	assert.Equal(t, []uint16{60}, h.written(ampRegAmpsConfig))
	assert.Equal(t, []uint16{1}, h.written(ampRegPhaseSwitchControl))
}

func TestAmperfiedPhasesDeferredUntilConnected(t *testing.T) {
	wb, h := ampTestCharger(t, 2, 60, 3)

	require.NoError(t, wb.phases1p3p(1))
	assert.Empty(t, h.written(ampRegPhaseSwitchControl))

	h.setInput(ampRegChargingState, 5)

	phases, err := wb.getPhases()
	require.NoError(t, err)
	assert.Equal(t, 1, phases)
	assert.Equal(t, []uint16{1}, h.written(ampRegPhaseSwitchControl))
}

func TestAmperfiedPhasesDeferredAlreadyApplied(t *testing.T) {
	wb, h := ampTestCharger(t, 5, 0, 3)

	require.NoError(t, wb.phases1p3p(1))
	require.NoError(t, wb.phases1p3p(3))

	require.NoError(t, wb.Enable(true))
	assert.Empty(t, h.written(ampRegPhaseSwitchControl))

	phases, err := wb.getPhases()
	require.NoError(t, err)
	assert.Equal(t, 3, phases)
}

func TestAmperfiedWakeUp(t *testing.T) {
	wb, h := ampTestCharger(t, 7, 60, 3)

	require.NoError(t, wb.WakeUp())
	assert.Equal(t, []uint16{0, 1}, h.written(ampRegRemoteLock))
}

func TestAmperfiedWakeUpSkippedDuringPhaseSwitch(t *testing.T) {
	wb, h := ampTestCharger(t, 7, 60, 3)

	require.NoError(t, wb.phases1p3p(1))
	require.NoError(t, wb.WakeUp())
	assert.Empty(t, h.written(ampRegRemoteLock))

	// charger executes the switch after the commanded window
	wb.switchDuration = 0
	h.setInput(ampRegPhaseSwitchState, 0)
	require.NoError(t, wb.WakeUp())
	assert.Empty(t, h.written(ampRegRemoteLock))

	h.setInput(ampRegPhaseSwitchState, 1)
	require.NoError(t, wb.WakeUp())
	assert.Equal(t, []uint16{0, 1}, h.written(ampRegRemoteLock))
}

func TestAmperfiedPhasesIgnoredWhileNotCharging(t *testing.T) {
	wb, h := ampTestCharger(t, 5, 60, 3)

	require.NoError(t, wb.phases1p3p(1))
	assert.Equal(t, []uint16{1}, h.written(ampRegPhaseSwitchControl))

	// charger did not switch, neither report a mismatch nor repeat the command
	wb.switchDuration = 0
	for range 2 {
		phases, err := wb.getPhases()
		require.NoError(t, err)
		assert.Equal(t, 1, phases)
	}
	assert.Equal(t, []uint16{1}, h.written(ampRegPhaseSwitchControl))

	// vehicle may be asleep
	require.NoError(t, wb.WakeUp())
	assert.Equal(t, []uint16{0, 1}, h.written(ampRegRemoteLock))

	// charger executes the previous command by itself
	h.setInput(ampRegChargingState, 7)
	h.setInput(ampRegPhaseSwitchState, 0)
	phases, err := wb.getPhases()
	require.NoError(t, err)
	assert.Equal(t, 1, phases)
	assert.Equal(t, []uint16{1}, h.written(ampRegPhaseSwitchControl))

	// repeat once charging
	h.setInput(ampRegPhaseSwitchState, 3)
	phases, err = wb.getPhases()
	require.NoError(t, err)
	assert.Equal(t, 1, phases)
	assert.Equal(t, []uint16{1, 1}, h.written(ampRegPhaseSwitchControl))

	// charger confirms the switch
	wb.switchDuration = 0
	h.setInput(ampRegPhaseSwitchState, 1)
	phases, err = wb.getPhases()
	require.NoError(t, err)
	assert.Equal(t, 1, phases)
	assert.False(t, wb.switchPending)
}

func TestAmperfiedPhasesIgnoredWhileCharging(t *testing.T) {
	wb, h := ampTestCharger(t, 7, 60, 3)

	require.NoError(t, wb.phases1p3p(1))

	// not repeated within the phase-switch duration
	phases, err := wb.getPhases()
	require.NoError(t, err)
	assert.Equal(t, 1, phases)
	assert.Equal(t, []uint16{1}, h.written(ampRegPhaseSwitchControl))

	for i := 2; i <= ampPhaseSwitchAttempts; i++ {
		wb.switchDuration = 0
		phases, err := wb.getPhases()
		require.NoError(t, err)
		assert.Equal(t, 1, phases)
		assert.Len(t, h.written(ampRegPhaseSwitchControl), i)
	}

	// actual phases are reported once attempts are exhausted
	wb.switchDuration = 0
	phases, err = wb.getPhases()
	require.NoError(t, err)
	assert.Equal(t, 3, phases)
	assert.Len(t, h.written(ampRegPhaseSwitchControl), ampPhaseSwitchAttempts)
}

func TestAmperfiedPhasesChangedDuringSwitch(t *testing.T) {
	wb, h := ampTestCharger(t, 5, 60, 3)

	// latched command must be overridden although the charger still reports 3p
	require.NoError(t, wb.phases1p3p(1))
	require.NoError(t, wb.phases1p3p(3))
	assert.Equal(t, []uint16{1, 3}, h.written(ampRegPhaseSwitchControl))
}

func TestAmperfiedPhasesIgnoredRetryOnEnable(t *testing.T) {
	wb, h := ampTestCharger(t, 5, 60, 3)

	require.NoError(t, wb.phases1p3p(1))
	wb.switchDuration = 0
	_, err := wb.getPhases()
	require.NoError(t, err)

	require.NoError(t, wb.Enable(false))
	require.NoError(t, wb.Enable(true))
	assert.Equal(t, []uint16{1, 1}, h.written(ampRegPhaseSwitchControl))
}

func TestAmperfiedPhasesChangedByCharger(t *testing.T) {
	wb, h := ampTestCharger(t, 5, 60, 3)

	require.NoError(t, wb.phases1p3p(1))
	wb.switchDuration = 0

	// confirmed switch
	h.setInput(ampRegPhaseSwitchState, 1)
	phases, err := wb.getPhases()
	require.NoError(t, err)
	assert.Equal(t, 1, phases)

	h.setInput(ampRegPhaseSwitchState, 3)
	phases, err = wb.getPhases()
	require.NoError(t, err)
	assert.Equal(t, 3, phases)
}
