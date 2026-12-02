package charger

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAblEvccParse(t *testing.T) {
	for _, tc := range []struct {
		line string
		addr uint8
		cmd  uint8
		data string
		err  bool
	}{
		{">1 02 0005\r\n", 1, 2, "0005", false},
		{">1 02\r\n", 1, 2, "", false},
		{">8  11   0850  \r\n", 8, 11, "0850", false},
		{">1 01 V2.3\r\n", 1, 1, "V2.3", false},
		{">1 12 ERR\r\n", 1, 12, "ERR", false},
		{">1 02 0005_\r\n", 1, 2, "0005", false},
		{">1 12_\r\n", 1, 12, "", false},
		{"!1 02 0005\r\n", 0, 0, "", true}, // request echo
		{">1\r\n", 0, 0, "", true},
		{">1 02 0005 0006\r\n", 0, 0, "", true},
		{">x 02\r\n", 0, 0, "", true},
		{"", 0, 0, "", true},
	} {
		addr, cmd, data, err := ablEvccParse(tc.line)

		if tc.err {
			assert.Error(t, err, tc.line)
			continue
		}

		require.NoError(t, err, tc.line)
		assert.Equal(t, tc.addr, addr, tc.line)
		assert.Equal(t, tc.cmd, cmd, tc.line)
		assert.Equal(t, tc.data, data, tc.line)
	}
}

func TestAblEvccPwm(t *testing.T) {
	assert.Equal(t, 100, ablEvccPwm(6))
	assert.Equal(t, 533, ablEvccPwm(32))
	assert.Equal(t, 100, ablEvccPwm(1))
	assert.Equal(t, ablEvccPwmMax, ablEvccPwm(80))
	assert.InDelta(t, 32, ablEvccCurrent(533), 0.05)
}

// testAblEvcc connects the charger to an in-memory module answering each command
// with the given value, the request echo of the RS485 adapter included
func testAblEvcc(t *testing.T, values map[uint8]string) *ABLevcc {
	t.Helper()

	client, device := net.Pipe()
	t.Cleanup(func() {
		_ = client.Close()
		_ = device.Close()
	})

	go func() {
		r := bufio.NewReader(device)
		for {
			req, err := r.ReadString('\n')
			if err != nil {
				return
			}

			var addr, cmd uint8
			if _, err := fmt.Sscanf(req, "!%d %d", &addr, &cmd); err != nil {
				return
			}

			if _, err := io.WriteString(device, fmt.Sprintf("%s>%d %02d %s\r\n", req, addr, cmd, values[cmd])); err != nil {
				return
			}
		}
	}()

	return &ABLevcc{
		log:     util.NewLogger("test"),
		timeout: time.Second,
		conn:    client,
		r:       bufio.NewReader(client),
		addr:    1,
	}
}

func TestAblEvccStatus(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values map[uint8]string
		status api.ChargeStatus
	}{
		{"charging", map[uint8]string{ablEvccCmdStatus: "0005", ablEvccCmdGetPwm: "0100"}, api.StatusC},
		{"stopped", map[uint8]string{ablEvccCmdStatus: "0005", ablEvccCmdGetPwm: "0999"}, api.StatusB},
		{"break connected", map[uint8]string{ablEvccCmdStatus: "0012", ablEvccCmdCpVoltage: "0530"}, api.StatusB},
		{"break unplugged", map[uint8]string{ablEvccCmdStatus: "0012", ablEvccCmdCpVoltage: "0718"}, api.StatusA},
		{"unlocked", map[uint8]string{ablEvccCmdStatus: "0017"}, api.StatusA},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, err := testAblEvcc(t, tc.values).Status()
			require.NoError(t, err)
			assert.Equal(t, tc.status, status)
		})
	}
}

func TestAblEvccDisableRejected(t *testing.T) {
	wb := testAblEvcc(t, map[uint8]string{ablEvccCmdSetPwm: "ERR"})
	wb.enabled = true

	require.NoError(t, wb.Enable(false))
	assert.False(t, wb.enabled)
}
