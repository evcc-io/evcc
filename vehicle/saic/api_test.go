package saic

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/vehicle/saic/requests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestWakeupSequence(t *testing.T) {
	tests := []struct {
		name       string
		failPath   string
		response   string
		wantErr    string
		wantStarts int
		wantDebug  bool
	}{
		{name: "success", wantStarts: 1},
		{name: "vehicle rejected", failPath: "/vehicle/charging/control",
			response: `{"code":0,"data":{"chrgCtrlDspCmd":3,"chrgCtrlResp":254,"rvcReqSts":3}}`,
			wantErr:  "chrgCtrlResp=254, rvcReqSts=3", wantStarts: 1, wantDebug: true},
		{name: "vehicle rejected with other reason", failPath: "/vehicle/charging/control",
			response: `{"code":0,"data":{"chrgCtrlDspCmd":3,"chrgCtrlResp":7,"rvcReqSts":3}}`,
			wantErr:  "chrgCtrlResp=7, rvcReqSts=3", wantStarts: 1, wantDebug: true},
		{name: "missing acknowledgement", failPath: "/vehicle/charging/control",
			response: `{"code":0,"data":{}}`, wantErr: "chrgCtrlResp=0, rvcReqSts=0", wantStarts: 1},
		{name: "refresh rejected", failPath: "/vehicle/status",
			response: `{"code":1100003,"message":"invalid vehicle"}`, wantErr: "refresh: 1100003"},
		{name: "charging data rejected", failPath: "/vehicle/charging/mgmtData",
			response: `{"code":1100003,"message":"invalid vehicle"}`, wantErr: "charging data: 1100003"},
		{name: "invalid response", failPath: "/vehicle/status",
			response: `{`, wantErr: "decode response"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				log := util.NewLogger(t.Name())
				var debugLog, errorLog bytes.Buffer
				log.DEBUG.SetOutput(&debugLog)
				log.ERROR.SetOutput(&errorLog)
				identity := NewIdentity(log, "", "", "https://example.com/")
				identity.tokenSource = oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "test"})
				v := NewAPI(log, identity)
				starts := 0
				completed := make(chan struct{})
				var dataCompleted time.Time
				polls := make(map[string]int)
				v.Client.Transport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
					path := r.URL.Path
					header := make(http.Header)
					body := `{"code":0,"data":{}}`
					assert.Empty(t, r.Header.Get("Authorization"))
					assert.Empty(t, r.Header.Get("REGION"))
					assert.NotContains(t, r.UserAgent(), "Europe/")
					assert.Equal(t, "application/json;charset=utf-8", r.Header.Get("Content-Type"))
					if path == "/vehicle/charging/control" {
						assert.Equal(t, http.MethodPost, r.Method)
						assert.GreaterOrEqual(t, time.Since(dataCompleted), 15*time.Second)
						ciphertext, err := io.ReadAll(r.Body)
						require.NoError(t, err)
						stamp := r.Header.Get("app-send-date")
						key := requests.Md5(requests.Md5(path+requests.TENANT_ID+"test"+requests.USER_TYPE) +
							stamp + requests.CONTENT_ENCRYPTED + "application/json")
						plain := requests.Decrypt(string(ciphertext), key, requests.Md5(stamp))
						assert.JSONEq(t, `{"vin":"`+requests.Sha256("test-vin")+`","chrgCtrlReq":1,"tboxEleccLckCtrlReq":0,"tboxV2XReq":0}`, plain)
					} else {
						assert.Equal(t, http.MethodGet, r.Method)
						assert.Equal(t, requests.Sha256("test-vin"), r.URL.Query().Get("vin"))
					}
					if path == "/vehicle/status" {
						assert.Equal(t, "2", r.URL.Query().Get("vehStatusReqType"))
					}
					if r.Header.Get("event-id") == "0" {
						if path == "/vehicle/charging/control" {
							starts++
						}
						header.Set("event-id", path)
						body = `{"code":0}`
					} else {
						assert.Equal(t, path, r.Header.Get("event-id"))
						polls[path]++
						if polls[path] == 1 {
							body = `{"code":4}`
						} else if path == tc.failPath {
							body = tc.response
						} else if path == "/vehicle/charging/control" {
							body = `{"code":0,"data":{"chrgCtrlDspCmd":1,"chrgCtrlResp":1,"rvcReqSts":2}}`
						}
						if polls[path] == 2 && path == "/vehicle/charging/mgmtData" {
							dataCompleted = time.Now()
						}
						if polls[path] == 2 && (path == tc.failPath || path == "/vehicle/charging/control") {
							close(completed)
						}
					}
					return &http.Response{StatusCode: http.StatusOK, Header: header,
						Body: io.NopCloser(strings.NewReader(body))}, nil
				})
				require.NoError(t, v.Wakeup("test-vin"))
				<-completed
				synctest.Wait()
				if tc.wantDebug {
					assert.Contains(t, debugLog.String(), tc.wantErr)
					assert.Empty(t, errorLog.String())
				} else if tc.wantErr != "" {
					assert.Contains(t, errorLog.String(), tc.wantErr)
				} else {
					assert.Empty(t, errorLog.String())
					assert.Contains(t, debugLog.String(), "start charging acknowledged")
				}
				if tc.wantErr != "" {
					assert.NotContains(t, debugLog.String(), "start charging acknowledged")
				}
				assert.Equal(t, tc.wantStarts, starts)
			})
		})
	}
}

func TestCompletionSessionRenewal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := util.NewLogger("saic")
		identity := NewIdentity(log, "", "", "https://example.com/")
		identity.tokenSource = oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "old"})
		identity.Client.Transport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			assert.Equal(t, "/oauth/token", r.URL.Path)
			assert.Equal(t, requests.PARAM_AUTHENTICATION, r.Header.Get("Authorization"))
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header),
				Body: io.NopCloser(strings.NewReader(`{"code":0,"data":{"access_token":"new","expires_in":3600}}`))}, nil
		})
		v := NewAPI(log, identity)
		var events, tokens []string
		v.Client.Transport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			events = append(events, r.Header.Get("event-id"))
			tokens = append(tokens, r.Header.Get("blade-auth"))
			header := make(http.Header)
			code, body := http.StatusOK, `{"code":0}`
			switch len(events) {
			case 1:
				header.Set("event-id", "accepted")
			case 2:
				code = http.StatusUnauthorized
			case 3:
				body = `{"code":4}`
			default:
				body = `{"code":0,"data":{"chrgCtrlResp":1,"rvcReqSts":2}}`
			}
			return &http.Response{StatusCode: code, Header: header,
				Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		var result requests.ChargingControl
		require.NoError(t, v.completeRequest(context.Background(), http.MethodPost,
			"vehicle/charging/control", "{}", &result))
		assert.Equal(t, []string{"0", "accepted", "accepted", "accepted"}, events)
		assert.Equal(t, []string{"old", "old", "new", "new"}, tokens)
		assert.Equal(t, 2, result.RvcReqSts)
	})
}

func TestWakeupNonblocking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := util.NewLogger("saic")
		identity := NewIdentity(log, "", "", "https://example.com/")
		identity.tokenSource = oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "test"})
		v := NewAPI(log, identity)
		blocked := make(chan struct{})
		var calls atomic.Int32
		v.Client.Transport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			<-blocked
			return &http.Response{StatusCode: http.StatusBadRequest, Header: make(http.Header),
				Body: io.NopCloser(strings.NewReader(""))}, nil
		})
		require.NoError(t, v.Wakeup("test-vin"))
		synctest.Wait()
		require.NoError(t, v.Wakeup("test-vin"))
		synctest.Wait()
		assert.EqualValues(t, 1, calls.Load(), "overlapping wake-up must not start another sequence")
		close(blocked)
		synctest.Wait()
		require.NoError(t, v.Wakeup("test-vin"))
		synctest.Wait()
		assert.EqualValues(t, 2, calls.Load())
	})
}

// TestStatusEmptyFirstResponse verifies that only the event id of the first response matters.
func TestStatusEmptyFirstResponse(t *testing.T) {
	log := util.NewLogger("saic")
	identity := NewIdentity(log, "", "", "https://example.com/")
	identity.tokenSource = oauth2.StaticTokenSource(new(oauth2.Token))
	v := NewAPI(log, identity)
	v.Client.Transport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		header := make(http.Header)
		header.Set("event-id", "accepted")
		var body string
		if r.Header.Get("event-id") == "accepted" {
			body = `{"code":0,"data":{"chrgMgmtData":{"bmsPackSOCDsp":500}}}`
		}
		return &http.Response{StatusCode: http.StatusOK, Header: header,
			Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	res, err := v.Status("test-vin")
	require.NoError(t, err)
	assert.EqualValues(t, 500, res.ChrgMgmtData.BmsPackSOCDsp)
}

func TestCompletionMissingEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, body := range []string{`{"code":0}`, `{"code":4}`} {
			log := util.NewLogger("saic")
			identity := NewIdentity(log, "", "", "https://example.com/")
			identity.tokenSource = oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "test"})
			v := NewAPI(log, identity)
			calls := 0
			v.Client.Transport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header),
					Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			var result requests.ChargingControl
			require.ErrorContains(t, v.completeRequest(context.Background(), http.MethodPost,
				"vehicle/charging/control", "{}", &result), "missing event id")
			assert.Equal(t, 1, calls)
		}
	})
}

func TestCompletionTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := util.NewLogger("saic")
		identity := NewIdentity(log, "", "", "https://example.com/")
		identity.tokenSource = oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "test"})
		v := NewAPI(log, identity)
		var events []string
		v.Client.Transport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			events = append(events, r.Header.Get("event-id"))
			header := make(http.Header)
			header.Set("event-id", "accepted")
			return &http.Response{StatusCode: http.StatusOK, Header: header,
				Body: io.NopCloser(strings.NewReader(`{"code":0,"data":null}`))}, nil
		})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var result requests.ChargingControl
		require.ErrorIs(t, v.completeRequest(ctx, http.MethodPost,
			"vehicle/charging/control", "{}", &result), context.DeadlineExceeded)
		assert.Equal(t, []string{"0", "accepted", "accepted"}, events)
	})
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
