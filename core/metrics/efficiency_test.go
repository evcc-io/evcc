package metrics

import (
	"testing"
	"time"

	"github.com/evcc-io/evcc/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// persistBattery stores days of a 10 kWh battery that charges by day and discharges
// by night, both in the evening. skip leaves slots out.
func persistBattery(t *testing.T, e entity, start time.Time, days int, etaC, etaD float64, skip func(ts time.Time) bool) {
	t.Helper()

	const capacity = 10.0
	content := capacity / 2

	for i := range days * 96 {
		ts := start.Add(time.Duration(i) * 15 * time.Minute)
		day, hour := i/96, i%96/4

		var charged, discharged float64
		if hour >= 8 && hour < 17 {
			charged = 0.1 + 0.02*float64(day%5)
		}
		if hour < 8 || hour >= 16 {
			discharged = 0.05 + 0.01*float64(day%3)
		}

		// full or empty
		next := content + charged*etaC - discharged/etaD
		if next < 0 || next > capacity {
			charged, discharged, next = 0, 0, content
		}

		if skip == nil || !skip(ts) {
			require.NoError(t, persist(e, ts, charged, discharged, new(content/capacity*100), false))
		}
		content = next
	}
}

func TestRoundTripEfficiency(t *testing.T) {
	start := time.Date(2026, 5, 1, 0, 0, 0, 0, time.Local)
	end := start.AddDate(0, 0, 20)

	for _, tc := range []struct {
		name       string
		days       int
		etaC, etaD float64
		skip       func(ts time.Time) bool
		want       float64
	}{
		{"fit", 20, 0.95, 0.9, nil, 0.855},
		{"capacity off, same round trip", 20, 0.855, 1, nil, 0.855},
		{"daily gap", 20, 0.95, 0.9, func(ts time.Time) bool { return ts.Hour() == 3 && ts.Minute() == 0 }, 0.855},
		{"too little data", 9, 0.95, 0.9, nil, batteryEfficiency},
		{"above the limit", 20, 1, 1, nil, batteryEfficiency},
		{"implausible", 20, 0.7, 0.6, nil, batteryEfficiency},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, db.NewInstance("sqlite", ":memory:"))
			require.NoError(t, SetupSchema())

			c, err := NewCollector(Battery, "bat", "")
			require.NoError(t, err)
			persistBattery(t, c.entity, start, tc.days, tc.etaC, tc.etaD, tc.skip)

			got, err := c.RoundTripEfficiency(end.Add(time.Hour))
			require.NoError(t, err)
			assert.InDelta(t, tc.want, got, 0.005)
		})
	}
}

// recovered slots hold the energy of a downtime, their window is dropped
func TestSocWindowsRecovered(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, SetupSchema())

	e, err := createEntity(Battery, "bat", "")
	require.NoError(t, err)

	start := time.Date(2026, 5, 1, 0, 0, 0, 0, time.Local)
	// slot 30 is inside a window, slot 79 would close one
	for i := range 4 * 24 {
		ts := start.Add(time.Duration(i) * 15 * time.Minute)
		require.NoError(t, persist(e, ts, 1, 0, new(float64(i)), i == 30 || i == 79))
	}

	ww, err := socWindows(e.Id, start, start.AddDate(0, 0, 1))
	require.NoError(t, err)
	require.Len(t, ww, 2)
	assert.Equal(t, socWindow{end: start.Add(6 * time.Hour).Unix(), charged: 24, soc: 24}, ww[0])
	assert.Equal(t, socWindow{end: start.Add(6*time.Hour + 31*15*time.Minute).Unix(), charged: 24, soc: 24}, ww[1])
}

// the stock follows the metered efficiency once there is enough history
func TestStockEfficiency(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, SetupSchema())

	e, err := createEntity(Battery, "bat", "")
	require.NoError(t, err)

	start := time.Date(2026, 5, 1, 0, 0, 0, 0, time.Local)
	end := start.AddDate(0, 0, 20)
	persistBattery(t, e, start, 20, 0.95, 0.9, nil)

	eff, err := newStockEfficiency(start, end.AddDate(0, 0, 1))
	require.NoError(t, err)
	assert.InDelta(t, batteryEfficiency, eff.at(start.AddDate(0, 0, 5).Unix()), 1e-9)
	assert.InDelta(t, 0.855, eff.at(end.Add(time.Hour).Unix()), 0.005)
}

// the stock ceiling is the soc times the energy delivered per soc percent
func TestStockCeiling(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, SetupSchema())

	e, err := createEntity(Battery, "bat", "")
	require.NoError(t, err)

	start := time.Date(2026, 5, 1, 0, 0, 0, 0, time.Local)
	end := start.AddDate(0, 0, 20)
	persistBattery(t, e, start, 20, 0.95, 0.9, nil)

	eff, err := newStockEfficiency(start, end.AddDate(0, 0, 1))
	require.NoError(t, err)

	// 10 kWh delivered at 90% discharge efficiency
	ts := start.AddDate(0, 0, 19).Add(12 * time.Hour).Unix()
	limit, ok := eff.ceiling(ts)
	require.True(t, ok)
	assert.InDelta(t, *eff.socs[0][ts]*0.09, limit, 0.005)

	_, ok = eff.ceiling(start.AddDate(0, 0, 5).Unix())
	assert.False(t, ok, "no fit yet")

	_, ok = eff.ceiling(end.Add(time.Hour).Unix())
	assert.False(t, ok, "battery in use without a slot")

	_, ok = eff.ceiling(end.AddDate(0, 0, 61).Unix())
	assert.False(t, ok, "no battery in use")
}

func TestUsable(t *testing.T) {
	var ww []socWindow
	for i := range efficiencyMinWindows {
		c, d := float64(i%4), float64(i%3)
		ww = append(ww, socWindow{charged: c, discharged: d, soc: 9*c - 10*d})
	}
	assert.InDelta(t, 0.1, usable(ww), 1e-9)

	for i := range ww {
		ww[i].soc = 11*ww[i].charged - 10*ww[i].discharged
	}
	assert.Zero(t, usable(ww), "above 100% round trip")

	for i := range ww {
		ww[i].soc = 4*ww[i].charged - 10*ww[i].discharged
	}
	assert.InDelta(t, 0.1, usable(ww), 1e-9, "below the plausible round trip")
	assert.Equal(t, batteryEfficiency, roundTrip(ww))
}

// the newest windows lift the ceiling after an upgrade, they do not lower it
func TestUsableCapacityChange(t *testing.T) {
	windows := func(n int, capacity float64) []socWindow {
		var ww []socWindow
		for i := range n {
			c, d := float64(i%4), float64(i%3)
			ww = append(ww, socWindow{charged: c, discharged: d, soc: (90*c - 100*d) / capacity})
		}
		return ww
	}

	small, large := windows(200, 5), windows(efficiencyMinWindows, 10)
	assert.InDelta(t, 0.1, usable(append(small, large...)), 1e-9, "upgrade")
	assert.Less(t, usable(append(small, large[1:]...)), 0.1, "one window short")

	small, large = windows(efficiencyMinWindows, 5), windows(200, 10)
	assert.Greater(t, usable(append(large, small...)), 0.05, "downgrade")
}

// a round trip far below the default piles up energy unless the ceiling applies
func TestStockFollowsCeiling(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, SetupSchema())

	pv, err := createEntity(PV, "pv", "")
	require.NoError(t, err)
	bat, err := createEntity(Battery, "bat", "")
	require.NoError(t, err)

	start := time.Date(2026, 5, 1, 0, 0, 0, 0, time.Local)
	end := start.AddDate(0, 0, 20)
	persistBattery(t, bat, start, 20, 0.7, 0.6, nil)
	for ts := start; ts.Before(end); ts = ts.Add(15 * time.Minute) {
		require.NoError(t, persist(pv, ts, 1, 0, nil, false))
	}

	eff, err := newStockEfficiency(start, end)
	require.NoError(t, err)
	limit, ok := eff.ceiling(end.Add(-15 * time.Minute).Unix())
	require.True(t, ok)

	// the last slot discharges less than 0.1 kWh
	stock, err := stockAt(end)
	require.NoError(t, err)
	assert.InDelta(t, limit, stock.Energy, 0.1)

	acc, err := accumulate(start, end, batStock{})
	require.NoError(t, err)
	assert.InDelta(t, limit, acc.Battery.Energy, 0.1)
}

func TestBatStockCeil(t *testing.T) {
	s := batStock{Energy: 10, Cost: 3, Priced: 10, Co2: 2000, Co2Known: 10, Pv: 5}
	s.ceil(20)
	assert.Equal(t, 10.0, s.Energy)

	s.ceil(5)
	assert.Equal(t, batStock{Energy: 5, Cost: 1.5, Priced: 5, Co2: 1000, Co2Known: 5, Pv: 2.5}, s)
}
