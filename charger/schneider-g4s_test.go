package charger

import (
	"math"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/andig/mbserver"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/evcc-io/evcc/util/sponsor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// schneiderG4SHandler mocks the charger's holding registers
type schneiderG4SHandler struct {
	mbserver.RequestHandler
	mu    sync.Mutex
	regs  map[uint16]uint16
	reads map[uint16]int
}

func (h *schneiderG4SHandler) HandleHoldingRegisters(req *mbserver.HoldingRegistersRequest) ([]uint16, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if req.IsWrite {
		for i, v := range req.Args {
			h.regs[req.Addr+uint16(i)] = v
		}
		return req.Args, nil
	}

	h.reads[req.Addr]++

	res := make([]uint16, 0, req.Quantity)
	for i := range req.Quantity {
		res = append(res, h.regs[req.Addr+i])
	}
	return res, nil
}

func (h *schneiderG4SHandler) readCount() map[uint16]int {
	h.mu.Lock()
	defer h.mu.Unlock()

	res := h.reads
	h.reads = make(map[uint16]int)
	return res
}

func TestSchneiderG4S(t *testing.T) {
	subject := sponsor.Subject
	sponsor.Subject = "test"
	t.Cleanup(func() { sponsor.Subject = subject })

	h := &schneiderG4SHandler{
		RequestHandler: new(mbserver.DummyHandler),
		reads:          make(map[uint16]int),
		regs: map[uint16]uint16{
			schneiderG4SRegLifebit:          2, // heartbeat disabled
			schneiderG4SRegSetPoint:         16,
			schneiderG4SRegMinCurrent1p:     8,
			schneiderG4SRegMinCurrent3p:     14,
			schneiderG4SRegMaxCurrent:       32,
			schneiderG4SRegChargingTime + 1: 90,
			schneiderG4SRegEnergy + 1:       9688, // recorded from device
		},
	}

	float := func(reg uint16, f float32) {
		h.mu.Lock()
		defer h.mu.Unlock()

		u := math.Float32bits(f)
		h.regs[reg], h.regs[reg+1] = uint16(u>>16), uint16(u)
	}
	float(schneiderG4SRegPower, 11.04)
	for i := range uint16(3) {
		float(schneiderG4SRegCurrents+2*i, float32(14+i))
		float(schneiderG4SRegVoltages+2*i, float32(230+i))
	}
	float(schneiderG4SRegCurrents+4, float32(math.NaN()))

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	// not stopped: mbserver.Stop() races its accept goroutine
	srv, err := mbserver.New(h)
	require.NoError(t, err)
	require.NoError(t, srv.Start(l))

	c, err := NewSchneiderG4S(t.Context(), modbus.TcpSettings{URI: l.Addr().String(), ID: 255})
	require.NoError(t, err)
	wb := c.(*SchneiderG4S)
	h.readCount()

	power, err := wb.CurrentPower()
	require.NoError(t, err)
	assert.InDelta(t, 11040, power, 0.1)

	energy, err := wb.ChargedEnergy()
	require.NoError(t, err)
	assert.Equal(t, 9.688, energy)

	i1, i2, i3, err := wb.Currents()
	require.NoError(t, err)
	assert.Equal(t, []float64{14, 15, 0}, []float64{i1, i2, i3})

	u1, u2, u3, err := wb.Voltages()
	require.NoError(t, err)
	assert.Equal(t, []float64{230, 231, 232}, []float64{u1, u2, u3})

	assert.Equal(t, map[uint16]int{schneiderG4SRegMeter: 1}, h.readCount(), "single block read")

	for range 2 {
		minCurrent, maxCurrent, err := wb.GetMinMaxCurrent()
		require.NoError(t, err)
		assert.Equal(t, []float64{14, 32}, []float64{minCurrent, maxCurrent})
	}
	assert.Equal(t, map[uint16]int{schneiderG4SRegMinCurrent1p: 1, schneiderG4SRegMaxCurrent: 1}, h.readCount(), "cached limits")

	d, err := wb.ChargeDuration()
	require.NoError(t, err)
	assert.Equal(t, 90*time.Second, d)

	require.NoError(t, wb.MaxCurrent(10))
	current, err := wb.GetMaxCurrent()
	require.NoError(t, err)
	assert.Equal(t, 10.0, current)

	// bypass meter cache
	wb.meterG = func() ([]byte, error) {
		return wb.conn.ReadHoldingRegisters(schneiderG4SRegMeter, schneiderG4SMeterLength)
	}

	set := func(reg uint16, v1, v2, v3 float32) {
		float(reg, v1)
		float(reg+2, v2)
		float(reg+4, v3)
	}

	for _, tc := range []struct {
		name       string
		disconnect bool
		i1, i2, i3 float32
		u2, u3     float32
		min        float64
	}{
		{"three-phase", false, 16, 16, 16, 230, 230, 14},
		{"three-phase paused", false, 0.2, 0, 0, 230, 230, 14},
		{"single-phase", false, 16, 0, 0, 230, 230, 8},
		{"single-phase paused", false, 0.2, 0, 0, 230, 230, 8},
		{"disconnected", true, 0.2, 0, 0, 230, 230, 14},
		{"two-phase", false, 16, 16, 0, 230, 230, 14},
		{"single-phase installation", false, 0.2, 0, 0, 0, 0, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set(schneiderG4SRegCurrents, tc.i1, tc.i2, tc.i3)
			set(schneiderG4SRegVoltages, 230, tc.u2, tc.u3)

			if tc.disconnect {
				// register defaults to state A
				status, err := wb.Status()
				require.NoError(t, err)
				require.Equal(t, api.StatusA, status)
			}

			minCurrent, _, err := wb.GetMinMaxCurrent()
			require.NoError(t, err)
			assert.Equal(t, tc.min, minCurrent)
		})
	}
}
