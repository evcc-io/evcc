package core

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/circuit"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// faultyCharger draws what it offers on its phases, single functions can fail
type faultyCharger struct {
	drawingCharger
	phases                                                int
	dimmed                                                bool
	statusErr, enabledErr, currentErr, phaseErr, powerErr error
	dimmedErr, dimErr                                     error
}

func (c *faultyCharger) Status() (api.ChargeStatus, error) {
	status, _ := c.drawingCharger.Status()
	return status, c.statusErr
}

func (c *faultyCharger) Enabled() (bool, error)          { return c.enabled, c.enabledErr }
func (c *faultyCharger) GetMaxCurrent() (float64, error) { return float64(c.current), c.currentErr }
func (c *faultyCharger) GetPhases() (int, error)         { return c.phases, nil }
func (c *faultyCharger) Dimmed() (bool, error)           { return c.dimmed, c.dimmedErr }
func (c *faultyCharger) DimPower() float64               { return 0 }

func (c *faultyCharger) Enable(enable bool) error {
	c.dimmed = false // as with SG Ready
	return c.drawingCharger.Enable(enable)
}

func (c *faultyCharger) Dim(dim bool, _ float64) error {
	if c.dimErr == nil {
		c.dimmed = dim
	}
	return c.dimErr
}

func (c *faultyCharger) Phases1p3p(phases int) error {
	if c.phaseErr == nil {
		c.phases = phases
	}
	return c.phaseErr
}

func (c *faultyCharger) CurrentPower() (float64, error) {
	return float64(c.phases) * 230 * c.draw(), c.powerErr
}

func (c *faultyCharger) Currents() (float64, float64, float64, error) {
	if c.phases == 1 {
		return c.draw(), 0, 0, c.powerErr
	}
	return c.draw(), c.draw(), c.draw(), c.powerErr
}

// homeMeter measures the charger and the home load per phase
type homeMeter struct {
	*faultyCharger
	home float64
}

func (m *homeMeter) CurrentPower() (float64, error) {
	power, _ := m.faultyCharger.CurrentPower()
	return power + 690*m.home, nil
}

func (m *homeMeter) Currents() (float64, float64, float64, error) {
	i1, i2, i3, _ := m.faultyCharger.Currents()
	return i1 + m.home, i2 + m.home, i3 + m.home, nil
}

// a charger that partly fails must still follow the circuit limits and mode off
func TestPartlyFailingCharger(t *testing.T) {
	fail := backoff.Permanent(errors.New("failure"))

	for _, tc := range []struct {
		name   string
		phases int     // configured
		home   float64 // current, limit is 32A
		dim    bool
		inject func(*faultyCharger, *Loadpoint)
	}{
		{"healthy", 3, 22, false, func(*faultyCharger, *Loadpoint) {}},
		{"status", 3, 22, false, func(c *faultyCharger, _ *Loadpoint) { c.statusErr = fail }},
		{"enabled", 3, 22, false, func(c *faultyCharger, _ *Loadpoint) { c.enabledErr = fail }},
		{"enabled since restart", 3, 22, false, func(c *faultyCharger, lp *Loadpoint) {
			c.enabledErr = fail
			lp.enabled, lp.offeredCurrent = false, 0
		}},
		{"max current", 3, 22, false, func(c *faultyCharger, _ *Loadpoint) { c.currentErr = fail }},
		{"charge meter", 3, 22, false, func(c *faultyCharger, _ *Loadpoint) { c.powerErr = fail }},
		{"dimmed", 3, 22, false, func(c *faultyCharger, _ *Loadpoint) { c.dimmedErr = fail }},
		{"dim", 3, 22, true, func(c *faultyCharger, _ *Loadpoint) { c.dimErr = fail }},
		{"release dim", 3, 22, false, func(c *faultyCharger, _ *Loadpoint) { c.dimmed, c.dimErr = true, fail }},
		{"switch to 1p", 3, 22, false, func(c *faultyCharger, lp *Loadpoint) {
			c.phaseErr = fail
			require.NoError(t, lp.SetPhasesConfigured(1))
		}},
		// 5A are left, less than 3p min current
		{"scale down", 0, 27, false, func(c *faultyCharger, _ *Loadpoint) { c.phaseErr = fail }},
	} {
		for _, limit := range []string{"current", "power", "off"} {
			t.Run(tc.name+"/"+limit, func(t *testing.T) {
				charger := &faultyCharger{phases: 3}
				charger.enabled, charger.current = true, 16
				meter := &homeMeter{faultyCharger: charger}

				maxCurrent, maxPower := 32.0, 0.0
				if limit == "power" {
					maxCurrent, maxPower = 0, 32*690
				}
				c, err := circuit.New(util.NewLogger("circuit"), "main", maxCurrent, maxPower, meter, time.Minute)
				require.NoError(t, err)

				clck := clock.NewMock()
				clck.Set(time.Now())

				lp := meterlessLoadpoint(charger, c, api.StatusC, 0)
				lp.clock = clck
				lp.chargeMeter = newChargeMeter(charger)
				lp.chargeRater, lp.chargeTimer = &Null{}, &Null{}
				lp.phases, lp.phasesConfigured = 3, tc.phases
				lp.mode = api.ModeNow
				attachListeners(t, lp)

				var dim dimState
				cycle := func(n int) {
					for range n {
						clck.Add(30 * time.Second)
						siteCycle(t, c, lp)
						lp.Update(new(0.0), 0, nil, nil, false, false, 0, nil, nil, &dim)
					}
				}
				cycle(6)
				require.Equal(t, 16.0, lp.offeredCurrent)

				tc.inject(charger, lp)
				dim.active = tc.dim

				if limit == "off" {
					lp.SetMode(api.ModeOff)
					cycle(10)
					assert.False(t, charger.enabled)
					return
				}

				meter.home = tc.home
				cycle(10)
				for range 10 {
					cycle(1)
					power, _ := meter.CurrentPower()
					current, _, _, _ := meter.Currents()
					assert.LessOrEqual(t, current, 32.0)
					assert.LessOrEqual(t, power, 32*690.0)
				}
				assert.Equal(t, lp.GetChargePower(), lp.UpdateChargePowerAndCurrents())
			})
		}
	}
}

// failures without exceeded limits must neither stop a running charge nor cancel a dim
func TestPartlyFailingChargerKeepsState(t *testing.T) {
	charger := &faultyCharger{phases: 3, statusErr: api.ErrTimeout}
	charger.enabled, charger.current = true, 16

	lp := meterlessLoadpoint(charger, nil, api.StatusNone, 0) // status is unknown after a restart
	lp.chargeMeter = newChargeMeter(charger)
	lp.chargeRater, lp.chargeTimer = &Null{}, &Null{}
	lp.phases, lp.phasesConfigured = 3, 3
	lp.mode = api.ModeNow
	attachListeners(t, lp)

	update := func(dim *dimState) { lp.Update(new(0.0), 0, nil, nil, false, false, 0, nil, nil, dim) }

	update(nil)
	assert.True(t, charger.enabled)

	update(&dimState{active: true})
	require.True(t, charger.dimmed)

	charger.dimmedErr = api.ErrTimeout
	lp.mode = api.ModeOff
	update(&dimState{active: true})
	assert.True(t, charger.dimmed)
}

// heatpump draws power in normal operation, i.e. while disabled
type heatpump struct {
	faultyCharger
	commands int
}

func (c *heatpump) Features() []api.Feature        { return []api.Feature{api.Continuous} }
func (c *heatpump) CurrentPower() (float64, error) { return 1500, nil }

func (c *heatpump) Enable(enable bool) error {
	c.commands++
	return c.faultyCharger.Enable(enable)
}

func (c *heatpump) MaxCurrent(current int64) error {
	c.commands++
	return c.faultyCharger.MaxCurrent(current)
}

// failures must not take over a heat pump in normal operation
func TestPartlyFailingHeatpumpKeepsNormalOperation(t *testing.T) {
	fail := errors.New("failure")

	for _, tc := range []struct {
		name      string
		sitePower *float64
		dim       bool
		inject    func(*heatpump)
	}{
		{"grid meter", nil, false, func(*heatpump) {}},
		{"status", new(0.0), false, func(c *heatpump) { c.statusErr = fail }},
		{"enabled", new(0.0), false, func(c *heatpump) { c.enabledErr = fail }},
		{"dim", new(0.0), true, func(c *heatpump) { c.dimErr = api.ErrNotAvailable }},
		{"dimmed", new(0.0), true, func(c *heatpump) { c.dimmed, c.dimmedErr, c.enabledErr = true, fail, fail }},
	} {
		for _, restart := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/restart %t", tc.name, restart), func(t *testing.T) {
				charger := new(heatpump)
				if restart {
					tc.inject(charger)
				}

				lp := meterlessLoadpoint(charger, nil, api.StatusNone, 0)
				lp.enabled = false
				lp.chargeMeter = newChargeMeter(charger)
				lp.chargeRater, lp.chargeTimer = &Null{}, &Null{}
				lp.mode = api.ModeOff
				attachListeners(t, lp)

				if !restart {
					lp.Update(new(0.0), 0, nil, nil, false, false, 0, nil, nil, &dimState{})
					charger.commands = 0
					tc.inject(charger)
				}

				for _, mode := range []api.ChargeMode{api.ModeOff, api.ModeSmart} {
					lp.SetMode(mode)
					lp.UpdateChargePowerAndCurrents()
					lp.Update(tc.sitePower, 0, nil, nil, false, false, 0, nil, nil, &dimState{active: tc.dim})
				}
				assert.Zero(t, charger.commands)
			})
		}
	}
}

// standbyCharger draws some power while disabled
type standbyCharger struct {
	faultyCharger
	commands int
}

func (c *standbyCharger) CurrentPower() (float64, error) { return 15, nil }

func (c *standbyCharger) MaxCurrent(current int64) error {
	c.commands++
	return c.faultyCharger.MaxCurrent(current)
}

// standby power must not be taken for charging
func TestStandbyPowerKeepsChargerDisabled(t *testing.T) {
	charger := new(standbyCharger)
	lp := meterlessLoadpoint(charger, nil, api.StatusB, 0)
	lp.chargeMeter = newChargeMeter(charger)
	lp.chargeRater, lp.chargeTimer = &Null{}, &Null{}
	lp.mode = api.ModeNow
	attachListeners(t, lp)

	lp.UpdateChargePowerAndCurrents()
	lp.Update(nil, 0, nil, nil, false, false, 0, nil, nil, nil)
	assert.Zero(t, charger.commands)
	assert.False(t, lp.enabled)
}

// once the limit is lifted, the device is controlled even if its release fails
func TestControlResumesWithoutDimRelease(t *testing.T) {
	for _, tc := range []struct {
		name   string
		inject func(*faultyCharger)
	}{
		{"release fails", func(c *faultyCharger) { c.dimErr = errors.New("failure") }},
		{"state unreadable", func(c *faultyCharger) { c.dimmedErr = errors.New("failure") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			charger := &faultyCharger{phases: 3}
			lp := meterlessLoadpoint(charger, nil, api.StatusB, 0)
			lp.chargeRater, lp.chargeTimer = &Null{}, &Null{}
			lp.phases, lp.phasesConfigured = 3, 3
			lp.mode = api.ModeNow
			attachListeners(t, lp)

			update := func(dim bool) {
				lp.Update(new(0.0), 0, nil, nil, false, false, 0, nil, nil, &dimState{active: dim})
			}

			update(true)
			require.True(t, charger.dimmed)
			require.False(t, charger.enabled)

			tc.inject(charger)
			update(false)
			assert.True(t, charger.enabled)
			assert.Equal(t, int64(16), charger.current)

			// enabling has cleared the dim on the device
			charger.dimmedErr, charger.dimErr = nil, nil
			uiChan := make(chan util.Param, 1000)
			lp.uiChan = uiChan
			update(false)
			close(uiChan)

			var dimmed any
			for p := range uiChan {
				if p.Key == keys.Dimmed {
					dimmed = p.Val
				}
			}
			assert.Equal(t, false, dimmed)
		})
	}
}
