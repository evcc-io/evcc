package meter

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sync"
	"time"

	eebusapi "github.com/enbility/eebus-go/api"
	ucapi "github.com/enbility/eebus-go/usecases/api"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/server/eebus"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/templates"
)

// EEBus is an EEBus meter implementation supporting MGCP, MPC, LPC and LPP use cases
// Uses MGCP (Monitoring of Grid Connection Point) only when usage="grid"
// Uses MPC (Monitoring & Power Consumption) for all other cases (default)
// Additionally supports LPC (Limitation of Power Consumption) and LPP (Limitation of Power Production)
type EEBus struct {
	ctx context.Context // device lifetime, aborts limit retries
	log *util.Logger

	connector *eebus.Connector
	ma        *eebus.MonitoringAppliance
	eg        *eebus.EnergyGuard
	mm        measurements
	scenarios maScenarios

	mu          sync.Mutex
	dimMu       sync.Mutex // serializes limit writes so a reconnect restatement cannot overtake a newer decision
	maEntity    spineapi.EntityRemoteInterface
	egLpcEntity spineapi.EntityRemoteInterface
	egLppEntity spineapi.EntityRemoteInterface

	dimPower       float64 // configured residual consumption power while dimmed
	dimmedState    bool    // last limits written, re-stated on reconnect
	dimLimit       float64
	curtailPercent int
}

// maScenarios holds the spec scenario numbers for the active monitoring use case.
// MGCP and MPC use different scenario numbers for the same physical quantity, so
// IsScenarioAvailableAtEntity must be called with the per-UC value.
type maScenarios struct {
	power    uint
	energy   uint
	currents uint
	voltages uint
}

var (
	mpcScenarios = maScenarios{
		power:    eebus.MPCPower,
		energy:   eebus.MPCEnergyConsumed,
		currents: eebus.MPCCurrentPerPhase,
		voltages: eebus.MPCVoltagePerPhase,
	}
	mgcpScenarios = maScenarios{
		power:    eebus.MGCPPower,
		energy:   eebus.MGCPEnergyConsumed,
		currents: eebus.MGCPCurrentPerPhase,
		voltages: eebus.MGCPVoltagePerPhase,
	}
)

type measurements interface {
	eebusapi.UseCaseBaseInterface
	Power(entity spineapi.EntityRemoteInterface) (float64, error)
	EnergyConsumed(entity spineapi.EntityRemoteInterface) (float64, error)
	CurrentPerPhase(entity spineapi.EntityRemoteInterface) (map[model.ElectricalConnectionPhaseNameType]float64, error)
	VoltagePerPhase(entity spineapi.EntityRemoteInterface) (map[model.ElectricalConnectionPhaseNameType]float64, error)
}

func init() {
	registry.AddCtx("eebus", NewEEBusFromConfig)
}

// NewEEBusFromConfig creates an EEBus meter from generic config
func NewEEBusFromConfig(ctx context.Context, other map[string]any) (api.Meter, error) {
	var cc struct {
		Ski, Ip  string
		Usage    *templates.Usage
		DimPower float64
		Timeout_ time.Duration `mapstructure:"timeout"` // TODO deprecated
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	return NewEEBus(ctx, cc.Ski, cc.Ip, cc.Usage, cc.DimPower)
}

// NewEEBus creates an EEBus meter
// Uses MGCP only when usage="grid", otherwise uses MPC (default)
func NewEEBus(ctx context.Context, ski, ip string, usage *templates.Usage, dimPower float64) (api.Meter, error) {
	inst, err := eebus.Instance()
	if err != nil {
		return nil, err
	}

	ma := inst.MonitoringAppliance()

	// Use MGCP only for explicit grid usage, MPC for everything else (default)
	useCase := "mpc"
	mm := measurements(ma.MaMPCInterface)
	scenarios := mpcScenarios

	if usage != nil && *usage == templates.UsageGrid {
		useCase = "mgcp"
		mm = ma.MaMGCPInterface
		scenarios = mgcpScenarios
	}

	c := &EEBus{
		ctx:            ctx,
		log:            util.NewLogger("eebus-" + useCase),
		ma:             ma,
		eg:             inst.EnergyGuard(),
		mm:             mm,
		scenarios:      scenarios,
		connector:      eebus.NewConnector(),
		dimPower:       dimPower,
		curtailPercent: 100,
	}

	if err := inst.RegisterDevice(ski, ip, c); err != nil {
		return nil, err
	}

	if err := c.connector.Wait(ctx); err != nil {
		inst.UnregisterDevice(ski, c)
		return nil, err
	}

	// the remote entities arrive with the use case data, not with the connection
	if err := c.connector.WaitUseCase(ctx); err != nil {
		inst.UnregisterDevice(ski, c)
		return nil, err
	}

	// unregister device when context is cancelled (e.g. UI config validation)
	go func() {
		<-ctx.Done()
		inst.UnregisterDevice(ski, c)
	}()

	// monitoring appliance
	eebus.LogEntities(c.log.DEBUG, "MA MPC", c.ma.MaMPCInterface)
	eebus.LogEntities(c.log.DEBUG, "MA MGCP", c.ma.MaMGCPInterface)

	// energy guard
	eebus.LogEntities(c.log.DEBUG, "EG LPC", c.eg.EgLPCInterface)
	eebus.LogEntities(c.log.DEBUG, "EG LPP", c.eg.EgLPPInterface)

	return c, nil
}

var _ api.Capable = (*EEBus)(nil)

// Capability implements api.Capable. Limit scenarios may arrive after monitoring.
func (c *EEBus) Capability(typ reflect.Type) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	switch typ {
	case reflect.TypeFor[api.Dimmer]():
		if c.egLpcEntity != nil && c.eg.EgLPCInterface.IsScenarioAvailableAtEntity(c.egLpcEntity, eebus.LPCLimit) {
			return implement.Dimmer(c.dim, c.getDimPower, c.dimmed), true
		}
	case reflect.TypeFor[api.Curtailer]():
		if c.egLppEntity != nil && c.eg.EgLPPInterface.IsScenarioAvailableAtEntity(c.egLppEntity, eebus.LPPLimit) {
			return implement.Curtailer(c.curtailedPercent, c.setCurtailPercent), true
		}
	}

	return nil, false
}

func eebusReadValue[T any](uc eebusapi.UseCaseBaseInterface, entity spineapi.EntityRemoteInterface, scenario uint, update func(entity spineapi.EntityRemoteInterface) (T, error)) (T, error) {
	var zero T

	if entity == nil || !uc.IsScenarioAvailableAtEntity(entity, scenario) {
		return zero, api.ErrNotAvailable
	}

	res, err := update(entity)
	if err != nil {
		// scenario announced but no usable value yet
		if errors.Is(err, eebusapi.ErrDataNotAvailable) ||
			errors.Is(err, eebusapi.ErrMetadataNotAvailable) ||
			errors.Is(err, eebusapi.ErrDataInvalid) {
			err = api.ErrNotAvailable
		}
		return zero, err
	}

	return res, nil
}

func (c *EEBus) lastDimmed() (bool, float64) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.dimmedState, c.dimLimit
}

func (c *EEBus) getDimPower() float64 {
	return c.dimPower
}

func (c *EEBus) lastCurtailPercent() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.curtailPercent
}

func (c *EEBus) readValue[T any](scenario uint, update func(entity spineapi.EntityRemoteInterface) (T, error)) (T, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return eebusReadValue(c.mm, c.maEntity, scenario, update)
}

var _ api.Meter = (*EEBus)(nil)

func (c *EEBus) CurrentPower() (float64, error) {
	return c.readValue(c.scenarios.power, c.mm.Power)
}

var _ api.MeterEnergy = (*EEBus)(nil)

func (c *EEBus) TotalEnergy() (float64, error) {
	return c.readValue(c.scenarios.energy, c.mm.EnergyConsumed)
}

func (c *EEBus) readPhases(scenario uint, update func(entity spineapi.EntityRemoteInterface) (map[model.ElectricalConnectionPhaseNameType]float64, error)) (float64, float64, float64, error) {
	res, err := c.readValue(scenario, update)
	if err != nil {
		return 0, 0, 0, err
	}

	if len(eebus.PhaseValues(res)) == 0 {
		return 0, 0, 0, api.ErrNotAvailable
	}

	if len(res) > 3 {
		return 0, 0, 0, fmt.Errorf("invalid phases: %v", res)
	}

	return res[model.ElectricalConnectionPhaseNameTypeA], res[model.ElectricalConnectionPhaseNameTypeB], res[model.ElectricalConnectionPhaseNameTypeC], nil
}

var _ api.PhaseCurrents = (*EEBus)(nil)

func (c *EEBus) Currents() (float64, float64, float64, error) {
	return c.readPhases(c.scenarios.currents, c.mm.CurrentPerPhase)
}

var _ api.PhaseVoltages = (*EEBus)(nil)

func (c *EEBus) Voltages() (float64, float64, float64, error) {
	return c.readPhases(c.scenarios.voltages, c.mm.VoltagePerPhase)
}

func (c *EEBus) dimmed() (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	limit, err := eebusReadValue(c.eg.EgLPCInterface, c.egLpcEntity, eebus.LPCLimit, c.eg.EgLPCInterface.ConsumptionLimit)
	if err != nil {
		return false, err
	}

	// an active limit means dimmed; the applied limit value may be 0W, so a
	// value-based check would never report the dimmed state and never release it
	return limit.IsActive, nil
}

// dim sets or removes the consumption power limit
func (c *EEBus) dim(dim bool, limit float64) error {
	c.dimMu.Lock()
	defer c.dimMu.Unlock()

	return c.writeDim(dim, limit)
}

// restateDim writes the last applied limit again
func (c *EEBus) restateDim() error {
	c.dimMu.Lock()
	defer c.dimMu.Unlock()

	return c.writeDim(c.lastDimmed())
}

func (c *EEBus) writeDim(dim bool, limit float64) error {
	var value float64
	if dim {
		value = limit
	}

	c.mu.Lock()
	entity := c.egLpcEntity
	c.mu.Unlock()

	if entity == nil || !c.eg.EgLPCInterface.IsScenarioAvailableAtEntity(entity, eebus.LPCLimit) {
		return api.ErrNotAvailable
	}

	if err := eebus.Await(func(cb func(model.ResultDataType, model.MsgCounterType)) (*model.MsgCounterType, error) {
		return c.eg.EgLPCInterface.WriteConsumptionLimit(entity, ucapi.LoadLimit{Value: value, IsActive: dim}, cb)
	}); err != nil {
		return err
	}

	c.mu.Lock()
	c.dimmedState = dim
	c.dimLimit = value
	c.mu.Unlock()

	return nil
}

func (c *EEBus) curtailedPercent() (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	limit, err := eebusReadValue(c.eg.EgLPPInterface, c.egLppEntity, eebus.LPPLimit, c.eg.EgLPPInterface.ProductionLimit)
	if err != nil {
		return 0, err
	}

	// production limits are negative watts, a positive value is invalid
	if !limit.IsActive || limit.Value > 0 {
		return 100, nil
	}

	// without a nominal reference the limit cannot be expressed as a percent
	nominal, err := c.eg.EgLPPInterface.ProductionNominalMax(c.egLppEntity)
	if err != nil || nominal <= 0 {
		return 0, api.ErrNotAvailable
	}

	// round, the watt conversion does not reproduce the written percent exactly
	return int(math.Round(-limit.Value / nominal * 100)), nil
}

func (c *EEBus) setCurtailPercent(percent int) error {
	curtail := percent < 100

	c.mu.Lock()
	entity := c.egLppEntity
	c.mu.Unlock()

	if entity == nil || !c.eg.EgLPPInterface.IsScenarioAvailableAtEntity(entity, eebus.LPPLimit) {
		return api.ErrNotAvailable
	}

	// derive a proportional feed-in limit from the producer's nominal power
	// (limits are negative watts); fall back to a safe 0W limit if unavailable
	var value float64
	if curtail {
		if nominal, err := c.eg.EgLPPInterface.ProductionNominalMax(entity); err == nil && nominal > 0 {
			value = -float64(percent) / 100 * nominal
		}
	}

	if err := eebus.Await(func(cb func(model.ResultDataType, model.MsgCounterType)) (*model.MsgCounterType, error) {
		return c.eg.EgLPPInterface.WriteProductionLimit(entity, ucapi.LoadLimit{Value: value, IsActive: curtail}, cb)
	}); err != nil {
		return err
	}

	c.mu.Lock()
	c.curtailPercent = percent
	c.mu.Unlock()

	return nil
}
