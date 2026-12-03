package siterelay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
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
	// What one site's guests can cause here. Zero takes the default.
	MaxConcurrent int           // requests in flight on this port (DefaultMaxConcurrent)
	MaxPerGuest   int           // of those, one guest address may hold this many (DefaultMaxConcurrent/8, at least 1)
	MaxBody       int64         // request body bytes (DefaultMaxBody)
	BodyIdle      time.Duration // a body that sends nothing for this long is cut (DefaultBodyIdle)
	BodyTotal     time.Duration // and one that takes longer than this in all, however steadily (DefaultBodyTotal)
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

// Bounds on what a guest on a site can cause. A guest is a stranger: these
// are bounds on strangers, not on our own calls. The body bound is the
// gateway's own ceiling for a model body (576 MiB, internal/gateway) plus
// room; a stalled body is cut after BodyIdle without a byte.
const (
	DefaultMaxConcurrent = 256
	DefaultMaxBody       = 640 << 20
	DefaultBodyIdle      = 60 * time.Second
	DefaultBodyTotal     = 15 * time.Minute
)

// guestSlots bounds what one guest address can hold of a port's in-flight
// slots, so a guest cannot take all of them from its neighbours.
type guestSlots struct {
	mu    sync.Mutex
	total int
	per   int
	used  int
	m     map[string]int
}

func newGuestSlots(total, per int) *guestSlots {
	return &guestSlots{total: total, per: per, m: map[string]int{}}
}

// Acquire takes a slot for guest; release returns it.
func (g *guestSlots) Acquire(guest string) (func(), bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.used >= g.total || g.m[guest] >= g.per {
		return nil, false
	}
	g.used++
	g.m[guest]++
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.used--
		if g.m[guest]--; g.m[guest] <= 0 {
			delete(g.m, guest)
		}
	}, true
}

// Len is how many guests hold a slot.
func (g *guestSlots) Len() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.m)
}

type guestKey struct{}

// signingTransport signs a request at the last moment, so the signed target
// is exactly the one written to the wire (ReverseProxy drops query
// parameters that contain semicolons after Rewrite has run, as Go's own
// server does; such a parameter never reaches home).
type signingTransport struct {
	base    http.RoundTripper
	signer  Signer
	service int
}

func (t signingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	out := req.Clone(req.Context())
	out.RequestURI = ""
	guest, _ := req.Context().Value(guestKey{}).(string)
	t.signer.Sign(out, t.service, guest)
	return t.base.RoundTrip(out)
}

// idleBody resets the connection's read deadline before every read, so a
// body that stalls is cut after idle however large it is declared.
type idleBody struct {
	r     io.ReadCloser
	idle  time.Duration
	set   func(time.Time) error
	until time.Time // hard stop for the whole body; zero: none
}

func (b *idleBody) Read(p []byte) (int, error) {
	d := time.Now().Add(b.idle)
	if !b.until.IsZero() && b.until.Before(d) {
		d = b.until // one byte a minute still ends at the total deadline
	}
	_ = b.set(d)
	n, err := b.r.Read(p)
	if err == io.EOF {
		_ = b.set(time.Time{}) // the body is over: no deadline for the answer
	}
	// Any other error, a timeout included, leaves the deadline expired: the
	// server then gives up on the rest of a body that has stalled.
	return n, err
}

func (b *idleBody) Close() error { return b.r.Close() }

// refuseUnrelayed answers 405 or 501 for what the relay and ingress never
// carry: CONNECT and TRACE, any method the five services do not use, and any
// request that asks to upgrade the connection.
func refuseUnrelayed(w http.ResponseWriter, r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
	default:
		writeError(w, http.StatusMethodNotAllowed, "method_refused", "this method is not relayed to home", false)
		return true
	}
	if r.Header.Get("Upgrade") != "" {
		writeError(w, http.StatusNotImplemented, "upgrade_refused", "connection upgrades are not relayed to home", false)
		return true
	}
	for _, v := range r.Header.Values("Connection") {
		for _, tok := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(tok), "upgrade") {
				writeError(w, http.StatusNotImplemented, "upgrade_refused", "connection upgrades are not relayed to home", false)
				return true
			}
		}
	}
	return false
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
	// No connection is reused: http.Transport retries an idempotent request
	// itself only on a reused connection that turned out dead, and that retry
	// would resend the same signed request (the same nonce) and be refused as a
	// replay. With none reused there is no transparent retry: every attempt is
	// one fresh signature, and a guest's own retry is a new request. One
	// connection over a 0.3 ms tunnel is the price.
	base := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			return dial(ctx, network, addr)
		},
		DisableCompression: true,
		// No response timeout: inference answers run for minutes.
	}
	tr := signingTransport{base: base, signer: cfg.Signer, service: cfg.Service}
	target := &url.URL{Scheme: "http", Host: cfg.HomeAddr}
	maxConc, maxBody, bodyIdle := cfg.MaxConcurrent, cfg.MaxBody, cfg.BodyIdle
	if maxConc <= 0 {
		maxConc = DefaultMaxConcurrent
	}
	if maxBody <= 0 {
		maxBody = DefaultMaxBody
	}
	if bodyIdle <= 0 {
		bodyIdle = DefaultBodyIdle
	}
	maxGuest := cfg.MaxPerGuest
	if maxGuest <= 0 {
		maxGuest = maxConc / 8
	}
	if maxGuest < 1 {
		maxGuest = 1
	}
	bodyTotal := cfg.BodyTotal
	if bodyTotal <= 0 {
		bodyTotal = DefaultBodyTotal
	}
	slots := newGuestSlots(maxConc, maxGuest)
	proxy := &httputil.ReverseProxy{
		Transport:     tr,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = target.Scheme
			pr.Out.URL.Host = target.Host
			// Host at home is the ingress's own: a guest's Host is not carried.
			pr.Out.Host = target.Host
			guest, _, err := net.SplitHostPort(pr.In.RemoteAddr)
			if err != nil {
				guest = pr.In.RemoteAddr
			}
			// The request is signed in signingTransport, once its target is
			// final: ReverseProxy cleans the query after Rewrite.
			pr.Out = pr.Out.WithContext(context.WithValue(pr.Out.Context(), guestKey{}, guest))
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", fmt.Sprintf("the request body is over %d bytes", maxBody), false)
				return
			}
			log.Printf("siterelay: relay %d: home unreachable through the tunnel: %v", cfg.Service, err)
			writeError(w, http.StatusBadGateway, "home_unreachable",
				fmt.Sprintf("the home is not reachable through the tunnel (service %d): %v", cfg.Service, err), true)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refuseUnrelayed(w, r) {
			return
		}
		guest, _, gerr := net.SplitHostPort(r.RemoteAddr)
		if gerr != nil {
			guest = r.RemoteAddr
		}
		release, ok := slots.Acquire(guest)
		if !ok {
			writeError(w, http.StatusServiceUnavailable, "relay_busy", fmt.Sprintf("the relay for %d is serving its limit (%d calls, %d for one guest); retry", cfg.Service, maxConc, maxGuest), true)
			return
		}
		defer release()
		if r.ContentLength > maxBody {
			writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", fmt.Sprintf("the request body is over %d bytes", maxBody), false)
			return
		}
		if r.Body != nil && r.Body != http.NoBody {
			rc := http.NewResponseController(w)
			body := &idleBody{r: http.MaxBytesReader(w, r.Body, maxBody), idle: bodyIdle, set: rc.SetReadDeadline, until: time.Now().Add(bodyTotal)}
			r.Body = body
		}
		proxy.ServeHTTP(w, r)
	}), nil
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
		srv := &http.Server{Handler: h, ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second, MaxHeaderBytes: 64 << 10}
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
