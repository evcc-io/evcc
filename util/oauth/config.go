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

// Tokens contains access and refresh tokens
type Tokens struct {
	Access, Refresh string
}

// stripSpace removes all whitespace since pasted tokens may carry line breaks
func stripSpace(s string) string {
	return strings.Join(strings.Fields(s), "")
}

// Secrets returns the tokens for redaction, both as configured and with whitespace stripped
func (t *Tokens) Secrets() []string {
	return []string{t.Access, t.Refresh, stripSpace(t.Access), stripSpace(t.Refresh)}
}

// Token builds token from credentials and returns an error if they are incomplete
func (t *Tokens) Token() (*oauth2.Token, error) {
	access, refresh := stripSpace(t.Access), stripSpace(t.Refresh)
	if access == "" && refresh == "" {
		return nil, api.ErrMissingToken
	}

	return &oauth2.Token{
		AccessToken:  access,
		RefreshToken: refresh,
		Expiry:       time.Now(),
	}, nil
}
