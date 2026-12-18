package metrics

import (
	"bytes"
	"fmt"
	"time"

	"github.com/benbjohnson/clock"
)

type Accumulator struct {
	clock             clock.Clock
	updated           time.Time
	maxPower          float64 // W, 0 uses the fallback
	energyMeter       meterTotal
	returnEnergyMeter meterTotal
	Energy            float64  `json:"energy"`       // kWh
	ReturnEnergy      float64  `json:"returnEnergy"` // kWh
	SocTemp           *float64 `json:"socTemp,omitempty"`
}

const (
	// maxPower bounds the plausible increase of a meter reading when the meter has no known rating
	maxPower = 10e6 // 10 MW
	// energySlack covers a coarse counter step on a short interval
	energySlack = 0.2 // kWh
)

// powerLimit returns the power a meter reading may increase by
func (m *Accumulator) powerLimit() float64 {
	if m.maxPower > 0 {
		return m.maxPower
	}
	return maxPower
}

// meterTotal tracks a cumulative meter reading in kWh. A lower or implausibly higher
// reading is ignored as a glitch until a second, increasing reading confirms the new counter.
type meterTotal struct {
	last, reset *float64
	updated     time.Time // of last, zero when restored
}

// plausible reports whether v can be reached from the last reading within the elapsed time
func (t *meterTotal) plausible(v float64, now time.Time, maxPower float64) bool {
	return t.updated.IsZero() || v-*t.last <= maxPower/1e3*now.Sub(t.updated).Hours()+energySlack
}

// add returns the increase over the last reading and advances it
func (t *meterTotal) add(v float64, now time.Time, maxPower float64) float64 {
	switch {
	case t.last == nil:
		t.last, t.updated = &v, now
	case v >= *t.last && t.plausible(v, now, maxPower):
		delta := v - *t.last
		t.last, t.reset, t.updated = &v, nil, now
		return delta
	case t.reset != nil && v > *t.reset:
		t.last, t.reset, t.updated = &v, nil, now
	default:
		t.reset = &v
	}
	return 0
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

func WithClock(clock clock.Clock) func(*Accumulator) {
	return func(m *Accumulator) {
		m.clock = clock
	}
}

// WithMaxPower bounds plausible meter increases by the given power in W
func WithMaxPower(power float64) func(*Accumulator) {
	return func(m *Accumulator) {
		m.maxPower = power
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
	m.Energy += m.energyMeter.add(v, m.updated, m.powerLimit())
}

// SetReturnEnergyMeterTotal adds the difference to the last total meter value in kWh
func (m *Accumulator) SetReturnEnergyMeterTotal(v float64) {
	m.updated = m.clock.Now()
	m.ReturnEnergy += m.returnEnergyMeter.add(v, m.updated, m.powerLimit())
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
