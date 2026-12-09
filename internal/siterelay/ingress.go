package siterelay

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"time"
)

// IngressConfig is the home's door for one service.
type IngressConfig struct {
	Service  int    // the home service's port; also what a request must have been signed for
	Backend  string // host:port of the service, on the home's loopback
	Registry Registry
	Now      func() time.Time
	Skew     time.Duration
	// BindIP is the source address of the connection to the service: the
	// home's tunnel address. nil dials from the kernel's choice, which for
	// 127.0.0.1 is loopback itself: only tests may leave it nil.
	BindIP net.IP
	// Allow decides which routes are relayed. nil is Allowed, the table of
	// routes.go, and every binary leaves it nil: a test of the wire format
	// (the signed target is the forwarded target, whatever its shape) sets it
	// to admit any route, so it need not name a real one.
	Allow func(service int, method, requestURI string) bool
	// Nonces is the replay memory. nil gives each verified site its own
	// (DefaultNonceCap, a share of DefaultGuestNonceCap per guest, kept 2*Skew from local receipt).
	Nonces *NonceCache
	// stats is a test hook: nil counts into the handler's own, which logs.
	stats *ingressStats
}

// ValidateIngressBind admits only an address inside the tunnel's subnet: a
// misconfiguration cannot make the ingress listen on a LAN or public address.
// The subnet must be a private /30 to /16 block, not a range that pins
// nothing.
func ValidateIngressBind(bind, subnet string) error {
	ip := net.ParseIP(bind)
	_, n, err := net.ParseCIDR(subnet)
	if err != nil || ip == nil || ip.To4() == nil {
		return fmt.Errorf("siterelay: ingress address %q or tunnel subnet %q is not valid", bind, subnet)
	}
	if ones, _ := n.Mask.Size(); ones < 16 || !n.IP.IsPrivate() {
		return fmt.Errorf("siterelay: tunnel subnet %q must be a private block of /16 or smaller", subnet)
	}
	if !n.Contains(ip) || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
		return fmt.Errorf("siterelay: ingress address %q is not a tunnel address inside %s", bind, subnet)
	}
	return nil
}

// NewIngressHandler returns the door for one service.
func NewIngressHandler(cfg IngressConfig) (http.Handler, error) {
	if cfg.Backend == "" || cfg.Registry == nil || cfg.Service == 0 {
		return nil, errors.New("siterelay: ingress needs a service, a backend and a registry")
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	skew := cfg.Skew
	if skew <= 0 {
		skew = DefaultSkew
	}
	d := &net.Dialer{Timeout: 5 * time.Second}
	if cfg.BindIP != nil {
		d.LocalAddr = &net.TCPAddr{IP: cfg.BindIP}
	}
	tr := &http.Transport{DialContext: d.DialContext, DisableCompression: true, MaxIdleConnsPerHost: 16, IdleConnTimeout: 60 * time.Second}
	allow := cfg.Allow
	if allow == nil {
		allow = Allowed
	}
	perSite := &siteNonces{window: 2 * skew}
	stats := cfg.stats
	if stats == nil {
		stats = newIngressStats(cfg.Service, log.Printf)
	}
	proxy := &httputil.ReverseProxy{
		Transport:     tr,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			v := pr.In.Context().Value(verifiedKey{}).(Verified)
			// Forward exactly the target that was signed.
			t, _ := url.ParseRequestURI(pr.In.RequestURI)
			pr.Out.URL = &url.URL{Scheme: "http", Host: cfg.Backend, Path: t.Path, RawPath: t.RawPath, RawQuery: t.RawQuery, ForceQuery: t.ForceQuery}
			// Host is the service's own address, never the guest's.
			pr.Out.Host = cfg.Backend
			StripRelayHeaders(pr.Out.Header)
			pr.Out.Header.Set(HeaderRelayedSite, v.Site)
			pr.Out.Header.Set(HeaderRelayedGuest, v.Site+"/"+v.Guest)
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log.Printf("siterelay: ingress %d: service unreachable: %v", cfg.Service, err)
			writeError(w, http.StatusBadGateway, "service_unreachable", fmt.Sprintf("home service %d did not answer", cfg.Service), true)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refuseUnrelayed(w, r) {
			return
		}
		if _, perr := url.ParseRequestURI(r.RequestURI); perr != nil {
			writeError(w, http.StatusBadRequest, "bad_target", "the request target is not valid", false)
			return
		}
		v, err := VerifyHeaders(r, cfg.Service, now(), skew)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "relay_unsigned", "the relayed call is not signed by a site: "+err.Error(), false)
			return
		}
		// The guest the memory and the counters key on: one spelling per
		// address. The forwarded header keeps what the relay attested.
		guest, ok := canonicalGuest(v.Guest)
		if !ok {
			writeError(w, http.StatusUnauthorized, "relay_unsigned", "the relayed call names no guest address", false)
			return
		}
		site, err := cfg.Registry.Lookup(r.Context(), v.Site)
		switch {
		case errors.Is(err, ErrUnknownSite):
			log.Printf("siterelay: ingress %d: refused unknown site %q", cfg.Service, v.Site)
			writeError(w, http.StatusForbidden, "site_unknown", "no such site", false)
			return
		case err != nil:
			log.Printf("siterelay: ingress %d: site registry unavailable: %v", cfg.Service, err)
			writeError(w, http.StatusServiceUnavailable, "registry_unavailable", "the site registry could not be read; refusing", true)
			return
		}
		if site.KeyID == "" || site.KeyID != v.KeyID {
			log.Printf("siterelay: ingress %d: refused site %q: key %s is not the enrolled key", cfg.Service, v.Site, v.KeyID)
			writeError(w, http.StatusForbidden, "site_key_mismatch", "the signing key is not the site's enrolled key", false)
			return
		}
		if site.State != "active" {
			log.Printf("siterelay: ingress %d: refused site %q: state %q", cfg.Service, v.Site, site.State)
			writeError(w, http.StatusForbidden, "site_not_active", fmt.Sprintf("site %s is not active (state %q)", v.Site, site.State), false)
			return
		}
		if !allow(cfg.Service, r.Method, r.RequestURI) {
			closed := ClosedRoutePattern(cfg.Service, r.Method, r.RequestURI)
			if closed == "" {
				closed = "(not relayed)"
			}
			stats.record(v.Site, guest, closed, false, 0, 0, now())
			code, msg := RefusalFor(cfg.Service, r.Method, r.RequestURI)
			writeError(w, http.StatusForbidden, code, msg, false)
			return
		}
		// The site, its key and its state have passed: only now does the
		// request cost replay memory, and only its own site's.
		cache := cfg.Nonces
		if cache == nil {
			var ok bool
			if cache, ok = perSite.forSite(v.Site); !ok {
				writeError(w, http.StatusServiceUnavailable, "relay_busy", "too many sites hold replay memory; retry", true)
				return
			}
		}
		route := RoutePattern(cfg.Service, r.Method, r.RequestURI)
		if route == "" {
			route = "(other)" // a test's Allow admitted a route the table does not name
		}
		at := now()
		live, err := cache.AddForLive(guest, v.Nonce, at)
		stats.record(v.Site, guest, route, err == nil, live, cache.cap, at)
		switch {
		case errors.Is(err, ErrNonceReplay):
			writeError(w, http.StatusUnauthorized, "relay_replay", "the relayed call was already seen", false)
			return
		case errors.Is(err, ErrNonceGuestFull):
			log.Printf("siterelay: ingress %d: guest %q of site %q has filled its replay memory share (%d of %d live nonces for the site); refusing that guest only", cfg.Service, guest, v.Site, live, cache.cap)
			writeError(w, http.StatusServiceUnavailable, "relay_busy", "this computer has used its share of replay memory for the window; retry", true)
			return
		case errors.Is(err, ErrNonceGuestsFull):
			log.Printf("siterelay: ingress %d: site %q already has %d guests holding replay memory, the size of a host's address pool; refusing guest %q", cfg.Service, v.Site, maxNonceGuests, guest)
			writeError(w, http.StatusServiceUnavailable, "relay_busy", "too many computers of this site hold replay memory; retry", true)
			return
		case errors.Is(err, ErrNonceCacheFull):
			log.Printf("siterelay: ingress %d: site %q has filled its replay memory (every guest's share together); refusing guest %q", cfg.Service, v.Site, guest)
			writeError(w, http.StatusServiceUnavailable, "relay_busy", "this site has used its share of replay memory for the window; retry", true)
			return
		}
		proxy.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), verifiedKey{}, v)))
	}), nil
}

type verifiedKey struct{}

// IngressAll is home's whole door.
type IngressAll struct {
	BindIP   string // the home's tunnel address
	Subnet   string // the tunnel's subnet; BindIP must be inside it (ValidateIngressBind)
	Backend  string // host of the services, normally 127.0.0.1
	Registry Registry
}

// Serve listens at IngressPort(p) on BindIP for every service port and
// forwards until ctx ends.
func (a IngressAll) Serve(ctx context.Context) error {
	if err := ValidateIngressBind(a.BindIP, a.Subnet); err != nil {
		return err
	}
	ip := net.ParseIP(a.BindIP)
	var servers []*http.Server
	errc := make(chan error, len(Ports))
	for _, p := range Ports {
		h, err := NewIngressHandler(IngressConfig{
			Service: p, Backend: net.JoinHostPort(a.Backend, strconv.Itoa(p)),
			Registry: a.Registry, BindIP: ip,
		})
		if err != nil {
			return err
		}
		ln, err := net.Listen("tcp4", net.JoinHostPort(a.BindIP, strconv.Itoa(IngressPort(p))))
		if err != nil {
			for _, s := range servers {
				_ = s.Close()
			}
			return fmt.Errorf("siterelay: listen %s:%d: %w", a.BindIP, IngressPort(p), err)
		}
		srv := &http.Server{Handler: h, ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second, MaxHeaderBytes: 64 << 10}
		servers = append(servers, srv)
		go func() { errc <- srv.Serve(ln) }()
	}
	log.Printf("siterelay: ingress for %v on %s (+%d)", Ports, a.BindIP, IngressPortOffset)
	select {
	case <-ctx.Done():
	case err := <-errc:
		for _, s := range servers {
			_ = s.Close()
		}
		return err
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, s := range servers {
		_ = s.Shutdown(sctx)
	}
	return nil
}
