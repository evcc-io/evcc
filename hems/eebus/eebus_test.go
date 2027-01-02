package eebus

import (
	"context"
	"testing"
	"time"

	ucapi "github.com/evcc-io/eebus-go/usecases/api"
	"github.com/evcc-io/eebus-go/usecases/cs/lpc"
	"github.com/evcc-io/eebus-go/usecases/cs/lpp"
	"github.com/evcc-io/eebus-go/usecases/mocks"
	"github.com/evcc-io/evcc/core/site"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/hems/hems"
	"github.com/evcc-io/evcc/server/eebus"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/spine-go/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	testFailsafeConsumption = 4200.0
	testFailsafeProduction  = 1000.0
	testFailsafeDuration    = 2 * time.Hour
	testProductionNominal   = 2000.0
)

// stubSite implements site.API for testing — only GetGridPower is exercised;
// any other call would dereference the nil embedded interface and panic.
type stubSite struct {
	site.API
	gridPower float64
}

func (s *stubSite) GetGridPower() float64 { return s.gridPower }

// newTestEEBus builds a minimally-wired EEBus suitable for exercising run().
// The CS interfaces are mocks that only accept stating limits as deactivated
// (publishLimitStates), and smartgrid persistence is backed by an in-memory
// SQLite database.
func newTestEEBus(t *testing.T) *EEBus {
	t.Helper()

	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	lpc := mocks.NewCsLPCInterface(t)
	lpc.EXPECT().SetConsumptionLimit(mock.Anything).Return(nil).Maybe()
	lpp := mocks.NewCsLPPInterface(t)
	lpp.EXPECT().SetProductionLimit(mock.Anything).Return(nil).Maybe()

	failsafeProduction := testFailsafeProduction
	return &EEBus{
		cs:                       &eebus.ControllableSystem{CsLPCInterface: lpc, CsLPPInterface: lpp},
		ctx:                      t.Context(),
		log:                      util.NewLogger("test"),
		interval:                 time.Millisecond,
		site:                     &stubSite{},
		Connector:                eebus.NewConnector(),
		heartbeat:                util.NewValue[struct{}](time.Hour),
		started:                  true, // operating, the init tests reset it
		lpc:                      useCase{name: "LPC"},
		lpp:                      useCase{name: "LPP"},
		failsafeConsumptionLimit: new(testFailsafeConsumption),
		failsafeProductionLimit:  &failsafeProduction,
		failsafeDuration:         testFailsafeDuration,
		productionNominalMax:     testProductionNominal,
	}
}

// assertConsumptionLimit checks the HEMS consumption state through the api.HEMS
// surface, limit 0 meaning not dimmed. Once run() has executed, Dimmed is always known.
func assertConsumptionLimit(t *testing.T, c *EEBus, limit float64) {
	t.Helper()
	dimmed := c.Dimmed()
	require.NotNil(t, dimmed)
	assert.Equal(t, limit > 0, *dimmed)
	if limit == 0 {
		assert.Nil(t, c.MaxConsumptionPower())
		return
	}
	power := c.MaxConsumptionPower()
	require.NotNil(t, power)
	assert.Equal(t, limit, *power)
}

// assertProductionLimit checks the HEMS production state through the api.HEMS surface.
func assertProductionLimit(t *testing.T, c *EEBus, active bool) {
	t.Helper()
	percent := c.CurtailedPercent()
	require.NotNil(t, percent)
	assert.Equal(t, active, *percent < 100)
}

// TestEEBusNoLimitContract verifies api.HEMS's "nil = no statement" contract:
// Dimmed is nil until the controlbox/EnergyGuard first connects, then false.
func TestEEBusNoLimitContract(t *testing.T) {
	c := newTestEEBus(t)

	require.Nil(t, c.Dimmed())
	require.Nil(t, c.MaxConsumptionPower())
	require.Nil(t, c.MaxProductionPower())

	withEntityMocks(t, c)
	c.Connect(true)

	assertConsumptionLimit(t, c, 0)
	assertProductionLimit(t, c, false)
}

// TestRun_HeartbeatLost_EntersFailsafe verifies the LPC-911/LPP-911 transition:
// a missing heartbeat in the normal state must apply the configured failsafe
// consumption and production limits.
func TestRun_HeartbeatLost_EntersFailsafe(t *testing.T) {
	c := newTestEEBus(t)
	// heartbeat never Set -> Get() returns ErrTimeout

	require.NoError(t, c.run())
	assert.Equal(t, StatusFailsafe, c.status())
	assertConsumptionLimit(t, c, testFailsafeConsumption)
	assertProductionLimit(t, c, true)
}

// TestRun_FailsafeStaysOnMissingHeartbeat is the LPC-921/LPP-921 fix: when the
// heartbeat is still missing the CS keeps applying the failsafe limit (the
// self-determined protective default for Unlimited-autonomous) and does not
// transition to a no-limit state. The previous implementation transitioned to
// StatusNormal with limit=0 once failsafeDuration elapsed, leaving the system
// unprotected until heartbeat returned.
func TestRun_FailsafeStaysOnMissingHeartbeat(t *testing.T) {
	c := newTestEEBus(t)
	c.setStatus(StatusFailsafe)
	// statusUpdated set in the past beyond failsafeDuration to verify we do not
	// exit failsafe based on the duration alone.
	c.setStatusUpdated(time.Now().Add(-2 * testFailsafeDuration))
	// heartbeat missing.

	require.NoError(t, c.run())
	assert.Equal(t, StatusFailsafe, c.status(), "must stay in failsafe when heartbeat is still missing")
}

// TestRun_HeartbeatReturned_AppliesFreshLimit covers LPC-918/919/920: when
// heartbeat is restored and the EG has written a limit, evcc must leave failsafe
// immediately and apply the freshly received limit. The previous code waited
// for failsafeDuration to elapse and then dropped to a zero limit, ignoring
// the fresh value.
func TestRun_HeartbeatReturned_AppliesFreshLimit(t *testing.T) {
	const freshLimit = 3000.0

	c := newTestEEBus(t)
	c.setStatus(StatusFailsafe)
	c.updateHeartbeat()
	c.consumptionLimit = ucapi.LoadLimit{Value: freshLimit, IsActive: true}
	c.setLimitReceived(time.Now())

	require.NoError(t, c.run())
	assert.Equal(t, StatusNormal, c.status())
	// Final state is the fresh limit (the LPC-914/1 block re-applies after the release).
	assertConsumptionLimit(t, c, freshLimit)
	assertProductionLimit(t, c, false)
}

// TestRun_HeartbeatReturned_NoLimitWrite covers LPC-916/LPC-921: a returning heartbeat
// alone does not end failsafe - without a following limit write it ends as "unlimited/autonomous" after 120s.
func TestRun_HeartbeatReturned_NoLimitWrite(t *testing.T) {
	c := newTestEEBus(t)

	// heartbeat missing -> failsafe
	require.NoError(t, c.run())
	require.Equal(t, StatusFailsafe, c.status())

	// heartbeat back, but the EG has not stated a limit
	c.heartbeat.Set(struct{}{})

	require.NoError(t, c.run())
	assert.Equal(t, StatusFailsafe, c.status(), "heartbeat without a following limit must not end failsafe")
	assertConsumptionLimit(t, c, testFailsafeConsumption)

	// LPC-921: no limit write within 120s -> unlimited/autonomous
	c.heartbeatReturned = time.Now().Add(-2 * failsafeReleaseTimeout)

	require.NoError(t, c.run())
	assert.Equal(t, StatusAutonomous, c.status())
	assertConsumptionLimit(t, c, 0)
	assertProductionLimit(t, c, false)

	// a later heartbeat loss does not re-enter failsafe
	c.heartbeat = util.NewValue[struct{}](time.Hour)

	require.NoError(t, c.run())
	assert.Equal(t, StatusAutonomous, c.status())
	assertConsumptionLimit(t, c, 0)
}

// newStartingEEBus is a fresh EEBus whose first run is still pending
func newStartingEEBus(t *testing.T) *EEBus {
	t.Helper()
	c := newTestEEBus(t)
	c.started = false
	return c
}

// TestRun_StartsInInit covers LPC-901/1: with no Energy Guard heard from yet the
// CS starts out limited to the failsafe limit and leaves once the EG states one.
func TestRun_StartsInInit(t *testing.T) {
	c := newStartingEEBus(t)

	require.NoError(t, c.run())
	require.Equal(t, StatusInit, c.status())
	assertConsumptionLimit(t, c, testFailsafeConsumption)
	assertProductionLimit(t, c, true)

	// the EG shows up and states a limit
	c.updateHeartbeat()
	c.consumptionLimit = ucapi.LoadLimit{Value: 3000, IsActive: true}
	c.setLimitReceived(time.Now())

	require.NoError(t, c.run())
	assert.Equal(t, StatusNormal, c.status())
	assertConsumptionLimit(t, c, 3000)
}

// TestRun_UseCasesLeaveInitSeparately covers [LPC-919/920] [LPP-919/920]: an LPC write following
// the heartbeat releases LPC only, LPP keeps its failsafe limit until its own write.
func TestRun_UseCasesLeaveInitSeparately(t *testing.T) {
	c := newStartingEEBus(t)
	require.NoError(t, c.run())

	c.updateHeartbeat()
	c.setConsumptionLimitData(ucapi.LoadLimit{Value: 3000, IsActive: true})

	require.NoError(t, c.run())
	assert.Equal(t, StatusNormal, c.lpc.status)
	assert.Equal(t, StatusInit, c.lpp.status)
	assertConsumptionLimit(t, c, 3000)
	assert.Equal(t, testFailsafeProduction, *c.MaxProductionPower())

	// the shared FSDM is approved by both use cases ([LPC-TS-041] [LPP-TS-041]), FPAPL is declined
	// while LPP is not controlled ([LPP-TS-037]); spine-go executes a write only if both approve
	pending := pendingConfigs{
		1: failsafeDurationWrite(3 * time.Hour),
		2: {{
			KeyName: model.DeviceConfigurationKeyNameTypeFailsafeProductionActivePowerLimit,
			Value:   &model.DeviceConfigurationKeyValueValueType{ScaledNumber: model.NewScaledNumberType(1000)},
		}},
	}
	lpcMock := c.cs.CsLPCInterface.(*mocks.CsLPCInterface)
	lpcMock.EXPECT().PendingDeviceConfigurations().Return(pending).Once()
	lpcMock.EXPECT().ApproveOrDenyDeviceConfiguration(model.MsgCounterType(1), true, "").Once()
	lpcMock.EXPECT().ApproveOrDenyDeviceConfiguration(model.MsgCounterType(2), false, mock.Anything).Once()
	c.UseCaseEvent(nil, nil, lpc.ConfigurationWriteApprovalRequired)

	lppMock := c.cs.CsLPPInterface.(*mocks.CsLPPInterface)
	lppMock.EXPECT().PendingDeviceConfigurations().Return(pending).Once()
	lppMock.EXPECT().ApproveOrDenyDeviceConfiguration(model.MsgCounterType(1), true, "").Once()
	lppMock.EXPECT().ApproveOrDenyDeviceConfiguration(model.MsgCounterType(2), false, mock.Anything).Once()
	c.UseCaseEvent(nil, nil, lpp.ConfigurationWriteApprovalRequired)

	c.setProductionLimitData(ucapi.LoadLimit{Value: -2000, IsActive: true})

	require.NoError(t, c.run())
	assert.Equal(t, StatusNormal, c.lpp.status)
	assert.Equal(t, 2000.0, *c.MaxProductionPower())
}

// TestRun_InitWithEarlyHeartbeat covers LPC-901/1 and LPC-902: a heartbeat before the
// first run does not skip "init", a heartbeat and a following limit before it end it at once.
func TestRun_InitWithEarlyHeartbeat(t *testing.T) {
	c := newStartingEEBus(t)
	c.updateHeartbeat()

	require.NoError(t, c.run())
	assert.Equal(t, StatusInit, c.status())
	assertConsumptionLimit(t, c, testFailsafeConsumption)

	c = newStartingEEBus(t)
	c.updateHeartbeat()
	c.consumptionLimit = ucapi.LoadLimit{Value: 3000, IsActive: true}
	c.setLimitReceived(time.Now())

	require.NoError(t, c.run())
	assert.Equal(t, StatusNormal, c.status())
	assertConsumptionLimit(t, c, 3000)
}

// TestRun_LimitBeforeHeartbeat covers LPC-916: a limit written before the heartbeat
// does not end "init" or "unlimited/autonomous".
func TestRun_LimitBeforeHeartbeat(t *testing.T) {
	for _, status := range []status{StatusInit, StatusAutonomous} {
		c := newStartingEEBus(t)
		require.NoError(t, c.run())
		c.setStatus(status)

		c.consumptionLimit = ucapi.LoadLimit{Value: 3000, IsActive: true}
		c.setLimitReceived(time.Now())
		c.updateHeartbeat()

		require.NoError(t, c.run())
		assert.Equal(t, status, c.status())
	}
}

// TestRun_InitWithoutEnergyGuard covers LPC-906 and LPC-916: without heartbeat the CS
// leaves "init" after 120s unlimited and stays so until the EG states a limit.
func TestRun_InitWithoutEnergyGuard(t *testing.T) {
	c := newStartingEEBus(t)

	require.NoError(t, c.run())
	require.Equal(t, StatusInit, c.status())

	require.NoError(t, c.run())
	assert.Equal(t, StatusInit, c.status(), "init is kept for 120s")

	c.setStatusUpdated(time.Now().Add(-failsafeReleaseTimeout))

	require.NoError(t, c.run())
	assert.Equal(t, StatusAutonomous, c.status())
	assertConsumptionLimit(t, c, 0)
	assertProductionLimit(t, c, false)

	require.NoError(t, c.run())
	assert.Equal(t, StatusAutonomous, c.status(), "a missing heartbeat must not enter failsafe")
	assertConsumptionLimit(t, c, 0)

	// a heartbeat alone does not end the autonomous state
	c.updateHeartbeat()
	c.consumptionLimit = ucapi.LoadLimit{Value: 3000, IsActive: true}

	require.NoError(t, c.run())
	assert.Equal(t, StatusAutonomous, c.status())
	assertConsumptionLimit(t, c, 0)

	c.setLimitReceived(time.Now())

	require.NoError(t, c.run())
	assert.Equal(t, StatusNormal, c.status())
	assertConsumptionLimit(t, c, 3000)
}

// TestRun_InitWithoutLimitWrite covers LPC-906: a heartbeat without a following limit
// write ends "init" 120s after entering it, not after the heartbeat, as "unlimited/autonomous".
func TestRun_InitWithoutLimitWrite(t *testing.T) {
	c := newStartingEEBus(t)

	require.NoError(t, c.run())
	require.Equal(t, StatusInit, c.status())

	c.setStatusUpdated(time.Now().Add(-failsafeReleaseTimeout))
	c.updateHeartbeat()

	require.NoError(t, c.run())
	assert.Equal(t, StatusAutonomous, c.status())
	assertConsumptionLimit(t, c, 0)
	assertProductionLimit(t, c, false)
}

// TestRun_LimitWriteTriggersRun verifies a limit write is applied without waiting for the next tick
func TestRun_LimitWriteTriggersRun(t *testing.T) {
	c := newStartingEEBus(t)
	c.interval = time.Hour // only the limit write can trigger the second run

	cs := mocks.NewCsLPCInterface(t)
	c.cs = &eebus.ControllableSystem{CsLPCInterface: cs}
	cs.EXPECT().PendingConsumptionLimits().Return(map[model.MsgCounterType]ucapi.LoadLimit{
		1: {Value: 3000, IsActive: true},
	})
	cs.EXPECT().ApproveOrDenyConsumptionLimit(model.MsgCounterType(1), true, "").Once()
	cs.EXPECT().ConsumptionLimit().Return(ucapi.LoadLimit{Value: 3000, IsActive: true}, nil).Once()

	status := func() status {
		c.mux.RLock()
		defer c.mux.RUnlock()
		return c.lpc.status
	}

	go c.Run()

	require.Eventually(t, func() bool { return status() == StatusInit }, time.Second, time.Millisecond)

	c.updateHeartbeat()
	c.UseCaseEvent(nil, nil, lpc.LimitWriteApprovalRequired)
	c.UseCaseEvent(nil, nil, lpc.DataUpdateLimit)

	require.Eventually(t, func() bool { return status() == StatusNormal }, time.Second, time.Millisecond)
	assertConsumptionLimit(t, c, 3000)

	c.mux.RLock()
	defer c.mux.RUnlock()
	assert.Equal(t, StatusInit, c.lpp.status, "an LPC write must not release LPP")
}

// TestRun_FailsafeReentry covers LPC-921 on a second failsafe cycle: a heartbeat
// that returned during an earlier cycle must not end the new one.
func TestRun_FailsafeReentry(t *testing.T) {
	c := newTestEEBus(t)
	c.heartbeatReturned = time.Now().Add(-2 * failsafeReleaseTimeout) // stale, earlier cycle

	// heartbeat missing -> failsafe
	require.NoError(t, c.run())
	require.Equal(t, StatusFailsafe, c.status())

	// heartbeat back without a limit write -> the 120s window restarts
	c.heartbeat.Set(struct{}{})

	require.NoError(t, c.run())
	assert.Equal(t, StatusFailsafe, c.status(), "stale heartbeat return must not end the new cycle")
	assertConsumptionLimit(t, c, testFailsafeConsumption)
}

// TestRun_ProductionLimitReleasedEarly verifies that an active production limit
// is released as soon as the EG deactivates it (IsActive=false), without waiting
// for its duration to elapse. The previous code only released on duration expiry,
// so unchecking "Activate" in the control box had no effect until the timer ran
// out (see PR #30284 report).
func TestRun_ProductionLimitReleasedEarly(t *testing.T) {
	c := newTestEEBus(t)
	c.heartbeat.Set(struct{}{})

	// EG activates a production limit with a long duration.
	c.productionLimit = ucapi.LoadLimit{IsActive: true, Duration: time.Hour}
	require.NoError(t, c.run())
	assertProductionLimit(t, c, true)

	// EG deactivates well within the duration -> must release immediately.
	c.productionLimit.IsActive = false
	require.NoError(t, c.run())
	assertProductionLimit(t, c, false)
}

// TestNotConnected verifies that all api.HEMS getters make no statement while
// no upstream controlbox has connected yet.
func TestNotConnected(t *testing.T) {
	c := newTestEEBus(t) // Connector never connected

	assert.Nil(t, c.MaxConsumptionPower())
	assert.Nil(t, c.MaxProductionPower())
	assert.Nil(t, c.CurtailedPercent())
	assert.Nil(t, hems.Dimmed(c))
	assert.Nil(t, hems.Curtailed(c))
}

// TestRun_ProductionLimitWithoutNominalMax verifies an incoming LPP limit
// errors instead of being silently ignored when productionNominalMax is unset (#31469).
func TestRun_ProductionLimitWithoutNominalMax(t *testing.T) {
	c := newTestEEBus(t)
	c.heartbeat.Set(struct{}{})
	c.productionNominalMax = 0

	c.productionLimit = ucapi.LoadLimit{Value: -2200, IsActive: true, Duration: time.Hour}
	require.Error(t, c.run())
	assert.Nil(t, c.CurtailedPercent())
}

// TestRun_ConsumptionLimitReleasedEarly is the LPC mirror of the LPP early-release
// case: an active consumption limit must drop as soon as the EG deactivates it.
func TestRun_ConsumptionLimitReleasedEarly(t *testing.T) {
	c := newTestEEBus(t)
	c.heartbeat.Set(struct{}{})

	// EG activates a consumption limit with a long duration.
	c.consumptionLimit = ucapi.LoadLimit{Value: 3000, IsActive: true, Duration: time.Hour}
	require.NoError(t, c.run())
	assertConsumptionLimit(t, c, 3000)

	// EG deactivates well within the duration -> must release immediately.
	c.consumptionLimit.IsActive = false
	require.NoError(t, c.run())
	assertConsumptionLimit(t, c, 0)
}

// TestRun_LimitWithoutDuration covers APCL_DUR_02: a limit stated without a duration
// does not expire - eebus-go reports Duration 0 when the EG sends no time period.
func TestRun_LimitWithoutDuration(t *testing.T) {
	c := newTestEEBus(t)
	c.heartbeat.Set(struct{}{})

	c.consumptionLimit = ucapi.LoadLimit{Value: 3000, IsActive: true}
	c.productionLimit = ucapi.LoadLimit{Value: -1000, IsActive: true}

	require.NoError(t, c.run())
	assertConsumptionLimit(t, c, 3000)
	assertProductionLimit(t, c, true)

	// still applied on the following tick
	require.NoError(t, c.run())
	assertConsumptionLimit(t, c, 3000)
	assertProductionLimit(t, c, true)
}

// TestProductionLimit_Failsafe verifies both api.HEMS production getters report the
// configured failsafe limit while in failsafe, not the stale EG-supplied limit
// (#33286): the EG limit had already been released (Value=0) before the heartbeat
// was lost, which must not curtail feed-in to 0%.
func TestProductionLimit_Failsafe(t *testing.T) {
	c := newTestEEBus(t)
	// EG limit already released before the heartbeat is lost.
	c.productionLimit = ucapi.LoadLimit{Value: 0, IsActive: false}

	require.NoError(t, c.run())
	require.Equal(t, StatusFailsafe, c.status())

	percent := c.CurtailedPercent()
	require.NotNil(t, percent)
	assert.Equal(t, int(testFailsafeProduction/testProductionNominal*100), *percent)

	power := c.MaxProductionPower()
	require.NotNil(t, power)
	assert.Equal(t, testFailsafeProduction, *power)
}

// TestProductionLimit_FailsafeUnconfigured verifies that entering failsafe without a
// configured failsafe production limit releases a stale EG limit. run() returns early
// while in failsafe, so a limit left applied here would stay applied indefinitely.
func TestProductionLimit_FailsafeUnconfigured(t *testing.T) {
	c := newTestEEBus(t)
	c.failsafeProductionLimit = nil
	c.heartbeat.Set(struct{}{})

	c.productionLimit = ucapi.LoadLimit{Value: -500, IsActive: true}
	require.NoError(t, c.run())
	assertProductionLimit(t, c, true)

	// heartbeat lost
	c.heartbeat = util.NewValue[struct{}](time.Hour)

	require.NoError(t, c.run())
	require.Equal(t, StatusFailsafe, c.status())
	assertProductionLimit(t, c, false)

	power := c.MaxProductionPower()
	require.NotNil(t, power)
	assert.Equal(t, 0.0, *power)
}

// TestCurtailedPercent_AboveNominal verifies a limit above the nominal production
// power reports 100%, not more - api.HEMS documents the percent as 0..100 and it
// reaches the inverter unchecked.
func TestCurtailedPercent_AboveNominal(t *testing.T) {
	c := newTestEEBus(t)
	c.heartbeat.Set(struct{}{})
	c.productionLimit = ucapi.LoadLimit{Value: -2 * testProductionNominal, IsActive: true}

	require.NoError(t, c.run())

	percent := c.CurtailedPercent()
	require.NotNil(t, percent)
	assert.Equal(t, 100, *percent)
}

// TestMaxProductionPower verifies the api.HEMS export cap is a positive wattage,
// while LPP states its limits as negative watts.
func TestMaxProductionPower(t *testing.T) {
	c := newTestEEBus(t)
	c.heartbeat.Set(struct{}{})
	c.productionLimit = ucapi.LoadLimit{Value: -1000, IsActive: true}

	require.NoError(t, c.run())

	power := c.MaxProductionPower()
	require.NotNil(t, power)
	assert.Equal(t, 1000.0, *power)
}

// TestEEBusEdgeTriggered verifies that applying a limit (passthrough) only
// happens on a genuine transition, not on every steady-state run().
func TestEEBusEdgeTriggered(t *testing.T) {
	c := newTestEEBus(t)
	c.heartbeat.Set(struct{}{})

	calls := 0
	c.passthrough = func(bool) error { calls++; return nil }
	c.consumptionLimit = ucapi.LoadLimit{Value: 3000, IsActive: true, Duration: time.Hour}

	require.NoError(t, c.run())
	require.NoError(t, c.run())
	require.NoError(t, c.run())

	require.Equal(t, 1, calls, "passthrough must fire once on the edge, not every tick")
	assertConsumptionLimit(t, c, 3000)
}

// TestRunAborts verifies the run loop terminates when the device context is
// cancelled instead of ticking for the lifetime of the process.
func TestRunAborts(t *testing.T) {
	c := newTestEEBus(t)
	c.interval = time.Hour // only the context can end the loop

	ctx, cancel := context.WithCancel(t.Context())
	c.ctx = ctx

	done := make(chan struct{})
	go func() {
		c.Run()
		close(done)
	}()

	cancel()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not return on cancelled context")
	}
}

// TestRun_ZeroConsumptionLimit verifies that an active 0W limit is applied once and
// signalled as dimmed instead of being dropped as "no limit"
func TestRun_ZeroConsumptionLimit(t *testing.T) {
	c := newTestEEBus(t)
	c.heartbeat.Set(struct{}{})

	var dims []bool
	c.passthrough = func(dim bool) error { dims = append(dims, dim); return nil }
	c.consumptionLimit = ucapi.LoadLimit{Value: 0, IsActive: true, Duration: time.Hour}

	require.NoError(t, c.run())
	require.NoError(t, c.run())

	require.NotNil(t, c.Dimmed())
	assert.True(t, *c.Dimmed())
	require.NotNil(t, c.MaxConsumptionPower())
	assert.Equal(t, 0.0, *c.MaxConsumptionPower())
	assert.Equal(t, []bool{true}, dims)

	c.consumptionLimit.IsActive = false
	require.NoError(t, c.run())

	require.NotNil(t, c.Dimmed())
	assert.False(t, *c.Dimmed())
	assert.Equal(t, []bool{true, false}, dims)
}
