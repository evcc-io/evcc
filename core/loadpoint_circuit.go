package core

// circuit ranks order loads competing for circuit headroom, a higher rank is served first
// https://github.com/evcc-io/evcc/issues/37336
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
