package charger

import (
	"bufio"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.bug.st/serial"
)

// ablEvccTestPort returns (0, nil) on timeout like the real serial port
type ablEvccTestPort struct {
	serial.Port
	rx      *strings.Reader
	timeout time.Duration
}

func (p *ablEvccTestPort) SetReadTimeout(t time.Duration) error {
	p.timeout = t
	return nil
}

func (p *ablEvccTestPort) Write(b []byte) (int, error) {
	return len(b), nil
}

func (p *ablEvccTestPort) Read(b []byte) (int, error) {
	if p.rx.Len() == 0 {
		return 0, nil
	}
	return p.rx.Read(b)
}

func TestABLevccSerial(t *testing.T) {
	port := &ablEvccTestPort{rx: strings.NewReader("!1 02\r\n>1 02 0005\r\n")}
	conn := &ablEvccSerial{Port: port}

	wb := &ABLevcc{
		log:     util.NewLogger("foo"),
		timeout: time.Minute,
		addr:    1,
		conn:    conn,
		r:       bufio.NewReader(conn),
	}

	res, err := wb.exchange(ablEvccCmdStatus, "")
	require.NoError(t, err)
	assert.Equal(t, "0005", res)
	assert.Positive(t, port.timeout)

	_, err = wb.exchange(ablEvccCmdStatus, "")
	require.ErrorIs(t, err, os.ErrDeadlineExceeded)
}
