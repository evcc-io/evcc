package core

import (
	"cmp"
	"errors"
	"testing"
	"time"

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
	enabled bool
	current int64
}

func (c *drawingCharger) Status() (api.ChargeStatus, error) {
	if c.enabled {
		return api.StatusC, nil
	}
	return api.StatusB, nil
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
	if !c.enabled {
		return 0
	}
	return float64(c.current) - 0.7
}

func (c *drawingCharger) CurrentPower() (float64, error) { return 3 * 230 * c.draw(), nil }

func (c *drawingCharger) Currents() (float64, float64, float64, error) {
	return c.draw(), c.draw(), c.draw(), nil
}

// homeMeter measures the charger and the home load
type homeMeter struct {
	*drawingCharger
	home float64 // A
	err  error
}

func (m *homeMeter) CurrentPower() (float64, error) { return 3 * 230 * (m.home + m.draw()), m.err }

func (m *homeMeter) Currents() (float64, float64, float64, error) {
	i := m.home + m.draw()
	return i, i, i, m.err
}

func TestGridMeterOutage(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, metrics.SetupSchema())

	home, err := metrics.NewCollector(metrics.Home, metrics.Home, "")
	require.NoError(t, err)

	for _, tc := range []struct {
		name     string
		mode     api.ChargeMode
		timeout  time.Duration
		home     float64 // A, added right before the outage
		expected int64   // A during the outage, 0 for disabled
	}{
		{"within limit", api.ModeNow, time.Hour, 0, 16},
		{"within limit, surplus unknown", api.ModeSmart, time.Hour, 0, 16},
		// 20A limit - 10A home
		{"full circuit", api.ModeNow, time.Hour, 4.7, 15},
		{"overload is reduced once", api.ModeNow, time.Hour, 10, 10},
		{"overload is reduced once, surplus unknown", api.ModeSmart, time.Hour, 10, 10},
		{"off", api.ModeOff, time.Hour, 0, 0},
		{"timed out", api.ModeNow, time.Nanosecond, 0, 0},
		{"timed out, surplus unknown", api.ModeSmart, time.Nanosecond, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			charger := new(drawingCharger)
			meter := &homeMeter{drawingCharger: charger, home: tc.home}

			c, err := circuit.New(util.NewLogger("circuit"), "main", 20, 0, meter, tc.timeout)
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

			meter.err = backoff.Permanent(errors.New("offline"))
			for range 6 {
				site.update(lp)
			}

			assert.Equal(t, tc.expected > 0, charger.enabled, "enabled during outage")
			if tc.expected > 0 {
				assert.Equal(t, tc.expected, charger.current, "current during outage")
			}

			meter.err = nil
			for range 6 {
				site.update(lp)
			}

			// fast charging uses the available headroom again
			if tc.mode == api.ModeNow {
				assert.True(t, charger.enabled, "enabled after outage")
				assert.Equal(t, cmp.Or(tc.expected, 16), charger.current, "current after outage")
			}
		})
	}
}
