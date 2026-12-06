package eebus

import (
	"errors"
	"sync"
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

// expireConsumptionLimit moves the activation of the consumption limit back past its duration
func expireConsumptionLimit(c *EEBus) {
	activated := time.Now().Add(-c.consumptionLimit.Duration - time.Second)
	c.consumptionLimitActivated = &activated
}

// TestPublish_DurationExpired covers [LPC-007] and ATC_COM_PT_CSTransition6_001: when the
// duration of an active limit expires the CS deactivates the limit it states to the
// Energy Guard and removes the expired duration.
func TestPublish_DurationExpired(t *testing.T) {
	c := newTestEEBus(t)
	c.heartbeat.Set(struct{}{})

	c.consumptionLimit = ucapi.LoadLimit{Value: 5000, IsActive: true, IsChangeable: true, Duration: time.Minute}
	require.NoError(t, c.run())
	assertConsumptionLimit(t, c, 5000)

	expireConsumptionLimit(c)
	require.NoError(t, c.run())
	assertConsumptionLimit(t, c, 0)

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
	require.Equal(t, StatusFailsafe, c.status)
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
	require.Equal(t, StatusInit, c.status)

	c.consumptionLimit = ucapi.LoadLimit{Value: 5000, IsActive: true, IsChangeable: true}
	c.limitReceived = time.Now()

	c.statusUpdated = time.Now().Add(-failsafeReleaseTimeout)
	require.NoError(t, c.run())
	require.Equal(t, StatusAutonomous, c.status)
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
	require.Equal(t, StatusFailsafe, c.status)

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
	require.Equal(t, StatusFailsafe, c.status)

	withPublishMocks(t, c)
	c.publishLimitStates()
}

// TestPublish_FreshLimitStaysActive guards that a limit accepted after the CS deactivated the
// previous one is not stated as deactivated, whether it arrives before or during publication.
func TestPublish_FreshLimitStaysActive(t *testing.T) {
	for _, tc := range []struct {
		name   string
		during bool // write arrives while the deactivation is being stated
	}{
		{"write before publication", false},
		{"write during publication", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestEEBus(t)
			c.heartbeat.Set(struct{}{})

			// the previous limit expires and is to be stated as deactivated
			c.consumptionLimit = ucapi.LoadLimit{Value: 4000, IsActive: true, IsChangeable: true, Duration: time.Minute}
			require.NoError(t, c.run())
			expireConsumptionLimit(c)
			require.NoError(t, c.run())
			require.True(t, c.unpublished.consumption)

			var (
				mu     sync.Mutex
				stated []string // changes of the stated limit in order
			)
			record := func(s string) {
				mu.Lock()
				defer mu.Unlock()
				stated = append(stated, s)
			}

			entered, release := make(chan struct{}), make(chan struct{})

			lpc, _ := withPublishMocks(t, c)
			lpc.EXPECT().PendingConsumptionLimits().Return(map[model.MsgCounterType]ucapi.LoadLimit{
				1: {Value: 5000, IsActive: true, IsChangeable: true},
			}).Once()
			lpc.EXPECT().ApproveOrDenyConsumptionLimit(model.MsgCounterType(1), true, "").Run(func(model.MsgCounterType, bool, string) {
				record("approve")
			}).Once()
			lpc.EXPECT().SetConsumptionLimit(mock.Anything).RunAndReturn(func(ucapi.LoadLimit) error {
				if tc.during {
					close(entered)
					<-release
				}
				record("deactivate")
				return nil
			}).Maybe()

			if !tc.during {
				c.consumptionWriteApprovalRequired()
				c.publishLimitStates()
			} else {
				var wg sync.WaitGroup
				wg.Go(c.publishLimitStates)
				<-entered

				done := make(chan struct{})
				wg.Go(func() {
					c.consumptionWriteApprovalRequired()
					close(done)
				})
				select {
				case <-done:
				case <-time.After(100 * time.Millisecond):
				}

				close(release)
				wg.Wait()
			}

			mu.Lock()
			defer mu.Unlock()
			require.NotEmpty(t, stated)
			assert.Equal(t, "approve", stated[len(stated)-1], "stated: %v", stated)
			assert.True(t, c.consumptionLimit.IsActive)
		})
	}
}
