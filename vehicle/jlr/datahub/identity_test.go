package datahub

import (
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func verifyAssertion(t *testing.T, s string, key *rsa.PrivateKey, aud string) {
	t.Helper()

	var claims jwt.RegisteredClaims
	_, err := jwt.ParseWithClaims(s, &claims, func(tok *jwt.Token) (any, error) {
		return &key.PublicKey, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodPS256.Alg()}), jwt.WithAudience(aud), jwt.WithExpirationRequired())
	require.NoError(t, err)

	assert.Equal(t, "client", claims.Issuer)
	assert.Equal(t, "client", claims.Subject)
	assert.NotEmpty(t, claims.ID)
	assert.WithinDuration(t, time.Now().Add(5*time.Minute), claims.ExpiresAt.Time, 5*time.Second)
}

func TestAssertion(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	v := &identity{clientID: "client", key: key, uri: TokenURL}

	s, err := v.assertion()
	require.NoError(t, err)

	verifyAssertion(t, s, key, TokenURL)
}

func TestToken(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	var uri string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())

		assert.Equal(t, "client_credentials", r.PostForm.Get("grant_type"))
		assert.Equal(t, "client", r.PostForm.Get("client_id"))
		assert.Equal(t, assertionType, r.PostForm.Get("client_assertion_type"))
		verifyAssertion(t, r.PostForm.Get("client_assertion"), key, uri)

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"token","expires_in":300,"token_type":"Bearer","scope":"offline_access"}`))
	}))
	defer srv.Close()
	uri = srv.URL

	v := &identity{Helper: request.NewHelper(util.NewLogger("test")), clientID: "client", key: key, uri: uri}

	token, err := v.Token()
	require.NoError(t, err)
	assert.Equal(t, "token", token.AccessToken)
	assert.WithinDuration(t, time.Now().Add(300*time.Second), token.Expiry, 5*time.Second)
}
