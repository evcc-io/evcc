package core

import (
	"testing"

	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/grid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEffectivePowerGridIT(t *testing.T) {
	grid.SetNoNeutral(true)
	t.Cleanup(func() { grid.SetNoNeutral(false) })

	lp := &Loadpoint{}
	currentController(lp).phasesConfigured = 3
	currentController(lp).phases = 3
	currentController(lp).minCurrent = 6
	currentController(lp).maxCurrent = 16

	assert.InDelta(t, 2390.23, lp.EffectiveMinPower(), 0.01)
	assert.InDelta(t, 6373.94, lp.EffectiveMaxPower(), 0.01)
	assert.InDelta(t, 398.37, currentController(lp).stepPower(), 0.01)
}

func TestPhasesFromChargeCurrentsGridIT(t *testing.T) {
	t.Cleanup(func() { grid.SetNoNeutral(false) })

	for _, tc := range []struct {
		it       bool
		currents []float64
		phases   int
	}{
		{false, []float64{10, 10, 0}, 2},
		{true, []float64{10, 10, 0}, 1},
		{true, []float64{0, 10, 10}, 1},
		{true, []float64{10, 10, 10}, 3},
	} {
		grid.SetNoNeutral(tc.it)

		lp := &Loadpoint{
			log:    util.NewLogger("foo"),
			clock:  clock.NewMock(),
			status: api.StatusC,
		}
		currentController(lp).chargeCurrents = tc.currents

		currentController(lp).phasesFromChargeCurrents()
		require.Equal(t, tc.phases, currentController(lp).GetMeasuredPhases(), "it=%v currents=%v", tc.it, tc.currents)
	}
}
