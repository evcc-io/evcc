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

func TestParseExtURL(t *testing.T) {
	for _, tc := range []struct {
		url, target string
	}{
		{"http://127.0.0.1:8090", "http://127.0.0.1:8090"},
		{"http://127.0.0.1:8090/", "http://127.0.0.1:8090"},
		{"http://127.1.2.3", "http://127.1.2.3"},
		{"http://[::1]:8090", "http://[::1]:8090"},
		{"http://localhost:8090", ""},
		{"http://192.168.1.10:8090", ""},
		{"http://example.com", ""},
		{"https://127.0.0.1:8090", ""},
		{"http://127.0.0.1:8090/app", ""},
		{"http://127.0.0.1:8090/?x=1", ""},
		{"http://user:pass@127.0.0.1:8090", ""},
		{"http://[fe80::1%25lo]:8090", ""},
		{"http://[::1%25lo0]:8090", ""},
		{"http://127.0.0.1:70000", ""},
		{"http://127.0.0.1:0", ""},
		{"127.0.0.1:8090", ""},
	} {
		t.Run(tc.url, func(t *testing.T) {
			u, err := parseExtURL(tc.url)
			if tc.target == "" {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.target, u.String())
		})
	}
}

func TestLoopbackOnly(t *testing.T) {
	for addr, ok := range map[string]bool{
		"127.0.0.1:8090":     true,
		"[::1]:8090":         true,
		"192.168.1.10:8090":  false,
		"[2001:db8::1]:8090": false,
		"example.com:8090":   false,
	} {
		err := loopbackOnly("tcp", addr, nil)
		assert.Equal(t, ok, err == nil, addr)
	}
}

func TestScopeSetCookies(t *testing.T) {
	for _, tc := range []struct {
		in, out string
	}{
		{"session=1; Path=/; HttpOnly", "session=1; HttpOnly; Path=/ext/custom/"},
		{"assets=2; Path=/static", "assets=2; Path=/ext/custom/static"},
		{"lang=de", "lang=de"},
		{"scoped=3; Path=/ext/custom", "scoped=3; Path=/ext/custom"},
		{"scoped=4; path=/ext/custom/", "scoped=4; Path=/ext/custom/"},
		{"last=5; Path=/a; Path=/b", "last=5; Path=/ext/custom/b"},
		{"relative=6; Path=foo", "relative=6"},
		{"wide=7; Domain=example.com; Path=/", "wide=7; Path=/ext/custom/"},
		{`prefs={"a":1}; Path=/; Priority=High`, `prefs={"a":1}; Priority=High; Path=/ext/custom/`},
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
	target := &url.URL{Scheme: "http", Host: "127.0.0.1:8090"}

	for _, tc := range []struct {
		in, out string
	}{
		{"/login?next=%2F", "/ext/custom/login?next=%2F"},
		{"/", "/ext/custom/"},
		{"/ext/custom/14a", "/ext/custom/14a"},
		{"/ext/custom", "/ext/custom"},
		{"http://127.0.0.1:8090/setup", "/ext/custom/setup"},
		{"http://127.0.0.1:8090", "/ext/custom/"},
		{"https://example.com/docs", "https://example.com/docs"},
		{"//example.com/x", "//example.com/x"},
		{"http://10.42.0.1/", "http://10.42.0.1/"},
		{"setup", "setup"},
		{"?lang=de", "?lang=de"},
	} {
		t.Run(tc.in, func(t *testing.T) {
			h := http.Header{"Location": {tc.in}}
			scopeLocation(h, target)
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
		_, _ = w.Write([]byte("ext"))
	}))
	t.Cleanup(upstream.Close)

	srv := NewHTTPd("", NewSocketHub(), Customization{ExtURL: upstream.URL})
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	t.Run("request", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/ext/custom/page?x=1", nil)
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
		assert.Equal(t, "/ext/custom", got.Header.Get("X-Forwarded-Prefix"))
		assert.Equal(t, "127.0.0.1", got.Header.Get("X-Forwarded-For"))
		assert.Empty(t, got.Header.Get("Authorization"))
		assert.Equal(t, []string{"lang=de"}, got.Header.Values("Cookie"))

		assert.Equal(t, []string{"session=1; HttpOnly; Path=/ext/custom/"}, resp.Header.Values("Set-Cookie"))
		assert.Empty(t, resp.Header.Get("Clear-Site-Data"))
		assert.Empty(t, resp.Header.Get("Service-Worker-Allowed"))
		assert.Empty(t, resp.Header.Get("Access-Control-Allow-Origin"))
		assert.Empty(t, resp.Header.Get("Access-Control-Allow-Credentials"))
	})

	t.Run("outer proxy", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/ext/custom/", nil)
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
		resp, err := client.Get(ts.URL + "/ext/custom?step=2")
		require.NoError(t, err)
		resp.Body.Close()

		assert.Equal(t, http.StatusMovedPermanently, resp.StatusCode)
		assert.Equal(t, "custom/?step=2", resp.Header.Get("Location"))
	})

	t.Run("cross-origin", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/ext/custom/save", nil)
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

	srv := NewHTTPd("", NewSocketHub(), Customization{ExtURL: upstream.URL})
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	uri := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ext/custom/ws"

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

	srv := NewHTTPd("", NewSocketHub(), Customization{ExtURL: upstream.URL})
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	resp, err := http.Get(ts.URL + "/ext/custom/")
	require.NoError(t, err)
	resp.Body.Close()

	assert.Equal(t, http.StatusBadGateway, resp.StatusCode)
}
