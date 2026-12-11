package core

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/tariff"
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
