package core

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/cmd/shutdown"
	"github.com/evcc-io/evcc/core/coordinator"
	"github.com/evcc-io/evcc/core/session"
	"github.com/evcc-io/evcc/core/settings"
	"github.com/evcc-io/evcc/core/vehicle"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestLoadpointContextEndsPipe(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	config.Reset()

	publish, owner := vehicle.Publish, vehicle.Owner
	t.Cleanup(func() { vehicle.Publish, vehicle.Owner = publish, owner })

	// the bubble only completes once the pipe goroutine has ended
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		charger := api.NewMockCharger(gomock.NewController(t))
		charger.EXPECT().Enabled().Return(false, nil)

		lp := NewLoadpoint(util.NewLogger("foo"), settings.NewMemorySettings())
		lp.ctx = ctx
		lp.charger = charger

		site := NewSite()
		site.loadpoints = []*Loadpoint{lp}
		site.tariffs = new(tariff.Tariffs)
		site.coordinator = coordinator.New(site.log, nil)

		valueChan := make(chan util.Param)
		defer close(valueChan)
		var last util.Param
		go func() {
			for p := range valueChan {
				last = p
			}
		}()

		site.Prepare(valueChan, nil)

		lp.publish("foo", 1)
		synctest.Wait()
		assert.Equal(t, "foo", last.Key)

		cancel()
		synctest.Wait()

		// site keeps updating the loadpoint, must not block
		lp.publish("bar", 1)
		lp.pushEvent(evChargeStart)
		synctest.Wait()
		assert.Equal(t, "foo", last.Key)

		close(site.valueChan)
		synctest.Wait()
	})
}

func TestLoadpointContextFinalizesSession(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	config.Reset()

	ctx, cancel := context.WithCancel(shutdown.Context())
	defer cancel()

	rater := api.NewMockChargeRater(gomock.NewController(t))
	rater.EXPECT().ChargedEnergy().Return(2.0, nil).Times(1)

	lp := NewLoadpoint(util.NewLogger("foo"), settings.NewMemorySettings())
	lp.ctx = ctx
	lp.chargeRater = rater
	lp.chargeMeter = newChargeMeter(nil)

	require.NoError(t, NewSite().Boot(util.NewLogger("foo"), []*Loadpoint{lp}, new(tariff.Tariffs)))

	lp.createSession()
	lp.updateSession(sessionStart(lp))

	finished := func() bool {
		var res session.Session
		require.NoError(t, db.Instance.First(&res).Error)
		return !res.Finished.IsZero() && res.ChargedEnergy == 2
	}
	require.False(t, finished())

	cancel()
	require.Eventually(t, finished, 5*time.Second, 10*time.Millisecond)
}
