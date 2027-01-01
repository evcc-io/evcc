package fnn

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/hems/hems"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// relayG is a relay with controllable state
type relayG struct {
	active bool
	err    error
}

func (r *relayG) get() (bool, error) { return r.active, r.err }

// run is a single pass of the control loop
func run(c *Fnn) error { return errors.Join(c.runDim(), c.runCurtail()) }

// TestUnreadableOnStart verifies that unreadable relays do not fail the start:
// the dim limit applies, curtailment makes no statement until W3 is read.
func TestUnreadableOnStart(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	w3, w4 := &relayG{err: errors.New("w3")}, &relayG{err: errors.New("w4")}

	fnn, err := NewFnn(&stubSite{}, 4200, 1e4, w3.get, nil, nil, w4.get, 0)
	require.NoError(t, err)

	// the device test still reports the relay
	assert.ErrorIs(t, fnn.Wait(t.Context()), w4.err)

	assert.Equal(t, new(true), hems.Dimmed(fnn))
	assert.Equal(t, new(4200.0), fnn.MaxConsumptionPower())
	assert.Nil(t, fnn.CurtailedPercent())
	assert.Nil(t, fnn.MaxProductionPower())

	// the device test leaves no session behind, the control loop starts it
	assert.Zero(t, fnn.smartgridConsumptionID)
	assert.Error(t, run(fnn))
	assert.NotZero(t, fnn.smartgridConsumptionID)
	assert.Equal(t, new(4200.0), fnn.MaxConsumptionPower())
	assert.Nil(t, fnn.CurtailedPercent())

	w3.err, w4.err = nil, nil
	require.NoError(t, run(fnn))

	assert.Zero(t, fnn.smartgridConsumptionID)
	assert.Equal(t, new(false), hems.Dimmed(fnn))
	assert.Equal(t, new(100), fnn.CurtailedPercent())
	assert.Equal(t, new(0.0), fnn.MaxProductionPower())
}

// TestCurtailUnreadableOnStart verifies that an unreadable W3 neither fails the
// start nor dims, and that the device test reports it.
func TestCurtailUnreadableOnStart(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	w3 := &relayG{err: errors.New("w3")}

	fnn, err := NewFnn(&stubSite{}, 4200, 1e4, w3.get, nil, nil, boolG(false), 0)
	require.NoError(t, err)

	assert.ErrorIs(t, fnn.Wait(t.Context()), w3.err)
	assert.Equal(t, new(false), hems.Dimmed(fnn))
	assert.Nil(t, fnn.CurtailedPercent())
}

// TestReadableOnStart verifies that the device test passes for readable relays.
func TestReadableOnStart(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	fnn, err := NewFnn(&stubSite{}, 4200, 1e4, boolG(false), nil, nil, boolG(false), 0)
	require.NoError(t, err)
	assert.NoError(t, fnn.Wait(t.Context()))
	assert.Equal(t, new(false), hems.Dimmed(fnn))
}

// TestUnreadable verifies that relays which are no longer readable apply the dim
// limit after the timeout, while curtailment keeps its level.
func TestUnreadable(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	for _, curtailed := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			w3, w4 := &relayG{active: curtailed}, new(relayG)

			fnn, err := NewFnn(&stubSite{}, 4200, 1e4, w3.get, nil, nil, w4.get, 0)
			require.NoError(t, err)

			percent := fnn.CurtailedPercent()
			w3.err, w4.err = errors.New("w3"), errors.New("w4")

			assert.Error(t, run(fnn))
			assert.Equal(t, new(false), hems.Dimmed(fnn))
			assert.Equal(t, percent, fnn.CurtailedPercent())

			// a reading restarts the timeout
			time.Sleep(2 * time.Minute)
			w4.err = nil
			_ = run(fnn)
			w4.err = errors.New("w4")

			time.Sleep(2 * time.Minute)
			assert.Error(t, run(fnn))
			assert.Equal(t, new(false), hems.Dimmed(fnn))

			time.Sleep(time.Second)
			assert.Error(t, run(fnn))
			assert.Equal(t, new(4200.0), fnn.MaxConsumptionPower())
			assert.Equal(t, percent, fnn.CurtailedPercent())

			w3.err, w4.err = nil, nil
			require.NoError(t, run(fnn))
			assert.Equal(t, new(0.0), fnn.MaxConsumptionPower())
			assert.Equal(t, percent, fnn.CurtailedPercent())
		})
	}
}
