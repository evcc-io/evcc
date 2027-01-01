package metrics

import (
	"math"
	"testing"
	"time"

	"github.com/evcc-io/evcc/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func collectFlows(s flowSlot) map[string]float64 {
	res := make(map[string]float64)
	attribute(s, func(from, to string, energy float64) {
		res[from+">"+to] += energy
	})
	return res
}

func withEfficiency(t *testing.T, eta float64) {
	t.Helper()
	prev := batteryEfficiency
	batteryEfficiency = eta
	t.Cleanup(func() { batteryEfficiency = prev })
}

func TestAttribute(t *testing.T) {
	for _, tc := range []struct {
		name string
		slot flowSlot
		want map[string]float64
	}{
		{
			"pv covers home, loadpoint and export",
			flowSlot{PV: 10, Home: 2, Loadpoint: 3, GridOut: 5},
			map[string]float64{"pv>home": 2, "pv>loadpoint": 3, "pv>export": 5},
		},
		{
			"battery charge before loadpoints, grid fills the rest",
			flowSlot{PV: 4, Home: 2, BatIn: 3, Loadpoint: 6, GridIn: 7},
			map[string]float64{"pv>home": 2, "pv>battery": 2, "grid>battery": 1, "grid>loadpoint": 6},
		},
		{
			"battery discharge after pv, never to battery",
			flowSlot{PV: 1, BatOut: 3, BatIn: 1, Home: 2, Loadpoint: 1, GridIn: 1},
			map[string]float64{"pv>home": 1, "battery>home": 1, "battery>loadpoint": 1, "grid>battery": 1},
		},
		{
			"import and export in one slot, export before home",
			flowSlot{PV: 5, GridIn: 2, GridOut: 3, Home: 4},
			map[string]float64{"pv>export": 3, "pv>home": 2, "grid>home": 2},
		},
		{
			"battery covers the export pv cannot",
			flowSlot{PV: 1, BatOut: 2, GridIn: 1, GridOut: 2, Home: 2},
			map[string]float64{"pv>export": 1, "battery>export": 1, "battery>home": 1, "grid>home": 1},
		},
		{
			"grid never exports, mismatch dropped",
			flowSlot{GridIn: 2, GridOut: 1, Home: 1},
			map[string]float64{"grid>home": 1},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, collectFlows(tc.slot))
		})
	}
}

func TestQueryFlow(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, SetupSchema())

	entities := make(map[string]entity)
	for _, group := range []string{PV, Grid, Battery, Home, Loadpoint} {
		e := entity{Name: group, Group: group}
		require.NoError(t, db.Instance.FirstOrCreate(&e, entity{Name: group}).Error)
		entities[group] = e
	}

	base := time.Date(2026, 9, 1, 12, 0, 0, 0, time.Now().Location())
	slot := func(i int) time.Time { return base.Add(time.Duration(i) * 15 * time.Minute) }

	// slot 0: sunny, export; slot 1: night, battery exports while the grid is imported; slot 2: outside range
	require.NoError(t, persist(entities[PV], slot(0), 2, 0, nil, false))
	require.NoError(t, persist(entities[Home], slot(0), 0.5, 0, nil, false))
	require.NoError(t, persist(entities[Battery], slot(0), 0.5, 0, nil, false))
	require.NoError(t, persist(entities[Grid], slot(0), 0, 1, nil, false))

	require.NoError(t, persist(entities[Grid], slot(1), 1, 0.5, nil, false))
	require.NoError(t, persist(entities[Battery], slot(1), 0, 0.5, nil, false))
	require.NoError(t, persist(entities[Home], slot(1), 0.5, 0, nil, false))
	require.NoError(t, persist(entities[Loadpoint], slot(1), 1, 0, nil, false))

	require.NoError(t, persist(entities[Grid], slot(2), 5, 0, nil, false))
	require.NoError(t, persist(entities[Home], slot(2), 5, 0, nil, false))

	// tariffs only for slot 1
	grid, feedin := 0.3, 0.1
	require.NoError(t, PersistTariffs(slot(1), &grid, &feedin, nil, nil))

	res, err := QueryFlow(slot(0), slot(2))
	require.NoError(t, err)

	// only slot 1 is priced: grid to home and loadpoint at 0.3, half the loadpoint stays uncovered
	assert.Equal(t, []Flow{
		{From: PV, To: Home, Energy: 0.5, PvEnergy: 0.5},
		{From: PV, To: Battery, Energy: 0.5},
		{From: PV, To: Export, Energy: 1},
		{From: Battery, To: Export, Energy: 0.5},
		{From: Grid, To: Home, Energy: 0.5, Cost: 0.15, PricedEnergy: 0.5},
		{From: Grid, To: Loadpoint, Energy: 0.5, Cost: 0.15, PricedEnergy: 0.5},
	}, res.Flows)

	require.NotNil(t, res.Cost)
	assert.InDelta(t, 0.3, res.Cost.Import, 1e-9)
	assert.InDelta(t, 0.05, res.Cost.Export, 1e-9)
	assert.InDelta(t, 1, res.Cost.ImportEnergy, 1e-9)
	assert.InDelta(t, 0.5, res.Cost.ExportEnergy, 1e-9)
	assert.InDelta(t, 0.3, res.Cost.AvgGrid, 1e-9)

	assert.Nil(t, res.Co2)
}

func TestQueryFlowEntities(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, SetupSchema())

	create := func(group, name string) entity {
		e := entity{Name: name, Group: group, Title: name}
		require.NoError(t, db.Instance.FirstOrCreate(&e, entity{Name: name}).Error)
		return e
	}
	pv, grid, home := create(PV, PV), create(Grid, Grid), create(Home, Home)
	carport, garage := create(Loadpoint, "carport"), create(Loadpoint, "garage")
	noon, evening := create(Consumer, "noon"), create(Consumer, "evening")
	noon2 := entity{Name: "noon2", Group: Consumer, Title: "noon"}
	require.NoError(t, db.Instance.Create(&noon2).Error)

	base := time.Date(2026, 9, 1, 12, 0, 0, 0, time.Now().Location())
	slot := func(i int) time.Time { return base.Add(time.Duration(i) * 15 * time.Minute) }
	tariff := func(i int, price float64) {
		feedin := 0.1
		require.NoError(t, PersistTariffs(slot(i), &price, &feedin, nil, nil))
	}

	// slot 0: solar covers home and carport, the noon consumer runs
	require.NoError(t, persist(pv, slot(0), 2, 0, nil, false))
	require.NoError(t, persist(home, slot(0), 1, 0, nil, false))
	require.NoError(t, persist(carport, slot(0), 1, 0, nil, false))
	require.NoError(t, persist(noon, slot(0), 0.4, 0, nil, false))
	tariff(0, 0.3)

	// slot 1: grid covers home and garage, the evening consumer runs
	require.NoError(t, persist(grid, slot(1), 2, 0, nil, false))
	require.NoError(t, persist(home, slot(1), 1, 0, nil, false))
	require.NoError(t, persist(garage, slot(1), 1, 0, nil, false))
	require.NoError(t, persist(evening, slot(1), 0.4, 0, nil, false))
	tariff(1, 0.4)

	// slot 2: both consumers exceed home, others clamps to zero
	require.NoError(t, persist(grid, slot(2), 0.5, 0, nil, false))
	require.NoError(t, persist(home, slot(2), 0.5, 0, nil, false))
	require.NoError(t, persist(noon, slot(2), 0.4, 0, nil, false))
	require.NoError(t, persist(evening, slot(2), 0.4, 0, nil, false))
	tariff(2, 0.2)

	// slot 3: grid covers half of home, a second "noon" meter runs
	require.NoError(t, persist(grid, slot(3), 0.5, 0, nil, false))
	require.NoError(t, persist(home, slot(3), 1, 0, nil, false))
	require.NoError(t, persist(noon2, slot(3), 0.4, 0, nil, false))
	tariff(3, 0.5)

	res, err := QueryFlow(slot(0), slot(4))
	require.NoError(t, err)

	round := func(flows []Flow) []Flow {
		for i := range flows {
			flows[i].Cost = math.Round(flows[i].Cost*1e9) / 1e9
			flows[i].PricedEnergy = math.Round(flows[i].PricedEnergy*1e9) / 1e9
		}
		return flows
	}

	// the sinks as before, consumers never enter the attribution
	assert.Equal(t, []Flow{
		{From: PV, To: Home, Energy: 1, Cost: 0.1, PricedEnergy: 1, PvEnergy: 1},
		{From: PV, To: Loadpoint, Energy: 1, Cost: 0.1, PricedEnergy: 1, PvEnergy: 1},
		{From: Grid, To: Home, Energy: 2, Cost: 0.75, PricedEnergy: 2},
		{From: Grid, To: Loadpoint, Energy: 1, Cost: 0.4, PricedEnergy: 1},
	}, round(res.Flows))

	// each entity priced by the slots it ran in, not the sink average, and only
	// for the part its sink's sources covered
	require.Len(t, res.Entities, 5)
	for i := range res.Entities {
		round(res.Entities[i].Flows)
	}
	assert.Equal(t, []EntityFlows{
		{Group: Consumer, Title: "evening", Flows: []Flow{
			{From: Grid, To: Home, Energy: 0.8, Cost: 0.24, PricedEnergy: 0.8},
		}},
		{Group: Consumer, Title: "noon", Flows: []Flow{
			{From: PV, To: Home, Energy: 0.4, Cost: 0.04, PricedEnergy: 0.4, PvEnergy: 0.4},
			{From: Grid, To: Home, Energy: 0.6, Cost: 0.18, PricedEnergy: 0.6},
		}},
		{Group: Loadpoint, Title: "carport", Flows: []Flow{
			{From: PV, To: Loadpoint, Energy: 1, Cost: 0.1, PricedEnergy: 1, PvEnergy: 1},
		}},
		{Group: Loadpoint, Title: "garage", Flows: []Flow{
			{From: Grid, To: Loadpoint, Energy: 1, Cost: 0.4, PricedEnergy: 1},
		}},
		{Group: Consumer, Virtual: true, Flows: []Flow{
			{From: PV, To: Home, Energy: 0.6, Cost: 0.06, PricedEnergy: 0.6, PvEnergy: 0.6},
			{From: Grid, To: Home, Energy: 0.9, Cost: 0.39, PricedEnergy: 0.9},
		}},
	}, res.Entities)
}

func TestBatStock(t *testing.T) {
	withEfficiency(t, 1)

	grid, feedIn := 0.5, 0.1
	slot := func(batOut float64) flowSlot { return flowSlot{BatOut: batOut, Grid: &grid, FeedIn: &feedIn} }

	var stock batStock
	// charged from grid at 0.5 and from pv at 0.1: 2 kWh for 0.6
	stock.charge(slot(0), Grid, 1)
	stock.charge(slot(0), PV, 1)
	assert.Equal(t, batStock{Energy: 2, Cost: 0.6, Priced: 2, Pv: 1}, stock)

	// half of it out at the average 0.3
	s := slot(1)
	stock.discharge(&s)
	assert.InDelta(t, 0.3, s.batCost, 1e-9)
	assert.InDelta(t, 1, s.batPriced, 1e-9)
	assert.InDelta(t, 1, stock.Energy, 1e-9)
	assert.InDelta(t, 0.3, stock.Cost, 1e-9)
	assert.InDelta(t, 0.5, s.batPv, 1e-9)

	// more than left: the stock at 0.3, the remaining 2 kWh at the feed-in price
	s = slot(3)
	stock.discharge(&s)
	assert.InDelta(t, (0.3+2*0.1)/3, s.batCost, 1e-9)
	assert.InDelta(t, (0.5+2)/3, s.batPv, 1e-9)
	assert.Equal(t, batStock{}, stock)

	// empty stock, own energy at the feed-in price
	s = slot(1)
	stock.discharge(&s)
	assert.InDelta(t, 0.1, s.batCost, 1e-9)
	assert.InDelta(t, 1, s.batPv, 1e-9)

	// energy charged without a price does not dilute the average
	stock.charge(flowSlot{}, Grid, 1)
	stock.charge(slot(0), Grid, 1)
	s = slot(2)
	stock.discharge(&s)
	assert.InDelta(t, 0.25, s.batCost, 1e-9)
	assert.InDelta(t, 0.5, s.batPriced, 1e-9)
	assert.Zero(t, s.batPv)
}

func TestBatStockCo2(t *testing.T) {
	withEfficiency(t, 1)

	grid, feedIn, co2 := 0.5, 0.1, 400.0
	slot := func(batOut float64, co2 *float64) flowSlot {
		return flowSlot{BatOut: batOut, Grid: &grid, FeedIn: &feedIn, Co2: co2}
	}

	var stock batStock
	// 1 kWh from the grid at 400 g and 1 kWh from pv: 200 g/kWh
	stock.charge(slot(0, &co2), Grid, 1)
	stock.charge(slot(0, &co2), PV, 1)

	s := slot(1, &co2)
	stock.discharge(&s)
	assert.InDelta(t, 200, s.batCo2, 1e-9)
	assert.InDelta(t, 200, stock.Co2, 1e-9)

	// more than left: the remaining 3 kWh are own energy without co2
	s = slot(4, &co2)
	stock.discharge(&s)
	assert.InDelta(t, 200.0/4, s.batCo2, 1e-9)
	assert.Equal(t, batStock{}, stock)

	// grid energy without a co2 value does not dilute the average
	stock.charge(slot(0, nil), Grid, 1)
	stock.charge(slot(0, &co2), Grid, 1)
	s = slot(2, &co2)
	stock.discharge(&s)
	assert.InDelta(t, 400, s.batCo2, 1e-9)

	// neither does pv: without any co2 value the stock knows none
	stock.charge(slot(0, nil), Grid, 1)
	stock.charge(slot(0, nil), PV, 1)
	assert.Zero(t, stock.Co2Known)
}

// 10% lost on the way in: 2 kWh from the grid at 0.5 leave 1.8 kWh in the battery
func TestBatStockEfficiency(t *testing.T) {
	withEfficiency(t, 0.9)

	grid, feedIn, co2 := 0.5, 0.1, 400.0
	slot := flowSlot{Grid: &grid, FeedIn: &feedIn, Co2: &co2}

	var stock batStock
	stock.charge(slot, Grid, 2)
	assert.InDelta(t, 1.8, stock.Energy, 1e-9)

	s := flowSlot{BatOut: 1.8, Grid: &grid, FeedIn: &feedIn, Co2: &co2}
	stock.discharge(&s)
	assert.InDelta(t, 1/1.8, s.batCost, 1e-9)
	assert.InDelta(t, 1, s.batPriced, 1e-9)
	assert.InDelta(t, 800/1.8, s.batCo2, 1e-9)
	assert.Equal(t, batStock{}, stock)
}

// the battery is charged from the grid at night and discharged on the next day
func TestQueryFlowBatteryAcrossDays(t *testing.T) {
	withEfficiency(t, 1)

	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, SetupSchema())

	entities := make(map[string]entity)
	for _, group := range []string{PV, Grid, Battery, Home} {
		e := entity{Name: group, Group: group}
		require.NoError(t, db.Instance.FirstOrCreate(&e, entity{Name: group}).Error)
		entities[group] = e
	}

	// across a month, the slots are read month by month
	day1 := time.Date(2026, 8, 31, 0, 0, 0, 0, time.Local)
	day2, day3 := nextDay(day1), nextDay(nextDay(day1))

	// day 1 night: 2 kWh from the grid into the battery at 0.25
	// day 2 noon: home takes them from the battery while the grid costs 0.5, the battery cost 0.25
	night, noon := day1.Add(2*time.Hour), day2.Add(12*time.Hour)
	for ts := day1; ts.Before(day3); ts = ts.Add(15 * time.Minute) {
		var grid, batIn, batOut, home float64
		switch ts {
		case night:
			grid, batIn = 2, 2
		case noon:
			batOut, home = 2, 2
		}
		require.NoError(t, persist(entities[PV], ts, 0, 0, nil, false))
		require.NoError(t, persist(entities[Home], ts, home, 0, nil, false))
		require.NoError(t, persist(entities[Grid], ts, grid, 0, nil, false))
		require.NoError(t, persist(entities[Battery], ts, batIn, batOut, nil, false))
		price, co2 := 0.25, 400.0
		if ts.Day() == day2.Day() {
			price, co2 = 0.5, 100
		}
		require.NoError(t, PersistTariffs(ts, &price, new(0.125), &co2, nil))
	}

	flow := func(r FlowResult, from, to string) Flow {
		for _, f := range r.Flows {
			if f.From == from && f.To == to {
				return f
			}
		}
		return Flow{}
	}

	// from the slots, from the stock of the rolled up first day, from both days rolled up
	for rolledUp, now := range []time.Time{day1, day2.Add(12 * time.Hour), day3.Add(12 * time.Hour)} {
		require.NoError(t, rollupDays(now))
		require.Len(t, rolled(t), rolledUp)

		// the second day alone knows what the battery cost on the first
		res, err := QueryFlow(day2, day3)
		require.NoError(t, err)
		f := flow(res, Battery, Home)
		assert.InDelta(t, 0.5, f.Cost, 1e-9, rolledUp)
		assert.InDelta(t, 2, f.PricedEnergy, 1e-9, rolledUp)
		assert.Zero(t, f.PvEnergy, rolledUp)

		// the battery carries the co2 of the night: 2 kWh at 400 g
		require.NotNil(t, res.Co2)
		assert.InDelta(t, 0.8, res.Co2.Consumption, 1e-9, rolledUp)

		// the grid energy is priced once, when the battery discharges
		res, err = QueryFlow(day1, day3)
		require.NoError(t, err)
		assert.InDelta(t, 0.5, flow(res, Battery, Home).Cost, 1e-9, rolledUp)
		f = flow(res, Grid, Battery)
		assert.InDelta(t, 2, f.Energy, 1e-9, rolledUp)
		assert.Zero(t, f.Cost, rolledUp)
		require.NotNil(t, res.Co2)
		assert.InDelta(t, 0.8, res.Co2.Consumption, 1e-9, rolledUp)

		// a period that starts in the middle of the first day
		res, err = QueryFlow(day1.Add(3*time.Hour), day3)
		require.NoError(t, err)
		assert.InDelta(t, 0.5, flow(res, Battery, Home).Cost, 1e-9, rolledUp)
	}

	// the stock after the night, and empty after the noon
	require.NoError(t, updateBatteryValue(day2.Add(6*time.Hour)))
	c, g, _ := BatteryValue()
	require.NotNil(t, c)
	require.NotNil(t, g)
	assert.InDelta(t, 0.25, *c, 1e-9)
	assert.InDelta(t, 400, *g, 1e-9)

	require.NoError(t, updateBatteryValue(day2.Add(13*time.Hour)))
	c, g, _ = BatteryValue()
	assert.Nil(t, c)
	assert.Nil(t, g)
}

// bucketFlows lists the flows of every bucket as "source>sink" by its local start
func bucketFlows(t *testing.T, from, to time.Time, aggregate string) map[string]map[string]float64 {
	t.Helper()
	buckets, err := QueryFlowBuckets(from, to, aggregate)
	require.NoError(t, err)

	res := make(map[string]map[string]float64)
	for _, b := range buckets {
		flows := make(map[string]float64)
		for _, f := range b.Flows {
			flows[f.From+">"+f.To] = f.Energy
		}
		res[b.Start.Format("2006-01-02 15:04")] = flows
	}
	return res
}

func TestQueryFlowBuckets(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, SetupSchema())

	entities := make(map[string]entity)
	for _, group := range []string{PV, Grid, Battery, Home, Loadpoint} {
		e := entity{Name: group, Group: group}
		require.NoError(t, db.Instance.FirstOrCreate(&e, entity{Name: group}).Error)
		entities[group] = e
	}

	at := func(day, hour int) time.Time { return time.Date(2026, 11, day, hour, 0, 0, 0, time.Local) }
	energy := func(group string, ts time.Time, energy, returnEnergy float64) {
		require.NoError(t, persist(entities[group], ts, energy, returnEnergy, nil, false))
	}

	// 1st, sunny noon: production covers house and car, charges the battery and is exported
	energy(PV, at(1, 12), 10, 0)
	energy(Home, at(1, 12), 4, 0)
	energy(Loadpoint, at(1, 12), 2, 0)
	energy(Battery, at(1, 12), 2, 0)
	energy(Grid, at(1, 12), 0, 2)

	// 2nd, night: the battery is charged from the grid
	energy(Grid, at(2, 2), 14, 0)
	energy(Battery, at(2, 2), 9, 0)
	energy(Home, at(2, 2), 5, 0)

	// 2nd, noon: the little sun goes to the house
	energy(PV, at(2, 12), 1, 0)
	energy(Home, at(2, 12), 1, 0)

	check := func(t *testing.T) {
		assert.Equal(t, map[string]map[string]float64{
			"2026-11-02 02:00": {"grid>home": 5, "grid>battery": 9},
			"2026-11-02 12:00": {"pv>home": 1},
		}, bucketFlows(t, at(2, 0), at(3, 0), "15m"), "slots of the 2nd")

		assert.Equal(t, map[string]map[string]float64{
			"2026-11-01 00:00": {"pv>home": 4, "pv>loadpoint": 2, "pv>battery": 2, "pv>export": 2},
			"2026-11-02 00:00": {"pv>home": 1, "grid>home": 5, "grid>battery": 9},
		}, bucketFlows(t, at(1, 0), at(31, 0), "day"), "days of the month")

		// the month is the sum of its days: grid charging stays apart from the solar charge
		assert.Equal(t, map[string]map[string]float64{
			"2026-11-01 00:00": {
				"pv>home": 5, "pv>loadpoint": 2, "pv>battery": 2, "pv>export": 2,
				"grid>home": 5, "grid>battery": 9,
			},
		}, bucketFlows(t, at(1, 0), at(31, 0), "month"), "months of the year")
	}

	t.Run("from slots", check)

	require.NoError(t, rollupDays(at(5, 0)))
	require.NotEmpty(t, rolled(t))
	t.Run("from rolled up days", check)

	_, err := QueryFlowBuckets(at(1, 0), at(31, 0), "week")
	assert.ErrorIs(t, err, ErrInvalidAggregate)
}

func TestQueryFlowBucketCosts(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, SetupSchema())

	entities := make(map[string]entity)
	for _, group := range []string{PV, Grid, Battery, Home, Loadpoint} {
		e := entity{Name: group, Group: group}
		require.NoError(t, db.Instance.FirstOrCreate(&e, entity{Name: group}).Error)
		entities[group] = e
	}

	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.Local)
	energy := func(group string, energy, returnEnergy float64) {
		require.NoError(t, persist(entities[group], at, energy, returnEnergy, nil, false))
	}
	energy(PV, 10, 0)
	energy(Home, 4, 0)
	energy(Loadpoint, 2, 0)
	energy(Battery, 2, 0)
	energy(Grid, 0, 2)
	grid, feedin := 0.3, 0.1
	require.NoError(t, PersistTariffs(at, &grid, &feedin, nil, nil))

	check := func(t *testing.T, aggregate string) {
		t.Helper()
		buckets, err := QueryFlowBuckets(at, at.Add(15*time.Minute), aggregate)
		require.NoError(t, err)
		require.Len(t, buckets, 1)
		cost := map[string]Flow{}
		for _, f := range buckets[0].Flows {
			cost[f.From+">"+f.To] = f
		}
		assert.InDelta(t, 0.4, cost["pv>home"].Cost, 1e-9)
		assert.InDelta(t, 0.2, cost["pv>loadpoint"].Cost, 1e-9)
		assert.InDelta(t, 0.2, cost["pv>battery"].Cost, 1e-9)
		assert.InDelta(t, 0.2, cost["pv>export"].Cost, 1e-9)
		require.Len(t, buckets[0].Entities, 2)
		byGroup := map[string]EntityFlows{}
		for _, e := range buckets[0].Entities {
			byGroup[e.Group] = e
		}
		assert.InDelta(t, 0.2, byGroup[Loadpoint].Flows[0].Cost, 1e-9)
		assert.InDelta(t, 0.4, byGroup[Consumer].Flows[0].Cost, 1e-9)
		assert.True(t, byGroup[Consumer].Virtual)
	}

	check(t, "15m")
	require.NoError(t, rollupDays(at.Add(48*time.Hour)))
	check(t, "day")
}
