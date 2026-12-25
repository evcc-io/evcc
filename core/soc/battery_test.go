package soc

import (
	"testing"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
)

func TestBatteryLearner(t *testing.T) {
	const capacity = 10000.0 // Wh, 100 Wh per soc percent stored

	charge, discharge := new(gradientStore), new(gradientStore)
	b := NewBatteryLearner(util.NewLogger("foo"), "bat", charge, discharge, 0.9)

	now := time.Now()
	// runs 3 minutes per step at the given power: 20 kW stores 10%
	run := func(power float64, socs ...float64) {
		for _, soc := range socs {
			b.Update(now, power, soc, capacity)
			now = now.Add(3 * time.Minute)
		}
	}

	// charging 1 kWh per step, the soc rises 9% per kWh: 111 Wh/%, anchored at the first soc change
	run(-20000, 50, 50, 59, 68, 77)
	assert.Zero(t, discharge.Gradient)
	assert.Equal(t, 10.0+18, charge.Soc)
	assert.InDelta(t, (10*100/0.9+2000)/28, charge.PerSoc(), 1e-9)

	// discharging 1 kWh per step, the soc falls 11.1% per kWh: 90 Wh/%
	run(20000, 77, 77, 65.9, 54.8, 43.7)
	assert.InDelta(t, 10.0+22.2, discharge.Soc, 1e-9)
	eff, ok := discharge.DischargeEfficiency(capacity)
	assert.True(t, ok)
	assert.InDelta(t, (10*90+2000)/32.2*100/capacity, eff, 1e-9)

	// idling self-discharge is not measured and restarts the measurement
	before := *discharge
	run(50, 43.7, 43, 42)
	assert.Equal(t, before, *discharge)

	// a gap in the samples is not measured and restarts the measurement: 2 kWh for 18% would be plausible
	run(-20000, 42, 42, 51, 60)
	before = *charge
	now = now.Add(time.Hour)
	run(-1000, 69)
	assert.Equal(t, before, *charge)

	// implausible measurements are not learned: 1 kWh for 1% is 10% efficiency
	run(-20000, 42, 42, 43, 44)
	assert.Equal(t, before, *charge)

	// an implausible stored gradient is not built upon: the default counts as 10%
	*charge = gradientStore{Gradient{Energy: 100000, Soc: 100}}
	run(0, 44)
	run(-20000, 44, 44, 53, 62)
	assert.Equal(t, 10.0+9, charge.Soc)
}
