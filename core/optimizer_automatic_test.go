package core

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	evbus "github.com/asaskevich/EventBus"
	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	coresettings "github.com/evcc-io/evcc/core/settings"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/messenger"
	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

// enableAutomatic puts the optimizer in control for the duration of the test
func enableAutomatic(t *testing.T) {
	t.Helper()

	for _, k := range []string{keys.Experimental, keys.Optimizer} {
		settings.SetBool(k, true)
	}
	settings.SetString(keys.OptimizerAutomatic, OptimizerAutomaticFull)

	t.Cleanup(func() {
		for _, k := range []string{keys.Experimental, keys.Optimizer} {
			settings.SetBool(k, false)
		}
		settings.SetString(keys.OptimizerAutomatic, OptimizerAutomaticOff)
	})
}

// TestAutomaticLevels verifies that the battery level controls the battery only
func TestAutomaticLevels(t *testing.T) {
	enableAutomatic(t)
	site := &Site{}

	for _, tc := range []struct {
		stored              string
		battery, loadpoints bool
	}{
		{OptimizerAutomaticOff, false, false},
		{OptimizerAutomaticBattery, true, false},
		{OptimizerAutomaticFull, true, true},
		{"true", true, true}, // boolean switch before the levels
		{"false", false, false},
	} {
		settings.SetString(keys.OptimizerAutomatic, tc.stored)
		assert.Equal(t, tc.battery, site.Automatic(), tc.stored)
		assert.Equal(t, tc.loadpoints, site.AutomaticLoadpoints(), tc.stored)
	}
}

func automaticLoadpoint(t *testing.T, ac api.AlwaysCharge, automatic bool) (*Loadpoint, *api.MockCharger, *gomock.Controller) {
	t.Helper()

	ctrl := gomock.NewController(t)
	charger := api.NewMockCharger(ctrl)

	lp := &Loadpoint{
		log:          util.NewLogger("foo"),
		bus:          evbus.New(),
		clock:        clock.NewMock(),
		charger:      charger,
		chargeMeter:  newChargeMeter(&Null{}),
		chargeRater:  &Null{},
		chargeTimer:  &Null{},
		wakeUpTimer:  NewTimer(),
		minCurrent:   minA,
		maxCurrent:   maxA,
		phases:       1,
		status:       api.StatusC,
		mode:         api.ModeSmart,
		alwaysCharge: ac,
	}

	// only vehicles with known capacity can be modelled by the optimizer
	lp.vehicle = modelledVehicle(ctrl)

	attachListeners(t, lp)

	// attachListeners assigns a real site
	lp.site = &mockSite{automatic: automatic}

	charger.EXPECT().Status().Return(api.StatusC, nil)
	charger.EXPECT().Enabled().Return(true, nil)

	return lp, charger, ctrl
}

// modelledVehicle returns a vehicle the optimizer can model as storage
func modelledVehicle(ctrl *gomock.Controller) api.Vehicle {
	v := api.NewMockVehicle(ctrl)
	v.EXPECT().Capacity().Return(50.0).AnyTimes()
	v.EXPECT().Phases().Return(0).AnyTimes()
	v.EXPECT().Features().Return(nil).AnyTimes()
	v.EXPECT().OnIdentified().Return(api.ActionConfig{}).AnyTimes()
	v.EXPECT().GetTitle().Return("").AnyTimes()
	v.EXPECT().Icon().Return("").AnyTimes()
	v.EXPECT().Identifiers().Return(nil).AnyTimes()
	v.EXPECT().Soc().Return(50.0, nil).AnyTimes()
	return v
}

func TestOptimizerGate(t *testing.T) {
	enableAutomatic(t)

	// the 1p test loadpoint tops out at 3680W
	full := types.Suggestion{Action: actionCharge, Charge: 3680, Grid: 1000}
	stop := types.Suggestion{Action: actionStop}

	tc := []struct {
		mode     api.ChargeMode
		ac       api.AlwaysCharge
		s        types.Suggestion
		buffered bool // battery above bufferSoc/bufferStartSoc, discharging into the vehicle
		expect   func(h *api.MockCharger)
	}{
		// optimizer starts and stops smart charging, replacing the price limits.
		// Stop hands over to the pv loop, which disables at once after a grid-fed slot
		{api.ModeSmart, api.AlwaysChargeOff, full, false, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(maxA)) }},
		{api.ModeSmart, api.AlwaysChargeOff, stop, false, func(h *api.MockCharger) { h.EXPECT().Enable(false) }},

		// the optimizer plans the battery, its buffer must not keep the vehicle charging (#34606)
		{api.ModeSmart, api.AlwaysChargeOff, stop, true, func(h *api.MockCharger) { h.EXPECT().Enable(false) }},

		// always charge keeps its minimum power when the optimizer stops
		{api.ModeSmart, api.AlwaysChargeOn, full, false, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(maxA)) }},
		{api.ModeSmart, api.AlwaysChargeOn, stop, false, nil}, // already at min current

		// a grid-fed power below the maximum is applied as current
		{api.ModeSmart, api.AlwaysChargeOff, types.Suggestion{Action: actionCharge, Charge: 2300, Grid: 1000}, false, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(10)) }},

		// off and fast remain the user's decision
		{api.ModeOff, api.AlwaysChargeOff, full, false, func(h *api.MockCharger) { h.EXPECT().Enable(false) }},
		{api.ModeNow, api.AlwaysChargeOff, stop, false, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(maxA)) }},
	}

	for _, tc := range tc {
		t.Log(tc)

		lp, charger, ctrl := automaticLoadpoint(t, tc.ac, true)
		lp.mode = tc.mode
		lp.clock.(*clock.Mock).Add(time.Hour) // elapsed must lie in the past
		lp.pvTimer = elapsed                  // previous grid-fed slot
		lp.setSuggestion(&tc.s)

		if tc.expect != nil {
			tc.expect(charger)
		}

		// grid import above min power, no measured surplus
		if tc.buffered {
			lp.Update(1972, 1737, nil, nil, true, true, 0, nil, nil, nil)
		} else {
			lp.Update(2000, 0, nil, nil, false, false, 0, nil, nil, nil)
		}

		ctrl.Finish()
	}
}

// TestOptimizerSurplusRegime covers a charge power matched to the forecast surplus:
// control falls through to the pv loop and its enable/disable timer keeps running
// instead of being elapsed on every cycle
func TestOptimizerSurplusRegime(t *testing.T) {
	enableAutomatic(t)

	lp, charger, ctrl := automaticLoadpoint(t, api.AlwaysChargeOff, true)
	lp.Disable.Delay = time.Minute
	lp.offeredCurrent = maxA

	// a previous grid-fed slot left the pv timer elapsed
	lp.pvTimer = elapsed

	lp.setSuggestion(&types.Suggestion{Action: actionCharge, Charge: 2300})

	// surplus dip: the loadpoint steps down to min current while the disable
	// timer runs instead of disabling right away
	charger.EXPECT().MaxCurrent(int64(minA))
	lp.Update(4000, 0, nil, nil, false, false, 0, nil, nil, nil)

	assert.False(t, lp.pvTimer.Equal(elapsed), "pv timer must not stay elapsed")
	assert.False(t, lp.pvTimer.IsZero(), "pv disable timer must be running")

	ctrl.Finish()
}

func TestOptimizerSurplusShare(t *testing.T) {
	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.minCurrent, lp.maxCurrent, lp.phases = minA, maxA, 1

	minP, maxP := lp.EffectiveMinPower(), lp.EffectiveMaxPower()

	for _, tc := range []struct {
		name  string
		s     types.Suggestion
		share float64
	}{
		{"stop", types.Suggestion{Action: "stop"}, 0},
		{"covered", types.Suggestion{Action: actionCharge, Charge: minP, Grid: 20}, 1},
		{"full with export", types.Suggestion{Action: actionCharge, Charge: maxP, Grid: -500}, 1},
		{"partial", types.Suggestion{Action: actionCharge, Charge: minP, Grid: minP / 2}, partialSurplusMargin / 2},
		{"min power with export", types.Suggestion{Action: actionCharge, Charge: minP, Grid: -500}, 0},
		{"fully grid fed", types.Suggestion{Action: actionCharge, Charge: minP, Grid: minP}, 0},
		{"above min power", types.Suggestion{Action: actionCharge, Charge: minP + 500, Grid: 200}, 0},
		{"battery fed", types.Suggestion{Action: actionCharge, Charge: minP, BatteryDischarge: minP}, 0},
	} {
		assert.InDelta(t, tc.share, lp.surplusShare(&tc.s), 1e-9, tc.name)
	}
}

func TestOptimizerPartialSurplusRegime(t *testing.T) {
	enableAutomatic(t)

	tc := []struct {
		s         types.Suggestion
		sitePower float64
		expect    func(h *api.MockCharger)
	}{
		// as expected
		{types.Suggestion{Action: actionCharge, Charge: 1380, Grid: 1000}, 1000, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(minA)) }},

		// more PV than expected
		{types.Suggestion{Action: actionCharge, Charge: 1380, Grid: 1000}, 100, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(minA)) }},
		// even more PV
		{types.Suggestion{Action: actionCharge, Charge: 1380, Grid: 1000}, -100, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(minA)) }},
		// way more PV than expected, charge speed increases
		{types.Suggestion{Action: actionCharge, Charge: 1380, Grid: 1000}, -920, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(10)) }},

		// less PV and/or higher household consumption
		{types.Suggestion{Action: actionCharge, Charge: 1380, Grid: 1000}, 1300, func(h *api.MockCharger) { h.EXPECT().Enable(false) }},
	}

	for _, tc := range tc {
		t.Log(tc)

		lp, charger, ctrl := automaticLoadpoint(t, api.AlwaysChargeOff, true)
		lp.offeredCurrent = minA + 0.1
		lp.clock.(*clock.Mock).Add(time.Hour) // elapsed must lie in the past
		lp.pvTimer = elapsed                  // previous grid-fed slot
		lp.setSuggestion(&tc.s)

		if tc.expect != nil {
			tc.expect(charger)
		}
		lp.Update(tc.sitePower, 0, nil, nil, false, false, 0, nil, nil, nil)

		ctrl.Finish()
	}
}

func TestOptimizerPartialSurplusCustomThresholds(t *testing.T) {
	const minP = minA * 230

	tc := []struct {
		enabled         bool
		sitePower       float64
		enable, disable float64
		expect          func(h *api.MockCharger)
	}{
		// disable tests
		// custom thresholds similar to surplusShare, we stop only when surplus is lower than expected
		{true, minP * 0.7, -minP * 0.4, minP * 0.6, func(h *api.MockCharger) { h.EXPECT().Enable(false) }},
		{true, minP * 0.5, -minP * 0.4, minP * 0.6, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(minA)) }},

		// same surplus but custom thresholds flip the result
		{true, minP * 0.7, -minP * 0.1, minP * 0.95, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(minA)) }},
		{true, minP * 0.5, -minP * 0.8, minP * 0.1, func(h *api.MockCharger) { h.EXPECT().Enable(false) }},

		// enable tests
		// custom thresholds similar to surplusShare, we start only when surplus is high enough
		{false, -minP * 0.7, -minP * 0.4, minP * 0.6, func(h *api.MockCharger) { h.EXPECT().Enable(true) }},
		{false, -minP * 0.5, -minP * 0.4, minP * 0.6, func(h *api.MockCharger) { h.EXPECT().Enable(true) }},
		{false, -minP * 0.3, -minP * 0.4, minP * 0.6, nil},

		// same surplus but custom thresholds flip the result
		{false, -minP * 0.7, -minP * 0.9, minP * 0.05, nil},
		{false, -minP * 0.5, -minP * 0.6, minP * 0.35, nil},
		{false, -minP * 0.3, -minP * 0.2, minP * 0.75, func(h *api.MockCharger) { h.EXPECT().Enable(true) }},
	}

	for _, tc := range tc {
		t.Log(tc)

		lp, charger, ctrl := automaticLoadpoint(t, api.AlwaysChargeOff, true)

		if tc.enabled {
			lp.offeredCurrent = minA + 0.1
		} else {
			// automaticLoadpoint creates an enabled charger, we override it to be disabled as needed
			charger.Status()
			charger.Enabled()
			charger.EXPECT().Status().Return(api.StatusB, nil)
			charger.EXPECT().Enabled().Return(false, nil)
			lp.status = api.StatusB
		}

		lp.clock.(*clock.Mock).Add(time.Hour)                                                     // elapsed must lie in the past
		lp.pvTimer = elapsed                                                                      // previous grid-fed slot
		lp.setSuggestion(&types.Suggestion{Action: actionCharge, Charge: minP, Grid: minP * 0.5}) // surplusShare 0.5
		lp.Enable.Threshold = tc.enable
		lp.Disable.Threshold = tc.disable

		if tc.expect != nil {
			tc.expect(charger)
		}
		lp.Update(tc.sitePower, 0, nil, nil, false, false, 0, nil, nil, nil)

		ctrl.Finish()
	}
}

// TestOptimizerBatteryFed covers a minimum charge the home battery covers (#34809):
// the pv loop would count the discharge as deficit and stop after the disable delay,
// so the loadpoint is pinned to the setpoint instead
func TestOptimizerBatteryFed(t *testing.T) {
	enableAutomatic(t)

	lp, charger, ctrl := automaticLoadpoint(t, api.AlwaysChargeOff, true)
	lp.offeredCurrent = maxA

	lp.setSuggestion(&types.Suggestion{Action: actionCharge, Charge: 1380, BatteryDischarge: 1000})

	// grid balanced, battery discharging into the site
	charger.EXPECT().MaxCurrent(int64(minA))
	lp.Update(2700, 2700, nil, nil, false, false, 0, nil, nil, nil)

	assert.True(t, lp.pvTimer.Equal(elapsed), "pv timer must be elapsed, not running towards disable")
	assert.True(t, lp.enabled)

	ctrl.Finish()
}

// TestOptimizerFullPowerPvShortfall covers a full power charge the optimizer planned from
// forecast pv surplus (no grid, no battery discharge), while the measured pv falls short
// because the home demand exceeds its forecast: the vehicle must follow the measured
// surplus instead of drawing the shortfall from home battery and grid at max current
func TestOptimizerFullPowerPvShortfall(t *testing.T) {
	enableAutomatic(t)

	lp, charger, ctrl := automaticLoadpoint(t, api.AlwaysChargeOff, true)
	lp.Disable.Delay = time.Minute
	lp.offeredCurrent = maxA

	// the 1p test loadpoint tops out at 3680W, the forecast surplus covers it fully
	lp.setSuggestion(&types.Suggestion{Action: actionCharge, Charge: 3680, BatteryCharge: 469})

	// measured: 771W grid import plus 2185W home battery discharge feed the vehicle
	charger.EXPECT().MaxCurrent(int64(minA))
	lp.Update(771+2185, 2185, nil, nil, false, false, 0, nil, nil, nil)

	assert.False(t, lp.pvTimer.Equal(elapsed), "pv timer must not be elapsed by a pv-covered plan")

	ctrl.Finish()
}

// TestOptimizerFullPowerPvExport covers a full power charge with forecast export left
// over: the pv covers more than the vehicle takes, so a measured shortfall must still
// be followed instead of drawn from grid at max current
func TestOptimizerFullPowerPvExport(t *testing.T) {
	enableAutomatic(t)

	lp, charger, ctrl := automaticLoadpoint(t, api.AlwaysChargeOff, true)
	lp.Disable.Delay = time.Minute
	lp.offeredCurrent = maxA

	lp.setSuggestion(&types.Suggestion{Action: actionCharge, Charge: 3680, Grid: -195})

	// measured: 1094W grid import feeds the vehicle
	charger.EXPECT().MaxCurrent(int64(maxA - 5))
	lp.Update(1094, 0, nil, nil, false, false, 0, nil, nil, nil)

	assert.False(t, lp.pvTimer.Equal(elapsed), "pv timer must not be elapsed by a pv-covered plan")

	ctrl.Finish()
}

// TestOptimizerStopFollowsSurplus covers a stop based on a forecast surplus that is
// too low: the pv loop still enables on measured surplus after the enable delay
func TestOptimizerStopFollowsSurplus(t *testing.T) {
	enableAutomatic(t)

	stop := &types.Suggestion{Action: actionStop}

	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.site = &mockSite{automatic: true}
	lp.vehicle = modelledVehicle(gomock.NewController(t))

	// disabled: a timer elapsed by a grid-fed slot must not skip the enable delay
	lp.pvTimer = elapsed
	handled, err := lp.optimizerCharging(stop)
	assert.NoError(t, err)
	assert.False(t, handled, "stop must leave the decision to the pv loop")
	assert.True(t, lp.pvTimer.IsZero(), "enable delay must apply")

	// enabled after a grid-fed slot: disable without measured surplus at once
	lp.enabled = true
	lp.pvTimer = elapsed
	handled, _ = lp.optimizerCharging(stop)
	assert.False(t, handled)
	assert.True(t, lp.pvTimer.Equal(elapsed))
}

// TestOptimizerPrioritySoc covers the battery priority of a loadpoint the optimizer
// controls: prioritySoc does not apply, a stop gives the battery priority and a
// surplus charge the vehicle (#34606)
func TestOptimizerPrioritySoc(t *testing.T) {
	// battery charging 1000W; below prioritySoc the site hides it and forces 100W residual power
	charging := siteState{battery: types.BatteryState{Power: -1000}}
	above := sitePowerResult{state: charging, power: -1000}
	below := sitePowerResult{state: charging, power: 100, priorityAdjustment: -1100}

	for _, tc := range []struct {
		name      string
		automatic bool
		action    string
		res       sitePowerResult
		expect    float64
		batCharge float64 // planned home battery charge
	}{
		// the report: above prioritySoc the vehicle took the battery's charge power against the stop
		{"stop above prioritySoc", true, actionStop, above, 0, 0},
		{"stop below prioritySoc", true, actionStop, below, 0, 0},
		{"charge above prioritySoc", true, actionCharge, above, -1000, 0},
		{"charge below prioritySoc", true, actionCharge, below, -1000, 0},
		// a discharging battery is not hidden by a stop
		{"stop while discharging", true, actionStop, sitePowerResult{state: siteState{battery: types.BatteryState{Power: 500}}, power: 500}, 500, 0},
		// prioritySoc applies to loadpoints the optimizer does not control
		{"uncontrolled below prioritySoc", false, actionStop, below, 100, 0},
		// a charge next to planned battery charging gives the battery priority, the vehicle gets the remainder
		{"charge with planned battery charge", true, actionCharge, above, 0, 1000},
		{"charge with partial planned battery charge", true, actionCharge, above, -600, 400},
		{"charge below prioritySoc with planned battery charge", true, actionCharge, below, 0, 1000},
		{"charge with planned battery charge below threshold", true, actionCharge, above, -1000, suggestionThreshold},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lp := NewLoadpoint(util.NewLogger("foo"), nil)
			lp.site = &mockSite{automatic: tc.automatic}
			lp.vehicle = modelledVehicle(gomock.NewController(t))
			lp.setSuggestion(&types.Suggestion{Action: tc.action, BatteryCharge: tc.batCharge})

			site := &Site{log: util.NewLogger("foo")}
			assert.Equal(t, tc.expect, site.loadpointSitePower(lp, tc.res))
		})
	}
}

// TestOptimizerFlexibility covers a loadpoint the optimizer pins to a setpoint:
// it does not yield to a higher priority loadpoint, so its power is not flexible
func TestOptimizerFlexibility(t *testing.T) {
	enableAutomatic(t)

	for _, tc := range []struct {
		s    types.Suggestion
		want float64
	}{
		{types.Suggestion{Action: actionCharge, Charge: 3680, Grid: 1000}, 0},             // full power
		{types.Suggestion{Action: actionCharge, Charge: 2300, Grid: 1000}, 0},             // grid-fed setpoint
		{types.Suggestion{Action: actionCharge, Charge: 2300}, 2700},                      // surplus regime, pv loop yields
		{types.Suggestion{Action: actionCharge, Charge: 2300, BatteryDischarge: 1000}, 0}, // battery-fed setpoint
		{types.Suggestion{Action: actionStop}, 2700},                                      // stop, pv loop yields
	} {
		lp := NewLoadpoint(util.NewLogger("foo"), nil)
		lp.mode = api.ModeSmart
		lp.status = api.StatusC
		lp.chargePower = 2700
		lp.phases = 1
		lp.vehicle = modelledVehicle(gomock.NewController(t))
		lp.site = &mockSite{automatic: true}
		lp.setSuggestion(&tc.s)

		assert.Equal(t, tc.want, lp.GetChargePowerFlexibility(nil), tc.s)
	}
}

func TestOptimizerGateInactive(t *testing.T) {
	enableAutomatic(t)

	// automatic disabled: pv surplus decides, the suggestion is advisory only
	lp, _, ctrl := automaticLoadpoint(t, api.AlwaysChargeOff, false)
	lp.setSuggestion(&types.Suggestion{Action: actionCharge})

	assert.Nil(t, lp.activeSuggestion())

	// pv is balanced at zero site power, a gated loadpoint would go to max current
	lp.Update(0, 0, nil, nil, false, false, 0, nil, nil, nil)

	ctrl.Finish()
}

func TestOptimizerGateStale(t *testing.T) {
	enableAutomatic(t)

	// a stalled optimizer must not keep the loadpoint gated
	lp, _, ctrl := automaticLoadpoint(t, api.AlwaysChargeOff, true)
	lp.setSuggestion(&types.Suggestion{Action: actionCharge})
	lp.suggestionUpdated = lp.clock.Now().Add(-suggestionMaxAge - time.Minute)

	assert.Nil(t, lp.activeSuggestion())

	lp.Update(0, 0, nil, nil, false, false, 0, nil, nil, nil)

	ctrl.Finish()
}

func TestSmartCostLimitUnavailable(t *testing.T) {
	enableAutomatic(t)

	limit := 0.2

	lp := &Loadpoint{
		log:      util.NewLogger("foo"),
		clock:    clock.NewMock(),
		settings: coresettings.NewDatabaseSettingsAdapter("test"),
	}
	lp.site = &mockSite{automatic: true}
	lp.vehicle = modelledVehicle(gomock.NewController(t))

	assert.ErrorIs(t, lp.SetSmartCostLimit(&limit), ErrOptimizerAutomatic)
	assert.ErrorIs(t, lp.SetSmartFeedInPriorityLimit(&limit), ErrOptimizerAutomatic)
	assert.Nil(t, lp.GetSmartCostLimit())

	// clearing is a no-op, so a config round-trip does not discard the stored limit
	assert.NoError(t, lp.SetSmartCostLimit(nil))

	// loadpoints the optimizer cannot model keep their limits
	lp.charger = struct {
		api.Charger
		api.FeatureDescriber
	}{FeatureDescriber: &featureCharger{features: []api.Feature{api.Heating}}}

	assert.NoError(t, lp.SetSmartCostLimit(&limit))
	assert.Equal(t, &limit, lp.GetSmartCostLimit())

	// a vehicle without known capacity cannot be modelled either
	lp.charger = nil
	lp.vehicle = nil

	assert.NoError(t, lp.SetSmartFeedInPriorityLimit(&limit))
	assert.Equal(t, &limit, lp.GetSmartFeedInPriorityLimit())
}

func TestBatteryModeAutomatic(t *testing.T) {
	enableAutomatic(t)

	ctrl := gomock.NewController(t)
	batCon := batteryControllerMock(ctrl)

	var bat api.Meter = &struct {
		api.Meter
		api.BatteryController
	}{
		BatteryController: batCon,
	}

	site := &Site{
		log:           util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{Name: "bat"}, bat)},
	}

	// optimizer decides to grid charge, replacing the grid charge limit
	site.setSuggestions(map[string]types.Suggestion{
		batteryKey("bat"): {Action: api.BatteryCharge.String()},
	})

	batCon.EXPECT().SetBatteryMode(api.BatteryCharge)
	site.updateBatteryMode(false, false, api.Rate{})
	assert.Equal(t, api.BatteryCharge, site.GetBatteryMode())

	// an expired solve releases the battery
	site.clearSuggestions()

	batCon.EXPECT().SetBatteryMode(api.BatteryNormal)
	site.updateBatteryMode(false, false, api.Rate{})
	assert.Equal(t, api.BatteryNormal, site.GetBatteryMode())

	ctrl.Finish()
}

// TestBatteryModeAutomaticMultipleBatteries guards that a battery planned idle does not
// lock another battery planned to supply the home
func TestBatteryModeAutomaticMultipleBatteries(t *testing.T) {
	enableAutomatic(t)

	ctrl := gomock.NewController(t)
	conD := batteryControllerMock(ctrl)
	conE := batteryControllerMock(ctrl)

	batD := &struct {
		api.Meter
		api.BatteryController
	}{BatteryController: conD}
	batE := &struct {
		api.Meter
		api.BatteryController
	}{BatteryController: conE}

	site := &Site{
		log: util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{
			config.NewStaticDevice(config.Named{Name: "venusD"}, api.Meter(batD)),
			config.NewStaticDevice(config.Named{Name: "venusE3"}, api.Meter(batE)),
		},
	}

	suggest := func(d, e api.BatteryMode) {
		site.setSuggestions(map[string]types.Suggestion{
			batteryKey("venusD"):  {Action: d.String()},
			batteryKey("venusE3"): {Action: e.String()},
		})
	}

	// one battery planned idle, the other planned to supply the home: both stay free
	suggest(api.BatteryHoldDischarge, api.BatteryNormal)
	conD.EXPECT().SetBatteryMode(api.BatteryNormal)
	conE.EXPECT().SetBatteryMode(api.BatteryNormal)
	site.updateBatteryMode(false, false, api.Rate{})
	assert.Equal(t, api.BatteryNormal, site.GetBatteryMode())

	// only one battery planned to grid charge: the other one is held instead of left normal
	suggest(api.BatteryCharge, api.BatteryNormal)
	conD.EXPECT().SetBatteryMode(api.BatteryCharge)
	conE.EXPECT().SetBatteryMode(api.BatteryHoldDischarge)
	site.updateBatteryMode(false, false, api.Rate{})
	assert.Equal(t, api.BatteryCharge, site.GetBatteryMode())

	// the other battery is planned to grid charge as well: it joins while charging is active
	suggest(api.BatteryCharge, api.BatteryCharge)
	conE.EXPECT().SetBatteryMode(api.BatteryCharge)
	site.updateBatteryMode(false, false, api.Rate{})
	assert.Equal(t, api.BatteryCharge, site.GetBatteryMode())

	// both planned idle: both hold
	suggest(api.BatteryHoldDischarge, api.BatteryHoldDischarge)
	conD.EXPECT().SetBatteryMode(api.BatteryHoldDischarge)
	conE.EXPECT().SetBatteryMode(api.BatteryHoldDischarge)
	site.updateBatteryMode(false, false, api.Rate{})
	assert.Equal(t, api.BatteryHoldDischarge, site.GetBatteryMode())

	ctrl.Finish()
}

// TestBatteryModeAutomaticExternalCharge guards that an external charge request is not
// narrowed to the batteries the optimizer planned to charge
func TestBatteryModeAutomaticExternalCharge(t *testing.T) {
	enableAutomatic(t)

	ctrl := gomock.NewController(t)
	conD := batteryControllerMock(ctrl)
	conE := batteryControllerMock(ctrl)

	batD := &struct {
		api.Meter
		api.BatteryController
	}{BatteryController: conD}
	batE := &struct {
		api.Meter
		api.BatteryController
	}{BatteryController: conE}

	site := &Site{
		log:                 util.NewLogger("foo"),
		batteryModeExternal: api.BatteryCharge,
		batteryMeters: []config.Device[api.Meter]{
			config.NewStaticDevice(config.Named{Name: "venusD"}, api.Meter(batD)),
			config.NewStaticDevice(config.Named{Name: "venusE3"}, api.Meter(batE)),
		},
	}

	site.setSuggestions(map[string]types.Suggestion{
		batteryKey("venusD"):  {Action: api.BatteryCharge.String()},
		batteryKey("venusE3"): {Action: api.BatteryHoldDischarge.String()},
	})

	conD.EXPECT().SetBatteryMode(api.BatteryCharge)
	conE.EXPECT().SetBatteryMode(api.BatteryCharge)
	assert.NoError(t, site.applyBatteryMode(api.BatteryCharge))

	ctrl.Finish()
}

func TestCombineBatteryModes(t *testing.T) {
	for _, tc := range []struct {
		modes []api.BatteryMode
		res   api.BatteryMode
	}{
		{nil, api.BatteryUnknown},
		{[]api.BatteryMode{api.BatteryHoldDischarge}, api.BatteryHoldDischarge},
		{[]api.BatteryMode{api.BatteryHoldDischarge, api.BatteryNormal}, api.BatteryNormal},
		{[]api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge}, api.BatteryNormal},
		{[]api.BatteryMode{api.BatteryHoldDischarge, api.BatteryHoldDischarge}, api.BatteryHoldDischarge},
		{[]api.BatteryMode{api.BatteryHoldCharge, api.BatteryHoldCharge}, api.BatteryHoldCharge},
		{[]api.BatteryMode{api.BatteryHoldDischarge, api.BatteryHoldCharge}, api.BatteryNormal},
		{[]api.BatteryMode{api.BatteryHoldDischarge, api.BatteryCharge}, api.BatteryCharge},
		{[]api.BatteryMode{api.BatteryNormal, api.BatteryDischarge}, api.BatteryDischarge},
		{[]api.BatteryMode{api.BatteryCharge, api.BatteryDischarge}, api.BatteryNormal},
	} {
		assert.Equal(t, tc.res, combineBatteryModes(tc.modes), "%v", tc.modes)
	}
}

// TestBatteryModeUnmodelledCharging guards that an uncontrolled loadpoint on the smart cost
// limit holds the battery but does not block a grid charge suggestion (#35337)
func TestBatteryModeUnmodelledCharging(t *testing.T) {
	enableAutomatic(t)
	settings.SetString(keys.OptimizerAutomatic, OptimizerAutomaticBattery)

	above := 1.5
	rate := api.Rate{Start: time.Now(), End: time.Now().Add(time.Hour), Value: 1.15}

	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.status = api.StatusC
	lp.mode = api.ModeSmart
	lp.smartCostLimit = &above

	site := &Site{
		log:           util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{Name: "bat"}, api.Meter(nil))},
		loadpoints:    []*Loadpoint{lp},
	}

	for _, tc := range []struct {
		suggestion, res api.BatteryMode
	}{
		{api.BatteryCharge, api.BatteryCharge},
		{api.BatteryNormal, api.BatteryHoldDischarge},
		{api.BatteryDischarge, api.BatteryHoldDischarge},
	} {
		site.setSuggestions(map[string]types.Suggestion{
			batteryKey("bat"): {Action: tc.suggestion.String()},
		})
		assert.Equal(t, tc.res, site.requiredBatteryMode(false, false, rate), tc.suggestion.String())
	}
}

// TestBatteryModeFixedDemandModelled guards that a vehicle whose smart cost or fast charging
// is fixed demand in the optimizer request does not hold the battery in battery-only mode,
// while plan and min soc charging still do (#35337)
func TestBatteryModeFixedDemandModelled(t *testing.T) {
	enableAutomatic(t)
	settings.SetString(keys.OptimizerAutomatic, OptimizerAutomaticBattery)

	ctrl := gomock.NewController(t)

	above := 1.5
	rate := api.Rate{Start: time.Now(), End: time.Now().Add(time.Hour), Value: 1.15}

	for _, tc := range []struct {
		name       string
		mode       api.ChargeMode
		planActive bool
		minSoc     int
		res        api.BatteryMode
	}{
		{"smart cost", api.ModeSmart, false, 0, api.BatteryDischarge},
		{"fast", api.ModeNow, false, 0, api.BatteryDischarge},
		{"plan", api.ModeSmart, true, 0, api.BatteryDischarge},
		{"min soc", api.ModeSmart, false, 80, api.BatteryHoldDischarge},
	} {
		lp := NewLoadpoint(util.NewLogger("foo"), nil)
		lp.status = api.StatusC
		lp.mode = tc.mode
		lp.smartCostLimit = &above
		lp.vehicle = modelledVehicle(ctrl)
		lp.vehicleSoc = 50
		lp.planActive = tc.planActive
		lp.minSoc = tc.minSoc

		site := &Site{
			log:           util.NewLogger("foo"),
			batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{Name: "bat"}, api.Meter(nil))},
			loadpoints:    []*Loadpoint{lp},
		}
		site.setSuggestions(map[string]types.Suggestion{
			batteryKey("bat"): {Action: api.BatteryDischarge.String()},
		})

		assert.Equal(t, tc.res, site.requiredBatteryMode(false, false, rate), tc.name)
	}
}

func TestBatteryGridChargeLimitUnavailable(t *testing.T) {
	enableAutomatic(t)

	ctrl := gomock.NewController(t)
	batCon := api.NewMockBatteryController(ctrl)

	var bat api.Meter = &struct {
		api.Meter
		api.BatteryController
	}{
		BatteryController: batCon,
	}

	site := &Site{
		log:           util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{Name: "bat"}, bat)},
	}

	limit := 0.2
	assert.ErrorIs(t, site.SetBatteryGridChargeLimit(&limit), ErrOptimizerAutomatic)
	assert.ErrorIs(t, site.SetBatteryDischargeControl(true), ErrOptimizerAutomatic)
}

// TestOptimizerPhaseScaleUp covers a grid-fed charge on 1p behind a circuit:
// the scale up delay must run across control cycles instead of restarting on each
func TestOptimizerPhaseScaleUp(t *testing.T) {
	for _, charge := range []float64{11040, 9200} { // full power, and more than 1p delivers
		t.Run(fmt.Sprintf("%.0fW", charge), func(t *testing.T) {
			ctrl := gomock.NewController(t)
			clck := clock.NewMock()
			clck.Add(time.Hour)

			lp := NewLoadpoint(util.NewLogger("foo"), nil)
			lp.clock = clck
			lp.minCurrent = minA
			lp.maxCurrent = maxA
			lp.Enable.Delay = 3 * time.Minute
			lp.phases = 1
			lp.status = api.StatusC
			lp.enabled = true
			lp.chargePower = 3680
			lp.wakeUpTimer = NewTimer()

			plainCharger := api.NewMockCharger(ctrl)
			phaseCharger := api.NewMockPhaseSwitcher(ctrl)
			lp.charger = struct {
				*api.MockCharger
				*api.MockPhaseSwitcher
			}{plainCharger, phaseCharger}

			plainCharger.EXPECT().Enabled().Return(true, nil).AnyTimes()
			plainCharger.EXPECT().Enable(gomock.Any()).Return(nil).AnyTimes()
			plainCharger.EXPECT().MaxCurrent(gomock.Any()).Return(nil).AnyTimes()

			circuit := api.NewMockCircuit(ctrl)
			lp.circuit = circuit
			circuit.EXPECT().GetMaxPower().Return(0.0).AnyTimes()
			circuit.EXPECT().EffectiveMaxPower().Return(0.0).AnyTimes()
			circuit.EXPECT().GetParent().Return(nil).AnyTimes()
			circuit.EXPECT().ValidatePower(gomock.Any(), gomock.Any()).DoAndReturn(func(_, new float64) float64 { return new }).AnyTimes()
			circuit.EXPECT().ValidateCurrent(gomock.Any(), gomock.Any()).DoAndReturn(func(_, new float64) float64 { return new }).AnyTimes()

			s := &types.Suggestion{Action: actionCharge, Charge: charge, Grid: charge}

			handled, err := lp.optimizerCharging(s)
			assert.True(t, handled)
			assert.NoError(t, err)
			started := lp.phaseTimer
			assert.False(t, started.IsZero(), "scale up timer must be running")

			// next cycle keeps the timer
			clck.Add(time.Minute)
			_, err = lp.optimizerCharging(s)
			assert.NoError(t, err)
			assert.Equal(t, started, lp.phaseTimer, "scale up timer must not restart")

			// delay elapsed
			clck.Add(lp.Enable.Delay)
			phaseCharger.EXPECT().Phases1p3p(3).Return(nil)
			_, err = lp.optimizerCharging(s)
			assert.NoError(t, err)
			assert.Equal(t, 3, lp.GetPhases())
		})
	}
}

func TestOptimizerPlanClipsAtPlanTime(t *testing.T) {
	lp := &Loadpoint{
		log:     util.NewLogger("foo"),
		clock:   clock.NewMock(),
		vehicle: modelledVehicle(gomock.NewController(t)),
		site:    &mockSite{automatic: true},
	}

	now := lp.clock.Now()
	slot := func(i int) api.Rate {
		return api.Rate{Start: now.Add(time.Duration(i) * 15 * time.Minute), End: now.Add(time.Duration(i+1) * 15 * time.Minute)}
	}

	// two plan slots, one surplus slot after the plan time
	lp.setSuggestion(&types.Suggestion{Action: actionCharge})
	lp.setOptimizerPlan(optimizerPlan{
		rates:  api.Rates{slot(0), slot(1), slot(8)},
		energy: []float64{500, 250, 1000},
	})

	plan, power := lp.OptimizerPlan(now.Add(time.Hour))
	assert.Equal(t, api.Rates{slot(0), slot(1)}, plan)
	assert.InDelta(t, 1500, power, 1e-6)

	// plan time inside the second slot: 500Wh plus a third of 250Wh in 20 minutes
	planTime := now.Add(20 * time.Minute)
	plan, power = lp.OptimizerPlan(planTime)
	assert.Equal(t, api.Rates{slot(0), {Start: slot(1).Start, End: planTime}}, plan)
	assert.InDelta(t, 1750, power, 1e-6)

	plan, _ = lp.OptimizerPlan(now)
	assert.Nil(t, plan)

	// 20 minutes later the first slot has ended and the second is half done
	lp.clock.(*clock.Mock).Add(20 * time.Minute)
	plan, power = lp.OptimizerPlan(now.Add(time.Hour))
	assert.Equal(t, api.Rates{{Start: lp.clock.Now(), End: slot(1).End}}, plan)
	assert.InDelta(t, 1000, power, 1e-6)
}

// TestOptimizerPlanActive covers the optimizer's schedule replacing the planner:
// the plan is active during its slots and once the deadline is critical, the
// planner's continuation rules don't apply
func TestOptimizerPlanActive(t *testing.T) {
	ctrl := gomock.NewController(t)
	clck := clock.NewMock()

	lp := &Loadpoint{
		log:        util.NewLogger("foo"),
		clock:      clck,
		charger:    api.NewMockCharger(ctrl),
		pushChan:   make(chan messenger.Event, 1),
		vehicle:    modelledVehicle(ctrl),
		site:       &mockSite{automatic: true},
		status:     api.StatusC,
		phases:     1,
		minCurrent: minA,
		maxCurrent: maxA,
		vehicleSoc: 50,
	}

	now := clck.Now()
	planTime := now.Add(4 * time.Hour)
	slot := func(i int) api.Rate {
		return api.Rate{Start: now.Add(time.Duration(i) * 15 * time.Minute), End: now.Add(time.Duration(i+1) * 15 * time.Minute)}
	}
	optimize := func() {
		// plan of 5kWh, 1.4h at 3680W- the lock is dropped whenever the plan goes inactive
		lp.planLocked = PlanLock{Time: planTime, Soc: 60, Id: 1}
		lp.setSuggestion(&types.Suggestion{Action: actionCharge})
		lp.setOptimizerPlan(optimizerPlan{
			rates:  api.Rates{slot(0), slot(4), slot(15)},
			energy: []float64{920, 920, 920},
		})
	}

	// goal reached: nothing to plan
	optimize()
	plan, _, optimized := lp.EffectivePlan(planTime, 0, api.PlanStrategy{})
	assert.Nil(t, plan)
	assert.False(t, optimized)

	// first slot
	assert.True(t, lp.plannerActive())

	// between slots the planner would avoid the restart
	clck.Add(20 * time.Minute)
	optimize()
	assert.False(t, lp.plannerActive())

	// second slot
	clck.Add(45 * time.Minute)
	optimize()
	assert.True(t, lp.plannerActive())

	// deadline critical ahead of the last slot
	clck.Add(2 * time.Hour)
	optimize()
	assert.True(t, lp.plannerActive())

	// critical holds while the soc estimate catches up (#34868)
	lp.vehicleSoc = 59
	optimize()
	assert.True(t, lp.plannerActive())

	// the hold ends one slot after the last critical cycle
	clck.Add(tariff.SlotDuration)
	optimize()
	assert.False(t, lp.plannerActive())

	// stalled optimizer falls back to the planner
	clck.Add(time.Hour)
	_, _, optimized = lp.EffectivePlan(planTime, time.Hour, api.PlanStrategy{})
	assert.False(t, optimized)
}

type tariffSite struct {
	*mockSite
	tariff api.Tariff
}

func (s *tariffSite) GetTariff(api.TariffUsage) api.Tariff {
	return s.tariff
}

// TestOptimizerPlanGap covers a running plan with a gap before the optimizer's next slot:
// up to one slot is bridged instead of stopping and restarting the vehicle, unless the
// optimizer skipped the slot for its price
func TestOptimizerPlanGap(t *testing.T) {
	for _, tc := range []struct {
		name   string
		next   int       // index of the second plan slot
		prices []float64 // per slot, the last one repeats
		bridge bool
	}{
		{"equal price", 2, []float64{0.2}, true},
		{"cheaper gap", 2, []float64{0.2, 0.1, 0.2}, true},
		{"pricier gap", 2, []float64{0.2, 0.3, 0.2}, false},
		{"two slots", 3, []float64{0.2}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			clck := clock.NewMock()
			now := clck.Now()

			slot := func(i int) api.Rate {
				return api.Rate{Start: now.Add(time.Duration(i) * tariff.SlotDuration), End: now.Add(time.Duration(i+1) * tariff.SlotDuration)}
			}

			var rates api.Rates
			for i := range 16 {
				r := slot(i)
				r.Value = tc.prices[min(i, len(tc.prices)-1)]
				rates = append(rates, r)
			}

			tf := api.NewMockTariff(ctrl)
			tf.EXPECT().Rates().Return(rates, nil).AnyTimes()

			lp := &Loadpoint{
				log:        util.NewLogger("foo"),
				clock:      clck,
				charger:    api.NewMockCharger(ctrl),
				pushChan:   make(chan messenger.Event, 1),
				vehicle:    modelledVehicle(ctrl),
				site:       &tariffSite{&mockSite{automatic: true}, tf},
				status:     api.StatusC,
				phases:     1,
				minCurrent: minA,
				maxCurrent: maxA,
				vehicleSoc: 50,
			}

			// plan far enough away not to be deadline critical
			planTime := now.Add(4 * time.Hour)
			optimize := func() {
				lp.planLocked = PlanLock{Time: planTime, Soc: 60, Id: 1}
				lp.setSuggestion(&types.Suggestion{Action: actionCharge})
				lp.setOptimizerPlan(optimizerPlan{
					rates:  api.Rates{slot(0), slot(tc.next)},
					energy: []float64{920, 920},
				})
			}

			optimize()
			assert.True(t, lp.plannerActive(), "first slot")
			assert.False(t, lp.optimizerPlanGap(), "inside a slot")

			// just after the first slot, like the solve at the slot boundary
			clck.Add(tariff.SlotDuration + 18*time.Second)
			optimize()
			assert.Equal(t, tc.bridge, lp.plannerActive())
			assert.Equal(t, tc.bridge, lp.optimizerPlanGap())
		})
	}
}

// TestOptimizerPlanGapPower covers the power a plan gap is bridged with: the next
// slot's instead of full power, which may switch phases for the gap only
func TestOptimizerPlanGapPower(t *testing.T) {
	enableAutomatic(t)

	lp, charger, ctrl := automaticLoadpoint(t, api.AlwaysChargeOff, true)
	lp.clock.(*clock.Mock).Add(time.Hour)
	lp.vehicleSoc = 50
	lp.planActive = true

	// plan far enough away not to be deadline critical
	now := lp.clock.Now()
	next := now.Add(10 * time.Minute)
	lp.planLocked = PlanLock{Time: now.Add(24 * time.Hour), Soc: 100, Id: 1}
	lp.setSuggestion(&types.Suggestion{Action: actionStop})
	lp.setOptimizerPlan(optimizerPlan{
		rates:  api.Rates{{Start: next, End: next.Add(15 * time.Minute)}},
		energy: []float64{690}, // 2760W, 12A on 1p
	})

	charger.EXPECT().MaxCurrent(int64(12))
	lp.Update(0, 0, nil, nil, false, false, 0, nil, nil, nil)

	assert.True(t, lp.planActive)

	ctrl.Finish()
}

// TestOptimizerPlanAboveLimit covers a plan goal above the session soc limit (#34868):
// the optimizer's active plan slot charges past the limit instead of being disabled by it
func TestOptimizerPlanAboveLimit(t *testing.T) {
	enableAutomatic(t)

	lp, charger, ctrl := automaticLoadpoint(t, api.AlwaysChargeOff, true)
	lp.clock.(*clock.Mock).Add(time.Hour)
	lp.vehicleSoc = 50
	lp.limitSoc = 40

	// plan far enough away not to be deadline critical
	now := lp.clock.Now()
	lp.planLocked = PlanLock{Time: now.Add(24 * time.Hour), Soc: 100, Id: 1}
	lp.setSuggestion(&types.Suggestion{Action: actionCharge, Charge: 3680, Grid: 1000})
	lp.setOptimizerPlan(optimizerPlan{
		rates:  api.Rates{{Start: now, End: now.Add(15 * time.Minute)}},
		energy: []float64{920},
	})

	charger.EXPECT().MaxCurrent(int64(maxA))
	lp.Update(2000, 0, nil, nil, false, false, 0, nil, nil, nil)

	assert.True(t, lp.planActive)
	assert.True(t, lp.planSlotEnd.IsZero())

	ctrl.Finish()
}

// TestOptimizerPlanSlotNotCritical covers a plan goal beyond the optimizer horizon:
// the planner's fallback slot must not make the deadline critical and override the optimizer
func TestOptimizerPlanSlotNotCritical(t *testing.T) {
	lp := &Loadpoint{
		log:        util.NewLogger("foo"),
		clock:      clock.NewMock(),
		vehicle:    modelledVehicle(gomock.NewController(t)),
		site:       &mockSite{automatic: true},
		status:     api.StatusC,
		phases:     1,
		minCurrent: minA,
		maxCurrent: maxA,
		vehicleSoc: 50,
	}

	now := lp.clock.Now()
	lp.planLocked = PlanLock{Time: now.Add(72 * time.Hour), Soc: 100, Id: 1}

	// the planner's active slot, set by plannerActive before the critical check
	lp.planSlotEnd = now.Add(time.Hour)

	assert.False(t, lp.planDeadlineCritical())
}

// TestOptimizerPlanFullSocContinues covers a 100% plan with the goal reached:
// like the planner, the active plan keeps charging while the vehicle tapers by itself
func TestOptimizerPlanFullSocContinues(t *testing.T) {
	lp := &Loadpoint{
		log:        util.NewLogger("foo"),
		clock:      clock.NewMock(),
		vehicle:    modelledVehicle(gomock.NewController(t)),
		site:       &mockSite{automatic: true},
		status:     api.StatusC,
		phases:     1,
		minCurrent: minA,
		maxCurrent: maxA,
		vehicleSoc: 100,
	}

	now := lp.clock.Now()
	lp.planLocked = PlanLock{Time: now.Add(time.Hour), Soc: 100, Id: 1}

	assert.False(t, lp.planDeadlineCritical(), "inactive plan")

	lp.planActive = true
	lp.clock.(*clock.Mock).Add(time.Hour)
	assert.True(t, lp.planDeadlineCritical(), "active plan")
}

// TestOptimizerPhaseGap verifies that a suggestion between 1p maximum and 3p minimum power
// charges on 1p below the suggestion instead of toggling phases or exceeding it on 3p
func TestOptimizerPhaseGap(t *testing.T) {
	for _, tc := range []struct {
		phases int
	}{
		{1},
		{3},
	} {
		t.Run(fmt.Sprintf("%dp", tc.phases), func(t *testing.T) {
			ctrl := gomock.NewController(t)
			clck := clock.NewMock()

			lp := NewLoadpoint(util.NewLogger("foo"), nil)
			lp.clock = clck
			lp.minCurrent = minA
			lp.maxCurrent = maxA
			lp.phases = tc.phases
			lp.status = api.StatusC
			lp.enabled = true
			lp.wakeUpTimer = NewTimer()

			plainCharger := api.NewMockCharger(ctrl)
			phaseCharger := api.NewMockPhaseSwitcher(ctrl)
			lp.charger = struct {
				*api.MockCharger
				*api.MockPhaseSwitcher
			}{plainCharger, phaseCharger}

			plainCharger.EXPECT().Enabled().Return(true, nil).AnyTimes()
			plainCharger.EXPECT().Enable(gomock.Any()).Return(nil).AnyTimes()
			plainCharger.EXPECT().MaxCurrent(gomock.Any()).Return(nil).AnyTimes()

			// scales down once, never back up
			if tc.phases == 3 {
				phaseCharger.EXPECT().Phases1p3p(1).Return(nil)
			}

			// above 1p maximum (3680W), below 3p minimum (4140W)
			s := &types.Suggestion{Action: actionCharge, Charge: 4000, Grid: 4000}

			for range 5 {
				clck.Add(time.Hour) // phase switch and delays elapsed
				handled, err := lp.optimizerCharging(s)
				assert.True(t, handled)
				assert.NoError(t, err)
			}

			assert.Equal(t, 1, lp.GetPhases())
			assert.Equal(t, float64(maxA), lp.offeredCurrent)
		})
	}
}

// TestPendingSuggestionsAutomatic covers notifications: devices the optimizer
// controls are not advised about what it applies itself
func TestPendingSuggestionsAutomatic(t *testing.T) {
	enableAutomatic(t)

	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.vehicle = modelledVehicle(gomock.NewController(t))

	site := &Site{loadpoints: []*Loadpoint{lp}}
	lp.site = site

	site.setSuggestions(map[string]types.Suggestion{
		batteryKey("bat"): {Action: api.BatteryCharge.String()},
		loadpointKey(0):   {Action: actionCharge},
	})

	details := []batteryDetail{
		{Type: batteryTypeBattery, Name: "bat"},
		{Type: batteryTypeVehicle, loadpoint: new(int)},
	}

	for _, tc := range []struct {
		level string
		keys  []string
	}{
		{OptimizerAutomaticOff, []string{batteryKey("bat"), loadpointKey(0)}},
		{OptimizerAutomaticBattery, []string{loadpointKey(0)}},
		{OptimizerAutomaticFull, nil},
	} {
		settings.SetString(keys.OptimizerAutomatic, tc.level)
		assert.ElementsMatch(t, tc.keys, slices.Collect(maps.Keys(site.pendingSuggestions(details))), tc.level)
	}
}

// TestOptimizerLateChargingHold covers the room late charging needs right before the plan time:
// neither surplus nor a schedule solved before it was used up may charge into it
func TestOptimizerLateChargingHold(t *testing.T) {
	enableAutomatic(t)

	full := types.Suggestion{Action: actionCharge, Charge: 3680, Grid: 1000}

	tc := []struct {
		precondition time.Duration
		ahead        time.Duration // until the plan time
		ac           api.AlwaysCharge
		expect       func(h *api.MockCharger)
	}{
		// 5kWh take 1.4h at 3680W, all of it fits the window
		{2 * time.Hour, 4 * time.Hour, api.AlwaysChargeOff, func(h *api.MockCharger) { h.EXPECT().Enable(false) }},
		// always charge is not held back
		{2 * time.Hour, 4 * time.Hour, api.AlwaysChargeOn, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(maxA)) }},
		{2 * time.Hour, 4 * time.Hour, api.AlwaysChargeOnce, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(maxA)) }},
		// the window only covers part of it, the optimizer charges the rest
		{time.Hour, 4 * time.Hour, api.AlwaysChargeOff, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(maxA)) }},
		// no late charging
		{0, 4 * time.Hour, api.AlwaysChargeOff, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(maxA)) }},
		// window started
		{2 * time.Hour, time.Hour, api.AlwaysChargeOff, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(maxA)) }},
		{2 * time.Hour, time.Hour, api.AlwaysChargeOn, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(maxA)) }},
	}

	for _, tc := range tc {
		t.Log(tc)

		lp, charger, ctrl := automaticLoadpoint(t, tc.ac, true)
		lp.vehicle = offlineVehicle(ctrl)
		lp.clock.(*clock.Mock).Add(time.Hour)
		lp.pvTimer = elapsed
		lp.planEnergy = 5
		lp.planTime = lp.clock.Now().Add(tc.ahead)
		lp.planStrategy = api.PlanStrategy{Precondition: tc.precondition}
		lp.setSuggestion(&full)

		tc.expect(charger)
		lp.Update(2000, 0, nil, nil, false, false, 0, nil, nil, nil)

		ctrl.Finish()
	}
}

// offlineVehicle returns a vehicle without soc, which plans by energy
func offlineVehicle(ctrl *gomock.Controller) api.Vehicle {
	v := api.NewMockVehicle(ctrl)
	v.EXPECT().Capacity().Return(50.0).AnyTimes()
	v.EXPECT().Phases().Return(0).AnyTimes()
	v.EXPECT().Features().Return([]api.Feature{api.Offline}).AnyTimes()
	v.EXPECT().OnIdentified().Return(api.ActionConfig{}).AnyTimes()
	v.EXPECT().GetTitle().Return("").AnyTimes()
	v.EXPECT().Icon().Return("").AnyTimes()
	v.EXPECT().Identifiers().Return(nil).AnyTimes()
	return v
}

// TestLateChargingHoldPlanner covers the hold without optimizer: surplus must not charge into the window
func TestLateChargingHoldPlanner(t *testing.T) {
	tc := []struct {
		precondition time.Duration
		ac           api.AlwaysCharge
		expect       func(h *api.MockCharger)
	}{
		{2 * time.Hour, api.AlwaysChargeOff, func(h *api.MockCharger) { h.EXPECT().Enable(false) }},
		// always charge is not held back, it follows surplus
		{2 * time.Hour, api.AlwaysChargeOn, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(maxA)) }},
		{2 * time.Hour, api.AlwaysChargeOnce, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(maxA)) }},
		{0, api.AlwaysChargeOff, func(h *api.MockCharger) { h.EXPECT().MaxCurrent(int64(maxA)) }},
	}

	for _, tc := range tc {
		t.Log(tc)

		lp, charger, ctrl := automaticLoadpoint(t, tc.ac, false)
		lp.vehicle = offlineVehicle(ctrl)
		lp.clock.(*clock.Mock).Add(time.Hour)
		lp.planEnergy = 5
		lp.planTime = lp.clock.Now().Add(4 * time.Hour)
		lp.planStrategy = api.PlanStrategy{Precondition: tc.precondition}

		tc.expect(charger)
		lp.Update(-5000, 0, nil, nil, false, false, 0, nil, nil, nil)

		ctrl.Finish()
	}
}
