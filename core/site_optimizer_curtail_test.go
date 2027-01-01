package core

import (
	"errors"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	optimizer "github.com/evcc-io/optimizer/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// exportLimiter is a curtailer that limits at the grid connection point
type exportLimiter struct {
	curtailableMeter
}

func (m *exportLimiter) Features() []api.Feature {
	return []api.Feature{api.ExportLimit}
}

func exportSite(t *testing.T, devices ...api.Curtailer) *Site {
	t.Helper()
	enableAutomatic(t)
	t.Cleanup(func() { require.NoError(t, exportCurtailRestore.Set(nil)) })

	site := &Site{log: util.NewLogger("foo")}
	for i, d := range devices {
		site.curtailers = append(site.curtailers, config.NewStaticDevice(config.Named{Name: string(rune('a' + i))}, d))
	}
	return site
}

func TestCurtailExport(t *testing.T) {
	now := time.Now()
	limiter := &exportLimiter{curtailableMeter{percent: 70}}
	inverter := &curtailableMeter{percent: 100}
	site := exportSite(t, limiter, inverter)

	site.setExportCurtailed(true, now.Add(time.Minute))
	for range 3 {
		require.NoError(t, site.curtailExport(now))
	}
	assert.Equal(t, []int{0}, limiter.setCalls, "written once")

	// slot over without a new plan: back to the previous limit
	for range 2 {
		require.NoError(t, site.curtailExport(now.Add(time.Minute)))
	}
	assert.Equal(t, []int{0, 70}, limiter.setCalls)
	assert.Empty(t, inverter.setCalls, "inverter output is never limited")
}

func TestCurtailExportReleasedWhenAutomaticOff(t *testing.T) {
	now := time.Now()
	m := &exportLimiter{curtailableMeter{percent: 100}}
	site := exportSite(t, m)

	site.setExportCurtailed(true, now.Add(time.Minute))
	require.NoError(t, site.curtailExport(now))

	settings.SetString(keys.OptimizerAutomatic, OptimizerAutomaticOff)
	require.NoError(t, site.curtailExport(now))
	assert.Equal(t, []int{0, 100}, m.setCalls)
}

func TestCurtailExportRestart(t *testing.T) {
	now := time.Now()
	m := &exportLimiter{curtailableMeter{percent: 70}}
	site := exportSite(t, m)
	site.setExportCurtailed(true, now.Add(time.Minute))
	require.NoError(t, site.curtailExport(now))

	restarted := &Site{log: site.log, curtailers: site.curtailers}
	require.NoError(t, restarted.curtailExport(now))
	assert.Equal(t, 70, m.percent)
}

// A failed write may still have reached the device, the retry must not take its zero for the limit to restore.
func TestCurtailExportFailedWrite(t *testing.T) {
	now := time.Now()
	m := &exportLimiter{curtailableMeter{percent: 70, setErr: errors.New("timeout")}}
	site := exportSite(t, m)
	site.setExportCurtailed(true, now.Add(time.Minute))
	require.Error(t, site.curtailExport(now))

	m.percent, m.setErr = 0, nil
	require.NoError(t, site.curtailExport(now))
	require.NoError(t, site.curtailExport(now.Add(time.Minute)))
	assert.Equal(t, []int{0, 0, 70}, m.setCalls)
}

func TestCurtailExportWithHems(t *testing.T) {
	now := time.Now()
	m := &exportLimiter{curtailableMeter{percent: 100}}
	site := exportSite(t, m)

	hems := api.NewMockHEMS(gomock.NewController(t))
	hems.EXPECT().CurtailedPercent().Return(new(60)).AnyTimes()
	site.hems = hems

	site.setExportCurtailed(true, now.Add(time.Minute))
	require.NoError(t, site.curtailExport(now))

	// HEMS limit arriving meanwhile does not raise the export again
	require.NoError(t, site.curtailPV(new(60)))
	assert.Equal(t, []int{0}, m.setCalls)

	require.NoError(t, site.curtailExport(now.Add(time.Minute)))
	assert.Equal(t, []int{0, 60}, m.setCalls)
}

func TestPlanCurtailsExport(t *testing.T) {
	for _, tc := range []struct {
		name              string
		curtailed, export []float32
		want              bool
	}{
		{"no curtailment requested", nil, []float32{0}, false},
		{"nothing curtailed", []float32{0}, []float32{500}, false},
		{"surplus curtailed", []float32{500}, []float32{0}, true},
		{"excess above the export limit", []float32{500}, []float32{1000}, false},
		{"numerical noise", []float32{1}, []float32{0}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := optimizer.OptimizationResult{SolarCurtailed: tc.curtailed, GridExport: tc.export}
			assert.Equal(t, tc.want, planCurtailsExport(res, 0, 0.25))
			assert.False(t, planCurtailsExport(res, -1, 0.25))
		})
	}
}

func TestExportCurtailedSolar(t *testing.T) {
	assert.Equal(t, []float32{0, 200, 300}, exportCurtailedSolar([]float32{0, 200, 900}, []float32{100, 200, 300}))
}

// A device may lose its limit, so it is written again in the next slot without forgetting the original one.
func TestCurtailExportNextSlot(t *testing.T) {
	now := time.Now()
	m := &exportLimiter{curtailableMeter{percent: 70}}
	site := exportSite(t, m)

	for i := range 2 {
		site.setExportCurtailed(true, now.Add(time.Duration(i+1)*time.Minute))
		require.NoError(t, site.curtailExport(now))
	}
	require.NoError(t, site.curtailExport(now.Add(time.Hour)))
	assert.Equal(t, []int{0, 0, 70}, m.setCalls)
}

func TestCurtailExportUnknownLimit(t *testing.T) {
	now := time.Now()
	m := &exportLimiter{curtailableMeter{getErr: api.ErrNotAvailable}}
	site := exportSite(t, m)

	site.setExportCurtailed(true, now.Add(time.Minute))
	require.NoError(t, site.curtailExport(now))
	assert.Empty(t, m.setCalls)
}

func TestCurtailExportRemovedDevice(t *testing.T) {
	now := time.Now()
	m := &exportLimiter{curtailableMeter{percent: 70}}
	site := exportSite(t, m)
	require.NoError(t, exportCurtailRestore.Set(map[string]int{"removed": 30}))

	site.setExportCurtailed(true, now.Add(time.Minute))
	require.NoError(t, site.curtailExport(now))
	assert.Equal(t, map[string]int{"a": 70}, exportCurtailRestore.Get())
}

// curtailingSolve applies a cached solve that curtails in the slots 12:00 and 12:15, not in 12:30
func curtailingSolve(site *Site) {
	completed := time.Date(2025, 1, 1, 12, 8, 0, 0, time.UTC)
	dt := []int{7 * 60, 900, 900}
	schedule := optimizerSchedule{timestamps: asTimestamps(dt, completed), dt: dt}

	site.applyOptimizerResult(optimizerSolve{
		req:     optimizer.OptimizationInput{TimeSeries: optimizer.TimeSeries{Dt: dt}},
		details: requestDetails{Timestamps: schedule.timestamps},
		res: optimizer.OptimizationResult{
			GridImport:     []float32{0, 0, 0},
			GridExport:     []float32{0, 0, 500},
			SolarCurtailed: []float32{500, 500, 0},
		},
		schedule:  schedule,
		completed: completed,
	}, completed)
}

// Consecutive curtailed slots keep the export stopped, in the order of the control loop.
func TestCurtailExportAcrossSlotBoundary(t *testing.T) {
	m := &exportLimiter{curtailableMeter{percent: 70}}
	site := exportSite(t, m)
	curtailingSolve(site)

	for _, tc := range []struct {
		minute int
		calls  []int
	}{
		{8, []int{0}},
		{14, []int{0}},
		{15, []int{0, 0}},
		{29, []int{0, 0}},
		{30, []int{0, 0, 70}},
	} {
		now := time.Date(2025, 1, 1, 12, tc.minute, 0, 0, time.UTC)
		site.reapplySuggestions(now)
		require.NoError(t, site.curtailExport(now))
		assert.Equal(t, tc.calls, m.setCalls, "minute %d", tc.minute)
	}
}

// A solve running at the slot boundary blocks reapplying the plan, export must not resume meanwhile.
func TestCurtailExportWhileSolving(t *testing.T) {
	m := &exportLimiter{curtailableMeter{percent: 70}}
	site := exportSite(t, m)
	curtailingSolve(site)
	require.NoError(t, site.curtailExport(time.Date(2025, 1, 1, 12, 14, 0, 0, time.UTC)))

	next := time.Date(2025, 1, 1, 12, 15, 0, 0, time.UTC)
	site.optimizer.mu.Lock()
	site.reapplySuggestions(next)
	require.NoError(t, site.curtailExport(next))
	assert.Equal(t, []int{0}, m.setCalls)
	site.optimizer.mu.Unlock()

	// solve over and the plan not reapplied: back to the previous limit
	require.NoError(t, site.curtailExport(next))
	assert.Equal(t, []int{0, 70}, m.setCalls)
}
