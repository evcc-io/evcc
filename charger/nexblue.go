package charger

// LICENSE

// Copyright (c) evcc.io (andig, naltatis, premultiply)

// This module is NOT covered by the MIT license. All rights reserved.

// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.

// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

// https://prod-management.nexblue.com/swagger/dist/index.html

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/oauth"
	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/util/sponsor"
	"github.com/samber/lo"
	"golang.org/x/oauth2"
)

const (
	nexblueHost = "https://api.nexblue.com"
	nexblueAPI  = nexblueHost + "/third_party/openapi"
)

// Nexblue charger implementation
type Nexblue struct {
	implement.Caps
	*request.Helper
	log     *util.Logger
	serial  string
	enabled bool
	dynamic bool    // set_dynamic_current_limit supported
	current float64 // requested dynamic current limit
	applied float64 // dynamic current limit sent during the active session
	statusG util.Cacheable[nexblueStatus]
}

type nexblueStatus struct {
	ChargingState  int       `json:"charging_state"`
	Power          float64   `json:"power"`           // kW
	Energy         float64   `json:"energy"`          // kWh (session)
	LifetimeEnergy float64   `json:"lifetime_energy"` // kWh (total)
	CurrentLimit   int       `json:"current_limit"`   // A
	VoltageList    []float64 `json:"voltage_list"`    // V per phase
	// A, only reported by protocol 00.17 and later
	DynamicCurrentLimit *float64 `json:"dynamic_current_limit"`
	ProtocolVersion     string   `json:"protocol_version"`
}

// protocol returns the protocol version as major*100+minor, 0 if unknown
func (s nexblueStatus) protocol() int {
	var major, minor int
	if _, err := fmt.Sscanf(s.ProtocolVersion, "%d.%d", &major, &minor); err != nil {
		return 0
	}
	return major*100 + minor
}

// active reports whether a charging session is running that accepts a dynamic current limit
func (s nexblueStatus) active() bool {
	return slices.Contains([]int{
		2, // Charging
		5, // Load Balancing
		7, // EV Waiting
	}, s.ChargingState)
}

var nexblueResults = map[int]string{
	1: "charger unavailable for this operation",
	2: "no permission to control this charger",
	3: "RCD check failed",
	4: "charger is disabled",
	5: "charger is controlled by another user",
}

func init() {
	registry.AddCtx("nexblue", NewNexblueFromConfig)
}

// NewNexblueFromConfig creates a Nexblue charger from generic config
func NewNexblueFromConfig(ctx context.Context, other map[string]any) (api.Charger, error) {
	cc := struct {
		User     string
		Password string
		Serial   string
		Cache    time.Duration
	}{
		Cache: time.Second,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	if cc.User == "" || cc.Password == "" {
		return nil, api.ErrMissingCredentials
	}

	return NewNexblue(ctx, cc.User, cc.Password, cc.Serial, cc.Cache)
}

// NewNexblue creates Nexblue charger
func NewNexblue(ctx context.Context, user, password, serial string, cache time.Duration) (api.Charger, error) {
	log := util.NewLogger("nexblue").Redact(user, password)

	if !sponsor.IsAuthorized() {
		return nil, api.ErrSponsorRequired
	}

	wb := &Nexblue{
		Caps:   implement.New(),
		Helper: request.NewHelper(log),
		log:    log,
	}

	// authHelper uses a separate client injected via context to avoid circular
	// dependency when oauth2.Transport later calls Token() on token refresh.
	authHelper := request.NewHelper(log)
	login := func(_ *oauth2.Token) (*oauth2.Token, error) {
		req, _ := request.New(http.MethodPost, nexblueAPI+"/account/login", request.MarshalJSON(struct {
			Username    string `json:"username"`
			Password    string `json:"password"`
			AccountType int    `json:"account_type"`
		}{
			user, password, 0,
		}), request.JSONEncoding)

		var res struct {
			AccessToken string `json:"access_token"`
			ExpiresIn   int    `json:"expires_in"`
		}
		if err := authHelper.DoJSON(req, &res); err != nil {
			return nil, err
		}

		return &oauth2.Token{
			AccessToken: res.AccessToken,
			Expiry:      time.Now().Add(time.Duration(res.ExpiresIn) * time.Second),
		}, nil
	}

	tok, err := login(nil)
	if err != nil {
		return nil, err
	}

	// Inject authHelper's client as base transport; oauth2.NewClient wraps it with oauth2.Transport.
	authCtx := context.WithValue(ctx, oauth2.HTTPClient, authHelper.Client)
	wb.Client = oauth2.NewClient(authCtx, oauth.RefreshTokenSource(log, tok, login))

	wb.serial, err = ensureCharger(serial, func() ([]string, error) {
		return wb.chargerSerials()
	})
	if err != nil {
		return nil, err
	}

	wb.statusG = util.ResettableCached(func() (nexblueStatus, error) {
		var res nexblueStatus
		return res, wb.GetJSON(fmt.Sprintf("%s/chargers/%s/cmd/status", nexblueAPI, wb.serial), &res)
	}, cache)

	res, err := wb.statusG.Get()
	if err != nil {
		return nil, err
	}

	// integer currents only for set_current_limit, since every change is written to the persistent charger setting
	if wb.dynamic = res.protocol() >= 16; wb.dynamic {
		implement.Has(wb, implement.ChargerEx(wb.maxCurrentMillis))
	}

	if res.protocol() >= 17 {
		implement.Has(wb, implement.CurrentGetter(wb.getMaxCurrent))
	}

	return wb, nil
}

func (wb *Nexblue) chargerSerials() ([]string, error) {
	type charger = struct {
		SerialNumber string `json:"serial_number"`
	}
	var res struct {
		Data []charger
	}

	err := wb.GetJSON(nexblueAPI+"/chargers", &res)

	return lo.Map(res.Data, func(c charger, _ int) string {
		return c.SerialNumber
	}), err
}

// Status implements the api.Charger interface
func (wb *Nexblue) Status() (api.ChargeStatus, error) {
	res, err := wb.statusG.Get()
	if err != nil {
		return api.StatusNone, err
	}

	// a failed current update must not hide the charger status
	if err := wb.syncCurrent(res); err != nil {
		wb.log.ERROR.Println(err)
	}

	switch res.ChargingState {
	case 0: // Idle
		return api.StatusA, nil
	case
		1, // Connected
		3, // Finished
		6, // Delayed
		7: // EV Waiting
		return api.StatusB, nil
	case
		2, // Charging
		5: // Load Balancing
		return api.StatusC, nil
	default:
		return api.StatusNone, fmt.Errorf("invalid status: %d", res.ChargingState)
	}
}

var _ api.StatusReasoner = (*Nexblue)(nil)

// StatusReason implements the api.StatusReasoner interface
func (wb *Nexblue) StatusReason() (api.Reason, error) {
	res, err := wb.statusG.Get()
	if err != nil || res.ChargingState != 6 { // Delayed
		return api.ReasonUnknown, err
	}

	return waitingForCharger(wb)
}

// Enabled implements the api.Charger interface
func (wb *Nexblue) Enabled() (bool, error) {
	return verifyEnabled(wb, wb.enabled)
}

// Enable implements the api.Charger interface
func (wb *Nexblue) Enable(enable bool) error {
	cmd := "stop_charging"
	if enable {
		cmd = "start_charging"
	}

	if err := wb.command(cmd, nil); err != nil {
		return err
	}

	wb.enabled = enable
	wb.statusG.Reset()
	return nil
}

// command executes a charger command, adding the json payload if given
func (wb *Nexblue) command(cmd string, data any) error {
	uri := fmt.Sprintf("%s/chargers/%s/cmd/%s", nexblueAPI, wb.serial, cmd)

	req, err := request.New(http.MethodPost, uri, nil, nil)
	if data != nil {
		req, err = request.New(http.MethodPost, uri, request.MarshalJSON(data), request.JSONEncoding)
	}
	if err != nil {
		return err
	}

	b, err := wb.DoBody(req)
	if err != nil {
		var res struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}
		if se, ok := errors.AsType[*request.StatusError](err); ok && json.Unmarshal(se.Body(), &res) == nil && res.Code != 0 {
			return fmt.Errorf("%s: %s (%d)", cmd, res.Message, res.Code)
		}
		return err
	}

	var res struct {
		Result int `json:"result"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		return err
	}
	if res.Result != 0 {
		if msg, ok := nexblueResults[res.Result]; ok {
			return fmt.Errorf("%s: %s (%d)", cmd, msg, res.Result)
		}
		return fmt.Errorf("%s failed: %d", cmd, res.Result)
	}

	return nil
}

// syncCurrent sends the requested dynamic current limit, which the charger only accepts during an active session
func (wb *Nexblue) syncCurrent(res nexblueStatus) error {
	if !res.active() {
		wb.applied = 0
		return nil
	}

	// resend when the charger lost the limit, e.g. after a restart; 1 A tolerance in case it reports rounded values
	if res.DynamicCurrentLimit != nil && math.Abs(*res.DynamicCurrentLimit-wb.applied) >= 1 {
		wb.applied = 0
	}

	if wb.current == 0 || wb.current == wb.applied {
		return nil
	}

	if err := wb.command("set_dynamic_current_limit", struct {
		CurrentLimit float64 `json:"current_limit"`
	}{
		wb.current,
	}); err != nil {
		return err
	}

	wb.applied = wb.current
	wb.statusG.Reset()
	return nil
}

// MaxCurrent implements the api.Charger interface
func (wb *Nexblue) MaxCurrent(current int64) error {
	if wb.dynamic {
		return wb.maxCurrentMillis(float64(current))
	}

	// set_current_limit changes the persistent charger setting and gets the charger locked when called frequently
	return wb.command("set_current_limit", struct {
		CurrentLimit int64 `json:"current_limit"`
	}{
		current,
	})
}

// maxCurrentMillis implements the api.ChargerEx interface
func (wb *Nexblue) maxCurrentMillis(current float64) error {
	res, err := wb.statusG.Get()
	if err != nil {
		return err
	}

	wb.current = math.Round(current*10) / 10
	return wb.syncCurrent(res)
}

// getMaxCurrent implements the api.CurrentGetter interface
func (wb *Nexblue) getMaxCurrent() (float64, error) {
	res, err := wb.statusG.Get()
	if err != nil {
		return 0, err
	}

	// the reported limit is stale until the requested one has been sent
	if res.DynamicCurrentLimit == nil || wb.applied == 0 {
		return 0, api.ErrNotAvailable
	}

	return *res.DynamicCurrentLimit, nil
}

var _ api.Meter = (*Nexblue)(nil)

// CurrentPower implements the api.Meter interface
func (wb *Nexblue) CurrentPower() (float64, error) {
	res, err := wb.statusG.Get()
	return res.Power * 1e3, err
}

var _ api.ChargeRater = (*Nexblue)(nil)

// ChargedEnergy implements the api.ChargeRater interface
func (wb *Nexblue) ChargedEnergy() (float64, error) {
	res, err := wb.statusG.Get()
	return res.Energy, err
}

var _ api.MeterEnergy = (*Nexblue)(nil)

// TotalEnergy implements the api.MeterEnergy interface
func (wb *Nexblue) TotalEnergy() (float64, error) {
	res, err := wb.statusG.Get()
	return res.LifetimeEnergy, err
}

// https://github.com/evcc-io/evcc/issues/27975
// var _ api.PhaseSwitcher = (*Nexblue)(nil)
