package oauth

import (
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTokensStripWhitespace(t *testing.T) {
	var cc struct {
		Tokens Tokens
	}

	require.NoError(t, util.DecodeOther(map[string]any{
		"tokens": map[string]any{
			"access":  " head.pay\nload.sig\r\n",
			"refresh": "ref\nresh\n",
		},
	}, &cc))

	assert.Equal(t, []string{" head.pay\nload.sig\r\n", "ref\nresh\n", "head.payload.sig", "refresh"}, cc.Tokens.Secrets())

	token, err := cc.Tokens.Token()
	require.NoError(t, err)
	assert.Equal(t, "head.payload.sig", token.AccessToken)
	assert.Equal(t, "refresh", token.RefreshToken)
}

func TestTokensWhitespaceOnlyIsMissing(t *testing.T) {
	var cc struct {
		Tokens Tokens
	}

	require.NoError(t, util.DecodeOther(map[string]any{
		"tokens": map[string]any{"access": " ", "refresh": "\n"},
	}, &cc))

	_, err := cc.Tokens.Token()
	assert.ErrorIs(t, err, api.ErrMissingToken)
}
