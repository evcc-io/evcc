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

type approval struct {
	approve bool
	reason  string
}

// approveRecorder records the decision on each pending configuration write
type approveRecorder struct {
	decisions   map[model.MsgCounterType]approval
	durations   []time.Duration
	calls       []string
	durationErr error
}

func newApproveRecorder() *approveRecorder {
	return &approveRecorder{decisions: make(map[model.MsgCounterType]approval)}
}

func (r *approveRecorder) approve(msg model.MsgCounterType, approve bool, reason string) {
	r.decisions[msg] = approval{approve, reason}
	r.calls = append(r.calls, fmt.Sprintf("approve %d %t", msg, approve))
}

func (r *approveRecorder) setDuration(d time.Duration, _ bool) error {
	r.durations = append(r.durations, d)
	r.calls = append(r.calls, "set "+d.String())
	return r.durationErr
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

// TestDeviceConfiguration_FailsafeDurationRange covers ATC_COM_PT_CSConnection_005/008:
// the Energy Guard chooses the failsafe duration minimum between 2h and 24h.
func TestDeviceConfiguration_FailsafeDurationRange(t *testing.T) {
	for _, tc := range []struct {
		name        string
		write       []ucapi.PendingDeviceConfiguration
		durationErr error
		expected    approval
		durations   []time.Duration // set on the CS
		duration    time.Duration   // stored by the HEMS
	}{
		{
			name:     "below minimum",
			write:    failsafeDurationWrite(time.Hour + 54*time.Minute),
			expected: approval{false, "failsafe duration below minimum"},
			duration: testFailsafeDuration,
		},
		{
			name:     "minimum",
			write:    failsafeDurationWrite(2 * time.Hour),
			expected: approval{true, ""},
			duration: testFailsafeDuration,
		},
		{
			name:     "within range",
			write:    failsafeDurationWrite(3 * time.Hour),
			expected: approval{true, ""},
			duration: testFailsafeDuration,
		},
		{
			name:     "maximum",
			write:    failsafeDurationWrite(24 * time.Hour),
			expected: approval{true, ""},
			duration: testFailsafeDuration,
		},
		{
			name:      "above maximum",
			write:     failsafeDurationWrite(25 * time.Hour),
			expected:  approval{false, "failsafe duration above maximum"},
			durations: []time.Duration{failsafeDurationMax},
			duration:  failsafeDurationMax,
		},
		{
			name:        "above maximum, setting the maximum fails",
			write:       failsafeDurationWrite(25 * time.Hour),
			durationErr: errors.New("failed"),
			expected:    approval{false, "failsafe duration above maximum"},
			durations:   []time.Duration{failsafeDurationMax},
			duration:    failsafeDurationMax,
		},
		{
			name:      "invalid limit and duration above maximum",
			write:     append(failsafeLimitWrite(-1), failsafeDurationWrite(25*time.Hour)...),
			expected:  approval{false, "invalid limit"},
			durations: []time.Duration{failsafeDurationMax},
			duration:  failsafeDurationMax,
		},
		{
			name:     "failsafe limit",
			write:    failsafeLimitWrite(3500),
			expected: approval{true, ""},
			duration: testFailsafeDuration,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestEEBus(t)
			c.updateHeartbeat() // controlled by the Energy Guard

			r := newApproveRecorder()
			r.durationErr = tc.durationErr
			c.approveDeviceConfigurations(map[model.MsgCounterType][]ucapi.PendingDeviceConfiguration{
				1: tc.write,
			}, r.approve, r.setDuration)

			assert.Equal(t, tc.expected, r.decisions[1])
			assert.Equal(t, tc.durations, r.durations)
			assert.Equal(t, tc.duration, c.failsafeDuration)
		})
	}
}

// TestDeviceConfiguration_NewestDurationWins checks that the maximum set for an older
// write does not overwrite a newer duration approved in the same evaluation.
func TestDeviceConfiguration_NewestDurationWins(t *testing.T) {
	c := newTestEEBus(t)
	c.updateHeartbeat()

	// map iteration order is random
	for range 20 {
		r := newApproveRecorder()
		c.approveDeviceConfigurations(map[model.MsgCounterType][]ucapi.PendingDeviceConfiguration{
			7: failsafeDurationWrite(3 * time.Hour),
			5: failsafeDurationWrite(25 * time.Hour),
		}, r.approve, r.setDuration)

		assert.Equal(t, []string{"set 24h0m0s", "approve 5 false", "approve 7 true"}, r.calls)
	}
}

// TestDeviceConfiguration_NotControlledBeforeRange checks that a failsafe duration above
// the maximum written without Energy Guard control is declined without setting the maximum.
func TestDeviceConfiguration_NotControlledBeforeRange(t *testing.T) {
	c := newTestEEBus(t) // no heartbeat

	r := newApproveRecorder()
	c.approveDeviceConfigurations(map[model.MsgCounterType][]ucapi.PendingDeviceConfiguration{
		1: failsafeDurationWrite(25 * time.Hour),
	}, r.approve, r.setDuration)

	assert.False(t, r.decisions[1].approve)
	assert.Empty(t, r.durations)
	assert.Equal(t, testFailsafeDuration, c.failsafeDuration)
}

func TestFailsafeDurationChecks(t *testing.T) {
	for _, tc := range []struct {
		name              string
		config            ucapi.PendingDeviceConfiguration
		tooShort, tooLong bool
	}{
		{
			name:     "unreadable duration",
			config:   ucapi.PendingDeviceConfiguration{KeyName: model.DeviceConfigurationKeyNameTypeFailsafeDurationMinimum},
			tooShort: true,
		},
		{
			name:   "other key with small value",
			config: failsafeLimitWrite(1)[0],
		},
		{
			name:   "other key with large value",
			config: failsafeLimitWrite(1e9)[0],
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.tooShort, failsafeDurationTooShort(tc.config))
			assert.Equal(t, tc.tooLong, failsafeDurationTooLong(tc.config))
		})
	}
}
