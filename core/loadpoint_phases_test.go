package core

import (
	"errors"
	"strings"
	"testing"
	"time"

	evbus "github.com/asaskevich/EventBus"
	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/grid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

type testCase struct {
	// capable=0 signals 1p3p as set during loadpoint init
	// physical/vehicle=0 signals unknown
	// measuredPhases<>0 signals previous measurement
	capable, physical, vehicle, measuredPhases, actExpected, maxExpected, minExpected int
	// scaling expectation: d=down, u=up, du=both
	scale string
}

var phaseTests = []testCase{
	// 1p
	{1, 1, 0, 0, 1, 1, 1, ""},
	{1, 1, 0, 1, 1, 1, 1, ""},
	{1, 1, 1, 0, 1, 1, 1, ""},
	{1, 1, 2, 0, 1, 1, 1, ""},
	{1, 1, 3, 0, 1, 1, 1, ""},
	// 3p
	{3, 3, 0, 0, unknownPhases, 3, 3, ""},
	{3, 3, 0, 1, 1, 1, 1, ""},
	{3, 3, 0, 2, 2, 2, 2, ""},
	{3, 3, 0, 3, 3, 3, 3, ""},
	{3, 3, 1, 0, 1, 1, 1, ""},
	{3, 3, 2, 0, 2, 2, 2, ""},
	{3, 3, 3, 0, 3, 3, 3, ""},
	// 1p3p initial
	{0, 0, 0, 0, unknownPhases, 3, 1, "du"},
	{0, 0, 0, 1, 1, 3, 1, "u"},
	{0, 0, 0, 2, 2, 3, 1, "du"},
	{0, 0, 0, 3, 3, 3, 1, "du"},
	{0, 0, 1, 0, 1, 1, 1, ""},
	{0, 0, 2, 0, 2, 2, 1, "du"},
	{0, 0, 3, 0, 3, 3, 1, "du"},
	// 1p3p, 1 currently active
	{0, 1, 0, 0, 1, 3, 1, "u"},
	{0, 1, 0, 1, 1, 3, 1, "u"},
	// {0, 1, 0, 2, 2,2,"u"}, // 2p active > 1p configured must not happen
	// {0, 1, 0, 3, 3,3,"u"}, // 3p active > 1p configured must not happen
	{0, 1, 1, 0, 1, 1, 1, ""},
	{0, 1, 2, 0, 1, 2, 1, "u"},
	{0, 1, 3, 0, 1, 3, 1, "u"},
	// 1p3p, 3 currently active
	{0, 3, 0, 0, unknownPhases, 3, 1, "d"},
	{0, 3, 0, 1, 1, 1, 1, ""},
	{0, 3, 0, 2, 2, 2, 1, "d"},
	{0, 3, 0, 3, 3, 3, 1, "d"},
	{0, 3, 1, 0, 1, 1, 1, ""},
	{0, 3, 2, 0, 2, 2, 1, "d"},
	{0, 3, 3, 0, 3, 3, 1, "d"},
}

func TestMaxActivePhases(t *testing.T) {
	// 0 is auto, 1/3 are fixed
	for _, configured := range []int{0, 1, 3} {
		for _, tc := range phaseTests {
			// skip invalid configs (free scaling for simple charger)
			if configured == 0 && tc.capable != 0 {
				continue
			}

			t.Logf("configured %d %+v", configured, tc)

			ctrl := gomock.NewController(t)
			plainCharger := api.NewMockCharger(ctrl)

			vehicle := api.NewMockVehicle(ctrl)
			vehicle.EXPECT().Phases().Return(tc.vehicle).MinTimes(1)

			lp := &Loadpoint{
				vehicle: vehicle,
				charger: plainCharger,
			}
			currentController(lp).phasesConfigured = configured // fixed phases or default
			currentController(lp).measuredPhases = tc.measuredPhases
			currentController(lp).phases = tc.physical

			// 1p3p
			if tc.capable == 0 {
				lp.charger = struct {
					*api.MockCharger
					*api.MockPhaseSwitcher
				}{
					plainCharger, api.NewMockPhaseSwitcher(ctrl),
				}
			}

			// restrict scalable charger by config
			expectedPhases := tc.maxExpected
			if tc.capable == 0 && configured > 0 && configured < tc.maxExpected {
				expectedPhases = configured
			}

			require.Equal(t, expectedPhases, currentController(lp).maxActivePhases(), "expected max active phases")
			ctrl.Finish()
		}
	}
}

func TestMinActivePhases(t *testing.T) {
	// 0 is auto, 1/3 are fixed
	for _, configured := range []int{0, 1, 3} {
		for _, tc := range phaseTests {
			// skip invalid configs (free scaling for simple charger)
			if configured == 0 && tc.capable != 0 {
				continue
			}

			// skip physical config different than configured
			if configured != 0 && tc.capable != 0 && configured != tc.physical {
				continue
			}

			t.Logf("configured %d %+v", configured, tc)

			ctrl := gomock.NewController(t)
			plainCharger := api.NewMockCharger(ctrl)

			vehicle := api.NewMockVehicle(ctrl)
			vehicle.EXPECT().Phases().Return(tc.vehicle).AnyTimes()

			lp := &Loadpoint{
				vehicle: vehicle,
				charger: plainCharger,
			}
			currentController(lp).phasesConfigured = configured // fixed phases or default
			currentController(lp).measuredPhases = tc.measuredPhases
			currentController(lp).phases = tc.physical

			// 1p3p
			if tc.capable == 0 {
				lp.charger = struct {
					*api.MockCharger
					*api.MockPhaseSwitcher
				}{
					plainCharger, api.NewMockPhaseSwitcher(ctrl),
				}
			}

			// scalable charger pinned to fixed phases has no lower minimum than its maximum
			expectedPhases := tc.minExpected
			if tc.capable == 0 && configured > 1 {
				expectedPhases = currentController(lp).maxActivePhases()
			}

			require.Equal(t, expectedPhases, currentController(lp).minActivePhases(), "expected min active phases")
			ctrl.Finish()
		}
	}
}

// 1p3p charger pinned to 3p must report the 3p minimum power
func TestEffectiveMinPowerFixedPhases(t *testing.T) {
	for configured, expected := range map[int]float64{0: 1380, 1: 1380, 3: 4140} {
		ctrl := gomock.NewController(t)

		lp := &Loadpoint{
			charger: struct {
				*api.MockCharger
				*api.MockPhaseSwitcher
			}{
				api.NewMockCharger(ctrl), api.NewMockPhaseSwitcher(ctrl),
			},
		}
		currentController(lp).phasesConfigured = configured
		currentController(lp).minCurrent = 6

		require.Equal(t, expected, lp.EffectiveMinPower(), "configured %d", configured)
		ctrl.Finish()
	}
}

func testScale(t *testing.T, lp *Loadpoint, sitePower float64, direction string, tc testCase) {
	t.Helper()

	act := lp.ActivePhases()
	max := currentController(lp).maxActivePhases()

	testDirection := direction[0:1] // (d)own or (u)p
	testExpectation := tc.scale

	// up-scale expected
	if testDirection == "u" && strings.Contains(testExpectation, testDirection) {
		// scale-up should only execute when the 1p max current is exceeded
		// we're testing this here and remove the upscale expectation for the following test below 1p max current
		if maxAmp := -sitePower / grid.Voltage; maxAmp < maxA {
			if scaled := currentController(lp).pvScalePhases(sitePower, minA, maxAmp-0.0001, true); scaled != 3 {
				t.Errorf("%v act=%d max=%d missing scale %s at reduced max current %.1fA", tc, act, max, direction, maxAmp)
			}

			// we've verified scale-up here so next test should not scale
			testExpectation = strings.ReplaceAll(testExpectation, testDirection, "")
		}
	}

	scaled := currentController(lp).pvScalePhases(sitePower, minA, maxA, true)

	if strings.Contains(testExpectation, testDirection) {
		if scaled == 0 {
			t.Errorf("%v act=%d max=%d missing scale %s", tc, act, max, direction)
		}
	} else if scaled != 0 {
		t.Errorf("%v act=%d max=%d unexpected scale %s", tc, act, max, direction)
	}
}

func TestPvScalePhases(t *testing.T) {
	clock := clock.NewMock()
	ctrl := gomock.NewController(t)

	for _, tc := range phaseTests {
		t.Log(tc)

		plainCharger := api.NewMockCharger(ctrl)
		plainCharger.EXPECT().Enabled().Return(true, nil)
		plainCharger.EXPECT().MaxCurrent(int64(minA)).Return(nil) // MaxCurrentEx not implemented

		// 1p3p
		var phaseCharger *api.MockPhaseSwitcher
		if tc.capable == 0 {
			phaseCharger = api.NewMockPhaseSwitcher(ctrl)
		}

		vehicle := api.NewMockVehicle(ctrl)
		vehicle.EXPECT().Phases().Return(tc.vehicle).MinTimes(1)
		vehicle.EXPECT().OnIdentified().Return(api.ActionConfig{}).AnyTimes()
		vehicle.EXPECT().Features().AnyTimes()

		lp := &Loadpoint{
			log:         util.NewLogger("foo"),
			bus:         evbus.New(),
			clock:       clock,
			chargeMeter: newChargeMeter(&Null{}), // silence nil panics
			chargeRater: &Null{},                 // silence nil panics
			chargeTimer: &Null{},                 // silence nil panics
			progress:    NewProgress(0, 10),      // silence nil panics
			wakeUpTimer: NewTimer(),              // silence nil panics
			mode:        api.ModeNow,
			vehicle:     vehicle,
			status:      api.StatusC,
		}
		currentController(lp).phasesConfigured = 0 // allow switching
		currentController(lp).minCurrent = minA
		currentController(lp).maxCurrent = maxA
		currentController(lp).phases = tc.physical

		if phaseCharger != nil {
			lp.charger = struct {
				*api.MockCharger
				*api.MockPhaseSwitcher
			}{
				plainCharger, phaseCharger,
			}
		} else {
			lp.charger = struct {
				*api.MockCharger
			}{
				plainCharger,
			}
		}

		attachListeners(t, lp)

		currentController(lp).measuredPhases = tc.measuredPhases
		if tc.measuredPhases > 0 && tc.vehicle > 0 {
			t.Fatalf("%v invalid test case", tc)
		}

		require.Equal(t, tc.physical, currentController(lp).phases, "wrong phases")
		require.Equal(t, tc.actExpected, lp.ActivePhases(), "expected active phases")
		require.Equal(t, tc.maxExpected, currentController(lp).maxActivePhases(), "expected max active phases")

		ctrl.Finish()

		// scaling
		if phaseCharger != nil {
			// scale down
			min1p := 0.1
			currentController(lp).phaseTimer = time.Time{}
			lp.chargePower = float64(lp.ActivePhases()) * minA * grid.Voltage // charging at min current

			plainCharger.EXPECT().Enable(false).Return(nil).MaxTimes(1)
			phaseCharger.EXPECT().Phases1p3p(1).Return(nil).MaxTimes(1)

			testScale(t, lp, min1p, "down", tc)
			ctrl.Finish()

			// scale up
			min3p := float64(tc.maxExpected) * minA * grid.Voltage
			currentController(lp).phaseTimer = time.Time{}

			// reset to initial state
			currentController(lp).phases = tc.physical
			currentController(lp).measuredPhases = tc.measuredPhases

			plainCharger.EXPECT().Enable(false).Return(nil).MaxTimes(1)
			phaseCharger.EXPECT().Phases1p3p(3).Return(nil).MaxTimes(1)

			testScale(t, lp, -min3p, "up", tc)
			ctrl.Finish()
		}
	}
}

type climaterVehicle struct {
	*api.MockVehicle
}

func (v *climaterVehicle) Climater() (bool, error) {
	return true, nil
}

func TestPvScalePhasesTimer(t *testing.T) {
	ctrl := gomock.NewController(t)
	charger := &struct {
		*api.MockCharger
		*api.MockPhaseSwitcher
	}{
		api.NewMockCharger(ctrl),
		api.NewMockPhaseSwitcher(ctrl),
	}

	vehicle := api.NewMockVehicle(ctrl)
	vehicle.EXPECT().Features().Return(nil).AnyTimes()
	vehicle.EXPECT().Phases().Return(0).AnyTimes()
	climater := &climaterVehicle{vehicle}

	dt := time.Minute

	tc := []struct {
		desc                   string
		phases, measuredPhases int
		sitePower              float64
		toPhases               int
		res                    int
		prepare                func(lp *Loadpoint)
	}{
		// switch up from 1p/1p configured/active
		{"1/1->3, not enough power", 1, 1, 0, 1, 0, nil},
		{"1/1->3, kickoff", 1, 1, -3 * grid.Voltage * minA, 1, 0, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = time.Time{}
		}},
		{"1/1->3, timer running", 1, 1, -3 * grid.Voltage * minA, 1, 0, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = lp.clock.Now()
		}},
		{"1/1->3, timer elapsed", 1, 1, -3 * grid.Voltage * minA, 3, 3, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = elapsed
		}},

		// omit to switch up (again) from 3p/1p configured/a0ctive
		{"3/1->3, not enough power", 3, 1, 0, 3, 0, nil},
		{"3/1->3, kickoff", 3, 1, -3 * grid.Voltage * minA, 3, 0, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = time.Time{}
		}},
		{"3/1->3, timer running", 3, 1, -3 * grid.Voltage * minA, 3, 0, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = lp.clock.Now()
		}},
		{"3/1->3, timer elapsed", 3, 1, -3 * grid.Voltage * minA, 3, 0, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = elapsed
		}},

		// omit to switch down from 3p/1p configured/active
		{"3/1->1, not enough power", 3, 1, 0, 3, 0, nil},
		{"3/1->1, kickoff", 3, 1, -1 * grid.Voltage * minA, 3, 0, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = time.Time{}
		}},
		{"3/1->1, timer running", 3, 1, -1 * grid.Voltage * minA, 3, 0, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = lp.clock.Now()
		}},
		{"3/1->1, timer elapsed", 3, 1, -1 * grid.Voltage * minA, 3, 0, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = elapsed
		}},

		// switch down from 3p/3p configured/active
		{"3/3->1, enough power", 3, 3, 0, 3, 0, nil},
		{"3/3->1, enough power, timer elapsed, load point enabled", 3, 3, 0, 3, 0, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = elapsed
			currentController(lp).enabled = true
		}},
		// a disabled charger switches when it is enabled (#35165)
		{"3/3->1, not enough power, timer elapsed, load point disabled", 3, 3, 0.1, 3, 0, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = elapsed
			currentController(lp).enabled = false
		}},
		{"3/3->1, kickoff", 3, 3, 0.1, 3, 0, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = time.Time{}
			lp.chargePower = 3 * grid.Voltage * minA
		}},
		{"3/3->1, timer running", 3, 3, 0.1, 3, 0, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = lp.clock.Now()
			lp.chargePower = 3 * grid.Voltage * minA
		}},
		{"3/3->1, timer elapsed", 3, 3, 0.1, 1, 1, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = elapsed
			lp.chargePower = 3 * grid.Voltage * minA
		}},

		// charging with insufficient power for 1p: disable instead of scaling down
		{"3/3->1, insufficient for 1p, charging", 3, 3, 0.1, 3, 0, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = elapsed
			currentController(lp).enabled = true
		}},
		{"3/3->1, sufficient for 1p, charging", 3, 3, 3 * grid.Voltage * minA / 2, 1, 1, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = elapsed
			currentController(lp).enabled = true
			lp.chargePower = 3 * grid.Voltage * minA
		}},

		// minpv never disables, so scale down even if 1p is not sustainable (#33208)
		{"3/3->1, insufficient for 1p, charging, minpv", 3, 3, 0.1, 1, 1, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = elapsed
			currentController(lp).enabled = true
			lp.mode = api.ModeMinPV
		}},

		// climater keep-alive never disables, so scale down even if 1p is not sustainable
		{"3/3->1, insufficient for 1p, charging, climater active", 3, 3, 0.1, 1, 1, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = elapsed
			currentController(lp).enabled = true
			lp.vehicle = climater
		}},

		// enabled but not yet charging: timers apply, disable instead of scaling down without 1p surplus
		{"3/0->1, not enough power, not charging", 3, 0, 0.1, 3, 0, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = elapsed
			lp.status = api.StatusB
		}},
		{"1/0->3, enough power, not charging, kickoff", 1, 0, -3 * grid.Voltage * minA, 1, 0, func(lp *Loadpoint) {
			lp.status = api.StatusB
		}},
		{"1/0->3, enough power, not charging, timer elapsed", 1, 0, -3 * grid.Voltage * minA, 3, 3, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = elapsed
			lp.status = api.StatusB
		}},

		// disabled: no switch, pvEnablePhases decides when enabling
		{"3/0->1, not enough power, disabled", 3, 0, 0.1, 3, 0, func(lp *Loadpoint) {
			lp.status = api.StatusB
			currentController(lp).enabled = false
		}},
		{"1/0->3, enough power, disabled", 1, 0, -3 * grid.Voltage * minA, 1, 0, func(lp *Loadpoint) {
			lp.status = api.StatusB
			currentController(lp).enabled = false
		}},

		// error states from 1p/3p misconfiguration - no correction for time being (stay at 1p)
		{"1/3->1, enough power", 1, 3, -1 * grid.Voltage * maxA, 1, 0, nil},
		{"1/3->1, kickoff, correct phase setting", 1, 3, 0.1, 1, 0, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = time.Time{}
		}},
		{"1/3->1, timer running, correct phase setting", 1, 3, 0.1, 1, 0, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = lp.clock.Now()
		}},
		{"1/3->1, switch not executed", 1, 3, 0.1, 1, 0, func(lp *Loadpoint) {
			currentController(lp).phaseTimer = elapsed
		}},
	}

	charger.MockCharger.EXPECT().MaxCurrent(gomock.Any()).Return(nil).AnyTimes()

	for _, tc := range tc {
		t.Logf("%+v", tc)
		clock := clock.NewMock()
		clock.Add(time.Hour) // avoid time.IsZero

		lp := &Loadpoint{
			log:         util.NewLogger("foo"),
			bus:         evbus.New(),
			wakeUpTimer: NewTimer(),
			clock:       clock,
			charger:     charger,
			status:      api.StatusC,
			Enable: loadpoint.ThresholdConfig{
				Delay: dt,
			},
			Disable: loadpoint.ThresholdConfig{
				Delay: dt,
			},
		}
		currentController(lp).minCurrent = minA
		currentController(lp).maxCurrent = maxA
		currentController(lp).phases = tc.phases
		currentController(lp).measuredPhases = tc.measuredPhases
		currentController(lp).enabled = true
		currentController(lp).measuredPhases = tc.measuredPhases
		currentController(lp).minCurrent = minA
		currentController(lp).maxCurrent = maxA
		currentController(lp).phases = tc.phases

		if tc.prepare != nil {
			tc.prepare(lp)
		}

		if tc.res != 0 {
			charger.MockPhaseSwitcher.EXPECT().Phases1p3p(tc.toPhases).Return(nil)
		}

		res := currentController(lp).pvScalePhases(tc.sitePower, minA, maxA, lp.mode != api.ModeMinPV)

		require.Equal(t, tc.res, res, tc.desc)
		require.Equal(t, tc.toPhases, currentController(lp).phases, tc.desc)
	}
}

// the projection drops the loadpoint from its actual draw to 1p min, not from 3p min (#34746)
func TestProjectPhaseSwitch(t *testing.T) {
	ctrl := gomock.NewController(t)
	charger := &struct {
		*api.MockCharger
		*api.MockPhaseSwitcher
	}{
		api.NewMockCharger(ctrl),
		api.NewMockPhaseSwitcher(ctrl),
	}

	const site = 500.0

	for _, tc := range []struct {
		desc        string
		phases      int
		chargePower float64
		projected   float64
	}{
		{"at min current", 3, 3 * grid.Voltage * minA, site - 2*grid.Voltage*minA},
		{"above min current", 3, 3 * grid.Voltage * (minA + 1), site - 3*grid.Voltage*(minA+1) + grid.Voltage*minA},
		{"below min power", 3, grid.Voltage * minA, site - 2*grid.Voltage*minA},
		// a scale up pending at 1p leaves site power alone
		{"scale up at 1p", 1, grid.Voltage * (minA + 1), site},
	} {
		lp := &Loadpoint{
			log:         util.NewLogger("foo"),
			clock:       clock.NewMock(),
			charger:     charger,
			chargePower: tc.chargePower,
		}
		currentController(lp).phases = tc.phases
		currentController(lp).measuredPhases = tc.phases
		currentController(lp).phaseTimer = time.Unix(1, 0)
		currentController(lp).enabled = true

		c := currentController(lp)
		c.minCurrent = minA
		projected, minPower := lp.projectPhaseSwitch(c, c.Envelope(), site)
		require.Equal(t, tc.projected, projected, tc.desc)
		require.Equal(t, grid.Voltage*minA, minPower, tc.desc)
	}
}

func TestScalePhasesIfAvailable(t *testing.T) {
	ctrl := gomock.NewController(t)

	tc := []struct {
		dflt, physical, maxExpected int
	}{
		{0, 0, 3},
		{0, 1, 3},
		{0, 3, 3},
		{1, 0, 1},
		{1, 1, 1},
		{1, 3, 1},
		{3, 0, 3},
		{3, 1, 3},
		{3, 3, 3},
	}

	for _, tc := range tc {
		t.Log(tc)

		plainCharger := api.NewMockCharger(ctrl)
		phaseCharger := api.NewMockPhaseSwitcher(ctrl)

		lp := &Loadpoint{
			log:         util.NewLogger("foo"),
			clock:       clock.NewMock(),
			wakeUpTimer: NewTimer(),
			charger: struct {
				*api.MockCharger
				*api.MockPhaseSwitcher
			}{
				plainCharger,
				phaseCharger,
			},
		}
		currentController(lp).phasesConfigured = tc.dflt // fixed phases or default
		currentController(lp).minCurrent = minA
		currentController(lp).phases = tc.physical // current phase status

		// restrict scalable charger by config
		if tc.dflt == 0 || tc.dflt != tc.physical {
			phaseCharger.EXPECT().Phases1p3p(tc.maxExpected).Return(nil)
		}

		_ = currentController(lp).scalePhasesIfAvailable(3)

		ctrl.Finish()
	}
}

// TestScalePhasesNotAvailable verifies that a charger reporting api.ErrNotAvailable
// from Phases1p3p (e.g. an EEBus charger with an ISO 15118 vehicle, see issue #29974)
// is treated as a failed switch: the error is api.ErrNotAvailable so callers can
// suppress it, and the phase count is left unchanged.
func TestScalePhasesNotAvailable(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	plainCharger := api.NewMockCharger(ctrl)
	phaseCharger := api.NewMockPhaseSwitcher(ctrl)
	phaseCharger.EXPECT().Phases1p3p(3).Return(api.ErrNotAvailable)

	lp := &Loadpoint{
		log:         util.NewLogger("foo"),
		clock:       clock.NewMock(),
		wakeUpTimer: NewTimer(),
		charger: struct {
			*api.MockCharger
			*api.MockPhaseSwitcher
		}{
			plainCharger,
			phaseCharger,
		},
	}
	currentController(lp).phases = 1 // current phase status, switch to 3p will be attempted

	err := currentController(lp).scalePhases(3)
	require.Error(t, err)
	require.True(t, errors.Is(err, api.ErrNotAvailable), "want api.ErrNotAvailable, got %v", err)

	// switch did not complete - phase count unchanged
	require.Equal(t, 1, lp.GetPhases())
}

// TestScalePhasesUpMinCurrent verifies that scaling up drops to min current before
// switching, so the 1p current is not offered on 3 phases (issue #34450).
func TestScalePhasesUpMinCurrent(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	plainCharger := api.NewMockCharger(ctrl)
	phaseCharger := api.NewMockPhaseSwitcher(ctrl)

	gomock.InOrder(
		plainCharger.EXPECT().MaxCurrent(int64(minA)).Return(nil),
		phaseCharger.EXPECT().Phases1p3p(3).Return(nil),
	)

	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.clock = clock.NewMock()
	lp.wakeUpTimer = NewTimer()
	lp.charger = struct {
		*api.MockCharger
		*api.MockPhaseSwitcher
	}{plainCharger, phaseCharger}
	currentController(lp).minCurrent = minA
	currentController(lp).maxCurrent = maxA
	currentController(lp).enabled = true
	currentController(lp).offeredCurrent = maxA
	currentController(lp).phases = 1

	require.NoError(t, currentController(lp).scalePhases(3))
	require.Equal(t, 3, lp.GetPhases())
	require.Equal(t, float64(minA), currentController(lp).offeredCurrent)
}

// TestMinChargingPhaseScaling verifies that minCharging scales down to 1 phase
// (the absolute minimum) when phase switching is available, so feed-in priority
// in min+pv mode drops to 1p min current instead of staying on 3p (issue #30298).
func TestMinChargingPhaseScaling(t *testing.T) {
	tc := []struct {
		desc             string
		phasesConfigured int
		phases           int
		expectedPhases   int
	}{
		{desc: "auto, 3p active scales down to 1p", phasesConfigured: 0, phases: 3, expectedPhases: 1},
		{desc: "auto, already 1p", phasesConfigured: 0, phases: 1, expectedPhases: 1},
		{desc: "fixed 3p cannot scale down", phasesConfigured: 3, phases: 3, expectedPhases: 3},
		{desc: "fixed 1p stays 1p", phasesConfigured: 1, phases: 1, expectedPhases: 1},
	}

	for _, tc := range tc {
		t.Run(tc.desc, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			lp := NewLoadpoint(util.NewLogger("foo"), nil)
			currentController(lp).minCurrent = 6
			currentController(lp).maxCurrent = 16
			currentController(lp).phasesConfigured = tc.phasesConfigured
			currentController(lp).phases = tc.phases
			currentController(lp).offeredCurrent = 0 // ensure MaxCurrent is called
			lp.wakeUpTimer = NewTimer()

			plainCharger := api.NewMockCharger(ctrl)
			phaseCharger := api.NewMockPhaseSwitcher(ctrl)
			lp.charger = struct {
				*api.MockCharger
				*api.MockPhaseSwitcher
			}{plainCharger, phaseCharger}

			plainCharger.EXPECT().Enabled().Return(true, nil).AnyTimes()
			plainCharger.EXPECT().Enable(gomock.Any()).Return(nil).AnyTimes()

			if tc.phases != tc.expectedPhases {
				phaseCharger.EXPECT().Phases1p3p(tc.expectedPhases).Return(nil)
			}

			// minimum current is offered at the scaled phase count
			plainCharger.EXPECT().MaxCurrent(int64(currentController(lp).minCurrent)).Return(nil)

			err := currentController(lp).SetPower(lp.effectiveMinPower())
			require.NoError(t, err)
			require.Equal(t, tc.expectedPhases, currentController(lp).phases, tc.desc)
			require.True(t, currentController(lp).phaseTimer.IsZero(), "phase timer must not remain active")

			ctrl.Finish()
		})
	}
}

func TestFastChargingCircuitBasedPhaseScaling(t *testing.T) {
	tc := []struct {
		desc                  string
		phasesConfigured      int
		activePhases          int
		measuredPhases        int
		chargePower           float64
		status                api.ChargeStatus
		availableCircuitPower float64 // circuit headroom, caps the ValidatePower request
		expectedPhases        int
		noCircuit             bool
		phaseSwitchInProgress bool
		phaseTimerRunning     bool
	}{
		{desc: "no circuit", activePhases: 3, phasesConfigured: 0, status: api.StatusB, chargePower: 0, expectedPhases: 3, noCircuit: true, phaseTimerRunning: true},
		// without load management scaling up cannot overload anything- no delay
		{desc: "no circuit, charging at 1p", activePhases: 1, phasesConfigured: 0, status: api.StatusC, chargePower: 3680, expectedPhases: 3, noCircuit: true, phaseTimerRunning: true},

		// unknown phases after restart must not prevent switching
		{desc: "unknown phases, high limit", phasesConfigured: 0, activePhases: 0, status: api.StatusB, chargePower: 0, availableCircuitPower: 11040, expectedPhases: 3},
		{desc: "unknown phases, low limit", phasesConfigured: 0, activePhases: 0, status: api.StatusB, chargePower: 0, availableCircuitPower: 3680, expectedPhases: 1},
		// measured phases substitute the unknown enabled phase count, scale up remains delayed
		{desc: "unknown phases, charging 1p measured, high limit", phasesConfigured: 0, activePhases: 0, measuredPhases: 1, status: api.StatusC, chargePower: 3680, availableCircuitPower: 22080, expectedPhases: 3},
		{desc: "unknown phases, charging 2p measured, low limit", phasesConfigured: 0, activePhases: 0, measuredPhases: 2, status: api.StatusC, chargePower: 3680, availableCircuitPower: 3680, expectedPhases: 1},

		{desc: "fixed 1p, 1p active", activePhases: 1, phasesConfigured: 1, status: api.StatusB, chargePower: 0, availableCircuitPower: 11040, expectedPhases: 1},
		{desc: "fixed 1p, 3p active", activePhases: 3, phasesConfigured: 1, status: api.StatusB, chargePower: 0, availableCircuitPower: 11040, expectedPhases: 1},

		{desc: "fixed 3p, 3p active", activePhases: 3, phasesConfigured: 3, status: api.StatusB, chargePower: 0, availableCircuitPower: 3680, expectedPhases: 3},
		{desc: "fixed 3p, 1p active", activePhases: 1, phasesConfigured: 3, status: api.StatusB, chargePower: 0, availableCircuitPower: 3680, expectedPhases: 3},

		{desc: "low limit, no surplus", phasesConfigured: 0, activePhases: 3, status: api.StatusB, chargePower: 0, availableCircuitPower: 3680, expectedPhases: 1, phaseTimerRunning: true},
		{desc: "low limit, with surplus", phasesConfigured: 0, activePhases: 1, status: api.StatusB, chargePower: 0, availableCircuitPower: 11040, expectedPhases: 3},

		{desc: "charging, low limit", phasesConfigured: 0, activePhases: 3, status: api.StatusC, chargePower: 3680, availableCircuitPower: 3680, expectedPhases: 1},
		{desc: "charging, high limit", phasesConfigured: 0, activePhases: 1, status: api.StatusC, chargePower: 3680, availableCircuitPower: 11040, expectedPhases: 3},

		{desc: "switching down just below 3p minimum", phasesConfigured: 0, activePhases: 3, status: api.StatusB, chargePower: 0, availableCircuitPower: 4140 - 1, expectedPhases: 1},
		{desc: "exactly at 3p minimum", phasesConfigured: 0, activePhases: 3, status: api.StatusB, chargePower: 0, availableCircuitPower: 4140, expectedPhases: 3},
		// the 10% scale up buffer is expected literally- deriving it from phaseScaleUpBuffer would be circular
		{desc: "switching up at 3p minimum plus buffer", phasesConfigured: 0, activePhases: 1, status: api.StatusB, chargePower: 0, availableCircuitPower: 230 * 1.1 * 6 * 3, expectedPhases: 3},

		{desc: "edge case: staying at 1p at 3p minimum plus buffer - 1", phasesConfigured: 0, activePhases: 1, status: api.StatusB, chargePower: 0, availableCircuitPower: 230*1.1*6*3 - 1, expectedPhases: 1, phaseTimerRunning: true},

		{desc: "phase switch in progress", phasesConfigured: 0, activePhases: 1, status: api.StatusB, chargePower: 0, availableCircuitPower: 11040, expectedPhases: 1, phaseSwitchInProgress: true, phaseTimerRunning: true},

		// measured phases must not be mistaken for the enabled phase count
		{desc: "2p vehicle on 3p, low limit", phasesConfigured: 0, activePhases: 3, measuredPhases: 2, status: api.StatusC, chargePower: 3680, availableCircuitPower: 3680, expectedPhases: 1},
		{desc: "1p vehicle on 3p, high limit", phasesConfigured: 0, activePhases: 3, measuredPhases: 1, status: api.StatusC, chargePower: 3680, availableCircuitPower: 11040, expectedPhases: 3},
	}

	for _, tc := range tc {
		t.Run(tc.desc, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			clck := clock.NewMock()
			clck.Add(time.Hour) // avoid IsZero issues

			lp := NewLoadpoint(util.NewLogger("foo"), nil)
			lp.clock = clck
			currentController(lp).minCurrent = 6
			currentController(lp).maxCurrent = 16
			lp.Enable.Delay = time.Minute
			currentController(lp).phasesConfigured = tc.phasesConfigured
			currentController(lp).phases = tc.activePhases
			currentController(lp).measuredPhases = tc.measuredPhases
			lp.chargePower = tc.chargePower
			lp.status = tc.status
			currentController(lp).enabled = tc.status == api.StatusC
			currentController(lp).offeredCurrent = 0 // ensure MaxCurrent is called
			lp.wakeUpTimer = NewTimer()

			if tc.phaseSwitchInProgress {
				currentController(lp).phasesSwitched = clck.Now()
			}

			// a pending pv scale timer must not survive fast charging
			if tc.phaseTimerRunning {
				currentController(lp).phaseTimer = clck.Now()
			}

			plainCharger := api.NewMockCharger(ctrl)
			phaseCharger := api.NewMockPhaseSwitcher(ctrl)
			lp.charger = struct {
				*api.MockCharger
				*api.MockPhaseSwitcher
			}{plainCharger, phaseCharger}

			if !tc.noCircuit {
				circuit := api.NewMockCircuit(ctrl)
				lp.circuit = circuit

				// ValidatePower caps the request at the available circuit power
				circuit.EXPECT().ValidatePower(tc.chargePower, gomock.Any()).DoAndReturn(func(_, new float64) float64 {
					return min(new, tc.availableCircuitPower)
				}).AnyTimes()

				circuit.EXPECT().ValidateCurrent(gomock.Any(), gomock.Any()).DoAndReturn(func(_, new float64) float64 {
					return new
				}).AnyTimes()
			}

			plainCharger.EXPECT().Enabled().Return(true, nil).AnyTimes()
			plainCharger.EXPECT().Enable(gomock.Any()).Return(nil).AnyTimes()

			if tc.activePhases != tc.expectedPhases {
				phaseCharger.EXPECT().Phases1p3p(tc.expectedPhases).Return(nil).MaxTimes(1)
			}

			plainCharger.EXPECT().MaxCurrent(gomock.Any()).Return(nil).AnyTimes()

			err := currentController(lp).fastCharging()
			require.NoError(t, err)

			// handle scale phases up delay
			at1p := tc.activePhases == 1 || tc.activePhases == 0 && tc.measuredPhases == 1
			if !tc.noCircuit && at1p && tc.expectedPhases == 3 && tc.status == api.StatusC {
				require.Equal(t, tc.activePhases, currentController(lp).phases, "should not scale up immediately while charging")

				clck.Add(lp.Enable.Delay - time.Second)
				err = currentController(lp).fastCharging()
				require.NoError(t, err)
				require.Equal(t, tc.activePhases, currentController(lp).phases, "should not scale up before delay elapsed")

				clck.Add(time.Second)
				err = currentController(lp).fastCharging()
				require.NoError(t, err)
			}

			require.Equal(t, tc.expectedPhases, currentController(lp).phases, tc.desc)
			require.True(t, currentController(lp).phaseTimer.IsZero(), "phase timer must not remain active")

			ctrl.Finish()
		})
	}
}

// TestUpdatePhaseSwitchNotAvailable verifies that, with a fixed phasesConfigured
// and a charger that refuses phase switching (api.ErrNotAvailable, e.g. an EEBus
// charger with an ISO 15118 vehicle), the configured phase count is adopted so
// the switch is not re-attempted on every update cycle (issue #29974).
func TestUpdatePhaseSwitchNotAvailable(t *testing.T) {
	clock := clock.NewMock()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	plainCharger := api.NewMockCharger(ctrl)
	phaseCharger := api.NewMockPhaseSwitcher(ctrl)

	plainCharger.EXPECT().Status().Return(api.StatusC, nil).AnyTimes()
	plainCharger.EXPECT().Enabled().Return(true, nil).AnyTimes()
	plainCharger.EXPECT().Enable(gomock.Any()).Return(nil).AnyTimes()
	plainCharger.EXPECT().MaxCurrent(gomock.Any()).Return(nil).AnyTimes()

	// charger cannot switch phases - and must only be asked once
	phaseCharger.EXPECT().Phases1p3p(3).Return(api.ErrNotAvailable).Times(1)

	lp := &Loadpoint{
		log:         util.NewLogger("foo"),
		bus:         evbus.New(),
		clock:       clock,
		chargeMeter: newChargeMeter(&Null{}),
		chargeRater: &Null{},
		chargeTimer: &Null{},
		progress:    NewProgress(0, 10),
		wakeUpTimer: NewTimer(),
		mode:        api.ModeNow,
		status:      api.StatusC,
		charger: struct {
			*api.MockCharger
			*api.MockPhaseSwitcher
		}{
			plainCharger,
			phaseCharger,
		},
	}
	currentController(lp).phasesConfigured = 3 // fixed 3p
	currentController(lp).minCurrent = minA
	currentController(lp).maxCurrent = maxA

	attachListeners(t, lp)

	// first cycle attempts the switch, gets api.ErrNotAvailable, adopts 3p
	lp.Update(0, 0, nil, nil, false, false, 0, nil, nil, nil)
	require.Equal(t, 3, lp.GetPhases(), "configured phases should be adopted")

	// second cycle must not attempt the switch again (Phases1p3p .Times(1))
	lp.Update(0, 0, nil, nil, false, false, 0, nil, nil, nil)
	require.Equal(t, 3, lp.GetPhases())
}

// TestUpdatePhaseSwitchWelcomeCharge verifies that a required phase switch in the
// connect cycle is followed by the welcome charge on the new phases (issue #34853).
func TestUpdatePhaseSwitchWelcomeCharge(t *testing.T) {
	clock := clock.NewMock()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	plainCharger := api.NewMockCharger(ctrl)
	phaseCharger := api.NewMockPhaseSwitcher(ctrl)

	plainCharger.EXPECT().Status().Return(api.StatusB, nil).AnyTimes()
	plainCharger.EXPECT().Enabled().Return(false, nil).AnyTimes()

	gomock.InOrder(
		phaseCharger.EXPECT().Phases1p3p(1).Return(nil),
		plainCharger.EXPECT().MaxCurrent(int64(minA)).Return(nil),
		plainCharger.EXPECT().Enable(true).Return(nil),
	)

	lp := &Loadpoint{
		log:         util.NewLogger("foo"),
		bus:         evbus.New(),
		clock:       clock,
		chargeMeter: newChargeMeter(&Null{}),
		chargeRater: &Null{},
		chargeTimer: &Null{},
		progress:    NewProgress(0, 10),
		wakeUpTimer: NewTimer(),
		mode:        api.ModePV,
		status:      api.StatusB,
		charger: struct {
			*api.MockCharger
			*api.MockPhaseSwitcher
		}{
			plainCharger,
			phaseCharger,
		},
		welcomeUntil: clock.Now().Add(welcomeChargeDuration),
	}
	currentController(lp).minCurrent = minA
	currentController(lp).maxCurrent = maxA
	currentController(lp).phasesConfigured = 1 // fixed 1p
	currentController(lp).phases = 3

	attachListeners(t, lp)

	lp.Update(0, 0, nil, nil, false, false, 0, nil, nil, nil)
	require.Equal(t, 1, lp.GetPhases())
}

func TestPvScalePhasesCircuitLimits(t *testing.T) {
	tc := []struct {
		desc           string
		phases         int
		sitePower      float64
		circuitCurrent float64 // ValidateCurrent cap, 0 = unlimited
		circuitPower   float64 // ValidatePower cap, 0 = unlimited
		expectedPhases int
	}{
		// 5520W available equals 24A on 1p, below the 32A loadpoint limit
		{desc: "no circuit limit", phases: 1, sitePower: -5520, expectedPhases: 0},
		{desc: "current limit below 1p target", phases: 1, sitePower: -5520, circuitCurrent: 20, expectedPhases: 3},
		{desc: "power limit below 3p minimum", phases: 1, sitePower: -5520, circuitCurrent: 16, circuitPower: 4000, expectedPhases: 0},
		{desc: "current limit below minimum", phases: 1, sitePower: -5520, circuitCurrent: 2, expectedPhases: 0},
		// 11040W available equals 16A on 3p, 4140W required for 3p minimum
		{desc: "3p, no circuit limit", phases: 3, sitePower: -11040, expectedPhases: 0},
		{desc: "3p, power limit below 3p minimum", phases: 3, sitePower: -11040, circuitPower: 3000, expectedPhases: 1},
	}

	for _, tc := range tc {
		t.Run(tc.desc, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			plainCharger := api.NewMockCharger(ctrl)
			plainCharger.EXPECT().Enabled().Return(true, nil).AnyTimes()
			plainCharger.EXPECT().Enable(gomock.Any()).Return(nil).AnyTimes()
			plainCharger.EXPECT().MaxCurrent(gomock.Any()).Return(nil).AnyTimes()

			phaseCharger := api.NewMockPhaseSwitcher(ctrl)
			phaseCharger.EXPECT().Phases1p3p(gomock.Any()).Return(nil).AnyTimes()

			vehicle := api.NewMockVehicle(ctrl)
			vehicle.EXPECT().Phases().Return(3).AnyTimes()
			vehicle.EXPECT().OnIdentified().Return(api.ActionConfig{}).AnyTimes()
			vehicle.EXPECT().Features().Return(nil).AnyTimes()

			circuit := api.NewMockCircuit(ctrl)
			circuit.EXPECT().ValidateCurrent(gomock.Any(), gomock.Any()).DoAndReturn(func(_, current float64) float64 {
				if tc.circuitCurrent == 0 {
					return current
				}
				return min(current, tc.circuitCurrent)
			}).AnyTimes()
			circuit.EXPECT().ValidatePower(gomock.Any(), gomock.Any()).DoAndReturn(func(_, power float64) float64 {
				if tc.circuitPower == 0 {
					return power
				}
				return min(power, tc.circuitPower)
			}).AnyTimes()

			lp := &Loadpoint{
				log:         util.NewLogger("foo"),
				bus:         evbus.New(),
				clock:       clock.NewMock(),
				chargeMeter: newChargeMeter(&Null{}),
				chargeRater: &Null{},
				chargeTimer: &Null{},
				progress:    NewProgress(0, 10),
				wakeUpTimer: NewTimer(),
				mode:        api.ModeNow,
				vehicle:     vehicle,
				status:      api.StatusC,
				circuit:     circuit,
				charger: struct {
					*api.MockCharger
					*api.MockPhaseSwitcher
				}{plainCharger, phaseCharger},
			}
			currentController(lp).minCurrent = 6
			currentController(lp).maxCurrent = 32
			currentController(lp).phases = tc.phases
			currentController(lp).measuredPhases = tc.phases
			currentController(lp).enabled = true
			currentController(lp).measuredPhases = tc.phases
			currentController(lp).minCurrent = 6
			currentController(lp).maxCurrent = 32
			currentController(lp).phases = tc.phases

			require.Equal(t, tc.expectedPhases, currentController(lp).pvScalePhases(tc.sitePower, currentController(lp).minCurrent, currentController(lp).maxCurrent, true))

			ctrl.Finish()
		})
	}
}

// a disabled charger keeps its phases and switches only once the enable timer elapses (#35165)
func TestPvEnablePhases(t *testing.T) {
	min1p := grid.CurrentToPower(minA, 1)
	min3p := grid.CurrentToPower(minA, 3)

	tc := []struct {
		desc      string
		phases    int
		sitePower float64
		current   float64
		toPhases  int
	}{
		{"3p, no surplus", 3, 500, 0, 3},
		{"3p, 1p surplus", 3, -min1p, minA, 1},
		{"3p, 3p surplus", 3, -min3p, minA, 3},
		{"1p, 1p surplus", 1, -min1p, minA, 1},
		{"1p, 3p surplus above 1p max", 1, -min3p, minA, 3},
	}

	for _, tc := range tc {
		t.Run(tc.desc, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			clck := clock.NewMock()

			charger := &struct {
				*api.MockCharger
				*api.MockPhaseSwitcher
			}{
				api.NewMockCharger(ctrl),
				api.NewMockPhaseSwitcher(ctrl),
			}

			lp := &Loadpoint{
				log:         util.NewLogger("foo"),
				clock:       clck,
				charger:     charger,
				site:        &mockSite{},
				wakeUpTimer: NewTimer(),
				Enable:      loadpoint.ThresholdConfig{Delay: time.Minute},
				solarShare:  1,
				status:      api.StatusB,
			}
			currentController(lp).minCurrent = minA
			currentController(lp).maxCurrent = maxA
			currentController(lp).phases = tc.phases

			// no switch while the enable timer runs
			require.Equal(t, 0.0, lp.pvMaxCurrent(tc.sitePower, 0, false, false))
			require.Equal(t, tc.phases, currentController(lp).phases)

			if tc.toPhases != tc.phases {
				charger.MockPhaseSwitcher.EXPECT().Phases1p3p(tc.toPhases).Return(nil)
			}

			clck.Add(time.Minute)
			require.Equal(t, tc.current, lp.pvMaxCurrent(tc.sitePower, 0, false, false))
			require.Equal(t, tc.toPhases, currentController(lp).phases)
		})
	}
}

func TestPvEnablePhasesSwitchFailed(t *testing.T) {
	ctrl := gomock.NewController(t)
	clck := clock.NewMock()

	charger := &struct {
		*api.MockCharger
		*api.MockPhaseSwitcher
	}{
		api.NewMockCharger(ctrl),
		api.NewMockPhaseSwitcher(ctrl),
	}

	lp := &Loadpoint{
		log:         util.NewLogger("foo"),
		clock:       clck,
		charger:     charger,
		site:        &mockSite{},
		wakeUpTimer: NewTimer(),
		Enable:      loadpoint.ThresholdConfig{Delay: time.Minute},
		solarShare:  1,
		status:      api.StatusB,
	}
	currentController(lp).minCurrent = minA
	currentController(lp).maxCurrent = maxA
	currentController(lp).phases = 3

	surplus := -grid.CurrentToPower(minA, 1)
	require.Equal(t, 0.0, lp.pvMaxCurrent(surplus, 0, false, false))

	// 3p min power would exceed the 1p surplus
	charger.MockPhaseSwitcher.EXPECT().Phases1p3p(1).Return(api.ErrNotAvailable)
	clck.Add(time.Minute)
	require.Equal(t, 0.0, lp.pvMaxCurrent(surplus, 0, false, false))
	require.Equal(t, 3, currentController(lp).phases)
}

// battery start budgets the 1p min power a disabled charger starts on
func TestPvEnablePhasesBatteryStart(t *testing.T) {
	ctrl := gomock.NewController(t)

	charger := &struct {
		*api.MockCharger
		*api.MockPhaseSwitcher
	}{
		api.NewMockCharger(ctrl),
		api.NewMockPhaseSwitcher(ctrl),
	}

	maxDischarge := 5000.0
	lp := &Loadpoint{
		log:         util.NewLogger("foo"),
		clock:       clock.NewMock(),
		charger:     charger,
		site:        &mockSite{maxDischargePower: &maxDischarge},
		wakeUpTimer: NewTimer(),
		solarShare:  1,
		status:      api.StatusB,
	}
	currentController(lp).minCurrent = minA
	currentController(lp).maxCurrent = maxA
	currentController(lp).phases = 3

	charger.MockPhaseSwitcher.EXPECT().Phases1p3p(1).Return(nil)
	require.Equal(t, minA, lp.pvMaxCurrent(0, 1000, false, true))
	require.Equal(t, 1, currentController(lp).phases)
}

// battery support does not start on phases it was not budgeted for
func TestPvEnablePhasesBatteryStartSwitchFailed(t *testing.T) {
	ctrl := gomock.NewController(t)

	charger := &struct {
		*api.MockCharger
		*api.MockPhaseSwitcher
	}{
		api.NewMockCharger(ctrl),
		api.NewMockPhaseSwitcher(ctrl),
	}

	maxDischarge := 5000.0
	lp := &Loadpoint{
		log:         util.NewLogger("foo"),
		clock:       clock.NewMock(),
		charger:     charger,
		site:        &mockSite{maxDischargePower: &maxDischarge},
		wakeUpTimer: NewTimer(),
		solarShare:  1,
		status:      api.StatusB,
	}
	currentController(lp).minCurrent = minA
	currentController(lp).maxCurrent = maxA
	currentController(lp).phases = 3

	charger.MockPhaseSwitcher.EXPECT().Phases1p3p(1).Return(api.ErrNotAvailable)
	require.Equal(t, 0.0, lp.pvMaxCurrent(0, 1000, false, true))
	require.Equal(t, 3, currentController(lp).phases)
}

// the enable timer stays elapsed until a previous switch has settled
func TestPvEnablePhasesSwitchSettling(t *testing.T) {
	ctrl := gomock.NewController(t)
	clck := clock.NewMock()

	charger := &struct {
		*api.MockCharger
		*api.MockPhaseSwitcher
	}{
		api.NewMockCharger(ctrl),
		api.NewMockPhaseSwitcher(ctrl),
	}

	lp := &Loadpoint{
		log:         util.NewLogger("foo"),
		clock:       clck,
		charger:     charger,
		site:        &mockSite{},
		wakeUpTimer: NewTimer(),
		Enable:      loadpoint.ThresholdConfig{Delay: 30 * time.Second},
		solarShare:  1,
		status:      api.StatusB,
	}
	currentController(lp).minCurrent = minA
	currentController(lp).maxCurrent = maxA
	currentController(lp).phases = 3
	currentController(lp).phasesSwitched = clck.Now()

	surplus := -grid.CurrentToPower(minA, 1)
	require.Equal(t, 0.0, lp.pvMaxCurrent(surplus, 0, false, false))

	clck.Add(30 * time.Second)
	require.Equal(t, 0.0, lp.pvMaxCurrent(surplus, 0, false, false), "switch not settled")
	require.Equal(t, 3, currentController(lp).phases)

	charger.MockPhaseSwitcher.EXPECT().Phases1p3p(1).Return(nil)
	clck.Add(31 * time.Second)
	require.Equal(t, minA, lp.pvMaxCurrent(surplus, 0, false, false), "enable timer must not restart")
	require.Equal(t, 1, currentController(lp).phases)
}
