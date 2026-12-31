package core

import (
	"math"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/planner"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util/grid"
)

// setSuggestion stores the optimizer suggestion for the current slot
func (lp *Loadpoint) setSuggestion(s *types.Suggestion) {
	lp.Lock()
	defer lp.Unlock()

	lp.suggestion = s
	lp.suggestionUpdated = lp.clock.Now()
}

// setOptimizerPlan stores the charging schedule of the last solve
func (lp *Loadpoint) setOptimizerPlan(plan optimizerPlan) {
	lp.Lock()
	defer lp.Unlock()

	lp.optimizerPlan = plan
}

// OptimizerPlan returns the optimizer's remaining charging schedule up to the
// plan time and its average power, nil if the optimizer is not in charge. Later
// slots serve surplus, not the plan.
func (lp *Loadpoint) OptimizerPlan(planTime time.Time) (api.Rates, float64) {
	if lp.activeSuggestion() == nil {
		return nil, 0
	}

	lp.RLock()
	defer lp.RUnlock()

	now := lp.clock.Now()

	var rates api.Rates
	var energy float64
	for i, slot := range lp.optimizerPlan.rates {
		// keep what is left until the plan time, like the planner does: the schedule
		// is from the last solve and its goal slot may end after the plan time
		clipped := slot
		if clipped.Start.Before(now) {
			clipped.Start = now
		}
		if clipped.End.After(planTime) {
			clipped.End = planTime
		}
		if !clipped.Start.Before(clipped.End) {
			continue
		}

		rates = append(rates, clipped)
		energy += lp.optimizerPlan.energy[i] * float64(clipped.End.Sub(clipped.Start)) / float64(slot.End.Sub(slot.Start))
	}

	if len(rates) == 0 {
		return nil, 0
	}

	return rates, energy / planner.Duration(rates).Hours()
}

// optimizerPlanGap keeps a running plan charging through a gap of up to one slot before the
// optimizer's next plan slot, like the planner avoids a re-start. At equal prices the optimizer
// may leave any single slot empty, which costs a stop and start of the vehicle. A full slot is
// only bridged if it is no more expensive than the next plan slot, else it was skipped for its price.
func (lp *Loadpoint) optimizerPlanGap() bool {
	if !lp.planActive {
		return false
	}

	plan, _ := lp.OptimizerPlan(lp.EffectivePlanTime())
	if plan == nil || !planner.SlotAt(lp.clock.Now(), plan).End.IsZero() {
		return false
	}

	start := planner.Start(plan)
	gap := lp.clock.Until(start)
	if gap < tariff.SlotDuration-time.Minute {
		return true
	}
	if gap > tariff.SlotDuration {
		return false
	}

	rates := tariff.Rates(lp.site.GetTariff(api.TariffUsagePlanner))
	current, err := rates.At(lp.clock.Now())
	if err != nil {
		return false
	}

	next, err := rates.At(start)
	return err == nil && current.Value <= next.Value
}

// optimizerControlled indicates that the optimizer decides for this loadpoint.
// Heating devices and switch sockets cannot be modelled and keep their limits,
// as do vehicles without known capacity- optimizerRequest skips them, too.
func (lp *Loadpoint) optimizerControlled() bool {
	if lp.site == nil || !lp.site.AutomaticLoadpoints() ||
		lp.chargerHasFeature(api.Heating) || lp.chargerHasFeature(api.IntegratedDevice) {
		return false
	}

	v := lp.GetVehicle()
	return v != nil && v.Capacity() > 0
}

// fixedDemandModelled indicates that optimizerRequest contains the charging as fixed vehicle
// demand (mode now, smart cost limit, planner schedule) even if the optimizer does not control
// the loadpoint. Min soc charging follows evcc's own timing, which the request does not model.
func (lp *Loadpoint) fixedDemandModelled() bool {
	maxPower := lp.EffectiveMaxPower()
	if lp.chargerHasFeature(api.Heating) || lp.chargerHasFeature(api.IntegratedDevice) || maxPower <= 0 {
		return false
	}

	if !vehicleModelled(lp) {
		return false
	}

	// a 100% plan charging on past its goal has no planner schedule
	goal, socBased := lp.GetPlanGoal()
	continues := socBased && goal == 100 && lp.GetPlanRequiredDuration(goal, maxPower) <= 0

	lp.RLock()
	defer lp.RUnlock()

	return !(lp.planActive && continues) && !lp.minSocNotReached()
}

// activeSuggestion returns the optimizer's start/stop decision for the current slot,
// nil if the optimizer does not control this loadpoint
func (lp *Loadpoint) activeSuggestion() *types.Suggestion {
	if !lp.optimizerControlled() {
		return nil
	}

	lp.RLock()
	defer lp.RUnlock()

	if lp.suggestion == nil {
		return nil
	}

	// a stalled optimizer must not keep the loadpoint gated
	if age := lp.clock.Since(lp.suggestionUpdated); age > suggestionMaxAge {
		lp.log.DEBUG.Printf("optimizer: ignoring suggestion, last updated %v ago", age.Round(time.Second))
		return nil
	}

	// stop still follows measured surplus, nil would also bring back the battery buffer and the planner,
	// which are disabled while the optimizer is in control
	if lp.plannedChargeTooShort() {
		lp.log.DEBUG.Println("optimizer: planned charge too short to start")
		return &types.Suggestion{Action: actionStop}
	}

	return lp.suggestion
}

// plannedChargeTooShort checks if the charge would end within the disable delay (no mutex). The optimizer does not
// know the delay, and its first slot may last only seconds and hold a charge too small for a full slot.
func (lp *Loadpoint) plannedChargeTooShort() bool {
	suggestsCharging := lp.suggestion.Action == actionCharge
	wouldStartCharging := suggestsCharging && !lp.enabled
	if !wouldStartCharging {
		return false
	}

	plannedDuration := lp.optimizerPlan.chargeEnd.Sub(lp.clock.Now())
	// a started charge cannot stop before the loadpoint's next update
	minDuration := max(lp.Disable.Delay, lp.site.LoadpointInterval())

	return plannedDuration < minDuration
}

// lateChargingHold returns true while all the plan goal still needs is reserved for late charging.
// Charging on, e.g. from surplus, would use up what the window right before the plan time is to charge.
func (lp *Loadpoint) lateChargingHold() bool {
	// always charge is not held back
	if lp.GetAlwaysCharge().Active() {
		return false
	}

	precondition := lp.EffectivePlanStrategy().Precondition
	planTime := lp.EffectivePlanTime()
	if precondition <= 0 || planTime.IsZero() {
		return false
	}

	goal, _ := lp.GetPlanGoal()
	if goal <= 0 {
		return false
	}

	required := lp.GetPlanRequiredDuration(goal, lp.EffectiveMaxPower())
	return required > 0 && required <= precondition && required < lp.clock.Until(planTime)
}

// planDeadlineCritical returns true if the plan goal can only be reached by
// charging now. Backstops a plan the optimizer can no longer satisfy.
func (lp *Loadpoint) planDeadlineCritical() bool {
	planTime := lp.EffectivePlanTime()
	if planTime.IsZero() {
		return false
	}

	goal, isSocBased := lp.GetPlanGoal()
	if goal <= 0 {
		return false
	}

	required := lp.GetPlanRequiredDuration(goal, lp.PlanMaxPower())
	if required <= 0 && lp.fullSocPlanContinues(goal, isSocBased) {
		return true
	}

	// past the plan time the goal was missed- keep charging like plannerActive does
	critical := required > 0
	if remaining := lp.clock.Until(planTime); remaining > 0 {
		critical = required >= remaining
	}

	// hold a critical verdict for one slot, like the planner holds its slot: while charging
	// the soc estimate may shrink the required duration faster than the clock (taper model)
	if critical {
		lp.criticalSlotEnd = lp.clock.Now().Add(tariff.SlotDuration)
	}

	return critical || lp.clock.Now().Before(lp.criticalSlotEnd)
}

// partialSurplusMargin keeps the pv loop charging when pv falls slightly short of the forecast
const partialSurplusMargin = 0.9

// surplusShare returns the forecast solar share of a suggested charge, leaving the loadpoint
// to the pv loop instead of pinning it to a setpoint, or 0 to pin it.
// This includes full power covered by forecast pv, also with export left over: pinned,
// a pv shortfall would be drawn from home battery and grid, and min power partly covered
// by pv. A charge the home battery covers does not count: the pv loop sees its discharge as deficit.
func (lp *Loadpoint) surplusShare(s *types.Suggestion) float64 {
	if s.Action != actionCharge || s.BatteryDischarge > suggestionThreshold {
		return 0
	}

	full := s.Charge >= lp.EffectiveMaxPower()-suggestionThreshold
	if math.Abs(s.Grid) <= suggestionThreshold || full && s.Grid < 0 {
		return 1
	}

	if s.Grid > 0 && s.Grid < s.Charge && s.Charge <= lp.EffectiveMinPower()+suggestionThreshold {
		return partialSurplusMargin * (s.Charge - s.Grid) / s.Charge
	}

	return 0
}

// optimizerCharging applies the optimizer's charging decision. It returns false
// if the loadpoint is to follow pv surplus instead, leaving current and phases
// to the regular pv control loop. Otherwise current and phases follow the
// suggested power, only the level is the optimizer's decision.
func (lp *Loadpoint) optimizerCharging(s *types.Suggestion) (bool, error) {
	if share := lp.surplusShare(s); share > 0 {
		// the charge power matches the forecast surplus, which only holds on average-
		// the pv loop tracks the measured one, so its timers must keep running
		if lp.pvTimer.Equal(elapsed) {
			// elapsed by a previous grid-fed slot, would disable on the first dip
			lp.resetPVTimer()
		}

		lp.log.DEBUG.Printf("optimizer: charge (%.0fW), following pv surplus (%.0f%% solar)", s.Charge, 100*share)
		return false, nil
	}

	if s.Action != actionCharge && !lp.GetAlwaysCharge().Active() {
		// a stop rests on the forecast surplus, which may be too low- the pv loop still
		// enables on measured surplus. A timer elapsed by a grid-fed slot stops at once.
		if !lp.enabled && lp.pvTimer.Equal(elapsed) {
			lp.resetPVTimer()
		}

		lp.log.DEBUG.Println("optimizer: stop, following measured pv surplus")
		return false, nil
	}

	lp.elapsePVTimer() // let PV mode disable immediately afterwards

	if s.Action == actionCharge {
		return true, lp.optimizerSetpoint(s.Charge)
	}

	lp.resetPhaseTimer()

	// always charge keeps its minimum power, the optimizer plans with it
	lp.log.DEBUG.Println("optimizer: stop, keeping minimum power")
	return true, lp.minCharging()
}

// optimizerSetpoint charges at the given power, current and phases follow it
func (lp *Loadpoint) optimizerSetpoint(power float64) error {
	// full power, or more than the active phases can deliver: fastCharging scales
	// up and owns the phase timer, resetting it here would restart the delay every cycle.
	// Inside the 1p/3p gap neither phase count matches the setpoint: stay below it on 1p
	// instead of scaling up to a 3p minimum that draws unplanned power, e.g. from grid.
	full := power >= lp.EffectiveMaxPower()-suggestionThreshold
	scaleUp := power > grid.CurrentToPower(lp.effectiveMaxCurrent(), lp.ActivePhases()) &&
		power >= grid.CurrentToPower(lp.effectiveMinCurrent(), 3)
	if full || scaleUp {
		lp.log.DEBUG.Printf("optimizer: charge (%.0fW), max current", power)
		return lp.fastCharging()
	}

	lp.resetPhaseTimer()

	// a limited setpoint, e.g. a minimum demand or a grid import limit
	if current := grid.PowerToCurrent(power, lp.ActivePhases()); current >= lp.effectiveMinCurrent() {
		lp.log.DEBUG.Printf("optimizer: charge (%.0fW)", power)
		return lp.setLimit(min(current, lp.effectiveMaxCurrent()))
	}

	// below what the active phases can deliver, minCharging scales down instead
	lp.log.DEBUG.Printf("optimizer: charge (%.0fW), minimum power", power)
	return lp.minCharging()
}

// optimizerPlanPower returns the charge power of the optimizer's next plan slot
func (lp *Loadpoint) optimizerPlanPower() float64 {
	lp.RLock()
	defer lp.RUnlock()

	now := lp.clock.Now()
	for i, slot := range lp.optimizerPlan.rates {
		if slot.End.After(now) {
			return lp.optimizerPlan.energy[i] / slot.End.Sub(slot.Start).Hours()
		}
	}

	return 0
}
