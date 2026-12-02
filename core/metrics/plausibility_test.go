package metrics

import (
	"math"
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSmoother(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		carry                       float64
		metered, integrated, lo, hi float64
		expected, expectedCarry     float64
	}{
		{"within band", 0, 0.5, 0.5, 0.5, 0.5, 0.5, 0},
		{"fluctuating power", 0, 0.3, 0.3, 0, 1, 0.3, 0},
		{"coarse step missing", 0, 0, 0.5, 0.5, 0.5, 0.44, -0.44},
		{"coarse step catches up", -0.44, 1, 0.5, 0.5, 0.5, 0.56, 0},
		{"jump replaced by power", 0, 1000, 0.5, 0.5, 0.5, 0.5, 0},
		{"coarse step at low power is no jump", 0, 1, 0.05, 0.05, 0.05, 0.065, 0.935},
		{"carry beyond limit is flushed", 1.9, 0.5, 0, 0, 0, 2.4, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := smoother{carry: tc.carry}
			assert.InDelta(t, tc.expected, s.apply("test", tc.metered, tc.integrated, tc.lo, tc.hi, true), 1e-9)
			assert.InDelta(t, tc.expectedCarry, s.carry, 1e-9)
		})
	}
}

func TestCollectorSmoothsCoarseMeter(t *testing.T) {
	clock := clock.NewMock()

	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, SetupSchema())

	col, err := NewCollector(PV, "pv", "", WithClock(clock))
	require.NoError(t, err)

	// constant 2kW on a meter with 1kWh resolution
	const power = 2000.0
	total := func() *float64 {
		return new(math.Floor(power * clock.Now().Sub(time.Unix(0, 0)).Hours() / 1e3))
	}

	for range 2 * 60 * 2 {
		require.NoError(t, col.AddEnergy(total(), nil, power))
		clock.Add(30 * time.Second)
	}

	var slots []meter
	require.NoError(t, db.Instance.Where("meter = ?", col.entity.Id).Order("ts").Find(&slots).Error)
	require.Len(t, slots, 7)

	var sum float64
	for _, s := range slots {
		assert.InDelta(t, 0.5, s.Energy, 0.07, "slot %d", s.Timestamp)
		sum += s.Energy
	}

	// the metered total survives the smoothing
	assert.InDelta(t, 3.0, sum+col.energySmoother.carry, 1e-9)
}

func TestSmootherFlushKeepsDebt(t *testing.T) {
	s := smoother{carry: -1}
	assert.Equal(t, 0.0, s.flush(0.3))
	assert.InDelta(t, -0.7, s.carry, 1e-9)
	assert.InDelta(t, 0.3, s.flush(1), 1e-9)
	assert.Equal(t, 0.0, s.carry)
}

func TestAccumulatorGap(t *testing.T) {
	clock := clock.NewMock()

	t.Run("restored reading", func(t *testing.T) {
		a := NewAccumulator(WithClock(clock))
		a.Restore(AccumulatorState{EnergyMeter: new(10.0)})
		a.setPower(2000)
		a.SetEnergyMeterTotal(16)
		assert.True(t, a.energyGap)
	})

	t.Run("failed reads", func(t *testing.T) {
		a := NewAccumulator(WithClock(clock))
		a.setPower(2000)
		a.SetEnergyMeterTotal(10)
		clock.Add(time.Hour)
		a.setPower(2000)
		a.resetSlot()

		clock.Add(time.Minute)
		a.setPower(2000)
		a.SetEnergyMeterTotal(12)
		assert.True(t, a.energyGap)
	})

	t.Run("continuous reads", func(t *testing.T) {
		a := NewAccumulator(WithClock(clock))
		a.setPower(2000)
		a.SetEnergyMeterTotal(10)
		a.resetSlot()

		clock.Add(time.Minute)
		a.setPower(2000)
		a.SetEnergyMeterTotal(11)
		assert.False(t, a.energyGap)
	})

	t.Run("failed power is not sampled", func(t *testing.T) {
		a := NewAccumulator(WithClock(clock))
		a.setPower(math.NaN())
		assert.False(t, a.power.valid)
	})
}

func TestCollectorBridgesMissingReadings(t *testing.T) {
	clock := clock.NewMock()

	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, SetupSchema())

	col, err := NewCollector(PV, "pv", "", WithClock(clock))
	require.NoError(t, err)

	// constant 2kW, energy reads fail during the second half hour
	const power = 2000.0
	for i := range 2 * 60 * 2 {
		total := new(power * clock.Now().Sub(time.Unix(0, 0)).Hours() / 1e3)
		if i >= 60 && i < 120 {
			total = nil
		}
		require.NoError(t, col.AddEnergy(total, nil, power))
		clock.Add(30 * time.Second)
	}

	var slots []meter
	require.NoError(t, db.Instance.Where("meter = ?", col.entity.Id).Order("ts").Find(&slots).Error)
	require.Len(t, slots, 7)

	var sum float64
	for _, s := range slots {
		assert.InDelta(t, 0.5, s.Energy, 0.02, "slot %d", s.Timestamp)
		sum += s.Energy
	}

	// the metered total survives the substitution
	assert.InDelta(t, 3.5, sum+col.energySmoother.carry, 1e-9)
}

func TestSmootherUncapped(t *testing.T) {
	// net power does not bound a directional counter, hi only detects jumps
	var s smoother
	assert.InDelta(t, 1.0, s.apply("test", 1, 0.5, 0.5, 0.5, false), 1e-9)
	assert.Equal(t, 0.0, s.carry)
	assert.InDelta(t, 0.5, s.apply("test", 1000, 0.5, 0.5, 0.5, false), 1e-9)
}

func TestAccumulatorPowerFailed(t *testing.T) {
	clock := clock.NewMock()
	a := NewAccumulator(WithClock(clock))
	a.setPower(2000)
	clock.Add(time.Hour)
	a.setPower(math.NaN())
	assert.True(t, a.powerFailed)

	a.resetSlot()
	clock.Add(time.Minute)
	a.setPower(2000)
	assert.False(t, a.powerFailed)
	assert.Equal(t, 0.0, a.powerEnergy, "outage is not integrated")
}

func TestCollectorSettlesCarryAtDayEnd(t *testing.T) {
	clock := clock.NewMock()
	clock.Set(time.Date(2026, 1, 1, 23, 0, 0, 0, time.Local))

	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, SetupSchema())

	col, err := NewCollector(PV, "pv", "", WithClock(clock))
	require.NoError(t, err)

	// 2kW, the meter catches up 1kWh more than the band allows right before midnight
	const power = 2000.0
	start := clock.Now()
	for range 2 * 60 * 2 {
		h := clock.Now().Sub(start).Hours()
		total := power * h / 1e3
		if h >= 0.99 {
			total++
		}
		require.NoError(t, col.AddEnergy(new(total), nil, power))
		clock.Add(30 * time.Second)
	}

	midnight := time.Date(2026, 1, 2, 0, 0, 0, 0, time.Local)
	var day float64
	require.NoError(t, db.Instance.Model(&meter{}).Where("meter = ? AND ts < ?", col.entity.Id, midnight.Unix()).Select("COALESCE(SUM(energy), 0)").Scan(&day).Error)
	assert.InDelta(t, 3.0, day, 1e-9, "day total matches the meter")
}
