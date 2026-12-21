package core

import (
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util/grid"
)

// circuit ranks order loads competing for circuit headroom, a higher rank is served first
const (
	rankFlexible = 0    // smart charging without plan, sheds for the battery
	rankBattery  = 1000 // battery grid charging
	rankFixed    = 2000 // now, plan, min soc or always charge, served before the battery
)

// circuitRank returns the loadpoint's rank for circuit headroom, the priority orders within a tier
func (lp *Loadpoint) circuitRank() int {
	rank := rankFlexible
	if lp.IsFastChargingActive() || lp.GetAlwaysCharge().Active() {
		rank = rankFixed
	}
	return rank + lp.EffectivePriority()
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
	if lp.charging() || !lp.connected() {
		lp.circuitDeclined = false
	} else if lp.enabled && lp.clock.Since(lp.chargerSwitched) > chargerSwitchDuration {
		lp.circuitDeclined = true
	}

	var deniedCurrent float64
	// a vehicle drawing more than 1A below its offer needs no more, its measurement gap is not denied
	if !lp.circuitDeclined && (!lp.charging() || actualCurrent+1 >= lp.offeredCurrent) {
		deniedCurrent = max(0, current-granted)
	}

	// a raised offer stays reserved until the vehicle draws it, a lower ranked load would take it back otherwise
	var pendingCurrent float64
	if lp.chargeCurrents != nil {
		if granted > 0 && (!lp.enabled || granted > lp.offeredCurrent) {
			lp.circuitGranted = lp.clock.Now()
		}
		if lp.clock.Since(lp.circuitGranted) < chargerSwitchDuration {
			pendingCurrent = max(0, granted-actualCurrent)
		}
	}

	activePhases := lp.ActivePhases()
	lp.circuit.SetDemand(lp, rank, api.CircuitDemand{
		Want:    grid.CurrentToPower(current, activePhases) - lp.chargePower,
		Denied:  grid.CurrentToPower(deniedCurrent, activePhases),
		Pending: grid.CurrentToPower(pendingCurrent, activePhases),
	}, api.CircuitDemand{
		Want:    current - actualCurrent,
		Denied:  deniedCurrent,
		Pending: pendingCurrent,
	})
}
