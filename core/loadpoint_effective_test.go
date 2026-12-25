package core

import (
	"math"
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/evcc-io/evcc/util/grid"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestEffectiveLimitSoc(t *testing.T) {
	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	assert.Equal(t, 100, lp.effectiveLimitSoc())
}

func TestEffectiveMinSoc(t *testing.T) {
	config.Reset()
	t.Cleanup(config.Reset)

	for _, tc := range []struct {
		loadpoint, vehicle, expected int
	}{
		{0, 0, 0},
		{10, 0, 10},  // loadpoint only
		{0, 20, 20},  // vehicle only
		{10, 20, 20}, // vehicle wins
		{20, 10, 20}, // loadpoint wins
	} {
		t.Logf("%+v", tc)
		config.Reset()

		ctrl := gomock.NewController(t)
		v := api.NewMockVehicle(ctrl)

		const name = "vehicle"
		require.NoError(t, config.Vehicles().Add(
			config.NewStaticDevice(config.Named{Name: name}, api.Vehicle(v)),
		))
		settings.SetInt("vehicle."+name+"."+keys.MinSoc, int64(tc.vehicle))

		lp := NewLoadpoint(util.NewLogger("foo"), nil)
		lp.vehicle = v
		lp.minSoc = tc.loadpoint

		assert.Equal(t, tc.expected, lp.effectiveMinSoc())
	}
}

func TestEffectiveMinMaxCurrent(t *testing.T) {
	tc := []struct {
		chargerMin, chargerMax     float64
		vehicleMin, vehicleMax     float64
		effectiveMin, effectiveMax float64
	}{
		{0, 0, 0, 0, 6, 16},
		{2, 0, 0, 0, 2, 16},   // charger min lower, max empty - charger wins
		{7, 0, 0, 0, 7, 16},   // charger min higher, max empty (no practical use)
		{0, 10, 0, 0, 6, 10},  // charger max lower, min empty - loadpoint wins
		{0, 20, 0, 0, 6, 16},  // charger max higher, min empty - loadpoint wins
		{0, 0, 5, 0, 6, 16},   // vehicle min lower, max empty - loadpoint wins
		{0, 0, 8, 0, 8, 16},   // vehicle min higher, max empty - vehicle wins
		{0, 0, 0, 10, 6, 10},  // vehicle max lower, min empty - vehicle wins
		{0, 0, 0, 20, 6, 16},  // vehicle max higher, min empty - loadpoint wins
		{2, 0, 5, 0, 5, 16},   // charger + vehicle min lower, max empty - vehicle wins
		{0, 20, 0, 32, 6, 16}, // charger + vehicle max higher, min empty - loadpoint wins
		{6.1, 15.9, 0, 0, 7, 15.9},
		{6, 0, 7.1, 0, 8, 16},
	}

	for _, tc := range tc {
		t.Logf("%+v", tc)
		ctrl := gomock.NewController(t)

		lp := NewLoadpoint(util.NewLogger("foo"), nil)
		lp.charger = api.NewMockCharger(ctrl)

		if tc.chargerMin+tc.chargerMax > 0 {
			currentLimiter := api.NewMockCurrentLimiter(ctrl)
			currentLimiter.EXPECT().GetMinMaxCurrent().Return(tc.chargerMin, tc.chargerMax, nil).AnyTimes()

			lp.charger = struct {
				api.Charger
				api.CurrentLimiter
			}{
				Charger:        lp.charger,
				CurrentLimiter: currentLimiter,
			}
		}

		if tc.vehicleMin+tc.vehicleMax > 0 {
			vehicle := api.NewMockVehicle(ctrl)
			ac := api.ActionConfig{
				MinCurrent: tc.vehicleMin,
				MaxCurrent: tc.vehicleMax,
			}
			vehicle.EXPECT().OnIdentified().Return(ac).AnyTimes()

			lp.vehicle = vehicle
		}

		assert.Equal(t, tc.effectiveMin, lp.effectiveMinCurrent(), "min")
		assert.Equal(t, tc.effectiveMax, lp.effectiveMaxCurrent(), "max")
	}
}

func TestPVEnableFractionalMinCurrent(t *testing.T) {
	coarse := []api.Feature{api.CoarseCurrent}

	for _, tc := range []struct {
		name                    string
		features                []api.Feature
		phases                  int
		lpMin, chargerMin, want float64
	}{
		{"fine current", nil, 3, 6, 6.087, 6.087},
		{"coarse vehicle", coarse, 3, 6, 6.087, 7},
		{"loadpoint minimum", coarse, 1, 2.9, 0, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			charger := api.NewMockCharger(ctrl)
			vehicle := api.NewMockVehicle(ctrl)
			vehicle.EXPECT().Features().Return(tc.features).AnyTimes()
			vehicle.EXPECT().OnIdentified().Return(api.ActionConfig{}).AnyTimes()
			vehicle.EXPECT().Phases().Return(tc.phases).AnyTimes()

			lp := NewLoadpoint(util.NewLogger("foo"), nil)
			lp.minCurrent = tc.lpMin
			lp.Enable.Delay = 0
			lp.wakeUpTimer = NewTimer()
			lp.vehicle = vehicle
			lp.charger = struct {
				api.Charger
				api.ChargerEx
				api.CurrentLimiter
			}{
				charger,
				implement.ChargerEx(func(current float64) error {
					assert.Equal(t, tc.want, current)
					return nil
				}),
				implement.CurrentLimiter(func() (float64, float64, error) { return tc.chargerMin, 16, nil }),
			}

			power := grid.CurrentToPower(tc.want, tc.phases)
			assert.Equal(t, power, lp.EffectiveMinPower())
			assert.Zero(t, lp.pvMaxCurrent(-power+1, 0, false, false))

			charger.EXPECT().Enable(true).Return(nil)
			require.NoError(t, lp.setLimit(lp.pvMaxCurrent(-power, 0, false, false)))
			assert.Equal(t, tc.want, lp.offeredCurrent)
		})
	}
}

func TestEffectivePowerLimiter(t *testing.T) {
	ctrl := gomock.NewController(t)

	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	phases := float64(lp.minActivePhases()) // == maxActivePhases for default lp

	powerLimiter := api.NewMockPowerLimiter(ctrl)
	// min 10A, max 12A worth of power across all phases
	powerLimiter.EXPECT().GetMinMaxPower().Return(230*phases*10, 230*phases*12, nil).AnyTimes()

	lp.charger = struct {
		api.Charger
		api.PowerLimiter
	}{
		Charger:      api.NewMockCharger(ctrl),
		PowerLimiter: powerLimiter,
	}

	assert.Equal(t, 10.0, lp.effectiveMinCurrent(), "min")
	assert.Equal(t, 12.0, lp.effectiveMaxCurrent(), "max")
}

// a power derived min current must not undercut a higher charger min current
func TestEffectiveMinCurrentCombinesLimiters(t *testing.T) {
	for _, tc := range []struct {
		currentMin, powerMin, expected float64
	}{
		{8, 6, 8},
		{6, 10, 10},
		{math.NaN(), 10, 10},        // invalid current min is unset
		{math.Inf(1), 10, 10},       // invalid current min is unset
		{-8, 10, 10},                // invalid current min is unset
		{8, math.NaN(), 8},          // invalid power min is unset
		{8, math.Inf(1), 8},         // invalid power min is unset
		{math.NaN(), math.NaN(), 6}, // both invalid, loadpoint wins
	} {
		ctrl := gomock.NewController(t)

		lp := NewLoadpoint(util.NewLogger("foo"), nil)
		phases := float64(lp.minActivePhases())

		currentLimiter := api.NewMockCurrentLimiter(ctrl)
		currentLimiter.EXPECT().GetMinMaxCurrent().Return(tc.currentMin, 32.0, nil).AnyTimes()

		powerLimiter := api.NewMockPowerLimiter(ctrl)
		powerLimiter.EXPECT().GetMinMaxPower().Return(230*phases*tc.powerMin, 0.0, nil).AnyTimes()

		lp.charger = struct {
			api.Charger
			api.CurrentLimiter
			api.PowerLimiter
		}{
			Charger:        api.NewMockCharger(ctrl),
			CurrentLimiter: currentLimiter,
			PowerLimiter:   powerLimiter,
		}

		assert.Equal(t, tc.expected, lp.effectiveMinCurrent(), "%+v", tc)
	}
}

// invalid charger max limits are unset
func TestEffectiveMaxCurrentInvalidLimits(t *testing.T) {
	for _, invalid := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -10} {
		ctrl := gomock.NewController(t)

		currentLimiter := api.NewMockCurrentLimiter(ctrl)
		currentLimiter.EXPECT().GetMinMaxCurrent().Return(0.0, invalid, nil).AnyTimes()

		powerLimiter := api.NewMockPowerLimiter(ctrl)
		powerLimiter.EXPECT().GetMinMaxPower().Return(0.0, invalid, nil).AnyTimes()

		lp := NewLoadpoint(util.NewLogger("foo"), nil)
		lp.charger = struct {
			api.Charger
			api.CurrentLimiter
			api.PowerLimiter
		}{
			Charger:        api.NewMockCharger(ctrl),
			CurrentLimiter: currentLimiter,
			PowerLimiter:   powerLimiter,
		}

		assert.Equal(t, 6.0, lp.effectiveMinCurrent(), "min %v", invalid)
		assert.Equal(t, 16.0, lp.effectiveMaxCurrent(), "max %v", invalid)
	}
}

// coarse power-limited charger with fixed request must not yield min > max (#31549)
func TestEffectivePowerLimiterCoarse(t *testing.T) {
	ctrl := gomock.NewController(t)

	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	phases := float64(lp.minActivePhases())

	powerLimiter := api.NewMockPowerLimiter(ctrl)
	// fixed 5.5 A/phase request -> fractional, coarse charger truncates to 5 A
	power := 230 * phases * 5.5
	powerLimiter.EXPECT().GetMinMaxPower().Return(power, power, nil).AnyTimes()

	// MockCharger does not implement api.ChargerEx -> coarseCurrent() == true
	lp.charger = struct {
		api.Charger
		api.PowerLimiter
	}{
		Charger:      api.NewMockCharger(ctrl),
		PowerLimiter: powerLimiter,
	}

	minCurrent := lp.effectiveMinCurrent()
	maxCurrent := lp.effectiveMaxCurrent()
	assert.Equal(t, 6.0, minCurrent, "min rounded up to full amps")
	assert.Equal(t, 6.0, maxCurrent, "max rounded up to full amps")
	assert.LessOrEqual(t, minCurrent, maxCurrent, "min must not exceed max")
}

func TestNextPlan(t *testing.T) {
	clock := clock.NewMock()

	ctrl := gomock.NewController(t)
	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.charger = api.NewMockCharger(ctrl)

	for _, tc := range []struct {
		planId int
		soc    int
		plans  []plan
	}{
		{1, 0, []plan{
			{Id: 1, End: clock.Now().Add(8 * time.Hour), Soc: 10},
			{Id: 2, End: clock.Now().Add(10 * time.Hour), Soc: 10},
		}},
		{0, 20, []plan{
			{Id: 1, End: clock.Now().Add(8 * time.Hour), Soc: 10},
			{Id: 2, End: clock.Now().Add(10 * time.Hour), Soc: 10},
		}},
		{1, 0, []plan{
			{Id: 1, End: clock.Now().Add(8 * time.Hour), Soc: 20},
			{Id: 2, End: clock.Now().Add(9 * time.Hour), Soc: 20},
		}},
		{2, 0, []plan{
			{Id: 2, End: clock.Now().Add(8 * time.Hour), Soc: 20},
			{Id: 1, End: clock.Now().Add(9 * time.Hour), Soc: 20},
		}},
		{2, 0, []plan{
			{Id: 1, End: clock.Now().Add(8 * time.Hour), Soc: 10},
			{Id: 2, End: clock.Now().Add(10 * time.Hour), Soc: 60},
		}},
		{1, 5, []plan{
			{Id: 1, End: clock.Now().Add(8 * time.Hour), Soc: 10},
			{Id: 2, End: clock.Now().Add(10 * time.Hour), Soc: 20},
		}},
		{2, 15, []plan{
			{Id: 1, End: clock.Now().Add(8 * time.Hour), Soc: 10},
			{Id: 2, End: clock.Now().Add(10 * time.Hour), Soc: 20},
		}},
	} {
		lp.vehicleSoc = float64(tc.soc)

		res := lp.nextActivePlan(1e4, tc.plans)

		if tc.planId == 0 {
			require.Nil(t, res, tc)
			continue
		}

		require.NotNil(t, res, tc)
		assert.Equal(t, tc.planId, res.Id)
	}
}

func TestPlanLocking(t *testing.T) {
	clk := clock.NewMock()
	now := clk.Now()

	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.clock = clk

	planTime := now.Add(2 * time.Hour)

	t.Run("lock and unlock", func(t *testing.T) {
		lp.lockPlanGoal(planTime, 80, 2)

		// locked values returned before plan target
		ts, soc, id := lp.nextVehiclePlan()
		assert.Equal(t, planTime, ts)
		assert.Equal(t, 80, soc)
		assert.Equal(t, 2, id)

		clk.Add(3 * time.Hour) // advance past plan target

		// locked values persist during overrun
		ts, soc, id = lp.nextVehiclePlan()
		assert.Equal(t, planTime, ts)
		assert.Equal(t, 80, soc)
		assert.Equal(t, 2, id)

		// after clearing, lock is not returned
		lp.clearPlanLock()
		ts, soc, id = lp.nextVehiclePlan()
		assert.True(t, ts.IsZero())
		assert.Equal(t, 0, soc)
		assert.Equal(t, 0, id)
	})
}

func TestGetSocPlanGoals(t *testing.T) {
	config.Reset()
	t.Cleanup(config.Reset)

	ctrl := gomock.NewController(t)
	v := api.NewMockVehicle(ctrl)
	v.EXPECT().Capacity().Return(50.0).AnyTimes()
	v.EXPECT().Features().Return(nil).AnyTimes()

	const name = "vehicle"
	require.NoError(t, config.Vehicles().Add(
		config.NewStaticDevice(config.Named{Name: name}, api.Vehicle(v)),
	))
	require.NoError(t, settings.SetJson("vehicle."+name+"."+keys.RepeatingPlans, []api.RepeatingPlan{
		{Weekdays: []int{0, 1, 2, 3, 4, 5, 6}, Time: "07:00", Soc: 60, Active: true},
		{Weekdays: []int{3}, Time: "09:00", Soc: 90, Active: true},
		{Weekdays: []int{3}, Time: "10:00", Soc: 100, Active: false},
	}))
	t.Cleanup(func() { _ = settings.Delete("vehicle." + name + "." + keys.RepeatingPlans) })

	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.vehicle = v
	lp.vehicleSoc = 20

	res := lp.GetSocPlanGoals()
	require.Len(t, res, 8) // daily plan on each of 7 days, weekly plan once

	for _, g := range res {
		assert.True(t, g.Time.After(time.Now()) && g.Time.Before(time.Now().Add(7*24*time.Hour)), g.Time)
	}
	assert.Equal(t, 7, lo.CountBy(res, func(g loadpoint.PlanGoal) bool { return g.Soc == 60 }))
}

func TestGetChargePowerFlexibility(t *testing.T) {
	for _, tc := range []struct {
		mode         api.ChargeMode
		alwaysCharge api.AlwaysCharge
		status       api.ChargeStatus
		planActive   bool
		boost        int
		want         float64
	}{
		// not charging → always 0
		{api.ModeSmart, api.AlwaysChargeOff, api.StatusB, false, boostDisabled, 0},
		// smart mode, charging, no plan → full power is flexible
		{api.ModeSmart, api.AlwaysChargeOff, api.StatusC, false, boostDisabled, 2700},
		// smart mode, charging, plan active → not flexible
		{api.ModeSmart, api.AlwaysChargeOff, api.StatusC, true, boostDisabled, 0},
		// smart mode, charging, battery boost → not flexible
		{api.ModeSmart, api.AlwaysChargeOff, api.StatusC, false, boostContinue, 0},
		// always charge, charging, no plan → surplus above min is flexible (230V * 6A * 1phase = 1380W)
		{api.ModeSmart, api.AlwaysChargeOn, api.StatusC, false, boostDisabled, 2700 - 1380},
		// always charge, charging, plan active → not flexible
		{api.ModeSmart, api.AlwaysChargeOn, api.StatusC, true, boostDisabled, 0},
		// Now mode → never flexible, regardless of plan
		{api.ModeNow, api.AlwaysChargeOff, api.StatusC, false, boostDisabled, 0},
	} {
		t.Run("", func(t *testing.T) {
			lp := NewLoadpoint(util.NewLogger("foo"), nil)
			lp.mode = tc.mode
			lp.alwaysCharge = tc.alwaysCharge
			lp.status = tc.status
			lp.chargePower = 2700
			lp.planActive = tc.planActive
			lp.batteryBoost = tc.boost
			// EffectiveMinPower() = 230V * 6A * 1phase = 1380W
			lp.minCurrent = 6
			lp.phases = 1

			assert.Equal(t, tc.want, lp.GetChargePowerFlexibility(nil))
		})
	}
}
