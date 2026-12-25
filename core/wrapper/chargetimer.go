package wrapper

import (
	"sync"
	"time"

	"github.com/benbjohnson/clock"
)

// ChargeTimer measures charging time between start and stop events
type ChargeTimer struct {
	sync.Mutex
	clck clock.Clock

	charging bool
	start    time.Time
	duration time.Duration
}

// NewChargeTimer creates ChargeTimer for tracking duration between
// start and stop events
func NewChargeTimer() *ChargeTimer {
	return &ChargeTimer{
		clck: clock.New(),
	}
}

// StartCharge signals charge timer start
func (m *ChargeTimer) StartCharge(continued bool) {
	m.Lock()
	defer m.Unlock()

	// charging may start before the status update detects it, keep a recent enable time
	if m.start.IsZero() || m.clck.Since(m.start) > maxStartDelay {
		m.start = m.clck.Now()
	}

	if continued {
		m.charging = true
	} else {
		m.duration = 0
	}
}

// EnableCharge records when the charger is enabled
func (m *ChargeTimer) EnableCharge() {
	m.Lock()
	defer m.Unlock()

	if !m.charging {
		m.start = m.clck.Now()
	}
}

// StopCharge signals charge timer stop
func (m *ChargeTimer) StopCharge() {
	m.Lock()
	defer m.Unlock()

	m.charging = false
	m.duration += m.clck.Since(m.start)
	m.start = time.Time{}
}

var _ ChargeResetter = (*ChargeTimer)(nil)

// ChargeResetter resets the charging session
func (m *ChargeTimer) ResetCharge() {
	m.Lock()
	defer m.Unlock()

	m.duration = 0
	if m.charging {
		m.start = m.clck.Now()
	} else {
		m.start = time.Time{}
	}
}

// ChargeDuration implements the api.ChargeTimer interface
func (m *ChargeTimer) ChargeDuration() (time.Duration, error) {
	m.Lock()
	defer m.Unlock()

	if m.charging {
		return m.duration + m.clck.Since(m.start), nil
	}
	return m.duration, nil
}
