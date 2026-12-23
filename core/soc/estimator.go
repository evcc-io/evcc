package soc

import (
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
)

const (
	ChargeEfficiency = 0.85 // assume 85% charge efficiency until a gradient was learned

	// plausible range of the charge efficiency implied by a measured or stored gradient
	minEfficiency = 0.5
	maxEfficiency = 1.2

	// soc increase in % the default or learned gradient counts as within a session until measurements outweigh it
	defaultSoc = 10.0
	// soc increase in % of measurements remembered, older measurements fade once exceeded
	maxSoc = 200.0

	minChargePower = 1000.0  // charge power at 100% soc (just before the vehicle stops charging)
	maxChargePower = 50000.0 // charge power up to maxChargeSoc
	maxChargeSoc   = 50.0    // soc up to which maxChargePower is available

	// power reduction per soc percent above maxChargeSoc
	powerPerSoc = (maxChargePower - minChargePower) / (100 - maxChargeSoc)
)

// Estimator provides vehicle soc and charge duration
// Vehicle Soc can be estimated to provide more granularity
type Estimator struct {
	mu       sync.Mutex
	log      *util.Logger
	capacity float64       // vehicle capacity in Wh
	store    GradientStore // optional per-vehicle store of the learned gradient

	session
}

// GradientStore persists the learned gradient across sessions
type GradientStore interface {
	Get() Gradient
	Set(Gradient) error
}

// Gradient accumulates charged energy over the soc increase it was measured with
type Gradient struct {
	Energy float64 `json:"energy"` // charged energy in Wh
	Soc    float64 `json:"soc"`    // soc increase in %
}

// PerSoc returns the energy per soc percent in Wh
func (g Gradient) PerSoc() float64 {
	return g.Energy / g.Soc
}

// Efficiency returns the charge efficiency the gradient implies for the capacity in Wh and if it is plausible
func (g Gradient) Efficiency(capacity float64) (float64, bool) {
	if g.Soc <= 0 || g.Energy <= 0 {
		return 0, false
	}
	eff := capacity / (g.PerSoc() * 100)
	return eff, eff >= minEfficiency && eff <= maxEfficiency
}

// limit returns the gradient scaled down to at most the given soc increase
func (g Gradient) limit(soc float64) Gradient {
	if g.Soc > soc {
		g.Energy *= soc / g.Soc
		g.Soc = soc
	}
	return g
}

// add returns the sum with the given measurement, scaled down to at most maxSoc so older measurements fade
func (g Gradient) add(energy, soc float64) Gradient {
	return Gradient{Energy: g.Energy + energy, Soc: g.Soc + soc}.limit(maxSoc)
}

// session holds the per-session estimator state
type session struct {
	energyPerSocStep  float64  // energy per soc percent in Wh
	prior             Gradient // gradient the current measurement adds to
	learned           Gradient // prior including the current measurement
	vehicleSoc        float64  // estimated vehicle soc in %
	anchored          bool     // a soc change was observed to measure the gradient from
	anchorSoc         float64  // vehicle soc at the first soc change in %
	anchorEnergy      float64  // charged energy at the first soc change in Wh
	prevSoc           float64  // vehicle soc at last soc change in %
	prevChargedEnergy float64  // charged energy at last soc change in Wh
	sampled           bool     // a valid vehicle soc was received
}

// NewEstimator creates new estimator
func NewEstimator(log *util.Logger, vehicle api.Vehicle) *Estimator {
	s := &Estimator{
		log:      log,
		capacity: vehicle.Capacity() * 1e3,
	}
	s.Reset()
	return s
}

// WithStore starts each session from the gradient learned in previous sessions and stores newly learned values.
// Stored values are kept in memory and persisted with the settings, also on shutdown.
func (s *Estimator) WithStore(store GradientStore) *Estimator {
	s.store = store
	s.Reset()
	return s
}

// Reset clears session samples and starts from the learned or the default gradient.
func (s *Estimator) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	prior := Gradient{Energy: defaultSoc * s.capacity / ChargeEfficiency / 100, Soc: defaultSoc}
	if s.store != nil {
		g := s.store.Get()
		if eff, ok := g.Efficiency(s.capacity); ok {
			prior = g
		} else if g.Soc > 0 {
			s.log.WARN.Printf("ignoring stored soc gradient: %.1fWh (efficiency: %.0f%%), check vehicle capacity", g.PerSoc(), eff*100)
		}
	}

	s.session = session{
		energyPerSocStep: prior.PerSoc(),
		prior:            prior,
		learned:          prior,
	}
}

// virtualCapacity returns the estimated capacity including charge losses in Wh
func (s *Estimator) virtualCapacity() float64 {
	return s.energyPerSocStep * 100
}

// VirtualCapacity returns the estimated capacity including charge losses in Wh
func (s *Estimator) VirtualCapacity() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.virtualCapacity()
}

// efficiency returns the charge efficiency the current gradient implies
func (s *Estimator) efficiency() float64 {
	return s.capacity / s.virtualCapacity()
}

// learn adds the measurement since the anchor to the gradient at session start, so every session
// counts with its soc increase. Repeated calls within a session replace the previous measurement.
func (s *Estimator) learn(socDiff, energyDiff float64) {
	if socDiff <= 0 || energyDiff <= 0 {
		return
	}

	g := Gradient{Energy: energyDiff, Soc: socDiff}
	if eff, ok := g.Efficiency(s.capacity); !ok {
		s.log.DEBUG.Printf("ignoring soc gradient: %.1fWh (efficiency: %.0f%%)", g.PerSoc(), eff*100)
		return
	}

	s.learned = s.prior.add(energyDiff, socDiff)
	s.energyPerSocStep = s.prior.limit(defaultSoc).add(energyDiff, socDiff).PerSoc()
	s.log.DEBUG.Printf("soc gradient updated: socDiff: %.1f%%, energyDiff: %.0fWh, energyPerSocStep: %.1fWh, virtualCapacity: %.0fWh, efficiency: %.0f%%", socDiff, energyDiff, s.energyPerSocStep, s.virtualCapacity(), 100*s.efficiency())

	if s.store != nil {
		if err := s.store.Set(s.learned); err != nil {
			s.log.ERROR.Printf("soc gradient: %v", err)
		}
	}
}

// Sampled returns true once a valid vehicle SoC was received
func (s *Estimator) Sampled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sampled
}

// RemainingChargeDuration returns the estimated remaining duration
func (s *Estimator) RemainingChargeDuration(targetSoc, chargePower float64) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return remainingChargeDuration(targetSoc, chargePower, s.vehicleSoc, s.virtualCapacity())
}

// RemainingChargeDurationFrom returns the estimated remaining duration starting at the given soc
func (s *Estimator) RemainingChargeDurationFrom(targetSoc, chargePower, vehicleSoc float64) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return remainingChargeDuration(targetSoc, chargePower, vehicleSoc, s.virtualCapacity())
}

func RemainingChargeDuration(targetSoc, chargePower, vehicleSoc, capacity float64) time.Duration {
	return remainingChargeDuration(targetSoc, chargePower, vehicleSoc, capacity*1e3/ChargeEfficiency)
}

func remainingChargeDuration(targetSoc, chargePower, vehicleSoc, virtualCapacity float64) time.Duration {
	// soc above which charge power starts to taper off
	taperSoc := 100 - (chargePower-minChargePower)/powerPerSoc

	var hours float64

	// below the taper point the vehicle charges at full power
	if vehicleSoc < taperSoc {
		hours += (min(targetSoc, taperSoc) - vehicleSoc) / 100 * virtualCapacity / chargePower
	}

	// above the taper point power decreases linearly towards minChargePower
	if targetSoc > taperSoc {
		hours += (targetSoc - max(vehicleSoc, taperSoc)) / 100 * virtualCapacity / ((chargePower + minChargePower) / 2)
	}

	return max(0, time.Duration(float64(time.Hour)*hours)).Round(time.Second)
}

// RemainingChargeEnergy returns the remaining charge energy in kWh
func (s *Estimator) RemainingChargeEnergy(targetSoc int) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return remainingChargeEnergy(float64(targetSoc), s.vehicleSoc, s.virtualCapacity())
}

func RemainingChargeEnergy(targetSoc int, vehicleSoc, capacity float64) float64 {
	return remainingChargeEnergy(float64(targetSoc), vehicleSoc, capacity*1e3/ChargeEfficiency)
}

func remainingChargeEnergy(targetSoc, vehicleSoc, virtualCapacity float64) float64 {
	return max(0, targetSoc-vehicleSoc) / 100 * max(0, virtualCapacity) / 1e3
}

// Soc replaces the api.Vehicle.Soc interface to take charged energy into account
func (s *Estimator) Soc(fetchedSoc *float64, chargedEnergy float64) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if fetchedSoc == nil {
		// extrapolate soc from charged energy while no vehicle soc is available,
		// never below the current estimate to stay monotonic across energy resets
		if energyDelta := max(chargedEnergy, 0) - s.prevChargedEnergy; s.sampled && energyDelta >= 0 {
			s.vehicleSoc = min(max(s.vehicleSoc, s.prevSoc+energyDelta/s.energyPerSocStep), 100)
			s.log.DEBUG.Printf("soc extrapolated: %.2f%%", s.vehicleSoc)
		}
		return s.vehicleSoc
	}

	chargedEnergy = max(chargedEnergy, 0)
	socDelta := *fetchedSoc - s.prevSoc
	energyDelta := chargedEnergy - s.prevChargedEnergy

	// no soc change and no energy reset: interpolate soc from charged energy.
	// the first valid soc always takes the sampling path below to seed the baseline.
	if s.sampled && socDelta == 0 && energyDelta >= 0 {
		s.vehicleSoc = min(*fetchedSoc+energyDelta/s.energyPerSocStep, 100)
		s.log.DEBUG.Printf("soc estimated: %.2f%% (vehicle: %.2f%%, efficiency: %.0f%%)", s.vehicleSoc, *fetchedSoc, 100*s.efficiency())
		return s.vehicleSoc
	}

	firstSample := !s.sampled
	s.sampled = true
	s.vehicleSoc = *fetchedSoc

	switch {
	case firstSample:
	case socDelta < 0 || energyDelta < 0:
		// discharged, recalibrated or energy reset: keep what was learned and measure again from the next soc change
		s.anchored = false
		s.prior = s.learned
	case !s.anchored:
		// a soc change marks a step boundary, which is more precise than the first sample inside a step
		s.anchored = true
		s.anchorSoc = s.vehicleSoc
		s.anchorEnergy = chargedEnergy
	default:
		s.learn(s.vehicleSoc-s.anchorSoc, chargedEnergy-s.anchorEnergy)
	}

	// sample charged energy at soc change
	s.prevSoc = s.vehicleSoc
	s.prevChargedEnergy = chargedEnergy

	return s.vehicleSoc
}
