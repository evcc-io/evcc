package core

import (
	"testing"

	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/settings"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
)

// deadMeter stands for a meter that stopped answering, the way the homeassistant plugin reports an
// entity in state `unavailable`. The error is permanent so a tick does not wait out the retry window.
type deadMeter struct{ api.Meter }

func (deadMeter) CurrentPower() (float64, error) {
	return 0, backoff.Permanent(api.ErrNotAvailable)
}

// liveMeter reports a fixed power
type liveMeter struct{ api.Meter }

func (liveMeter) CurrentPower() (float64, error) { return 500, nil }

// paramSink collects the parameters a loadpoint publishes, so a test can see what reached the UI and
// the database without waiting for a cache to fill.
func paramSink(lp *Loadpoint) func() []util.Param {
	ch := make(chan util.Param, 100)
	lp.uiChan = ch

	return func() []util.Param {
		var out []util.Param
		for {
			select {
			case p := <-ch:
				out = append(out, p)
			default:
				return out
			}
		}
	}
}

// statusOf returns the charge power status values in params, in publication order
func statusOf(params []util.Param) []any {
	var out []any
	for _, p := range params {
		if p.Key == keys.ChargePowerStatus {
			out = append(out, p.Val)
		}
	}
	return out
}

// TestChargePowerGoesDark drives the update loop rather than the helper: a meter that stops answering
// must mark the reading stale after the grace period and keep the last value visible.
func TestChargePowerGoesDark(t *testing.T) {
	lp := NewLoadpoint(util.NewLogger("foo"), settings.NewDatabaseSettingsAdapter("foo"))
	drain := paramSink(lp)
	lp.chargeMeter = newChargeMeter(deadMeter{})
	lp.chargePower = 1807.4

	// a blip must not flicker the reading
	for range chargePowerGrace - 1 {
		lp.UpdateChargePowerAndCurrents()
		assert.Empty(t, statusOf(drain()), "no status before the grace period is over")
		assert.Equal(t, 1807.4, lp.chargePower, "the last reading stays visible")
	}

	// the tick that ends the grace period marks the reading stale
	lp.UpdateChargePowerAndCurrents()
	assert.Equal(t, []any{false}, statusOf(drain()), "the status changes exactly once")
	assert.Equal(t, 1807.4, lp.chargePower, "the value is kept, only the status changes")

	// staying dark must not repeat the transition
	lp.UpdateChargePowerAndCurrents()
	assert.Empty(t, statusOf(drain()), "staying stale does not republish")
}

// TestChargePowerComesBack: a reading that returns is announced once and updates the value again
func TestChargePowerComesBack(t *testing.T) {
	lp := NewLoadpoint(util.NewLogger("foo"), settings.NewDatabaseSettingsAdapter("foo"))
	drain := paramSink(lp)
	lp.chargeMeter = newChargeMeter(deadMeter{})
	lp.chargePower = 1807.4

	for range chargePowerGrace {
		lp.UpdateChargePowerAndCurrents()
	}
	drain()

	lp.chargeMeter = newChargeMeter(liveMeter{})
	lp.UpdateChargePowerAndCurrents()
	assert.Equal(t, []any{true}, statusOf(drain()), "coming back is announced once")
	assert.Equal(t, 500.0, lp.chargePower, "the reading is taken again")

	// an ordinary reading is not a recovery
	lp.UpdateChargePowerAndCurrents()
	assert.Empty(t, statusOf(drain()), "an ordinary reading publishes no status")
}

// TestChargePowerGoesDarkFromZero: the transition matters, not the previous number, so a resting
// device that reads 0 W has to go dark as well.
func TestChargePowerGoesDarkFromZero(t *testing.T) {
	lp := NewLoadpoint(util.NewLogger("foo"), settings.NewDatabaseSettingsAdapter("foo"))
	drain := paramSink(lp)
	lp.chargeMeter = newChargeMeter(deadMeter{})
	lp.chargePower = 0

	for range chargePowerGrace - 1 {
		lp.UpdateChargePowerAndCurrents()
		assert.Empty(t, statusOf(drain()), "no status before the grace period is over")
	}

	lp.UpdateChargePowerAndCurrents()
	assert.Equal(t, []any{false}, statusOf(drain()), "a zero reading goes dark too")
}
