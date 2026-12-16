package eebus

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	eebusapi "github.com/enbility/eebus-go/api"
	ucapi "github.com/enbility/eebus-go/usecases/api"
	"github.com/enbility/eebus-go/usecases/cs/lpc"
	"github.com/enbility/eebus-go/usecases/cs/lpp"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"
	"github.com/evcc-io/evcc/server/eebus"
)

var _ eebus.Device = (*EEBus)(nil)

// UseCaseEvent implements the eebus.Device interface
func (c *EEBus) UseCaseEvent(_ spineapi.DeviceRemoteInterface, entity spineapi.EntityRemoteInterface, event eebusapi.EventType) {
	switch event {
	// Load control obligation limit data update received
	//
	// Use `ConsumptionLimit` to get the current data
	//
	// Use Case LPC, Scenario 1
	case lpc.DataUpdateLimit:
		c.updateConsumptionLimit()

	// An incoming load control obligation limit needs to be approved or denied
	//
	// Use `PendingConsumptionLimits` to get the currently pending write approval requests
	// and invoke `ApproveOrDenyConsumptionLimit` for each
	//
	// Use Case LPC, Scenario 1
	case lpc.LimitWriteApprovalRequired:
		c.consumptionWriteApprovalRequired()

	// An incoming device configuration write (e.g. failsafe values) needs to be
	// approved or denied
	//
	// Use Case LPC, Scenario 2
	case lpc.ConfigurationWriteApprovalRequired:
		c.approveDeviceConfigurations(c.cs.CsLPCInterface.PendingDeviceConfigurations(), c.cs.CsLPCInterface.ApproveOrDenyDeviceConfiguration, c.cs.CsLPCInterface.SetFailsafeDurationMinimum)

	// Failsafe limit for the consumed active (real) power of the
	// Controllable System data update received
	//
	// Use `FailsafeConsumptionActivePowerLimit` to get the current data
	//
	// Use Case LPC, Scenario 2
	case lpc.DataUpdateFailsafeConsumptionActivePowerLimit:
		c.updateFailsafeConsumptionActivePowerLimit()

	// Minimum time the Controllable System remains in "failsafe state" unless conditions
	// specified in this Use Case permit leaving the "failsafe state" data update received
	//
	// Use `FailsafeDurationMinimum` to get the current data
	//
	// Use Case LPC, Scenario 2
	case lpc.DataUpdateFailsafeDurationMinimum:
		c.updateFailsafeConsumptionDurationMinimum()

	// Indicates a notify heartbeat event the application should care of.
	// E.g. going into or out of the Failsafe state
	//
	// Use Case LPC, Scenario 3
	case lpc.DataUpdateHeartbeat:
		c.updateHeartbeat()

	// Load control obligation limit data update received
	//
	// Use `ProductionLimit` to get the current data
	//
	// Use Case LPC, Scenario 1
	case lpp.DataUpdateLimit:
		c.updateProductionLimit()

	// An incoming load control obligation limit needs to be approved or denied
	//
	// Use `PendingProductionLimits` to get the currently pending write approval requests
	// and invoke `ApproveOrDenyProductionLimit` for each
	//
	// Use Case LPP, Scenario 1
	case lpp.LimitWriteApprovalRequired:
		c.productionWriteApprovalRequired()

	// An incoming device configuration write (e.g. failsafe values) needs to be
	// approved or denied
	//
	// Use Case LPP, Scenario 2
	case lpp.ConfigurationWriteApprovalRequired:
		c.approveDeviceConfigurations(c.cs.CsLPPInterface.PendingDeviceConfigurations(), c.cs.CsLPPInterface.ApproveOrDenyDeviceConfiguration, c.cs.CsLPPInterface.SetFailsafeDurationMinimum)

	// Failsafe limit for the produced active (real) power of the
	// Controllable System data update received
	//
	// Use `FailsafeProductionActivePowerLimit` to get the current data
	//
	// Use Case LPP, Scenario 2
	case lpp.DataUpdateFailsafeProductionActivePowerLimit:
		c.updateFailsafeProductionActivePowerLimit()

	// Minimum time the Controllable System remains in "failsafe state" unless conditions
	// specified in this Use Case permit leaving the "failsafe state" data update received
	//
	// Use `FailsafeDurationMinimum` to get the current data
	//
	// Use Case LPP, Scenario 2
	case lpp.DataUpdateFailsafeDurationMinimum:
		c.updateFailsafeProductionDurationMinimum()

	// Indicates a notify heartbeat event the application should care of.
	// E.g. going into or out of the Failsafe state
	//
	// Use Case LPP, Scenario 3
	case lpp.DataUpdateHeartbeat:
		c.updateHeartbeat()
	}
}

// setConsumptionLimitData stores a freshly received LPC limit. eebus-go reports a
// stated duration as the time *remaining* (spine stores an absolute end time), so an
// already-active limit must restart the clock run() measures the duration against.
// Caller holds the mutex.
func (c *EEBus) setConsumptionLimitData(limit ucapi.LoadLimit) {
	c.consumptionLimit = limit
	c.limitWritten(&c.lpc)

	if limitActive(c.consumptionLimitActivated) {
		*c.consumptionLimitActivated = c.lpc.limitReceived
	}
}

// setProductionLimitData stores a freshly received LPP limit, see setConsumptionLimitData.
// Caller holds the mutex.
func (c *EEBus) setProductionLimitData(limit ucapi.LoadLimit) {
	c.productionLimit = limit
	c.limitWritten(&c.lpp)

	if limitActive(c.productionLimitActivated) {
		*c.productionLimitActivated = c.lpp.limitReceived
	}
}

func (c *EEBus) updateConsumptionLimit() {
	limit, err := c.cs.CsLPCInterface.ConsumptionLimit()
	if err != nil {
		c.log.ERROR.Println("CS LPC ConsumptionLimit:", err)
		return
	}

	if invalidLimit(limit.Value) {
		c.log.ERROR.Printf("CS LPC ConsumptionLimit: invalid limit: %.0fW", limit.Value)
		return
	}

	c.mux.Lock()
	defer c.mux.Unlock()

	// stored as sent, also above the nominal max ([LPC-TS-035/4])
	c.setConsumptionLimitData(limit)
}

func (c *EEBus) updateProductionLimit() {
	limit, err := c.cs.CsLPPInterface.ProductionLimit()
	if err != nil {
		c.log.ERROR.Println("CS LPP ProductionLimit:", err)
		return
	}

	// LPP states its limits as negative watts ([LPP-TS-001])
	if invalidLimit(-limit.Value) {
		c.log.ERROR.Printf("CS LPP ProductionLimit: invalid limit: %.0fW", limit.Value)
		return
	}

	c.mux.Lock()
	defer c.mux.Unlock()

	c.setProductionLimitData(limit)
}

// consumptionWriteApprovalRequired only approves or denies pending writes. A partial write
// (e.g. value and duration only) is reported with its missing fields defaulted, so the
// approved limit is stored from the merged data by the following DataUpdateLimit.
func (c *EEBus) consumptionWriteApprovalRequired() {
	for msg, limit := range c.cs.CsLPCInterface.PendingConsumptionLimits() {
		c.log.DEBUG.Println("CS LPC PendingConsumptionLimit:", msg, limit)
		// NACK a negative APCL, state is kept ([LPC-TS-001] [LPC-TS-004] [LPC-TS-035/1] [LPC-907/1] [LPC-907/2])
		if invalidLimit(limit.Value) {
			c.mux.Lock()
			c.limitRejected(&c.lpc)
			c.mux.Unlock()
			c.cs.CsLPCInterface.ApproveOrDenyConsumptionLimit(msg, false, "invalid limit")
			continue
		}

		c.publishMu.Lock()
		c.mux.Lock()
		accept := c.acceptsLimitWrite(&c.lpc)
		if accept {
			c.unpublished.consumption = false // superseded by this limit
		}
		c.mux.Unlock()

		if !accept {
			c.publishMu.Unlock()
			c.log.DEBUG.Println("CS LPC: denying limit without preceding heartbeat:", msg)
			c.cs.CsLPCInterface.ApproveOrDenyConsumptionLimit(msg, false, "no preceding heartbeat")
			continue
		}

		// an accepted limit must be confirmed with an ACK ([LPC-TS-002])
		c.cs.CsLPCInterface.ApproveOrDenyConsumptionLimit(msg, true, "")
		c.publishMu.Unlock()
	}
}

// productionWriteApprovalRequired only approves or denies pending writes, see consumptionWriteApprovalRequired.
func (c *EEBus) productionWriteApprovalRequired() {
	for msg, limit := range c.cs.CsLPPInterface.PendingProductionLimits() {
		c.log.DEBUG.Println("CS LPP PendingProductionLimit:", msg, limit)
		var reason string
		switch {
		case invalidLimit(-limit.Value): // [LPP-TS-001], [LPP-TS-035/1]: positive APPL NACKed, state kept
			reason = "invalid limit"
		// [LPP-TS-035/2]: without nominal max production cannot be curtailed, deactivating stays possible ([LPP-TS-021])
		case limit.IsActive && c.productionNominalMax <= 0:
			reason = "production nominal max not configured"
		}

		if reason != "" {
			c.mux.Lock()
			c.limitRejected(&c.lpp)
			c.mux.Unlock()
			c.cs.CsLPPInterface.ApproveOrDenyProductionLimit(msg, false, reason)
			continue
		}

		c.publishMu.Lock()
		c.mux.Lock()
		accept := c.acceptsLimitWrite(&c.lpp)
		if accept {
			c.unpublished.production = false // superseded by this limit
		}
		c.mux.Unlock()

		if !accept {
			c.publishMu.Unlock()
			c.log.DEBUG.Println("CS LPP: denying limit without preceding heartbeat:", msg)
			c.cs.CsLPPInterface.ApproveOrDenyProductionLimit(msg, false, "no preceding heartbeat")
			continue
		}

		// an accepted limit must be confirmed with an ACK ([LPP-TS-002])
		c.cs.CsLPPInterface.ApproveOrDenyProductionLimit(msg, true, "")
		c.publishMu.Unlock()
	}
}

// failsafe duration minimum range ([LPC-022/3], [LPP-022/3])
const (
	failsafeDurationMin = 2 * time.Hour
	failsafeDurationMax = 24 * time.Hour
)

// approveDeviceConfigurations approves pending device configuration writes, denying those for a use case
// the Energy Guard does not control and those stating an invalid failsafe limit or duration
func (c *EEBus) approveDeviceConfigurations(
	pending map[model.MsgCounterType][]ucapi.PendingDeviceConfiguration,
	approve func(msgCounter model.MsgCounterType, approve bool, reason string),
	setDuration func(duration time.Duration, changeable bool) error,
) {
	// LPC-003/2: in "init", "failsafe state" and "unlimited/autonomous" only a heartbeat
	// and a following limit write are evaluated, other writes are declined ([LPC-TS-037] [LPP-TS-037])
	c.mux.Lock()
	_, heartbeatErr := c.heartbeat.Get()
	lpcControlled := heartbeatErr == nil && c.controlled(&c.lpc)
	lppControlled := heartbeatErr == nil && c.controlled(&c.lpp)
	c.mux.Unlock()

	// oldest first, so a newer duration is not overwritten by the maximum of an older write
	for _, msg := range slices.Sorted(maps.Keys(pending)) {
		configs := pending[msg]

		if !configsControlled(configs, lpcControlled, lppControlled) {
			c.log.DEBUG.Println("denying device configuration write without energy guard control:", msg, formatConfigs(configs))
			approve(msg, false, "no heartbeat and limit received")
			continue
		}

		// NACK writes not accepted, e.g. a negative failsafe limit ([LPC-TS-005] [LPP-TS-005])
		invalid := slices.ContainsFunc(configs, invalidFailsafeLimit)
		for _, config := range configs {
			d, ok := failsafeDuration(config)
			if !ok {
				continue
			}
			// NACK outside 2h..24h ([LPC-TS-014] [LPC-TS-015/1] [LPP-TS-014] [LPP-TS-015/1])
			invalid = invalid || d < failsafeDurationMin || d > failsafeDurationMax

			// [LPC-022/5] above our maximum, the maximum becomes the failsafe duration minimum ([LPC-TS-016] [LPP-TS-016])
			if d > failsafeDurationMax {
				if err := setDuration(failsafeDurationMax, true); err != nil {
					c.log.ERROR.Println("SetFailsafeDurationMinimum:", err)
				}
			}
		}

		if invalid {
			c.log.ERROR.Println("denying device configuration write:", msg, formatConfigs(configs))
			approve(msg, false, "invalid")
			continue
		}

		c.log.DEBUG.Println("approving device configuration write:", msg, formatConfigs(configs))
		approve(msg, true, "")
	}
}

// configsControlled reports whether the Energy Guard controls the use case of every key written: the failsafe
// limits belong to LPC or LPP, the shared failsafe duration minimum to either ([LPC-TS-041] [LPP-TS-041]).
// LPC and LPP are handed the same keys, so both reach the same decision.
func configsControlled(configs []ucapi.PendingDeviceConfiguration, lpc, lpp bool) bool {
	return (lpc || lpp) && !slices.ContainsFunc(configs, func(config ucapi.PendingDeviceConfiguration) bool {
		switch config.KeyName {
		case model.DeviceConfigurationKeyNameTypeFailsafeConsumptionActivePowerLimit:
			return !lpc
		case model.DeviceConfigurationKeyNameTypeFailsafeProductionActivePowerLimit:
			return !lpp
		}
		return false
	})
}

// failsafeDuration returns the failsafe duration minimum a configuration write states, zero if unreadable
func failsafeDuration(config ucapi.PendingDeviceConfiguration) (time.Duration, bool) {
	if config.KeyName != model.DeviceConfigurationKeyNameTypeFailsafeDurationMinimum {
		return 0, false
	}
	if config.Value == nil || config.Value.Duration == nil {
		return 0, true
	}
	d, err := config.Value.Duration.GetTimeDuration()
	if err != nil {
		return 0, true
	}
	return d, true
}

// invalidFailsafeLimit reports whether a configuration write states an invalid failsafe limit
func invalidFailsafeLimit(config ucapi.PendingDeviceConfiguration) bool {
	switch config.KeyName {
	case model.DeviceConfigurationKeyNameTypeFailsafeConsumptionActivePowerLimit,
		model.DeviceConfigurationKeyNameTypeFailsafeProductionActivePowerLimit: // [LPP-TS-038]
		return config.Value != nil && config.Value.ScaledNumber != nil && invalidLimit(config.Value.ScaledNumber.GetValue())
	}
	return false
}

func (c *EEBus) updateFailsafeConsumptionActivePowerLimit() {
	limit, _, err := c.cs.CsLPCInterface.FailsafeConsumptionActivePowerLimit()
	if err != nil {
		c.log.ERROR.Println("CS LPC FailsafeConsumptionActivePowerLimit:", err)
		return
	}

	if invalidLimit(limit) {
		c.log.ERROR.Printf("CS LPC FailsafeConsumptionActivePowerLimit: invalid limit: %.0fW", limit)
		return
	}

	c.mux.Lock()
	defer c.mux.Unlock()

	c.failsafeConsumptionLimit = limit
}

func (c *EEBus) updateFailsafeProductionActivePowerLimit() {
	limit, _, err := c.cs.CsLPPInterface.FailsafeProductionActivePowerLimit()
	if err != nil {
		c.log.ERROR.Println("CS LPP FailsafeProductionActivePowerLimit:", err)
		return
	}

	if invalidLimit(limit) {
		c.log.ERROR.Printf("CS LPP FailsafeProductionActivePowerLimit: invalid limit: %.0fW", limit)
		return
	}

	c.mux.Lock()
	defer c.mux.Unlock()

	c.failsafeProductionLimit = new(limit)
}

func (c *EEBus) updateFailsafeConsumptionDurationMinimum() {
	duration, _, err := c.cs.CsLPCInterface.FailsafeDurationMinimum()
	if err != nil {
		c.log.ERROR.Println("CS LPC FailsafeDurationMinimum:", err)
		return
	}

	c.mux.Lock()
	defer c.mux.Unlock()

	c.failsafeDuration = duration
}

func (c *EEBus) updateFailsafeProductionDurationMinimum() {
	duration, _, err := c.cs.CsLPPInterface.FailsafeDurationMinimum()
	if err != nil {
		c.log.ERROR.Println("CS LPP FailsafeDurationMinimum:", err)
		return
	}

	c.mux.Lock()
	defer c.mux.Unlock()

	c.failsafeDuration = duration
}

func (c *EEBus) updateHeartbeat() {
	c.mux.Lock()
	defer c.mux.Unlock()

	c.heartbeat.Set(struct{}{})

	if c.heartbeatSince.IsZero() {
		c.heartbeatSince = time.Now()
	}
}

// formatConfigs renders configuration writes as key=value for logging
func formatConfigs(configs []ucapi.PendingDeviceConfiguration) string {
	res := make([]string, 0, len(configs))
	for _, config := range configs {
		var val any
		switch v := config.Value; {
		case v == nil:
		case v.ScaledNumber != nil:
			val = v.ScaledNumber.GetValue()
		case v.Duration != nil:
			val, _ = v.Duration.GetTimeDuration()
		case v.Boolean != nil:
			val = *v.Boolean
		case v.String != nil:
			val = *v.String
		}
		res = append(res, fmt.Sprintf("%s=%v", config.KeyName, val))
	}
	return strings.Join(res, " ")
}
