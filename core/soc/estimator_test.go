package soc

import (
	"sync"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

func TestRemainingChargeDuration(t *testing.T) {
	ctrl := gomock.NewController(t)
	vehicle := api.NewMockVehicle(ctrl)
	// 8.5 kWh userBatCap => 10 kWh virtualBatCap (at 85% efficiency)
	vehicle.EXPECT().Capacity().Return(float64(8.5))

	ce := NewEstimator(util.NewLogger("foo"), vehicle)
	ce.vehicleSoc = 20.0

	chargePower := 1000.0
	targetSoc := 80.0

	if remaining := ce.RemainingChargeDuration(targetSoc, chargePower); remaining != 6*time.Hour {
		t.Errorf("wrong remaining charge duration: %v", remaining)
	}
}

func TestSocEstimation(t *testing.T) {
	ctrl := gomock.NewController(t)
	vehicle := api.NewMockVehicle(ctrl)

	// 8.5 kWh user battery capacity is converted to initial value of 10 kWh virtual capacity (at 85% efficiency)
	vehicle.EXPECT().Capacity().Return(8.5).AnyTimes()

	ce := NewEstimator(util.NewLogger("foo"), vehicle)

	tc := []struct {
		chargedEnergy   float64
		vehicleSoc      float64
		estimatedSoc    float64
		virtualCapacity float64
	}{
		{0, 0.0, 0.0, 10000},
		{0, 20.0, 20.0, 10000},
		{123, 20.0, 21.23, 10000},
		{1000, 20.0, 30.0, 10000},
		{1100, 31.0, 31.0, 10000},
		{1200, 32.0, 32.0, 10000},
		{1900, 39.0, 39.0, 10000},
		{2000, 40.0, 40.0, 10000},
		{6000, 80.0, 80.0, 10000},
		{0, 25.0, 25.0, 10000},
		{2500, 25.0, 50.0, 10000},
		{0, 50.0, 50.0, 10000}, // -10000
		{4990, 50.0, 99.9, 10000},
		{5000, 50.0, 100.0, 10000},
		{5001, 50.0, 100.0, 10000},
		{0, 20.0, 20.0, 10000},
		{1000, 30.0, 30.0, 10000},
		{3550, 60.0, 60.0, 8875}, // 85 Wh/% over 30% adds to the 100 Wh/% learned before, which counts as 10%
	}

	for _, tc := range tc {
		t.Logf("%+v", tc)

		soc := ce.Soc(&tc.vehicleSoc, tc.chargedEnergy)

		// validate soc/capacity estimate
		assert.Equal(t, tc.estimatedSoc, soc, "estimated soc")
		assert.Equal(t, tc.virtualCapacity, ce.virtualCapacity(), "virtual capacity")

		// validate duration estimate
		chargePower := 1e3
		targetSoc := 100.0
		remainingHours := (float64(targetSoc) - soc) / 100 * tc.virtualCapacity / chargePower
		remainingDuration := time.Duration(float64(time.Hour) * remainingHours).Round(time.Second)

		assert.Equal(t, remainingDuration, ce.RemainingChargeDuration(targetSoc, chargePower), "remaining duration")
	}
}

type gradientStore struct{ Gradient }

func (s *gradientStore) Get() Gradient { return s.Gradient }

func (s *gradientStore) Set(g Gradient) error {
	s.Gradient = g
	return nil
}

func TestGradientLearning(t *testing.T) {
	ctrl := gomock.NewController(t)
	vehicle := api.NewMockVehicle(ctrl)
	vehicle.EXPECT().Capacity().Return(8.5).AnyTimes() // default 100 Wh/%

	store := new(gradientStore)
	ce := NewEstimator(util.NewLogger("foo"), vehicle).WithStore(store)

	// charges a session with the given gradient from 20% via an anchor at 21%
	charge := func(perSoc, socDiff float64) {
		ce.Reset()
		for _, s := range []struct{ soc, energy float64 }{{20, 0}, {21, perSoc}, {21 + socDiff, perSoc * (1 + socDiff)}} {
			ce.Soc(&s.soc, s.energy)
		}
	}

	// sessions count with their soc increase, the default with 10%
	charge(120, 40)
	assert.Equal(t, Gradient{Energy: 1000 + 4800, Soc: 50}, store.Gradient)
	charge(120, 40)
	assert.Equal(t, Gradient{Energy: 1000 + 9600, Soc: 90}, store.Gradient)

	// the restored gradient starts the next session
	ce.Reset()
	assert.InDelta(t, 10600.0/90*100, ce.VirtualCapacity(), 1e-9)

	// sums stay bounded, so older sessions fade
	for range 20 {
		charge(110, 80)
	}
	assert.InDelta(t, maxSoc, store.Soc, 1e-9)
	assert.InDelta(t, 110, store.Energy/store.Soc, 0.01)

	// the running session outweighs the learned gradient, the stored value keeps its full weight
	charge(130, 20)
	assert.InDelta(t, 123.33*100, ce.VirtualCapacity(), 1)
	assert.InDelta(t, 111.82, store.Energy/store.Soc, 0.01)

	// an implausible measurement is not learned
	before := store.Gradient
	charge(1000, 40)
	assert.Equal(t, before, store.Gradient)

	// a learned gradient above the configured capacity is used, not clamped
	*store = gradientStore{Gradient{Energy: 8000, Soc: 100}} // 80 Wh/%, efficiency 106%
	ce.Reset()
	assert.Equal(t, 8000.0, ce.VirtualCapacity())
}

func TestMissingSoc(t *testing.T) {
	ctrl := gomock.NewController(t)
	vehicle := api.NewMockVehicle(ctrl)
	vehicle.EXPECT().Capacity().Return(8.5)

	ce := NewEstimator(util.NewLogger("foo"), vehicle)

	// missing soc without any prior sample keeps the zero estimate
	assert.Equal(t, 0.0, ce.Soc(nil, 100))

	soc := 20.0
	assert.Equal(t, 20.0, ce.Soc(&soc, 0))
	assert.Equal(t, 21.0, ce.Soc(&soc, 100))

	// missing soc extrapolates from charged energy and must not corrupt the sampled state
	assert.Equal(t, 22.0, ce.Soc(nil, 200))
	assert.Equal(t, 22.0, ce.Soc(&soc, 200))

	// energy reset while soc is missing keeps the estimate (monotonic clamp)
	assert.Equal(t, 22.0, ce.Soc(nil, 50))

	// resample the baseline at a higher energy, then reset the energy below it:
	// the reset guard must hold the estimate
	soc = 25.0
	assert.Equal(t, 25.0, ce.Soc(&soc, 400))
	assert.Equal(t, 25.0, ce.Soc(nil, 50))

	// extrapolation resumes once the energy passes the sampled baseline again
	assert.Equal(t, 26.0, ce.Soc(nil, 500))
}

func TestMissingSocFromZero(t *testing.T) {
	ctrl := gomock.NewController(t)
	vehicle := api.NewMockVehicle(ctrl)
	vehicle.EXPECT().Capacity().Return(8.5)

	ce := NewEstimator(util.NewLogger("foo"), vehicle)

	// a fetched soc of exactly 0% must still enable extrapolation
	soc := 0.0
	assert.Equal(t, 0.0, ce.Soc(&soc, 0))
	assert.Equal(t, 1.0, ce.Soc(nil, 100))

	// the first sample seeds the energy baseline: a 0% soc at nonzero session
	// energy must not jump ahead by the pre-baseline energy
	vehicle.EXPECT().Capacity().Return(8.5)
	ce = NewEstimator(util.NewLogger("foo"), vehicle)
	assert.Equal(t, 0.0, ce.Soc(&soc, 5000))
	assert.Equal(t, 1.0, ce.Soc(nil, 5100))
}

func TestImprovedEstimatorRemainingChargeDuration(t *testing.T) {
	ctrl := gomock.NewController(t)
	vehicle := api.NewMockVehicle(ctrl)

	// https://github.com/evcc-io/evcc/pull/7510#issuecomment-1512688548
	// Updated for 85% charge efficiency (previously 90%)
	tc := []struct {
		capacity    float64
		soc         float64
		targetsoc   float64
		chargePower float64
		duration    time.Duration
	}{
		{0.75, 10, 60, 300, 1*time.Hour + 28*time.Minute + 14*time.Second},
		{0.75, 50, 100, 300, 1*time.Hour + 28*time.Minute + 14*time.Second},
		{17, 10, 60, 7 * 1e3, 1*time.Hour + 25*time.Minute + 43*time.Second},
		{17, 50, 100, 7 * 1e3, 1*time.Hour + 33*time.Minute + 35*time.Second},
		{50, 10, 60, 11 * 1e3, 2*time.Hour + 40*time.Minute + 26*time.Second},
		{50, 50, 100, 11 * 1e3, 3*time.Hour + 7*time.Minute + 43*time.Second},
		{80, 10, 60, 22 * 1e3, 2*time.Hour + 8*time.Minute + 21*time.Second},
		{80, 50, 100, 22 * 1e3, 2*time.Hour + 58*time.Minute + 34*time.Second},
	}

	for _, tc := range tc {
		t.Log(tc)

		vehicle.EXPECT().Capacity().Return(tc.capacity)

		ce := NewEstimator(util.NewLogger("foo"), vehicle)
		ce.vehicleSoc = tc.soc

		assert.Equal(t, tc.duration, ce.RemainingChargeDuration(tc.targetsoc, tc.chargePower))
	}
}

func TestEstimatorConcurrentAccess(t *testing.T) {
	ctrl := gomock.NewController(t)
	vehicle := api.NewMockVehicle(ctrl)
	vehicle.EXPECT().Capacity().Return(float64(50))

	ce := NewEstimator(util.NewLogger("foo"), vehicle)

	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 100 {
			soc := float64(20 + i/10)
			ce.Soc(&soc, float64(i)*100)
		}
	})
	wg.Go(func() {
		for range 100 {
			ce.RemainingChargeDuration(80, 11000)
			ce.RemainingChargeEnergy(80)
		}
	})
	wg.Go(func() {
		for range 10 {
			ce.Reset()
		}
	})
	wg.Wait()
}
