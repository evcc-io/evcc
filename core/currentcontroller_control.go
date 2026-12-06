package core

import (
	"errors"
	"fmt"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util/grid"
)

// enforcePhases scales to the configured phases
func (c *CurrentController) enforcePhases() error {
	return c.scalePhases(c.phasesConfigured)
}

// effectiveCurrent returns the currently effective charging current
func (c *CurrentController) effectiveCurrent() float64 {
	if !c.lp.charging() {
		return 0
	}

	// adjust actual current for vehicles like Zoe where it remains below target
	if c.chargeCurrents != nil {
		cur := max(c.chargeCurrents[0], c.chargeCurrents[1], c.chargeCurrents[2])
		return min(cur+2.0, c.offeredCurrent)
	}

	return c.offeredCurrent
}

// scalePhasesRequired validates if fixed phase configuration matches enabled phases
func (c *CurrentController) scalePhasesRequired() bool {
	return c.hasPhaseSwitching() && c.phasesConfigured != 0 && c.phasesConfigured != c.getPhases()
}

// scalePhasesIfAvailable scales if api.PhaseSwitcher is available and allowed
func (c *CurrentController) scalePhasesIfAvailable(phases int) error {
	if c.phasesConfigured != 0 {
		phases = c.phasesConfigured
	}

	if c.hasPhaseSwitching() {
		return c.scalePhases(phases)
	}

	return nil
}

// scalePhases adjusts the number of active phases and returns the appropriate charging current.
// Returns api.ErrNotAvailable if api.PhaseSwitcher is not available.
func (c *CurrentController) scalePhases(phases int) error {
	cp, ok := api.Cap[api.PhaseSwitcher](c.lp.charger)
	if !ok {
		panic("charger does not implement api.PhaseSwitcher")
	}

	if c.getPhases() != phases {
		// drop to min current before scaling up so the 1p current is not applied to all phases
		if c.enabled && phases > 1 {
			if err := c.setLimit(c.effectiveMinCurrent()); err != nil {
				return err
			}
		}

		// switch phases
		if err := cp.Phases1p3p(phases); err != nil {
			return fmt.Errorf("switch phases: %w", err)
		}

		c.lp.log.DEBUG.Printf("switched phases: %dp", phases)

		// prevent premature measurement of active phases
		c.phasesSwitched = c.lp.clock.Now()

		// update setting and reset timer
		c.SetPhases(phases)

		// some vehicles may hang on phase switch
		c.lp.startWakeUpTimer()
	}

	return nil
}

// circuitAllowsPhases checks if the circuit power limit allows charging at minCurrent on phases
func (c *CurrentController) circuitAllowsPhases(phases int, minCurrent float64) bool {
	if c.lp.circuit == nil {
		return true
	}

	minPower := grid.CurrentToPower(minCurrent, phases)
	powerLimit := c.lp.circuit.ValidatePower(c.lp.chargePower, minPower)
	if powerLimit < minPower {
		c.lp.log.DEBUG.Printf("available circuit power %.0fW < %.0fW min %dp power", powerLimit, minPower, phases)
		return false
	}

	return true
}

// fastCharging scales to 3p if available and sets maximum current
func (c *CurrentController) fastCharging() error {
	waiting, err := c.fastChargingPhases()

	if !waiting {
		c.resetPhaseTimer()
	}

	if err != nil {
		return err
	}

	return c.setLimit(c.effectiveMaxCurrent())
}

// fastChargingPhases scales to 3p if load management allows and reports whether
// it is waiting for the scale up delay to elapse
func (c *CurrentController) fastChargingPhases() (bool, error) {
	if !c.hasPhaseSwitching() || !c.phaseSwitchCompleted() {
		return false, nil
	}

	if c.lp.circuit == nil {
		// ignore api.ErrNotAvailable: the phase switch could not be performed
		// right now, continue with the current phase configuration
		if err := c.scalePhasesIfAvailable(3); err != nil && !errors.Is(err, api.ErrNotAvailable) {
			return false, err
		}
		return false, nil
	}

	targetPhases := 3
	if !c.circuitAllowsPhases(3, c.effectiveMinCurrent()) {
		targetPhases = 1
	}

	if c.phasesConfigured != 0 {
		// user configured fixed phase count overrides automatic switching
		if c.phasesConfigured == 3 && targetPhases == 1 {
			c.lp.log.DEBUG.Printf("configured fixed phase count %dp prevents switching to 1p", c.phasesConfigured)
		}
		targetPhases = c.phasesConfigured
	}

	// use enabled phases- scalePhases compares against the same value
	phases := c.lp.GetPhases()

	// unknown phases (charger without api.PhaseGetter after restart): derive from measured phases while
	// charging, more than 1p measured implies 3p enabled. Without measurement establish target immediately.
	if phases == 0 {
		switch measured := c.GetMeasuredPhases(); {
		case measured == 1:
			phases = 1
		case measured > 1:
			phases = 3
		default:
			if err := c.scalePhases(targetPhases); err != nil && !errors.Is(err, api.ErrNotAvailable) {
				return false, err
			}
			return false, nil
		}
	}

	// scale down: immediate
	if targetPhases == 1 && phases == 3 {
		if err := c.scalePhases(1); err != nil && !errors.Is(err, api.ErrNotAvailable) {
			return false, err
		}
		return false, nil
	}

	// scale up: delayed and buffered against immediately undoing a scale down.
	// a fixed phase configuration is not subject to load management, hence no buffer.
	if targetPhases == 3 && phases == 1 &&
		(c.phasesConfigured == 3 || c.circuitAllowsPhases(3, phaseScaleUpBuffer*c.effectiveMinCurrent())) {
		if !c.phaseTimerElapsed(c.lp.GetEnableDelay(), phaseScale3p) {
			return true, nil
		}

		if err := c.scalePhases(3); err != nil && !errors.Is(err, api.ErrNotAvailable) {
			return false, err
		}
	}

	return false, nil
}

// minCharging scales to 1p if available and sets minimum current
func (c *CurrentController) minCharging() error {
	if c.hasPhaseSwitching() {
		// ignore api.ErrNotAvailable: the phase switch could not be performed
		// right now, continue with the current phase configuration
		if err := c.scalePhasesIfAvailable(1); err != nil && !errors.Is(err, api.ErrNotAvailable) {
			return err
		}
	}

	return c.setLimit(c.effectiveMinCurrent())
}

// pvScalePhases switches phases if necessary and returns number of phases switched to.
// mayDisable indicates that insufficient surplus can stop charging via the pv disable timer.
func (c *CurrentController) pvScalePhases(sitePower, minCurrent, maxCurrent float64, mayDisable bool) int {
	phases := c.lp.GetPhases()

	// observed phase state inconsistency
	// - https://github.com/evcc-io/evcc/issues/1572
	// - https://github.com/evcc-io/evcc/issues/2230
	// - https://github.com/evcc-io/evcc/issues/2613
	measuredPhases := c.GetMeasuredPhases()
	if phases > 0 && phases < measuredPhases {
		if c.chargerUpdateCompleted() && c.phaseSwitchCompleted() {
			c.lp.log.WARN.Printf("ignoring inconsistent phases: %dp < %dp observed active", phases, measuredPhases)
		}
		c.ResetMeasuredPhases()
	}

	// a disabled charger switches right before it is enabled, see pvEnablePhases
	if !c.enabled {
		if !c.phaseTimer.IsZero() {
			c.resetPhaseTimer()
		}
		return 0
	}

	var waiting, disable bool
	activePhases := c.ActivePhases()
	availablePower := c.lp.chargePower - sitePower
	scalable := activePhases > 1 && c.phasesConfigured < 3

	if scalable {
		insufficient := sitePower > 0 && grid.PowerToCurrent(availablePower, activePhases) < minCurrent
		if insufficient {
			c.lp.log.DEBUG.Printf("available power %.0fW < %.0fW min %dp threshold", availablePower, grid.CurrentToPower(minCurrent, activePhases), activePhases)
		}

		// scaling down only helps if 1p is sustainable, otherwise the loadpoint
		// disables once the phase timer elapses. Without a disable to wait
		// for, scaling down is the only way to reduce power (#33208).
		// Climater keep-alive suppresses the disable timer, checked last to avoid vehicle polling.
		useful := !mayDisable || grid.PowerToCurrent(availablePower, 1) >= minCurrent || c.lp.vehicleClimateActive()
		disable = insufficient && !useful
		if disable {
			c.lp.log.DEBUG.Printf("available power %.0fW < %.0fW min 1p threshold, disabling instead of scaling down", availablePower, grid.CurrentToPower(minCurrent, 1))
		}

		// scaling down also frees load management headroom for min power on activePhases
		scalable = insufficient || !c.circuitAllowsPhases(activePhases, minCurrent)
	}

	// scale down phases. The phase timer keeps running while 3p min is not covered,
	// whether 1p would be sustainable or not, so passing clouds cannot restart it (#34746)
	if scalable {
		if c.phaseTimerElapsed(c.lp.GetDisableDelay(), phaseScale1p) {
			if disable {
				c.lp.elapsePVTimer()
				return 0
			}

			if err := c.scalePhases(1); err != nil {
				// a charger may report it cannot switch phases right now
				// (api.ErrNotAvailable); assume a failed switch and stay silent
				if !errors.Is(err, api.ErrNotAvailable) {
					c.lp.log.ERROR.Println(err)
				}
				// switch did not complete - phase count is unchanged
				return phases
			}
			return 1
		}

		waiting = true
	}

	// load management may cap the 1p current far below the theoretical maximum
	if c.lp.circuit != nil {
		maxCurrent = c.lp.circuit.ValidateCurrent(c.actualMaxChargeCurrent(), maxCurrent)
	}

	maxPhases := c.MaxActivePhases()
	target1pCurrent := grid.PowerToCurrent(availablePower, 1)

	// scaling up is pointless unless load management allows min current and power on maxPhases
	scalable = maxPhases > 1 && phases < maxPhases && target1pCurrent > maxCurrent &&
		maxCurrent >= minCurrent && c.circuitAllowsPhases(maxPhases, minCurrent)

	// scale up phases
	if targetCurrent := grid.PowerToCurrent(availablePower, maxPhases); targetCurrent >= minCurrent && scalable {
		c.lp.log.DEBUG.Printf("available power %.0fW > %.0fW min %dp threshold", availablePower, grid.CurrentToPower(minCurrent, maxPhases), maxPhases)

		if c.phaseTimerElapsed(c.lp.GetEnableDelay(), phaseScale3p) {
			if err := c.scalePhases(3); err != nil {
				// a charger may report it cannot switch phases right now
				// (api.ErrNotAvailable); assume a failed switch and stay silent
				if !errors.Is(err, api.ErrNotAvailable) {
					c.lp.log.ERROR.Println(err)
				}
				// switch did not complete - phase count is unchanged
				return phases
			}
			return 3
		}

		waiting = true
	}

	// reset timer to disabled state
	if !waiting && !c.phaseTimer.IsZero() {
		c.resetPhaseTimer()
	}

	return 0
}

// pvEnablePhases returns the phases a disabled charger switches to before it is enabled,
// or 0 to keep its phases. Like scaling while charging, 3p needs its min current covered
// and 1p capped at max current, 1p is used otherwise.
// enable reports whether the loadpoint starts charging at the given min power.
func (c *CurrentController) pvEnablePhases(sitePower float64, enable func(minPower float64) bool) int {
	if c.enabled || !c.hasPhaseSwitching() || c.phasesConfigured != 0 {
		return 0
	}

	maxPhases := c.MaxActivePhases()
	if maxPhases <= 1 {
		return 0
	}

	minCurrent, maxCurrent := c.effectiveMinCurrent(), c.effectiveMaxCurrent()

	// load management may cap the 1p current far below the theoretical maximum
	if c.lp.circuit != nil {
		maxCurrent = c.lp.circuit.ValidateCurrent(c.actualMaxChargeCurrent(), maxCurrent)
	}

	availablePower := c.lp.chargePower - sitePower
	startMax := enable(grid.CurrentToPower(minCurrent, maxPhases)) && grid.PowerToCurrent(availablePower, maxPhases) >= minCurrent &&
		maxCurrent >= minCurrent && c.circuitAllowsPhases(maxPhases, minCurrent)

	switch phases := c.lp.GetPhases(); {
	case phases == 1 && startMax && grid.PowerToCurrent(availablePower, 1) > maxCurrent:
		return 3
	case phases != 1 && !startMax:
		return 1
	}

	return 0
}

// pvEnableScalePhases switches a disabled charger to the phases it is enabled on and returns if it succeeded
func (c *CurrentController) pvEnableScalePhases(phases int) bool {
	if phases == 0 {
		return true
	}

	// the previous switch has not settled yet
	if !c.phaseSwitchCompleted() {
		return false
	}

	err := c.scalePhases(phases)
	// a charger may report it cannot switch phases right now (api.ErrNotAvailable)
	if err != nil && !errors.Is(err, api.ErrNotAvailable) {
		c.lp.log.ERROR.Println(err)
	}

	return err == nil
}

// minPower returns the min power at the given phases, limited to the maximum active phases
func (c *CurrentController) minPower(phases int) float64 {
	return grid.CurrentToPower(c.effectiveMinCurrent(), min(phases, c.maxActivePhases()))
}
