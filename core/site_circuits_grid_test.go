package core

import (
	"errors"
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/circuit"
	"github.com/evcc-io/evcc/core/metrics"
	"github.com/evcc-io/evcc/core/prioritizer"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// drawingCharger draws slightly less than its max current on three phases
type drawingCharger struct {
	unplugged bool
	enabled   bool
	current   int64
}

func (c *drawingCharger) Status() (api.ChargeStatus, error) {
	switch {
	case c.unplugged:
		return api.StatusA, nil
	case c.enabled:
		return api.StatusC, nil
	default:
		return api.StatusB, nil
	}
}

func (c *drawingCharger) Enabled() (bool, error) { return c.enabled, nil }

func (c *drawingCharger) Enable(enable bool) error {
	c.enabled = enable
	return nil
}

func (c *drawingCharger) MaxCurrent(current int64) error {
	c.current = current
	return nil
}

func (c *drawingCharger) draw() float64 {
	if !c.enabled || c.unplugged {
		return 0
	}
	return float64(c.current) - 0.7
}

func (c *drawingCharger) CurrentPower() (float64, error) { return 3 * 230 * c.draw(), nil }

func (c *drawingCharger) Currents() (float64, float64, float64, error) {
	return c.draw(), c.draw(), c.draw(), nil
}

// failingMeter fails with err if set
type failingMeter struct {
	*drawingCharger
	err error
}

func (m *failingMeter) CurrentPower() (float64, error) {
	power, _ := m.drawingCharger.CurrentPower()
	return power, m.err
}

func (m *failingMeter) Currents() (float64, float64, float64, error) {
	i := m.draw()
	return i, i, i, m.err
}

func TestGridMeterOutage(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, metrics.SetupSchema())

	home, err := metrics.NewCollector(metrics.Home, metrics.Home, "")
	require.NoError(t, err)

	for _, tc := range []struct {
		name      string
		mode      api.ChargeMode
		timeout   time.Duration
		unplugged bool
		enabled   bool // expected during the outage
	}{
		{"within timeout", api.ModeNow, time.Hour, false, true},
		{"within timeout, surplus unknown", api.ModeSmart, time.Hour, false, true},
		{"off", api.ModeOff, time.Hour, false, false},
		{"unplugged", api.ModeNow, time.Hour, true, false},
		{"timed out", api.ModeNow, time.Nanosecond, false, false},
		{"timed out, surplus unknown", api.ModeSmart, time.Nanosecond, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			charger := new(drawingCharger)
			meter := &failingMeter{drawingCharger: charger}

			c, err := circuit.New(util.NewLogger("circuit"), "main", 40, 0, meter, tc.timeout)
			require.NoError(t, err)

			lp := meterlessLoadpoint(charger, c, api.StatusC, 0)
			lp.chargeMeter = newChargeMeter(charger)
			lp.chargeRater, lp.chargeTimer = &Null{}, &Null{}
			lp.phases, lp.phasesConfigured = 3, 3
			lp.mode = tc.mode

			site := NewSite()
			site.circuit = c
			site.collectors[metrics.Home] = home
			site.gridMeter = config.NewStaticDevice(config.Named{}, api.Meter(meter))
			site.loadpoints = []*Loadpoint{lp}
			site.tariffs = new(tariff.Tariffs)
			site.stats = &Stats{updated: time.Now()}
			site.prioritizer = prioritizer.New(nil)
			attachListeners(t, lp)

			charger.enabled, charger.current = true, 16
			lp.enabled, lp.offeredCurrent = true, 16

			// last reading before the outage
			lp.UpdateChargePowerAndCurrents()
			site.updateCircuits()

			charger.unplugged = tc.unplugged
			meter.err = backoff.Permanent(errors.New("offline"))
			for range 6 {
				site.update(lp)
			}

			assert.Equal(t, tc.enabled, charger.enabled, "enabled during outage")
			assert.Equal(t, int64(16), charger.current, "current unchanged")

			meter.err = nil
			for range 6 {
				site.update(lp)
			}

			if tc.mode == api.ModeNow && !tc.unplugged {
				assert.True(t, charger.enabled, "enabled after outage")
			}
		})
	}
}

// changed current limits apply during the outage
func TestGridMeterOutageCurrentLimits(t *testing.T) {
	charger := new(drawingCharger)

	lp := meterlessLoadpoint(charger, nil, api.StatusC, 0)
	lp.chargeMeter = newChargeMeter(charger)
	lp.chargeRater, lp.chargeTimer = &Null{}, &Null{}
	lp.phases, lp.phasesConfigured = 3, 3
	lp.mode = api.ModeNow
	attachListeners(t, lp)

	charger.enabled, charger.current = true, 12
	lp.enabled, lp.offeredCurrent = true, 12

	for _, tc := range []struct {
		minCurrent, maxCurrent float64
		expected               int64
	}{
		{6, 16, 12},  // kept
		{6, 10, 10},  // max current lowered
		{6, 16, 10},  // max current raised
		{11, 16, 11}, // min current raised
	} {
		lp.minCurrent, lp.maxCurrent = tc.minCurrent, tc.maxCurrent
		lp.Update(nil, 0, nil, nil, false, false, EnergyShares{}, nil, nil, nil)

		assert.True(t, charger.enabled)
		assert.Equal(t, tc.expected, charger.current)
	}
}

type welcomeCharger struct {
	*drawingCharger
}

func (c *welcomeCharger) Features() []api.Feature {
	return []api.Feature{api.WelcomeCharge}
}

// some vehicles do not charge later without the welcome charge
func TestGridMeterOutageWelcomeCharge(t *testing.T) {
	setup := func() (*drawingCharger, func(sitePower *float64)) {
		charger := &drawingCharger{unplugged: true}
		clock := clock.NewMock()

		lp := meterlessLoadpoint(&welcomeCharger{charger}, nil, api.StatusNone, 0)
		lp.clock = clock
		lp.chargeMeter = newChargeMeter(charger)
		lp.chargeRater, lp.chargeTimer = &Null{}, &Null{}
		lp.phases, lp.phasesConfigured = 3, 3
		lp.mode = api.ModeOff
		attachListeners(t, lp)

		return charger, func(sitePower *float64) {
			clock.Add(20 * time.Second)
			lp.Update(sitePower, 0, nil, nil, false, false, EnergyShares{}, nil, nil, nil)
		}
	}

	t.Run("running", func(t *testing.T) {
		charger, update := setup()
		update(new(0.0))
		assert.False(t, charger.enabled)

		charger.unplugged = false
		update(new(0.0))
		assert.True(t, charger.enabled, "started")

		update(nil)
		assert.True(t, charger.enabled, "kept during outage")
		assert.Equal(t, int64(6), charger.current)

		for range 3 {
			update(nil)
		}
		assert.False(t, charger.enabled, "stopped after its duration")
	})

	t.Run("connected during outage", func(t *testing.T) {
		charger, update := setup()
		update(new(0.0))

		charger.unplugged = false
		for range 10 {
			update(nil)
			assert.False(t, charger.enabled, "not started during outage")
		}

		update(new(0.0))
		assert.True(t, charger.enabled, "started after outage")
		assert.Equal(t, int64(6), charger.current)

		for range 4 {
			update(new(0.0))
		}
		assert.False(t, charger.enabled, "stopped after its duration")
	})
}
