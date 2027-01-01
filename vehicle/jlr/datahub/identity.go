package datahub

import (
	"crypto/rsa"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/oauth"
	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/util/transport"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
)

const (
	TokenURL      = "https://auth.jlr-vcdp.com/realms/public/protocol/openid-connect/token"
	assertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"
)

type identity struct {
	*request.Helper
	clientID string
	key      *rsa.PrivateKey
	uri      string
}

// NewIdentity creates a client-credentials token source authenticating with a signed client assertion (private_key_jwt).
// Tokens are not reused, since every streaming session needs a fresh token to last the full session.
func NewIdentity(log *util.Logger, clientID string, key *rsa.PrivateKey) oauth2.TokenSource {
	v := &identity{
		// no request logging, assertion and token response are credentials
		Helper: &request.Helper{
			Client: &http.Client{Timeout: request.Timeout, Transport: transport.Default()},
		},
		clientID: clientID,
		key:      key,
		uri:      TokenURL,
	}

	return oauth.Redacted(log, v)
}

func (v *identity) assertion() (string, error) {
	now := time.Now()

	claims := jwt.RegisteredClaims{
		Issuer:    v.clientID,
		Subject:   v.clientID,
		Audience:  jwt.ClaimStrings{v.uri},
		ID:        uuid.NewString(),
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(5 * time.Minute)),
	}

	return jwt.NewWithClaims(jwt.SigningMethodPS256, claims).SignedString(v.key)
}

// Token implements oauth2.TokenSource
func (v *identity) Token() (*oauth2.Token, error) {
	assertion, err := v.assertion()
	if err != nil {
		return nil, fmt.Errorf("client assertion: %w", err)
	}

	data := url.Values{
		"grant_type":            {"client_credentials"},
		"client_id":             {v.clientID},
		"client_assertion_type": {assertionType},
		"client_assertion":      {assertion},
	}

	req, _ := request.New(http.MethodPost, v.uri, strings.NewReader(data.Encode()), request.URLEncoding, request.AcceptJSON)

	var res struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int64  `json:"expires_in"`
	}

	if err := v.DoJSON(req, &res); err != nil {
		return nil, err
	}

	token := &oauth2.Token{
		AccessToken: res.AccessToken,
		TokenType:   res.TokenType,
		ExpiresIn:   res.ExpiresIn,
	}

	return util.TokenWithExpiry(token), nil
}
