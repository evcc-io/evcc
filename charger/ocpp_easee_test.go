package charger

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/charger/easee"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/jarcoal/httpmock"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/core"
	"github.com/philippseith/signalr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	e.setStreamConnected(true)
	e.ProductUpdate(createPayload(easee.PHASE_MODE, time.Now(), easee.Integer, "1"))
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

func TestEaseeOCPPConfirmsPhaseModeBeforePause(t *testing.T) {
	e := newEasee()
	e.charger = "EH123456"
	e.setStreamConnected(true)
	e.ProductUpdate(createPayload(easee.PHASE_MODE, time.Now(), easee.Integer, "1"))
	hybrid := &easeeOCPP{OCPP: &OCPP{log: e.log}, ctx: t.Context(), cloud: e}
	httpmock.ActivateNonDefault(e.Client)
	defer httpmock.DeactivateAndReset()
	httpmock.RegisterResponder(http.MethodPost, easee.API+"/chargers/EH123456/settings", func(req *http.Request) (*http.Response, error) {
		var data easee.ChargerSettings
		require.NoError(t, json.NewDecoder(req.Body).Decode(&data))
		require.NotNil(t, data.PhaseMode)
		assert.Equal(t, 3, *data.PhaseMode)
		e.ProductUpdate(createPayload(easee.PHASE_MODE, time.Now(), easee.Integer, "3"))
		return httpmock.NewStringResponse(http.StatusOK, ""), nil
	})
	require.NoError(t, hybrid.switchPhases(3, func() error {
		phases, ready := e.phaseState()
		assert.True(t, ready)
		assert.Equal(t, 3, phases)
		return nil
	}))
}

func TestEaseeOCPPPhaseRecovery(t *testing.T) {
	e := newEasee()
	hybrid := &easeeOCPP{OCPP: &OCPP{log: e.log}, ctx: t.Context(), cloud: e}
	now := time.Now()
	e.ProductUpdate(createPayload(easee.PHASE_MODE, now, easee.Integer, "3"))
	_, err := hybrid.GetPhases()
	require.ErrorIs(t, err, api.ErrNotAvailable)
	e.setStreamConnected(true)
	_, err = hybrid.GetPhases()
	require.ErrorIs(t, err, api.ErrNotAvailable)
	e.ProductUpdate(createPayload(easee.PHASE_MODE, now, easee.Integer, "3"))
	e.ProductUpdate(createPayload(easee.PHASE_MODE, now.Add(-time.Second), easee.Integer, "1"))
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

	e.setStreamConnected(false)
	_, err = hybrid.GetPhases()
	require.ErrorIs(t, err, api.ErrNotAvailable)
	e.setStreamConnected(true)
	_, err = hybrid.GetPhases()
	require.ErrorIs(t, err, api.ErrNotAvailable)
	e.ProductUpdate(createPayload(easee.PHASE_MODE, now, easee.Integer, "3"))
	phases, err = hybrid.GetPhases()
	require.NoError(t, err)
	assert.Equal(t, 3, phases)
}

func TestEaseeOCPPCircuitSwitch(t *testing.T) {
	e := newEasee()
	e.circuit = 2
	e.site = 1
	e.setStreamConnected(true)
	for _, id := range []easee.ObservationID{easee.DYNAMIC_CIRCUIT_CURRENT_P1, easee.DYNAMIC_CIRCUIT_CURRENT_P2} {
		e.ProductUpdate(createPayload(id, time.Now(), easee.Double, "16"))
	}
	hybrid := &easeeOCPP{OCPP: &OCPP{log: e.log}, ctx: t.Context(), cloud: e}
	assert.False(t, hybrid.phaseSwitchAvailable())
	e.ProductUpdate(createPayload(easee.DYNAMIC_CIRCUIT_CURRENT_P3, time.Now(), easee.Double, "+Inf"))
	assert.False(t, hybrid.phaseSwitchAvailable())
	e.ProductUpdate(createPayload(easee.DYNAMIC_CIRCUIT_CURRENT_P3, time.Now(), easee.Double, "16"))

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
		currents := [3]float64{*data.DynamicCircuitCurrentP1, *data.DynamicCircuitCurrentP2, *data.DynamicCircuitCurrentP3}
		assert.Equal(t, [3]float64{16, 0, 0}, currents)
		for i, current := range currents {
			e.ProductUpdate(createPayload(easee.DYNAMIC_CIRCUIT_CURRENT_P1+easee.ObservationID(i), time.Now(),
				easee.Double, strconv.FormatFloat(current, 'f', -1, 64)))
		}
		return httpmock.NewStringResponse(200, ""), nil
	})
	require.NoError(t, hybrid.switchPhases(1, func() error { return errors.New("unexpected OCPP pause") }))
	phases, err := hybrid.GetPhases()
	require.NoError(t, err)
	assert.Equal(t, 1, phases)
}
func TestWaitForOCPPPause(t *testing.T) {
	t.Run("waits for EVSE suspension", func(t *testing.T) {
		calls := 0
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		require.NoError(t, waitForOCPPPause(ctx, func() (core.ChargePointStatus, error) {
			calls++
			switch calls {
			case 1:
				return core.ChargePointStatusCharging, nil
			case 2:
				return core.ChargePointStatusSuspendedEV, nil
			default:
				return core.ChargePointStatusSuspendedEVSE, nil
			}
		}))
		require.Equal(t, 3, calls)
	})
	t.Run("cancellation leaves pause unconfirmed", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		require.ErrorIs(t, waitForOCPPPause(ctx, func() (core.ChargePointStatus, error) {
			cancel()
			return core.ChargePointStatusCharging, nil
		}), context.Canceled)
	})
}

func TestEaseeOCPPTemplate(t *testing.T) {
	tmpl, err := templates.ByName(templates.Charger, "ocpp-easee")
	require.NoError(t, err)
	params := map[string]any{
		"stationid":   "EH123456",
		"user":        "test@example.com",
		"password":    "test-password",
		"cloudphases": false,
	}
	rendered, _, err := tmpl.RenderResult(templates.Charger, templates.RenderModeInstance, params)
	require.NoError(t, err)
	assert.Contains(t, string(rendered), "type: ocpp\nstationid: EH123456")
	assert.NotContains(t, string(rendered), "password:")

	params["cloudphases"] = true
	rendered, _, err = tmpl.RenderResult(templates.Charger, templates.RenderModeInstance, params)
	require.NoError(t, err)
	assert.Contains(t, string(rendered), "type: ocpp-easee")
	assert.Contains(t, string(rendered), "stationid: EH123456")
	assert.Contains(t, string(rendered), "meterinterval: 30s")
	assert.Contains(t, string(rendered), "password: test-password")

	params["meterinterval"] = "30s"
	rendered, _, err = tmpl.RenderResult(templates.Charger, templates.RenderModeInstance, params)
	require.NoError(t, err)
	assert.Contains(t, string(rendered), "meterinterval: 30s")
	assert.Equal(t, 1, strings.Count(string(rendered), "meterinterval:"))
}
