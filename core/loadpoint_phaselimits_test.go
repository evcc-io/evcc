package core

import (
	"math"
	"testing"
	"time"

	evbus "github.com/asaskevich/EventBus"
	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/grid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// charger selecting 3p from 4500 W on, with a 11 kW maximum
var (
	gapMax1p = 4349.0 / grid.Voltage
	gapMin3p = 4500.0 / (3 * grid.Voltage)
	gapMax3p = 11000.0 / (3 * grid.Voltage)
)

type gapLimiter struct{}

func (gapLimiter) GetPhaseMinMaxCurrent(phases int) (float64, float64, error) {
	if phases == 1 {
		return 6, gapMax1p, nil
	}
	return gapMin3p, gapMax3p, nil
}

// millisCharger avoids rounding to full amps
type millisCharger struct{}

func (millisCharger) MaxCurrentMillis(float64) error { return nil }

type gapCharger struct {
	*api.MockCharger
	*api.MockPhaseSwitcher
	gapLimiter
	millisCharger
}

func newGapCharger(ctrl *gomock.Controller) *gapCharger {
	return &gapCharger{
		MockCharger:       api.NewMockCharger(ctrl),
		MockPhaseSwitcher: api.NewMockPhaseSwitcher(ctrl),
	}
}

func TestEffectiveCurrentLimitsPhaseDependent(t *testing.T) {
	ctrl := gomock.NewController(t)

	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.charger = newGapCharger(ctrl)
	lp.minCurrent = 6
	lp.maxCurrent = 32

	limits := lp.effectiveCurrentLimits()
	assert.Equal(t, 6.0, limits.minCurrent(1), "min 1p")
	assert.Equal(t, gapMax1p, limits.maxCurrent(1), "max 1p")
	assert.Equal(t, gapMin3p, limits.minCurrent(3), "min 3p")
	assert.Equal(t, gapMax3p, limits.maxCurrent(3), "max 3p")

	lp.phases = 1
	assert.Equal(t, 6.0, lp.effectiveMinCurrent(), "active min 1p")
	assert.Equal(t, gapMax1p, lp.effectiveMaxCurrent(), "active max 1p")

	lp.phases = 3
	assert.Equal(t, gapMin3p, lp.effectiveMinCurrent(), "active min 3p")
	assert.Equal(t, gapMax3p, lp.effectiveMaxCurrent(), "active max 3p")

	assert.InDelta(t, 1380, lp.EffectiveMinPower(), 1e-6, "min power")
	assert.InDelta(t, 11000, lp.EffectiveMaxPower(), 1e-6, "max power")

	// fixed 1p is limited by the 1p maximum
	lp.phasesConfigured = 1
	assert.InDelta(t, 4349, lp.EffectiveMaxPower(), 1e-6, "max power fixed 1p")
}

type gapPowerLimiter struct{}

func (gapPowerLimiter) GetPhaseMinMaxPower(phases int) (float64, float64, error) {
	if phases == 1 {
		return 1380, 4349, nil
	}
	return 4500, 11000, nil
}

func TestEffectiveCurrentLimitsPhasePower(t *testing.T) {
	ctrl := gomock.NewController(t)

	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.maxCurrent = 32
	lp.charger = struct {
		*api.MockCharger
		*api.MockPhaseSwitcher
		gapPowerLimiter
		millisCharger
	}{
		api.NewMockCharger(ctrl),
		api.NewMockPhaseSwitcher(ctrl),
		gapPowerLimiter{},
		millisCharger{},
	}

	limits := lp.effectiveCurrentLimits()
	assert.Equal(t, 6.0, limits.minCurrent(1), "min 1p")
	assert.Equal(t, gapMax1p, limits.maxCurrent(1), "max 1p")
	assert.Equal(t, gapMin3p, limits.minCurrent(3), "min 3p")
	assert.Equal(t, gapMax3p, limits.maxCurrent(3), "max 3p")

	assert.InDelta(t, 1380, lp.EffectiveMinPower(), 1e-6, "min power")
	assert.InDelta(t, 11000, lp.EffectiveMaxPower(), 1e-6, "max power")
}

// coarse chargers round native min currents and currents derived from power up, never a native max
func TestEffectiveCurrentLimitsCoarse(t *testing.T) {
	ctrl := gomock.NewController(t)

	for _, tc := range []struct {
		desc     string
		charger  api.Charger
		min, max [3]float64
	}{
		{"native current", struct {
			*api.MockCharger
			gapLimiter
		}{api.NewMockCharger(ctrl), gapLimiter{}},
			[3]float64{6, 7, 7}, [3]float64{gapMax1p, gapMax3p, gapMax3p}},
		{"derived from power", struct {
			*api.MockCharger
			gapPowerLimiter
		}{api.NewMockCharger(ctrl), gapPowerLimiter{}},
			[3]float64{6, 10, 7}, [3]float64{19, 24, 16}},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			lp := NewLoadpoint(util.NewLogger("foo"), nil)
			lp.maxCurrent = 32
			lp.charger = tc.charger

			require.True(t, lp.coarseCurrent())
			assert.Equal(t, currentLimits{min: tc.min, max: tc.max}, lp.effectiveCurrentLimits())
		})
	}
}

type invalidPhaseLimiter struct{}

func (invalidPhaseLimiter) GetPhaseMinMaxCurrent(int) (float64, float64, error) {
	return math.NaN(), math.Inf(1), nil
}

func (invalidPhaseLimiter) GetPhaseMinMaxPower(int) (float64, float64, error) {
	return -1, math.NaN(), nil
}

// invalid per phase limits are unset
func TestEffectiveCurrentLimitsPhaseInvalid(t *testing.T) {
	ctrl := gomock.NewController(t)

	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.charger = struct {
		*api.MockCharger
		*api.MockPhaseSwitcher
		invalidPhaseLimiter
		millisCharger
	}{
		api.NewMockCharger(ctrl),
		api.NewMockPhaseSwitcher(ctrl),
		invalidPhaseLimiter{},
		millisCharger{},
	}

	assert.Equal(t, uniformCurrentLimits(6, 16), lp.effectiveCurrentLimits())
}

func TestEffectivePowerLimiterPhaseSwitching(t *testing.T) {
	ctrl := gomock.NewController(t)

	powerLimiter := api.NewMockPowerLimiter(ctrl)
	powerLimiter.EXPECT().GetMinMaxPower().Return(1380.0, 11000.0, nil).AnyTimes()

	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.maxCurrent = 32
	lp.charger = struct {
		*api.MockCharger
		*api.MockPhaseSwitcher
		api.PowerLimiter
		millisCharger
	}{
		api.NewMockCharger(ctrl),
		api.NewMockPhaseSwitcher(ctrl),
		powerLimiter,
		millisCharger{},
	}

	limits := lp.effectiveCurrentLimits()
	assert.Equal(t, 6.0, limits.minCurrent(1), "min 1p")
	assert.Equal(t, 32.0, limits.maxCurrent(1), "max 1p")
	assert.Equal(t, gapMax3p, limits.maxCurrent(3), "max 3p")
}

// charger reporting a current and a power range, the power range dominates on 3p
func TestEffectiveCurrentLimitsCurrentAndPower(t *testing.T) {
	ctrl := gomock.NewController(t)

	currentLimiter := api.NewMockCurrentLimiter(ctrl)
	currentLimiter.EXPECT().GetMinMaxCurrent().Return(6.0, 20.0, nil).AnyTimes()

	powerLimiter := api.NewMockPowerLimiter(ctrl)
	powerLimiter.EXPECT().GetMinMaxPower().Return(1515.0, 11000.0, nil).AnyTimes()

	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.maxCurrent = 32
	lp.charger = struct {
		*api.MockCharger
		*api.MockPhaseSwitcher
		api.CurrentLimiter
		api.PowerLimiter
		millisCharger
	}{
		api.NewMockCharger(ctrl),
		api.NewMockPhaseSwitcher(ctrl),
		currentLimiter,
		powerLimiter,
		millisCharger{},
	}

	limits := lp.effectiveCurrentLimits()
	assert.Equal(t, 1515/grid.Voltage, limits.minCurrent(1), "min 1p")
	assert.Equal(t, 20.0, limits.maxCurrent(1), "max 1p")
	assert.Equal(t, 6.0, limits.minCurrent(3), "min 3p")
	assert.Equal(t, 11000/(3*grid.Voltage), limits.maxCurrent(3), "max 3p")

	assert.InDelta(t, 1515, lp.EffectiveMinPower(), 1e-6, "min power")
	assert.InDelta(t, 11000, lp.EffectiveMaxPower(), 1e-6, "max power")
}

func TestPvScalePhasesPhaseDependentLimits(t *testing.T) {
	for _, tc := range []struct {
		desc                   string
		phases                 int
		chargePower, sitePower float64
		res, toPhases          int
	}{
		{"3p, below 3p min", 3, 4400, 100, 1, 1},
		{"3p, above 3p min", 3, 4600, 0, 0, 3},
		{"1p, below 1p max", 1, 4200, -100, 0, 1},
		{"1p, above 1p max, below 3p min", 1, 4300, -100, 0, 1},
		{"1p, above 1p max and 3p min", 1, 4400, -200, 3, 3},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			charger := newGapCharger(ctrl)

			clck := clock.NewMock()
			clck.Add(time.Hour)

			lp := &Loadpoint{
				log:            util.NewLogger("foo"),
				bus:            evbus.New(),
				wakeUpTimer:    NewTimer(),
				clock:          clck,
				charger:        charger,
				minCurrent:     6,
				maxCurrent:     32,
				phases:         tc.phases,
				measuredPhases: tc.phases,
				chargePower:    tc.chargePower,
				status:         api.StatusC,
				enabled:        true,
				phaseTimer:     elapsed,
			}

			if tc.res != 0 {
				if tc.toPhases == 3 {
					charger.MockCharger.EXPECT().MaxCurrent(gomock.Any()).Return(nil).AnyTimes()
				}
				charger.MockPhaseSwitcher.EXPECT().Phases1p3p(tc.toPhases).Return(nil)
			}

			require.Equal(t, tc.res, lp.pvScalePhases(tc.sitePower, 0, lp.effectiveCurrentLimits(), true))
			require.Equal(t, tc.toPhases, lp.phases)
		})
	}
}

// powerMinLimiter has a 1p min above the 3p min
type powerMinLimiter struct{}

func (powerMinLimiter) GetMinMaxCurrent() (float64, float64, error) { return 6, 20, nil }
func (powerMinLimiter) GetMinMaxPower() (float64, float64, error)   { return 1515, 11000, nil }

func TestScalePhasesKeepsActiveMinCurrent(t *testing.T) {
	ctrl := gomock.NewController(t)
	charger := &struct {
		*api.MockCharger
		*api.MockPhaseSwitcher
		powerMinLimiter
		millisCharger
	}{api.NewMockCharger(ctrl), api.NewMockPhaseSwitcher(ctrl), powerMinLimiter{}, millisCharger{}}

	lp := &Loadpoint{
		log:            util.NewLogger("foo"),
		bus:            evbus.New(),
		wakeUpTimer:    NewTimer(),
		clock:          clock.NewMock(),
		charger:        charger,
		minCurrent:     6,
		maxCurrent:     32,
		phases:         1,
		measuredPhases: 1,
		offeredCurrent: 20,
		status:         api.StatusC,
		enabled:        true,
	}

	limits := lp.effectiveCurrentLimits()
	require.Greater(t, limits.minCurrent(1), limits.minCurrent(3))

	charger.MockPhaseSwitcher.EXPECT().Phases1p3p(3).Return(nil)

	require.NoError(t, lp.scalePhases(3))
	assert.True(t, lp.enabled)
	assert.Equal(t, 3, lp.phases)
	assert.InDelta(t, limits.minCurrent(1), lp.offeredCurrent, 1e-9)
}

func TestPvEnablePhasesPhaseDependentLimits(t *testing.T) {
	for _, tc := range []struct {
		desc      string
		sitePower float64
		toPhases  int
	}{
		{"surplus below 3p min", -4400, 0},
		{"surplus above 3p min", -4600, 3},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			lp := &Loadpoint{
				log:         util.NewLogger("foo"),
				clock:       clock.NewMock(),
				charger:     newGapCharger(ctrl),
				site:        &mockSite{},
				wakeUpTimer: NewTimer(),
				minCurrent:  6,
				maxCurrent:  32,
				phases:      1,
				Enable:      loadpoint.ThresholdConfig{Delay: time.Minute},
				solarShare:  1,
				status:      api.StatusB,
			}

			assert.Equal(t, tc.toPhases, lp.pvEnablePhases(tc.sitePower, 0, lp.effectiveCurrentLimits()))
		})
	}
}

// narrowLimiter has a 1p max below the 3p min
type narrowLimiter struct{}

func (narrowLimiter) GetPhaseMinMaxCurrent(phases int) (float64, float64, error) {
	if phases == 1 {
		return 6, 6.5, nil
	}
	return 7, 16, nil
}

func newNarrowLoadpoint(ctrl *gomock.Controller) (*Loadpoint, *api.MockPhaseSwitcher) {
	switcher := api.NewMockPhaseSwitcher(ctrl)
	clck := clock.NewMock()
	clck.Add(time.Hour)

	return &Loadpoint{
		log:         util.NewLogger("foo"),
		bus:         evbus.New(),
		wakeUpTimer: NewTimer(),
		clock:       clck,
		charger: &struct {
			*api.MockCharger
			*api.MockPhaseSwitcher
			narrowLimiter
			millisCharger
		}{api.NewMockCharger(ctrl), switcher, narrowLimiter{}, millisCharger{}},
		minCurrent:     6,
		maxCurrent:     32,
		phases:         1,
		measuredPhases: 1,
		offeredCurrent: 6.5,
		chargePower:    6.5 * grid.Voltage,
		status:         api.StatusC,
		enabled:        true,
		phaseTimer:     elapsed,
	}, switcher
}

func TestScalePhasesKeepsActiveMaxCurrent(t *testing.T) {
	ctrl := gomock.NewController(t)
	lp, switcher := newNarrowLoadpoint(ctrl)
	lp.offeredCurrent = 6

	switcher.EXPECT().Phases1p3p(3).Return(nil)

	require.NoError(t, lp.scalePhases(3))
	assert.True(t, lp.enabled)
	assert.Equal(t, 6.5, lp.offeredCurrent)
}

func TestPvScalePhasesAboveActiveMax(t *testing.T) {
	ctrl := gomock.NewController(t)
	lp, switcher := newNarrowLoadpoint(ctrl)

	switcher.EXPECT().Phases1p3p(3).Return(nil)

	// 5000 W cover the 3p min of 7 A
	assert.Equal(t, 3, lp.pvScalePhases(lp.chargePower-5000, 0, lp.effectiveCurrentLimits(), true))
}

func TestLimitPhasesUnknownPhasesMeasured(t *testing.T) {
	ctrl := gomock.NewController(t)

	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.charger = newGapCharger(ctrl)
	lp.minCurrent = 6
	lp.maxCurrent = 32
	lp.phases = 0

	assert.Equal(t, gapMin3p, lp.effectiveMinCurrent(), "unmeasured")

	lp.measuredPhases = 1
	assert.Equal(t, 6.0, lp.effectiveMinCurrent(), "measured 1p")
	assert.Equal(t, gapMax1p, lp.effectiveMaxCurrent(), "measured 1p")
}
