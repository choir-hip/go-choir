package siterelay

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Failure list (the ingress could not say what it accepted; it logged
// refusals only, so the burst behind docs/problems/the-relay-replay-memory-
// refuses-a-sites-snapshot-2026-12-07.md was inferred, not counted). Each is
// a test below, seen to fail before ingress_stats.go existed.
//
//  S1  accepted and refused requests are counted per (site, guest, route
//      pattern), and one line per site per minute carries the totals, the
//      top 5 pairs with their counts, and the replay memory's live size and
//      cap
//  S2  a window with no traffic writes nothing; a site with no traffic in a
//      window writes nothing
//  S3  the route is the allowlist row, never the raw path: two requests to
//      one route with different ids are one pair, and no id reaches the log
//  S4  memory is constant: more than the pair bound of distinct pairs in a
//      window are counted as "other", and the totals stay exact
//  S5  the window restarts after a line: counts do not carry over
//  S7  the guest is one canonical address (two spellings are one guest), is
//      formatted quoted, and a non-address never reaches record()
//  S8  the line is written after the lock is released: a logger that blocks
//      does not stall a concurrent record()
//  S6  through the real ingress: accepted and refused requests are counted
//      (a refused route as "(not relayed)", a replay as refused)

func statsFixture() (*ingressStats, *bytes.Buffer, *time.Time) {
	var buf bytes.Buffer
	now := time.Unix(1_800_000_000, 0)
	s := newIngressStats(8086, func(format string, args ...any) { fmt.Fprintf(&buf, format+"\n", args...) })
	return s, &buf, &now
}

func TestStatsOneLinePerSitePerMinuteWithTopFiveAndCache(t *testing.T) {
	s, buf, now := statsFixture()
	// Seven guests, one route each; guest i sends i+1 accepted requests.
	for g := 1; g <= 7; g++ {
		for i := 0; i < g; i++ {
			s.record("site-a", fmt.Sprintf("192.0.2.%d", g), "PUT /files/", true, 10+g, 1000, *now)
		}
	}
	s.record("site-a", "192.0.2.1", "PUT /files/", false, 17, 1000, *now)
	s.record("site-b", "192.0.2.9", "GET /health", true, 1, 1000, *now)
	if buf.Len() != 0 {
		t.Fatalf("a line before the minute: %q", buf.String())
	}
	*now = now.Add(time.Minute)
	s.flush(*now)
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("want one line per site, got %d: %q", len(lines), buf.String())
	}
	var a string
	for _, l := range lines {
		if strings.Contains(l, `"site-a"`) {
			a = l
		}
	}
	for _, want := range []string{"accepted 28", "refused 1", "replay memory 17 of 1000",
		`guest "192.0.2.7" PUT /files/ accepted 7 refused 0`, `guest "192.0.2.3" PUT /files/ accepted 3 refused 0`} {
		if !strings.Contains(a, want) {
			t.Errorf("line lacks %q: %s", want, a)
		}
	}
	// The busiest five, and guest 1's pair, which is below them but was
	// refused once: a refused pair is always named.
	if strings.Count(a, `guest "192.0.2.`) != 6 || !strings.Contains(a, `guest "192.0.2.1" PUT /files/ accepted 1 refused 1`) {
		t.Errorf("top 5 and the refused pair: %s", a)
	}
	if strings.Contains(a, `guest "192.0.2.2" `) {
		t.Errorf("a quiet pair that was not refused is not in the top 5: %s", a)
	}
	if !strings.Contains(a, "ingress 8086") {
		t.Errorf("the port is named: %s", a)
	}
}

func TestStatsQuietWindowWritesNothingAndWindowRestarts(t *testing.T) {
	s, buf, now := statsFixture()
	*now = now.Add(time.Minute)
	s.flush(*now)
	if buf.Len() != 0 {
		t.Fatalf("a quiet window wrote %q", buf.String())
	}
	s.record("site-a", "192.0.2.1", "GET /health", true, 1, 10, *now)
	*now = now.Add(time.Minute)
	s.flush(*now)
	first := buf.String()
	if !strings.Contains(first, "accepted 1 ") {
		t.Fatalf("first window: %q", first)
	}
	buf.Reset()
	s.record("site-a", "192.0.2.1", "GET /health", true, 2, 10, *now)
	*now = now.Add(time.Minute)
	s.flush(*now)
	if !strings.Contains(buf.String(), "accepted 1 ") || strings.Contains(buf.String(), "accepted 2 ") {
		t.Fatalf("counts carried over: %q", buf.String())
	}
	buf.Reset()
	*now = now.Add(time.Minute)
	s.flush(*now)
	if buf.Len() != 0 {
		t.Fatalf("a quiet window wrote %q", buf.String())
	}
}

func TestStatsRecordFlushesAMinuteOnWithoutATimer(t *testing.T) {
	s, buf, now := statsFixture()
	s.record("site-a", "192.0.2.1", "GET /health", true, 1, 10, *now)
	*now = now.Add(59 * time.Second)
	s.record("site-a", "192.0.2.1", "GET /health", true, 2, 10, *now)
	if buf.Len() != 0 {
		t.Fatalf("written before the minute: %q", buf.String())
	}
	*now = now.Add(time.Second)
	s.record("site-a", "192.0.2.1", "GET /health", true, 3, 10, *now)
	if !strings.Contains(buf.String(), "accepted 2 ") {
		t.Fatalf("the first two requests are the window: %q", buf.String())
	}
}

func TestStatsMemoryIsConstantAndTotalsStayExact(t *testing.T) {
	s, buf, now := statsFixture()
	n := 10 * statsMaxPairs
	for i := 0; i < n; i++ {
		s.record("site-a", fmt.Sprintf("192.0.2.%d", i%250), fmt.Sprintf("GET /r%d/", i), i%2 == 0, 1, 10, *now)
	}
	if got := s.pairCount("site-a"); got > statsMaxPairs {
		t.Fatalf("%d pairs held, bound %d", got, statsMaxPairs)
	}
	*now = now.Add(time.Minute)
	s.flush(*now)
	l := buf.String()
	if !strings.Contains(l, fmt.Sprintf("accepted %d refused %d", n/2, n/2)) || !strings.Contains(l, "other accepted") {
		t.Fatalf("totals or other: %s", l)
	}
	// More sites than the bound are not tracked without limit.
	for i := 0; i < 4*maxNonceSites; i++ {
		s.record(fmt.Sprintf("site-%d", i), "192.0.2.1", "GET /health", true, 1, 10, *now)
	}
	if got := s.siteCount(); got > maxNonceSites {
		t.Fatalf("%d sites tracked, bound %d", got, maxNonceSites)
	}
}

func TestStatsRouteIsTheAllowlistRowNotThePath(t *testing.T) {
	// Every relayed row, hit with an id in the path, names the row.
	got := RoutePattern(8086, "GET", "/health")
	if got != "GET /health" {
		t.Fatalf("health: %q", got)
	}
	var prefixRow string
	for _, r := range relayedRoutes[8086] {
		if strings.HasSuffix(r.path, "/") {
			prefixRow = r.path
			meth := strings.Fields(r.methods)[0]
			a := RoutePattern(8086, meth, r.path+"secret-id-1?x=1")
			b := RoutePattern(8086, meth, r.path+"secret-id-2")
			if a != b || a != meth+" "+r.path {
				t.Fatalf("a prefix row must name the row: %q %q", a, b)
			}
			if strings.Contains(a, "secret") {
				t.Fatalf("an id reached the pattern: %q", a)
			}
			break
		}
	}
	if prefixRow == "" {
		t.Skip("no prefix row to test with")
	}
	if RoutePattern(8086, "GET", "/not/a/route/with-id") != "" {
		t.Fatal("a closed route has no pattern")
	}
}

func TestStatsThroughTheRealIngress(t *testing.T) {
	var buf bytes.Buffer
	r := newRig(t, "active")
	st := newIngressStats(8086, func(format string, args ...any) { fmt.Fprintf(&buf, format+"\n", args...) })
	cache := NewNonceCache(2, 2*DefaultSkew)
	// The real route table (Allow nil): /health is relayed, the rest is not.
	ing, err := NewIngressHandler(IngressConfig{Service: 8086, Backend: strings.TrimPrefix(r.backend.URL, "http://"), Registry: r.reg,
		Now: func() time.Time { return *r.clock }, Nonces: cache, stats: st})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(ing)
	defer srv.Close()
	for _, p := range []string{"/health", "/health", "/health", "/secret/closed/ab12"} {
		req, _ := http.NewRequest("GET", srv.URL+p, nil)
		req.RequestURI = p
		r.signer().Sign(req, 8086, "10.200.0.2")
		req.RequestURI = ""
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	*r.clock = r.clock.Add(time.Minute)
	st.flush(*r.clock)
	out := buf.String()
	for _, want := range []string{`site "node-a"`, "accepted 2 refused 2", "GET /health accepted 2 refused 1", "(not relayed) accepted 0 refused 1", "replay memory 2 of 2"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q: %s", want, out)
		}
	}
	if strings.Contains(out, "ab12") {
		t.Errorf("a raw path reached the log: %s", out)
	}
}

func TestStatsGuestIsCanonicalAndANonAddressNeverReachesRecord(t *testing.T) {
	for in, want := range map[string]string{"10.200.0.2": "10.200.0.2", "::ffff:10.200.0.2": "10.200.0.2", "2001:db8::1": "2001:db8::1", "2001:0db8:0:0:0:0:0:1": "2001:db8::1"} {
		if got, ok := canonicalGuest(in); !ok || got != want {
			t.Errorf("canonicalGuest(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "not-an-ip", "10.200.0.2\nforged line", "fe80::1%eth0", "10.200.0.2 "} {
		if _, ok := canonicalGuest(in); ok {
			t.Errorf("canonicalGuest(%q) accepted", in)
		}
	}
	// Through the ingress a request naming a non-address is refused before
	// anything is counted.
	var buf bytes.Buffer
	r := newRig(t, "active")
	st := newIngressStats(8086, func(format string, args ...any) { fmt.Fprintf(&buf, format+"\n", args...) })
	ing, _ := NewIngressHandler(IngressConfig{Service: 8086, Backend: strings.TrimPrefix(r.backend.URL, "http://"), Registry: r.reg,
		Now: func() time.Time { return *r.clock }, stats: st})
	srv := httptest.NewServer(ing)
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL+"/health", nil)
	req.RequestURI = "/health"
	r.signer().Sign(req, 8086, "not-an-ip")
	req.RequestURI = ""
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 || st.siteCount() != 0 {
		t.Fatalf("status %d, sites counted %d", resp.StatusCode, st.siteCount())
	}
}

func TestStatsLineIsWrittenAfterTheLockIsReleased(t *testing.T) {
	block, entered := make(chan struct{}), make(chan struct{}, 1)
	s := newIngressStats(8086, func(string, ...any) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-block
	})
	now := time.Unix(1_800_000_000, 0)
	s.record("site-a", "192.0.2.1", "GET /health", true, 1, 10, now)
	done := make(chan struct{})
	go func() { s.flush(now.Add(time.Minute)); close(done) }()
	<-entered // the logger is blocked, holding nothing of ours
	rec := make(chan struct{})
	go func() { s.record("site-a", "192.0.2.1", "GET /health", true, 2, 10, now.Add(time.Minute)); close(rec) }()
	select {
	case <-rec:
	case <-time.After(5 * time.Second):
		t.Fatal("record() was stalled by a blocked logger")
	}
	close(block)
	<-done
}

// A refused route is never left out of the line (docs/problems/a-computer-on-
// a-site-retries-self-development-it-cannot-build-at-every-deploy-2026-12-09.md:
// the line printed the five busiest pairs, so thirty refusals of the host
// build were counted and never named). Every pair with refused > 0 is on the
// line, however quiet; the busiest five stay as before.
func TestStatsAlwaysListsRefusedRoutes(t *testing.T) {
	s, buf, now := statsFixture()
	for g := 1; g <= 7; g++ {
		for i := 0; i < 10+g; i++ {
			s.record("site-a", fmt.Sprintf("192.0.2.%d", g), "PUT /files/", true, 10, 1000, *now)
		}
	}
	// Two quiet refusals, far below the five busiest pairs.
	s.record("site-a", "192.0.2.8", "POST /internal/computers/platform-updates/offer (closed)", false, 0, 0, *now)
	s.record("site-a", "192.0.2.9", "(not relayed)", false, 0, 0, *now)
	*now = now.Add(time.Minute)
	s.flush(*now)
	line := strings.TrimSpace(buf.String())
	for _, want := range []string{
		`guest "192.0.2.8" POST /internal/computers/platform-updates/offer (closed) accepted 0 refused 1`,
		`guest "192.0.2.9" (not relayed) accepted 0 refused 1`,
		`guest "192.0.2.7" PUT /files/ accepted 17 refused 0`,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("line lacks %q: %s", want, line)
		}
	}
	if strings.Count(line, `refused 0`) != statsTop {
		t.Errorf("the busiest five stay, and no quiet accepted pair joins them: %s", line)
	}
}

// The host build is relayed (station SD1 of docs/design/self-development-on-a-site-2026-12-09.md,
// owner ruling R13), so a request for it is an accepted pair named by its
// allowlist row, never by the raw path: a job id in the path does not reach the
// log. Nothing is named closed any more, and an unrelayed route is still
// "(not relayed)".
func TestStatsNamesTheRelayedHostBuildRouteAndNoJobID(t *testing.T) {
	if !Allowed(8086, "POST", "/internal/computers/selfdev-builds") {
		t.Fatal("the host build submit must be relayed")
	}
	if !Allowed(8086, "GET", "/internal/computers/selfdev-builds/abc") {
		t.Fatal("the host build job read must be relayed")
	}
	if got := ClosedRoutePattern(8086, "POST", "/internal/computers/selfdev-builds"); got != "" {
		t.Fatalf("the host build is no longer a named closed route: %q", got)
	}
	var buf bytes.Buffer
	r := newRig(t, "active")
	st := newIngressStats(8086, func(format string, args ...any) { fmt.Fprintf(&buf, format+"\n", args...) })
	ing, err := NewIngressHandler(IngressConfig{Service: 8086, Backend: strings.TrimPrefix(r.backend.URL, "http://"), Registry: r.reg,
		Now: func() time.Time { return *r.clock }, Nonces: NewNonceCache(8, 2*DefaultSkew), stats: st})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(ing)
	defer srv.Close()
	for _, c := range []struct {
		method, path string
		want         int
	}{
		{"POST", "/internal/computers/selfdev-builds", http.StatusOK},
		{"GET", "/internal/computers/selfdev-builds/0123456789abcdef-secret-job?computer_id=c", http.StatusOK},
		{"GET", "/secret/closed/ab12", http.StatusForbidden},
	} {
		req, _ := http.NewRequest(c.method, srv.URL+c.path, nil)
		req.RequestURI = c.path
		r.signer().Sign(req, 8086, "10.200.0.2")
		req.RequestURI = ""
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Fatalf("%s %s: status %d, want %d", c.method, c.path, resp.StatusCode, c.want)
		}
	}
	*r.clock = r.clock.Add(time.Minute)
	st.flush(*r.clock)
	out := buf.String()
	for _, want := range []string{
		"POST /internal/computers/selfdev-builds accepted 1 refused 0",
		"GET /internal/computers/selfdev-builds/ accepted 1 refused 0",
		"(not relayed) accepted 0 refused 1",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q: %s", want, out)
		}
	}
	if strings.Contains(out, "secret") || strings.Contains(out, "ab12") || strings.Contains(out, "(closed)") {
		t.Errorf("a raw path or a closed label reached the log: %s", out)
	}
}
