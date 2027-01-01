package metrics

import (
	"time"

	"github.com/evcc-io/evcc/db"
)

const (
	efficiencyDays       = 60       // history a fit covers
	efficiencyWindow     = 6 * 3600 // seconds between the soc readings of a window
	efficiencyMinWindows = 40       // 10 days of complete windows

	// plausible round trip efficiencies. A higher one is metered on the DC side,
	// without the inverter losses, or the counters are off.
	minRoundTrip = 0.5
	maxRoundTrip = 0.9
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

		// a gap drops the window
		open = open && ts == prev+slotSeconds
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

// roundTrip fits soc change = a*charged - b*discharged over the windows, a/b is the round trip
// efficiency, whatever the capacity. False without enough or plausible data.
func roundTrip(ww []socWindow) (float64, bool) {
	if len(ww) < efficiencyMinWindows {
		return 0, false
	}

	var cc, dd, cd, cs, ds float64
	for _, w := range ww {
		cc += w.charged * w.charged
		dd += w.discharged * w.discharged
		cd += w.charged * w.discharged
		cs += w.charged * w.soc
		ds += w.discharged * w.soc
	}

	// least squares, both share the determinant
	a := cs*dd - cd*ds
	b := cd*cs - cc*ds
	res := a / b

	return res, a > 0 && b > 0 && res >= minRoundTrip && res <= maxRoundTrip
}

// RoundTripEfficiency returns the battery's round trip efficiency as metered over the
// days before the day of now, false without enough or plausible data
func (c *Collector) RoundTripEfficiency(now time.Time) (float64, bool, error) {
	day := dayStart(now)
	ww, err := socWindows(c.entity.Id, day.AddDate(0, 0, -efficiencyDays), day)
	if err != nil {
		return 0, false, err
	}

	res, ok := roundTrip(ww)
	return res, ok, nil
}

// stockEfficiency is the efficiency of the battery stock per local day: the round trip
// efficiency of the batteries over the days before, weighted by their charged energy
type stockEfficiency struct {
	windows   [][]socWindow // per battery
	day, next int64         // bounds of the cached day
	eta       float64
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
		res.windows = append(res.windows, ww)
	}

	return res, nil
}

// at returns the efficiency of the day of ts, batteryEfficiency for batteries without a fit
func (e *stockEfficiency) at(ts int64) float64 {
	if ts >= e.day && ts < e.next {
		return e.eta
	}

	day := dayStart(time.Unix(ts, 0))
	e.day, e.next, e.eta = day.Unix(), nextDay(day).Unix(), batteryEfficiency
	from := day.AddDate(0, 0, -efficiencyDays).Unix()

	var sum, total float64
	for _, all := range e.windows {
		var ww []socWindow
		var charged float64
		for _, w := range all {
			if w.end > from && w.end <= e.day {
				ww = append(ww, w)
				charged += w.charged
			}
		}

		eta, ok := roundTrip(ww)
		if !ok {
			eta = batteryEfficiency
		}
		sum += eta * charged
		total += charged
	}

	if total > 0 {
		e.eta = sum / total
	}
	return e.eta
}
