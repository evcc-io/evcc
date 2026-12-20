package soc

import (
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
)

const (
	ChargeEfficiency = 0.85 // assume 85% charge efficiency

	minChargePower = 1000.0  // charge power at 100% soc (just before the vehicle stops charging)
	maxChargePower = 50000.0 // charge power up to maxChargeSoc
	maxChargeSoc   = 50.0    // soc up to which maxChargePower is available

	// plausible range of the efficiency implied by a gradient
	minEfficiency = 0.5
	maxEfficiency = 1.2

	// weight of the initial gradient in soc percent, as if that much soc increase had been measured with it
	defaultPriorWeight = 7.0  // fixed charge efficiency, trust the session quickly
	learnedPriorWeight = 20.0 // gradient learned in previous sessions

	// weight of the stored gradient in soc percent when averaging a session into it, keeps roughly 3 to 5 sessions
	storedWeight = 120.0

	minStoreSocDiff = 5.0  // effective soc increase within a session required to store the learned gradient
	minWarnSocDiff  = 20.0 // effective soc increase above which an implausible gradient is reported

	defaultResolution = 1.0 // soc resolution until a soc step was observed
	aheadSlowdown     = 0.5 // relative slowdown while the estimate is ahead of the vehicle soc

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

// GradientStore persists the learned energy per soc percent across sessions
type GradientStore interface {
	GetChargeGradient() float64
	SetChargeGradient(float64)
}

// session holds the per-session estimator state
type session struct {
	energyPerSocStep float64 // current gradient: energy per soc percent in Wh
	priorGradient    float64 // gradient at session start in Wh
	priorWeight      float64 // weight of priorGradient in soc percent
	learned          bool    // priorGradient was learned in previous sessions

	vehicleSoc float64 // estimated vehicle soc in %
	sampled    bool    // a valid vehicle soc was received
	prevSoc    float64 // last fetched vehicle soc in %
	resolution float64 // smallest observed soc step in %, 0 if unknown

	// last soc change the estimate extrapolates from
	measSoc    float64 // vehicle soc in %
	measEnergy float64 // charged energy in Wh
	offset     float64 // deviation of the estimate from the vehicle soc in %
	highEnergy float64 // highest charged energy seen in Wh

	// first soc change of the session the gradient is measured from
	anchored     bool
	anchorSoc    float64 // vehicle soc in %
	anchorEnergy float64 // charged energy in Wh

	implausibleLogged bool // an implausible gradient was reported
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

// WithStore starts each session from the gradient learned in previous sessions and stores newly learned values
func (s *Estimator) WithStore(store GradientStore) *Estimator {
	s.store = store
	s.Reset()
	return s
}

// Reset clears session samples and restores the initial gradient.
func (s *Estimator) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.session = session{
		priorGradient: s.capacity / ChargeEfficiency / 100,
		priorWeight:   defaultPriorWeight,
	}

	if s.store != nil {
		if g := s.store.GetChargeGradient(); g > 0 {
			if s.plausible(g) {
				s.priorGradient = g
				s.priorWeight = learnedPriorWeight
				s.learned = true
				s.log.DEBUG.Printf("soc gradient restored: %.1fWh (efficiency: %.0f%%)", g, s.efficiency(g)*100)
			} else {
				s.log.WARN.Printf("ignoring stored soc gradient: %.1fWh (efficiency: %.0f%%), check vehicle capacity", g, s.efficiency(g)*100)
			}
		}
	}

	s.energyPerSocStep = s.priorGradient
}

// efficiency returns the charge efficiency implied by the gradient
func (s *Estimator) efficiency(gradient float64) float64 {
	return s.capacity / (gradient * 100)
}

// plausible checks if the gradient implies a plausible charge efficiency
func (s *Estimator) plausible(gradient float64) bool {
	eff := s.efficiency(gradient)
	return eff >= minEfficiency && eff <= maxEfficiency
}

// virtualCapacity returns the estimated capacity in Wh, never below the vehicle's physical capacity
func (s *Estimator) virtualCapacity() float64 {
	return max(s.capacity, s.energyPerSocStep*100)
}

// VirtualCapacity returns the estimated capacity including charge losses in Wh
func (s *Estimator) VirtualCapacity() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.virtualCapacity()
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

// res returns the soc resolution in %
func (s *Estimator) res() float64 {
	if s.resolution > 0 {
		return s.resolution
	}
	return defaultResolution
}

// predicted returns the soc extrapolated from the last soc change
func (s *Estimator) predicted(energy float64) float64 {
	return s.measSoc + max(0, energy-s.measEnergy)/s.energyPerSocStep
}

// advance extrapolates the estimate to the given charged energy without ever decreasing it.
// While ahead of the vehicle soc band the estimate rises slower until it is back in the band.
func (s *Estimator) advance(energy float64) {
	if delta := energy - s.highEnergy; delta > 0 {
		s.highEnergy = energy
		if half := s.res() / 2; s.offset > half {
			s.offset = max(half, s.offset-aheadSlowdown*delta/s.energyPerSocStep)
		}
	}

	s.vehicleSoc = min(max(s.vehicleSoc, s.predicted(energy)+s.offset), 100)
}

// measure restarts extrapolation from the given vehicle soc
func (s *Estimator) measure(soc, energy, offset float64) {
	s.measSoc = soc
	s.measEnergy = energy
	s.offset = offset
	s.highEnergy = max(s.highEnergy, energy)
}

// learn updates the gradient at a soc change by blending the measured session gradient into the initial gradient,
// weighted by the soc increase beyond the soc resolution
func (s *Estimator) learn(soc, energy float64) {
	if !s.anchored {
		// a soc change marks a step boundary, which is more precise than the first sample inside a step
		s.anchored = true
		s.anchorSoc = soc
		s.anchorEnergy = energy
		return
	}

	socDiff := soc - s.anchorSoc
	energyDiff := energy - s.anchorEnergy
	if socDiff <= 0 || energyDiff <= 0 {
		return
	}

	g := energyDiff / socDiff
	weight := max(0, socDiff-s.res())

	if !s.plausible(g) {
		if weight >= minWarnSocDiff && !s.implausibleLogged {
			s.implausibleLogged = true
			s.log.WARN.Printf("ignoring soc gradient: %.1fWh (efficiency: %.0f%%), check vehicle capacity", g, s.efficiency(g)*100)
		}
		return
	}

	s.energyPerSocStep = (s.priorWeight*s.priorGradient + weight*g) / (s.priorWeight + weight)
	s.log.DEBUG.Printf("soc gradient updated: soc: %.1f%%, socDiff: %.1f%%, energyDiff: %.0fWh, measured: %.1fWh, energyPerSocStep: %.1fWh, virtualCapacity: %.0fWh", soc, socDiff, energyDiff, g, s.energyPerSocStep, s.virtualCapacity())

	if s.store == nil || weight < minStoreSocDiff {
		return
	}

	// averaging from the value at session start applies exactly one step per session
	storeWeight := s.priorWeight
	if s.learned {
		storeWeight = storedWeight
	}
	s.store.SetChargeGradient((storeWeight*s.priorGradient + weight*g) / (storeWeight + weight))
}

// Soc replaces the api.Vehicle.Soc interface to take charged energy into account
func (s *Estimator) Soc(fetchedSoc *float64, chargedEnergy float64) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	energy := max(chargedEnergy, 0)

	switch {
	case fetchedSoc == nil:
		// extrapolate soc from charged energy while no vehicle soc is available
		if s.sampled {
			s.advance(energy)
			s.log.DEBUG.Printf("soc extrapolated: %.2f%%", s.vehicleSoc)
		}
		return s.vehicleSoc

	case !s.sampled:
		s.sampled = true
		s.vehicleSoc = *fetchedSoc
		s.highEnergy = energy
		s.measure(*fetchedSoc, energy, 0)

	case *fetchedSoc < s.prevSoc:
		// discharged or recalibrated, follow the vehicle
		s.vehicleSoc = *fetchedSoc
		s.anchored = false
		s.measure(*fetchedSoc, energy, 0)

	case *fetchedSoc > s.prevSoc:
		// the step to the first soc change may start from a stale soc and is no resolution step
		if step := *fetchedSoc - s.prevSoc; s.anchored && (s.resolution == 0 || step < s.resolution) {
			s.resolution = step
		}

		s.advance(energy)
		s.learn(*fetchedSoc, energy)

		// never show less than the vehicle, keep an estimate ahead by up to half the soc resolution
		// and let it slow down if further ahead
		s.measure(*fetchedSoc, energy, max(s.vehicleSoc-*fetchedSoc, 0))
		s.advance(energy)

	default:
		s.advance(energy)
	}

	s.prevSoc = *fetchedSoc
	s.log.DEBUG.Printf("soc estimated: %.2f%% (vehicle: %.2f%%)", s.vehicleSoc, *fetchedSoc)

	return s.vehicleSoc
}
