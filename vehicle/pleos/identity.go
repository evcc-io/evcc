package pleos

import (
	"errors"
	"net/http"
	"sync"

	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/oauth"
	"github.com/evcc-io/evcc/util/request"
	"golang.org/x/oauth2"
)

// tokenExpiry is assumed when the token response carries no expiry; the Pleos
// docs state access tokens are valid for one hour
const tokenExpiry = 3600

type identity struct {
	*request.Helper
	brand, clientID string

	// secretMu guards clientSecret, the only field written while the identity is in use
	secretMu     sync.Mutex
	clientSecret string
	uri          string
}

// identityEntry keeps the identity next to the shared token source; existing vehicles
// keep using the same source when the credentials are adopted in place
type identityEntry struct {
	id *identity
	ts oauth2.TokenSource
}

var (
	mu         sync.Mutex
	identities = make(map[string]identityEntry) // by brand.clientID
)

// NewIdentity returns the personal-token source shared by all vehicles of an api key, a new token revokes the previous one
// Credentials changed by configuration are adopted in place, so failed logins or rotated secrets recover with the next token request
// https://document.pleos.ai/en/api-reference/vehicle-data-api/getting-started/for-private-users/authorization
func NewIdentity(log *util.Logger, brand, clientID, clientSecret string) oauth2.TokenSource {
	return newIdentity(log, brand, clientID, clientSecret, BaseURL+"/auth/personal-token")
}

func newIdentity(log *util.Logger, brand, clientID, clientSecret, uri string) oauth2.TokenSource {
	mu.Lock()
	defer mu.Unlock()

	subject := brand + "." + clientID
	if entry, ok := identities[subject]; ok {
		entry.id.updateSecret(clientSecret)
		return entry.ts
	}

	v := &identity{
		Helper:       request.NewHelper(log),
		brand:        brand,
		clientID:     clientID,
		clientSecret: clientSecret,
		uri:          uri,
	}

	ts := oauth2.ReuseTokenSource(nil, oauth.Redacted(log, v))
	identities[subject] = identityEntry{id: v, ts: ts}

	return ts
}

// updateSecret adopts rotated or corrected credentials; the token issued before
// remains valid until the shared token source's next regular re-login
func (v *identity) updateSecret(clientSecret string) {
	v.secretMu.Lock()
	defer v.secretMu.Unlock()

	v.clientSecret = clientSecret
}

// Token implements oauth2.TokenSource
func (v *identity) Token() (*oauth2.Token, error) {
	v.secretMu.Lock()
	clientSecret := v.clientSecret
	v.secretMu.Unlock()

	data := struct {
		ClientID     string `json:"clientId"`
		ClientSecret string `json:"clientSecret"`
	}{
		ClientID:     v.clientID,
		ClientSecret: clientSecret,
	}

	req, _ := request.New(http.MethodPost, v.uri, request.MarshalJSON(data), map[string]string{
		"Content-Type": request.JSONContent,
		"Accept":       request.JSONContent,
		"Brand":        v.brand,
	})

	var res struct {
		Data struct {
			AccessToken string `json:"accessToken"`
			TokenType   string `json:"tokenType"`
			ExpiresIn   int64  `json:"expiresIn"`
		} `json:"data"`
	}
	if err := v.DoJSON(req, &res); err != nil {
		return nil, err
	}

	if res.Data.AccessToken == "" {
		return nil, errors.New("missing access token")
	}

	if res.Data.ExpiresIn == 0 {
		res.Data.ExpiresIn = tokenExpiry
	}

	token := &oauth2.Token{
		AccessToken: res.Data.AccessToken,
		TokenType:   res.Data.TokenType,
		ExpiresIn:   res.Data.ExpiresIn,
	}

	return util.TokenWithExpiry(token), nil
}
