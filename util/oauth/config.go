package oauth

import (
	"errors"
	"strings"
	"time"

	"github.com/evcc-io/evcc/api"
	"golang.org/x/oauth2"
)

// ClientCredentials contains OAuth2 client id and secret
type ClientCredentials struct {
	ID, Secret string
}

// Error validates the credentials and returns an error if they are incomplete
func (c *ClientCredentials) Error() error {
	if c.ID == "" {
		return errors.New("missing client id")
	}

	if c.Secret == "" {
		return errors.New("missing client secret")
	}

	return nil
}

// TokenString is a configured token. Pasted tokens may carry line breaks, so whitespace is stripped on decode.
type TokenString string

// UnmarshalText implements encoding.TextUnmarshaler
func (t *TokenString) UnmarshalText(text []byte) error {
	*t = TokenString(strings.Join(strings.Fields(string(text)), ""))
	return nil
}

// Tokens contains access and refresh tokens
type Tokens struct {
	Access, Refresh TokenString
}

// Token builds token from credentials and returns an error if they are incomplete
func (t *Tokens) Token() (*oauth2.Token, error) {
	if t.Access == "" && t.Refresh == "" {
		return nil, api.ErrMissingToken
	}

	return &oauth2.Token{
		AccessToken:  string(t.Access),
		RefreshToken: string(t.Refresh),
		Expiry:       time.Now(),
	}, nil
}
