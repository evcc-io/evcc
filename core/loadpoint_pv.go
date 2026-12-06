package core

import (
	"math"
	"time"

	"github.com/evcc-io/evcc/api"
)

// projectPhaseSwitch returns site power and min power after a pending scale down to the reachable
// phases: the loadpoint drops from its current draw, at least min power, to the reachable min power.
// At 1p the phase timer can only be a scale up, which leaves site power as it is.
func (lp *Loadpoint) projectPhaseSwitch(ctrl *CurrentController, env Envelope, sitePower float64) (float64, float64) {
	// a disabled charger starts on its min phases unless surplus covers more, see pvEnablePhases
	if !env.Enabled {
		return sitePower, env.EffectiveMin
	}

	// read live: boostPower may have expired the phase timer after the snapshot
	if ctrl.phaseScalePending() && env.ActivePhases > 1 {
		// site power loses the current draw, at least min power on all phases, and gains the reachable min power
		return sitePower - (max(lp.chargePower, env.ActiveMin) - env.ReachableMin), env.ReachableMin
	}
	return sitePower, env.ActiveMin
}

// batteryTolerance returns the power margin covering the battery controller's regulation accuracy
func (lp *Loadpoint) batteryTolerance() float64 {
	return math.Max(100, math.Abs(lp.site.GetResidualPower()))
}

// boostPower returns the additional power that the loadpoint should draw from the battery
func (lp *Loadpoint) boostPower(ctrl *CurrentController, env Envelope, batteryPower float64) float64 {
	boost := lp.GetBatteryBoost()
	if boost == boostDisabled || boost == boostHold {
		return 0
	}

	// push demand to drain battery (at least 100W)
	delta := lp.batteryTolerance()

	if env.Coarse {
		// add step power to delta to make sure to step up to the next full amp
		// just using the step power as delta is not enough because this will result
		// in a too low current when there is a bit remaining grid consumption due to the accuracy
		// of the battery controller
		delta += env.Step
	}

	// bridge the power gap between 1p max and 3p min so pvScalePhases can trigger a scale-up
	if lp.site.GetBatteryMaxDischargePower() != nil {
		delta += ctrl.phaseSwitchGapPower()
	}

	// start boosting by setting maximum power
	if boost == boostStart {
		delta = lp.EffectiveMaxPower()

		// expire timers
		ctrl.expirePhaseTimer()
		lp.pvTimer = elapsed

		if lp.charging() {
			lp.setBatteryBoost(boostContinue)
		}
	}

	if maxDischargePower := lp.site.GetBatteryMaxDischargePower(); maxDischargePower != nil {
		// limit delta to what the battery can still provide
		delta = min(delta, max(0, *maxDischargePower-batteryPower))
	}

	res := max(0, batteryPower) + delta + lp.site.GetResidualPower()
	lp.log.DEBUG.Printf("pv charge battery boost: %.0fW = -%.0fW battery - %.0fW boost - %.0fW residual", -res, max(0, batteryPower), delta, lp.site.GetResidualPower())

	return res
}

// batterySupported indicates that the home battery holds charging at min power.
// Support ends once the battery is maxed out: the balance it has to cover exceeds
// the pv disable threshold or its discharge limit would be exceeded (issue #32151).
func (lp *Loadpoint) batterySupported(ctrl *CurrentController, env Envelope, sitePower, batteryPower float64, batteryBuffered, batteryStart bool) bool {
	// a session the welcome charge started is not surplus charging the battery should sustain
	if !batteryStart && !(batteryBuffered && lp.charging() && lp.welcomeUntil.IsZero()) {
		return false
	}

	// grid import while the battery discharges, net of residual power and controller tolerance
	demand, minPower := lp.projectPhaseSwitch(ctrl, env, sitePower-batteryPower-lp.site.GetResidualPower()-lp.batteryTolerance())
	if demand > lp.pvDisableThreshold(minPower, batteryPower) {
		lp.log.DEBUG.Printf("battery support: %.0fW grid import", demand)
		return false
	}

	if maxPower := lp.site.GetBatteryMaxDischargePower(); maxPower != nil {
		expected := batteryPower
		if !lp.charging() {
			expected += minPower
		}

		if expected > *maxPower {
			lp.log.DEBUG.Printf("battery support: %.0fW exceeds %.0fW max discharge power", expected, *maxPower)
			return false
		}
	}

	// the disable timer only runs while enabled, a disabled loadpoint shares the timer with enable
	if env.Enabled {
		lp.resetPVTimer("disable")
	}

	return true
}

// customThresholds indicates manually configured enable/disable thresholds that take precedence over the solar share
func (lp *Loadpoint) customThresholds() bool {
	return lp.Enable.Threshold != 0 || lp.Disable.Threshold != 0
}

// effectiveSolarShare returns the solar share. Below prioritySoc a discharging battery
// must not cover the non-solar part of the min power, so all of it must be surplus.
func (lp *Loadpoint) effectiveSolarShare(batteryPower float64) float64 {
	// the optimizer plans grid use itself, the solar share setting is disabled then
	if lp.activeSuggestion() != nil {
		return 1
	}
	share := lp.GetSolarShare()
	if share < 1 && batteryPower > 0 && lp.GetBatteryBoost() == boostDisabled &&
		lp.site.GetBatterySoc() < lp.site.GetPrioritySoc() {
		return 1
	}
	return share
}

// pvDisableThreshold returns the pv disable switch point, derived from the solar share unless
// custom thresholds are configured. minPower is the min power charging is expected to continue at.
func (lp *Loadpoint) pvDisableThreshold(minPower, batteryPower float64) float64 {
	if lp.customThresholds() {
		return lp.Disable.Threshold
	}
	// allow grid import for the non-solar part of the min power
	return (1 - lp.effectiveSolarShare(batteryPower)) * minPower
}

// pvEnableDecision returns the pv enable switch point and whether charging should start,
// derived from the solar share unless custom thresholds are configured.
// The threshold accounts for the loadpoint's own power, so site power <= threshold is the decision.
func (lp *Loadpoint) pvEnableDecision(effectivePower, minPower, sitePower, batteryPower float64) (float64, bool) {
	threshold := lp.Enable.Threshold
	if !lp.customThresholds() {
		// require the solar share of the min power to come from surplus
		threshold = effectivePower - lp.effectiveSolarShare(batteryPower)*minPower
	} else if threshold == 0 {
		threshold = effectivePower - minPower
	}
	return threshold, sitePower <= threshold
}

// pvTargetPower calculates the target charging power for smart mode (0 disables)
func (lp *Loadpoint) pvTargetPower(ctrl *CurrentController, sitePower, batteryPower float64, batteryBuffered, batteryStart bool) float64 {
	// snapshot the controller's capabilities once per cycle
	env := ctrl.Envelope()
	minPower := env.ActiveMin
	maxPower := env.Max
	reachableMinPower := env.ReachableMin
	alwaysCharge := lp.GetAlwaysCharge().Active()

	// always charge and the battery conditions hold charging at min power, no disable can follow
	battery := lp.GetBatteryBoost() == boostContinue || lp.batterySupported(ctrl, env, sitePower, batteryPower, batteryBuffered, batteryStart)
	mayDisable := !alwaysCharge && !battery

	// push demand to drain battery
	sitePower -= lp.boostPower(ctrl, env, batteryPower)

	// provide surplus for phase reconciliation by the controller
	ctrl.Prepare(sitePower, mayDisable)

	// a disabled charger decides its start on the phases it switches to when enabled
	enablePhases := ctrl.pvEnablePhases(sitePower, func(minPower float64) bool {
		_, enable := lp.pvEnableDecision(0, minPower, sitePower, batteryPower)
		return enable
	})
	activePhases := env.ActivePhases
	if enablePhases > 0 {
		activePhases = enablePhases
		minPower = ctrl.minPower(enablePhases)
		reachableMinPower = minPower
	} else if !env.Enabled {
		// the charger is enabled on its current phases
		reachableMinPower = minPower
	}

	// calculate target charge power from delta power and actual power
	availablePower := env.Effective - sitePower
	targetPower := max(availablePower, 0)

	// surplus confirms a session the welcome charge started
	if targetPower >= minPower {
		lp.welcomeUntil = time.Time{}
	}

	// with always charge or under special conditions return at least min power
	if (alwaysCharge || battery) && targetPower < minPower {
		lp.log.DEBUG.Printf("pv charge power: min %.0fW > %.0fW (%.0fW @ %dp, battery: %t)", minPower, targetPower, sitePower, activePhases, battery)
		// battery support is budgeted for the start phases, always charge starts on any phases
		if !ctrl.pvEnableScalePhases(enablePhases) && !alwaysCharge {
			return 0
		}
		return reachableMinPower
	}

	lp.log.DEBUG.Printf("pv charge power: %.0fW = %.0fW - %.0fW (@ %dp)", targetPower, env.Effective, sitePower, activePhases)

	if !alwaysCharge && env.Enabled && targetPower < minPower {
		projectedSitePower, projectedMinPower := lp.projectPhaseSwitch(ctrl, env, sitePower)
		// a continuous device consuming less than its min power demand keeps the
		// remainder out of site power, hiding insufficient surplus until it ramps
		// up (#32282). Project the shortfall towards min power into the gate.
		if lp.chargerHasFeature(api.Continuous) {
			projectedSitePower += max(0, env.EffectiveMin-lp.chargePower)
		}

		disableThreshold := lp.pvDisableThreshold(projectedMinPower, batteryPower)

		// kick off disable sequence, unless climater keep-alive is holding
		// charging at min power — otherwise the "pausing soon" badge would
		// flash on/off forever while climater is active (issue #29834).
		if projectedSitePower >= disableThreshold && !lp.vehicleClimateActive() {
			lp.log.DEBUG.Printf("projected site power %.0fW >= %.0fW disable threshold", projectedSitePower, disableThreshold)

			if lp.pvTimer.IsZero() {
				lp.log.DEBUG.Printf("pv disable timer start: %v", lp.GetDisableDelay())
				lp.pvTimer = lp.clock.Now()
			}

			lp.publishTimer(pvTimer, lp.GetDisableDelay(), pvDisable)

			elapsed := lp.clock.Since(lp.pvTimer)
			if elapsed >= lp.GetDisableDelay() {
				lp.log.DEBUG.Println("pv disable timer elapsed")

				// reset timer to prevent immediate charger re-enabling
				lp.resetPVTimer()

				return 0
			}

			// suppress duplicate log message after timer started
			if elapsed > time.Second {
				lp.log.DEBUG.Printf("pv disable timer remaining: %v", (lp.GetDisableDelay() - elapsed).Round(time.Second))
			}
		} else {
			// reset timer
			lp.resetPVTimer("disable")
			lp.welcomeUntil = time.Time{}
		}

		// lp.log.DEBUG.Println("pv disable timer: keep enabled")
		return reachableMinPower
	}

	if !alwaysCharge && !env.Enabled {
		enableThreshold, shouldEnable := lp.pvEnableDecision(env.Effective, minPower, sitePower, batteryPower)

		// kick off enable sequence
		if shouldEnable {
			lp.log.DEBUG.Printf("site power %.0fW <= %.0fW enable threshold", sitePower, enableThreshold)

			if lp.pvTimer.IsZero() {
				lp.log.DEBUG.Printf("pv enable timer start: %v", lp.GetEnableDelay())
				lp.pvTimer = lp.clock.Now()
			}

			lp.publishTimer(pvTimer, lp.GetEnableDelay(), pvEnable)

			elapsed := lp.clock.Since(lp.pvTimer)
			if elapsed >= lp.GetEnableDelay() {
				// enabling on the wrong phases would draw more than the surplus allows, retry next cycle
				if !ctrl.pvEnableScalePhases(enablePhases) {
					return 0
				}

				lp.log.DEBUG.Println("pv enable timer elapsed")

				// reset timer to prevent immediate charger re-disabling
				lp.resetPVTimer()

				return reachableMinPower
			}

			// suppress duplicate log message after timer started
			if elapsed > time.Second {
				lp.log.DEBUG.Printf("pv enable timer remaining: %v", (lp.GetEnableDelay() - elapsed).Round(time.Second))
			}
		} else {
			// reset timer
			lp.resetPVTimer("enable")
		}

		// lp.log.DEBUG.Println("pv enable timer: keep disabled")
		return 0
	}

	// reset timer to disabled state
	lp.resetPVTimer()

	// always charge enables a disabled charger at min power, the next cycle ramps up on the new phases
	if enablePhases > 0 {
		ctrl.pvEnableScalePhases(enablePhases)
		return minPower
	}

	// cap at maximum power
	return min(targetPower, maxPower)
}
