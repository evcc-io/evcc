package metrics

// TEMPORARY: proves the Go bucketing returns what the SQL 'localtime' queries returned.
// Delete together with db_profile_legacy_test.go once the time zone work is merged.

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/tariff"
	"github.com/jinzhu/now"
	"github.com/stretchr/testify/require"
)

func TestProfileMatchesLegacy(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, SetupSchema())

	e := entity{Id: 7, Name: "compare", Group: Loadpoint}
	require.NoError(t, db.Instance.Create(&e).Error)

	rnd := rand.New(rand.NewPCG(1, 2))

	// 400 days of slots with random energy and temperature, some recovered, some missing temperature
	start := now.BeginningOfDay().AddDate(0, 0, -400)
	for ts := start; ts.Before(now.BeginningOfDay()); ts = ts.Add(tariff.SlotDuration) {
		require.NoError(t, persist(e, ts, rnd.Float64()*3, 0, nil, rnd.IntN(50) == 0))

		if rnd.IntN(20) == 0 {
			continue
		}
		temp := rnd.Float64()*30 - 10
		require.NoError(t, db.Instance.Create(&tariffValue{Timestamp: ts.Unix(), Temperature: &temp}).Error)
	}

	from := now.BeginningOfDay().AddDate(0, 0, -90)

	for _, percentile := range []float64{0, 0.25, 0.5, 0.9, 1} {
		weekdays := []*int{nil}
		for wd := range 7 {
			weekdays = append(weekdays, &wd)
		}

		for _, wd := range weekdays {
			want, err := legacyEnergyProfileFiltered(e, from, wd, percentile)
			require.NoError(t, err)

			got, err := energyProfileFiltered(e, from, wd, percentile)
			require.NoError(t, err)

			for i := range want {
				require.InDelta(t, want[i], got[i], 1e-9, "percentile %v weekday %v slot %d", percentile, wd, i)
			}
		}
	}

	for _, percentile := range []float64{0, 50, 90} {
		settings.SetFloat(keys.ProfilePercentile, percentile)
		t.Cleanup(func() { require.NoError(t, settings.Delete(keys.ProfilePercentile)) })

		want, err := legacyEnergyProfileTemperatureBinned(e)
		require.NoError(t, err)

		got, err := energyProfileTemperatureBinned(e)
		require.NoError(t, err)

		require.Len(t, got, len(want))
		for slot, bins := range want {
			require.Len(t, got[slot], len(bins), "percentile %v slot %d", percentile, slot)
			for bin, v := range bins {
				require.InDelta(t, v, got[slot][bin], 1e-9, "percentile %v slot %d bin %d", percentile, slot, bin)
			}
		}
	}

	// incomplete profile: no data for the requested range
	_, err := energyProfileFiltered(e, time.Now().AddDate(0, 0, 1), nil, 0)
	require.ErrorIs(t, err, ErrIncomplete)
}
