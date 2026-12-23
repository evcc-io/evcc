package charger

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/charger/easee"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/jarcoal/httpmock"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/core"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/smartcharging"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type easeeOCPPProfileHandler struct {
	ocppProfileHandler
}

func (h *easeeOCPPProfileHandler) OnGetCompositeSchedule(request *smartcharging.GetCompositeScheduleRequest) (*smartcharging.GetCompositeScheduleConfirmation, error) {
	res := smartcharging.NewGetCompositeScheduleConfirmation(smartcharging.GetCompositeScheduleStatusAccepted)
	res.ConnectorId = &request.ConnectorId
	res.ChargingSchedule = &types.ChargingSchedule{
		ChargingRateUnit: types.ChargingRateUnitAmperes,
		ChargingSchedulePeriod: []types.ChargingSchedulePeriod{
			{StartPeriod: 0, Limit: 6},
		},
	}
	return res, nil
}

func (suite *ocppTestSuite) TestEaseeSuspendedEVSE() {
	t := suite.T()
	id := suite.stationID("easee-suspended-evse")
	cp, _, stop := suite.startChargePoint(id, 1)
	defer stop()
	handler := &easeeOCPPProfileHandler{
		ocppProfileHandler: ocppProfileHandler{profiles: make(chan *smartcharging.SetChargingProfileRequest, 8)},
	}
	cp.SetSmartChargingHandler(handler)
	require.NoError(t, cp.Start(ocppTestUrl))
	charger, err := NewOCPPFromConfig(t.Context(), map[string]any{
		"stationid": id, "connecttimeout": ocppTestConnectTimeout.String(),
	})
	require.NoError(t, err)
	hybrid := &easeeOCPP{OCPP: charger.(*OCPP)}

	setStatus := func(status core.ChargePointStatus) {
		t.Helper()
		_, err := cp.StatusNotification(1, core.NoError, status)
		require.NoError(t, err)
	}
	expectEnabled := func(want bool) {
		t.Helper()
		got, err := hybrid.Enabled()
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}

	expectReason := func(want api.Reason) {
		t.Helper()
		got, err := hybrid.StatusReason()
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}

	setStatus(core.ChargePointStatusSuspendedEVSE)
	expectEnabled(true)
	expectReason(api.ReasonWaitingForCharger)
	require.NoError(t, hybrid.MaxCurrent(6))
	require.NoError(t, hybrid.Enable(true))
	expectEnabled(true)
	setStatus(core.ChargePointStatusCharging)
	expectEnabled(true)
	expectReason(api.ReasonUnknown)
	setStatus(core.ChargePointStatusSuspendedEVSE)
	expectEnabled(true)
	expectReason(api.ReasonWaitingForCharger)

	require.NoError(t, hybrid.Enable(false))
	expectEnabled(false)
	expectReason(api.ReasonUnknown)
	setStatus(core.ChargePointStatusPreparing)
	expectEnabled(false)
}

func TestEaseeOCPPCloudWriteFailure(t *testing.T) {
	e := newEasee()
	e.charger = "EH123456"
	e.ProductUpdate(createPayload(easee.PHASE_MODE, time.Now(), easee.Integer, "1"))
	hybrid := &easeeOCPP{OCPP: &OCPP{log: e.log}, ctx: t.Context(), cloud: e}
	httpmock.ActivateNonDefault(e.Client)
	defer httpmock.DeactivateAndReset()
	httpmock.RegisterResponder(http.MethodPost, easee.API+"/chargers/EH123456/settings",
		httpmock.NewStringResponder(http.StatusServiceUnavailable, ""))

	pause := func() error {
		t.Error("attempted OCPP pause after failed cloud write")
		return nil
	}
	err := hybrid.switchPhases(3, pause)
	require.ErrorIs(t, err, api.ErrNotAvailable)
	require.ErrorContains(t, err, "503")
	require.Equal(t, api.ErrNotAvailable, hybrid.switchPhases(3, pause))
}

func TestEaseeOCPPConfirmsPhaseModeBeforePause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEasee()
		e.charger = "EH123456"
		e.ProductUpdate(createPayload(easee.PHASE_MODE, time.Now(), easee.Integer, "1"))
		hybrid := &easeeOCPP{OCPP: &OCPP{log: e.log}, ctx: t.Context(), cloud: e}
		httpmock.ActivateNonDefault(e.Client)
		defer httpmock.DeactivateAndReset()
		var wrote, paused bool
		httpmock.RegisterResponder(http.MethodPost, easee.API+"/chargers/EH123456/settings", func(req *http.Request) (*http.Response, error) {
			var data easee.ChargerSettings
			require.NoError(t, json.NewDecoder(req.Body).Decode(&data))
			require.NotNil(t, data.PhaseMode)
			assert.Equal(t, 3, *data.PhaseMode)
			wrote = true
			return httpmock.NewStringResponse(http.StatusOK, ""), nil
		})
		done := make(chan error, 1)
		go func() {
			done <- hybrid.switchPhases(3, func() error {
				paused = true
				return nil
			})
		}()
		synctest.Wait()
		assert.True(t, wrote)
		assert.False(t, paused, "pause must wait for the phase observation")

		e.ProductUpdate(createPayload(easee.PHASE_MODE, time.Now(), easee.Integer, "3"))
		require.NoError(t, <-done)
		assert.True(t, paused)
	})
}

func TestEaseeOCPPCachedPhasesAndPauseRetry(t *testing.T) {
	e := newEasee()
	hybrid := &easeeOCPP{OCPP: &OCPP{log: e.log}, ctx: t.Context()}
	_, err := hybrid.GetPhases()
	require.ErrorIs(t, err, api.ErrNotAvailable)

	hybrid.cloud = e
	now := time.Now()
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

	e.ProductUpdate(createPayload(easee.PHASE_MODE, now.Add(time.Second), easee.Integer, "1"))
	phases, err = hybrid.GetPhases()
	require.NoError(t, err)
	assert.Equal(t, 1, phases)
}

func TestEaseeOCPPCircuitSwitchWithoutObservation(t *testing.T) {
	for _, tc := range []struct {
		name        string
		initialP2P3 string
	}{
		{"changed", "0"},
		{"already applied", "32"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEasee()
				e.site, e.circuit = 1, 2
				e.ProductUpdate(createPayload(easee.DYNAMIC_CIRCUIT_CURRENT_P1, time.Now(), easee.Double, "32"))
				hybrid := &easeeOCPP{OCPP: &OCPP{log: e.log}, ctx: t.Context(), cloud: e}
				httpmock.ActivateNonDefault(e.Client)
				defer httpmock.DeactivateAndReset()
				uri := easee.API + "/sites/1/circuits/2/settings"
				p2p3 := tc.initialP2P3
				httpmock.RegisterResponder(http.MethodGet, uri, func(*http.Request) (*http.Response, error) {
					return httpmock.NewStringResponse(200, `{"maxCircuitCurrentP1":32,"maxCircuitCurrentP2":32,"maxCircuitCurrentP3":32,"dynamicCircuitCurrentP1":32,"dynamicCircuitCurrentP2":`+p2p3+`,"dynamicCircuitCurrentP3":`+p2p3+`}`), nil
				})
				httpmock.RegisterResponder(http.MethodPost, uri, func(*http.Request) (*http.Response, error) {
					p2p3 = "32"
					return httpmock.NewStringResponse(200, ""), nil
				})

				require.NoError(t, hybrid.switchPhases(3, func() error { return errors.New("unexpected OCPP pause") }))
				phases, err := hybrid.GetPhases()
				require.NoError(t, err)
				assert.Equal(t, 3, phases)
			})
		})
	}
}

func TestEaseeOCPPCircuitSwitch(t *testing.T) {
	e := newEasee()
	e.circuit = 2
	e.site = 1
	for _, id := range []easee.ObservationID{easee.DYNAMIC_CIRCUIT_CURRENT_P1, easee.DYNAMIC_CIRCUIT_CURRENT_P2} {
		e.ProductUpdate(createPayload(id, time.Now(), easee.Double, "16"))
	}
	hybrid := &easeeOCPP{OCPP: &OCPP{log: e.log}, ctx: t.Context(), cloud: e}
	phases, err := hybrid.GetPhases()
	require.NoError(t, err)
	assert.Equal(t, 2, phases)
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
	phases, err = hybrid.GetPhases()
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

	params["meterinterval"] = "45s"
	rendered, _, err = tmpl.RenderResult(templates.Charger, templates.RenderModeInstance, params)
	require.NoError(t, err)
	assert.Contains(t, string(rendered), "meterinterval: 45s")
	assert.Equal(t, 1, strings.Count(string(rendered), "meterinterval:"))
}
