package meter

import (
	eebusapi "github.com/enbility/eebus-go/api"
	"github.com/enbility/eebus-go/usecases/eg/lpc"
	"github.com/enbility/eebus-go/usecases/eg/lpp"
	"github.com/enbility/eebus-go/usecases/ma/mgcp"
	"github.com/enbility/eebus-go/usecases/ma/mpc"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/evcc-io/evcc/server/eebus"
)

var _ eebus.Device = (*EEBus)(nil)

// Connect implements the eebus.Device interface.
// On SHIP/SPINE disconnect we drop cached remote-entity references so a
// subsequent re-pair re-populates them from fresh UseCaseSupportUpdate events.
// Without this, Power/Currents/Voltages would keep serving the last value of
// an orphaned entity (see https://github.com/evcc-io/evcc/issues/28518).
func (c *EEBus) Connect(connected bool) {
	c.connector.Connect(connected)

	if connected {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.maEntity = nil
	c.egLpcEntity = nil
	c.egLppEntity = nil
}

// UseCaseEvent implements the eebus.Device interface
func (c *EEBus) UseCaseEvent(_ spineapi.DeviceRemoteInterface, entity spineapi.EntityRemoteInterface, event eebusapi.EventType) {
	// deviceremoval fires support-update events with a nil entity
	if entity == nil {
		return
	}

	switch event {
	// Monitoring Appliance
	case mpc.UseCaseSupportUpdate:
		if !eebus.EntityRemoved(c.ma.MaMPCInterface, &c.mu, &c.maEntity, entity) {
			c.maUseCaseSupportUpdate(entity)
		}

	case mgcp.UseCaseSupportUpdate:
		if !eebus.EntityRemoved(c.ma.MaMGCPInterface, &c.mu, &c.maEntity, entity) {
			c.maUseCaseSupportUpdate(entity)
		}

	// Energy Guard - LPC
	case lpc.UseCaseSupportUpdate:
		if !eebus.EntityRemoved(c.eg.EgLPCInterface, &c.mu, &c.egLpcEntity, entity) {
			c.egLpcUseCaseSupportUpdate(entity)
		}

	// Energy Guard - LPP
	case lpp.UseCaseSupportUpdate:
		if !eebus.EntityRemoved(c.eg.EgLPPInterface, &c.mu, &c.egLppEntity, entity) {
			c.egLppUseCaseSupportUpdate(entity)
		}
	}
}

//
// Monitoring Appliance - MPC/MGPC
//

func (c *EEBus) maUseCaseSupportUpdate(entity spineapi.EntityRemoteInterface) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// prefer the shallowest (device-level) entity
	if c.maEntity == nil || len(entity.Address().Entity) < len(c.maEntity.Address().Entity) {
		c.maEntity = entity
	}

	// the monitoring entity backs the meter's getters, so this is the point a
	// freshly created device becomes readable
	c.connector.UseCase()
}

//
// Energy Guard - LPC
//

func (c *EEBus) egLpcUseCaseSupportUpdate(entity spineapi.EntityRemoteInterface) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// prefer the shallowest (device-level) entity
	if c.egLpcEntity == nil || len(entity.Address().Entity) < len(c.egLpcEntity.Address().Entity) {
		c.egLpcEntity = entity

		// [LPC-913]: state the limit to the newly available CS
		go func() {
			eebus.AssertLimit(c.ctx, c.log, c.restateDim)
			eebus.WriteFailsafeConsumptionLimit(c.ctx, c.log, c.eg.EgLPCInterface, entity, c.dimPower)
		}()
	}
}

//
// Energy Guard - LPP
//

func (c *EEBus) egLppUseCaseSupportUpdate(entity spineapi.EntityRemoteInterface) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// prefer the shallowest (device-level) entity
	if c.egLppEntity == nil || len(entity.Address().Entity) < len(c.egLppEntity.Address().Entity) {
		c.egLppEntity = entity

		// [LPP-913]: state the limit to the newly available CS
		go eebus.AssertLimit(c.ctx, c.log, func() error { return c.setCurtailPercent(c.lastCurtailPercent()) })
	}
}
