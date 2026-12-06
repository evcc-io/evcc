package eebus

import (
	"testing"
	"time"

	"github.com/enbility/eebus-go/usecases/mocks"
	"github.com/evcc-io/evcc/server/eebus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// withEntityMocks wires CS mocks for Connect, which logs their remote entities
func withEntityMocks(t *testing.T, c *EEBus) {
	t.Helper()

	lpc := mocks.NewCsLPCInterface(t)
	lpp := mocks.NewCsLPPInterface(t)
	lpc.EXPECT().RemoteEntitiesScenarios().Return(nil).Maybe()
	lpp.EXPECT().RemoteEntitiesScenarios().Return(nil).Maybe()
	c.cs = &eebus.ControllableSystem{CsLPCInterface: lpc, CsLPPInterface: lpp}
}

// TestRun_ConnectWarning covers the warning naming the ski while the Energy Guard has not
// connected: first after 120s, then every connectWarningInterval, none once it connected.
func TestRun_ConnectWarning(t *testing.T) {
	c := newStartingEEBus(t)
	c.ski = "abcd"

	require.NoError(t, c.run())
	first := c.connectWarning
	assert.WithinDuration(t, time.Now().Add(failsafeReleaseTimeout), first, time.Second, "first warning after 120s")

	require.NoError(t, c.run())
	assert.Equal(t, first, c.connectWarning, "no warning within 120s")

	c.connectWarning = time.Now().Add(-time.Second)
	require.NoError(t, c.run())
	assert.WithinDuration(t, time.Now().Add(connectWarningInterval), c.connectWarning, time.Second, "warned, next one later")

	withEntityMocks(t, c)
	c.Connect(true)

	due := time.Now().Add(-time.Second)
	c.connectWarning = due
	require.NoError(t, c.run())
	assert.Equal(t, due, c.connectWarning, "no warning once connected")
}
