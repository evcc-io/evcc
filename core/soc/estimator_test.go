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
		{1000, 50.0, 50.0, 8500}, // cap virtual capacity minimum to physical capacity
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

type gradientStore struct{ gradient float64 }

func (s *gradientStore) GetChargeGradient() float64  { return s.gradient }
func (s *gradientStore) SetChargeGradient(g float64) { s.gradient = g }

// charge simulates a session charging from soc 20% at the given efficiency
func charge(ce *Estimator, efficiency float64, socs ...float64) {
	for _, soc := range socs {
		ce.Soc(&soc, (soc-20)*10e3/efficiency/100)
	}
}

func TestEstimatorStoredGradient(t *testing.T) {
	ctrl := gomock.NewController(t)
	vehicle := api.NewMockVehicle(ctrl)
	vehicle.EXPECT().Capacity().Return(float64(10)).AnyTimes()

	store := new(gradientStore)
	ce := NewEstimator(util.NewLogger("foo"), vehicle).WithStore(store)
	assert.InDelta(t, 10e3/ChargeEfficiency/100, ce.energyPerSocStep, 1e-9, "default without stored value")

	// first session stores the measured gradient as is, but only from minStoreSocDiff on
	charge(ce, 0.95, 20, 35)
	assert.Zero(t, store.gradient, "not stored below minStoreSocDiff")
	charge(ce, 0.95, 50)
	assert.InDelta(t, 10e3/0.95/100, store.gradient, 1e-9)

	// next session starts from the stored gradient
	ce.Reset()
	assert.InDelta(t, 10e3/0.95/100, ce.energyPerSocStep, 1e-9)

	// one averaging step per session anchored at the session start value, weighted by soc increase
	prev := store.gradient
	charge(ce, 0.85, 20, 45, 60)
	assert.InDelta(t, 0.8*prev+0.2*10e3/0.85/100, store.gradient, 1e-9, "40% soc increase")

	ce.Reset()
	prev = store.gradient
	charge(ce, 0.9, 20, 100)
	assert.InDelta(t, 0.65*prev+0.35*10e3/0.9/100, store.gradient, 1e-9, "weight capped")

	// gradient is stored uncapped, capacity cap only applies to the estimate
	store.gradient = 0
	ce.Reset()
	charge(ce, 1.1, 20, 50)
	assert.InDelta(t, 10e3/1.1/100, store.gradient, 1e-9)
	assert.Equal(t, 10e3, ce.virtualCapacity())
}

func TestEstimatorImplausibleGradient(t *testing.T) {
	ctrl := gomock.NewController(t)
	vehicle := api.NewMockVehicle(ctrl)
	vehicle.EXPECT().Capacity().Return(float64(10)).AnyTimes()

	// stored gradient implying 30% efficiency is ignored
	store := &gradientStore{gradient: 10e3 / 0.3 / 100}
	ce := NewEstimator(util.NewLogger("foo"), vehicle).WithStore(store)
	assert.InDelta(t, 10e3/ChargeEfficiency/100, ce.energyPerSocStep, 1e-9)

	// too low efficiency is neither applied nor stored
	store.gradient = 0
	ce.Reset()
	charge(ce, 0.3, 20, 50)
	assert.InDelta(t, 10e3/ChargeEfficiency/100, ce.energyPerSocStep, 1e-9)
	assert.Zero(t, store.gradient)

	// too high efficiency is capped by the physical capacity but not stored
	ce.Reset()
	charge(ce, 1.5, 20, 50)
	assert.Equal(t, 10e3, ce.virtualCapacity())
	assert.Zero(t, store.gradient)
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
