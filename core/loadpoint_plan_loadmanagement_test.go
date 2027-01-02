package core

import (
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/circuit"
	"github.com/evcc-io/evcc/core/planner"
	"github.com/evcc-io/evcc/util"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestPlanLoadManagement(t *testing.T) {
	start := time.Now().Add(time.Hour).Truncate(time.Hour)
	at := func(h int) time.Time { return start.Add(time.Duration(h) * time.Hour) }

	log := util.NewLogger("foo")
	maxPower := 230.0 * maxA

	// 4h required until 24h, planned from 20h
	const required = 4 * time.Hour

	for _, tc := range []struct {
		name      string
		available api.Rates
		expected  time.Duration
	}{
		{"no limit", nil, 4 * time.Hour},
		{"enough power", api.Rates{{Start: at(0), End: at(24), Value: maxPower}}, 4 * time.Hour},
		{"half power in plan", api.Rates{{Start: at(20), End: at(24), Value: maxPower / 2}}, 6 * time.Hour},
		{"below min power in plan", api.Rates{{Start: at(20), End: at(24), Value: 230*minA - 1}}, 8 * time.Hour},
		{"half power throughout", api.Rates{{Start: at(0), End: at(24), Value: maxPower / 2}}, 8 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lp := &Loadpoint{
				log:        log,
				clock:      clock.New(),
				mode:       api.ModeSmart,
				minCurrent: minA,
				maxCurrent: maxA,
				phases:     1,
				site:       &mockSite{available: tc.available},
				planner:    planner.New(log, nil),
			}

			for _, continuous := range []bool{false, true} {
				plan := lp.GetPlan(at(24), required, 0, continuous)
				assert.Equal(t, tc.expected, planner.Duration(plan).Round(time.Second))

				lost := throttledDuration(plan, tc.available, lp.EffectiveMinPower(), lp.PlanMaxPower())
				assert.GreaterOrEqual(t, planner.Duration(plan)-lost, required)
			}
		})
	}
}

func TestLoadManagementPower(t *testing.T) {
	log := util.NewLogger("foo")
	start := time.Now().Truncate(time.Hour)
	until := start.Add(6 * time.Hour)

	for _, tc := range []struct {
		name     string
		limit    float64
		mode     api.ChargeMode
		priority int           // of the loadpoint, the other has 0
		target   time.Duration // of the other
		expected float64       // W in the other's last slot
	}{
		{"other plans earlier", 11000, api.ModeSmart, 0, 4 * time.Hour, 0},
		{"other plans later", 11000, api.ModeSmart, 0, 8 * time.Hour, 11000},
		{"higher priority", 11000, api.ModeSmart, 1, 4 * time.Hour, 11000},
		{"other off", 11000, api.ModeOff, 0, 4 * time.Hour, 11000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := circuit.New(log, "main", 0, tc.limit, nil, 0)
			require.NoError(t, err)

			loadpoint := func(mode api.ChargeMode, priority int, target time.Time) *Loadpoint {
				return &Loadpoint{
					log: log, clock: clock.New(), circuit: c, status: api.StatusB, mode: mode, priority: priority,
					minCurrent: minA, maxCurrent: maxA, phases: 3,
					planTime: target, planEnergy: 11, planner: planner.New(log, nil),
				}
			}

			lp := loadpoint(api.ModeSmart, tc.priority, until)
			other := loadpoint(tc.mode, 0, start.Add(tc.target))
			site := &Site{log: log, circuit: c, loadpoints: []*Loadpoint{other, lp}}

			last := start.Add(tc.target - 15*time.Minute)
			if last.After(until) {
				last = until.Add(-15 * time.Minute)
			}

			res := site.LoadManagementPower(lp, until)
			slot, ok := lo.Find(res, func(r api.Rate) bool { return r.Start.Equal(last) })
			require.True(t, ok)
			assert.Equal(t, tc.expected, slot.Value)

			// the other does not charge yet
			assert.Equal(t, tc.limit, res[0].Value)
		})
	}

	t.Run("no limit", func(t *testing.T) {
		lp := &Loadpoint{log: log}
		site := &Site{log: log, loadpoints: []*Loadpoint{lp}}
		assert.Nil(t, site.LoadManagementPower(lp, until))
	})
}

// TestPlanLoadManagementNoPower guards that a long time without power does not replan slot by slot
func TestPlanLoadManagementNoPower(t *testing.T) {
	log := util.NewLogger("foo")
	start := time.Now()
	target := start.Add(7 * 24 * time.Hour)

	tariff := api.NewMockTariff(gomock.NewController(t))
	tariff.EXPECT().Rates().MaxTimes(12).Return(nil, nil)

	lp := &Loadpoint{
		log: log, clock: clock.New(), mode: api.ModeSmart,
		minCurrent: minA, maxCurrent: maxA, phases: 1,
		site:    &mockSite{available: api.Rates{{Start: start.Add(-time.Hour), End: target}}},
		planner: planner.New(log, tariff),
	}

	plan := lp.GetPlan(target, time.Minute, 0, false)
	assert.Greater(t, planner.Duration(plan), target.Sub(start))
}

// TestPlanLoadManagementBeyondRates guards that time after the known rates is not mistaken for throttling
func TestPlanLoadManagementBeyondRates(t *testing.T) {
	start := time.Now()
	at := func(h int) time.Time { return start.Add(time.Duration(h) * time.Hour) }
	log := util.NewLogger("foo")

	ctrl := gomock.NewController(t)
	tariff := api.NewMockTariff(ctrl)
	tariff.EXPECT().Rates().AnyTimes().Return(api.Rates{{Start: at(0), End: at(12)}}, nil)

	lp := &Loadpoint{
		log: log, clock: clock.New(), mode: api.ModeSmart,
		minCurrent: minA, maxCurrent: maxA, phases: 1,
		site:    &mockSite{available: api.Rates{{Start: at(0), End: at(24), Value: 230 * maxA}}},
		planner: planner.New(log, tariff),
	}

	assert.Empty(t, lp.GetPlan(at(24), 4*time.Hour, 0, false), "enough time after rates")
	assert.Equal(t, time.Hour, planner.Duration(lp.GetPlan(at(15), 4*time.Hour, 0, false)), "partly after rates")
}

// TestLoadManagementPowerPlansOnce guards that the effort does not grow exponentially with the loadpoints
func TestLoadManagementPowerPlansOnce(t *testing.T) {
	log := util.NewLogger("foo")
	target := time.Now().Add(6 * time.Hour)

	c, err := circuit.New(log, "main", 0, 200000, nil, 0)
	require.NoError(t, err)

	// each of the others plans once, nothing is throttled
	const count = 10
	tariff := api.NewMockTariff(gomock.NewController(t))
	tariff.EXPECT().Rates().Times(count).Return(nil, nil)

	site := &Site{log: log, circuit: c}
	for range count + 1 {
		site.loadpoints = append(site.loadpoints, &Loadpoint{
			log: log, clock: clock.New(), circuit: c, site: site, status: api.StatusB, mode: api.ModeNow,
			minCurrent: minA, maxCurrent: maxA, phases: 3,
			planTime: target, planEnergy: 1, planner: planner.New(log, tariff),
		})
	}

	site.LoadManagementPower(site.loadpoints[count], target)
}
