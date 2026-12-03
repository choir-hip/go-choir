package siterelay

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The failure list (station N2), each a test below:
//  1  a signed request verifies; a change to any signed field is refused
//  2  an unsigned relayed call is refused at home and never forwarded
//  3  a site that is not active is refused at home (every other state)
//  4  an unknown site, and a key that is not the enrolled one, are refused
//  5  a registry that cannot answer refuses (fail closed), never forwards
//  6  a stale, future or replayed request is refused
//  7  a request signed for one service is refused at another service's door
//  8  guest-supplied relay headers never reach a home service; the only
//     identity header a service sees is the one home set after verifying
//  9  the relay listens on a loopback literal only, never a wildcard, a
//     public or a tunnel address
// 10  the relay's five ports are the five the guest's kernel arguments name
// 11  tunnel down: a clear 502 within the dial bound, never a hang
// 12  a request through relay and ingress arrives intact (method, path,
//     query, body, Authorization) and attributable to the site, and the
//     guest's source address is carried signed
// 13  home reaches the service from the tunnel address, not from loopback
//     (loopback is a credential on Node B)

type fakeRegistry struct {
	mu    sync.Mutex
	sites map[string]Site
	err   error
	calls int
}

func (f *fakeRegistry) Lookup(_ context.Context, id string) (Site, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return Site{}, f.err
	}
	s, ok := f.sites[id]
	if !ok {
		return Site{}, ErrUnknownSite
	}
	return s, nil
}

type rig struct {
	pub     ed25519.PublicKey
	priv    ed25519.PrivateKey
	reg     *fakeRegistry
	backend *httptest.Server
	seen    chan *http.Request
	bodies  chan string
	now     time.Time
	ingress *httptest.Server
	clock   *time.Time
}

// newRigWithRoutes is newRig with the real route table at the door.
func newRigWithRoutes(t *testing.T) *rig { return newRigAllow(t, "active", nil) }

func newRig(t *testing.T, state string) *rig {
	return newRigAllow(t, state, func(int, string, string) bool { return true })
}

func newRigAllow(t *testing.T, state string, allow func(int, string, string) bool) *rig {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{pub: pub, priv: priv, seen: make(chan *http.Request, 8), bodies: make(chan string, 8)}
	r.reg = &fakeRegistry{sites: map[string]Site{"node-a": {ID: "node-a", KeyID: KeyID(pub), State: state}}}
	r.backend = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.seen <- req
		r.bodies <- string(b)
		w.Header().Set("X-Backend", "yes")
		fmt.Fprint(w, "ok")
	}))
	t.Cleanup(r.backend.Close)
	now := time.Unix(1_800_000_000, 0)
	r.clock = &now
	ing, err := NewIngressHandler(IngressConfig{
		Service:  8084,
		Backend:  strings.TrimPrefix(r.backend.URL, "http://"),
		Registry: r.reg,
		Now:      func() time.Time { return *r.clock },
		// The wire-format tests pass any route (newRig); routes_test.go
		// uses the real table (Allow nil).
		Allow: allow,
	})
	if err != nil {
		t.Fatal(err)
	}
	r.ingress = httptest.NewServer(ing)
	t.Cleanup(r.ingress.Close)
	return r
}

func (r *rig) signer() Signer {
	return Signer{SiteID: "node-a", Key: r.priv, Now: func() time.Time { return *r.clock }}
}

func (r *rig) relay(t *testing.T) *httptest.Server {
	t.Helper()
	h, err := NewRelayHandler(RelayConfig{
		Service:  8084,
		HomeAddr: strings.TrimPrefix(r.ingress.URL, "http://"),
		Signer:   r.signer(),
	})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

func get(t *testing.T, url string, hdr map[string]string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func (r *rig) neverForwarded(t *testing.T) {
	t.Helper()
	select {
	case <-r.seen:
		t.Fatal("the request reached the home service")
	default:
	}
}

// 1
func TestSignedRequestVerifiesAndEveryFieldIsBound(t *testing.T) {
	r := newRig(t, "active")
	s := r.signer()
	mk := func() *http.Request {
		req, _ := http.NewRequest("POST", "http://x/path?q=1", nil)
		req.RequestURI = "/path?q=1"
		s.Sign(req, 8084, "10.200.0.2")
		return req
	}
	if _, err := VerifyHeaders(mk(), 8084, *r.clock, time.Minute); err != nil {
		t.Fatalf("fresh signed request refused: %v", err)
	}
	for name, mutate := range map[string]func(*http.Request){
		"method":  func(q *http.Request) { q.Method = "GET" },
		"target":  func(q *http.Request) { q.RequestURI = "/other?q=1" },
		"query":   func(q *http.Request) { q.RequestURI = "/path?q=2" },
		"site":    func(q *http.Request) { q.Header.Set(HeaderSite, "node-b") },
		"guest":   func(q *http.Request) { q.Header.Set(HeaderGuest, "10.200.0.6") },
		"nonce":   func(q *http.Request) { q.Header.Set(HeaderNonce, "AAAAAAAAAAAAAAAAAAAAAA") },
		"time":    func(q *http.Request) { q.Header.Set(HeaderTime, "1800000001") },
		"service": nil,
	} {
		req := mk()
		svc := 8084
		if name == "service" {
			svc = 8083
		} else {
			mutate(req)
		}
		if _, err := VerifyHeaders(req, svc, *r.clock, time.Minute); err == nil {
			t.Errorf("a changed %s was accepted", name)
		}
	}
}

// 2
func TestUnsignedRelayedCallIsRefusedAndNotForwarded(t *testing.T) {
	r := newRig(t, "active")
	resp, body := get(t, r.ingress.URL+"/health", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401; body %s", resp.StatusCode, body)
	}
	r.neverForwarded(t)
	// A site header with no signature is no better.
	resp, _ = get(t, r.ingress.URL+"/health", map[string]string{HeaderSite: "node-a"})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("site header alone: status = %d", resp.StatusCode)
	}
	r.neverForwarded(t)
}

// 3
func TestSiteThatIsNotActiveIsRefusedAtHome(t *testing.T) {
	for _, state := range []string{"joining", "draining", "unreachable", "lost", "retired", ""} {
		r := newRig(t, state)
		relay := r.relay(t)
		resp, body := get(t, relay.URL+"/health", nil)
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("state %q: status = %d, want 403; body %s", state, resp.StatusCode, body)
		}
		if !strings.Contains(body, "not active") {
			t.Errorf("state %q: the refusal does not say the site is not active: %s", state, body)
		}
		r.neverForwarded(t)
	}
	// The same site, once active, is served.
	r := newRig(t, "active")
	resp, _ := get(t, r.relay(t).URL+"/health", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("active site: status %d", resp.StatusCode)
	}
}

// 4
func TestUnknownSiteAndWrongKeyAreRefused(t *testing.T) {
	r := newRig(t, "active")
	delete(r.reg.sites, "node-a")
	resp, _ := get(t, r.relay(t).URL+"/health", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unknown site: status = %d", resp.StatusCode)
	}
	r.neverForwarded(t)

	// Enrolled with another key: a valid signature by a key that is not the
	// site's enrolled key (any process on the site could mint one).
	r = newRig(t, "active")
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	r.reg.sites["node-a"] = Site{ID: "node-a", KeyID: KeyID(otherPub), State: "active"}
	resp, body := get(t, r.relay(t).URL+"/health", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong key: status = %d; %s", resp.StatusCode, body)
	}
	r.neverForwarded(t)

	// An enrolled site with no key on record admits nobody.
	r = newRig(t, "active")
	r.reg.sites["node-a"] = Site{ID: "node-a", KeyID: "", State: "active"}
	resp, _ = get(t, r.relay(t).URL+"/health", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("no key on record: status = %d", resp.StatusCode)
	}
	r.neverForwarded(t)
}

// 5
func TestRegistryFailureRefusesAndNeverForwards(t *testing.T) {
	r := newRig(t, "active")
	r.reg.err = errors.New("database down")
	resp, body := get(t, r.relay(t).URL+"/health", nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; %s", resp.StatusCode, body)
	}
	r.neverForwarded(t)
}

// 6
func TestStaleFutureAndReplayedRequestsAreRefused(t *testing.T) {
	r := newRig(t, "active")
	s := r.signer()
	signed := func() http.Header {
		req, _ := http.NewRequest("GET", r.ingress.URL+"/health", nil)
		req.RequestURI = "/health"
		s.Sign(req, 8084, "10.200.0.2")
		return req.Header
	}
	do := func(h http.Header) int {
		req, _ := http.NewRequest("GET", r.ingress.URL+"/health", nil)
		req.Header = h
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	h := signed()
	if c := do(h); c != 200 {
		t.Fatalf("fresh: %d", c)
	}
	if c := do(h); c != http.StatusUnauthorized {
		t.Errorf("replay: %d, want 401", c)
	}
	old := signed()
	*r.clock = r.clock.Add(2 * time.Minute)
	if c := do(old); c != http.StatusUnauthorized {
		t.Errorf("stale: %d, want 401", c)
	}
	*r.clock = r.clock.Add(-4 * time.Minute)
	if c := do(signed()); c != 200 {
		// signed at the (earlier) clock: fine
		t.Fatalf("re-signed at the present: %d", c)
	}
	future := signed()
	*r.clock = r.clock.Add(-5 * time.Minute)
	if c := do(future); c != http.StatusUnauthorized {
		t.Errorf("future: %d, want 401", c)
	}
}

// 7
func TestRequestSignedForOneServiceIsRefusedAtAnother(t *testing.T) {
	r := newRig(t, "active") // the ingress serves 8084
	s := r.signer()
	req, _ := http.NewRequest("GET", r.ingress.URL+"/health", nil)
	req.RequestURI = "/health"
	s.Sign(req, 8083, "10.200.0.2") // signed for vmctl's door
	req.RequestURI = ""
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	r.neverForwarded(t)
}

// 8
func TestGuestSuppliedRelayHeadersNeverReachAHomeService(t *testing.T) {
	r := newRig(t, "active")
	relay := r.relay(t)
	guest := map[string]string{
		HeaderSite:             "node-b",
		HeaderSignature:        "forged",
		HeaderGuest:            "10.200.0.99",
		"X-Choir-Relayed-Site": "node-b",
		"X-Choir-Relay-Extra":  "x",
		"X-Forwarded-For":      "10.200.0.99",
		"X-Internal-Caller":    "true", // passed through unchanged: home's own gates decide on the source address, never on this
		"Authorization":        "Bearer abc",
	}
	resp, body := get(t, relay.URL+"/health", guest)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	got := <-r.seen
	for k := range got.Header {
		if strings.HasPrefix(http.CanonicalHeaderKey(k), "X-Choir-Relay") && http.CanonicalHeaderKey(k) != "X-Choir-Relayed-Site" && http.CanonicalHeaderKey(k) != "X-Choir-Relayed-Guest" {
			t.Errorf("home service saw relay header %s", k)
		}
	}
	if v := got.Header.Get("X-Choir-Relayed-Site"); v != "node-a" {
		t.Errorf("X-Choir-Relayed-Site = %q, want the verified site node-a (never the guest's)", v)
	}
	if v := got.Header.Get("X-Choir-Relayed-Guest"); v != "node-a/127.0.0.1" {
		t.Errorf("X-Choir-Relayed-Guest = %q, want the address the relay saw (never the guest's claim)", v)
	}
	if got.Header.Get("X-Forwarded-For") != "" {
		t.Errorf("X-Forwarded-For reached the service: %q", got.Header.Get("X-Forwarded-For"))
	}
	if got.Header.Get("Authorization") != "Bearer abc" {
		t.Errorf("the guest's own credential was altered")
	}
	// Straight to the ingress with a guest-forged "relayed" header and no
	// signature: refused, nothing forwarded.
	resp, _ = get(t, r.ingress.URL+"/health", map[string]string{"X-Choir-Relayed-Site": "node-a"})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("forged relayed header at the ingress: %d", resp.StatusCode)
	}
}

// 9
func TestRelayListensOnLoopbackLiteralOnly(t *testing.T) {
	for _, bad := range []string{"", "0.0.0.0", "::", "[::]", "10.66.0.2", "192.0.2.1", "localhost", "127.0.0.1/8", "8.8.8.8", "::1x"} {
		if err := ValidateListenIP(bad); err == nil {
			t.Errorf("ValidateListenIP(%q) accepted", bad)
		}
	}
	for _, ok := range []string{"127.0.0.1"} {
		if err := ValidateListenIP(ok); err != nil {
			t.Errorf("ValidateListenIP(%q): %v", ok, err)
		}
	}
}

// 10
func TestPortsAreTheFiveTheKernelArgumentsName(t *testing.T) {
	src, err := os.ReadFile("../vmmanager/manager.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`choir\.(?:gateway|vmctl|maild|platform|proxy)_url=http://%s:(\d+)`)
	set := map[int]bool{}
	for _, m := range re.FindAllSubmatch(src, -1) {
		n, _ := strconv.Atoi(string(m[1]))
		set[n] = true
	}
	var want []int
	for p := range set {
		want = append(want, p)
	}
	sort.Ints(want)
	got := append([]int(nil), Ports...)
	sort.Ints(got)
	if fmt.Sprint(got) != fmt.Sprint(want) || len(want) != 5 {
		t.Fatalf("Ports = %v, the kernel arguments name %v", got, want)
	}
	for _, p := range Ports {
		if IngressPort(p) <= 10000 || IngressPort(p) > 65535 {
			t.Errorf("ingress port for %d = %d", p, IngressPort(p))
		}
		if set[IngressPort(p)] {
			t.Errorf("ingress port %d collides with a guest-facing port", IngressPort(p))
		}
	}
}

// 11
func TestTunnelDownFailsFastWithAClearError(t *testing.T) {
	r := newRig(t, "active")
	for name, cfg := range map[string]RelayConfig{
		// Nothing listens: the dial is refused at once.
		"refused": {HomeAddr: "127.0.0.1:1"},
		// The tunnel blackholes packets: the dial never completes, and
		// only the bound ends it.
		"blackhole": {HomeAddr: "10.66.0.1:18084", Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}},
	} {
		cfg.Service = 8084
		cfg.Signer = r.signer()
		cfg.DialTimeout = 200 * time.Millisecond
		h, err := NewRelayHandler(cfg)
		if err != nil {
			t.Fatal(err)
		}
		s := httptest.NewServer(h)
		start := time.Now()
		resp, body := get(t, s.URL+"/health", nil)
		s.Close()
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%s: took %v", name, d)
		}
		if resp.StatusCode != http.StatusBadGateway {
			t.Errorf("%s: status = %d, want 502", name, resp.StatusCode)
		}
		var e struct{ Error, Code string }
		if err := json.Unmarshal([]byte(body), &e); err != nil || e.Code != "home_unreachable" || !strings.Contains(e.Error, "tunnel") {
			t.Errorf("%s: the error does not name the tunnel: %q", name, body)
		}
		if resp.Header.Get("Retry-After") == "" {
			t.Errorf("%s: no Retry-After", name)
		}
	}
}

// 12
func TestRequestArrivesIntactAndAttributableToTheSite(t *testing.T) {
	r := newRig(t, "active")
	relay := r.relay(t)
	req, _ := http.NewRequest("POST", relay.URL+"/provider/v1/inference?a=b&c=d", strings.NewReader(`{"x":1}`))
	req.Header.Set("Authorization", "Bearer tok")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(b) != "ok" || resp.Header.Get("X-Backend") != "yes" {
		t.Fatalf("response: %d %q %v", resp.StatusCode, b, resp.Header)
	}
	got := <-r.seen
	if got.Method != "POST" || got.URL.Path != "/provider/v1/inference" || got.URL.RawQuery != "a=b&c=d" {
		t.Errorf("request changed: %s %s", got.Method, got.URL)
	}
	if body := <-r.bodies; body != `{"x":1}` {
		t.Errorf("body = %q", body)
	}
	if got.Header.Get("Authorization") != "Bearer tok" || got.Header.Get("Content-Type") != "application/json" {
		t.Errorf("headers changed: %v", got.Header)
	}
	if got.Header.Get("X-Choir-Relayed-Site") != "node-a" {
		t.Errorf("not attributable: %v", got.Header)
	}
	if g := got.Header.Get("X-Choir-Relayed-Guest"); g != "node-a/127.0.0.1" {
		t.Errorf("guest source = %q (the test client is 127.0.0.1)", g)
	}
}

// 13
func TestHomeReachesTheServiceFromTheTunnelAddressNotLoopback(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("any 127/8 address is local only on Linux")
	}
	var remote string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		remote = req.RemoteAddr
	}))
	defer backend.Close()
	reg := &fakeRegistry{}
	ing, err := NewIngressHandler(IngressConfig{
		Service: 8084, Backend: strings.TrimPrefix(backend.URL, "http://"), Registry: reg,
		BindIP: net.ParseIP("127.0.0.2"),
		Allow:  func(int, string, string) bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	reg.sites = map[string]Site{"node-a": {ID: "node-a", KeyID: KeyID(pub), State: "active"}}
	srv := httptest.NewServer(ing)
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL+"/", nil)
	req.RequestURI = "/"
	Signer{SiteID: "node-a", Key: priv}.Sign(req, 8084, "10.200.0.2")
	req.RequestURI = ""
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	host, _, _ := net.SplitHostPort(remote)
	if host != "127.0.0.2" {
		t.Fatalf("service saw the caller as %q, want the bound tunnel-side address", host)
	}
}

// Keys: what openssl writes on the host is what the relay reads.
func TestKeyFilesRoundTripAndFingerprintIsStable(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(priv)
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	pder, _ := x509.MarshalPKIXPublicKey(pub)
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pder})
	got, err := ParsePrivateKeyPEM(privPEM)
	if err != nil || !got.Equal(priv) {
		t.Fatalf("private key: %v", err)
	}
	id, err := KeyIDFromPublicPEM(pubPEM)
	if err != nil || id != KeyID(pub) || !strings.HasPrefix(id, "ed25519:") || len(id) != len("ed25519:")+64 {
		t.Fatalf("key id %q: %v", id, err)
	}
	if _, err := ParsePrivateKeyPEM([]byte("not pem")); err == nil {
		t.Error("garbage accepted")
	}
}

// The registry cache: a state change reaches the door within the TTL, and a
// failure is never cached as an admission.
func TestCachedRegistryHonoursTheTTLAndNeverCachesFailure(t *testing.T) {
	inner := &fakeRegistry{sites: map[string]Site{"a": {ID: "a", KeyID: "k", State: "active"}}}
	now := time.Unix(100, 0)
	c := &CachedRegistry{Inner: inner, TTL: 5 * time.Second, Now: func() time.Time { return now }}
	for i := 0; i < 3; i++ {
		if s, err := c.Lookup(context.Background(), "a"); err != nil || s.State != "active" {
			t.Fatal(err)
		}
	}
	if inner.calls != 1 {
		t.Fatalf("calls = %d, want 1 inside the TTL", inner.calls)
	}
	inner.sites["a"] = Site{ID: "a", KeyID: "k", State: "draining"}
	now = now.Add(6 * time.Second)
	if s, _ := c.Lookup(context.Background(), "a"); s.State != "draining" {
		t.Fatalf("state after the TTL = %q", s.State)
	}
	inner.err = errors.New("down")
	now = now.Add(6 * time.Second)
	if _, err := c.Lookup(context.Background(), "a"); err == nil {
		t.Fatal("a stale admission was served while the registry was down")
	}
}
