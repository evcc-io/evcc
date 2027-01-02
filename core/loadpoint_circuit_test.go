package core

import (
	"errors"
	"fmt"
	"testing"
	"time"

	evbus "github.com/asaskevich/EventBus"
	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/circuit"
	"github.com/evcc-io/evcc/core/wrapper"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/grid"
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

// A vehicle using more phases than configured must not exceed the circuit power limit
func TestSetLimitCircuitMeasuredPhases(t *testing.T) {
	for _, tc := range []struct {
		phases   int
		currents []float64
		maxPower float64
		expected int64
	}{
		{2, []float64{16, 16, 0}, 5000, 10},  // 5000W / (2 * 230V) = 10.9A
		{3, []float64{16, 16, 16}, 8000, 11}, // 8000W / (3 * 230V) = 11.6A
	} {
		t.Run(fmt.Sprintf("%dp", tc.phases), func(t *testing.T) {
			ctrl := gomock.NewController(t)

			c, err := circuit.New(util.NewLogger("circuit"), "main", 0, tc.maxPower, nil, 0)
			require.NoError(t, err)

			vehicle := api.NewMockVehicle(ctrl)
			vehicle.EXPECT().Phases().Return(1).AnyTimes()
			vehicle.EXPECT().OnIdentified().AnyTimes()

			charger := api.NewMockCharger(ctrl)
			charger.EXPECT().MaxCurrent(tc.expected).Return(nil)

			lp := meterlessLoadpoint(charger, c, api.StatusC, 16)
			lp.vehicle = vehicle
			lp.phases = 3
			lp.chargePower = grid.CurrentToPower(16, tc.phases)
			lp.chargeCurrents = tc.currents

			lp.phasesFromChargeCurrents()
			require.NoError(t, c.Update([]api.CircuitLoad{lp}))
			require.NoError(t, lp.setLimit(16))
		})
	}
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
			circuit.EXPECT().SetDemand(gomock.Any(), gomock.Any()).AnyTimes()

			circuit.EXPECT().ValidateCurrent(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ int, old, new float64) float64 {
				return min(new, max(0, old+tc.headroom))
			}).AnyTimes()
			circuit.EXPECT().ValidatePower(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ int, _, new float64) float64 {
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

// A now mode loadpoint blocked by a full circuit makes a lower ranked smart loadpoint pause, then starts
func TestSetLimitCircuitRankedDemand(t *testing.T) {
	ctrl := gomock.NewController(t)

	c, err := circuit.New(util.NewLogger("circuit"), "main", 20, 0, nil, 0)
	require.NoError(t, err)

	flexChg := api.NewMockCharger(ctrl)
	flex := meterlessLoadpoint(flexChg, c, api.StatusC, 16)

	fixedChg := api.NewMockCharger(ctrl)
	fixed := meterlessLoadpoint(fixedChg, c, api.StatusB, 0)
	fixed.enabled = false
	fixed.mode = api.ModeNow

	siteCycle(t, c, flex, fixed)
	require.Equal(t, 16.0, c.GetMaxPhaseCurrent())
	require.NoError(t, flex.setLimit(16))

	// blocked, reserves its request
	require.NoError(t, fixed.setLimit(16))
	assert.False(t, fixed.enabled)

	// sheds the reserved current
	flexChg.EXPECT().Enable(false).Return(nil)
	require.NoError(t, flex.setLimit(16))
	assert.False(t, flex.enabled)

	siteCycle(t, c, flex, fixed)

	fixedChg.EXPECT().MaxCurrent(int64(16)).Return(nil)
	fixedChg.EXPECT().Enable(true).Return(nil)
	require.NoError(t, fixed.setLimit(16))
	assert.True(t, fixed.enabled)

	// stays paused while the fixed loadpoint ramps up
	siteCycle(t, c, flex, fixed)
	require.NoError(t, flex.setLimit(16))
	assert.False(t, flex.enabled)
}

// Among loadpoints of the same tier the higher priority one is served first
func TestSetLimitCircuitPriority(t *testing.T) {
	ctrl := gomock.NewController(t)

	c, err := circuit.New(util.NewLogger("circuit"), "main", 20, 0, nil, 0)
	require.NoError(t, err)

	lowChg := api.NewMockCharger(ctrl)
	low := meterlessLoadpoint(lowChg, c, api.StatusC, 16)
	low.mode = api.ModeNow
	low.priority = 1

	high := meterlessLoadpoint(api.NewMockCharger(ctrl), c, api.StatusB, 0)
	high.enabled = false
	high.mode = api.ModeNow
	high.priority = 2

	siteCycle(t, c, low, high)
	require.NoError(t, low.setLimit(16))

	require.NoError(t, high.setLimit(6))
	assert.False(t, high.enabled)

	lowChg.EXPECT().MaxCurrent(int64(14)).Return(nil)
	require.NoError(t, low.setLimit(16))
	assert.True(t, low.enabled, "keeps charging at reduced current")
}

// A granted loadpoint with measured currents keeps its grant against a lower ranked loadpoint until it draws it
func TestSetLimitCircuitPendingGrant(t *testing.T) {
	ctrl := gomock.NewController(t)

	c, err := circuit.New(util.NewLogger("circuit"), "main", 20, 0, nil, 0)
	require.NoError(t, err)

	flex := meterlessLoadpoint(api.NewMockCharger(ctrl), c, api.StatusB, 0)
	flex.enabled = false

	fixedChg := api.NewMockCharger(ctrl)
	fixed := meterlessLoadpoint(fixedChg, c, api.StatusB, 0)
	fixed.enabled = false
	fixed.mode = api.ModeNow
	fixed.chargeCurrents = []float64{0, 0, 0}

	loads := []api.CircuitLoad{flex, fixed}
	require.NoError(t, c.Update(loads))

	fixedChg.EXPECT().MaxCurrent(int64(16)).Return(nil)
	fixedChg.EXPECT().Enable(true).Return(nil)
	require.NoError(t, fixed.setLimit(16))
	assert.True(t, fixed.enabled)

	// the vehicle has not ramped up, the circuit still measures no load
	require.NoError(t, c.Update(loads))
	require.Zero(t, c.GetMaxPhaseCurrent())

	require.NoError(t, flex.setLimit(16))
	assert.False(t, flex.enabled, "grant is not offered twice")
}

// A vehicle that left its offer unused loses it on a full circuit without reserving it again,
// a pending phase switch does not count as unused
func TestSetLimitCircuitDeclinedOffer(t *testing.T) {
	for _, switching := range []bool{false, true} {
		ctrl := gomock.NewController(t)

		c, err := circuit.New(util.NewLogger("circuit"), "main", 20, 0, nil, 0)
		require.NoError(t, err)

		flex := meterlessLoadpoint(api.NewMockCharger(ctrl), c, api.StatusC, 16)

		fixedChg := api.NewMockCharger(ctrl)
		fixed := meterlessLoadpoint(fixedChg, c, api.StatusB, 16)
		fixed.mode = api.ModeNow
		fixed.chargeCurrents = []float64{0, 0, 0}
		if switching {
			fixed.phasesSwitched = fixed.clock.Now()
		}

		require.NoError(t, c.Update([]api.CircuitLoad{flex, fixed}))
		c.SetDemand(flex, api.CircuitDemand{Phases: 1})

		fixedChg.EXPECT().Enable(false).Return(nil)
		require.NoError(t, fixed.setLimit(16))
		assert.False(t, fixed.enabled)

		_, reserved := c.Reserved(0)
		assert.Equal(t, map[bool]float64{true: 16}[switching], reserved, "switching %t", switching)
	}
}

// A vehicle without measured currents that draws less than its offer does not reserve the current denied to it
func TestSetLimitCircuitSelfLimiting(t *testing.T) {
	for _, tc := range []struct {
		drawn, reserved float64
	}{
		{8, 0},
		{10, 6}, // the denied request
	} {
		ctrl := gomock.NewController(t)

		c, err := circuit.New(util.NewLogger("circuit"), "main", 26, 0, nil, 0)
		require.NoError(t, err)

		flex := meterlessLoadpoint(api.NewMockCharger(ctrl), c, api.StatusC, 16)

		m := new(wrapper.ChargeMeter)
		m.SetPower(grid.CurrentToPower(tc.drawn, 1))
		fixed := meterlessLoadpoint(api.NewMockCharger(ctrl), c, api.StatusC, 10)
		fixed.chargeMeter = newChargeMeter(m)
		fixed.mode = api.ModeNow

		siteCycle(t, c, flex, fixed)
		require.NoError(t, flex.setLimit(16))
		require.NoError(t, fixed.setLimit(16))

		_, reserved := c.Reserved(0)
		assert.InDelta(t, tc.reserved, reserved, 1e-6, "drawn %.0fA", tc.drawn)
	}
}

// A loadpoint whose rank dropped is not capped by the grant it reserved at its old rank
func TestSetLimitCircuitRankDrop(t *testing.T) {
	ctrl := gomock.NewController(t)

	c, err := circuit.New(util.NewLogger("circuit"), "main", 20, 0, nil, 0)
	require.NoError(t, err)

	chg := api.NewMockCharger(ctrl)
	lp := meterlessLoadpoint(chg, c, api.StatusB, 0)
	lp.enabled = false
	lp.mode = api.ModeNow
	lp.chargeCurrents = []float64{0, 0, 0}

	loads := []api.CircuitLoad{lp}
	require.NoError(t, c.Update(loads))

	chg.EXPECT().MaxCurrent(int64(16)).Return(nil)
	chg.EXPECT().Enable(true).Return(nil)
	require.NoError(t, lp.setLimit(16))

	_, reserved := c.Reserved(0)
	require.Equal(t, 16.0, reserved)

	lp.mode = api.ModePV
	require.NoError(t, c.Update(loads))
	require.NoError(t, lp.setLimit(16))
	assert.True(t, lp.enabled)
}

// Always charge outranks a flexible loadpoint for its min current only
func TestSetLimitCircuitAlwaysCharge(t *testing.T) {
	ctrl := gomock.NewController(t)

	c, err := circuit.New(util.NewLogger("circuit"), "main", 20, 0, nil, 0)
	require.NoError(t, err)

	flexChg := api.NewMockCharger(ctrl)
	flex := meterlessLoadpoint(flexChg, c, api.StatusC, 16)

	always := meterlessLoadpoint(api.NewMockCharger(ctrl), c, api.StatusB, 0)
	always.enabled = false
	always.alwaysCharge = api.AlwaysChargeOn

	siteCycle(t, c, flex, always)
	require.NoError(t, flex.setLimit(16))

	require.NoError(t, always.setLimit(16))
	assert.False(t, always.enabled)

	_, reserved := c.Reserved(0)
	assert.Equal(t, 6.0, reserved, "min current")

	flexChg.EXPECT().MaxCurrent(int64(14)).Return(nil)
	require.NoError(t, flex.setLimit(16))
	assert.True(t, flex.enabled, "keeps charging at reduced current")
}

// A charger that fails to enable does not extend the reservation of its grant
func TestSetLimitCircuitGrantNotExtended(t *testing.T) {
	ctrl := gomock.NewController(t)

	c, err := circuit.New(util.NewLogger("circuit"), "main", 20, 0, nil, 0)
	require.NoError(t, err)

	clk := clock.NewMock()
	chg := api.NewMockCharger(ctrl)
	lp := meterlessLoadpoint(chg, c, api.StatusB, 0)
	lp.clock = clk
	lp.enabled = false
	lp.mode = api.ModeNow
	lp.chargeCurrents = []float64{0, 0, 0}

	require.NoError(t, c.Update([]api.CircuitLoad{lp}))

	chg.EXPECT().MaxCurrent(int64(16)).Return(errors.New("rejected")).Times(2)
	require.Error(t, lp.setLimit(16))

	_, reserved := c.Reserved(0)
	require.Equal(t, 16.0, reserved)

	clk.Add(2 * chargerSwitchDuration)
	require.Error(t, lp.setLimit(16))

	_, reserved = c.Reserved(0)
	assert.Zero(t, reserved)
}

// A granted loadpoint without measured currents keeps its grant until it draws power
func TestSetLimitCircuitPendingGrantPower(t *testing.T) {
	ctrl := gomock.NewController(t)

	c, err := circuit.New(util.NewLogger("circuit"), "main", 0, 5000, nil, 0)
	require.NoError(t, err)

	flex := meterlessLoadpoint(api.NewMockCharger(ctrl), c, api.StatusB, 0)
	flex.enabled = false

	fixedChg := api.NewMockCharger(ctrl)
	fixed := meterlessLoadpoint(fixedChg, c, api.StatusB, 0)
	fixed.enabled = false
	fixed.mode = api.ModeNow

	loads := []api.CircuitLoad{flex, fixed}
	require.NoError(t, c.Update(loads))

	fixedChg.EXPECT().MaxCurrent(int64(16)).Return(nil)
	fixedChg.EXPECT().Enable(true).Return(nil)
	require.NoError(t, fixed.setLimit(16))

	// the vehicle has not ramped up, the circuit still measures no load
	require.NoError(t, c.Update(loads))
	require.Zero(t, c.GetChargePower())

	require.NoError(t, flex.setLimit(16))
	assert.False(t, flex.enabled, "grant is not offered twice")
}

// A now mode vehicle that draws less than requested makes a lower ranked loadpoint pause once, not over and over
func TestSetLimitCircuitSelfLimitingCycles(t *testing.T) {
	const vehicleMax = 10.0

	ctrl := gomock.NewController(t)

	c, err := circuit.New(util.NewLogger("circuit"), "main", 20, 0, nil, 0)
	require.NoError(t, err)

	clk := clock.NewMock()
	newLoadpoint := func() *Loadpoint {
		chg := api.NewMockCharger(ctrl)
		chg.EXPECT().MaxCurrent(gomock.Any()).Return(nil).AnyTimes()
		chg.EXPECT().Enable(gomock.Any()).Return(nil).AnyTimes()

		lp := meterlessLoadpoint(chg, c, api.StatusC, 10)
		lp.clock = clk
		return lp
	}

	fixed, flex := newLoadpoint(), newLoadpoint()
	fixed.mode = api.ModeNow

	var paused int
	for range 40 {
		for lp, limit := range map[*Loadpoint]float64{fixed: vehicleMax, flex: 16} {
			lp.status = api.StatusB
			lp.chargePower, lp.chargeCurrents = 0, []float64{0, 0, 0}
			if lp.enabled {
				current := min(lp.offeredCurrent, limit)
				lp.status = api.StatusC
				lp.chargePower, lp.chargeCurrents = grid.CurrentToPower(current, 1), []float64{current, 0, 0}
			}
		}
		require.NoError(t, c.Update([]api.CircuitLoad{fixed, flex}))
		require.LessOrEqual(t, c.GetMaxPhaseCurrent(), 20.0)

		require.NoError(t, fixed.setLimit(16))

		enabled := flex.enabled
		require.NoError(t, flex.setLimit(16))
		if enabled && !flex.enabled {
			paused++
		}

		clk.Add(15 * time.Second)
	}

	assert.Equal(t, 1, paused)
	assert.True(t, flex.enabled)
	assert.Equal(t, 10.0, flex.offeredCurrent)
}

// An offer that is raised again after the circuit reduced it stays reserved until the vehicle draws it
func TestSetLimitCircuitGrantRaisedAgain(t *testing.T) {
	ctrl := gomock.NewController(t)

	c, err := circuit.New(util.NewLogger("circuit"), "main", 20, 0, nil, 0)
	require.NoError(t, err)

	flex := meterlessLoadpoint(api.NewMockCharger(ctrl), c, api.StatusB, 0)
	flex.enabled = false

	clk := clock.NewMock()
	chg := api.NewMockCharger(ctrl)
	chg.EXPECT().MaxCurrent(gomock.Any()).Return(nil).AnyTimes()

	fixed := meterlessLoadpoint(chg, c, api.StatusC, 16)
	fixed.clock = clk
	fixed.mode = api.ModeNow

	update := func(drawn float64) {
		clk.Add(2 * chargerSwitchDuration)
		fixed.chargePower, fixed.chargeCurrents = grid.CurrentToPower(drawn, 1), []float64{drawn, 0, 0}
		require.NoError(t, c.Update([]api.CircuitLoad{flex, fixed}))
		require.NoError(t, fixed.setLimit(16))
	}

	update(16)
	update(16)

	c.SetMaxCurrent(8)
	update(16)
	require.Equal(t, 8.0, fixed.offeredCurrent)

	c.SetMaxCurrent(20)
	update(8)
	require.Equal(t, 16.0, fixed.offeredCurrent)

	// the vehicle has not ramped up yet
	require.NoError(t, flex.setLimit(16))
	assert.False(t, flex.enabled, "raised offer is not offered twice")
}

// Offers that fluctuate without being drawn do not extend the reservation
func TestSetLimitCircuitGrantFluctuates(t *testing.T) {
	c, err := circuit.New(util.NewLogger("circuit"), "main", 20, 0, nil, 0)
	require.NoError(t, err)

	clk := clock.NewMock()
	chg := api.NewMockCharger(gomock.NewController(t))
	chg.EXPECT().MaxCurrent(gomock.Any()).Return(nil).AnyTimes()

	lp := meterlessLoadpoint(chg, c, api.StatusC, 10)
	lp.clock = clk
	lp.mode = api.ModeNow
	lp.chargePower, lp.chargeCurrents = grid.CurrentToPower(4, 1), []float64{4, 0, 0}

	for range 5 {
		for _, limit := range []float64{14, 20} {
			c.SetMaxCurrent(limit)
			require.NoError(t, c.Update([]api.CircuitLoad{lp}))
			require.NoError(t, lp.setLimit(16))
			clk.Add(chargerSwitchDuration / 2)
		}
	}
	require.Equal(t, 16.0, lp.offeredCurrent)

	_, reserved := c.Reserved(0)
	assert.Zero(t, reserved)
}

// An update that fails before setting a limit does not leave a stale demand
func TestUpdateCircuitStaleDemand(t *testing.T) {
	c, err := circuit.New(util.NewLogger("circuit"), "main", 20, 0, nil, 0)
	require.NoError(t, err)

	chg := api.NewMockCharger(gomock.NewController(t))
	lp := meterlessLoadpoint(chg, c, api.StatusB, 0)
	lp.chargeRater, lp.chargeTimer = &Null{}, &Null{}
	attachListeners(t, lp)

	c.SetDemand(lp, api.CircuitDemand{Rank: 1, Phases: 1, Grant: grid.CurrentToPower(10, 1)})
	_, reserved := c.Reserved(0)
	require.Positive(t, reserved)

	chg.EXPECT().Status().Return(api.StatusNone, errors.New("offline"))
	lp.Update(nil, 0, nil, nil, false, false, 0, nil, nil, nil)

	_, reserved = c.Reserved(0)
	assert.Zero(t, reserved)
}

// A vehicle that left its offer unused asks for its full request again once it draws more or its rank changes
func TestSetLimitCircuitDeclinedLifted(t *testing.T) {
	for _, tc := range []struct {
		name     string
		enabled  bool
		drawn    float64
		declined float64 // drawn when it left its offer unused
		ranked   int
		reserved float64
	}{
		{"unchanged", true, 8, 8, rankFixed, 0},
		{"draws more", true, 10, 8, rankFixed, 6}, // the denied request
		{"paused", false, 0, 0, rankFixed, 0},
		{"paused, rank changed", false, 0, 0, rankFlexible, 16},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := circuit.New(util.NewLogger("circuit"), "main", 16+tc.drawn, 0, nil, 0)
			require.NoError(t, err)

			flex := meterlessLoadpoint(nil, c, api.StatusC, 16)

			lp := meterlessLoadpoint(nil, c, api.StatusB, 0)
			lp.mode = api.ModeNow
			lp.enabled = tc.enabled
			lp.chargeCurrents = []float64{tc.drawn, 0, 0}
			if tc.enabled {
				lp.status = api.StatusC
				lp.offeredCurrent = 10
			}
			lp.circuitDeclined, lp.circuitDrawn, lp.circuitRanked = true, tc.declined, tc.ranked

			require.NoError(t, c.Update([]api.CircuitLoad{flex, lp}))
			c.SetDemand(flex, api.CircuitDemand{Phases: 1})

			lp.setCircuitDemand(rankFixed, 16, tc.drawn, tc.drawn)

			_, reserved := c.Reserved(rankFlexible)
			assert.InDelta(t, tc.reserved, reserved, 1e-6)
		})
	}
}
