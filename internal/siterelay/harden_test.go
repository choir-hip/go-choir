package siterelay

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/server"
)

// Review fixes (station N2, round 1). The failure list, each a test below:
//  H1  the replay cache has a hard cap and bounded work per insert, anchored
//      on LOCAL receipt time and kept for the whole acceptance window; at the
//      cap it refuses (503) rather than evict a live nonce
//  H2  a nonce is recorded only after the site, key and state checks pass
//  H3  Host at a home service is the service's own address, never the guest's
//  H4  CONNECT, TRACE and Upgrade are refused at both ends
//  H5  the ingress binds only inside the tunnel's subnet
//  H6  the guest address is namespaced by site; a non-address is refused
//  H7  the signed target is the forwarded target, for awkward targets
//  H8  vmctl's port is refused at the ingress but for GET /health (P2)
//  H9  the site relay bounds concurrency, body size and a stalled body
//  H10 the tunnel address is not a host-sourced caller to the home services
//  H11 the canonical form cannot be shifted between fields
//  H12 the body is not covered by the signature, and that is stated

func TestNonceCacheIsBoundedAndWorkPerInsertIsConstant(t *testing.T) {
	const capN = 1000
	c := NewNonceCache(capN, 2*time.Minute)
	now := time.Unix(1_800_000_000, 0)
	refused := 0
	for i := 0; i < 100_000; i++ {
		// 100k nonces inside one window, a few ms apart: nothing is expired.
		now = now.Add(time.Millisecond)
		if err := c.Add(fmt.Sprintf("n%d", i), now); err == ErrNonceCacheFull {
			refused++
		} else if err != nil {
			t.Fatal(err)
		}
		if c.Len() > capN {
			t.Fatalf("cache holds %d, cap %d", c.Len(), capN)
		}
	}
	if refused != 100_000-capN {
		t.Fatalf("refused %d, want %d (every insert past the cap, none evicted)", refused, 100_000-capN)
	}
	// Work per insert is constant: a whole run of 100k inserts is a few steps
	// each, not a scan of the map.
	if w := c.Work(); w > 4*100_000 {
		t.Fatalf("work = %d steps for 100k inserts: more than a constant per insert", w)
	}
	// The first nonces are still live: a replay of one is a replay, not "full".
	if err := c.Add("n0", now); err != ErrNonceReplay {
		t.Fatalf("replay of a live nonce at the cap: %v", err)
	}
}

func TestNonceCacheKeepsANonceForTheWholeWindowAtBothEdges(t *testing.T) {
	// Acceptance is skew either side of local time, so a nonce stamped at the
	// late edge of the window and one stamped at the early edge are both
	// replayable until 2*skew after the local receipt. The cache is keyed on
	// local receipt, so neither can evict the other.
	skew := time.Minute
	c := NewNonceCache(100, 2*skew)
	t0 := time.Unix(1_800_000_000, 0)
	if err := c.Add("early-stamped", t0); err != nil {
		t.Fatal(err)
	}
	if err := c.Add("late-stamped", t0.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	// Many inserts later, at the last instant of the window, both are held.
	for i := 0; i < 50; i++ {
		_ = c.Add(fmt.Sprintf("x%d", i), t0.Add(2*skew-time.Second))
	}
	for _, n := range []string{"early-stamped", "late-stamped"} {
		if err := c.Add(n, t0.Add(2*skew-time.Second)); err != ErrNonceReplay {
			t.Errorf("%s replay inside the window: %v", n, err)
		}
	}
	// Past the window they expire (and only then).
	if err := c.Add("early-stamped", t0.Add(2*skew+time.Second)); err != nil {
		t.Errorf("after the window: %v", err)
	}
}

func TestNonceIsRecordedOnlyAfterTheSiteChecksPass(t *testing.T) {
	r := newRig(t, "draining")
	cache := NewNonceCache(100, 2*DefaultSkew)
	ing, _ := NewIngressHandler(IngressConfig{Service: 8084, Backend: strings.TrimPrefix(r.backend.URL, "http://"), Registry: r.reg,
		Now: func() time.Time { return *r.clock }, Nonces: cache})
	srv := httptest.NewServer(ing)
	defer srv.Close()
	s := r.signer()
	for i := 0; i < 5; i++ {
		req, _ := http.NewRequest("GET", srv.URL+"/health", nil)
		req.RequestURI = "/health"
		s.Sign(req, 8084, "10.200.0.2")
		req.RequestURI = ""
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("status %d", resp.StatusCode)
		}
	}
	if cache.Len() != 0 {
		t.Fatalf("a refused site's nonces were recorded: %d", cache.Len())
	}
}

func TestFullNonceCacheRefusesWithATypedBusyAnswer(t *testing.T) {
	r := newRig(t, "active")
	cache := NewNonceCache(2, 2*DefaultSkew)
	ing, _ := NewIngressHandler(IngressConfig{Service: 8084, Backend: strings.TrimPrefix(r.backend.URL, "http://"), Registry: r.reg,
		Now: func() time.Time { return *r.clock }, Nonces: cache})
	srv := httptest.NewServer(ing)
	defer srv.Close()
	codes := []int{}
	for i := 0; i < 4; i++ {
		req, _ := http.NewRequest("GET", srv.URL+"/health", nil)
		req.RequestURI = "/health"
		r.signer().Sign(req, 8084, "10.200.0.2")
		req.RequestURI = ""
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		codes = append(codes, resp.StatusCode)
		if resp.StatusCode == 503 && (!strings.Contains(string(b), "relay_busy") || resp.Header.Get("Retry-After") == "") {
			t.Errorf("busy answer: %s %v", b, resp.Header)
		}
	}
	if fmt.Sprint(codes) != "[200 200 503 503]" {
		t.Fatalf("codes = %v", codes)
	}
}

func TestHostAtTheServiceIsTheServicesOwnAddress(t *testing.T) {
	r := newRig(t, "active")
	relay := r.relay(t)
	get(t, relay.URL+"/health", map[string]string{"Host": "evil.example"})
	got := <-r.seen
	if got.Host != strings.TrimPrefix(r.backend.URL, "http://") {
		t.Errorf("Host at the service = %q, want the service's own address", got.Host)
	}
	req, _ := http.NewRequest("GET", relay.URL+"/health", nil)
	req.Host = "evil.example"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	got = <-r.seen
	if got.Host != strings.TrimPrefix(r.backend.URL, "http://") {
		t.Errorf("Host at the service = %q after a guest Host", got.Host)
	}
}

func rawRequest(t *testing.T, addr, req string) string {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	io.WriteString(c, req)
	line, _ := bufio.NewReader(c).ReadString('\n')
	return line
}

func TestConnectTraceAndUpgradeAreRefusedAtBothEnds(t *testing.T) {
	r := newRig(t, "active")
	relay := r.relay(t)
	for name, addr := range map[string]string{"relay": strings.TrimPrefix(relay.URL, "http://"), "ingress": strings.TrimPrefix(r.ingress.URL, "http://")} {
		for _, req := range []string{
			"CONNECT 127.0.0.1:22 HTTP/1.1\r\nHost: 127.0.0.1:22\r\n\r\n",
			"TRACE /health HTTP/1.1\r\nHost: x\r\n\r\n",
			"GET /health HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n",
			"GET /health HTTP/1.1\r\nHost: x\r\nConnection: keep-alive, upgrade\r\nUpgrade: h2c\r\n\r\n",
		} {
			line := rawRequest(t, addr, req)
			if !strings.Contains(line, " 405 ") && !strings.Contains(line, " 501 ") && !strings.Contains(line, " 400 ") {
				t.Errorf("%s: %q answered %q", name, strings.SplitN(req, "\r\n", 2)[0], line)
			}
		}
	}
	r.neverForwarded(t)
}

func TestIngressBindIsPinnedToTheTunnelSubnet(t *testing.T) {
	for _, tc := range []struct {
		ip, cidr string
		ok       bool
	}{
		{"10.66.0.1", "10.66.0.0/30", true},
		{"10.66.0.2", "10.66.0.0/30", true},
		{"10.66.0.5", "10.66.0.0/30", false},
		{"192.0.2.10", "10.66.0.0/30", false}, // a LAN or public address
		{"127.0.0.1", "10.66.0.0/30", false},
		{"0.0.0.0", "10.66.0.0/30", false},
		{"10.66.0.1", "", false},
		{"10.66.0.1", "not-a-cidr", false},
		{"10.66.0.1", "0.0.0.0/0", false}, // a subnet that pins nothing
		{"10.66.0.1", "10.0.0.0/8", false},
	} {
		if err := ValidateIngressBind(tc.ip, tc.cidr); (err == nil) != tc.ok {
			t.Errorf("ValidateIngressBind(%q, %q) = %v, want ok=%v", tc.ip, tc.cidr, err, tc.ok)
		}
	}
}

func TestGuestAddressIsNamespacedBySiteAndMustBeAnAddress(t *testing.T) {
	r := newRig(t, "active")
	get(t, r.relay(t).URL+"/health", nil)
	got := <-r.seen
	if g := got.Header.Get("X-Choir-Relayed-Guest"); g != "node-a/127.0.0.1" {
		t.Errorf("X-Choir-Relayed-Guest = %q, want site/address", g)
	}
	// A site that signs a guest that is not an address is refused.
	for _, bad := range []string{"", "node-b/10.200.0.2", "10.200.0.2/extra", "not-an-ip", "10.200.0.2\r\nX: y"} {
		req, _ := http.NewRequest("GET", r.ingress.URL+"/health", nil)
		req.RequestURI = "/health"
		r.signer().Sign(req, 8084, bad)
		req.RequestURI = ""
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			continue // the client refuses a header it cannot send
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("guest %q: status %d, want 401", bad, resp.StatusCode)
		}
	}
	r.neverForwarded(t)
}

func TestTheSignedTargetIsTheForwardedTarget(t *testing.T) {
	r := newRig(t, "active")
	relay := strings.TrimPrefix(r.relay(t).URL, "http://")
	for _, target := range []string{
		"/a%2Fb?x=1&x=2&y=%20z",
		"//double/slash?q",
		"/path?",
		"/p%41th/%e2%82%ac?k=v%26w",
		"/semi;colon?a=b",
		"/",
	} {
		line := rawRequest(t, relay, "GET "+target+" HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n")
		if !strings.Contains(line, " 200 ") {
			t.Errorf("%q: %q", target, line)
			continue
		}
		got := <-r.seen
		if got.RequestURI != target {
			t.Errorf("sent %q, the service saw %q", target, got.RequestURI)
		}
	}
	// A query parameter with a semicolon is dropped by Go's proxy (and by Go's
	// own server since 1.17); it is never signed and never reaches home.
	line := rawRequest(t, relay, "GET /q?a=b;c=d&e=f HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n")
	if !strings.Contains(line, " 200 ") {
		t.Fatalf("semicolon query: %q", line)
	}
	if got := <-r.seen; strings.Contains(got.RequestURI, ";") {
		t.Errorf("a semicolon query parameter reached the service: %q", got.RequestURI)
	}
	// An absolute-form request target is made origin-form on the way.
	line = rawRequest(t, relay, "GET http://x/abs?a=b HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n")
	if !strings.Contains(line, " 200 ") {
		t.Fatalf("absolute form: %q", line)
	}
	if got := <-r.seen; got.RequestURI != "/abs?a=b" {
		t.Errorf("absolute form arrived as %q", got.RequestURI)
	}
}

func TestVmctlPortIsRefusedAtTheIngressExceptHealth(t *testing.T) {
	// Home's vmctl identifies a guest by source address and acts on the VM
	// that address holds (internal/vmctl/guest_reach.go); a relayed call
	// never has a guest's address, but until station P2 teaches vmctl the
	// verified site no vmctl route is relayed but its health.
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	reg := &fakeRegistry{sites: map[string]Site{"node-a": {ID: "node-a", KeyID: KeyID(pub), State: "active"}}}
	var hits []string
	var mu sync.Mutex
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		mu.Lock()
		hits = append(hits, q.Method+" "+q.URL.Path)
		mu.Unlock()
	}))
	defer backend.Close()
	ing, _ := NewIngressHandler(IngressConfig{Service: 8083, Backend: strings.TrimPrefix(backend.URL, "http://"), Registry: reg})
	srv := httptest.NewServer(ing)
	defer srv.Close()
	do := func(method, target string) int {
		req, _ := http.NewRequest(method, srv.URL+target, nil)
		req.RequestURI = target
		Signer{SiteID: "node-a", Key: priv}.Sign(req, 8083, "10.200.0.2")
		req.RequestURI = ""
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := do("GET", "/health"); c != 200 {
		t.Errorf("GET /health: %d", c)
	}
	for _, c := range [][2]string{{"POST", "/internal/vmctl/resolve"}, {"GET", "/internal/vmctl/list"}, {"POST", "/internal/vmctl/capsule-reservations"}, {"GET", "/health/../internal/vmctl/list"}, {"POST", "/health"}, {"GET", "/healthz"}} {
		if code := do(c[0], c[1]); code != http.StatusForbidden {
			t.Errorf("%s %s: %d, want 403", c[0], c[1], code)
		}
	}
	if len(hits) != 1 {
		t.Errorf("the service saw %v", hits)
	}
}

func TestRelayBoundsConcurrencyBodyAndAStalledBody(t *testing.T) {
	r := newRig(t, "active")
	release := make(chan struct{})
	mk := func(cfg RelayConfig) *httptest.Server {
		cfg.Service, cfg.Signer, cfg.HomeAddr = 8084, r.signer(), strings.TrimPrefix(r.ingress.URL, "http://")
		h, err := NewRelayHandler(cfg)
		if err != nil {
			t.Fatal(err)
		}
		s := httptest.NewServer(h)
		t.Cleanup(s.Close)
		return s
	}
	// Concurrency: with the home hanging, the third caller is told busy.
	arrived := make(chan struct{}, 8)
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { arrived <- struct{}{}; <-release }))
	defer hang.Close()
	h, _ := NewRelayHandler(RelayConfig{Service: 8084, Signer: r.signer(), HomeAddr: strings.TrimPrefix(hang.URL, "http://"), MaxConcurrent: 2, MaxPerGuest: 2})
	busy := httptest.NewServer(h)
	defer busy.Close()
	defer close(release) // runs first: the hung handlers end, then the servers close
	client := &http.Client{Timeout: 300 * time.Millisecond}
	for i := 0; i < 2; i++ {
		go func() {
			resp, err := http.Get(busy.URL + "/x")
			if err == nil {
				resp.Body.Close()
			}
		}()
	}
	<-arrived
	<-arrived // both slots are held
	deadline := time.Now().Add(2 * time.Second)
	var code int
	for time.Now().Before(deadline) {
		resp, err := client.Get(busy.URL + "/x")
		if err != nil {
			continue // it took a free slot and hung: try again
		}
		code = resp.StatusCode
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if code == 503 {
			if !strings.Contains(string(b), "relay_busy") {
				t.Errorf("busy body: %s", b)
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code != 503 {
		t.Errorf("a third concurrent call got %d, want 503", code)
	}
	// Body size: declared and chunked.
	small := mk(RelayConfig{MaxBody: 10})
	resp, _ := http.Post(small.URL+"/x", "text/plain", strings.NewReader(strings.Repeat("a", 100)))
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("declared oversize body: %d", resp.StatusCode)
	}
	resp.Body.Close()
	line := rawRequest(t, strings.TrimPrefix(small.URL, "http://"), "POST /x HTTP/1.1\r\nHost: x\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n64\r\n"+strings.Repeat("a", 100)+"\r\n0\r\n\r\n")
	if !strings.Contains(line, " 413 ") {
		t.Errorf("chunked oversize body: %q", line)
	}
	// A body that stalls is cut by the idle bound, not held for ever.
	idle := mk(RelayConfig{BodyIdle: 150 * time.Millisecond})
	c, err := net.Dial("tcp", strings.TrimPrefix(idle.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, "POST /x HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\nabc")
	start := time.Now()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, rerr := io.Copy(io.Discard, c)
	if time.Since(start) > 2*time.Second {
		t.Errorf("a stalled body held the relay for %v (%v)", time.Since(start), rerr)
	}
}

func TestTunnelAddressIsNotAHostSourcedCallerAtHome(t *testing.T) {
	// The ingress reaches every home service from the tunnel address. The
	// shared host-caller test must not admit it (loopback, TEST-NET and the
	// guest's default gateway only). The per-service tests are cited in
	// proto.go with their lines.
	for _, addr := range []string{"10.66.0.1:41234", "10.66.0.2:41234"} {
		req := httptest.NewRequest("GET", "/internal/x", nil)
		req.RemoteAddr = addr
		if server.HostSourcedCaller(req) {
			t.Errorf("%s is a host-sourced caller", addr)
		}
	}
}

func TestCanonicalFormCannotBeShiftedBetweenFields(t *testing.T) {
	a := canonical("a", "bc", 8084, "1", "n", "g", "GET", "/")
	b := canonical("ab", "c", 8084, "1", "n", "g", "GET", "/")
	if string(a) == string(b) {
		t.Fatal("two different (site, key) pairs have one canonical form")
	}
	if string(canonical("a\n8084", "k", 8084, "1", "n", "g", "GET", "/")) == string(canonical("a", "8084\nk", 8084, "1", "n", "g", "GET", "/")) {
		t.Fatal("a delimiter inside a field shifts the fields")
	}
}

func TestBodyIsNotCoveredBySignatureAndThatIsTheStatedDesign(t *testing.T) {
	// Stated in proto.go: the signature says which site's key stands behind
	// a request, over a channel (the tunnel) that already authenticates and
	// encrypts the body between the only two peers. A hub topology would
	// need a body digest here. This test pins the claim so it cannot drift.
	r := newRig(t, "active")
	req, _ := http.NewRequest("POST", "http://x/p", strings.NewReader("one"))
	req.RequestURI = "/p"
	r.signer().Sign(req, 8084, "10.200.0.2")
	req.Body = io.NopCloser(strings.NewReader("two, a different body"))
	if _, err := VerifyHeaders(req, 8084, *r.clock, time.Minute); err != nil {
		t.Fatalf("the signature depends on the body: %v", err)
	}
}

func TestIdleBodyResetsTheReadDeadlineBeforeEveryRead(t *testing.T) {
	var deadlines []time.Time
	b := &idleBody{r: io.NopCloser(strings.NewReader("abcdef")), idle: time.Second, set: func(d time.Time) error { deadlines = append(deadlines, d); return nil }}
	buf := make([]byte, 2)
	for i := 0; i < 3; i++ {
		if _, err := b.Read(buf); err != nil {
			t.Fatal(err)
		}
	}
	if len(deadlines) != 3 {
		t.Fatalf("deadline set %d times for 3 reads", len(deadlines))
	}
	_ = context.Background
}

// Review round 2.

func TestReplayIsRefusedAtTheInclusiveEdgeOfTheAcceptanceWindow(t *testing.T) {
	// Verification accepts |now - ts| <= skew, inclusively. A request stamped
	// at the late edge (ts = receipt + skew) can be replayed until
	// ts + skew = receipt + 2*skew, inclusive: the nonce must still be held then.
	r := newRig(t, "active")
	s := Signer{SiteID: "node-a", Key: r.priv, Now: func() time.Time { return r.clock.Add(DefaultSkew) }}
	req, _ := http.NewRequest("GET", r.ingress.URL+"/health", nil)
	req.RequestURI = "/health"
	s.Sign(req, 8084, "10.200.0.2")
	req.RequestURI = ""
	hdr := req.Header
	do := func() int {
		q, _ := http.NewRequest("GET", r.ingress.URL+"/health", nil)
		q.Header = hdr.Clone()
		resp, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := do(); c != 200 {
		t.Fatalf("first delivery at the early edge: %d", c)
	}
	*r.clock = r.clock.Add(2 * DefaultSkew) // now - ts == skew exactly: still verifiable
	if _, err := VerifyHeaders(&http.Request{Method: "GET", RequestURI: "/health", Header: hdr}, 8084, *r.clock, DefaultSkew); err != nil {
		t.Fatalf("the replay at the inclusive edge is no longer verifiable (the test's premise): %v", err)
	}
	if c := do(); c != http.StatusUnauthorized {
		t.Errorf("replay at receipt+2*skew exactly: %d, want 401", c)
	}
	c := NewNonceCache(10, 2*DefaultSkew)
	t0 := time.Unix(1_800_000_000, 0)
	_ = c.Add("n", t0)
	if err := c.Add("n", t0.Add(2*DefaultSkew)); err != ErrNonceReplay {
		t.Errorf("at the boundary instant: %v", err)
	}
	if err := c.Add("n", t0.Add(2*DefaultSkew+time.Nanosecond)); err != nil {
		t.Errorf("just past the boundary the nonce is free again: %v", err)
	}
}

func TestEveryAttemptToHomeIsSignedFreshAndNoneIsRetriedByTheTransport(t *testing.T) {
	// A transport that retried an idempotent request on a dead reused
	// connection would resend the SAME signed request (same nonce) and be
	// refused as a replay. The relay's transport never reuses a connection, so
	// it never retries: each guest request is one attempt, one nonce, one
	// connection; the guest's own retry is a new request with a new nonce.
	var mu sync.Mutex
	nonces := map[string]int{}
	conns := 0
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		mu.Lock()
		nonces[q.Header.Get(HeaderNonce)]++
		mu.Unlock()
		w.Write([]byte("ok"))
	}))
	srv.Config.ConnState = func(c net.Conn, st http.ConnState) {
		if st == http.StateNew {
			mu.Lock()
			conns++
			mu.Unlock()
		}
	}
	srv.Start()
	defer srv.Close()
	r := newRig(t, "active")
	h, _ := NewRelayHandler(RelayConfig{Service: 8084, Signer: r.signer(), HomeAddr: strings.TrimPrefix(srv.URL, "http://")})
	relay := httptest.NewServer(h)
	defer relay.Close()
	const n = 12
	for i := 0; i < n; i++ {
		resp, err := http.Get(relay.URL + "/x")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	mu.Lock()
	defer mu.Unlock()
	if len(nonces) != n || conns != n {
		t.Errorf("%d requests: %d distinct nonces, %d connections (want one of each per request)", n, len(nonces), conns)
	}
	for k, c := range nonces {
		if c != 1 {
			t.Errorf("nonce %s was sent %d times", k, c)
		}
	}
}

func TestABodyThatTricklesIsCutByTheTotalDeadline(t *testing.T) {
	r := newRig(t, "active")
	h, _ := NewRelayHandler(RelayConfig{Service: 8084, Signer: r.signer(), HomeAddr: strings.TrimPrefix(r.ingress.URL, "http://"),
		BodyIdle: 300 * time.Millisecond, BodyTotal: 600 * time.Millisecond})
	relay := httptest.NewServer(h)
	defer relay.Close()
	c, err := net.Dial("tcp", strings.TrimPrefix(relay.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, "POST /x HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\n")
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 40; i++ { // a byte every 100 ms: never idle for 300 ms
			if _, err := io.WriteString(c, "a"); err != nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	start := time.Now()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _ = io.Copy(io.Discard, c)
	if d := time.Since(start); d > 2500*time.Millisecond {
		t.Errorf("a trickling body held the relay for %v; the total deadline is 600ms", d)
	}
	c.Close()
	<-done
}

func TestOneGuestCannotTakeAllTheSlotsOfAPort(t *testing.T) {
	g := newGuestSlots(4, 2)
	relA1, ok1 := g.Acquire("10.200.0.2")
	relA2, ok2 := g.Acquire("10.200.0.2")
	_, ok3 := g.Acquire("10.200.0.2")
	if !ok1 || !ok2 || ok3 {
		t.Fatalf("guest A got %v %v %v, want true true false (2 per guest)", ok1, ok2, ok3)
	}
	relB1, okB1 := g.Acquire("10.200.0.6")
	relB2, okB2 := g.Acquire("10.200.0.6")
	_, okC := g.Acquire("10.200.0.10")
	if !okB1 || !okB2 || okC {
		t.Fatalf("guest B %v %v, guest C past the port total %v: want true true false", okB1, okB2, okC)
	}
	relA1()
	if _, ok := g.Acquire("10.200.0.10"); !ok {
		t.Error("a freed slot was not available to another guest")
	}
	relA2()
	relB1()
	relB2()
	if n := g.Len(); n != 1 { // only the guest C slot just taken
		t.Errorf("guest map holds %d entries after releases, want the one live", n)
	}
	// Handler level: one guest address, a per-guest bound of 1.
	r := newRig(t, "active")
	release := make(chan struct{})
	arrived := make(chan struct{}, 4)
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { arrived <- struct{}{}; <-release }))
	h, _ := NewRelayHandler(RelayConfig{Service: 8084, Signer: r.signer(), HomeAddr: strings.TrimPrefix(hang.URL, "http://"), MaxConcurrent: 8, MaxPerGuest: 1})
	relay := httptest.NewServer(h)
	defer hang.Close()
	defer relay.Close()
	defer close(release)
	go func() {
		if resp, err := http.Get(relay.URL + "/x"); err == nil {
			resp.Body.Close()
		}
	}()
	<-arrived
	resp, err := (&http.Client{Timeout: time.Second}).Get(relay.URL + "/y")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 503 || !strings.Contains(string(b), "relay_busy") {
		t.Errorf("a second concurrent call from one guest: %d %s", resp.StatusCode, b)
	}
}
