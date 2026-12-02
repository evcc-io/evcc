package metrics

import (
	"bytes"
	"fmt"
	"math"
	"time"

	"github.com/benbjohnson/clock"
)

type Accumulator struct {
	clock             clock.Clock
	updated           time.Time
	energyMeter       meterTotal
	returnEnergyMeter meterTotal
	Energy            float64  `json:"energy"`       // kWh
	ReturnEnergy      float64  `json:"returnEnergy"` // kWh
	SocTemp           *float64 `json:"socTemp,omitempty"`

	// sampled power of the slot, independent of how energy is metered
	power             powerRange
	powerEnergy       float64 // kWh
	powerReturnEnergy float64 // kWh
	sampled           time.Time
	covered           time.Time // power samples of the slot span the time since
	energyGap         bool      // a meter delta reaches back before covered
	returnEnergyGap   bool
	energyRead        bool // the meter reported during the slot
	returnEnergyRead  bool
	powerFailed       bool // samples are missing, so the range does not bound the slot
}

// meterTotal tracks a cumulative meter reading in kWh. A lower reading is ignored
// as a dropout until a second, increasing lower reading confirms the counter reset.
type meterTotal struct {
	last, reset *float64
	at          time.Time // of last, zero when restored
}

// add returns the increase over the last reading and the time of that reading, and advances it
func (t *meterTotal) add(v float64, now time.Time) (float64, time.Time) {
	switch {
	case t.last == nil:
		t.last, t.at = &v, now
	case v >= *t.last:
		delta, since := v-*t.last, t.at
		t.last, t.reset, t.at = &v, nil, now
		return delta, since
	case t.reset != nil && v > *t.reset:
		t.last, t.reset, t.at = &v, nil, now
	default:
		t.reset = &v
	}
	return 0, time.Time{}
}

// gap reports whether a delta reaches back before the given time, or to a restored reading.
func gap(delta float64, since, covered time.Time) bool {
	return delta > 0 && (since.IsZero() || since.Before(covered))
}

// AccumulatorState is the resumable meter-reading checkpoint of an Accumulator.
type AccumulatorState struct {
	EnergyMeter       *float64 // kWh, last absolute reading
	ReturnEnergyMeter *float64 // kWh, last absolute reading
}

// Snapshot returns the current meter readings for persistence.
func (m *Accumulator) Snapshot() AccumulatorState {
	return AccumulatorState{EnergyMeter: m.energyMeter.last, ReturnEnergyMeter: m.returnEnergyMeter.last}
}

// Restore seeds the meter readings so the first delta covers the downtime.
func (m *Accumulator) Restore(s AccumulatorState) {
	m.energyMeter = meterTotal{last: s.EnergyMeter}
	m.returnEnergyMeter = meterTotal{last: s.ReturnEnergyMeter}
}

// CompleteFor reports whether the state can seed a collector of the given group.
// Bidirectional groups need both readings for a complete restore.
func (s AccumulatorState) CompleteFor(group string) bool {
	if group == Battery || group == Grid {
		return s.EnergyMeter != nil && s.ReturnEnergyMeter != nil
	}
	return s.EnergyMeter != nil || s.ReturnEnergyMeter != nil
}

// setSocTemp keeps the first reading per slot.
func (m *Accumulator) setSocTemp(value float64) {
	if m.SocTemp == nil {
		m.SocTemp = &value
	}
}

// setPower samples the power in W for the slot's plausibility bounds.
func (m *Accumulator) setPower(v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		// break the integration, the outage must not count as sampled power
		m.powerFailed, m.sampled = true, time.Time{}
		return
	}

	now := m.clock.Now()
	if !m.sampled.IsZero() {
		if e := v * now.Sub(m.sampled).Hours() / 1e3; e >= 0 {
			m.powerEnergy += e
		} else {
			m.powerReturnEnergy -= e
		}
	}

	if m.covered.IsZero() {
		m.covered = now
	}
	m.sampled = now
	m.power.add(v)
}

// resetSlot clears the per-slot values, keeping the meter readings.
func (m *Accumulator) resetSlot() {
	m.Energy, m.ReturnEnergy, m.SocTemp = 0, 0, nil
	m.power, m.powerEnergy, m.powerReturnEnergy = powerRange{}, 0, 0
	m.covered, m.energyGap, m.returnEnergyGap = m.sampled, false, false
	m.energyRead, m.returnEnergyRead = false, false
	m.powerFailed = false
}

func WithClock(clock clock.Clock) func(*Accumulator) {
	return func(m *Accumulator) {
		m.clock = clock
	}
}

func NewAccumulator(opt ...func(*Accumulator)) *Accumulator {
	m := &Accumulator{clock: clock.New()}
	for _, o := range opt {
		o(m)
	}
	return m
}

func (m *Accumulator) String() string {
	b := new(bytes.Buffer)
	fmt.Fprintf(b, "Accumulated: %.3fkWh energy, %.3fkWh return energy, updated: %v", m.Energy, m.ReturnEnergy, m.updated.Truncate(time.Second))
	if m.energyMeter.last != nil || m.returnEnergyMeter.last != nil {
		fmt.Fprintf(b, " energy total:")
		if m.energyMeter.last != nil {
			fmt.Fprintf(b, " %.3fkWh", *m.energyMeter.last)
		}
		if m.returnEnergyMeter.last != nil {
			fmt.Fprintf(b, " %.3fkWh return energy", *m.returnEnergyMeter.last)
		}
	}
	return b.String()
}

// SetEnergyMeterTotal adds the difference to the last total meter value in kWh
func (m *Accumulator) SetEnergyMeterTotal(v float64) {
	m.updated = m.clock.Now()
	m.energyRead = true
	delta, since := m.energyMeter.add(v, m.updated)
	m.Energy += delta
	m.energyGap = m.energyGap || gap(delta, since, m.covered)
}

// SetReturnEnergyMeterTotal adds the difference to the last total meter value in kWh
func (m *Accumulator) SetReturnEnergyMeterTotal(v float64) {
	m.updated = m.clock.Now()
	m.returnEnergyRead = true
	delta, since := m.returnEnergyMeter.add(v, m.updated)
	m.ReturnEnergy += delta
	m.returnEnergyGap = m.returnEnergyGap || gap(delta, since, m.covered)
}

// AddEnergy adds the given energy in kWh to the energy total
func (m *Accumulator) AddEnergy(v float64) {
	defer func() { m.updated = m.clock.Now() }()

	if m.updated.IsZero() {
		return
	}

	m.Energy += v
}

// AddReturnEnergy adds the given energy in kWh to the return energy total
func (m *Accumulator) AddReturnEnergy(v float64) {
	defer func() { m.updated = m.clock.Now() }()

	if m.updated.IsZero() {
		return
	}

	m.ReturnEnergy += v
}

// AddPower adds the given power in W, calculating the energy based on the time since the last update
func (m *Accumulator) AddPower(v float64) {
	since := v * m.clock.Since(m.updated).Hours() / 1e3
	if v >= 0 {
		m.AddEnergy(since)
	} else {
		m.AddReturnEnergy(-since)
	}
}
