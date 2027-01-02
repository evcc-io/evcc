package core

import (
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/planner"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
)

func TestPlanForecastSurplus(t *testing.T) {
	clck := clock.NewMock()
	start := clck.Now()
	at := func(h int) time.Time { return start.Add(time.Duration(h) * time.Hour) }

	log := util.NewLogger("foo")
	maxPower := 230.0 * maxA

	// 4h required until 24h, latest start is 20h
	const required = 4 * time.Hour

	for _, tc := range []struct {
		name         string
		mode         api.ChargeMode
		precondition time.Duration
		now          int
		from, to     int // surplus hours
		power        float64
		expected     time.Duration
	}{
		{"no surplus", api.ModeSmart, 0, 0, 0, 0, 0, 4 * time.Hour},
		{"partly covered", api.ModeSmart, 0, 0, 10, 13, maxPower, time.Hour},
		{"reduced power", api.ModeSmart, 0, 0, 10, 12, maxPower / 2, 3 * time.Hour},
		{"fully covered", api.ModeSmart, 0, 0, 10, 16, maxPower, 0},
		{"below min power", api.ModeSmart, 0, 0, 10, 16, 230*minA - 1, 4 * time.Hour},
		{"after latest start", api.ModeSmart, 0, 0, 20, 24, maxPower, 4 * time.Hour},
		{"sun failed", api.ModeSmart, 0, 20, 10, 24, maxPower, 4 * time.Hour},
		{"late charging", api.ModeSmart, 2 * time.Hour, 0, 10, 16, maxPower, 4 * time.Hour},
		{"mode off", api.ModeOff, 0, 0, 10, 16, maxPower, 4 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clck.Set(at(tc.now))

			lp := &Loadpoint{
				log:        log,
				clock:      clck,
				mode:       tc.mode,
				minCurrent: minA,
				maxCurrent: maxA,
				phases:     1,
				site:       &mockSite{surplus: api.Rates{{Start: at(tc.from), End: at(tc.to), Value: tc.power}}},
				planner:    planner.New(log, nil),
			}

			plan := lp.GetPlan(at(24), required, tc.precondition, false)
			assert.Equal(t, tc.expected, planner.Duration(plan).Round(time.Second))
		})
	}
}

func TestPlanForecastSurplusLimit(t *testing.T) {
	lp := newUnsampledSocLoadpoint(t)
	lp.vehicle.(*api.MockVehicle).EXPECT().OnIdentified().AnyTimes()
	lp.vehicle.(*api.MockVehicle).EXPECT().Phases().AnyTimes()
	lp.status = api.StatusA // use vehicleSoc
	lp.vehicleSoc = 40
	lp.limitSoc = 50
	lp.mode = api.ModeSmart
	lp.minCurrent, lp.maxCurrent, lp.phases = minA, maxA, 1

	clck := clock.NewMock()
	lp.clock = clck
	lp.planner = planner.New(lp.log, nil)
	lp.site = &mockSite{surplus: api.Rates{{Start: clck.Now(), End: clck.Now().Add(20 * time.Hour), Value: 230 * maxA}}}

	maxPower := lp.PlanMaxPower()
	toLimit := lp.GetPlanRequiredDuration(50, maxPower)
	required := lp.GetPlanRequiredDuration(80, maxPower)

	// surplus charges up to the limit, the rest is left to the plan
	plan := lp.GetPlan(clck.Now().Add(24*time.Hour), required, 0, false)
	assert.InDelta(t, (required - toLimit).Seconds(), planner.Duration(plan).Seconds(), 1)
}

func TestPlanForecastSurplusKeepsRunningSlot(t *testing.T) {
	clck := clock.NewMock()

	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.clock = clck
	lp.status = api.StatusC
	lp.mode = api.ModeSmart
	lp.minCurrent, lp.maxCurrent, lp.phases = minA, maxA, 1
	lp.planner = planner.New(lp.log, nil)
	lp.site = &mockSite{surplus: api.Rates{{Start: clck.Now(), End: clck.Now().Add(20 * time.Hour), Value: 230 * maxA}}}
	lp.planTime = clck.Now().Add(24 * time.Hour)
	lp.planEnergy = 10

	// surplus covers the goal, no slot is running
	assert.False(t, lp.plannerActive())

	// a running slot is finished
	lp.planActive = true
	lp.planSlotEnd = clck.Now().Add(10 * time.Minute)
	assert.True(t, lp.plannerActive())

	clck.Add(10 * time.Minute)
	assert.False(t, lp.plannerActive())
}

func TestPlanForecastSurplusLimitEnergy(t *testing.T) {
	clck := clock.NewMock()
	maxPower := 230.0 * maxA

	lp := &Loadpoint{
		log: util.NewLogger("foo"), clock: clck, mode: api.ModeSmart,
		minCurrent: minA, maxCurrent: maxA, phases: 1,
		limitEnergy: 2 * maxPower / 1e3, // 2h
		site:        &mockSite{surplus: api.Rates{{Start: clck.Now(), End: clck.Now().Add(20 * time.Hour), Value: maxPower}}},
		planner:     planner.New(util.NewLogger("foo"), nil),
	}

	plan := lp.GetPlan(clck.Now().Add(24*time.Hour), 5*time.Hour, 0, false)
	assert.Equal(t, 3*time.Hour, planner.Duration(plan).Round(time.Second))
}
