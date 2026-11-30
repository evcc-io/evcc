package core

import (
	"encoding/json"
	"iter"
	"math"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/util"
)

// BenchmarkForecastSocketBytes reports the forecast bytes sent to the UI per
// update cycle (unmodified shards are skipped) and on connect (all shards).
func BenchmarkForecastSocketBytes(b *testing.B) {
	start := time.Date(2026, 6, 1, 0, 0, 0, 0, time.Local)

	// 3 days of 15 min slots, solar as a daylight bell curve
	var solar, grid api.Rates
	for ts := start; ts.Before(start.AddDate(0, 0, 3)); ts = ts.Add(15 * time.Minute) {
		h := float64(ts.Hour()) + float64(ts.Minute())/60
		solar = append(solar, api.Rate{Start: ts, End: ts.Add(15 * time.Minute), Value: max(0, 5000*math.Sin((h-6)/14*math.Pi))})
		grid = append(grid, api.Rate{Start: ts, End: ts.Add(15 * time.Minute), Value: 0.25 + 0.1*math.Sin(h/24*2*math.Pi)})
	}

	ts := start.Add(12 * time.Hour)
	eod := start.AddDate(0, 0, 1)
	timeseries := solarTimeseries(solar)

	shards := func() util.Sharder {
		return util.NewSharder("bench."+keys.Forecast, forecast{
			Grid: forecastRates(grid),
			Solar: &solarDetails{
				Scale:      1,
				Today:      dailyDetails{Yield: solarEnergy(solar, ts, eod)},
				Tomorrow:   dailyDetails{Yield: solarEnergy(solar, eod, eod.AddDate(0, 0, 1)), Complete: true},
				Timeseries: timeseries,
			},
		})
	}

	// message size as the socket hub encodes it
	size := func(seq iter.Seq2[string, any]) int {
		msg := make(map[string]any)
		for key, val := range seq {
			msg[keys.Forecast+"."+key] = val
		}
		if len(msg) == 0 {
			return 0
		}
		b, _ := json.Marshal(msg)
		return len(b)
	}

	connect := size(shards().AllShards())
	size(shards().ModifiedShards()) // prime the shard cache

	var total int
	for b.Loop() {
		// one update interval, remaining solar today changes; stay within the day
		if ts = ts.Add(30 * time.Second); !ts.Before(eod) {
			ts = start
		}
		total += size(shards().ModifiedShards())
	}

	b.ReportMetric(float64(total)/float64(b.N), "bytes/cycle")
	b.ReportMetric(float64(connect), "bytes/connect")
}
