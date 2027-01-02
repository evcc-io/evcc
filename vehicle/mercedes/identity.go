package mercedes

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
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

type Identity struct {
	*request.Helper
	oauth2.TokenSource
	log       *util.Logger
	account   string
	region    string
	Sessionid string
	updatesG  func() (map[string]*pb.VehicleStatusUpdate, error)

	clock      clock.Clock
	pushG      func() (map[string]*pb.VehicleStatusUpdate, error)
	pushPaused time.Time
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
		return instance, nil
	}

	ts, err := oauth.PersistentTokenSource(log, v.settingsKey(), token, v.refreshToken)
	if err != nil {
		return nil, err
	}

	v.TokenSource = ts
	v.clock = clock.New()
	v.pushG = v.pushUpdates
	v.updatesG = util.Cached(v.pausedUpdates, pushInterval)

	// a handshake right after restart would be rejected and prolong the block
	if until, err := settings.Time(v.pushPauseKey()); err == nil {
		v.pushPaused = until
	}

	// add instance
	addInstance(account, v)

	// keep the refresh token in use while the vehicle is not polled
	go func() {
		for range time.Tick(24 * time.Hour) {
			if _, err := v.Token(); err != nil {
				v.log.ERROR.Printf("token keep-alive: %v", err)
			}
		}
	}()

	return v, nil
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
