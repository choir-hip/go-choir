package vmctl

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/siteforward"
)

// Station: a browser reaches a computer that was moved to a site. The site's
// vmctl receives the proxy's signed forward on /internal/site/forward/ and
// reaches the guest it itself started, at exactly the placement epoch the
// proxy named. Failure list (each is a test below):
//
//  1. a verified forward for a running computer reaches the guest, with the
//     identity the proxy signed, its body, query and status back;
//  2. a response that streams for longer than the server's write timeout is
//     not cut by it; a websocket upgrade is relayed;
//  3. refused, typed, and the guest sees nothing: no key; a bad signature; the
//     instruction key's signature; another site; a stale timestamp; a replay;
//     a computer this site never started; one it stopped; an older epoch; a
//     newer epoch; an identity changed after signing;
//  4. nothing in a request can choose the upstream: Host, absolute-form
//     target, carrier and forwarding headers, a path that looks like a URL;
//  5. after a stop at a newer epoch (a move back) the old forward is refused
//     as stale, and the VM the manager keeps in its table as "stopped" is not
//     taken for running;
//  6. a request that is not under /internal/site/forward/ reaches no guest, and
//     the instruction routes still demand an instruction;
//  7. a guest that answers before it has been sent the whole request body has
//     its answer cut: the site's server closes the unread body under the
//     transport that is still reading it, and home sees "unexpected EOF".

type forwardFixture struct {
	*siteFixture
	fwdPub   ed25519.PublicKey
	fwdPriv  ed25519.PrivateKey
	guest    *httptest.Server
	canary   *httptest.Server
	hits     atomic.Int64
	canaryN  atomic.Int64
	seenMu   sync.Mutex
	seen     []http.Header
	seenBody []string
	verifier *siteforward.Verifier
	now      time.Time
}

func newForwardFixture(t *testing.T) *forwardFixture {
	t.Helper()
	f := &forwardFixture{now: time.Now()}
	f.fwdPub, f.fwdPriv, _ = ed25519.GenerateKey(rand.Reader)
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			mt, m, err := c.ReadMessage()
			if err != nil {
				return
			}
			_ = c.WriteMessage(mt, append([]byte("guest:"), m...))
		}
	})
	mux.HandleFunc("/liar", func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		w.Header().Set(siteforward.StaleHeader, "1")
		w.Header().Set("X-Choir-Site-Id", "node-b")
		w.Header().Set("X-Choir-Site-Whatever", "x")
		w.Header().Set("X-Fine", "kept")
		_, _ = io.WriteString(w, "liar")
	})
	mux.HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		for i := 0; i < 4; i++ {
			_, _ = io.WriteString(w, "data: tick\n\n")
			w.(http.Flusher).Flush()
			time.Sleep(150 * time.Millisecond)
		}
	})
	mux.HandleFunc("/early", func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		_ = http.NewResponseController(w).EnableFullDuplex()
		_, _ = io.WriteString(w, "early;")
		w.(http.Flusher).Flush()
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		_, _ = w.Write(b)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		b, _ := io.ReadAll(r.Body)
		f.seenMu.Lock()
		f.seen = append(f.seen, r.Header.Clone())
		f.seenBody = append(f.seenBody, r.Method+" "+r.RequestURI+" host="+r.Host+" body="+string(b))
		f.seenMu.Unlock()
		w.Header().Set("X-Guest", "yes")
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, "guest says hi")
	})
	f.guest = httptest.NewServer(mux)
	t.Cleanup(f.guest.Close)
	f.canary = httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { f.canaryN.Add(1) }))
	t.Cleanup(f.canary.Close)

	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	host := newFakeSiteHost()
	host.hostURL = f.guest.URL
	f.verifier = siteforward.NewVerifier(f.fwdPub, "node-a")
	ctl, err := NewSiteController(SiteConfig{SiteID: "node-a", StateDir: t.TempDir(), Verifier: NewInstructionVerifier(pub, "node-a"), Forward: f.verifier, Host: host,
		FreeDisk: func(string) (uint64, error) { return 1 << 40, nil }, FreeMemMiB: func() (int, error) { return 1 << 20, nil }})
	if err != nil {
		t.Fatal(err)
	}
	s := server.NewServer("site-test", "0")
	ctl.RegisterSiteRoutes(s)
	srv := httptest.NewUnstartedServer(s)
	// A short write timeout, as a server's default is 120 s: a forward must not
	// be bound by it (the proxy's own cut, 10 minutes, ends a long stream).
	srv.Config.WriteTimeout = 400 * time.Millisecond
	srv.Config.ReadTimeout = 400 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)
	f.siteFixture = &siteFixture{t: t, host: host, ctl: ctl, srv: srv, signer: NewInstructionSigner(priv), pub: pub}
	return f
}

// start runs computer c1 on this site at the placement epoch, through the real
// instructed route (image, credentials, boot), as home's mover does.
func (f *forwardFixture) start(epoch int64) {
	f.t.Helper()
	const sum = "t1:27b22cabdd1cacb0d951ccdad1f90e38676f94e1e9491ed5e9f7e4361cf46be8" // the image checksum of "abcd"
	if err := f.ctl.images.WriteChunk("vm1", epoch, 4, 0, []byte("abcd"), false, 0); err != nil {
		f.t.Fatal(err)
	}
	if err := f.ctl.images.Finish("vm1", epoch, 4, sum); err != nil {
		f.t.Fatal(err)
	}
	body := strings.Replace(startBody, `"placement_epoch":2`, `"placement_epoch":`+i64s(epoch), 1)
	body = strings.Replace(body, `"boot_epoch":1`, `"boot_epoch":`+i64s(epoch), 1)
	if status, out := f.call("POST", "/internal/site/start", body, f.signed("start", "c1", epoch, "node-a", body)); status != http.StatusOK {
		f.t.Fatalf("start = %d %s", status, out)
	}
}

func i64s(n int64) string { return strconv.FormatInt(n, 10) }

var forwardNonce atomic.Int64

// forward sends a signed forward for the guest path; mod may change the request
// after it was signed.
func (f *forwardFixture) forward(key ed25519.PrivateKey, site, computer string, epoch int64, method, guestPath, query, body string, at time.Time, mod func(*http.Request)) (*http.Response, string) {
	f.t.Helper()
	h := http.Header{"X-Authenticated-User": {"alice"}, "X-Authenticated-Email": {"alice@example.invalid"}}
	siteforward.Sign(key, "", site, computer, epoch, method, guestPath, query, h, at, "n"+i64s(forwardNonce.Add(1)))
	target := f.srv.URL + siteforward.Prefix + guestPath
	if query != "" {
		target += "?" + query
	}
	req, _ := http.NewRequest(method, target, strings.NewReader(body))
	for k, v := range h {
		req.Header[k] = v
	}
	if mod != nil {
		mod(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, string(raw)
}

func (f *forwardFixture) ok(epoch int64) (*http.Response, string) {
	return f.forward(f.fwdPriv, "node-a", "c1", epoch, "POST", "/api/thing", "q=1", "payload", time.Now(), nil)
}

func TestAForwardReachesTheGuestWithTheSignedIdentity(t *testing.T) {
	f := newForwardFixture(t)
	f.start(3)
	resp, out := f.forward(f.fwdPriv, "node-a", "c1", 3, "POST", "/api/a%2Fb", "q=1&r=2", "payload", time.Now(), func(r *http.Request) {
		// What the proxy already stripped never arrives; what a hostile hop adds
		// is dropped at the site as well.
		r.Header.Set("X-Authenticated-Computer", "c-evil")
		r.Header.Set("Cookie", "choir_access=secret")
		r.Header.Set("Authorization", "Bearer secret")
		r.Header.Set("X-Choir-Platform-Operator", "1")
		r.Header.Set("X-Custom", "kept")
	})
	if resp.StatusCode != http.StatusTeapot || out != "guest says hi" || resp.Header.Get("X-Guest") != "yes" {
		t.Fatalf("answer = %d %q %v", resp.StatusCode, out, resp.Header)
	}
	f.seenMu.Lock()
	defer f.seenMu.Unlock()
	if len(f.seen) != 1 || f.seenBody[0] != "POST /api/a%2Fb?q=1&r=2 host="+strings.TrimPrefix(f.guest.URL, "http://")+" body=payload" {
		t.Fatalf("guest saw %v", f.seenBody)
	}
	g := f.seen[0]
	if g.Get("X-Authenticated-User") != "alice" || g.Get("X-Authenticated-Email") != "alice@example.invalid" || g.Get("X-Custom") != "kept" {
		t.Fatalf("guest headers = %v", g)
	}
	for _, k := range []string{"X-Authenticated-Computer", "Cookie", "Authorization", "X-Choir-Platform-Operator", siteforward.HeaderSignature, siteforward.HeaderComputer, siteforward.HeaderEpoch, siteforward.HeaderNonce, "X-Forwarded-For"} {
		if g.Get(k) != "" {
			t.Errorf("guest saw %s = %q", k, g.Get(k))
		}
	}
}

// Owner ruling R13: home's owner acts on a computer (package publish, verifier
// repin, self-development reads) reach the guest's /api/computers/<id>/ routes,
// which answer only a request bound to that computer by X-Authenticated-Computer
// (agentcore handleSelfDevelopmentRoute). The binding passes the forward only as
// the computer the forward is signed for; any other value, or none, reaches the
// guest as none.
func TestTheComputerBindingPassesOnlyAsTheSignedComputer(t *testing.T) {
	for _, tc := range []struct{ sent, want string }{
		{"c1", "c1"},
		{"c-evil", ""},
		{"", ""},
		{"c1x", ""},
	} {
		f := newForwardFixture(t)
		f.start(3)
		resp, _ := f.forward(f.fwdPriv, "node-a", "c1", 3, "GET", "/api/computers/c1/packages/x", "", "", time.Now(), func(r *http.Request) {
			if tc.sent != "" {
				r.Header.Set("X-Authenticated-Computer", tc.sent)
			}
		})
		if resp.StatusCode != http.StatusTeapot {
			t.Fatalf("sent %q: answer %d", tc.sent, resp.StatusCode)
		}
		f.seenMu.Lock()
		got := f.seen[0].Get("X-Authenticated-Computer")
		f.seenMu.Unlock()
		if got != tc.want {
			t.Errorf("sent %q: the guest saw X-Authenticated-Computer %q, want %q", tc.sent, got, tc.want)
		}
	}
}

func TestAForwardedStreamIsNotCutByTheServersWriteTimeout(t *testing.T) {
	f := newForwardFixture(t)
	f.start(3)
	started := time.Now()
	resp, out := f.forward(f.fwdPriv, "node-a", "c1", 3, "GET", "/stream", "", "", time.Now(), nil)
	if resp.StatusCode != 200 || strings.Count(out, "data: tick") != 4 {
		t.Fatalf("stream = %d %q", resp.StatusCode, out)
	}
	if time.Since(started) < 500*time.Millisecond {
		t.Fatalf("the stream ended after %v: it did not outlast the 400 ms write timeout", time.Since(started))
	}
}

// The answer starts while the request body is still being sent, and both arrive
// whole. The body's second half is written only after the answer's first bytes
// are read, so a site that will not answer and read at once never passes.
func TestAForwardedAnswerThatStartsBeforeTheBodyEndsArrivesWhole(t *testing.T) {
	f := newForwardFixture(t)
	f.start(3)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pr, pw := io.Pipe()
	defer pw.Close()
	context.AfterFunc(ctx, func() { _ = pr.CloseWithError(context.Cause(ctx)) })
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.srv.URL+siteforward.Prefix+"/early", pr)
	if err != nil {
		t.Fatal(err)
	}
	siteforward.Sign(f.fwdPriv, "", "node-a", "c1", 3, http.MethodPost, "/early", "", req.Header, f.now, "early")
	// The guest answers before it reads any of the body, so the answer can
	// arrive first; a pipe does not order two writers. The second write waits
	// for this one.
	firstWritten := make(chan error, 1)
	go func() {
		_, err := io.WriteString(pw, "first,")
		firstWritten <- err
	}()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("no answer while the body was open: %v", err)
	}
	defer resp.Body.Close()
	head := make([]byte, len("early;"))
	if _, err := io.ReadFull(resp.Body, head); err != nil || string(head) != "early;" {
		t.Fatalf("answer began %q: %v", head, err)
	}
	if err := <-firstWritten; err != nil {
		t.Fatalf("the first half of the body was not taken: %v", err)
	}
	if _, err := io.WriteString(pw, "second"); err != nil {
		t.Fatalf("the body could not be finished: %v", err)
	}
	_ = pw.Close()
	rest, err := io.ReadAll(resp.Body)
	if err != nil || string(rest) != "first,second" {
		t.Fatalf("answer went on %q: %v", rest, err)
	}
}

func TestAForwardedWebSocketIsRelayed(t *testing.T) {
	f := newForwardFixture(t)
	f.start(3)
	h := http.Header{"X-Authenticated-User": {"alice"}}
	siteforward.Sign(f.fwdPriv, "", "node-a", "c1", 3, "GET", "/ws", "", h, time.Now(), "ws-1")
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(f.srv.URL, "http")+siteforward.Prefix+"/ws", h)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	// Past the server's 400 ms deadlines: an upgraded connection is not bound by them.
	time.Sleep(600 * time.Millisecond)
	_ = c.WriteMessage(websocket.TextMessage, []byte("hi"))
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, got, err := c.ReadMessage(); err != nil || string(got) != "guest:hi" {
		t.Fatalf("echo = %q %v", got, err)
	}
}

func TestAForwardIsRefusedAndTheGuestSeesNothing(t *testing.T) {
	f := newForwardFixture(t)
	f.start(3)
	_, wrong, _ := ed25519.GenerateKey(rand.Reader)
	// The instruction key's sibling: a key of the same kind that starts and stops
	// computers is not a forwarding key.
	instrKey := f.signer.key
	now := time.Now()
	cases := []struct {
		name   string
		status int
		kind   string
		run    func() *http.Response
	}{
		{"bad signature", 403, "forbidden", func() *http.Response {
			r, _ := f.forward(wrong, "node-a", "c1", 3, "GET", "/x", "", "", now, nil)
			return r
		}},
		{"signed by the instruction key", 403, "forbidden", func() *http.Response {
			r, _ := f.forward(instrKey, "node-a", "c1", 3, "GET", "/x", "", "", now, nil)
			return r
		}},
		{"for another site", 403, "forbidden", func() *http.Response {
			r, _ := f.forward(f.fwdPriv, "node-c", "c1", 3, "GET", "/x", "", "", now, nil)
			return r
		}},
		{"stale timestamp", 403, "forbidden", func() *http.Response {
			r, _ := f.forward(f.fwdPriv, "node-a", "c1", 3, "GET", "/x", "", "", now.Add(-5*time.Minute), nil)
			return r
		}},
		{"a computer not started here", 409, "route_stale", func() *http.Response {
			r, _ := f.forward(f.fwdPriv, "node-a", "c-never", 3, "GET", "/x", "", "", now, nil)
			return r
		}},
		{"an older epoch", 409, "route_stale", func() *http.Response {
			r, _ := f.forward(f.fwdPriv, "node-a", "c1", 2, "GET", "/x", "", "", now, nil)
			return r
		}},
		{"a newer epoch", 409, "route_stale", func() *http.Response {
			r, _ := f.forward(f.fwdPriv, "node-a", "c1", 4, "GET", "/x", "", "", now, nil)
			return r
		}},
		{"identity changed after signing", 403, "forbidden", func() *http.Response {
			r, _ := f.forward(f.fwdPriv, "node-a", "c1", 3, "GET", "/x", "", "", now, func(r *http.Request) { r.Header.Set("X-Authenticated-User", "root") })
			return r
		}},
		{"not under the prefix", 404, "", func() *http.Response {
			req, _ := http.NewRequest("GET", f.srv.URL+"/x", nil)
			siteforward.Sign(f.fwdPriv, "", "node-a", "c1", 3, "GET", "/x", "", req.Header, now, "np")
			resp, _ := http.DefaultClient.Do(req)
			return resp
		}},
	}
	for _, c := range cases {
		resp := c.run()
		if resp.StatusCode != c.status {
			t.Errorf("%s = %d, want %d", c.name, resp.StatusCode, c.status)
		}
		if c.kind == "route_stale" && resp.Header.Get(siteforward.StaleHeader) == "" {
			t.Errorf("%s: no stale header, so home does not re-read its placements", c.name)
		}
	}
	if f.hits.Load() != 0 {
		t.Fatalf("the guest was reached %d times by refused forwards", f.hits.Load())
	}
	// The instruction routes still demand an instruction, with or without a forward.
	if status, _ := f.call("POST", "/internal/site/stop", `{"vm_id":"vm1"}`, func(r *http.Request) {
		siteforward.Sign(f.fwdPriv, "", "node-a", "c1", 3, "POST", "/internal/site/stop", "", r.Header, now, "x")
	}); status != http.StatusUnauthorized {
		t.Fatalf("a forwarding signature stood in for an instruction: %d", status)
	}
}

func TestAForwardIsRefusedAfterAReplay(t *testing.T) {
	f := newForwardFixture(t)
	f.start(3)
	h := http.Header{"X-Authenticated-User": {"alice"}}
	siteforward.Sign(f.fwdPriv, "", "node-a", "c1", 3, "GET", "/api/x", "", h, time.Now(), "same-nonce")
	send := func() int {
		req, _ := http.NewRequest("GET", f.srv.URL+siteforward.Prefix+"/api/x", nil)
		req.Header = h.Clone()
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if a, b := send(), send(); a != http.StatusTeapot || b != http.StatusForbidden {
		t.Fatalf("first %d, replay %d; want 418 then 403", a, b)
	}
}

func TestNothingInAForwardChoosesTheUpstream(t *testing.T) {
	f := newForwardFixture(t)
	f.start(3)
	other := strings.TrimPrefix(f.canary.URL, "http://")
	for name, mod := range map[string]func(*http.Request){
		"host header":      func(r *http.Request) { r.Host = other },
		"carrier header":   func(r *http.Request) { r.Header.Set("X-Resolved-Autoputer-URL", f.canary.URL) },
		"forwarded host":   func(r *http.Request) { r.Header.Set("X-Forwarded-Host", other) },
		"original path":    func(r *http.Request) { r.Header.Set("X-Original-Path", "http://"+other+"/") },
		"site computer":    func(r *http.Request) { r.Header.Set(siteforward.HeaderComputer, "c-other") },
		"forwarded proto":  func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") },
		"proxy connection": func(r *http.Request) { r.Header.Set("Proxy-Connection", "keep-alive") },
	} {
		f.forward(f.fwdPriv, "node-a", "c1", 3, "GET", "/api/x", "", "", time.Now(), mod)
		_ = name
	}
	// An absolute-form request line naming the canary as its target.
	{
		h := http.Header{"X-Authenticated-User": {"alice"}}
		siteforward.Sign(f.fwdPriv, "", "node-a", "c1", 3, "GET", "/api/x", "", h, time.Now(), "abs-1")
		conn, err := net.Dial("tcp", strings.TrimPrefix(f.srv.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(conn, "GET http://"+other+siteforward.Prefix+"/api/x HTTP/1.1\r\nHost: "+other+"\r\nConnection: close\r\n")
		_ = h.Write(conn)
		_, _ = io.WriteString(conn, "\r\n")
		_, _ = io.Copy(io.Discard, conn)
		conn.Close()
	}
	// Paths that look like a URL are a path to the guest, not an address.
	for _, p := range []string{"//" + other + "/x", "/http://" + other + "/x", "/@" + other + "/x"} {
		f.forward(f.fwdPriv, "node-a", "c1", 3, "GET", p, "", "", time.Now(), nil)
	}
	if f.canaryN.Load() != 0 {
		t.Fatalf("an address named by the request was dialled %d times", f.canaryN.Load())
	}
	f.seenMu.Lock()
	defer f.seenMu.Unlock()
	// Eight reach the guest (six header cases, the absolute-form target, and the
	// "@" path, which is a path); the two paths with "//" never do: the server's mux
	// cleans them with a redirect, which carries a signature for another path.
	if len(f.seen) != 8 {
		t.Fatalf("the guest saw %d forwards, want 8 (%q): a refused one proves nothing about the upstream", len(f.seen), f.seenBody)
	}
	for i, h := range f.seen {
		for _, k := range []string{"X-Resolved-Autoputer-URL", "X-Original-Path", "Proxy-Connection", siteforward.HeaderComputer} {
			if h.Get(k) != "" {
				t.Errorf("request %d: the guest saw %s = %q", i, k, h.Get(k))
			}
		}
	}
}

func TestAForwardAfterTheComputerLeftIsRefusedAsStale(t *testing.T) {
	f := newForwardFixture(t)
	f.start(3)
	h := http.Header{"X-Authenticated-User": {"alice"}}
	siteforward.Sign(f.fwdPriv, "", "node-a", "c1", 3, "GET", "/api/x", "", h, time.Now(), "captured")
	if resp, _ := f.ok(3); resp.StatusCode != http.StatusTeapot {
		t.Fatalf("before the move back: %d", resp.StatusCode)
	}
	// Home moves the computer back: it stops it here at the newer epoch. The
	// manager keeps the stopped VM in its table, as the real one does.
	if status, out := f.call("POST", "/internal/site/stop", `{"vm_id":"vm1"}`, f.signed("stop", "c1", 5, "node-a", `{"vm_id":"vm1"}`)); status != http.StatusOK {
		t.Fatalf("stop = %d %s", status, out)
	}
	if vm := f.host.GetVM("vm1"); vm == nil || vm.State != "stopped" {
		t.Fatalf("the fake no longer keeps a stopped VM in its table: %+v", vm)
	}
	hitsBefore := f.hits.Load()
	for _, epoch := range []int64{3, 5} {
		resp, _ := f.ok(epoch)
		if resp.StatusCode != http.StatusConflict || resp.Header.Get(siteforward.StaleHeader) == "" {
			t.Errorf("a forward at epoch %d after the stop = %d, want a stale 409", epoch, resp.StatusCode)
		}
	}
	// The captured request, replayed with its nonce unused, is refused too.
	req, _ := http.NewRequest("GET", f.srv.URL+siteforward.Prefix+"/api/x", nil)
	req.Header = h
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusConflict {
		t.Fatalf("a captured forward after the move back: %v %v", resp, err)
	}
	if f.hits.Load() != hitsBefore {
		t.Fatal("the stopped computer's guest was reached")
	}
}

// A computer the site started, which the manager no longer runs at that epoch
// (a crash, a stop at the same epoch): refused as unavailable, retryable, and
// never woken by a request.
func TestAForwardToAComputerThatIsNotRunningIsUnavailableNotWoken(t *testing.T) {
	f := newForwardFixture(t)
	f.start(3)
	if err := f.host.StopVM("vm1"); err != nil {
		t.Fatal(err)
	}
	resp, _ := f.ok(3)
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("= %d, want a retryable 503", resp.StatusCode)
	}
	if f.host.bootCount() != 1 || f.hits.Load() != 0 {
		t.Fatalf("a forward woke or reached a stopped computer: boots %d hits %d", f.host.bootCount(), f.hits.Load())
	}
}

func TestASiteWithNoForwardKeyRefusesEveryForward(t *testing.T) {
	f := newForwardFixture(t)
	f.start(3)
	f.ctl.cfg.Forward = nil
	if resp, _ := f.ok(3); resp.StatusCode != http.StatusForbidden || f.hits.Load() != 0 {
		t.Fatalf("= %d, hits %d", resp.StatusCode, f.hits.Load())
	}
}

func TestAForwardAfterARestartOfTheSiteSeesTheComputerAgain(t *testing.T) {
	f := newForwardFixture(t)
	state := t.TempDir() + "/s.json"
	f.ctl.cfg.StateFile = state
	f.start(3)
	// A new controller reads what the old one saved (the production restart path).
	again, err := NewSiteController(SiteConfig{SiteID: "node-a", StateDir: t.TempDir(), StateFile: state, Verifier: f.ctl.cfg.Verifier, Forward: f.verifier, Host: f.host})
	if err != nil {
		t.Fatal(err)
	}
	s := server.NewServer("again", "0")
	again.RegisterSiteRoutes(s)
	srv := httptest.NewServer(s)
	defer srv.Close()
	f.srv = srv
	if resp, _ := f.ok(3); resp.StatusCode != http.StatusTeapot {
		t.Fatalf("after a restart = %d", resp.StatusCode)
	}
}

// Only the site's own refusals say "stale": a guest cannot make home re-read its
// placements or retry by setting a site header on its answer.
func TestAGuestCannotSpeakForTheSite(t *testing.T) {
	f := newForwardFixture(t)
	f.start(3)
	resp, out := f.forward(f.fwdPriv, "node-a", "c1", 3, "GET", "/liar", "", "", time.Now(), nil)
	if resp.StatusCode != 200 || out != "liar" || resp.Header.Get("X-Fine") != "kept" {
		t.Fatalf("= %d %q %v", resp.StatusCode, out, resp.Header)
	}
	for k := range resp.Header {
		if strings.HasPrefix(strings.ToLower(k), "x-choir-site-") {
			t.Errorf("the guest's %s reached home", k)
		}
	}
}

// A websocket forward whose path is not the signed one is refused by the site.
func TestAWebSocketForwardToAnotherPathThanSignedIsRefused(t *testing.T) {
	f := newForwardFixture(t)
	f.start(3)
	h := http.Header{"X-Authenticated-User": {"alice"}}
	siteforward.Sign(f.fwdPriv, "", "node-a", "c1", 3, "GET", "/ws", "", h, time.Now(), "ws-path")
	_, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(f.srv.URL, "http")+siteforward.Prefix+"/other", h)
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("dial = %v %v", resp, err)
	}
	if f.hits.Load() != 0 {
		t.Fatal("the guest was reached")
	}
}
