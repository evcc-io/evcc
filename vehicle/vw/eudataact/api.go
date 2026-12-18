package eudataact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/util/transport"
	"github.com/evcc-io/evcc/vehicle/vag/vwidentity"
	"golang.org/x/net/publicsuffix"
)

// https://github.com/TA2k/ioBroker.vw-connect (lib/euDataAct.js)

const (
	// BaseURL is the EU Data Act portal. The former drivesomethinggreater.com host
	// redirects API calls to a path that answers 404.
	BaseURL = "https://eu-data-act.vwgroup-datahub.com"
)

var portalHost = strings.TrimPrefix(BaseURL, "https://")

var ErrNotConfigured = errors.New("EU Data Act subscription not configured")

// API is the EU Data Act portal client. It authenticates through the VW group
// identity service and reads vehicle data from the portal's data delivery API.
//
// Unlike the WeConnect/BFF APIs the portal is not a live telemetry service: it
// stores a dataset (a zipped JSON document) roughly every 15 minutes that the
// user has to enable once in the browser. Reading vehicle data means downloading
// the newest dataset and decoding its flat list of data points.
type API struct {
	*request.Helper
	log            *util.Logger
	brand          brand
	user, password string
	jar            sessionJar
	loginMu        sync.Mutex    // serializes logins
	loginGen       atomic.Uint64 // incremented on each successful login
}

// sessionJar lets login replace the session cookies while other vehicles use the client.
type sessionJar struct {
	atomic.Pointer[cookiejar.Jar]
}

func (j *sessionJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	j.Load().SetCookies(u, cookies)
}

func (j *sessionJar) Cookies(u *url.URL) []*http.Cookie {
	return j.Load().Cookies(u)
}

// apiKey identifies a portal account. All vehicles of the same brand and user
// share one authenticated client.
type apiKey struct {
	brand brand
	user  string
}

var (
	apiMu  sync.Mutex
	apiReg = make(map[apiKey]*API)
)

// NewAPI returns the EU Data Act client for the given brand and user, performing
// the initial login on first use. Subsequent calls for the same brand and user
// return the already authenticated client so that several vehicles of one
// account share a single portal session instead of competing for it.
func NewAPI(log *util.Logger, brandName, user, password string) (*API, error) {
	b, ok := resolveBrand(brandName)
	if !ok {
		return nil, fmt.Errorf("unknown brand: %s", brandName)
	}

	key := apiKey{brand: b, user: user}

	apiMu.Lock()
	defer apiMu.Unlock()

	if v, ok := apiReg[key]; ok {
		return v, nil
	}

	v := &API{
		Helper:   request.NewHelper(log),
		log:      log,
		brand:    b,
		user:     user,
		password: password,
	}
	v.Client.Jar = &v.jar
	// the portal limits downloads per minute and answers bursts with a short Retry-After,
	// waiting counts towards the client timeout
	const maxRetryAfter = 30 * time.Second
	v.Client.Transport = transport.RetryAfter(maxRetryAfter, v.Client.Transport)
	v.Client.Timeout += maxRetryAfter

	if err := v.login(0); err != nil {
		return nil, fmt.Errorf("login failed: %w", err)
	}

	apiReg[key] = v

	return v, nil
}

// login performs the OIDC authorization-code flow against the VW identity
// service. The portal relies on the session cookies that are set while the
// browser follows the redirect chain back to the portal, so the cookie jar is
// kept on the client for all subsequent data calls.
// Logins are skipped if another caller has logged in since gen was observed.
func (v *API) login(gen uint64) error {
	v.loginMu.Lock()
	defer v.loginMu.Unlock()

	if v.loginGen.Load() != gen {
		return nil
	}

	jar, err := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	if err != nil {
		return err
	}

	// private client copy, data requests keep their jar and redirect policy until login succeeds
	client := *v.Client
	client.Jar = jar

	identityHost := strings.TrimPrefix(vwidentity.BaseURL, "https://")
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		v.log.TRACE.Printf("login redirect: %s://%s%s", req.URL.Scheme, req.URL.Host, req.URL.Path)
		// Cookies from the redirect response are already stored in the jar.
		// back from the identity provider the portal has set its session, its pages answer 406 to evcc
		landed := strings.EqualFold(req.URL.Host, portalHost) && strings.HasSuffix(req.URL.Path, ".html") &&
			!strings.EqualFold(via[0].URL.Host, portalHost)
		if req.URL.Scheme != "https" || landed || isMarketingConsentPage(req.URL) {
			return http.ErrUseLastResponse
		}
		if !isRedirectHost(req.URL.Host) {
			return fmt.Errorf("unexpected login redirect host %s", req.URL.Host)
		}
		if len(via) >= 20 {
			return errors.New("stopped after 20 redirects")
		}
		return nil
	}

	// the portal binds the authorize request to its session, so it has to start the flow itself
	// it fails without the login page as referer, which also sets the language
	req, err := request.New(http.MethodGet, BaseURL+"/services/redirect/authentication?"+url.Values{"brand": {v.brand.state}, "method": {"login"}}.Encode(), nil, map[string]string{
		"Referer": BaseURL + "/de/en/login.html",
	})
	if err != nil {
		return err
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}

	// the authorize url is handed to a script redirect page
	if uri := resp.Request.URL.Query().Get("redirect"); uri != "" {
		resp.Body.Close()

		u, err := url.Parse(uri)
		if err != nil {
			return err
		}
		if u.Scheme != "https" || !isRedirectHost(u.Host) {
			return fmt.Errorf("unexpected login redirect host %s", u.Host)
		}

		if resp, err = client.Get(u.String()); err != nil {
			return err
		}
	}

	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return err
	}

	// the client follows the redirect chain back to the portal which sets the session cookie
	resp, err = vwidentity.SubmitCredentials(&client, resp.Request.URL, body, v.user, v.password)
	if err != nil {
		return fmt.Errorf("credentials: %w", err)
	}
	defer resp.Body.Close()

	final, err := loginLocation(resp)
	if err != nil {
		return err
	}

	// Skip optional marketing consent using its callback without fetching the page.
	if cb, err := vwidentity.MarketingConsentCallback(final); err != nil {
		return err
	} else if cb != nil {
		if final.Scheme != "https" || !isLoginHost(final.Host, identityHost) || !validMarketingCallback(cb, identityHost) {
			return errors.New("unexpected marketing consent callback URL")
		}
		resp, err = client.Get(cb.String())
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if final, err = loginLocation(resp); err != nil {
			return err
		}
	} else if resp.StatusCode == http.StatusOK && vwidentity.IsAuth0MarketingConsent(final) {
		resp, err = vwidentity.SkipAuth0MarketingConsent(&client, resp)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if final, err = loginLocation(resp); err != nil {
			return err
		}
	}

	// a successful login lands on the portal; a remaining signin/consent url means
	// the user has not completed the one-time browser consent and vehicle linking
	if strings.Contains(final.Path, "signin-service") || strings.Contains(final.Path, "/consent") || strings.Contains(final.Path, "/error") ||
		strings.HasPrefix(final.Path, "/v2/login/ui/") {
		return api.UrlError(
			fmt.Sprintf("login did not complete- open the portal and confirm consent: %s", final),
			final,
		)
	}
	if final.Host != portalHost {
		return fmt.Errorf("login did not complete: unexpected landing host %s", final.Host)
	}
	// any portal page completes the login except the brand selection the portal sends rejected logins to
	if final.Scheme != "https" || strings.Contains(final.Path, "login") {
		return fmt.Errorf("login did not complete: unexpected landing page %s", final.Path)
	}

	v.jar.Store(jar)
	v.loginGen.Add(1)

	return nil
}

func isLoginHost(host, identityHost string) bool {
	return strings.EqualFold(host, identityHost) || strings.EqualFold(host, portalHost)
}

func isMarketingConsentPage(u *url.URL) bool {
	return strings.EqualFold(u.Host, strings.TrimPrefix(vwidentity.BaseURL, "https://")) &&
		strings.Contains(u.Path, "/consent/marketing/")
}

func validMarketingCallback(u *url.URL, identityHost string) bool {
	validPath := u.Path == "/oidc/v1/oauth/client/callback" || u.Path == "/oidc/v1/oauth/client/callback/success"
	return u.Scheme == "https" && strings.EqualFold(u.Host, identityHost) && validPath
}

// isRedirectHost allows the portal and the VW group identity hosts the login passes through
func isRedirectHost(host string) bool {
	host = strings.ToLower(host)
	return host == portalHost || host == "vwgroup.io" || strings.HasSuffix(host, ".vwgroup.io")
}

func loginLocation(resp *http.Response) (*url.URL, error) {
	if resp.StatusCode >= http.StatusBadRequest {
		return nil, errors.New(resp.Status)
	}

	switch resp.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		location, err := resp.Location()
		if err != nil {
			return nil, fmt.Errorf("login redirect: %w", err)
		}
		return location, nil
	}

	if resp.Request == nil || resp.Request.URL == nil {
		return nil, errors.New("login response URL missing")
	}
	return resp.Request.URL, nil
}

// get executes a GET request, re-authenticating once on 401/403, and returns the body
func (v *API) get(ctx context.Context, uri string, headers map[string]string) ([]byte, error) {
	req, err := request.New(http.MethodGet, uri, nil, headers)
	if err != nil {
		return nil, err
	}
	req = req.WithContext(ctx)

	gen := v.loginGen.Load()
	resp, err := v.Do(req)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		resp.Body.Close()

		if err := v.login(gen); err != nil {
			return nil, fmt.Errorf("login failed: %w", err)
		}

		if req, err = request.New(http.MethodGet, uri, nil, headers); err != nil {
			return nil, err
		}
		if resp, err = v.Do(req.WithContext(ctx)); err != nil {
			return nil, err
		}
	}

	return request.ReadBody(resp)
}

// getJSON executes a GET request and decodes the JSON response
func (v *API) getJSON(ctx context.Context, uri string, res any) error {
	b, err := v.get(ctx, uri, map[string]string{"Accept": request.JSONContent})
	if err != nil {
		return err
	}
	return json.Unmarshal(b, res)
}

// Vehicles enumerates the vehicles the user has linked to the portal
func (v *API) Vehicles() ([]Vehicle, error) {
	uri := BaseURL + "/proxy_api/consent/me/vehicles?viewPosition=FRONT_LEFT"

	b, err := v.get(context.Background(), uri, map[string]string{"Accept": request.JSONContent})
	if err != nil {
		return nil, err
	}

	// the response is either a bare array or wrapped in {"vehicles": [...]}
	var arr []Vehicle
	if err := json.Unmarshal(b, &arr); err == nil && len(b) > 0 {
		return arr, nil
	}

	var wrap struct {
		Vehicles []Vehicle `json:"vehicles"`
	}
	if err := json.Unmarshal(b, &wrap); err != nil {
		return nil, err
	}

	return wrap.Vehicles, nil
}

// identifier returns the data-request identifier required for the data delivery calls
func (v *API) identifier(ctx context.Context, vin string) (string, error) {
	uri := fmt.Sprintf("%s/proxy_api/euda-apim/datarequest/vehicles/%s/metadata/partial", BaseURL, vin)

	var res struct {
		Identifier string `json:"Identifier"`
	}
	if err := v.getJSON(ctx, uri, &res); err != nil {
		if se, ok := errors.AsType[*request.StatusError](err); ok && se.HasStatus(404) {
			err = ErrNotConfigured
		}
		return "", err
	}

	if res.Identifier == "" {
		return "", errors.New("no data request configured for vehicle")
	}

	return res.Identifier, nil
}

// datasets lists the available datasets for the given data request
func (v *API) datasets(ctx context.Context, vin, identifier string) ([]dataset, error) {
	uri := fmt.Sprintf("%s/proxy_api/euda-apim/datadelivery/vehicles/%s/%s/list", BaseURL, vin, identifier)

	b, err := v.get(ctx, uri, map[string]string{"Accept": request.JSONContent, "type": "partial"})
	if err != nil {
		// the portal answers 404 "No files available for this request" until the
		// vehicle has delivered its first dataset
		if se, ok := errors.AsType[*request.StatusError](err); ok && se.HasStatus(http.StatusNotFound) {
			return nil, nil
		}
		return nil, err
	}

	var arr []dataset
	if err := json.Unmarshal(b, &arr); err == nil && len(arr) > 0 {
		return arr, nil
	}

	var res struct {
		Files []dataset `json:"files"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		return nil, err
	}

	return res.Files, nil
}

// download fetches the dataset zip archive
func (v *API) download(ctx context.Context, vin, identifier, name string) ([]byte, error) {
	uri := fmt.Sprintf("%s/proxy_api/euda-apim/datadelivery/vehicles/%s/%s/download", BaseURL, vin, identifier)
	return v.get(ctx, uri, map[string]string{"filename": name, "type": "partial"})
}
