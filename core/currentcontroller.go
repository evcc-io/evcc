package core

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/util/grid"
	"github.com/evcc-io/evcc/util/modbus"
)

// minActiveCurrent is the minimum current at which a phase is treated as active
const minActiveCurrent = 1.0

type CurrentController struct {
	lp *Loadpoint

	// controller state, guarded by the loadpoint's mutex
	enabled         bool      // Charger enabled state
	phases          int       // Charger enabled phases
	offeredCurrent  float64   // Charger current limit
	phaseTimer      time.Time // 1p3p switch timer
	chargerSwitched time.Time // Charger enabled/disabled timestamp
	minCurrent      float64   // PV mode: start current	Min+PV mode: min current
	maxCurrent      float64   // Max allowed current. Physically ensured by the charger
	chargeCurrents  []float64 // Phase currents
	surplus         *float64  // Surplus power for phase reconciliation, valid for current cycle only
	mayDisable      bool      // insufficient surplus may stop charging via the pv disable timer

	phasesConfigured int       // Charger configured phase mode 0/1/3
	measuredPhases   int       // Charger physically measured phases
	phasesSwitched   time.Time // Phase switch timestamp
}

func newCurrentController(lp *Loadpoint) *CurrentController {
	return &CurrentController{lp: lp}
}

// ctrl returns the loadpoint's charge controller
func (lp *Loadpoint) ctrl() *CurrentController {
	ctrl, _ := lp.chargeController.(*CurrentController)
	return ctrl
}

// getPhases returns the enabled phases
func (c *CurrentController) getPhases() int {
	c.lp.RLock()
	defer c.lp.RUnlock()
	return c.phases
}

func (c *CurrentController) shouldBeConsistent() bool {
	return c.chargerUpdateCompleted() && c.phaseSwitchCompleted()
}

// chargerUpdateCompleted returns true if enable command should be already processed by the charger (so we can try to sync charger and loadpoint)
func (c *CurrentController) chargerUpdateCompleted() bool {
	return c.lp.clock.Since(c.chargerSwitched) > chargerSwitchDuration
}

func (c *CurrentController) setAndPublishEnabled(enabled bool) {
	if enabled != c.enabled {
		c.lp.log.DEBUG.Printf("charger %s", status[enabled])
		c.enabled = enabled
	}
	c.lp.publish(keys.Enabled, enabled)
}

// SetPower sets the charger to the given power target (0 disables).
// A positive target is clamped to the effective limits: a positive setpoint
// expresses that charging shall happen, hence a target below the feasible
// minimum charges at minimum power.
func (c *CurrentController) SetPower(power float64) error {
	// fixed phase configuration must match active phases before setting current
	if c.lp.connected() && c.scalePhasesRequired() {
		err := c.enforcePhases()
		if errors.Is(err, api.ErrNotAvailable) {
			// the charger cannot switch phases right now (e.g. EEBus charger
			// with an ISO 15118 vehicle). Adopt the configured phase count so
			// the switch is not re-attempted on every cycle (issue #29974).
			c.SetPhases(c.phasesConfigured)
			err = nil
		}
		return err
	}

	// surplus tracking: reconcile phases for the current surplus
	surplusTracking := c.surplus != nil
	if surplusTracking {
		surplus := *c.surplus
		c.surplus = nil

		if c.hasPhaseSwitching() && c.phaseSwitchCompleted() {
			c.pvScalePhases(surplus, c.effectiveMinCurrent(), c.effectiveMaxCurrent(), c.mayDisable)
		}
	}

	if power <= 0 {
		return c.setLimit(0)
	}

	// full envelope requested: scale up phases if possible
	if power >= c.MaxPower() {
		return c.fastCharging()
	}

	// bottom envelope requested: scale down phases if possible. surplus-tracking
	// targets are excluded as their phase scaling is subject to hysteresis above.
	if !surplusTracking && power <= c.reachableMinPower() {
		return c.minCharging()
	}

	current := grid.PowerToCurrent(power, c.ActivePhases())
	current = min(max(current, c.effectiveMinCurrent()), c.effectiveMaxCurrent())

	return c.setLimit(current)
}

// roundedCurrent rounds current down to full amps if charger or vehicle require it
func (c *CurrentController) roundedCurrent(current float64) float64 {
	// full amps only?
	if c.coarseCurrent() {
		current = math.Trunc(current)
	}
	return current
}

// coarseCurrent returns true if charger or vehicle require full amp steps
func (c *CurrentController) coarseCurrent() bool {
	fine := api.HasCap[api.ChargerEx](c.lp.charger) || api.HasCap[api.PowerController](c.lp.charger)
	return !fine || c.lp.vehicleHasFeature(api.CoarseCurrent)
}

// actualMaxChargeCurrent returns the maximum of all phase currents.
// If currents not measured falls back to offered current.
func (c *CurrentController) actualMaxChargeCurrent() float64 {
	// the charger may start drawing its offer any time, keep it reserved
	if c.chargeCurrents == nil {
		return c.offeredCurrent
	}
	current := max(c.chargeCurrents[0], c.chargeCurrents[1], c.chargeCurrents[2])
	// measurements drop to ~0 while phases switch, reserve the offered current
	if c.enabled && !c.phaseSwitchCompleted() {
		current = max(current, c.offeredCurrent)
	}
	return current
}

// publishOfferedCurrent publishes the current offered current
func (c *CurrentController) publishOfferedCurrent() {
	c.updateOfferedCurrent(c.offeredCurrent)
}

// updateOfferedCurrent publishes the offered current and updates the dummy
// charge meter's charge power if the charge meter was replaced by a dummy.
// It assumes that the charge meter cannot consume more than total household consumption.
func (c *CurrentController) updateOfferedCurrent(current float64) {
	published := current
	if !c.enabled {
		published = 0
	}
	c.lp.publish(keys.OfferedCurrent, published)

	if c.lp.chargeMeter != nil && c.lp.chargeMeter.fake != nil {
		power := grid.CurrentToPower(current, c.ActivePhases())

		// if disabled we cannot be charging
		if !c.enabled || !c.lp.charging() {
			power = 0
		}

		c.lp.chargeMeter.fake.SetPower(power)
	}
}

// updateChargeCurrents reads the phase currents from the charge meter
func (c *CurrentController) updateChargeCurrents() {
	c.chargeCurrents = nil

	if phaseMeter, ok := api.Cap[api.PhaseCurrents](c.lp.chargeMeter); ok {
		if err := backoff.Retry(func() error {
			i1, i2, i3, err := phaseMeter.Currents()
			if err != nil {
				if errors.Is(err, api.ErrNotAvailable) {
					err = backoff.Permanent(err)
				}
				return err
			}

			c.lp.Lock()
			c.chargeCurrents = []float64{i1, i2, i3}
			c.lp.Unlock()

			c.lp.log.DEBUG.Printf("charge currents: %.3gA", c.chargeCurrents)
			c.lp.publish(keys.ChargeCurrents, c.chargeCurrents)

			return nil
		}, modbus.Backoff()); err != nil && !errors.Is(err, api.ErrNotAvailable) {
			c.lp.log.ERROR.Printf("charge currents: %v", err)
		}
	}
}

// phasesFromChargeCurrents uses PhaseCurrents interface to count phases with current >=1A
func (c *CurrentController) phasesFromChargeCurrents() {
	if c.chargeCurrents == nil {
		return
	}

	if c.lp.charging() && c.phaseSwitchCompleted() {
		var phases int
		for _, i := range c.chargeCurrents {
			if i > minActiveCurrent {
				phases++
			}
		}

		// single phase loads in IT grids draw current on two line conductors
		if grid.NoNeutral() && phases == 2 {
			phases = 1
		}

		if phases >= 1 {
			c.lp.Lock()
			c.measuredPhases = phases
			c.lp.Unlock()

			c.lp.log.DEBUG.Printf("detected active phases: %dp", phases)
			c.lp.publish(keys.PhasesActive, phases)
		}
	}
}

func (c *CurrentController) setMinCurrent() error {
	return c.setLimit(c.effectiveMinCurrent())
}

// Prepare arms the phase reconciliation of the next SetPower call with the pv surplus (consumed once)
// and whether insufficient surplus may stop charging via the pv disable timer
func (c *CurrentController) Prepare(surplus float64, mayDisable bool) {
	c.surplus = &surplus
	c.mayDisable = mayDisable
}

// resetSurplus discards a stale surplus from an aborted cycle
func (c *CurrentController) resetSurplus() {
	c.surplus = nil
}

// expirePhaseTimer forces the phase scale timer to elapse
func (c *CurrentController) expirePhaseTimer() {
	if c.hasPhaseSwitching() {
		c.phaseTimer = elapsed
	}
}

// setLimit applies charger current limits and enables/disables accordingly
func (c *CurrentController) setLimit(current float64) error {
	current = c.roundedCurrent(current)

	// apply circuit limits
	if c.lp.circuit != nil {
		currentLimit := c.lp.circuit.ValidateCurrent(c.actualMaxChargeCurrent(), current)

		activePhases := c.ActivePhases()
		requestedPower := grid.CurrentToPower(current, activePhases)
		powerLimit := c.lp.circuit.ValidatePower(c.lp.chargePower, requestedPower)

		// avoid float round trip through power if the circuit does not cap
		limited := currentLimit
		if powerLimit < requestedPower {
			limited = min(limited, grid.PowerToCurrent(powerLimit, activePhases))
		}
		limited = c.roundedCurrent(limited)
		if minCurrent := c.effectiveMinCurrent(); limited < minCurrent && current >= minCurrent {
			// a charging loadpoint measures below its nominal request, so on a full circuit the gap
			// alone would cap it below min current; keep min current unless the circuit is actually over limit
			minPower := grid.CurrentToPower(minCurrent, activePhases)
			if c.lp.charging() && c.offeredCurrent >= minCurrent &&
				c.lp.circuit.ValidateCurrent(minCurrent, minCurrent) >= minCurrent &&
				c.lp.circuit.ValidatePower(minPower, minPower) >= minPower {
				limited = c.roundedCurrent(minCurrent)
			} else {
				c.lp.log.DEBUG.Printf("circuit limit %.3gA below min current %.3gA", limited, minCurrent)
			}
		}
		current = limited
	}

	// https://github.com/evcc-io/evcc/issues/16309
	effMinCurrent := c.effectiveMinCurrent()
	if effMaxCurrent := c.effectiveMaxCurrent(); effMinCurrent > effMaxCurrent {
		return fmt.Errorf("invalid config: min current %.3gA exceeds max current %.3gA", effMinCurrent, effMaxCurrent)
	}

	// set current
	if current != c.offeredCurrent && current >= effMinCurrent {
		var err error
		if pc, ok := api.Cap[api.PowerController](c.lp.charger); ok {
			// natively power-controlled charger
			err = pc.SetPower(grid.CurrentToPower(current, c.ActivePhases()))
		} else if charger, ok := api.Cap[api.ChargerEx](c.lp.charger); ok {
			err = charger.MaxCurrentMillis(current)
		} else {
			var ctrl api.CurrentController
			if cc, ok := api.Cap[api.CurrentController](c.lp.charger); ok {
				ctrl = cc
			} else if rv := reflect.Indirect(reflect.ValueOf(c.lp.charger)); rv.IsValid() && rv.Kind() == reflect.Struct {
				for _, field := range rv.Fields() {
					if field.CanInterface() {
						if cc, ok := api.Cap[api.CurrentController](field.Interface()); ok {
							ctrl = cc
							break
						}
					}
				}
			}

			if ctrl != nil {
				err = ctrl.MaxCurrent(int64(current))
			} else {
				err = api.ErrNotAvailable
			}
		}

		if err != nil {
			v := c.lp.GetVehicle()
			if vv, ok := api.Cap[api.Resurrector](v); ok && errors.Is(err, api.ErrAsleep) && !hasFeature(v, api.WakeUpDisabled) {
				// https://github.com/evcc-io/evcc/issues/8254
				// wakeup vehicle
				c.lp.log.DEBUG.Printf("set charge current limit: waking up vehicle")
				if err := vv.WakeUp(); err != nil {
					return fmt.Errorf("wake-up vehicle: %w", err)
				}
			}

			return fmt.Errorf("set charge current limit %.3gA: %w", current, err)
		}

		c.lp.log.DEBUG.Printf("set charge current limit: %.3gA", current)
		c.offeredCurrent = current
		c.updateOfferedCurrent(current)
	}

	// set enabled/disabled
	if enabled := current >= effMinCurrent; enabled != c.enabled {
		if err := c.lp.charger.Enable(enabled); err != nil {
			v := c.lp.GetVehicle()
			if vv, ok := api.Cap[api.Resurrector](v); enabled && ok && errors.Is(err, api.ErrAsleep) && !hasFeature(v, api.WakeUpDisabled) {
				// https://github.com/evcc-io/evcc/issues/8254
				// wakeup vehicle
				c.lp.log.DEBUG.Printf("charger %s: waking up vehicle", status[enabled])
				if err := vv.WakeUp(); err != nil {
					return fmt.Errorf("wake-up vehicle: %w", err)
				}
			}

			return fmt.Errorf("charger %s: %w", status[enabled], err)
		}

		c.setAndPublishEnabled(enabled)
		c.chargerSwitched = c.lp.clock.Now()

		// ensure we always re-set current when enabling charger
		if !enabled {
			c.offeredCurrent = 0
		}

		c.updateOfferedCurrent(current)

		// start/stop vehicle wake-up timer
		if enabled {
			c.lp.startWakeUpTimer()
		} else {
			c.lp.stopWakeUpTimer()
		}
	}

	return nil
}

// syncCharger updates charger status and synchronizes it with expectations.
// It reports whether a "charging while disabled" state was corrected so the
// caller's policy can react to the unexpected charging.
func (c *CurrentController) syncCharger() (bool, error) {
	enabled, err := c.lp.charger.Enabled()
	if err != nil {
		return false, fmt.Errorf("charger enabled: %w", err)
	}

	shouldBeConsistent := c.shouldBeConsistent()

	if shouldBeConsistent {
		defer func() {
			c.setAndPublishEnabled(enabled)
		}()
	}

	// #1: check charger logic, fix charger state if necessary (for chargers that start charging while being disabled).
	// A continuous device runs on its own schedule, so status C without evcc's enable is normal there.
	if !enabled && c.lp.charging() && c.phaseSwitchCompleted() && !c.lp.chargerHasFeature(api.Continuous) {
		c.lp.log.WARN.Println("charger logic error: disabled but charging")

		// treat as enabled when charging for further validations
		enabled = true

		if shouldBeConsistent {
			if err := c.lp.charger.Enable(true); err != nil { // also enable charger to correct internal state
				return false, fmt.Errorf("charger enable: %w", err)
			}

			return true, nil
		}
	}

	// #2: sync charger
	switch {
	case enabled && c.enabled:
		// sync max current
		var (
			current float64
			err     error
		)

		// use chargers actual set current if available
		cg, isCg := api.Cap[api.CurrentGetter](c.lp.charger)
		if isCg {
			if current, err = cg.GetMaxCurrent(); err == nil {
				// smallest adjustment most PWM-Controllers can do is: 100%÷256×0,6A = 0.234A
				if delta := math.Abs(c.offeredCurrent - current); delta > 0.23 {
					if shouldBeConsistent && delta >= 1 {
						c.lp.log.WARN.Printf("charger logic error: current mismatch (got %.3gA, expected %.3gA) - make sure your interval is at least 30s", current, c.offeredCurrent)
					}
					c.offeredCurrent = current
					c.publishOfferedCurrent()
				}
			} else if !loadpoint.AcceptableError(err) {
				return false, fmt.Errorf("charger get max current: %w", err)
			}
		}

		// use measured phase currents as fallback if charger does not provide max current or does not currently relay from vehicle (TWC3)
		if !isCg || errors.Is(err, api.ErrNotAvailable) {
			// validate if current too high by more than 1A (https://github.com/evcc-io/evcc/issues/14731)
			if current := c.actualMaxChargeCurrent(); current > c.offeredCurrent+1.0 {
				if shouldBeConsistent && !c.lp.chargerHasFeature(api.Heating) {
					c.lp.log.WARN.Printf("charger logic error: current mismatch (got %.3gA measured, expected %.3gA) - make sure your interval is at least 30s", current, c.offeredCurrent)
				}
				c.offeredCurrent = current
				c.publishOfferedCurrent()
			}
		}

		// sync phases
		if shouldBeConsistent {
			if err := c.syncChargerPhases(false); err != nil {
				return false, err
			}
		}

	case enabled == c.enabled:
		// sync disabled state, adopt phases so the next enable switches them
		// fixed phases would be switched back right away, see scalePhasesRequired
		if c.phasesConfigured == 0 && c.phaseSwitchCompleted() {
			if err := c.syncChargerPhases(true); err != nil {
				c.lp.log.ERROR.Println(err)
			}
		}

	case !enabled && !c.phaseSwitchCompleted():
		// some chargers (i.E. Easee in some configurations) disable themselves to be able to switch phases
		// -> enable charger
		if err := c.lp.charger.Enable(true); err != nil {
			return false, fmt.Errorf("charger enable: %w", err)
		}

	case shouldBeConsistent && (enabled || c.lp.connected()):
		// ignore disabled state if vehicle was disconnected (!c.enabled && !c.lp.connected)
		c.lp.log.WARN.Printf("charger out of sync: expected %vd, got %vd", status[c.enabled], status[enabled])
	}

	return false, nil
}
