package ssdp

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"

	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
)

const maxHops = 10

// ErrLogin indicates that the login site refused the credentials
var ErrLogin = errors.New("login refused")

// gigyaRateLimit is Gigya's api limit. It says nothing about the account.
const gigyaRateLimit = 403048

// gigyaErrors are Gigya error codes with a clearer message
var gigyaErrors = map[int]string{
	403042: "invalid email or password",
	403120: "account temporarily locked after too many failed logins",
	206002: "account not verified yet, check your e-mail",
}

var amHeaders = map[string]string{
	"Accept-API-Version": "resource=2.0, protocol=1.0",
	"X-Requested-With":   "XMLHttpRequest",
}

// login replays the browser login of the app with email and password:
// ForgeRock AM starts an auth tree that sends the user to the Central Login Page (Gigya),
// Gigya checks the password and sends the user back to AM, which redirects to the
// app's url scheme with an authorization code.
type login struct {
	log      *util.Logger
	client   *http.Client
	brand    Brand
	verifier string
	state    string
}

func newLogin(log *util.Logger, brand Brand) (*login, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}

	client := request.NewClient(log)
	client.Jar = jar
	// redirects are followed by hand: they stay on known hosts and end on the app's url scheme
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	return &login{log: log, client: client, brand: brand}, nil
}

func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// authorizeURL creates the PKCE authorization request
func (l *login) authorizeURL() (string, error) {
	verifier, err := randomString(32)
	if err != nil {
		return "", err
	}
	state, err := randomString(16)
	if err != nil {
		return "", err
	}

	l.verifier, l.state = verifier, state
	challenge := sha256.Sum256([]byte(verifier))

	data := url.Values{
		"client_id":             {oauthClientID},
		"response_type":         {"code"},
		"redirect_uri":          {l.brand.redirectURI()},
		"scope":                 {oauthScope},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
		"brand":                 {l.brand.Code},
		"locale":                {"en-GB"},
		"child_api_key":         {gigyaAPIKey},
		"applicationName":       {l.brand.App},
		"state":                 {state},
		"prompt":                {"login"},
	}

	return idpURL + "/am/oauth2/authorize?" + data.Encode(), nil
}

func (l *login) allowed(u *url.URL, hosts ...string) bool {
	if u.Scheme != "https" {
		return false
	}

	for _, h := range hosts {
		if h == "clp" && (u.Hostname() == clpDomain || strings.HasSuffix(u.Hostname(), "."+clpDomain)) {
			return true
		}
		if u.Hostname() == h {
			return true
		}
	}

	return false
}

func hostOf(raw string) string {
	u, _ := url.Parse(raw)
	if u == nil {
		return ""
	}
	return u.Hostname()
}

// do sends a request and returns status, body and headers. Redirects are not followed.
func (l *login) do(req *http.Request) (int, []byte, http.Header, error) {
	resp, err := l.client.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()

	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, nil, err
	}

	return resp.StatusCode, b, resp.Header, nil
}

// follow requests the url and follows its redirects. A redirect to the app's url scheme is not requested.
// It returns the last url, its status and the urls requested.
func (l *login) follow(raw string, hosts ...string) (string, int, []*url.URL, error) {
	var visited []*url.URL

	for range maxHops {
		u, err := url.Parse(raw)
		if err != nil {
			return "", 0, nil, err
		}

		if u.Scheme == l.brand.scheme() {
			return raw, 0, visited, nil
		}

		if !l.allowed(u, hosts...) {
			return "", 0, nil, fmt.Errorf("unexpected redirect to %s", u.Hostname())
		}

		u.Fragment = ""
		req, err := http.NewRequest(http.MethodGet, u.String(), nil)
		if err != nil {
			return "", 0, nil, err
		}

		status, _, header, err := l.do(req)
		if err != nil {
			return "", 0, nil, err
		}
		visited = append(visited, u)

		if loc := header.Get("Location"); status >= 300 && status < 400 && loc != "" {
			next, err := u.Parse(loc)
			if err != nil {
				return "", 0, nil, err
			}
			raw = next.String()
			continue
		}

		if status >= 400 {
			return "", 0, nil, fmt.Errorf("%s%s: HTTP %d", u.Hostname(), u.Path, status)
		}

		return u.String(), status, visited, nil
	}

	return "", 0, nil, errors.New("too many redirects")
}

func (l *login) get(uri string, params url.Values, header map[string]string) ([]byte, error) {
	if params != nil {
		uri += "?" + params.Encode()
	}

	req, err := request.New(http.MethodGet, uri, nil, header)
	if err != nil {
		return nil, err
	}

	status, body, _, err := l.do(req)
	if err != nil {
		return nil, err
	}
	if status >= 400 {
		return nil, fmt.Errorf("%s: HTTP %d", hostOf(uri), status)
	}

	return body, nil
}

// gigya decodes a Gigya response and checks its error code
func gigya(body []byte, step string, res any) error {
	var status struct {
		ErrorCode    int
		ErrorMessage string
		ErrorDetails string
	}
	if err := json.Unmarshal(body, &status); err != nil {
		return fmt.Errorf("%s: unexpected response", step)
	}

	if status.ErrorCode != 0 {
		reason := gigyaErrors[status.ErrorCode]
		if reason == "" {
			reason = status.ErrorMessage
			if status.ErrorDetails != "" {
				reason += ": " + status.ErrorDetails
			}
		}

		err := fmt.Errorf("%s: %s (%d)", step, reason, status.ErrorCode)

		// only the answer to email and password is about the account, not Gigya's server errors or its rate limit
		if step == "accounts.login" && status.ErrorCode != gigyaRateLimit && (status.ErrorCode < 500000 || status.ErrorCode >= 600000) {
			return fmt.Errorf("%w: %w", ErrLogin, err)
		}

		return err
	}

	if res != nil {
		return json.Unmarshal(body, res)
	}

	return nil
}

// run logs in and returns the account token
func (l *login) run(user, password string) (Token, error) {
	authURL, err := l.authorizeURL()
	if err != nil {
		return Token{}, err
	}

	// 1. AM redirects to its login page with the goto url
	_, _, visited, err := l.follow(authURL, hostOf(idpURL))
	if err != nil {
		return Token{}, fmt.Errorf("authorize: %w", err)
	}

	var gotoURL string
	for _, u := range visited {
		if u.Path == "/am/UI/Login" {
			gotoURL = u.Query().Get("goto")
			break
		}
	}
	if gotoURL == "" {
		return Token{}, errors.New("no redirect to the ForgeRock login")
	}

	// 2. start the auth tree: it answers with the Central Login Page
	var tree struct {
		AuthID    string `json:"authId"`
		Callbacks []struct {
			Output []struct {
				Name  string `json:"name"`
				Value any    `json:"value"`
			} `json:"output"`
		} `json:"callbacks"`
	}

	params := url.Values{"realm": {"/" + realm}, "goto": {gotoURL}}
	req, err := request.New(http.MethodPost, idpURL+"/am/json/authenticate?"+params.Encode(), strings.NewReader("{}"), amHeaders)
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	status, body, _, err := l.do(req)
	if err != nil {
		return Token{}, fmt.Errorf("authenticate: %w", err)
	}
	if err := json.Unmarshal(body, &tree); status != http.StatusOK || err != nil || tree.AuthID == "" {
		return Token{}, fmt.Errorf("authenticate: unexpected response (HTTP %d)", status)
	}

	var redirect string
	for _, cb := range tree.Callbacks {
		for _, o := range cb.Output {
			if v, ok := o.Value.(string); ok && o.Name == "redirectUrl" {
				redirect = v
			}
		}
	}
	if redirect == "" {
		return Token{}, errors.New("authenticate: no login page")
	}

	// 3. the Central Login Page only forwards to Gigya
	if _, _, _, err := l.follow(redirect, "clp"); err != nil {
		return Token{}, fmt.Errorf("login page: %w", err)
	}

	// 4. Gigya's login context
	ru, err := url.Parse(redirect)
	if err != nil {
		return Token{}, err
	}

	rq := ru.Query()
	query := url.Values{"prompt": {"login"}}
	for _, k := range []string{"client_id", "scope", "redirect_uri", "response_type", "state"} {
		if v := rq.Get(k); v != "" {
			query.Set(k, v)
		}
	}

	oidc := gigyaURL + "/oidc/op/v1.0/" + gigyaAPIKey
	_, _, visited, err = l.follow(oidc+"/authorize?"+query.Encode(), hostOf(gigyaURL), "clp")
	if err != nil {
		return Token{}, fmt.Errorf("gigya authorize: %w", err)
	}

	var loginContext, clientID string
	for _, u := range visited {
		if q := u.Query(); q.Get("context") != "" {
			loginContext, clientID = q.Get("context"), q.Get("client_id")
			break
		}
	}
	if loginContext == "" || clientID == "" {
		return Token{}, errors.New("no Gigya login context")
	}

	// 5. validate the context
	body, err = l.get(oidc+"/contextData", url.Values{
		"oidc_context": {loginContext},
		"client_id":    {clientID},
		"sdk":          {"js_"},
		"sdkBuild":     {"0"},
		"mode":         {"login"},
	}, nil)
	if err != nil {
		return Token{}, fmt.Errorf("contextData: %w", err)
	}

	var ctx struct {
		MappedAPIKey string `json:"mappedApiKey"`
	}
	if err := gigya(body, "contextData", &ctx); err != nil {
		return Token{}, err
	}

	apiKey := gigyaAPIKey
	if ctx.MappedAPIKey != "" {
		apiKey = ctx.MappedAPIKey
	}

	origin := map[string]string{
		"Origin":  strings.TrimRight(l.brand.loginPage(), "/"),
		"Referer": l.brand.loginPage(),
	}

	// 6. device identifiers
	body, err = l.get(gigyaURL+"/socialize.getIDs", url.Values{
		"APIKey":        {apiKey},
		"includeTicket": {"true"},
		"pageURL":       {l.brand.loginPage()},
		"sdk":           {"js_latest"},
		"format":        {"json"},
	}, origin)
	if err != nil {
		return Token{}, fmt.Errorf("getIDs: %w", err)
	}

	var ids struct {
		GMID       string `json:"gmid"`
		UCID       string `json:"ucid"`
		GMIDTicket string `json:"gmidTicket"`
	}
	if err := gigya(body, "getIDs", &ids); err != nil {
		return Token{}, err
	}
	if ids.GMID == "" || ids.UCID == "" || ids.GMIDTicket == "" {
		return Token{}, errors.New("getIDs: no device identifiers")
	}

	// 7. email and password
	form := url.Values{
		"APIKey":    {apiKey},
		"loginID":   {user},
		"password":  {password},
		"targetEnv": {"jssdk"},
		"gmid":      {ids.GMID},
		"ucid":      {ids.UCID},
		"format":    {"json"},
	}

	req, err = request.New(http.MethodPost, gigyaURL+"/accounts.login", strings.NewReader(form.Encode()), origin)
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	status, body, _, err = l.do(req)
	if err != nil {
		return Token{}, fmt.Errorf("accounts.login: %w", err)
	}
	if status >= 500 {
		return Token{}, fmt.Errorf("accounts.login: HTTP %d", status)
	}

	var session struct {
		SessionInfo struct {
			LoginToken string `json:"login_token"`
		} `json:"sessionInfo"`
	}
	if err := gigya(body, "accounts.login", &session); err != nil {
		return Token{}, err
	}
	if session.SessionInfo.LoginToken == "" {
		return Token{}, errors.New("accounts.login: no login token")
	}

	// 8. back to AM
	status, _, header, err := l.doGet(oidc+"/authorize/continue", url.Values{
		"context":     {loginContext},
		"login_token": {session.SessionInfo.LoginToken},
		"client_id":   {clientID},
		"gmidTicket":  {ids.GMIDTicket},
	})
	if err != nil {
		return Token{}, fmt.Errorf("authorize/continue: %w", err)
	}
	location := header.Get("Location")
	if status != http.StatusFound || location == "" {
		return Token{}, fmt.Errorf("authorize/continue: HTTP %d", status)
	}

	// 9. AM's OAuth2 module ends on its login page with the callback parameters
	final, _, _, err := l.follow(location, hostOf(idpURL))
	if err != nil {
		return Token{}, fmt.Errorf("oauth proxy: %w", err)
	}

	if !strings.HasPrefix(final, l.brand.scheme()+":") {
		if final, err = l.resume(final, tree.AuthID, gotoURL); err != nil {
			return Token{}, err
		}
	}

	return l.exchange(final)
}

func (l *login) doGet(uri string, params url.Values) (int, []byte, http.Header, error) {
	req, err := request.New(http.MethodGet, uri+"?"+params.Encode(), nil, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	return l.do(req)
}

// resume completes the auth tree after Gigya and returns the app redirect with the code
func (l *login) resume(page, authID, gotoURL string) (string, error) {
	pu, err := url.Parse(page)
	if err != nil {
		return "", err
	}
	if strings.TrimRight(pu.Path, "/") != "/am" || pu.RawQuery == "" {
		return "", fmt.Errorf("unexpected page after the Gigya login: %s", pu.Path)
	}

	if _, _, _, err := l.follow(idpURL+"/am/UI/Login?"+pu.RawQuery, hostOf(idpURL)); err != nil {
		return "", fmt.Errorf("login page: %w", err)
	}

	// 10. resume the auth tree
	payload, _ := json.Marshal(map[string]string{"authId": authID})
	req, err := request.New(http.MethodPost, idpURL+"/am/json/authenticate?"+pu.RawQuery, bytes.NewReader(payload), amHeaders)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	status, body, _, err := l.do(req)
	if err != nil {
		return "", fmt.Errorf("authenticate: %w", err)
	}

	var res struct {
		TokenID string `json:"tokenId"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &res)
	if status != http.StatusOK || res.TokenID == "" {
		return "", fmt.Errorf("ForgeRock rejected the login (HTTP %d: %s)", status, res.Message)
	}

	// 11. the AM session cookie
	cookieName := "CVSCookie"
	if b, err := l.get(idpURL+"/am/json/serverinfo/*", nil, nil); err == nil {
		var info struct {
			CookieName string `json:"cookieName"`
		}
		if json.Unmarshal(b, &info) == nil && info.CookieName != "" {
			cookieName = info.CookieName
		}
	}

	iu, _ := url.Parse(idpURL)
	l.client.Jar.SetCookies(iu, []*http.Cookie{{Name: cookieName, Value: res.TokenID, Path: "/"}})

	// 12. the original authorization now redirects with the code
	final, _, _, err := l.follow(gotoURL, hostOf(idpURL))
	if err != nil {
		return "", fmt.Errorf("authorize: %w", err)
	}
	if !strings.HasPrefix(final, l.brand.scheme()+":") {
		return "", errors.New("no authorization code")
	}

	return final, nil
}

// exchange trades the authorization code of the final redirect for tokens
func (l *login) exchange(redirect string) (Token, error) {
	ru, err := url.Parse(redirect)
	if err != nil {
		return Token{}, err
	}

	q := ru.Query()
	if e := q.Get("error"); e != "" {
		return Token{}, fmt.Errorf("%w: %s %s", ErrLogin, e, q.Get("error_description"))
	}
	if q.Get("state") != l.state {
		return Token{}, errors.New("redirect does not belong to this login (state mismatch)")
	}

	code := q.Get("code")
	if code == "" {
		return Token{}, errors.New("no authorization code in the redirect")
	}

	return tokenRequest(url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"code_verifier": {l.verifier},
		"redirect_uri":  {l.brand.redirectURI()},
	}, Token{})
}

// tokenRequest calls the token endpoint without request tracing, as the response carries the tokens
func tokenRequest(data url.Values, previous Token) (Token, error) {
	req, err := request.New(http.MethodPost, idpURL+"/am/oauth2/access_token", strings.NewReader(data.Encode()), map[string]string{
		"Content-Type": request.FormContent,
		"Accept":       request.JSONContent,
	})
	if err != nil {
		return Token{}, err
	}
	req.SetBasicAuth(oauthClientID, oauthSecret)

	resp, err := quietClient().Do(req)
	if err != nil {
		return Token{}, err
	}
	defer resp.Body.Close()

	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return Token{}, err
	}

	// the grant is not valid (anymore). Other errors, like a rate limit, say nothing about it
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized {
		return Token{}, fmt.Errorf("%w: %s: HTTP %d", ErrLogin, data.Get("grant_type"), resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return Token{}, fmt.Errorf("%s: HTTP %d", data.Get("grant_type"), resp.StatusCode)
	}

	var res tokenResponse
	if err := json.Unmarshal(b, &res); err != nil {
		return Token{}, err
	}

	return res.token(previous)
}
