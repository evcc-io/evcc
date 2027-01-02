package circuit

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/grid"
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

		assert.Equal(t, tc.res, c1.ValidatePower(0, tc.old, tc.new), tc)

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

		assert.Equal(t, tc.res, c1.ValidateCurrent(0, tc.old, tc.new), tc)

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

			assert.Equal(t, tc.want, c.ValidatePower(0, 0, tc.request))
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
	assert.Equal(t, 6000.0, c.ValidatePower(0, 0, 9000))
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
	synctest.Test(t, func(t *testing.T) {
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
		assert.Equal(t, 16.0, c.ValidateCurrent(0, 0, 16), "within timeout")

		time.Sleep(2 * time.Minute)
		require.ErrorContains(t, c.Update(nil), "circuit power")
		assert.Equal(t, 0.0, c.ValidateCurrent(0, 0, 16), "beyond timeout")
	})
}

type demandLoad struct{ power, current float64 }

func (l *demandLoad) GetChargePower() float64     { return l.power }
func (l *demandLoad) GetMaxPhaseCurrent() float64 { return l.current }

// TestCircuitDemand verifies that a denied request is reserved against lower ranked loads only
func TestCircuitDemand(t *testing.T) {
	log := util.NewLogger("foo")

	root, err := New(log, "root", 0, 10000, nil, 0)
	require.NoError(t, err)
	child, err := New(log, "child", 0, 0, nil, 0)
	require.NoError(t, err)
	require.NoError(t, child.setParent(root))
	root.power = 8000

	child.SetDemand(&demandLoad{power: 5000}, api.CircuitDemand{Rank: 4, Phases: 3})

	high := new(demandLoad)
	child.SetDemand(high, api.CircuitDemand{Rank: 5, Phases: 3, Request: 3000})

	assert.Equal(t, 0.0, child.ValidatePower(4, 0, 2000), "lower rank sheds the demand")
	assert.Equal(t, 2000.0, child.ValidatePower(5, 0, 2000), "equal rank is first come")
	assert.Equal(t, 2000.0, child.ValidatePower(6, 0, 2000), "higher rank ignores it")
	assert.Equal(t, 7000.0, root.ValidatePower(4, 8000, 9000), "lower rank is capped below its draw")

	child.SetDemand(high, api.CircuitDemand{})
	assert.Equal(t, 2000.0, child.ValidatePower(4, 0, 2000), "cleared")
}

// TestCircuitDemandCappingCircuit verifies that a denied request is reserved on the circuit that caps only,
// while a grant is reserved on every circuit
func TestCircuitDemandCappingCircuit(t *testing.T) {
	log := util.NewLogger("foo")

	root, err := New(log, "root", 0, 10000, nil, 0)
	require.NoError(t, err)
	child, err := New(log, "child", 0, 4000, nil, 0)
	require.NoError(t, err)
	require.NoError(t, child.setParent(root))
	sibling, err := New(log, "sibling", 0, 0, nil, 0)
	require.NoError(t, err)
	require.NoError(t, sibling.setParent(root))

	root.power = 6000
	child.power = 3000

	child.SetDemand(&demandLoad{power: 3000}, api.CircuitDemand{Rank: 4, Phases: 3})

	// the child has 1000W left, the root 4000W
	child.SetDemand(new(demandLoad), api.CircuitDemand{Rank: 5, Phases: 3, Request: 3000})

	assert.Equal(t, 1000.0, child.ValidatePower(4, 3000, 3000), "load on the capping circuit sheds")
	assert.Equal(t, 4000.0, sibling.ValidatePower(4, 0, 4000), "load on the sibling circuit keeps the root headroom")

	// granted 3000W of the root's 4000W, not drawn yet
	sibling.SetDemand(new(demandLoad), api.CircuitDemand{Rank: 5, Phases: 3, Grant: 3000})

	assert.Equal(t, 1000.0, sibling.ValidatePower(4, 0, 4000), "lower rank leaves the grant")
	assert.Equal(t, 4000.0, sibling.ValidatePower(5, 0, 4000), "equal rank is first come")
}

// TestCircuitDemandReleasedWhenDrawn verifies that a grant shrinks as the load draws it
func TestCircuitDemandReleasedWhenDrawn(t *testing.T) {
	c, err := New(util.NewLogger("foo"), "root", 32, 10000, nil, 0)
	require.NoError(t, err)

	load := new(demandLoad)
	c.SetDemand(load, api.CircuitDemand{Rank: 5, Phases: 1, Grant: grid.CurrentToPower(12, 1)})

	load.power, load.current = grid.CurrentToPower(8, 1), 8
	power, current := c.Reserved(4)
	assert.InDelta(t, grid.CurrentToPower(4, 1), power, 1e-6)
	assert.InDelta(t, 4.0, current, 1e-6)

	load.power, load.current = 5000, 16
	power, current = c.Reserved(4)
	assert.Zero(t, power)
	assert.Zero(t, current)
}

// TestCircuitDemandUnsatisfiable verifies that nothing is reserved if lower ranked loads cannot free
// the min power, and that a parent reserves no more than the child passes on
func TestCircuitDemandUnsatisfiable(t *testing.T) {
	log := util.NewLogger("foo")

	root, err := New(log, "root", 0, 10000, nil, 0)
	require.NoError(t, err)
	child, err := New(log, "child", 0, 4000, nil, 0)
	require.NoError(t, err)
	require.NoError(t, child.setParent(root))

	root.power = 10000
	child.power = 2000

	low := &demandLoad{power: 2000}
	child.SetDemand(low, api.CircuitDemand{Rank: 4, Phases: 3})

	// shedding frees 4000W on the child
	high := new(demandLoad)
	child.SetDemand(high, api.CircuitDemand{Rank: 5, Phases: 3, Request: 6000, Min: 5000})
	power, _ := root.Reserved(4)
	assert.Zero(t, power, "below min power")

	child.SetDemand(low, api.CircuitDemand{Rank: 4, Phases: 3, Keep: 1500})
	child.SetDemand(high, api.CircuitDemand{Rank: 5, Phases: 3, Request: 6000, Min: 3000})
	power, _ = child.Reserved(4)
	assert.Zero(t, power, "lower rank keeps its share")

	child.SetDemand(low, api.CircuitDemand{Rank: 4, Phases: 3})
	child.SetDemand(high, api.CircuitDemand{Rank: 5, Phases: 3, Request: 6000, Min: 3000})
	power, _ = child.Reserved(4)
	assert.Equal(t, 4000.0, power, "child reserves what it can pass on")
	power, _ = root.Reserved(4)
	assert.Zero(t, power, "the root cannot free the min power")

	root.power = 8000
	child.SetDemand(high, api.CircuitDemand{Rank: 5, Phases: 3, Request: 6000, Min: 3000})
	power, _ = root.Reserved(4)
	assert.Equal(t, 4000.0, power, "root reserves what the child passes on")
}
