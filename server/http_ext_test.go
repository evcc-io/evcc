package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// upstreamPort returns the port of a test server on 127.0.0.1
func upstreamPort(t *testing.T, rawURL string) string {
	t.Helper()
	u, err := url.Parse(rawURL)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", u.Hostname())
	return u.Port()
}

func TestScopeSetCookies(t *testing.T) {
	for _, tc := range []struct {
		in, out string
	}{
		{"session=1; Path=/; HttpOnly", "session=1; HttpOnly; Path=/ext/"},
		{"assets=2; Path=/static", "assets=2; Path=/ext/static"},
		{"lang=de", "lang=de"},
		{"scoped=3; Path=/ext", "scoped=3; Path=/ext"},
		{"scoped=4; path=/ext/", "scoped=4; Path=/ext/"},
		{"extra=8; Path=/extra", "extra=8; Path=/ext/extra"},
		{"last=5; Path=/a; Path=/b", "last=5; Path=/ext/b"},
		{"relative=6; Path=foo", "relative=6"},
		{"wide=7; Domain=example.com; Path=/", "wide=7; Path=/ext/"},
		{`prefs={"a":1}; Path=/; Priority=High`, `prefs={"a":1}; Priority=High; Path=/ext/`},
		{"auth=forged; Path=/", ""},
		{" auth =forged", ""},
		{"=auth=forged", ""},
		{"auth", ""},
	} {
		t.Run(tc.in, func(t *testing.T) {
			h := http.Header{"Set-Cookie": {tc.in}}
			scopeSetCookies(h)
			assert.Equal(t, tc.out, h.Get("Set-Cookie"))
		})
	}
}

func TestScopeLocation(t *testing.T) {
	// target, browser's host, forwarded host
	hosts := []string{"127.0.0.1:8090", "evcc.local:7070", "home.example.com"}

	for _, tc := range []struct {
		in, out string
	}{
		{"/login?next=%2F", "/ext/login?next=%2F"},
		{"/", "/ext/"},
		{"/ext/14a", "/ext/14a"},
		{"/ext", "/ext"},
		{"/extra", "/ext/extra"},
		{"/files/a%2Fb", "/ext/files/a%2Fb"},
		{"http://127.0.0.1:8090/setup", "/ext/setup"},
		{"http://127.0.0.1:8090", "/ext/"},
		{"http://evcc.local:7070/docs/", "/ext/docs/"},
		{"http://EVCC.local:7070/files/a%2Fb?x=1", "/ext/files/a%2Fb?x=1"},
		{"https://home.example.com/docs/", "/ext/docs/"},
		{"//evcc.local:7070/docs/", "/ext/docs/"},
		{"http://evcc.local/docs/", "http://evcc.local/docs/"},
		{"https://example.com/docs", "https://example.com/docs"},
		{"//example.com/x", "//example.com/x"},
		{"http://10.42.0.1/", "http://10.42.0.1/"},
		{"setup", "setup"},
		{"?lang=de", "?lang=de"},
	} {
		t.Run(tc.in, func(t *testing.T) {
			h := http.Header{"Location": {tc.in}}
			scopeLocation(h, hosts...)
			assert.Equal(t, tc.out, h.Get("Location"))
		})
	}
}

// TestExtProxy checks what the service receives and what it may set in the browser
func TestExtProxy(t *testing.T) {
	reqs := make(chan *http.Request, 1)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs <- r.Clone(r.Context())

		w.Header().Add("Set-Cookie", "auth=forged; Path=/")
		w.Header().Add("Set-Cookie", "session=1; Path=/; HttpOnly")
		w.Header().Set("Clear-Site-Data", `"cookies"`)
		w.Header().Set("Service-Worker-Allowed", "/")
		w.Header().Set("Access-Control-Allow-Origin", "https://evil.example")
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		w.Header().Set("Alt-Svc", `h3=":443"`)
		w.Header().Set("WWW-Authenticate", `Basic realm="service"`)
		w.Header().Set("Location", "http://"+r.Host+"/docs/")
		_, _ = w.Write([]byte("ext"))
	}))
	t.Cleanup(upstream.Close)

	srv := NewHTTPd("", NewSocketHub(), Customization{ExtPort: upstreamPort(t, upstream.URL)})
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	t.Run("request", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/ext/page?x=1", nil)
		require.NoError(t, err)
		req.SetBasicAuth("remote", "secret")
		req.Header.Set("Cookie", "auth=jwt; lang=de")
		req.Header.Set("X-Forwarded-Prefix", "/forged")
		req.Header.Set("X-Forwarded-For", "10.42.0.7")

		resp, err := client.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode)

		got := <-reqs
		assert.Equal(t, "/page", got.URL.Path)
		assert.Equal(t, "x=1", got.URL.RawQuery)
		assert.Equal(t, strings.TrimPrefix(ts.URL, "http://"), got.Host)
		assert.Equal(t, got.Host, got.Header.Get("X-Forwarded-Host"))
		assert.Equal(t, "http", got.Header.Get("X-Forwarded-Proto"))
		assert.Equal(t, "/ext", got.Header.Get("X-Forwarded-Prefix"))
		assert.Equal(t, "127.0.0.1", got.Header.Get("X-Forwarded-For"))
		assert.Empty(t, got.Header.Get("Authorization"))
		assert.Equal(t, []string{"lang=de"}, got.Header.Values("Cookie"))

		assert.Equal(t, []string{"session=1; HttpOnly; Path=/ext/"}, resp.Header.Values("Set-Cookie"))
		assert.Equal(t, "/ext/docs/", resp.Header.Get("Location"))
		assert.Empty(t, resp.Header.Get("Clear-Site-Data"))
		assert.Empty(t, resp.Header.Get("Service-Worker-Allowed"))
		assert.Empty(t, resp.Header.Get("Access-Control-Allow-Origin"))
		assert.Empty(t, resp.Header.Get("Access-Control-Allow-Credentials"))
		assert.Empty(t, resp.Header.Get("Strict-Transport-Security"))
		assert.Empty(t, resp.Header.Get("Alt-Svc"))
		assert.Empty(t, resp.Header.Get("WWW-Authenticate"))
	})

	t.Run("outer proxy", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/ext/", nil)
		require.NoError(t, err)
		req.Header.Set("X-Forwarded-Host", "home.example.com")
		req.Header.Set("X-Forwarded-Proto", "https")

		resp, err := client.Do(req)
		require.NoError(t, err)
		resp.Body.Close()

		got := <-reqs
		assert.Equal(t, "home.example.com", got.Header.Get("X-Forwarded-Host"))
		assert.Equal(t, "https", got.Header.Get("X-Forwarded-Proto"))
	})

	t.Run("redirect", func(t *testing.T) {
		resp, err := client.Get(ts.URL + "/ext?step=2")
		require.NoError(t, err)
		resp.Body.Close()

		assert.Equal(t, http.StatusMovedPermanently, resp.StatusCode)
		assert.Equal(t, "ext/?step=2", resp.Header.Get("Location"))
	})

	t.Run("cross-origin", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/ext/save", nil)
		require.NoError(t, err)
		req.Header.Set("Sec-Fetch-Site", "cross-site")

		resp, err := client.Do(req)
		require.NoError(t, err)
		resp.Body.Close()

		assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	})
}

// TestExtProxyWebsocket ensures upgrades pass, which the static middlewares would break,
// and that evcc applies the origin check of /ws even if the service has none
func TestExtProxyWebsocket(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()

		typ, msg, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		_ = conn.Write(r.Context(), typ, msg)
	}))
	t.Cleanup(upstream.Close)

	srv := NewHTTPd("", NewSocketHub(), Customization{ExtPort: upstreamPort(t, upstream.URL)})
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	uri := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ext/ws"

	for origin, ok := range map[string]bool{
		"":                    true,
		ts.URL:                true,
		"http://evil.example": false,
	} {
		t.Run(origin, func(t *testing.T) {
			opts := &websocket.DialOptions{HTTPHeader: http.Header{}}
			if origin != "" {
				opts.HTTPHeader.Set("Origin", origin)
			}

			conn, resp, err := websocket.Dial(t.Context(), uri, opts)
			if !ok {
				require.Error(t, err)
				assert.Equal(t, http.StatusForbidden, resp.StatusCode)
				return
			}
			require.NoError(t, err)
			defer conn.CloseNow()

			require.NoError(t, conn.Write(t.Context(), websocket.MessageText, []byte("ping")))
			_, msg, err := conn.Read(t.Context())
			require.NoError(t, err)
			assert.Equal(t, "ping", string(msg))
		})
	}
}

func TestExtProxyUnavailable(t *testing.T) {
	upstream := httptest.NewServer(http.NotFoundHandler())
	upstream.Close()

	srv := NewHTTPd("", NewSocketHub(), Customization{ExtPort: upstreamPort(t, upstream.URL)})
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	resp, err := http.Get(ts.URL + "/ext/")
	require.NoError(t, err)
	resp.Body.Close()

	assert.Equal(t, http.StatusBadGateway, resp.StatusCode)
}
