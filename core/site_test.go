package core

import (
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// TestSitePowerPriorityAdjustment verifies that sitePower returns the adjustment
// applied for battery priority below prioritySoc, such that adding it back yields
// the unadjusted site power for loadpoints with battery boost active (#30541)
func TestSitePowerPriorityAdjustment(t *testing.T) {
	const prioritySoc = 50

	for _, tc := range []struct {
		name                        string
		soc, power, excessDC        float64 // battery
		expSitePower, expAdjustment float64
		expReconstructed            float64 // sitePower + adjustment: the unadjusted site power a boost loadpoint sees
	}{
		// battery priority does not apply: no adjustment
		{"charging above prioritySoc", 80, -2000, 0, -2000, 0, -2000},
		// battery charge power hidden and residual power forced to 100W:
		// adding the adjustment back restores the unadjusted -2000W
		{"charging below prioritySoc", 30, -2000, 0, 100, -2100, -2000},
		// battery not charging: only the forced residual power applies
		{"discharging below prioritySoc", 30, 500, 0, 600, -100, 500},
		// excess DC power can only reach the battery, never the (AC) vehicle, so it
		// must stay netted out of the reconstructed surplus: of 2000W charging with
		// 500W un-redirectable DC excess, only 1500W is available to a boost loadpoint
		{"charging below prioritySoc with excess DC", 30, -2000, 500, 100, -1600, -1500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			meter := api.NewMockMeter(ctrl)
			meter.EXPECT().CurrentPower().Return(tc.power, nil).AnyTimes()

			battery := api.NewMockBattery(ctrl)
			battery.EXPECT().Soc().Return(tc.soc, nil).AnyTimes()

			var bat api.Meter = &struct {
				api.Meter
				api.Battery
			}{
				Meter:   meter,
				Battery: battery,
			}

			site := &Site{
				log:           util.NewLogger("foo"),
				batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{}, bat)},
				prioritySoc:   prioritySoc,
			}
			state, _, err := site.updateMeters()
			require.NoError(t, err)
			state.excessDCPower = tc.excessDC

			res := site.sitePower(state, 0, 0)
			assert.Equal(t, tc.expSitePower, res.power, "sitePower")
			assert.Equal(t, tc.expAdjustment, res.priorityAdjustment, "priority adjustment")
			assert.Equal(t, tc.expReconstructed, res.power+res.priorityAdjustment, "reconstructed (unadjusted) site power")
		})
	}
}

// TestSitePowerBatteryStart verifies that charging may only start off the battery
// while the battery buffer is usable at all (#34225)
func TestSitePowerBatteryStart(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		bufferSoc, bufferStart float64
		soc                    float64
		expBuffered, expStart  bool
	}{
		{"buffer off, start at full", 100, 100, 100, false, false},
		{"buffer unset, start at full", 0, 100, 100, false, false},
		{"buffered, start at full", 95, 100, 100, true, true},
		{"buffered, below start", 95, 100, 98, true, false},
		{"below buffer", 95, 100, 90, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			meter := api.NewMockMeter(ctrl)
			meter.EXPECT().CurrentPower().Return(0.0, nil).AnyTimes()

			battery := api.NewMockBattery(ctrl)
			battery.EXPECT().Soc().Return(tc.soc, nil).AnyTimes()

			var bat api.Meter = &struct {
				api.Meter
				api.Battery
			}{
				Meter:   meter,
				Battery: battery,
			}

			site := &Site{
				log:            util.NewLogger("foo"),
				batteryMeters:  []config.Device[api.Meter]{config.NewStaticDevice(config.Named{}, bat)},
				bufferSoc:      tc.bufferSoc,
				bufferStartSoc: tc.bufferStart,
			}
			state, _, err := site.updateMeters()
			require.NoError(t, err)

			res := site.sitePower(state, 0, 0)
			assert.Equal(t, tc.expBuffered, res.batteryBuffered, "buffered")
			assert.Equal(t, tc.expStart, res.batteryStart, "start")
		})
	}
}

func TestCoveredShare(t *testing.T) {
	tc := []struct {
		title                                        string
		grid, pv, battery, home, lp                  float64
		coveredTotal, coveredHome, coveredLoadpoints float64
	}{
		{
			"half grid, half pv, covered home",
			1000, 1000, 0, 1000, 1000,
			0.5, 1, 0,
		},
		{
			"half grid, half pv, no home",
			1000, 1000, 0, 0, 2000,
			0.5, 1, 0.5,
		},
		{
			"half grid, half pv, no lp",
			2500, 2500, 0, 5000, 0,
			0.5, 0.5, 0,
		},
		{
			"full pv",
			0, 5000, 0, 1000, 4000,
			1, 1, 1,
		},
		{
			"full grid",
			5000, 0, 0, 1000, 4000,
			0, 0, 0,
		},
		{
			"half grid, half battery, covered home",
			1000, 0, 1000, 1000, 1000,
			0.5, 1, 0,
		},
		{
			"half grid, half battery, no home",
			1000, 0, 1000, 0, 2000,
			0.5, 1, 0.5,
		},
		{
			"half grid, half battery, no lp",
			1000, 0, 1000, 2000, 0,
			0.5, 0.5, 0,
		},
		{
			"full pv, pv export",
			-5000, 10000, 0, 1000, 4000,
			1, 1, 1,
		},
		{
			"full pv, pv export, no lp",
			-5000, 10000, 0, 5000, 0,
			1, 1, 1,
		},
		{
			"full pv, pv export, battery charge",
			-2500, 10000, -2500, 1000, 4000,
			1, 1, 1,
		},
		{
			"full grid, battery charge",
			3000, 0, -1000, 1000, 1000,
			0, 0, 0,
		},
		{
			"full grid, battery charge, no lp",
			2000, 0, -1000, 1000, 0,
			0, 0, 0,
		},
		{
			"half grid, half pv, battery charge, no lp",
			1000, 1000, -1000, 1000, 0,
			0.5, 1, 0,
		},
		{
			"half grid, half pv, battery charge, home, lp",
			1000, 1000, -1000, 500, 500,
			0.5, 1, 0,
		},
		{
			"pv ac limited, battery charge & grid import",
			1000, 3000, -1000, 1000, 2000,
			0.75, 1, 0.5,
		},
	}

	for _, tc := range tc {
		t.Log(tc.title)

		s := &Site{
			siteState: siteState{
				gridPower: tc.grid,
				pvPower:   tc.pv,
				battery: types.BatteryState{
					Power: tc.battery,
				},
			},
		}

		totalPower := tc.grid + tc.pv + max(0, tc.battery)
		covered := func(from, to float64) float64 {
			pv, battery := s.sourceShares(from, to)
			return pv + battery
		}
		coveredTotal := covered(0, totalPower)
		if coveredTotal != tc.coveredTotal {
			t.Errorf("coveredTotal wanted %.3f, got %.3f", tc.coveredTotal, coveredTotal)
		}
		coveredHome := covered(0, tc.home)
		if coveredHome != tc.coveredHome {
			t.Errorf("coveredHome wanted %.3f, got %.3f", tc.coveredHome, coveredHome)
		}
		coveredLoadpoints := covered(tc.home+max(0, -tc.battery), totalPower)
		if coveredLoadpoints != tc.coveredLoadpoints {
			t.Errorf("coveredLoadpoints wanted %.3f, got %.3f", tc.coveredLoadpoints, coveredLoadpoints)
		}
	}
}

func TestRequiredBatteryMode(t *testing.T) {
	tc := []struct {
		gridChargeActive    bool
		gridDischargeActive bool
		mode, res           api.BatteryMode
	}{
		{false, false, api.BatteryUnknown, api.BatteryUnknown}, // ignore
		{false, false, api.BatteryNormal, api.BatteryUnknown},  // ignore
		{false, false, api.BatteryHoldDischarge, api.BatteryNormal},
		{false, false, api.BatteryCharge, api.BatteryNormal},

		{true, false, api.BatteryUnknown, api.BatteryCharge},
		{true, false, api.BatteryNormal, api.BatteryCharge},
		{true, false, api.BatteryHoldDischarge, api.BatteryCharge},
		{true, false, api.BatteryCharge, api.BatteryUnknown}, // ignore

		// grid discharge (feed-in arbitrage)
		{false, true, api.BatteryUnknown, api.BatteryDischarge},
		{false, true, api.BatteryNormal, api.BatteryDischarge},
		{false, true, api.BatteryHoldDischarge, api.BatteryDischarge},
		{false, true, api.BatteryDischarge, api.BatteryUnknown}, // ignore
		{false, true, api.BatteryCharge, api.BatteryDischarge},

		// grid charge wins over grid discharge when both active
		{true, true, api.BatteryNormal, api.BatteryCharge},
	}

	{
		// no battery
		res := new(Site).requiredBatteryMode(true, false, api.Rate{})
		assert.Equal(t, api.BatteryUnknown, res, "expected %s, got %s", api.BatteryUnknown, res)
	}

	for _, tc := range tc {
		t.Logf("%+v", tc)

		s := &Site{
			log:           util.NewLogger("foo"),
			batteryMeters: []config.Device[api.Meter]{nil},
			batteryMode:   tc.mode,
		}

		res := s.requiredBatteryMode(tc.gridChargeActive, tc.gridDischargeActive, api.Rate{})
		assert.Equal(t, tc.res, res, "expected %s, got %s", tc.res, res)
	}
}

// nil instance marks a device disabled at runtime by a forced config update
func TestSiteSkipsDisabledDevices(t *testing.T) {
	ctrl := gomock.NewController(t)

	pv := api.NewMockMeter(ctrl)
	pv.EXPECT().CurrentPower().Return(2e3, nil)

	site := NewSite()
	site.log = util.NewLogger("foo")
	site.gridMeter = config.NewStaticDevice(config.Named{Name: "grid"}, api.Meter(nil))
	site.curtailers = []config.Device[api.Curtailer]{config.NewStaticDevice(config.Named{Name: "curtailer"}, api.Curtailer(nil))}

	mm := site.collectMeters("pv", []config.Device[api.Meter]{
		config.NewStaticDevice(config.Named{Name: "pv1"}, api.Meter(pv)),
		config.NewStaticDevice(config.Named{Name: "pv2"}, api.Meter(nil)),
	})
	require.Len(t, mm, 2)
	assert.Equal(t, 2e3, mm[0].Power)
	assert.Equal(t, types.Measurement{Name: "pv2"}, mm[1])

	_, err := site.updateGridMeter()
	assert.Error(t, err)
	assert.Empty(t, site.curtailables())
}
