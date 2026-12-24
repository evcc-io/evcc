package charger

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/andig/mbserver"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/wrapper"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/modbus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type timxonWrite struct {
	addr uint16
	args []uint16
}

type timxonHandler struct {
	mbserver.RequestHandler
	mu       sync.Mutex
	regs     map[uint16]uint16
	writes   []timxonWrite
	reads    []uint16
	writeErr error
}

func (h *timxonHandler) HandleHoldingRegisters(req *mbserver.HoldingRegistersRequest) ([]uint16, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if req.IsWrite {
		if h.writeErr != nil {
			return nil, h.writeErr
		}
		h.writes = append(h.writes, timxonWrite{req.Addr, req.Args})
		for i, value := range req.Args {
			h.regs[req.Addr+uint16(i)] = value
		}
		return req.Args, nil
	}

	h.reads = append(h.reads, req.Addr)
	res := make([]uint16, req.Quantity)
	for i := range req.Quantity {
		value, ok := h.regs[req.Addr+i]
		if !ok {
			return nil, mbserver.ErrIllegalDataAddress
		}
		res[i] = value
	}
	return res, nil
}

func (h *timxonHandler) setRegister(reg, value uint16) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.regs[reg] = value
}

func (h *timxonHandler) deleteRegister(reg uint16) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.regs, reg)
}

func (h *timxonHandler) written() []timxonWrite {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]timxonWrite(nil), h.writes...)
}

func (h *timxonHandler) setWriteError(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.writeErr = err
}

var (
	timxonOnce sync.Once
	timxonURI  string
	timxonSrvH = &timxonHandler{RequestHandler: new(mbserver.DummyHandler)}
)

func timxonTestCharger(t *testing.T, connector int, current uint16) (*Timxon, *timxonHandler) {
	t.Helper()

	timxonOnce.Do(func() {
		listener, err := net.Listen("tcp", "localhost:0")
		require.NoError(t, err)

		server, err := mbserver.New(timxonSrvH)
		require.NoError(t, err)
		require.NoError(t, server.Start(listener))

		timxonURI = listener.Addr().String()
	})

	timxonSrvH.mu.Lock()
	timxonSrvH.regs = map[uint16]uint16{
		timxonRegCurrentLimit + uint16(connector-1): current,
	}
	timxonSrvH.writes = nil
	timxonSrvH.writeErr = nil
	timxonSrvH.reads = nil
	timxonSrvH.mu.Unlock()

	conn, err := modbus.NewConnection(context.Background(), timxonURI, "", "", 0, modbus.Tcp, 1)
	require.NoError(t, err)

	base := uint16(timxonCon1Base)
	if connector == 2 {
		base = timxonCon2Base
	}

	return &Timxon{
		conn:      conn,
		base:      base,
		connector: connector,
		current:   timxonMinCurrent,
	}, timxonSrvH
}

func TestTimxonEnabled(t *testing.T) {
	wb, h := timxonTestCharger(t, 1, 16)

	enabled, err := wb.Enabled()
	require.NoError(t, err)
	assert.True(t, enabled)
	assert.Equal(t, uint16(16), wb.current)

	h.setRegister(timxonRegCurrentLimit, 0)
	enabled, err = wb.Enabled()
	require.NoError(t, err)
	assert.False(t, enabled)
	assert.Equal(t, uint16(16), wb.current)

	h.setRegister(timxonRegCurrentLimit, timxonMinCurrent-1)
	enabled, err = wb.Enabled()
	require.NoError(t, err)
	assert.False(t, enabled)
	assert.Equal(t, uint16(16), wb.current)
}

func TestTimxonEnable(t *testing.T) {
	wb, h := timxonTestCharger(t, 1, 16)
	wb.current = 16

	require.NoError(t, wb.Enable(false))
	require.NoError(t, wb.Enable(true))

	require.Len(t, h.written(), 2)
	assert.Equal(t, timxonWrite{timxonRegCurrentLimit, []uint16{0}}, h.written()[0])
	assert.Equal(t, timxonWrite{timxonRegCurrentLimit, []uint16{16}}, h.written()[1])
}

func TestTimxonEnableConnector2(t *testing.T) {
	wb, h := timxonTestCharger(t, 2, 16)

	require.NoError(t, wb.Enable(false))

	require.Len(t, h.written(), 1)
	assert.Equal(t, timxonWrite{timxonRegCurrentLimit + 1, []uint16{0}}, h.written()[0])
}

func TestTimxonMaxCurrent(t *testing.T) {
	wb, h := timxonTestCharger(t, 1, 6)

	require.NoError(t, wb.MaxCurrent(32))
	assert.Equal(t, uint16(32), wb.current)
	require.Len(t, h.written(), 1)
	assert.Equal(t, timxonWrite{timxonRegCurrentLimit, []uint16{32}}, h.written()[0])

	for _, current := range []int64{-1, 0, 5} {
		assert.Error(t, wb.MaxCurrent(current))
	}
	assert.Len(t, h.written(), 1)
}

func TestTimxonMaxCurrentWhileDisabled(t *testing.T) {
	for _, connector := range []int{1, 2} {
		t.Run(strconv.Itoa(connector), func(t *testing.T) {
			wb, h := timxonTestCharger(t, connector, 0)
			reg := uint16(0x0032 + connector - 1)
			h.setRegister(reg, 0)

			require.NoError(t, wb.MaxCurrent(16))
			assert.Empty(t, h.written())
			actual, err := wb.GetMaxCurrent()
			require.NoError(t, err)
			assert.Zero(t, actual)
			enabled, err := wb.Enabled()
			require.NoError(t, err)
			assert.False(t, enabled)

			h.setWriteError(mbserver.ErrIllegalDataAddress)
			require.Error(t, wb.Enable(true))
			assert.Empty(t, h.written())
			enabled, err = wb.Enabled()
			require.NoError(t, err)
			assert.False(t, enabled)

			h.setWriteError(nil)
			require.NoError(t, wb.Enable(true))
			assert.Equal(t, []timxonWrite{{reg, []uint16{16}}}, h.written())
			require.NoError(t, wb.Enable(false))
			require.NoError(t, wb.MaxCurrent(10))
			assert.Len(t, h.written(), 2)
			require.NoError(t, wb.Enable(true))
			assert.Equal(t, []timxonWrite{
				{reg, []uint16{16}},
				{reg, []uint16{0}},
				{reg, []uint16{10}},
			}, h.written())
		})
	}
}

func TestTimxonStatus(t *testing.T) {
	tests := []struct {
		state  uint16
		status api.ChargeStatus
	}{
		{0, api.StatusA},
		{1, api.StatusB},
		{2, api.StatusC},
		{3, api.StatusB},
		{4, api.StatusB},
		{5, api.StatusB},
		{6, api.StatusB},
		{7, api.StatusA},
	}

	for _, connector := range []int{1, 2} {
		t.Run(strconv.Itoa(connector), func(t *testing.T) {
			wb, h := timxonTestCharger(t, connector, 16)
			h.setRegister(0x0021, 2)
			h.setRegister(0x0022, 2)
			h.setRegister(0x0023, 2)
			for _, tt := range tests {
				h.setRegister(0x0022+uint16(connector-1), tt.state)
				status, err := wb.Status()
				require.NoError(t, err)
				assert.Equal(t, tt.status, status, "TMX connector %d state %d", connector, tt.state)
			}
		})
	}
}

func TestTimxonFaulted(t *testing.T) {
	for _, tt := range []struct {
		connector int
		want      string
	}{
		{1, "0x8000"},
		{2, "0x0800"},
	} {
		t.Run(strconv.Itoa(tt.connector), func(t *testing.T) {
			wb, h := timxonTestCharger(t, tt.connector, 16)
			h.setRegister(0x0022+uint16(tt.connector-1), 8)
			h.setRegister(0x0026, 0x8000)
			h.setRegister(0x0027, 0x0800)
			status, err := wb.Status()
			assert.Equal(t, api.StatusNone, status)
			assert.ErrorContains(t, err, tt.want)
		})
	}
}

func TestTimxonFaultCodeReadError(t *testing.T) {
	wb, h := timxonTestCharger(t, 1, 16)
	h.setRegister(0x0022, 8)
	status, err := wb.Status()
	assert.Equal(t, api.StatusNone, status)
	require.ErrorContains(t, err, "0x0026")
	assert.NotNil(t, errors.Unwrap(err))
}

func TestTimxonStatusInvalid(t *testing.T) {
	wb, h := timxonTestCharger(t, 1, 16)
	h.setRegister(timxonRegConnectorState, 9)

	status, err := wb.Status()
	assert.Equal(t, api.StatusNone, status)
	assert.EqualError(t, err, "invalid status: 9")
}

func TestTimxonProtocolConnector2Registers(t *testing.T) {
	wb, h := timxonTestCharger(t, 2, 16)
	h.setRegister(0x0022, 0)
	h.setRegister(0x0023, 1)
	h.setRegister(0x0025, 1)
	h.setRegister(0x0027, 0x0800)
	h.setRegister(0x002E, 1)
	h.setRegister(0x0033, 12)
	setTimxonString(h, 0x00DD, 16, "CARD2")

	status, err := wb.Status()
	require.NoError(t, err)
	assert.Equal(t, api.StatusB, status)
	cable, err := wb.readCableState()
	require.NoError(t, err)
	assert.Equal(t, uint16(1), cable)
	code, err := wb.readErrorCode()
	require.NoError(t, err)
	assert.Equal(t, uint16(0x0800), code)
	current, err := wb.GetMaxCurrent()
	require.NoError(t, err)
	assert.Equal(t, float64(12), current)
	uid, err := wb.Identify()
	require.NoError(t, err)
	assert.Empty(t, uid)
	reason, err := wb.StatusReason()
	require.NoError(t, err)
	assert.Equal(t, api.ReasonUnknown, reason)

	require.NoError(t, wb.MaxCurrent(10))
	require.NoError(t, wb.Enable(false))
	require.NoError(t, wb.Enable(true))
	assert.Equal(t, []timxonWrite{
		{0x0033, []uint16{10}},
		{0x0033, []uint16{0}},
		{0x0033, []uint16{10}},
	}, h.written())

	// Preserve invalid high-byte values instead of truncating them to a valid state.
	h.setRegister(0x0023, 0x0101)
	_, err = wb.Status()
	assert.EqualError(t, err, "invalid status: 257")
}

func TestTimxonStatusReadError(t *testing.T) {
	wb, _ := timxonTestCharger(t, 1, 16)
	timxonSrvH.deleteRegister(timxonRegConnectorState)

	status, err := wb.Status()
	assert.Equal(t, api.StatusNone, status)
	assert.Error(t, err)
}

func TestTimxonStatusReasonWaitingForRFID(t *testing.T) {
	wb, h := timxonTestCharger(t, 1, 16)
	h.setRegister(timxonRegChargeMode, 2)
	h.setRegister(timxonRegConnectorState, 1)

	reason, err := wb.StatusReason()
	require.NoError(t, err)
	assert.Equal(t, api.ReasonWaitingForAuthorization, reason)
}

func TestTimxonStatusReason(t *testing.T) {
	tests := []struct {
		name  string
		mode  uint16
		state uint16
		uid   string
		want  api.Reason
	}{
		{name: "non-RFID mode", mode: 1, state: 1, want: api.ReasonUnknown},
		{name: "RFID, not preparing", mode: 2, state: 2, want: api.ReasonUnknown},
		{name: "RFID with previous UID", mode: 2, state: 1, uid: "A1B2C3D4", want: api.ReasonWaitingForAuthorization},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wb, h := timxonTestCharger(t, 1, 16)
			h.setRegister(timxonRegChargeMode, tt.mode)
			h.setRegister(timxonRegConnectorState, tt.state)
			setTimxonString(h, wb.base+timxonRegConUID, 16, tt.uid)

			reason, err := wb.StatusReason()
			require.NoError(t, err)
			assert.Equal(t, tt.want, reason)
		})
	}
}

func TestTimxonStatusReasonReadErrors(t *testing.T) {
	t.Run("charge mode", func(t *testing.T) {
		wb, _ := timxonTestCharger(t, 1, 16)
		timxonSrvH.deleteRegister(timxonRegChargeMode)

		reason, err := wb.StatusReason()
		assert.Equal(t, api.ReasonUnknown, reason)
		assert.Error(t, err)
	})

	t.Run("connector state", func(t *testing.T) {
		wb, h := timxonTestCharger(t, 1, 16)
		h.setRegister(timxonRegChargeMode, 2)

		reason, err := wb.StatusReason()
		assert.Equal(t, api.ReasonUnknown, reason)
		assert.Error(t, err)
	})
}

func TestTimxonMeter(t *testing.T) {
	wb, h := timxonTestCharger(t, 1, 16)
	base := wb.base

	for i, value := range []uint16{123, 234, 0} {
		h.setRegister(base+timxonRegConCurrents+uint16(i), value)
	}
	for i, value := range []uint16{2301, 2312, 2323} {
		h.setRegister(base+timxonRegConVoltages+uint16(i), value)
	}
	for i, value := range []uint32{1234, 2345, 3456} {
		setTimxonUint32(h, base+timxonRegConPowers+uint16(i*2), value)
	}
	setTimxonUint32(h, base+timxonRegConPower, 12345)
	setTimxonUint32(h, base+timxonRegConEnergy, 12345)
	h.setRegister(base+timxonRegConChargedEnergy, 321)
	setTimxonUint32(h, base+timxonRegConChargeDuration, 3605)
	h.setRegister(0x0022, 2)
	setTimxonString(h, base+timxonRegConUID, 16, "A1B2C3D4")

	power, err := wb.CurrentPower()
	require.NoError(t, err)
	assert.Equal(t, float64(12345), power)

	energy, err := wb.TotalEnergy()
	require.NoError(t, err)
	assert.Equal(t, 1234.5, energy)

	energy, err = wb.chargedEnergy()
	require.NoError(t, err)
	assert.Equal(t, 32.1, energy)

	l1, l2, l3, err := wb.Currents()
	require.NoError(t, err)
	assert.Equal(t, [3]float64{12.3, 23.4, 0}, [3]float64{l1, l2, l3})

	l1, l2, l3, err = wb.Voltages()
	require.NoError(t, err)
	assert.Equal(t, [3]float64{230.1, 231.2, 232.3}, [3]float64{l1, l2, l3})

	l1, l2, l3, err = wb.Powers()
	require.NoError(t, err)
	assert.Equal(t, [3]float64{1234, 2345, 3456}, [3]float64{l1, l2, l3})

	duration, err := wb.chargeDuration()
	require.NoError(t, err)
	assert.Equal(t, 3605*time.Second, duration)

	uid, err := wb.Identify()
	require.NoError(t, err)
	assert.Equal(t, []string{"A1B2C3D4"}, uid)
}

func TestTimxonMeterConnector2(t *testing.T) {
	wb, h := timxonTestCharger(t, 2, 16)
	setTimxonUint32(h, wb.base+timxonRegConPower, 6789)
	setTimxonUint32(h, wb.base+timxonRegConEnergy, 120)
	h.setRegister(0x0023, 3)
	setTimxonString(h, wb.base+timxonRegConUID, 16, "CONNECTOR2")

	power, err := wb.CurrentPower()
	require.NoError(t, err)
	assert.Equal(t, float64(6789), power)

	energy, err := wb.TotalEnergy()
	require.NoError(t, err)
	assert.Equal(t, 12.0, energy)

	uid, err := wb.Identify()
	require.NoError(t, err)
	assert.Equal(t, []string{"CONNECTOR2"}, uid)
}

func TestTimxonNewInvalidConnector(t *testing.T) {
	for _, connector := range []int{0, 3, -1} {
		t.Run(strconv.Itoa(connector), func(t *testing.T) {
			_, err := NewTimxon(context.Background(), modbus.Settings{}, connector)
			assert.EqualError(t, err, fmt.Sprintf("invalid connector %d, must be 1 or 2", connector))
		})
	}
}

func TestTimxonEnablePreservesCurrent(t *testing.T) {
	wb, h := timxonTestCharger(t, 1, 16)

	require.NoError(t, wb.Enable(false))
	require.NoError(t, wb.Enable(false))
	require.NoError(t, wb.Enable(true))
	assert.Equal(t, []timxonWrite{
		{0x0032, []uint16{0}},
		{0x0032, []uint16{0}},
		{0x0032, []uint16{16}},
	}, h.written())
}

func TestTimxonControlErrors(t *testing.T) {
	t.Run("read failure", func(t *testing.T) {
		wb, h := timxonTestCharger(t, 1, 16)
		h.deleteRegister(0x0032)
		_, err := wb.Enabled()
		require.Error(t, err)
		_, err = wb.GetMaxCurrent()
		require.Error(t, err)
		require.Error(t, wb.Enable(false))
		assert.Empty(t, h.written())
	})
	t.Run("write failure", func(t *testing.T) {
		wb, h := timxonTestCharger(t, 1, 16)
		wb.current = 12
		h.setWriteError(mbserver.ErrIllegalDataAddress)
		require.Error(t, wb.Enable(false))
		assert.Equal(t, uint16(12), wb.current)
		require.Error(t, wb.MaxCurrent(32))
		assert.Equal(t, uint16(12), wb.current)
		require.Error(t, wb.Enable(true))
		assert.Empty(t, h.written())
	})
}

func TestTimxonSessionEnergyFromMeter(t *testing.T) {
	wb, h := timxonTestCharger(t, 1, 16)
	setTimxonUint32(h, 0x0072, 10000)
	h.setRegister(0x0074, 999) // The previous transaction has not reset yet.
	rater := wrapper.NewChargeRater(util.NewLogger("timxon-test"), wb)
	rater.StartCharge(false)
	rater.StartCharge(true)
	setTimxonUint32(h, 0x0072, 10005)
	energy, err := rater.ChargedEnergy()
	require.NoError(t, err)
	assert.InDelta(t, 0.5, energy, 1e-9)

	rater.StopCharge()
	energy, err = rater.ChargedEnergy()
	require.NoError(t, err)
	assert.InDelta(t, 0.5, energy, 1e-9)
	rater.StartCharge(true)
	setTimxonUint32(h, 0x0072, 10017)
	energy, err = rater.ChargedEnergy()
	require.NoError(t, err)
	assert.InDelta(t, 1.7, energy, 1e-9)
	rater.StopCharge()

	rater.StartCharge(false)
	rater.StartCharge(true)
	energy, err = rater.ChargedEnergy()
	require.NoError(t, err)
	assert.Zero(t, energy)
	assert.Empty(t, h.written())
}

func TestTimxonProtocolMeterAddresses(t *testing.T) {
	for _, tt := range []struct {
		connector                     int
		total, charged, duration, uid uint16
	}{
		{1, 0x0072, 0x0074, 0x0075, 0x0079},
		{2, 0x00D6, 0x00D8, 0x00D9, 0x00DD},
	} {
		t.Run(strconv.Itoa(tt.connector), func(t *testing.T) {
			wb, h := timxonTestCharger(t, tt.connector, 16)
			setTimxonUint32(h, tt.total, 700001)
			h.setRegister(tt.charged, 125)
			setTimxonUint32(h, tt.duration, 90061)
			h.setRegister(0x0022+uint16(tt.connector-1), 4)
			setTimxonString(h, tt.uid, 16, "CARD\x00padding")
			total, err := wb.TotalEnergy()
			require.NoError(t, err)
			assert.Equal(t, 70000.1, total)
			charged, err := wb.chargedEnergy()
			require.NoError(t, err)
			assert.Equal(t, 12.5, charged)
			duration, err := wb.chargeDuration()
			require.NoError(t, err)
			assert.Equal(t, 90061*time.Second, duration)
			uid, err := wb.Identify()
			require.NoError(t, err)
			assert.Equal(t, []string{"CARD"}, uid)
			assert.Empty(t, h.written())
		})
	}
}

func TestTimxonIdentify(t *testing.T) {
	wb, h := timxonTestCharger(t, 1, 16)
	setTimxonString(h, 0x0079, 16, "PREVIOUS")
	for _, state := range []uint16{0, 1, 5, 6, 7, 8, 9} {
		h.setRegister(0x0022, state)
		ids, err := wb.Identify()
		require.NoError(t, err)
		assert.Empty(t, ids, "state %d", state)
	}

	for _, state := range []uint16{2, 3, 4} {
		h.setRegister(0x0022, state)
		for _, uid := range []string{"", "freeIdTag", " freeIdTag "} {
			setTimxonString(h, 0x0079, 16, uid)
			ids, err := wb.Identify()
			require.NoError(t, err)
			assert.Empty(t, ids, "state %d, uid %q", state, uid)
		}
		setTimxonString(h, 0x0079, 16, "NEW")
		ids, err := wb.Identify()
		require.NoError(t, err)
		assert.Equal(t, []string{"NEW"}, ids)
	}
}

func TestTimxonRFIDConnector2(t *testing.T) {
	wb, h := timxonTestCharger(t, 2, 16)
	h.setRegister(0x0022, 2)
	h.setRegister(0x0023, 1)
	h.setRegister(0x002E, 2)
	setTimxonString(h, 0x00DD, 16, "PREVIOUS")
	status, err := wb.Status()
	require.NoError(t, err)
	assert.Equal(t, api.StatusB, status)
	reason, err := wb.StatusReason()
	require.NoError(t, err)
	assert.Equal(t, api.ReasonWaitingForAuthorization, reason)
	assert.Empty(t, h.written())
}

func TestTimxonConnector2Diagnostics(t *testing.T) {
	wb, h := timxonTestCharger(t, 2, 16)
	h.setRegister(0x0028, 99)
	h.setRegister(0x0029, 2)
	h.setRegister(0x002A, 999)
	h.setRegister(0x002B, 62)
	h.setRegister(0x002C, 99)
	h.setRegister(0x002D, 1)
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close() })
	original := os.Stdout
	os.Stdout = w
	defer func() {
		os.Stdout = original
		_ = w.Close()
	}()
	wb.Diagnose()
	os.Stdout = original
	require.NoError(t, w.Close())
	b, err := io.ReadAll(r)
	require.NoError(t, err)
	assert.Contains(t, string(b), "CP State:\t2\n")
	assert.Contains(t, string(b), "CP Value:\t6.2V\n")
	assert.Contains(t, string(b), "PP State:\t1\n")
	h.mu.Lock()
	defer h.mu.Unlock()
	assert.Contains(t, h.reads, uint16(0x0029))
	assert.Contains(t, h.reads, uint16(0x002B))
	assert.Contains(t, h.reads, uint16(0x002D))
	assert.NotContains(t, h.reads, uint16(0x0028))
	assert.NotContains(t, h.reads, uint16(0x002A))
	assert.NotContains(t, h.reads, uint16(0x002C))
	assert.Empty(t, h.writes)
}

func TestTimxonMeterErrors(t *testing.T) {
	wb, h := timxonTestCharger(t, 1, 16)
	_, err := wb.CurrentPower()
	require.Error(t, err)
	_, err = wb.TotalEnergy()
	require.Error(t, err)
	_, err = wb.chargedEnergy()
	require.Error(t, err)
	_, err = wb.chargeDuration()
	require.Error(t, err)
	_, err = wb.Identify()
	require.Error(t, err)
	h.setRegister(timxonRegConnectorState, 2)
	_, err = wb.Identify()
	require.ErrorContains(t, err, "0x0079")
	_, _, _, err = wb.Currents()
	require.Error(t, err)
	_, _, _, err = wb.Voltages()
	require.Error(t, err)
	_, _, _, err = wb.Powers()
	require.Error(t, err)
}

func TestTimxonModbusErrorContext(t *testing.T) {
	wb, h := timxonTestCharger(t, 1, 16)
	h.setWriteError(mbserver.ErrIllegalDataAddress)
	checks := []struct {
		name    string
		call    func() error
		context string
	}{
		{"uint16", func() error { _, err := wb.readUint16(0x0040); return err }, "read holding register 0x0040"},
		{"uint32", func() error { _, err := wb.readUint32(0x0040); return err }, "read holding registers 0x0040-0x0041"},
		{"string", func() error { _, err := wb.readString(0x0040, 16); return err }, "read string registers 0x0040-0x004f"},
		{"write", func() error { return wb.writeUint16(0x0040, 16) }, "write holding register 0x0040 = 16"},
		{"currents", func() error { _, _, _, err := wb.Currents(); return err }, "read phase values from registers 0x0064-0x0066"},
		{"powers", func() error { _, _, _, err := wb.Powers(); return err }, "read phase powers from registers 0x006a-0x006f"},
	}
	for _, tt := range checks {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call()
			require.ErrorContains(t, err, tt.context)
			assert.NotNil(t, errors.Unwrap(err))
		})
	}
}

func setTimxonUint32(h *timxonHandler, reg uint16, value uint32) {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], value)
	h.setRegister(reg, binary.BigEndian.Uint16(b[:2]))
	h.setRegister(reg+1, binary.BigEndian.Uint16(b[2:]))
}

func setTimxonString(h *timxonHandler, reg, registers uint16, value string) {
	b := make([]byte, registers*2)
	copy(b, value)
	for i := range registers {
		h.setRegister(reg+i, binary.BigEndian.Uint16(b[2*i:]))
	}
}
