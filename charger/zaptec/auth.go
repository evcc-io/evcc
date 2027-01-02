package zaptec

import (
	"context"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/cache"
	"github.com/evcc-io/evcc/util/oauth"
	"golang.org/x/oauth2"
)

// passwordTokenSource implements oauth2.TokenSource for password grant flow
type passwordTokenSource struct {
	ctx    context.Context
	config *oauth2.Config
	user   string
	pass   string
}

// Token returns a token or an error.
// Implements oauth2.TokenSource interface
func (p *passwordTokenSource) Token() (*oauth2.Token, error) {
	tokenMu.Lock()
	defer tokenMu.Unlock()

	if d := tokenInterval - time.Since(tokenLast); d > 0 {
		time.Sleep(d)
	}
	defer func() { tokenLast = time.Now() }()

	return p.config.PasswordCredentialsToken(p.ctx, p.user, p.pass)
}

// tokenInterval is the minimum spacing of token requests, Zaptec allows 1 request/s per IP without burst
const tokenInterval = time.Second

var (
	tokenMu   sync.Mutex
	tokenLast time.Time

	// TokenSourceCache stores per-user token sources
	tokenSourceCache = cache.New[oauth2.TokenSource]()
)

// endpoint is the documented token endpoint, Zaptec no longer serves OIDC discovery
// https://docs.zaptec.com/page/upcoming-authentication-provider-migration
var endpoint = oauth2.Endpoint{
	TokenURL:  ApiURL + "/oauth/token",
	AuthStyle: oauth2.AuthStyleInParams,
}

// TokenSource returns a shared oauth2.TokenSource for the given user.
func TokenSource(ctx context.Context, log *util.Logger, user, pass string) (oauth2.TokenSource, error) {
	return tokenSourceCache.GetOrCreate(user, func() (oauth2.TokenSource, error) {
		oc := &oauth2.Config{
			Endpoint: endpoint,
			Scopes: []string{
				oidc.ScopeOpenID,
			},
		}

		// Create the password token source
		pts := &passwordTokenSource{
			ctx:    ctx,
			config: oc,
			user:   user,
			pass:   pass,
		}

		// Get initial token
		token, err := pts.Token()
		if err != nil {
			return nil, err
		}

		return oauth2.ReuseTokenSource(token, oauth.Redacted(log, pts)), nil
	})
}
