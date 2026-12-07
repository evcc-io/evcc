package server

import (
	"net"
	"net/http"
	"net/http/httputil"
	"net/textproto"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/evcc-io/evcc/util"
)

// extPrefix is the fixed path the custom extension service is served under
const extPrefix = "/ext"

// extHandler proxies the prefix to the target. The service shares evcc's origin, so it must
// never receive evcc credentials or change evcc's session cookie.
func extHandler(target *url.URL, log *util.Logger) http.Handler {
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			// keep the browser's host for the service's own origin checks
			r.Out.Host = r.In.Host
			r.SetXForwarded()

			// trusted as in the origin check, so the service sees the same public host and scheme
			if host, _, _ := strings.Cut(r.In.Header.Get("X-Forwarded-Host"), ","); strings.TrimSpace(host) != "" {
				r.Out.Header.Set("X-Forwarded-Host", strings.TrimSpace(host))
			}
			if proto := r.In.Header.Get("X-Forwarded-Proto"); proto == "http" || proto == "https" {
				r.Out.Header.Set("X-Forwarded-Proto", proto)
			}
			r.Out.Header.Set("X-Forwarded-Prefix", extPrefix)

			// remote access basic auth or API key
			r.Out.Header.Del("Authorization")
			removeCookie(r.Out.Header, authCookieName)
		},
		ModifyResponse: func(res *http.Response) error {
			scopeSetCookies(res.Header)
			scopeLocation(res.Header, target.Host, res.Request.Host, res.Request.Header.Get("X-Forwarded-Host"))

			// would reach beyond the prefix: clear evcc's cookies and storage, let a service worker control
			// the UI, act on the whole host, prompt for credentials or open the evcc origin to other sites
			for _, key := range []string{"Clear-Site-Data", "Service-Worker-Allowed", "Strict-Transport-Security", "Alt-Svc", "WWW-Authenticate"} {
				res.Header.Del(key)
			}
			for key := range res.Header {
				if strings.HasPrefix(key, "Access-Control-") {
					res.Header.Del(key)
				}
			}

			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			// warnings would show up in the UI for every request while the service is down
			if r.Context().Err() == nil {
				log.DEBUG.Printf("%s: %v", extPrefix, err)
			}
			w.WriteHeader(http.StatusBadGateway)
		},
		Transport: &http.Transport{
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			MaxIdleConns:          10,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
		},
		ErrorLog: log.DEBUG,
	}

	handler := http.StripPrefix(extPrefix, proxy)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// cross-origin protection treats the handshake as a safe GET, so check like /ws does
		if r.Header.Get("Upgrade") != "" && !trustedOrigin(r) {
			log.WARN.Printf("%s %s: websocket origin not trusted (origin: %q, host: %q, forwarded host: %q)", r.Method, r.URL.Path, r.Header.Get("Origin"), r.Host, r.Header.Get("X-Forwarded-Host"))
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}

		handler.ServeHTTP(w, r)
	})
}

// extRedirectHandler adds the trailing slash. The relative location keeps working when evcc
// itself is served below a sub-path.
func extRedirectHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loc := path.Base(extPrefix) + "/"
		if r.URL.RawQuery != "" {
			loc += "?" + r.URL.RawQuery
		}
		w.Header().Set("Location", loc)
		w.WriteHeader(http.StatusMovedPermanently)
	})
}

// scopeLocation moves redirects to the service's own paths below the prefix. Absolute redirects
// count as the service's own if they use one of its hosts: the target, the browser's or a
// forwarded host. Locations already below the prefix come from services that honour
// X-Forwarded-Prefix and stay unchanged.
func scopeLocation(h http.Header, hosts ...string) {
	loc, err := url.Parse(h.Get("Location"))
	if err != nil || loc.Opaque != "" {
		return
	}

	if loc.Host != "" {
		// other sites stay untouched, the service itself is only reachable via the prefix
		if !slices.ContainsFunc(hosts, func(host string) bool {
			return host != "" && strings.EqualFold(loc.Host, host)
		}) {
			return
		}
		loc.Scheme, loc.Host, loc.User = "", "", nil
		loc.Path = "/" + strings.TrimPrefix(loc.Path, "/")
	} else if !strings.HasPrefix(loc.Path, "/") {
		return
	}

	if loc.Path != extPrefix && !strings.HasPrefix(loc.Path, extPrefix+"/") {
		loc.Path = extPrefix + loc.Path
		if loc.RawPath != "" {
			loc.RawPath = extPrefix + loc.RawPath
		}
	}

	h.Set("Location", loc.String())
}

// removeCookie removes a single cookie from the request's Cookie headers
func removeCookie(h http.Header, name string) {
	values := h.Values("Cookie")
	h.Del("Cookie")

	for _, line := range values {
		var keep []string
		for part := range strings.SplitSeq(line, ";") {
			part = strings.TrimSpace(part)
			if n, _, _ := strings.Cut(part, "="); part != "" && n != name {
				keep = append(keep, part)
			}
		}

		if len(keep) > 0 {
			h.Add("Cookie", strings.Join(keep, "; "))
		}
	}
}

// scopeSetCookies drops cookies that could replace evcc's session cookie and keeps all others
// host-only and below the prefix. Lines are edited as text, browsers accept more than Go's parser.
func scopeSetCookies(h http.Header) {
	values := h.Values("Set-Cookie")
	h.Del("Set-Cookie")

	for _, line := range values {
		pair, attrs, _ := strings.Cut(line, ";")

		// browsers send nameless cookies as their bare value, which could read as auth=...
		name, _, ok := strings.Cut(pair, "=")
		if name = textproto.TrimString(name); !ok || name == "" || name == authCookieName {
			continue
		}

		res := []string{pair}
		var cookiePath string
		for attr := range strings.SplitSeq(attrs, ";") {
			key, val, _ := strings.Cut(attr, "=")
			switch key = textproto.TrimString(key); {
			case strings.EqualFold(key, "path"):
				// the last one wins
				cookiePath = textproto.TrimString(val)
			case strings.EqualFold(key, "domain"):
				// host-only, like evcc's own cookie
			case textproto.TrimString(attr) != "":
				res = append(res, attr)
			}
		}

		// without a valid path, browsers use the request's directory, which is below the prefix
		if strings.HasPrefix(cookiePath, "/") {
			if cookiePath != extPrefix && !strings.HasPrefix(cookiePath, extPrefix+"/") {
				cookiePath = extPrefix + cookiePath
			}
			res = append(res, " Path="+cookiePath)
		}

		h.Add("Set-Cookie", strings.Join(res, ";"))
	}
}
