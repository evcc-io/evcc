package circuit

import (
	"errors"
	"testing"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

type circuitTest struct {
	// current values for parent, circuit 1, circuit 2
	p, c1, c2 float64
	// old/new demand values and allowed result
	old, new, res float64
}

func circuitTests() []circuitTest {
	return []circuitTest{
		// no load
		{0, 0, 0, 0, 0, 0}, // =
		{0, 0, 0, 0, 1, 1}, // +
		{0, 0, 0, 0, 2, 1}, // +
		{0, 0, 0, 1, 1, 1}, // =

		// circuit 1 loaded
		{0, 1, 0, 0, 0, 0}, // =
		{0, 1, 0, 0, 1, 0}, // +
		{0, 1, 0, 0, 2, 0}, // +
		{0, 1, 0, 1, 1, 1}, // =
		{0, 1, 0, 2, 1, 1}, // -

		// circuit 1 overloaded
		{0, 2, 0, 0, 0, 0}, // =
		{0, 2, 0, 0, 1, 0}, // +
		{0, 2, 0, 1, 1, 0}, // =
		{0, 2, 0, 2, 2, 1}, // =
		{0, 2, 0, 2, 3, 1}, // +
		{0, 2, 0, 2, 1, 1}, // -

		{0, 1.1, 0, 2, 1, 1}, // -
		{0, 1.1, 0, 1, 0, 0}, // -

		// parent loaded
		{1, 0, 0, 0, 0, 0}, // =
		{1, 0, 0, 0, 1, 0}, // +
		{1, 0, 0, 0, 2, 0}, // +
		{1, 0, 0, 1, 1, 1}, // =
		{1, 0, 0, 2, 1, 1}, // -

		// parent overloaded
		{2, 0, 0, 0, 0, 0}, // =
		{2, 0, 0, 0, 1, 0}, // +
		{2, 0, 0, 1, 1, 0}, // =
		{2, 0, 0, 2, 2, 1}, // =
		{2, 0, 0, 2, 3, 1}, // +
		{2, 0, 0, 2, 1, 1}, // -

		{1.1, 0, 0, 2, 1, 1}, // -
		{1.1, 0, 0, 1, 0, 0}, // -

		// negative load
		{-1, -1, 0, 0, 2, 2}, // +
	}
}

func TestCircuitPower(t *testing.T) {
	log := util.NewLogger("foo")

	circ := func(t *testing.T, ctrl *gomock.Controller, maxP float64) (*Circuit, *api.MockMeter) {
		m := api.NewMockMeter(ctrl)
		c, err := New(log, "foo", 0, maxP, m, 0)
		require.NoError(t, err)
		return c, m
	}

	for _, tc := range circuitTests() {
		ctrl := gomock.NewController(t)

		pc, pm := circ(t, ctrl, 1)
		c1, cm1 := circ(t, ctrl, 1)
		c2, cm2 := circ(t, ctrl, 1)

		c1.setParent(pc)
		c2.setParent(pc)

		// update meters
		pm.EXPECT().CurrentPower().Return(tc.p, nil)
		cm1.EXPECT().CurrentPower().Return(tc.c1, nil)
		cm2.EXPECT().CurrentPower().Return(tc.c2, nil)
		require.NoError(t, pc.Update(nil))

		assert.Equal(t, tc.res, c1.ValidatePower(tc.old, tc.new), tc)

		ctrl.Finish()
	}
}

func TestCircuitCurrents(t *testing.T) {
	log := util.NewLogger("foo")

	type combined struct {
		*api.MockMeter
		*api.MockPhaseCurrents
	}
	circ := func(t *testing.T, ctrl *gomock.Controller, maxC float64) (*Circuit, combined) {
		m := combined{
			api.NewMockMeter(ctrl),
			api.NewMockPhaseCurrents(ctrl),
		}
		c, err := New(log, "foo", maxC, 0, m, 0)
		require.NoError(t, err)
		return c, m
	}

	for _, tc := range circuitTests() {
		ctrl := gomock.NewController(t)

		pc, pm := circ(t, ctrl, 1)
		c1, cm1 := circ(t, ctrl, 1)
		c2, cm2 := circ(t, ctrl, 1)

		c1.setParent(pc)
		c2.setParent(pc)

		// update meters
		pm.MockMeter.EXPECT().CurrentPower().AnyTimes().Return(0.0, nil)
		cm1.MockMeter.EXPECT().CurrentPower().AnyTimes().Return(0.0, nil)
		cm2.MockMeter.EXPECT().CurrentPower().AnyTimes().Return(0.0, nil)
		pm.MockPhaseCurrents.EXPECT().Currents().Return(tc.p, tc.p, tc.p, nil)
		cm1.MockPhaseCurrents.EXPECT().Currents().Return(tc.c1, tc.c1, tc.c1, nil)
		cm2.MockPhaseCurrents.EXPECT().Currents().Return(tc.c2, tc.c2, tc.c2, nil)
		require.NoError(t, pc.Update(nil))

		assert.Equal(t, tc.res, c1.ValidateCurrent(tc.old, tc.new), tc)

		ctrl.Finish()
	}
}

// TestHEMSConsumptionClamp verifies that ValidatePower clamps against the
// HEMS consumption limit when one is registered on the root circuit.
func TestHEMSConsumptionClamp(t *testing.T) {
	log := util.NewLogger("foo")

	for _, tc := range []struct {
		name      string
		maxPower  float64
		hemsLimit float64
		peakLimit float64
		request   float64
		want      float64
	}{
		{"no hems, no max", 0, 0, 0, 9000, 9000},
		{"no hems, max set", 5000, 0, 0, 9000, 5000},
		{"hems below max", 5000, 4200, 0, 9000, 4200},
		{"hems above max", 5000, 9000, 0, 9000, 5000},
		{"hems but no user max", 0, 4200, 0, 9000, 4200},
		{"peak below max", 5000, 0, 3000, 9000, 3000},
		{"peak above max", 5000, 0, 7000, 9000, 5000},
		{"peak but no user max", 0, 0, 3000, 9000, 3000},
		{"peak below hems", 5000, 4200, 3000, 9000, 3000},
		{"hems below peak", 5000, 4200, 4500, 9000, 4200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(log, "root", 0, tc.maxPower, nil, 0)
			require.NoError(t, err)

			if tc.hemsLimit > 0 {
				ctrl := gomock.NewController(t)
				hems := api.NewMockHEMS(ctrl)
				hems.EXPECT().MaxConsumptionPower().Return(&tc.hemsLimit).AnyTimes()
				c.hems = hems
			}
			if tc.peakLimit > 0 {
				ctrl := gomock.NewController(t)
				peak := api.NewMockConsumptionLimiter(ctrl)
				peak.EXPECT().MaxConsumptionPower().Return(&tc.peakLimit).AnyTimes()
				c.SetPeakLimiter(peak, nil)
			}

			assert.Equal(t, tc.want, c.ValidatePower(0, tc.request))
		})
	}
}

// TestCircuitSlotBudget verifies that the slot budget caps load management but not planning
func TestCircuitSlotBudget(t *testing.T) {
	c, err := New(util.NewLogger("foo"), "root", 0, 0, nil, 0)
	require.NoError(t, err)

	ctrl := gomock.NewController(t)
	peak := api.NewMockConsumptionLimiter(ctrl)
	peak.EXPECT().MaxConsumptionPower().Return(new(8000.0)).AnyTimes()
	slot := api.NewMockConsumptionLimiter(ctrl)
	slot.EXPECT().MaxConsumptionPower().Return(new(6000.0)).AnyTimes()
	c.SetPeakLimiter(peak, slot)

	assert.Equal(t, 8000.0, c.EffectiveMaxPower())
	assert.Equal(t, 6000.0, c.ValidatePower(0, 9000))
}

type failingPowers struct{}

func (failingPowers) Powers() (float64, float64, float64, error) {
	return 0, 0, 0, errors.New("powers failed")
}

// TestCircuitPowersFailure verifies that failing phase powers fall back to unsigned currents
// and that a failing child does not leave its parent stale
func TestCircuitPowersFailure(t *testing.T) {
	log := util.NewLogger("foo")
	ctrl := gomock.NewController(t)

	pm := api.NewMockMeter(ctrl)
	pc, err := New(log, "parent", 0, 0, pm, time.Minute)
	require.NoError(t, err)

	cm := struct {
		*api.MockMeter
		*api.MockPhaseCurrents
		failingPowers
	}{api.NewMockMeter(ctrl), api.NewMockPhaseCurrents(ctrl), failingPowers{}}
	c, err := New(log, "child", 16, 0, cm, time.Minute)
	require.NoError(t, err)
	c.setParent(pc)

	pm.EXPECT().CurrentPower().Return(1000.0, nil)
	cm.MockMeter.EXPECT().CurrentPower().Return(0.0, nil)
	cm.MockPhaseCurrents.EXPECT().Currents().Return(2.0, 5.0, 1.0, nil)

	require.ErrorContains(t, pc.Update(nil), "circuit powers")
	assert.Equal(t, 5.0, c.GetMaxPhaseCurrent(), "unsigned current")
	assert.Equal(t, 1000.0, pc.GetChargePower(), "parent updated")
}

func TestCircuitPowerFailureTimeout(t *testing.T) {
	ctrl := gomock.NewController(t)

	cm := struct {
		*api.MockMeter
		*api.MockPhaseCurrents
	}{api.NewMockMeter(ctrl), api.NewMockPhaseCurrents(ctrl)}
	c, err := New(util.NewLogger("foo"), "circuit", 16, 0, cm, time.Minute)
	require.NoError(t, err)

	cm.MockMeter.EXPECT().CurrentPower().Return(0.0, nil)
	cm.MockPhaseCurrents.EXPECT().Currents().Return(0.0, 0.0, 0.0, nil)
	require.NoError(t, c.Update(nil))

	cm.MockMeter.EXPECT().CurrentPower().Return(0.0, errors.New("offline")).AnyTimes()

	require.ErrorContains(t, c.Update(nil), "circuit power")
	assert.Equal(t, 16.0, c.ValidateCurrent(0, 16), "within timeout")

	c.currentReading.updated = time.Now().Add(-2 * time.Minute)
	require.ErrorContains(t, c.Update(nil), "circuit power")
	assert.Equal(t, 0.0, c.ValidateCurrent(0, 16), "beyond timeout")
}

type circuitLoad struct {
	circuit        api.Circuit
	power, current float64
	phases         int
}

func (l *circuitLoad) GetCircuit() api.Circuit     { return l.circuit }
func (l *circuitLoad) GetChargePower() float64     { return l.power }
func (l *circuitLoad) GetMaxPhaseCurrent() float64 { return l.current }
func (l *circuitLoad) ActivePhases() int           { return l.phases }

// TestCircuitMeterFailureEstimate verifies the load while the meter fails
func TestCircuitMeterFailureEstimate(t *testing.T) {
	type loads [2]float64 // A, 230 W/A

	for _, tc := range []struct {
		name     string
		reading  float64 // A, limit is 20A
		before   loads   // at the reading
		after    loads   // while the meter fails
		expected float64
	}{
		{"unchanged", 16, loads{10, 0}, loads{10, 0}, 16},
		{"unchanged overload", 24, loads{16, 0}, loads{16, 0}, 24},
		{"overload cleared", 24, loads{16, 0}, loads{12, 0}, 20},
		{"overload partly cleared", 24, loads{16, 0}, loads{14, 0}, 22},
		{"increase uses up headroom", 16, loads{10, 0}, loads{14, 0}, 20},
		{"increase by the other loadpoint", 16, loads{10, 0}, loads{10, 6}, 22},
		// the loadpoints may be on different phases
		{"decrease creates no headroom", 16, loads{16, 10}, loads{16, 0}, 16},
		{"decrease does not offset an increase", 16, loads{16, 10}, loads{20, 0}, 20},
		{"overload cleared without headroom", 24, loads{16, 10}, loads{16, 0}, 20},
		{"common decrease creates headroom", 16, loads{8, 8}, loads{6, 5}, 14},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			log := util.NewLogger("foo")

			m := struct {
				*api.MockMeter
				*api.MockPhaseCurrents
			}{api.NewMockMeter(ctrl), api.NewMockPhaseCurrents(ctrl)}

			c, err := New(log, "main", 20, 0, m, time.Minute)
			require.NoError(t, err)
			child, err := New(log, "child", 0, 0, nil, time.Minute)
			require.NoError(t, err)
			require.NoError(t, child.setParent(c))
			other, err := New(log, "other", 0, 0, nil, time.Minute)
			require.NoError(t, err)

			lp1, lp2 := &circuitLoad{circuit: c}, &circuitLoad{circuit: child}
			// not in the circuit
			lps := []api.CircuitLoad{lp1, lp2, &circuitLoad{other, 2300, 10, 1}, &circuitLoad{nil, 2300, 10, 1}}

			set := func(l loads) {
				lp1.power, lp1.current = 230*l[0], l[0]
				lp2.power, lp2.current = 230*l[1], l[1]
			}

			set(tc.before)
			m.MockMeter.EXPECT().CurrentPower().Return(5000.0, nil)
			m.MockPhaseCurrents.EXPECT().Currents().Return(tc.reading, 0.0, 0.0, nil)
			require.NoError(t, c.Update(lps))

			set(tc.after)
			m.MockMeter.EXPECT().CurrentPower().Return(0.0, backoff.Permanent(errors.New("offline"))).AnyTimes()

			// does not drift
			for range 3 {
				require.Error(t, c.Update(lps))
				assert.InDelta(t, tc.expected, c.GetMaxPhaseCurrent(), 1e-6)
				assert.InDelta(t, 5000+230*(tc.after[0]+tc.after[1]-tc.before[0]-tc.before[1]), c.GetChargePower(), 1e-6)
			}
		})
	}
}

// TestCircuitMeterFailureReservedOffer verifies that an offer which is not drawn does not count as decrease
func TestCircuitMeterFailureReservedOffer(t *testing.T) {
	ctrl := gomock.NewController(t)

	m := struct {
		*api.MockMeter
		*api.MockPhaseCurrents
	}{api.NewMockMeter(ctrl), api.NewMockPhaseCurrents(ctrl)}
	c, err := New(util.NewLogger("foo"), "main", 20, 0, m, time.Minute)
	require.NoError(t, err)

	lp := &circuitLoad{circuit: c, current: 10}
	m.MockMeter.EXPECT().CurrentPower().Return(0.0, nil)
	m.MockPhaseCurrents.EXPECT().Currents().Return(16.0, 0.0, 0.0, nil)
	require.NoError(t, c.Update([]api.CircuitLoad{lp}))

	lp.current = 0
	m.MockMeter.EXPECT().CurrentPower().Return(0.0, backoff.Permanent(errors.New("offline")))
	require.Error(t, c.Update([]api.CircuitLoad{lp}))
	assert.Equal(t, 16.0, c.GetMaxPhaseCurrent())
}

// TestCircuitMeterFailurePhaseSwitch verifies that a lower current on more phases does not count as decrease
func TestCircuitMeterFailurePhaseSwitch(t *testing.T) {
	for _, tc := range []struct {
		name           string
		power, current float64
		phases         int
		expected       float64
	}{
		{"same phases", 1380, 6, 1, 10},
		{"more phases", 4140, 6, 3, 20},
		{"more phases, not charging yet", 0, 6, 3, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			m := struct {
				*api.MockMeter
				*api.MockPhaseCurrents
			}{api.NewMockMeter(ctrl), api.NewMockPhaseCurrents(ctrl)}
			c, err := New(util.NewLogger("foo"), "main", 20, 0, m, time.Minute)
			require.NoError(t, err)

			lp := &circuitLoad{circuit: c, power: 3680, current: 16, phases: 1}
			m.MockMeter.EXPECT().CurrentPower().Return(8280.0, nil)
			m.MockPhaseCurrents.EXPECT().Currents().Return(16.0, 20.0, 0.0, nil)
			require.NoError(t, c.Update([]api.CircuitLoad{lp}))

			lp.power, lp.current, lp.phases = tc.power, tc.current, tc.phases
			m.MockMeter.EXPECT().CurrentPower().Return(0.0, backoff.Permanent(errors.New("offline")))
			require.Error(t, c.Update([]api.CircuitLoad{lp}))
			assert.Equal(t, tc.expected, c.GetMaxPhaseCurrent())
		})
	}
}
