package core

import (
	"slices"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/tariff"
)

// shortcut: fixed time the loadpoints need to follow the slot budget, derive from interval and
// loadpoint count if slots still end above target
const gridPeakLag = time.Minute

// updateGridPeak derives the month's grid import peak from the grid meter's
// energy metrics and the resulting import target
func (site *Site) updateGridPeak() {
	var energy []*float64
	if c, ok := site.collectors[site.Meters.GridMeterRef]; ok {
		var err error
		if energy, err = c.DailyPeakEnergy(); err != nil {
			// continues with the last known peaks, if any
			site.log.ERROR.Printf("grid peak: %v", err)
		}
	}

	var peak float64
	days := make([]*float64, len(energy))
	for i, v := range energy {
		if v != nil {
			power := *v * 1e3 / tariff.SlotDuration.Hours()
			days[i] = &power
			peak = max(peak, power)
		}
	}

	// import of the running slot in Wh
	var (
		slotEnergy float64
		elapsed    time.Duration
		slotValid  bool
	)
	if c, ok := site.collectors[site.Meters.GridMeterRef]; ok {
		slotEnergy, elapsed, slotValid = c.SlotEnergy()
		slotEnergy *= 1e3
	}

	// the grid meter's values are what gets billed, they also cover times without evcc
	if site.gridMeter != nil {
		if m, ok := api.Cap[api.MeterPeakPower](site.gridMeter.Instance()); ok {
			if v, err := m.PeakPower(); err != nil {
				site.log.ERROR.Printf("grid peak: %v", err)
			} else {
				peak = v
			}
		}

		if m, ok := api.Cap[api.MeterDemandPower](site.gridMeter.Instance()); ok {
			if v, err := m.DemandPower(); err != nil {
				site.log.ERROR.Printf("grid peak: %v", err)
			} else if d := time.Since(time.Now().Truncate(tariff.SlotDuration)); d >= time.Minute {
				// at the start of a slot the meter may still report the previous one
				slotEnergy, elapsed, slotValid = v*tariff.SlotDuration.Hours(), d, true
			}
		}
	}

	// fast charging accepts a higher peak
	fast := slices.ContainsFunc(site.loadpoints, func(lp *Loadpoint) bool {
		return lp != nil && lp.GetMode() == api.ModeNow
	})

	site.Lock()
	var target float64
	if baseline := site.gridPeakBaseline; baseline > 0 && !fast {
		target = max(baseline, peak)
	}
	limit := target

	// a slot that imported above target so far must stay below it for the rest to keep its average
	if slotValid && target > 0 {
		// floor the time left, the loadpoints need it to follow
		remaining := max(tariff.SlotDuration-elapsed, gridPeakLag)
		budget := (target*tariff.SlotDuration.Hours() - slotEnergy) / remaining.Hours()
		// 0 means unlimited, an exhausted budget must not lift the limit
		limit = min(target, max(budget, 1))
	}

	changed := site.gridPeakTarget != target
	site.gridPeakTarget = target
	site.gridPeakLimit = limit
	site.Unlock()

	if limit < target {
		site.log.DEBUG.Printf("grid peak: slot budget limits import to %.0fW, target %.0fW", limit, target)
	}

	// re-run the optimizer so its import limit follows the target
	if changed {
		site.optimizerTrigger(true)
	}

	site.publish(keys.GridPeak, peak)
	site.publish(keys.GridPeakTarget, target)
	site.publish(keys.GridPeakDays, days)
}

// getGridPeakLimit returns the grid import target capped by the running slot's budget in W (0 = none)
func (site *Site) getGridPeakLimit() float64 {
	site.RLock()
	defer site.RUnlock()
	return site.gridPeakLimit
}

// gridPeakLimiter supplies a grid import limit to the root circuit
type gridPeakLimiter func() float64

func (f gridPeakLimiter) MaxConsumptionPower() *float64 {
	if limit := f(); limit > 0 {
		return &limit
	}
	return nil
}
