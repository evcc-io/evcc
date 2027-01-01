package metrics

import (
	"time"

	"github.com/evcc-io/evcc/db"
)

const (
	efficiencyDays       = 60       // history a fit covers
	efficiencyWindow     = 6 * 3600 // seconds between the soc readings of a window
	efficiencyMinWindows = 40       // 10 days of complete windows

	// a lower round trip efficiency is not plausible, the counters are off
	minRoundTrip = 0.5
)

// socWindow is the metered energy of a battery between two soc readings
type socWindow struct {
	end                 int64   // ts of the closing reading
	charged, discharged float64 // kWh
	soc                 float64 // change in %
}

// socWindows returns the battery's windows of consecutive measured slots in [from, to)
func socWindows(meter int, from, to time.Time) ([]socWindow, error) {
	rows, err := db.Instance.Table("meters").
		Select("ts, energy, return_energy, soc_temp, COALESCE(recovered, 0)").
		Where("meter = ? AND ts >= ? AND ts < ?", meter, from.Unix(), to.Unix()).
		Order("ts").Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var (
		res      []socWindow
		w        socWindow
		open     bool
		start    int64
		startSoc float64
		prev     int64
	)

	for rows.Next() {
		var (
			ts                  int64
			charged, discharged *float64
			soc                 *float64
			origin              int
		)
		if err := rows.Scan(&ts, &charged, &discharged, &soc, &origin); err != nil {
			return nil, err
		}

		// a gap drops the window, a recovered slot reads its soc after the downtime
		open = open && ts == prev+slotSeconds && origin == slotMeasured
		prev = ts

		// the soc is read at the start of the slot
		if open && soc != nil && ts-start >= efficiencyWindow {
			w.end, w.soc = ts, *soc-startSoc
			res = append(res, w)
			open = false
		}
		if !open && soc != nil {
			open, start, startSoc, w = true, ts, *soc, socWindow{}
		}

		// recovered and interpolated slots do not hold their own energy
		if origin != slotMeasured || charged == nil {
			open = false
			continue
		}
		w.charged += *charged
		if discharged != nil {
			w.discharged += *discharged
		}
	}

	return res, rows.Err()
}

// fit fits soc change = a*charged - b*discharged over the windows by least squares,
// ok with enough data and both directions moving the soc as expected
func fit(ww []socWindow) (float64, float64, bool) {
	if len(ww) < efficiencyMinWindows {
		return 0, 0, false
	}

	var cc, dd, cd, cs, ds float64
	for _, w := range ww {
		cc += w.charged * w.charged
		dd += w.discharged * w.discharged
		cd += w.charged * w.discharged
		cs += w.charged * w.soc
		ds += w.discharged * w.soc
	}

	det := cc*dd - cd*cd
	if det <= 0 {
		return 0, 0, false
	}
	a := (cs*dd - cd*ds) / det
	b := (cd*cs - cc*ds) / det
	return a, b, a > 0 && b > 0
}

// roundTrip is a/b of the fit, the round trip efficiency whatever the capacity.
// batteryEfficiency without enough or plausible data. It is also the limit: a
// higher fit is metered on the DC side, without the inverter losses.
func roundTrip(ww []socWindow) float64 {
	a, b, ok := fit(ww)
	if !ok || a/b < minRoundTrip {
		return batteryEfficiency
	}

	return min(a/b, batteryEfficiency)
}

// usable is the energy a battery delivers per soc percent, 1/b of the fit. The larger of all
// and the newest windows, as all of them lag for weeks after a capacity upgrade. 0 without
// a fit or above 100% round trip, where the counters are off.
func usable(ww []socWindow) float64 {
	var res float64
	for _, ww := range [][]socWindow{ww, ww[max(0, len(ww)-efficiencyMinWindows):]} {
		if a, b, ok := fit(ww); ok && a <= b {
			res = max(res, 1/b)
		}
	}
	return res
}

// RoundTripEfficiency returns the battery's round trip efficiency as metered over the
// days before the day of now, the default with an error. Read from the database once a day.
func (c *Collector) RoundTripEfficiency(now time.Time) (float64, error) {
	day := dayStart(now)
	if !day.Equal(c.etaDay) {
		ww, err := socWindows(c.entity.Id, day.AddDate(0, 0, -efficiencyDays), day)
		if err != nil {
			return batteryEfficiency, err
		}
		c.etaDay, c.eta = day, roundTrip(ww)
	}

	return c.eta, nil
}

// stockEfficiency is the efficiency of the battery stock per local day: the round trip
// efficiency of the batteries over the days before, weighted by their charged energy.
// It also bounds the stock by the energy the batteries hold at their soc.
type stockEfficiency struct {
	windows   [][]socWindow        // per battery
	socs      []map[int64]*float64 // per battery and slot, nil without a measured soc
	day, next int64                // bounds of the cached day
	eta       float64
	perSoc    []float64 // per battery, kWh per soc percent of the cached day
	inUse     []bool    // per battery, with windows in the days before the cached day
}

// newStockEfficiency loads what the days of [from, to) need
func newStockEfficiency(from, to time.Time) (*stockEfficiency, error) {
	var ids []int
	if err := db.Instance.Model(new(entity)).Where(`"group" = ?`, Battery).Pluck("id", &ids).Error; err != nil {
		return nil, err
	}

	res := new(stockEfficiency)
	for _, id := range ids {
		ww, err := socWindows(id, dayStart(from).AddDate(0, 0, -efficiencyDays), to)
		if err != nil {
			return nil, err
		}
		socs, err := slotSocs(id, from, to)
		if err != nil {
			return nil, err
		}
		res.windows = append(res.windows, ww)
		res.socs = append(res.socs, socs)
	}

	return res, nil
}

// slotSocs returns the soc of the battery's slots in [from, to), nil where it has none.
// A recovered slot reads its soc after the downtime.
func slotSocs(meter int, from, to time.Time) (map[int64]*float64, error) {
	rows, err := db.Instance.Table("meters").
		Select("ts, CASE WHEN COALESCE(recovered, 0) = ? THEN soc_temp END", slotMeasured).
		Where("meter = ? AND ts >= ? AND ts < ?", meter, from.Unix(), to.Unix()).
		Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := make(map[int64]*float64)
	for rows.Next() {
		var ts int64
		var soc *float64
		if err := rows.Scan(&ts, &soc); err != nil {
			return nil, err
		}
		res[ts] = soc
	}

	return res, rows.Err()
}

// at returns the efficiency of the day of ts
func (e *stockEfficiency) at(ts int64) float64 {
	if ts >= e.day && ts < e.next {
		return e.eta
	}

	day := dayStart(time.Unix(ts, 0))
	e.day, e.next, e.eta = day.Unix(), nextDay(day).Unix(), batteryEfficiency
	e.perSoc = make([]float64, len(e.windows))
	e.inUse = make([]bool, len(e.windows))
	from := day.AddDate(0, 0, -efficiencyDays).Unix()

	var sum, total float64
	for i, all := range e.windows {
		var ww []socWindow
		var charged float64
		for _, w := range all {
			if w.end > from && w.end <= e.day {
				ww = append(ww, w)
				charged += w.charged
			}
		}

		sum += roundTrip(ww) * charged
		total += charged
		e.perSoc[i] = usable(ww)
		e.inUse[i] = len(ww) > 0
	}

	if total > 0 {
		e.eta = sum / total
	}
	return e.eta
}

// ceiling is the energy the batteries hold at the start of the slot ts, from their soc.
// There is none unless each battery in use has a fit and a soc in the slot.
func (e *stockEfficiency) ceiling(ts int64) (float64, bool) {
	e.at(ts)

	var res float64
	var bounded bool
	for i, socs := range e.socs {
		soc, ok := socs[ts]
		if !ok && !e.inUse[i] {
			continue
		}
		if soc == nil || e.perSoc[i] == 0 {
			return 0, false
		}
		res += min(100, max(0, *soc)) * e.perSoc[i]
		bounded = true
	}

	return res, bounded
}
