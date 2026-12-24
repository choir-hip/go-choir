package vmctl

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/persistentdisk"
)

// Ways the site could get a guest with a read-only disk wrong, written first:
//   - it reads a full disk, an I/O error or any other failure as this and stops
//     a VM it must not stop;
//   - marking a guest for a restart now permits a markerless stop;
//   - asking a guest installs a marker;
//   - a repeated or delayed stop, or a boot begun while the guest is being
//     asked, means another boot than the one looked at is stopped;
//   - a computer is stopped on one look, on two looks that were not
//     consecutive, under a maintenance hold (one set after the look included),
//     or for ever;
//   - a guest whose disk recovered, that defers, or that cannot say is stopped,
//     or one that cannot say is left running with nothing in the log;
//   - a refresh in place runs on the computer in the same tick;
//   - the stopped computer keeps its address, which the site may hand to
//     another one, whose bind is then refused.

const (
	typedDiskAnswer = `{"error":"the persistent disk refuses writes","reason":"persistent_disk_unwritable","errno":"EROFS"}`
	// markerWriteError is what marking a guest with a read-only disk answers.
	markerWriteError = `{"error":"planned restart marker: create: open /mnt/persistent/state.planned-restart.tmp: read-only file system"}`
)

// unwritableGuest is a guest's two host routes. A boot (reboot) gives it a
// sound disk again.
type unwritableGuest struct {
	mu     sync.Mutex
	broken bool
	status int
	answer string
	marks  int
	asks   int
	errno  string // /health's, while broken
	quiet  bool   // /health says nothing
	clears int
}

func newUnwritableGuest(t *testing.T) (*unwritableGuest, string) {
	g := &unwritableGuest{broken: true, status: http.StatusServiceUnavailable, answer: typedDiskAnswer, errno: "EROFS"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		switch {
		case r.URL.Path == "/health" && g.broken && !g.quiet:
			_, _ = io.WriteString(w, `{"status":"ready","`+persistentdisk.HealthRefusalField+`":"`+g.errno+`"}`)
		case r.URL.Path == "/health":
			_, _ = io.WriteString(w, `{"status":"ready"}`)
		case r.Method == http.MethodGet:
			g.asks++
			if !g.broken {
				_, _ = io.WriteString(w, `{"status":"writable"}`)
				return
			}
			w.WriteHeader(g.status)
			_, _ = io.WriteString(w, g.answer)
		case r.Method == http.MethodPost && g.broken:
			g.marks++
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, markerWriteError)
		case r.Method == http.MethodDelete:
			g.clears++
		default:
			g.marks++
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	t.Cleanup(srv.Close)
	return g, srv.URL
}

func (g *unwritableGuest) set(broken bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.broken = broken
}

func TestOnlyTheTypedAnswerToTheQuestionPermitsAMarkerlessStop(t *testing.T) {
	g, url := newUnwritableGuest(t)
	own := VMOwnership{ComputerURL: url}
	for _, c := range []struct {
		name   string
		status int
		body   string
		want   guestMarkOutcome
	}{
		{"typed", 503, typedDiskAnswer, guestMarkDiskUnwritable},
		{"a marker write's error text", 500, markerWriteError, guestMarkUnavailable},
		{"the reason on another status", 500, typedDiskAnswer, guestMarkUnavailable},
		{"an I/O error", 503, `{"reason":"persistent_disk_unwritable","errno":"EIO"}`, guestMarkUnavailable},
		{"the reason with no errno", 503, `{"reason":"persistent_disk_unwritable"}`, guestMarkUnavailable},
		{"not known", 503, `{"error":"whether the persistent disk is read-only is not known"}`, guestMarkUnavailable},
		{"not JSON", 503, "read-only file system", guestMarkUnavailable},
		{"not read-only", 200, `{"status":"not_read_only"}`, guestMarkUnavailable},
		{"deferred", 409, typedDiskAnswer, guestMarkBusy},
		{"no such question", 405, `{"error":"method not allowed"}`, guestMarkUnsupported},
	} {
		g.status, g.answer = c.status, c.body
		if got, detail := (httpGuestMarker{}).confirmUnwritable(context.Background(), own); got != c.want {
			t.Errorf("%s: outcome %s (%s), want %s", c.name, got, detail, c.want)
		}
	}
	// Marking the same guest never says it: it is an ordinary failed mark.
	if got, detail := (httpGuestMarker{}).mark(context.Background(), own, "t", false); got != guestMarkUnavailable {
		t.Errorf("mark: outcome %s (%s), want unavailable", got, detail)
	}
}

// guestTestAddr is where the tests' transport dials the guest address, or nil.
var guestTestAddr atomic.Pointer[string]

// The dialers of the guest address each build their own client on the
// process's default transport. It is replaced once, before any test runs: a
// move an earlier test left running may be reading it. It keeps no connection,
// which could still lead to an earlier test's guest.
func init() {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DisableKeepAlives = true
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if to := guestTestAddr.Load(); to != nil && addr == "10.200.0.2:8080" {
			addr = *to
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	http.DefaultTransport = tr
}

// atGuestAddress sends what the site dials at its guest's address to the fake
// guest until the test ends: home only binds an address of the guest network.
// The address is the process's, and the Setenv makes t.Parallel panic in any
// test that uses it.
func atGuestAddress(t *testing.T, url string) {
	t.Helper()
	t.Setenv("CHOIR_TEST_GUEST_TRANSPORT", "1")
	addr := strings.TrimPrefix(url, "http://")
	was := guestTestAddr.Swap(&addr)
	t.Cleanup(func() { guestTestAddr.Store(was) })
}

// unwritableWorld is a computer running on node-a whose guest is the fake one.
func unwritableWorld(t *testing.T) (*moveWorld, *unwritableGuest) {
	t.Helper()
	g, url := newUnwritableGuest(t)
	w := newMoveWorld(t)
	w.tape.head = "h"
	atGuestAddress(t, url)
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	w.site.cfg.Marker = httpGuestMarker{}
	return w, g
}

// duringTheQuestion runs inside the site's gate, while the guest is asked.
type duringTheQuestion struct {
	httpGuestMarker
	asked *int
	run   func()
}

func (m duringTheQuestion) confirmUnwritable(ctx context.Context, own VMOwnership) (guestMarkOutcome, string) {
	*m.asked++
	if m.run != nil {
		m.run()
	}
	return m.httpGuestMarker.confirmUnwritable(ctx, own)
}

func TestTheStopOfAnUnwritableGuestNeverReachesAnotherBoot(t *testing.T) {
	w, g := unwritableWorld(t)
	ctx := context.Background()
	p := w.row()
	old := w.siteStatus().BootEpoch
	asked := 0
	var startErr error
	booted := false
	w.site.cfg.Marker = duringTheQuestion{asked: &asked, run: func() {
		// A start of the next boot while the guest is being asked.
		startErr = w.site.hc.Start(StartSpec{Computer: w.comp, PlacementEpoch: p.Epoch, BootEpoch: old + 1, Restart: true},
			func() (*VMInstanceInfo, error) { booted = true; return nil, nil })
	}}
	if err := w.client.StopIfUnwritable(ctx, w.comp, p.Epoch, old); err != nil {
		t.Fatal(err)
	}
	if startErr == nil || booted {
		t.Fatalf("a boot began while the guest was being asked (err %v, booted %v)", startErr, booted)
	}
	if st := w.siteStatus(); st.Running || st.StoppedAt != 0 {
		t.Fatalf("after the stop: %+v, want down with no floor", st)
	}
	g.set(false)
	if _, err := w.mover.RestartInPlace(ctx, testComputer, p.Epoch); err != nil {
		t.Fatal(err)
	}
	g.set(true)
	w.site.cfg.Marker = duringTheQuestion{asked: &asked}
	asked = 0
	if err := w.client.StopIfUnwritable(ctx, w.comp, p.Epoch, old); err == nil || !w.siteStatus().Running || asked != 0 {
		t.Fatalf("a stop for the old boot reached the new one (err %v, asked %d)", err, asked)
	}
}

// A computer on its release is restarted by the watch: two looks, one stop,
// then the ordinary restart of a computer that is down.
func TestTheSiteWatchRestartsAnUnwritableGuestAfterTwoLooksUpToTheBound(t *testing.T) {
	w, g := unwritableWorld(t)
	ctx := context.Background()
	held := false
	sw := &SiteWatcher{Mover: w.mover, Held: func(string) bool { return held }}
	acts := func() string {
		var out []string
		for _, a := range sw.Tick(ctx) {
			if a.Act != "bound" {
				out = append(out, a.Act)
			}
		}
		return strings.Join(out, ",")
	}
	want := func(step, got, expect string) {
		t.Helper()
		if got != expect {
			t.Fatalf("%s: acts %q, want %q", step, got, expect)
		}
	}
	boots := w.siteH.bootCount()
	want("first look", acts(), "seen unwritable")
	g.set(false)
	want("sound again", acts(), "")
	g.set(true)
	want("one look", acts(), "seen unwritable")
	held = true
	want("held", acts(), "held")
	if !w.siteStatus().Running || w.siteH.bootCount() != boots {
		t.Fatal("a held or once-seen computer was touched")
	}
	held = false
	for i := 0; i < unwritableRestartMax; i++ {
		g.set(true)
		want("first look again", acts(), "seen unwritable") // the hold forgot the earlier one
		want("second look", acts(), "stopped unwritable")
		want("down", acts(), "seen down")
		g.set(false)
		want("restart", acts(), "restarted")
	}
	if w.siteH.bootCount() != boots+unwritableRestartMax {
		t.Fatalf("%d restarts", w.siteH.bootCount()-boots)
	}
	g.set(true)
	want("past the bound, first", acts(), "seen unwritable")
	want("past the bound", acts(), "gave up")
	want("still", acts(), "gave up")
	if !w.siteStatus().Running || w.siteH.bootCount() != boots+unwritableRestartMax {
		t.Fatal("restarted past the bound")
	}
	if u := sw.Unsure(); len(u) != 1 || !strings.Contains(u[0].Why, "refuses writes") {
		t.Fatalf("the alarm = %+v", u)
	}
}

func TestAComputerStoppedForItsDiskGivesUpItsAddressUntilItRestarts(t *testing.T) {
	w, g := unwritableWorld(t)
	ctx := context.Background()
	sw := &SiteWatcher{Mover: w.mover}
	if watchActs(ctx, sw); !w.resolves() {
		t.Fatal("setup: a running computer is not bound")
	}
	if got := watchActs(ctx, sw); got != "stopped unwritable" || w.resolves() {
		t.Fatalf("%q, address still bound %v", got, w.resolves())
	}
	g.set(false)
	watchActs(ctx, sw)
	if got := watchActs(ctx, sw); got != "restarted" || !w.resolves() {
		t.Fatalf("%q, address bound %v", got, w.resolves())
	}
}

func TestRingHealthReadsTheDiskRefusal(t *testing.T) {
	for status, body := range map[int]string{200: `{"persistent_disk_refuses_writes":"EROFS"}`, 503: `{"status":"store_stalled","persistent_disk_refuses_writes":"EROFS"}`} {
		if got := parseRingHealth(status, []byte(body)); got.DiskRefusal != "EROFS" {
			t.Errorf("%d %s: %+v", status, body, got)
		}
	}
	if got := parseRingHealth(200, []byte(`{"status":"ready"}`)); got.DiskRefusal != "" {
		t.Errorf("sound guest: %+v", got)
	}
}

// watchActs runs one tick and names what it did.
func watchActs(ctx context.Context, sw *SiteWatcher) string {
	var out []string
	for _, a := range sw.Tick(ctx) {
		if a.Act != "bound" {
			out = append(out, a.Act)
		}
	}
	return strings.Join(out, ",")
}

func TestTheSiteWatchStopsOnlyOnTwoConsecutiveLooksAtAReadOnlyDisk(t *testing.T) {
	w, g := unwritableWorld(t)
	ctx := context.Background()
	sw := &SiteWatcher{Mover: w.mover}
	boots := w.siteH.bootCount()
	untouched := func(step string) {
		t.Helper()
		if !w.siteStatus().Running || w.siteH.bootCount() != boots {
			t.Fatalf("%s: the computer was touched", step)
		}
	}
	// A tick with no answer from the site, between two looks.
	if got := watchActs(ctx, sw); got != "seen unwritable" {
		t.Fatalf("first look: %q", got)
	}
	url := w.client.BaseURL
	w.client.BaseURL = "http://127.0.0.1:1"
	watchActs(ctx, sw)
	w.client.BaseURL = url
	if got := watchActs(ctx, sw); got != "seen unwritable" {
		t.Fatalf("after a silent tick: %q, want a first look", got)
	}
	untouched("silent tick")
	// An I/O error is not this.
	g.errno = "EIO"
	watchActs(ctx, sw)
	watchActs(ctx, sw)
	untouched("EIO")
}

func TestAHoldSetAfterTheLookStopsTheStop(t *testing.T) {
	w, _ := unwritableWorld(t)
	ctx := context.Background()
	asked, holdAfter := 0, 1<<30
	sw := &SiteWatcher{Mover: w.mover, Held: func(string) bool { asked++; return asked > holdAfter }}
	watchActs(ctx, sw)
	// The hold lands after the tick's own look at it, before the stop.
	asked, holdAfter = 0, 1
	watchActs(ctx, sw)
	if !w.siteStatus().Running {
		t.Fatal("a computer held between the look and the stop was stopped")
	}
}

// A guest that does not confirm (its disk recovered, it defers, or it does not
// know the question) is left running, and nothing on it was written.
func TestAGuestThatDoesNotConfirmIsNotStoppedAndNotWrittenTo(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		answer string
	}{
		"its disk takes writes":   {http.StatusOK, `{"status":"writable"}`},
		"it defers":               {http.StatusConflict, `{"error":"x","outcome":"busy","reason":"disk_unwritable_apply_running"}`},
		"it has no such question": {http.StatusMethodNotAllowed, `{"error":"method not allowed"}`},
	} {
		t.Run(name, func(t *testing.T) {
			w, g := unwritableWorld(t)
			ctx := context.Background()
			sw := &SiteWatcher{Mover: w.mover}
			g.status, g.answer = c.status, c.answer
			watchActs(ctx, sw)
			watchActs(ctx, sw)
			if !w.siteStatus().Running || g.asks != 1 || g.marks != 0 || g.clears != 0 {
				t.Fatalf("running %v, asks %d, marks %d, clears %d", w.siteStatus().Running, g.asks, g.marks, g.clears)
			}
			if got := watchActs(ctx, sw); got != "seen unwritable" {
				t.Fatalf("after that: %q, want the looks to start again", got)
			}
		})
	}
}

// An updater state the guest cannot read leaves it running, and the log says
// why at alarm level.
func TestAGuestLeftRunningForAnUnreadableUpdaterStateIsLogged(t *testing.T) {
	w, g := unwritableWorld(t)
	ctx := context.Background()
	g.status, g.answer = http.StatusServiceUnavailable, `{"error":"the persistent disk is read-only, but whether a release apply is running cannot be read: not a directory"}`
	var logged []string
	was := w.mover.Logf
	w.mover.Logf = func(format string, args ...any) {
		logged = append(logged, fmt.Sprintf(format, args...))
		if was != nil {
			was(format, args...)
		}
	}
	sw := &SiteWatcher{Mover: w.mover}
	watchActs(ctx, sw)
	if got := watchActs(ctx, sw); got != "stop failed" {
		t.Fatalf("second look: %q", got)
	}
	for _, line := range logged {
		if strings.HasPrefix(line, "<3>") && strings.Contains(line, "cannot be read") {
			return
		}
	}
	t.Fatalf("no alarm line with the reason: %q", logged)
}

// A computer behind the release, with a read-only disk, is stopped by the watch
// and not refreshed in place in the same tick.
func TestNoRefreshInPlaceRunsWhileTheWatchStopsAnUnwritableGuest(t *testing.T) {
	g, url := newUnwritableGuest(t)
	w := newMoveWorld(t)
	w.tape.head = "h"
	w.siteH.release = "old"
	atGuestAddress(t, url)
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	w.setSiteRelease("release-test")
	w.site.cfg.Marker = httpGuestMarker{}
	ctx := context.Background()
	sw := &SiteWatcher{Mover: w.mover}
	for _, want := range []string{"seen unwritable", "stopped unwritable"} {
		if got := watchActs(ctx, sw); got != want {
			t.Fatalf("acts %q, want only %q", got, want)
		}
	}
	if g.marks != 0 {
		t.Fatalf("the guest was asked to write a marker %d times", g.marks)
	}
}
