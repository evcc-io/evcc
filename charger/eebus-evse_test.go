package charger

import (
	"errors"
	"testing"
	"time"

	ucapi "github.com/evcc-io/eebus-go/usecases/api"
	evccuc "github.com/evcc-io/eebus-go/usecases/cem/evcc"
	evcemuc "github.com/evcc-io/eebus-go/usecases/cem/evcem"
	"github.com/evcc-io/eebus-go/usecases/mocks"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/server/eebus"
	"github.com/evcc-io/evcc/util"
	spineapi "github.com/evcc-io/spine-go/api"
	spinemocks "github.com/evcc-io/spine-go/mocks"
	"github.com/evcc-io/spine-go/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// Test measurements updated after writing limits detction works
func TestEEBusNoCurrents(t *testing.T) {
	evcc := mocks.NewCemEVCCInterface(t)
	evcem := mocks.NewCemEVCEMInterface(t)

	evEntity := spinemocks.NewEntityRemoteInterface(t)
	eebus := &EEBus{
		cem: &eebus.CustomerEnergyManagement{
			EvCC:  evcc,
			EvCem: evcem,
		},
		ev:  evEntity,
		log: util.NewLogger("test"),
	}

	evcc.EXPECT().EVConnected(evEntity).Return(true)
	evcem.EXPECT().IsScenarioAvailableAtEntity(evEntity, mock.Anything).Return(true)

	// limit set 15:04:45, measurement receviced afterwards before calling currents
	eebus.limitUpdated = time.Date(2024, 9, 16, 15, 4, 45, 0, time.UTC)
	eebus.UseCaseEvent(nil, evEntity, evcemuc.DataUpdateCurrentPerPhase)

	evcem.EXPECT().CurrentPerPhase(evEntity).Return(phases(10.5, 10.5, 10.5), nil).Once()

	l1, l2, l3, err := eebus.currents()
	require.NoError(t, err)
	assert.Equal(t, 10.5, l1)
	assert.Equal(t, 10.5, l2)
	assert.Equal(t, 10.5, l3)

	// limit set 15:05:09, measurement receviced afterwards before calling currents
	eebus.limitUpdated = time.Date(2024, 9, 16, 15, 5, 9, 0, time.UTC)
	eebus.UseCaseEvent(nil, evEntity, evcemuc.DataUpdateCurrentPerPhase)

	evcem.EXPECT().CurrentPerPhase(evEntity).Return(phases(6.6, 6.6, 6.6), nil).Once()

	l1, l2, l3, err = eebus.currents()
	require.NoError(t, err)
	assert.Equal(t, 6.6, l1)
	assert.Equal(t, 6.6, l2)
	assert.Equal(t, 6.6, l3)

	// limit set 15:05:39, measurement received afterwards before calling currents
	eebus.limitUpdated = time.Date(2024, 9, 16, 15, 5, 39, 0, time.UTC)
	eebus.UseCaseEvent(nil, evEntity, evcemuc.DataUpdateCurrentPerPhase)

	evcem.EXPECT().CurrentPerPhase(evEntity).Return(phases(10.4, 10.5, 10.4), nil).Once()

	l1, l2, l3, err = eebus.currents()
	require.NoError(t, err)
	assert.Equal(t, 10.4, l1)
	assert.Equal(t, 10.5, l2)
	assert.Equal(t, 10.4, l3)

	// limit set 15:06:09, measurement received afterwards before calling currents
	eebus.limitUpdated = time.Date(2024, 9, 16, 15, 6, 9, 0, time.UTC)
	eebus.UseCaseEvent(nil, evEntity, evcemuc.DataUpdateCurrentPerPhase)

	evcem.EXPECT().CurrentPerPhase(evEntity).Return(phases(10.4, 10.4, 10.4), nil).Once()

	l1, l2, l3, err = eebus.currents()
	require.NoError(t, err)
	assert.Equal(t, 10.4, l1)
	assert.Equal(t, 10.4, l2)
	assert.Equal(t, 10.4, l3)

	// limit set 20 seconds ago, no measurement received yet
	eebus.limitUpdated = time.Now().Add(-20 * time.Second)

	l1, l2, l3, err = eebus.currents()
	require.Error(t, err)
	assert.Equal(t, 0.0, l1)
	assert.Equal(t, 0.0, l2)
	assert.Equal(t, 0.0, l3)

	// now we got a measurement again
	eebus.UseCaseEvent(nil, evEntity, evcemuc.DataUpdateCurrentPerPhase)

	evcem.EXPECT().CurrentPerPhase(evEntity).Return(phases(10.4, 10.4, 10.4), nil).Once()

	l1, l2, l3, err = eebus.currents()
	require.NoError(t, err)
	assert.Equal(t, 10.4, l1)
	assert.Equal(t, 10.4, l2)
	assert.Equal(t, 10.4, l3)
}

// newTestEEBus creates an EEBus instance with all mocks wired up for limit writing tests.
func newTestEEBus(t *testing.T) (*EEBus, *mocks.CemOPEVInterface, *mocks.CemOSCEVInterface, *spinemocks.EntityRemoteInterface) {
	t.Helper()

	opev := mocks.NewCemOPEVInterface(t)
	oscev := mocks.NewCemOSCEVInterface(t)
	evEntity := spinemocks.NewEntityRemoteInterface(t)

	eebus := &EEBus{
		cem: &eebus.CustomerEnergyManagement{
			OpEV:  opev,
			OscEV: oscev,
		},
		ev:  evEntity,
		log: util.NewLogger("test"),
	}

	return eebus, opev, oscev, evEntity
}

// 3-phase limits helper
func opevLimits3p(min, max, def float64) (map[model.ElectricalConnectionPhaseNameType]float64, map[model.ElectricalConnectionPhaseNameType]float64, map[model.ElectricalConnectionPhaseNameType]float64, error) {
	return phases(min, min, min), phases(max, max, max), phases(def, def, def), nil
}

// ackWrite makes a mocked WriteLoadControlLimits invoke its result callback with a
// success result, as the real eebus-go does, so eebus.Await completes.
func ackWrite(_ spineapi.EntityRemoteInterface, _ []ucapi.LoadLimitsPhase, resultCB func(model.ResultDataType, model.MsgCounterType)) {
	resultCB(model.ResultDataType{}, model.MsgCounterType(0))
}

// ackCombinedWrite is ackWrite for WriteLoadControlLimitsWithRecommendations
func ackCombinedWrite(_ spineapi.EntityRemoteInterface, _, _ []ucapi.LoadLimitsPhase, resultCB func(model.ResultDataType, model.MsgCounterType)) {
	resultCB(model.ResultDataType{}, model.MsgCounterType(0))
}

func TestWriteCurrentLimitData_OpevOnly(t *testing.T) {
	eebus, opev, oscev, evEntity := newTestEEBus(t)
	_ = eebus

	// OPEV available, OSCEV not available
	opev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(true)
	opev.EXPECT().CurrentLimits(evEntity).Return(opevLimits3p(6, 16, 0))
	opev.EXPECT().WriteLoadControlLimits(evEntity, mock.MatchedBy(func(limits []ucapi.LoadLimitsPhase) bool {
		return len(limits) == 3 && limits[0].IsActive && limits[0].Value == 10
	}), mock.Anything).Run(ackWrite).Return(nil, nil)

	oscev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(false)

	err := eebus.writeCurrentLimitData(evEntity, 10)
	require.NoError(t, err)
}

func TestWriteCurrentLimitData_OpevAndOscev(t *testing.T) {
	eebus, opev, oscev, evEntity := newTestEEBus(t)
	_ = eebus

	// Both available, current = 10A (between min and max)
	opev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(true)
	opev.EXPECT().CurrentLimits(evEntity).Return(opevLimits3p(6, 16, 0))

	oscev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(true)
	oscev.EXPECT().LoadControlLimits(evEntity).Return([]ucapi.LoadLimitsPhase{}, nil)
	oscev.EXPECT().CurrentLimits(evEntity).Return(opevLimits3p(2, 16, 0))
	opev.EXPECT().WriteLoadControlLimitsWithRecommendations(evEntity, mock.MatchedBy(func(limits []ucapi.LoadLimitsPhase) bool {
		// OPEV: active at 10A (below max of 16)
		return len(limits) == 3 && limits[0].IsActive && limits[0].Value == 10
	}), mock.MatchedBy(func(limits []ucapi.LoadLimitsPhase) bool {
		// OSCEV: active at 10A (>= min of 2, recommendation to charge)
		return len(limits) == 3 && limits[0].IsActive && limits[0].Value == 10
	}), mock.Anything).Run(ackCombinedWrite).Return(nil, nil)

	err := eebus.writeCurrentLimitData(evEntity, 10)
	require.NoError(t, err)
}

func TestWriteCurrentLimitData_AtMax(t *testing.T) {
	eebus, opev, oscev, evEntity := newTestEEBus(t)
	_ = eebus

	// Current equals max limit
	opev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(true)
	opev.EXPECT().CurrentLimits(evEntity).Return(opevLimits3p(6, 16, 0))

	oscev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(true)
	oscev.EXPECT().LoadControlLimits(evEntity).Return([]ucapi.LoadLimitsPhase{}, nil)
	oscev.EXPECT().CurrentLimits(evEntity).Return(opevLimits3p(2, 16, 0))
	opev.EXPECT().WriteLoadControlLimitsWithRecommendations(evEntity, mock.MatchedBy(func(limits []ucapi.LoadLimitsPhase) bool {
		// OPEV: inactive at max (no restriction needed)
		return len(limits) == 3 && !limits[0].IsActive && limits[0].Value == 16
	}), mock.MatchedBy(func(limits []ucapi.LoadLimitsPhase) bool {
		// OSCEV: active at 16A (>= min, recommend charging)
		return len(limits) == 3 && limits[0].IsActive && limits[0].Value == 16
	}), mock.Anything).Run(ackCombinedWrite).Return(nil, nil)

	err := eebus.writeCurrentLimitData(evEntity, 16)
	require.NoError(t, err)
}

// a failed write must be reported so it gets retried
func TestMaxCurrentMillis_WriteError(t *testing.T) {
	eebus, opev, _, evEntity := newTestEEBus(t)
	evcc := mocks.NewCemEVCCInterface(t)
	eebus.cem.EvCC = evcc
	eebus.current = 6

	evcc.EXPECT().EVConnected(evEntity).Return(true)
	opev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(false)

	require.ErrorIs(t, eebus.maxCurrentMillis(10), api.ErrNotAvailable)
	assert.Equal(t, 6.0, eebus.current)
}

func TestWriteCurrentLimitData_Disable(t *testing.T) {
	eebus, opev, oscev, evEntity := newTestEEBus(t)
	_ = eebus

	// Current = 0 (disable charging)
	opev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(true)
	opev.EXPECT().CurrentLimits(evEntity).Return(opevLimits3p(6, 16, 0))

	oscev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(true)
	oscev.EXPECT().LoadControlLimits(evEntity).Return([]ucapi.LoadLimitsPhase{}, nil)
	oscev.EXPECT().CurrentLimits(evEntity).Return(opevLimits3p(2, 16, 0))
	opev.EXPECT().WriteLoadControlLimitsWithRecommendations(evEntity, mock.MatchedBy(func(limits []ucapi.LoadLimitsPhase) bool {
		// OPEV: active at 0A (hard stop)
		return len(limits) == 3 && limits[0].IsActive && limits[0].Value == 0
	}), mock.MatchedBy(func(limits []ucapi.LoadLimitsPhase) bool {
		// OSCEV: inactive at 0A (no recommendation, < min)
		return len(limits) == 3 && !limits[0].IsActive && limits[0].Value == 0
	}), mock.Anything).Run(ackCombinedWrite).Return(nil, nil)

	err := eebus.writeCurrentLimitData(evEntity, 0)
	require.NoError(t, err)
}

func TestWriteCurrentLimitData_DisableWhenMaxLimitsZero(t *testing.T) {
	eebus, opev, oscev, evEntity := newTestEEBus(t)
	_ = eebus

	// When EVSE reports max limit as 0 (e.g. idle before charging starts)
	// disabling (0A) must still produce an active obligation limit
	opev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(true)
	opev.EXPECT().CurrentLimits(evEntity).Return(phases(6), phases(0), phases(0), nil)
	opev.EXPECT().WriteLoadControlLimits(evEntity, mock.MatchedBy(func(limits []ucapi.LoadLimitsPhase) bool {
		return len(limits) == 1 && limits[0].IsActive && limits[0].Value == 0
	}), mock.Anything).Run(ackWrite).Return(nil, nil)

	oscev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(false)

	err := eebus.writeCurrentLimitData(evEntity, 0)
	require.NoError(t, err)
}

func TestWriteCurrentLimitData_OscevNoLimitData(t *testing.T) {
	eebus, opev, oscev, evEntity := newTestEEBus(t)
	_ = eebus

	// OSCEV scenario available but no limit data (e.g. PCMP wallbox)
	opev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(true)
	opev.EXPECT().CurrentLimits(evEntity).Return(opevLimits3p(6, 16, 0))
	opev.EXPECT().WriteLoadControlLimits(evEntity, mock.Anything, mock.Anything).Run(ackWrite).Return(nil, nil)

	oscev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(true)
	oscev.EXPECT().LoadControlLimits(evEntity).Return(nil, errors.New("data not available"))
	// no WriteLoadControlLimits call expected for OSCEV

	err := eebus.writeCurrentLimitData(evEntity, 10)
	require.NoError(t, err)
}

// a charger rejecting the recommendation must still receive the obligation
func TestWriteCurrentLimitData_CombinedRejected(t *testing.T) {
	eebus, opev, oscev, evEntity := newTestEEBus(t)

	opev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(true)
	opev.EXPECT().CurrentLimits(evEntity).Return(opevLimits3p(6, 16, 0))
	oscev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(true)
	oscev.EXPECT().LoadControlLimits(evEntity).Return([]ucapi.LoadLimitsPhase{}, nil)
	oscev.EXPECT().CurrentLimits(evEntity).Return(opevLimits3p(2, 16, 0))

	opev.EXPECT().WriteLoadControlLimitsWithRecommendations(evEntity, mock.Anything, mock.Anything, mock.Anything).
		Run(func(_ spineapi.EntityRemoteInterface, _, _ []ucapi.LoadLimitsPhase, resultCB func(model.ResultDataType, model.MsgCounterType)) {
			resultCB(model.ResultDataType{ErrorNumber: new(model.ErrorNumberTypeCommandRejected)}, model.MsgCounterType(0))
		}).Return(nil, nil).Once()
	opev.EXPECT().WriteLoadControlLimits(evEntity, mock.MatchedBy(func(limits []ucapi.LoadLimitsPhase) bool {
		return len(limits) == 3 && limits[0].IsActive && limits[0].Value == 10
	}), mock.Anything).Run(ackWrite).Return(nil, nil).Once()

	require.NoError(t, eebus.writeCurrentLimitData(evEntity, 10))
}

func TestWriteCurrentLimitData_OpevNotAvailable(t *testing.T) {
	eebus, opev, _, evEntity := newTestEEBus(t)
	_ = eebus

	opev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(false)

	err := eebus.writeCurrentLimitData(evEntity, 10)
	require.ErrorIs(t, err, api.ErrNotAvailable)
}

func TestWriteCurrentLimitData_SinglePhaseAutoDetect(t *testing.T) {
	eebus, opev, oscev, evEntity := newTestEEBus(t)

	// OPEV available with 1 phase limit (e.g. EVBox Livo / North America 1-phase)
	opev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(true)
	opev.EXPECT().CurrentLimits(evEntity).Return(phases(6), phases(48), phases(0), nil)
	opev.EXPECT().WriteLoadControlLimits(evEntity, mock.MatchedBy(func(limits []ucapi.LoadLimitsPhase) bool {
		return len(limits) == 1 && limits[0].Phase == ucapi.PhaseNameMapping[0] && limits[0].IsActive && limits[0].Value == 10
	}), mock.Anything).Run(ackWrite).Return(nil, nil)

	oscev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(false)

	err := eebus.writeCurrentLimitData(evEntity, 10)
	require.NoError(t, err)
}

func TestWriteCurrentLimitData_PartialLimitsAutoDetect(t *testing.T) {
	eebus, opev, oscev, evEntity := newTestEEBus(t)

	// OPEV returns minLimits with 1 phase and empty maxLimits
	opev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(true)
	opev.EXPECT().CurrentLimits(evEntity).Return(phases(6), nil, nil, nil)
	opev.EXPECT().WriteLoadControlLimits(evEntity, mock.MatchedBy(func(limits []ucapi.LoadLimitsPhase) bool {
		return len(limits) == 1 && limits[0].Phase == ucapi.PhaseNameMapping[0] && limits[0].IsActive && limits[0].Value == 10
	}), mock.Anything).Run(ackWrite).Return(nil, nil)

	oscev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(false)

	err := eebus.writeCurrentLimitData(evEntity, 10)
	require.NoError(t, err)
}

func TestEnabledAlwaysReadsOpev(t *testing.T) {
	evcc := mocks.NewCemEVCCInterface(t)
	opev := mocks.NewCemOPEVInterface(t)

	evEntity := spinemocks.NewEntityRemoteInterface(t)
	eebus := &EEBus{
		cem: &eebus.CustomerEnergyManagement{
			EvCC: evcc,
			OpEV: opev,
		},
		ev:  evEntity,
		log: util.NewLogger("test"),
	}

	evcc.EXPECT().EVConnected(evEntity).Return(true)
	opev.EXPECT().CurrentLimits(evEntity).Return(phases(6, 6, 6), phases(16, 16, 16), phases(0, 0, 0), nil)
	opev.EXPECT().LoadControlLimits(evEntity).Return([]ucapi.LoadLimitsPhase{
		{Phase: model.ElectricalConnectionPhaseNameTypeA, IsActive: true, Value: 10},
		{Phase: model.ElectricalConnectionPhaseNameTypeB, IsActive: true, Value: 10},
		{Phase: model.ElectricalConnectionPhaseNameTypeC, IsActive: true, Value: 10},
	}, nil)

	enabled, err := eebus.Enabled()
	require.NoError(t, err)
	assert.True(t, enabled)
}

func TestEnabledSinglePhaseLingeringThreePhaseLimits(t *testing.T) {
	evcc := mocks.NewCemEVCCInterface(t)
	opev := mocks.NewCemOPEVInterface(t)

	evEntity := spinemocks.NewEntityRemoteInterface(t)
	eebus := &EEBus{
		cem: &eebus.CustomerEnergyManagement{
			EvCC: evcc,
			OpEV: opev,
		},
		ev:  evEntity,
		log: util.NewLogger("test"),
	}

	evcc.EXPECT().EVConnected(evEntity).Return(true)
	// EVSE reports single-phase limits
	opev.EXPECT().CurrentLimits(evEntity).Return(phases(6), phases(32), phases(0), nil)
	// EVSE table retains lingering 16A limits on phases B and C from an earlier 3-phase write
	opev.EXPECT().LoadControlLimits(evEntity).Return([]ucapi.LoadLimitsPhase{
		{Phase: model.ElectricalConnectionPhaseNameTypeA, IsActive: true, Value: 0},
		{Phase: model.ElectricalConnectionPhaseNameTypeB, IsActive: true, Value: 16},
		{Phase: model.ElectricalConnectionPhaseNameTypeC, IsActive: true, Value: 16},
	}, nil)

	enabled, err := eebus.Enabled()
	require.NoError(t, err)
	assert.False(t, enabled)
}

func TestEEBusIsCharging(t *testing.T) {
	type limitStruct struct {
		min, max, pause float64
	}

	type testMeasurementStruct struct {
		charging bool
		currents []float64
		powers   []float64
	}

	tests := []struct {
		name         string
		limits       []limitStruct
		measurements []testMeasurementStruct
	}{
		{
			"3 phase IEC",
			[]limitStruct{
				{6, 16, 0},
				{6, 16, 0},
				{6, 16, 0},
			},
			[]testMeasurementStruct{
				{
					false,
					[]float64{0, 3, 0},
					[]float64{0, 690, 0},
				},
				{
					true,
					[]float64{6, 0, 1},
					[]float64{1380, 0, 230},
				},
			},
		},
		{
			"1 phase IEC",
			[]limitStruct{
				{6, 16, 0},
			},
			[]testMeasurementStruct{
				{
					false,
					[]float64{2},
					[]float64{460},
				},
				{
					true,
					[]float64{6},
					[]float64{1380},
				},
			},
		},
		{
			"3 phase ISO",
			[]limitStruct{
				{2.2, 16, 0.1},
				{2.2, 16, 0.1},
				{2.2, 16, 0.1},
			},
			[]testMeasurementStruct{
				{
					false,
					[]float64{1, 0, 0},
					[]float64{230, 0, 0},
				},
				{
					true,
					[]float64{1.8, 1, 3},
					[]float64{414, 230, 690},
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var limitsMin, limitsMax, limitsDefault []float64

			for _, limit := range tc.limits {
				limitsMin = append(limitsMin, limit.min)
				limitsMax = append(limitsMax, limit.max)
				limitsDefault = append(limitsDefault, limit.pause)
			}

			for _, m := range tc.measurements {
				ctrl := gomock.NewController(t)

				evcc := mocks.NewCemEVCCInterface(t)
				evcem := mocks.NewCemEVCEMInterface(t)
				opev := mocks.NewCemOPEVInterface(t)

				evEntity := spinemocks.NewEntityRemoteInterface(t)
				eebus := &EEBus{
					cem: &eebus.CustomerEnergyManagement{
						EvCC:  evcc,
						EvCem: evcem,
						OpEV:  opev,
					},
					ev: evEntity,
				}

				evcc.EXPECT().EVConnected(evEntity).Return(true)
				evcem.EXPECT().IsScenarioAvailableAtEntity(evEntity, mock.Anything).Return(true)
				evcem.EXPECT().PowerPerPhase(evEntity).Return(phases(m.powers...), nil)
				opev.EXPECT().CurrentLimits(evEntity).Return(phases(limitsMin...), phases(limitsMax...), phases(limitsDefault...), nil)

				require.Equal(t, m.charging, eebus.isCharging(evEntity))

				ctrl.Finish()
			}
		})
	}
}

func TestEEBusCurrentPower(t *testing.T) {
	evcc := mocks.NewCemEVCCInterface(t)
	evcem := mocks.NewCemEVCEMInterface(t)

	evEntity := spinemocks.NewEntityRemoteInterface(t)
	eebus := &EEBus{
		cem: &eebus.CustomerEnergyManagement{
			EvCC:  evcc,
			EvCem: evcem,
		},
		ev:  evEntity,
		log: util.NewLogger("test"),
	}

	evcc.EXPECT().EVConnected(evEntity).Return(true)
	evcem.EXPECT().IsScenarioAvailableAtEntity(evEntity, mock.Anything).Return(true)
	evcem.EXPECT().PowerPerPhase(evEntity).Return(phases(600, 600, 600), nil)

	power, err := eebus.currentPower()
	require.NoError(t, err)
	assert.Equal(t, 1800.0, power)
}

func TestEEBusCurrentPower_Elli(t *testing.T) {
	evcc := mocks.NewCemEVCCInterface(t)
	evcem := mocks.NewCemEVCEMInterface(t)

	evEntity := spinemocks.NewEntityRemoteInterface(t)
	eebus := &EEBus{
		cem: &eebus.CustomerEnergyManagement{
			EvCC:  evcc,
			EvCem: evcem,
		},
		ev:  evEntity,
		log: util.NewLogger("test"),
	}

	evcc.EXPECT().EVConnected(evEntity).Return(true)
	evcem.EXPECT().IsScenarioAvailableAtEntity(evEntity, mock.Anything).Return(true)
	evcem.EXPECT().PowerPerPhase(evEntity).Return(nil, errors.New("error"))
	evcem.EXPECT().CurrentPerPhase(evEntity).Return(phases(5.8, 5.8, 5.8), nil)

	power, err := eebus.currentPower()
	require.NoError(t, err)
	assert.Equal(t, 4002.0, power)
}

// minMax must only trust EV current limits under ISO15118; IEC61851 EVs
// report EVSE defaults that would override the loadpoint config (#14418).
func TestEEBusMinMaxCommunicationStandard(t *testing.T) {
	for _, tc := range []struct {
		name     string
		standard model.DeviceConfigurationKeyValueStringType
		iso      bool
	}{
		{"iec", model.DeviceConfigurationKeyValueStringTypeIEC61851, false},
		{"unknown", model.DeviceConfigurationKeyValueStringType("unknown"), false},
		{"iso", model.DeviceConfigurationKeyValueStringTypeISO151182ED2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evcc := mocks.NewCemEVCCInterface(t)
			opev := mocks.NewCemOPEVInterface(t)
			evEntity := spinemocks.NewEntityRemoteInterface(t)

			eebus := &EEBus{
				cem: &eebus.CustomerEnergyManagement{
					EvCC: evcc,
					OpEV: opev,
				},
				ev:  evEntity,
				log: util.NewLogger("test"),
			}

			evcc.EXPECT().EVConnected(evEntity).Return(true)
			evcc.EXPECT().CommunicationStandard(evEntity).Return(tc.standard, nil)

			if tc.iso {
				opev.EXPECT().CurrentLimits(evEntity).Return(opevLimits3p(6, 16, 0))
			}

			mm, err := eebus.minMax()
			if tc.iso {
				require.NoError(t, err)
				assert.Equal(t, 6.0, mm.min)
				assert.Equal(t, 16.0, mm.max)
			} else {
				require.ErrorIs(t, err, api.ErrNotAvailable)
			}
		})
	}
}

// the pause limit must be written again when the EV falls back from ISO15118 to IEC61851 (#37618)
func TestEEBusCommunicationStandardFallback(t *testing.T) {
	const (
		iec = model.DeviceConfigurationKeyValueStringTypeIEC61851
		iso = model.DeviceConfigurationKeyValueStringTypeISO151182ED2
	)

	eebus, opev, oscev, evEntity := newTestEEBus(t)
	evcc := mocks.NewCemEVCCInterface(t)
	eebus.cem.EvCC = evcc

	evcc.EXPECT().EVConnected(evEntity).Return(true)
	evcc.EXPECT().ChargeState(evEntity).Return(ucapi.EVChargeStateTypePaused, nil)

	opev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(true)
	opev.EXPECT().CurrentLimits(evEntity).Return(opevLimits3p(6, 16, 0))
	oscev.EXPECT().IsScenarioAvailableAtEntity(evEntity, uint(1)).Return(false)

	opev.EXPECT().WriteLoadControlLimits(evEntity, mock.MatchedBy(func(limits []ucapi.LoadLimitsPhase) bool {
		return len(limits) == 3 && limits[0].IsActive && limits[0].Value == 0
	}), mock.Anything).Run(ackWrite).Return(nil, nil)

	status := func(writes int) {
		t.Helper()
		res, err := eebus.Status()
		require.NoError(t, err)
		assert.Equal(t, api.StatusB, res)
		opev.AssertNumberOfCalls(t, "WriteLoadControlLimits", writes)
	}

	update := func(standard model.DeviceConfigurationKeyValueStringType) {
		evcc.EXPECT().CommunicationStandard(evEntity).Return(standard, nil).Once()
		eebus.UseCaseEvent(nil, evEntity, evccuc.DataUpdateCommunicationStandard)
	}

	// initial limit after connect
	eebus.UseCaseEvent(nil, evEntity, evccuc.EvConnected)
	update(iec)
	status(1)

	// upgrade to ISO15118 does not write again
	update(iso)
	status(1)

	// fallback writes once
	update(iec)
	status(2)
	status(2)

	// a new session does not inherit the previous standard
	update(iso)
	eebus.UseCaseEvent(nil, evEntity, evccuc.EvDisconnected)
	eebus.UseCaseEvent(nil, evEntity, evccuc.EvConnected)
	status(3)
	update(iec)
	status(3)
}

// some devices (e.g. Porsche PMCC) report the identification only briefly during the
// connection handshake and withdraw it again before the loadpoint ever polls it
// (#33457). The value must be captured from the update event and survive until
// physical disconnect.
func TestEEBusIdentify(t *testing.T) {
	evccMock := mocks.NewCemEVCCInterface(t)
	evEntity := spinemocks.NewEntityRemoteInterface(t)

	eebus := &EEBus{
		cem: &eebus.CustomerEnergyManagement{
			EvCC: evccMock,
		},
		ev:  evEntity,
		log: util.NewLogger("test"),
	}

	// identification as currently reported by the device
	var reported []ucapi.IdentificationItem

	evccMock.EXPECT().EVConnected(evEntity).Return(true)
	evccMock.EXPECT().Identifications(evEntity).
		RunAndReturn(func(spineapi.EntityRemoteInterface) ([]ucapi.IdentificationItem, error) {
			return reported, nil
		})

	// device reports the identification once, only via the update event
	reported = []ucapi.IdentificationItem{{Value: "MAC-001"}}
	eebus.UseCaseEvent(nil, evEntity, evccuc.DataUpdateIdentifications)

	// the following empty update must not discard the cached value
	reported = nil
	eebus.UseCaseEvent(nil, evEntity, evccuc.DataUpdateIdentifications)

	// the loadpoint only polls once the identification is already gone
	ids, err := eebus.Identify()
	require.NoError(t, err)
	assert.Equal(t, []string{"MAC-001"}, ids)

	// physical disconnect clears the cached identification
	eebus.UseCaseEvent(nil, evEntity, evccuc.EvDisconnected)

	ids, err = eebus.Identify()
	require.NoError(t, err)
	assert.Nil(t, ids)
}

func phases(v ...float64) map[model.ElectricalConnectionPhaseNameType]float64 {
	res := make(map[model.ElectricalConnectionPhaseNameType]float64, len(v))
	for i, f := range v {
		res[ucapi.PhaseNameMapping[i]] = f
	}
	return res
}

func TestEEBusChargedEnergyAfterDisconnect(t *testing.T) {
	evcc := mocks.NewCemEVCCInterface(t)
	evcem := mocks.NewCemEVCEMInterface(t)

	evEntity := spinemocks.NewEntityRemoteInterface(t)
	eebus := &EEBus{
		cem: &eebus.CustomerEnergyManagement{
			EvCC:  evcc,
			EvCem: evcem,
		},
		ev:  evEntity,
		log: util.NewLogger("test"),
	}

	evcc.EXPECT().EVConnected(evEntity).Return(true).Once()
	evcem.EXPECT().IsScenarioAvailableAtEntity(evEntity, mock.Anything).Return(true).Once()
	evcem.EXPECT().EnergyCharged(evEntity).Return(8500, nil).Once()

	f, err := eebus.chargedEnergy()
	require.NoError(t, err)
	assert.Equal(t, 8.5, f)

	evcc.EXPECT().EVConnected(evEntity).Return(false).Once()

	f, err = eebus.chargedEnergy()
	require.NoError(t, err)
	assert.Equal(t, 8.5, f, "last session energy after disconnect")
}
