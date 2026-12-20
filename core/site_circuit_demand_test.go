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

// TestSiteBatteryChargeFlexibleShedsFirst verifies that grid charging continues while a flexible loadpoint
// can free the headroom a higher ranked load waits for
func TestSiteBatteryChargeFlexibleShedsFirst(t *testing.T) {
	ctrl := gomock.NewController(t)

	c, err := circuit.New(util.NewLogger("circuit"), "main", 0, 10000, implement.Meter(func() (float64, error) {
		return 10000, nil
	}), 0)
	require.NoError(t, err)
	require.NoError(t, c.Update(nil))

	batCon := batteryControllerMock(ctrl)
	batCon.EXPECT().SetBatteryMode(gomock.Any()).Return(nil).AnyTimes()

	site := &Site{
		log:         util.NewLogger("site"),
		circuit:     c,
		batteryMode: api.BatteryCharge,
		loadpoints:  []*Loadpoint{{log: util.NewLogger("lp"), circuit: c, mode: api.ModeSmart, chargePower: 5000}},
		batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{}, api.Meter(&struct {
			api.Meter
			api.BatteryController
			api.BatteryPowerLimiter
		}{BatteryController: batCon, BatteryPowerLimiter: &mockBatteryPowerLimiter{charge: 5000}}))},
	}

	c.SetDemand("fixed", rankFixed, api.CircuitDemand{Want: 3000, Denied: 3000}, api.CircuitDemand{})
	site.updateBatteryMode(true, false, api.Rate{})
	assert.Equal(t, api.BatteryCharge, site.GetBatteryMode(), "flexible loadpoint can shed 3 kW")

	c.SetDemand("fixed", rankFixed, api.CircuitDemand{Want: 6000, Denied: 6000}, api.CircuitDemand{})
	site.updateBatteryMode(true, false, api.Rate{})
	assert.Equal(t, api.BatteryHoldDischarge, site.GetBatteryMode(), "flexible loadpoint cannot shed 6 kW")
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
		{"flexible loadpoints", [3]api.ChargeMode{api.ModeSmart, api.ModeSmart, api.ModeSmart}, [3]bool{true, false, false}, true},
		{"now mode keeps charging", [3]api.ChargeMode{api.ModeNow, api.ModeSmart, api.ModeSmart}, [3]bool{false, true, false}, true},
		{"all now mode, no charging", [3]api.ChargeMode{api.ModeNow, api.ModeNow, api.ModeNow}, [3]bool{false, false, false}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			var (
				lps    []*Loadpoint
				meters []*wrapper.ChargeMeter
				site   *Site
			)

			meter := implement.Meter(func() (float64, error) {
				var power float64
				for _, m := range meters {
					p, _ := m.CurrentPower()
					power += p
				}
				if site.GetBatteryMode() == api.BatteryCharge {
					power += batteryPower
				}
				return power, nil
			})

			c, err := circuit.New(util.NewLogger("circuit"), "main", 0, maxPower, meter, 0)
			require.NoError(t, err)

			for i := range 3 {
				chg := api.NewMockCharger(ctrl)
				chg.EXPECT().MaxCurrent(gomock.Any()).Return(nil).AnyTimes()
				chg.EXPECT().Enable(gomock.Any()).Return(nil).AnyTimes()

				m := new(wrapper.ChargeMeter)
				m.SetPower(16 * 3 * 230)
				meters = append(meters, m)

				lps = append(lps, &Loadpoint{
					log:            util.NewLogger("lp"),
					bus:            evbus.New(),
					clock:          clock.New(),
					charger:        chg,
					chargeMeter:    newChargeMeter(m),
					circuit:        c,
					wakeUpTimer:    NewTimer(),
					status:         api.StatusC,
					mode:           tc.modes[i],
					offeredCurrent: 16,
					enabled:        true,
					minCurrent:     6,
					maxCurrent:     16,
					phases:         3,
				})
			}

			batCon := batteryControllerMock(ctrl)
			batCon.EXPECT().SetBatteryMode(gomock.Any()).Return(nil).AnyTimes()

			site = &Site{
				log:        util.NewLogger("site"),
				circuit:    c,
				loadpoints: lps,
				batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{}, api.Meter(&struct {
					api.Meter
					api.BatteryController
					api.BatteryPowerLimiter
				}{BatteryController: batCon, BatteryPowerLimiter: &mockBatteryPowerLimiter{charge: batteryPower}}))},
			}

			// one loadpoint per cycle, in the order site.update does
			for i := range cycles {
				for _, lp := range lps {
					lp.UpdateChargePowerAndCurrents()
				}
				require.NoError(t, c.Update(site.loadpointsAsCircuitDevices()))

				if site.updateBatteryMode(true, false, api.Rate{}) {
					continue
				}

				lp := lps[i%len(lps)]
				require.NoError(t, lp.setLimit(16))

				var power float64
				if lp.enabled {
					power = lp.offeredCurrent * 3 * 230
				}
				meters[i%len(lps)].SetPower(power)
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
