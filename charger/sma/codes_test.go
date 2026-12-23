package sma

import (
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChargeStatus(t *testing.T) {
	for _, tc := range []struct {
		code   Code
		status api.ChargeStatus
		err    bool
	}{
		{NotConnected, api.StatusA, false},
		{SleepMode, api.StatusB, false},
		{ChargeTargetReached, api.StatusB, false},
		{StationLocked, api.StatusB, false},
		{ActiveMode, api.StatusC, false},
		{Warning, api.StatusNone, true},
		{StationFault, api.StatusNone, true},
	} {
		status, err := ChargeStatus(tc.code)
		assert.Equal(t, tc.status, status, tc.code)
		assert.Equal(t, tc.err, err != nil, tc.code)
	}
}

func TestStatusReason(t *testing.T) {
	assert.Equal(t, api.ReasonWaitingForAuthorization, StatusReason(Yes, ChargingLock))
	assert.Equal(t, api.ReasonUnknown, StatusReason(Yes, ChargingRelease))
	assert.Equal(t, api.ReasonUnknown, StatusReason(No, ChargingLock))
}

func TestParseCode(t *testing.T) {
	c, err := ParseCode("5169")
	require.NoError(t, err)
	assert.Equal(t, StationLocked, c)
	assert.Equal(t, "5169", c.String())

	_, err = ParseCode("invalid")
	assert.Error(t, err)
}

func TestPhasePower(t *testing.T) {
	for _, tc := range []struct {
		minCurrent, voltage float64
		current             float64
		phases              int
		power               float64
	}{
		{6, 230, 6, 3, 4347},
		{6, 230, 10, 3, 6900},
		{6, 230, 6, 1, 1380},
		{6, 230, 32, 1, 4278},
		{6, 240, 6, 3, 4536},
		{6, 240, 32, 1, 4464},
		{8, 230, 6, 3, 5796},
	} {
		l := Limits{MinCurrent: tc.minCurrent, Voltage: tc.voltage}
		power := l.PhasePower(l.CurrentToPower(tc.current, tc.phases), tc.phases)

		assert.InDelta(t, tc.power, power, 1, "%+v", tc)
		assert.Equal(t, tc.phases, l.Phases(power, 0), "%+v", tc)
	}
}

func TestPhases(t *testing.T) {
	l := Limits{MinCurrent: 6, Voltage: 230}

	for _, tc := range []struct {
		power          float64
		phases, result int
	}{
		{4312, 3, 1},
		{4313, 3, 3},
		{4313, 1, 1},
		{4346, 1, 1},
		{4347, 1, 3},
	} {
		assert.Equal(t, tc.result, l.Phases(tc.power, tc.phases), "%+v", tc)
	}
}

func TestPhaseMinMaxPower(t *testing.T) {
	l := Limits{MinCurrent: 6, Voltage: 230}

	for _, tc := range []struct {
		phases             int
		switchable         bool
		minPower, maxPower float64
		lo, hi             float64
	}{
		{1, true, 1380, 11000, 1380, 4278},
		{3, true, 1380, 11000, 4347, 11000},
		{1, true, 0, 0, 1380, 4278},
		{3, true, 0, 0, 4347, 0},
		{1, false, 1380, 7360, 1380, 7360},
		{3, true, 1380, 4000, 0, 0},
	} {
		lo, hi := l.PhaseMinMaxPower(tc.phases, tc.switchable, tc.minPower, tc.maxPower)
		assert.Equal(t, tc.lo, lo, "%+v", tc)
		assert.Equal(t, tc.hi, hi, "%+v", tc)
	}
}
