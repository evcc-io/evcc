package metrics

import (
	"errors"
	"slices"
	"time"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/jinzhu/now"
)

var (
	ErrIncomplete   = errors.New("meter profile incomplete")
	ErrNoBinnedData = errors.New("no temperature-binned data available")
)

// profilePercentile returns the configured per-slot percentile of the energy profiles (0..1), 0 = average
func profilePercentile() float64 {
	v, err := settings.Float(keys.ProfilePercentile)
	if err != nil {
		return 0
	}
	return v / 100
}

// localSlot returns the 15min slot of the local day (0..95)
func localSlot(t time.Time) int {
	return (t.Hour()*60 + t.Minute()) / 15
}

// percentileOrAvg returns the value at the percentile (0..1) with linear interpolation
// between ranks, the average for percentile 0. It sorts vals.
func percentileOrAvg(vals []float64, percentile float64) float64 {
	if percentile <= 0 {
		var sum float64
		for _, v := range vals {
			sum += v
		}
		return sum / float64(len(vals))
	}

	slices.Sort(vals)

	pos := percentile * float64(len(vals)-1)
	lo := int(pos)
	if lo+1 >= len(vals) {
		return vals[len(vals)-1]
	}

	frac := pos - float64(lo)
	return vals[lo]*(1-frac) + vals[lo+1]*frac
}

// energyProfileFiltered returns the 96-slot profile of the local day at the given percentile
// (0..1, linear interpolation between ranks; 0 = average), optionally
// restricted to a single weekday (0=Sunday) and excluding the given local days (YYYY-MM-DD).
func energyProfileFiltered(entity entity, from time.Time, weekday *int, percentile float64, exclude ...string) (*[96]float64, error) {
	database, err := db.Instance.DB()
	if err != nil {
		return nil, err
	}

	// COALESCE guards against legacy rows with NULL energy
	rows, err := database.Query(`SELECT ts, COALESCE(energy, 0)
		FROM meters
		WHERE meter = ? AND ts >= ? AND COALESCE(recovered, 0) <> 1`, entity.Id, from.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	// slots follow the local wall clock, SQL never converts to local time
	var slots [96][]float64

	for rows.Next() {
		var ts int64
		var energy float64

		if err := rows.Scan(&ts, &energy); err != nil {
			return nil, err
		}

		t := time.Unix(ts, 0)
		if weekday != nil && int(t.Weekday()) != *weekday {
			continue
		}
		if len(exclude) > 0 && slices.Contains(exclude, t.Format(time.DateOnly)) {
			continue
		}

		slot := localSlot(t)
		slots[slot] = append(slots[slot], energy)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	var res [96]float64
	for i, vals := range slots {
		if len(vals) == 0 {
			return nil, ErrIncomplete
		}
		res[i] = percentileOrAvg(vals, percentile)
	}

	return &res, nil
}

// energyProfileTemperatureBinned returns the energy per 15min slot (0..95) and integer outdoor
// temperature bin (°C) over the past year at profilePercentile, bins with less than 2 samples dropped.
func energyProfileTemperatureBinned(entity entity) (map[int]map[int]float64, error) {
	database, err := db.Instance.DB()
	if err != nil {
		return nil, err
	}

	from := now.BeginningOfDay().AddDate(-1, 0, 0).Unix()

	rows, err := database.Query(`SELECT m.ts, CAST(round(t.temperature) AS INTEGER), m.energy
		FROM meters m
		JOIN tariffs t ON m.ts = t.ts
		WHERE m.meter = ? AND m.ts >= ? AND COALESCE(m.recovered, 0) <> 1
			AND m.energy IS NOT NULL AND t.temperature IS NOT NULL`, entity.Id, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type bin struct{ slot, temp int }
	bins := make(map[bin][]float64)

	for rows.Next() {
		var ts int64
		var temp int
		var energy float64

		if err := rows.Scan(&ts, &temp, &energy); err != nil {
			return nil, err
		}

		b := bin{localSlot(time.Unix(ts, 0)), temp}
		bins[b] = append(bins[b], energy)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	percentile := profilePercentile()
	res := make(map[int]map[int]float64)

	for b, vals := range bins {
		if len(vals) < 2 {
			continue
		}

		if res[b.slot] == nil {
			res[b.slot] = make(map[int]float64)
		}
		res[b.slot][b.temp] = percentileOrAvg(vals, percentile)
	}

	if len(res) == 0 {
		return nil, ErrNoBinnedData
	}

	return res, nil
}
