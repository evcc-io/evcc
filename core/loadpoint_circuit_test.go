package core

import (
	"errors"
	"testing"
	"time"

	evbus "github.com/asaskevich/EventBus"
	"github.com/benbjohnson/clock"
	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/circuit"
	"github.com/evcc-io/evcc/core/wrapper"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// meterlessLoadpoint returns a loadpoint with a wrapped charge meter, i.e. without
// measured currents
func meterlessLoadpoint(chg api.Charger, c api.Circuit, status api.ChargeStatus, offered float64) *Loadpoint {
	return &Loadpoint{
		log:            util.NewLogger("lp"),
		bus:            evbus.New(),
		clock:          clock.New(),
		charger:        chg,
		chargeMeter:    newChargeMeter(new(wrapper.ChargeMeter)),
		circuit:        c,
		wakeUpTimer:    NewTimer(),
		status:         status,
		offeredCurrent: offered,
		enabled:        true,
		minCurrent:     6,
		maxCurrent:     16,
		phases:         1,
	}
}

// siteCycle samples the loadpoints and updates the circuit, in the order site.update does
func siteCycle(t *testing.T, c api.Circuit, lps ...*Loadpoint) {
	t.Helper()

	loads := make([]api.CircuitLoad, 0, len(lps))
	for _, lp := range lps {
		lp.UpdateChargePowerAndCurrents()
		loads = append(loads, lp)
	}

	require.NoError(t, c.Update(loads))
}

// a loadpoint that has been offered current but is not charging yet must not be
// blocked by its own offer
func TestSetLimitDeadlockPrevention(t *testing.T) {
	ctrl := gomock.NewController(t)

	c, err := circuit.New(util.NewLogger("circuit"), "main", 16, 0, nil, 0)
	require.NoError(t, err)

	chg := api.NewMockCharger(ctrl)
	lp := meterlessLoadpoint(chg, c, api.StatusB, 10)

	siteCycle(t, c, lp)
	assert.Equal(t, 10.0, c.GetMaxPhaseCurrent(), "offer is reserved")

	chg.EXPECT().MaxCurrent(int64(16)).Return(nil)

	require.NoError(t, lp.setLimit(16))
	assert.Equal(t, 16.0, lp.offeredCurrent)
}

// an increase is capped at the remaining circuit headroom
func TestSetLimitWithMeterlessCircuitAndMeterlessCharger(t *testing.T) {
	ctrl := gomock.NewController(t)

	c, err := circuit.New(util.NewLogger("circuit"), "main", 12, 0, nil, 0)
	require.NoError(t, err)

	chg := api.NewMockCharger(ctrl)
	lp := meterlessLoadpoint(chg, c, api.StatusB, 10)

	siteCycle(t, c, lp)

	chg.EXPECT().MaxCurrent(int64(12)).Return(nil)

	require.NoError(t, lp.setLimit(16))
	assert.Equal(t, 12.0, lp.offeredCurrent)
}

// an offered but not yet drawn current stays reserved, the charger may start any time
func TestSetLimitMeterlessReservesOffer(t *testing.T) {
	ctrl := gomock.NewController(t)

	c, err := circuit.New(util.NewLogger("circuit"), "main", 16, 0, nil, 0)
	require.NoError(t, err)

	lp1 := meterlessLoadpoint(api.NewMockCharger(ctrl), c, api.StatusB, 16)
	chg2 := api.NewMockCharger(ctrl)
	lp2 := meterlessLoadpoint(chg2, c, api.StatusB, 0)

	siteCycle(t, c, lp1, lp2)

	chg2.EXPECT().Enable(false).Return(nil)

	require.NoError(t, lp2.setLimit(16))
	assert.False(t, lp2.enabled)
	assert.Equal(t, 0.0, lp2.offeredCurrent)
}

// once both loadpoints charge the circuit limit applies again
func TestSetLimitMeterlessBothCharging(t *testing.T) {
	ctrl := gomock.NewController(t)

	c, err := circuit.New(util.NewLogger("circuit"), "main", 16, 0, nil, 0)
	require.NoError(t, err)

	lp1 := meterlessLoadpoint(api.NewMockCharger(ctrl), c, api.StatusC, 16)
	chg2 := api.NewMockCharger(ctrl)
	lp2 := meterlessLoadpoint(chg2, c, api.StatusC, 16)

	siteCycle(t, c, lp1, lp2)
	assert.Equal(t, 32.0, c.GetMaxPhaseCurrent())

	chg2.EXPECT().Enable(false).Return(nil)

	require.NoError(t, lp2.setLimit(16))
	assert.Equal(t, 0.0, lp2.offeredCurrent)
}

// A charging loadpoint measuring below its offer on a full circuit keeps its min current
func TestSetLimitCircuitKeepsMinCurrent(t *testing.T) {
	for _, tc := range []struct {
		name     string
		headroom float64 // circuit headroom beyond the measured current
		status   api.ChargeStatus
		disable  bool
	}{
		{"within limits", 0, api.StatusC, false},
		{"over limit", -2, api.StatusC, true},
		{"not charging", 0, api.StatusB, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			charger := api.NewMockCharger(ctrl)
			circuit := api.NewMockCircuit(ctrl)

			circuit.EXPECT().ValidateCurrent(gomock.Any(), gomock.Any()).DoAndReturn(func(old, new float64) float64 {
				return min(new, max(0, old+tc.headroom))
			}).AnyTimes()
			circuit.EXPECT().ValidatePower(gomock.Any(), gomock.Any()).DoAndReturn(func(_, new float64) float64 {
				return new
			}).AnyTimes()

			lp := &Loadpoint{
				log:            util.NewLogger("foo"),
				bus:            evbus.New(),
				clock:          clock.New(),
				charger:        charger,
				circuit:        circuit,
				wakeUpTimer:    NewTimer(),
				minCurrent:     6,
				maxCurrent:     16,
				phases:         3,
				status:         tc.status,
				enabled:        true,
				offeredCurrent: 6,
				chargeCurrents: []float64{5.9, 5.9, 5.9},
			}

			if tc.disable {
				charger.EXPECT().Enable(false).Return(nil)
			}

			require.NoError(t, lp.setLimit(16))
			require.Equal(t, !tc.disable, lp.enabled)
		})
	}
}

// chargingMeter draws slightly less than the charger offers, plus home load
type chargingMeter struct {
	offered, home float64
	err           error
}

func (m *chargingMeter) current() float64 {
	return m.home + max(0, m.offered-0.7)
}

func (m *chargingMeter) CurrentPower() (float64, error) {
	return 230 * m.current(), m.err
}

func (m *chargingMeter) Currents() (float64, float64, float64, error) {
	return m.current(), 0, 0, m.err
}

// while the circuit meter fails the last reading must not be applied repeatedly
func TestSetLimitCircuitMeterFailure(t *testing.T) {
	for _, tc := range []struct {
		name     string
		home     float64
		expected float64
	}{
		{"within limit", 0, 16},
		{"full circuit", 4.7, 15},
		{"overload is reduced once", 10, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			charge := &chargingMeter{offered: 16}
			meter := &chargingMeter{offered: 16, home: tc.home}

			c, err := circuit.New(util.NewLogger("circuit"), "main", 20, 0, meter, time.Hour)
			require.NoError(t, err)

			chg := api.NewMockCharger(ctrl)
			chg.EXPECT().MaxCurrent(gomock.Any()).DoAndReturn(func(current int64) error {
				charge.offered = float64(current)
				return nil
			}).AnyTimes()

			lp := meterlessLoadpoint(chg, c, api.StatusC, 16)
			lp.chargeMeter = newChargeMeter(charge)

			siteCycle(t, c, lp)
			meter.err = backoff.Permanent(errors.New("offline"))

			for range 6 {
				require.NoError(t, lp.setLimit(16))
				lp.UpdateChargePowerAndCurrents()
				require.Error(t, c.Update([]api.CircuitLoad{lp}))
			}

			assert.True(t, lp.enabled)
			assert.Equal(t, tc.expected, lp.offeredCurrent)
		})
	}
}
