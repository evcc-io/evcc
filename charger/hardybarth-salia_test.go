package charger

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/charger/echarge/salia"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// saliaFake mimics the relevant parts of the Salia API as observed on fw 2.5.1
type saliaFake struct {
	cp, status, setphase string
	actual               string // phase_switching.actual
	evseActual           string // ci.evse.phase.actual
	evseTarget           string
	posts                []map[string]string
}

func (f *saliaFake) handler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/save_mqtt.php") {
		b, _ := io.ReadAll(r.Body)
		var m map[string]string
		_ = json.Unmarshal(b, &m)
		f.posts = append(f.posts, m)
		_, _ = w.Write([]byte(`{"result":"ok"}`))
		return
	}

	res := map[string]any{
		"device": map[string]any{"software_version": "2.5.1"},
		"secc": map[string]any{"port0": map[string]any{
			"ci": map[string]any{
				"evse": map[string]any{
					"basic": map[string]any{"offered_current_limit": "6.0"},
					"phase": map[string]any{"actual": f.evseActual, "target": f.evseTarget},
				},
				"charge": map[string]any{"cp": map[string]any{"status": f.cp}},
			},
			"salia": map[string]any{
				"chargemode": "manual", "pausecharging": "0",
				"phase_switching": map[string]any{
					"actual": f.actual, "status": f.status, "setphase": f.setphase,
				},
			},
		}},
	}
	_ = json.NewEncoder(w).Encode(res)
}

func newSaliaTest(t *testing.T, f *saliaFake, phaseAbs bool) *Salia {
	srv := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(srv.Close)

	log := util.NewLogger("test")
	wb := &Salia{
		log:      log,
		Helper:   request.NewHelper(log),
		Caps:     implement.New(),
		uri:      srv.URL + "/api",
		fw:       3,
		phaseAbs: phaseAbs,
	}
	wb.apiG = util.ResettableCached(func() (salia.Api, error) {
		var res salia.Api
		err := wb.GetJSON(wb.uri, &res)
		return res, err
	}, time.Nanosecond)

	return wb
}

func TestSaliaGetPhases(t *testing.T) {
	tc := []struct {
		name     string
		fake     saliaFake
		phaseAbs bool
		want     int
		err      error
	}{
		{"contactors closed differ from actual", saliaFake{cp: "C", status: "idle", setphase: "toggle", actual: "1", evseActual: "3", evseTarget: "3"}, true, 3, nil},
		{"legacy firmware reports actual", saliaFake{cp: "C", status: "idle", setphase: "toggle", actual: "1", evseActual: "3", evseTarget: "3"}, false, 1, nil},
		{"contactors open, stored request", saliaFake{cp: "B", status: "idle", setphase: "1", actual: "3", evseActual: "0", evseTarget: "3"}, true, 1, nil},
		{"contactors open, no stored request", saliaFake{cp: "B", status: "idle", setphase: "toggle", actual: "3", evseActual: "0", evseTarget: "3"}, true, 3, nil},
		{"charger ignored stored request on start", saliaFake{cp: "C", status: "idle", setphase: "3", actual: "3", evseActual: "1", evseTarget: "1"}, true, 1, nil},
		{"switch in progress", saliaFake{cp: "B", status: "progress", setphase: "1", actual: "3", evseActual: "0", evseTarget: "3"}, true, 0, api.ErrNotAvailable},
		{"no phase switching", saliaFake{cp: "C", status: "idle", actual: "0", evseActual: "3", evseTarget: "3"}, true, 0, api.ErrNotAvailable},
		{"unknown status treated as idle", saliaFake{cp: "C", status: "", setphase: "1", actual: "1", evseActual: "3", evseTarget: "3"}, true, 3, nil},
		{"empty contactor state", saliaFake{cp: "B", status: "idle", setphase: "1", actual: "3", evseActual: "", evseTarget: ""}, true, 1, nil},
	}

	for _, tc := range tc {
		t.Run(tc.name, func(t *testing.T) {
			p, err := newSaliaTest(t, &tc.fake, tc.phaseAbs).getPhases()
			if tc.err != nil {
				assert.ErrorIs(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, p)
		})
	}
}

func TestSaliaPhases1p3p(t *testing.T) {
	tc := []struct {
		name     string
		fake     saliaFake
		phaseAbs bool
		phases   int
		posts    []string
		err      error
	}{
		{"charging 3p, switch to 1p", saliaFake{cp: "C", status: "idle", setphase: "3", actual: "3", evseActual: "3", evseTarget: "3"}, true, 1, []string{"1"}, nil},
		{"repeat after ignored request", saliaFake{cp: "C", status: "idle", setphase: "1", actual: "3", evseActual: "3", evseTarget: "3"}, true, 1, []string{"1"}, nil},
		{"stale stored request is overwritten", saliaFake{cp: "C", status: "idle", setphase: "1", actual: "1", evseActual: "3", evseTarget: "3"}, true, 3, []string{"3"}, nil},
		{"consistent, nothing to do", saliaFake{cp: "C", status: "idle", setphase: "3", actual: "3", evseActual: "3", evseTarget: "3"}, true, 3, nil, nil},
		{"charger ignored stored request on start", saliaFake{cp: "C", status: "idle", setphase: "3", actual: "3", evseActual: "1", evseTarget: "1"}, true, 3, []string{"3"}, nil},
		{"not charging, request is stored", saliaFake{cp: "B", status: "idle", setphase: "3", actual: "3", evseActual: "0", evseTarget: "3"}, true, 1, []string{"1"}, nil},
		{"not charging, request already stored", saliaFake{cp: "B", status: "idle", setphase: "1", actual: "3", evseActual: "0", evseTarget: "3"}, true, 1, nil, nil},
		{"switch in progress", saliaFake{cp: "B", status: "progress", setphase: "3", actual: "1", evseActual: "0", evseTarget: "3"}, true, 1, nil, api.ErrNotAvailable},
		{"unknown status, switch", saliaFake{cp: "C", status: "", setphase: "3", actual: "3", evseActual: "3", evseTarget: "3"}, true, 1, []string{"1"}, nil},
		{"legacy firmware toggles", saliaFake{cp: "C", status: "idle", setphase: "toggle", actual: "3", evseActual: "3", evseTarget: "3"}, false, 1, []string{"toggle"}, nil},
	}

	for _, tc := range tc {
		t.Run(tc.name, func(t *testing.T) {
			err := newSaliaTest(t, &tc.fake, tc.phaseAbs).phases1p3p(tc.phases)
			if tc.err != nil {
				assert.ErrorIs(t, err, tc.err)
			} else {
				require.NoError(t, err)
			}

			var posts []string
			for _, p := range tc.fake.posts {
				posts = append(posts, p[salia.SetPhase])
			}
			assert.Equal(t, tc.posts, posts)
		})
	}
}

// ci/evse/phase must never break reading the rest of the API
func TestSaliaContactorPhaseLenient(t *testing.T) {
	for name, phase := range map[string]string{
		"fw 2.5.1":       `{"actual":"0","target":"3"}`,
		"fw 2.2.0":       `{"actual":"0"}`,
		"empty strings":  `{"actual":"","target":""}`,
		"null":           `{"actual":null,"target":null}`,
		"missing object": ``,
	} {
		t.Run(name, func(t *testing.T) {
			evse := `"basic":{"offered_current_limit":"6.0"}`
			if phase != "" {
				evse += `,"phase":` + phase
			}
			b := `{"secc":{"port0":{"ci":{"evse":{` + evse + `},"charge":{"cp":{"status":"B"}}},` +
				`"metering":{"power":{"active_total":{"actual":"100"}}}}}}`

			var res salia.Api
			require.NoError(t, json.Unmarshal([]byte(b), &res))
			assert.Equal(t, "B", res.Secc.Port0.Ci.Charge.Cp.Status)
			assert.Equal(t, 100.0, res.Secc.Port0.Metering.Power.ActiveTotal.Actual)
		})
	}
}

type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("unreachable")
}

// TestSaliaHeartbeatStops verifies that retries for an unreachable device end with the context
func TestSaliaHeartbeatStops(t *testing.T) {
	wb := newSaliaTest(t, new(saliaFake), true)
	wb.Client.Transport = failingTransport{}

	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())

		done := make(chan struct{})
		go func() {
			wb.heartbeat(ctx)
			close(done)
		}()

		time.Sleep(time.Minute) // heartbeat is retrying
		cancel()
		<-done
	})
}
