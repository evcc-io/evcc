package metrics

import (
	"math"
	"slices"
	"time"

	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/tariff"
	"github.com/jinzhu/now"
)

// PeriodStats is an entity's metered energy over a period and the Energy page's attribution of it
type PeriodStats struct {
	Energy        float64  `json:"energy"`        // Wh metered, the rest after solar and battery is grid
	PVEnergy      float64  `json:"pvEnergy"`      // Wh attributed to solar
	BatteryEnergy float64  `json:"batteryEnergy"` // Wh attributed to the battery
	PricePerKWh   *float64 `json:"pricePerKWh"`   // average over the priced energy
	Price         *float64 `json:"price"`         // cost of the priced energy
}

// stats derives the period values from the metered energy and the attributed flows
func (e *flowEntity) stats() PeriodStats {
	var sum flowSum
	for _, f := range e.Flows {
		sum.Cost += f.Cost
		sum.Priced += f.Priced
	}

	// pv and battery are flowSources[0] and [1]
	res := PeriodStats{
		Energy:        math.Round(e.Metered * 1e3),
		PVEnergy:      math.Round(e.Flows[0].Energy * 1e3),
		BatteryEnergy: math.Round(e.Flows[1].Energy * 1e3),
	}
	if sum.Priced > 0 {
		price := sum.Cost / sum.Priced
		res.PricePerKWh = &price
		res.Price = &sum.Cost
	}
	return res
}

// periodStats attributes [from,to) like the Energy page and returns the entity's part
func periodStats(entity entity, from, to time.Time) (PeriodStats, error) {
	flow, err := QueryFlow(from, to)
	if err != nil {
		return PeriodStats{}, err
	}
	if e := flow.entities[entity.Id]; e != nil {
		return e.stats(), nil
	}
	return PeriodStats{}, nil
}

// EnergyStats holds time-based energy stats
type EnergyStats struct {
	slot    time.Time // cache key
	Today   float64   // Wh since midnight
	Last24h PeriodStats
	Last7d  PeriodStats
}

// energyStats covers the periods ending at slotStart
func energyStats(entity entity, slotStart, midnight time.Time) (EnergyStats, error) {
	res := EnergyStats{slot: slotStart}

	today, err := periodStats(entity, midnight, slotStart)
	if err != nil {
		return res, err
	}
	res.Today = today.Energy

	if res.Last24h, err = periodStats(entity, slotStart.Add(-24*time.Hour), slotStart); err != nil {
		return res, err
	}
	if res.Last7d, err = periodStats(entity, slotStart.AddDate(0, 0, -7), slotStart); err != nil {
		return res, err
	}
	return res, nil
}

// EnergyStats returns time-based energy sums. Persisted sums are cached per
// slot, the in-flight accumulator is added to today only.
func (c *Collector) EnergyStats() (EnergyStats, error) {
	slotStart := c.accu.clock.Now().Truncate(tariff.SlotDuration)

	if !slotStart.Equal(c.statsCache.slot) {
		stats, err := energyStats(c.entity, slotStart, now.With(c.accu.clock.Now()).BeginningOfDay())
		if err != nil {
			return EnergyStats{}, err
		}

		c.statsCache = stats
	}

	res := c.statsCache
	res.Today = math.Round(res.Today + c.accu.Energy*1e3)
	return res, nil
}

// dailyPeakEnergy returns the max persisted slot energy in kWh per day of the month of
// slotStart, nil for days without a slot. Queried by group so a replaced meter keeps the month.
func dailyPeakEnergy(group string, slotStart time.Time) ([]*float64, error) {
	type row struct {
		Ts     int64
		Energy float64
	}

	// days are grouped in Go: sqlite's localtime is the system time zone, not the configured time.Local
	var rows []row
	err := db.Instance.Table("meters m").
		Select(`m.ts AS ts, MAX(m.energy) AS energy`).
		Joins("JOIN entities e ON m.meter = e.id").
		Where(`e."group" = ? AND m.ts >= ? AND m.ts < ? AND COALESCE(m.recovered, 0) = 0`,
			group, now.With(slotStart).BeginningOfMonth().Unix(), slotStart.Unix()).
		Group("m.ts").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	days := make([]*float64, slotStart.Day())
	for _, r := range rows {
		if d := time.Unix(r.Ts, 0).In(slotStart.Location()).Day(); d <= len(days) && (days[d-1] == nil || r.Energy > *days[d-1]) {
			days[d-1] = &r.Energy
		}
	}

	return days, nil
}

// SlotEnergy returns the running slot's import in kWh and the time since its start, false if the
// slot was not observed from its start or holds downtime catchup energy
func (c *Collector) SlotEnergy() (float64, time.Duration, bool) {
	now := c.accu.clock.Now()
	slotStart := now.Truncate(tariff.SlotDuration)
	return c.accu.Energy, now.Sub(slotStart), c.started.Equal(slotStart) && !c.recovering()
}

// DailyPeakEnergy returns the month's max slot import in kWh per day, index 0 is the 1st,
// nil without a complete slot. Persisted peaks are cached per slot, the in-flight slot raises today.
func (c *Collector) DailyPeakEnergy() ([]*float64, error) {
	slotStart := c.accu.clock.Now().Truncate(tariff.SlotDuration)

	var err error
	if !slotStart.Equal(c.peakSlot) {
		var days []*float64
		if days, err = dailyPeakEnergy(c.entity.Group, slotStart); err == nil {
			c.peakSlot, c.peakDays = slotStart, days
		} else if y, m, _ := c.peakSlot.Date(); y != slotStart.Year() || m != slotStart.Month() {
			// last month's peaks don't count for this month
			c.peakDays = nil
		}
	}

	// on error the last known peaks remain, nil before the first query
	res := slices.Clone(c.peakDays)

	// days since the last successful query have no data
	if n := slotStart.Day(); len(res) > 0 && len(res) < n {
		res = append(res, make([]*float64, n-len(res))...)
	}

	// downtime catchup energy is not a peak, and zero in-flight energy is not a measurement
	if today, energy := len(res)-1, c.accu.Energy; today >= 0 && energy > 0 && !c.recovering() && (res[today] == nil || energy > *res[today]) {
		res[today] = &energy
	}

	return res, err
}
