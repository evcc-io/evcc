package demo

import (
	"math"
	"testing"
	"time"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/metrics"
	"github.com/evcc-io/evcc/core/session"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/plugin/javascript"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var now = time.Date(2026, time.December, 10, 17, 5, 0, 0, time.UTC)

func TestSimulation(t *testing.T) {
	s := newSim()

	var kwp, yield, june, december, charged float64
	for _, a := range arrays {
		kwp += a.kwp
	}

	end := now.Truncate(slotDuration)
	for ts := end.AddDate(-1, 0, 0); ts.Before(end); ts = ts.Add(slotDuration) {
		x := s.step(ts)

		pv := x.pv[0] + x.pv[1] + x.pv[2]
		lp := x.lp[0] + x.lp[1] + x.lp[2]
		require.InDelta(t, pv+x.grid+x.discharge, x.home+lp+x.charge, 1e-9, "balance at %s", ts)

		require.GreaterOrEqual(t, x.soc, 0.0)
		require.LessOrEqual(t, x.soc, 100.0)
		require.GreaterOrEqual(t, x.home, x.consumer[0]+x.consumer[1]+x.consumer[2]+x.consumer[3]+x.consumer[4])

		yield += pv * slotHours
		charged += (x.lp[0] + x.lp[1]) * slotHours
		switch ts.Month() {
		case time.June:
			june += pv
		case time.December:
			december += pv
		}
	}
	for i := range s.cars {
		s.close(i)
	}

	assert.InDelta(t, 975, yield/kwp, 125, "kWh/kWp")
	assert.Zero(t, pv(0, now.Add(6*time.Hour)), "night")
	assert.Greater(t, june, 3*december)

	var sessions, pv, battery, autarky float64
	vehicles := map[string]int{}
	for _, s := range s.sessions {
		sessions += s.ChargedEnergy
		pv += s.ChargedEnergy * *s.PvShare
		battery += s.ChargedEnergy * *s.BatteryShare
		autarky += s.ChargedEnergy * *s.Autarky
		vehicles[s.Loadpoint+"/"+s.Vehicle]++
		assert.True(t, s.Finished.After(s.Created))
		assert.InDelta(t, 0.5, *s.Autarky, 0.5)
		assert.LessOrEqual(t, *s.PvShare+*s.BatteryShare, 1.0+1e-9)
		assert.LessOrEqual(t, *s.Autarky, *s.PvShare+*s.BatteryShare+1e-9)
	}
	assert.InDelta(t, charged, sessions, 0.01*charged, "sessions match loadpoint energy")
	assert.Greater(t, pv, 0.0, "sessions use solar energy")
	assert.Greater(t, battery, 0.0, "sessions use battery energy")
	assert.Less(t, autarky, pv+battery, "battery energy partly from grid")
	assert.Greater(t, autarky, pv, "battery energy partly from solar")
	assert.Greater(t, s.stock.pv, 0.0, "battery holds solar energy")
	assert.Less(t, s.stock.pv, 1.0, "battery holds grid energy")
	assert.Len(t, vehicles, 3, "cars only, no heat pump")
	assert.Greater(t, vehicles["Carport/green Honda e"], 50)
}

func TestSeed(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	assert.False(t, Seeded())
	require.NoError(t, Seed(now))
	require.NoError(t, Start())
	assert.True(t, Seeded())
	assert.Error(t, Seed(now), "database in use")

	entities, err := metrics.ListEntities()
	require.NoError(t, err)
	assert.Len(t, entities, 16)

	// history ends before the current slot
	end := now.Truncate(slotDuration)
	last, err := metrics.QueryEnergy(end.Add(-slotDuration), end.Add(time.Hour), "15m", false, metrics.EnergyFilter{Group: metrics.Battery})
	require.NoError(t, err)
	require.Len(t, last, 1)
	require.Len(t, last[0].Data, 1)
	assert.Equal(t, "Basement", last[0].Title)
	assert.NotNil(t, last[0].Data[0].SocTemp)

	tariffs, err := metrics.QueryTariffs(end.AddDate(-1, 0, 0), end, "")
	require.NoError(t, err)
	assert.Len(t, tariffs, int(end.Sub(end.AddDate(-1, 0, 0))/slotDuration))

	limit, err := settings.Float(keys.BatteryGridChargeLimit)
	require.NoError(t, err)
	assert.Equal(t, gridChargeLimit, limit, "demo.sql")

	var sessions int64
	require.NoError(t, db.Instance.Model(new(session.Session)).Count(&sessions).Error)
	assert.Greater(t, sessions, int64(300))

	// live values
	vm, err := javascript.RegisteredVM("shared", "")
	require.NoError(t, err)
	soc, err := vm.Eval("state.batterySoc")
	require.NoError(t, err)
	assert.InDelta(t, *last[0].Data[0].SocTemp, lo.Must(soc.ToFloat()), 0.1, "continues where the history ends")

	v, err := vm.Eval(`gridPower() + chargePower(0) + heatPower() + heatTemp() + demo.consumer(0) + JSON.parse(demo.rates.solar()).length + state.batterySoc`)
	require.NoError(t, err)
	f, err := v.ToFloat()
	require.NoError(t, err)
	assert.False(t, math.IsNaN(f))
	assert.Greater(t, f, 384.0)
}

func TestTariff(t *testing.T) {
	cheap := func(month time.Month) (res int) {
		for ts := time.Date(2026, month, 1, 0, 0, 0, 0, time.Local); ts.Month() == month; ts = ts.Add(time.Hour) {
			if ts.Hour() < 5 && price(ts) <= gridChargeLimit {
				res++
			}
		}
		return res
	}
	assert.Greater(t, cheap(time.January), 5*31*3/4, "winter nights are mostly below the grid charging limit")
	assert.Zero(t, cheap(time.July))

	// no jump at midnight
	midnight := time.Date(2026, 12, 6, 0, 0, 0, 0, time.Local)
	assert.InDelta(t, co2(midnight.Add(-slotDuration)), co2(midnight), 15)
	assert.InDelta(t, price(midnight.Add(-slotDuration)), price(midnight), 0.02)
}
