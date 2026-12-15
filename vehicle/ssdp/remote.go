package ssdp

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
)

const (
	psaURL      = "https://api.groupe-psa.com"
	smsPath     = "/applications/cvs/v4/mobile/smsCode"
	remoteToken = "/connectedcar/v4/virtualkey/remoteaccess/token"

	// smsInterval keeps a vehicle that is created again and again from sending an SMS every time
	smsInterval = time.Hour

	commandTimeout  = 2 * time.Minute
	commandInterval = 5 * time.Second
)

var (
	// ErrSMSCode indicates that the soft token waits for the code received by SMS
	ErrSMSCode = errors.New("enter the code received by SMS as SMS code and save")

	// ErrCodeRefused indicates that the activation code was refused before
	ErrCodeRefused = errors.New("the SMS code was refused, clear the SMS code field and save to request a new SMS")
)

// remoteState is what is persisted of the remote command authorization
type remoteState struct {
	Soft  SoftTokenState `json:"soft"`
	Token Token          `json:"token"`
	SMSAt time.Time      `json:"smsAt"`

	// BadCode is the last activation code that was refused
	BadCode string `json:"badCode,omitempty"`
}

// Remote sends remote commands to the vehicle. They are authorized with a second token (RCZ), which is
// obtained with a one-time password from the soft token. The soft token is activated once with an SMS code and the PIN.
type Remote struct {
	mu       sync.Mutex
	log      *util.Logger
	redact   func(...string)
	identity *Identity
	api      *API
	psa      *request.Helper

	pin   string
	key   string
	state remoteState
	soft  *SoftToken

	channels map[string]string
}

// NewRemote creates the remote command client. Without an activated soft token it sends the SMS with the activation
// code, or activates the soft token if the code is given.
func NewRemote(log *util.Logger, identity *Identity, api *API, pin, smsCode string) (*Remote, error) {
	r := &Remote{
		log:      log,
		redact:   log.RotatingSlot(),
		identity: identity,
		api:      api,
		psa:      request.NewHelper(log),
		pin:      pin,
		key:      identity.key + ".remote",
		channels: make(map[string]string),
	}

	_ = settings.Json(r.key, &r.state)

	if !r.state.Soft.Activated() {
		if err := r.enroll(smsCode); err != nil {
			return nil, err
		}
	}

	r.soft = NewSoftToken(log, r.state.Soft)

	// make sure the PIN works
	if _, err := r.Token(); err != nil {
		return nil, err
	}

	return r, nil
}

func (r *Remote) enroll(smsCode string) error {
	if smsCode == "" {
		if time.Since(r.state.SMSAt) < smsInterval {
			return ErrSMSCode
		}

		if err := r.request(http.MethodPost, smsPath, nil, nil); err != nil {
			return fmt.Errorf("requesting SMS code: %w", err)
		}

		r.state.SMSAt = time.Now()
		r.state.BadCode = ""
		r.save()

		return ErrSMSCode
	}

	// do not try a refused code again with every attempt to create the vehicle
	if smsCode == r.state.BadCode {
		return ErrCodeRefused
	}

	state := r.state.Soft
	if state.DeviceID == "" {
		var err error
		if state, err = NewSoftTokenState(); err != nil {
			return err
		}
	}

	soft := NewSoftToken(r.log, state)
	if err := soft.Activate(strings.TrimSpace(smsCode), r.pin); err != nil {
		if errors.Is(err, ErrRemoteAuth) {
			// a new code can be requested right away
			r.state.BadCode, r.state.SMSAt = smsCode, time.Time{}
			r.save()
		}

		return fmt.Errorf("activating soft token: %w", err)
	}

	r.state.BadCode = ""

	r.state.Soft = soft.State
	r.state.Token = Token{}
	r.save()

	return nil
}

// save persists the state right away: the server rotates the soft token keys with every password
func (r *Remote) save() {
	if err := settings.SetJson(r.key, r.state); err != nil {
		r.log.ERROR.Printf("saving remote state: %v", err)
		return
	}

	if err := settings.Persist(); err != nil {
		r.log.ERROR.Printf("saving remote state: %v", err)
	}
}

// request calls the ex-PSA api with the account token
func (r *Remote) request(method, path string, body, res any) error {
	do := func() error {
		token, err := r.identity.Token()
		if err != nil {
			return err
		}

		uri := psaURL + path + "?" + url.Values{
			"client_id": {cvsClientID},
			"locale":    {"en-GB"},
		}.Encode()

		var req *http.Request
		if body != nil {
			req, err = request.New(method, uri, request.MarshalJSON(body))
		} else {
			req, err = request.New(method, uri, strings.NewReader(""))
		}
		if err != nil {
			return err
		}

		for k, v := range map[string]string{
			"Authorization":      "Bearer " + token.Access,
			"client_secret":      oauthSecret,
			"x-introspect-realm": realm,
			"Accept":             request.JSONContent,
			"Content-Type":       request.JSONContent,
		} {
			req.Header.Set(k, v)
		}

		return r.psa.DoJSON(req, res)
	}

	err := do()
	if se, ok := errors.AsType[*request.StatusError](err); ok && se.HasStatus(http.StatusUnauthorized) {
		r.identity.Invalidate()
		err = do()
	}

	return err
}

// Token returns a valid remote command token
func (r *Remote) Token() (Token, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.state.Token.Valid() {
		return r.state.Token, nil
	}

	token, err := r.renew()
	if err != nil {
		return Token{}, err
	}

	r.state.Token = token
	r.redact(token.Access, token.Refresh)
	r.save()

	return token, nil
}

func (r *Remote) grant(body map[string]string) (Token, error) {
	var res tokenResponse
	if err := r.request(http.MethodPost, remoteToken, body, &res); err != nil {
		// the answer to the grant itself, not to the account token or a rate limit
		if se, ok := errors.AsType[*request.StatusError](err); ok && se.StatusCode() >= 400 && se.StatusCode() < 500 && se.StatusCode() != http.StatusTooManyRequests {
			return Token{}, fmt.Errorf("%w: remote token: HTTP %d", ErrRemoteAuth, se.StatusCode())
		}
		return Token{}, err
	}

	return res.token(r.state.Token)
}

func (r *Remote) renew() (Token, error) {
	if refresh := r.state.Token.Refresh; refresh != "" {
		token, err := r.grant(map[string]string{"grant_type": "refresh_token", "refresh_token": refresh})
		if err == nil {
			return token, nil
		}

		if !errors.Is(err, ErrRemoteAuth) {
			return Token{}, err
		}

		r.log.DEBUG.Printf("remote refresh token refused, using the soft token: %v", err)
	}

	otp, err := r.soft.OTP(r.pin)

	// the server counter moved even if this failed
	r.state.Soft = r.soft.State
	r.save()

	if err != nil {
		return Token{}, err
	}

	return r.grant(map[string]string{"grant_type": "password", "password": otp})
}

// invalidate drops the access token that was refused, keeping the refresh token
func (r *Remote) invalidate() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.state.Token.Expiry = time.Time{}
}

// channel returns the id of the running remote channel of the vehicle
func (r *Remote) channel(vin string) (string, error) {
	r.mu.Lock()
	id, ok := r.channels[vin]
	r.mu.Unlock()

	if ok {
		return id, nil
	}

	id, err := r.api.RemoteChannel(vin)
	if err != nil {
		return "", err
	}

	r.mu.Lock()
	r.channels[vin] = id
	r.mu.Unlock()

	return id, nil
}

// WakeUp wakes the vehicle up so that it sends fresh telemetry, and waits for the result
func (r *Remote) WakeUp(vin string) error {
	channel, err := r.channel(vin)
	if err != nil {
		return err
	}

	body := map[string]any{
		"label":  fmt.Sprintf("remote_wakeUp_%s_%s", channel, vin),
		"action": map[string]any{"wakeup": map[string]string{"action": "Wakeup"}},
	}

	send := func() (string, error) {
		token, err := r.Token()
		if err != nil {
			return "", err
		}

		id, err := r.api.SendRemote(vin, channel, token, body)
		if se, ok := errors.AsType[*request.StatusError](err); ok && se.HasStatus(http.StatusUnauthorized) {
			r.invalidate()

			if token, err = r.Token(); err == nil {
				id, err = r.api.SendRemote(vin, channel, token, body)
			}
		}

		return id, err
	}

	id, err := send()
	if err != nil {
		return err
	}

	for deadline := time.Now().Add(commandTimeout); time.Now().Before(deadline); time.Sleep(commandInterval) {
		token, err := r.Token()
		if err != nil {
			return err
		}

		res, err := r.api.RemoteResult(vin, channel, id, token)
		if err != nil {
			return err
		}

		switch strings.ToLower(res.Status) {
		case "success":
			return nil
		case "failed":
			// the vehicle is already awake
			if res.FailureCause == "AlreadyDone" {
				return nil
			}
			return fmt.Errorf("wake up failed: %s", res.FailureCause)
		}
	}

	return errors.New("wake up: no result in time")
}
