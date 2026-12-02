package saic

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/vehicle/saic/requests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

func TestWakeupRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/vehicle/status", r.URL.Path)
		assert.Equal(t, requests.Sha256("test-vin"), r.URL.Query().Get("vin"))
		if r.URL.Query().Get("vehStatusReqType") != "2" {
			http.Error(w, "missing vehicle status request type", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	log := util.NewLogger("saic")
	identity := NewIdentity(log, "", "", server.URL+"/")
	identity.tokenSource = oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "test"})
	require.NoError(t, NewAPI(log, identity).Wakeup("test-vin"))
}

func TestWakeupResponse(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{name: "accepted", status: http.StatusAccepted},
		{name: "no content", status: http.StatusNoContent},
		{name: "empty", status: http.StatusOK},
		{name: "success", status: http.StatusOK, body: `{"code":0}`},
		{name: "application error", status: http.StatusOK, body: `{"code":1100003,"message":"invalid vehicle"}`, wantErr: "1100003: invalid vehicle"},
		{name: "accepted application error", status: http.StatusAccepted, body: `{"code":1100003,"message":"invalid vehicle"}`, wantErr: "1100003: invalid vehicle"},
		{name: "invalid response", status: http.StatusOK, body: `{`, wantErr: "decode response"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			log := util.NewLogger("saic")
			identity := NewIdentity(log, "", "", server.URL+"/")
			identity.tokenSource = oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "test"})
			err := NewAPI(log, identity).Wakeup("test-vin")
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestIdentityConcurrentLoginAndToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"data":{"access_token":"test","expires_in":3600}}`))
	}))
	defer server.Close()

	identity := NewIdentity(util.NewLogger("saic"), "", "", server.URL+"/")
	require.NoError(t, identity.Login())

	const workers = 8
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for range 10 {
				if err := identity.Login(); err != nil {
					errs <- err
					return
				}
				if _, err := identity.Token(); err != nil {
					errs <- err
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		assert.NoError(t, err)
	}
}

// TestTakeReturnsValueOnce verifies a stored value is returned exactly once,
// and every other state yields ErrMustRetry or starts a fresh request.
func TestTakeReturnsValueOnce(t *testing.T) {
	v := &API{log: util.NewLogger("saic")}

	// idle: no pending value and no poll -> caller must start a new query
	if _, _, query := v.take(); !query {
		t.Fatal("idle: expected query=true")
	}

	// background poll running -> ErrMustRetry, no new query, no value
	v.mu.Lock()
	v.state = stateRunning
	v.mu.Unlock()
	if _, err, query := v.take(); query || !errors.Is(err, api.ErrMustRetry) {
		t.Fatalf("running: got err=%v query=%v, want ErrMustRetry", err, query)
	}

	// a background value arrives
	var cs requests.ChargeStatus
	cs.RvsChargeStatus.Mileage = 4242
	v.store(cs)

	// returned exactly once with nil error
	res, err, query := v.take()
	if query || err != nil || res.RvsChargeStatus.Mileage != 4242 {
		t.Fatalf("first take: got mileage=%d err=%v query=%v, want value once", res.RvsChargeStatus.Mileage, err, query)
	}

	// consumed: the next call must start a fresh request again
	if _, _, query := v.take(); !query {
		t.Fatal("after consume: expected query=true")
	}
}
