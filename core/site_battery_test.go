package core

import (
	"cmp"
	"errors"
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

// TestBatterySocRetainOnReadError guards that a failed soc read keeps the last
// known soc instead of reporting the pack as empty (discussion #26560).
func TestBatterySocRetainOnReadError(t *testing.T) {
	ctrl := gomock.NewController(t)

	meter := api.NewMockMeter(ctrl)
	meter.EXPECT().CurrentPower().Return(0.0, nil).AnyTimes()

	battery := api.NewMockBattery(ctrl)
	battery.EXPECT().Soc().Return(0.0, errors.New("read failed")).AnyTimes()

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
	}
	site.battery.Soc = 84

	site.updateBatteryMeters()

	assert.Equal(t, 84.0, site.battery.Soc, "soc retained when the read fails")
}

// TestBatterySocRetainOnPartialReadError guards that a failed soc read of one of
// several batteries keeps its last soc instead of halving the site soc (#35286).
func TestBatterySocRetainOnPartialReadError(t *testing.T) {
	ctrl := gomock.NewController(t)

	newBattery := func(soc float64, err error) config.Device[api.Meter] {
		meter := api.NewMockMeter(ctrl)
		meter.EXPECT().CurrentPower().Return(0.0, nil).AnyTimes()

		battery := api.NewMockBattery(ctrl)
		battery.EXPECT().Soc().Return(soc, err).AnyTimes()

		return config.NewStaticDevice(config.Named{}, api.Meter(&struct {
			api.Meter
			api.Battery
		}{
			Meter:   meter,
			Battery: battery,
		}))
	}

	site := &Site{
		log: util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{
			newBattery(38, nil),
			newBattery(0, errors.New("connection reset by peer")),
		},
	}
	site.battery.Devices = []types.Measurement{{Soc: new(38.0)}, {Soc: new(40.0)}}

	site.updateBatteryMeters()

	assert.Equal(t, 39.0, site.battery.Soc, "failed battery keeps its last soc")
	assert.Equal(t, 40.0, *site.battery.Devices[1].Soc)
}

func TestApplyBatteryMode(t *testing.T) {
	for _, tc := range []struct {
		internal, expected api.BatteryMode
	}{
		{api.BatteryUnknown, api.BatteryUnknown}, // no change required
		{api.BatteryNormal, api.BatteryUnknown},  // no change required
		{api.BatteryHoldDischarge, api.BatteryNormal},
		{api.BatteryCharge, api.BatteryNormal},
	} {
		t.Logf("%+v", tc)

		ctrl := gomock.NewController(t)

		var bat api.Meter
		batCon := batteryControllerMock(ctrl)

		bat = &struct {
			api.Meter
			api.BatteryController
		}{
			BatteryController: batCon,
		}

		site := &Site{
			log:           util.NewLogger("foo"),
			batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{}, bat)},
			batteryMode:   tc.internal,
		}

		// verify mode applied to battery
		if tc.expected != api.BatteryUnknown {
			batCon.EXPECT().SetBatteryMode(tc.expected).Times(1)
		}
		site.updateBatteryMode(false, false, api.Rate{})

		if tc.internal != api.BatteryNormal {
			assert.Equal(t, tc.expected, site.batteryMode)
		}

		ctrl.Finish()
	}
}

// TestUnmodelledCharging guards that a loadpoint the optimizer does not control
// counts as unmodelled while it charges on the smart cost limit, not only while
// fast charging. A heater on the price limit otherwise drained the battery in
// automatic mode (evcc-io/optimizer#210).
func TestUnmodelledCharging(t *testing.T) {
	above, below := 1.5, 1.0
	rate := api.Rate{Start: time.Now(), End: time.Now().Add(time.Hour), Value: 1.15}

	for _, tc := range []struct {
		name     string
		status   api.ChargeStatus
		mode     api.ChargeMode
		limit    *float64
		expected bool
	}{
		{"smart cost active", api.StatusC, api.ModeSmart, &above, true},
		{"smart cost inactive", api.StatusC, api.ModeSmart, &below, false},
		{"no limit", api.StatusC, api.ModeSmart, nil, false},
		{"fast charging", api.StatusC, api.ModeNow, nil, true},
		{"limit configured but pv mode", api.StatusC, api.ModePV, &above, false},
		{"smart cost active but not charging", api.StatusB, api.ModeSmart, &above, false},
	} {
		lp := NewLoadpoint(util.NewLogger("foo"), nil)
		lp.status = tc.status
		lp.mode = tc.mode
		lp.smartCostLimit = tc.limit

		site := &Site{log: util.NewLogger("foo"), loadpoints: []*Loadpoint{lp}}
		assert.Equal(t, tc.expected, site.unmodelledCharging(rate), tc.name)
	}
}

func TestSupportedBatteryMode(t *testing.T) {
	all := []api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge, api.BatteryCharge, api.BatteryHoldCharge, api.BatteryDischarge}
	basic := []api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge, api.BatteryCharge}

	tc := []struct {
		supported      []api.BatteryMode
		mode, expected api.BatteryMode
	}{
		{all, api.BatteryDischarge, api.BatteryDischarge},
		{basic, api.BatteryCharge, api.BatteryCharge},
		{basic, api.BatteryHoldCharge, api.BatteryNormal},
		{basic, api.BatteryDischarge, api.BatteryNormal},
		{[]api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge}, api.BatteryCharge, api.BatteryHoldDischarge},
		{[]api.BatteryMode{api.BatteryNormal, api.BatteryHoldCharge}, api.BatteryDischarge, api.BatteryHoldCharge},
		{[]api.BatteryMode{api.BatteryHoldDischarge, api.BatteryCharge}, api.BatteryHoldCharge, api.BatteryUnknown},
	}

	for _, tc := range tc {
		assert.Equal(t, tc.expected, supportedBatteryMode(tc.supported, tc.mode), "%v: %s", tc.supported, tc.mode)
	}
}

// TestBatteryUnsupportedModeReleases guards that a mode the battery does not
// support releases it to normal instead of leaving it in the mode applied before
func TestBatteryUnsupportedModeReleases(t *testing.T) {
	ctrl := gomock.NewController(t)

	batCon := api.NewMockBatteryController(ctrl)
	batCon.EXPECT().BatteryModes().Return([]api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge, api.BatteryCharge}).AnyTimes()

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

	gomock.InOrder(
		batCon.EXPECT().SetBatteryMode(api.BatteryCharge),
		batCon.EXPECT().SetBatteryMode(api.BatteryNormal),
	)

	assert.NoError(t, site.applyBatteryMode(api.BatteryCharge))
	assert.NoError(t, site.applyBatteryMode(api.BatteryHoldCharge))

	// normal is already applied
	assert.NoError(t, site.applyBatteryMode(api.BatteryHoldCharge))

	ctrl.Finish()
}

// battery controller supporting the modes a soc limit can implement
func batteryControllerMock(ctrl *gomock.Controller) *api.MockBatteryController {
	batCon := api.NewMockBatteryController(ctrl)
	batCon.EXPECT().BatteryModes().Return([]api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge, api.BatteryCharge, api.BatteryDischarge}).AnyTimes()

	return batCon
}

// battery meter with soc, controller and soc limits capabilities. Soc and limits
// are not read from the device, they come from the measurement.
func batteryControlMock(ctrl *gomock.Controller) (api.Meter, *api.MockBatteryController) {
	batCon := batteryControllerMock(ctrl)

	return &struct {
		api.Meter
		api.Battery
		api.BatteryController
		api.BatterySocLimiter
	}{
		Battery:           api.NewMockBattery(ctrl),
		BatteryController: batCon,
		BatterySocLimiter: api.NewMockBatterySocLimiter(ctrl),
	}, batCon
}

// battery measurement with soc and soc limits
func batteryMeasurement(soc, minSoc, maxSoc float64) types.Measurement {
	return types.Measurement{Soc: &soc, MinSoc: &minSoc, MaxSoc: &maxSoc}
}

// TestBatterySocLimitsReadOnce guards that soc and soc limits are read once per
// cycle by updateBatteryMeters and reused when the battery mode is applied
func TestBatterySocLimitsReadOnce(t *testing.T) {
	ctrl := gomock.NewController(t)

	meter := api.NewMockMeter(ctrl)
	meter.EXPECT().CurrentPower().Return(0.0, nil).AnyTimes()

	batSoc := api.NewMockBattery(ctrl)
	batSoc.EXPECT().Soc().Return(90.0, nil).Times(1)

	batSocLimit := api.NewMockBatterySocLimiter(ctrl)
	batSocLimit.EXPECT().GetSocLimits().Return(0.0, 80.0, nil).Times(1)

	batCon := batteryControllerMock(ctrl)
	batCon.EXPECT().SetBatteryMode(api.BatteryHoldDischarge).Times(1)

	var bat api.Meter = &struct {
		api.Meter
		api.Battery
		api.BatteryController
		api.BatterySocLimiter
	}{
		Meter:             meter,
		Battery:           batSoc,
		BatteryController: batCon,
		BatterySocLimiter: batSocLimit,
	}

	site := &Site{
		log:           util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{Name: "bat"}, bat)},
		batteryMode:   api.BatteryCharge,
	}

	site.updateBatteryMeters()
	site.updateBatteryMode(true, false, api.Rate{})

	ctrl.Finish()
}

// TestBatteryHoldAppliedOnce guards that reaching max soc during grid charge switches
// the battery to holddischarge mode once instead of on every update
func TestBatteryHoldAppliedOnce(t *testing.T) {
	ctrl := gomock.NewController(t)

	bat, batCon := batteryControlMock(ctrl)

	site := &Site{
		log:           util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{Name: "bat"}, bat)},
		batteryMode:   api.BatteryCharge,
	}
	site.battery.Devices = []types.Measurement{batteryMeasurement(90, 0, 80)}

	batCon.EXPECT().SetBatteryMode(api.BatteryHoldDischarge).Times(1)

	for range 3 {
		site.updateBatteryMode(true, false, api.Rate{})
	}

	ctrl.Finish()
}

// TestBatteryHoldNotShared guards that one battery reaching max soc does not put the
// remaining batteries into holddischarge mode
func TestBatteryHoldNotShared(t *testing.T) {
	ctrl := gomock.NewController(t)

	full, fullCon := batteryControlMock(ctrl)
	empty, emptyCon := batteryControlMock(ctrl)

	site := &Site{
		log: util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{
			config.NewStaticDevice(config.Named{Name: "full"}, full),
			config.NewStaticDevice(config.Named{Name: "empty"}, empty),
		},
		batteryMode: api.BatteryCharge,
	}
	site.battery.Devices = []types.Measurement{batteryMeasurement(90, 0, 80), batteryMeasurement(50, 0, 80)}

	fullCon.EXPECT().SetBatteryMode(api.BatteryHoldDischarge).Times(1)
	emptyCon.EXPECT().SetBatteryMode(gomock.Any()).Times(0)

	site.updateBatteryMode(true, false, api.Rate{})

	ctrl.Finish()
}

// batteryWriteMock records battery mode writes as name:mode, fail decides on their result
func batteryWriteMock(ctrl *gomock.Controller, name string, writes *[]string, fail func(api.BatteryMode) error) config.Device[api.Meter] {
	bat, batCon := batteryControlMock(ctrl)
	batCon.EXPECT().SetBatteryMode(gomock.Any()).DoAndReturn(func(mode api.BatteryMode) error {
		*writes = append(*writes, name+":"+mode.String())
		return fail(mode)
	}).AnyTimes()

	var meter api.Meter = &struct {
		api.Meter
		api.BatteryController
		api.BatterySocLimiter
		api.BatteryPowerLimiter
	}{bat, batCon, bat.(api.BatterySocLimiter), &mockBatteryPowerLimiter{charge: 1000}}

	return config.NewStaticDevice(config.Named{Name: name}, meter)
}

// TestBatteryModeFailedWrite guards that a battery gets the wanted mode again after a failed
// write, which may have reached the battery nevertheless
func TestBatteryModeFailedWrite(t *testing.T) {
	ctrl := gomock.NewController(t)

	var writes []string
	var offline error
	power, headroom := 8000.0, 2000.0

	circuit := api.NewMockCircuit(ctrl)
	circuit.EXPECT().HasMeter().Return(true).AnyTimes()
	circuit.EXPECT().EffectiveMaxPower().Return(10000.0).AnyTimes()
	circuit.EXPECT().GetChargePower().DoAndReturn(func() float64 { return power }).AnyTimes()
	circuit.EXPECT().GetMaxCurrent().Return(0.0).AnyTimes()
	circuit.EXPECT().GetMaxPhaseCurrent().Return(0.0).AnyTimes()
	circuit.EXPECT().ValidatePower(rankBattery, 0.0, gomock.Any()).DoAndReturn(func(_ int, _, p float64) float64 { return min(p, headroom) }).AnyTimes()
	circuit.EXPECT().Reserved(rankBattery).Return(0.0, 0.0).AnyTimes()
	circuit.EXPECT().Sheddable(rankBattery).Return(0.0, 0.0).AnyTimes()
	circuit.EXPECT().SetDemand(gomock.Any(), gomock.Any()).AnyTimes()
	circuit.EXPECT().ValidateCurrent(rankBattery, 0.0, gomock.Any()).DoAndReturn(func(_ int, _, c float64) float64 { return c }).AnyTimes()

	site := &Site{
		log:     util.NewLogger("foo"),
		circuit: circuit,
		batteryMeters: []config.Device[api.Meter]{
			batteryWriteMock(ctrl, "a", &writes, func(api.BatteryMode) error { return offline }),
			batteryWriteMock(ctrl, "b", &writes, func(api.BatteryMode) error { return nil }),
		},
	}
	site.battery.Devices = []types.Measurement{batteryMeasurement(50, 0, 80), batteryMeasurement(50, 0, 80)}

	update := func(mode api.BatteryMode, expected ...string) bool {
		t.Helper()
		writes = nil
		started := site.updateBatteryMode(true, false, api.Rate{})
		assert.Equal(t, expected, writes)
		assert.Equal(t, mode, site.GetBatteryMode())
		return started
	}

	update(api.BatteryCharge, "a:charge", "b:charge")
	update(api.BatteryCharge)

	// over limit, the failing battery does not keep the other one from being held
	power, offline = 12000, errors.New("offline")
	update(api.BatteryHoldDischarge, "a:holddischarge", "b:holddischarge")
	update(api.BatteryHoldDischarge, "a:holddischarge")

	// circuit recovers first, only the failed write is repeated
	power = 8000
	update(api.BatteryCharge, "a:charge", "b:charge")
	update(api.BatteryCharge, "a:charge")

	// the running battery needs no headroom
	headroom = 1000
	update(api.BatteryCharge, "a:charge")

	// no headroom for the pending battery, the other one keeps charging
	headroom = 500
	update(api.BatteryCharge, "a:holddischarge")

	// charging start is reported once per battery, for the pending one when its write succeeds
	headroom = 1000
	assert.False(t, update(api.BatteryCharge, "a:charge"))
	offline = nil
	assert.True(t, update(api.BatteryCharge, "a:charge"))
	assert.False(t, update(api.BatteryCharge))
}

// TestBatteryPendingHeadroom guards that a pending battery waits for headroom on its own
func TestBatteryPendingHeadroom(t *testing.T) {
	const a, c = 0, 2

	// b is charging, a and c are pending after a failed write
	setup := func(t *testing.T) (*Site, *float64, func(expected ...string)) {
		ctrl := gomock.NewController(t)

		var writes []string
		offline := errors.New("offline")
		headroom := 3000.0

		circuit := api.NewMockCircuit(ctrl)
		circuit.EXPECT().HasMeter().Return(true).AnyTimes()
		circuit.EXPECT().EffectiveMaxPower().Return(0.0).AnyTimes()
		circuit.EXPECT().GetChargePower().Return(0.0).AnyTimes()
		circuit.EXPECT().GetMaxCurrent().Return(0.0).AnyTimes()
		circuit.EXPECT().GetMaxPhaseCurrent().Return(0.0).AnyTimes()
		circuit.EXPECT().ValidatePower(rankBattery, 0.0, gomock.Any()).DoAndReturn(func(_ int, _, p float64) float64 { return min(p, headroom) }).AnyTimes()
		circuit.EXPECT().Reserved(rankBattery).Return(0.0, 0.0).AnyTimes()
		circuit.EXPECT().Sheddable(rankBattery).Return(0.0, 0.0).AnyTimes()
		circuit.EXPECT().SetDemand(gomock.Any(), gomock.Any()).AnyTimes()
		circuit.EXPECT().ValidateCurrent(rankBattery, 0.0, gomock.Any()).DoAndReturn(func(_ int, _, c float64) float64 { return c }).AnyTimes()

		flaky := func(api.BatteryMode) error { return offline }
		site := &Site{
			log:     util.NewLogger("foo"),
			circuit: circuit,
			batteryMeters: []config.Device[api.Meter]{
				batteryWriteMock(ctrl, "a", &writes, flaky),
				batteryWriteMock(ctrl, "b", &writes, func(api.BatteryMode) error { return nil }),
				batteryWriteMock(ctrl, "c", &writes, flaky),
			},
		}
		for range site.batteryMeters {
			site.battery.Devices = append(site.battery.Devices, batteryMeasurement(50, 0, 80))
		}

		update := func(expected ...string) {
			t.Helper()
			writes = nil
			site.updateBatteryMode(true, false, api.Rate{})
			assert.Equal(t, expected, writes)
			assert.Equal(t, api.BatteryCharge, site.GetBatteryMode())
		}

		update("a:charge", "b:charge", "c:charge")
		offline = nil

		return site, &headroom, update
	}

	t.Run("held until headroom", func(t *testing.T) {
		_, headroom, update := setup(t)
		*headroom = 500
		update("a:holddischarge", "c:holddischarge")
		update("a:holddischarge", "c:holddischarge")
		*headroom = 2000
		update("a:charge", "c:charge")
		update()
	})

	t.Run("shared headroom", func(t *testing.T) {
		_, headroom, update := setup(t)
		*headroom = 1000
		update("a:charge", "c:holddischarge")
		*headroom = 0
		update("c:holddischarge")
		*headroom = 1000
		update("c:charge")
	})

	t.Run("phase switching", func(t *testing.T) {
		site, _, update := setup(t)
		clk := clock.NewMock()
		lp := &Loadpoint{log: util.NewLogger("lp"), clock: clk, phasesSwitched: clk.Now()}
		site.loadpoints = []*Loadpoint{lp}
		update("a:holddischarge", "c:holddischarge")
		lp.phasesSwitched = clk.Now().Add(-time.Hour)
		update("a:charge", "c:charge")
	})

	t.Run("full battery", func(t *testing.T) {
		site, headroom, update := setup(t)
		*headroom = 1000
		site.battery.Devices[a] = batteryMeasurement(80, 0, 80)
		update("a:holddischarge", "c:charge")

		// held at the soc limit, not waiting for headroom
		site.battery.Devices[a] = batteryMeasurement(79, 0, 80)
		update()
	})

	t.Run("full while waiting", func(t *testing.T) {
		site, headroom, update := setup(t)
		*headroom = 0
		update("a:holddischarge", "c:holddischarge")
		site.battery.Devices[c] = batteryMeasurement(80, 0, 80)
		update("a:holddischarge", "c:holddischarge")
		*headroom = 3000
		site.battery.Devices[c] = batteryMeasurement(79, 0, 80)
		update("a:charge")
	})

	t.Run("mode change ends waiting", func(t *testing.T) {
		site, headroom, update := setup(t)
		*headroom = 0
		update("a:holddischarge", "c:holddischarge")
		site.updateBatteryMode(false, false, api.Rate{})
		assert.Equal(t, api.BatteryNormal, site.GetBatteryMode())
		assert.False(t, site.batteryModePending())
		assert.Equal(t, map[string]api.BatteryMode{"a": api.BatteryNormal, "b": api.BatteryNormal, "c": api.BatteryNormal}, site.batteryModeApplied)
	})
}

// TestBatteryModeFirstWriteFailed guards that a battery is released after its very first
// write failed and control is not required anymore
func TestBatteryModeFirstWriteFailed(t *testing.T) {
	ctrl := gomock.NewController(t)

	var writes []string
	offline := errors.New("offline")

	site := &Site{
		log:           util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{batteryWriteMock(ctrl, "bat", &writes, func(api.BatteryMode) error { return offline })},
	}
	site.battery.Devices = []types.Measurement{batteryMeasurement(50, 0, 80)}

	site.updateBatteryMode(true, false, api.Rate{})
	site.updateBatteryMode(false, false, api.Rate{})
	offline = nil
	site.updateBatteryMode(false, false, api.Rate{})
	site.updateBatteryMode(false, false, api.Rate{})

	assert.Equal(t, []string{"bat:charge", "bat:normal", "bat:normal"}, writes)
	assert.Equal(t, api.BatteryNormal, site.GetBatteryMode())
}

// TestRevertBatteryMode guards that a battery is released on shutdown, also if returning to normal failed before
func TestRevertBatteryMode(t *testing.T) {
	ctrl := gomock.NewController(t)

	var writes []string
	var offline error

	site := &Site{
		log:           util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{batteryWriteMock(ctrl, "bat", &writes, func(api.BatteryMode) error { return offline })},
	}
	site.battery.Devices = []types.Measurement{batteryMeasurement(50, 0, 80)}

	revert := func(expected ...string) {
		t.Helper()
		writes = nil
		site.revertBatteryMode()
		assert.Equal(t, expected, writes)
	}

	// never controlled
	revert()

	site.updateBatteryMode(true, false, api.Rate{})
	offline = errors.New("offline")
	site.updateBatteryMode(false, false, api.Rate{})
	assert.Equal(t, api.BatteryNormal, site.GetBatteryMode())

	offline = nil
	revert("bat:normal")

	// already released
	revert()

	site.updateBatteryMode(true, false, api.Rate{})
	revert("bat:normal")
}

// TestBatteryModeSocUnavailable guards that charging starts once the soc is available
func TestBatteryModeSocUnavailable(t *testing.T) {
	ctrl := gomock.NewController(t)

	var writes []string
	site := &Site{
		log:           util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{batteryWriteMock(ctrl, "bat", &writes, func(api.BatteryMode) error { return nil })},
	}

	site.updateBatteryMode(true, false, api.Rate{})
	assert.Empty(t, writes)

	site.battery.Devices = []types.Measurement{batteryMeasurement(50, 0, 80)}
	site.updateBatteryMode(true, false, api.Rate{})
	site.updateBatteryMode(true, false, api.Rate{})
	assert.Equal(t, []string{"bat:charge"}, writes)
}

// TestBatteryModeNotAvailable guards that a rejected mode is not repeated, also after a failed write
func TestBatteryModeNotAvailable(t *testing.T) {
	ctrl := gomock.NewController(t)

	var writes []string
	res := errors.New("offline")
	site := &Site{
		log:           util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{batteryWriteMock(ctrl, "bat", &writes, func(api.BatteryMode) error { return res })},
	}
	site.battery.Devices = []types.Measurement{batteryMeasurement(50, 0, 80)}

	site.updateBatteryMode(true, false, api.Rate{})
	res = api.ErrNotAvailable
	for range 3 {
		site.updateBatteryMode(true, false, api.Rate{})
	}
	assert.Equal(t, []string{"bat:charge", "bat:charge"}, writes)
}

// TestBatteryHoldAtSocLimit guards that a battery held at its soc limit does not resume
// when the soc fluctuates around the limit
func TestBatteryHoldAtSocLimit(t *testing.T) {
	for _, tc := range []struct {
		mode   api.BatteryMode
		before float64
		limit  float64
	}{
		{api.BatteryCharge, 79, 80},
		{api.BatteryDischarge, 21, 20},
	} {
		t.Run(tc.mode.String(), func(t *testing.T) {
			ctrl := gomock.NewController(t)

			var writes []string
			site := &Site{
				log:           util.NewLogger("foo"),
				batteryMeters: []config.Device[api.Meter]{batteryWriteMock(ctrl, "bat", &writes, func(api.BatteryMode) error { return nil })},
			}

			for range 3 {
				for _, soc := range []float64{tc.before, tc.limit} {
					site.battery.Devices = []types.Measurement{batteryMeasurement(soc, 20, 80)}
					site.updateBatteryMode(tc.mode == api.BatteryCharge, tc.mode == api.BatteryDischarge, api.Rate{})
				}
			}
			assert.Equal(t, []string{"bat:" + tc.mode.String(), "bat:holddischarge"}, writes)
		})
	}
}

func TestRequiredExternalBatteryMode(t *testing.T) {
	for _, tc := range []struct {
		internal, external, new api.BatteryMode
	}{
		{api.BatteryUnknown, api.BatteryUnknown, api.BatteryUnknown},
		{api.BatteryUnknown, api.BatteryNormal, api.BatteryNormal},
		{api.BatteryUnknown, api.BatteryCharge, api.BatteryCharge},

		{api.BatteryNormal, api.BatteryUnknown, api.BatteryUnknown},
		{api.BatteryNormal, api.BatteryNormal, api.BatteryUnknown}, // no change required
		{api.BatteryNormal, api.BatteryCharge, api.BatteryCharge},

		{api.BatteryCharge, api.BatteryUnknown, api.BatteryNormal},
		{api.BatteryCharge, api.BatteryNormal, api.BatteryNormal},
		{api.BatteryCharge, api.BatteryCharge, api.BatteryUnknown}, // no change required
	} {
		t.Logf("%+v", tc)

		site := &Site{
			log:           util.NewLogger("foo"),
			batteryMeters: []config.Device[api.Meter]{nil},
		}

		site.batteryMode = tc.internal
		site.batteryModeExternal = tc.external

		mode := site.requiredBatteryMode(false, false, api.Rate{})
		assert.Equal(t, tc.new.String(), mode.String(), "internal mode expected %s got %s", tc.new, mode)
	}
}

func TestExternalBatteryModeChange(t *testing.T) {
	for _, tc := range []struct {
		internal, external, expected api.BatteryMode
	}{
		{api.BatteryUnknown, api.BatteryUnknown, api.BatteryUnknown},
		{api.BatteryUnknown, api.BatteryNormal, api.BatteryNormal},
		{api.BatteryUnknown, api.BatteryCharge, api.BatteryCharge},

		{api.BatteryNormal, api.BatteryUnknown, api.BatteryUnknown},
		{api.BatteryNormal, api.BatteryNormal, api.BatteryUnknown},
		{api.BatteryNormal, api.BatteryCharge, api.BatteryCharge},

		{api.BatteryHoldDischarge, api.BatteryUnknown, api.BatteryNormal}, // return to normal
		{api.BatteryHoldDischarge, api.BatteryNormal, api.BatteryNormal},
		{api.BatteryHoldDischarge, api.BatteryHoldDischarge, api.BatteryUnknown},

		{api.BatteryCharge, api.BatteryUnknown, api.BatteryNormal}, // return to normal
		{api.BatteryCharge, api.BatteryNormal, api.BatteryNormal},
		{api.BatteryCharge, api.BatteryCharge, api.BatteryUnknown},
	} {
		t.Logf("%+v", tc)

		ctrl := gomock.NewController(t)

		var bat api.Meter
		batCon := batteryControllerMock(ctrl)

		bat = &struct {
			api.Meter
			api.BatteryController
		}{
			BatteryController: batCon,
		}

		site := &Site{
			log:           util.NewLogger("foo"),
			batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{}, bat)},
			batteryMode:   tc.internal,
		}

		// 1. set required external mode
		site.SetBatteryModeExternal(tc.external)
		assert.Equal(t, site.batteryModeExternal, tc.external, "external mode expected %s got %s", tc.external, site.batteryModeExternal)
		assert.Equal(t, site.batteryMode, tc.internal, "internal mode expected unchanged %s got %s", tc.internal, site.batteryMode)

		// 2. verify external mode applied to battery
		if tc.expected != api.BatteryUnknown {
			batCon.EXPECT().SetBatteryMode(tc.expected).Times(1)
		}
		site.updateBatteryMode(false, false, api.Rate{})
		if !ctrl.Satisfied() {
			ctrl.Finish()
		}

		// 3. verify required external mode only applied once
		site.updateBatteryMode(false, false, api.Rate{})
		if !ctrl.Satisfied() {
			ctrl.Finish()
		}

		// 4. verify timer expiry: mode reverted to unknown and battery switched back
		// to normal mode unless already applied in step 2
		site.batteryModeExternalTimer = site.batteryModeExternalTimer.Add(-time.Hour)
		if tc.expected != api.BatteryNormal {
			batCon.EXPECT().SetBatteryMode(api.BatteryNormal).Times(1)
		}
		site.updateBatteryMode(false, false, api.Rate{})

		assert.Equal(t, site.batteryModeExternal, api.BatteryUnknown)
		assert.True(t, site.batteryModeExternalTimer.IsZero(), "timer disabled")

		ctrl.Finish()
	}
}

// a mode set after the previous one expired, while the battery has not yet
// returned to normal, expires as well
func TestExternalBatteryModeExpiresAfterReset(t *testing.T) {
	ctrl := gomock.NewController(t)
	batCon := batteryControllerMock(ctrl)

	site := &Site{
		log: util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{}, api.Meter(&struct {
			api.Meter
			api.BatteryController
		}{BatteryController: batCon}))},
	}

	expire := func() {
		site.batteryModeExternalTimer = site.batteryModeExternalTimer.Add(-time.Hour)
	}

	assert.NoError(t, site.SetBatteryModeExternal(api.BatteryHoldDischarge))
	batCon.EXPECT().SetBatteryMode(api.BatteryHoldDischarge)
	site.updateBatteryMode(false, false, api.Rate{})

	// the mode expires, the timer is set until the battery returns to normal
	expire()
	site.expireBatteryModeExternal()
	assert.Equal(t, api.BatteryUnknown, site.GetBatteryModeExternal())
	assert.False(t, site.batteryModeExternalTimer.IsZero())

	// a new mode arrives while the timer is still set
	assert.NoError(t, site.SetBatteryModeExternal(api.BatteryCharge))
	batCon.EXPECT().SetBatteryMode(api.BatteryCharge)
	site.updateBatteryMode(false, false, api.Rate{})

	// the client stops calling
	expire()
	batCon.EXPECT().SetBatteryMode(api.BatteryNormal)
	site.updateBatteryMode(false, false, api.Rate{})

	assert.Equal(t, api.BatteryUnknown, site.GetBatteryModeExternal())
	assert.Equal(t, api.BatteryNormal, site.GetBatteryMode())
	assert.True(t, site.batteryModeExternalTimer.IsZero())
}

func TestForcedBatteryChargeLimits(t *testing.T) {
	limit := 80.0

	for _, tc := range []struct {
		internal, expected api.BatteryMode
		soc                float64
	}{
		{api.BatteryUnknown, api.BatteryCharge, 50},
		{api.BatteryUnknown, api.BatteryHoldDischarge, 90},

		{api.BatteryNormal, api.BatteryCharge, 50},
		{api.BatteryNormal, api.BatteryHoldDischarge, 90},

		{api.BatteryHoldDischarge, api.BatteryCharge, 50},
		{api.BatteryHoldDischarge, api.BatteryHoldDischarge, 90}, // TODO make this api.BatteryUnknown

		{api.BatteryCharge, api.BatteryUnknown, 50},
		{api.BatteryCharge, api.BatteryHoldDischarge, 90},
	} {
		t.Logf("%+v", tc)

		ctrl := gomock.NewController(t)

		var bat api.Meter
		batSoc := api.NewMockBattery(ctrl)
		batCon := batteryControllerMock(ctrl)
		batSocLimit := api.NewMockBatterySocLimiter(ctrl)

		bat = &struct {
			api.Meter
			api.Battery
			api.BatteryController
			api.BatterySocLimiter
		}{
			Meter:             bat,
			Battery:           batSoc,
			BatteryController: batCon,
			BatterySocLimiter: batSocLimit,
		}

		site := &Site{
			log:           util.NewLogger("foo"),
			batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{}, bat)},
			batteryMode:   tc.internal,
		}

		site.battery.Devices = []types.Measurement{batteryMeasurement(tc.soc, 0, limit)}

		if tc.expected != api.BatteryUnknown {
			batCon.EXPECT().SetBatteryMode(tc.expected).Times(1)
		}

		site.updateBatteryMode(true, false, api.Rate{})

		ctrl.Finish()
	}
}

func TestForcedBatteryDischargeLimits(t *testing.T) {
	reserve := 20.0

	for _, tc := range []struct {
		internal, expected api.BatteryMode
		soc                float64
	}{
		{api.BatteryUnknown, api.BatteryDischarge, 50},
		{api.BatteryUnknown, api.BatteryHoldDischarge, 10},

		{api.BatteryNormal, api.BatteryDischarge, 50},
		{api.BatteryNormal, api.BatteryHoldDischarge, 10},

		{api.BatteryHoldDischarge, api.BatteryDischarge, 50},
		{api.BatteryHoldDischarge, api.BatteryHoldDischarge, 10}, // TODO make this api.BatteryUnknown

		{api.BatteryDischarge, api.BatteryUnknown, 50},
		// steady-state re-validation: mode already Discharge and unchanged, reserve
		// reached mid-cycle; applyBatteryMode must still run to catch the reserve
		{api.BatteryDischarge, api.BatteryHoldDischarge, 10},
	} {
		t.Logf("%+v", tc)

		ctrl := gomock.NewController(t)

		var bat api.Meter
		batSoc := api.NewMockBattery(ctrl)
		batCon := batteryControllerMock(ctrl)
		batSocLimit := api.NewMockBatterySocLimiter(ctrl)

		bat = &struct {
			api.Meter
			api.Battery
			api.BatteryController
			api.BatterySocLimiter
		}{
			Meter:             bat,
			Battery:           batSoc,
			BatteryController: batCon,
			BatterySocLimiter: batSocLimit,
		}

		site := &Site{
			log:           util.NewLogger("foo"),
			batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{}, bat)},
			batteryMode:   tc.internal,
		}

		site.battery.Devices = []types.Measurement{batteryMeasurement(tc.soc, reserve, 0)}

		if tc.expected != api.BatteryUnknown {
			batCon.EXPECT().SetBatteryMode(tc.expected).Times(1)
		}

		site.updateBatteryMode(false, true, api.Rate{})

		ctrl.Finish()
	}
}

// TestBatteryDischargeHemsCurtailed ensures grid discharge stops but the battery
// keeps serving house load while the grid operator curtails production.
func TestBatteryDischargeHemsCurtailed(t *testing.T) {
	ctrl := gomock.NewController(t)

	var bat api.Meter
	batCon := batteryControllerMock(ctrl)

	bat = &struct {
		api.Meter
		api.BatteryController
	}{
		Meter:             bat,
		BatteryController: batCon,
	}

	curtailed := 60
	hems := api.NewMockHEMS(ctrl)
	hems.EXPECT().CurtailedPercent().Return(&curtailed).AnyTimes()
	hems.EXPECT().MaxConsumptionPower().Return(nil).AnyTimes()

	site := &Site{
		log:           util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{}, bat)},
		hems:          hems,
	}

	batCon.EXPECT().SetBatteryMode(api.BatteryNormal).Times(1)

	site.updateBatteryMode(false, true, api.Rate{})

	ctrl.Finish()
}

// TestBatteryGridChargePowerWithoutChargeMode ensures a battery that cannot be grid charged
// does not make the grid charge power unknown
func TestBatteryGridChargePowerWithoutChargeMode(t *testing.T) {
	ctrl := gomock.NewController(t)

	holdOnly := api.NewMockBatteryController(ctrl)
	holdOnly.EXPECT().BatteryModes().Return([]api.BatteryMode{api.BatteryNormal, api.BatteryHoldDischarge}).AnyTimes()

	site := &Site{
		log: util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{
			config.NewStaticDevice(config.Named{Name: "charge"}, api.Meter(&struct {
				api.Meter
				api.BatteryController
				api.BatteryPowerLimiter
			}{BatteryController: batteryControllerMock(ctrl), BatteryPowerLimiter: &mockBatteryPowerLimiter{charge: 5000}})),
			config.NewStaticDevice(config.Named{Name: "hold"}, api.Meter(&struct {
				api.Meter
				api.BatteryController
			}{BatteryController: holdOnly})),
		},
	}

	power, err := site.batteryGridChargePower()
	assert.NoError(t, err)
	assert.Equal(t, 5000.0, power)
}

// TestBatteryGridChargeCircuit guards that grid charging respects the limits of a metered root circuit:
// no start without headroom for the charge power limit, stop once over limit.
func TestBatteryGridChargeCircuit(t *testing.T) {
	const hold = api.BatteryHoldDischarge

	for _, tc := range []struct {
		name         string
		mode         api.BatteryMode // current site mode
		chargeLimit  float64         // battery charge power limit, 0 = no limiter
		gridCharge   float64         // battery grid charge power, 0 = not configured
		gridErr      bool            // grid charge power getter fails
		zeroLimit    bool            // limiter reports no charge power limit
		limitErr     bool            // charge power limit getter fails
		validated    float64         // circuit headroom granted for the start request
		circuitPower float64         // circuit power (limit 10 kW)
		discharge    float64         // battery power before the start
		maxCurrent   float64         // circuit current limit, 0 = none
		current      float64         // circuit current
		meterless    bool            // circuit power sums loadpoints only
		exempt       bool            // inverter limits its own grid import
		switched     time.Duration   // a loadpoint switched phases this long ago, 0 = no loadpoint
		higher       bool            // a higher ranked load waits for headroom
		overBudget   bool            // the running slot budget of the grid peak limit is exceeded
		sheddable    float64         // power lower ranked loadpoints can shed
		expect       api.BatteryMode
		expectApply  bool
	}{
		{name: "start with headroom", mode: api.BatteryNormal, chargeLimit: 5000, validated: 5000, expect: api.BatteryCharge, expectApply: true},
		{name: "start without headroom", mode: api.BatteryNormal, chargeLimit: 5000, validated: 3000, expect: hold, expectApply: true},
		{name: "start with grid charge power headroom", mode: api.BatteryNormal, chargeLimit: 18000, gridCharge: 5000, validated: 5000, expect: api.BatteryCharge, expectApply: true},
		{name: "start without grid charge power headroom", mode: api.BatteryNormal, gridCharge: 5000, validated: 3000, expect: hold, expectApply: true},
		{name: "no start on grid charge power error", mode: api.BatteryNormal, chargeLimit: 5000, gridErr: true, validated: 5000, expect: hold, expectApply: true},
		{name: "no start on charge power limit error", mode: api.BatteryNormal, chargeLimit: 5000, limitErr: true, validated: 5000, expect: hold, expectApply: true},
		{name: "start without headroom without meter", mode: api.BatteryNormal, chargeLimit: 5000, validated: 3000, meterless: true, expect: api.BatteryCharge, expectApply: true},
		{name: "no start with unknown power", mode: api.BatteryNormal, expect: hold, expectApply: true},
		{name: "no start with zero charge limit", mode: api.BatteryNormal, zeroLimit: true, expect: hold, expectApply: true},
		{name: "start without headroom for the load the battery covers", mode: api.BatteryNormal, chargeLimit: 5000, discharge: 3000, validated: 6000, expect: hold, expectApply: true},
		{name: "start with headroom for the load the battery covers", mode: api.BatteryNormal, chargeLimit: 5000, discharge: 3000, validated: 8000, expect: api.BatteryCharge, expectApply: true},
		{name: "restart needs headroom", mode: hold, chargeLimit: 4000, validated: 2000, expect: hold, expectApply: true},
		{name: "no restart with unknown power when over power", mode: hold, circuitPower: 12000, expect: hold, expectApply: true},
		{name: "stop when over power", mode: api.BatteryCharge, circuitPower: 12000, expect: hold, expectApply: true},
		{name: "keep charging within limit", mode: api.BatteryCharge, circuitPower: 8000, expect: api.BatteryCharge},
		{name: "keep charging over power without meter", mode: api.BatteryCharge, circuitPower: 12000, meterless: true, expect: api.BatteryCharge},
		{name: "start with current headroom", mode: api.BatteryNormal, chargeLimit: 5800, validated: 5800, maxCurrent: 34, current: 20, expect: api.BatteryCharge, expectApply: true},
		{name: "start without current headroom", mode: api.BatteryNormal, chargeLimit: 5800, validated: 5800, maxCurrent: 34, current: 32, expect: hold, expectApply: true},
		{name: "stop when over current", mode: api.BatteryCharge, circuitPower: 8000, maxCurrent: 34, current: 40, expect: hold, expectApply: true},
		{name: "keep charging over current without meter", mode: api.BatteryCharge, circuitPower: 8000, maxCurrent: 34, current: 40, meterless: true, expect: api.BatteryCharge},
		{name: "start without headroom when exempt", mode: api.BatteryNormal, chargeLimit: 5000, validated: 3000, exempt: true, expect: api.BatteryCharge, expectApply: true},
		{name: "keep charging over power when exempt", mode: api.BatteryCharge, circuitPower: 12000, exempt: true, expect: api.BatteryCharge},
		{name: "no start while loadpoint switches phases", mode: api.BatteryNormal, chargeLimit: 5000, validated: 5000, switched: 4 * time.Second, expect: hold, expectApply: true},
		{name: "start after phase switch completed", mode: api.BatteryNormal, chargeLimit: 5000, validated: 5000, switched: phaseSwitchDuration + time.Second, expect: api.BatteryCharge, expectApply: true},
		{name: "keep charging while loadpoint switches phases", mode: api.BatteryCharge, circuitPower: 8000, switched: 4 * time.Second, expect: api.BatteryCharge},
		{name: "stop when higher ranked load waits", mode: api.BatteryCharge, circuitPower: 8000, higher: true, expect: hold, expectApply: true},
		{name: "keep charging over slot budget", mode: api.BatteryCharge, circuitPower: 8000, overBudget: true, expect: api.BatteryCharge},
		{name: "keep charging over limit while loadpoints can shed", mode: api.BatteryCharge, circuitPower: 11000, sheddable: 2000, expect: api.BatteryCharge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			batCon := batteryControllerMock(ctrl)
			var bat api.Meter = &struct {
				api.Meter
				api.BatteryController
			}{BatteryController: batCon}
			if tc.chargeLimit > 0 || tc.zeroLimit {
				var err error
				if tc.limitErr {
					err = errors.New("read failed")
				}
				bat = &struct {
					api.Meter
					api.BatteryController
					api.BatteryPowerLimiter
				}{BatteryController: batCon, BatteryPowerLimiter: &mockBatteryPowerLimiter{charge: tc.chargeLimit, err: err}}
			}
			if tc.exempt {
				bat = &struct {
					api.Meter
					api.BatteryController
					api.BatteryPowerLimiter
					api.BatteryGridChargeExempt
				}{BatteryController: batCon, BatteryPowerLimiter: &mockBatteryPowerLimiter{charge: tc.chargeLimit}, BatteryGridChargeExempt: implement.BatteryGridChargeExempt(func() bool { return true })}
			}

			circuit := api.NewMockCircuit(ctrl)
			circuit.EXPECT().SetDemand(gomock.Any(), gomock.Any()).AnyTimes()
			circuit.EXPECT().EffectiveMaxPower().Return(10000.0).AnyTimes()
			circuit.EXPECT().GetChargePower().Return(tc.circuitPower).AnyTimes()
			circuit.EXPECT().HasMeter().Return(!tc.meterless).AnyTimes()
			circuit.EXPECT().GetMaxCurrent().Return(tc.maxCurrent).AnyTimes()
			circuit.EXPECT().GetMaxPhaseCurrent().Return(tc.current).AnyTimes()
			circuit.EXPECT().ValidateCurrent(gomock.Any(), 0.0, gomock.Any()).DoAndReturn(func(_ int, _, new float64) float64 {
				if tc.maxCurrent == 0 {
					return new
				}
				return min(new, max(0, tc.maxCurrent-tc.current))
			}).AnyTimes()
			if tc.gridCharge > 0 || tc.gridErr {
				bat = &struct {
					api.Meter
					api.BatteryController
					api.BatteryPowerLimiter
					api.BatteryGridChargeLimiter
				}{
					BatteryController:   batCon,
					BatteryPowerLimiter: &mockBatteryPowerLimiter{charge: tc.chargeLimit},
					BatteryGridChargeLimiter: implement.BatteryGridChargeLimiter(func() (float64, error) {
						if tc.gridErr {
							return 0, errors.New("read failed")
						}
						return tc.gridCharge, nil
					}),
				}
			}

			circuit.EXPECT().Sheddable(rankBattery).Return(tc.sheddable, 0.0).AnyTimes()
			circuit.EXPECT().Reserved(rankBattery).Return(map[bool]float64{true: 1000}[tc.higher], 0.0).AnyTimes()
			circuit.EXPECT().ValidatePower(rankBattery, 1.0, 1.0).Return(map[bool]float64{false: 1, true: 0}[tc.higher || tc.overBudget]).AnyTimes()
			circuit.EXPECT().ValidateCurrent(rankBattery, 1.0, 1.0).Return(1.0).AnyTimes()

			if power := cmp.Or(tc.gridCharge, tc.chargeLimit); power > 0 {
				circuit.EXPECT().ValidatePower(gomock.Any(), 0.0, power+tc.discharge).Return(tc.validated).AnyTimes()
			}

			site := &Site{
				log:           util.NewLogger("foo"),
				batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{}, bat)},
				circuit:       circuit,
				batteryMode:   tc.mode,
			}
			site.battery.Power = tc.discharge

			if tc.switched > 0 {
				clk := clock.NewMock()
				site.loadpoints = []*Loadpoint{nil, {log: util.NewLogger("lp"), clock: clk, phasesSwitched: clk.Now().Add(-tc.switched)}}
			}

			if tc.expectApply {
				batCon.EXPECT().SetBatteryMode(tc.expect).Times(1)
			}

			started := site.updateBatteryMode(true, false, api.Rate{})

			assert.Equal(t, tc.expect, site.GetBatteryMode())
			assert.Equal(t, !tc.meterless && !tc.exempt && tc.mode != api.BatteryCharge && tc.expect == api.BatteryCharge, started, "charging started")

			ctrl.Finish()
		})
	}
}

// TestBatteryGridChargeExemptMixed ensures an exempt battery is managed with a non-exempt one,
// but only the non-exempt charge power must fit the circuit to start
func TestBatteryGridChargeExemptMixed(t *testing.T) {
	ctrl := gomock.NewController(t)

	battery := func(charge float64, exempt bool) config.Device[api.Meter] {
		return config.NewStaticDevice(config.Named{}, api.Meter(&struct {
			api.Meter
			api.BatteryController
			api.BatteryPowerLimiter
			api.BatteryGridChargeExempt
		}{
			BatteryController:       batteryControllerMock(ctrl),
			BatteryPowerLimiter:     &mockBatteryPowerLimiter{charge: charge},
			BatteryGridChargeExempt: implement.BatteryGridChargeExempt(func() bool { return exempt }),
		}))
	}

	circuit := api.NewMockCircuit(ctrl)
	circuit.EXPECT().SetDemand(gomock.Any(), gomock.Any()).AnyTimes()
	circuit.EXPECT().HasMeter().Return(true).AnyTimes()

	site := &Site{
		log:           util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{battery(5000, true), battery(3000, false)},
		circuit:       circuit,
	}

	assert.True(t, site.batteryCircuitManaged())
	chargePower, err := site.batteryGridChargePower()
	assert.NoError(t, err)
	assert.Equal(t, 3000.0, chargePower)

	site.batteryMeters = site.batteryMeters[:1]
	assert.False(t, site.batteryCircuitManaged())
}

// TestBatteryGridDischargeEvFastCharging ensures grid discharge is held back while an EV
// is fast charging, regardless of the (opt-in, off by default) batteryDischargeControl
// toggle - forcing the battery to sell while an EV needs a fast charge is a materially
// worse outcome than the toggle's original, softer self-consumption case.
func TestBatteryGridDischargeEvFastCharging(t *testing.T) {
	lp := &Loadpoint{status: api.StatusC, mode: api.ModeNow}

	site := &Site{
		log:           util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{nil},
		loadpoints:    []*Loadpoint{lp},
	}

	res := site.requiredBatteryMode(false, true, api.Rate{})
	assert.Equal(t, api.BatteryHoldDischarge, res, "expected discharge to be held back for a fast charging EV")
}

// TestBatteryGridDischargeActive ensures the limit only acts once the experimental
// grid discharge setting is enabled.
func TestBatteryGridDischargeActive(t *testing.T) {
	limit := 0.2
	rate := api.Rate{Value: 0.3}

	site := &Site{
		log:                       util.NewLogger("foo"),
		batteryGridDischargeLimit: &limit,
	}

	assert.False(t, site.batteryGridDischargeActive(rate), "expected limit to be inert while grid discharge is disabled")

	site.batteryGridDischarge = true
	assert.True(t, site.batteryGridDischargeActive(rate), "expected limit to act once grid discharge is enabled")
}

// TestBatteryGridDischargeLimitRequiresOptIn ensures a limit cannot outlive the
// experimental grid discharge setting: it is refused while the setting is off and
// dropped when the setting is turned off.
func TestBatteryGridDischargeLimitRequiresOptIn(t *testing.T) {
	ctrl := gomock.NewController(t)

	var bat api.Meter = &struct {
		api.Meter
		api.BatteryController
	}{
		BatteryController: api.NewMockBatteryController(ctrl),
	}

	site := &Site{
		log:           util.NewLogger("foo"),
		batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{}, bat)},
	}

	limit := 0.2

	assert.ErrorIs(t, site.SetBatteryGridDischargeLimit(&limit), ErrBatteryGridDischargeNotAvailable)
	assert.Nil(t, site.GetBatteryGridDischargeLimit(), "expected limit to be refused while grid discharge is disabled")

	assert.NoError(t, site.SetBatteryGridDischarge(true))
	assert.NoError(t, site.SetBatteryGridDischargeLimit(&limit))
	assert.Equal(t, &limit, site.GetBatteryGridDischargeLimit())

	assert.NoError(t, site.SetBatteryGridDischarge(false))
	assert.Nil(t, site.GetBatteryGridDischargeLimit(), "expected limit to be dropped with grid discharge")
}

// TestEvFastChargingActiveDisabledLoadpoint guards against the nil entries
// Loadpoints() returns for disabled loadpoints
func TestEvFastChargingActiveDisabledLoadpoint(t *testing.T) {
	site := &Site{loadpoints: []*Loadpoint{nil}}

	assert.False(t, site.evFastChargingActive())
}

// TestFixedDemandModelledEnergyPlan guards that a vehicle without capacity counts as modelled
// while its energy plan has energy left
func TestFixedDemandModelledEnergyPlan(t *testing.T) {
	ctrl := gomock.NewController(t)

	v := api.NewMockVehicle(ctrl)
	v.EXPECT().Capacity().Return(0.0).AnyTimes()
	v.EXPECT().Phases().Return(0).AnyTimes()
	v.EXPECT().OnIdentified().Return(api.ActionConfig{}).AnyTimes()

	lp := NewLoadpoint(util.NewLogger("foo"), nil)
	lp.vehicle = v
	assert.False(t, lp.fixedDemandModelled())

	lp.planTime = time.Now().Add(time.Hour)
	lp.planEnergy = 5
	assert.True(t, lp.fixedDemandModelled())
}
