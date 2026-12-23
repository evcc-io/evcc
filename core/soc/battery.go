package soc

import (
	"math"
	"time"

	"github.com/evcc-io/evcc/util"
)

// minBatteryPower is the power in W below which a battery idles and self-discharge distorts the measurement
const minBatteryPower = 100.0

// maxBatteryGap is the time between samples above which the energy in between is unknown, e.g. after failed reads.
// shortcut: a site interval above it never learns, derive it from the interval if that is needed
const maxBatteryGap = 5 * time.Minute

// DischargeEfficiency returns the discharge efficiency the gradient implies for the capacity in Wh and if it is plausible
func (g Gradient) DischargeEfficiency(capacity float64) (float64, bool) {
	if g.Soc <= 0 || g.Energy <= 0 {
		return 0, false
	}
	eff := g.PerSoc() * 100 / capacity
	return eff, eff >= minEfficiency && eff <= maxEfficiency
}

// BatteryLearner learns the energy per soc percent of a home battery, separately for charging and discharging
type BatteryLearner struct {
	log               *util.Logger
	charge, discharge GradientStore
	eta               float64 // efficiency per direction assumed until measurements outweigh it

	dir       float64   // 1 while charging, -1 while discharging, 0 while idle
	anchored  bool      // a soc change was observed to measure from
	anchorSoc float64   // soc at the anchor in %
	energy    float64   // energy since the anchor in Wh, metered at the battery
	prior     Gradient  // gradient the current measurement adds to
	prevSoc   float64   // soc at the last update in %
	prevTime  time.Time // time of the last update
}

// NewBatteryLearner creates a learner storing to the given charge and discharge stores, starting from eta
func NewBatteryLearner(log *util.Logger, charge, discharge GradientStore, eta float64) *BatteryLearner {
	return &BatteryLearner{log: log, charge: charge, discharge: discharge, eta: eta}
}

func (b *BatteryLearner) store() GradientStore {
	if b.dir > 0 {
		return b.charge
	}
	return b.discharge
}

// Update adds a battery measurement. Power is positive while discharging, capacity in Wh.
func (b *BatteryLearner) Update(now time.Time, power, soc, capacity float64) {
	dir := 0.0
	switch {
	case power <= -minBatteryPower:
		dir = 1
	case power >= minBatteryPower:
		dir = -1
	}

	dt := now.Sub(b.prevTime)
	prevSoc := b.prevSoc
	b.prevSoc, b.prevTime = soc, now

	// a direction change, idling or a gap like before the first sample starts over at the next soc change
	if dt > maxBatteryGap || dir == 0 || dir != b.dir {
		b.dir = dir
		b.anchored = false
		return
	}

	b.energy += math.Abs(power) * dt.Hours()

	if soc == prevSoc {
		return
	}

	// a soc change marks a step boundary, which is more precise than any sample inside a step
	if !b.anchored {
		b.anchored = true
		b.anchorSoc = soc
		b.energy = 0
		b.prior = b.store().Get()
		if b.prior.Soc <= 0 {
			perSoc := capacity / 100 / b.eta
			if dir < 0 {
				perSoc = capacity / 100 * b.eta
			}
			b.prior = Gradient{Energy: defaultSoc * perSoc, Soc: defaultSoc}
		}
		return
	}

	socDiff := dir * (soc - b.anchorSoc)
	if socDiff <= 0 || b.energy <= 0 {
		return
	}

	g := Gradient{Energy: b.energy, Soc: socDiff}
	eff, ok := g.Efficiency(capacity)
	if dir < 0 {
		eff, ok = g.DischargeEfficiency(capacity)
	}
	if !ok {
		b.log.DEBUG.Printf("ignoring battery gradient: %.1fWh (efficiency: %.0f%%)", g.PerSoc(), eff*100)
		return
	}

	// repeated calls within a segment replace the previous measurement
	if err := b.store().Set(b.prior.add(b.energy, socDiff)); err != nil {
		b.log.ERROR.Printf("battery gradient: %v", err)
	}
}
