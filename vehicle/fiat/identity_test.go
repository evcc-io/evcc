package fiat

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSignRefreshesCredentialsBeforeExpiry(t *testing.T) {
	loginAttempted := errors.New("login attempted")
	for _, tc := range []struct {
		name        string
		untilExpiry time.Duration
		wantRefresh bool
		wantError   bool
	}{
		{"expired", -10 * time.Second, true, true},
		{"expiring soon", 30 * time.Second, true, false},
		{"still valid", 5 * time.Minute, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			identity := NewIdentity(util.NewLogger("fiat-test"), "", "")
			identity.creds = &credentials{
				SessionToken: "existing-token",
				Expiration:   float64(time.Now().Add(tc.untilExpiry).Unix()),
			}
			var refreshed bool
			identity.Client.Transport = roundTripper(func(*http.Request) (*http.Response, error) {
				refreshed = true
				return nil, loginAttempted
			})

			req, err := http.NewRequest(http.MethodGet, "https://example.invalid", nil)
			require.NoError(t, err)
			err = identity.Sign(req, nil)
			assert.Equal(t, tc.wantRefresh, refreshed)
			if tc.wantError {
				assert.ErrorIs(t, err, loginAttempted)
				assert.Empty(t, req.Header.Get("Authorization"))
			} else {
				assert.NoError(t, err)
				assert.Equal(t, "existing-token", req.Header.Get("X-Amz-Security-Token"))
			}
		})
	}
}

func TestSignSharesConcurrentRefresh(t *testing.T) {
	identity := NewIdentity(util.NewLogger("fiat-test"), "", "")
	identity.creds = &credentials{Expiration: float64(time.Now().Add(30 * time.Second).Unix())}
	expires := time.Now().Add(time.Hour).Unix()
	var logins atomic.Int32
	identity.Client.Transport = roundTripper(func(req *http.Request) (*http.Response, error) {
		body := "{}"
		switch req.URL.Path {
		case "/accounts.webSdkBootstrap":
			logins.Add(1)
		case "/accounts.login":
			body = `{"UID":"account"}`
		case "/":
			body = fmt.Sprintf(`{"Credentials":{"SessionToken":"new-token","Expiration":%d}}`, expires)
		}
		return &http.Response{StatusCode: http.StatusOK, Request: req, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	t.Run("concurrent requests", func(t *testing.T) {
		for i := range 4 {
			t.Run(fmt.Sprint(i), func(t *testing.T) {
				t.Parallel()

				req, err := http.NewRequest(http.MethodGet, "https://example.invalid", nil)
				require.NoError(t, err)
				assert.NoError(t, identity.Sign(req, nil))
				assert.Equal(t, "new-token", req.Header.Get("X-Amz-Security-Token"))
				assert.Equal(t, "account", identity.UID())
			})
		}
	})
	assert.EqualValues(t, 1, logins.Load())
}
