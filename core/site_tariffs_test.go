package core

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/metrics"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestForecastSlotEnergy(t *testing.T) {
	slot := time.Unix(1735689600, 0).Truncate(tariff.SlotDuration)
	rate := func(i int, power float64) api.Rate {
		return api.Rate{
			Start: slot.Add(time.Duration(i) * tariff.SlotDuration),
			End:   slot.Add(time.Duration(i+1) * tariff.SlotDuration),
			Value: power,
		}
	}

	rr := api.Rates{rate(0, 4000), rate(1, 8000)}

	// trapezoidal like the published curve, (4kW + 8kW) / 2 * 15min,
	// and identical anywhere inside the slot
	assert.Equal(t, 1.5, forecastSlotEnergy(rr, slot))
	assert.Equal(t, 1.5, forecastSlotEnergy(rr, slot.Add(time.Minute)))

	// the last sample has no successor to integrate towards, as for the daily totals
	assert.Equal(t, 0.0, forecastSlotEnergy(rr, slot.Add(tariff.SlotDuration)))

	// beyond the forecast horizon
	assert.Equal(t, 0.0, forecastSlotEnergy(rr, slot.Add(2*tariff.SlotDuration)))
}

func TestForecastRates(t *testing.T) {
	start := time.Unix(1735689600, 0)

	for _, tc := range []struct {
		desc  string
		rates api.Rates
		want  string
	}{
		{desc: "nil", rates: nil, want: "null"},
		{desc: "empty", rates: api.Rates{}, want: "null"},
		{
			desc: "slots",
			rates: api.Rates{
				{Start: start, End: start.Add(time.Hour), Value: 0.25},
				{Start: start.Add(time.Hour), End: start.Add(2 * time.Hour), Value: -0.1},
			},
			want: "[[1735689600,1735693200,0.25],[1735693200,1735696800,-0.1]]",
		},
		{
			desc: "estimate",
			rates: api.Rates{
				{Start: start, End: start.Add(time.Hour), Value: 0.25},
				{Start: start.Add(time.Hour), End: start.Add(2 * time.Hour), Value: 0.3, Estimate: true},
			},
			want: "[[1735689600,1735693200,0.25],[1735693200,1735696800,0.3,1]]",
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			b, err := json.Marshal(forecastRates(tc.rates))
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(b))
		})
	}
}

func TestTimeseriesMarshal(t *testing.T) {
	start := time.Unix(1735689600, 0)

	for _, tc := range []struct {
		desc string
		ts   timeseries
		want string
	}{
		{desc: "nil", ts: nil, want: "null"},
		{desc: "empty", ts: timeseries{}, want: "[]"},
		{
			desc: "entries",
			ts: timeseries{
				{Timestamp: start, Value: 1000},
				{Timestamp: start.Add(time.Hour), Value: 0},
			},
			want: "[[1735689600,1000],[1735693200,0]]",
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			b, err := json.Marshal(tc.ts)
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(b))

			b, err = tc.ts.MarshalBytes()
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(b))
		})
	}
}

func TestPercentileOf(t *testing.T) {
	// n values of v
	fill := func(n int, v float64) []float64 {
		s := make([]float64, n)
		for i := range s {
			s[i] = v
		}
		return s
	}

	t.Run("too few samples returns false", func(t *testing.T) {
		_, ok := percentileOf(nil, 0.5, solarScaleMinSamples)
		assert.False(t, ok)

		_, ok = percentileOf(fill(solarScaleMinSamples-1, 0.9), 0.5, solarScaleMinSamples)
		assert.False(t, ok)
	})

	t.Run("stable cluster", func(t *testing.T) {
		v, ok := percentileOf(fill(20, 0.9), 0.5, solarScaleMinSamples)
		assert.True(t, ok)
		assert.InDelta(t, 0.9, v, 0.001)
	})

	// P50 rejects outlier days for free: a broken forecast feed (recent ratio
	// ~2.3) and a metering outage (ratio ~0.16) do not move the result as
	// long as they stay a minority of the window.
	t.Run("outlier days do not move P50", func(t *testing.T) {
		ratios := fill(20, 0.9)                   // healthy installation bias
		ratios = append(ratios, fill(4, 2.3)...)  // broken forecast feed
		ratios = append(ratios, fill(8, 0.16)...) // metering outage

		v, ok := percentileOf(ratios, 0.5, solarScaleMinSamples)
		assert.True(t, ok)
		assert.InDelta(t, 0.9, v, 0.001)
	})

	t.Run("higher percentile shifts toward the upper tail", func(t *testing.T) {
		ratios := append(fill(15, 0.8), fill(15, 1.2)...)

		p50, _ := percentileOf(ratios, 0.5, solarScaleMinSamples)
		p90, _ := percentileOf(ratios, 0.9, solarScaleMinSamples)
		assert.Less(t, p50, p90)
	})
}

func TestSolarCorrectionScale(t *testing.T) {
	now := time.Date(2026, 11, 28, 14, 0, 0, 0, time.UTC)
	eod := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)

	nowcast := solarCorrection{ratio: 0.1, anchor: now, fade: solarNowcastHorizon, until: eod}
	hold := solarCorrection{ratio: 0.02, anchor: now, plateau: solarHoldPlateau, fade: solarHoldFade}

	tc := []struct {
		name  string
		c     solarCorrection
		start time.Time
		want  float64
	}{
		{"nowcast current slot", nowcast, now, 0.1},
		{"nowcast already started", nowcast, now.Add(-10 * time.Minute), 0.1},
		{"nowcast half way", nowcast, now.Add(solarNowcastHorizon / 2), 0.4},
		{"nowcast horizon", nowcast, now.Add(solarNowcastHorizon), 0.7},
		{"nowcast not applied tomorrow", nowcast, eod.Add(time.Hour), 0.7},
		{"hold next morning", hold, now.Add(18 * time.Hour), 0.02},
		{"hold end of plateau", hold, now.Add(solarHoldPlateau), 0.02},
		{"hold fading", hold, now.Add(solarHoldPlateau + solarHoldFade/2), 0.36},
		{"hold faded", hold, now.Add(solarHoldPlateau + solarHoldFade), 0.7},
	}
	for _, tc := range tc {
		t.Run(tc.name, func(t *testing.T) {
			assert.InDelta(t, tc.want, tc.c.scale(0.7, tc.start), 1e-9)
		})
	}
}

func TestSolarCorrections(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	eod := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)

	cc := solarCorrections{
		{ratio: 0.02, anchor: now.Add(-10 * time.Hour), plateau: solarHoldPlateau, fade: solarHoldFade},
		{ratio: 0.42, anchor: now, fade: solarNowcastHorizon, until: eod},
	}

	// the nowcast only corrects the next slots, then the held ratio applies again
	assert.InDelta(t, 0.42, cc.scale(0.7, now), 1e-9)
	assert.InDelta(t, 0.22, cc.scale(0.7, now.Add(solarNowcastHorizon/2)), 1e-9)
	assert.InDelta(t, 0.02, cc.scale(0.7, now.Add(solarNowcastHorizon)), 1e-9)
	assert.InDelta(t, 0.7, solarCorrections(nil).scale(0.7, now), 1e-9)
}

func TestSolarDayDone(t *testing.T) {
	bod := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)

	// 1kW from 8:00 to 16:00, forecast reaching into the next day
	var solar api.Rates
	for i := range 48 {
		start := bod.Add(time.Duration(i) * time.Hour)
		var power float64
		if i >= 8 && i <= 16 {
			power = 1000
		}
		solar = append(solar, api.Rate{Start: start, End: start.Add(time.Hour), Value: power})
	}

	assert.False(t, solarDayDone(solar, bod.Add(time.Hour)), "night before sunrise")
	assert.False(t, solarDayDone(solar, bod.Add(9*time.Hour)), "morning")
	assert.True(t, solarDayDone(solar, bod.Add(18*time.Hour)), "evening")
	assert.False(t, solarDayDone(solar[:20], bod.Add(23*time.Hour)), "forecast ends today")
	assert.False(t, solarDayDone(nil, bod.Add(18*time.Hour)), "no forecast")
}

func TestUpdateSolarHold(t *testing.T) {
	now := time.Date(2026, 11, 28, 17, 0, 0, 0, time.UTC)
	site := &Site{log: util.NewLogger("foo")}
	snow := solarNowcastResult{day: 0.01, dayOk: true}

	// production is as expected, nothing to hold
	assert.Nil(t, site.updateSolarHold(solarNowcastResult{day: 0.6, dayOk: true}, true, now))

	// a dip while the day is still running does not hold
	assert.Nil(t, site.updateSolarHold(snow, false, now))

	// completed day with almost no production despite forecast
	hold := site.updateSolarHold(snow, true, now)
	require.NotNil(t, hold)
	assert.Equal(t, 0.01, hold.Ratio)

	// night: no data, the hold stays
	assert.Equal(t, hold, site.updateSolarHold(solarNowcastResult{}, false, now.Add(10*time.Hour)))

	// next morning, production resumes slowly: not released yet
	assert.NotNil(t, site.updateSolarHold(solarNowcastResult{ratio: 0.2, ok: true}, false, now.Add(17*time.Hour)))

	// modules are clear again
	assert.Nil(t, site.updateSolarHold(solarNowcastResult{ratio: 0.8, ok: true}, false, now.Add(18*time.Hour)))

	// a completed day with production ends the hold, a running one does not
	site.updateSolarHold(snow, true, now)
	thaw := solarNowcastResult{day: 0.3, dayOk: true}
	assert.NotNil(t, site.updateSolarHold(thaw, false, now.Add(20*time.Hour)))
	assert.Nil(t, site.updateSolarHold(thaw, true, now.Add(24*time.Hour)))

	// expires without new observation
	site.updateSolarHold(snow, true, now)
	assert.Nil(t, site.updateSolarHold(solarNowcastResult{}, false, now.Add(solarHoldPlateau+solarHoldFade+time.Minute)))
}

func TestSolarNowcastFromSeries(t *testing.T) {
	from := time.Date(2026, 11, 28, 13, 0, 0, 0, time.UTC)
	slots := func(n int, start time.Time, energy float64) []metrics.Slot {
		res := make([]metrics.Slot, n)
		for i := range res {
			res[i] = metrics.Slot{Start: start.Add(time.Duration(i) * tariff.SlotDuration), Energy: energy}
		}
		return res
	}
	fcst := metrics.Series{Group: metrics.Forecast, Data: slots(4, from, 1)}
	pv := func(title string, n int, energy float64) metrics.Series {
		return metrics.Series{Title: title, Group: metrics.PV, Data: slots(n, from, energy)}
	}

	t.Run("all meters complete", func(t *testing.T) {
		res := solarNowcastFromSeries([]metrics.Series{pv("A", 4, 0.1), pv("B", 4, 0.1), fcst}, 2, from, 1)
		require.True(t, res.ok)
		assert.InDelta(t, 0.2, res.ratio, 1e-9)
	})

	t.Run("meter reports zero", func(t *testing.T) {
		res := solarNowcastFromSeries([]metrics.Series{pv("A", 4, 0.1), pv("B", 4, 0), fcst}, 2, from, 1)
		require.True(t, res.ok)
		assert.InDelta(t, 0.1, res.ratio, 1e-9)
	})

	t.Run("meter without rows", func(t *testing.T) {
		res := solarNowcastFromSeries([]metrics.Series{pv("A", 4, 0.1), fcst}, 2, from, 1)
		assert.False(t, res.ok)
		assert.False(t, res.dayOk)
	})

	t.Run("meter with a gap", func(t *testing.T) {
		res := solarNowcastFromSeries([]metrics.Series{pv("A", 4, 0.1), pv("B", 3, 0.1), fcst}, 2, from, 1)
		assert.False(t, res.ok)
	})

	t.Run("day mostly without meter data", func(t *testing.T) {
		long := metrics.Series{Group: metrics.Forecast, Data: slots(12, from, 1)}
		res := solarNowcastFromSeries([]metrics.Series{pv("A", 4, 0), long}, 1, from, 1)
		assert.False(t, res.dayOk)
	})

	t.Run("no pv meter", func(t *testing.T) {
		assert.False(t, solarNowcastFromSeries([]metrics.Series{fcst}, 0, from, 1).ok)
	})
}

func TestQuerySolarNowcastSharedTitle(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, metrics.SetupSchema())

	for _, e := range []struct{ group, name string }{
		{metrics.PV, "pv1"}, {metrics.PV, "pv2"}, {metrics.Forecast, metrics.Forecast},
	} {
		_, err := metrics.NewCollector(e.group, e.name, "same title")
		require.NoError(t, err)
	}

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.Local)
	for i := range solarNowcastSlots {
		ts := solarNowcastStart(now).Add(time.Duration(i) * tariff.SlotDuration)
		require.NoError(t, db.Instance.Exec(
			`INSERT INTO meters (meter, ts, energy, return_energy)
			SELECT id, ?, CASE "group" WHEN ? THEN 1.0 ELSE 0.25 END, 0 FROM entities WHERE name IN ?`,
			ts.Unix(), metrics.Forecast, []string{"pv1", "pv2", metrics.Forecast},
		).Error)
	}

	meter := func(name string) config.Device[api.Meter] {
		return config.NewStaticDevice(config.Named{Name: name}, api.Meter(nil))
	}
	site := &Site{log: util.NewLogger("foo"), pvMeters: []config.Device[api.Meter]{meter("pv1"), meter("pv2")}}

	res := site.querySolarNowcast(now)
	require.True(t, res.ok)
	assert.InDelta(t, 0.5, res.ratio, 1e-9)
}

func TestSolarNowcastWithoutCurtailed(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 5, 0, 0, time.Local)
	res := solarNowcastResult{ok: true, dayOk: true}

	tc := []struct {
		name      string
		curtailed time.Time
		ok, dayOk bool
	}{
		{"within the compared hour", now.Add(-time.Hour), false, false},
		{"earlier today", now.Add(-3 * time.Hour), true, false},
		{"yesterday", now.AddDate(0, 0, -1), true, true},
	}
	for _, tc := range tc {
		t.Run(tc.name, func(t *testing.T) {
			got := res.withoutCurtailed(tc.curtailed, now)
			assert.Equal(t, tc.ok, got.ok)
			assert.Equal(t, tc.dayOk, got.dayOk)
		})
	}
}

func TestSolarCurtailmentExportLimit(t *testing.T) {
	for _, tc := range []struct {
		name        string
		limit, grid float64
		want        bool
	}{
		{"no limit", 0, -5000, false},
		{"below limit", 5000, -4000, false},
		{"at limit", 5000, -4900, true},
		{"import", 5000, 4900, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			site := &Site{gridExportLimit: tc.limit, siteState: siteState{gridPower: tc.grid}}
			assert.Equal(t, tc.want, site.solarCurtailment())
		})
	}
}

func TestNowcastRatioAboveForecast(t *testing.T) {
	// with a long-term scale above 1 the nowcast may reach it
	got, ok := nowcastRatio(2.4, 1.5, 1.5)
	require.True(t, ok)
	assert.InDelta(t, 1.5, got, 1e-9)
}

func TestNowcastRatio(t *testing.T) {
	tc := []struct {
		name     string
		pv, fcst float64
		want     float64
		wantOk   bool
	}{
		{"night", 0, 0, 0, false},
		{"too little forecast", 0.01, 0.2, 0, false},
		{"snow", 0.02, 1.5, 0.02 / 1.5, true},
		{"on forecast", 1.5, 1.5, 1, true},
		{"above forecast capped", 2.5, 1.5, 1, true},
		{"zero production", 0, 1, 0, true},
	}
	for _, tc := range tc {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := nowcastRatio(tc.pv, tc.fcst, 1)
			assert.Equal(t, tc.wantOk, ok)
			assert.InDelta(t, tc.want, got, 1e-9)
		})
	}
}

func TestSourceShares(t *testing.T) {
	for _, tc := range []struct {
		title                 string
		pv, battery, from, to float64
		pvShare, batteryShare float64
	}{
		{"pv covers home", 2000, 0, 0, 1000, 1, 0},
		{"battery covers home", 0, 1000, 0, 1000, 0, 1},
		{"pv first, battery the rest", 400, 600, 0, 1000, 0.4, 0.6},
		{"pv, battery and grid", 250, 250, 0, 1000, 0.25, 0.25},
		{"battery charging is no source", 3000, -1000, 0, 1000, 1, 0},
		{"grid only", 0, 0, 0, 1000, 0, 0},
		{"consumption above home", 1500, 1000, 1000, 2000, 0.5, 0.5},
	} {
		t.Run(tc.title, func(t *testing.T) {
			s := &Site{siteState: siteState{pvPower: tc.pv, battery: types.BatteryState{Power: tc.battery}}}

			pv, battery := s.sourceShares(tc.from, tc.to)
			assert.InDelta(t, tc.pvShare, pv, 1e-9, "pv")
			assert.InDelta(t, tc.batteryShare, battery, 1e-9, "battery")
		})
	}
}

func TestAutarky(t *testing.T) {
	assert.InDelta(t, 0.7, autarky(0.4, 0.6, new(0.5)), 1e-9)
	assert.InDelta(t, 1.0, autarky(0.4, 0.6, nil), 1e-9, "unknown stock counts as PV")
}

func TestEffectivePriceAndCo2(t *testing.T) {
	fixed := func(price float64) api.Tariff {
		tf, err := tariff.NewFixedFromConfig(map[string]any{"price": price})
		require.NoError(t, err)
		return tf
	}

	s := &Site{tariffs: &tariff.Tariffs{Grid: fixed(0.3), FeedIn: fixed(0.08), Co2: fixed(400)}}

	// a quarter each from grid and pv, half from the battery
	assert.InDelta(t, 0.3*0.25+0.08*0.25+0.2*0.5, *s.effectivePrice(0.25, 0.5, new(0.2)), 1e-9)
	assert.InDelta(t, 400*0.25+500*0.5, *s.effectiveCo2(0.25, 0.5, new(500.0)), 1e-9)

	// unknown stored energy is valued like pv
	assert.InDelta(t, 0.3*0.25+0.08*0.75, *s.effectivePrice(0.25, 0.5, nil), 1e-9)
	assert.InDelta(t, 400*0.25, *s.effectiveCo2(0.25, 0.5, nil), 1e-9)

	s.tariffs = &tariff.Tariffs{}
	assert.Nil(t, s.effectivePrice(0.25, 0.5, new(0.2)))
	assert.Nil(t, s.effectiveCo2(0.25, 0.5, new(500.0)))
}
