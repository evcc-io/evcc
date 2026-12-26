package mercedes

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/oauth"
	"github.com/evcc-io/evcc/util/request"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

// authServer accepts all refresh tokens except revoked ones. Access tokens expire
// immediately, so each use refreshes.
type authServer struct {
	revoked  map[string]bool
	down     bool
	requests int
}

func (s *authServer) RoundTrip(req *http.Request) (*http.Response, error) {
	s.requests++

	if s.down {
		return nil, errors.New("not reachable")
	}

	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}

	data, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, err
	}

	code, res := http.StatusOK, `{"access_token":"access","expires_in":1}`
	if s.revoked[data.Get("refresh_token")] {
		code, res = http.StatusBadRequest, `{"error":"invalid_grant"}`
	}

	return &http.Response{
		StatusCode: code,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(res)),
		Request:    req,
	}, nil
}

func testIdentity(t *testing.T, srv *authServer) *Identity {
	t.Helper()

	log := util.NewLogger("test")
	v := &Identity{Helper: request.NewHelper(log), log: log, account: t.Name(), region: "EMEA"}
	v.Helper.Transport = srv

	v.ts = oauth.RefreshTokenSource(log, &oauth2.Token{RefreshToken: "old"}, v.refreshToken)

	mu.Lock()
	addInstance(v.account, v)
	mu.Unlock()

	t.Cleanup(func() {
		mu.Lock()
		delete(identities, v.account)
		mu.Unlock()
		_ = settings.Delete(v.settingsKey())
	})

	return v
}

func TestRefreshIdle(t *testing.T) {
	srv := &authServer{revoked: make(map[string]bool)}
	v := testIdentity(t, srv)

	v.refreshIdle()
	v.refreshIdle()
	assert.Equal(t, 2, srv.requests, "idle token not refreshed")

	srv.revoked["old"] = true
	v.refreshIdle()
	v.refreshIdle()
	assert.Equal(t, 3, srv.requests, "rejected token retried")
}

func TestKeepAliveCanceled(t *testing.T) {
	v := &Identity{clock: clock.NewMock()}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	done := make(chan struct{})
	go func() {
		v.keepAlive(ctx)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("keep-alive not stopped")
	}
}

func TestRejectedTokenReplaced(t *testing.T) {
	srv := &authServer{revoked: map[string]bool{"old": true}}
	v := testIdentity(t, srv)

	log := util.NewLogger("test")

	_, err := NewIdentity(log, &oauth2.Token{RefreshToken: "old"}, v.account, v.region)
	require.ErrorIs(t, err, oauth.ErrTokenExpired)

	// login requires a token that is valid for a while
	res, err := NewIdentity(log, &oauth2.Token{AccessToken: "new", RefreshToken: "new", Expiry: time.Now().Add(time.Hour)}, v.account, v.region)
	require.NoError(t, err)
	assert.Same(t, v, res)

	// existing users of the shared instance recover as well
	token, err := v.Token()
	require.NoError(t, err)
	assert.Equal(t, "new", token.AccessToken)
}

func TestRejectedStateKeptOnTransientError(t *testing.T) {
	srv := &authServer{revoked: map[string]bool{"old": true}}
	v := testIdentity(t, srv)

	_, err := v.Token()
	require.True(t, oauth.Rejected(err))

	srv.down = true
	_, err = v.Token()
	require.Error(t, err)

	requests := srv.requests
	v.refreshIdle()
	assert.Equal(t, requests, srv.requests, "rejected token retried")

	log := util.NewLogger("test")

	_, err = NewIdentity(log, nil, v.account, v.region)
	require.ErrorIs(t, err, oauth.ErrTokenExpired)

	_, err = NewIdentity(log, &oauth2.Token{AccessToken: "new", RefreshToken: "new", Expiry: time.Now().Add(time.Hour)}, v.account, v.region)
	require.NoError(t, err)

	token, err := v.Token()
	require.NoError(t, err)
	assert.Equal(t, "new", token.AccessToken)
}

func TestTransientErrorKeepsLogin(t *testing.T) {
	srv := &authServer{down: true}
	v := testIdentity(t, srv)

	res, err := NewIdentity(util.NewLogger("test"), &oauth2.Token{AccessToken: "new", Expiry: time.Now().Add(time.Hour)}, v.account, v.region)
	require.NoError(t, err)
	assert.Same(t, v, res)

	srv.down = false
	token, err := v.Token()
	require.NoError(t, err)
	assert.Equal(t, "access", token.AccessToken)
}
