package metrics

import (
	"testing"
	"time"

	"github.com/evcc-io/evcc/db"
	"github.com/stretchr/testify/require"
)

func TestForecast(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, db.Instance.AutoMigrate(new(entity), new(forecast)))
	_, err := createEntity(Forecast, Forecast, Forecast)
	require.NoError(t, err)
	_, err = createEntity(PV, "pv1", Forecast) // unrelated entity titled like the forecast
	require.NoError(t, err)

	ts := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)
	at := func(i int) time.Time { return ts.Add(time.Duration(i) * time.Minute) }

	snapshots := func() []string {
		var res []string
		require.NoError(t, db.Instance.Model(new(forecast)).Order("ts").Pluck("solar", &res).Error)
		return res
	}

	// unchanged forecasts are skipped, a return to an older one is not
	for i, s := range []string{"[[1,2]]", "[[1,2]]", "[[1,3]]", "[[1,2]]"} {
		require.NoError(t, PersistForecast(at(i), []byte(s)))
	}
	require.Equal(t, []string{"[[1,2]]", "[[1,3]]", "[[1,2]]"}, snapshots())

	var slots []int64
	require.NoError(t, db.Instance.Model(new(forecast)).Distinct().Pluck("slot", &slots).Error)
	require.Equal(t, []int64{ts.Unix()}, slots)

	// deleting another entity keeps them
	require.NoError(t, deleteForecasts(db.Instance, at(0), at(4), []EnergyFilter{{Group: PV, Title: Forecast}}))
	require.Len(t, snapshots(), 3)

	require.NoError(t, deleteForecasts(db.Instance, at(0), at(3), []EnergyFilter{{Group: Forecast}}))
	require.Equal(t, []string{"[[1,2]]"}, snapshots())

	require.NoError(t, deleteForecasts(db.Instance, at(0), at(4), nil))
	require.Empty(t, snapshots())
}
