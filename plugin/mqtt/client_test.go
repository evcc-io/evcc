package mqtt

import (
	"net"
	"net/url"
	"testing"
	"testing/synctest"
	"time"

	"github.com/eclipse/paho.golang/paho"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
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

func TestWithReceiveMaximum(t *testing.T) {
	cp, err := withReceiveMaximum(nil)(&paho.Connect{}, nil)
	require.NoError(t, err)
	require.Equal(t, receiveMaximum, *cp.Properties.ReceiveMaximum)

	// a builder's own value wins
	cp, err = withReceiveMaximum(func(cp *paho.Connect, _ *url.URL) (*paho.Connect, error) {
		cp.Properties = &paho.ConnectProperties{ReceiveMaximum: new(uint16(7))}
		return cp, nil
	})(&paho.Connect{}, nil)
	require.NoError(t, err)
	require.Equal(t, uint16(7), *cp.Properties.ReceiveMaximum)
}

func TestReconnectBackoff(t *testing.T) {
	// fake clock, time only advances on sleep
	synctest.Test(t, func(t *testing.T) {
		var b reconnectBackoff

		// initial connection and failed attempts
		require.Zero(t, b.next(0))
		require.Equal(t, retryDelay, b.next(1))

		// connections dropped right after connecting back off exponentially
		for _, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
			b.connected()
			require.Equal(t, want, b.next(0))
		}

		b.delay = maxReconnectDelay
		b.connected()
		require.Equal(t, maxReconnectDelay, b.next(0))

		// a long-lived connection resets the backoff
		b.connected()
		time.Sleep(shortLivedConnection)
		require.Zero(t, b.next(0))
	})
}

// a 3.1.1-only broker rejects the MQTT 5 connect with a 3.1.1 CONNACK
func TestConnectProtocolRejected(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)

		conn, err := l.Accept()
		if !assert.NoError(t, err) {
			return
		}
		defer conn.Close()

		_, err = conn.Read(make([]byte, 1024))
		assert.NoError(t, err)
		_, err = conn.Write([]byte{0x20, 0x02, 0x00, 0x01}) // CONNACK: unacceptable protocol version
		assert.NoError(t, err)
	}()

	_, err = NewClient(util.NewLogger("foo"), l.Addr().String(), "", "", ClientID(), 1, false, "", "", "")
	require.ErrorContains(t, err, "may not support MQTT 5")
	<-done
}
