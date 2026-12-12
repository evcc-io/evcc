package easee

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/jarcoal/httpmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestPhaseCloud() *PhaseCloud {
	return &PhaseCloud{Cloud: NewCloud(util.NewLogger("test"), "", request.Timeout), obsTime: make(map[ObservationID]time.Time)}
}

func TestEaseePhaseModeUsesProvidedPause(t *testing.T) {
	e := newTestPhaseCloud()
	e.phaseMode = 3
	var paused bool
	require.NoError(t, e.SwitchPhases(3, func() error {
		paused = true
		return nil
	}))
	assert.True(t, paused)
}

func TestEaseeOCPPCircuitSwitch(t *testing.T) {
	e := newTestPhaseCloud()
	e.CircuitID = 2
	e.SiteID = 1
	e.streamConnected = true
	e.dynamicCircuitCurrent = [3]float64{16, 16, 16}
	for _, id := range []ObservationID{DYNAMIC_CIRCUIT_CURRENT_P1, DYNAMIC_CIRCUIT_CURRENT_P2} {
		e.obsTime[id] = time.Now()
	}
	_, ready := e.PhaseState()
	assert.False(t, ready)
	e.obsTime[DYNAMIC_CIRCUIT_CURRENT_P3] = time.Now()

	httpmock.ActivateNonDefault(e.Client)
	defer httpmock.DeactivateAndReset()
	uri := API + "/sites/1/circuits/2/settings"
	httpmock.RegisterResponder(http.MethodGet, uri, httpmock.NewStringResponder(200, `{"maxCircuitCurrentP1":16,"maxCircuitCurrentP2":16,"maxCircuitCurrentP3":16}`))
	httpmock.RegisterResponder(http.MethodPost, uri, func(req *http.Request) (*http.Response, error) {
		var data CircuitSettings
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
	require.NoError(t, e.SwitchPhases(1, func() error { return errors.New("unexpected OCPP pause") }))
	phases, ready := e.PhaseState()
	require.True(t, ready)
	assert.Equal(t, 1, phases)
}
func TestPhaseCloudObservations(t *testing.T) {
	e := newTestPhaseCloud()
	now := time.Now()
	observe := func(timestamp time.Time, value string) {
		t.Helper()
		raw, err := json.Marshal(Observation{ID: PHASE_MODE, Timestamp: timestamp, DataType: Integer, Value: value})
		require.NoError(t, err)
		e.ProductUpdate(raw)
	}
	observe(now, "3")
	e.streamConnected = true
	_, ready := e.PhaseState()
	require.False(t, ready)
	observe(now, "3")
	observe(now.Add(-time.Second), "1")
	phases, ready := e.PhaseState()
	require.True(t, ready)
	assert.Equal(t, 3, phases)
}
func TestEaseeOCPPCloudWriteFailure(t *testing.T) {
	e := newTestPhaseCloud()
	e.Charger = "EH123456"
	e.streamConnected = true
	e.phaseMode = 1
	e.obsTime[PHASE_MODE] = time.Now()
	httpmock.ActivateNonDefault(e.Client)
	defer httpmock.DeactivateAndReset()
	httpmock.RegisterResponder(http.MethodPost, API+"/chargers/EH123456/settings",
		httpmock.NewStringResponder(http.StatusServiceUnavailable, ""))

	err := e.SwitchPhases(3, func() error {
		t.Error("attempted pause after failed cloud write")
		return nil
	})
	require.ErrorContains(t, err, "503")
}
