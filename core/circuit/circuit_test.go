package circuit

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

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
		require.NoError(t, pc.Update(nil, nil))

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
		require.NoError(t, pc.Update(nil, nil))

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

	require.ErrorContains(t, pc.Update(nil, nil), "circuit powers")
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
		require.NoError(t, c.Update(nil, nil))

		cm.MockMeter.EXPECT().CurrentPower().Return(0.0, errors.New("offline")).AnyTimes()

		require.ErrorContains(t, c.Update(nil, nil), "circuit power")
		assert.Equal(t, 16.0, c.ValidateCurrent(0, 16), "within timeout")

		time.Sleep(2 * time.Minute)
		require.ErrorContains(t, c.Update(nil, nil), "circuit power")
		assert.Equal(t, 0.0, c.ValidateCurrent(0, 16), "beyond timeout")
	})
}

func TestCircuitSharedGridMeter(t *testing.T) {
	t.Run("root circuit reuses reading", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		gm := struct {
			*api.MockMeter
			*api.MockPhaseCurrents
		}{api.NewMockMeter(ctrl), api.NewMockPhaseCurrents(ctrl)}

		c, err := New(util.NewLogger("foo"), "main", 20, 5000, gm, time.Minute)
		require.NoError(t, err)

		// no expectations set on gm: any call fails the test
		grid := &api.MeterReading{
			Meter:    gm,
			Power:    1500,
			Currents: []float64{-2, 7, 3},
		}
		require.NoError(t, c.Update(nil, grid))
		assert.Equal(t, 1500.0, c.GetChargePower())
		assert.Equal(t, 7.0, c.GetMaxPhaseCurrent())
	})

	t.Run("child circuit reuses reading and sibling reads directly", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		gm := struct {
			*api.MockMeter
			*api.MockPhaseCurrents
		}{api.NewMockMeter(ctrl), api.NewMockPhaseCurrents(ctrl)}
		other := struct {
			*api.MockMeter
			*api.MockPhaseCurrents
		}{api.NewMockMeter(ctrl), api.NewMockPhaseCurrents(ctrl)}

		root, err := New(util.NewLogger("foo"), "root", 0, 0, nil, time.Minute)
		require.NoError(t, err)
		childGrid, err := New(util.NewLogger("foo"), "grid", 20, 5000, gm, time.Minute)
		require.NoError(t, err)
		childOther, err := New(util.NewLogger("foo"), "other", 20, 5000, other, time.Minute)
		require.NoError(t, err)
		require.NoError(t, childGrid.setParent(root))
		require.NoError(t, childOther.setParent(root))

		// gm has no expectations: must never be read
		other.MockMeter.EXPECT().CurrentPower().Return(500.0, nil).Times(1)
		other.MockPhaseCurrents.EXPECT().Currents().Return(2.0, 1.0, 0.0, nil).Times(1)

		grid := &api.MeterReading{
			Meter:    gm,
			Power:    1000,
			Currents: []float64{4, 5, 3},
		}
		require.NoError(t, root.Update(nil, grid))
		assert.Equal(t, 1000.0, childGrid.GetChargePower())
		assert.Equal(t, 5.0, childGrid.GetMaxPhaseCurrent())
		assert.Equal(t, 500.0, childOther.GetChargePower())
		assert.Equal(t, 2.0, childOther.GetMaxPhaseCurrent())
		assert.Equal(t, 1500.0, root.GetChargePower())
		assert.Equal(t, 7.0, root.GetMaxPhaseCurrent())
	})

	t.Run("timeout after failed power", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			gm := struct {
				*api.MockMeter
				*api.MockPhaseCurrents
			}{api.NewMockMeter(ctrl), api.NewMockPhaseCurrents(ctrl)}

			c, err := New(util.NewLogger("foo"), "circuit", 16, 4000, gm, time.Minute)
			require.NoError(t, err)

			// gm has no expectations: never read directly, even on error
			require.NoError(t, c.Update(nil, &api.MeterReading{
				Meter:    gm,
				Power:    1000,
				Currents: []float64{4, 4, 4},
			}))

			failed := &api.MeterReading{Meter: gm, Err: errors.New("offline")}
			require.ErrorContains(t, c.Update(nil, failed), "circuit power")
			assert.Equal(t, 12.0, c.ValidateCurrent(0, 16), "within timeout")
			assert.Equal(t, 3000.0, c.ValidatePower(0, 3000), "within timeout")

			time.Sleep(2 * time.Minute)
			require.ErrorContains(t, c.Update(nil, failed), "circuit power")
			assert.Equal(t, 0.0, c.ValidateCurrent(0, 16), "beyond timeout")
			assert.Equal(t, 0.0, c.ValidatePower(0, 3000), "beyond timeout")
		})
	})

	t.Run("timeout after failed currents", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			gm := struct {
				*api.MockMeter
				*api.MockPhaseCurrents
			}{api.NewMockMeter(ctrl), api.NewMockPhaseCurrents(ctrl)}

			c, err := New(util.NewLogger("foo"), "circuit", 16, 4000, gm, time.Minute)
			require.NoError(t, err)

			require.NoError(t, c.Update(nil, &api.MeterReading{
				Meter:    gm,
				Power:    1000,
				Currents: []float64{4, 4, 4},
			}))

			missingCurrents := &api.MeterReading{Meter: gm, Power: 1200}
			require.ErrorContains(t, c.Update(nil, missingCurrents), "circuit currents")
			assert.Equal(t, 1200.0, c.GetChargePower(), "power updated")
			assert.Equal(t, 12.0, c.ValidateCurrent(0, 16), "within timeout")

			time.Sleep(2 * time.Minute)
			require.ErrorContains(t, c.Update(nil, missingCurrents), "circuit currents")
			assert.Equal(t, 1200.0, c.GetChargePower(), "power still updated")
			assert.Equal(t, 0.0, c.ValidateCurrent(0, 16), "beyond timeout")
		})
	})

	t.Run("ErrNotAvailable triggers overload without reading meter", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			gm := api.NewMockMeter(ctrl)

			c, err := New(util.NewLogger("foo"), "circuit", 0, 4000, gm, time.Minute)
			require.NoError(t, err)

			require.NoError(t, c.Update(nil, &api.MeterReading{Meter: gm, Power: 1000}))

			time.Sleep(2 * time.Minute)
			require.ErrorContains(t, c.Update(nil, &api.MeterReading{Meter: gm, Err: api.ErrNotAvailable}), "circuit power")
			assert.Equal(t, 0.0, c.ValidatePower(0, 1000), "beyond timeout")
		})
	})
}
