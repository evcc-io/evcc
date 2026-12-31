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

	// credentials are sent using the API's field and header names
	assert.Equal(t, "id", gotBody["clientId"])
	assert.Equal(t, "secret", gotBody["clientSecret"])

	assert.Equal(t, "secret-token", token.AccessToken)
	assert.Equal(t, "Bearer", token.TokenType)

	// expiry is defaulted to one hour when the response carries none
	assert.WithinDuration(t, time.Now().Add(tokenExpiry*time.Second), token.Expiry, time.Minute)
}

// TestNewIdentity ensures a failed login attempt or rotated secret is not stuck in the cached identity
func TestNewIdentity(t *testing.T) {
	log := util.NewLogger("test")

	first := NewIdentity(log, "kia", "id", "wrong-secret")

	// identical credentials return the shared token source
	require.Equal(t, first, NewIdentity(log, "kia", "id", "wrong-secret"))

	// changed credentials must not reuse the cached token source
	second := NewIdentity(log, "kia", "id", "right-secret")
	require.NotEqual(t, first, second)

	// the cache holds the credentials the token source was created for
	entry, ok := identities["kia.id"]
	require.True(t, ok)
	assert.Equal(t, "right-secret", entry.clientSecret)
}
