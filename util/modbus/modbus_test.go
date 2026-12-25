package modbus

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	gridx "github.com/grid-x/modbus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/volkszaehler/mbmd/meters"
)

// TestSharedSettings ensures the largest delay and timeout wins for all
// connections sharing the same physical connection
func TestSharedSettings(t *testing.T) {
	ctx := t.Context()
	uri := "localhost:15020"

	c1, err := Settings{URI: uri, ID: 1, Delay: 2 * time.Second, Timeout: time.Second}.Connection(ctx)
	require.NoError(t, err)

	c2, err := Settings{URI: uri, ID: 2, Delay: time.Second, Timeout: 3 * time.Second}.Connection(ctx)
	require.NoError(t, err)

	// unset settings don't reset the shared values
	c3, err := Settings{URI: uri, ID: 3}.Connection(ctx)
	require.NoError(t, err)

	require.Same(t, c1.physical, c2.physical)
	require.Same(t, c1.physical, c3.physical)
	require.Same(t, c1.physical, c1.Clone(4).physical)

	for _, c := range []*Connection{c1, c2, c3} {
		require.Equal(t, 2*time.Second, c.physical.getDelay())
		require.Equal(t, 3*time.Second, c.physical.timeout)
	}

	// timeout has been applied to the physical connection
	require.Equal(t, 3*time.Second, c1.physical.Connection.Timeout(3*time.Second))
}

type closeCounter struct {
	meters.Connection
	closed atomic.Int32
}

func (c *closeCounter) Close() {
	c.closed.Add(1)
	c.Connection.Close()
}

func TestSharedConnectionRelease(t *testing.T) {
	uri := "localhost:15021"
	conn := &closeCounter{Connection: meters.NewTCP(uri)}

	ctx1, cancel1 := context.WithCancel(t.Context())
	ctx2, cancel2 := context.WithCancel(t.Context())

	_, err := registeredConnection(ctx1, uri, Tcp, conn)
	require.NoError(t, err)

	_, err = registeredConnection(ctx2, uri, Tcp, conn)
	require.NoError(t, err)

	cancel1()
	require.Never(t, func() bool { return conn.closed.Load() > 0 }, 50*time.Millisecond, time.Millisecond)

	cancel2()
	require.Eventually(t, func() bool { return conn.closed.Load() == 1 }, time.Second, time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	require.NotContains(t, connections, uri)
}

func TestParsePoint(t *testing.T) {
	tc := []struct {
		in  string
		ops SunSpecOperation
	}{
		{"103:W", SunSpecOperation{103, 0, "W"}},
		{"802:1:V", SunSpecOperation{802, 1, "V"}},
	}

	for _, tc := range tc {
		t.Log(tc)

		ops, err := ParsePoint(tc.in)
		require.NoError(t, err)
		require.Equal(t, tc.ops, ops)
	}
}

func TestSettingsProtocol(t *testing.T) {
	tc := []struct {
		Settings
		res Protocol
	}{
		{Settings{UDP: true}, Udp},
		{Settings{UDP: true, RTU: new(false)}, UdpMBAP},
		{Settings{UDP: true, RTU: new(true)}, Udp},
		{Settings{RTU: new(true)}, Rtu},
		{Settings{Device: "foo"}, Rtu},
		{Settings{URI: "foo"}, Tcp},
		{Settings{}, Tcp},
	}

	for _, tc := range tc {
		require.Equal(t, tc.res, tc.Protocol(), tc)
	}
}

func TestMBAPOverUDP(t *testing.T) {
	server, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	defer server.Close()

	requests := make(chan []byte, 1)
	go func() {
		request := make([]byte, mbapUDPMaxSize)
		n, addr, err := server.ReadFrom(request)
		if err != nil {
			return
		}
		request = request[:n]
		requests <- request

		response := append([]byte(nil), request[:7]...)
		response = append(response, 3, 2, 0x12, 0x34)
		response[4] = 0
		response[5] = 5
		_, _ = server.WriteTo(response, addr)
	}()

	conn, err := NewConnection(t.Context(), server.LocalAddr().String(), "", "", 0, UdpMBAP, 1)
	require.NoError(t, err)

	registers, err := conn.ReadHoldingRegisters(0x3034, 1)
	require.NoError(t, err)
	assert.Equal(t, []byte{0x12, 0x34}, registers)

	request := <-requests
	require.Len(t, request, 12)
	assert.Equal(t, []byte{0, 0}, request[2:4], "expected MBAP protocol identifier")
	assert.Equal(t, byte(1), request[6], "expected unit id")
	assert.Equal(t, byte(3), request[7], "expected holding-register function code")
	assert.Equal(t, []byte{0x30, 0x34}, request[8:10], "expected register address")
}

func TestMBAPOverUDPSkipsInvalidDatagrams(t *testing.T) {
	server, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	defer server.Close()

	go func() {
		request := make([]byte, mbapUDPMaxSize)
		n, addr, err := server.ReadFrom(request)
		if err != nil {
			return
		}
		request = request[:n]

		response := append([]byte(nil), request[:7]...)
		response = append(response, 3, 2, 0x12, 0x34)
		response[4], response[5] = 0, 5

		stale := append([]byte(nil), response...)
		stale[1]++

		short := append([]byte(nil), response[:len(response)-1]...)

		_, _ = server.WriteTo(response[:3], addr)
		_, _ = server.WriteTo(stale, addr)
		_, _ = server.WriteTo(short, addr)
		_, _ = server.WriteTo(response, addr)
	}()

	conn, err := NewConnection(t.Context(), server.LocalAddr().String(), "", "", 0, UdpMBAP, 1)
	require.NoError(t, err)

	registers, err := conn.ReadHoldingRegisters(0x3034, 1)
	require.NoError(t, err)
	assert.Equal(t, []byte{0x12, 0x34}, registers)
}

func TestTLSSettings(t *testing.T) {
	_, err := Settings{URI: "localhost:502", TLS: true, UDP: true}.Connection(t.Context())
	require.ErrorContains(t, err, "tls is only supported for Modbus TCP")

	_, err = Settings{Device: "/dev/null", Comset: "8N1", TLS: true}.Connection(t.Context())
	require.ErrorContains(t, err, "tls is only supported for Modbus TCP")

	_, err = Settings{URI: "localhost:502", Insecure: true}.Connection(t.Context())
	require.ErrorContains(t, err, "insecure requires tls")
}

// TestTLSVerify ensures the self-signed certificate is only accepted with insecure
func TestTLSVerify(t *testing.T) {
	srv := httptest.NewTLSServer(nil)
	defer srv.Close()

	uri := srv.Listener.Addr().String()

	conn, err := Settings{URI: uri, ID: 1, TLS: true}.Connection(t.Context())
	require.NoError(t, err)
	_, err = conn.ReadHoldingRegisters(0, 1)
	require.ErrorContains(t, err, "certificate")

	conn, err = Settings{URI: uri, ID: 1, TLS: true, Insecure: true, Timeout: 100 * time.Millisecond}.Connection(t.Context())
	require.NoError(t, err)
	_, err = conn.ReadHoldingRegisters(0, 1)
	require.Error(t, err) // not a modbus server
	require.NotContains(t, err.Error(), "certificate")
}

func TestIsException(t *testing.T) {
	assert.True(t, IsException(fmt.Errorf("wrapped: %w", &gridx.Error{FunctionCode: 3, ExceptionCode: 2})))
	assert.False(t, IsException(errors.New("timeout")))
	assert.False(t, IsException(nil))
}
