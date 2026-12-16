package charger

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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

// request stored while not charging, charger kept charging on 3p
func TestSaliaGetPhasesUsesContactorState(t *testing.T) {
	f := &saliaFake{cp: "C", status: "idle", setphase: "toggle", actual: "1", evseActual: "3", evseTarget: "3"}

	p, err := newSaliaTest(t, f, true).getPhases()
	require.NoError(t, err)
	assert.Equal(t, 3, p)

	// legacy behavior unchanged
	p, err = newSaliaTest(t, f, false).getPhases()
	require.NoError(t, err)
	assert.Equal(t, 1, p)
}

func TestSaliaGetPhasesWhileOpen(t *testing.T) {
	// paused: contactors open, target is what will be used on restart
	f := &saliaFake{cp: "B", status: "idle", setphase: "3", actual: "3", evseActual: "0", evseTarget: "3"}
	p, err := newSaliaTest(t, f, true).getPhases()
	require.NoError(t, err)
	assert.Equal(t, 3, p)

	// open with stored absolute request: applied on (re)start, report it
	f.setphase = "1"
	p, err = newSaliaTest(t, f, true).getPhases()
	require.NoError(t, err)
	assert.Equal(t, 1, p)

	// switch in progress: unknown
	f.status = "progress"
	_, err = newSaliaTest(t, f, true).getPhases()
	assert.ErrorIs(t, err, api.ErrNotAvailable)
}

func TestSaliaPhases1p3pAbsolute(t *testing.T) {
	// charging 3p, switch to 1p sends absolute value
	f := &saliaFake{cp: "C", status: "idle", setphase: "3", actual: "3", evseActual: "3", evseTarget: "3"}
	wb := newSaliaTest(t, f, true)
	require.NoError(t, wb.phases1p3p(1))
	require.Len(t, f.posts, 1)
	assert.Equal(t, "1", f.posts[0][salia.SetPhase])

	// repeat is safe (idempotent value), no toggle
	require.NoError(t, wb.phases1p3p(1))
	assert.Equal(t, "1", f.posts[1][salia.SetPhase])
}

func TestSaliaPhases1p3pStaleRequest(t *testing.T) {
	// contactors already 3p, but a stale "1" request is stored: must be overwritten
	f := &saliaFake{cp: "C", status: "idle", setphase: "1", actual: "1", evseActual: "3", evseTarget: "3"}
	wb := newSaliaTest(t, f, true)
	require.NoError(t, wb.phases1p3p(3))
	require.Len(t, f.posts, 1)
	assert.Equal(t, "3", f.posts[0][salia.SetPhase])

	// fully consistent: nothing to do
	f.setphase, f.actual, f.posts = "3", "3", nil
	require.NoError(t, wb.phases1p3p(3))
	assert.Empty(t, f.posts)
}

// charger started on 1p although "3" was stored before charging: request is sent again
func TestSaliaPhases1p3pIgnoredOnStart(t *testing.T) {
	f := &saliaFake{cp: "C", status: "idle", setphase: "3", actual: "3", evseActual: "1", evseTarget: "1"}
	wb := newSaliaTest(t, f, true)

	p, err := wb.getPhases()
	require.NoError(t, err)
	assert.Equal(t, 1, p)

	require.NoError(t, wb.phases1p3p(3))
	require.Len(t, f.posts, 1)
	assert.Equal(t, "3", f.posts[0][salia.SetPhase])
}

// evcc switches a disabled charger right before enabling it: request is stored, no repeated posts
func TestSaliaPhases1p3pWhileDisabled(t *testing.T) {
	f := &saliaFake{cp: "B", status: "idle", setphase: "3", actual: "3", evseActual: "0", evseTarget: "3"}
	wb := newSaliaTest(t, f, true)
	require.NoError(t, wb.phases1p3p(1))
	require.Len(t, f.posts, 1)
	assert.Equal(t, "1", f.posts[0][salia.SetPhase])

	f.setphase = "1" // charger stored the request
	require.NoError(t, wb.phases1p3p(1))
	assert.Len(t, f.posts, 1)
}

func TestSaliaPhases1p3pInProgress(t *testing.T) {
	f := &saliaFake{cp: "B", status: "progress", setphase: "3", actual: "1", evseActual: "0", evseTarget: "3"}
	wb := newSaliaTest(t, f, true)
	assert.ErrorIs(t, wb.phases1p3p(1), api.ErrMustRetry)
	assert.Empty(t, f.posts)
}

func TestSaliaPhases1p3pLegacyToggle(t *testing.T) {
	f := &saliaFake{cp: "C", status: "idle", setphase: "toggle", actual: "3", evseActual: "3", evseTarget: "3"}
	wb := newSaliaTest(t, f, false)
	require.NoError(t, wb.phases1p3p(1))
	require.Len(t, f.posts, 1)
	assert.Equal(t, "toggle", f.posts[0][salia.SetPhase])
}
