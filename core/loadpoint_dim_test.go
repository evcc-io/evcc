package core

import (
	"errors"
	"testing"
	"time"

	evbus "github.com/asaskevich/EventBus"
	"github.com/benbjohnson/clock"
	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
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
	lp.Update(0, 0, nil, nil, false, false, 0, nil, nil, &dimState{active: true})

	// unchanged decision is not re-applied
	dimmer.EXPECT().Dimmed().Return(true, nil)
	lp.Update(0, 0, nil, nil, false, false, 0, nil, nil, &dimState{active: true})

	// fallback while dimmed re-applies 0W
	dimmer.EXPECT().Dimmed().Return(true, nil)
	dimmer.EXPECT().Dim(true, 0.0).Return(nil)
	lp.Update(0, 0, nil, nil, false, false, 0, nil, nil, &dimState{active: true, fallback: true})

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
	lp.Update(0, 0, nil, nil, false, false, 0, nil, nil, &dimState{active: true})

	// undimmed device is left alone
	dimmer.EXPECT().Dimmed().Return(false, nil)
	lp.Update(0, 0, nil, nil, false, false, 0, nil, nil, &dimState{active: true})

	assert.True(t, ctrl.Satisfied())
}

// the dim decision must reach the charger even if the grid meter fails
func TestLoadpointDimWithoutGrid(t *testing.T) {
	for _, tc := range []struct {
		name    string
		dim     *dimState
		dimmed  bool
		readErr error
		dimErr  error
		write   *bool // expected dim command
		disable bool  // expected circuit limit
	}{
		{"dim", &dimState{active: true}, false, nil, nil, new(true), false},
		{"dim failed", &dimState{active: true}, false, nil, errors.New("foo"), new(true), false},
		{"release", &dimState{}, true, nil, nil, new(false), true},
		{"not dimmed", &dimState{}, false, nil, nil, nil, true},
		{"no decision", nil, false, nil, nil, nil, true},
		{"no decision, dimmed", nil, true, nil, nil, nil, false},
		{"unavailable", &dimState{active: true}, false, api.ErrNotAvailable, nil, nil, true},
		{"read failed", &dimState{active: true}, false, errors.New("foo"), nil, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			chg := api.NewMockCharger(ctrl)
			dimmer := api.NewMockDimmer(ctrl)
			dimmer.EXPECT().DimPower().Return(4200.0).AnyTimes()
			dimmer.EXPECT().Dimmed().Return(tc.dimmed, tc.readErr)
			if tc.write != nil {
				dimmer.EXPECT().Dim(*tc.write, gomock.Any()).Return(tc.dimErr)
			}
			if tc.disable {
				chg.EXPECT().Enable(false).Return(nil)
			}

			// overloaded circuit
			c := api.NewMockCircuit(ctrl)
			c.EXPECT().ValidateCurrent(gomock.Any(), gomock.Any()).Return(0.0).AnyTimes()
			c.EXPECT().ValidatePower(gomock.Any(), gomock.Any()).Return(0.0).AnyTimes()

			lp := meterlessLoadpoint(&struct {
				api.Charger
				api.Dimmer
			}{chg, dimmer}, c, api.StatusC, 16)

			site := &Site{
				log:       util.NewLogger("foo"),
				dimState:  tc.dim,
				gridMeter: config.NewStaticDevice(config.Named{}, api.Meter(&failingGridMeter{err: backoff.Permanent(errors.New("foo"))})),
				tariffs:   new(tariff.Tariffs),
				stats:     &Stats{updated: time.Now()},
			}
			site.update(lp)

			assert.Equal(t, !tc.disable, lp.enabled)
		})
	}
}
