package fiat

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/require"
)

func TestSignRefreshesCredentialsBeforeExpiry(t *testing.T) {
	loginAttempted := errors.New("login attempted")
	for _, tc := range []struct {
		name        string
		untilExpiry time.Duration
		wantRefresh bool
	}{
		{"expired", -10 * time.Second, true},
		{"expiring soon", 30 * time.Second, true},
		{"still valid", 5 * time.Minute, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			identity := NewIdentity(util.NewLogger("fiat-test"), "", "")
			identity.creds = &credentials{Expiration: float64(time.Now().Add(tc.untilExpiry).Unix())}
			identity.Client.Transport = roundTripper(func(*http.Request) (*http.Response, error) {
				return nil, loginAttempted
			})

			req, err := http.NewRequest(http.MethodGet, "https://example.invalid", nil)
			require.NoError(t, err)
			err = identity.Sign(req, nil)
			if tc.wantRefresh {
				require.ErrorIs(t, err, loginAttempted)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
