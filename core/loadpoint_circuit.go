package core

import (
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util/grid"
)

// circuit ranks order loads competing for circuit headroom, a higher rank is served first
const (
	rankFlexible = 0    // smart charging without plan
	rankFixed    = 2000 // now, plan, min soc or the min current of always charge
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
	minCurrent := lp.effectiveMinCurrent()
	activePhases := lp.ActivePhases()

	// below min current the loadpoint pauses
	granted := limited
	if granted < minCurrent {
		granted = 0
	}

	var drawn float64
	if lp.charging() {
		drawn = actualCurrent
		if lp.chargeCurrents == nil {
			// without measured currents the offer counts as drawn, use power
			drawn = grid.PowerToCurrent(lp.chargePower, activePhases)
		}
	}
	// measurements run below the nominal offer
	unused := drawn+1 < 0.95*lp.offeredCurrent

	// a raised offer stays reserved until the vehicle draws it, a lower ranked load would take it back otherwise.
	// Only a new high extends the reservation, not a repeated or fluctuating grant
	switch {
	case granted == 0, granted < lp.offeredCurrent && !unused:
		// the vehicle follows the reduced offer, a later raise counts as new
		lp.circuitGrantedMax = granted
	case granted > lp.circuitGrantedMax:
		lp.circuitGrantedMax = granted
		lp.circuitGranted = lp.clock.Now()
	}
	settled := lp.clock.Since(lp.circuitGranted) >= chargerSwitchDuration

	// a vehicle that left its offer unused asks for no more than it draws, until it draws more or disconnects.
	// Lower ranked loads would shed for it and return over and over
	ranked := lp.circuitRank(minCurrent)
	switch {
	case !lp.connected() || lp.circuitDeclined && drawn > lp.circuitDrawn+1:
		lp.circuitDeclined = false
	case lp.enabled && unused && settled && lp.phaseSwitchCompleted() && lp.clock.Since(lp.chargerSwitched) > chargerSwitchDuration:
		lp.circuitDeclined, lp.circuitDrawn = true, drawn
	case ranked != lp.circuitRanked:
		// a disabled loadpoint asks anew at a changed rank, like after a mode change
		lp.circuitDeclined = false
	}
	lp.circuitRanked = ranked

	want := current
	if lp.circuitDeclined {
		want = min(want, lp.circuitDrawn)
	}

	demand := api.CircuitDemand{
		Rank:   rank,
		Phases: activePhases,
		Min:    grid.CurrentToPower(minCurrent, activePhases),
	}
	// always charge holds its min current at a higher rank
	if ranked > rank {
		demand.Keep = demand.Min
	}
	// a charging vehicle that draws less than its offer needs no more, its measurement gap is not denied
	if want > granted && !(lp.charging() && unused) {
		demand.Request = grid.CurrentToPower(want, activePhases)
	}
	if !settled {
		demand.Grant = grid.CurrentToPower(min(granted, want), activePhases)
	}

	lp.circuit.SetDemand(lp, demand)
}
