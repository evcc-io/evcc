package metrics

import (
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/evcc-io/evcc/db"
	"golang.org/x/sync/errgroup"
)

// flow sinks; sources reuse the group names PV, Battery, Grid
const Export = "export"

// Flow is the energy attributed from one source to one sink over the queried period.
type Flow struct {
	From         string  `json:"from"`
	To           string  `json:"to"`
	Energy       float64 `json:"energy"`                 // kWh
	Cost         float64 `json:"cost,omitempty"`         // home and loadpoint only
	PricedEnergy float64 `json:"pricedEnergy,omitempty"` // kWh with a price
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
// value. Consumption counts only the grid share that went to home and loadpoints.
type FlowCo2 struct {
	Consumption       float64 `json:"consumption"`
	ConsumptionEnergy float64 `json:"consumptionEnergy"` // kWh
	Baseline          float64 `json:"baseline"`
	AvgCo2            float64 `json:"avgCo2"` // g/kWh
}

// FlowBucket is the source to sink energy attribution of one bucket of a period
type FlowBucket struct {
	Start time.Time `json:"start"`
	Flows []Flow    `json:"flows"`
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
}

// price of energy from a source in this slot: grid at the grid price, own
// energy at the feed-in price it could have earned. Nothing is priced without a grid price.
func (s flowSlot) price(from string, energy float64) (cost, priced float64) {
	if s.Grid == nil {
		return 0, 0
	}
	if from == Grid {
		return energy * *s.Grid, energy
	}
	if s.FeedIn != nil {
		return energy * *s.FeedIn, energy
	}
	return 0, energy
}

// flowSum accumulates one flow over the period
type flowSum struct {
	Energy float64 `json:"e,omitempty"`
	Cost   float64 `json:"c,omitempty"`
	Priced float64 `json:"p,omitempty"`
}

func (f *flowSum) add(s flowSlot, from string, energy float64) {
	c, p := s.price(from, energy)
	f.Energy += energy
	f.Cost += c
	f.Priced += p
}

func (f *flowSum) merge(o flowSum) {
	f.Energy += o.Energy
	f.Cost += o.Cost
	f.Priced += o.Priced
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
}

func (a *flowAcc) merge(o *flowAcc) {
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
		Group("m.ts")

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

// accumulate attributes the energy of [from,to) from sources to sinks per
// 15min slot.
func accumulate(from, to time.Time) (*flowAcc, error) {
	return accumulateSlots(from, to, nil)
}

// accumulateSlots is accumulate, also reporting every flow of a slot by its
// flowSources and flowSinks index
func accumulateSlots(from, to time.Time, each func(ts int64, source, sink int, energy float64)) (*flowAcc, error) {
	// consumers and loadpoints are priced individually
	var ents []entity
	if err := db.Instance.Select(`id, "group"`).Where(`"group" IN ?`, []string{Consumer, Loadpoint}).Find(&ents).Error; err != nil {
		return nil, err
	}

	acc := &flowAcc{Entities: make(map[int]*flowEntity, len(ents))}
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
		var consumption, gridToConsumption float64
		var homeSink, lpSink [3]float64 // per flowSources entry
		attribute(s, func(from, to string, energy float64) {
			i, j := slices.Index(flowSources, from), slices.Index(flowSinks, to)
			if each != nil {
				each(s.Ts, i, j, energy)
			}
			f := &acc.Flows[i][j]
			if to != Home && to != Loadpoint {
				f.Energy += energy
				return
			}
			f.add(s, from, energy)
			consumption += energy
			if from == Grid {
				gridToConsumption += energy
			}
			if to == Home {
				homeSink[i] += energy
			} else {
				lpSink[i] += energy
			}
		})

		var tracked float64
		for _, se := range slotEntities {
			if se.Group == Loadpoint {
				se.share(s, se.energy, lpSink, s.Loadpoint)
			} else {
				se.share(s, se.energy, homeSink, s.Home)
				tracked += se.energy
			}
		}
		acc.Others.share(s, max(0, s.Home-tracked), homeSink, s.Home)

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
			acc.Co2.Consumption += gridToConsumption * *s.Co2 / 1e3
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
				res.Flows = append(res.Flows, Flow{From: from, To: to, Energy: roundEnergy(f.Energy), Cost: f.Cost, PricedEnergy: f.Priced})
			}
		}
	}

	for _, e := range list {
		sink := Home
		if e.Group == Loadpoint {
			sink = Loadpoint
		}
		ef := EntityFlows{Group: e.Group, Title: e.Title, Virtual: e == &others}
		for i, from := range flowSources {
			f := e.Flows[i]
			if energy := roundEnergy(f.Energy); energy > 0 {
				ef.Flows = append(ef.Flows, Flow{From: from, To: sink, Energy: energy, Cost: f.Cost, PricedEnergy: f.Priced})
			}
		}
		if len(ef.Flows) > 0 {
			res.Entities = append(res.Entities, ef)
		}
	}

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
// aggregate. Days and months read the rolled up days, shorter buckets the slots.
// Buckets without a flow are left out. Zero bounds are open ended.
func QueryFlowBuckets(from, to time.Time, aggregate string) ([]FlowBucket, error) {
	bucketStart, ok := aggregateStarts[aggregate]
	if !ok {
		return nil, errors.New("invalid aggregate value")
	}

	from, to, err := closeBounds(from, to, slotRange)
	if err != nil {
		return nil, err
	}

	sums := make(map[int64]*[3][4]float64)
	add := func(ts int64, source, sink int, energy float64) {
		start := bucketStart(time.Unix(ts, 0)).Unix()
		if sums[start] == nil {
			sums[start] = new([3][4]float64)
		}
		sums[start][source][sink] += energy
	}

	if aggregate == "day" || aggregate == "month" {
		for _, b := range buckets(from, to, aggregate) {
			acc, err := dailyFlow(time.Unix(b[0], 0), time.Unix(b[1], 0))
			if err != nil {
				return nil, err
			}
			for i, row := range acc.Flows {
				for j, f := range row {
					add(b[0], i, j, f.Energy)
				}
			}
		}
	} else if _, err := accumulateSlots(from, to, add); err != nil {
		return nil, err
	}

	var res []FlowBucket
	for _, start := range slices.Sorted(maps.Keys(sums)) {
		var flows []Flow
		for i, from := range flowSources {
			for j, to := range flowSinks {
				if energy := roundEnergy(sums[start][i][j]); energy > 0 {
					flows = append(flows, Flow{From: from, To: to, Energy: energy})
				}
			}
		}
		if len(flows) > 0 {
			res = append(res, FlowBucket{Start: time.Unix(start, 0), Flows: flows})
		}
	}
	return res, nil
}
