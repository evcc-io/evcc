package eebus

import (
	"context"
	"testing"
	"time"

	shipapi "github.com/enbility/ship-go/api"
	"github.com/enbility/ship-go/cert"
	hems "github.com/evcc-io/evcc/hems/eebus"
	server "github.com/evcc-io/evcc/server/eebus"
	certutil "github.com/evcc-io/evcc/util/certificate"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// startServer starts the EEBus server for the duration of the test
func startServer(t *testing.T) *server.EEBus {
	t.Helper()

	certificate, err := cert.CreateCertificate("Demo", "Demo", "DE", "Demo-Server-01")
	require.NoError(t, err, "certificate")

	public, private, err := certutil.GetX509KeyPair(certificate)
	require.NoError(t, err, "decode certificate")

	_, err = server.NewServer(server.Config{
		Port: freePort(t),
		Certificate: certutil.Certificate{
			Public:  public,
			Private: private,
		},
	})
	require.NoError(t, err, "server")

	inst, err := server.Instance()
	require.NoError(t, err, "instance")
	t.Cleanup(inst.Shutdown)

	return inst
}

// TestHems_NeverConnectedKeepsTrust covers [LPC-901/1] and a failed device test: the HEMS
// starts without waiting for the Energy Guard and keeps the ski trusted when its context
// ends, so the Energy Guard can still connect.
func TestHems_NeverConnectedKeepsTrust(t *testing.T) {
	inst := startServer(t)

	box, err := newControlbox(nil, freePort(t))
	require.NoError(t, err, "controlbox")
	box.myService.RegisterRemoteService(shipapi.NewServiceIdentity(inst.Ski(), "", ""))

	ctx, cancel := context.WithCancel(t.Context())
	start := time.Now()
	_, err = hems.NewEEBus(ctx, box.ski, hems.Limits{}, nil, nil, time.Second)
	require.NoError(t, err, "hems")
	assert.Less(t, time.Since(start), time.Second, "startup must not wait for the Energy Guard")
	require.True(t, inst.HasDevices(box.ski))

	cancel()
	require.Eventually(t, func() bool { return !inst.HasDevices(box.ski) }, 5*time.Second, 10*time.Millisecond, "device released")

	box.start(t.Context())
	require.Eventually(t, box.isConnected.Load, 30*time.Second, 100*time.Millisecond, "energy guard connects to the trusted ski")
}

// TestHems_ConnectedKeepsConnection: once the Energy Guard connected, the end of the context
// releases the device without revoking the ski's trust, so the connection stays up and the
// next instance for the ski is connected at once.
func TestHems_ConnectedKeepsConnection(t *testing.T) {
	inst := startServer(t)

	box, err := createControlbox(t.Context(), inst.Ski(), freePort(t))
	require.NoError(t, err, "controlbox")

	ctx, cancel := context.WithCancel(t.Context())
	c, err := hems.NewEEBus(ctx, box.ski, hems.Limits{}, nil, nil, time.Second)
	require.NoError(t, err, "hems")

	waitCtx, waitCancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer waitCancel()
	require.NoError(t, c.Wait(waitCtx), "energy guard connects")
	require.Eventually(t, box.isConnected.Load, 30*time.Second, 100*time.Millisecond)

	cancel()
	require.Eventually(t, func() bool { return !inst.HasDevices(box.ski) }, 5*time.Second, 10*time.Millisecond, "device released")
	require.Never(t, func() bool { return !box.isConnected.Load() }, 500*time.Millisecond, 10*time.Millisecond, "connection kept")

	next, err := hems.NewEEBus(t.Context(), box.ski, hems.Limits{}, nil, nil, time.Second)
	require.NoError(t, err, "next hems")

	nextCtx, nextCancel := context.WithTimeout(t.Context(), time.Second)
	defer nextCancel()
	require.NoError(t, next.Wait(nextCtx), "next instance connected at once")
}
