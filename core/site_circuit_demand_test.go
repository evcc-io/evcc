package core

import (
	"testing"

	evbus "github.com/asaskevich/EventBus"
	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/core/circuit"
	"github.com/evcc-io/evcc/core/wrapper"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

const demandLoadpointPower = 16 * 3 * 230.0

// demandSite returns a site with a battery that grid charges at batteryPower
func demandSite(ctrl *gomock.Controller, c api.Circuit, batteryPower float64, lps ...*Loadpoint) *Site {
	batCon := batteryControllerMock(ctrl)
	batCon.EXPECT().SetBatteryMode(gomock.Any()).Return(nil).AnyTimes()

	return &Site{
		log:        util.NewLogger("site"),
		circuit:    c,
		loadpoints: lps,
		batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{}, api.Meter(&struct {
			api.Meter
			api.BatteryController
			api.BatteryPowerLimiter
		}{BatteryController: batCon, BatteryPowerLimiter: &mockBatteryPowerLimiter{charge: batteryPower}}))},
	}
}

// demandLoadpoint returns a three-phase loadpoint and its charge meter, charging at 16A or waiting for headroom
func demandLoadpoint(ctrl *gomock.Controller, c api.Circuit, mode api.ChargeMode, charging bool) (*Loadpoint, *wrapper.ChargeMeter) {
	chg := api.NewMockCharger(ctrl)
	chg.EXPECT().MaxCurrent(gomock.Any()).Return(nil).AnyTimes()
	chg.EXPECT().Enable(gomock.Any()).Return(nil).AnyTimes()

	m := new(wrapper.ChargeMeter)
	lp := &Loadpoint{
		log:         util.NewLogger("lp"),
		bus:         evbus.New(),
		clock:       clock.New(),
		charger:     chg,
		chargeMeter: newChargeMeter(m),
		circuit:     c,
		wakeUpTimer: NewTimer(),
		status:      api.StatusB,
		mode:        mode,
		minCurrent:  6,
		maxCurrent:  16,
		phases:      3,
	}
	if charging {
		m.SetPower(demandLoadpointPower)
		lp.status, lp.enabled, lp.offeredCurrent = api.StatusC, true, 16
	}

	return lp, m
}

// demandCycle runs one site cycle in the order site.update does: measure, update the circuit and the battery mode,
// then one loadpoint, which draws its offer at once. It reports whether grid charging started.
func demandCycle(t *testing.T, site *Site, cycle int, meters []*wrapper.ChargeMeter, batteryPower float64) bool {
	t.Helper()

	for _, lp := range site.loadpoints {
		lp.UpdateChargePowerAndCurrents()
	}
	require.NoError(t, site.circuit.Update(site.loadpointsAsCircuitDevices()))

	site.battery.Power = batteryPower
	if site.updateBatteryMode(true, false, api.Rate{}) {
		return true
	}

	i := cycle % len(site.loadpoints)
	lp := site.loadpoints[i]
	require.NoError(t, lp.setLimit(16))

	var power float64
	if lp.enabled {
		power = lp.offeredCurrent * 3 * 230
	}
	meters[i].SetPower(power)

	return false
}

// waitingLoad is a higher ranked load that draws nothing yet
type waitingLoad struct{ api.CircuitLoad }

func (*waitingLoad) GetChargePower() float64 { return 0 }

// TestSiteBatteryChargeFlexibleShedsFirst verifies that grid charging continues while a flexible loadpoint
// can free the headroom a higher ranked load waits for
func TestSiteBatteryChargeFlexibleShedsFirst(t *testing.T) {
	ctrl := gomock.NewController(t)

	c, err := circuit.New(util.NewLogger("circuit"), "main", 0, 10000, implement.Meter(func() (float64, error) {
		return 10000, nil
	}), 0)
	require.NoError(t, err)
	require.NoError(t, c.Update(nil))

	lp := &Loadpoint{log: util.NewLogger("lp"), circuit: c, mode: api.ModeSmart, chargePower: 5000}
	c.SetDemand(lp, api.CircuitDemand{Phases: 3})

	site := demandSite(ctrl, c, 5000, lp)
	site.batteryMode = api.BatteryCharge
	site.battery.Power = -5000

	fixed := new(waitingLoad)
	c.SetDemand(fixed, api.CircuitDemand{Rank: rankFixed, Phases: 3, Request: 3000})
	site.updateBatteryMode(true, false, api.Rate{})
	assert.Equal(t, api.BatteryCharge, site.GetBatteryMode(), "flexible loadpoint can shed 3 kW")

	c.SetDemand(fixed, api.CircuitDemand{Rank: rankFixed, Phases: 3, Request: 6000})
	site.updateBatteryMode(true, false, api.Rate{})
	assert.Equal(t, api.BatteryHoldDischarge, site.GetBatteryMode(), "flexible loadpoint cannot shed 6 kW")
}

// TestSiteBatteryChargePartialShed verifies that grid charging starts behind a flexible loadpoint
// that frees the missing headroom by reducing its current, without pausing
func TestSiteBatteryChargePartialShed(t *testing.T) {
	const (
		maxPower     = 16000.0
		batteryPower = 10000.0
	)

	ctrl := gomock.NewController(t)

	var (
		site *Site
		m    *wrapper.ChargeMeter
	)

	// battery power, negative when charging: the battery draws its charge power at once
	battery := func() float64 {
		if site.GetBatteryMode() == api.BatteryCharge {
			return -batteryPower
		}
		return 0
	}

	c, err := circuit.New(util.NewLogger("circuit"), "main", 0, maxPower, implement.Meter(func() (float64, error) {
		p, _ := m.CurrentPower()
		return p - battery(), nil
	}), 0)
	require.NoError(t, err)

	lp, m := demandLoadpoint(ctrl, c, api.ModeSmart, true)
	site = demandSite(ctrl, c, batteryPower, lp)

	for cycle := range 8 {
		demandCycle(t, site, cycle, []*wrapper.ChargeMeter{m}, battery())
		require.LessOrEqual(t, c.GetChargePower(), maxPower, "cycle %d", cycle)
	}

	assert.Equal(t, api.BatteryCharge, site.GetBatteryMode())
	assert.True(t, lp.enabled, "loadpoint keeps charging")
	assert.Equal(t, 8.0, lp.offeredCurrent, "at reduced current")
}

// TestSiteBatteryChargeRampUp verifies that a waiting flexible loadpoint does not take the headroom
// of a battery that started grid charging but does not draw its power yet
func TestSiteBatteryChargeRampUp(t *testing.T) {
	const (
		maxPower     = 22500.0
		batteryPower = 10000.0
		ramp         = 3 // cycles until the battery draws its power
	)

	ctrl := gomock.NewController(t)

	var (
		site    *Site
		meters  []*wrapper.ChargeMeter
		started = -1 // cycle grid charging started
		cycle   int
	)

	// battery power, negative when charging
	battery := func() float64 {
		if site.GetBatteryMode() == api.BatteryCharge && cycle-started >= ramp {
			return -batteryPower
		}
		return 0
	}

	c, err := circuit.New(util.NewLogger("circuit"), "main", 0, maxPower, implement.Meter(func() (float64, error) {
		power := -battery()
		for _, m := range meters {
			p, _ := m.CurrentPower()
			power += p
		}
		return power, nil
	}), 0)
	require.NoError(t, err)

	charging, m1 := demandLoadpoint(ctrl, c, api.ModeSmart, true)
	waiting, m2 := demandLoadpoint(ctrl, c, api.ModeSmart, false)
	meters = []*wrapper.ChargeMeter{m1, m2}

	site = demandSite(ctrl, c, batteryPower, charging, waiting)

	for cycle = range 12 {
		if demandCycle(t, site, cycle, meters, battery()) {
			started = cycle
		}
		require.LessOrEqual(t, c.GetChargePower(), maxPower, "cycle %d", cycle)
	}

	assert.Equal(t, api.BatteryCharge, site.GetBatteryMode())
	assert.True(t, charging.enabled, "charging loadpoint keeps charging")
	assert.False(t, waiting.enabled, "waiting loadpoint keeps waiting")
}

// TestSiteBatteryChargeCircuitDemand simulates three 11 kW loadpoints and a 10 kW battery on a 34.5 kW circuit:
// grid charging reserves its headroom, only flexible loadpoints pause for it, one at a time until it fits
func TestSiteBatteryChargeCircuitDemand(t *testing.T) {
	const (
		maxPower     = 34500.0
		batteryPower = 10000.0
		cycles       = 10
	)

	for _, tc := range []struct {
		name     string
		modes    [3]api.ChargeMode
		paused   [3]bool // expected after the cycles
		charging bool    // battery expected to grid charge
	}{
		{"flexible loadpoints", [3]api.ChargeMode{api.ModeSmart, api.ModeSmart, api.ModeSmart}, [3]bool{false, true, false}, true},
		{"now mode keeps charging", [3]api.ChargeMode{api.ModeNow, api.ModeSmart, api.ModeSmart}, [3]bool{false, false, true}, true},
		{"all now mode, no charging", [3]api.ChargeMode{api.ModeNow, api.ModeNow, api.ModeNow}, [3]bool{false, false, false}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			var (
				lps    []*Loadpoint
				meters []*wrapper.ChargeMeter
				site   *Site
			)

			// battery power, negative when charging: the battery draws its charge power at once
			battery := func() float64 {
				if site.GetBatteryMode() == api.BatteryCharge {
					return -batteryPower
				}
				return 0
			}

			c, err := circuit.New(util.NewLogger("circuit"), "main", 0, maxPower, implement.Meter(func() (float64, error) {
				power := -battery()
				for _, m := range meters {
					p, _ := m.CurrentPower()
					power += p
				}
				return power, nil
			}), 0)
			require.NoError(t, err)

			for _, mode := range tc.modes {
				lp, m := demandLoadpoint(ctrl, c, mode, true)
				lps = append(lps, lp)
				meters = append(meters, m)
			}

			site = demandSite(ctrl, c, batteryPower, lps...)

			for i := range cycles {
				demandCycle(t, site, i, meters, battery())
			}

			for i, lp := range lps {
				assert.Equal(t, tc.paused[i], !lp.enabled, "lp %d paused", i)
			}

			assert.Equal(t, tc.charging, site.GetBatteryMode() == api.BatteryCharge, "battery charging")

			// the running loads fit the circuit
			require.NoError(t, c.Update(site.loadpointsAsCircuitDevices()))
			assert.LessOrEqual(t, c.GetChargePower(), maxPower)
		})
	}
}

// TestSiteBatteryChargeReservesWhatShedFrees verifies that the battery reserves headroom only if the flexible
// loadpoints can free it, and stops for a higher ranked load they cannot serve
func TestSiteBatteryChargeReservesWhatShedFrees(t *testing.T) {
	ctrl := gomock.NewController(t)

	// 3 kW house, 4 kW flexible loadpoint
	c, err := circuit.New(util.NewLogger("circuit"), "main", 0, 11000, implement.Meter(func() (float64, error) {
		return 7000, nil
	}), 0)
	require.NoError(t, err)
	require.NoError(t, c.Update(nil))

	lp := &Loadpoint{log: util.NewLogger("lp"), clock: clock.New(), circuit: c, mode: api.ModeSmart, chargePower: 4000}
	c.SetDemand(lp, api.CircuitDemand{Phases: 3})

	site := demandSite(ctrl, c, 10000, lp)
	site.updateBatteryMode(true, false, api.Rate{})
	reserved, _ := c.Reserved(rankFlexible)
	assert.Equal(t, api.BatteryHoldDischarge, site.GetBatteryMode())
	assert.Zero(t, reserved, "shedding 4 kW cannot start 10 kW")

	site = demandSite(ctrl, c, 6000, lp)
	site.updateBatteryMode(true, false, api.Rate{})
	reserved, _ = c.Reserved(rankFlexible)
	assert.Equal(t, api.BatteryHoldDischarge, site.GetBatteryMode())
	assert.Equal(t, 6000.0, reserved, "shedding 4 kW starts 6 kW")

	// charging at 6 kW, a fixed loadpoint misses more than the flexible one frees
	site.batteryMode = api.BatteryCharge
	site.battery.Power = -6000
	c.SetDemand(new(waitingLoad), api.CircuitDemand{Rank: rankFixed, Phases: 3, Request: 9000})
	site.updateBatteryMode(true, false, api.Rate{})
	assert.Equal(t, api.BatteryHoldDischarge, site.GetBatteryMode())
}
