package vwidentity

// upstream: https://github.com/TA2k/ioBroker.vw-connect main.js,lib

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"uuid"

	"github.com/PuerkitoBio/goquery"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/vehicle/vag"
	"github.com/samber/lo"
	"golang.org/x/net/publicsuffix"
)

const (
	BaseURL   = "https://identity.vwgroup.io"
	WellKnown = "https://identity.vwgroup.io/.well-known/openid-configuration"
)

var Config = &oidc.ProviderConfig{
	AuthURL:     "https://identity.vwgroup.io/oidc/v1/authorize",
	TokenURL:    "https://identity.vwgroup.io/oidc/v1/token",
	UserInfoURL: "https://identity-userinfo.vwgroup.io/oidc/userinfo",
}

// Login performs VW identity login with optional code challenge
func Login(log *util.Logger, q url.Values, user, password string) (url.Values, error) {
	return LoginWithAuthURL(log, Config.AuthURL, q, user, password)
}

func LoginWithAuthURL(log *util.Logger, uri string, q url.Values, user, password string) (url.Values, error) {
	var verify func(url.Values)

	// add code challenge
	q = q.Clone()
	if rt := q.Get("response_type"); strings.Contains(rt, "code") {
		verify = vag.ChallengeAndVerifier(q)
	}

	uri = fmt.Sprintf("%s?%s", uri, q.Encode())

	vwi := New(log)
	q, err := vwi.Login(uri, user, password)
	if err != nil {
		return nil, err
	}

	if verify != nil {
		verify(q)
	}

	return q, nil
}

type Service struct {
	*request.Helper
}

func New(log *util.Logger) *Service {
	return &Service{
		Helper: request.NewHelper(log),
	}
}

// Login performs the identity.vwgroup.io login
func (v *Service) Login(uri, user, password string) (url.Values, error) {
	// track cookies and don't follow redirects
	jar, _ := cookiejar.New(&cookiejar.Options{
		PublicSuffixList: publicsuffix.List,
	})

	v.Client.Jar = jar
	defer func() { v.Client.Jar = nil }()

	v.Client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return http.ErrUseLastResponse
		}
		return nil
	}

	// add nonce and state
	query := url.Values{
		"nonce": {lo.RandomString(43, lo.LettersCharset)},
		"state": {uuid.New().String()},
	}

	uri = uri + "&" + query.Encode()

	// GET identity.vwgroup.io/signin-service/v1/signin/b7a5bb47-f875-47cf-ab83-2ba3bf6bb738@apps_vw-dilab_com?relayState=15404cb51c8b4cc5efeee1d2c2a73e5b41562faa
	resp, err := v.Get(uri)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	resp, err = SubmitCredentials(v.Client, resp.Request.URL, body, user, password)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	return v.authLocation(resp)
}

// SubmitCredentials posts user and password to the signin page at page with content body, using either the
// legacy two-step form or the Auth0 universal login. The client's redirect policy decides where it ends.
func SubmitCredentials(client *http.Client, page *url.URL, body []byte, user, password string) (*http.Response, error) {
	if vars, err := FormValues(bytes.NewReader(body), "form#emailPasswordForm"); err == nil {
		return submitLegacy(client, vars, user, password)
	}

	return submitUniversal(client, page, body, user, password)
}

// submitLegacy performs the legacy VW identity identifier and password steps
func submitLegacy(client *http.Client, vars FormVars, user, password string) (*http.Response, error) {
	var params CredentialParams

	// POST identity.vwgroup.io/signin-service/v1/b7a5bb47-f875-47cf-ab83-2ba3bf6bb738@apps_vw-dilab_com/login/identifier
	data := url.Values{
		"_csrf":      {vars.Inputs["_csrf"]},
		"relayState": {vars.Inputs["relayState"]},
		"hmac":       {vars.Inputs["hmac"]},
		"email":      {user},
	}

	uri := BaseURL + vars.Action
	resp, err := client.PostForm(uri, data)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if params, err = ParseCredentialsPage(resp.Body); err == nil && params.TemplateModel.Error != "" {
		err = errors.New(params.TemplateModel.Error)
	}

	if err != nil {
		return nil, err
	}

	// POST identity.vwgroup.io/signin-service/v1/b7a5bb47-f875-47cf-ab83-2ba3bf6bb738@apps_vw-dilab_com/login/authenticate
	data = url.Values{
		"_csrf":      {params.CsrfToken},
		"relayState": {params.TemplateModel.RelayState},
		"hmac":       {params.TemplateModel.Hmac},
		"email":      {user},
		"password":   {password},
	}

	// reuse url from identifier step before
	uri = strings.ReplaceAll(uri, params.TemplateModel.IdentifierUrl, params.TemplateModel.PostAction)

	return client.PostForm(uri, data)
}

// submitUniversal performs the Auth0 universal login step on the host serving the login page
func submitUniversal(client *http.Client, page *url.URL, body []byte, user, password string) (*http.Response, error) {
	state, err := extractState(body)
	if err != nil {
		return nil, err
	}

	// credentials only go to a VW group identity host
	if page == nil || page.Scheme != "https" || !IsIdentityHost(page.Host) {
		return nil, errors.New("unexpected login page host")
	}

	data := url.Values{
		"username": {user},
		"password": {password},
		"state":    {state},
	}

	return client.PostForm(fmt.Sprintf("https://%s/u/login?state=%s", page.Host, state), data)
}

// authLocation returns the auth code parameters from the redirect after password submission
func (v *Service) authLocation(resp *http.Response) (url.Values, error) {
	if resp.StatusCode >= http.StatusBadRequest {
		return nil, errors.New(resp.Status)
	}

	// GET identity.vwgroup.io/oidc/v1/oauth/sso?clientId=b7a5bb47-f875-47cf-ab83-2ba3bf6bb738@apps_vw-dilab_com&relayState=15404cb51c8b4cc5efeee1d2c2a73e5b41562faa&userId=bca09cc0-8eba-4110-af71-7242868e1bf1&HMAC=2b01ce6a351fad4dd97dc8110d0967b46c95889ab5010c660a616462e66a83ca
	// GET identity.vwgroup.io/signin-service/v1/consent/users/bca09cc0-8eba-4110-af71-7242868e1bf1/b7a5bb47-f875-47cf-ab83-2ba3bf6bb738@apps_vw-dilab_com?scopes=openid%20profile%20birthdate%20nickname%20address%20phone%20cars%20mbb&relayState=15404cb51c8b4cc5efeee1d2c2a73e5b41562faa&callback=https://identity.vwgroup.io/oidc/v1/oauth/client/callback&hmac=a590931ca3cd9dc3a27f1d1c0c162bf1e5c5c32c9f5b40fcb36d4c6edc631e03
	// GET identity.vwgroup.io/oidc/v1/oauth/client/callback/success?user_id=bca09cc0-8eba-4110-af71-7242868e1bf1&client_id=b7a5bb47-f875-47cf-ab83-2ba3bf6bb738@apps_vw-dilab_com&scopes=openid%20profile%20birthdate%20nickname%20address%20phone%20cars%20mbb&consentedScopes=openid%20profile%20birthdate%20nickname%20address%20phone%20cars%20mbb&relayState=f89a0b750c93e278a7ace170ce374e9cb9eb0a74&hmac=2b728f463c3cfe80f3271fbb35680e5e5218ca70025a46e7fadf7c7982decc2b

	if resp.Request != nil && IsAuth0MarketingConsent(resp.Request.URL) {
		var err error
		if resp, err = SkipAuth0MarketingConsent(v.Client, resp); err != nil {
			return nil, err
		}
		defer resp.Body.Close()

		if resp.StatusCode >= http.StatusBadRequest {
			return nil, errors.New(resp.Status)
		}
	}

	// VW periodically interjects an optional marketing consent page after an
	// otherwise successful login. Skip it without consenting so evcc recovers
	// automatically instead of requiring a restart (#29760).
	if location, ok, err := v.skipMarketingConsent(resp); err != nil {
		return nil, err
	} else if ok {
		return parseAuthLocation(location)
	}

	// Audi/VW periodically withhold the post-login redirect when a terms-of-service
	// or consent prompt is pending. Surface a clear error instead of failing later
	// with an opaque token exchange error (audiconnect/audi_connect_ha#731).
	location := resp.Header.Get("Location")
	if location == "" {
		return nil, errors.New("login redirect missing after password submission - open the myAudi app or website, accept any pending terms or consent prompts, then retry")
	}

	redirectURL, err := resolveLocation(resp.Request.URL, location)
	if err != nil {
		return nil, err
	}

	if redirectURL.Scheme == "https" || redirectURL.Scheme == "http" {
		return nil, fmt.Errorf("unexpected redirect URL scheme: %s, expected app specific url (e.g. 'weconnect://...')", redirectURL.Scheme)
	}

	return parseAuthLocation(redirectURL)
}

// MarketingConsentCallback returns the OIDC callback url embedded in an
// optional VW/Audi marketing consent page. VW periodically interjects this
// page (path .../consent/marketing/...) after an otherwise successful login.
// It returns a nil url if u is not a marketing consent page.
func MarketingConsentCallback(u *url.URL) (*url.URL, error) {
	if u == nil || !strings.Contains(u.Path, "/consent/marketing/") {
		return nil, nil
	}

	callback := u.Query().Get("callback")
	if callback == "" {
		return nil, errors.New("marketing consent page is missing callback url")
	}

	cb, err := url.Parse(callback)
	if err != nil {
		return nil, err
	}
	// normalize spaces in query values (e.g. scopes) so the request is valid
	cb.RawQuery = cb.Query().Encode()

	return cb, nil
}

// IsIdentityHost reports whether host is the VW group identity service, before or after identity kit 2.0
func IsIdentityHost(host string) bool {
	return strings.EqualFold(host, "identity.vwgroup.io") || strings.EqualFold(host, "group.identity.vwgroup.io")
}

// IsAuth0MarketingConsent reports whether u is the marketing consent page of the Auth0 login flow
func IsAuth0MarketingConsent(u *url.URL) bool {
	return u != nil && IsIdentityHost(u.Host) && u.Path == "/v2/login/ui/marketing-consent"
}

var idkDataRegex = regexp.MustCompile(`window\._IDK\s*=\s*(\{[\s\S]*?\});`)

// marketingSkipForm builds the "not now" form of the Auth0 marketing consent page from its window._IDK.Data,
// bound channels keep the basic agreement status quo, see TA2k/ioBroker.vw-connect@5a8446b
func marketingSkipForm(body []byte) (url.Values, error) {
	m := idkDataRegex.FindSubmatch(body)
	if m == nil {
		return nil, errors.New("marketing consent page data not found")
	}

	var res struct {
		Data struct {
			Channels []struct {
				ChannelID   string `json:"channelId"`
				ChannelType string `json:"channelType"`
			} `json:"channels"`
			State           string `json:"state"`
			RelayStateToken string `json:"relayStateToken"`
			MdKey           string `json:"mdKey"`
			MdLanguage      string `json:"mdLanguage"`
		} `json:"Data"`
	}
	if err := json.Unmarshal(m[1], &res); err != nil {
		return nil, fmt.Errorf("marketing consent page data: %w", err)
	}

	data := url.Values{}
	for _, ch := range res.Data.Channels {
		if ch.ChannelID == "" {
			continue
		}
		// never opt into unknown channel types
		val := "not_used"
		if ch.ChannelType == "BOUND_TO_BASIC_AGREEMENT" {
			val = "true"
		}
		data.Set("channel"+ch.ChannelID, val)
	}

	for k, v := range map[string]string{
		"state":      res.Data.State,
		"relayState": res.Data.RelayStateToken,
		"mdKey":      res.Data.MdKey,
		"mdLanguage": res.Data.MdLanguage,
	} {
		if v != "" {
			data.Set(k, v)
		}
	}

	return data, nil
}

// SkipAuth0MarketingConsent declines the Auth0 marketing consent page in resp and continues the login
func SkipAuth0MarketingConsent(client *http.Client, resp *http.Response) (*http.Response, error) {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	data, err := marketingSkipForm(body)
	if err != nil {
		return nil, err
	}

	uri := resp.Request.URL.ResolveReference(&url.URL{Path: "marketing-consent/skip"})

	return client.PostForm(uri.String(), data)
}

// skipMarketingConsent detects the optional VW/Audi marketing consent page that
// the identity server periodically interjects and continues the login without
// consenting by following the OIDC callback embedded in the consent request.
// The bool result reports whether resp was such a consent page.
func (v *Service) skipMarketingConsent(resp *http.Response) (*url.URL, bool, error) {
	if resp.Request == nil {
		return nil, false, nil
	}

	cb, err := MarketingConsentCallback(resp.Request.URL)
	if err != nil {
		return nil, true, err
	}
	if cb == nil {
		return nil, false, nil
	}

	cbResp, err := v.Get(cb.String())
	if err != nil {
		return nil, true, err
	}
	defer cbResp.Body.Close()

	location, err := url.Parse(cbResp.Header.Get("Location"))
	return location, true, err
}

func resolveLocation(base *url.URL, location string) (*url.URL, error) {
	locURL, err := url.Parse(location)
	if err != nil {
		return nil, err
	}
	if locURL.IsAbs() {
		return locURL, nil
	}
	return base.ResolveReference(locURL), nil
}

func parseAuthLocation(u *url.URL) (url.Values, error) {
	if u.Fragment != "" {
		u.RawQuery = u.Fragment
	}

	if errStr := u.Query().Get("error"); errStr != "" {
		return nil, errors.New(errStr)
	}

	if consent := u.Query().Get("updated") != "" || strings.Contains(u.Path, "/consent/"); consent {
		return nil, api.UrlError(
			fmt.Sprintf("terms of service updated- please open app or website and confirm: %s", u.String()),
			u,
		)
	}

	return u.Query(), nil
}

func extractState(body []byte) (string, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return "", err
	}

	stateInput := doc.Find("input[name=state]").First()
	if stateInput.Length() == 0 {
		return "", errors.New("state parameter not found")
	}

	state, ok := stateInput.Attr("value")
	if !ok || state == "" {
		return "", errors.New("state value not found")
	}

	return state, nil
}
