package modbus

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/enbility/ship-go/cert"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util/certificate"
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
		{Settings{RTU: new(true)}, Rtu},
		{Settings{Device: "foo"}, Rtu},
		{Settings{URI: "foo"}, Tcp},
		{Settings{}, Tcp},
	}

	for _, tc := range tc {
		require.Equal(t, tc.res, tc.Protocol(), tc)
	}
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

// TestTLSClientCertificate ensures the configured certificate is presented, and none without configuration
func TestTLSClientCertificate(t *testing.T) {
	t.Cleanup(func() { _ = settings.Delete(keys.ModbusCertificate) })

	seen := make(chan [][]byte, 1)

	srv := httptest.NewUnstartedServer(nil)
	srv.TLS = &tls.Config{
		MaxVersion: tls.VersionTLS12,
		ClientAuth: tls.RequestClientCert,
		VerifyPeerCertificate: func(certs [][]byte, _ [][]*x509.Certificate) error {
			seen <- certs
			return nil
		},
	}

	// announce an unrelated CA
	ca, err := cert.CreateCertificate("", "ca", "DE", "ca")
	require.NoError(t, err)
	leaf, err := x509.ParseCertificate(ca.Certificate[0])
	require.NoError(t, err)
	srv.TLS.ClientCAs = x509.NewCertPool()
	srv.TLS.ClientCAs.AddCert(leaf)

	srv.StartTLS()
	defer srv.Close()

	connect := func() [][]byte {
		ctx, cancel := context.WithCancel(t.Context())
		conn, err := Settings{URI: srv.Listener.Addr().String(), ID: 1, TLS: true, Insecure: true}.Connection(ctx)
		require.NoError(t, err)

		require.NoError(t, conn.physical.Connection.(*meters.TCP).Handler.Connect())
		cancel()

		// next call must dial again
		require.Eventually(t, func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(connections) == 0
		}, time.Second, time.Millisecond)

		select {
		case certs := <-seen:
			return certs
		default:
			return nil
		}
	}

	require.Empty(t, connect())

	client, err := cert.CreateCertificate("", "client", "DE", "client")
	require.NoError(t, err)
	key, err := x509.MarshalPKCS8PrivateKey(client.PrivateKey)
	require.NoError(t, err)
	require.NoError(t, settings.SetJson(keys.ModbusCertificate, certificate.Certificate{
		Public:  string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: client.Certificate[0]})),
		Private: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})),
	}))

	require.Equal(t, client.Certificate, connect())
}

func TestIsException(t *testing.T) {
	assert.True(t, IsException(fmt.Errorf("wrapped: %w", &gridx.Error{FunctionCode: 3, ExceptionCode: 2})))
	assert.False(t, IsException(errors.New("timeout")))
	assert.False(t, IsException(nil))
}
