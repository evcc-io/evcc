package eebus

import (
	"fmt"
	"math"
	"testing"

	ucapi "github.com/enbility/eebus-go/usecases/api"
	"github.com/enbility/eebus-go/usecases/mocks"
	"github.com/enbility/spine-go/model"
	"github.com/evcc-io/evcc/hems/hems"
	"github.com/evcc-io/evcc/server/eebus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLimitsValidate(t *testing.T) {
	require.NoError(t, Limits{}.validate())
	require.NoError(t, Limits{
		ContractualConsumptionNominalMax:    1,
		FailsafeConsumptionActivePowerLimit: hems.MinConsumptionLimit,
		ProductionNominalMax:                1,
		FailsafeProductionActivePowerLimit:  new(0.0),
	}.validate())

	for name, l := range map[string]Limits{
		"contractual consumption": {ContractualConsumptionNominalMax: -1},
		"failsafe consumption":    {FailsafeConsumptionActivePowerLimit: -1},
		"failsafe below minimum":  {FailsafeConsumptionActivePowerLimit: hems.MinConsumptionLimit - 1},
		"production nominal":      {ProductionNominalMax: -1},
		"failsafe production":     {FailsafeProductionActivePowerLimit: new(-1.0)},
		"not a number":            {ProductionNominalMax: math.NaN()},
		"infinite":                {FailsafeConsumptionActivePowerLimit: math.Inf(1)},
	} {
		assert.Error(t, l.validate(), name)
	}
}

func TestRemoteLimitsWithInvalidSign(t *testing.T) {
	lpc := mocks.NewCsLPCInterface(t)
	lpp := mocks.NewCsLPPInterface(t)

	c := newTestEEBus(t)
	c.cs = &eebus.ControllableSystem{CsLPCInterface: lpc, CsLPPInterface: lpp}

	lpc.EXPECT().ConsumptionLimit().Return(ucapi.LoadLimit{Value: -1000, IsActive: true}, nil).Once()
	c.updateConsumptionLimit()
	assert.Zero(t, c.consumptionLimit)

	lpp.EXPECT().ProductionLimit().Return(ucapi.LoadLimit{Value: 1000, IsActive: true}, nil).Once()
	c.updateProductionLimit()
	assert.Zero(t, c.productionLimit)

	lpc.EXPECT().FailsafeConsumptionActivePowerLimit().Return(-1000, true, nil).Once()
	c.updateFailsafeConsumptionActivePowerLimit()
	assert.Equal(t, testFailsafeConsumption, c.failsafeConsumptionLimit)

	lpp.EXPECT().FailsafeProductionActivePowerLimit().Return(-1000, true, nil).Once()
	c.updateFailsafeProductionActivePowerLimit()
	assert.Equal(t, testFailsafeProduction, *c.failsafeProductionLimit)

	// valid signs are stored
	lpc.EXPECT().ConsumptionLimit().Return(ucapi.LoadLimit{Value: 1000, IsActive: true}, nil).Once()
	c.updateConsumptionLimit()
	assert.Equal(t, 1000.0, c.consumptionLimit.Value)

	lpp.EXPECT().ProductionLimit().Return(ucapi.LoadLimit{Value: -1000, IsActive: true}, nil).Once()
	c.updateProductionLimit()
	assert.Equal(t, -1000.0, c.productionLimit.Value)
}

func TestInvalidFailsafeLimit(t *testing.T) {
	config := func(key model.DeviceConfigurationKeyNameType, value float64) ucapi.PendingDeviceConfiguration {
		return ucapi.PendingDeviceConfiguration{
			KeyName: key,
			Value:   &model.DeviceConfigurationKeyValueValueType{ScaledNumber: model.NewScaledNumberType(value)},
		}
	}

	assert.True(t, invalidFailsafeLimit(config(model.DeviceConfigurationKeyNameTypeFailsafeConsumptionActivePowerLimit, -1000)))
	assert.True(t, invalidFailsafeLimit(config(model.DeviceConfigurationKeyNameTypeFailsafeProductionActivePowerLimit, -1000)))
	assert.False(t, invalidFailsafeLimit(config(model.DeviceConfigurationKeyNameTypeFailsafeProductionActivePowerLimit, 1000)))
	assert.False(t, invalidFailsafeLimit(config(model.DeviceConfigurationKeyNameTypeFailsafeDurationMinimum, -1)))
	assert.False(t, invalidFailsafeLimit(ucapi.PendingDeviceConfiguration{}))
}

func TestApproveDeviceConfigurations(t *testing.T) {
	pending := map[model.MsgCounterType][]ucapi.PendingDeviceConfiguration{1: {{
		KeyName: model.DeviceConfigurationKeyNameTypeFailsafeDurationMinimum,
	}}}

	approve := func(t *testing.T, c *EEBus, expected bool) {
		t.Helper()
		var calls []bool
		c.approveDeviceConfigurations(pending, func(_ model.MsgCounterType, approve bool, _ string) {
			calls = append(calls, approve)
		})
		assert.Equal(t, []bool{expected}, calls)
	}

	for _, tc := range []struct {
		status           status
		started          bool
		heartbeat, limit bool
		expected         bool
	}{
		{status: StatusNormal, started: true, heartbeat: true, expected: true},
		{status: StatusNormal, started: true, expected: false},
		// before the first run the CS is in "init" already
		{status: StatusNormal, heartbeat: true, expected: false},
		{status: StatusNormal, heartbeat: true, limit: true, expected: true},
		{status: StatusInit, started: true, expected: false},
		{status: StatusInit, started: true, heartbeat: true, expected: false},
		{status: StatusInit, started: true, heartbeat: true, limit: true, expected: true},
		{status: StatusFailsafe, started: true, expected: false},
		{status: StatusFailsafe, started: true, heartbeat: true, expected: false},
		{status: StatusFailsafe, started: true, heartbeat: true, limit: true, expected: true},
		{status: StatusAutonomous, started: true, expected: false},
		{status: StatusAutonomous, started: true, heartbeat: true, expected: false},
		{status: StatusAutonomous, started: true, heartbeat: true, limit: true, expected: true},
	} {
		t.Run(fmt.Sprintf("%v started=%v heartbeat=%v limit=%v", tc.status, tc.started, tc.heartbeat, tc.limit), func(t *testing.T) {
			c := newTestEEBus(t)
			c.setStatus(tc.status)
			c.started = tc.started

			if tc.heartbeat {
				c.updateHeartbeat()
			}
			if tc.limit {
				c.limitWritten()
			}

			approve(t, c, tc.expected)
		})
	}
}
