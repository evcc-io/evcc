package metrics

import (
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/db"
	"github.com/stretchr/testify/require"
)

func TestForecast(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, SetupSchema())

	clk := clock.NewMock()
	slot := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)
	clk.Set(slot)

	c, err := NewCollector(Forecast, Forecast, Forecast, WithClock(clk))
	require.NoError(t, err)
	pv, err := NewCollector(PV, "pv1", Forecast) // unrelated entity titled like the forecast
	require.NoError(t, err)

	snapshots := func() []forecast {
		var res []forecast
		require.NoError(t, db.Instance.Order("ts").Find(&res).Error)
		return res
	}

	// unchanged forecasts are skipped, a second change in the slot waits for the next one
	require.NoError(t, c.PersistForecast([]byte("[[1,2]]")))
	clk.Add(time.Minute)
	require.NoError(t, c.PersistForecast([]byte("[[1,2]]")))
	require.NoError(t, c.PersistForecast([]byte("[[1,3]]")))
	clk.Add(15 * time.Minute)
	require.NoError(t, c.PersistForecast([]byte("[[1,3]]")))

	res := snapshots()
	require.Len(t, res, 2)
	require.Equal(t, forecast{Meter: c.entity.Id, Ts: slot.Unix(), Created: slot.Unix(), Solar: "[[1,2]]"}, res[0])
	require.Equal(t, forecast{Meter: c.entity.Id, Ts: slot.Add(15 * time.Minute).Unix(), Created: clk.Now().Unix(), Solar: "[[1,3]]"}, res[1])

	// deleting another entity keeps them
	_, err = DeleteEnergy(slot, slot.Add(time.Hour), EnergyFilter{Group: PV, Title: pv.entity.Title})
	require.NoError(t, err)
	require.Len(t, snapshots(), 2)

	_, err = DeleteEnergy(slot, slot.Add(15*time.Minute), EnergyFilter{Group: Forecast})
	require.NoError(t, err)
	require.Len(t, snapshots(), 1)

	_, err = DeleteEnergy(slot, slot.Add(time.Hour))
	require.NoError(t, err)
	require.Empty(t, snapshots())
}
