package relay

import (
	"errors"
	"math"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evcc-io/evcc/core/site"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/hems/hems"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCurtailmentNotConfigured verifies that relay never makes a curtailment
// statement, and that an active relay dims to maxPower.
func TestCurtailmentNotConfigured(t *testing.T) {
	c := new(Relay)

	// relay never makes a curtailment statement
	assert.Nil(t, c.CurtailedPercent())
	assert.Nil(t, c.MaxProductionPower())
	assert.Nil(t, hems.Curtailed(c))

	// active relay dims to maxPower
	c.maxPower = 1e3
	require.NoError(t, c.setConsumptionLimit(c.maxPower))
	assert.Equal(t, new(1e3), c.MaxConsumptionPower())
	assert.Equal(t, new(true), hems.Dimmed(c))

	// curtailment statement unaffected by relay activity
	assert.Nil(t, c.CurtailedPercent())
	assert.Nil(t, hems.Curtailed(c))
}

func TestInvalidPowerLimit(t *testing.T) {
	for _, maxPower := range []float64{0, -4200, math.NaN(), math.Inf(1)} {
		_, err := NewRelay(t.Context(), nil, nil, nil, maxPower, 0)
		assert.Error(t, err)
	}
}

// stubSite implements site.API for testing, only GetGridPower is exercised.
type stubSite struct {
	site.API
}

func (s *stubSite) GetGridPower() float64 { return 0 }

// TestUnreadableOnStart verifies that an unreadable relay does not fail the start
// but applies the limit, including the passthrough, until the relay is read.
func TestUnreadableOnStart(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	var passthrough []bool
	readErr := errors.New("unreadable")

	c, err := NewRelay(t.Context(), &stubSite{}, func() (bool, error) {
		return false, readErr
	}, func(dim bool) error {
		passthrough = append(passthrough, dim)
		return nil
	}, 4200, 0)
	require.NoError(t, err)

	// the device test still reports the relay
	assert.ErrorIs(t, c.Wait(t.Context()), readErr)
	assert.Equal(t, new(4200.0), c.MaxConsumptionPower())

	// the device test has no side effects, the control loop applies the limit
	assert.Empty(t, passthrough)
	assert.Zero(t, c.smartgridID)
	assert.ErrorIs(t, c.run(), readErr)
	assert.NotZero(t, c.smartgridID)
	assert.Equal(t, new(4200.0), c.MaxConsumptionPower())

	readErr = nil
	require.NoError(t, c.run())
	assert.Zero(t, c.smartgridID)
	assert.Equal(t, new(false), hems.Dimmed(c))
	assert.Nil(t, c.MaxConsumptionPower())
	assert.Equal(t, []bool{true, false}, passthrough)
}

// TestPassthroughError verifies that a failing passthrough does not fail the start
// but is reported to the device test.
func TestPassthroughError(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	passthroughErr := errors.New("passthrough")

	c, err := NewRelay(t.Context(), &stubSite{}, func() (bool, error) {
		return false, nil
	}, func(bool) error {
		return passthroughErr
	}, 4200, 0)
	require.NoError(t, err)

	assert.ErrorIs(t, c.Wait(t.Context()), passthroughErr)
}

// TestUnreadable verifies that a relay which is no longer readable keeps its state
// until the timeout and applies the limit afterwards.
func TestUnreadable(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	for _, active := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			var readErr error

			c, err := NewRelay(t.Context(), &stubSite{}, func() (bool, error) { return active, readErr }, nil, 4200, 0)
			require.NoError(t, err)
			assert.NoError(t, c.Wait(t.Context()))

			readErr = errors.New("unreadable")
			assert.ErrorIs(t, c.run(), readErr)
			assert.Equal(t, new(active), hems.Dimmed(c))

			time.Sleep(2 * time.Minute)
			assert.ErrorIs(t, c.run(), readErr)
			assert.Equal(t, new(active), hems.Dimmed(c))

			time.Sleep(time.Second)
			assert.ErrorIs(t, c.run(), readErr)
			assert.Equal(t, new(true), hems.Dimmed(c))

			readErr = nil
			require.NoError(t, c.run())
			assert.Equal(t, new(active), hems.Dimmed(c))
		})
	}
}
