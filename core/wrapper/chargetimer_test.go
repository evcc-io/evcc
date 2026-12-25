package wrapper

import (
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTimer(t *testing.T) {
	ct := NewChargeTimer()
	clck := clock.NewMock()
	ct.clck = clck

	ct.StartCharge(false)
	clck.Add(time.Hour)
	ct.StopCharge()
	clck.Add(time.Hour)

	if d, err := ct.ChargeDuration(); d != 1*time.Hour || err != nil {
		t.Error(d, err)
	}

	// continue
	ct.StartCharge(true)
	clck.Add(2 * time.Hour)
	ct.StopCharge()

	if d, err := ct.ChargeDuration(); d != 3*time.Hour || err != nil {
		t.Error(d, err)
	}
}

func TestTimerEnable(t *testing.T) {
	ct := NewChargeTimer()
	clck := clock.NewMock()
	ct.clck = clck

	duration := func(expected time.Duration) {
		t.Helper()
		d, err := ct.ChargeDuration()
		require.NoError(t, err)
		assert.Equal(t, expected, d)
	}

	ct.StartCharge(false)
	ct.EnableCharge()

	// charging detected 90s after enable
	clck.Add(90 * time.Second)
	ct.StartCharge(true)
	clck.Add(time.Hour)
	ct.StopCharge()
	duration(time.Hour + 90*time.Second)

	// start without enable counts from detection
	clck.Add(time.Hour)
	ct.StartCharge(true)
	clck.Add(time.Hour)
	ct.StopCharge()
	duration(2*time.Hour + 90*time.Second)

	// enable long before charging starts is ignored
	ct.EnableCharge()
	clck.Add(time.Hour)
	ct.StartCharge(true)
	clck.Add(time.Hour)
	ct.StopCharge()
	duration(3*time.Hour + 90*time.Second)

	// reset drops the time since enable
	ct.EnableCharge()
	ct.ResetCharge()
	clck.Add(90 * time.Second)
	ct.StartCharge(true)
	clck.Add(time.Hour)
	ct.StopCharge()
	duration(time.Hour)
}

func TestTimerResetWhileCharging(t *testing.T) {
	ct := NewChargeTimer()
	clck := clock.NewMock()
	ct.clck = clck

	ct.StartCharge(false)
	ct.StartCharge(true)
	clck.Add(2 * time.Hour)

	// rollover of an uninterrupted heating session
	ct.ResetCharge()
	clck.Add(time.Minute)

	d, err := ct.ChargeDuration()
	require.NoError(t, err)
	assert.Equal(t, time.Minute, d)
}
