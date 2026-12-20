package soc

import (
	"math"
	"sync"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	for _, tc := range []struct {
		name       string
		res        float64 // vehicle soc resolution in %
		poll       int     // energy steps of 50 Wh between vehicle soc updates
		efficiency float64
		maxJump    float64 // largest estimate increase between two steps in %
		maxErr     float64 // largest deviation from the true soc in %
		maxGrad    float64 // largest relative gradient change between two steps
	}{
		{"fine", 1, 1, 0.92, 0.5, 1, 0.02},
		{"fine, low efficiency", 1, 1, 0.78, 0.5, 1, 0.02},
		{"fine, rare", 1, 20, 0.92, 0.5, 1.5, 0.05},
		{"coarse, rare", 5, 60, 0.92, 5, 5.5, 0.1},
		{"coarse, rare, high efficiency", 5, 60, 0.98, 5, 5.5, 0.15},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			vehicle := api.NewMockVehicle(ctrl)
			vehicle.EXPECT().Capacity().Return(50.0).AnyTimes()

			ce := NewEstimator(util.NewLogger("foo"), vehicle)

			var prev float64
			prevGradient := ce.energyPerSocStep

			for i := range 4000 {
				energy := float64(i) * 50
				trueSoc := min(20.3+energy*tc.efficiency/500, 100)

				var soc float64
				if i%tc.poll == 0 {
					vehicleSoc := math.Floor(trueSoc/tc.res) * tc.res
					soc = ce.Soc(&vehicleSoc, energy)
					require.GreaterOrEqual(t, soc, vehicleSoc, "never below vehicle soc")
				} else {
					soc = ce.Soc(nil, energy)
				}

				if i > 0 {
					require.GreaterOrEqual(t, soc, prev, "monotonic")
					require.LessOrEqual(t, soc-prev, tc.maxJump, "jump at %.1fkWh", energy/1e3)
				}
				require.InDelta(t, trueSoc, soc, tc.maxErr, "deviation at %.1fkWh", energy/1e3)
				require.InDelta(t, 0, ce.energyPerSocStep/prevGradient-1, tc.maxGrad, "gradient change at %.1fkWh", energy/1e3)

				prev = soc
				prevGradient = ce.energyPerSocStep
			}

			assert.InDelta(t, 500/tc.efficiency, ce.energyPerSocStep, 500/tc.efficiency*0.05, "learned gradient")
		})
	}
}

func TestSocDischarge(t *testing.T) {
	ctrl := gomock.NewController(t)
	vehicle := api.NewMockVehicle(ctrl)
	vehicle.EXPECT().Capacity().Return(8.5)

	ce := NewEstimator(util.NewLogger("foo"), vehicle)

	soc := 30.0
	ce.Soc(&soc, 0)
	assert.Equal(t, 32.0, ce.Soc(&soc, 200))

	// lower vehicle soc is followed
	soc = 25
	assert.Equal(t, 25.0, ce.Soc(&soc, 200))
	assert.Equal(t, 26.0, ce.Soc(&soc, 300))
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

// charge simulates a session charging in 1% steps from 20% at the given gradient
func charge(ce *Estimator, gradient, to float64) {
	for soc := 20.0; soc <= to; soc++ {
		ce.Soc(&soc, (soc-20)*gradient)
	}
}

func TestEstimatorBlendedGradient(t *testing.T) {
	ctrl := gomock.NewController(t)
	vehicle := api.NewMockVehicle(ctrl)
	vehicle.EXPECT().Capacity().Return(float64(10)).AnyTimes()

	prior := 10e3 / ChargeEfficiency / 100
	measured := 10e3 / 0.95 / 100

	store := new(gradientStore)
	ce := NewEstimator(util.NewLogger("foo"), vehicle).WithStore(store)
	assert.InDelta(t, prior, ce.energyPerSocStep, 1e-9)

	// measured from the first soc change at 21%, weighted by soc increase beyond the 1% resolution
	charge(ce, measured, 23)
	assert.InDelta(t, (defaultPriorWeight*prior+measured)/(defaultPriorWeight+1), ce.energyPerSocStep, 1e-9)
	assert.Zero(t, store.gradient, "not stored below minStoreSocDiff")

	charge(ce, measured, 31)
	assert.InDelta(t, (defaultPriorWeight*prior+9*measured)/(defaultPriorWeight+9), ce.energyPerSocStep, 1e-9)
}

func TestEstimatorStoredGradient(t *testing.T) {
	ctrl := gomock.NewController(t)
	vehicle := api.NewMockVehicle(ctrl)
	vehicle.EXPECT().Capacity().Return(float64(10)).AnyTimes()

	prior := 10e3 / ChargeEfficiency / 100
	g95 := 10e3 / 0.95 / 100
	g85 := 10e3 / 0.85 / 100

	store := new(gradientStore)
	ce := NewEstimator(util.NewLogger("foo"), vehicle).WithStore(store)

	// first session stores the blended gradient: 38% beyond resolution from 21% to 60%
	charge(ce, g95, 60)
	first := (defaultPriorWeight*prior + 38*g95) / (defaultPriorWeight + 38)
	assert.InDelta(t, first, store.gradient, 1e-9)

	// next session starts from the stored gradient
	ce.Reset()
	assert.InDelta(t, first, ce.energyPerSocStep, 1e-9)

	// one averaging step per session anchored at the session start value
	charge(ce, g85, 60)
	assert.InDelta(t, (learnedPriorWeight*first+38*g85)/(learnedPriorWeight+38), ce.energyPerSocStep, 1e-9)
	assert.InDelta(t, (storedWeight*first+38*g85)/(storedWeight+38), store.gradient, 1e-9)

	// gradient is stored uncapped, capacity cap only applies to the estimate
	store.gradient = 0
	ce.Reset()
	g110 := 10e3 / 1.1 / 100
	charge(ce, g110, 60)
	assert.InDelta(t, (defaultPriorWeight*prior+38*g110)/(defaultPriorWeight+38), store.gradient, 1e-9)
	assert.Equal(t, 10e3, ce.virtualCapacity())
}

func TestEstimatorImplausibleGradient(t *testing.T) {
	ctrl := gomock.NewController(t)
	vehicle := api.NewMockVehicle(ctrl)
	vehicle.EXPECT().Capacity().Return(float64(10)).AnyTimes()

	prior := 10e3 / ChargeEfficiency / 100

	// stored gradient implying 30% efficiency is ignored
	store := &gradientStore{gradient: 10e3 / 0.3 / 100}
	ce := NewEstimator(util.NewLogger("foo"), vehicle).WithStore(store)
	assert.InDelta(t, prior, ce.energyPerSocStep, 1e-9)

	// implausible session gradients are neither applied nor stored
	for _, efficiency := range []float64{0.3, 1.5} {
		store.gradient = 0
		ce.Reset()
		charge(ce, 10e3/efficiency/100, 60)
		assert.InDelta(t, prior, ce.energyPerSocStep, 1e-9)
		assert.Zero(t, store.gradient)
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
