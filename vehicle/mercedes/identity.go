package mercedes

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/benbjohnson/clock"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/oauth"
	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/util/transport"
	"github.com/evcc-io/evcc/vehicle/mercedes/pb"
	"golang.org/x/oauth2"
)

// tokenKeepAlive is the interval for refreshing the token while no vehicle is polled.
// Refresh tokens that stay unused for several days have been reported as rejected.
const tokenKeepAlive = 24 * time.Hour

type Identity struct {
	*request.Helper
	log       *util.Logger
	account   string
	region    string
	Sessionid string
	updatesG  func() (map[string]*pb.VehicleStatusUpdate, error)

	clock      clock.Clock
	pushG      func() (map[string]*pb.VehicleStatusUpdate, error)
	pushPaused time.Time

	tokenMu  sync.Mutex
	ts       oauth2.TokenSource
	rejected bool // refresh token refused, new tokens required
}

// OAuth2Config is the OAuth2 configuration for authenticating with the MercedesAPI.
var OAuth2Config = &oauth2.Config{
	//	RedirectURL: fmt.Sprintf("%s/void/RedirectURL", IdUri),
	Endpoint: oauth2.Endpoint{
		// AuthURL:   fmt.Sprintf("%s/void/AuthURL", IdUri),
		TokenURL:  fmt.Sprintf("%s/as/token.oauth2", IdUri),
		AuthStyle: oauth2.AuthStyleInParams,
	},
	Scopes: []string{"not_needed", "handled", "elsewhere"},
}

// NewIdentity creates Mercedes identity
func NewIdentity(log *util.Logger, token *oauth2.Token, account string, region string) (*Identity, error) {
	// serialise instance handling
	mu.Lock()
	defer mu.Unlock()

	v := &Identity{
		Helper:  request.NewHelper(log),
		log:     log,
		account: account,
		region:  region,
	}

	v.Sessionid = uuid.New().String()
	v.Helper.Transport = &transport.Decorator{
		Base:      v.Helper.Transport, //.NewTripper(log, transport.Insecure()),
		Decorator: transport.DecorateHeaders(mbheaders(true, region)),
	}

	// reuse identity instance
	if instance := getInstance(account); instance != nil {
		v.log.DEBUG.Println("identity.NewIdentity - token found in instance store")

		// replace the token in place, vehicles of the account share the instance
		if _, err := instance.Token(); oauth.Rejected(err) {
			// redaction is per logger, the instance does not know the new tokens yet
			instance.log.Redact(token.AccessToken, token.RefreshToken)

			if err := instance.login(token); err != nil {
				return nil, err
			}
		}

		return instance, nil
	}

	if err := v.login(token); err != nil {
		return nil, err
	}

	v.clock = clock.New()
	v.pushG = v.pushUpdates
	v.updatesG = util.Cached(v.pausedUpdates, pushInterval)

	// a handshake right after restart would be rejected and prolong the block
	if until, err := settings.Time(v.pushPauseKey()); err == nil {
		v.pushPaused = until
	}

	// add instance
	addInstance(account, v)

	go v.keepAlive(v.clock.Ticker(tokenKeepAlive).C)

	return v, nil
}

// login creates the token source from the persisted or the given token
func (v *Identity) login(token *oauth2.Token) error {
	v.tokenMu.Lock()
	defer v.tokenMu.Unlock()

	ts, err := oauth.PersistentTokenSource(v.log, v.settingsKey(), token, v.refreshToken)
	if err != nil {
		return err
	}

	v.ts = ts
	v.rejected = false

	return nil
}

var _ oauth2.TokenSource = (*Identity)(nil)

// Token implements the oauth2.TokenSource interface
func (v *Identity) Token() (*oauth2.Token, error) {
	v.tokenMu.Lock()
	defer v.tokenMu.Unlock()

	token, err := v.ts.Token()
	v.rejected = oauth.Rejected(err)

	return token, err
}

func (v *Identity) tokenRejected() bool {
	v.tokenMu.Lock()
	defer v.tokenMu.Unlock()

	return v.rejected
}

// keepAlive refreshes the token on each tick. Access tokens expire within hours,
// so an idle account always refreshes. A rejected token is not retried until the next login.
func (v *Identity) keepAlive(tick <-chan time.Time) {
	for range tick {
		if v.tokenRejected() {
			continue
		}

		if _, err := v.Token(); err != nil {
			v.log.ERROR.Printf("token keep-alive: %v", err)
		}
	}
}

func (v *Identity) settingsKey() string {
	return fmt.Sprintf("mercedes.%s-%s", v.account, v.region)
}

func (v *Identity) pushPauseKey() string {
	return v.settingsKey() + ".pushPaused"
}

func (v *Identity) refreshToken(token *oauth2.Token) (*oauth2.Token, error) {
	data := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {token.RefreshToken},
	}

	uri := fmt.Sprintf("%s/as/token.oauth2", IdUri)
	req, _ := request.New(http.MethodPost, uri, strings.NewReader(data.Encode()), mbheaders(true, v.region))

	var res oauth2.Token
	if err := v.DoJSON(req, &res); err != nil {
		return nil, err
	}

	return util.TokenWithExpiry(&res), nil
}
