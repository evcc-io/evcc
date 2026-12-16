package eebus

import (
	"errors"
	"fmt"
	"testing"
	"time"

	ucapi "github.com/enbility/eebus-go/usecases/api"
	"github.com/enbility/spine-go/model"
	"github.com/stretchr/testify/assert"
)

type pendingConfigs = map[model.MsgCounterType][]ucapi.PendingDeviceConfiguration

// configWriteCalls returns the calls made while evaluating pending configuration writes
func configWriteCalls(c *EEBus, pending pendingConfigs, setErr error) []string {
	var calls []string
	c.approveDeviceConfigurations(&c.lpc, pending, func(msg model.MsgCounterType, approve bool, _ string) {
		calls = append(calls, fmt.Sprintf("approve %d %t", msg, approve))
	}, func(d time.Duration, _ bool) error {
		calls = append(calls, "set "+d.String())
		return setErr
	})
	return calls
}

func failsafeLimitWrite(value float64) []ucapi.PendingDeviceConfiguration {
	return []ucapi.PendingDeviceConfiguration{{
		KeyName: model.DeviceConfigurationKeyNameTypeFailsafeConsumptionActivePowerLimit,
		Value:   &model.DeviceConfigurationKeyValueValueType{ScaledNumber: model.NewScaledNumberType(value)},
	}}
}

func failsafeDurationWrite(d time.Duration) []ucapi.PendingDeviceConfiguration {
	return []ucapi.PendingDeviceConfiguration{{
		KeyName: model.DeviceConfigurationKeyNameTypeFailsafeDurationMinimum,
		Value:   &model.DeviceConfigurationKeyValueValueType{Duration: model.NewDurationType(d)},
	}}
}

// ATC_COM_PT_CSConnection_005/008
func TestDeviceConfiguration_FailsafeDurationRange(t *testing.T) {
	const approved, denied, setMax = "approve 1 true", "approve 1 false", "set 24h0m0s"

	for _, tc := range []struct {
		name     string
		write    []ucapi.PendingDeviceConfiguration
		setErr   error
		expected []string
	}{
		{name: "below minimum", write: failsafeDurationWrite(2*time.Hour - time.Second), expected: []string{denied}},
		{name: "minimum", write: failsafeDurationWrite(2 * time.Hour), expected: []string{approved}},
		{name: "maximum", write: failsafeDurationWrite(24 * time.Hour), expected: []string{approved}},
		{name: "above maximum", write: failsafeDurationWrite(25 * time.Hour), expected: []string{setMax, denied}},
		{
			name:     "above maximum, setting the maximum fails",
			write:    failsafeDurationWrite(25 * time.Hour),
			setErr:   errors.New("failed"),
			expected: []string{setMax, denied},
		},
		{
			name:     "invalid limit and duration above maximum",
			write:    append(failsafeLimitWrite(-1), failsafeDurationWrite(25*time.Hour)...),
			expected: []string{setMax, denied},
		},
		{
			name:     "unreadable duration",
			write:    []ucapi.PendingDeviceConfiguration{{KeyName: model.DeviceConfigurationKeyNameTypeFailsafeDurationMinimum}},
			expected: []string{denied},
		},
		{name: "failsafe limit", write: failsafeLimitWrite(3500), expected: []string{approved}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestEEBus(t)
			c.updateHeartbeat() // controlled by the Energy Guard

			assert.Equal(t, tc.expected, configWriteCalls(c, pendingConfigs{1: tc.write}, tc.setErr))
		})
	}
}

func TestDeviceConfiguration_NewestDurationWins(t *testing.T) {
	c := newTestEEBus(t)
	c.updateHeartbeat()

	// map iteration order is random
	for range 20 {
		calls := configWriteCalls(c, pendingConfigs{
			7: failsafeDurationWrite(3 * time.Hour),
			5: failsafeDurationWrite(25 * time.Hour),
		}, nil)

		assert.Equal(t, []string{"set 24h0m0s", "approve 5 false", "approve 7 true"}, calls)
	}
}

func TestDeviceConfiguration_NotControlled(t *testing.T) {
	c := newTestEEBus(t) // no heartbeat

	calls := configWriteCalls(c, pendingConfigs{1: failsafeDurationWrite(25 * time.Hour)}, nil)
	assert.Equal(t, []string{"approve 1 false"}, calls)
}
