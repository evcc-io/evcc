package metrics

import (
	"math"
	"time"

	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/tariff"
	"github.com/jinzhu/now"
	"gorm.io/gorm"
)

const (
	// groups
	Forecast    = "forecast"
	Temperature = "temperature"
	Battery     = "battery"
	Grid        = "grid"
	PV          = "pv"
	Home        = "home" // meter and group (virtual measurement)
	Loadpoint   = "loadpoint"
	Meter       = "meter"    // additional meter (ext, monitoring only)
	Consumer    = "consumer" // consumer meter (consumers list or aux)
)

type Collector struct {
	entity     entity
	accu       *Accumulator
	started    time.Time
	restored   bool      // meter readings seeded from db
	lastSlot   time.Time // last persisted slot at restore, for contiguity check
	statsCache EnergyStats

	energySmoother, returnEnergySmoother smoother
}

func NewCollector(group, name, title string, opt ...func(*Accumulator)) (*Collector, error) {
	entity, err := createEntity(group, name, title)
	if err != nil {
		return nil, err
	}

	c := &Collector{
		entity: entity,
		accu:   NewAccumulator(opt...),
	}

	// seed saved readings so the first delta covers the downtime
	if state := (AccumulatorState{entity.EnergyMeter, entity.ReturnEnergyMeter}); state.CompleteFor(group) {
		c.accu.Restore(state)
		c.restored = true
		// last persisted slot distinguishes a contiguous restart (energy stays
		// time-correct) from one that skipped whole slots (inflated catchup)
		var lastTs int64
		db.Instance.Model(new(meter)).Where("meter = ?", entity.Id).Select("COALESCE(max(ts), 0)").Scan(&lastTs)
		c.lastSlot = time.Unix(lastTs, 0)
	}

	return c, nil
}

// createEntity ensures the entity row exists and refreshes its title.
func createEntity(group, name, title string) (entity, error) {
	// keep history when a meter is regrouped "meter" -> "consumer" (aux, ext convert)
	if group == Consumer {
		var prev entity
		if db.Instance.Where(`"group" = ? AND name = ?`, Meter, name).Limit(1).Find(&prev).RowsAffected > 0 {
			// an existing consumer row blocks the relabel, otherwise the rolled up flows do not know the consumer yet
			if err := resetDaily(func(tx *gorm.DB) bool {
				res := tx.Model(&prev).UpdateColumn("group", Consumer)
				return res.Error == nil && res.RowsAffected > 0
			}); err != nil {
				return entity{}, err
			}
		}
	}

	e := entity{Group: group, Name: name}

	if err := db.Instance.Where(&e).Attrs(entity{Title: title}).FirstOrCreate(&e).Error; err != nil {
		return e, err
	}

	return e, e.updateTitle(title)
}

// updateTitle refreshes the entity's stored title if it changed
func (e *entity) updateTitle(title string) error {
	if title == "" || e.Title == title {
		return nil
	}

	e.Title = title
	return db.Instance.Model(e).UpdateColumn("title", title).Error
}

// updateIsTemp refreshes the entity's stored is_temp flag if it changed
func (e *entity) updateIsTemp(isTemp bool) error {
	if e.IsTemp == isTemp {
		return nil
	}

	e.IsTemp = isTemp
	return db.Instance.Model(e).UpdateColumn("is_temp", isTemp).Error
}

// UpdateTitle refreshes the collector entity's stored title if it changed.
func (c *Collector) UpdateTitle(title string) error {
	return c.entity.updateTitle(title)
}

func (c *Collector) process(fun func()) error {
	now := c.accu.clock.Now()

	fun()

	return c.advanceSlot(now)
}

// advanceSlot persists and resets the accumulator when now has entered a new
// slot, leaving it untouched within the current one.
func (c *Collector) advanceSlot(now time.Time) error {
	slotStart := now.Truncate(tariff.SlotDuration)
	var persisted time.Time

	switch {
	case c.started.IsZero():
		if c.restored {
			// seeded readings make the mid-slot start complete energy-wise
			c.started = slotStart
			return nil
		}
		// keep started un-truncated so a mid-slot start stays distinguishable
		c.started = now

	case slotStart.After(c.started):
		// persist the completed slot only if started is the immediately
		// preceding slot boundary - false for the mid-slot first slot and
		// for a slot reached after a data gap
		if c.started.Equal(slotStart.Add(-tariff.SlotDuration)) {
			// a restore that skipped whole slots dumps the downtime energy into
			// this single slot, inflating it - a contiguous restart keeps the
			// slot's meter delta time-correct, so only the former is recovered
			recovered := c.restored && !c.started.Equal(c.lastSlot.Add(tariff.SlotDuration))
			if err := c.persist(recovered); err != nil {
				return err
			}
			persisted = c.started
		}

		c.restored = false // only the first slot inherits recovery energy
		c.started = slotStart

	default:
		return nil
	}

	c.accu.resetSlot()

	if persisted.IsZero() {
		return nil
	}
	return fill(c.entity, persisted)
}

func (c *Collector) persist(recovered bool) (err error) {
	// the slot is retried on error, so it must not move the carry twice
	energySmoother, returnEnergySmoother := c.energySmoother, c.returnEnergySmoother
	defer func() {
		if err != nil {
			c.energySmoother, c.returnEnergySmoother = energySmoother, returnEnergySmoother
		}
	}()

	energy, returnEnergy := c.slotEnergy(recovered)
	if err := persist(c.entity, c.started, energy, returnEnergy, c.accu.SocTemp, recovered); err != nil {
		return err
	}

	// checkpoint meter readings for downtime recovery (scoped write, keeps identity intact)
	s := c.accu.Snapshot()
	c.entity.EnergyMeter = s.EnergyMeter
	c.entity.ReturnEnergyMeter = s.ReturnEnergyMeter
	return db.Instance.Model(&c.entity).UpdateColumns(map[string]any{
		"energy_meter":        s.EnergyMeter,
		"return_energy_meter": s.ReturnEnergyMeter,
	}).Error
}

// slotEnergy checks the metered energy of the completed slot against its sampled power.
// Power integrated directions are consistent by construction and only release a leftover carry,
// as do meter deltas reaching back before the slot's power samples (restart, failed reads).
func (c *Collector) slotEnergy(recovered bool) (float64, float64) {
	a := c.accu

	// downtime energy and failed power reads leave the slot without a reliable power range
	if recovered || !a.power.valid || a.powerFailed {
		return c.energySmoother.flush(a.Energy), c.returnEnergySmoother.flush(a.ReturnEnergy)
	}

	h := tariff.SlotDuration.Hours() / 1e3 // kWh per W
	name := c.entity.Group + " " + c.entity.Name

	// opposing phase flows advance both counters while cancelling in net power
	capped := a.energyMeter.last == nil || a.returnEnergyMeter.last == nil

	energy := directionEnergy(&c.energySmoother, name+" energy", a.energyMeter.last != nil, a.energyRead, a.energyGap, capped,
		a.Energy, a.powerEnergy, max(0, a.power.min)*h, max(0, a.power.max)*h)
	returnEnergy := directionEnergy(&c.returnEnergySmoother, name+" return energy", a.returnEnergyMeter.last != nil, a.returnEnergyRead, a.returnEnergyGap, capped,
		a.ReturnEnergy, a.powerReturnEnergy, max(0, -a.power.max)*h, max(0, -a.power.min)*h)

	// settle the carry with the day, so daily totals match the meter
	if end := c.started.Add(tariff.SlotDuration); end.Equal(now.With(end).BeginningOfDay()) {
		energy, returnEnergy = c.energySmoother.flush(energy), c.returnEnergySmoother.flush(returnEnergy)
	}

	return energy, returnEnergy
}

func directionEnergy(s *smoother, name string, metered, read, gap, capped bool, energy, integrated, lo, hi float64) float64 {
	switch {
	case !metered || gap:
		return s.flush(energy)
	case !read:
		return s.substitute(name, integrated)
	default:
		return s.apply(name, energy, integrated, lo, hi, capped)
	}
}

// SetSocTemp records the slot-start soc (temperature when isTemp).
// Advances the slot via process() so it can be used without a prior AddEnergy call.
func (c *Collector) SetSocTemp(value float64, isTemp bool) error {
	if err := c.process(func() { c.accu.setSocTemp(value) }); err != nil {
		return err
	}
	return c.entity.updateIsTemp(isTemp)
}

func (c *Collector) EnergyProfile(from time.Time) (*[96]float64, error) {
	return energyProfileFiltered(c.entity, from, nil, profilePercentile())
}

func (c *Collector) EnergyProfileWeekday(weekday time.Weekday) (*[96]float64, error) {
	wd := int(weekday)
	from := now.BeginningOfDay().AddDate(0, 0, -28)
	return energyProfileFiltered(c.entity, from, &wd, profilePercentile())
}

func (c *Collector) EnergyProfileTemperatureBinned() (map[int]map[int]float64, error) {
	return energyProfileTemperatureBinned(c.entity)
}

// LastSlotEnergy returns the energy in kWh of the most recently completed
// 15min slot, or false when it has not been persisted (boot, data gap) or
// contains recovered downtime energy.
func (c *Collector) LastSlotEnergy() (float64, bool) {
	ts := c.accu.clock.Now().Truncate(tariff.SlotDuration).Add(-tariff.SlotDuration)

	var m meter
	if db.Instance.Where("meter = ? AND ts = ? AND COALESCE(recovered, 0) = 0", c.entity.Id, ts.Unix()).Limit(1).Find(&m).RowsAffected == 0 {
		return 0, false
	}
	return m.Energy, true
}

// SetEnergy overwrites the current slot's energy in kWh for sources that yield
// the slot total rather than a delta. Repeated calls within a slot are
// idempotent, so the caller needs no tick bookkeeping of its own.
func (c *Collector) SetEnergy(energy float64) error {
	// advance first- the completed slot keeps the value it was last set to
	if err := c.advanceSlot(c.accu.clock.Now()); err != nil {
		return err
	}

	c.accu.Energy = energy
	return nil
}

// SetCapabilities drops the persisted reading for a direction the device no longer
// reports, so its energy falls back to power integration instead of freezing.
func (c *Collector) SetCapabilities(energy, returnEnergy bool) error {
	cols := make(map[string]any, 2)

	// keyed on the entity, since an incomplete state is left unrestored and would
	// otherwise resurface once the other direction is checkpointed again
	if !energy && c.entity.EnergyMeter != nil {
		c.accu.energyMeter = meterTotal{}
		c.entity.EnergyMeter = nil
		cols["energy_meter"] = nil
	}
	if !returnEnergy && c.entity.ReturnEnergyMeter != nil {
		c.accu.returnEnergyMeter = meterTotal{}
		c.entity.ReturnEnergyMeter = nil
		cols["return_energy_meter"] = nil
	}

	if len(cols) == 0 {
		return nil
	}

	// a surviving reading still covers the downtime for its own direction, so
	// keep the restore rather than discarding that delta with the cleared one
	c.restored = c.accu.energyMeter.last != nil || c.accu.returnEnergyMeter.last != nil

	return db.Instance.Model(&c.entity).UpdateColumns(cols).Error
}

func (c *Collector) SetEnergyMeterTotal(v float64) error {
	return c.process(func() {
		c.accu.SetEnergyMeterTotal(v)
	})
}

func (c *Collector) SetReturnEnergyMeterTotal(v float64) error {
	return c.process(func() {
		c.accu.SetReturnEnergyMeterTotal(v)
	})
}

// AddEnergy adds energy using meter totals if available, falling back to power
// integration only for directions without an energy meter. A direction that has
// reported a total before keeps using meter deltas even if a single read fails,
// so a transient failure is recovered via the next delta and not double-counted.
func (c *Collector) AddEnergy(energyTotal, returnEnergyTotal *float64, power float64) error {
	return c.process(func() {
		c.accu.setPower(power)

		// a failed power read is not sampled, but integrates as zero as before
		if math.IsNaN(power) {
			power = 0
		}

		// a direction that ever reported a total is metered, so a nil read is a
		// transient failure rather than a power-only meter
		hasEnergyMeter := energyTotal != nil || c.accu.energyMeter.last != nil
		hasReturnMeter := returnEnergyTotal != nil || c.accu.returnEnergyMeter.last != nil

		// integrate power for the unmetered direction first, since applying a
		// meter total advances the accumulator clock
		if power >= 0 {
			if !hasEnergyMeter {
				c.accu.AddPower(power)
			}
		} else if !hasReturnMeter {
			c.accu.AddPower(power)
		}

		if energyTotal != nil {
			c.accu.SetEnergyMeterTotal(*energyTotal)
		}
		if returnEnergyTotal != nil {
			c.accu.SetReturnEnergyMeterTotal(*returnEnergyTotal)
		}
	})
}
