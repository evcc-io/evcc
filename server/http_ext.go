package server

import (
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/evcc-io/evcc/util"
)

// extPrefix is the fixed path the custom extension service is served under
const extPrefix = "/ext"

// extHandler proxies the prefix to the target. The service is trusted code on 127.0.0.1 that
// shares evcc's origin, its cookies and headers pass unchanged except for redirects.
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
			proto, _, _ := strings.Cut(r.In.Header.Get("X-Forwarded-Proto"), ",")
			if proto = strings.ToLower(strings.TrimSpace(proto)); proto == "http" || proto == "https" {
				r.Out.Header.Set("X-Forwarded-Proto", proto)
			}
			r.Out.Header.Set("X-Forwarded-Prefix", extPrefix)

			// via remote access it carries the per-device basic auth credentials
			r.Out.Header.Del("Authorization")
		},
		ModifyResponse: func(res *http.Response) error {
			scopeLocation(res.Header, target.Host, res.Request.Host, res.Request.Header.Get("X-Forwarded-Host"))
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

		// uploads and streams outlast the server's read and write timeouts
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Time{})
		_ = rc.SetWriteDeadline(time.Time{})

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
	} else if loc.Scheme != "" || !strings.HasPrefix(loc.Path, "/") {
		// app links like vendorapp:///done have a scheme but no host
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
