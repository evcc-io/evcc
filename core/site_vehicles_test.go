package core

import (
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/coordinator"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/soc"
	"github.com/evcc-io/evcc/core/vehicle"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// TestPublishVehicleEfficiency guards that a newly learned charge efficiency is published while charging
func TestPublishVehicleEfficiency(t *testing.T) {
	config.Reset()
	t.Cleanup(config.Reset)

	ctrl := gomock.NewController(t)
	log := util.NewLogger("foo")

	v := api.NewMockVehicle(ctrl)
	v.EXPECT().Capacity().Return(10.0).AnyTimes()
	expectVehiclePublish(v)
	require.NoError(t, config.Vehicles().Add(config.NewStaticDevice(config.Named{Name: "published"}, api.Vehicle(v))))

	lp := newTestLoadpoint(api.NewMockCharger(ctrl))
	clck := clock.NewMock()
	lp.clock = clck
	lp.status = api.StatusC
	lp.mode = api.ModeNow
	lp.vehicle = v
	lp.socEstimator = soc.NewEstimator(log, v).WithStore(vehicle.Settings(log, v).ChargeGradient())

	valueChan := make(chan util.Param, 100)
	site := &Site{
		log:         log,
		valueChan:   valueChan,
		coordinator: coordinator.New(log, []api.Vehicle{v}),
	}

	prev := vehicle.Publish
	vehicle.Publish = site.publishVehicles
	t.Cleanup(func() { vehicle.Publish = prev })

	efficiency := func() *float64 {
		var res *float64
		for len(valueChan) > 0 {
			if p := <-valueChan; p.Key == keys.Vehicles {
				res = p.Val.(map[string]vehicleStruct)["published"].Efficiency
			}
		}
		return res
	}

	// nothing learned yet
	site.publishVehicles()
	assert.Nil(t, efficiency())

	// 125 Wh per soc percent of a 10 kWh battery is 80%
	for i := range 41 {
		v.EXPECT().Soc().Return(float64(20+i), nil)
		lp.energyMetrics.Update(float64(i) * 0.125)
		lp.publishSocAndRange()
		clck.Add(time.Hour)
	}

	eff := efficiency()
	require.NotNil(t, eff)
	assert.InDelta(t, 0.8, *eff, 0.02)

	// the last learned value is published, not an earlier one
	learned, _ := vehicle.Settings(log, v).ChargeGradient().Get().Efficiency(10e3)
	assert.Equal(t, learned, *eff)
}
