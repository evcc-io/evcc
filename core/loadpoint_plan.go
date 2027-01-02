package core

import (
	"fmt"
	"sort"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/planner"
	"github.com/evcc-io/evcc/core/soc"
	"github.com/evcc-io/evcc/core/vehicle"
	"github.com/evcc-io/evcc/tariff"
)

// planMarginMax limits the plan margin to the energy of 15 minutes at full power
const planMarginMax = 15 * time.Minute

// planMarginShare is the share of the remaining charge added to plans to cover estimation errors, zeroed in tests
var planMarginShare = 0.05

// planMargin returns the margin for the estimated duration, 0 once the goal is reached
func planMargin(d time.Duration) time.Duration {
	return min(time.Duration(float64(d)*planMarginShare), planMarginMax).Round(time.Second)
}

// TODO planActive is not guarded by mutex

// PlanLock contains information about a locked plan.
// It caches the goal a soc-based plan has committed to, so that an overrunning
// plan keeps charging towards that goal instead of jumping to the next plan.
// The lock must be dropped whenever the goal inputs change- plan time, plan soc
// or the set of plans itself.
type PlanLock struct {
	Time time.Time // target time (committed goal, persists during overrun)
	Soc  int       // target soc
	Id   int       // id (0=none, 1=static, 2+=repeating), needed to highlight the plan in ui
}

// clearPlanLock clears the locked plan goal
func (lp *Loadpoint) clearPlanLock() {
	lp.planLocked = PlanLock{}
}

// ClearPlanLock clears the locked plan goal
func (lp *Loadpoint) ClearPlanLock() {
	lp.Lock()
	defer lp.Unlock()
	lp.clearPlanLock()
}

// lockPlanGoal locks the current plan goal to handle overruns (soc-based plans)
func (lp *Loadpoint) lockPlanGoal(planTime time.Time, soc int, id int) {
	lp.planLocked = PlanLock{
		Time: planTime,
		Soc:  soc,
		Id:   id,
	}
}

// setPlanActive updates plan active flag
func (lp *Loadpoint) setPlanActive(active bool) {
	if !active {
		lp.planOverrunSent = false
		lp.planSlotEnd = time.Time{}
		lp.criticalSlotEnd = time.Time{}
		lp.clearPlanLock()
	}
	if lp.planActive != active {
		lp.planActive = active
		lp.publish(keys.PlanActive, lp.planActive)
	}
}

// finishPlan deletes the charging plan, either loadpoint or vehicle
func (lp *Loadpoint) finishPlan() {
	if lp.repeatingPlanning() {
		return // noting to do
	} else if !lp.socBasedPlanning() {
		lp.setPlanEnergy(time.Time{}, 0)
	} else if v := lp.GetVehicle(); v != nil {
		vehicle.Settings(lp.log, v).SetPlanSoc(time.Time{}, 0)
	}
}

// remainingPlanEnergy returns missing energy amount in kWh
func (lp *Loadpoint) remainingPlanEnergy(planEnergy float64) float64 {
	return max(0, planEnergy-(lp.getChargedEnergy()/1e3-lp.planEnergyOffset))
}

// GetPlanRemainingEnergy returns the energy plan's missing energy in kWh
func (lp *Loadpoint) GetPlanRemainingEnergy() float64 {
	lp.RLock()
	defer lp.RUnlock()
	_, energy := lp.getPlanEnergy()
	return lp.remainingPlanEnergy(energy)
}

// GetPlanRequiredDuration is the estimated total charging duration including margin
func (lp *Loadpoint) GetPlanRequiredDuration(goal, maxPower float64) time.Duration {
	lp.RLock()
	defer lp.RUnlock()
	return lp.getPlanRequiredDuration(goal, maxPower)
}

// unsampledSoc returns the SoC derived from charged energy and true while no valid SoC was received this session.
// Assuming 0% at plug-in keeps a stale SoC from charging beyond the goal's energy or skipping a plan.
func (lp *Loadpoint) unsampledSoc(v api.Vehicle, estimator *soc.Estimator) (float64, bool) {
	if v == nil || estimator == nil || estimator.Sampled() {
		return 0, false
	}

	// energy of the previous session must not count before the next one starts
	if lp.status != api.StatusB && lp.status != api.StatusC {
		return 0, true
	}

	if v.Capacity() <= 0 {
		return 0, false
	}

	return lp.getChargedEnergy() / estimator.VirtualCapacity() * 100, true
}

// getPlanRequiredDuration is the estimated total charging duration including margin
func (lp *Loadpoint) getPlanRequiredDuration(goal, maxPower float64) time.Duration {
	d := lp.estimatedPlanDuration(goal, maxPower)
	return d + planMargin(d)
}

// estimatedPlanDuration is the estimated total charging duration without margin
func (lp *Loadpoint) estimatedPlanDuration(goal, maxPower float64) time.Duration {
	if lp.socBasedPlanning() {
		switch v, estimator := lp.getVehicleAndSocEstimator(); {
		case estimator != nil:
			if chargedSoc, ok := lp.unsampledSoc(v, estimator); ok {
				return estimator.RemainingChargeDurationFrom(goal, maxPower, chargedSoc)
			}
			return estimator.RemainingChargeDuration(goal, maxPower)
		case v != nil:
			return soc.RemainingChargeDuration(goal, maxPower, lp.vehicleSoc, v.Capacity())
		default:
			// vehicle removed concurrently, goal is a SoC and must not be read as energy
			return 0
		}
	}

	energy := lp.remainingPlanEnergy(goal)
	return time.Duration(energy * 1e3 / maxPower * float64(time.Hour))
}

// GetPlanGoal returns the plan goal in %, true or kWh, false
func (lp *Loadpoint) GetPlanGoal() (float64, bool) {
	lp.RLock()
	defer lp.RUnlock()

	if lp.socBasedPlanning() {
		_, soc, _ := lp.nextVehiclePlan()
		return float64(soc), true
	}

	_, limit := lp.getPlanEnergy()
	return limit, false
}

// GetPlan creates a charging plan for given time and duration
// The plan is sorted by time
func (lp *Loadpoint) GetPlan(targetTime time.Time, requiredDuration, precondition time.Duration, continuous bool) api.Rates {
	if lp.planner == nil || targetTime.IsZero() {
		return nil
	}

	var available api.Rates
	if lp.site != nil {
		available = lp.site.LoadManagementPower(lp, targetTime)
	}

	return lp.planWithin(available, targetTime, requiredDuration, precondition, continuous)
}

// planWithin creates a charging plan, longer for what load management is expected to throttle below the available power (W)
func (lp *Loadpoint) planWithin(available api.Rates, targetTime time.Time, requiredDuration, precondition time.Duration, continuous bool) api.Rates {
	pc := precondition.String()
	if precondition >= 7*24*time.Hour {
		pc = "everything" // 168h, UI sentinel for max
	}

	lp.log.TRACE.Printf("plan: creating plan with continuous=%v, precondition=%s, duration=%v, target=%v",
		continuous, pc, requiredDuration.Round(time.Second), targetTime.Round(time.Second).Local())

	// late charging holds surplus back, nothing to wait for
	if precondition <= 0 {
		if surplus := lp.surplusDuration(targetTime, requiredDuration); surplus > 0 {
			lp.log.TRACE.Printf("plan: forecast surplus covers %v", surplus.Round(time.Second))
			requiredDuration -= surplus
		}
	}

	plan := lp.planner.Plan(requiredDuration, precondition, targetTime, continuous)

	// plan longer for what load management is expected to throttle, as far as rates are known
	minPower, maxPower := lp.EffectiveMinPower(), lp.PlanMaxPower()
	if throttledDuration(plan, available, minPower, maxPower) <= 0 {
		return plan
	}

	extend := func(slots int) time.Duration { return time.Duration(slots) * tariff.SlotDuration }

	// the whole horizon's throttling covers any plan, find a sufficient extension:
	// the shortest one, except for continuous plans that move to another window
	limit := int(throttledDuration(available, available, minPower, maxPower)/tariff.SlotDuration) + 1
	slots := sort.Search(limit, func(i int) bool {
		plan := lp.planner.Plan(requiredDuration+extend(i), precondition, targetTime, continuous)
		return throttledDuration(plan, available, minPower, maxPower) <= extend(i)
	})

	lp.log.TRACE.Printf("plan: load management extends plan by %v", extend(slots))

	return lp.planner.Plan(requiredDuration+extend(slots), precondition, targetTime, continuous)
}

// throttledDuration returns the duration at max power the plan loses when limited to the available power (W).
// Power below min power does not charge.
func throttledDuration(plan, available api.Rates, minPower, maxPower float64) time.Duration {
	var res time.Duration

	for _, slot := range plan {
		for _, r := range available {
			overlap := min(slot.End.UnixNano(), r.End.UnixNano()) - max(slot.Start.UnixNano(), r.Start.UnixNano())
			if overlap <= 0 || r.Value >= maxPower {
				continue
			}

			var share float64
			if r.Value > 0 && r.Value >= minPower {
				share = r.Value / maxPower
			}

			res += time.Duration(float64(overlap) * (1 - share))
		}
	}

	return res
}

// surplusDuration returns the part of the required duration that forecast surplus covers.
// Only surplus before the latest start counts, so the goal is still met from grid if the sun fails.
func (lp *Loadpoint) surplusDuration(targetTime time.Time, requiredDuration time.Duration) time.Duration {
	if lp.site == nil || lp.GetMode() != api.ModeSmart {
		return 0
	}

	now, latestStart := lp.clock.Now(), targetTime.Add(-requiredDuration)
	minPower, maxPower := lp.EffectiveMinPower(), lp.PlanMaxPower()

	var res time.Duration
	for _, r := range lp.site.SolarSurplus(lp) {
		if r.Start.Before(now) {
			r.Start = now
		}
		if r.End.After(latestStart) {
			r.End = latestStart
		}
		if r.Value >= minPower && r.Start.Before(r.End) {
			res += time.Duration(float64(r.End.Sub(r.Start)) * min(1, r.Value/maxPower))
		}
	}

	lp.RLock()
	remaining, limited := lp.remainingLimitEnergy()
	lp.RUnlock()

	// surplus charging stops at the limit
	if limited {
		res = min(res, time.Duration(remaining*1e3/maxPower*float64(time.Hour)))
	} else if lp.SocBasedPlanning() {
		res = min(res, lp.GetPlanRequiredDuration(float64(lp.EffectiveLimitSoc()), maxPower))
	}

	return min(res, requiredDuration)
}

// EffectivePlan returns the charging plan in effect. While in control the
// optimizer schedules the plan itself, returned with its average power and
// true. Everything else is the planner's.
func (lp *Loadpoint) EffectivePlan(planTime time.Time, requiredDuration time.Duration, strategy api.PlanStrategy) (api.Rates, float64, bool) {
	if requiredDuration > 0 {
		if plan, power := lp.OptimizerPlan(planTime); plan != nil {
			return plan, power, true
		}
	}

	return lp.GetPlan(planTime, requiredDuration, strategy.Precondition, strategy.Continuous), 0, false
}

// fullSocPlanContinues continues an active 100% plan as long as the vehicle is connected
func (lp *Loadpoint) fullSocPlanContinues(goal float64, isSocBased bool) bool {
	return lp.planActive && isSocBased && goal == 100
}

// plannerActive checks if the charging plan has a currently active slot
func (lp *Loadpoint) plannerActive() (active bool) {
	defer func() {
		lp.setPlanActive(active)
	}()

	var plan api.Rates
	var planStart, planEnd time.Time
	var planOverrun time.Duration

	defer func() {
		lp.publish(keys.Plan, plan)
		lp.publish(keys.PlanProjectedStart, planStart)
		lp.publish(keys.PlanProjectedEnd, planEnd)
		lp.publish(keys.PlanOverrun, planOverrun)
	}()

	// re-check since plannerActive() is called before connected() check in Update()
	if !lp.connected() {
		return false
	}

	planTime := lp.EffectivePlanTime()
	if planTime.IsZero() {
		lp.log.DEBUG.Println("!! plan: plan time zero")
		return false
	}

	// keep overrunning plans as long as a vehicle is connected
	if lp.clock.Until(planTime) < 0 && (!lp.planActive || !lp.connected()) {
		lp.log.DEBUG.Println("plan: deleting expired plan")
		lp.finishPlan()
		return false
	}

	goal, isSocBased := lp.GetPlanGoal()
	maxPower := lp.PlanMaxPower()

	lp.RLock()
	estimatedDuration := lp.estimatedPlanDuration(goal, maxPower)
	lp.RUnlock()
	margin := planMargin(estimatedDuration)
	requiredDuration := estimatedDuration + margin

	if requiredDuration <= 0 {
		if lp.fullSocPlanContinues(goal, isSocBased) {
			return true
		}
		lp.log.DEBUG.Println("!! plan: required duration 0")

		lp.finishPlan()
		return false
	}

	strategy := lp.getEffectivePlanStrategy()

	plan, power, optimized := lp.EffectivePlan(planTime, requiredDuration, strategy)
	if plan == nil {
		// don't stop an already running slot once forecast surplus covers the rest
		if lp.planActive && lp.clock.Now().Before(lp.planSlotEnd) && requiredDuration > strategy.Precondition {
			lp.log.DEBUG.Printf("plan: continuing until end of slot at %s", lp.planSlotEnd.Round(time.Second).Local())
			return true
		}
		lp.log.DEBUG.Println("!! plan: plan nil")
		return false
	}
	if optimized {
		maxPower = power
	}

	var overrun string
	if excessDuration := requiredDuration - lp.clock.Until(planTime); excessDuration > 0 {
		overrun = fmt.Sprintf("overruns by %v, ", excessDuration.Round(time.Second))
		planOverrun = excessDuration
		if !lp.planOverrunSent {
			lp.pushEvent("planoverrun")
			lp.planOverrunSent = true
		}
	}

	planStart = planner.Start(plan)
	planEnd = planner.End(plan)
	lp.log.DEBUG.Printf("plan: charge %v between %v until %v (%smargin: %v, power: %.0fW, avg cost: %.3f)",
		planner.Duration(plan).Round(time.Second), planStart.Round(time.Second).Local(), planTime.Round(time.Second).Local(), overrun, margin,
		maxPower, planner.AverageCost(plan))

	// log plan
	for _, slot := range plan {
		lp.log.TRACE.Printf("  slot from: %v to %v cost %.3f", slot.Start.Round(time.Second).Local(), slot.End.Round(time.Second).Local(), slot.Value)
	}

	activeSlot := planner.SlotAt(lp.clock.Now(), plan)
	active = !activeSlot.End.IsZero()

	// the optimizer starts and stops by itself, the planner's rules below don't
	// apply. Its plan is active during a slot, while the deadline is critical and
	// through a short gap before its next slot. Late charging holds back slots of a schedule
	// solved before its room was used up.
	if optimized {
		hold := lp.lateChargingHold()
		active = active && !hold || lp.planDeadlineCritical()
		if !active && !hold && lp.optimizerPlanGap() {
			lp.log.DEBUG.Printf("plan: avoid re-start within %v, continuing until %s", tariff.SlotDuration, planStart.Round(time.Second).Local())
			active = true
		}
		if active && lp.planLocked.Id == 0 && isSocBased {
			lp.lockPlanGoal(planTime, int(goal), lp.getPlanId())
		}
		return active
	}

	if active {
		// short slots cost an extra start/stop cycle, defer them if a later slot follows anyway
		if slotRemaining := lp.clock.Until(activeSlot.End); !lp.planActive && slotRemaining < tariff.SlotDuration-time.Minute && planner.SlotHasLaterSuccessor(activeSlot, plan) {
			lp.log.DEBUG.Printf("plan: slot too short- ignoring remaining %v", slotRemaining.Round(time.Second))
			return false
		}

		// lock the goal when soc-based plan becomes active for the first time
		if lp.planLocked.Id == 0 && isSocBased {
			lp.lockPlanGoal(planTime, int(goal), lp.getPlanId())
		}

		// remember last active plan's slot end time
		lp.planSlotEnd = activeSlot.End
	} else if lp.planActive {
		// planner was active (any slot, not necessarily previous slot) and charge goal has not yet been met
		switch {
		case lp.clock.Now().After(planTime) && !planTime.IsZero():
			// if the plan did not (entirely) work, we may still be charging beyond plan end- in that case, continue charging
			// TODO check when schedule is implemented
			lp.log.DEBUG.Println("plan: continuing after target time")
			return true
		case lp.clock.Now().Before(lp.planSlotEnd) && !lp.planSlotEnd.IsZero() && requiredDuration > strategy.Precondition:
			// don't stop an already running slot if goal was not met
			lp.log.DEBUG.Printf("plan: continuing until end of slot at %s", lp.planSlotEnd.Round(time.Second).Local())
			return true
		case requiredDuration < tariff.SlotDuration && requiredDuration > strategy.Precondition:
			lp.log.DEBUG.Printf("plan: continuing for remaining %v", requiredDuration.Round(time.Second))
			return true
		case lp.clock.Until(planStart) < tariff.SlotDuration-time.Minute:
			lp.log.DEBUG.Printf("plan: avoid re-start within %v, continuing for remaining %v", tariff.SlotDuration, lp.clock.Until(planStart).Round(time.Second))
			return true
		case strategy.Continuous && requiredDuration > strategy.Precondition:
			lp.log.DEBUG.Printf("plan: ignoring restart at %s for continuous charging", planStart.Round(time.Second).Local())
			planStart = lp.clock.Now()
			planEnd = planStart.Add(requiredDuration)
			return true
		}
	}

	return active
}
