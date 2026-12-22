package entsoe

import (
	"testing"
	"time"

	"github.com/evcc-io/evcc/util/shortrfc3339"
	"github.com/stretchr/testify/require"
)

// quarterlyDSTDay builds a quarter-hourly period covering the DST spring-forward
// day 2026-03-29 in Berlin (23 hours, 92 points per ENTSO-E curve conventions).
func quarterlyDSTDay(t *testing.T) *TimeSeriesPeriod {
	t.Helper()

	loc, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)

	start := time.Date(2026, 3, 29, 0, 0, 0, 0, loc) // 00:00 CET
	end := start.Add(23 * time.Hour)                 // 00:00 CEST on 2026-03-30

	period := TimeSeriesPeriod{Resolution: ResolutionQuarterHour}
	period.TimeInterval.Start = shortrfc3339.Timestamp{Time: start}
	period.TimeInterval.End = shortrfc3339.Timestamp{Time: end}

	for pos := 1; pos <= 92; pos++ {
		period.Point = append(period.Point, Point{Position: pos, PriceAmount: float64(pos)})
	}

	return &period
}

// A DST spring-forward day has 23 hours, so the curve has 92 quarter-hour points
// spanning the period interval. ExtractPeriodPriceData must derive the number of
// rates from the period's time interval instead of assuming a fixed 24h day.
func TestExtractPeriodPriceDataDstDay(t *testing.T) {
	period := quarterlyDSTDay(t)
	end := period.TimeInterval.End.Time

	res, err := ExtractPeriodPriceData(period)
	require.NoError(t, err)

	// one rate per published point
	require.Len(t, res, 92)

	// no rate may extend beyond the period end
	for _, r := range res {
		require.False(t, r.End.After(end), "rate %v..%v extends beyond period end %v", r.Start, r.End, end)
	}

	// gapless coverage of the 23h day in absolute time
	for i := 1; i < len(res); i++ {
		require.Equal(t, res[i-1].End, res[i].Start, "gapless coverage broken at %d", i)
	}
}
