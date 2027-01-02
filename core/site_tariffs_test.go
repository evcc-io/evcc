package core

import (
	"encoding/json"
	"maps"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/metrics"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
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

func TestNowcastScale(t *testing.T) {
	now := time.Date(2026, 11, 28, 14, 0, 0, 0, time.UTC)
	eod := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	scale := nowcastScale(0.7, solarNowcastResult{ratio: 0.1, ok: true}, now)

	tc := []struct {
		name  string
		start time.Time
		want  float64
	}{
		{"current slot", now, 0.1},
		{"since the full hour", now.Add(-45 * time.Minute), 0.1},
		{"half way", now.Add(solarNowcastHorizon / 2), 0.4},
		{"horizon", now.Add(solarNowcastHorizon), 0.7},
		{"tomorrow", eod.Add(time.Hour), 0.7},
	}
	for _, tc := range tc {
		t.Run(tc.name, func(t *testing.T) {
			assert.InDelta(t, tc.want, scale(tc.start), 1e-9)
		})
	}

	assert.InDelta(t, 0.7, nowcastScale(0.7, solarNowcastResult{}, now)(now), 1e-9, "no nowcast")
}

func TestNowcastScaleStableWithinSlot(t *testing.T) {
	slot := time.Date(2026, 11, 28, 14, 0, 0, 0, time.UTC)
	nowcast := solarNowcastResult{ratio: 0.1, ok: true}

	first := nowcastScale(0.7, nowcast, slot)
	last := nowcastScale(0.7, nowcast, slot.Add(tariff.SlotDuration-time.Second))

	for i := range 12 {
		start := slot.Add(time.Duration(i) * tariff.SlotDuration)
		assert.Equal(t, first(start), last(start), "slot %d", i)
	}
}

func TestScaleSolar(t *testing.T) {
	start := time.Date(2026, 11, 28, 14, 0, 0, 0, time.UTC)
	solar := api.Rates{{Start: start, Value: 1000}, {Start: start.Add(time.Hour), Value: 1000}}

	got := scaleSolar(solar, func(ts time.Time) float64 {
		if ts.Equal(start) {
			return 0.1
		}
		return 0.5
	})

	assert.Equal(t, []float64{100, 500}, []float64{got[0].Value, got[1].Value})
	assert.Equal(t, 1000.0, solar[0].Value, "input unchanged")
}

func TestSolarNowcastFromSlots(t *testing.T) {
	from := time.Date(2026, 11, 28, 13, 0, 0, 0, time.UTC)
	slots := func(n int, energy float64) []metrics.SlotEnergy {
		res := make([]metrics.SlotEnergy, n)
		for i := range res {
			res[i] = metrics.SlotEnergy{Start: from.Add(time.Duration(i) * tariff.SlotDuration), Energy: energy}
		}
		return res
	}
	fcst := slots(4, 1)

	t.Run("all meters complete", func(t *testing.T) {
		res := solarNowcastFromSlots(fcst, [][]metrics.SlotEnergy{slots(4, 0.1), slots(4, 0.1)}, 1)
		require.True(t, res.ok)
		assert.InDelta(t, 0.2, res.ratio, 1e-9)
	})

	t.Run("meter reports zero", func(t *testing.T) {
		res := solarNowcastFromSlots(fcst, [][]metrics.SlotEnergy{slots(4, 0.1), slots(4, 0)}, 1)
		require.True(t, res.ok)
		assert.InDelta(t, 0.1, res.ratio, 1e-9)
	})

	t.Run("meter without slots", func(t *testing.T) {
		res := solarNowcastFromSlots(fcst, [][]metrics.SlotEnergy{slots(4, 0.1), nil}, 1)
		assert.False(t, res.ok)
	})

	t.Run("meter with a gap", func(t *testing.T) {
		res := solarNowcastFromSlots(fcst, [][]metrics.SlotEnergy{slots(4, 0.1), slots(3, 0.1)}, 1)
		assert.False(t, res.ok)
	})

	t.Run("forecast incomplete", func(t *testing.T) {
		assert.False(t, solarNowcastFromSlots(slots(3, 1), [][]metrics.SlotEnergy{slots(4, 0.1)}, 1).ok)
	})

	t.Run("no pv meter", func(t *testing.T) {
		assert.False(t, solarNowcastFromSlots(fcst, nil, 1).ok)
	})
}

func TestQuerySolarNowcast(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, metrics.SetupSchema())

	collectors := make(map[string]*metrics.Collector)
	for _, e := range []struct{ group, name string }{
		{metrics.PV, "pv1"}, {metrics.PV, "pv2"}, {metrics.Forecast, metrics.Forecast},
	} {
		c, err := metrics.NewCollector(e.group, e.name, "same title")
		require.NoError(t, err)
		collectors[e.name] = c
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
	site := &Site{
		log:        util.NewLogger("foo"),
		collectors: collectors,
		pvMeters:   []config.Device[api.Meter]{meter("pv1"), meter("pv2")},
	}

	res := site.querySolarNowcast(now)
	require.True(t, res.ok)
	assert.InDelta(t, 0.5, res.ratio, 1e-9)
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

func TestNowcastRatio(t *testing.T) {
	tc := []struct {
		name            string
		pv, fcst, limit float64
		want            float64
		wantOk          bool
	}{
		{"night", 0, 0, 1, 0, false},
		{"too little forecast", 0.01, 0.2, 1, 0, false},
		{"snow", 0.02, 1.5, 1, 0.02 / 1.5, true},
		{"on forecast", 1.5, 1.5, 1, 1, true},
		{"above forecast capped", 2.5, 1.5, 1, 1, true},
		{"zero production", 0, 1, 1, 0, true},
		// the nowcast only lowers the forecast below the long-term scale
		{"capped at long-term scale", 1.5, 1.5, 0.7, 0.7, true},
		{"capped at long-term scale above 1", 2.4, 1.5, 1.5, 1.5, true},
	}
	for _, tc := range tc {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := nowcastRatio(tc.pv, tc.fcst, tc.limit)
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

func TestSolarDays(t *testing.T) {
	bod := time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local)

	var rr api.Rates
	for i := range 60 {
		start := bod.Add(time.Duration(i) * time.Hour)
		rr = append(rr, api.Rate{Start: start, End: start.Add(time.Hour), Value: 1000})
	}

	days := solarDays(rr, bod.Add(12*time.Hour))
	require.Len(t, days, 3)

	assert.Equal(t, bod.Unix(), days[0].Timestamp)
	assert.InDelta(t, 12000, days[0].Energy, 1e-6) // today from now on
	assert.True(t, days[0].Complete)

	assert.Equal(t, bod.AddDate(0, 0, 1).Unix(), days[1].Timestamp)
	assert.InDelta(t, 24000, days[1].Energy, 1e-6)
	assert.True(t, days[1].Complete)

	assert.Equal(t, bod.AddDate(0, 0, 2).Unix(), days[2].Timestamp)
	assert.InDelta(t, 11000, days[2].Energy, 1e-6) // integrated up to the last slot start
	assert.False(t, days[2].Complete)

	// forecast ending at midnight covers its last day
	days = solarDays(rr[:48], bod)
	require.Len(t, days, 2)
	assert.True(t, days[1].Complete)

	assert.Nil(t, solarDays(nil, bod))

	far := bod.AddDate(10, 0, 0)
	rr = append(rr, api.Rate{Start: far, End: far.Add(time.Hour)})
	assert.Len(t, solarDays(rr, bod), maxSolarDays)
}

func TestSolarDaysDST(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)

	// 2026-03-29 has 23 hours, 2026-10-25 has 25 hours
	for _, tc := range []struct {
		day   time.Time
		hours float64
	}{
		{time.Date(2026, 3, 29, 0, 0, 0, 0, loc), 23},
		{time.Date(2026, 10, 25, 0, 0, 0, 0, loc), 25},
	} {
		var rr api.Rates
		for i := range 72 {
			start := tc.day.Add(time.Duration(i) * time.Hour)
			rr = append(rr, api.Rate{Start: start, End: start.Add(time.Hour), Value: 1000})
		}

		days := solarDays(rr, tc.day)
		require.NotEmpty(t, days)
		assert.Equal(t, tc.day.Unix(), days[0].Timestamp)
		assert.InDelta(t, tc.hours*1000, days[0].Energy, 1e-6, tc.day)
		assert.Equal(t, tc.day.AddDate(0, 0, 1).Unix(), days[1].Timestamp)
	}
}

func TestSolarAdjustedPublish(t *testing.T) {
	ctrl := gomock.NewController(t)
	s := newDeleteTestSite(t, ctrl)
	s.solarScaleCached = func() (float64, error) { return 0.5, nil }

	// starts in the future, so the energy does not depend on the time of the run
	start := time.Now().Add(2 * time.Hour).Truncate(time.Hour)
	rates := api.Rates{
		{Start: start, End: start.Add(time.Hour), Value: 1000},
		{Start: start.Add(time.Hour), End: start.Add(2 * time.Hour), Value: 1000},
	}
	solar := api.NewMockTariff(ctrl)
	solar.EXPECT().Type().Return(api.TariffTypeSolar).AnyTimes()
	solar.EXPECT().Rates().Return(rates, nil).AnyTimes()
	s.tariffs = &tariff.Tariffs{Solar: solar}

	var raw float64
	for _, r := range solarDays(rates, time.Now()) {
		raw += r.Energy
	}

	for _, tc := range []struct {
		adjusted bool
		scale    float64
	}{
		{true, 0.5},
		{false, 1},
	} {
		s.SetSolarAdjusted(tc.adjusted)

		fc := maps.Collect(s.published()[keys.Forecast].(util.Sharder).AllShards())

		assert.Equal(t, 1000*tc.scale, fc["solar"].(timeseries)[0].Value)

		details := fc["solarDetails"].(*solarDetails)
		assert.Equal(t, 0.5, details.Scale)

		var energy float64
		for _, d := range details.Days {
			energy += d.Energy
		}
		assert.InDelta(t, raw*tc.scale, energy, 1e-6)
	}

	assert.Equal(t, 1000.0, rates[0].Value, "raw forecast unchanged")
}
