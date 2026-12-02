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
	"sync"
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
}

type nonceCache struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

// firstSeen records nonce at t and reports whether it is new; entries older
// than ttl are dropped as the cache grows.
func (c *nonceCache) firstSeen(nonce string, t time.Time, ttl time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen == nil {
		c.seen = map[string]time.Time{}
	}
	if len(c.seen) > 4096 {
		for k, at := range c.seen {
			if t.Sub(at) > ttl || at.Sub(t) > ttl {
				delete(c.seen, k)
			}
		}
	}
	if at, ok := c.seen[nonce]; ok && (t.Sub(at) <= ttl && at.Sub(t) <= ttl) {
		return false
	}
	c.seen[nonce] = t
	return true
}

// ValidateIngressBind admits only an address that can be the home's tunnel
// side: an IPv4 literal that is not loopback, unspecified or multicast.
func ValidateIngressBind(s string) error {
	ip := net.ParseIP(s)
	if ip == nil || ip.To4() == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return fmt.Errorf("siterelay: ingress address %q must be the home's tunnel address (not loopback, not a wildcard)", s)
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
	var nonces nonceCache
	proxy := &httputil.ReverseProxy{
		Transport:     tr,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			v := pr.In.Context().Value(verifiedKey{}).(Verified)
			pr.Out.URL = &url.URL{Scheme: "http", Host: cfg.Backend, Path: pr.In.URL.Path, RawPath: pr.In.URL.RawPath, RawQuery: pr.In.URL.RawQuery}
			pr.Out.Host = pr.In.Host
			StripRelayHeaders(pr.Out.Header)
			pr.Out.Header.Set(HeaderRelayedSite, v.Site)
			pr.Out.Header.Set(HeaderRelayedGuest, v.Guest)
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log.Printf("siterelay: ingress %d: service unreachable: %v", cfg.Service, err)
			writeError(w, http.StatusBadGateway, "service_unreachable", fmt.Sprintf("home service %d did not answer", cfg.Service), true)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, err := VerifyHeaders(r, cfg.Service, now(), skew)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "relay_unsigned", "the relayed call is not signed by a site: "+err.Error(), false)
			return
		}
		if !nonces.firstSeen(v.Nonce, v.Time, skew) {
			writeError(w, http.StatusUnauthorized, "relay_replay", "the relayed call was already seen", false)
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
		proxy.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), verifiedKey{}, v)))
	}), nil
}

type verifiedKey struct{}

// IngressAll is home's whole door.
type IngressAll struct {
	BindIP   string // the home's tunnel address; ValidateIngressBind
	Backend  string // host of the services, normally 127.0.0.1
	Registry Registry
}

// Serve listens at IngressPort(p) on BindIP for every service port and
// forwards until ctx ends.
func (a IngressAll) Serve(ctx context.Context) error {
	if err := ValidateIngressBind(a.BindIP); err != nil {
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
		srv := &http.Server{Handler: h, ReadHeaderTimeout: 30 * time.Second}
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
