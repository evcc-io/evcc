package metrics

import (
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/tariff"
	"golang.org/x/sync/errgroup"
)

// flow sinks; sources reuse the group names PV, Battery, Grid
const Export = "export"

// Flow is the energy attributed from one source to one sink over the queried period.
type Flow struct {
	From         string  `json:"from"`
	To           string  `json:"to"`
	Energy       float64 `json:"energy"`                 // kWh
	Cost         float64 `json:"cost,omitempty"`         // home and loadpoint on the period, every sink on a bucket
	PricedEnergy float64 `json:"pricedEnergy,omitempty"` // kWh with a price
	PvEnergy     float64 `json:"pvEnergy,omitempty"`     // kWh from pv, directly or via the battery, home and loadpoint only
}

// EntityFlows is what reached one consumer or loadpoint: per slot the sink's
// source split scaled to the entity's energy, priced at the slot's tariff.
type EntityFlows struct {
	Group   string `json:"group"`
	Title   string `json:"title"`
	Virtual bool   `json:"virtual,omitempty"` // home minus the tracked consumers
	Flows   []Flow `json:"flows"`
}

// FlowCost sums the grid tariff over the slots that carry a grid price. What
// home and loadpoints cost is on the flows that reached them.
type FlowCost struct {
	Import       float64 `json:"import"`
	Export       float64 `json:"export"`
	ImportEnergy float64 `json:"importEnergy"` // kWh with a price
	ExportEnergy float64 `json:"exportEnergy"` // kWh with a price
	AvgGrid      float64 `json:"avgGrid"`
}

// FlowCo2 sums the grid co2 intensity (kg) over the slots that carry a co2
// value. Consumption counts the grid share that went to home and loadpoints and
// the co2 the battery took from the grid.
type FlowCo2 struct {
	Consumption       float64 `json:"consumption"`
	ConsumptionEnergy float64 `json:"consumptionEnergy"` // kWh
	Baseline          float64 `json:"baseline"`
	AvgCo2            float64 `json:"avgCo2"` // g/kWh
}

// FlowBucket is the source to sink energy attribution of one bucket of a period
type FlowBucket struct {
	Start    time.Time     `json:"start"`
	Flows    []Flow        `json:"flows"`
	Entities []EntityFlows `json:"entities,omitempty"`
}

// FlowResult is the source to sink energy attribution of a period.
type FlowResult struct {
	Flows    []Flow              `json:"flows"`
	Buckets  []FlowBucket        `json:"buckets,omitempty"` // set by the caller
	Entities []EntityFlows       `json:"entities,omitempty"`
	Cost     *FlowCost           `json:"cost,omitempty"`
	Co2      *FlowCo2            `json:"co2,omitempty"`
	entities map[int]*flowEntity // consumer and loadpoint flows by entity id, for the loadpoint card
}

// flowSlot holds one 15min slot with all groups pivoted into columns
type flowSlot struct {
	Ts                                                  int64
	PV, GridIn, GridOut, BatIn, BatOut, Home, Loadpoint float64
	Grid, FeedIn, Co2                                   *float64
	batCost, batPriced, batCo2, batPv                   float64 // per kWh discharged, see batStock.discharge
}

// price of energy from a source in this slot: grid at the grid price, battery
// at what it cost to charge, own energy at the feed-in price it could have
// earned. Nothing is priced without a grid price.
func (s flowSlot) price(from string, energy float64) (cost, priced float64) {
	if s.Grid == nil {
		return 0, 0
	}
	if from == Grid {
		return energy * *s.Grid, energy
	}
	if from == Battery {
		return energy * s.batCost, energy * s.batPriced
	}
	if s.FeedIn != nil {
		return energy * *s.FeedIn, energy
	}
	return 0, energy
}

// pv is the part of energy from a source in this slot that was produced on site
func (s flowSlot) pv(from string, energy float64) float64 {
	switch from {
	case PV:
		return energy
	case Battery:
		return energy * s.batPv
	}
	return 0
}

// batStock is the energy in the battery with what it cost and emitted, carried
// from slot to slot. Charging adds energy at the price and co2 of its source,
// discharging takes it out at the average.
type batStock struct {
	Energy   float64 `json:"e,omitempty"` // kWh
	Cost     float64 `json:"c,omitempty"`
	Priced   float64 `json:"p,omitempty"` // kWh with a price
	Co2      float64 `json:"g,omitempty"` // g
	Co2Known float64 `json:"k,omitempty"` // kWh with a co2 value
	Pv       float64 `json:"s,omitempty"` // kWh charged from pv
}

// batteryEfficiency is the share of the charged energy a discharge gets back.
// Charged energy keeps its full cost and CO2, so a kWh out is dearer than a kWh in.
var batteryEfficiency = 0.9

func (b *batStock) charge(s flowSlot, from string, energy float64) {
	c, p := s.price(from, energy)
	stored := energy * batteryEfficiency
	b.Energy += stored
	b.Cost += c
	b.Priced += p * batteryEfficiency

	switch {
	case from == Grid && s.Co2 != nil:
		b.Co2 += energy * *s.Co2
		b.Co2Known += stored
	case from == PV && s.Co2 != nil:
		b.Co2Known += stored
	}

	if from == PV {
		b.Pv += stored
	}
}

func (b *batStock) scale(f float64) {
	b.Energy *= f
	b.Cost *= f
	b.Priced *= f
	b.Co2 *= f
	b.Co2Known *= f
	b.Pv *= f
}

// discharge takes the slot's battery output out of the stock and sets its
// price, co2 and pv share per kWh. What the stock cannot cover is own
// energy from pv at the feed-in price and without co2.
func (b *batStock) discharge(s *flowSlot) {
	x := s.BatOut
	if x <= 0 {
		return
	}

	var take float64
	if b.Energy > 0 {
		take = min(1, x/b.Energy)
	}
	cost, priced := b.Cost*take, b.Priced*take
	rest := x - b.Energy*take
	pv := b.Pv*take + rest

	// energy without a co2 value does not dilute the average
	var co2 float64
	if b.Co2Known > 0 {
		co2 = b.Co2 / b.Co2Known * b.Energy * take
	}

	b.scale(1 - take)

	if rest > 0 {
		c, p := s.price(PV, rest)
		cost += c
		priced += p
	}
	s.batCost, s.batPriced, s.batCo2, s.batPv = cost/x, priced/x, co2/x, pv/x
}

// flowSum accumulates one flow over the period
type flowSum struct {
	Energy float64 `json:"e,omitempty"`
	Cost   float64 `json:"c,omitempty"`
	Priced float64 `json:"p,omitempty"`
	Pv     float64 `json:"s,omitempty"`
}

func (f *flowSum) add(s flowSlot, from string, energy float64) {
	c, p := s.price(from, energy)
	f.Energy += energy
	f.Cost += c
	f.Priced += p
	f.Pv += s.pv(from, energy)
}

func (f *flowSum) merge(o flowSum) {
	f.Energy += o.Energy
	f.Cost += o.Cost
	f.Priced += o.Priced
	f.Pv += o.Pv
}

var (
	flowSources = []string{PV, Battery, Grid}
	flowSinks   = []string{Home, Battery, Loadpoint, Export}
	// export first: only own energy can feed it
	attributionSinks = []string{Export, Home, Battery, Loadpoint}
)

// attribute distributes the slot's sources onto its sinks in priority order:
// pv before battery before grid, export before home before battery charge
// before loadpoints. Any balance mismatch is dropped.
func attribute(s flowSlot, add func(from, to string, energy float64)) {
	src := map[string]float64{PV: s.PV, Battery: s.BatOut, Grid: s.GridIn}
	dst := map[string]float64{Home: s.Home, Battery: s.BatIn, Loadpoint: s.Loadpoint, Export: s.GridOut}

	for _, from := range flowSources {
		for _, to := range attributionSinks {
			if from == to || (from == Grid && to == Export) {
				continue
			}
			if x := min(src[from], dst[to]); x > 0 {
				add(from, to, x)
				src[from] -= x
				dst[to] -= x
			}
		}
	}
}

// flowEntity is a consumer or loadpoint priced on its own
type flowEntity struct {
	entity  `json:"-"`
	Flows   [3]flowSum `json:"f"` // per flowSources entry
	Metered float64    `json:"m"` // kWh, including slots the sources cannot cover
}

// share gives the entity its energy in the sink's source split of the slot.
// Dividing by the metered sink leaves out the part its sources cannot cover.
func (e *flowEntity) share(s flowSlot, energy float64, sink [3]float64, metered float64) {
	if energy <= 0 || metered <= 0 {
		return
	}
	for i, from := range flowSources {
		e.Flows[i].add(s, from, energy*sink[i]/metered)
	}
}

func (e *flowEntity) merge(o *flowEntity) {
	for i := range e.Flows {
		e.Flows[i].merge(o.Flows[i])
	}
	e.Metered += o.Metered
}

// flowAcc is the unrounded attribution of a period. Periods add up, which
// lets the daily rollup store one per day. A change to a field here or in
// FlowCost and FlowCo2 needs the rollup rebuilt, see LoadDaily.
type flowAcc struct {
	Flows     [3][4]flowSum       `json:"flows"`    // per flowSources and flowSinks entry
	Entities  map[int]*flowEntity `json:"entities"` // consumers and loadpoints by entity id
	Others    flowEntity          `json:"others"`   // home minus the tracked consumers
	Cost      FlowCost            `json:"cost"`     // AvgGrid holds the sum
	CostSlots float64             `json:"costSlots"`
	Co2       FlowCo2             `json:"co2"` // AvgCo2 holds the sum
	Co2Slots  float64             `json:"co2Slots"`
	Battery   batStock            `json:"battery"` // at the end of the period
}

// merge adds the period o, which follows a
func (a *flowAcc) merge(o *flowAcc) {
	a.Battery = o.Battery

	for i := range a.Flows {
		for j := range a.Flows[i] {
			a.Flows[i][j].merge(o.Flows[i][j])
		}
	}
	for id, e := range o.Entities {
		if a.Entities[id] == nil {
			a.Entities[id] = new(flowEntity)
		}
		a.Entities[id].merge(e)
	}
	a.Others.merge(&o.Others)

	a.Cost.Import += o.Cost.Import
	a.Cost.Export += o.Cost.Export
	a.Cost.ImportEnergy += o.Cost.ImportEnergy
	a.Cost.ExportEnergy += o.Cost.ExportEnergy
	a.Cost.AvgGrid += o.Cost.AvgGrid
	a.CostSlots += o.CostSlots

	a.Co2.Consumption += o.Co2.Consumption
	a.Co2.ConsumptionEnergy += o.Co2.ConsumptionEnergy
	a.Co2.AvgCo2 += o.Co2.AvgCo2
	a.Co2Slots += o.Co2Slots
}

// slotEnergy is the energy of a consumer or loadpoint in one slot
type slotEnergy struct {
	*flowEntity
	energy float64
}

// entitySlots returns the energy of the given entities per slot. Without the
// entities join this reads their rows (the bulk of the table) about twice as
// fast as pivoting them along with the groups.
func entitySlots(entities map[int]*flowEntity, from, to time.Time) (map[int64][]slotEnergy, error) {
	res := make(map[int64][]slotEnergy)
	if len(entities) == 0 {
		return res, nil
	}

	tx := db.Instance.Table("meters").
		Select("ts, meter, energy").
		Where("meter IN ? AND energy <> 0", slices.Collect(maps.Keys(entities))).
		Where("ts >= ? AND ts < ?", from.Unix(), to.Unix())

	rows, err := tx.Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var ts int64
		var id int
		var energy float64
		if err := rows.Scan(&ts, &id, &energy); err != nil {
			return nil, err
		}
		e := entities[id]
		e.Metered += energy
		res[ts] = append(res[ts], slotEnergy{e, energy})
	}

	return res, rows.Err()
}

// sinkSlots returns the source and home meters pivoted per slot, with the slot's tariff
func sinkSlots(from, to time.Time) ([]flowSlot, error) {
	var res []flowSlot

	// month by month: sqlite sorts the slots of a period in memory, up to the page cache size
	for _, b := range buckets(from, to, "month") {
		slots, err := sinkSlotsUnsplit(time.Unix(b[0], 0), time.Unix(b[1], 0))
		if err != nil {
			return nil, err
		}
		res = append(res, slots...)
	}

	return res, nil
}

// sinkSlotsUnsplit reads the period with a single query
func sinkSlotsUnsplit(from, to time.Time) ([]flowSlot, error) {
	tx := db.Instance.Table("meters m").
		Select(`
			m.ts,
			COALESCE(SUM(CASE WHEN e."group" = 'pv' THEN m.energy END), 0) AS pv,
			COALESCE(SUM(CASE WHEN e."group" = 'grid' THEN m.energy END), 0) AS grid_in,
			COALESCE(SUM(CASE WHEN e."group" = 'grid' THEN m.return_energy END), 0) AS grid_out,
			COALESCE(SUM(CASE WHEN e."group" = 'battery' THEN m.energy END), 0) AS bat_in,
			COALESCE(SUM(CASE WHEN e."group" = 'battery' THEN m.return_energy END), 0) AS bat_out,
			COALESCE(SUM(CASE WHEN e."group" = 'home' THEN m.energy END), 0) AS home,
			t.grid, t.feedin, t.co2`).
		Joins("JOIN entities e ON m.meter = e.id").
		Joins("LEFT JOIN tariffs t ON t.ts = m.ts").
		Where(`e."group" IN ?`, []string{PV, Grid, Battery, Home}).
		Where("m.ts >= ? AND m.ts < ?", from.Unix(), to.Unix()).
		Group("m.ts").Order("m.ts")

	rows, err := tx.Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var res []flowSlot
	for rows.Next() {
		var s flowSlot
		// scanned by hand: gorm's reflective ScanRows dominates long periods
		if err := rows.Scan(&s.Ts, &s.PV, &s.GridIn, &s.GridOut, &s.BatIn, &s.BatOut, &s.Home, &s.Grid, &s.FeedIn, &s.Co2); err != nil {
			return nil, err
		}
		res = append(res, s)
	}

	return res, rows.Err()
}

// stockAt returns the battery stock at ts: the end of the last rolled up day
// before it, advanced slot by slot. The rolled up days are a prefix of the
// history, see writeDays.
func stockAt(ts time.Time) (batStock, error) {
	var last flowDay
	if err := db.Instance.Where("day < ?", dayStart(ts).Unix()).Order("day DESC").Limit(1).Find(&last).Error; err != nil {
		return batStock{}, err
	}

	var stock batStock
	var from time.Time
	if last.Data != "" {
		var day flowAcc
		if err := json.Unmarshal([]byte(last.Data), &day); err != nil {
			return batStock{}, err
		}
		stock, from = day.Battery, nextDay(time.Unix(last.Day, 0))
	} else {
		// nothing rolled up before ts, the stock builds up from the first slot
		first, _, err := slotRange()
		if err != nil || first == 0 {
			return stock, err
		}
		from = time.Unix(first, 0)
	}

	if !from.Before(ts) {
		return stock, nil
	}

	slots, err := sinkSlots(from, ts)
	if err != nil {
		return batStock{}, err
	}
	for _, s := range slots {
		stock.discharge(&s)
		attribute(s, func(from, to string, energy float64) {
			if to == Battery {
				stock.charge(s, from, energy)
			}
		})
	}
	return stock, nil
}

// BatteryValue returns the average price per kWh, the CO2 in g/kWh and the pv
// share of the energy in the battery, as last computed by Rollup. A value is nil
// when the stock knows no priced energy, none with a CO2 value or none at all.
func BatteryValue() (price, co2, pvShare *float64) {
	valueMu.Lock()
	defer valueMu.Unlock()
	return valuePrice, valueCo2, valuePvShare
}

// updateBatteryValue computes the stock at the start of the 15min slot of now
func updateBatteryValue(now time.Time) error {
	stock, err := stockAt(now.Truncate(tariff.SlotDuration))
	if err != nil {
		return err
	}

	var price, co2, pvShare *float64
	if stock.Priced > 0 {
		price = new(stock.Cost / stock.Priced)
	}
	if stock.Co2Known > 0 {
		co2 = new(stock.Co2 / stock.Co2Known)
	}
	if stock.Energy > 0 {
		pvShare = new(stock.Pv / stock.Energy)
	}

	valueMu.Lock()
	valuePrice, valueCo2, valuePvShare = price, co2, pvShare
	valueMu.Unlock()
	return nil
}

var (
	valueMu                            sync.Mutex
	valuePrice, valueCo2, valuePvShare *float64
)

// accumulate attributes the energy of [from,to) from sources to sinks per
// 15min slot, starting with the given battery stock.
func accumulate(from, to time.Time, stock batStock) (*flowAcc, error) {
	return accumulateSlots(from, to, stock, nil, nil)
}

// accumulateSlots is accumulate, also reporting every flow of a slot by its
// flowSources and flowSinks index, and each consumer or loadpoint's share of that slot
func accumulateSlots(from, to time.Time, stock batStock, each func(ts int64, source, sink int, energy, cost, priced float64), eachEntity func(ts int64, id int, part flowEntity)) (*flowAcc, error) {
	// consumers and loadpoints are priced individually
	var ents []entity
	if err := db.Instance.Select(`id, "group"`).Where(`"group" IN ?`, []string{Consumer, Loadpoint}).Find(&ents).Error; err != nil {
		return nil, err
	}

	acc := &flowAcc{Entities: make(map[int]*flowEntity, len(ents)), Battery: stock}
	for _, e := range ents {
		acc.Entities[e.Id] = &flowEntity{entity: e}
	}

	// both reads are bound by page lookups and run side by side on WAL readers
	var perSlot map[int64][]slotEnergy
	var slots []flowSlot
	var eg errgroup.Group
	eg.Go(func() error {
		var err error
		perSlot, err = entitySlots(acc.Entities, from, to)
		return err
	})
	eg.Go(func() error {
		var err error
		slots, err = sinkSlots(from, to)
		return err
	})
	if err := eg.Wait(); err != nil {
		return nil, err
	}

	for _, s := range slots {
		// the slot's loadpoints add up to their sink
		slotEntities := perSlot[s.Ts]
		for _, se := range slotEntities {
			if se.Group == Loadpoint {
				s.Loadpoint += se.energy
			}
		}

		// energy that reached home and loadpoints, and the grid's part of it.
		// Consumption a slot's sources cannot cover (meter mismatch, coarse
		// counters) stays out of the cost model on both sides.
		var consumption, gridToConsumption, batteryToConsumption float64
		var homeSink, lpSink [3]float64 // per flowSources entry
		acc.Battery.discharge(&s)
		attribute(s, func(from, to string, energy float64) {
			i, j := slices.Index(flowSources, from), slices.Index(flowSinks, to)
			c, p := s.price(from, energy)
			if each != nil {
				each(s.Ts, i, j, energy, c, p)
			}
			f := &acc.Flows[i][j]
			if to != Home && to != Loadpoint {
				// stored for the buckets, the period result keeps cost on home and loadpoint
				f.Energy += energy
				f.Cost += c
				f.Priced += p
				if to == Battery {
					acc.Battery.charge(s, from, energy)
				}
				return
			}
			f.add(s, from, energy)
			consumption += energy
			switch from {
			case Grid:
				gridToConsumption += energy
			case Battery:
				batteryToConsumption += energy
			}
			if to == Home {
				homeSink[i] += energy
			} else {
				lpSink[i] += energy
			}
		})

		var tracked float64
		for _, se := range slotEntities {
			var part flowEntity
			if se.Group == Loadpoint {
				part.share(s, se.energy, lpSink, s.Loadpoint)
			} else {
				part.share(s, se.energy, homeSink, s.Home)
				tracked += se.energy
			}
			se.merge(&part)
			if eachEntity != nil {
				eachEntity(s.Ts, se.Id, part)
			}
		}
		var others flowEntity
		others.share(s, max(0, s.Home-tracked), homeSink, s.Home)
		acc.Others.merge(&others)
		if eachEntity != nil {
			eachEntity(s.Ts, 0, others)
		}

		if s.Grid != nil {
			acc.Cost.Import += s.GridIn * *s.Grid
			acc.Cost.ImportEnergy += s.GridIn
			acc.Cost.AvgGrid += *s.Grid
			acc.CostSlots++
			if s.FeedIn != nil {
				acc.Cost.Export += s.GridOut * *s.FeedIn
				acc.Cost.ExportEnergy += s.GridOut
			}
		}

		if s.Co2 != nil {
			acc.Co2.Consumption += (gridToConsumption**s.Co2 + batteryToConsumption*s.batCo2) / 1e3
			acc.Co2.ConsumptionEnergy += consumption
			acc.Co2.AvgCo2 += *s.Co2
			acc.Co2Slots++
		}
	}

	return acc, nil
}

// result rounds the attribution and names its entities
func (a *flowAcc) result() (FlowResult, error) {
	var ents []entity
	if err := db.Instance.Select(`id, "group", COALESCE(NULLIF(title,''), name) AS title`).
		Where(`"group" IN ?`, []string{Consumer, Loadpoint}).Order(`"group", title`).Find(&ents).Error; err != nil {
		return FlowResult{}, err
	}

	// meters sharing a title are one entity, as in the history
	entities := make(map[int]*flowEntity, len(ents))
	byTitle := make(map[[2]string]*flowEntity)
	list := make([]*flowEntity, 0, len(ents)+1)
	for _, e := range ents {
		key := [2]string{e.Group, e.Title}
		if byTitle[key] == nil {
			byTitle[key] = &flowEntity{entity: e}
			list = append(list, byTitle[key])
		}
		entities[e.Id] = byTitle[key]
		if f := a.Entities[e.Id]; f != nil {
			byTitle[key].merge(f)
		}
	}

	others := a.Others
	others.Group = Consumer
	list = append(list, &others)

	var res FlowResult
	for i, from := range flowSources {
		for j, to := range flowSinks {
			if f := a.Flows[i][j]; roundEnergy(f.Energy) > 0 {
				flow := Flow{From: from, To: to, Energy: roundEnergy(f.Energy)}
				if to == Home || to == Loadpoint {
					flow.Cost, flow.PricedEnergy, flow.PvEnergy = f.Cost, f.Priced, roundEnergy(f.Pv)
				}
				res.Flows = append(res.Flows, flow)
			}
		}
	}

	res.Entities = entityFlowsOf(list, &others)

	if a.CostSlots > 0 {
		cost := a.Cost
		cost.AvgGrid /= a.CostSlots
		res.Cost = &cost
	}

	if a.Co2Slots > 0 {
		co2 := a.Co2
		co2.AvgCo2 /= a.Co2Slots
		co2.Baseline = co2.AvgCo2 * co2.ConsumptionEnergy / 1e3
		res.Co2 = &co2
	}

	res.entities = entities
	return res, nil
}

// entityFlowsOf names the priced consumers and loadpoints, others last
func entityFlowsOf(list []*flowEntity, others *flowEntity) []EntityFlows {
	var res []EntityFlows
	for _, e := range list {
		sink := Home
		if e.Group == Loadpoint {
			sink = Loadpoint
		}
		ef := EntityFlows{Group: e.Group, Title: e.Title, Virtual: e == others}
		for i, from := range flowSources {
			f := e.Flows[i]
			if energy := roundEnergy(f.Energy); energy > 0 {
				ef.Flows = append(ef.Flows, Flow{From: from, To: sink, Energy: energy, Cost: f.Cost, PricedEnergy: f.Priced, PvEnergy: roundEnergy(f.Pv)})
			}
		}
		if len(ef.Flows) > 0 {
			res = append(res, ef)
		}
	}
	return res
}

func pricedEntities() ([]entity, error) {
	var ents []entity
	err := db.Instance.Select(`id, "group", COALESCE(NULLIF(title,''), name) AS title`).
		Where(`"group" IN ?`, []string{Consumer, Loadpoint}).Order(`"group", title`).Find(&ents).Error
	return ents, err
}

// namedEntities merges meters that share a title and names the result
func (a *flowAcc) namedEntities(ents []entity) []EntityFlows {
	byTitle := make(map[[2]string]*flowEntity)
	list := make([]*flowEntity, 0, len(ents)+1)
	for _, e := range ents {
		key := [2]string{e.Group, e.Title}
		if byTitle[key] == nil {
			byTitle[key] = &flowEntity{entity: e}
			list = append(list, byTitle[key])
		}
		if f := a.Entities[e.Id]; f != nil {
			byTitle[key].merge(f)
		}
	}

	others := a.Others
	others.Group = Consumer
	list = append(list, &others)
	return entityFlowsOf(list, &others)
}

// QueryFlow attributes the energy of [from,to) from sources to sinks per 15min
// slot and sums the result. Zero bounds are open ended.
func QueryFlow(from, to time.Time) (FlowResult, error) {
	acc, err := dailyFlow(from, to)
	if err != nil {
		return FlowResult{}, err
	}
	return acc.result()
}

// QueryFlowBuckets attributes the energy of [from,to) per bucket of the
// aggregate, with the cost of every flow. Days and months read the rolled up
// days, shorter buckets the slots. Buckets without a flow are left out. Zero
// bounds are open ended.
func QueryFlowBuckets(from, to time.Time, aggregate string) ([]FlowBucket, error) {
	bucketStart, ok := aggregateStarts[aggregate]
	if !ok {
		return nil, ErrInvalidAggregate
	}

	from, to, err := closeBounds(from, to, slotRange)
	if err != nil {
		return nil, err
	}

	type bucketAcc struct {
		flows    [3][4]flowSum
		entities map[int]*flowEntity
		others   flowEntity
	}
	sums := make(map[int64]*bucketAcc)
	bucket := func(ts int64) *bucketAcc {
		start := bucketStart(time.Unix(ts, 0)).Unix()
		if sums[start] == nil {
			sums[start] = &bucketAcc{entities: make(map[int]*flowEntity)}
		}
		return sums[start]
	}
	add := func(ts int64, source, sink int, energy, cost, priced float64) {
		f := &bucket(ts).flows[source][sink]
		f.Energy += energy
		f.Cost += cost
		f.Priced += priced
	}
	addEntity := func(ts int64, id int, part flowEntity) {
		b := bucket(ts)
		if id == 0 {
			b.others.merge(&part)
			return
		}
		if b.entities[id] == nil {
			b.entities[id] = new(flowEntity)
		}
		b.entities[id].merge(&part)
	}

	ents, err := pricedEntities()
	if err != nil {
		return nil, err
	}
	named := make(map[int64][]EntityFlows)
	if aggregate == "day" || aggregate == "month" {
		for _, b := range buckets(from, to, aggregate) {
			acc, err := dailyFlow(time.Unix(b[0], 0), time.Unix(b[1], 0))
			if err != nil {
				return nil, err
			}
			for i, row := range acc.Flows {
				for j, f := range row {
					add(b[0], i, j, f.Energy, f.Cost, f.Priced)
				}
			}
			named[bucketStart(time.Unix(b[0], 0)).Unix()] = acc.namedEntities(ents)
		}
	} else {
		stock, err := stockAt(from)
		if err != nil {
			return nil, err
		}
		if _, err = accumulateSlots(from, to, stock, add, addEntity); err != nil {
			return nil, err
		}
		for start, b := range sums {
			acc := &flowAcc{Entities: b.entities, Others: b.others}
			named[start] = acc.namedEntities(ents)
		}
	}

	var res []FlowBucket
	for _, start := range slices.Sorted(maps.Keys(sums)) {
		var flows []Flow
		for i, from := range flowSources {
			for j, to := range flowSinks {
				f := sums[start].flows[i][j]
				if energy := roundEnergy(f.Energy); energy > 0 {
					flows = append(flows, Flow{From: from, To: to, Energy: energy, Cost: f.Cost, PricedEnergy: f.Priced})
				}
			}
		}
		if len(flows) > 0 {
			res = append(res, FlowBucket{Start: time.Unix(start, 0), Flows: flows, Entities: named[start]})
		}
	}
	return res, nil
}
