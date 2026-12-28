package eebus

import (
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	ucapi "github.com/enbility/eebus-go/usecases/api"
	"github.com/enbility/eebus-go/usecases/mocks"
	"github.com/enbility/spine-go/model"
	"github.com/evcc-io/evcc/server/eebus"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pending limit writes served by writeLimits, distinct from the failsafe limits
const (
	testPendingConsumption = 5000.0
	testPendingProduction  = 1500.0
)

// ageHeartbeat receives a heartbeat that is age old
func ageHeartbeat(c *EEBus, age time.Duration) {
	clk := clock.NewMock()
	c.heartbeat.WithClock(clk)
	c.updateHeartbeat()
	clk.Add(age)
}

// writeLimits sends one pending LPC and LPP limit write each and expects them approved or denied.
// Approved writes are stored by the DataUpdateLimit spine sends after merging them.
func writeLimits(t *testing.T, c *EEBus, approve bool) {
	t.Helper()

	reason := ""
	if !approve {
		reason = "no preceding heartbeat"
	}

	writeLimitValues(t, c, testPendingConsumption, -testPendingProduction, approve, reason)
}

// writeInvalidLimits sends one invalid pending LPC and LPP limit write each and expects them NACKed
func writeInvalidLimits(t *testing.T, c *EEBus) {
	t.Helper()
	writeLimitValues(t, c, -1000, 1000, false, "invalid limit")
}

// writeLimitValues sends one pending LPC and LPP limit write each and expects them approved or denied
func writeLimitValues(t *testing.T, c *EEBus, consumption, production float64, approve bool, reason string) {
	t.Helper()

	lpc := mocks.NewCsLPCInterface(t)
	lpp := mocks.NewCsLPPInterface(t)
	c.cs = &eebus.ControllableSystem{CsLPCInterface: lpc, CsLPPInterface: lpp}

	lpc.EXPECT().PendingConsumptionLimits().Return(map[model.MsgCounterType]ucapi.LoadLimit{
		1: {Value: consumption, IsActive: true},
	})
	lpp.EXPECT().PendingProductionLimits().Return(map[model.MsgCounterType]ucapi.LoadLimit{
		2: {Value: production, IsActive: true},
	})
	lpc.EXPECT().ApproveOrDenyConsumptionLimit(model.MsgCounterType(1), approve, reason).Once()
	lpp.EXPECT().ApproveOrDenyProductionLimit(model.MsgCounterType(2), approve, reason).Once()

	c.consumptionWriteApprovalRequired()
	c.productionWriteApprovalRequired()

	if approve {
		lpc.EXPECT().ConsumptionLimit().Return(ucapi.LoadLimit{Value: consumption, IsActive: true}, nil).Once()
		lpp.EXPECT().ProductionLimit().Return(ucapi.LoadLimit{Value: production, IsActive: true}, nil).Once()
		c.updateConsumptionLimit()
		c.updateProductionLimit()
	}
}

// assertRejectedNotApplied checks that rejected limit writes were not stored and do not end
// the state once a heartbeat arrives
func assertRejectedNotApplied(t *testing.T, c *EEBus, status status) {
	t.Helper()

	assert.Zero(t, c.consumptionLimit)
	assert.Zero(t, c.productionLimit)
	assert.True(t, c.lpc.limitReceived.IsZero())
	assert.True(t, c.lpp.limitReceived.IsZero())

	c.updateHeartbeat()
	require.NoError(t, c.run())
	assert.Equal(t, status, c.status())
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
				require.Equal(t, StatusInit, c.status())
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
	assert.Equal(t, StatusNormal, c.status())
	assertConsumptionLimit(t, c, testPendingConsumption)
}

// TestLimitWrite_HeartbeatAge covers LPC/LPP 2.2 while not controlled: a write is evaluated
// within 60s after the last heartbeat plus a few seconds of slack, later ones are rejected.
func TestLimitWrite_HeartbeatAge(t *testing.T) {
	for _, tc := range []struct {
		name    string
		age     time.Duration
		approve bool
	}{
		{"within 60s", 55 * time.Second, true},
		{"within slack", 62 * time.Second, true},
		{"too old", limitWriteWindow + time.Second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newStartingEEBus(t)
			require.NoError(t, c.run())

			ageHeartbeat(c, tc.age)

			writeLimits(t, c, tc.approve)

			if !tc.approve {
				assertRejectedNotApplied(t, c, StatusInit)
				return
			}

			require.NoError(t, c.run())
			assert.Equal(t, StatusNormal, c.status())
			assertConsumptionLimit(t, c, testPendingConsumption)
		})
	}
}

// TestLimitWrite_AfterSwitchToAutonomous covers [LPC-TS-036]: a heartbeat shortly before the switch
// to "unlimited/autonomous" still counts, so a limit right after the switch ends that state.
func TestLimitWrite_AfterSwitchToAutonomous(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before func(t *testing.T) *EEBus
	}{
		{"from init after 120s", func(t *testing.T) *EEBus {
			c := newStartingEEBus(t)
			require.NoError(t, c.run())

			c.updateHeartbeat()
			c.setStatusUpdated(time.Now().Add(-failsafeReleaseTimeout))
			return c
		}},
		{"from failsafe 120s after the heartbeat returned", func(t *testing.T) *EEBus {
			c := newTestEEBus(t)
			require.NoError(t, c.run())
			require.Equal(t, StatusFailsafe, c.status())

			c.updateHeartbeat()
			require.NoError(t, c.run())
			require.Equal(t, StatusFailsafe, c.status())

			c.heartbeatReturned = time.Now().Add(-failsafeReleaseTimeout)
			return c
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.before(t)

			require.NoError(t, c.run())
			require.Equal(t, StatusAutonomous, c.status())

			writeLimits(t, c, true)

			require.NoError(t, c.run())
			assert.Equal(t, StatusNormal, c.status())
			assertConsumptionLimit(t, c, testPendingConsumption)
		})
	}
}

// TestLimitWrite_FailsafeBeforeHeartbeat covers ATC_COM_PT_CSFS_001: in "failsafe state"
// a limit written before the heartbeat returns is rejected and does not end the failsafe.
func TestLimitWrite_FailsafeBeforeHeartbeat(t *testing.T) {
	c := newTestEEBus(t)

	// controlled operation, then the heartbeat is lost
	c.updateHeartbeat()
	c.heartbeat = util.NewValue[struct{}](time.Hour)
	require.NoError(t, c.run())
	require.Equal(t, StatusFailsafe, c.status())

	writeLimits(t, c, false)
	assertRejectedNotApplied(t, c, StatusFailsafe)
	assertConsumptionLimit(t, c, testFailsafeConsumption)
}

// TestLimitWrite_ControlledWithoutRecentHeartbeat covers ATC_COM_PT_CSLimited_002: while
// controlled, a limit is accepted even if the heartbeat is briefly missing.
func TestLimitWrite_ControlledWithoutRecentHeartbeat(t *testing.T) {
	c := newTestEEBus(t)
	ageHeartbeat(c, 90*time.Second)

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
		c.setStatusUpdated(time.Now().Add(-failsafeReleaseTimeout))
		require.NoError(t, c.run())
		require.Equal(t, StatusAutonomous, c.status())

		return c
	}

	t.Run("without heartbeat", func(t *testing.T) {
		c := autonomous(t)
		writeLimits(t, c, false)
		assertRejectedNotApplied(t, c, StatusAutonomous)
	})

	t.Run("heartbeat older than 60s", func(t *testing.T) {
		c := autonomous(t)
		ageHeartbeat(c, limitWriteWindow+time.Second)

		writeLimits(t, c, false)
		assertRejectedNotApplied(t, c, StatusAutonomous)
	})

	t.Run("recent heartbeat", func(t *testing.T) {
		c := autonomous(t)
		c.updateHeartbeat()

		writeLimits(t, c, true)

		require.NoError(t, c.run())
		assert.Equal(t, StatusNormal, c.status())
		assertConsumptionLimit(t, c, testPendingConsumption)
	})
}

// TestLimitWrite_RejectedAfterHeartbeat covers [LPC-918] [LPC-TS-018] [LPP-918] [LPP-TS-018] (CSTransition1_001,
// CSTransition8_001, CSTransition11_001, CSConnection_003): a limit NACKed after a heartbeat leaves "init",
// "failsafe state" and "unlimited/autonomous" for "unlimited/controlled", a following FCAPL write is accepted.
func TestLimitWrite_RejectedAfterHeartbeat(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before func(t *testing.T) *EEBus
	}{
		{"init", func(t *testing.T) *EEBus {
			c := newStartingEEBus(t)
			require.NoError(t, c.run())
			require.Equal(t, StatusInit, c.status())
			return c
		}},
		{"failsafe after limited", func(t *testing.T) *EEBus {
			c := newStartingEEBus(t)
			require.NoError(t, c.run())

			c.updateHeartbeat()
			c.setConsumptionLimitData(ucapi.LoadLimit{Value: 3000, IsActive: true})
			c.setProductionLimitData(ucapi.LoadLimit{Value: -2000, IsActive: true})
			require.NoError(t, c.run())
			assertConsumptionLimit(t, c, 3000)

			c.heartbeat = util.NewValue[struct{}](time.Hour) // heartbeat lost
			require.NoError(t, c.run())
			require.Equal(t, StatusFailsafe, c.status())
			return c
		}},
		{"autonomous", func(t *testing.T) *EEBus {
			c := newStartingEEBus(t)
			require.NoError(t, c.run())

			c.setStatusUpdated(time.Now().Add(-failsafeReleaseTimeout))
			require.NoError(t, c.run())
			require.Equal(t, StatusAutonomous, c.status())
			return c
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.before(t)

			c.updateHeartbeat()
			writeInvalidLimits(t, c)

			require.NoError(t, c.run())
			assert.Equal(t, StatusNormal, c.lpc.status)
			assert.Equal(t, StatusNormal, c.lpp.status)
			assertConsumptionLimit(t, c, 0)
			assertProductionLimit(t, c, false)

			assert.Equal(t, []string{"approve 1 true"}, configWriteCalls(c, pendingConfigs{1: failsafeLimitWrite(4000)}, nil))
		})
	}
}

// TestLimitWrite_RejectedWithoutHeartbeat: a limit NACKed without preceding heartbeat, or after one older
// than limitWriteWindow, keeps "init".
func TestLimitWrite_RejectedWithoutHeartbeat(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write func(t *testing.T, c *EEBus)
	}{
		{"heartbeat after the write", func(t *testing.T, c *EEBus) {
			writeInvalidLimits(t, c)
			c.updateHeartbeat()
		}},
		{"heartbeat too old", func(t *testing.T, c *EEBus) {
			ageHeartbeat(c, limitWriteWindow+time.Second)
			writeInvalidLimits(t, c)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newStartingEEBus(t)
			require.NoError(t, c.run())

			tc.write(t, c)

			require.NoError(t, c.run())
			assert.Equal(t, StatusInit, c.lpc.status)
			assert.Equal(t, StatusInit, c.lpp.status)
			assertConsumptionLimit(t, c, testFailsafeConsumption)
		})
	}
}

// TestLimitWrite_RejectedWhileLimited covers [LPC-TS-035/1] [LPP-TS-035/1]: a NACKed limit keeps "limited".
func TestLimitWrite_RejectedWhileLimited(t *testing.T) {
	c := newStartingEEBus(t)
	require.NoError(t, c.run())

	c.updateHeartbeat()
	c.setConsumptionLimitData(ucapi.LoadLimit{Value: 3000, IsActive: true})
	c.setProductionLimitData(ucapi.LoadLimit{Value: -2000, IsActive: true})
	require.NoError(t, c.run())
	assertConsumptionLimit(t, c, 3000)
	assert.Equal(t, 2000.0, *c.MaxProductionPower())

	writeInvalidLimits(t, c)

	require.NoError(t, c.run())
	assert.Equal(t, StatusNormal, c.lpc.status)
	assert.Equal(t, StatusNormal, c.lpp.status)
	assertConsumptionLimit(t, c, 3000)
	assert.Equal(t, 2000.0, *c.MaxProductionPower())
}

// TestLimitWrite_ProductionWithoutNominalMax covers [LPP-TS-035/2] [LPP-TS-021]: without nominal max an activated
// APPL is NACKed and, following a heartbeat, leads to "unlimited/controlled" ([LPP-TS-018]); a deactivating one is ACKed.
func TestLimitWrite_ProductionWithoutNominalMax(t *testing.T) {
	for _, tc := range []struct {
		name    string
		active  bool
		approve bool
		reason  string
	}{
		{"activated", true, false, "production nominal max not configured"},
		{"deactivated", false, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newStartingEEBus(t)
			c.productionNominalMax = 0
			require.NoError(t, c.run())

			c.updateHeartbeat()

			lpp := mocks.NewCsLPPInterface(t)
			c.cs = &eebus.ControllableSystem{CsLPCInterface: mocks.NewCsLPCInterface(t), CsLPPInterface: lpp}
			lpp.EXPECT().PendingProductionLimits().Return(map[model.MsgCounterType]ucapi.LoadLimit{
				1: {Value: -testPendingProduction, IsActive: tc.active},
			})
			lpp.EXPECT().ApproveOrDenyProductionLimit(model.MsgCounterType(1), tc.approve, tc.reason).Once()
			c.productionWriteApprovalRequired()

			if tc.approve { // DataUpdateLimit after spine merged the write
				lpp.EXPECT().ProductionLimit().Return(ucapi.LoadLimit{Value: -testPendingProduction}, nil).Once()
				c.updateProductionLimit()
			}

			require.NoError(t, c.run())
			assert.Equal(t, StatusNormal, c.lpp.status)
			assert.Equal(t, StatusInit, c.lpc.status)
			assert.Equal(t, tc.active, c.productionLimit == ucapi.LoadLimit{}, "NACKed limit must not be stored")
		})
	}
}

// TestLimitWrite_PartialWrite covers writes stating only some limit fields: eebus-go reports the
// missing ones defaulted, so the limit is applied from the merged data only.
func TestLimitWrite_PartialWrite(t *testing.T) {
	c := newTestEEBus(t)
	c.heartbeat.Set(struct{}{})

	var passthrough []bool
	c.passthrough = func(enable bool) error {
		passthrough = append(passthrough, enable)
		return nil
	}

	activeConsumption := ucapi.LoadLimit{Value: 3000, IsActive: true}
	inactiveProduction := ucapi.LoadLimit{Value: -testPendingProduction}
	c.consumptionLimit, c.productionLimit = activeConsumption, inactiveProduction
	require.NoError(t, c.run())
	assertConsumptionLimit(t, c, 3000)
	passthrough = nil

	lpc := mocks.NewCsLPCInterface(t)
	lpp := mocks.NewCsLPPInterface(t)
	c.cs = &eebus.ControllableSystem{CsLPCInterface: lpc, CsLPPInterface: lpp}

	// value and duration only on the active consumption limit, activation only on the production limit
	lpc.EXPECT().PendingConsumptionLimits().Return(map[model.MsgCounterType]ucapi.LoadLimit{
		1: {Value: testPendingConsumption, Duration: time.Hour},
	})
	lpp.EXPECT().PendingProductionLimits().Return(map[model.MsgCounterType]ucapi.LoadLimit{
		2: {IsActive: true},
	})
	lpc.EXPECT().ApproveOrDenyConsumptionLimit(model.MsgCounterType(1), true, "").Once()
	lpp.EXPECT().ApproveOrDenyProductionLimit(model.MsgCounterType(2), true, "").Once()

	c.consumptionWriteApprovalRequired()
	c.productionWriteApprovalRequired()

	// neither released nor curtailed to 0W before the merged limits are read
	require.NoError(t, c.run())
	assert.Equal(t, activeConsumption, c.consumptionLimit)
	assert.Equal(t, inactiveProduction, c.productionLimit)
	assertConsumptionLimit(t, c, 3000)
	assert.False(t, limitActive(c.productionLimitActivated))
	assert.Empty(t, passthrough)

	// DataUpdateLimit after spine merged the writes
	lpc.EXPECT().ConsumptionLimit().Return(ucapi.LoadLimit{Value: testPendingConsumption, IsActive: true, Duration: time.Hour}, nil).Once()
	lpp.EXPECT().ProductionLimit().Return(ucapi.LoadLimit{Value: -testPendingProduction, IsActive: true}, nil).Once()
	c.updateConsumptionLimit()
	c.updateProductionLimit()

	require.NoError(t, c.run())
	assert.Equal(t, testPendingConsumption, c.consumptionLimit.Value)
	assert.True(t, c.productionLimit.IsActive)
	assertProductionLimit(t, c, true)
}
