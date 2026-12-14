package core

import (
	"errors"
	"testing"

	evbus "github.com/asaskevich/EventBus"
	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestSyncCharger(t *testing.T) {
	tc := []struct {
		status                      api.ChargeStatus
		expected, actual, corrected bool
	}{
		{api.StatusA, false, false, false},
		{api.StatusC, false, false, true}, // disabled but charging
		{api.StatusA, false, true, true},
		{api.StatusA, true, false, false},
		{api.StatusA, true, true, true},
	}

	ctrl := gomock.NewController(t)

	for _, tc := range tc {
		t.Logf("%+v", tc)

		charger := api.NewMockCharger(ctrl)
		charger.EXPECT().Enabled().Return(tc.actual, nil).AnyTimes()

		if tc.status == api.StatusC {
			charger.EXPECT().Enable(tc.corrected).Times(1)
		}

		lp := &Loadpoint{
			log:     util.NewLogger("foo"),
			clock:   clock.New(),
			charger: charger,
			status:  tc.status,
		}
		currentController(lp).enabled = tc.expected

		_, err := currentController(lp).syncCharger()
		require.NoError(t, err)
		assert.Equal(t, tc.corrected, currentController(lp).enabled)
	}
}

// a continuous device (heat pump) draws power on its own schedule: status C while disabled is not a logic error
func TestSyncChargerContinuousDisabledButCharging(t *testing.T) {
	ctrl := gomock.NewController(t)
	charger := api.NewMockCharger(ctrl)
	charger.EXPECT().Enabled().Return(false, nil)

	lp := &Loadpoint{
		log:     util.NewLogger("foo"),
		clock:   clock.New(),
		charger: &featureCharger{Charger: charger, features: []api.Feature{api.Continuous}},
		status:  api.StatusC,
	}

	_, err := currentController(lp).syncCharger()
	require.NoError(t, err)
	assert.False(t, currentController(lp).enabled)
}

func TestSyncChargerDuringPhaseSwitch(t *testing.T) {
	ctrl := gomock.NewController(t)
	charger := api.NewMockCharger(ctrl)
	charger.EXPECT().Status().Return(api.StatusB, nil)
	charger.EXPECT().Enabled().Return(false, nil)
	charger.EXPECT().Enable(true).Return(nil)

	clock := clock.NewMock()
	lp := &Loadpoint{
		log:     util.NewLogger("foo"),
		clock:   clock,
		charger: charger,
		status:  api.StatusC,
	}
	currentController(lp).enabled = true
	currentController(lp).phasesSwitched = clock.Now()

	changes, err := lp.getStatusChanges()
	require.NoError(t, err)
	require.Empty(t, changes)
	require.Equal(t, api.StatusC, lp.GetStatus())

	_, err = currentController(lp).syncCharger()
	require.NoError(t, err)
	assert.True(t, currentController(lp).enabled)
}

func TestSyncChargerCurrentsByGetter(t *testing.T) {
	tc := []struct {
		lpCurrent, actualCurrent, outCurrent float64
	}{
		{6, 5, 5}, // force
		{6, 6.1, 6},
		{6, 6.5, 6.5},
		{6, 7, 7},
	}

	for _, tc := range tc {
		ctrl := gomock.NewController(t)
		t.Logf("%+v", tc)

		ch := api.NewMockCharger(ctrl)
		cg := api.NewMockCurrentGetter(ctrl)

		charger := struct {
			api.Charger
			api.CurrentGetter
		}{
			ch, cg,
		}

		ch.EXPECT().Enabled().Return(true, nil)
		cg.EXPECT().GetMaxCurrent().Return(tc.actualCurrent, nil).MaxTimes(1)

		lp := &Loadpoint{
			log:     util.NewLogger("foo"),
			bus:     evbus.New(),
			clock:   clock.New(),
			charger: charger,
			status:  api.StatusC,
		}
		currentController(lp).enabled = true
		currentController(lp).phases = 3
		currentController(lp).offeredCurrent = tc.lpCurrent

		_, err := currentController(lp).syncCharger()
		require.NoError(t, err)
		assert.Equal(t, tc.outCurrent, currentController(lp).offeredCurrent)
	}
}

func TestSyncChargerCurrentsByMeasurement(t *testing.T) {
	tc := []struct {
		lpCurrent     float64
		actualCurrent float64
		outCurrent    float64
	}{
		{6, 5, 6}, // ignore
		{6, 6.1, 6},
		{6, 6.5, 6},
		{6, 7, 6}, // ignore
		{6, 7.1, 7.1},
	}

	for _, tc := range tc {
		ctrl := gomock.NewController(t)
		t.Logf("%+v", tc)

		charger := api.NewMockCharger(ctrl)
		charger.EXPECT().Enabled().Return(true, nil)

		lp := &Loadpoint{
			log:     util.NewLogger("foo"),
			bus:     evbus.New(),
			clock:   clock.New(),
			charger: charger,
			status:  api.StatusC,
		}
		currentController(lp).chargeCurrents = []float64{tc.actualCurrent, 0, 0}
		currentController(lp).enabled = true
		currentController(lp).phases = 3
		currentController(lp).offeredCurrent = tc.lpCurrent

		_, err := currentController(lp).syncCharger()
		require.NoError(t, err)
		assert.Equal(t, tc.outCurrent, currentController(lp).offeredCurrent)
	}
}

func TestSyncChargerPhasesByGetter(t *testing.T) {
	tc := []struct {
		lpPhases, actualPhases, outPhases int
	}{
		{0, 0, 0},
		{0, 1, 1}, // seed
		{0, 3, 3}, // seed
		{1, 0, 1},
		{1, 1, 1},
		{1, 3, 3},
		{3, 0, 3},
		{3, 1, 1}, // force
		{3, 3, 3},
	}

	for _, tc := range tc {
		ctrl := gomock.NewController(t)
		t.Logf("%+v", tc)

		ch := api.NewMockCharger(ctrl)
		ps := api.NewMockPhaseSwitcher(ctrl)
		pg := api.NewMockPhaseGetter(ctrl)

		charger := struct {
			api.Charger
			api.PhaseSwitcher
			api.PhaseGetter
		}{
			ch, ps, pg,
		}

		ch.EXPECT().Enabled().Return(true, nil)
		pg.EXPECT().GetPhases().Return(tc.actualPhases, nil).MaxTimes(1)

		lp := &Loadpoint{
			log:     util.NewLogger("foo"),
			bus:     evbus.New(),
			clock:   clock.New(),
			charger: charger,
			status:  api.StatusC,
		}
		currentController(lp).measuredPhases = tc.actualPhases
		currentController(lp).enabled = true
		currentController(lp).phases = tc.lpPhases

		_, err := currentController(lp).syncCharger()
		require.NoError(t, err)
		assert.Equal(t, tc.outPhases, currentController(lp).phases)
	}
}

// phases a disabled charger switched without the loadpoint (Keba driver back to 1p) are adopted
// without warning, ignoring stale measured phases
func TestSyncChargerPhasesDisabled(t *testing.T) {
	ctrl := gomock.NewController(t)

	ch := api.NewMockCharger(ctrl)
	ps := api.NewMockPhaseSwitcher(ctrl)
	pg := api.NewMockPhaseGetter(ctrl)

	charger := struct {
		api.Charger
		api.PhaseSwitcher
		api.PhaseGetter
	}{
		ch, ps, pg,
	}

	ch.EXPECT().Enabled().Return(false, nil)
	pg.EXPECT().GetPhases().Return(1, nil)

	lp := &Loadpoint{
		log:     util.NewLogger("foo"),
		bus:     evbus.New(),
		clock:   clock.New(),
		charger: charger,
		status:  api.StatusB,
	}
	currentController(lp).phases = 3
	currentController(lp).measuredPhases = 3

	require.NoError(t, syncCharger(lp))
	assert.Equal(t, 1, currentController(lp).phases)

	// measured currents are stale while disabled
	currentController(lp).measuredPhases = 3
	ch.EXPECT().Enabled().Return(false, nil)
	lp.charger = struct {
		api.Charger
		api.PhaseSwitcher
	}{ch, ps}

	require.NoError(t, syncCharger(lp))
	assert.Equal(t, 1, currentController(lp).phases)
}

// fixed phases are not adopted while disabled, scalePhasesRequired would switch them back,
// and a failed phase read while disabled does not stop the update
func TestSyncChargerPhasesDisabledGates(t *testing.T) {
	ctrl := gomock.NewController(t)

	ch := api.NewMockCharger(ctrl)
	ps := api.NewMockPhaseSwitcher(ctrl)
	pg := api.NewMockPhaseGetter(ctrl)

	charger := struct {
		api.Charger
		api.PhaseSwitcher
		api.PhaseGetter
	}{
		ch, ps, pg,
	}

	lp := &Loadpoint{
		log:     util.NewLogger("foo"),
		bus:     evbus.New(),
		clock:   clock.New(),
		charger: charger,
		status:  api.StatusB,
	}
	currentController(lp).phases = 3
	currentController(lp).phasesConfigured = 3

	ch.EXPECT().Enabled().Return(false, nil)
	require.NoError(t, syncCharger(lp))
	assert.Equal(t, 3, currentController(lp).phases)

	currentController(lp).phasesConfigured = 0
	ch.EXPECT().Enabled().Return(false, nil)
	pg.EXPECT().GetPhases().Return(0, errors.New("timeout"))
	require.NoError(t, syncCharger(lp))
	assert.Equal(t, 3, currentController(lp).phases)
}

func TestSyncChargerPhasesByMeasurement(t *testing.T) {
	tc := []struct {
		lpPhases, actualPhases, outPhases int
	}{
		{0, 0, 0},
		{0, 1, 0}, // 1p vehicle on 3p possible
		{0, 2, 3}, // seed
		{0, 3, 3}, // seed
		{1, 0, 1},
		{1, 1, 1},
		{1, 3, 3},
		{3, 0, 3},
		{3, 1, 3}, // ignore
		{3, 3, 3},
	}

	ctrl := gomock.NewController(t)

	for _, tc := range tc {
		t.Logf("%+v", tc)

		ch := api.NewMockCharger(ctrl)
		ps := api.NewMockPhaseSwitcher(ctrl)

		charger := struct {
			api.Charger
			api.PhaseSwitcher
		}{
			ch, ps,
		}

		ch.EXPECT().Enabled().Return(true, nil)

		lp := &Loadpoint{
			log:     util.NewLogger("foo"),
			bus:     evbus.New(),
			clock:   clock.New(),
			charger: charger,
			status:  api.StatusC,
		}
		currentController(lp).measuredPhases = tc.actualPhases
		currentController(lp).enabled = true
		currentController(lp).phases = tc.lpPhases

		_, err := currentController(lp).syncCharger()
		require.NoError(t, err)
		assert.Equal(t, tc.outPhases, currentController(lp).phases)
	}
}
