package eebus

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	ucapi "github.com/enbility/eebus-go/usecases/api"
	"github.com/enbility/eebus-go/usecases/mocks"
	"github.com/enbility/spine-go/model"
	"github.com/evcc-io/evcc/server/eebus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func withPublishMocks(t *testing.T, c *EEBus) (*mocks.CsLPCInterface, *mocks.CsLPPInterface) {
	t.Helper()

	lpc := mocks.NewCsLPCInterface(t)
	lpp := mocks.NewCsLPPInterface(t)
	c.cs = &eebus.ControllableSystem{CsLPCInterface: lpc, CsLPPInterface: lpp}

	return lpc, lpp
}

// newExpiredEEBus returns an EEBus whose consumption limit of 5000W just expired
func newExpiredEEBus(t *testing.T) *EEBus {
	t.Helper()

	c := newTestEEBus(t)
	c.heartbeat.Set(struct{}{})

	c.consumptionLimit = ucapi.LoadLimit{Value: 5000, IsActive: true, IsChangeable: true, Duration: time.Minute}
	require.NoError(t, c.run())
	assertConsumptionLimit(t, c, 5000)

	*c.consumptionLimitActivated = time.Now().Add(-2 * time.Minute)
	require.NoError(t, c.run())
	assertConsumptionLimit(t, c, 0)

	return c
}

// expectLimitWrite serves one pending consumption limit write and expects its approval,
// and the merged limit read by the following DataUpdateLimit
func expectLimitWrite(lpc *mocks.CsLPCInterface) *mocks.CsLPCInterface_ApproveOrDenyConsumptionLimit_Call {
	limit := ucapi.LoadLimit{Value: 4000, IsActive: true, IsChangeable: true}
	lpc.EXPECT().PendingConsumptionLimits().Return(map[model.MsgCounterType]ucapi.LoadLimit{1: limit}).Once()
	lpc.EXPECT().ConsumptionLimit().Return(limit, nil).Once()
	return lpc.EXPECT().ApproveOrDenyConsumptionLimit(model.MsgCounterType(1), true, "")
}

// TestPublish_DurationExpired covers [LPC-007] and ATC_COM_PT_CSTransition6_001: when the
// duration of an active limit expires the CS deactivates the limit it states to the
// Energy Guard and removes the expired duration.
func TestPublish_DurationExpired(t *testing.T) {
	c := newExpiredEEBus(t)

	lpc, _ := withPublishMocks(t, c)
	lpc.EXPECT().SetConsumptionLimit(ucapi.LoadLimit{Value: 5000, IsChangeable: true}).Return(nil).Once()
	c.publishLimitStates()

	// published once only
	c.publishLimitStates()
}

// TestPublish_Failsafe covers [LPC-009/3] and ATC_COM_PT_CSTransition5/7: in "failsafe
// state" the power limits are stated as deactivated.
func TestPublish_Failsafe(t *testing.T) {
	c := newTestEEBus(t)
	c.consumptionLimit = ucapi.LoadLimit{Value: 5000, IsActive: true, IsChangeable: true, Duration: time.Hour}
	c.productionLimit = ucapi.LoadLimit{Value: -1000, IsActive: true, IsChangeable: true}

	// heartbeat missing -> failsafe
	require.NoError(t, c.run())
	require.Equal(t, StatusFailsafe, c.status())
	assert.False(t, c.consumptionLimit.IsActive)
	assert.Zero(t, c.consumptionLimit.Duration)
	assert.False(t, c.productionLimit.IsActive)

	lpc, lpp := withPublishMocks(t, c)
	lpc.EXPECT().SetConsumptionLimit(ucapi.LoadLimit{Value: 5000, IsChangeable: true}).Return(nil).Once()
	lpp.EXPECT().SetProductionLimit(ucapi.LoadLimit{Value: -1000, IsChangeable: true}).Return(nil).Once()
	c.publishLimitStates()
}

// TestPublish_Autonomous covers [LPC-009/3]: a limit written in "init" that did not follow
// a heartbeat is stated as deactivated once the CS goes "unlimited/autonomous" ([LPC-906]).
func TestPublish_Autonomous(t *testing.T) {
	c := newStartingEEBus(t)
	require.NoError(t, c.run())
	require.Equal(t, StatusInit, c.status())

	c.consumptionLimit = ucapi.LoadLimit{Value: 5000, IsActive: true, IsChangeable: true}
	c.setLimitReceived(time.Now())

	c.setStatusUpdated(time.Now().Add(-failsafeReleaseTimeout))
	require.NoError(t, c.run())
	require.Equal(t, StatusAutonomous, c.status())
	assert.False(t, c.consumptionLimit.IsActive)

	lpc, _ := withPublishMocks(t, c)
	lpc.EXPECT().SetConsumptionLimit(ucapi.LoadLimit{Value: 5000, IsChangeable: true}).Return(nil).Once()
	c.publishLimitStates()
}

// TestPublish_RetriedAfterFailure checks that a deactivation the CS failed to state is
// stated again on the next cycle.
func TestPublish_RetriedAfterFailure(t *testing.T) {
	c := newTestEEBus(t)
	c.consumptionLimit = ucapi.LoadLimit{Value: 5000, IsActive: true, IsChangeable: true, Duration: time.Hour}
	c.productionLimit = ucapi.LoadLimit{Value: -1000, IsActive: true, IsChangeable: true}

	// heartbeat missing -> failsafe
	require.NoError(t, c.run())
	require.Equal(t, StatusFailsafe, c.status())

	lpc, lpp := withPublishMocks(t, c)
	lpc.EXPECT().SetConsumptionLimit(ucapi.LoadLimit{Value: 5000, IsChangeable: true}).Return(errors.New("failed")).Once()
	lpp.EXPECT().SetProductionLimit(ucapi.LoadLimit{Value: -1000, IsChangeable: true}).Return(errors.New("failed")).Once()
	c.publishLimitStates()

	lpc.EXPECT().SetConsumptionLimit(ucapi.LoadLimit{Value: 5000, IsChangeable: true}).Return(nil).Once()
	lpp.EXPECT().SetProductionLimit(ucapi.LoadLimit{Value: -1000, IsChangeable: true}).Return(nil).Once()
	c.publishLimitStates()

	// stated, nothing left to retry
	c.publishLimitStates()
}

// TestPublish_NothingToState checks that the limit data is left alone while the Energy Guard
// controls the CS and when nothing was active
func TestPublish_NothingToState(t *testing.T) {
	c := newTestEEBus(t)
	c.heartbeat.Set(struct{}{})
	c.consumptionLimit = ucapi.LoadLimit{Value: 5000, IsActive: true, IsChangeable: true}
	require.NoError(t, c.run())

	withPublishMocks(t, c) // any call fails the test
	c.publishLimitStates()

	c = newTestEEBus(t)
	require.NoError(t, c.run()) // failsafe without an active limit
	require.Equal(t, StatusFailsafe, c.status())

	withPublishMocks(t, c)
	c.publishLimitStates()
}

// TestPublish_FreshLimitBeforePublication guards that a limit accepted after the CS deactivated
// the previous one is not stated as deactivated.
func TestPublish_FreshLimitBeforePublication(t *testing.T) {
	c := newExpiredEEBus(t)

	lpc, _ := withPublishMocks(t, c) // stating a limit fails the test
	expectLimitWrite(lpc)

	c.consumptionWriteApprovalRequired()
	c.publishLimitStates()
	c.updateConsumptionLimit()

	assert.True(t, c.consumptionLimit.IsActive)
}

// TestPublish_FreshLimitDuringPublication guards that a limit written while a deactivation is
// being stated is approved afterwards, so the deactivation does not overwrite it.
func TestPublish_FreshLimitDuringPublication(t *testing.T) {
	c := newExpiredEEBus(t)

	var stating atomic.Bool
	entered, release := make(chan struct{}), make(chan struct{})

	lpc, _ := withPublishMocks(t, c)
	lpc.EXPECT().SetConsumptionLimit(mock.Anything).RunAndReturn(func(ucapi.LoadLimit) error {
		stating.Store(true)
		close(entered)
		<-release
		stating.Store(false)
		return nil
	}).Once()
	expectLimitWrite(lpc).Run(func(model.MsgCounterType, bool, string) {
		assert.False(t, stating.Load(), "approved while the deactivation is being stated")
	})

	var wg sync.WaitGroup
	wg.Go(c.publishLimitStates)
	<-entered
	wg.Go(c.consumptionWriteApprovalRequired)

	time.Sleep(100 * time.Millisecond) // let the approval run if it is not serialized
	close(release)
	wg.Wait()
	c.updateConsumptionLimit()

	assert.True(t, c.consumptionLimit.IsActive)
}

// TestPublish_FailsafeDeniedWrite covers ATC_COM_PT_CSFS_001 with [LPC-009/3]: in "failsafe
// state" a limit written before the heartbeat returns is denied, and the previous limit is
// still stated as deactivated.
func TestPublish_FailsafeDeniedWrite(t *testing.T) {
	c := newTestEEBus(t)
	c.consumptionLimit = ucapi.LoadLimit{Value: 4000, IsActive: true, IsChangeable: true}
	c.productionLimit = ucapi.LoadLimit{Value: -1000, IsActive: true, IsChangeable: true}

	// heartbeat missing -> failsafe
	require.NoError(t, c.run())
	require.Equal(t, StatusFailsafe, c.status())

	writeLimits(t, c, false)
	assert.False(t, c.consumptionLimit.IsActive)
	assert.False(t, c.productionLimit.IsActive)

	lpc, lpp := withPublishMocks(t, c)
	lpc.EXPECT().SetConsumptionLimit(ucapi.LoadLimit{Value: 4000, IsChangeable: true}).Return(nil).Once()
	lpp.EXPECT().SetProductionLimit(ucapi.LoadLimit{Value: -1000, IsChangeable: true}).Return(nil).Once()
	c.publishLimitStates()
}
