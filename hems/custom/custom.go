package custom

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
	config.AddCtx(api.Custom, NewFromConfig)
}

// Custom implements a plugin-configurable HEMS.
type Custom struct {
	mu  sync.Mutex
	ctx context.Context
	log *util.Logger

	site        site.API
	publishFunc func()

	maxConsumptionPower func() (float64, error)
	curtailedPercent    func() (int64, error)

	productionNominalMax float64
	interval             time.Duration

	smartgridConsumptionID uint
	smartgridProductionID  uint

	consumptionLimit  *float64 // 0 = unlimited, nil if not configured or not read yet
	productionPercent *int     // allowed feed-in percent (0..100), 100 = uncurtailed
}

// NewFromConfig creates a custom HEMS from generic config.
func NewFromConfig(ctx context.Context, other map[string]any, site site.API) (*Custom, error) {
	cc := struct {
		MaxConsumptionPower  *plugin.Config
		CurtailedPercent     *plugin.Config
		ProductionNominalMax float64
		Interval             time.Duration
	}{
		Interval: 10 * time.Second,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	maxConsumptionPowerG, err := cc.MaxConsumptionPower.FloatGetter(ctx)
	if err != nil {
		return nil, fmt.Errorf("max consumption power: %w", err)
	}

	curtailedPercentG, err := cc.CurtailedPercent.IntGetter(ctx)
	if err != nil {
		return nil, fmt.Errorf("curtailed percent: %w", err)
	}

	return NewCustom(ctx, site, maxConsumptionPowerG, curtailedPercentG, math.Abs(cc.ProductionNominalMax), cc.Interval)
}

// NewCustom creates a custom HEMS.
func NewCustom(ctx context.Context, site site.API, maxConsumptionPower func() (float64, error), curtailedPercent func() (int64, error), productionNominalMax float64, interval time.Duration) (*Custom, error) {
	if maxConsumptionPower == nil && curtailedPercent == nil {
		return nil, errors.New("must have either maxconsumptionpower or curtailedpercent")
	}

	if curtailedPercent != nil && productionNominalMax == 0 {
		return nil, errors.New("cannot have curtailedpercent without productionnominalmax")
	}

	c := &Custom{
		ctx:                  ctx,
		log:                  util.NewLogger("custom"),
		site:                 site,
		maxConsumptionPower:  maxConsumptionPower,
		curtailedPercent:     curtailedPercent,
		productionNominalMax: productionNominalMax,
		interval:             interval,
	}

	// read the plugins once so limits are valid as soon as NewCustom returns,
	// unreadable ones don't fail the start
	if err := c.Wait(ctx); err != nil {
		c.log.ERROR.Println(err)
	}

	return c, nil
}

func (c *Custom) SetUpdated(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.publishFunc = f
}

// Wait reads the plugins once, on start and to report them to the device test.
// The first error ends the pass since a first read may block until its timeout.
func (c *Custom) Wait(context.Context) error {
	if err := c.runDim(); err != nil {
		return err
	}

	return c.runCurtail()
}

// Run starts the control loop. NewCustom already ran the first pass.
func (c *Custom) Run() {
	for range util.WaitTicks(c.ctx, c.interval) {
		if err := c.run(); err != nil {
			c.log.ERROR.Println(err)
		}

		if c.publishFunc != nil {
			c.publishFunc()
		}
	}
}

func (c *Custom) run() error {
	return errors.Join(c.runDim(), c.runCurtail())
}

// runDim reads the consumption limit. No-op if not configured.
// The previous limit is retained if reading fails.
func (c *Custom) runDim() error {
	if c.maxConsumptionPower == nil {
		return nil
	}

	limit, err := c.maxConsumptionPower()
	if err != nil {
		return err
	}

	if limit < 0 || math.IsNaN(limit) {
		return fmt.Errorf("invalid consumption limit: %.0fW", limit)
	}

	c.setConsumptionLimit(limit)

	if err := smartgrid.UpdateSession(&c.smartgridConsumptionID, smartgrid.Dim, c.site.GetGridPower(), limit, limit > 0); err != nil {
		return fmt.Errorf("smartgrid session: %v", err)
	}

	return nil
}

// runCurtail reads the curtailment percentage. No-op if not configured.
// The previous percentage is retained if reading fails.
func (c *Custom) runCurtail() error {
	if c.curtailedPercent == nil {
		return nil
	}

	percent, err := c.curtailedPercent()
	if err != nil {
		return err
	}

	if percent < 0 || percent > 100 {
		return fmt.Errorf("invalid curtailment percent: %d", percent)
	}

	c.setProductionLimit(int(percent))

	active := percent < 100
	var limit float64
	if active {
		limit = float64(percent) / 100 * c.productionNominalMax
	}

	if err := smartgrid.UpdateSession(&c.smartgridProductionID, smartgrid.Curtail, c.site.GetGridPower(), limit, active); err != nil {
		return fmt.Errorf("smartgrid session: %v", err)
	}

	return nil
}

// setConsumptionLimit applies the dimming limit.
func (c *Custom) setConsumptionLimit(limit float64) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.consumptionLimit = &limit
}

// setProductionLimit applies the curtailment limit.
func (c *Custom) setProductionLimit(percent int) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.productionPercent = &percent
}

var _ api.HEMS = (*Custom)(nil)

// CurtailedPercent implements api.HEMS, returning the allowed production percent.
func (c *Custom) CurtailedPercent() *int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.productionPercent
}

// Dimmed implements api.HEMS.
func (c *Custom) Dimmed() *bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.consumptionLimit == nil {
		return nil
	}

	return new(*c.consumptionLimit > 0)
}

// MaxConsumptionPower implements api.HEMS, returning the active wattage cap.
func (c *Custom) MaxConsumptionPower() *float64 {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.consumptionLimit == nil || *c.consumptionLimit == 0 {
		return nil
	}

	return c.consumptionLimit
}

// MaxProductionPower implements api.HEMS.
func (c *Custom) MaxProductionPower() *float64 {
	percent := c.CurtailedPercent()
	if percent == nil {
		return nil
	}

	if *percent >= 100 {
		return new(0.0)
	}

	return new(float64(*percent) / 100 * c.productionNominalMax)
}
