package siterelay

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"time"
)

// DefaultDialTimeout bounds how long a relay waits for the tunnel before it
// answers 502. The tunnel is one hop at 0.3 ms; anything slower is down.
const DefaultDialTimeout = 3 * time.Second

// RelayConfig is one relayed service on a site.
type RelayConfig struct {
	Service     int    // the home service port the guest named (8084)
	HomeAddr    string // the ingress for that service, host:port over the tunnel
	Signer      Signer
	DialTimeout time.Duration
	// Dial replaces the network dial (tests).
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

func writeError(w http.ResponseWriter, status int, code, msg string, retry bool) {
	w.Header().Set("Content-Type", "application/json")
	if retry {
		w.Header().Set("Retry-After", "2")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg, "code": code})
}

// NewRelayHandler returns the handler for one guest-facing port.
func NewRelayHandler(cfg RelayConfig) (http.Handler, error) {
	if cfg.HomeAddr == "" || cfg.Signer.SiteID == "" || cfg.Signer.Key == nil || cfg.Service == 0 {
		return nil, fmt.Errorf("siterelay: relay for %d needs a home address, a site id and a key", cfg.Service)
	}
	timeout := cfg.DialTimeout
	if timeout <= 0 {
		timeout = DefaultDialTimeout
	}
	dial := cfg.Dial
	if dial == nil {
		d := &net.Dialer{}
		dial = d.DialContext
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			return dial(ctx, network, addr)
		},
		DisableCompression:  true,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     60 * time.Second,
		// No response timeout: inference answers run for minutes.
	}
	target := &url.URL{Scheme: "http", Host: cfg.HomeAddr}
	return &httputil.ReverseProxy{
		Transport:     tr,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = target.Scheme
			pr.Out.URL.Host = target.Host
			pr.Out.Host = pr.In.Host
			guest, _, err := net.SplitHostPort(pr.In.RemoteAddr)
			if err != nil {
				guest = pr.In.RemoteAddr
			}
			// Out carries a copy of In's headers: the guest's relay headers
			// and forwarding chain are dropped, then ours are set.
			cfg.Signer.Sign(pr.Out, cfg.Service, guest)
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log.Printf("siterelay: relay %d: home unreachable through the tunnel: %v", cfg.Service, err)
			writeError(w, http.StatusBadGateway, "home_unreachable",
				fmt.Sprintf("the home is not reachable through the tunnel (service %d): %v", cfg.Service, err), true)
		},
	}, nil
}

// ValidateListenIP admits only the IPv4 loopback literal 127.0.0.1: the
// address the host's NAT sends a guest's tap-host-address call to. Never a
// wildcard, a name, a public address or the tunnel's.
func ValidateListenIP(s string) error {
	if s != "127.0.0.1" {
		return fmt.Errorf("siterelay: relay listen address %q: only 127.0.0.1 is allowed", s)
	}
	return nil
}

// RelayAll is every relayed port of a site.
type RelayAll struct {
	ListenIP string // must pass ValidateListenIP
	HomeIP   string // home's tunnel address
	Signer   Signer
	Timeout  time.Duration
}

// Serve listens at each of Ports on ListenIP and relays until ctx ends. It
// fails at once if any port cannot be bound (the unit then restarts and the
// journal says which port is taken).
func (a RelayAll) Serve(ctx context.Context) error {
	if err := ValidateListenIP(a.ListenIP); err != nil {
		return err
	}
	if net.ParseIP(a.HomeIP) == nil {
		return fmt.Errorf("siterelay: home tunnel address %q is not an IP", a.HomeIP)
	}
	var servers []*http.Server
	errc := make(chan error, len(Ports))
	for _, p := range Ports {
		h, err := NewRelayHandler(RelayConfig{
			Service:     p,
			HomeAddr:    net.JoinHostPort(a.HomeIP, strconv.Itoa(IngressPort(p))),
			Signer:      a.Signer,
			DialTimeout: a.Timeout,
		})
		if err != nil {
			return err
		}
		ln, err := net.Listen("tcp4", net.JoinHostPort(a.ListenIP, strconv.Itoa(p)))
		if err != nil {
			for _, s := range servers {
				_ = s.Close()
			}
			return fmt.Errorf("siterelay: listen %s:%d: %w", a.ListenIP, p, err)
		}
		srv := &http.Server{Handler: h, ReadHeaderTimeout: 30 * time.Second}
		servers = append(servers, srv)
		go func() { errc <- srv.Serve(ln) }()
	}
	log.Printf("siterelay: relaying %v from %s to home over the tunnel as %s", Ports, a.ListenIP, a.Signer.SiteID)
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
