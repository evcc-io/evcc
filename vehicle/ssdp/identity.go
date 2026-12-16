package ssdp

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util"
)

// loginBackoff keeps a failed login from being repeated right away: Gigya locks accounts after failed logins
const loginBackoff = 15 * time.Minute

var (
	identitiesMu sync.Mutex
	identities   = make(map[string]*Identity)
)

// Identity provides the account token of a login. The token is persisted and renewed with its
// refresh token. Only if that is refused, the login is repeated with the stored credentials.
type Identity struct {
	mu     sync.Mutex
	log    *util.Logger
	redact func(...string)

	brand          Brand
	user, password string
	key            string

	token    Token
	unsaved  bool
	failedAt time.Time
	failure  error
}

// NewIdentity returns the identity of the account, which is shared by all vehicles using it
func NewIdentity(log *util.Logger, brand Brand, user, password string) (*Identity, error) {
	sum := sha256.Sum256([]byte(strings.ToLower(user)))
	key := fmt.Sprintf("ssdp.%s.%s", strings.ToLower(brand.Code), hex.EncodeToString(sum[:8]))

	identitiesMu.Lock()
	defer identitiesMu.Unlock()

	i, ok := identities[key]
	if !ok {
		i = &Identity{
			log:      log,
			redact:   log.RotatingSlot(),
			brand:    brand,
			user:     user,
			password: password,
			key:      key,
		}

		_ = settings.Json(key, &i.token)

		// registered before the first login so that a failed login keeps its backoff
		identities[key] = i
	}

	i.setCredentials(user, password)

	if _, err := i.Token(); err != nil {
		return nil, err
	}

	return i, nil
}

// setCredentials takes over changed credentials and allows a login with them right away
func (i *Identity) setCredentials(user, password string) {
	i.mu.Lock()
	defer i.mu.Unlock()

	if user != i.user || password != i.password {
		i.user, i.password = user, password
		i.failure = nil
	}
}

// Invalidate marks the given access token as rejected by the api. A token that was renewed in the meantime stays valid.
func (i *Identity) Invalidate(access string) {
	i.mu.Lock()
	defer i.mu.Unlock()

	if i.token.Access == access {
		i.token.Expiry = time.Time{}
	}
}

// Token returns a valid account token
func (i *Identity) Token() (Token, error) {
	i.mu.Lock()
	defer i.mu.Unlock()

	if i.unsaved {
		if err := i.persist(); err != nil {
			return Token{}, err
		}
	}

	if i.token.Valid() {
		return i.token, nil
	}

	if i.failure != nil && time.Since(i.failedAt) < loginBackoff {
		return Token{}, i.failure
	}

	token, err := i.renew()
	if err != nil {
		// only refused credentials are backed off, a temporary outage is retried
		if errors.Is(err, ErrLogin) {
			i.failedAt, i.failure = time.Now(), err
		}
		return Token{}, err
	}

	i.failure = nil

	if err := i.store(token); err != nil {
		return Token{}, err
	}

	return token, nil
}

// renew refreshes the token and logs in again if the refresh token is refused
func (i *Identity) renew() (Token, error) {
	if i.token.Refresh != "" {
		token, err := tokenRequest(url.Values{
			"grant_type":    {"refresh_token"},
			"refresh_token": {i.token.Refresh},
		}, i.token)
		if err == nil {
			return token, nil
		}

		if !errors.Is(err, ErrLogin) {
			return Token{}, err
		}

		i.log.DEBUG.Printf("refresh token refused, logging in again: %v", err)
	}

	if i.user == "" || i.password == "" {
		return Token{}, api.ErrMissingCredentials
	}

	l, err := newLogin(i.log, i.brand)
	if err != nil {
		return Token{}, err
	}

	i.log.DEBUG.Println("logging in")

	token, err := l.run(i.user, i.password)
	if err != nil {
		return Token{}, fmt.Errorf("login failed: %w", err)
	}

	return token, nil
}

// store keeps the token and persists it. If that fails, it is tried again with the next request.
func (i *Identity) store(token Token) error {
	i.token = token
	i.redact(token.Access, token.Refresh, token.ID)

	i.unsaved = true
	return i.persist()
}

// persist flushes the settings right away so a restart does not lose a rotated refresh token
func (i *Identity) persist() error {
	if err := settings.SetJson(i.key, i.token); err != nil {
		return fmt.Errorf("saving token: %w", err)
	}

	if err := settings.Persist(); err != nil {
		return fmt.Errorf("saving token: %w", err)
	}

	i.unsaved = false

	return nil
}

// userID returns the account id, which is sent with the api requests
func (i *Identity) userID() (string, error) {
	token, err := i.Token()
	if err != nil {
		return "", err
	}

	return token.UserID()
}
