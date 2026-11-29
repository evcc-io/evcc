package metrics

import (
	"testing"
	"time"

	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/tariff"
	"github.com/stretchr/testify/require"
)

func TestFirstForecast(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, db.Instance.AutoMigrate(new(forecastFirst)))

	slot := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)
	next := slot.Add(tariff.SlotDuration)

	energy := func() map[int64]int64 {
		var rows []forecastFirst
		require.NoError(t, db.Instance.Order("ts").Find(&rows).Error)
		res := make(map[int64]int64)
		for _, r := range rows {
			res[r.Timestamp] = r.Energy
		}
		return res
	}

	require.NoError(t, PersistFirstForecast(map[time.Time]float64{slot: 1234.4}))

	// a later forecast keeps the first value and adds the new slot
	require.NoError(t, PersistFirstForecast(map[time.Time]float64{slot: 999, next: 0}))
	require.Equal(t, map[int64]int64{slot.Unix(): 1234, next.Unix(): 0}, energy())

	// deleting another entity keeps them
	require.NoError(t, deleteFirstForecast(db.Instance, slot, next.Add(tariff.SlotDuration), []EnergyFilter{{Group: PV}}))
	require.Len(t, energy(), 2)

	require.NoError(t, deleteFirstForecast(db.Instance, slot, next, []EnergyFilter{{Group: Forecast}}))
	require.Equal(t, map[int64]int64{next.Unix(): 0}, energy())

	require.NoError(t, deleteFirstForecast(db.Instance, slot, next.Add(tariff.SlotDuration), nil))
	require.Empty(t, energy())
}
