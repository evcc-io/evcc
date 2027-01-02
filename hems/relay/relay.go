package relay

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/site"
	"github.com/evcc-io/evcc/hems/config"
	"github.com/evcc-io/evcc/hems/smartgrid"
	"github.com/evcc-io/evcc/plugin"
	"github.com/evcc-io/evcc/util"
)

func init() {
	config.AddCtx("relay", NewFromConfig)
}

type Relay struct {
	mu  sync.Mutex
	ctx context.Context
	log *util.Logger

	site        site.API
	w1          func() (bool, error)
	dim         *util.Value[bool] // last reading
	failsafe    bool
	passthrough func(bool) error
	publishFunc func()

	smartgridID uint
	limit       *float64
	maxPower    float64
	interval    time.Duration
}

// NewFromConfig creates an Relay HEMS from generic config
func NewFromConfig(ctx context.Context, other map[string]any, site site.API) (*Relay, error) {
	cc := struct {
		MaxPower    float64
		Limit       plugin.Config
		Passthrough *plugin.Config
		Interval    time.Duration
	}{
		Interval: 10 * time.Second,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	// limit getter
	limitG, err := cc.Limit.BoolGetter(ctx)
	if err != nil {
		return nil, err
	}

	passthroughS, err := cc.Passthrough.BoolSetter(ctx, "dim")
	if err != nil {
		return nil, err
	}

	return NewRelay(ctx, site, limitG, passthroughS, cc.MaxPower, cc.Interval)
}

// NewRelay creates Relay HEMS
func NewRelay(ctx context.Context, site site.API, w1 func() (bool, error), passthrough func(bool) error, maxPower float64, interval time.Duration) (*Relay, error) {
	c := &Relay{
		ctx:         ctx,
		log:         util.NewLogger("relay"),
		site:        site,
		passthrough: passthrough,
		maxPower:    maxPower,
		w1:          w1,
		dim:         util.NewValue[bool](2 * time.Minute), // as the missing heartbeat of the EEBus HEMS
		limit:       &maxPower,                            // applies until the relay is read
		interval:    interval,
	}

	if maxPower == 0 {
		return nil, errors.New("missing power limit")
	}
	if maxPower < 0 || math.IsNaN(maxPower) || math.IsInf(maxPower, 0) {
		return nil, fmt.Errorf("invalid power limit: %.0fW", maxPower)
	}

	// read the relay once so the limit is valid as soon as NewRelay returns,
	// an unreadable one doesn't fail the start
	if err := c.Wait(ctx); err != nil {
		c.log.ERROR.Println(err)
	}

	return c, nil
}

func (c *Relay) SetUpdated(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.publishFunc = f
}

// Wait reads the relay once, on start and to report it to the device test.
func (c *Relay) Wait(context.Context) error {
	if err := c.read(); err != nil {
		return err
	}

	return c.apply()
}

// Run starts the relay control loop. NewRelay already ran the first pass.
func (c *Relay) Run() {
	for range util.WaitTicks(c.ctx, c.interval) {
		if err := c.run(); err != nil {
			c.log.ERROR.Println(err)
		}

		if c.publishFunc != nil {
			c.publishFunc()
		}
	}
}

func (c *Relay) run() error {
	return errors.Join(c.read(), c.apply())
}

// read updates the last reading.
func (c *Relay) read() error {
	active, err := c.w1()
	if err == nil {
		c.dim.Set(active)
	}

	return err
}

// apply applies the last reading, or the limit as failsafe once it has expired.
func (c *Relay) apply() error {
	active, err := c.dim.Get()

	if expired := err != nil; expired != c.failsafe {
		c.failsafe = expired
		if expired {
			c.log.WARN.Println("limit not readable- entering failsafe mode")
		} else {
			c.log.DEBUG.Println("limit readable- leaving failsafe mode")
		}
	}

	var limit float64
	if active || c.failsafe {
		limit = c.maxPower
	}

	if err := c.setConsumptionLimit(limit); err != nil {
		return err
	}

	if err := smartgrid.UpdateSession(&c.smartgridID, smartgrid.Dim, c.site.GetGridPower(), limit, limit > 0); err != nil {
		return fmt.Errorf("smartgrid session: %v", err)
	}

	return nil
}

func (c *Relay) setConsumptionLimit(limit float64) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.limit = nil
	if limit > 0 {
		c.limit = new(limit)
	}

	if c.passthrough != nil {
		if err := c.passthrough(limit > 0); err != nil {
			return fmt.Errorf("passthrough failed: %w", err)
		}
	}

	return nil
}

var _ api.HEMS = (*Relay)(nil)

// CurtailedPercent implements api.HEMS. Relay does not curtail production and
// hence makes no statement.
func (c *Relay) CurtailedPercent() *int {
	return nil
}

// Dimmed implements api.HEMS.
func (c *Relay) Dimmed() *bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return new(c.limit != nil)
}

// MaxConsumptionPower implements api.HEMS, returning the active wattage cap.
func (c *Relay) MaxConsumptionPower() *float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.limit == nil {
		return nil
	}
	return new(*c.limit)
}

// MaxProductionPower implements api.HEMS. Scaffolding only.
func (c *Relay) MaxProductionPower() *float64 {
	return nil
}
