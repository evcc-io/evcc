package core

import (
	"testing"

	evbus "github.com/asaskevich/EventBus"
	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

func TestLoadpointDim(t *testing.T) {
	ctrl := gomock.NewController(t)

	dimmer := api.NewMockDimmer(ctrl)
	charger := &struct {
		*api.MockCharger
		api.Dimmer
	}{api.NewMockCharger(ctrl), dimmer}
	charger.MockCharger.EXPECT().Enabled().Return(false, nil).AnyTimes()

	lp := &Loadpoint{
		log:         util.NewLogger("foo"),
		bus:         evbus.New(),
		clock:       clock.NewMock(),
		charger:     charger,
		chargeMeter: newChargeMeter(&Null{}),
		chargeRater: &Null{},
		chargeTimer: &Null{},
		wakeUpTimer: NewTimer(),
		minCurrent:  minA,
		maxCurrent:  maxA,
		phases:      1,
	}
	attachListeners(t, lp)

	dimmer.EXPECT().DimPower().Return(4200.0).AnyTimes()

	// dim with residual power
	dimmer.EXPECT().Dimmed().Return(false, nil)
	dimmer.EXPECT().Dim(true, 4200.0).Return(nil)
	lp.Update(new(0.0), 0, nil, nil, false, false, 0, nil, nil, &dimState{active: true})

	// unchanged decision is not re-applied
	dimmer.EXPECT().Dimmed().Return(true, nil)
	lp.Update(new(0.0), 0, nil, nil, false, false, 0, nil, nil, &dimState{active: true})

	// fallback while dimmed re-applies 0W
	dimmer.EXPECT().Dimmed().Return(true, nil)
	dimmer.EXPECT().Dim(true, 0.0).Return(nil)
	lp.Update(new(0.0), 0, nil, nil, false, false, 0, nil, nil, &dimState{active: true, fallback: true})

	assert.True(t, ctrl.Satisfied())
}

// A negative dim power exempts the loadpoint from dimming and releases it.
func TestLoadpointDimExempt(t *testing.T) {
	ctrl := gomock.NewController(t)

	dimmer := api.NewMockDimmer(ctrl)
	charger := &struct {
		*api.MockCharger
		api.Dimmer
	}{api.NewMockCharger(ctrl), dimmer}
	charger.MockCharger.EXPECT().Enabled().Return(false, nil).AnyTimes()
	charger.MockCharger.EXPECT().Status().Return(api.StatusA, nil).AnyTimes()

	lp := &Loadpoint{
		log:         util.NewLogger("foo"),
		bus:         evbus.New(),
		clock:       clock.NewMock(),
		charger:     charger,
		chargeMeter: newChargeMeter(&Null{}),
		chargeRater: &Null{},
		chargeTimer: &Null{},
		wakeUpTimer: NewTimer(),
		minCurrent:  minA,
		maxCurrent:  maxA,
		phases:      1,
	}
	attachListeners(t, lp)

	dimmer.EXPECT().DimPower().Return(-1.0).AnyTimes()

	// dimmed device is released
	dimmer.EXPECT().Dimmed().Return(true, nil)
	dimmer.EXPECT().Dim(false, 0.0).Return(nil)
	lp.Update(new(0.0), 0, nil, nil, false, false, 0, nil, nil, &dimState{active: true})

	// undimmed device is left alone
	dimmer.EXPECT().Dimmed().Return(false, nil)
	lp.Update(new(0.0), 0, nil, nil, false, false, 0, nil, nil, &dimState{active: true})

	assert.True(t, ctrl.Satisfied())
}

// A device shared with another loadpoint may already report the dim state written by it.
func TestLoadpointDimShared(t *testing.T) {
	ctrl := gomock.NewController(t)

	dimmer := api.NewMockDimmer(ctrl)
	charger := &struct {
		*api.MockCharger
		api.Dimmer
	}{api.NewMockCharger(ctrl), dimmer}
	charger.MockCharger.EXPECT().Enabled().Return(false, nil).AnyTimes()
	charger.MockCharger.EXPECT().Status().Return(api.StatusA, nil).AnyTimes()

	lp := &Loadpoint{
		log:         util.NewLogger("foo"),
		bus:         evbus.New(),
		clock:       clock.NewMock(),
		charger:     charger,
		chargeMeter: newChargeMeter(&Null{}),
		chargeRater: &Null{},
		chargeTimer: &Null{},
		wakeUpTimer: NewTimer(),
		minCurrent:  minA,
		maxCurrent:  maxA,
		phases:      1,
	}
	attachListeners(t, lp)

	paramC := make(chan util.Param, 100)
	lp.uiChan = paramC

	// expectDimmed asserts the dimmed state published by the last update
	expectDimmed := func(expected bool) {
		t.Helper()

		var published []any
		for len(paramC) > 0 {
			if p := <-paramC; p.Key == keys.Dimmed {
				published = append(published, p.Val)
			}
		}
		assert.Equal(t, []any{expected}, published)
	}

	dimmer.EXPECT().DimPower().Return(0.0).AnyTimes()

	for range 2 {
		// already dimmed by the other loadpoint, dim is still applied once
		dimmer.EXPECT().Dimmed().Return(true, nil)
		dimmer.EXPECT().Dim(true, 0.0).Return(nil)
		lp.Update(0, 0, nil, nil, false, false, 0, nil, nil, &dimState{active: true})
		expectDimmed(true)

		dimmer.EXPECT().Dimmed().Return(true, nil)
		lp.Update(0, 0, nil, nil, false, false, 0, nil, nil, &dimState{active: true})
		expectDimmed(true)

		// already released by the other loadpoint
		dimmer.EXPECT().Dimmed().Return(false, nil)
		lp.Update(0, 0, nil, nil, false, false, 0, nil, nil, &dimState{active: false})
		expectDimmed(false)
	}

	assert.True(t, ctrl.Satisfied())
}
