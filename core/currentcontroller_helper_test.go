package core

import "github.com/evcc-io/evcc/util/grid"

// currentController wraps a loadpoint in a CurrentController for current-domain unit tests
func currentController(lp *Loadpoint) *CurrentController {
	if ctrl, ok := lp.chargeController.(*CurrentController); ok {
		return ctrl
	}
	ctrl := newCurrentController(lp)
	lp.chargeController = ctrl
	return ctrl
}

// syncCharger syncs the controller with the charger state
func syncCharger(lp *Loadpoint) error {
	_, err := currentController(lp).syncCharger()
	return err
}

// pvMaxCurrent returns the pv target as the current the controller applies on the phases
// it reconciled for the surplus, for tests stating their expectations in the current domain
func (lp *Loadpoint) pvMaxCurrent(sitePower, batteryPower float64, batteryBuffered, batteryStart bool) float64 {
	c := currentController(lp)
	c.resetSurplus()

	power := lp.pvTargetPower(c, sitePower, batteryPower, batteryBuffered, batteryStart)

	if c.surplus != nil {
		surplus := *c.surplus
		c.surplus = nil

		if c.hasPhaseSwitching() && c.phaseSwitchCompleted() {
			c.pvScalePhases(surplus, c.effectiveMinCurrent(), c.effectiveMaxCurrent(), c.mayDisable)
		}
	}

	if power <= 0 {
		return 0
	}

	current := grid.PowerToCurrent(power, c.ActivePhases())
	return min(max(current, c.effectiveMinCurrent()), c.effectiveMaxCurrent())
}
