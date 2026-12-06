package bluelink

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testCCSPApplicationID/testCfb are copied from the real production Kia EU
// config (vehicle/bluelink.go) so Identity.stamp() succeeds during Login's
// getDeviceID call - not secrets, both are already public there.
const (
	testCCSPApplicationID = "a2b8469b-30a3-4361-8e13-6fceea8fbe74"
	testCfb               = "wLTVxwidmH8CfJYBWSnHD6E0huk0ozdiuygB4hLkM5XCgzAL1Dk5sE36d/bx5PFMbZs="
)

// deviceIDHandler serves Identity.getDeviceID's device registration endpoint,
// which Login always calls after either auth path succeeds.
func deviceIDHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, `{"RetCode":"S","ResMsg":{"DeviceID":"test-device-id"}}`)
}

// legacyTokenHandler serves the legacy refresh_token grant endpoint used by
// Identity.refreshToken.
func legacyTokenHandler(accessToken, refreshToken string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":%q,"refresh_token":%q,"expires_in":3600}`, accessToken, refreshToken)
	}
}

// newLoginTestIdentity builds an Identity suitable for exercising the public
// Login() method end to end, including the legacy getDeviceID call it always
// makes. cci == nil mirrors a brand without CCI support (e.g. Hyundai AU).
func newLoginTestIdentity(t *testing.T, loginURL, deviceURL, cciURL string, cci *CCIConfig) *Identity {
	t.Helper()

	config := Config{
		Brand:             "kia-login-test:" + t.Name(),
		URI:               deviceURL,
		CCSPServiceID:     "test-ccsp-service-id",
		CCSPServiceSecret: "test-ccsp-secret",
		CCSPApplicationID: testCCSPApplicationID,
		Cfb:               testCfb,
		LoginFormHost:     loginURL,
		PushType:          "APNS",
		CCI:               cci,
	}
	if cci != nil {
		config.CCI.APIURL = cciURL
	}

	return NewIdentity(util.NewLogger("test"), config)
}

func testCCIConfig() *CCIConfig {
	return &CCIConfig{
		OneAppClientID:       "test-client-id",
		OneAppRedirectURI:    "https://oneapp.kia.com/redirect",
		PackageID:            "com.kia.oneapp.eu",
		ClientName:           "kia",
		OSVersion:            "27",
		NotificationProvider: "IOS_APPSTORE",

		FingerprintClientName: "KiaEU",
		FingerprintKey:        "yb4Z1n2nlKe" + "ukNilE7QEdb" + "KB34nStPVa",
		BrandLabel:            "Kia",
	}
}

// TestLoginUsesLegacyWhenCCIIsNil covers brands without CCI support (Hyundai
// AU): Login must always use the unmodified legacy refreshToken path
func TestLoginUsesLegacyWhenCCIIsNil(t *testing.T) {
	for _, tt := range []struct {
		name     string
		password string
	}{
		{"legacy-shaped password", strings.Repeat("A", 48)},
		{"real-looking password", "s3cret-Passw0rd!"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/auth/api/v2/user/oauth2/token", legacyTokenHandler("legacy-access", "legacy-refresh"))
			loginSrv := httptest.NewServer(mux)
			defer loginSrv.Close()

			deviceSrv := httptest.NewServer(http.HandlerFunc(deviceIDHandler))
			defer deviceSrv.Close()

			identity := newLoginTestIdentity(t, loginSrv.URL, deviceSrv.URL, "", nil)

			require.NoError(t, identity.Login("user@example.com", tt.password, "en", "kia"))

			token, err := identity.Token()
			require.NoError(t, err)
			assert.Equal(t, "legacy-access", token.AccessToken)
		})
	}
}

// TestLoginPrefersLegacyToken covers a CCI-capable brand whose configured
// password is still a valid legacy refresh_token: the CCI path must not be used
// (its endpoint is left unreachable, so routing there would fail the test)
func TestLoginPrefersLegacyToken(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/api/v2/user/oauth2/token", legacyTokenHandler("legacy-access-2", "legacy-refresh-2"))
	loginSrv := httptest.NewServer(mux)
	defer loginSrv.Close()

	deviceSrv := httptest.NewServer(http.HandlerFunc(deviceIDHandler))
	defer deviceSrv.Close()

	identity := newLoginTestIdentity(t, loginSrv.URL, deviceSrv.URL, unreachable, testCCIConfig())

	require.NoError(t, identity.Login("user@example.com", strings.Repeat("A", 48), "en", "kia"))

	token, err := identity.Token()
	require.NoError(t, err)
	assert.Equal(t, "legacy-access-2", token.AccessToken)
}

// TestLoginFallsBackToRandomDeviceID covers a CCI-capable brand whose legacy
// device registration fails: Login must continue with a random device id
func TestLoginFallsBackToRandomDeviceID(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/api/v2/user/oauth2/token", legacyTokenHandler("legacy-access", "legacy-refresh"))
	loginSrv := httptest.NewServer(mux)
	defer loginSrv.Close()

	deviceSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer deviceSrv.Close()

	identity := newLoginTestIdentity(t, loginSrv.URL, deviceSrv.URL, unreachable, testCCIConfig())
	require.NoError(t, identity.Login("user@example.com", strings.Repeat("A", 48), "en", "kia"))
	assert.NotEmpty(t, identity.deviceID)

	identity = newLoginTestIdentity(t, loginSrv.URL, deviceSrv.URL, "", nil)
	require.Error(t, identity.Login("user@example.com", strings.Repeat("A", 48), "en", "kia"))
}

// TestLoginUsesCCIAndWiresRefreshCCI covers a CCI-capable brand with an account
// password: Login must fall back to the CCI login and wire TokenSource to refreshCCI
func TestLoginUsesCCIAndWiresRefreshCCI(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	loginMux := http.NewServeMux()
	loginMux.HandleFunc("/auth/api/v2/user/oauth2/authorize", okHandler)
	loginMux.HandleFunc("/auth/api/v1/accounts/certs", certsHandler(priv))
	loginMux.HandleFunc("/auth/account/signin", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		ciphertext, err := hex.DecodeString(r.FormValue("password"))
		require.NoError(t, err)
		_, err = rsa.DecryptPKCS1v15(rand.Reader, priv, ciphertext)
		require.NoError(t, err)

		w.Header().Set("Location", "https://oneapp.kia.com/redirect?code=testcode&state=ccsp")
		w.WriteHeader(http.StatusFound)
	})
	loginSrv := httptest.NewServer(loginMux)
	defer loginSrv.Close()

	var refreshCalls atomic.Int32
	var exchangeCalls atomic.Int32
	cciMux := http.NewServeMux()
	cciMux.HandleFunc("POST /auth/v1/token", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"accessToken": "cci-access", "refreshToken": "cci-refresh",
			"nonCcsToken": "non-ccs", "exchangeableAccessToken": "exch-access",
			"exchangeableRefreshToken": "exch-refresh", "nonCcsRefreshToken": "non-ccs-refresh",
			"idToken": "id-1", "expiresIn": 3599,
		})
	})
	cciMux.HandleFunc("POST /auth/v1/token-exchange", func(w http.ResponseWriter, _ *http.Request) {
		// the first (login) exchange returns a token expiring inside oauth2's
		// 10s buffer, so the next Token() call triggers exactly one refresh
		resp := map[string]any{"accessToken": "ccs-token-2", "expiresTime": time.Now().Add(time.Hour).Unix()}
		if exchangeCalls.Add(1) == 1 {
			resp["accessToken"] = "ccs-token-1"
			resp["expiresTime"] = time.Now().Add(5 * time.Second).Unix()
		}
		_ = json.NewEncoder(w).Encode(resp)
	})
	cciMux.HandleFunc("POST /auth/v2/token-refresh", func(w http.ResponseWriter, _ *http.Request) {
		refreshCalls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"accessToken": "cci-access-2", "refreshToken": "cci-refresh-2",
		})
	})
	cciSrv := httptest.NewServer(cciMux)
	defer cciSrv.Close()

	deviceSrv := httptest.NewServer(http.HandlerFunc(deviceIDHandler))
	defer deviceSrv.Close()

	identity := newLoginTestIdentity(t, loginSrv.URL, deviceSrv.URL, cciSrv.URL, testCCIConfig())

	require.NoError(t, identity.Login("user@example.com", "s3cret-Passw0rd!", "en", "kia"))

	// the freshly issued token is inside the expiry buffer, so this Token()
	// call must trigger exactly one refresh against the CCI endpoint
	token, err := identity.Token()
	require.NoError(t, err)
	assert.Equal(t, "ccs-token-2", token.AccessToken)
	assert.EqualValues(t, 1, refreshCalls.Load(), "expected TokenSource to be wired to refreshCCI")

	// the now long-lived token must not trigger a further refresh
	_, err = identity.Token()
	require.NoError(t, err)
	assert.EqualValues(t, 1, refreshCalls.Load(), "unexpected additional refresh")
}

// TestLoginPropagatesLegacyError covers the legacy path: a failure there must
// surface through Login prefixed with evcc's existing "login failed: " convention.
func TestLoginPropagatesLegacyError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/api/v2/user/oauth2/token", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	})
	loginSrv := httptest.NewServer(mux)
	defer loginSrv.Close()

	identity := newLoginTestIdentity(t, loginSrv.URL, unreachable, "", nil)

	err := identity.Login("user@example.com", strings.Repeat("A", 48), "en", "kia")
	require.Error(t, err)
	assert.True(t, strings.HasPrefix(err.Error(), "login failed:"), "got: %s", err.Error())
}

// TestLoginPropagatesCCIError covers the CCI path: a failure there must surface
// prefixed with "login failed: ", the same convention as the legacy path
func TestLoginPropagatesCCIError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/api/v2/user/oauth2/authorize", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("Your request looks like abusing our system"))
	})
	loginSrv := httptest.NewServer(mux)
	defer loginSrv.Close()

	identity := newLoginTestIdentity(t, loginSrv.URL, unreachable, unreachable, testCCIConfig())

	err := identity.Login("user@example.com", "s3cret-Passw0rd!", "en", "kia")
	require.Error(t, err)
	assert.True(t, strings.HasPrefix(err.Error(), "login failed:"), "got: %s", err.Error())
	assert.Contains(t, err.Error(), "WAF")
}

func TestRequestKeepsExistingAuthorization(t *testing.T) {
	identity := testIdentity(t, "")

	req, err := http.NewRequest(http.MethodPost, "https://example.invalid/", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer ctrl")

	require.NoError(t, identity.Request(req))
	assert.Equal(t, "Bearer ctrl", req.Header.Get("Authorization"))
}

// testPassword is the account password of the refresh rejection tests
const testPassword = "s3cret-Passw0rd!"

// newRefreshRejectionServers serves a CCI login whose first token expires
// inside oauth2's expiry buffer and a token-refresh endpoint answering with
// refreshStatus. It returns the login and CCI URLs and the login counter.
func newRefreshRejectionServers(t *testing.T, refreshStatus int) (string, string, *atomic.Int32) {
	t.Helper()

	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	var logins atomic.Int32
	loginMux := http.NewServeMux()
	loginMux.HandleFunc("/auth/api/v2/user/oauth2/authorize", okHandler)
	loginMux.HandleFunc("/auth/api/v1/accounts/certs", certsHandler(priv))
	loginMux.HandleFunc("/auth/account/signin", func(w http.ResponseWriter, r *http.Request) {
		// every login, including the fallback, must send the configured password
		require.NoError(t, r.ParseForm())
		ciphertext, err := hex.DecodeString(r.FormValue("password"))
		require.NoError(t, err)
		plain, err := rsa.DecryptPKCS1v15(rand.Reader, priv, ciphertext)
		require.NoError(t, err)
		assert.Equal(t, testPassword, string(plain))

		logins.Add(1)
		w.Header().Set("Location", "https://oneapp.kia.com/redirect?code=testcode&state=ccsp")
		w.WriteHeader(http.StatusFound)
	})
	loginSrv := httptest.NewServer(loginMux)
	t.Cleanup(loginSrv.Close)

	var exchanges atomic.Int32
	cciMux := http.NewServeMux()
	cciMux.HandleFunc("POST /auth/v1/token", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"accessToken": "cci-access", "refreshToken": "cci-refresh", "expiresIn": 3599,
		})
	})
	cciMux.HandleFunc("POST /auth/v1/token-exchange", func(w http.ResponseWriter, _ *http.Request) {
		// the first (login) exchange expires inside the expiry buffer, so the
		// next Token() call has to refresh
		n := exchanges.Add(1)
		resp := map[string]any{"accessToken": fmt.Sprintf("ccs-token-%d", n), "expiresTime": time.Now().Add(time.Hour).Unix()}
		if n == 1 {
			resp["expiresTime"] = time.Now().Add(5 * time.Second).Unix()
		}
		_ = json.NewEncoder(w).Encode(resp)
	})
	cciMux.HandleFunc("POST /auth/v2/token-refresh", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(refreshStatus)
	})
	cciMux.HandleFunc("POST /domain/api/v2/auth/token-refresh", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(refreshStatus)
	})
	cciSrv := httptest.NewServer(cciMux)
	t.Cleanup(cciSrv.Close)

	return loginSrv.URL, cciSrv.URL, &logins
}

// TestLoginFallsBackToPasswordLoginWhenRefreshRejected covers a refresh token
// the server revoked while evcc is running: the token source must log in
// again with the password instead of failing until restart
func TestLoginFallsBackToPasswordLoginWhenRefreshRejected(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			loginURL, cciURL, logins := newRefreshRejectionServers(t, status)

			deviceSrv := httptest.NewServer(http.HandlerFunc(deviceIDHandler))
			defer deviceSrv.Close()

			identity := newLoginTestIdentity(t, loginURL, deviceSrv.URL, cciURL, testCCIConfig())
			require.NoError(t, identity.Login("user@example.com", testPassword, "en", "kia"))
			require.EqualValues(t, 1, logins.Load())

			token, err := identity.Token()
			require.NoError(t, err)
			assert.Equal(t, "ccs-token-2", token.AccessToken)
			assert.EqualValues(t, 2, logins.Load(), "expected a password login after the rejected refresh")
		})
	}
}

// TestLoginKeepsRefreshOnServerError covers a temporarily unavailable backend:
// a password login would not help, so the refresh error must surface as is
func TestLoginKeepsRefreshOnServerError(t *testing.T) {
	loginURL, cciURL, logins := newRefreshRejectionServers(t, http.StatusBadGateway)

	deviceSrv := httptest.NewServer(http.HandlerFunc(deviceIDHandler))
	defer deviceSrv.Close()

	identity := newLoginTestIdentity(t, loginURL, deviceSrv.URL, cciURL, testCCIConfig())
	require.NoError(t, identity.Login("user@example.com", testPassword, "en", "kia"))

	_, err := identity.Token()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "502")
	assert.EqualValues(t, 1, logins.Load(), "unexpected password login on a server error")
}

// TestRefreshCCIOrLoginLimitsRelogins covers a refresh the server keeps
// rejecting: at most one password login per cciReloginInterval
func TestRefreshCCIOrLoginLimitsRelogins(t *testing.T) {
	loginURL, cciURL, logins := newRefreshRejectionServers(t, http.StatusBadRequest)

	deviceSrv := httptest.NewServer(http.HandlerFunc(deviceIDHandler))
	defer deviceSrv.Close()

	identity := newLoginTestIdentity(t, loginURL, deviceSrv.URL, cciURL, testCCIConfig())
	require.NoError(t, identity.Login("user@example.com", testPassword, "en", "kia"))
	require.EqualValues(t, 1, logins.Load())

	refresh := identity.refreshCCIOrLogin(testPassword)

	// first rejection logs in again
	_, err := refresh(nil)
	require.NoError(t, err)
	assert.EqualValues(t, 2, logins.Load())

	// a further rejection within the interval surfaces the refresh error
	_, err = refresh(nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "400")
	assert.EqualValues(t, 2, logins.Load(), "unexpected password login within the interval")

	// once the interval has passed, the next rejection logs in again
	identity.lastRelogin = time.Now().Add(-cciReloginInterval - time.Minute)
	_, err = refresh(nil)
	require.NoError(t, err)
	assert.EqualValues(t, 3, logins.Load())
}
