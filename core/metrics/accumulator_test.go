package metrics

import (
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/jinzhu/now"
	"github.com/stretchr/testify/assert"
)

func TestMeterEnergyMeterTotal(t *testing.T) {
	clock := clock.NewMock()
	clock.Set(now.BeginningOfDay())

	me := &Accumulator{clock: clock}

	me.SetEnergyMeterTotal(10)
	assert.Equal(t, 0.0, me.Energy)
	clock.Add(time.Minute)
	me.SetEnergyMeterTotal(11)
	assert.Equal(t, 1.0, me.Energy)
	clock.Add(time.Minute)
	me.SetEnergyMeterTotal(11)
	assert.Equal(t, 1.0, me.Energy)
}

func TestMeterEnergyMeterTotalSpike(t *testing.T) {
	clock := clock.NewMock()
	me := &Accumulator{clock: clock}

	read := func(v float64) {
		clock.Add(30 * time.Second)
		me.SetEnergyMeterTotal(v)
	}

	// an implausible jump (u32 overflow in Wh) is ignored
	read(3060)
	read(4294967.295)
	assert.Equal(t, 0.0, me.Energy)
	read(3061)
	assert.Equal(t, 1.0, me.Energy)

	// a confirmed jump rebases the counter without adding energy
	read(500000)
	read(500001)
	assert.Equal(t, 1.0, me.Energy)
	read(500002)
	assert.Equal(t, 2.0, me.Energy)

	// a restored reading covers the downtime without bound
	me.Restore(AccumulatorState{EnergyMeter: new(1000000.0)})
	read(1000500)
	assert.Equal(t, 502.0, me.Energy)
}

func TestMeterEnergyMeterTotalRatedPower(t *testing.T) {
	clock := clock.NewMock()
	me := NewAccumulator(WithClock(clock), WithMaxPower(6000))

	read := func(v float64) {
		clock.Add(30 * time.Second)
		me.SetEnergyMeterTotal(v)
	}

	// 6 kW over 30s allows 0.05 kWh, plus the counter slack
	read(100)
	read(100.1)
	assert.InDelta(t, 0.1, me.Energy, 1e-9)

	// a jump a 10 MW bound would still accept is ignored
	read(103)
	assert.InDelta(t, 0.1, me.Energy, 1e-9)
	read(100.2)
	assert.InDelta(t, 0.2, me.Energy, 1e-9)
}

func TestMeterEnergyMeterTotalDropout(t *testing.T) {
	clock := clock.NewMock()
	me := &Accumulator{clock: clock}

	read := func(v float64) {
		clock.Add(time.Minute)
		me.SetEnergyMeterTotal(v)
	}

	// transient lower reading must not rebase the baseline (#33820)
	read(20658)
	read(11179)
	read(20659)
	assert.Equal(t, 1.0, me.Energy)

	// a repeated lower reading that does not increase is still not accepted
	read(5)
	read(5)
	read(20660)
	assert.Equal(t, 2.0, me.Energy)

	// an increasing lower reading confirms a counter reset without adding energy
	read(5)
	read(6)
	assert.Equal(t, 2.0, me.Energy)
	read(8)
	assert.Equal(t, 4.0, me.Energy)
}

func TestMeterEnergyAddPower(t *testing.T) {
	clock := clock.NewMock()
	clock.Set(now.BeginningOfDay())

	me := &Accumulator{clock: clock}

	clock.Add(60 * time.Minute)
	me.AddPower(1e3)
	assert.Equal(t, 0.0, me.Energy)

	clock.Add(60 * time.Minute)
	me.AddPower(1e3)
	assert.Equal(t, 1.0, me.Energy)

	clock.Add(30 * time.Minute)
	me.AddPower(1e3)
	assert.Equal(t, 1.5, me.Energy)
}
