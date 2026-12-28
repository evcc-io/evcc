package adax

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/cache"
	"github.com/evcc-io/evcc/util/request"
	"golang.org/x/oauth2"
)

// https://adax.no/en/wi-fi/api-development/

const (
	baseURI = "https://api-1.adax.no/client-api"

	// shorter than the time the loadpoint allows the charger to be out of sync
	cacheDuration = 30 * time.Second
)

var errUnauthorized = errors.New("unauthorized")

// API is the Adax remote user client API
type API struct {
	*request.Helper
	uri              string
	clientID, secret string
	redact           func(...string)

	mu    sync.Mutex
	token *oauth2.Token

	content util.Cacheable[Content]
}

var instances = cache.New[*API]()

// Instance returns the API shared by all rooms of an account
func Instance(clientID, secret string) *API {
	api, _ := instances.GetOrCreate(clientID+"\n"+secret, func() (*API, error) {
		return NewAPI(util.NewLogger("adax").Redact(clientID, secret), baseURI, clientID, secret), nil
	})
	return api
}

// NewAPI creates an API client
func NewAPI(log *util.Logger, uri, clientID, secret string) *API {
	v := &API{
		Helper:   request.NewHelper(log),
		uri:      uri,
		clientID: clientID,
		secret:   secret,
		redact:   log.RotatingSlot(),
	}

	v.content = util.ResettableCached(func() (Content, error) {
		var res Content
		err := v.do(http.MethodGet, "/rest/v1/content/", nil, &res)
		return res, err
	}, cacheDuration)

	return v
}

// accessToken returns the current token, or a new one if it is expired or was rejected
func (v *API) accessToken(rejected string) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.token.Valid() && v.token.AccessToken != rejected {
		return v.token.AccessToken, nil
	}

	oc := oauth2.Config{
		Endpoint: oauth2.Endpoint{
			TokenURL:  v.uri + "/auth/token",
			AuthStyle: oauth2.AuthStyleInParams,
		},
	}

	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, v.Client)
	token, err := oc.PasswordCredentialsToken(ctx, v.clientID, v.secret)
	if err != nil {
		return "", fmt.Errorf("login: %w", err)
	}

	v.token = token
	v.redact(token.AccessToken, token.RefreshToken)

	return token.AccessToken, nil
}

// do executes the request, logging in again once if the token is rejected
func (v *API) do(method, path string, data, res any) error {
	token, err := v.accessToken("")
	if err != nil {
		return err
	}

	if err = v.doToken(method, path, token, data, res); !errors.Is(err, errUnauthorized) {
		return err
	}

	if token, err = v.accessToken(token); err != nil {
		return err
	}

	return v.doToken(method, path, token, data, res)
}

func (v *API) doToken(method, path, token string, data, res any) error {
	var body io.Reader
	if data != nil {
		body = request.MarshalJSON(data)
	}

	req, err := request.New(method, v.uri+path, body, request.JSONEncoding, map[string]string{
		"Authorization": "Bearer " + token,
	})
	if err != nil {
		return err
	}

	b, err := v.DoBody(req)
	if err != nil {
		if se, ok := errors.AsType[*request.StatusError](err); ok && se.HasStatus(http.StatusUnauthorized, http.StatusForbidden) {
			return errUnauthorized
		}
		return err
	}

	// invalid tokens are answered with status 200 and null
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		return errUnauthorized
	}

	return json.Unmarshal(b, res)
}

// Rooms returns the rooms of the account
func (v *API) Rooms() ([]Room, error) {
	res, err := v.content.Get()
	return res.Rooms, err
}

// Room returns the room by id
func (v *API) Room(id int64) (Room, error) {
	rooms, err := v.Rooms()
	if err != nil {
		return Room{}, err
	}

	idx := slices.IndexFunc(rooms, func(r Room) bool { return r.ID == id })
	if idx < 0 {
		return Room{}, fmt.Errorf("room not found: %d", id)
	}

	return rooms[idx], nil
}

// EnableHeating switches heating of the room
func (v *API) EnableHeating(id int64, enable bool) error {
	data := controlRequest{
		Rooms: []controlRoom{{ID: id, HeatingEnabled: enable}},
	}

	var res controlResponse
	if err := v.do(http.MethodPost, "/rest/v1/control/", data, &res); err != nil {
		return err
	}

	v.content.Reset()

	for _, r := range res.Rooms {
		if r.ID == id {
			if r.Status != "OK" {
				return fmt.Errorf("control failed: %s", r.Status)
			}
			return nil
		}
	}

	return fmt.Errorf("control failed: missing status for room %d", id)
}
