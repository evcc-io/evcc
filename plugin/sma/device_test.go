package sma

import (
	"context"
	"testing"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/speedwire"
	"github.com/evcc-io/speedwire/measurement"
	"github.com/stretchr/testify/assert"
)

func TestDeviceRequestsOfUsers(t *testing.T) {
	d := newDevice(util.NewLogger("foo"), nil, speedwire.Device{}, "")
	assert.Empty(t, d.requests())
	assert.NoError(t, d.UpdateValues(), "nothing to read")

	pv := requestsFor([]measurement.Value{measurement.ActivePowerPlus, measurement.VoltageL1})
	battery := requestsFor([]measurement.Value{measurement.BatteryCharge, measurement.VoltageL1, measurement.VoltageL2})
	assert.Len(t, pv, 2)
	assert.Len(t, battery, 2)

	ctx1, cancel1 := context.WithCancel(t.Context())
	ctx2, cancel2 := context.WithCancel(t.Context())

	d.Run(ctx1, measurement.ActivePowerPlus, measurement.VoltageL1)
	d.Run(ctx2, measurement.BatteryCharge, measurement.VoltageL1, measurement.VoltageL2)
	assert.ElementsMatch(t, union(pv, battery), d.requests())
	assert.Len(t, d.requests(), 3, "shared request is read once")

	cancel1()
	assert.Eventually(t, func() bool { return len(d.requests()) == 2 }, time.Second, time.Millisecond)
	assert.ElementsMatch(t, battery, d.requests())

	cancel2()
	assert.Eventually(t, func() bool { return len(d.requests()) == 0 }, time.Second, time.Millisecond)
}

func TestContainsAll(t *testing.T) {
	a := measurement.ActivePowerPlus.Requests()
	b := measurement.BatteryCharge.Requests()

	assert.True(t, containsAll(union(a, b), b))
	assert.True(t, containsAll(a, nil))
	assert.False(t, containsAll(a, b))
}
