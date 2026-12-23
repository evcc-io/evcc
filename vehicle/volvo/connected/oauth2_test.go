package connected

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestOAuthConfigEndpoint(t *testing.T) {
	for _, tc := range []struct {
		id       string
		expected string
	}{
		{"dc-abc123", legacyEndpoint.TokenURL},
		{"vid-dc-abc123", endpoint.TokenURL},
		{"abc123", endpoint.TokenURL},
	} {
		assert.Equal(t, tc.expected, OAuthConfig(tc.id, "secret", "", true).Endpoint.TokenURL, tc.id)
	}
}

func TestOAuthConfigScopes(t *testing.T) {
	// changing these scopes or their order invalidates stored tokens
	scopes := []string{"openid", "conve:vehicle_relation", "energy:state:read", "conve:odometer_status"}

	assert.Equal(t, scopes, OAuthConfig("id", "secret", "", false).Scopes)
	assert.Equal(t, append(scopes, "location:read"), OAuthConfig("id", "secret", "", true).Scopes)
}
