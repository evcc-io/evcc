package core

import (
	"errors"
	"testing"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/circuit"
	"github.com/evcc-io/evcc/core/prioritizer"
	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

type failingGridMeter struct {
	current float64
	err     error
}

func (m *failingGridMeter) CurrentPower() (float64, error) {
	return 3 * 230 * m.current, m.err
}

func (m *failingGridMeter) Currents() (float64, float64, float64, error) {
	return m.current, m.current, m.current, m.err
}

type dimmableCharger struct {
	api.Charger
	api.Dimmer
}

// circuit limits must reach the charger even if the grid meter fails
func TestCircuitLimitWithoutGridMeter(t *testing.T) {
	for _, tc := range []struct {
		name       string
		timeout    time.Duration
		maxCurrent float64
		dimmed     bool
		offered    float64 // expected, 0 for disabled
	}{
		{"timed out", time.Nanosecond, 32, false, 0},
		{"within timeout", time.Hour, 32, false, 16},
		{"within timeout, full circuit", time.Hour, 16, false, 16},
		{"within timeout, over limit", time.Hour, 14, false, 14},
		{"timed out, dimmed", time.Nanosecond, 32, true, 16},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			meter := &failingGridMeter{current: 16}

			c, err := circuit.New(util.NewLogger("circuit"), "main", tc.maxCurrent, 0, meter, tc.timeout)
			require.NoError(t, err)
			require.NoError(t, c.Update(nil))

			chg := api.NewMockCharger(ctrl)
			dimmer := api.NewMockDimmer(ctrl)
			dimmer.EXPECT().Dimmed().Return(tc.dimmed, nil).AnyTimes()

			switch tc.offered {
			case 16: // unchanged
			case 0:
				chg.EXPECT().Enable(false).Return(nil)
			default:
				chg.EXPECT().MaxCurrent(int64(tc.offered)).Return(nil)
			}

			lp := meterlessLoadpoint(dimmableCharger{chg, dimmer}, c, api.StatusC, 16)

			site := NewSite()
			site.circuit = c
			site.gridMeter = config.NewStaticDevice(config.Named{}, api.Meter(meter))
			site.loadpoints = []*Loadpoint{lp}
			site.tariffs = new(tariff.Tariffs)
			site.stats = &Stats{updated: time.Now()}
			site.prioritizer = prioritizer.New(nil)

			meter.err = backoff.Permanent(errors.New("no route to host"))
			site.update(lp)

			assert.Equal(t, tc.offered, lp.offeredCurrent)
			assert.Equal(t, tc.offered > 0, lp.enabled)
		})
	}
}

type measuringMeter struct {
	power, current float64
}

func (m *measuringMeter) CurrentPower() (float64, error) {
	return m.power, nil
}

func (m *measuringMeter) Currents() (float64, float64, float64, error) {
	return m.current, m.current, m.current, nil
}

func TestCircuitPowerLimitWithoutGridMeter(t *testing.T) {
	for _, tc := range []struct {
		name           string
		maxPower       float64
		chargePower    float64
		measuredPhases int
		offered        int64 // expected
	}{
		{"charge power above nominal", 11200, 3 * 240 * 16, 3, 15},
		{"outdated measured phases", 6000, 3 * 230 * 16, 1, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			c, err := circuit.New(util.NewLogger("circuit"), "main", 0, tc.maxPower, nil, 0)
			require.NoError(t, err)

			chg := api.NewMockCharger(ctrl)
			chg.EXPECT().MaxCurrent(tc.offered).Return(nil)

			lp := meterlessLoadpoint(chg, c, api.StatusC, 16)
			lp.chargeMeter = newChargeMeter(&measuringMeter{tc.chargePower, 16})
			lp.phases = 3
			lp.measuredPhases = tc.measuredPhases

			grid := &failingGridMeter{err: backoff.Permanent(errors.New("no route to host"))}

			site := NewSite()
			site.circuit = c
			site.gridMeter = config.NewStaticDevice(config.Named{}, api.Meter(grid))
			site.loadpoints = []*Loadpoint{lp}
			site.tariffs = new(tariff.Tariffs)
			site.stats = &Stats{updated: time.Now()}
			site.prioritizer = prioritizer.New(nil)

			site.update(lp)

			assert.Equal(t, float64(tc.offered), lp.offeredCurrent)
		})
	}
}
