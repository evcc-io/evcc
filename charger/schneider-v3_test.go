package charger

import (
	"net"
	"sync"
	"testing"
	"time"

	"github.com/andig/mbserver"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/evcc-io/evcc/util/sponsor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// schneiderHandler mocks EVlink Pro (holding registers) or Charge Pro (input registers, write multiple)
type schneiderHandler struct {
	mbserver.RequestHandler
	mu        sync.Mutex
	chargePro bool
	regs      map[uint16]uint16
}

func (h *schneiderHandler) reset(chargePro bool, regs map[uint16]uint16) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.chargePro = chargePro
	h.regs = regs
}

func (h *schneiderHandler) isChargePro() bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.chargePro
}

func (h *schneiderHandler) read(addr, quantity uint16) []uint16 {
	h.mu.Lock()
	defer h.mu.Unlock()

	res := make([]uint16, 0, quantity)
	for i := range quantity {
		res = append(res, h.regs[addr+i])
	}
	return res
}

func (h *schneiderHandler) set(addr uint16, values ...uint16) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for i, v := range values {
		h.regs[addr+uint16(i)] = v
	}
}

func (h *schneiderHandler) HandleInputRegisters(req *mbserver.InputRegistersRequest) ([]uint16, error) {
	if !h.isChargePro() {
		return nil, mbserver.ErrIllegalDataAddress
	}
	return h.read(req.Addr, req.Quantity), nil
}

func (h *schneiderHandler) HandleHoldingRegisters(req *mbserver.HoldingRegistersRequest) ([]uint16, error) {
	if h.isChargePro() != (req.IsWrite && req.WriteFuncCode == 16) {
		return nil, mbserver.ErrIllegalDataAddress
	}
	if req.IsWrite {
		h.set(req.Addr, req.Args...)
		return req.Args, nil
	}
	return h.read(req.Addr, req.Quantity), nil
}

// shared mock server: mbserver.Stop() races its accept goroutine, so the server
// is started once and never stopped; handler state is reset per test
var (
	schneiderOnce sync.Once
	schneiderURI  string
	schneiderSrvH = &schneiderHandler{RequestHandler: new(mbserver.DummyHandler)}
)

func schneiderTestCharger(t *testing.T, chargePro bool, setpoint uint16) (*Schneider, *schneiderHandler) {
	t.Helper()

	subject := sponsor.Subject
	sponsor.Subject = "test"
	t.Cleanup(func() { sponsor.Subject = subject })

	schneiderOnce.Do(func() {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)

		srv, err := mbserver.New(schneiderSrvH)
		require.NoError(t, err)
		require.NoError(t, srv.Start(l))

		schneiderURI = l.Addr().String()
	})

	// lifebit 2: heartbeat disabled
	schneiderSrvH.reset(chargePro, map[uint16]uint16{schneiderRegSetPoint: setpoint, schneiderRegLifebit: 2})

	c, err := NewSchneiderV3(t.Context(), modbus.TcpSettings{URI: schneiderURI, ID: 255})
	require.NoError(t, err)

	return c.(*Schneider), schneiderSrvH
}

func TestSchneiderV3Setpoint(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		chargePro                  bool
		setpoint, current, restore uint16
	}{
		{"pro", false, 16, 16, 16},
		{"pro disabled", false, 0, 0, 6},
		{"pro undefined", false, 99, 32, 6},
		{"charge pro", true, 16, 16, 16},
		{"charge pro undefined", true, 99, 32, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wb, h := schneiderTestCharger(t, tc.chargePro, tc.setpoint)

			current, err := wb.GetMaxCurrent()
			require.NoError(t, err)
			assert.Equal(t, float64(tc.current), current)

			require.NoError(t, wb.Enable(true))
			assert.Equal(t, tc.restore, h.read(schneiderRegSetPoint, 1)[0])

			require.NoError(t, wb.MaxCurrent(10))
			current, err = wb.GetMaxCurrent()
			require.NoError(t, err)
			assert.Equal(t, 10.0, current)
		})
	}
}

func TestSchneiderV3Decode(t *testing.T) {
	wb, h := schneiderTestCharger(t, false, 16)

	// recorded from EVlink Pro AC
	h.set(schneiderRegPower, 0xd35a, 0x4118)
	h.set(schneiderRegSessionChargingTime, 0x0ff6, 0)

	power, err := wb.CurrentPower()
	require.NoError(t, err)
	assert.InDelta(t, 9552, power, 1)

	d, err := wb.ChargeDuration()
	require.NoError(t, err)
	assert.Equal(t, 4086*time.Second, d)

	// session exceeding 16 bit
	h.set(schneiderRegSessionChargingTime, 0x0001, 0x0001)
	d, err = wb.ChargeDuration()
	require.NoError(t, err)
	assert.Equal(t, 65537*time.Second, d)

	// unavailable registers are read as 0xFFFF
	h.set(schneiderRegPower, 0xffff, 0xffff)
	power, err = wb.CurrentPower()
	require.NoError(t, err)
	assert.Zero(t, power)
}
