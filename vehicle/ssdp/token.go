package ssdp

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/util/transport"
)

// refreshMargin renews tokens shortly before they expire
const refreshMargin = 2 * time.Minute

// quietClient is a client without request tracing. The token endpoints answer with tokens before
// they could be registered for redaction, and the grant requests carry one-time passwords.
func quietClient() *http.Client {
	return &http.Client{
		Timeout:   request.Timeout,
		Transport: transport.Default(),
		// codes and credentials must not follow a redirect
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Token is the account token of a login
type Token struct {
	Access  string    `json:"access"`
	Refresh string    `json:"refresh"`
	ID      string    `json:"id"`
	Expiry  time.Time `json:"expiry"`
}

// Valid reports whether the access token is usable for a while
func (t Token) Valid() bool {
	return t.Access != "" && time.Now().Add(refreshMargin).Before(t.Expiry)
}

// UserID returns the account id, the subject of the id token
func (t Token) UserID() (string, error) {
	parts := strings.Split(t.ID, ".")
	if len(parts) < 2 {
		return "", errors.New("missing id token")
	}

	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return "", err
	}

	var claims struct {
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(b, &claims); err != nil {
		return "", err
	}
	if claims.Sub == "" {
		return "", errors.New("id token without subject")
	}

	return claims.Sub, nil
}

// tokenResponse is the response of the token endpoint
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	ExpiresIn    int64  `json:"expires_in"`
}

// token converts the response, keeping the refresh and id token of the previous token if the response has none
func (r tokenResponse) token(previous Token) (Token, error) {
	if r.AccessToken == "" {
		return Token{}, errors.New("token response without access token")
	}

	t := Token{
		Access:  r.AccessToken,
		Refresh: r.RefreshToken,
		ID:      r.IDToken,
		Expiry:  time.Now().Add(time.Duration(r.ExpiresIn) * time.Second),
	}

	if t.Refresh == "" {
		t.Refresh = previous.Refresh
	}
	if t.ID == "" {
		t.ID = previous.ID
	}

	return t, nil
}
