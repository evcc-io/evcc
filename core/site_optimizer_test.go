package core

import (
	"errors"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/core/soc"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/core/vehicle"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/evcc-io/evcc/util/sponsor"
	optimizer "github.com/evcc-io/optimizer/client"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestLoadpointProfile(t *testing.T) {
	ctrl := gomock.NewController(t)

	lp := loadpoint.NewMockAPI(ctrl)
	lp.EXPECT().GetMode().Return(api.ModeSmart).AnyTimes()
	lp.EXPECT().GetAlwaysCharge().Return(api.AlwaysChargeOn).AnyTimes()
	lp.EXPECT().GetStatus().Return(api.StatusC).AnyTimes()
	lp.EXPECT().GetChargePower().Return(10000.0).AnyTimes()   //  10 kW
	lp.EXPECT().EffectiveMinPower().Return(1000.0).AnyTimes() //   1 kW
	lp.EXPECT().GetRemainingEnergy().Return(1.8).AnyTimes()   // 1.8 kWh

	// expected slots: 0.25 kWh...
	require.Equal(t, []float64{250, 250, 250, 250, 250, 250, 250, 50}, loadpointProfile(lp, 8))
}

func TestOptimizerHorizon(t *testing.T) {
	ts := time.Date(2025, 1, 1, 10, 30, 0, 0, time.Local)
	horizon := optimizerHorizon(ts)

	// 48h plus end of day
	assert.Equal(t, time.Date(2025, 1, 3, 23, 59, 59, int(time.Second-time.Nanosecond), time.Local), horizon)

	// before 6:00 the day is not extended
	assert.Equal(t, time.Date(2025, 1, 3, 5, 30, 0, 0, time.Local),
		optimizerHorizon(time.Date(2025, 1, 1, 5, 30, 0, 0, time.Local)))

	rates := make(api.Rates, 0, 4*96)
	for slot := ts.Truncate(tariff.SlotDuration); len(rates) < cap(rates); slot = slot.Add(tariff.SlotDuration) {
		rates = append(rates, api.Rate{Start: slot, End: slot.Add(tariff.SlotDuration)})
	}

	// 4 days of slots from 10:30, capped at the last slot of Jan 3rd
	assert.Equal(t, 246, slotsUntil(rates, horizon, len(rates)))
	assert.Equal(t, time.Date(2025, 1, 3, 23, 45, 0, 0, time.Local), rates[245].Start)

	// shorter forecast is not extended
	assert.Equal(t, 8, slotsUntil(rates, horizon, 8))
}

func TestFeedInRatesWithoutTariff(t *testing.T) {
	start := time.Now().Truncate(tariff.SlotDuration)
	grid := api.Rates{
		{Start: start, End: start.Add(tariff.SlotDuration), Value: 0.3},
		{Start: start.Add(tariff.SlotDuration), End: start.Add(2 * tariff.SlotDuration), Value: 0.2},
	}

	assert.Equal(t, api.Rates{
		{Start: grid[0].Start, End: grid[0].End},
		{Start: grid[1].Start, End: grid[1].End},
	}, feedInRates(nil, grid))
}

func TestOptimizerRequestForecastUnavailable(t *testing.T) {
	ctrl := gomock.NewController(t)

	tariffWith := func(rr api.Rates, err error) api.Tariff {
		m := api.NewMockTariff(ctrl)
		m.EXPECT().Rates().Return(rr, err).AnyTimes()
		m.EXPECT().Type().Return(api.TariffTypePriceForecast).AnyTimes()
		return m
	}

	start := time.Now().Truncate(tariff.SlotDuration)
	day := make(api.Rates, 96)
	for i := range day {
		slot := start.Add(time.Duration(i) * tariff.SlotDuration)
		day[i] = api.Rate{Start: slot, End: slot.Add(tariff.SlotDuration), Value: 0.3}
	}

	unavailable := errors.New("503 Service Unavailable")

	for _, tc := range []struct {
		name    string
		tariffs tariff.Tariffs
		err     string
	}{
		{"grid", tariff.Tariffs{Grid: tariffWith(nil, unavailable)}, "not enough forecast slots"},
		{"feedin", tariff.Tariffs{Grid: tariffWith(day, nil), FeedIn: tariffWith(nil, unavailable)}, "not enough forecast slots"},
		{"solar", tariff.Tariffs{Grid: tariffWith(day, nil), Solar: tariffWith(nil, unavailable)}, "solar forecast unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			site := &Site{tariffs: &tc.tariffs}

			_, _, err := site.optimizerRequest(nil)
			require.ErrorContains(t, err, tc.err)
		})
	}
}

func TestLateChargingWindow(t *testing.T) {
	ctrl := gomock.NewController(t)

	now := time.Date(2026, 1, 1, 10, 5, 0, 0, time.UTC) // 10 min left in current slot
	plan := now.Add(time.Hour)

	lp := loadpoint.NewMockAPI(ctrl)
	lp.EXPECT().PlanMaxPower().Return(8000.0).AnyTimes()
	lp.EXPECT().EffectivePlanTime().Return(plan).AnyTimes()
	lp.EXPECT().GetPlanGoal().Return(15.0, false).AnyTimes() // energy plan
	lp.EXPECT().GetVehicle().Return(nil).AnyTimes()

	// no precondition configured
	lp.EXPECT().EffectivePlanStrategy().Return(api.PlanStrategy{}).Times(1)
	held, _ := lateChargingWindow(lp, new(optimizer.BatteryConfig), now)
	assert.Zero(t, held)

	// goal reached
	lp.EXPECT().EffectivePlanStrategy().Return(api.PlanStrategy{Precondition: 40 * time.Minute}).Times(1)
	lp.EXPECT().GetPlanRemainingEnergy().Return(0.0).Times(1)
	held, _ = lateChargingWindow(lp, new(optimizer.BatteryConfig), now)
	assert.Zero(t, held)

	// 40 min window, 4 kWh missing: full power for 4000/0.9/8000 h = 33:20 min right before the plan at 11:05
	for _, precondition := range []time.Duration{40 * time.Minute, 7 * 24 * time.Hour} { // "everything" is limited to what is missing
		lp.EXPECT().EffectivePlanStrategy().Return(api.PlanStrategy{Precondition: precondition}).Times(1)
		lp.EXPECT().GetPlanRemainingEnergy().Return(4.0).Times(1)
		held, start := lateChargingWindow(lp, new(optimizer.BatteryConfig), now)
		assert.WithinDuration(t, plan.Add(-(33*time.Minute + 20*time.Second)), start, time.Second)
		assert.InDelta(t, 4000, held, 1)
	}

	// window reaches back to now: limited to what full power stores until the plan time
	lp.EXPECT().EffectivePlanStrategy().Return(api.PlanStrategy{Precondition: 2 * time.Hour}).Times(1)
	lp.EXPECT().GetPlanRemainingEnergy().Return(20.0).Times(1)
	held, start := lateChargingWindow(lp, new(optimizer.BatteryConfig), now)
	assert.WithinDuration(t, now, start, time.Second)
	assert.InDelta(t, 8000*eta, held, 1)

	// learned efficiency: 4000/0.8/8000 h = 37:30 min
	lp.EXPECT().EffectivePlanStrategy().Return(api.PlanStrategy{Precondition: 40 * time.Minute}).Times(1)
	lp.EXPECT().GetPlanRemainingEnergy().Return(4.0).Times(1)
	held, start = lateChargingWindow(lp, &optimizer.BatteryConfig{EtaC: 0.8}, now)
	assert.WithinDuration(t, plan.Add(-(37*time.Minute + 30*time.Second)), start, time.Second)
	assert.InDelta(t, 4000, held, 1)
}

func TestPlanCapSlot(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 5, 0, 0, time.UTC) // slot 0 ends 10:15
	at := func(h, m int) time.Time { return time.Date(2026, 1, 1, h, m, 0, 0, time.UTC) }

	assert.Equal(t, -1, planCapSlot(now, time.Time{}, 8), "no window")
	assert.Equal(t, -1, planCapSlot(now, at(10, 10), 8), "window starts in the current slot")
	assert.Equal(t, 0, planCapSlot(now, at(10, 15), 8))
	assert.Equal(t, 0, planCapSlot(now, at(10, 29), 8), "slot ending before the window")
	assert.Equal(t, 1, planCapSlot(now, at(10, 30), 8))
	assert.Equal(t, 7, planCapSlot(now, at(18, 0), 8), "window beyond the horizon")
}

// TestApplyPlanGoalLateCharging guards that the vehicle holds back the window energy until the window starts
func TestApplyPlanGoalLateCharging(t *testing.T) {
	ctrl := gomock.NewController(t)

	now := time.Now()
	plan := now.Add(4 * time.Hour)
	start := plan.Add(-time.Hour)

	lp := loadpoint.NewMockAPI(ctrl)
	lp.EXPECT().GetPlanGoal().Return(15.0, false).AnyTimes()
	lp.EXPECT().GetVehicle().Return(nil).AnyTimes()
	lp.EXPECT().EffectivePlanTime().Return(plan).AnyTimes()
	lp.EXPECT().GetPlanRemainingEnergy().Return(15.0).AnyTimes()

	site := &Site{log: util.NewLogger("foo")}

	set := func(s []float32) []float32 {
		return lo.Filter(s, func(v float32, _ int) bool { return v > 0 })
	}

	// the full goal at the plan time, capped by the window energy at the slot before the window
	bat := optimizer.BatteryConfig{SMax: 66000}
	site.applyPlanGoal(lp, &bat, 32, 4000, start)

	require.Len(t, bat.SGoal, 32)
	require.Len(t, bat.SCap, 32)
	assert.Equal(t, float32(15000), bat.SGoal[planSlot(now, plan)])
	assert.Equal(t, float32(11000), bat.SCap[planCapSlot(now, start, 32)])
	assert.Len(t, set(bat.SGoal), 1)
	assert.Len(t, set(bat.SCap), 1)
	assert.Equal(t, float32(66000), bat.SMax, "limit is kept after the window")

	// inside the window nothing is held back
	bat = optimizer.BatteryConfig{SInitial: 2000, SMax: 66000}
	site.applyPlanGoal(lp, &bat, 32, 15000, now.Add(-time.Minute))
	assert.Nil(t, bat.SCap)
	assert.Equal(t, []float32{17000}, set(bat.SGoal))

	// never capped below the current state
	bat = optimizer.BatteryConfig{SInitial: 14000, SMax: 66000}
	site.applyPlanGoal(lp, &bat, 32, 20000, start)
	assert.Equal(t, []float32{14000}, set(bat.SCap))
}

func TestPlanDemand(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 5, 0, 0, time.UTC) // 10 min left in current slot
	eos := now.Truncate(tariff.SlotDuration).Add(tariff.SlotDuration)
	slot := func(i int) time.Time { return eos.Add(time.Duration(i-1) * tariff.SlotDuration) }

	assert.Nil(t, planDemand(nil, 1000, now, 6))

	// 10 + 15 + 7.5 min: 4 kWh spread evenly, current slot relative to its full length before prorate
	plan := api.Rates{
		{Start: now, End: slot(1)},
		{Start: slot(2), End: slot(3)},
		{Start: slot(4), End: slot(4).Add(tariff.SlotDuration / 2)},
	}
	assert.InDeltaSlice(t, []float32{1846, 0, 1846, 0, 923, 0}, planDemand(plan, 4000, now, 6), 1)

	// plan beyond horizon ignored
	plan = api.Rates{{Start: slot(1), End: slot(5)}}
	assert.InDeltaSlice(t, []float32{0, 1000, 1000}, planDemand(plan, 4000, now, 3), 1)
}

func TestVehicleModelled(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		capacity, limit, remaining float64 // kWh
		want                       bool
	}{
		{"capacity", 50, 0, 0, true},
		{"energy limit", 0, 10, 0, true},
		{"energy plan", 0, 0, 2, true},
		{"energy plan reached", 0, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			v := api.NewMockVehicle(ctrl)
			v.EXPECT().Capacity().Return(tc.capacity).AnyTimes()

			lp := loadpoint.NewMockAPI(ctrl)
			lp.EXPECT().GetVehicle().Return(v).AnyTimes()
			lp.EXPECT().GetLimitEnergy().Return(tc.limit).AnyTimes()
			lp.EXPECT().EffectivePlanTime().Return(time.Now().Add(time.Hour)).AnyTimes()
			lp.EXPECT().GetPlanRemainingEnergy().Return(tc.remaining).AnyTimes()

			assert.Equal(t, tc.want, vehicleModelled(lp))
		})
	}
}

func TestHoldBeforeWindow(t *testing.T) {
	// nothing charged yet
	bat := optimizer.BatteryConfig{PDemand: []float32{0, 0, 0, 2000}}
	holdBeforeWindow(&bat, 3)
	assert.Equal(t, []float32{0, 0, 1, 0}, bat.SCap, "0 means no cap")

	// demand before the window is not held back: 2000 Wh and a min power slot of 300 Wh, with losses
	bat = optimizer.BatteryConfig{SInitial: 1000, CMin: 1200, PDemand: []float32{2000, 100, 0, 2000}}
	holdBeforeWindow(&bat, 3)
	assert.Equal(t, []float32{0, 0, 1000 + 2300*eta, 0}, bat.SCap)

	// learned efficiency
	bat = optimizer.BatteryConfig{SInitial: 1000, EtaC: 0.8, PDemand: []float32{2000, 0, 0, 2000}}
	holdBeforeWindow(&bat, 3)
	assert.InDeltaSlice(t, []float32{0, 0, 2600, 0}, bat.SCap, 1)
}

// TestApplyPlannerPlanEfficiency guards that the planned demand reaches the goal with the learned efficiency
func TestApplyPlannerPlanEfficiency(t *testing.T) {
	eos := time.Now().Truncate(tariff.SlotDuration).Add(tariff.SlotDuration)
	planTime := eos.Add(2 * tariff.SlotDuration)

	lp := loadpoint.NewMockAPI(gomock.NewController(t))
	lp.EXPECT().GetVehicle().Return(nil).AnyTimes()
	lp.EXPECT().EffectivePlanTime().Return(planTime).AnyTimes()
	lp.EXPECT().GetPlanGoal().Return(4.0, false).AnyTimes() // energy plan
	lp.EXPECT().GetPlanRemainingEnergy().Return(4.0).AnyTimes()
	lp.EXPECT().PlanMaxPower().Return(11040.0).AnyTimes()
	lp.EXPECT().GetPlanRequiredDuration(4.0, 11040.0).Return(30 * time.Minute).AnyTimes()
	lp.EXPECT().EffectivePlanStrategy().Return(api.PlanStrategy{}).AnyTimes()
	lp.EXPECT().GetPlan(planTime, 30*time.Minute, time.Duration(0), false).Return(api.Rates{{Start: eos, End: planTime}}).AnyTimes()

	// 4 kWh stored take 5 kWh from the grid
	demand, _ := applyPlannerPlan(lp, nil, &optimizer.BatteryConfig{EtaC: 0.8}, 4)
	assert.InDeltaSlice(t, []float32{0, 2500, 2500, 0}, demand, 1)
}

// TestLoadpointRequestLatePlan guards that a vehicle following its planner is not charged ahead of late charging
func TestLoadpointRequestLatePlan(t *testing.T) {
	site := &Site{log: util.NewLogger("foo")}

	now := time.Now()
	eos := now.Truncate(tariff.SlotDuration).Add(tariff.SlotDuration)
	planTime := eos.Add(5 * tariff.SlotDuration)
	// a cheap slot and the window before the plan time
	plan := api.Rates{
		{Start: eos, End: eos.Add(tariff.SlotDuration)},
		{Start: planTime.Add(-tariff.SlotDuration), End: planTime},
	}

	for _, tc := range []struct {
		name         string
		precondition time.Duration
		ac           api.AlwaysCharge
		pinned       bool
	}{
		{"late charging", 7 * 24 * time.Hour, api.AlwaysChargeOff, true},
		{"cheapest", 0, api.AlwaysChargeOff, false},
		// always charge is not held back for late charging
		{"always charge", 7 * 24 * time.Hour, api.AlwaysChargeOn, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			v := api.NewMockVehicle(ctrl)
			v.EXPECT().Capacity().Return(10.0).AnyTimes()
			v.EXPECT().GetTitle().Return("").AnyTimes()

			lp := loadpoint.NewMockAPI(ctrl)
			lp.EXPECT().GetVehicle().Return(v).AnyTimes()
			lp.EXPECT().GetSoc().Return(0.0).AnyTimes() // offline
			lp.EXPECT().EffectiveLimitSoc().Return(100).AnyTimes()
			lp.EXPECT().GetLimitEnergy().Return(0.0).AnyTimes()
			lp.EXPECT().GetChargedEnergy().Return(0.0).AnyTimes()
			lp.EXPECT().GetTitle().Return("lp").AnyTimes()
			lp.EXPECT().EffectiveMinPower().Return(4140.0).AnyTimes()
			lp.EXPECT().EffectiveMaxPower().Return(11040.0).AnyTimes()
			lp.EXPECT().PlanMaxPower().Return(11040.0).AnyTimes()
			lp.EXPECT().GetMode().Return(api.ModeSmart).AnyTimes()
			lp.EXPECT().GetAlwaysCharge().Return(tc.ac).AnyTimes()
			lp.EXPECT().GetStatus().Return(api.StatusB).AnyTimes()
			lp.EXPECT().GetSmartCostLimit().Return(nil).AnyTimes()
			lp.EXPECT().GetSocPlanGoals().Return(nil).AnyTimes()
			lp.EXPECT().EffectivePlanTime().Return(planTime).AnyTimes()
			lp.EXPECT().GetPlanGoal().Return(5.0, false).AnyTimes() // energy plan
			lp.EXPECT().GetPlanRemainingEnergy().Return(5.0).AnyTimes()
			lp.EXPECT().GetPlanRequiredDuration(5.0, 11040.0).Return(30 * time.Minute).AnyTimes()
			lp.EXPECT().EffectivePlanStrategy().Return(api.PlanStrategy{Precondition: tc.precondition}).AnyTimes()
			lp.EXPECT().GetPlan(planTime, 30*time.Minute, tc.precondition, false).Return(plan).AnyTimes()

			req, _ := site.loadpointRequest(lp, 8, tariff.SlotDuration, nil)

			// 5 kWh stored take 5.6 kWh from the grid
			assert.InDeltaSlice(t, []float32{0, 2778, 0, 0, 0, 2778, 0, 0}, req.PDemand, 1)

			if !tc.pinned {
				assert.Nil(t, req.SCap)
				return
			}
			// only the final window is held back, to what the cheap slot stores
			assert.InDeltaSlice(t, []float32{0, 0, 0, 0, 2500, 0, 0, 0}, req.SCap, 1)
		})
	}
}

// TestLoadpointRequestPlannerGoalAboveLimit guards that the planner's plan goal above the limit
// raises s_max, so the optimizer does not cut the planned charge off at the limit (optimizer#357)
func TestLoadpointRequestPlannerGoalAboveLimit(t *testing.T) {
	site := &Site{log: util.NewLogger("foo")}

	eos := time.Now().Truncate(tariff.SlotDuration).Add(tariff.SlotDuration)
	planTime := eos.Add(4 * tariff.SlotDuration)
	plan := api.Rates{{Start: eos, End: planTime}}

	ctrl := gomock.NewController(t)

	v := api.NewMockVehicle(ctrl)
	v.EXPECT().Capacity().Return(10.0).AnyTimes()
	v.EXPECT().GetTitle().Return("").AnyTimes()

	lp := loadpoint.NewMockAPI(ctrl)
	lp.EXPECT().GetVehicle().Return(v).AnyTimes()
	lp.EXPECT().GetSoc().Return(50.0).AnyTimes()
	lp.EXPECT().EffectiveLimitSoc().Return(80).AnyTimes()
	lp.EXPECT().GetLimitEnergy().Return(0.0).AnyTimes()
	lp.EXPECT().GetTitle().Return("lp").AnyTimes()
	lp.EXPECT().EffectiveMinPower().Return(4140.0).AnyTimes()
	lp.EXPECT().EffectiveMaxPower().Return(11040.0).AnyTimes()
	lp.EXPECT().PlanMaxPower().Return(11040.0).AnyTimes()
	lp.EXPECT().GetMode().Return(api.ModeSmart).AnyTimes()
	lp.EXPECT().GetAlwaysCharge().Return(api.AlwaysChargeOff).AnyTimes()
	lp.EXPECT().GetStatus().Return(api.StatusB).AnyTimes()
	lp.EXPECT().GetSmartCostLimit().Return(nil).AnyTimes()
	lp.EXPECT().GetSocPlanGoals().Return(nil).AnyTimes()
	lp.EXPECT().EffectivePlanTime().Return(planTime).AnyTimes()
	lp.EXPECT().GetPlanGoal().Return(95.0, true).AnyTimes()
	lp.EXPECT().GetPlanRequiredDuration(95.0, 11040.0).Return(time.Hour).AnyTimes()
	lp.EXPECT().EffectivePlanStrategy().Return(api.PlanStrategy{}).AnyTimes()
	lp.EXPECT().GetPlan(planTime, time.Hour, time.Duration(0), false).Return(plan).AnyTimes()

	req, _ := site.loadpointRequest(lp, 8, tariff.SlotDuration, nil)

	assert.Equal(t, float32(9500), req.SMax)
	// 4.5 kWh stored take 5 kWh from the grid, none of it cleared at the 80% limit
	assert.InDeltaSlice(t, []float32{0, 1250, 1250, 1250, 1250, 0, 0, 0}, req.PDemand, 1)
}

// TestLoadpointRequestVehicleEfficiency guards that the efficiency learned by the soc estimator
// is handed to the optimizer, capped at the 1 the optimizer accepts
func TestLoadpointRequestVehicleEfficiency(t *testing.T) {
	config.Reset()
	t.Cleanup(config.Reset)

	site := &Site{log: util.NewLogger("foo")}
	ctrl := gomock.NewController(t)

	v := api.NewMockVehicle(ctrl)
	v.EXPECT().Capacity().Return(10.0).AnyTimes()
	v.EXPECT().GetTitle().Return("").AnyTimes()
	require.NoError(t, config.Vehicles().Add(config.NewStaticDevice(config.Named{Name: "eta"}, api.Vehicle(v))))

	lp := loadpoint.NewMockAPI(ctrl)
	lp.EXPECT().GetVehicle().Return(v).AnyTimes()
	lp.EXPECT().GetSoc().Return(50.0).AnyTimes()
	lp.EXPECT().EffectiveLimitSoc().Return(80).AnyTimes()
	lp.EXPECT().GetLimitEnergy().Return(0.0).AnyTimes()
	lp.EXPECT().GetTitle().Return("lp").AnyTimes()
	lp.EXPECT().EffectiveMinPower().Return(4140.0).AnyTimes()
	lp.EXPECT().EffectiveMaxPower().Return(11040.0).AnyTimes()
	lp.EXPECT().GetMode().Return(api.ModeOff).AnyTimes()
	lp.EXPECT().GetStatus().Return(api.StatusB).AnyTimes()

	store := vehicle.Settings(site.log, v).ChargeGradient()

	// no learned gradient uses the request's efficiency
	req, _ := site.loadpointRequest(lp, 8, tariff.SlotDuration, nil)
	assert.Zero(t, req.EtaC)

	// 125 Wh per soc percent of a 10 kWh battery is 80%
	require.NoError(t, store.Set(soc.Gradient{Energy: 12500, Soc: 100}))
	req, _ = site.loadpointRequest(lp, 8, tariff.SlotDuration, nil)
	assert.InDelta(t, 0.8, req.EtaC, 1e-6)

	// a capacity entered too high implies more than 100%
	require.NoError(t, store.Set(soc.Gradient{Energy: 9000, Soc: 100}))
	req, _ = site.loadpointRequest(lp, 8, tariff.SlotDuration, nil)
	assert.Equal(t, float32(1), req.EtaC)

	// an implausible gradient is not handed on
	require.NoError(t, store.Set(soc.Gradient{Energy: 50000, Soc: 100}))
	req, _ = site.loadpointRequest(lp, 8, tariff.SlotDuration, nil)
	assert.Zero(t, req.EtaC)
}

// TestApplyPlanGoalEnergy guards that an energy plan only asks for the missing energy on top of
// the current state instead of the full plan energy (optimizer#190)
func TestApplyPlanGoalEnergy(t *testing.T) {
	ctrl := gomock.NewController(t)

	lp := loadpoint.NewMockAPI(ctrl)
	lp.EXPECT().GetPlanGoal().Return(15.0, false).AnyTimes()
	lp.EXPECT().GetVehicle().Return(nil).AnyTimes()
	lp.EXPECT().EffectivePlanTime().Return(time.Now().Add(2 * time.Hour)).AnyTimes()
	lp.EXPECT().GetPlanRemainingEnergy().Return(11.0).AnyTimes() // 4 kWh charged already

	site := &Site{log: util.NewLogger("foo")}

	for _, sInitial := range []float32{0, 20000} { // offline vehicle, vehicle with soc
		bat := optimizer.BatteryConfig{SInitial: sInitial, SMax: 66000}
		site.applyPlanGoal(lp, &bat, 16, 0, time.Time{})

		require.Len(t, bat.SGoal, 16)
		assert.Equal(t, sInitial+11000, lo.Max(bat.SGoal), "s_initial %.0f", sInitial)
	}
}

// TestApplyPlanGoalSoc guards that all vehicle plans within the horizon become goals,
// not only the next one (#35547)
func TestApplyPlanGoalSoc(t *testing.T) {
	ctrl := gomock.NewController(t)

	now := time.Now()
	first := now.Add(2 * time.Hour)

	vehicle := api.NewMockVehicle(ctrl)
	vehicle.EXPECT().Capacity().Return(50.0).AnyTimes()

	lp := loadpoint.NewMockAPI(ctrl)
	lp.EXPECT().GetPlanGoal().Return(50.0, true).AnyTimes()
	lp.EXPECT().GetVehicle().Return(vehicle).AnyTimes()
	lp.EXPECT().EffectivePlanTime().Return(first).AnyTimes()
	lp.EXPECT().GetSocPlanGoals().Return([]loadpoint.PlanGoal{
		{Time: first, Soc: 50},
		{Time: now.Add(5 * time.Hour), Soc: 70},
		{Time: now.Add(6 * time.Hour), Soc: 90},   // above the limit
		{Time: now.Add(100 * time.Hour), Soc: 90}, // beyond horizon
		{Time: now.Add(-time.Hour), Soc: 90},      // past
	}).AnyTimes()

	site := &Site{log: util.NewLogger("foo")}

	bat := optimizer.BatteryConfig{SMax: 40000, CMax: 11000} // the plan beyond the horizon is reachable after it
	site.applyPlanGoal(lp, &bat, 32, 0, time.Time{})

	require.Len(t, bat.SGoal, 32)
	// goal values in slot order, independent of where applyPlanGoal's clock falls within the slot
	assert.Equal(t, []float32{25000, 35000, 45000}, lo.Filter(bat.SGoal, func(g float32, _ int) bool { return g > 0 }))
	assert.Equal(t, float32(45000), bat.SMax)

	// the limit holds until the plan before the goal above it has passed (#36467)
	require.Len(t, bat.SCap, 32)
	assert.Equal(t, float32(40000), bat.SCap[planSlot(now, now.Add(5*time.Hour))])
	assert.Equal(t, 1, lo.CountBy(bat.SCap, func(c float32) bool { return c > 0 }))
}

// TestPlanMarginWh guards that the margin is the smaller of 5% and 15 minutes at full power
func TestPlanMarginWh(t *testing.T) {
	withPlanMargin(t)

	lp := loadpoint.NewMockAPI(gomock.NewController(t))
	lp.EXPECT().PlanMaxPower().Return(4000.0).AnyTimes()

	bat := &optimizer.BatteryConfig{SInitial: 10000, EtaC: 0.8}
	assert.Zero(t, planMarginWh(lp, bat, 10000), "goal reached")
	assert.InDelta(t, 500, planMarginWh(lp, bat, 20000), 1e-6)
	assert.InDelta(t, 800, planMarginWh(lp, bat, 60000), 1e-3, "15 minutes at 4 kW and 80%")
}

// TestApplyPlanGoalMargin guards that the margin raises the next goal, but not the limit later plans are compared with
func TestApplyPlanGoalMargin(t *testing.T) {
	withPlanMargin(t)

	ctrl := gomock.NewController(t)
	now := time.Now()
	first := now.Add(2 * time.Hour)

	vehicle := api.NewMockVehicle(ctrl)
	vehicle.EXPECT().Capacity().Return(50.0).AnyTimes()

	lp := loadpoint.NewMockAPI(ctrl)
	lp.EXPECT().PlanMaxPower().Return(11000.0).AnyTimes()
	lp.EXPECT().GetPlanGoal().Return(80.0, true).AnyTimes()
	lp.EXPECT().GetVehicle().Return(vehicle).AnyTimes()
	lp.EXPECT().EffectivePlanTime().Return(first).AnyTimes()
	lp.EXPECT().GetSocPlanGoals().Return([]loadpoint.PlanGoal{
		{Time: first, Soc: 80},
		{Time: now.Add(5 * time.Hour), Soc: 81}, // above the limit, below the first goal's margin
	}).AnyTimes()

	site := &Site{log: util.NewLogger("foo")}

	bat := optimizer.BatteryConfig{SInitial: 20000, SMax: 40000, CMax: 11000}
	site.applyPlanGoal(lp, &bat, 32, 0, time.Time{})

	set := func(v float32, _ int) bool { return v > 0 }
	assert.Equal(t, []float32{41000, 40500}, lo.Filter(bat.SGoal, set))
	assert.Equal(t, []float32{41000}, lo.Filter(bat.SCap, set), "the cap leaves room for the margin")
}

// TestPlanGoalsInHorizon guards that the displayed goals keep their SoC above the limit
func TestPlanGoalsInHorizon(t *testing.T) {
	ctrl := gomock.NewController(t)

	now := time.Now()
	inside := []loadpoint.PlanGoal{
		{Time: now.Add(2 * time.Hour), Soc: 75},
		{Time: now.Add(5 * time.Hour), Soc: 90},
	}

	lp := loadpoint.NewMockAPI(ctrl)
	lp.EXPECT().GetSocPlanGoals().Return(append(inside,
		loadpoint.PlanGoal{Time: now.Add(100 * time.Hour), Soc: 90}, // beyond horizon
		loadpoint.PlanGoal{Time: now.Add(-time.Hour), Soc: 90},      // past
	))

	assert.Equal(t, inside, planGoalsInHorizon(lp, 32))
}

// TestApplyPlanGoalBeyondHorizon guards that a plan beyond the horizon asks for the energy that
// full power, after charging losses, cannot store between the horizon end and the plan time
func TestApplyPlanGoalBeyondHorizon(t *testing.T) {
	ctrl := gomock.NewController(t)

	vehicle := api.NewMockVehicle(ctrl)
	vehicle.EXPECT().Capacity().Return(50.0).AnyTimes()

	for _, tc := range []struct {
		name  string
		after time.Duration // plan time after horizon end
		goal  float32
	}{
		{"remainder by horizon end", 2 * time.Hour, 25000 - 3000*eta*2},
		{"reachable after horizon end", 8 * time.Hour, 0},
	} {
		var bat optimizer.BatteryConfig
		var slot time.Time

		// repeat if applyPlanGoal's clock crossed into the next slot, which moves the horizon end
		for slot != time.Now().Truncate(tariff.SlotDuration) {
			slot = time.Now().Truncate(tariff.SlotDuration)
			end := slot.Add(16 * tariff.SlotDuration)

			lp := loadpoint.NewMockAPI(ctrl)
			lp.EXPECT().GetPlanGoal().Return(50.0, true).AnyTimes()
			lp.EXPECT().GetVehicle().Return(vehicle).AnyTimes()
			lp.EXPECT().EffectivePlanTime().Return(end.Add(tc.after)).AnyTimes()
			lp.EXPECT().GetSocPlanGoals().Return(nil).AnyTimes()

			site := &Site{log: util.NewLogger("foo")}

			bat = optimizer.BatteryConfig{SInitial: 5000, SMax: 40000, CMax: 3000}
			site.applyPlanGoal(lp, &bat, 16, 0, time.Time{})
		}

		if tc.goal == 0 {
			assert.Nil(t, bat.SGoal, tc.name)
			continue
		}

		require.Len(t, bat.SGoal, 16, tc.name)
		assert.InDelta(t, tc.goal, bat.SGoal[15], 1, tc.name)
		assert.Equal(t, 1, lo.CountBy(bat.SGoal, func(g float32) bool { return g > 0 }), tc.name)
	}
}

func TestLoadpointCurrentAction(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
		status  api.ChargeStatus
		soc     float64
		want    string
	}{
		{"charging", true, api.StatusC, 0, actionCharge},
		{"enabled but idle (e.g. vehicle finished at limit)", true, api.StatusB, 0, actionStop},
		{"disabled", false, api.StatusB, 0, actionStop},
		{"charging at 100% soc with no explicit limit", true, api.StatusC, 100, actionStop},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lp := &Loadpoint{enabled: tc.enabled, status: tc.status, vehicleSoc: tc.soc}
			assert.Equal(t, tc.want, loadpointCurrentAction(lp))
		})
	}
}

func TestAsTimestamps(t *testing.T) {
	// now is 10 minutes into a 15-minute slot
	now := time.Date(2025, 1, 1, 12, 10, 0, 0, time.UTC)

	// dt[0]=300 means first event is 300s (5min) before end of current slot
	// dt[1..] just mark subsequent slot boundaries
	dt := []int{60 * 5, 60 * 15, 60 * 15}

	got := asTimestamps(dt, now)

	// current slot: 12:00–12:15
	// first timestamp: 12:15 - 5min = 12:10
	// subsequent: 12:15, 12:30
	assert.Equal(t, []time.Time{
		time.Date(2025, 1, 1, 12, 10, 0, 0, time.UTC),
		time.Date(2025, 1, 1, 12, 15, 0, 0, time.UTC),
		time.Date(2025, 1, 1, 12, 30, 0, 0, time.UTC),
	}, got)
}

func TestCoarsenHorizon(t *testing.T) {
	now := time.Date(2025, 1, 1, 7, 23, 0, 0, time.Local)
	minLen := 1 + 4*60 // 07:23 until Jan 3rd 19:30
	dt := timeSteps(minLen, now)
	ts := asTimestamps(dt, now)

	series := func(v float32) []float32 { return lo.RepeatBy(minLen, func(i int) float32 { return v + float32(i) }) }
	goal := make([]float32, minLen)
	goal[204] = 5000 // slot 10:15-10:30 on Jan 3rd, the departure
	req := optimizer.OptimizationInput{
		TimeSeries: optimizer.TimeSeries{Dt: dt, Gt: series(100), Ft: series(200), PN: series(0.3), PE: series(0.1)},
		Batteries:  []optimizer.BatteryConfig{{PDemand: series(10), SGoal: goal}, {}},
	}
	details := requestDetails{Timestamps: ts, DemandDetails: []demandDetail{{Values: series(50)}}}
	gt, ft, home := lo.Sum(req.TimeSeries.Gt), lo.Sum(req.TimeSeries.Ft), lo.Sum(details.DemandDetails[0].Values)
	pn, demand := req.TimeSeries.PN, req.Batteries[0].PDemand

	coarsenHorizon(&req, &details, defaultCoarseSlotsAfter)
	res := req.TimeSeries

	// quarter slots up to 48h and on to the full hour, then clock hours, the goal and the end cut short
	require.Len(t, res.Dt, 195+13)
	assert.Equal(t, 420, res.Dt[0])
	assert.Equal(t, lo.RepeatBy(194, func(int) int { return 900 }), res.Dt[1:195], "quarter slots until 08:00 on Jan 3rd")
	assert.Equal(t, time.Date(2025, 1, 3, 8, 0, 0, 0, time.Local), details.Timestamps[195])
	assert.Equal(t, []int{3600, 3600, 1800, 1800, 3600}, res.Dt[195:200], "goal at 10:30 ends its hour early")
	assert.Equal(t, 1800, res.Dt[len(res.Dt)-1], "last hour ends with the forecast at 19:30")
	schedule := optimizerSchedule{timestamps: details.Timestamps, dt: res.Dt}
	assert.Equal(t, time.Date(2025, 1, 3, 10, 30, 0, 0, time.Local), schedule.end(197))
	assert.Equal(t, time.Date(2025, 1, 3, 19, 30, 0, 0, time.Local), schedule.end(len(res.Dt)-1))

	// energies are preserved, prices averaged by duration, the goal keeps its end
	assert.InDelta(t, gt, lo.Sum(res.Gt), 0.1)
	assert.InDelta(t, ft, lo.Sum(res.Ft), 0.1)
	assert.InDelta(t, home, lo.Sum(details.DemandDetails[0].Values), 0.1)
	assert.InDelta(t, lo.Mean(pn[195:199]), res.PN[195], 1e-4)
	assert.InDelta(t, lo.Sum(demand[195:199]), req.Batteries[0].PDemand[195], 0.01)
	assert.Equal(t, float32(5000), req.Batteries[0].SGoal[197])
	assert.Equal(t, 1, lo.CountBy(req.Batteries[0].SGoal, func(v float32) bool { return v != 0 }))
	assert.Nil(t, req.Batteries[1].PDemand)
	assert.Nil(t, req.Batteries[1].SGoal)

	// within 48h nothing changes
	short := optimizer.OptimizationInput{TimeSeries: optimizer.TimeSeries{Dt: timeSteps(4*47, now)}}
	short.TimeSeries.Gt = lo.RepeatBy(len(short.TimeSeries.Dt), func(int) float32 { return 1 })
	before := requestDetails{Timestamps: asTimestamps(short.TimeSeries.Dt, now)}
	after := before
	dt = append([]int(nil), short.TimeSeries.Dt...)
	coarsenHorizon(&short, &after, defaultCoarseSlotsAfter)
	assert.Equal(t, dt, short.TimeSeries.Dt)
	assert.Equal(t, before, after)

	// an earlier boundary coarsens the same request
	short.TimeSeries.PN = short.TimeSeries.Gt
	short.TimeSeries.PE = short.TimeSeries.Gt
	coarsenHorizon(&short, &after, 24*time.Hour)
	assert.Less(t, len(short.TimeSeries.Dt), 4*47)
	assert.InDelta(t, float32(4*47), lo.Sum(short.TimeSeries.Gt), 0.1)
}

func TestCoarsenHorizonConstantPrice(t *testing.T) {
	now := time.Date(2025, 1, 1, 7, 14, 32, 0, time.Local) // first slot is 28s
	minLen := 1 + 4*60
	dt := timeSteps(minLen, now)

	series := func(v float32) []float32 { return lo.RepeatBy(minLen, func(int) float32 { return v }) }
	req := optimizer.OptimizationInput{
		TimeSeries: optimizer.TimeSeries{Dt: dt, PN: series(0.00032), PE: series(0.00008)},
	}
	details := requestDetails{Timestamps: asTimestamps(dt, now)}

	coarsenHorizon(&req, &details, defaultCoarseSlotsAfter)
	res := req.TimeSeries

	require.Less(t, len(res.Dt), minLen)
	require.Equal(t, 28, res.Dt[0])
	assert.Equal(t, []float32{0.00032}, lo.Uniq(res.PN))
	assert.Equal(t, []float32{0.00008}, lo.Uniq(res.PE))
}

func TestCoarsenHorizonCap(t *testing.T) {
	now := time.Date(2025, 1, 1, 7, 23, 0, 0, time.Local)
	minLen := 1 + 4*60
	dt := timeSteps(minLen, now)

	zero := make([]float32, minLen)
	sCap := make([]float32, minLen)
	sCap[201] = 4000 // slot 09:30-09:45 on Jan 3rd, the last before the late charging window
	req := optimizer.OptimizationInput{
		TimeSeries: optimizer.TimeSeries{Dt: dt, Gt: zero, Ft: zero, PN: zero, PE: zero},
		Batteries:  []optimizer.BatteryConfig{{SCap: sCap}},
	}
	details := requestDetails{Timestamps: asTimestamps(dt, now)}

	coarsenHorizon(&req, &details, defaultCoarseSlotsAfter)
	res := req.TimeSeries

	// the optimizer rejects series of differing length
	require.Len(t, req.Batteries[0].SCap, len(res.Dt))
	assert.Equal(t, []int{3600, 2700, 900, 3600}, res.Dt[195:199], "cap at 09:45 ends its hour early")
	assert.Equal(t, float32(4000), req.Batteries[0].SCap[196])
	assert.Equal(t, 1, lo.CountBy(req.Batteries[0].SCap, func(v float32) bool { return v != 0 }))
	schedule := optimizerSchedule{timestamps: details.Timestamps, dt: res.Dt}
	assert.Equal(t, time.Date(2025, 1, 3, 9, 45, 0, 0, time.Local), schedule.end(196))
}

func TestCoarseSlotsAfter(t *testing.T) {
	for _, tc := range []struct {
		env     string
		hosted  bool
		res     time.Duration
		invalid bool
	}{
		{"", false, defaultCoarseSlotsAfter, false},
		{"", true, defaultCoarseSlotsAfter, false},
		{"72", false, 72 * time.Hour, false},
		{"72", true, defaultCoarseSlotsAfter, false}, // the hosted optimizer always coarsens after 48h
		{"0", false, 0, false},
		{"foo", false, defaultCoarseSlotsAfter, true},
		{"72h", false, defaultCoarseSlotsAfter, true},
		{"-1", false, defaultCoarseSlotsAfter, true},
	} {
		t.Setenv("OPTIMIZER_COARSEN_AFTER", tc.env)

		res, err := coarseSlotsAfter(tc.hosted)
		assert.Equal(t, tc.res, res, "env %q hosted %v", tc.env, tc.hosted)
		assert.Equal(t, tc.invalid, err != nil, "env %q hosted %v", tc.env, tc.hosted)
	}
}

func TestPlanSlot(t *testing.T) {
	// now aligned to a 15-minute boundary: s_goal[i] models the SoC at the END of slot i,
	// so a plan 2h out (exactly 8 slots away) must land on slot 7, not 8 (#33831)
	now := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	assert.Equal(t, 7, planSlot(now, now.Add(2*time.Hour)))
	assert.Equal(t, 0, planSlot(now, now.Add(15*time.Minute)))
	assert.Equal(t, 0, planSlot(now, now.Add(5*time.Minute)))

	// now 10 minutes into a slot: the partial first slot (5min) absorbs the offset
	now2 := time.Date(2025, 1, 1, 12, 10, 0, 0, time.UTC)
	assert.Equal(t, 7, planSlot(now2, now2.Add(110*time.Minute)))

	// deadline not in the future
	assert.Equal(t, -1, planSlot(now, now))
	assert.Equal(t, -1, planSlot(now, now.Add(-time.Minute)))
}

func TestUnmodelledPower(t *testing.T) {
	ctrl := gomock.NewController(t)

	for _, tc := range []struct {
		name            string
		mode            api.ChargeMode
		alwaysCharge    api.AlwaysCharge
		status          api.ChargeStatus
		power, minPower float64
		expected        float64
	}{
		{"smart charging", api.ModeSmart, api.AlwaysChargeOff, api.StatusC, 4000, 1380, 4000},
		{"smart connected", api.ModeSmart, api.AlwaysChargeOff, api.StatusB, 0, 1380, 0},
		{"always charge floor before meter caught up", api.ModeSmart, api.AlwaysChargeOn, api.StatusC, 0, 4000, 4000},
		{"always charge floor must not lower measured", api.ModeSmart, api.AlwaysChargeOn, api.StatusC, 4000, 1000, 4000},
		{"always charge floor only applies while charging", api.ModeSmart, api.AlwaysChargeOn, api.StatusB, 0, 4000, 0},
		{"always charge floor only in smart mode", api.ModeNow, api.AlwaysChargeOn, api.StatusC, 0, 4000, 0},
		{"negative measurement clamped", api.ModeSmart, api.AlwaysChargeOff, api.StatusC, -100, 0, 0},
	} {
		lp := loadpoint.NewMockAPI(ctrl)
		lp.EXPECT().GetMode().Return(tc.mode).AnyTimes()
		lp.EXPECT().GetAlwaysCharge().Return(tc.alwaysCharge).AnyTimes()
		lp.EXPECT().GetStatus().Return(tc.status).AnyTimes()
		lp.EXPECT().GetChargePower().Return(tc.power).AnyTimes()
		lp.EXPECT().EffectiveMinPower().Return(tc.minPower).AnyTimes()

		assert.Equal(t, tc.expected, unmodelledPower(lp), tc.name)
	}
}

func TestBatteryForecastSocExtremes(t *testing.T) {
	now := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	schedule := optimizerSchedule{
		timestamps: []time.Time{now, now.Add(tariff.SlotDuration), now.Add(2 * tariff.SlotDuration)},
		dt:         []int{900, 900, 900},
	}

	for _, tc := range []struct {
		name      string
		req       []optimizer.BatteryConfig
		soc       [][]float32
		high, low *batteryForecastSlot
	}{
		{
			"no home battery",
			[]optimizer.BatteryConfig{{SMax: 80}}, // SCapacity unset → vehicle
			[][]float32{{1000, 2000}},
			nil, nil,
		},
		{
			"single home battery rising — reaches full",
			[]optimizer.BatteryConfig{{SCapacity: 1000, SMax: 1000}},
			[][]float32{{200, 500, 1000}},
			&batteryForecastSlot{slot: 2, soc: 100, limit: true},
			&batteryForecastSlot{slot: 0, soc: 20, limit: false},
		},
		{
			"single home battery falling — reaches empty",
			[]optimizer.BatteryConfig{{SCapacity: 1000, SMax: 1000}},
			[][]float32{{900, 500, 0}},
			&batteryForecastSlot{slot: 0, soc: 90, limit: false},
			&batteryForecastSlot{slot: 2, soc: 0, limit: true},
		},
		{
			"single home battery — local extremes (no limit reached)",
			[]optimizer.BatteryConfig{{SCapacity: 1000, SMax: 900, SMin: 100}},
			[][]float32{{500, 800, 200}},
			&batteryForecastSlot{slot: 1, soc: 80, limit: false},
			&batteryForecastSlot{slot: 2, soc: 20, limit: false},
		},
		{
			"two home batteries aggregated",
			[]optimizer.BatteryConfig{
				{SCapacity: 1000, SMax: 1000},
				{SCapacity: 1000, SMax: 1000},
			},
			[][]float32{
				{200, 400, 1000},
				{800, 400, 1000},
			},
			&batteryForecastSlot{slot: 2, soc: 100, limit: true},
			&batteryForecastSlot{slot: 1, soc: 40, limit: false},
		},
		{
			"vehicle and home battery — vehicle ignored",
			[]optimizer.BatteryConfig{
				{SMax: 80},                    // vehicle
				{SCapacity: 1000, SMax: 1000}, // home
			},
			[][]float32{
				{0, 0, 80},
				{200, 500, 900},
			},
			&batteryForecastSlot{slot: 2, soc: 90, limit: false},
			&batteryForecastSlot{slot: 0, soc: 20, limit: false},
		},
		{
			"first slot at SMax wins for highest",
			[]optimizer.BatteryConfig{{SCapacity: 1000, SMax: 1000}},
			[][]float32{{500, 1000, 1000}},
			&batteryForecastSlot{slot: 1, soc: 100, limit: true},
			&batteryForecastSlot{slot: 0, soc: 50, limit: false},
		},
		{
			"already full — no highest",
			[]optimizer.BatteryConfig{{SCapacity: 1000, SMax: 1000, SInitial: 1000}},
			[][]float32{{1000, 1000, 500}},
			nil,
			&batteryForecastSlot{slot: 2, soc: 50, limit: false},
		},
		{
			"already empty — no lowest",
			[]optimizer.BatteryConfig{{SCapacity: 1000, SMax: 1000, SMin: 100, SInitial: 100}},
			[][]float32{{100, 100, 500}},
			&batteryForecastSlot{slot: 2, soc: 50, limit: false},
			nil,
		},
		{
			"near SMax is not full",
			[]optimizer.BatteryConfig{{SCapacity: 1000, SMax: 1000}},
			[][]float32{{500, 999, 800}},
			&batteryForecastSlot{slot: 1, soc: 99.9, limit: false},
			&batteryForecastSlot{slot: 0, soc: 50, limit: false},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := make([]optimizer.BatteryResult, len(tc.soc))
			for i, s := range tc.soc {
				resp[i] = optimizer.BatteryResult{StateOfCharge: s}
			}

			high, low := batteryForecastSocExtremes(tc.req, resp, schedule, now)

			if tc.high == nil {
				assert.Nil(t, high, "high")
			} else {
				require.NotNil(t, high, "high")
				assert.Equal(t, tc.high.slot, high.slot, "high.slot")
				assert.InDelta(t, tc.high.soc, high.soc, 1e-3, "high.soc")
				assert.Equal(t, tc.high.limit, high.limit, "high.limit")
			}
			if tc.low == nil {
				assert.Nil(t, low, "low")
			} else {
				require.NotNil(t, low, "low")
				assert.Equal(t, tc.low.slot, low.slot, "low.slot")
				assert.InDelta(t, tc.low.soc, low.soc, 1e-3, "low.soc")
				assert.Equal(t, tc.low.limit, low.limit, "low.limit")
			}
		})
	}
}

func TestBatteryForecastActiveSlot(t *testing.T) {
	req := []optimizer.BatteryConfig{{SCapacity: 1000, SMax: 1000}}
	resp := []optimizer.BatteryResult{{StateOfCharge: []float32{1000, 500, 800}}}
	base := time.Date(2025, 1, 1, 12, 15, 0, 0, time.UTC)
	timestamps := []time.Time{base.Add(-time.Second), base, base.Add(tariff.SlotDuration)}
	schedule := optimizerSchedule{timestamps: timestamps, dt: []int{1, 900, 900}}
	now := base.Add(4 * time.Second)

	high, low := batteryForecastSocExtremes(req, resp, schedule, now)
	require.NotNil(t, high)
	require.NotNil(t, low)
	assert.Equal(t, 2, high.slot)
	assert.InDelta(t, 80, high.soc, 1e-3)
	assert.Equal(t, 1, low.slot)
	assert.InDelta(t, 50, low.soc, 1e-3)

	forecast := (&Site{}).addBatteryForecastTotals(req, resp, schedule, now)
	require.NotNil(t, forecast)
	require.NotNil(t, forecast.Highest)
	require.NotNil(t, forecast.Lowest)
	assert.Equal(t, timestamps[2].Add(tariff.SlotDuration), forecast.Highest.Time)
	assert.Equal(t, timestamps[1].Add(tariff.SlotDuration), forecast.Lowest.Time)

	resp[0].StateOfCharge = []float32{500, 1000, 800}
	forecast = (&Site{}).addBatteryForecastTotals(req, resp, schedule, now)
	require.NotNil(t, forecast)
	require.NotNil(t, forecast.Highest)
	assert.True(t, forecast.Highest.Limit)
	assert.Equal(t, timestamps[1].Add(tariff.SlotDuration), forecast.Highest.Time)

	resp[0].StateOfCharge = []float32{500, 0, 200}
	forecast = (&Site{}).addBatteryForecastTotals(req, resp, schedule, now)
	require.NotNil(t, forecast)
	require.NotNil(t, forecast.Lowest)
	assert.True(t, forecast.Lowest.Limit)
	assert.Equal(t, timestamps[1].Add(tariff.SlotDuration), forecast.Lowest.Time)
	assert.Nil(t, (&Site{}).addBatteryForecastTotals(req, resp, schedule, base.Add(2*tariff.SlotDuration)))
}

// TestBatteryRequestGridModes ensures grid charging and discharging are only
// offered to the optimizer for batteries that support the respective mode
func TestBatteryRequestGridModes(t *testing.T) {
	newBatteryDevice := func(t *testing.T, modes ...api.BatteryMode) config.Device[api.Meter] {
		batCon := api.NewMockBatteryController(gomock.NewController(t))
		batCon.EXPECT().BatteryModes().Return(modes).AnyTimes()

		return config.NewStaticDevice(config.Named{}, api.Meter(&struct {
			api.Meter
			api.BatteryController
		}{
			BatteryController: batCon,
		}))
	}

	site := &Site{log: util.NewLogger("foo"), batteryGridDischarge: true}
	capacity, soc := 10.0, 50.0
	m := types.Measurement{Capacity: &capacity, Soc: &soc, Efficiency: new(0.81)}

	req, _ := site.batteryRequest(newBatteryDevice(t, api.BatteryNormal, api.BatteryHoldDischarge, api.BatteryCharge), m, nil, 8, 15*time.Minute)
	assert.True(t, req.ChargeFromGrid)
	assert.InDelta(t, 0.9, req.EtaC, 1e-6, "round trip efficiency is split evenly")
	assert.InDelta(t, 0.9, req.EtaD, 1e-6)
	assert.False(t, req.DischargeToGrid, "grid discharge opt-in must not apply to a battery without discharge mode")

	req, _ = site.batteryRequest(newBatteryDevice(t, api.BatteryNormal, api.BatteryDischarge), m, nil, 8, 15*time.Minute)
	assert.False(t, req.ChargeFromGrid)
	assert.True(t, req.DischargeToGrid)

	site.batteryGridDischarge = false
	req, _ = site.batteryRequest(newBatteryDevice(t, api.BatteryNormal, api.BatteryDischarge), m, nil, 8, 15*time.Minute)
	assert.False(t, req.DischargeToGrid, "grid discharge requires the opt-in")
}

// TestBatteryRequestExternalMode ensures an external battery mode is relayed as power limits
func TestBatteryRequestExternalMode(t *testing.T) {
	batCon := api.NewMockBatteryController(gomock.NewController(t))
	batCon.EXPECT().BatteryModes().Return([]api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge, api.BatteryCharge}).AnyTimes()
	dev := config.NewStaticDevice(config.Named{}, api.Meter(&struct {
		api.Meter
		api.BatteryController
	}{
		BatteryController: batCon,
	}))

	limit := 0.5
	site := &Site{log: util.NewLogger("foo"), batteryGridChargeLimit: &limit}
	capacity, soc := 10.0, 50.0
	m := types.Measurement{Capacity: &capacity, Soc: &soc}
	rates := api.Rates{{Value: 0.1}, {Value: 1}}

	for _, tc := range []struct {
		mode       api.BatteryMode
		cMax, dMax float32
		fromGrid   bool
		demand     []float32
	}{
		{api.BatteryUnknown, batteryPower, batteryPower, true, []float32{batteryPower / 4, 0}},
		{api.BatteryNormal, batteryPower, batteryPower, false, nil},
		{api.BatteryHoldDischarge, batteryPower, 0, false, nil},
		{api.BatteryCharge, batteryPower, 0, true, []float32{batteryPower / 4, batteryPower / 4}},
		{api.BatteryDischarge, batteryPower, batteryPower, false, nil}, // unsupported, falls back to normal
	} {
		site.batteryModeExternal = tc.mode
		req, _ := site.batteryRequest(dev, m, rates, 2, 15*time.Minute)

		assert.Equal(t, tc.cMax, req.CMax, tc.mode)
		assert.Equal(t, tc.dMax, req.DMax, tc.mode)
		assert.Equal(t, tc.fromGrid, req.ChargeFromGrid, tc.mode)
		assert.Equal(t, tc.demand, req.PDemand, tc.mode)
	}
}

// Batteries without soc limits must still get the full capacity as SMax, otherwise the
// optimizer treats any charge as exceeding the limit and never charges the battery.
func TestBatteryRequestWithoutSocLimiter(t *testing.T) {
	site := &Site{log: util.NewLogger("foo")}
	capacity, soc := 10.0, 50.0
	dev := config.NewStaticDevice(config.Named{}, api.Meter(&struct{ api.Meter }{}))

	req, _ := site.batteryRequest(dev, types.Measurement{Capacity: &capacity, Soc: &soc}, nil, 8, 15*time.Minute)

	assert.Equal(t, float32(0), req.SMin)
	assert.Equal(t, float32(10000), req.SMax)
}

func TestBatteryRequestGridChargePower(t *testing.T) {
	site := &Site{log: util.NewLogger("foo")}
	capacity, soc := 10.0, 50.0
	dev := config.NewStaticDevice(config.Named{}, api.Meter(&struct {
		api.Meter
		api.BatteryPowerLimiter
		api.BatteryGridChargeLimiter
	}{
		BatteryPowerLimiter:      &mockBatteryPowerLimiter{charge: 18000, discharge: 18000},
		BatteryGridChargeLimiter: implement.BatteryGridChargeLimiter(func() (float64, error) { return 5000, nil }),
	}))

	req, _ := site.batteryRequest(dev, types.Measurement{Capacity: &capacity, Soc: &soc}, nil, 8, 15*time.Minute)

	assert.Equal(t, float32(18000), req.CMax)
	assert.Equal(t, float32(5000), req.CMaxImp)
}

// TestBatteryRequestGridChargeFixed ensures grid charging is planned on/off if forced charging draws a known power
func TestBatteryRequestGridChargeFixed(t *testing.T) {
	charge := []api.BatteryMode{api.BatteryNormal, api.BatteryCharge}

	for _, tc := range []struct {
		name     string
		modes    []api.BatteryMode
		power    float64
		err      error
		exempt   bool
		external api.BatteryMode
		expected bool
	}{
		{name: "known power", modes: charge, power: 5000, expected: true},
		{name: "unknown power", modes: charge},
		{name: "failed read", modes: charge, err: errors.New("foo")},
		{name: "exempt", modes: charge, power: 5000, exempt: true},
		{name: "no charge mode", modes: []api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge}, power: 5000},
		{name: "external charge", modes: charge, power: 5000, external: api.BatteryCharge, expected: true},
		{name: "external normal", modes: charge, power: 5000, external: api.BatteryNormal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			batCon := api.NewMockBatteryController(gomock.NewController(t))
			batCon.EXPECT().BatteryModes().Return(tc.modes).AnyTimes()

			dev := config.NewStaticDevice(config.Named{}, api.Meter(&struct {
				api.Meter
				api.BatteryController
				api.BatteryGridChargeLimiter
				api.BatteryGridChargeExempt
			}{
				BatteryController:        batCon,
				BatteryGridChargeLimiter: implement.BatteryGridChargeLimiter(func() (float64, error) { return tc.power, tc.err }),
				BatteryGridChargeExempt:  implement.BatteryGridChargeExempt(func() bool { return tc.exempt }),
			}))

			site := &Site{log: util.NewLogger("foo"), batteryModeExternal: tc.external}
			capacity, soc := 10.0, 50.0

			req, _ := site.batteryRequest(dev, types.Measurement{Capacity: &capacity, Soc: &soc}, nil, 8, 15*time.Minute)
			assert.Equal(t, tc.expected, req.CImpFixed)
		})
	}
}

// TestBatteryRequestGridChargePowerDemand ensures the grid charging demand does not exceed the grid charge power
func TestBatteryRequestGridChargePowerDemand(t *testing.T) {
	ctrl := gomock.NewController(t)

	limit := 0.1
	site := &Site{log: util.NewLogger("foo"), batteryGridChargeLimit: &limit}
	capacity, soc := 10.0, 50.0
	dev := config.NewStaticDevice(config.Named{}, api.Meter(&struct {
		api.Meter
		api.BatteryController
		api.BatteryPowerLimiter
		api.BatteryGridChargeLimiter
	}{
		BatteryController:        batteryControllerMock(ctrl),
		BatteryPowerLimiter:      &mockBatteryPowerLimiter{charge: 18000, discharge: 18000},
		BatteryGridChargeLimiter: implement.BatteryGridChargeLimiter(func() (float64, error) { return 5000, nil }),
	}))
	m := types.Measurement{Capacity: &capacity, Soc: &soc}

	// 5 kW for 15 min
	expect := []float32{1250, 1250}

	req, _ := site.batteryRequest(dev, m, api.Rates{{Value: 0.05}, {Value: 0.05}}, 2, 15*time.Minute)
	assert.Equal(t, expect, req.PDemand, "grid charge limit")

	site.batteryModeExternal = api.BatteryCharge
	req, _ = site.batteryRequest(dev, m, nil, 2, 15*time.Minute)
	assert.Equal(t, expect, req.PDemand, "external charge mode")
}

// TestBatteryRequestSocLimitsClamp ensures the reported soc is always clamped into
// the resulting [SMin, SMax] range, even when it lies outside the configured soc
// limits (e.g. right after a firmware update changed the reported soc or the min/max
// soc settings) - otherwise the optimizer is infeasible from the first slot.
func TestBatteryRequestSocLimitsClamp(t *testing.T) {
	site := &Site{log: util.NewLogger("foo")}
	dev := config.NewStaticDevice(config.Named{}, api.Meter(&struct{ api.Meter }{}))
	capacity := 10.0 // kWh

	measurement := func(soc, minSoc, maxSoc float64) types.Measurement {
		return types.Measurement{Capacity: &capacity, Soc: &soc, MinSoc: &minSoc, MaxSoc: &maxSoc}
	}

	t.Run("soc below minSoc", func(t *testing.T) {
		req, _ := site.batteryRequest(dev, measurement(15, 20, 100), nil, 8, 15*time.Minute)

		assert.Equal(t, float32(1500), req.SMin)
		assert.Equal(t, float32(10000), req.SMax)
		assert.LessOrEqual(t, req.SMin, req.SInitial)
	})

	t.Run("soc above maxSoc", func(t *testing.T) {
		req, _ := site.batteryRequest(dev, measurement(95, 0, 80), nil, 8, 15*time.Minute)

		assert.Equal(t, float32(0), req.SMin)
		assert.Equal(t, float32(9500), req.SMax)
		assert.GreaterOrEqual(t, req.SMax, req.SInitial)
	})

	t.Run("soc within limits", func(t *testing.T) {
		req, _ := site.batteryRequest(dev, measurement(50, 20, 80), nil, 8, 15*time.Minute)

		assert.Equal(t, float32(2000), req.SMin)
		assert.Equal(t, float32(8000), req.SMax)
	})

	t.Run("empty maxSoc defaults to 100%", func(t *testing.T) {
		req, _ := site.batteryRequest(dev, measurement(50, 20, 0), nil, 8, 15*time.Minute)

		assert.Equal(t, float32(2000), req.SMin)
		assert.Equal(t, float32(10000), req.SMax)
	})
}

// charge goal for vehicles with and without known capacity/soc, see #32890
func TestLoadpointRequestChargeGoal(t *testing.T) {
	site := &Site{log: util.NewLogger("foo")}

	for _, tc := range []struct {
		name                  string
		capacity, soc         float64 // kWh, percent
		limitSoc              int     // percent
		limitEnergy, charged  float64 // kWh, Wh
		wantInitial, wantSMax float32 // Wh
	}{
		{"soc limit", 50, 20, 80, 0, 0, 10000, 40000},
		{"no capacity, energy limit", 0, 0, 100, 10, 0, 0, 10000},
		{"no capacity, energy limit partially charged", 0, 0, 100, 10, 4000, 4000, 10000},
		{"no capacity, limit exceeded", 0, 0, 100, 10, 11000, 11000, 11000},
		{"no capacity, energy plan", 0, 0, 100, 0, 2000, 1800, 6800},
		{"capacity but no soc, energy limit", 50, 0, 100, 10, 0, 0, 10000},
		{"capacity but no soc, no energy limit", 50, 0, 100, 0, 0, 0, 50000},
		{"capacity but no soc, partially charged", 50, 0, 100, 0, 10000, 9000, 50000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			v := api.NewMockVehicle(ctrl)
			v.EXPECT().Capacity().Return(tc.capacity).AnyTimes()
			v.EXPECT().GetTitle().Return("").AnyTimes()

			lp := loadpoint.NewMockAPI(ctrl)
			lp.EXPECT().GetVehicle().Return(v).AnyTimes()
			lp.EXPECT().GetSoc().Return(tc.soc).AnyTimes()
			lp.EXPECT().EffectiveLimitSoc().Return(tc.limitSoc).AnyTimes()
			lp.EXPECT().GetLimitEnergy().Return(tc.limitEnergy).AnyTimes()
			lp.EXPECT().GetChargedEnergy().Return(tc.charged).AnyTimes()
			lp.EXPECT().GetTitle().Return("lp").AnyTimes()
			lp.EXPECT().EffectiveMinPower().Return(1380.0).AnyTimes()
			lp.EXPECT().EffectiveMaxPower().Return(11000.0).AnyTimes()
			lp.EXPECT().GetMode().Return(api.ModeSmart).AnyTimes()
			lp.EXPECT().GetAlwaysCharge().Return(api.AlwaysChargeOff).AnyTimes()
			lp.EXPECT().GetStatus().Return(api.StatusB).AnyTimes()
			lp.EXPECT().GetSmartCostLimit().Return(nil).AnyTimes()
			lp.EXPECT().EffectivePlanStrategy().Return(api.PlanStrategy{}).AnyTimes()
			lp.EXPECT().EffectivePlanTime().Return(time.Time{}).AnyTimes()
			lp.EXPECT().GetPlanGoal().Return(0.0, false).AnyTimes()
			lp.EXPECT().GetSocPlanGoals().Return(nil).AnyTimes()
			lp.EXPECT().GetPlanRemainingEnergy().Return(5.0).AnyTimes()

			req, detail := site.loadpointRequest(lp, 8, 15*time.Minute, nil)

			assert.Equal(t, tc.wantInitial, req.SInitial)
			assert.Equal(t, tc.wantSMax, req.SMax)
			assert.Equal(t, tc.capacity == 0 || tc.soc == 0, detail.SocUnknown, "soc unknown")
		})
	}
}

func TestLoadpointRequestChargingState(t *testing.T) {
	site := &Site{log: util.NewLogger("foo")}

	for status, want := range map[api.ChargeStatus]bool{api.StatusA: false, api.StatusB: false, api.StatusC: true} {
		t.Run(string(status), func(t *testing.T) {
			ctrl := gomock.NewController(t)

			v := api.NewMockVehicle(ctrl)
			v.EXPECT().Capacity().Return(50.0).AnyTimes()
			v.EXPECT().GetTitle().Return("").AnyTimes()

			lp := loadpoint.NewMockAPI(ctrl)
			lp.EXPECT().GetVehicle().Return(v).AnyTimes()
			lp.EXPECT().GetSoc().Return(20.0).AnyTimes()
			lp.EXPECT().EffectiveLimitSoc().Return(80).AnyTimes()
			lp.EXPECT().GetLimitEnergy().Return(0.0).AnyTimes()
			lp.EXPECT().GetTitle().Return("lp").AnyTimes()
			lp.EXPECT().EffectiveMinPower().Return(1380.0).AnyTimes()
			lp.EXPECT().EffectiveMaxPower().Return(11000.0).AnyTimes()
			lp.EXPECT().GetMode().Return(api.ModeNow).AnyTimes()
			lp.EXPECT().GetStatus().Return(status).AnyTimes()
			lp.EXPECT().EffectivePlanTime().Return(time.Time{}).AnyTimes()
			lp.EXPECT().GetAlwaysCharge().Return(api.AlwaysChargeOff).AnyTimes()
			lp.EXPECT().GetChargePower().Return(11000.0).AnyTimes()
			lp.EXPECT().GetRemainingEnergy().Return(0.0).AnyTimes()

			req, _ := site.loadpointRequest(lp, 8, 15*time.Minute, nil)

			assert.Equal(t, want, req.CActive)
		})
	}
}

func TestOptimizerChargingStrategy(t *testing.T) {
	site := &Site{log: util.NewLogger("foo")}

	// default when unset
	assert.Equal(t, defaultOptimizerChargingStrategy, site.GetOptimizerChargingStrategy())

	// invalid value rejected, strategy unchanged
	require.Error(t, site.SetOptimizerChargingStrategy("bogus"))
	assert.Equal(t, defaultOptimizerChargingStrategy, site.GetOptimizerChargingStrategy())

	// valid change is applied (re-trigger is gated on sponsor/enabled, not unit-tested here)
	require.NoError(t, site.SetOptimizerChargingStrategy(string(optimizer.OptimizerStrategyChargingStrategyAttenuateGridPeaks)))
	assert.Equal(t, "attenuate_grid_peaks", site.GetOptimizerChargingStrategy())
}

func TestEndOfHorizonValue(t *testing.T) {
	const (
		eta   = 0.9
		later = 0.4
	)

	for _, tc := range []struct {
		name      string
		pN, pE    float32
		canExport bool
		want      float32
	}{
		{"battery, export below import", 0.3, 0.08, true, later * eta * 0.99},
		{"battery, export above later", 0.3, 0.45, true, 0.45 / eta * 1.01},
		{"vehicle, export below import", 0.3, 0.08, false, 0.3 * eta * 0.99},
		{"vehicle, export above import", 0.3, 0.33, false, 0.3 * eta * 0.99},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := endOfHorizonValue([]float32{tc.pN, 2 * tc.pN}, []float32{tc.pE, 2 * tc.pE}, later, eta, tc.canExport)
			assert.InDelta(t, tc.want, got, 1e-6)
		})
	}
}

func TestPriceBeyondHorizon(t *testing.T) {
	const day = 96

	// one price per day: 0.1, 0.2, 0.3, with a peak in the last quarter of the day
	grid := make(api.Rates, 3*day)
	for i := range grid {
		grid[i].Value = float64(1+i/day) / 10
		if i%day >= day*3/4 {
			grid[i].Value++
		}
	}

	for _, tc := range []struct {
		name   string
		known  int
		minLen int
		want   float32
	}{
		{"short horizon, nothing beyond", 80, 80, 0.1e-3},
		{"last day of the horizon", 2 * day, 2 * day, 0.2e-3},
		{"day after the horizon", 3 * day, day, 0.2e-3},
		{"less than a day beyond", day + 80, day, 0.2e-3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.InDelta(t, tc.want, priceBeyondHorizon(grid[:tc.known], tc.minLen), 1e-9)
		})
	}
}

func TestGridExportLimit(t *testing.T) {
	site := &Site{log: util.NewLogger("foo")}

	// disabled by default
	assert.Equal(t, 0.0, site.GetGridExportLimit())

	// invalid value rejected, limit unchanged, see TestValidateExportLimit
	require.Error(t, site.SetGridExportLimit(-1))
	assert.Equal(t, 0.0, site.GetGridExportLimit())

	require.NoError(t, site.SetGridExportLimit(7000))
	assert.Equal(t, 7000.0, site.GetGridExportLimit())
}

func TestProfilePercentile(t *testing.T) {
	site := &Site{log: util.NewLogger("foo")}

	// average by default
	assert.Nil(t, site.GetProfilePercentile())

	ptr := func(v float64) *float64 { return &v }

	// out of range rejected, unchanged
	require.Error(t, site.SetProfilePercentile(ptr(101)))
	assert.Nil(t, site.GetProfilePercentile())

	require.NoError(t, site.SetProfilePercentile(ptr(50)))
	assert.Equal(t, 50.0, *site.GetProfilePercentile())

	// delete reverts to average
	require.NoError(t, site.SetProfilePercentile(nil))
	assert.Nil(t, site.GetProfilePercentile())
}

func TestOptimizerRiskProfile(t *testing.T) {
	site := &Site{log: util.NewLogger("foo")}
	t.Cleanup(func() { require.NoError(t, settings.Delete(keys.OptimizerRiskProfile)) })

	// default if never set
	assert.Equal(t, &api.RiskProfile{Solar: 0.3, Demand: 0.2, Budget: 8}, site.GetOptimizerRiskProfile())

	// out of range rejected, unchanged
	require.Error(t, site.SetOptimizerRiskProfile(&api.RiskProfile{Solar: 1.1, Budget: 8}))
	require.Error(t, site.SetOptimizerRiskProfile(&api.RiskProfile{Demand: -0.1, Budget: 8}))
	require.Error(t, site.SetOptimizerRiskProfile(&api.RiskProfile{Solar: 0.3}))
	require.Error(t, site.SetOptimizerRiskProfile(&api.RiskProfile{Solar: 0.3, Budget: 97}))
	assert.Equal(t, &defaultRiskProfile, site.GetOptimizerRiskProfile())

	profile := api.RiskProfile{Solar: 0.5, Demand: 0.1, Budget: 4}
	require.NoError(t, site.SetOptimizerRiskProfile(&profile))
	assert.Equal(t, &profile, site.GetOptimizerRiskProfile())

	// removed stays empty instead of falling back to the default
	require.NoError(t, site.SetOptimizerRiskProfile(nil))
	assert.Nil(t, site.GetOptimizerRiskProfile())

	// default is returned as copy
	require.NoError(t, settings.Delete(keys.OptimizerRiskProfile))
	site.GetOptimizerRiskProfile().Solar = 1
	assert.Equal(t, 0.3, defaultRiskProfile.Solar)
}

func TestBlendMeasured(t *testing.T) {
	slots := []float64{100, 100, 100, 100, 100, 100}
	blendMeasured(slots, 200, 4)
	assert.Equal(t, []float64{200, 175, 150, 125, 100, 100}, slots)

	// fewer slots than decay length
	short := []float32{100, 100}
	blendMeasured(short, 200, 4)
	assert.Equal(t, []float32{200, 175}, short)
}

func TestCurrentSlotSuggestion(t *testing.T) {
	// slotHours 1 makes the per-slot Wh values map 1:1 to W
	for _, tc := range []struct {
		name             string
		typ              batteryType
		charge, disch    float32
		gridImp, gridExp float32
		want             string
	}{
		{"battery grid charge", batteryTypeBattery, 3000, 0, 1000, 0, "charge"},
		{"battery pv charge (no import)", batteryTypeBattery, 3000, 0, 0, 1000, "normal"},
		{"battery holddischarge (idle while importing)", batteryTypeBattery, 0, 0, 1000, 0, "holddischarge"},
		{"battery holdcharge (idle while exporting)", batteryTypeBattery, 0, 0, 0, 1000, "holdcharge"},
		{"battery discharge (self-consumption while importing)", batteryTypeBattery, 0, 2000, 1000, 0, "normal"},
		{"battery grid discharge (discharge while exporting)", batteryTypeBattery, 0, 2000, 0, 1000, "discharge"},
		{"battery idle balanced", batteryTypeBattery, 0, 0, 0, 0, "normal"},
		{"loadpoint charge", batteryTypeLoadpoint, 11000, 0, 0, 0, "charge"},
		{"loadpoint stop", batteryTypeLoadpoint, 0, 0, 0, 0, "stop"},
		{"vehicle below threshold is stop", batteryTypeVehicle, 40, 0, 0, 0, "stop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := optimizer.BatteryResult{
				ChargingPower:    []float32{tc.charge},
				DischargingPower: []float32{tc.disch},
			}
			s := currentSlotSuggestion(batteryDetail{Type: tc.typ}, optimizer.BatteryConfig{}, res, optimizer.TimeSeries{}, 1, 0, tc.gridImp, tc.gridExp, 1, 0, 0)
			assert.Equal(t, tc.want, s.Action)
			assert.InDelta(t, tc.charge, s.Charge, 1e-3)
			assert.InDelta(t, tc.disch, s.Discharge, 1e-3)
			assert.InDelta(t, tc.gridImp-tc.gridExp, s.Grid, 1e-3)
		})
	}

	// no result yields an empty suggestion
	assert.Empty(t, currentSlotSuggestion(batteryDetail{Type: batteryTypeBattery}, optimizer.BatteryConfig{}, optimizer.BatteryResult{}, optimizer.TimeSeries{}, 1, 0, 1000, 0, 1, 0, 0))

	res := optimizer.BatteryResult{
		ChargingPower:    []float32{100, 0},
		DischargingPower: []float32{0, 0},
	}
	s := currentSlotSuggestion(batteryDetail{Type: batteryTypeBattery}, optimizer.BatteryConfig{}, res, optimizer.TimeSeries{}, 1, 1, 1000, 0, 1, 0, 0)
	assert.Equal(t, api.BatteryHoldDischarge.String(), s.Action)

	// an idle battery at its soc bound withholds nothing: normal instead of holddischarge/holdcharge
	battery := batteryDetail{Type: batteryTypeBattery}
	req := optimizer.BatteryConfig{SMin: 1000, SMax: 9000}
	res = optimizer.BatteryResult{
		ChargingPower:    []float32{0},
		DischargingPower: []float32{0},
		StateOfCharge:    []float32{1000},
	}
	assert.Equal(t, api.BatteryNormal.String(), currentSlotSuggestion(battery, req, res, optimizer.TimeSeries{}, 1, 0, 1000, 0, 1, 0, 0).Action, "empty battery idle while importing")
	res.StateOfCharge[0] = 9000
	assert.Equal(t, api.BatteryNormal.String(), currentSlotSuggestion(battery, req, res, optimizer.TimeSeries{}, 1, 0, 0, 1000, 1, 0, 0).Action, "full battery idle while exporting")
	res.StateOfCharge[0] = 5000
	assert.Equal(t, api.BatteryHoldDischarge.String(), currentSlotSuggestion(battery, req, res, optimizer.TimeSeries{}, 1, 0, 1000, 0, 1, 0, 0).Action, "idle within bounds is withheld")
	assert.Equal(t, api.BatteryHoldCharge.String(), currentSlotSuggestion(battery, req, res, optimizer.TimeSeries{}, 1, 0, 0, 1000, 1, 0, 0).Action, "idle within bounds is withheld")

	// solver noise on the grid is no import/export (#34657)
	assert.Equal(t, api.BatteryNormal.String(), currentSlotSuggestion(battery, req, res, optimizer.TimeSeries{}, 1, 0, 4e-05, 0, 570.0/3600, 0, 0).Action, "idle with import noise")
	assert.Equal(t, api.BatteryNormal.String(), currentSlotSuggestion(battery, req, res, optimizer.TimeSeries{}, 1, 0, 0, 4e-05, 570.0/3600, 0, 0).Action, "idle with export noise")

	// an unsupported mode is suggested as the mode control applies instead (#35379)
	battery.modes = []api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge, api.BatteryCharge}
	assert.Equal(t, api.BatteryNormal.String(), currentSlotSuggestion(battery, req, res, optimizer.TimeSeries{}, 1, 0, 0, 1000, 1, 0, 0).Action, "holdcharge unsupported")
	assert.Equal(t, api.BatteryHoldDischarge.String(), currentSlotSuggestion(battery, req, res, optimizer.TimeSeries{}, 1, 0, 1000, 0, 1, 0, 0).Action, "holddischarge supported")
}

// TestApplyOptimizerResultPVShare covers home batteries charging from the PV surplus
// while the grid import feeds a vehicle (#35416)
func TestApplyOptimizerResultPVShare(t *testing.T) {
	now := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	schedule := optimizerSchedule{timestamps: []time.Time{now}, dt: []int{900}}

	// slot values in Wh: PV surplus over home demand is 792-200 = 592
	ts := optimizer.TimeSeries{Dt: schedule.dt, Ft: []float32{792}, Gt: []float32{200}}

	for _, tc := range []struct {
		name   string
		charge []float32 // home batteries
		want   string
	}{
		{"single battery within surplus", []float32{562}, "normal"},
		{"single battery beyond surplus", []float32{1000}, "charge"},
		{"batteries within surplus", []float32{200, 300}, "normal"},
		{"batteries beyond surplus", []float32{400, 400}, "charge"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := optimizer.OptimizationInput{TimeSeries: ts}
			details := requestDetails{Timestamps: schedule.timestamps}
			res := optimizer.OptimizationResult{GridImport: []float32{802}, GridExport: []float32{0}}

			for i, c := range tc.charge {
				name := string(rune('a' + i))
				req.Batteries = append(req.Batteries, optimizer.BatteryConfig{SCapacity: 10000, SMax: 10000})
				details.BatteryDetails = append(details.BatteryDetails, batteryDetail{Type: batteryTypeBattery, Name: name, controllable: true})
				res.Batteries = append(res.Batteries, optimizer.BatteryResult{
					ChargingPower: []float32{c}, DischargingPower: []float32{0}, StateOfCharge: []float32{5000},
				})
			}

			// vehicle charging from the grid import
			req.Batteries = append(req.Batteries, optimizer.BatteryConfig{SCapacity: 50000, SMax: 50000})
			details.BatteryDetails = append(details.BatteryDetails, batteryDetail{Type: batteryTypeVehicle, Name: "ev"})
			res.Batteries = append(res.Batteries, optimizer.BatteryResult{
				ChargingPower: []float32{802}, DischargingPower: []float32{0}, StateOfCharge: []float32{20000},
			})

			site := &Site{valueChan: make(chan util.Param, 100)}
			site.applyOptimizerResult(optimizerSolve{req: req, details: details, res: res, schedule: schedule, completed: now}, now.Add(time.Second))

			for i := range tc.charge {
				assert.Equal(t, tc.want, site.optimizer.suggestions[batteryKey(string(rune('a'+i)))].Action)
			}
		})
	}
}

// TestCurrentSlotSuggestionHoldWorthwhile covers holding a battery without planned
// discharge when the kept energy is discharged later at a higher price
func TestCurrentSlotSuggestionHoldWorthwhile(t *testing.T) {
	battery := batteryDetail{Type: batteryTypeBattery}
	req := optimizer.BatteryConfig{SMin: 1000, SMax: 9000, DMax: 4000}
	ts := optimizer.TimeSeries{Dt: []int{900, 900, 900}, PN: []float32{0.26, 0.26, 0.29}}

	// pv charging now, discharge at a higher price later that runs the battery short
	res := optimizer.BatteryResult{
		ChargingPower:    []float32{500, 500, 0},
		DischargingPower: []float32{0, 0, 500},
		StateOfCharge:    []float32{5000, 5500, 1300},
	}
	assert.Equal(t, api.BatteryHoldDischarge.String(), currentSlotSuggestion(battery, req, res, ts, 1, 0, 0, 0, 0.25, 0, 0).Action, "pv charge before expensive discharge")

	res.ChargingPower[0], res.ChargingPower[1] = 0, 0
	assert.Equal(t, api.BatteryHoldDischarge.String(), currentSlotSuggestion(battery, req, res, ts, 1, 0, 0, 0, 0.25, 0, 0).Action, "idle balanced before expensive discharge")

	// the expensive discharge leaves energy to spare: kept energy only raises the leftover
	res.StateOfCharge[2] = 1500
	assert.Equal(t, api.BatteryNormal.String(), currentSlotSuggestion(battery, req, res, ts, 1, 0, 0, 0, 0.25, 0, 0).Action, "slack beyond one run of full discharge")
	res.StateOfCharge[2] = 1300

	// the kept energy would be discharged at the same price
	ts.PN[2] = 0.26
	assert.Equal(t, api.BatteryNormal.String(), currentSlotSuggestion(battery, req, res, ts, 1, 0, 0, 0, 0.25, 0, 0).Action, "discharge at same price")

	// battery fills up before its next discharge: kept energy only displaces pv
	ts.PN[2] = 0.29
	res.StateOfCharge[1] = 9000
	assert.Equal(t, api.BatteryNormal.String(), currentSlotSuggestion(battery, req, res, ts, 1, 0, 0, 0, 0.25, 0, 0).Action, "full before discharge")

	// no later discharge at all
	res.StateOfCharge[1] = 5500
	res.DischargingPower[2] = 0
	assert.Equal(t, api.BatteryNormal.String(), currentSlotSuggestion(battery, req, res, ts, 1, 0, 0, 0, 0.25, 0, 0).Action, "no later discharge")

	// idle while importing is withheld regardless of what comes later
	assert.Equal(t, api.BatteryHoldDischarge.String(), currentSlotSuggestion(battery, req, res, ts, 1, 0, 1000, 0, 0.25, 0, 0).Action, "idle while importing")
}

// TestHoldWorthwhilePriceAtShortfall compares the price where the plan runs the battery short,
// not at its first discharge
func TestHoldWorthwhilePriceAtShortfall(t *testing.T) {
	req := optimizer.BatteryConfig{SMin: 1000, SMax: 9000, DMax: 4000}
	res := optimizer.BatteryResult{
		DischargingPower: []float32{0, 500, 500, 500},
		StateOfCharge:    []float32{6000, 5500, 5000, 1300},
	}
	dt := []int{900, 900, 900, 900}

	// spare energy in the expensive evening, short in the cheap night
	assert.False(t, holdWorthwhile(req, res, optimizer.TimeSeries{Dt: dt, PN: []float32{0.26, 0.29, 0.29, 0.20}}, 1, 0, 0), "short at lower price")

	// first discharge at the current price, short later at a higher one
	ts := optimizer.TimeSeries{Dt: dt, PN: []float32{0.26, 0.26, 0.26, 0.35}}
	assert.True(t, holdWorthwhile(req, res, ts, 1, 0, 0), "short at higher price")

	// discharge losses widen the reserve: 1000 + 4000 W * 5 min / 0.75 = 1444 Wh
	res.StateOfCharge[3] = 1400
	assert.False(t, holdWorthwhile(req, res, ts, 1, 0, 0), "1400 Wh above the lossless reserve")
	assert.True(t, holdWorthwhile(req, res, ts, 0.75, 0, 0), "1400 Wh within the lossy reserve")

	// a 6 min gap until the next run widens the reserve: 1000 + 4000 W * 6 min = 1400 Wh
	assert.False(t, holdWorthwhile(req, res, ts, 1, 0, 3*time.Minute), "gap below interval uses interval")
	assert.True(t, holdWorthwhile(req, res, ts, 1, 0, 6*time.Minute), "1400 Wh within the 6 min reserve")
}

// TestSuggestionActionable ensures the actionable flag follows the current state
// instead of the state at optimizer run time
func TestSuggestionActionable(t *testing.T) {
	lp := NewLoadpoint(util.NewLogger("foo"), nil)

	site := &Site{
		loadpoints: []*Loadpoint{lp},
	}
	site.setSuggestions(map[string]types.Suggestion{
		batteryKey("bat"):    {Action: api.BatteryCharge.String()},
		batteryKey("normal"): {Action: api.BatteryNormal.String()},
		loadpointKey(0):      {Action: actionCharge},
	})

	batterySuggestion := func(name string) *types.Suggestion {
		return site.suggestion(batteryKey(name), site.batteryAction())
	}

	// battery never switched (unknown mode) is in normal operation
	assert.False(t, batterySuggestion("normal").Actionable)
	loadpointSuggestion := func(id int) *types.Suggestion {
		return site.suggestion(loadpointKey(id), loadpointCurrentAction(lp))
	}

	// battery mode differs from suggestion
	s := batterySuggestion("bat")
	require.NotNil(t, s)
	assert.True(t, s.Actionable)

	site.batteryMode = api.BatteryCharge
	assert.False(t, batterySuggestion("bat").Actionable)

	assert.Nil(t, batterySuggestion("unknown"))

	// loadpoint stopped, suggestion is to charge
	s = loadpointSuggestion(0)
	require.NotNil(t, s)
	assert.True(t, s.Actionable)

	// loadpoint charging matches the suggestion
	lp.enabled = true
	lp.status = api.StatusC
	assert.False(t, loadpointSuggestion(0).Actionable)

	assert.Nil(t, loadpointSuggestion(1))
}

func TestSuggestionEvent(t *testing.T) {
	id := 2

	// battery: no loadpoint id, carries name
	detail := batteryDetail{Type: batteryTypeBattery, Name: "home", Title: "Home"}
	assert.Equal(t, "battery:home", detail.key())

	ev := suggestionEvent(detail, types.Suggestion{Action: api.BatteryCharge.String()})
	assert.Nil(t, ev.Loadpoint)
	assert.Equal(t, evSuggestion, ev.Event)
	assert.Equal(t, api.BatteryCharge.String(), ev.Attributes["suggestionAction"])
	assert.Equal(t, "home", ev.Attributes["suggestionName"])
	assert.Equal(t, "Home", ev.Attributes["suggestionTitle"])

	// loadpoint: carries id, no name
	detail = batteryDetail{Type: batteryTypeVehicle, loadpoint: &id, Title: "Garage"}
	assert.Equal(t, "loadpoint:2", detail.key())

	ev = suggestionEvent(detail, types.Suggestion{Action: actionCharge})
	require.NotNil(t, ev.Loadpoint)
	assert.Equal(t, id, *ev.Loadpoint)
	assert.NotContains(t, ev.Attributes, "suggestionName")

	// vehicle without loadpoint can't act on a suggestion
	assert.Empty(t, batteryDetail{Type: batteryTypeVehicle}.key())
}

func TestDiffSuggestions(t *testing.T) {
	site := &Site{}

	pending := func(s types.Suggestion) map[string]pendingSuggestion {
		ev := suggestionEvent(batteryDetail{loadpoint: new(int)}, s)
		return map[string]pendingSuggestion{"loadpoint:0": {suggestion: s, event: ev}}
	}

	charge := types.Suggestion{Action: actionCharge, Actionable: true}
	stop := types.Suggestion{Action: actionStop, Actionable: true}
	notActionable := types.Suggestion{Action: actionCharge, Actionable: false}

	// first actionable suggestion fires
	assert.Len(t, site.diffSuggestions(pending(charge)), 1)

	// unchanged action does not fire again
	assert.Empty(t, site.diffSuggestions(pending(charge)))

	// changed action fires
	assert.Len(t, site.diffSuggestions(pending(stop)), 1)

	// non-actionable suggestion does not fire and clears tracking so the same
	// action re-notifies when it becomes actionable again
	assert.Empty(t, site.diffSuggestions(pending(notActionable)))
	assert.Len(t, site.diffSuggestions(pending(stop)), 1)

	// vanished device is pruned and re-notifies on return
	assert.Empty(t, site.diffSuggestions(map[string]pendingSuggestion{}))
	assert.Len(t, site.diffSuggestions(pending(stop)), 1)
}

// reapplyFixture applies a solve completed 12:08, 8 minutes into the 12:00-12:15 slot
func reapplyFixture(site *Site, batteries []optimizer.BatteryConfig, res []optimizer.BatteryResult, details []batteryDetail) time.Time {
	completed := time.Date(2025, 1, 1, 12, 8, 0, 0, time.UTC)
	dt := []int{7 * 60, 900, 900}
	schedule := optimizerSchedule{timestamps: asTimestamps(dt, completed), dt: dt}

	site.applyOptimizerResult(optimizerSolve{
		req:       optimizer.OptimizationInput{TimeSeries: optimizer.TimeSeries{Dt: dt}, Batteries: batteries},
		details:   requestDetails{Timestamps: schedule.timestamps, BatteryDetails: details},
		res:       optimizer.OptimizationResult{GridImport: []float32{0, 500, 0}, Batteries: res}, // slot 1 imports
		schedule:  schedule,
		completed: completed,
	}, completed)

	return completed
}

var (
	reapplyMidGap      = time.Date(2025, 1, 1, 12, 20, 0, 0, time.UTC) // slot 0 ended, next solve not due before 12:23
	reapplyIdleBattery = optimizer.BatteryResult{ChargingPower: []float32{0, 0, 0}, DischargingPower: []float32{0, 0, 0}}
	reapplyHomeBattery = batteryDetail{Type: batteryTypeBattery, Name: "home", controllable: true}
)

func TestReapplySuggestionAcrossSlotBoundary(t *testing.T) {
	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.status = api.StatusC
	site := &Site{loadpoints: []*Loadpoint{lp}}

	reapplyFixture(site,
		[]optimizer.BatteryConfig{{}, {}},
		[]optimizer.BatteryResult{
			reapplyIdleBattery, // holddischarge/normal follows grid import
			{ChargingPower: []float32{0, 11000, 0}, DischargingPower: []float32{0, 0, 0}}, // loadpoint: stop, then charge
		},
		[]batteryDetail{reapplyHomeBattery, {Type: batteryTypeLoadpoint, loadpoint: new(int), controllable: true}},
	)

	require.NotNil(t, site.suggestion(batteryKey("home"), api.BatteryNormal.String()))
	assert.Equal(t, api.BatteryNormal.String(), site.suggestion(batteryKey("home"), api.BatteryNormal.String()).Action)
	assert.Equal(t, actionStop, site.suggestion(loadpointKey(0), actionCharge).Action)

	site.reapplySuggestions(reapplyMidGap)

	assert.Equal(t, api.BatteryHoldDischarge.String(), site.suggestion(batteryKey("home"), api.BatteryNormal.String()).Action)
	assert.Equal(t, actionCharge, site.suggestion(loadpointKey(0), actionStop).Action)
}

func TestReapplySuggestionsDoesNotResurrectClearedAdvice(t *testing.T) {
	site := &Site{}

	reapplyFixture(site,
		[]optimizer.BatteryConfig{{SCapacity: 5000, SMax: 5000}}, // capacity makes the forecast eligible
		[]optimizer.BatteryResult{{ChargingPower: []float32{0, 0, 0}, DischargingPower: []float32{0, 0, 0}, StateOfCharge: []float32{1000, 1500, 1500}}},
		[]batteryDetail{reapplyHomeBattery},
	)

	require.NotNil(t, site.suggestion(batteryKey("home"), api.BatteryNormal.String()))
	require.NotNil(t, site.battery.Forecast)

	site.clearSuggestions()
	site.reapplySuggestions(reapplyMidGap)

	assert.Nil(t, site.suggestion(batteryKey("home"), api.BatteryNormal.String()))
	assert.Nil(t, site.battery.Forecast)
}

func TestReapplySuggestionsExcludeDisconnectedLoadpoint(t *testing.T) {
	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.status = api.StatusB
	site := &Site{loadpoints: []*Loadpoint{lp}}

	reapplyFixture(site,
		[]optimizer.BatteryConfig{{}},
		[]optimizer.BatteryResult{{ChargingPower: []float32{0, 11000, 0}, DischargingPower: []float32{0, 0, 0}}},
		[]batteryDetail{{Type: batteryTypeLoadpoint, loadpoint: new(int), controllable: true}},
	)

	require.Equal(t, actionStop, site.suggestion(loadpointKey(0), actionCharge).Action)

	// unplugged before the slot boundary
	lp.status = api.StatusA
	site.reapplySuggestions(reapplyMidGap)

	assert.Equal(t, actionStop, site.suggestion(loadpointKey(0), actionCharge).Action)
	assert.Nil(t, site.optimizer.lastSolve)
}

func TestReapplySuggestionsExpireAfterOutage(t *testing.T) {
	site := &Site{log: util.NewLogger("foo")}

	completed := reapplyFixture(site, []optimizer.BatteryConfig{{}}, []optimizer.BatteryResult{reapplyIdleBattery}, []batteryDetail{reapplyHomeBattery})
	require.NotNil(t, site.suggestion(batteryKey("home"), api.BatteryNormal.String()))

	site.reapplySuggestions(completed.Add(2*tariff.SlotDuration + time.Minute))

	assert.Nil(t, site.suggestion(batteryKey("home"), api.BatteryNormal.String()))
	assert.Nil(t, site.optimizer.lastSolve)
}

func TestCircuitMaxImport(t *testing.T) {
	for _, tc := range []struct {
		power, current, expected float64
	}{
		{0, 0, 0},
		{10000, 0, 10000},
		{0, 20, 13800},
		{10000, 20, 10000},
		{20000, 20, 13800},
	} {
		ctrl := gomock.NewController(t)
		c := api.NewMockCircuit(ctrl)
		c.EXPECT().EffectiveMaxPower().Return(tc.power)
		c.EXPECT().GetMaxCurrent().Return(tc.current)

		assert.Equal(t, tc.expected, circuitMaxImport(c), "power %.0f current %.0f", tc.power, tc.current)
	}
}

func TestCapDemandAtImportLimit(t *testing.T) {
	lp := func(demand ...float32) optimizerBattery {
		return optimizerBattery{
			cfg:    optimizer.BatteryConfig{PDemand: demand},
			detail: batteryDetail{loadpoint: new(int)},
		}
	}

	// 3500W limit: 875Wh per slot, half of it in the shortened first slot
	dt := []int{450, 900, 900, 900}
	gt := []float32{50, 105, 0, 1000}
	ft := []float32{0, 0, 60, 0}

	first, second := lp(400, 875, 875, 875), lp(100, 100, 100)
	home := optimizerBattery{cfg: optimizer.BatteryConfig{PDemand: []float32{900, 900, 900, 900}}}

	capDemandAtImportLimit([]optimizerBattery{first, home, second}, gt, ft, dt, 3500)

	assert.Equal(t, []float32{387.5, 770, 875, 0}, first.cfg.PDemand, "household first")
	assert.Equal(t, []float32{0, 0, 60}, second.cfg.PDemand, "remaining headroom incl. solar")
	assert.Equal(t, []float32{900, 900, 900, 900}, home.cfg.PDemand, "home battery untouched")
}

func TestOptimizerCircuits(t *testing.T) {
	ctrl := gomock.NewController(t)

	circuit := func(parent api.Circuit, power float64) *api.MockCircuit {
		c := api.NewMockCircuit(ctrl)
		c.EXPECT().GetParent().Return(parent).AnyTimes()
		c.EXPECT().EffectiveMaxPower().Return(power).AnyTimes()
		c.EXPECT().GetMaxCurrent().Return(0.0).AnyTimes()
		return c
	}

	root := circuit(nil, 40000)
	garage := circuit(root, 13800)
	wallbox := circuit(garage, 7000)
	unlimited := circuit(root, 0)

	batteries := []optimizerBattery{
		{circuit: wallbox},
		{circuit: garage},
		{circuit: unlimited},
		{circuit: root},
		{}, // home battery
	}

	assert.Equal(t, []optimizer.CircuitConfig{
		{PMax: 7000, Batteries: []int{0}},
		{PMax: 13800, Batteries: []int{0, 1}},
	}, optimizerCircuits(root, batteries))
}

// TestOptimizerRerunAfterBusy verifies that a forced trigger arriving during a run is not dropped
func TestOptimizerRerunAfterBusy(t *testing.T) {
	enableAutomatic(t)
	site := &Site{log: util.NewLogger("foo")}

	// run in progress: forced trigger is remembered, regular one is not
	site.optimizer.mu.Lock()
	site.optimizerUpdateAsync(false)
	assert.False(t, site.optimizer.rerun.Load())
	site.optimizerUpdateAsync(true)
	assert.True(t, site.optimizer.rerun.Load())

	// unlock re-runs on its own, despite the closed interval gate
	last := time.Now().Add(-time.Second)
	site.optimizer.updated = last
	site.optimizerUnlock()
	assert.Eventually(t, func() bool { return !site.optimizer.rerun.Load() }, time.Second, time.Millisecond)

	// the re-run holds the lock from before consuming the trigger until done
	site.optimizer.mu.Lock()
	defer site.optimizer.mu.Unlock()
	assert.True(t, site.optimizer.updated.After(last), "pending trigger must bypass interval gate")
}

func TestValidateSeries(t *testing.T) {
	ts := []time.Time{time.Unix(0, 0)}
	dt := []int{900}

	for _, tc := range []struct {
		energy float32 // Wh in a 15 minute slot
		ok     bool
	}{
		{250, true},
		{maxSitePower / 4, true},
		{maxSitePower/4 + 1, false},
		{5.1e15, false},
		{float32(math.NaN()), false},
		{float32(math.Inf(-1)), false},
	} {
		err := validateSeries("solar", dt, []float32{tc.energy}, ts)
		assert.Equal(t, tc.ok, err == nil, "%g Wh", tc.energy)
	}

	err := validateSeries("solar", dt, []float32{maxSitePower}, ts)
	assert.ErrorContains(t, err, "invalid solar forecast")
}

func TestOptimizerSelfHosted(t *testing.T) {
	for _, tc := range []struct {
		env, uri   string
		selfHosted bool
	}{
		{"", OPTIMIZER_URI, false},
		{OPTIMIZER_URI + "/", OPTIMIZER_URI, false},
		{"http://localhost:7050/", "http://localhost:7050", true},
		{"http://optimizer.evcc.io", "http://optimizer.evcc.io", true},
	} {
		t.Setenv("OPTIMIZER_URI", tc.env)
		assert.Equal(t, tc.uri, optimizerURI(), tc.env)
		assert.Equal(t, tc.selfHosted, OptimizerSelfHosted(), tc.env)
	}
}

func TestOptimizerAuth(t *testing.T) {
	sponsor.SetToken("secret-token")
	t.Cleanup(func() { sponsor.SetToken("") })

	for _, tc := range []struct {
		env, target, want string
	}{
		{"", OPTIMIZER_URI + "/optimize", "Bearer secret-token"},
		{"http://localhost:7050", "http://localhost:7050/optimize", ""},
		{"", "http://optimizer.evcc.io/optimize", ""},
		{"", "https://evil.example/optimize", ""},
	} {
		t.Setenv("OPTIMIZER_URI", tc.env)
		req, err := http.NewRequest(http.MethodPost, tc.target, nil)
		require.NoError(t, err)

		optimizerAuth(req)
		assert.Equal(t, tc.want, req.Header.Get("Authorization"), tc.target)
	}
}

func TestCurrentRatesOutdated(t *testing.T) {
	ctrl := gomock.NewController(t)

	now := time.Now()
	rr := api.Rates{
		{Start: now.Add(-time.Hour), End: now.Add(-time.Minute), Value: 1},
		{Start: now.Add(-time.Minute), End: now.Add(time.Hour), Value: 2},
	}

	outdated := api.NewMockTariff(ctrl)
	outdated.EXPECT().Rates().Return(rr, api.ErrOutdated)
	assert.Equal(t, rr[1:], currentRates(outdated), "outdated rates still usable")

	failed := api.NewMockTariff(ctrl)
	failed.EXPECT().Rates().Return(rr, errors.New("foo"))
	assert.Empty(t, currentRates(failed))
}

func TestPlannedChargeEnd(t *testing.T) {
	start := time.Date(2025, 1, 1, 12, 14, 36, 0, time.UTC)
	boundary := start.Add(24 * time.Second)

	short := api.Rate{Start: start, End: boundary}
	slot := func(i int) api.Rate {
		start := boundary.Add(time.Duration(i) * tariff.SlotDuration)
		return api.Rate{Start: start, End: start.Add(tariff.SlotDuration)}
	}

	for _, tc := range []struct {
		name     string
		rates    api.Rates
		expected time.Time
	}{
		{"no charge", nil, time.Time{}},
		{"charge starts later", api.Rates{slot(0), slot(1)}, time.Time{}},
		{"short slot only", api.Rates{short}, boundary},
		{"continues in the next slots", api.Rates{short, slot(0), slot(1)}, slot(1).End},
		{"stops at the first pause", api.Rates{short, slot(0), slot(2)}, slot(0).End},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, plannedChargeEnd(tc.rates, start))
		})
	}
}

// TestOptimizerChargeEndWithoutGoal covers a loadpoint without plan goal: it has no plan, but knows when the charge ends
func TestOptimizerChargeEndWithoutGoal(t *testing.T) {
	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	site := &Site{loadpoints: []*Loadpoint{lp}}

	// the first slot is rounded to seconds and starts after a fast solve completes
	boundary := time.Date(2025, 1, 1, 12, 15, 0, 0, time.UTC)
	completed := boundary.Add(-24*time.Second - 600*time.Millisecond)
	dt := timeSteps(2, completed)
	schedule := optimizerSchedule{timestamps: asTimestamps(dt, completed), dt: dt}

	site.applyOptimizerResult(optimizerSolve{
		req: optimizer.OptimizationInput{
			TimeSeries: optimizer.TimeSeries{Dt: dt, PN: []float32{0.3, 0.3}},
			Batteries:  []optimizer.BatteryConfig{{}},
		},
		details: requestDetails{
			Timestamps:     schedule.timestamps,
			BatteryDetails: []batteryDetail{{Type: batteryTypeVehicle, loadpoint: new(int), controllable: true}},
		},
		res: optimizer.OptimizationResult{
			Batteries: []optimizer.BatteryResult{{ChargingPower: []float32{37, 0}, DischargingPower: []float32{0, 0}}},
		},
		schedule:  schedule,
		completed: completed,
	}, completed)

	assert.Equal(t, boundary, lp.optimizerPlan.chargeEnd)
	assert.Empty(t, lp.optimizerPlan.rates)
}

func TestLoadpointInterval(t *testing.T) {
	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	site := &Site{loadpoints: []*Loadpoint{lp, nil, lp}, interval: 30 * time.Second}

	assert.Equal(t, time.Minute, site.LoadpointInterval(), "disabled loadpoints don't count")
}
