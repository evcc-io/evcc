package charger

import (
	"errors"
	"io"
	"os"
	"strconv"
	"testing"

	"github.com/andig/mbserver"
	"github.com/evcc-io/evcc/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
