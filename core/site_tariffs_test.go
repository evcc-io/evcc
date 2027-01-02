package core

import (
	"encoding/json"
	"maps"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util"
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

func TestForecastChanged(t *testing.T) {
	slot := time.Unix(1735689600, 0)
	rate := func(i int, power float64) api.Rate {
		return api.Rate{Start: slot.Add(time.Duration(i) * tariff.SlotDuration), Value: power}
	}

	saved := api.Rates{rate(0, 1), rate(1, 2), rate(2, 3)}

	assert.True(t, forecastChanged(nil, saved))
	assert.False(t, forecastChanged(saved, saved))
	assert.False(t, forecastChanged(saved, saved[1:]), "expired slot")
	assert.True(t, forecastChanged(saved, api.Rates{rate(1, 2), rate(2, 4)}), "revised value")
	assert.True(t, forecastChanged(saved, api.Rates{rate(1, 2), rate(2, 3), rate(3, 0)}), "longer horizon")

	// a stored snapshot reads back unchanged, as after a restart
	saved[1].Value = 2.123456789
	b, err := timeseries(solarTimeseries(saved)).MarshalJSON()
	require.NoError(t, err)
	parsed, err := parseForecast(string(b))
	require.NoError(t, err)
	assert.False(t, forecastChanged(parsed, saved[1:]))

	parsed, err = parseForecast("")
	require.NoError(t, err)
	assert.NotNil(t, parsed)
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
