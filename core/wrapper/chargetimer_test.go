package wrapper

import (
	"testing"
	"time"

	"github.com/benbjohnson/clock"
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

	ct.StartCharge(false)
	ct.EnableCharge()

	// charging detected 90s after enable
	clck.Add(90 * time.Second)
	ct.StartCharge(true)
	clck.Add(time.Hour)
	ct.StopCharge()

	if d, err := ct.ChargeDuration(); d != time.Hour+90*time.Second || err != nil {
		t.Error(d, err)
	}

	// start without enable counts from detection
	clck.Add(time.Hour)
	ct.StartCharge(true)
	clck.Add(time.Hour)
	ct.StopCharge()

	if d, err := ct.ChargeDuration(); d != 2*time.Hour+90*time.Second || err != nil {
		t.Error(d, err)
	}

	// enable long before charging starts is ignored
	ct.EnableCharge()
	clck.Add(time.Hour)
	ct.StartCharge(true)
	clck.Add(time.Hour)
	ct.StopCharge()

	if d, err := ct.ChargeDuration(); d != 3*time.Hour+90*time.Second || err != nil {
		t.Error(d, err)
	}
}
