package fnn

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
	config.AddCtx("fnn", NewFromConfig)
	config.AddCtx("fnn-3", NewFromConfig)
}

// NewFromConfig creates an FNN HEMS from generic config.
func NewFromConfig(ctx context.Context, other map[string]any, site site.API) (*Fnn, error) {
	cc := struct {
		MaxPower             float64 // TODO deprecated
		MaxDimPower          float64
		MaxCurtailPower      float64 // TODO deprecated
		ProductionNominalMax float64
		W3                   *plugin.Config
		S1                   *plugin.Config
		S2                   *plugin.Config
		W4                   *plugin.Config
		Interval             time.Duration
	}{
		Interval: 10 * time.Second,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	w3G, err := cc.W3.BoolGetter(ctx)
	if err != nil {
		return nil, err
	}

	w4G, err := cc.W4.BoolGetter(ctx)
	if err != nil {
		return nil, err
	}

	s1G, err := cc.S1.BoolGetter(ctx)
	if err != nil {
		return nil, err
	}

	s2G, err := cc.S2.BoolGetter(ctx)
	if err != nil {
		return nil, err
	}

	// either dim or curtail must be configured
	if w3G == nil && s1G == nil && s2G == nil && w4G == nil {
		return nil, errors.New("must have W3, S1, S2 or W4")
	}

	if math.IsNaN(cc.ProductionNominalMax) || math.IsInf(cc.ProductionNominalMax, 0) {
		return nil, fmt.Errorf("invalid productionnominalmax: %.0fW", cc.ProductionNominalMax)
	}

	productionNominalMax := math.Abs(cc.MaxCurtailPower)
	if cc.MaxPower > 0 {
		productionNominalMax = cc.MaxPower
	}
	// ProductionNominalMax supersedes deprecated MaxCurtailPower/MaxPower
	if cc.ProductionNominalMax > 0 {
		productionNominalMax = math.Abs(cc.ProductionNominalMax)
	}

	return NewFnn(ctx, site, math.Abs(cc.MaxDimPower), productionNominalMax, w3G, s1G, s2G, w4G, cc.Interval)
}

func NewFnn(ctx context.Context, site site.API, maxDimPower, productionNominalMax float64, w3G, s1G, s2G, w4G func() (bool, error), interval time.Duration) (*Fnn, error) {
	if w4G != nil && maxDimPower == 0 {
		return nil, errors.New("cannot have w4 without power limit")
	}

	if (s1G != nil || s2G != nil) && productionNominalMax <= 0 {
		return nil, errors.New("cannot have s1 or s2 without productionnominalmax")
	}

	if math.IsNaN(productionNominalMax) || math.IsInf(productionNominalMax, 0) {
		return nil, fmt.Errorf("invalid productionnominalmax: %.0fW", productionNominalMax)
	}

	c := &Fnn{
		ctx:                  ctx,
		log:                  util.NewLogger("fnn"),
		site:                 site,
		maxDimPower:          maxDimPower,
		productionNominalMax: productionNominalMax,
		s1:                   s1G,
		s2:                   s2G,
		w3:                   w3G,
		w4:                   w4G,
		dim:                  util.NewValue[bool](2 * time.Minute), // as the missing heartbeat of the EEBus HEMS
		consumptionLimit:     &maxDimPower,                         // applies until W4 is read
		interval:             interval,
	}

	// read the relays once so limits are valid as soon as NewFnn returns,
	// unreadable ones don't fail the start
	if err := c.Wait(ctx); err != nil {
		c.log.ERROR.Println(err)
	}

	return c, nil
}

// Fnn implements the FNN HEMS logic for curtailment and dimming.
type Fnn struct {
	mu  sync.Mutex
	ctx context.Context
	log *util.Logger

	site           site.API
	s1, s2, w3, w4 func() (bool, error)
	dim            *util.Value[bool] // last W4 reading
	failsafe       bool
	publishFunc    func()

	maxDimPower          float64
	productionNominalMax float64

	smartgridConsumptionID uint
	smartgridProductionID  uint

	consumptionLimit  *float64
	productionPercent *int // allowed feed-in percent (0..100), 100 = uncurtailed, nil = not configured or not read yet

	interval time.Duration
}

func (c *Fnn) SetUpdated(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.publishFunc = f
}

// Wait reads the relays once, on start and to report them to the device test.
// The first error ends the pass since a first read may block until its timeout.
func (c *Fnn) Wait(context.Context) error {
	if err := c.readDim(); err != nil {
		return err
	}

	return errors.Join(c.applyDim(), c.runCurtail())
}

// Run starts the FNN control loop. NewFnn already ran the first pass.
func (c *Fnn) Run() {
	for range util.WaitTicks(c.ctx, c.interval) {
		if err := c.runCurtail(); err != nil {
			c.log.ERROR.Println(err)
		}

		if err := c.runDim(); err != nil {
			c.log.ERROR.Println(err)
		}

		if c.publishFunc != nil {
			c.publishFunc()
		}
	}
}

// curtailConfigured reports whether any curtail input is configured.
func (c *Fnn) curtailConfigured() bool {
	return c.w3 != nil || c.s1 != nil || c.s2 != nil
}

// runCurtail applies the lowest active level of W3, S2 and S1.
// No-op if no curtail input is configured. The previous level is retained if reading fails.
func (c *Fnn) runCurtail() error {
	if !c.curtailConfigured() {
		return nil
	}

	rules := []struct {
		get     func() (bool, error)
		percent int
	}{
		{get: c.w3, percent: 0},
		{get: c.s2, percent: 30},
		{get: c.s1, percent: 60},
	}

	for _, rule := range rules {
		if rule.get == nil {
			continue
		}

		active, err := rule.get()
		if err != nil {
			return err
		}

		if active {
			return c.setProductionLimit(rule.percent)
		}
	}

	// 100%
	return c.setProductionLimit(100)
}

// runDim evaluates the dimming rule and applies the dim limit.
// No-op if dim input is not configured.
func (c *Fnn) runDim() error {
	return errors.Join(c.readDim(), c.applyDim())
}

// readDim updates the last W4 reading.
func (c *Fnn) readDim() error {
	if c.w4 == nil {
		return nil
	}

	active, err := c.w4()
	if err == nil {
		c.dim.Set(active)
	}

	return err
}

// applyDim applies the last W4 reading, or the dim limit as failsafe once it has expired.
func (c *Fnn) applyDim() error {
	if c.w4 == nil {
		return nil
	}

	active, err := c.dim.Get()

	if expired := err != nil; expired != c.failsafe {
		c.failsafe = expired
		if expired {
			c.log.WARN.Println("w4 not readable- entering failsafe mode")
		} else {
			c.log.DEBUG.Println("w4 readable- leaving failsafe mode")
		}
	}

	limit := 0.0
	if active || c.failsafe {
		limit = c.maxDimPower
	}

	return c.setConsumptionLimit(limit)
}

// setProductionLimit applies the curtailment limit.
func (c *Fnn) setProductionLimit(percent int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	active := percent < 100
	c.productionPercent = &percent

	limit := 0.0
	if active {
		limit = float64(percent) / 100 * c.productionNominalMax
	}

	if err := smartgrid.UpdateSession(&c.smartgridProductionID, smartgrid.Curtail, c.site.GetGridPower(), limit, active); err != nil {
		c.log.ERROR.Printf("smartgrid session: %v", err)
	}

	return nil
}

// setConsumptionLimit applies the dimming limit.
func (c *Fnn) setConsumptionLimit(limit float64) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	active := limit > 0
	c.consumptionLimit = nil
	if active {
		c.consumptionLimit = &limit
	}

	if err := smartgrid.UpdateSession(&c.smartgridConsumptionID, smartgrid.Dim, c.site.GetGridPower(), limit, active); err != nil {
		c.log.ERROR.Printf("smartgrid session: %v", err)
	}

	return nil
}

var _ api.HEMS = (*Fnn)(nil)

// CurtailedPercent implements api.HEMS, returning the allowed production percent.
func (c *Fnn) CurtailedPercent() *int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.productionPercent
}

// Dimmed implements api.HEMS.
func (c *Fnn) Dimmed() *bool {
	if c.w4 == nil {
		return nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	return new(c.consumptionLimit != nil)
}

// MaxConsumptionPower implements api.HEMS.
func (c *Fnn) MaxConsumptionPower() *float64 {
	if c.w4 == nil {
		return nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.consumptionLimit == nil {
		return nil
	}
	return new(*c.consumptionLimit)
}

// MaxProductionPower implements api.HEMS.
func (c *Fnn) MaxProductionPower() *float64 {
	percent := c.CurtailedPercent()
	if percent == nil {
		return nil
	}

	if *percent >= 100 {
		return new(0.0)
	}

	return new(float64(*percent) / 100 * c.productionNominalMax)
}
