package charger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/charger/easee"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/jarcoal/httpmock"
	"github.com/philippseith/signalr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

type testEaseeStream struct {
	signalr.Client
	closed <-chan error
}

func (s testEaseeStream) WaitForState(context.Context, signalr.ClientState) <-chan error {
	return s.closed
}

func TestEaseeOCPPReopensClosedStream(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	hybrid := &easeeOCPP{ctx: ctx}
	attempts := make(chan context.Context, 2)
	done := make(chan struct{})
	go func() {
		defer close(done)
		count := 0
		hybrid.superviseCloud(util.NewLogger("test"), func(attempt context.Context) (*Easee, error) {
			count++
			attempts <- attempt
			if count == 1 {
				closed := make(chan error)
				close(closed)
				return &Easee{stream: testEaseeStream{closed: closed}}, nil
			}
			<-attempt.Done()
			return nil, attempt.Err()
		})
	}()
	awaitAttempt := func() context.Context {
		t.Helper()
		select {
		case attempt := <-attempts:
			return attempt
		case <-time.After(3 * time.Second):
			t.Fatal("cloud stream was not opened")
			return nil
		}
	}
	first := awaitAttempt()
	second := awaitAttempt()
	require.ErrorIs(t, first.Err(), context.Canceled)
	require.NoError(t, second.Err())
	cancel()
	<-done
}

func TestEaseeOCPPCloudWriteFailure(t *testing.T) {
	e := newEasee()
	e.charger = "EH123456"
	e.streamConnected = true
	e.phaseMode = 1
	e.obsTime[easee.PHASE_MODE] = time.Now()
	hybrid := &easeeOCPP{OCPP: &OCPP{log: e.log}, ctx: t.Context(), cloud: e}
	httpmock.ActivateNonDefault(e.Client)
	defer httpmock.DeactivateAndReset()
	httpmock.RegisterResponder(http.MethodPost, easee.API+"/chargers/EH123456/settings",
		httpmock.NewStringResponder(http.StatusServiceUnavailable, ""))

	require.True(t, hybrid.phaseSwitchAvailable())
	err := hybrid.switchPhases(3, func() error {
		t.Error("attempted OCPP pause after failed cloud write")
		return nil
	})
	require.ErrorIs(t, err, api.ErrNotAvailable)
	require.ErrorContains(t, err, "503")
	require.False(t, hybrid.phaseSwitchAvailable())
}

// Helper function to create a payload
func createPayload(id easee.ObservationID, timestamp time.Time, dataType easee.DataType, value string) json.RawMessage {
	payload := easee.Observation{
		ID:        id,
		Timestamp: timestamp,
		DataType:  dataType,
		Value:     value,
	}
	out, _ := json.Marshal(payload)
	return json.RawMessage(out)
}

func newEasee() *Easee {
	log := util.NewLogger("easee")
	helper := request.NewHelper(log)
	e := Easee{
		Helper:     helper,
		obsTime:    make(map[easee.ObservationID]time.Time),
		log:        log,
		startDone:  func() {},
		obsC:       make(chan easee.Observation),
		dispatcher: easee.NewCommandDispatcher(helper, log, 500*time.Millisecond),
	}
	e.Client.Timeout = 500 * time.Millisecond //aggressive timeout to accelerate testing
	return &e
}

func TestProductUpdate_IgnoreOutdatedProductUpdate(t *testing.T) {
	e := newEasee()

	// Test default init
	assert.Equal(t, time.Time{}, e.obsTime[easee.CHARGER_OP_MODE])

	// Test case 1: Normal update
	now := time.Now().UTC().Truncate(0) //truncate removes sub nanos
	e.ProductUpdate(createPayload(easee.CHARGER_OP_MODE, now, easee.Integer, "2"))

	assert.Equal(t, now, e.obsTime[easee.CHARGER_OP_MODE])
	assert.Equal(t, 2, e.opMode)

	// Test case 2: Outdated update
	e.ProductUpdate(createPayload(easee.CHARGER_OP_MODE, now.Add(-5*time.Second), easee.Integer, "1"))

	assert.Equal(t, now, e.obsTime[easee.CHARGER_OP_MODE])
	assert.Equal(t, 2, e.opMode)
}

func TestProductUpdate_IgnoreZeroSessionEnergy(t *testing.T) {
	e := newEasee()

	now := time.Now().UTC().Truncate(0)
	e.ProductUpdate(createPayload(easee.SESSION_ENERGY, now, easee.Double, "20"))

	assert.Equal(t, now, e.obsTime[easee.SESSION_ENERGY])
	assert.Equal(t, float64(20), e.sessionEnergy)

	t2 := time.Now().UTC().Truncate(0)
	e.ProductUpdate(createPayload(easee.SESSION_ENERGY, t2, easee.Double, "0.0"))

	//expect observation timestamp updated, value however not
	assert.Equal(t, t2, e.obsTime[easee.SESSION_ENERGY])
	assert.Equal(t, float64(20), e.sessionEnergy)
}

func TestProductUpdate_LifetimeEnergyAndSessionStartEnergy(t *testing.T) {
	e := newEasee()

	assert.False(t, e.optionalStatePresent())

	now := time.Now().UTC().Truncate(0) //truncate removes sub nanos

	tc := []struct {
		obsId           easee.ObservationID
		dataType        easee.DataType
		value           string
		expectInitState bool
	}{
		{easee.TOTAL_POWER, easee.Double, "11.0", false},
		{easee.SESSION_ENERGY, easee.Double, "22.0", false},
		{easee.LIFETIME_ENERGY, easee.Double, "1000.0", true},
	}

	for _, tc := range tc {
		t.Logf("%+v", tc)

		e.ProductUpdate(createPayload(tc.obsId, now, tc.dataType, tc.value))
		assert.Equal(t, tc.expectInitState, e.optionalStatePresent())
	}
}

// TestInExpectedOpMode tests the inExpectedOpMode function with different scenarios
func TestInExpectedOpMode(t *testing.T) {
	tc := []struct {
		opMode int
		enable bool
		expect bool
	}{
		{easee.ModeDisconnected, false, false},
		{easee.ModeAwaitingAuthentication, false, true},
		{easee.ModeAwaitingStart, false, true},
		{easee.ModeOffline, false, false},

		//enable cases
		{easee.ModeAwaitingAuthentication, true, false},
		{easee.ModeOffline, true, false},
		{easee.ModeCharging, true, true},
		{easee.ModeCompleted, true, true},
		{easee.ModeAwaitingStart, true, true},
		{easee.ModeReadyToCharge, true, true},
	}
	for _, tc := range tc {
		t.Logf("%+v", tc)

		e := newEasee()
		e.opMode = tc.opMode
		res := e.inExpectedOpMode(tc.enable)
		assert.Equal(t, tc.expect, res)
	}
}

func TestEasee_waitForChargerEnabledState(t *testing.T) {
	testCases := []struct {
		expEnabled  bool
		updateState bool
		sendObs     bool
		expectErr   error
	}{
		{false, false, false, nil},           // short circuit, already in target state
		{true, true, true, nil},              // normal flow
		{true, false, false, api.ErrTimeout}, // missing state change
		{true, true, false, nil},             // late landing state change (transition without Obs)
	}

	for _, tc := range testCases {
		t.Logf("%+v", tc)

		e := newEasee()
		e.opMode = easee.ModeAwaitingAuthentication

		if tc.updateState { // simulate state changes
			go func() {
				// opMode is read under the lock by inExpectedOpMode
				e.mux.Lock()
				e.opMode = easee.ModeCharging // transition to charging
				e.mux.Unlock()
				if tc.sendObs {
					e.obsC <- easee.Observation{
						ID: easee.CHARGER_OP_MODE,
					}
				}
			}()
		}

		err := e.waitForChargerEnabledState(tc.expEnabled)

		if tc.expectErr != nil {
			assert.EqualError(t, err, tc.expectErr.Error())
		} else {
			assert.NoError(t, err)
		}
	}
}

func TestEasee_waitForDynamicChargerCurrent(t *testing.T) {
	testCases := []struct {
		expectedDcc float64
		updateState bool
		sendObs     bool
		expectErr   error
	}{
		{6, false, false, nil},             // short circuit, already at target dcc
		{32, true, true, nil},              // normal flow
		{32, false, false, api.ErrTimeout}, // missing state change
		{32, true, false, nil},             // late landing state change (transition without Obs)
	}

	for _, tc := range testCases {
		t.Logf("%+v", tc)

		e := newEasee()
		e.dynamicChargerCurrent = 6

		if tc.updateState { // simulate state changes
			go func() {
				// dynamicChargerCurrent is read under the lock by waitForDynamicChargerCurrent
				e.mux.Lock()
				e.dynamicChargerCurrent = 32 // transition to 32A
				e.mux.Unlock()
				if tc.sendObs {
					e.obsC <- easee.Observation{
						ID:       easee.DYNAMIC_CHARGER_CURRENT,
						DataType: easee.Double,
						Value:    "32",
					}
				}
			}()
		}

		err := e.waitForDynamicChargerCurrent(tc.expectedDcc)

		if tc.expectErr != nil {
			assert.EqualError(t, err, tc.expectErr.Error())
		} else {
			assert.NoError(t, err)
		}
	}
}

func TestEasee_StatusReason(t *testing.T) {
	testcases := []struct {
		opMode         int
		expectedReason api.Reason
	}{
		{easee.ModeAwaitingAuthentication, api.ReasonWaitingForAuthorization},
		{easee.ModeCompleted, api.ReasonUnknown},
		{easee.ModeDisconnected, api.ReasonUnknown},
		{easee.ModeAwaitingStart, api.ReasonUnknown},
		{easee.ModeCharging, api.ReasonUnknown},
		{easee.ModeReadyToCharge, api.ReasonUnknown},
		{easee.ModeDeauthenticating, api.ReasonUnknown},
	}
	for _, tc := range testcases {
		t.Logf("%+v", tc)

		e := newEasee()
		e.opMode = tc.opMode

		reason, err := e.StatusReason()
		assert.NoError(t, err)
		assert.Equal(t, tc.expectedReason, reason)
	}
}

func TestEasee_MaxCurrent(t *testing.T) {
	testCases := []struct {
		targetCurrent int64
		expectCurrent float64
	}{
		{6, 6},   // short circuit
		{32, 16}, // target above max
		{10, 10}, // normal case
	}

	for _, tc := range testCases {
		t.Logf("%+v", tc)

		e := newEasee()
		e.charger = "CHARGERID"
		e.maxChargerCurrent = 16
		e.dynamicChargerCurrent = tc.expectCurrent // noop: already at target (capped) value

		uriPattern := fmt.Sprintf("=~%s.*", easee.API)

		// register mock NoOp reply (HTTP 202, empty array → Ticks==0)
		httpmock.ActivateNonDefault(e.Client)
		httpmock.RegisterResponder(http.MethodPost, uriPattern,
			httpmock.NewStringResponder(202, "[]"))

		err := e.MaxCurrent(tc.targetCurrent)

		assert.NoError(t, err)
		assert.Equal(t, tc.expectCurrent, e.current)
		//TODO this fails, either current or dynamicChargerCurrent need to go
		//assert.Equal(t, e.current, e.dynamicChargerCurrent)
	}
}

func TestEasee_CommandResponse_rogue(t *testing.T) {
	// Intentionally triggers a WARN — suppress it to keep test output clean.
	util.LogLevel("error", nil)
	t.Cleanup(func() { util.LogLevel("info", nil) })

	e := newEasee()

	rogueResp := easee.SignalRCommandResponse{
		SerialNumber: "EH123456",
		Ticks:        999999999,
		WasAccepted:  true,
		ResultCode:   0,
	}

	raw, err := json.Marshal(rogueResp)
	require.NoError(t, err)

	// No pending tick registered → should log WARN (not panic, not block)
	assert.NotPanics(t, func() {
		e.CommandResponse(raw)
	})

	// The meaningful guarantee is no panic and no block.
	// Dispatcher's internal state is not directly inspectable from outside the package.
}

func TestEasee_CommandResponse_legitimate(t *testing.T) {
	e := newEasee()
	httpmock.ActivateNonDefault(e.Client)

	const ticks int64 = 638798974487432600
	const uri = easee.API + "/chargers/EH123456/settings"

	body := fmt.Sprintf(`[{"device":"EH123456","commandId":48,"ticks":%d}]`, ticks)
	httpmock.RegisterResponder(http.MethodPost, uri,
		httpmock.NewStringResponder(http.StatusAccepted, body))

	resp := easee.SignalRCommandResponse{
		SerialNumber: "EH123456",
		Ticks:        ticks,
		WasAccepted:  true,
	}
	raw, err := json.Marshal(resp)
	require.NoError(t, err)

	errCh := make(chan error, 1)
	go func() {
		// Small delay to let Send register the pending tick before we dispatch
		time.Sleep(10 * time.Millisecond)
		e.CommandResponse(raw)
		errCh <- nil
	}()

	_, err = e.dispatcher.Send(uri, nil)
	assert.NoError(t, err)
	<-errCh
}

func TestEasee_CommandResponse_expectedOrphan(t *testing.T) {
	e := newEasee()

	// Pre-register the expected orphan via the dispatcher's public API
	e.dispatcher.ExpectOrphan(easee.CIRCUIT_MAX_CURRENT_P1)

	resp := easee.SignalRCommandResponse{
		SerialNumber: "EH123456",
		ID:           int(easee.CIRCUIT_MAX_CURRENT_P1),
		Ticks:        111111111,
		WasAccepted:  true,
		ResultCode:   0,
	}

	raw, err := json.Marshal(resp)
	require.NoError(t, err)

	// Should not panic and should consume the orphan counter
	assert.NotPanics(t, func() {
		e.CommandResponse(raw)
	})

	// Counter should now be zero — a second response would be rogue
	assert.False(t, e.dispatcher.CancelOrphan(easee.CIRCUIT_MAX_CURRENT_P1))
}

func TestEasee_CommandResponse_rogueAfterOrphanConsumed(t *testing.T) {
	// Intentionally triggers a WARN — suppress it to keep test output clean.
	util.LogLevel("error", nil)
	t.Cleanup(func() { util.LogLevel("info", nil) })

	e := newEasee()

	// Register and immediately consume via CommandResponse
	e.dispatcher.ExpectOrphan(easee.CIRCUIT_MAX_CURRENT_P1)

	resp := easee.SignalRCommandResponse{
		SerialNumber: "EH123456",
		ID:           int(easee.CIRCUIT_MAX_CURRENT_P1),
		Ticks:        111111111,
		WasAccepted:  true,
	}
	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	e.CommandResponse(raw) // consumes the counter

	// A second identical response with counter=0 should be treated as rogue (not panic)
	assert.NotPanics(t, func() {
		e.CommandResponse(raw)
	})

	// The meaningful guarantee is no panic and no block.
	// Dispatcher's internal state is not directly inspectable from outside the package.
}

func TestEasee_CommandResponse_matchedByID(t *testing.T) {
	e := newEasee()
	httpmock.ActivateNonDefault(e.Client)

	const ticks int64 = 638798974487432601
	const obsID = easee.LOCATION // commandId in body
	const uri = easee.API + "/chargers/EH123456/settings"

	body := fmt.Sprintf(`[{"device":"EH123456","commandId":%d,"ticks":%d}]`, int(obsID), ticks)
	httpmock.RegisterResponder(http.MethodPost, uri,
		httpmock.NewStringResponder(http.StatusAccepted, body))

	// Ticks do NOT match — only the ID matches (wrong ticks value in SignalR response)
	resp := easee.SignalRCommandResponse{
		SerialNumber: "EH123456",
		ID:           int(obsID),
		Ticks:        ticks + 1, // wrong ticks → forces ID fallback path
		WasAccepted:  true,
		ResultCode:   0,
	}
	raw, err := json.Marshal(resp)
	require.NoError(t, err)

	errCh := make(chan error, 1)
	go func() {
		time.Sleep(10 * time.Millisecond)
		e.CommandResponse(raw)
		errCh <- nil
	}()

	_, err = e.dispatcher.Send(uri, nil)
	assert.NoError(t, err)
	<-errCh
}

func TestEasee_Phases1p3p_registersExpectedOrphan(t *testing.T) {
	const siteID = 12345
	const circuitID = 67890
	const chargerID = "TESTTEST"

	e := newEasee()
	e.charger = chargerID
	e.site = siteID
	e.circuit = circuitID

	httpmock.ActivateNonDefault(e.Client)
	defer httpmock.DeactivateAndReset()

	// Mock GET circuit settings
	getURI := fmt.Sprintf("%s/sites/%d/circuits/%d/settings", easee.API, siteID, circuitID)
	maxP1, maxP2, maxP3 := 32.0, 32.0, 32.0
	getResp := easee.CircuitSettings{
		MaxCircuitCurrentP1: &maxP1,
		MaxCircuitCurrentP2: &maxP2,
		MaxCircuitCurrentP3: &maxP3,
	}
	body, err := json.Marshal(getResp)
	require.NoError(t, err)
	httpmock.RegisterResponder(http.MethodGet, getURI,
		httpmock.NewBytesResponder(200, body))

	// Mock POST circuit settings — return 200 (sync)
	httpmock.RegisterResponder(http.MethodPost, getURI,
		httpmock.NewStringResponder(200, ""))

	err = e.Phases1p3p(1)
	assert.NoError(t, err)

	// The orphan counter should have been registered before the POST.
	// Since no CommandResponse arrived in this test, the counter stays at 1.
	// CancelOrphan returns true iff a counter entry was consumed.
	assert.True(t, e.dispatcher.CancelOrphan(easee.CIRCUIT_MAX_CURRENT_P1),
		"expected orphan should be registered before the POST")
}

// TestEasee_Phases1p3p_chargerLevel verifies that charger level phase switching locks
// the requested phases instead of handing 3p to the charger's automatic (#34620)
func TestEasee_Phases1p3p_chargerLevel(t *testing.T) {
	const chargerID = "TESTTEST"

	e := newEasee()
	e.charger = chargerID
	e.opMode = easee.ModeDisconnected // no pause/resume

	httpmock.ActivateNonDefault(e.Client)
	defer httpmock.DeactivateAndReset()

	var sent []int
	uri := fmt.Sprintf("%s/chargers/%s/settings", easee.API, chargerID)
	httpmock.RegisterResponder(http.MethodPost, uri, func(req *http.Request) (*http.Response, error) {
		var data easee.ChargerSettings
		if err := json.NewDecoder(req.Body).Decode(&data); err != nil {
			return nil, err
		}
		sent = append(sent, *data.PhaseMode)
		return httpmock.NewStringResponse(200, ""), nil
	})

	for _, tc := range []struct {
		phaseMode, phases int
		sent              []int
	}{
		{1, 3, []int{3}},
		{2, 3, []int{3}}, // automatic from earlier versions
		{3, 1, []int{1}},
		{3, 3, nil}, // already locked
	} {
		sent = nil
		e.phaseMode = tc.phaseMode

		require.NoError(t, e.Phases1p3p(tc.phases))
		assert.Equal(t, tc.sent, sent, "phaseMode %d to %dp", tc.phaseMode, tc.phases)
	}

	// automatic is not reported as 3p, so the loadpoint switches to lock it
	for phaseMode, phases := range map[int]int{1: 1, 2: 0, 3: 3} {
		e.phaseMode = phaseMode
		res, err := e.GetPhases()
		require.NoError(t, err)
		assert.Equal(t, phases, res, "phaseMode %d", phaseMode)
	}
}

func TestLivenessCheck_staleObservations(t *testing.T) {
	e := newEasee()
	e.opMode = easee.ModeCharging
	e.currentPower = 7280
	e.currentL1, e.currentL2, e.currentL3 = 16, 16, 16
	e.lastObsReceived = time.Now().Add(-(observationTimeout + time.Minute))

	power, err := e.CurrentPower()
	assert.NoError(t, err)
	assert.Equal(t, float64(0), power, "expired observations: CurrentPower must return 0W")

	l1, l2, l3, err := e.Currents()
	assert.NoError(t, err)
	assert.Equal(t, float64(0), l1)
	assert.Equal(t, float64(0), l2)
	assert.Equal(t, float64(0), l3)
}

func TestLivenessCheck_freshObservations(t *testing.T) {
	e := newEasee()
	e.opMode = easee.ModeCharging
	e.currentPower = 7280
	e.currentL1, e.currentL2, e.currentL3 = 16, 16, 16
	e.lastObsReceived = time.Now()

	power, err := e.CurrentPower()
	assert.NoError(t, err)
	assert.Equal(t, float64(7280), power)

	l1, l2, l3, err := e.Currents()
	assert.NoError(t, err)
	assert.Equal(t, float64(16), l1)
	assert.Equal(t, float64(16), l2)
	assert.Equal(t, float64(16), l3)
}

func TestChargeSessionStart_SetsFields(t *testing.T) {
	e := newEasee()
	e.totalEnergy = 9100.0

	data := easee.ChargingSessionStartData{ID: 801, MeterValue: 9141.414622}
	jsonData, _ := json.Marshal(data)
	e.ProductUpdate(createPayload(easee.CHARGE_SESSION_START, time.Now(), easee.String, string(jsonData)))

	assert.Equal(t, 801, e.sessionStart.ID)

	total, err := e.TotalEnergy()
	assert.NoError(t, err)
	assert.Equal(t, 9141.414622, total)
}

func TestChargingSession_UpdatesBothWhenIdMatches(t *testing.T) {
	e := newEasee()
	e.sessionStart.ID = 801
	e.totalEnergy = 9100.0

	data := easee.ChargingSessionData{ID: 801, EnergyKwh: 16.2, MeterValueStop: 9173.5}
	jsonData, _ := json.Marshal(data)
	e.ProductUpdate(createPayload(easee.CHARGING_SESSION, time.Now(), easee.String, string(jsonData)))

	charged, err := e.ChargedEnergy()
	assert.NoError(t, err)
	assert.Equal(t, 16.2, charged)

	total, err := e.TotalEnergy()
	assert.NoError(t, err)
	assert.Equal(t, 9173.5, total)
}

func TestChargingSession_MismatchedId_ProtectsSessionEnergy(t *testing.T) {
	e := newEasee()
	e.sessionStart.ID = 100
	e.sessionEnergy = 5.0
	e.totalEnergy = 9150.0

	data := easee.ChargingSessionData{ID: 99, EnergyKwh: 7.5, MeterValueStop: 9173.5}
	jsonData, _ := json.Marshal(data)
	e.ProductUpdate(createPayload(easee.CHARGING_SESSION, time.Now(), easee.String, string(jsonData)))

	charged, err := e.ChargedEnergy()
	assert.NoError(t, err)
	assert.Equal(t, 5.0, charged) // sessionEnergy unchanged

	total, err := e.TotalEnergy()
	assert.NoError(t, err)
	assert.Equal(t, 9173.5, total) // totalEnergy updated
}

func TestChargingSession_AtStartup_ProtectsSessionEnergy(t *testing.T) {
	e := newEasee()
	// currentSessionId is 0 by default
	e.sessionEnergy = 0
	e.totalEnergy = 9150.0

	data := easee.ChargingSessionData{ID: 803, EnergyKwh: 19.08, MeterValueStop: 9173.5}
	jsonData, _ := json.Marshal(data)
	e.ProductUpdate(createPayload(easee.CHARGING_SESSION, time.Now(), easee.String, string(jsonData)))

	charged, err := e.ChargedEnergy()
	assert.NoError(t, err)
	assert.Equal(t, 0.0, charged) // sessionEnergy protected (Id 803 != 0)

	total, err := e.TotalEnergy()
	assert.NoError(t, err)
	assert.Equal(t, 9173.5, total) // totalEnergy updated
}

func TestLifetimeEnergy_DoesNotDecreaseTotalEnergy(t *testing.T) {
	e := newEasee()
	e.totalEnergy = 9173.5

	e.ProductUpdate(createPayload(easee.LIFETIME_ENERGY, time.Now(), easee.Double, "9170.0"))

	total, err := e.TotalEnergy()
	assert.NoError(t, err)
	assert.Equal(t, 9173.5, total)
}

func TestChargerOpMode_ConnectResetsSessionFields(t *testing.T) {
	e := newEasee()
	e.opMode = easee.ModeDisconnected
	e.obsTime[easee.CHARGER_OP_MODE] = time.Now().Add(-time.Minute)
	e.sessionStart.ID = 803
	e.sessionEnergy = 5.0

	// Transition from disconnected to awaiting start
	e.ProductUpdate(createPayload(easee.CHARGER_OP_MODE, time.Now(), easee.Integer, fmt.Sprintf("%d", easee.ModeAwaitingStart)))

	assert.Equal(t, 0, e.sessionStart.ID)

	charged, err := e.ChargedEnergy()
	assert.NoError(t, err)
	assert.Equal(t, 0.0, charged)
}

func TestChargerOpMode_RequestsLoadpointUpdate(t *testing.T) {
	tc := []struct {
		name     string
		from, to int
		updates  int
	}{
		{"connect", easee.ModeDisconnected, easee.ModeAwaitingStart, 1},
		{"charge start", easee.ModeReadyToCharge, easee.ModeCharging, 1},
		{"charge stop", easee.ModeCharging, easee.ModeCompleted, 1},
		{"disconnect", easee.ModeCompleted, easee.ModeDisconnected, 1},
		{"same status", easee.ModeAwaitingStart, easee.ModeReadyToCharge, 0},
		{"same mode", easee.ModeCharging, easee.ModeCharging, 0},
	}

	for _, tc := range tc {
		t.Run(tc.name, func(t *testing.T) {
			lp := loadpoint.NewMockAPI(gomock.NewController(t))
			lp.EXPECT().RequestUpdate().Times(tc.updates)

			e := newEasee()
			e.lp = lp
			e.opMode = tc.from

			e.ProductUpdate(createPayload(easee.CHARGER_OP_MODE, time.Now(), easee.Integer, fmt.Sprint(tc.to)))
			assert.Equal(t, tc.to, e.opMode)
		})
	}

	t.Run("no loadpoint", func(t *testing.T) {
		e := newEasee()
		e.opMode = easee.ModeDisconnected

		e.ProductUpdate(createPayload(easee.CHARGER_OP_MODE, time.Now(), easee.Integer, fmt.Sprint(easee.ModeCharging)))
		assert.Equal(t, easee.ModeCharging, e.opMode)
	})
}

func TestIsTNGrid(t *testing.T) {
	// TN grid types must return true
	assert.True(t, isTNGrid(easee.PowerGridTN3Phase))
	assert.True(t, isTNGrid(easee.PowerGridTN2PhasePin234))
	assert.True(t, isTNGrid(easee.PowerGridTN1Phase))

	// IT grid types, zero, and unknown values must return false
	assert.False(t, isTNGrid(4))  // IT3Phase
	assert.False(t, isTNGrid(5))  // IT1Phase
	assert.False(t, isTNGrid(0))  // absent / unknown
	assert.False(t, isTNGrid(99)) // arbitrary unknown
}

// makeTestSite returns a Site with a single Circuit containing the given charger IDs.
// Site.ID = 111, Circuit.ID = 222.
func makeTestSite(chargerIDs ...string) easee.Site {
	chargers := make([]easee.Charger, len(chargerIDs))
	for i, id := range chargerIDs {
		chargers[i] = easee.Charger{ID: id}
	}
	return easee.Site{
		ID: 111,
		Circuits: []easee.Circuit{
			{ID: 222, Chargers: chargers},
		},
	}
}

func TestDetermineCircuit(t *testing.T) {
	const chargerID = "TESTTEST"
	configURI := fmt.Sprintf("%s/chargers/%s/config", easee.API, chargerID)

	tests := []struct {
		name        string
		httpStatus  int
		gridType    int
		chargerIDs  []string
		wantCircuit int
		wantErr     bool
	}{
		{
			name:        "TN grid, sole charger — circuit assigned",
			httpStatus:  200,
			gridType:    easee.PowerGridTN3Phase,
			chargerIDs:  []string{chargerID},
			wantCircuit: 222,
		},
		{
			name:        "IT grid, sole charger — circuit not assigned",
			httpStatus:  200,
			gridType:    4, // IT3Phase
			chargerIDs:  []string{chargerID},
			wantCircuit: 0,
		},
		{
			name:       "config fetch fails — error returned",
			httpStatus: 500,
			chargerIDs: []string{chargerID},
			wantErr:    true,
		},
		{
			name:        "TN grid, multi-charger circuit — circuit not assigned",
			httpStatus:  200,
			gridType:    easee.PowerGridTN3Phase,
			chargerIDs:  []string{chargerID, "OTHER"},
			wantCircuit: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newEasee()
			e.charger = chargerID

			httpmock.ActivateNonDefault(e.Client)
			defer httpmock.DeactivateAndReset()

			if tc.httpStatus == 200 {
				body, _ := json.Marshal(easee.ChargerConfig{DetectedPowerGridType: tc.gridType})
				httpmock.RegisterResponder(http.MethodGet, configURI,
					httpmock.NewBytesResponder(200, body))
			} else {
				httpmock.RegisterResponder(http.MethodGet, configURI,
					httpmock.NewStringResponder(tc.httpStatus, ""))
			}

			err := e.determineCircuit(makeTestSite(tc.chargerIDs...))

			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tc.wantCircuit, e.circuit)
			}
		})
	}
}

func TestEasee_Enable_clampsCurrentOnChargeStart(t *testing.T) {
	const chargerID = "TESTTEST"

	tests := []struct {
		name        string
		current     float64
		expectClamp bool
	}{
		{"6A clamped to 7A", 6, true},
		{"7A unchanged", 7, false},
		{"10A unchanged", 10, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newEasee()
			e.charger = chargerID
			e.current = tc.current
			e.dynamicChargerCurrent = tc.current
			e.opMode = easee.ModeAwaitingAuthentication
			e.authorize = true
			e.chargerEnabled = true // skip the "enable charger once" path

			httpmock.ActivateNonDefault(e.Client)
			defer httpmock.DeactivateAndReset()

			var callOrder []string

			// Mock POST charger settings (DCC clamp)
			settingsURI := fmt.Sprintf("%s/chargers/%s/settings", easee.API, chargerID)
			httpmock.RegisterResponder(http.MethodPost, settingsURI, func(req *http.Request) (*http.Response, error) {
				callOrder = append(callOrder, "settings")
				return httpmock.NewStringResponse(202, "[]"), nil
			})

			// Mock POST start_charging command
			startURI := fmt.Sprintf("%s/chargers/%s/commands/%s", easee.API, chargerID, easee.ChargeStart)
			httpmock.RegisterResponder(http.MethodPost, startURI, func(req *http.Request) (*http.Response, error) {
				callOrder = append(callOrder, "start")
				// Transition to expected state for waitForChargerEnabledState(true)
				e.mux.Lock()
				e.opMode = easee.ModeAwaitingStart
				e.mux.Unlock()
				return httpmock.NewStringResponse(200, ""), nil
			})

			err := e.Enable(true)
			assert.NoError(t, err)

			if tc.expectClamp {
				assert.Equal(t, []string{"settings", "start"}, callOrder,
					"DCC clamp should be sent before ChargeStart")
				assert.Equal(t, 7.0, e.current, "current should be clamped to 7")
			} else {
				assert.Equal(t, []string{"start"}, callOrder,
					"no DCC clamp should be sent")
				assert.Equal(t, tc.current, e.current, "current should be unchanged")
			}
		})
	}
}

func sessionStartPayload(t *testing.T, ts time.Time, data easee.ChargingSessionStartData) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(data)
	require.NoError(t, err)
	return createPayload(easee.CHARGE_SESSION_START, ts, easee.String, string(b))
}

func TestTotalEnergy_AdvancesWithSessionEnergy(t *testing.T) {
	e := newEasee()
	start := time.Now().Add(-time.Hour)
	e.ProductUpdate(createPayload(easee.CHARGER_OP_MODE, start, easee.Integer, "3"))
	e.ProductUpdate(sessionStartPayload(t, start, easee.ChargingSessionStartData{ID: 42, Start: start, MeterValue: 10000}))

	for i, tc := range []struct {
		id    easee.ObservationID
		value string
		want  float64
	}{
		{easee.SESSION_ENERGY, "8", 10008},
		{easee.LIFETIME_ENERGY, "10006", 10008},
		{easee.SESSION_ENERGY, "0", 10008},
		{easee.SESSION_ENERGY, "9", 10009},
		{easee.LIFETIME_ENERGY, "10010", 10010},
		{easee.SESSION_ENERGY, "10", 10010},
	} {
		e.ProductUpdate(createPayload(tc.id, time.Now().Add(time.Duration(i)*time.Second), easee.Double, tc.value))
		total, err := e.TotalEnergy()
		require.NoError(t, err)
		assert.Equal(t, tc.want, total, tc)
	}
}

func TestTotalEnergy_ReplayOrder(t *testing.T) {
	start := time.Now().Add(-time.Hour)
	observations := []json.RawMessage{
		sessionStartPayload(t, start, easee.ChargingSessionStartData{ID: 42, Start: start, MeterValue: 10000}),
		createPayload(easee.SESSION_ENERGY, start.Add(45*time.Minute), easee.Double, "8"),
		createPayload(easee.LIFETIME_ENERGY, start.Add(30*time.Minute), easee.Double, "10006"),
	}

	for _, order := range [][]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		e := newEasee()
		e.opMode = easee.ModeCharging
		for _, i := range order {
			e.ProductUpdate(observations[i])
		}
		total, err := e.TotalEnergy()
		require.NoError(t, err)
		assert.Equal(t, 10008.0, total, order)
	}
}

func TestTotalEnergy_IgnoresPreviousSessionEnergy(t *testing.T) {
	e := newEasee()
	e.opMode = easee.ModeDisconnected
	start := time.Now().Add(-time.Hour)
	e.ProductUpdate(createPayload(easee.SESSION_ENERGY, start, easee.Double, "8"))
	e.ProductUpdate(sessionStartPayload(t, start.Add(time.Minute), easee.ChargingSessionStartData{ID: 43, Start: start.Add(time.Minute), MeterValue: 10008}))

	total, err := e.TotalEnergy()
	require.NoError(t, err)
	assert.Equal(t, 10008.0, total)

	e.ProductUpdate(createPayload(easee.SESSION_ENERGY, start.Add(2*time.Minute), easee.Double, "2"))
	total, err = e.TotalEnergy()
	require.NoError(t, err)
	assert.Equal(t, 10010.0, total)
}

func TestTotalEnergy_CompletedSession(t *testing.T) {
	e := newEasee()
	e.opMode = easee.ModeCharging
	start := time.Now().Add(-time.Hour)
	e.ProductUpdate(sessionStartPayload(t, start, easee.ChargingSessionStartData{ID: 42, Start: start, MeterValue: 10000}))
	e.ProductUpdate(createPayload(easee.SESSION_ENERGY, start.Add(time.Minute), easee.Double, "7.9"))

	data := easee.ChargingSessionData{ID: 42, EnergyKwh: 8, MeterValueStart: 10000, MeterValueStop: 10008}
	jsonData, _ := json.Marshal(data)
	e.ProductUpdate(createPayload(easee.CHARGING_SESSION, start.Add(2*time.Minute), easee.String, string(jsonData)))

	total, err := e.TotalEnergy()
	require.NoError(t, err)
	assert.Equal(t, 10008.0, total)
}

func TestChargingSession_ReconnectReplay(t *testing.T) {
	stop := time.Now().Add(-2 * time.Hour)
	start := stop.Add(-3 * time.Hour)
	connected := stop.Add(time.Hour)

	// meter stop below start plus energy, so a wrongly applied session energy shows in the total
	session, err := json.Marshal(easee.ChargingSessionData{ID: 42, Start: start, Stop: stop, EnergyKwh: 11.4, MeterValueStart: 10000, MeterValueStop: 10005})
	require.NoError(t, err)

	// cloud replay order, the vehicle is connected again and has not charged yet
	replay := []json.RawMessage{
		createPayload(easee.CHARGER_OP_MODE, connected, easee.Integer, fmt.Sprintf("%d", easee.ModeAwaitingAuthentication)),
		createPayload(easee.SESSION_ENERGY, connected, easee.Double, "0"),
		createPayload(easee.CHARGING_SESSION, stop, easee.String, string(session)),
		sessionStartPayload(t, start, easee.ChargingSessionStartData{ID: 42, Start: start, MeterValue: 10000}),
	}

	e := newEasee()
	for range 3 { // startup, then stream reconnects
		for _, obs := range replay {
			e.ProductUpdate(obs)
		}

		charged, err := e.ChargedEnergy()
		require.NoError(t, err)
		assert.Equal(t, 0.0, charged)

		total, err := e.TotalEnergy()
		require.NoError(t, err)
		assert.Equal(t, 10005.0, total)
	}
}

func TestChargingSession_CompletedOnDisconnect(t *testing.T) {
	start := time.Now().Add(-time.Hour)
	stop := start.Add(30 * time.Minute)

	session, err := json.Marshal(easee.ChargingSessionData{ID: 42, Start: start, Stop: stop, EnergyKwh: 8, MeterValueStart: 10000, MeterValueStop: 10008})
	require.NoError(t, err)

	for _, tc := range []struct {
		name      string
		modeFirst bool
	}{
		{"session before disconnect", false},
		{"disconnect before session", true},
	} {
		e := newEasee()
		e.ProductUpdate(createPayload(easee.CHARGER_OP_MODE, start, easee.Integer, fmt.Sprintf("%d", easee.ModeCharging)))
		e.ProductUpdate(sessionStartPayload(t, start, easee.ChargingSessionStartData{ID: 42, Start: start, MeterValue: 10000}))
		e.ProductUpdate(createPayload(easee.SESSION_ENERGY, start.Add(time.Minute), easee.Double, "7.9"))

		disconnect := createPayload(easee.CHARGER_OP_MODE, stop.Add(time.Second), easee.Integer, fmt.Sprintf("%d", easee.ModeDisconnected))
		if tc.modeFirst {
			e.ProductUpdate(disconnect)
		}
		e.ProductUpdate(createPayload(easee.CHARGING_SESSION, stop, easee.String, string(session)))
		if !tc.modeFirst {
			e.ProductUpdate(disconnect)
		}

		charged, err := e.ChargedEnergy()
		require.NoError(t, err)
		assert.Equal(t, 8.0, charged, tc.name)
	}
}

func TestTotalEnergy_RestartWhileCharging(t *testing.T) {
	e := newEasee()
	start := time.Now().Add(-time.Hour)
	e.ProductUpdate(createPayload(easee.CHARGER_OP_MODE, start.Add(time.Minute), easee.Integer, "3"))
	e.ProductUpdate(createPayload(easee.SESSION_ENERGY, start.Add(45*time.Minute), easee.Double, "8"))
	e.ProductUpdate(createPayload(easee.LIFETIME_ENERGY, start.Add(30*time.Minute), easee.Double, "10006"))
	e.ProductUpdate(sessionStartPayload(t, start, easee.ChargingSessionStartData{ID: 42, Start: start, MeterValue: 10000}))

	total, err := e.TotalEnergy()
	require.NoError(t, err)
	assert.Equal(t, 10008.0, total)

	charged, err := e.ChargedEnergy()
	require.NoError(t, err)
	assert.Equal(t, 8.0, charged)
}

func TestTotalEnergy_PlugInSequence(t *testing.T) {
	e := newEasee()
	disconnected := time.Now().Add(-time.Hour)
	e.ProductUpdate(createPayload(easee.CHARGER_OP_MODE, disconnected.Add(-time.Hour), easee.Integer, "3"))
	e.ProductUpdate(sessionStartPayload(t, disconnected.Add(-time.Hour), easee.ChargingSessionStartData{ID: 41, Start: disconnected.Add(-time.Hour), MeterValue: 9990}))
	e.ProductUpdate(createPayload(easee.SESSION_ENERGY, disconnected.Add(-time.Minute), easee.Double, "10"))
	e.ProductUpdate(createPayload(easee.CHARGER_OP_MODE, disconnected, easee.Integer, "1"))

	// observed live order: session start and zero energy precede the mode change
	start := time.Now().Add(-time.Minute)
	e.ProductUpdate(sessionStartPayload(t, start, easee.ChargingSessionStartData{ID: 42, Start: start, MeterValue: 10000}))
	e.ProductUpdate(createPayload(easee.SESSION_ENERGY, start, easee.Double, "0"))
	total, err := e.TotalEnergy()
	require.NoError(t, err)
	assert.Equal(t, 10000.0, total)

	e.ProductUpdate(createPayload(easee.CHARGER_OP_MODE, start.Add(48*time.Second), easee.Integer, "2"))
	assert.Equal(t, 42, e.sessionStart.ID)

	// previous session's energy must not leak into the new session
	charged, err := e.ChargedEnergy()
	require.NoError(t, err)
	assert.Equal(t, 0.0, charged)

	e.ProductUpdate(createPayload(easee.SESSION_ENERGY, time.Now().Add(time.Second), easee.Double, "1"))
	total, err = e.TotalEnergy()
	require.NoError(t, err)
	assert.Equal(t, 10001.0, total)
}

func TestEaseePhaseModeUsesProvidedPause(t *testing.T) {
	e := newEasee()
	e.phaseMode = 3
	var paused bool
	require.NoError(t, e.switchPhases(3, func() error {
		paused = true
		return nil
	}))
	assert.True(t, paused)
}

func TestEaseeOCPPPhaseRecovery(t *testing.T) {
	e := newEasee()
	e.phaseMode = 3
	e.obsTime[easee.PHASE_MODE] = time.Now()
	hybrid := &easeeOCPP{OCPP: &OCPP{log: e.log}, ctx: t.Context(), cloud: e}
	_, err := hybrid.GetPhases()
	require.ErrorIs(t, err, api.ErrNotAvailable)
	e.streamConnected = true
	phases, err := hybrid.GetPhases()
	require.NoError(t, err)
	assert.Equal(t, 3, phases)

	pauseErr := errors.New("profile rejected")
	require.ErrorIs(t, hybrid.switchPhases(3, func() error { return pauseErr }), pauseErr)
	phases, err = hybrid.GetPhases()
	require.NoError(t, err)
	assert.Zero(t, phases)

	require.NoError(t, hybrid.switchPhases(3, func() error { return nil }))
	phases, err = hybrid.GetPhases()
	require.NoError(t, err)
	assert.Equal(t, 3, phases)

	e.streamConnected = false
	_, err = hybrid.GetPhases()
	require.ErrorIs(t, err, api.ErrNotAvailable)
}

func TestEaseeOCPPCircuitSwitch(t *testing.T) {
	e := newEasee()
	e.circuit = 2
	e.site = 1
	e.streamConnected = true
	e.dynamicCircuitCurrent = [3]float64{16, 16, 16}
	for _, id := range []easee.ObservationID{easee.DYNAMIC_CIRCUIT_CURRENT_P1, easee.DYNAMIC_CIRCUIT_CURRENT_P2} {
		e.obsTime[id] = time.Now()
	}
	hybrid := &easeeOCPP{OCPP: &OCPP{log: e.log}, ctx: t.Context(), cloud: e}
	assert.False(t, hybrid.phaseSwitchAvailable())
	e.obsTime[easee.DYNAMIC_CIRCUIT_CURRENT_P3] = time.Now()

	httpmock.ActivateNonDefault(e.Client)
	defer httpmock.DeactivateAndReset()
	uri := easee.API + "/sites/1/circuits/2/settings"
	httpmock.RegisterResponder(http.MethodGet, uri, httpmock.NewStringResponder(200, `{"maxCircuitCurrentP1":16,"maxCircuitCurrentP2":16,"maxCircuitCurrentP3":16}`))
	httpmock.RegisterResponder(http.MethodPost, uri, func(req *http.Request) (*http.Response, error) {
		var data easee.CircuitSettings
		if err := json.NewDecoder(req.Body).Decode(&data); err != nil {
			return nil, err
		}
		require.NotNil(t, data.DynamicCircuitCurrentP1)
		require.NotNil(t, data.DynamicCircuitCurrentP2)
		require.NotNil(t, data.DynamicCircuitCurrentP3)
		e.dynamicCircuitCurrent = [3]float64{*data.DynamicCircuitCurrentP1, *data.DynamicCircuitCurrentP2, *data.DynamicCircuitCurrentP3}
		assert.Equal(t, [3]float64{16, 0, 0}, e.dynamicCircuitCurrent)
		return httpmock.NewStringResponse(200, ""), nil
	})
	require.NoError(t, hybrid.switchPhases(1, func() error { return errors.New("unexpected OCPP pause") }))
	phases, err := hybrid.GetPhases()
	require.NoError(t, err)
	assert.Equal(t, 1, phases)
}
