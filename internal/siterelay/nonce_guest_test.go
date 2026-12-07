package siterelay

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Failure list: the replay memory was one 32,768-nonce cache per site and
// port, so one computer's burst (a cold file sync is one request per chunk)
// refused every computer of the site until entries expired
// (docs/problems/the-relay-replay-memory-refuses-a-sites-snapshot-2026-12-07.md).
// Each is a test below, seen to fail before the per-guest share existed.
//
//  G1  one guest that fills ITS share is refused alone (ErrNonceGuestFull);
//      another guest of the site is still admitted
//  G2  the replay property is unchanged: a nonce seen inside the window is
//      refused as a replay whichever guest presents it, and also when the
//      presenting guest is at its quota or the site is full (a replay is
//      never reported as "full", and never admitted)
//  G3  the site total holds: once the site's live nonces reach the total, a
//      guest with room of its own is refused (ErrNonceCacheFull), and no
//      live nonce is evicted to make room
//  G4  the number of guests per site is bounded (ErrNonceGuestsFull), the
//      guests already holding memory go on, and a guest whose entries have
//      all expired gives its place back
//  G5  expiry is by local receipt time as before, held through receipt+window
//      inclusive, and a guest's count falls with its entries: after the
//      window it can fill its share again
//  G6  work per insert stays constant with many guests, and a nonce is
//      stored as a fixed-size digest (strings of any length, equal strings
//      equal, distinct strings distinct)
//  G7  memory: bytes per live entry, measured with runtime.MemStats, are
//      within NonceEntryBytes, and the caps' worst cases follow from it; no
//      cap is lower than the 32,768 it replaces
//  G8  the bound on guests is what a site can hold: it equals the host's
//      address pool (internal/vmmanager/manager.go), read from the source
//  G10 two spellings of one address are one guest and share one quota
//      (through the ingress); AddForLive returns the live size it saw
//  G9  through the real ingress: a guest at its share gets 503 relay_busy
//      and a log line naming the guest and the site that says it "filled its
//      replay memory"; another guest of the site is served; a replay under
//      another guest is refused as a replay

const testWindow = 2 * time.Minute

func addN(t *testing.T, c *NonceCache, guest string, n int, prefix string, now time.Time) {
	t.Helper()
	for i := 0; i < n; i++ {
		if err := c.AddFor(guest, fmt.Sprintf("%s%d", prefix, i), now); err != nil {
			t.Fatalf("%s nonce %d: %v", guest, i, err)
		}
	}
}

func TestOneGuestAtItsShareIsRefusedAloneAndAnotherIsServed(t *testing.T) {
	c := NewGuestNonceCache(100, 10, 8, testWindow)
	now := time.Unix(1_800_000_000, 0)
	addN(t, c, "192.0.2.1", 10, "a", now)
	if err := c.AddFor("192.0.2.1", "a-more", now); err != ErrNonceGuestFull {
		t.Fatalf("guest at its share: %v", err)
	}
	if err := c.AddFor("192.0.2.2", "b0", now); err != nil {
		t.Fatalf("another guest: %v", err)
	}
	addN(t, c, "192.0.2.2", 9, "b-", now) // b0 + 9 = 10
	if err := c.AddFor("192.0.2.2", "b-more", now); err != ErrNonceGuestFull {
		t.Fatalf("the second guest at its own share: %v", err)
	}
	if err := c.AddFor("192.0.2.3", "c0", now); err != nil {
		t.Fatalf("a third guest while two are full: %v", err)
	}
}

func TestReplayIsRefusedWhicheverGuestPresentsItAndAtTheQuotaBoundary(t *testing.T) {
	c := NewGuestNonceCache(12, 5, 8, testWindow)
	now := time.Unix(1_800_000_000, 0)
	if err := c.AddFor("192.0.2.1", "seen", now); err != nil {
		t.Fatal(err)
	}
	// Another guest presenting the same nonce: a replay.
	if err := c.AddFor("192.0.2.2", "seen", now.Add(time.Second)); err != ErrNonceReplay {
		t.Fatalf("under another guest: %v", err)
	}
	// A guest that is not known yet.
	if err := c.AddFor("192.0.2.9", "seen", now.Add(time.Second)); err != ErrNonceReplay {
		t.Fatalf("under a new guest: %v", err)
	}
	// The replay did not cost the other guest anything.
	if c.GuestLen("192.0.2.2") != 0 || c.GuestLen("192.0.2.9") != 0 {
		t.Fatal("a refused replay was charged to a guest")
	}
	// At the guest's quota the answer is still "replay", not "full".
	addN(t, c, "192.0.2.1", 4, "x", now) // 5 live
	if err := c.AddFor("192.0.2.1", "seen", now); err != ErrNonceReplay {
		t.Fatalf("replay at the quota boundary: %v", err)
	}
	if err := c.AddFor("192.0.2.1", "fresh", now); err != ErrNonceGuestFull {
		t.Fatalf("fresh nonce at the quota: %v", err)
	}
	// And at the site total.
	addN(t, c, "192.0.2.2", 5, "y", now)
	addN(t, c, "192.0.2.3", 2, "z", now) // 12 live
	if err := c.AddFor("192.0.2.4", "x0", now); err != ErrNonceReplay {
		t.Fatalf("replay at the site total: %v", err)
	}
}

func TestSiteTotalHoldsAndNoLiveNonceIsEvicted(t *testing.T) {
	c := NewGuestNonceCache(10, 6, 8, testWindow)
	now := time.Unix(1_800_000_000, 0)
	addN(t, c, "192.0.2.1", 6, "a", now)
	addN(t, c, "192.0.2.2", 4, "b", now)
	if c.Len() != 10 {
		t.Fatalf("len %d", c.Len())
	}
	// Guest 3 has room of its own but the site is full.
	if err := c.AddFor("192.0.2.3", "c0", now); err != ErrNonceCacheFull {
		t.Fatalf("site full: %v", err)
	}
	// Every earlier nonce is still live.
	for i := 0; i < 6; i++ {
		if err := c.AddFor("192.0.2.3", fmt.Sprintf("a%d", i), now); err != ErrNonceReplay {
			t.Fatalf("a%d was evicted or admitted: %v", i, err)
		}
	}
	if c.Len() != 10 {
		t.Fatalf("len %d after refusals", c.Len())
	}
}

func TestGuestsPerSiteAreBoundedAndAnExpiredGuestGivesItsPlaceBack(t *testing.T) {
	c := NewGuestNonceCache(100, 10, 3, testWindow)
	t0 := time.Unix(1_800_000_000, 0)
	for g := 1; g <= 3; g++ {
		if err := c.AddFor("192.0.2."+strconv.Itoa(g), "n"+strconv.Itoa(g), t0.Add(time.Duration(g)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.AddFor("192.0.2.4", "n4", t0.Add(4*time.Second)); err != ErrNonceGuestsFull {
		t.Fatalf("a fourth guest: %v", err)
	}
	// Guests that already hold memory go on.
	if err := c.AddFor("192.0.2.1", "m1", t0.Add(5*time.Second)); err != nil {
		t.Fatalf("a known guest: %v", err)
	}
	// Guest 1's n1 and guest 2's n2 have expired by t0+2s+window+1ns; guest 3
	// (n3) and guest 1 (m1) are live: the place guest 2 held is free.
	at := t0.Add(2*time.Second + testWindow + time.Nanosecond)
	if err := c.AddFor("192.0.2.4", "n4", at); err != nil {
		t.Fatalf("the place of an expired guest: %v", err)
	}
	if c.GuestLen("192.0.2.2") != 0 {
		t.Fatal("an expired guest still holds memory")
	}
}

func TestExpiryIsByLocalReceiptAndAGuestsCountFallsWithItsEntries(t *testing.T) {
	c := NewGuestNonceCache(100, 3, 8, testWindow)
	t0 := time.Unix(1_800_000_000, 0)
	addN(t, c, "192.0.2.1", 3, "a", t0)
	if err := c.AddFor("192.0.2.1", "late", t0.Add(testWindow)); err != ErrNonceGuestFull {
		t.Fatalf("held through receipt+window inclusive: %v", err)
	}
	if err := c.AddFor("192.0.2.2", "a0", t0.Add(testWindow)); err != ErrNonceReplay {
		t.Fatalf("a replay at the last instant: %v", err)
	}
	if err := c.AddFor("192.0.2.1", "a0", t0.Add(testWindow+time.Nanosecond)); err != nil {
		t.Fatalf("one nanosecond past the window: %v", err)
	}
	if c.GuestLen("192.0.2.1") != 1 {
		t.Fatalf("guest holds %d, want 1 (the new one)", c.GuestLen("192.0.2.1"))
	}
	addN(t, c, "192.0.2.1", 2, "again", t0.Add(testWindow+time.Nanosecond))
}

func TestWorkIsConstantWithManyGuestsAndNonceIsADigest(t *testing.T) {
	c := NewGuestNonceCache(1<<20, 1<<20, 4096, testWindow)
	now := time.Unix(1_800_000_000, 0)
	const n = 100_000
	for i := 0; i < n; i++ {
		now = now.Add(time.Millisecond)
		if err := c.AddFor(fmt.Sprintf("192.0.%d.%d", (i%4000)/250, i%250), fmt.Sprintf("n%d", i), now); err != nil {
			t.Fatal(err)
		}
	}
	if w := c.Work(); w > 4*n {
		t.Fatalf("work = %d for %d inserts", w, n)
	}
	// A very long nonce and an empty guest are fine; equal strings are equal.
	long := strings.Repeat("x", 100_000)
	if err := c.AddFor("192.0.2.1", long, now); err != nil {
		t.Fatal(err)
	}
	if err := c.AddFor("192.0.2.1", long, now); err != ErrNonceReplay {
		t.Fatalf("long replay: %v", err)
	}
	if err := c.AddFor("192.0.2.1", long+"y", now); err != nil {
		t.Fatalf("distinct long nonce: %v", err)
	}
}

func heapNow() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func TestMemoryPerEntryIsWithinTheBudgetAndTheCapsFollowFromIt(t *testing.T) {
	const n = 1 << 18 // a whole site's total: the worst case the budget is for
	c := NewGuestNonceCache(n, n, 4096, testWindow)
	before := heapNow()
	now := time.Unix(1_800_000_000, 0)
	for i := 0; i < n; i++ {
		if err := c.AddFor(fmt.Sprintf("192.0.%d.%d", (i%4000)/250, i%250), strconv.Itoa(i)+"-nonce-22-chars-xxxx", now); err != nil {
			t.Fatal(err)
		}
	}
	after := heapNow()
	per := float64(after-before) / n
	t.Logf("bytes per live entry at %d entries: %.1f (budget %d)", n, per, NonceEntryBytes)
	if per > NonceEntryBytes {
		t.Fatalf("%.1f bytes per entry, budget %d", per, NonceEntryBytes)
	}
	runtime.KeepAlive(c)

	// The caps, from memory (derivation in nonce.go).
	if DefaultNonceCap < 1<<15 || DefaultGuestNonceCap < 1<<15 {
		t.Fatalf("a cap is lower than the 32,768 it replaces: %d site, %d guest", DefaultNonceCap, DefaultGuestNonceCap)
	}
	if DefaultGuestNonceCap > DefaultNonceCap {
		t.Fatal("a guest's share is larger than the site's total")
	}
	site := DefaultNonceCap * NonceEntryBytes
	all := site * maxNonceSites * len(Ports)
	t.Logf("worst case: guest %d MiB, site %d MiB, all %d sites on %d ports %.2f GiB",
		DefaultGuestNonceCap*NonceEntryBytes>>20, site>>20, maxNonceSites, len(Ports), float64(all)/(1<<30))
	if all > 3<<30 {
		t.Fatalf("worst case for all sites is %d bytes", all)
	}
}

func TestGuestBoundIsTheHostAddressPool(t *testing.T) {
	src, err := os.ReadFile("../vmmanager/manager.go")
	if err != nil {
		t.Fatal(err)
	}
	get := func(name string) int {
		m := regexp.MustCompile(name + `\s*=\s*(\d+)`).FindSubmatch(src)
		if m == nil {
			t.Fatalf("%s not found in manager.go", name)
		}
		v, _ := strconv.Atoi(string(m[1]))
		return v
	}
	pool := get("vmSubnetSecondOctetCount") * 256
	if maxNonceGuests != pool {
		t.Fatalf("maxNonceGuests = %d, the host's address pool is %d (a site's guests come from it)", maxNonceGuests, pool)
	}
}

func TestIngressRefusesAGuestAtItsShareAloneAndNamesIt(t *testing.T) {
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(old)
	r := newRig(t, "active")
	cache := NewGuestNonceCache(100, 2, 8, 2*DefaultSkew)
	ing, _ := NewIngressHandler(IngressConfig{Service: 8084, Backend: strings.TrimPrefix(r.backend.URL, "http://"), Registry: r.reg,
		Now: func() time.Time { return *r.clock }, Nonces: cache})
	srv := httptest.NewServer(ing)
	defer srv.Close()
	call := func(guest string) (int, string) {
		req, _ := http.NewRequest("GET", srv.URL+"/health", nil)
		req.RequestURI = "/health"
		r.signer().Sign(req, 8084, guest)
		req.RequestURI = ""
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var b bytes.Buffer
		b.ReadFrom(resp.Body)
		return resp.StatusCode, b.String()
	}
	for i := 0; i < 2; i++ {
		if code, _ := call("10.200.0.2"); code != 200 {
			t.Fatalf("within the share: %d", code)
		}
	}
	code, body := call("10.200.0.2")
	if code != 503 || !strings.Contains(body, "relay_busy") {
		t.Fatalf("at the share: %d %s", code, body)
	}
	if code, _ := call("10.200.0.3"); code != 200 {
		t.Fatalf("another guest of the site: %d", code)
	}
	out := buf.String()
	if !strings.Contains(out, "10.200.0.2") || !strings.Contains(out, `"node-a"`) || !strings.Contains(out, "filled its replay memory") {
		t.Fatalf("the refusal line must name the guest and the site: %s", out)
	}
	if strings.Contains(out, "guest 10.200.0.3 filled") {
		t.Fatalf("the other guest was named: %s", out)
	}
}

func TestTwoSpellingsOfOneAddressShareOneQuotaAndLiveIsReturned(t *testing.T) {
	r := newRig(t, "active")
	cache := NewGuestNonceCache(100, 2, 8, 2*DefaultSkew)
	ing, _ := NewIngressHandler(IngressConfig{Service: 8084, Backend: strings.TrimPrefix(r.backend.URL, "http://"), Registry: r.reg,
		Now: func() time.Time { return *r.clock }, Nonces: cache})
	srv := httptest.NewServer(ing)
	defer srv.Close()
	codes := []int{}
	for _, g := range []string{"10.200.0.2", "::ffff:10.200.0.2", "10.200.0.2"} {
		req, _ := http.NewRequest("GET", srv.URL+"/health", nil)
		req.RequestURI = "/health"
		r.signer().Sign(req, 8084, g)
		req.RequestURI = ""
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		codes = append(codes, resp.StatusCode)
	}
	if fmt.Sprint(codes) != "[200 200 503]" {
		t.Fatalf("codes %v: the two spellings must share the share of 2", codes)
	}
	c := NewGuestNonceCache(10, 5, 4, testWindow)
	now := time.Unix(1_800_000_000, 0)
	if n, err := c.AddForLive("192.0.2.1", "a", now); n != 1 || err != nil {
		t.Fatalf("live %d, %v", n, err)
	}
	if n, err := c.AddForLive("192.0.2.1", "a", now); n != 1 || err != ErrNonceReplay {
		t.Fatalf("live %d, %v", n, err)
	}
}
