package circuit

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/plugin"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/evcc-io/evcc/util/grid"
	"github.com/evcc-io/evcc/util/modbus"
)

var _ api.Circuit = (*Circuit)(nil)

// the circuit instances to control the load
type Circuit struct {
	mu  sync.RWMutex
	log *util.Logger

	title    string
	parent   api.Circuit   // parent circuit
	children []api.Circuit // child circuits
	meter    api.Meter     // meter to determine current power
	timeout  time.Duration

	maxCurrent    float64                 // max allowed current
	maxPower      float64                 // max allowed power
	getMaxCurrent func() (float64, error) // dynamic max allowed current
	getMaxPower   func() (float64, error) // dynamic max allowed power

	current float64
	power   float64

	hems api.HEMS               // only set on the root circuit, supplies the HEMS consumption cap
	peak api.ConsumptionLimiter // only set on the root circuit, supplies the grid import peak target
	slot api.ConsumptionLimiter // only set on the root circuit, supplies the peak target capped by the running slot's budget

	currentUpdated time.Time
	powerUpdated   time.Time

	demand map[api.CircuitMeasurements]demand // headroom reserved for loads against lower ranked loads
}

// demand is what a load asks the circuit for
type demand struct {
	api.CircuitDemand
	power float64 // reserved until drawn: the request where this circuit caps it, the grant otherwise
}

// amount is a power and the current it takes
type amount struct {
	power, current float64
}

func init() {
	registry.AddCtx(api.Custom, NewConfigurableFromConfig)
}

// NewConfigurableFromConfig creates a new circuit from config
func NewConfigurableFromConfig(ctx context.Context, other map[string]any) (api.Circuit, error) {
	cc := struct {
		Title         string         // title
		ParentRef     string         `mapstructure:"parent"` // parent circuit reference
		MeterRef      string         `mapstructure:"meter"`  // meter reference
		MaxCurrent    float64        // the max allowed current
		MaxPower      float64        // the max allowed power
		GetMaxCurrent *plugin.Config // dynamic max allowed current
		GetMaxPower   *plugin.Config // dynamic max allowed power
		Timeout       time.Duration  // timeout between meter updates
	}{
		Timeout: time.Minute,
	}

	// drop circuit type- all circuits are custom
	delete(other, "type")

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	var meter api.Meter
	if cc.MeterRef != "" {
		dev, err := config.Meters().ByName(cc.MeterRef)
		if err != nil {
			return nil, err
		}
		// disabled meter has no instance, circuit falls back to loadpoint sum
		meter = dev.Instance()
	}

	log := util.ContextLoggerWithDefault(ctx, util.NewLogger("circuit"))
	circuit, err := New(log, cc.Title, cc.MaxCurrent, cc.MaxPower, meter, cc.Timeout)
	if err != nil {
		return nil, err
	}

	circuit.getMaxPower, err = cc.GetMaxPower.FloatGetter(ctx)
	if err != nil {
		return nil, err
	}

	circuit.getMaxCurrent, err = cc.GetMaxCurrent.FloatGetter(ctx)
	if err != nil {
		return nil, err
	}

	if cc.ParentRef != "" {
		dev, err := config.Circuits().ByName(cc.ParentRef)
		if err != nil {
			return nil, err
		}
		parent := dev.Instance()
		if parent == nil {
			return nil, fmt.Errorf("missing parent circuit instance: %s", cc.ParentRef)
		}
		circuit.setParent(parent)
	}

	return circuit, err
}

// New creates a circuit
func New(log *util.Logger, title string, maxCurrent, maxPower float64, meter api.Meter, timeout time.Duration) (*Circuit, error) {
	c := &Circuit{
		log:        log,
		title:      title,
		maxCurrent: maxCurrent,
		maxPower:   maxPower,
		meter:      meter,
		timeout:    timeout,
	}

	if maxPower == 0 {
		c.log.DEBUG.Printf("validation of max power disabled")
	}

	if maxCurrent == 0 {
		c.log.DEBUG.Printf("validation of max phase current disabled")
	} else if meter != nil && !api.HasCap[api.PhaseCurrents](meter) {
		return nil, errors.New("meter does not support phase currents")
	}

	return c, nil
}

func (c *Circuit) GetTitle() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.title
}

func (c *Circuit) SetTitle(title string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.title = title
}

// GetParent returns the parent circuit
func (c *Circuit) GetParent() api.Circuit {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.parent
}

// setParent set parent circuit
func (c *Circuit) setParent(parent api.Circuit) error {
	// prevent cyclical dependency
	for p := parent.GetParent(); p != nil; p = p.GetParent() {
		if c == p {
			return fmt.Errorf("cycle detected: %s and %s cannot be mutual parents", c.GetTitle(), parent.GetTitle())
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.parent != nil {
		return errors.New("circuit already has a parent")
	}
	c.parent = parent
	if parent != nil {
		parent.RegisterChild(c)
	}
	return nil
}

// SetHEMS attaches the HEMS instance to the circuit. Valid on root circuit only.
func (c *Circuit) SetHEMS(hems api.HEMS) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hems = hems
}

// HasMeter returns the max power setting
func (c *Circuit) HasMeter() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.meter != nil
}

// GetMaxPower returns the configured max power setting.
func (c *Circuit) GetMaxPower() float64 {
	if c.getMaxPower != nil {
		res, err := c.getMaxPower()
		if err == nil {
			return res
		}
		c.log.WARN.Printf("get max power: %v", err)
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.maxPower
}

// EffectiveMaxPower returns the configured max power clamped by the HEMS
// consumption limit and the grid import peak target. Only the root circuit
// applies these clamps; non-root callers walk up the parent chain via ValidatePower.
func (c *Circuit) EffectiveMaxPower() float64 {
	c.mu.RLock()
	limiters := []api.ConsumptionLimiter{c.hems, c.peak}
	c.mu.RUnlock()

	return c.limitedMaxPower(limiters)
}

// validateMaxPower returns the effective max power further capped by the running slot's budget.
// The budget only applies to load management, planning keeps the steady EffectiveMaxPower.
func (c *Circuit) validateMaxPower() float64 {
	c.mu.RLock()
	limiters := []api.ConsumptionLimiter{c.hems, c.peak, c.slot}
	c.mu.RUnlock()

	return c.limitedMaxPower(limiters)
}

// limitedMaxPower returns the configured max power clamped by the limiters
func (c *Circuit) limitedMaxPower(limiters []api.ConsumptionLimiter) float64 {
	res := c.GetMaxPower()

	// unconfigured max power or limit means unlimited
	for _, l := range limiters {
		if l == nil {
			continue
		}
		if limit := l.MaxConsumptionPower(); limit != nil && *limit > 0 && (res <= 0 || *limit < res) {
			res = *limit
		}
	}

	return res
}

// SetPeakLimiter attaches the grid import peak target and its cap by the running slot's budget.
// Valid on root circuit only.
func (c *Circuit) SetPeakLimiter(peak, slot api.ConsumptionLimiter) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.peak = peak
	c.slot = slot
}

// SetMaxPower sets the max power
func (c *Circuit) SetMaxPower(power float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.maxPower = power
}

// GetMaxCurrent returns the max current setting
func (c *Circuit) GetMaxCurrent() float64 {
	if c.getMaxCurrent != nil {
		res, err := c.getMaxCurrent()
		if err == nil {
			return res
		}
		c.log.WARN.Printf("get max current: %v", err)
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.maxCurrent
}

// SetMaxCurrent sets the max current
func (c *Circuit) SetMaxCurrent(current float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.maxCurrent = current
}

// RegisterChild registers child circuit
func (c *Circuit) RegisterChild(child api.Circuit) {
	c.children = append(c.children, child)
}

func (c *Circuit) updateLoadpoints(loadpoints []api.CircuitLoad) {
	c.power = 0
	c.current = 0

	for _, lp := range loadpoints {
		if lp.GetCircuit() != c {
			continue
		}

		c.power += lp.GetChargePower()
		c.current += lp.GetMaxPhaseCurrent()
	}
}

func (c *Circuit) overloadOnError(t time.Time, val *float64) {
	if c.timeout > 0 && time.Since(t) > c.timeout {
		*val = math.MaxFloat64
	}
}

func (c *Circuit) updateMeters() error {
	if f, err := backoff.RetryWithData(c.meter.CurrentPower, modbus.Backoff()); err == nil {
		c.power = f
		c.powerUpdated = time.Now()
	} else {
		c.overloadOnError(c.powerUpdated, &c.power)
		if _, ok := api.Cap[api.PhaseCurrents](c.meter); ok {
			c.overloadOnError(c.currentUpdated, &c.current)
		}
		return fmt.Errorf("circuit power: %w", err)
	}

	if phaseMeter, ok := api.Cap[api.PhaseCurrents](c.meter); ok {
		var i1, i2, i3 float64
		if err := backoff.Retry(func() error {
			var err error
			i1, i2, i3, err = phaseMeter.Currents()
			return err
		}, modbus.Backoff()); err != nil {
			c.overloadOnError(c.currentUpdated, &c.current)
			return fmt.Errorf("circuit currents: %w", err)
		}

		var p1, p2, p3 float64
		var powersErr error
		if phaseMeter, ok := api.Cap[api.PhasePowers](c.meter); ok {
			// phases needed for signed currents, unsigned currents overestimate load which is safe
			if p1, p2, p3, powersErr = phaseMeter.Powers(); powersErr != nil {
				p1, p2, p3 = 0, 0, 0
				powersErr = fmt.Errorf("circuit powers: %w", powersErr)
			}
		}

		c.current = max(util.SignFromPower(i1, p1), util.SignFromPower(i2, p2), util.SignFromPower(i3, p3))
		c.currentUpdated = time.Now()

		return powersErr
	}

	return nil
}

func (c *Circuit) Update(loadpoints []api.CircuitLoad) (err error) {
	maxPower := c.GetMaxPower()
	maxCurrent := c.GetMaxCurrent()

	defer func() {
		if maxPower != 0 && c.power > maxPower {
			c.log.WARN.Printf("over power detected: %.0fW > %.0fW", c.power, maxPower)
		} else {
			c.log.DEBUG.Printf("power: %.0fW", c.power)
		}

		if maxCurrent != 0 && c.current > maxCurrent {
			c.log.WARN.Printf("over current detected: %.3gA > %.3gA", c.current, maxCurrent)
		} else {
			c.log.DEBUG.Printf("current: %.3gA", c.current)
		}
	}()

	// update children depth-first, a failing child must not leave this circuit stale
	var errs []error
	for _, ch := range c.children {
		if err := ch.Update(loadpoints); err != nil {
			errs = append(errs, err)
		}
	}

	// meter available
	if c.meter != nil {
		return errors.Join(append(errs, c.updateMeters())...)
	}

	// no meter available
	c.updateLoadpoints(loadpoints)
	for _, ch := range c.children {
		c.power += ch.GetChargePower()
		c.current += ch.GetMaxPhaseCurrent()
	}

	return errors.Join(errs...)
}

// GetChargePower returns the actual power
func (c *Circuit) GetChargePower() float64 {
	return c.power
}

// GetMaxPhaseCurrent returns the actual current
func (c *Circuit) GetMaxPhaseCurrent() float64 {
	return c.current
}

// SetDemand registers what a load asks for. Lower ranked loads see the power it does not
// draw yet as reserved and shed it on their next update.
func (c *Circuit) SetDemand(load api.CircuitMeasurements, d api.CircuitDemand) {
	power := d.Grant
	if d.Phases != 0 && d.Request > d.Grant {
		free, shed := c.reach(load, d.Rank, d.Phases)

		// lower ranked loads shed no more than gets through this circuit, and nothing if that is of no use
		d.Request = min(d.Request, shed)
		if d.Request < d.Min {
			d.Request = 0
		}

		// a request is reserved only where this circuit caps it, a circuit with enough
		// headroom must not make its other loads shed for a limit elsewhere
		if d.Request > max(free, d.Grant) {
			power = d.Request
		}
	}

	c.mu.Lock()
	if d.Phases != 0 {
		if c.demand == nil {
			c.demand = make(map[api.CircuitMeasurements]demand)
		}
		c.demand[load] = demand{CircuitDemand: d, power: power}
	} else {
		delete(c.demand, load)
	}
	c.mu.Unlock()

	if c.parent != nil {
		c.parent.SetDemand(load, d)
	}
}

// drawn returns the power and current the circuit counts for a load
func (c *Circuit) drawn(load api.CircuitMeasurements, phases int) amount {
	power := max(0, load.GetChargePower())
	if c.meter == nil {
		// without meter the circuit sums the currents the loads report
		return amount{power, load.GetMaxPhaseCurrent()}
	}
	return amount{power, grid.PowerToCurrent(power, phases)}
}

// usage returns what loads ranked above rank demand and do not draw yet, and what loads ranked below draw
func (c *Circuit) usage(rank int, skip api.CircuitMeasurements) (amount, amount) {
	c.mu.RLock()
	demand := maps.Clone(c.demand)
	c.mu.RUnlock()

	// read outside the lock, the load locks itself
	var reserved, sheddable amount
	for load, d := range demand {
		if load == skip {
			continue
		}

		drawn := c.drawn(load, d.Phases)
		switch {
		case d.Rank > rank:
			reserved.power += max(0, d.power-drawn.power)
			reserved.current += max(0, grid.PowerToCurrent(d.power, d.Phases)-drawn.current)
		case d.Rank < rank:
			sheddable.power += max(0, drawn.power-d.Keep)
			sheddable.current += max(0, drawn.current-grid.PowerToCurrent(d.Keep, d.Phases))
		}
	}

	return reserved, sheddable
}

// reach returns the power a load at rank can draw through this circuit, now and once lower ranked loads shed
func (c *Circuit) reach(load api.CircuitMeasurements, rank, phases int) (float64, float64) {
	reserved, sheddable := c.usage(rank, load)
	drawn := c.drawn(load, phases)

	free, shed := math.Inf(1), math.Inf(1)
	if maxPower := c.validateMaxPower(); maxPower != 0 {
		free = drawn.power + maxPower - c.power - reserved.power
		shed = free + sheddable.power
	}
	if maxCurrent := c.GetMaxCurrent(); maxCurrent != 0 {
		current := drawn.current + maxCurrent - c.current - reserved.current
		free = min(free, grid.CurrentToPower(current, phases))
		shed = min(shed, grid.CurrentToPower(current+sheddable.current, phases))
	}

	return free, shed
}

// Reserved returns the power and current that loads ranked above rank demand and do not draw yet
func (c *Circuit) Reserved(rank int) (float64, float64) {
	reserved, _ := c.usage(rank, nil)
	return reserved.power, reserved.current
}

// Sheddable returns the power and current that loads ranked below rank draw and do not hold on to
func (c *Circuit) Sheddable(rank int) (float64, float64) {
	_, sheddable := c.usage(rank, nil)
	return sheddable.power, sheddable.current
}

// ValidatePower validates power request of a load at rank
func (c *Circuit) ValidatePower(rank int, old, new float64) float64 {
	if maxPower := c.validateMaxPower(); maxPower != 0 {
		reserved, _ := c.Reserved(rank)
		delta := max(0, new-old)
		potential := maxPower - c.power - reserved

		if delta > potential {
			capped := min(new, max(0, old+potential))
			c.log.DEBUG.Printf("validate power: %.0fW + %.0fW reserved + (%.0fW -> %.0fW) > %.0fW capped at %.0fW", c.power, reserved, old, new, maxPower, capped)
			new = capped
		} else {
			c.log.TRACE.Printf("validate power: %.0fW + %.0fW reserved + (%.0fW -> %.0fW) <= %.0fW ok", c.power, reserved, old, new, maxPower)
		}
	}

	if c.parent == nil {
		return new
	}

	return c.parent.ValidatePower(rank, old, new)
}

// ValidateCurrent validates current request of a load at rank
func (c *Circuit) ValidateCurrent(rank int, old, new float64) float64 {
	if maxCurrent := c.GetMaxCurrent(); maxCurrent != 0 {
		_, reserved := c.Reserved(rank)
		delta := max(0, new-old)
		potential := maxCurrent - c.current - reserved

		if delta > potential {
			capped := min(new, max(0, old+potential))
			c.log.DEBUG.Printf("validate current: %.3gA + %.3gA reserved + (%.3gA -> %.3gA) > %.3gA capped at %.3gA", c.current, reserved, old, new, maxCurrent, capped)
			new = capped
		} else {
			c.log.TRACE.Printf("validate current: %.3gA + %.3gA reserved + (%.3gA -> %.3gA) <= %.3gA ok", c.current, reserved, old, new, maxCurrent)
		}
	}

	if c.parent == nil {
		return new
	}

	return c.parent.ValidateCurrent(rank, old, new)
}
