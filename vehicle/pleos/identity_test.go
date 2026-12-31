package pleos

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIdentityToken(t *testing.T) {
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "kia", r.Header.Get("Brand"))
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"accessToken": "secret-token",
				"tokenType":   "Bearer",
			},
		})
	}))
	defer srv.Close()

	v := &identity{
		Helper:       request.NewHelper(util.NewLogger("test")),
		brand:        "kia",
		clientID:     "id",
		clientSecret: "secret",
		uri:          srv.URL,
	}

	token, err := v.Token()
	require.NoError(t, err)

	assert.Equal(t, "id", gotBody["clientId"])
	assert.Equal(t, "secret", gotBody["clientSecret"])
	assert.Equal(t, "secret-token", token.AccessToken)
	assert.Equal(t, "Bearer", token.TokenType)

	assert.WithinDuration(t, time.Now().Add(tokenExpiry*time.Second), token.Expiry, time.Second)
}

func TestNewIdentityCredentialChange(t *testing.T) {
	var gotSecrets []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotSecrets = append(gotSecrets, body["clientSecret"])

		if body["clientSecret"] != "right-secret" {
			http.Error(w, "", http.StatusBadRequest)
			return
		}

		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"accessToken": "right-token",
				"tokenType":   "Bearer",
			},
		})
	}))
	defer srv.Close()

	log := util.NewLogger("test")

	first := newIdentity(log, "kia", "id", "wrong-secret", srv.URL)
	_, err := first.Token()
	require.Error(t, err)

	second := newIdentity(log, "kia", "id", "right-secret", srv.URL)
	token, err := second.Token()
	require.NoError(t, err)

	assert.Equal(t, "right-token", token.AccessToken)
	assert.Equal(t, []string{"wrong-secret", "right-secret"}, gotSecrets)

	// same credentials share the source
	require.Same(t, second, newIdentity(log, "kia", "id", "right-secret", srv.URL))

	// a wrong secret is rejected although a valid token exists
	_, err = newIdentity(log, "kia", "id", "wrong-secret", srv.URL).Token()
	require.Error(t, err)
}
