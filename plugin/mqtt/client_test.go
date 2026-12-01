package mqtt

import (
	"net"
	"testing"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/require"
)

// the connection manager retries forever, the client must fail on the first error instead
func TestConnectError(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())

	start := time.Now()
	_, err = NewClient(util.NewLogger("foo"), addr, "", "", ClientID(), 1, false, "", "", "")
	require.Error(t, err)
	require.Less(t, time.Since(start), 5*time.Second)
}

// a 3.1.1-only broker rejects the MQTT 5 connect with a 3.1.1 CONNACK (#36687)
func TestConnectProtocolRejected(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()

	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = conn.Read(make([]byte, 1024))
		_, _ = conn.Write([]byte{0x20, 0x02, 0x00, 0x01}) // CONNACK: unacceptable protocol version
	}()

	_, err = NewClient(util.NewLogger("foo"), l.Addr().String(), "", "", ClientID(), 1, false, "", "", "")
	require.ErrorContains(t, err, "may not support MQTT 5")
}
