package core

import (
	"github.com/evcc-io/evcc/util/grid"
)

// circuit ranks order loads competing for circuit headroom, a higher rank is served first
const (
	rankFlexible = 0    // smart charging without plan, sheds for the battery
	rankBattery  = 1000 // battery grid charging
	rankFixed    = 2000 // now, plan, min soc or the min current of always charge, served before the battery
)

// circuitRank returns the loadpoint's rank for circuit headroom when requesting current, the priority orders within a tier.
// Always charge guarantees min current only, the surplus above it is flexible.
func (lp *Loadpoint) circuitRank(current float64) int {
	rank := rankFlexible
	if lp.IsFastChargingActive() || lp.GetAlwaysCharge().Active() && current <= lp.effectiveMinCurrent() {
		rank = rankFixed
	}
	return rank + lp.EffectivePriority()
}

// circuitLimit returns the current the circuit grants a request at rank
func (lp *Loadpoint) circuitLimit(rank int, current, actualCurrent float64) float64 {
	currentLimit := lp.circuit.ValidateCurrent(rank, actualCurrent, current)

	activePhases := lp.ActivePhases()
	requestedPower := grid.CurrentToPower(current, activePhases)
	powerLimit := lp.circuit.ValidatePower(rank, lp.chargePower, requestedPower)

	// avoid float round trip through power if the circuit does not cap
	limited := currentLimit
	if powerLimit < requestedPower {
		limited = min(limited, grid.PowerToCurrent(powerLimit, activePhases))
	}
	limited = lp.roundedCurrent(limited)
	if minCurrent := lp.effectiveMinCurrent(); limited < minCurrent && current >= minCurrent {
		// a charging loadpoint measures below its nominal request, so on a full circuit the gap
		// alone would cap it below min current; keep min current unless the circuit is actually over limit
		minPower := grid.CurrentToPower(minCurrent, activePhases)
		if lp.charging() && lp.offeredCurrent >= minCurrent &&
			lp.circuit.ValidateCurrent(rank, minCurrent, minCurrent) >= minCurrent &&
			lp.circuit.ValidatePower(rank, minPower, minPower) >= minPower {
			limited = lp.roundedCurrent(minCurrent)
		} else {
			lp.log.DEBUG.Printf("circuit limit %.3gA below min current %.3gA", limited, minCurrent)
		}
	}

	return limited
}

// setCircuitDemand reserves circuit headroom against lower ranked loads: the requested current
// the circuit limited, and the granted current the vehicle does not draw yet
func (lp *Loadpoint) setCircuitDemand(rank int, current, limited, actualCurrent float64) {
	// below min current the loadpoint pauses
	granted := limited
	if granted < lp.effectiveMinCurrent() {
		granted = 0
	}

	// a vehicle that left its offer unused reserves nothing until it charges or disconnects,
	// lower ranked loads would shed for it and return over and over
	ranked := lp.circuitRank(lp.effectiveMinCurrent())
	switch {
	case lp.charging() || !lp.connected():
		lp.circuitDeclined = false
	case lp.enabled && lp.phaseSwitchCompleted() && lp.clock.Since(lp.chargerSwitched) > chargerSwitchDuration:
		lp.circuitDeclined = true
	case ranked != lp.circuitRanked:
		// a disabled loadpoint asks anew at a changed rank, like after a mode change
		lp.circuitDeclined = false
	}
	lp.circuitRanked = ranked

	activePhases := lp.ActivePhases()

	var request float64
	if current > granted && !lp.circuitDeclined && (!lp.charging() || lp.drawsOffer(actualCurrent, activePhases)) {
		request = grid.CurrentToPower(current, activePhases)
	}

	// a raised offer stays reserved until the vehicle draws it, a lower ranked load would take it back otherwise.
	// The same grant repeated, like for a charger that fails to enable, does not extend the reservation
	if granted > lp.circuitGrantedMax {
		lp.circuitGranted = lp.clock.Now()
	}
	lp.circuitGrantedMax = granted

	var grant float64
	if lp.clock.Since(lp.circuitGranted) < chargerSwitchDuration {
		grant = grid.CurrentToPower(granted, activePhases)
	}

	lp.circuit.SetDemand(lp, rank, request, grant, activePhases)
}

// drawsOffer reports whether the vehicle uses its offer. A vehicle drawing less needs no more,
// its measurement gap is not denied by the circuit
func (lp *Loadpoint) drawsOffer(actualCurrent float64, activePhases int) bool {
	if lp.chargeCurrents == nil {
		// without measured currents the offer counts as drawn, use power
		return lp.chargePower >= 0.9*grid.CurrentToPower(lp.offeredCurrent, activePhases)
	}

	return actualCurrent+1 >= lp.offeredCurrent
}
