package eebus

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	ucapi "github.com/enbility/eebus-go/usecases/api"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/site"
	"github.com/evcc-io/evcc/hems/config"
	"github.com/evcc-io/evcc/hems/smartgrid"
	"github.com/evcc-io/evcc/plugin"
	"github.com/evcc-io/evcc/server/eebus"
	"github.com/evcc-io/evcc/util"
)

func init() {
	config.AddCtx("eebus", NewFromConfig)
}

type EEBus struct {
	mux sync.RWMutex
	ctx context.Context // device lifetime, aborts Run
	log *util.Logger

	*eebus.Connector
	cs *eebus.ControllableSystem

	site        site.API
	passthrough func(bool) error
	publishFunc func()

	lpc, lpp useCase
	started  bool // first run done

	ski string // of the Energy Guard

	failsafeDuration time.Duration // one data point for LPC and LPP ([LPC-TS-041] [LPP-TS-041])

	smartgridConsumptionId    uint
	consumptionLimit          ucapi.LoadLimit // LPC-041
	consumptionLimitActivated *time.Time      // nil until first run or connect, then always set
	failsafeConsumptionLimit  *float64        // nil = none, a written 0W is a limit ([LPC-TS-038])

	smartgridProductionId    uint
	productionLimit          ucapi.LoadLimit // feed-in limit (NOT production despite its name)
	productionLimitActivated *time.Time      // nil until first run or connect, then always set
	failsafeProductionLimit  *float64        // feed-in limit (NOT production despite its name)
	productionNominalMax     float64

	heartbeat         *util.Value[struct{}]
	heartbeatReturned time.Time // heartbeat resumed while in failsafe
	heartbeatSince    time.Time // first heartbeat since it was last missing
	limitC            chan struct{}
	interval          time.Duration

	// limits to be stated as deactivated to the Energy Guard, see publishLimitStates
	unpublished struct{ consumption, production bool }
	publishMu   sync.Mutex // serializes limit write approvals with publishLimitStates
}

// failsafeReleaseTimeout is how long the CS keeps the failsafe limit after the
// heartbeat resumed but the Energy Guard has not stated a limit yet ([LPC-921]).
const failsafeReleaseTimeout = 2 * time.Minute

// limitWriteWindow is how long after a heartbeat a limit write is evaluated while the
// Energy Guard does not control the CS (LPC/LPP 2.2), with slack for the callback timing
const limitWriteWindow = 60*time.Second + 5*time.Second

type Limits struct {
	ContractualConsumptionNominalMax    float64
	FailsafeConsumptionActivePowerLimit float64

	ProductionNominalMax               float64
	FailsafeProductionActivePowerLimit *float64

	FailsafeDurationMinimum time.Duration
}

// invalidLimit reports whether a limit stated as positive watts is negative or not finite
func invalidLimit(limit float64) bool {
	return limit < 0 || math.IsNaN(limit) || math.IsInf(limit, 0)
}

// validate checks the configured limits, which are all positive watts
func (l Limits) validate() error {
	switch {
	case invalidLimit(l.ContractualConsumptionNominalMax):
		return fmt.Errorf("invalid contractualconsumptionnominalmax: %.0fW", l.ContractualConsumptionNominalMax)
	case invalidLimit(l.FailsafeConsumptionActivePowerLimit):
		return fmt.Errorf("invalid failsafeconsumptionactivepowerlimit: %.0fW", l.FailsafeConsumptionActivePowerLimit)
	case invalidLimit(l.ProductionNominalMax): // [LPP-TS-038]
		return fmt.Errorf("invalid productionnominalmax: %.0fW", l.ProductionNominalMax)
	case l.FailsafeProductionActivePowerLimit != nil && invalidLimit(*l.FailsafeProductionActivePowerLimit): // [LPP-TS-038]
		return fmt.Errorf("invalid failsafeproductionactivepowerlimit: %.0fW", *l.FailsafeProductionActivePowerLimit)
	}
	return nil
}

// NewFromConfig creates an EEBus HEMS from generic config
func NewFromConfig(ctx context.Context, other map[string]any, site site.API) (*EEBus, error) {
	cc := struct {
		Ski         string
		Limits      `mapstructure:",squash"`
		Passthrough *plugin.Config
		Interval    time.Duration
	}{
		Limits: Limits{
			FailsafeDurationMinimum: 2 * time.Hour,
		},
		Interval: 10 * time.Second,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	passthroughS, err := cc.Passthrough.BoolSetter(ctx, "dim")
	if err != nil {
		return nil, err
	}

	return NewEEBus(ctx, cc.Ski, cc.Limits, passthroughS, site, cc.Interval)
}

// NewEEBus creates EEBus HEMS
func NewEEBus(ctx context.Context, ski string, limits Limits, passthrough func(bool) error, site site.API, interval time.Duration) (*EEBus, error) {
	if err := limits.validate(); err != nil {
		return nil, err
	}

	inst, err := eebus.Instance()
	if err != nil {
		return nil, err
	}

	c := &EEBus{
		ctx:         ctx,
		log:         util.NewLogger("eebus"),
		site:        site,
		passthrough: passthrough,
		cs:          inst.ControllableSystem(),
		Connector:   eebus.NewConnector(),
		heartbeat:   util.NewValue[struct{}](2 * time.Minute), // LPC-031, missing for 120s enters failsafe ([LPC-911])
		interval:    interval,
		ski:         ski,
		lpc:         useCase{name: "LPC"},
		lpp:         useCase{name: "LPP"},

		failsafeDuration:        limits.FailsafeDurationMinimum,
		failsafeProductionLimit: limits.FailsafeProductionActivePowerLimit,
		productionNominalMax:    limits.ProductionNominalMax,
	}

	if err := inst.RegisterDevice(ski, "", c); err != nil {
		return nil, err
	}

	// no wait for the Energy Guard: "init" applies the failsafe limits ([LPC-901/1]).
	// The context ends after a device test, releasing keeps the ski trusted.
	context.AfterFunc(ctx, func() { inst.ReleaseDevice(ski, c) })

	// set initial values
	// EMS device type: stated as Contractual, not Power, Consumption Nominal Max ([LPC-TS-039] [LPC-TS-040])
	if limits.ContractualConsumptionNominalMax > 0 {
		if err := c.cs.CsLPCInterface.SetConsumptionNominalMax(limits.ContractualConsumptionNominalMax); err != nil {
			c.log.ERROR.Println("CS LPC SetConsumptionNominalMax:", err)
		}
	}
	// pre-configured FCAPL after (re)start ([LPC-TS-019]), a configured 0W means none
	if limit := limits.FailsafeConsumptionActivePowerLimit; limit > 0 {
		c.failsafeConsumptionLimit = &limit
		if err := c.cs.CsLPCInterface.SetFailsafeConsumptionActivePowerLimit(limit, true); err != nil {
			c.log.ERROR.Println("CS LPC SetFailsafeConsumptionActivePowerLimit:", err)
		}
	} else {
		c.log.WARN.Println("no failsafe consumption limit configured- failsafe mode does not limit consumption")
	}

	// as EMS the library states the Contractual, not the Power Production Nominal Max ([LPP-TS-039])
	if err := c.cs.CsLPPInterface.SetProductionNominalMax(limits.ProductionNominalMax); err != nil {
		c.log.ERROR.Println("CS LPP SetProductionNominalMax:", err)
	}
	if limits.ProductionNominalMax <= 0 {
		c.log.WARN.Println("no production nominal max configured- production limits are declined")
	}
	if c.failsafeProductionLimit != nil && *c.failsafeProductionLimit >= 0 {
		if err := c.cs.CsLPPInterface.SetFailsafeProductionActivePowerLimit(*c.failsafeProductionLimit, true); err != nil {
			c.log.ERROR.Println("CS LPP SetFailsafeProductionActivePowerLimit:", err)
		}
	}

	if c.failsafeDuration > 0 {
		if err := c.cs.CsLPCInterface.SetFailsafeDurationMinimum(c.failsafeDuration, true); err != nil {
			c.log.ERROR.Println("CS LPC SetFailsafeDurationMinimum:", err)
		}
		if err := c.cs.CsLPPInterface.SetFailsafeDurationMinimum(c.failsafeDuration, true); err != nil {
			c.log.ERROR.Println("CS LPP SetFailsafeDurationMinimum:", err)
		}
	}

	return c, nil
}

func (c *EEBus) SetUpdated(f func()) {
	c.mux.Lock()
	defer c.mux.Unlock()
	c.publishFunc = f
}

// Connect overrides the embedded Connector: on connect it logs the remote entities, on first
// connect limit state becomes valid (nil -> known). A disconnect is a no-op here.
func (c *EEBus) Connect(connected bool) {
	c.Connector.Connect(connected)

	if !connected {
		return
	}

	eebus.LogEntities(c.log.DEBUG, "CS LPC", c.cs.CsLPCInterface)
	eebus.LogEntities(c.log.DEBUG, "CS LPP", c.cs.CsLPPInterface)

	c.mux.Lock()
	defer c.mux.Unlock()

	if c.consumptionLimitActivated == nil {
		c.consumptionLimitActivated = new(time.Time)
	}
	if c.productionLimitActivated == nil {
		c.productionLimitActivated = new(time.Time)
	}
}

// Run applies limits until the device context is cancelled
func (c *EEBus) Run() {
	limitC := make(chan struct{}, 1)

	c.mux.Lock()
	c.limitC = limitC
	c.mux.Unlock()

	// LPC-901/1: the first run applies the failsafe limit until the Energy Guard states one
	for tick := time.Tick(c.interval); ; {
		if err := c.run(); err != nil {
			c.log.ERROR.Println(err)
		}

		c.publishLimitStates()

		if c.publishFunc != nil {
			c.publishFunc()
		}

		select {
		case <-tick:
		case <-limitC:
		case <-c.ctx.Done():
			return
		}
	}
}

func (c *EEBus) run() error {
	c.mux.Lock()
	defer c.mux.Unlock()

	c.log.TRACE.Println("status:", c.lpc.status, c.lpp.status)

	_, heartbeatErr := c.heartbeat.Get()

	// the LPC-921 release window and a following limit write need the heartbeat to be back
	if heartbeatErr != nil {
		c.heartbeatReturned = time.Time{}
		c.heartbeatSince = time.Time{}
	}

	// LPC-901/1: the CS starts in "init" limited to the failsafe limit. Init began with the
	// start, so a heartbeat received before the first run still counts ([LPC-TS-017] [LPP-TS-017]).
	if !c.started {
		c.started = true
		c.log.INFO.Println("waiting for energy guard- applying failsafe limits")

		c.lpc.setStatus(StatusInit)
		c.applyConsumptionFailsafe()
		c.lpp.setStatus(StatusInit)
		c.applyProductionFailsafe()
	}

	if heartbeatErr == nil && c.heartbeatReturned.IsZero() && (c.lpc.failsafe() || c.lpp.failsafe()) {
		c.heartbeatReturned = time.Now()
	}

	if c.updateState(&c.lpc, heartbeatErr, c.applyConsumptionFailsafe, func() { c.setConsumptionLimit(0, false) }, c.deactivateConsumptionLimit) {
		c.applyConsumptionLimit()
	}

	if c.updateState(&c.lpp, heartbeatErr, c.applyProductionFailsafe, func() { c.setProductionLimit(0, false) }, c.deactivateProductionLimit) {
		return c.applyProductionLimit()
	}

	return nil
}

// updateState advances the state machine of one use case and reports whether the Energy Guard
// controls it, i.e. its limit applies. Caller holds the mutex.
func (c *EEBus) updateState(uc *useCase, heartbeatErr error, applyFailsafe, release, deactivate func()) bool {
	// LPC-911 / LPP-911: heartbeat lost while operating, enter failsafe.
	if heartbeatErr != nil && uc.status == StatusNormal {
		c.log.WARN.Printf("%s: missing heartbeat- entering failsafe mode", uc.name)
		uc.setStatus(StatusFailsafe)
		applyFailsafe()
		deactivate()
		return false
	}

	if uc.failsafe() {
		// LPC-916/LPP-916: the state is left on a heartbeat and a *following* limit write
		written := c.limitFollowsHeartbeat(uc)

		switch {
		case written:
			c.log.DEBUG.Printf("%s: limit received- leaving failsafe mode", uc.name)
		// LPC-906: without one within 120s of entering "init", the CS may go unlimited ([LPC-TS-022/1] [LPP-TS-022/1])
		case uc.status == StatusInit && time.Since(uc.statusUpdated) >= failsafeReleaseTimeout:
			// a wrong ski does not fail the start, so name it
			c.log.WARN.Printf("%s: no limit from energy guard %s- releasing failsafe limit", uc.name, c.ski)
		// LPC-921: in "failsafe state" the 120s start once the heartbeat is back. Without
		// heartbeat the failsafe limit is kept as the protective default ([LPC-TS-022/2] [LPP-TS-022/2]).
		case heartbeatErr == nil && time.Since(c.heartbeatReturned) >= failsafeReleaseTimeout:
			c.log.DEBUG.Printf("%s: heartbeat returned- leaving failsafe mode", uc.name)
		default:
			return false
		}

		// LPC-918/919/920: a limit write leads to "limited" or "unlimited/controlled" and falls
		// through to LPC-914/1 below. LPC-906/921: the 120s timeout leads to "unlimited/autonomous".
		status := StatusAutonomous
		// heartbeat and following limit leave "init" ([LPC-TS-020] [LPC-TS-021] [LPP-TS-020] [LPP-TS-021])
		if written {
			status = StatusNormal
		}
		uc.setStatus(status)

		if status == StatusAutonomous {
			deactivate()
		}

		release()
	}

	// LPC-916: "unlimited/autonomous" is left on a heartbeat and a following limit write only
	if uc.status == StatusAutonomous {
		if !c.limitFollowsHeartbeat(uc) {
			return false
		}

		c.log.DEBUG.Printf("%s: limit received- leaving autonomous mode", uc.name)
		uc.setStatus(StatusNormal)
	}

	return true
}

// applyConsumptionLimit applies the Energy Guard's LPC limit. Caller holds the mutex.
func (c *EEBus) applyConsumptionLimit() {
	// LPC-914/1: activation [LPC-910], release [LPC-909], expiry [LPC-908]
	if !limitActive(c.consumptionLimitActivated) {
		if c.consumptionLimit.IsActive {
			c.log.WARN.Println("activating consumption limit")
			c.setConsumptionLimit(c.consumptionLimit.Value, true)
		}
		return
	}

	switch {
	case !c.consumptionLimit.IsActive:
		c.log.DEBUG.Println("consumption limit released")
		c.setConsumptionLimit(0, false)
	// a limit stated without duration does not expire
	case c.consumptionLimit.Duration > 0 && time.Since(*c.consumptionLimitActivated) > c.consumptionLimit.Duration:
		c.log.DEBUG.Println("consumption limit duration exceeded")
		c.setConsumptionLimit(0, false)
		c.unpublished.consumption = deactivate(&c.consumptionLimit) // [LPC-007] [LPC-TS-008] [LPC-TS-008/1]
	}
}

// applyProductionLimit applies the Energy Guard's LPP limit. Caller holds the mutex.
func (c *EEBus) applyProductionLimit() error {
	if !limitActive(c.productionLimitActivated) {
		if c.productionLimit.IsActive {
			if c.productionNominalMax <= 0 {
				return errors.New("production limit received but productionNominalMax is not configured")
			}

			c.log.WARN.Println("activating production limit")
			c.setProductionLimit(c.productionLimit.Value, true)
		}
		return nil
	}

	switch {
	case !c.productionLimit.IsActive:
		c.log.DEBUG.Println("production limit released")
		c.setProductionLimit(0, false)
	// a limit stated without duration does not expire
	case c.productionLimit.Duration > 0 && time.Since(*c.productionLimitActivated) > c.productionLimit.Duration:
		c.log.DEBUG.Println("production limit duration exceeded")
		c.setProductionLimit(0, false)
		c.unpublished.production = deactivate(&c.productionLimit) // [LPP-007], [LPP-TS-008], [LPP-TS-008/1], [LPP-TS-025]
	}

	return nil
}

// deactivate marks a limit as inactive without duration and reports whether that changed it
func deactivate(limit *ucapi.LoadLimit) bool {
	changed := limit.IsActive || limit.Duration > 0
	limit.IsActive, limit.Duration = false, 0
	return changed
}

// deactivateConsumptionLimit deactivates the LPC limit written by the Energy Guard for "failsafe state"
// and "unlimited/autonomous" ([LPC-009/3], [LPC-TS-009/3]). Caller holds the mutex.
func (c *EEBus) deactivateConsumptionLimit() {
	if deactivate(&c.consumptionLimit) {
		c.unpublished.consumption = true
	}
}

// deactivateProductionLimit deactivates the LPP limit, see deactivateConsumptionLimit ([LPP-009/3], [LPP-TS-009/3])
func (c *EEBus) deactivateProductionLimit() {
	if deactivate(&c.productionLimit) {
		c.unpublished.production = true
	}
}

// publishLimitStates states limits the CS deactivated itself as deactivated and without their expired
// duration, so the Energy Guard stops reading them as active ([LPC-007], [LPC-009], [LPP-007], [LPP-009]).
func (c *EEBus) publishLimitStates() {
	c.publishMu.Lock()
	defer c.publishMu.Unlock()

	c.mux.Lock()
	pending := c.unpublished
	c.unpublished.consumption, c.unpublished.production = false, false
	consumption, production := c.consumptionLimit.Value, c.productionLimit.Value
	c.mux.Unlock()

	if pending.consumption {
		if err := c.cs.CsLPCInterface.SetConsumptionLimit(ucapi.LoadLimit{Value: consumption, IsChangeable: true}); err != nil {
			c.log.ERROR.Println("CS LPC SetConsumptionLimit:", err)
			c.mux.Lock()
			c.unpublished.consumption = true // retry next cycle
			c.mux.Unlock()
		}
	}

	if pending.production {
		if err := c.cs.CsLPPInterface.SetProductionLimit(ucapi.LoadLimit{Value: production, IsChangeable: true}); err != nil {
			c.log.ERROR.Println("CS LPP SetProductionLimit:", err)
			c.mux.Lock()
			c.unpublished.production = true // retry next cycle
			c.mux.Unlock()
		}
	}
}

// limitActive reports whether t denotes a currently active limit: known (non-nil) and non-zero.
func limitActive(t *time.Time) bool {
	return t != nil && !t.IsZero()
}

// activatedAt returns now if active, else a known-but-zero timestamp.
func activatedAt(active bool) *time.Time {
	if active {
		t := time.Now()
		return &t
	}
	return new(time.Time)
}

// applyConsumptionFailsafe applies the LPC failsafe limit. Caller holds the mutex.
func (c *EEBus) applyConsumptionFailsafe() {
	if c.failsafeConsumptionLimit != nil {
		c.setConsumptionLimit(*c.failsafeConsumptionLimit, true)
	} else {
		c.setConsumptionLimit(0, false)
	}
}

// applyProductionFailsafe applies the LPP failsafe limit. Caller holds the mutex.
func (c *EEBus) applyProductionFailsafe() {
	if c.failsafeProductionLimit != nil {
		// production limit is negative, failsafe limits are always positive
		c.setProductionLimit(-*c.failsafeProductionLimit, true)
	} else {
		// no failsafe limit configured, release any stale Energy Guard limit
		c.setProductionLimit(0, false)
	}
}

// limitWritten applies a limit written by the Energy Guard on the next run instead of the next tick. Caller holds the mutex.
func (c *EEBus) limitWritten(uc *useCase) {
	uc.limitReceived = time.Now()

	select {
	case c.limitC <- struct{}{}:
	default:
	}
}

// limitRejected counts a NACKed limit following a heartbeat as written, it leads to "unlimited/controlled"
// ([LPC-918] [LPC-TS-018] [LPP-918] [LPP-TS-018]). Caller holds the mutex.
func (c *EEBus) limitRejected(uc *useCase) {
	if c.acceptsLimitWrite(uc) {
		c.limitWritten(uc)
	}
}

// limitFollowsHeartbeat reports whether a limit of the use case was written after the first
// heartbeat since it was last missing. Caller holds the mutex.
func (c *EEBus) limitFollowsHeartbeat(uc *useCase) bool {
	return !c.heartbeatSince.IsZero() && !uc.limitReceived.Before(c.heartbeatSince)
}

// controlled reports whether the Energy Guard controls the CS ("limited" or "unlimited/controlled"),
// also while its limit following a heartbeat awaits the next run. Caller holds the mutex.
func (c *EEBus) controlled(uc *useCase) bool {
	// while controlled, limit writes are accepted without a recent heartbeat (ATC_LPC_COM_PT_CSLimited_002)
	return c.started && uc.status == StatusNormal || c.limitFollowsHeartbeat(uc)
}

// acceptsLimitWrite reports whether a limit write is evaluated: while controlled, else only within
// limitWriteWindow after a heartbeat (LPC/LPP 2.2, [LPC-TS-036] [LPP-TS-036]). Caller holds the mutex.
func (c *EEBus) acceptsLimitWrite(uc *useCase) bool {
	return c.controlled(uc) || !c.heartbeatSince.IsZero() && c.heartbeat.Age() <= limitWriteWindow
}

func (c *EEBus) setConsumptionLimit(limit float64, active bool) {
	c.consumptionLimitActivated = activatedAt(active)

	if err := smartgrid.UpdateSession(&c.smartgridConsumptionId, smartgrid.Dim, c.site.GetGridPower(), limit, active); err != nil {
		c.log.ERROR.Printf("smartgrid session: %v", err)
	}

	if c.passthrough != nil {
		if err := c.passthrough(active); err != nil {
			c.log.ERROR.Printf("passthrough failed: %v", err)
		}
	}
}

func (c *EEBus) setProductionLimit(limit float64, active bool) {
	c.productionLimitActivated = activatedAt(active)

	if err := smartgrid.UpdateSession(&c.smartgridProductionId, smartgrid.Curtail, c.site.GetGridPower(), limit, active); err != nil {
		c.log.ERROR.Printf("smartgrid session: %v", err)
	}
}

// effectiveConsumptionLimit returns the LPC limit in force: the configured failsafe
// limit in "init" or failsafe, else the Energy Guard's. Caller holds the mutex.
func (c *EEBus) effectiveConsumptionLimit() float64 {
	if c.lpc.failsafe() && c.failsafeConsumptionLimit != nil {
		return *c.failsafeConsumptionLimit
	}
	return c.consumptionLimit.Value
}

// effectiveProductionLimit returns the LPP limit in force as positive watts, see
// effectiveConsumptionLimit. LPP states its limits as negative watts.
func (c *EEBus) effectiveProductionLimit() float64 {
	if c.lpp.failsafe() && c.failsafeProductionLimit != nil {
		return *c.failsafeProductionLimit
	}
	return -c.productionLimit.Value
}

var _ api.HEMS = (*EEBus)(nil)

// CurtailedPercent implements api.HEMS, converting the active LPP production
// limit to an allowed production percent via the configured nominal production power.
func (c *EEBus) CurtailedPercent() *int {
	c.mux.RLock()
	defer c.mux.RUnlock()

	// no statement until first run or connect
	if c.productionLimitActivated == nil {
		return nil
	}

	// without a nominal reference the W limit cannot be expressed as a percent
	if c.productionNominalMax <= 0 {
		return nil
	}

	percent := 100
	if limitActive(c.productionLimitActivated) {
		// the EG may state a limit above the nominal production power
		percent = min(int(c.effectiveProductionLimit()/c.productionNominalMax*100), 100)
	}

	return &percent
}

// Dimmed implements api.HEMS: nil until first run or connect.
func (c *EEBus) Dimmed() *bool {
	c.mux.RLock()
	defer c.mux.RUnlock()
	if c.consumptionLimitActivated == nil {
		return nil
	}
	return new(limitActive(c.consumptionLimitActivated))
}

// MaxConsumptionPower implements api.HEMS: nil until first run or connect,
// else failsafe limit in failsafe, else the active EG-supplied LPC limit, else 0.
func (c *EEBus) MaxConsumptionPower() *float64 {
	c.mux.RLock()
	defer c.mux.RUnlock()
	if c.consumptionLimitActivated == nil {
		return nil
	}
	if !limitActive(c.consumptionLimitActivated) {
		return new(0.0)
	}
	return new(c.effectiveConsumptionLimit())
}

// MaxProductionPower implements api.HEMS: nil until first run or connect,
// else failsafe limit in failsafe, else the active EG-supplied LPP limit, else 0.
func (c *EEBus) MaxProductionPower() *float64 {
	c.mux.RLock()
	defer c.mux.RUnlock()
	if c.productionLimitActivated == nil {
		return nil
	}
	if !limitActive(c.productionLimitActivated) {
		return new(0.0)
	}
	return new(c.effectiveProductionLimit())
}
