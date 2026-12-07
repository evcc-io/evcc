package server

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/textproto"
	"net/url"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/evcc-io/evcc/util"
)

// extPrefix is the fixed path the custom extension service is served under
const extPrefix = "/ext/custom"

// parseExtURL accepts only plain http to a loopback IP literal, so the target is
// always a service on the same device
func parseExtURL(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil {
		return nil, err
	}

	if u.Scheme != "http" {
		return nil, errors.New("scheme must be http")
	}

	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" {
		return nil, errors.New("must not contain credentials, path, query or fragment")
	}

	if addr, err := netip.ParseAddr(u.Hostname()); err != nil || !addr.IsLoopback() || addr.Zone() != "" {
		return nil, errors.New("host must be a loopback IP address")
	}

	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return nil, errors.New("invalid port")
		}
	}

	return &url.URL{Scheme: u.Scheme, Host: u.Host}, nil
}

// loopbackOnly refuses connections to anything but loopback addresses
func loopbackOnly(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}

	if addr, err := netip.ParseAddr(host); err != nil || !addr.IsLoopback() {
		return fmt.Errorf("not a loopback address: %s", address)
	}

	return nil
}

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
			scopeLocation(res.Header, target)

			// would reach beyond the prefix: clear evcc's cookies and storage, let a service worker control
			// the UI, or open the evcc origin to other sites
			res.Header.Del("Clear-Site-Data")
			res.Header.Del("Service-Worker-Allowed")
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
				Control:   loopbackOnly,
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

// scopeLocation moves redirects to the service's own paths below the prefix. Locations already
// below the prefix come from services that honour X-Forwarded-Prefix and stay unchanged.
func scopeLocation(h http.Header, target *url.URL) {
	loc, err := url.Parse(h.Get("Location"))
	if err != nil || loc.Opaque != "" {
		return
	}

	if loc.Host != "" {
		// other sites stay untouched, the service itself is only reachable via the prefix
		if !strings.EqualFold(loc.Host, target.Host) {
			return
		}
		loc.Scheme, loc.Host = "", ""
		loc.Path = "/" + strings.TrimPrefix(loc.Path, "/")
	} else if !strings.HasPrefix(loc.Path, "/") {
		return
	}

	if loc.Path != extPrefix && !strings.HasPrefix(loc.Path, extPrefix+"/") {
		loc.Path = extPrefix + loc.Path
		loc.RawPath = ""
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
