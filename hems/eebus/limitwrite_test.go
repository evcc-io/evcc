package eebus

import (
	"testing"
	"time"

	ucapi "github.com/enbility/eebus-go/usecases/api"
	"github.com/enbility/eebus-go/usecases/mocks"
	"github.com/enbility/spine-go/model"
	"github.com/evcc-io/evcc/server/eebus"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pending limit writes served by withLimitMocks, distinct from the failsafe limits
const (
	testPendingConsumption = 5000.0
	testPendingProduction  = 1500.0
)

// withLimitMocks wires CS mocks that serve one pending LPC and LPP limit write each
func withLimitMocks(t *testing.T, c *EEBus) (*mocks.CsLPCInterface, *mocks.CsLPPInterface) {
	t.Helper()

	lpc := mocks.NewCsLPCInterface(t)
	lpp := mocks.NewCsLPPInterface(t)
	c.cs = &eebus.ControllableSystem{CsLPCInterface: lpc, CsLPPInterface: lpp}

	lpc.EXPECT().PendingConsumptionLimits().Return(map[model.MsgCounterType]ucapi.LoadLimit{
		1: {Value: testPendingConsumption, IsActive: true},
	}).Maybe()
	lpp.EXPECT().PendingProductionLimits().Return(map[model.MsgCounterType]ucapi.LoadLimit{
		2: {Value: -testPendingProduction, IsActive: true},
	}).Maybe()

	return lpc, lpp
}

// writeLimits sends the pending LPC and LPP limit writes and expects them approved or denied
func writeLimits(t *testing.T, c *EEBus, approve bool) {
	t.Helper()

	reason := ""
	if !approve {
		reason = "no preceding heartbeat"
	}

	lpc, lpp := withLimitMocks(t, c)
	lpc.EXPECT().ApproveOrDenyConsumptionLimit(model.MsgCounterType(1), approve, reason).Once()
	lpp.EXPECT().ApproveOrDenyProductionLimit(model.MsgCounterType(2), approve, reason).Once()

	c.consumptionWriteApprovalRequired()
	c.productionWriteApprovalRequired()
}

// assertRejectedNotApplied checks that rejected limit writes were not stored and do not end
// the state once a heartbeat arrives
func assertRejectedNotApplied(t *testing.T, c *EEBus, status status) {
	t.Helper()

	assert.Zero(t, c.consumptionLimit)
	assert.Zero(t, c.productionLimit)
	assert.True(t, c.limitReceived.IsZero())

	c.updateHeartbeat()
	require.NoError(t, c.run())
	assert.Equal(t, status, c.status)
}

// TestLimitWrite_InitWithoutHeartbeat covers ATC_COM_NT_CSConnection_001: in "init" a limit
// written before a heartbeat is rejected, before and after the first cycle.
func TestLimitWrite_InitWithoutHeartbeat(t *testing.T) {
	for _, tc := range []struct {
		name       string
		firstCycle bool
	}{
		{"before first cycle", false},
		{"after first cycle", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newStartingEEBus(t)
			if tc.firstCycle {
				require.NoError(t, c.run())
				require.Equal(t, StatusInit, c.status)
			}

			writeLimits(t, c, false)

			if !tc.firstCycle {
				require.NoError(t, c.run())
			}
			assertRejectedNotApplied(t, c, StatusInit)
			assertConsumptionLimit(t, c, testFailsafeConsumption)
		})
	}
}

// TestLimitWrite_InitAfterHeartbeat covers transition 2 (init -> limited): a heartbeat
// and a following limit take the CS out of "init".
func TestLimitWrite_InitAfterHeartbeat(t *testing.T) {
	c := newStartingEEBus(t)
	require.NoError(t, c.run())

	c.updateHeartbeat()
	writeLimits(t, c, true)

	require.NoError(t, c.run())
	assert.Equal(t, StatusNormal, c.status)
	assertConsumptionLimit(t, c, testPendingConsumption)
}

// TestLimitWrite_HeartbeatTooOld rejects a write more than 60s after the last heartbeat
// while not controlled (LPC/LPP 2.2).
func TestLimitWrite_HeartbeatTooOld(t *testing.T) {
	c := newStartingEEBus(t)
	require.NoError(t, c.run())

	c.updateHeartbeat()
	c.heartbeatAt = time.Now().Add(-limitWriteWindow - time.Second)

	writeLimits(t, c, false)
	assertRejectedNotApplied(t, c, StatusInit)
}

// TestLimitWrite_FailsafeBeforeHeartbeat covers ATC_COM_PT_CSFS_001: in "failsafe state"
// a limit written before the heartbeat returns is rejected and does not end the failsafe.
func TestLimitWrite_FailsafeBeforeHeartbeat(t *testing.T) {
	c := newTestEEBus(t)

	// controlled operation, then the heartbeat is lost
	c.updateHeartbeat()
	c.heartbeat = util.NewValue[struct{}](time.Hour)
	require.NoError(t, c.run())
	require.Equal(t, StatusFailsafe, c.status)

	writeLimits(t, c, false)
	assertRejectedNotApplied(t, c, StatusFailsafe)
	assertConsumptionLimit(t, c, testFailsafeConsumption)
}

// TestLimitWrite_ControlledWithoutRecentHeartbeat covers ATC_COM_PT_CSLimited_002: while
// controlled, a limit is accepted even if the heartbeat is briefly missing.
func TestLimitWrite_ControlledWithoutRecentHeartbeat(t *testing.T) {
	c := newTestEEBus(t)
	c.heartbeatAt = time.Now().Add(-90 * time.Second)

	writeLimits(t, c, true)
	assert.Equal(t, testPendingConsumption, c.consumptionLimit.Value)
}

// TestLimitWrite_Autonomous covers "unlimited/autonomous" ([LPC-916]): a limit is only
// evaluated within 60s after a heartbeat received in that state.
func TestLimitWrite_Autonomous(t *testing.T) {
	autonomous := func(t *testing.T) *EEBus {
		t.Helper()

		c := newStartingEEBus(t)
		require.NoError(t, c.run())
		c.statusUpdated = time.Now().Add(-failsafeReleaseTimeout)
		require.NoError(t, c.run())
		require.Equal(t, StatusAutonomous, c.status)

		return c
	}

	t.Run("without heartbeat", func(t *testing.T) {
		c := autonomous(t)
		writeLimits(t, c, false)
		assertRejectedNotApplied(t, c, StatusAutonomous)
	})

	t.Run("heartbeat older than 60s", func(t *testing.T) {
		c := autonomous(t)
		c.updateHeartbeat()
		c.heartbeatAt = time.Now().Add(-limitWriteWindow - time.Second)

		writeLimits(t, c, false)
		assertRejectedNotApplied(t, c, StatusAutonomous)
	})

	t.Run("recent heartbeat", func(t *testing.T) {
		c := autonomous(t)
		c.updateHeartbeat()

		writeLimits(t, c, true)

		require.NoError(t, c.run())
		assert.Equal(t, StatusNormal, c.status)
		assertConsumptionLimit(t, c, testPendingConsumption)
	})
}
