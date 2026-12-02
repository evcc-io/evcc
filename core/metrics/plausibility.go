package metrics

import (
	"math"
)

const (
	bandTolerance = 0.1  // relative margin around the sampled power range, covers peaks between samples
	bandOffset    = 0.01 // kWh, absolute margin
	jumpFactor    = 10   // metered energy beyond this multiple of the band is a meter glitch
	jumpOffset    = 5.0  // kWh, keeps a single step of a coarse meter from counting as a jump
	carryLimit    = 2.0  // kWh, power and energy disagree beyond this
)

// powerRange is the range of the power sampled during a slot.
type powerRange struct {
	min, max float64
	valid    bool
}

func (r *powerRange) add(v float64) {
	if !r.valid {
		r.min, r.max, r.valid = v, v, true
		return
	}
	r.min = min(r.min, v)
	r.max = max(r.max, v)
}

// smoother keeps a direction's metered slot energy within what the sampled power
// allows. Energy outside that band is carried into the following slots, which
// spreads the steps of a coarse meter while keeping the metered total.
type smoother struct {
	carry float64 // kWh metered but not yet stored, negative when stored ahead
}

// flush returns v together with the outstanding carry. Energy stored ahead that
// v cannot repay stays as carry for a later meter step.
func (s *smoother) flush(v float64) float64 {
	v += s.carry
	s.carry = min(0, v)
	return max(0, v)
}

// substitute returns the power integrated energy for a slot without any meter reading.
// It is booked against the carry, so the meter delta after the outage repays it.
func (s *smoother) substitute(name string, integrated float64) float64 {
	log.DEBUG.Printf("%s: no meter reading, using %.3fkWh from sampled power", name, integrated)
	s.carry -= integrated
	return integrated
}

// apply returns the slot energy to store for the metered delta. lo and hi are the
// energies of constant minimum and maximum sampled power, integrated the energy
// from the sampled power that replaces an implausible meter jump. Without capped,
// hi only detects jumps, since net power does not bound a directional counter.
func (s *smoother) apply(name string, metered, integrated, lo, hi float64, capped bool) float64 {
	lo = max(0, lo*(1-bandTolerance)-bandOffset)
	hi = hi*(1+bandTolerance) + bandOffset

	if metered > max(jumpFactor*hi, hi+jumpOffset) {
		log.WARN.Printf("%s: ignoring implausible energy jump of %.3fkWh, sampled power allows %.3fkWh", name, metered, hi)
		metered = integrated
	}

	s.carry += metered
	v := max(s.carry, lo)
	if capped {
		v = min(v, hi)
	}
	s.carry -= v

	if math.Abs(s.carry) > carryLimit {
		log.WARN.Printf("%s: metered energy deviates %.3fkWh from sampled power", name, s.carry)
		return s.flush(v)
	}

	return v
}
