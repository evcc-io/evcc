package mqtt

import (
	"bytes"
	"context"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/eclipse/paho.golang/autopaho"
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

func TestSetReceiveMaximum(t *testing.T) {
	cp, err := setReceiveMaximum(&paho.Connect{}, nil)
	require.NoError(t, err)
	require.Equal(t, receiveMaximum, *cp.Properties.ReceiveMaximum)
}

func TestReconnectBackoff(t *testing.T) {
	// fake clock, time only advances on sleep
	synctest.Test(t, func(t *testing.T) {
		b := newReconnectBackoff()

		// initial connection and failed attempts
		require.Zero(t, b.next(0))
		require.Equal(t, retryDelay, b.next(1))

		// connections dropped right after connecting back off exponentially
		for _, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
			b.connected()
			require.Equal(t, want, b.next(0))
		}

		for range 20 {
			b.connected()
			b.next(0)
		}
		b.connected()
		require.Equal(t, maxReconnectDelay, b.next(0))

		// a long-lived connection resets the backoff
		b.connected()
		time.Sleep(shortLivedConnection)
		require.Zero(t, b.next(0))

		b.connected()
		require.Equal(t, time.Second, b.next(0))
	})
}

// a lost connection stops restoring its subscriptions
func TestResubscribeStopsOnDisconnect(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	// no client, subscribing would panic
	m := &Client{log: util.NewLogger("foo")}
	m.resubscribe(ctx, []string{"foo"})
}

// a connection lost before its context is cancelled stops restoring as well
func TestResubscribeStopsOnConnectionLost(t *testing.T) {
	// connection manager without connection
	m := &Client{log: util.NewLogger("foo"), client: new(autopaho.ConnectionManager)}
	require.True(t, connectionLost(m.subscribe("foo")))
	require.False(t, connectionLost(context.DeadlineExceeded))

	// every attempt is logged
	var attempts bytes.Buffer
	m.log.DEBUG.SetOutput(&attempts)

	m.resubscribe(t.Context(), []string{"foo", "bar"})
	require.Contains(t, attempts.String(), "subscribe foo")
	require.NotContains(t, attempts.String(), "subscribe bar")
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

// a listener is removed with its context, other listeners of the topic stay
func TestListenReleasedWithContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// connection manager without connection
		m := &Client{
			log:      util.NewLogger("foo"),
			client:   new(autopaho.ConnectionManager),
			router:   paho.NewStandardRouter(),
			listener: make(map[string][]*func(string)),
		}

		var got []string
		listen := func(name string) context.CancelFunc {
			ctx, cancel := context.WithCancel(t.Context())
			require.True(t, connectionLost(m.Listen(ctx, "topic", func(string) { got = append(got, name) })))
			return cancel
		}
		received := func() []string {
			got = nil
			m.router.Route((&paho.Publish{Topic: "topic", Payload: []byte("1"), Properties: new(paho.PublishProperties)}).Packet())
			return got
		}

		cancel1, cancel2 := listen("1"), listen("2")
		require.Equal(t, []string{"1", "2"}, received())

		cancel1()
		synctest.Wait()
		require.Equal(t, []string{"2"}, received())

		cancel2()
		synctest.Wait()
		require.Empty(t, received())

		// the topic can be used again and calls the listener once
		defer listen("3")()
		require.Equal(t, []string{"3"}, received())
	})
}
