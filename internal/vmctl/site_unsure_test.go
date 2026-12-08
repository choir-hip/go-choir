package vmctl

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
)

// Nothing alerted while a computer on a site was neither up nor proven down for
// two and a half hours (docs/problems/a-deploy-left-a-computer-on-a-site-down-and-nothing-brought-it-back-2026-12-08.md).
// Failure list for the alert (C), written before the code. N is
// SiteUnsureLooks = 5: the watcher acts on two looks, and a site's controller
// restart for a deploy takes about one, so five consecutive looks (five minutes
// at the watcher's interval) is more than twice the restart rule and past any
// deploy.
//
//	C1 a computer the site cannot say anything about (unknown) on SiteUnsureLooks
//	   consecutive looks is reported by the watcher (Unsure), and on fewer is not
//	C2 a site that does not answer counts the same for each computer placed there
//	C3 one look at an up computer, or a computer proven down, clears the count
//	C4 a computer proven down is not "unsure" (the restart rule and the
//	   SITE-COMPUTER-DOWN line own it), nor one down by instruction
//	C5 a row that leaves the watch (marked by a move) leaves the count
//	C6 vmctl's /health carries the count as site_computers_unsure
//	C7 the internal route lists the computers (id, site, epoch, looks, why), and
//	   refuses a caller that is not internal
//	C8 a watcher that cannot read home (not ready) reports nothing

func makeUntracked(w *moveWorld) {
	w.siteH.mu.Lock()
	delete(w.siteH.vms, testVM)
	w.siteH.orphans[testVM] = true
	w.siteH.mu.Unlock()
}

func tickN(sw *SiteWatcher, n int) {
	for i := 0; i < n; i++ {
		sw.Tick(context.Background())
	}
}

func TestAComputerTheSiteCannotSayIsReportedAfterNLooks(t *testing.T) { // C1
	w, sw := watchWorld(t)
	makeUntracked(w)
	tickN(sw, SiteUnsureLooks-1)
	if got := sw.Unsure(); len(got) != 0 {
		t.Fatalf("after %d looks: %+v", SiteUnsureLooks-1, got)
	}
	tickN(sw, 1)
	got := sw.Unsure()
	if len(got) != 1 || got[0].ComputerID != testComputer || got[0].Site != "node-a" || got[0].Looks != SiteUnsureLooks || got[0].Why == "" {
		t.Fatalf("after %d looks: %+v", SiteUnsureLooks, got)
	}
}

func TestASiteThatDoesNotAnswerCountsForItsComputers(t *testing.T) { // C2
	w, sw := watchWorld(t)
	w.srv.Close()
	tickN(sw, SiteUnsureLooks)
	if got := sw.Unsure(); len(got) != 1 || !strings.Contains(got[0].Why, "answer") {
		t.Fatalf("unsure = %+v", got)
	}
}

func TestOneGoodLookClearsTheCount(t *testing.T) { // C3
	w, sw := watchWorld(t)
	makeUntracked(w)
	tickN(sw, SiteUnsureLooks)
	if len(sw.Unsure()) != 1 {
		t.Fatal("not reported")
	}
	w.siteH.mu.Lock()
	delete(w.siteH.orphans, testVM)
	w.siteH.mu.Unlock()
	tickN(sw, 1) // the site proves it down: not unsure
	if got := sw.Unsure(); len(got) != 0 {
		t.Fatalf("after a proven look: %+v", got)
	}
}

func TestAComputerProvenDownIsNotUnsure(t *testing.T) { // C4
	w, sw := watchWorld(t)
	w.siteH.die(testVM)
	tickN(sw, 1)
	if got := sw.Unsure(); len(got) != 0 {
		t.Fatalf("a proven-down computer is unsure: %+v", got)
	}
}

func TestARowThatLeavesTheWatchLeavesTheCount(t *testing.T) { // C5
	w, sw := watchWorld(t)
	makeUntracked(w)
	tickN(sw, SiteUnsureLooks)
	if _, err := w.db.ExecContext(context.Background(), `UPDATE placements SET stuck = 'failed@copy' WHERE computer_id = $1`, testComputer); err != nil {
		t.Fatal(err)
	}
	tickN(sw, 1)
	if got := sw.Unsure(); len(got) != 0 {
		t.Fatalf("a marked row is still counted: %+v", got)
	}
}

func unsureHandler(t *testing.T, w *moveWorld, sw *SiteWatcher) *Handler {
	h := moveHandler(t, w)
	h.SetSiteWatcher(sw)
	return h
}

func TestHealthCarriesTheUnsureCount(t *testing.T) { // C6
	w, sw := watchWorld(t)
	h := unsureHandler(t, w, sw)
	count := func() int {
		rec := httptest.NewRecorder()
		h.HandleHealth(rec, httptest.NewRequest("GET", "/health", nil))
		var body struct {
			N int `json:"site_computers_unsure"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%v: %s", err, rec.Body)
		}
		return body.N
	}
	if n := count(); n != 0 {
		t.Fatalf("count = %d, want 0", n)
	}
	makeUntracked(w)
	tickN(sw, SiteUnsureLooks)
	if n := count(); n != 1 {
		t.Fatalf("count = %d, want 1", n)
	}
}

func TestTheUnsureRouteNamesTheComputersAndRefusesOthers(t *testing.T) { // C7
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w, sw := watchWorld(t)
	h := unsureHandler(t, w, sw)
	makeUntracked(w)
	tickN(sw, SiteUnsureLooks)
	mux := http.NewServeMux()
	mux.HandleFunc("/internal/vmctl/site-computers/unsure", h.HandleSiteComputersUnsure)
	get := func(remote string, withToken bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/internal/vmctl/site-computers/unsure", nil)
		req.RemoteAddr = remote
		if withToken {
			req.Header.Set(hostauth.Header, opToken)
		}
		rec := httptest.NewRecorder()
		hostauth.Middleware(mux).ServeHTTP(rec, req)
		return rec
	}
	rec := get("127.0.0.1:5000", true)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), testComputer) || !strings.Contains(rec.Body.String(), `"count":1`) {
		t.Fatalf("route = %d %s", rec.Code, rec.Body)
	}
	if rec := get("127.0.0.1:5000", false); rec.Code == http.StatusOK {
		t.Fatalf("no credential = %d", rec.Code)
	}
	if rec := get("203.0.113.9:5000", true); rec.Code == http.StatusOK {
		t.Fatalf("a caller that is not on the host = %d", rec.Code)
	}
}

func TestAWatcherThatCannotActKeepsItsCountsAcrossTheBadTick(t *testing.T) { // C8
	w, sw := watchWorld(t)
	makeUntracked(w)
	tickN(sw, SiteUnsureLooks)
	if len(sw.Unsure()) != 1 {
		t.Fatal("not reported")
	}
	w.mover.Ready = func() error { return context.DeadlineExceeded }
	tickN(sw, 2)
	if got := sw.Unsure(); len(got) != 1 {
		t.Fatalf("a tick that learned nothing changed the count: %+v", got)
	}
	w.mover.Ready = nil
	tickN(sw, 1)
	if got := sw.Unsure(); len(got) != 1 || got[0].Looks != SiteUnsureLooks+1 {
		t.Fatalf("after the bad ticks: %+v", got)
	}
}

func TestAComputerDownByInstructionIsNotUnsure(t *testing.T) { // C10
	w, sw := watchWorld(t)
	ctx := context.Background()
	if err := w.client.Stop(ctx, w.comp, w.row().Epoch); err != nil {
		t.Fatal(err)
	}
	tickN(sw, SiteUnsureLooks+2)
	if got := sw.Unsure(); len(got) != 0 {
		t.Fatalf("a computer stopped by instruction is counted: %+v", got)
	}
}

func TestAComputerTheWatcherGaveUpOnIsCountedWithItsReason(t *testing.T) { // C11
	w, sw := watchWorld(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	w.mover.Now = func() time.Time { return now }
	sw.MaxRestarts, sw.Window = 2, time.Hour
	for i := 0; i < 2; i++ {
		w.siteH.die(testVM)
		sw.Tick(ctx)
		sw.Tick(ctx)
		now = now.Add(time.Minute)
	}
	w.siteH.die(testVM)
	sw.Tick(ctx)
	if got := actsOf(sw.Tick(ctx)); got != "gave up;" {
		t.Fatalf("acts = %q", got)
	}
	u := sw.Unsure()
	if len(u) != 1 || u[0].ComputerID != testComputer || !strings.Contains(u[0].Why, "stopped restarting") {
		t.Fatalf("after giving up: %+v", u)
	}
	// Once the window has passed the watcher restarts it and the entry goes.
	now = now.Add(2 * time.Hour)
	sw.Tick(ctx)
	sw.Tick(ctx)
	if got := sw.Unsure(); len(got) != 0 {
		t.Fatalf("after a restart: %+v", got)
	}
}

func TestAGaveUpComputerThatAnOperatorStopsIsNoLongerCounted(t *testing.T) { // C11
	w, sw := watchWorld(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	w.mover.Now = func() time.Time { return now }
	sw.MaxRestarts, sw.Window = 1, time.Hour
	w.siteH.die(testVM)
	sw.Tick(ctx)
	sw.Tick(ctx) // restarted
	w.siteH.die(testVM)
	sw.Tick(ctx)
	sw.Tick(ctx) // gave up
	if len(sw.Unsure()) != 1 {
		t.Fatalf("not counted after giving up: %+v", sw.Unsure())
	}
	if err := w.client.Stop(ctx, w.comp, w.row().Epoch); err != nil {
		t.Fatal(err)
	}
	sw.Tick(ctx)
	if got := sw.Unsure(); len(got) != 0 {
		t.Fatalf("stopped by instruction but still counted: %+v", got)
	}
}

func TestAGaveUpComputerWhoseSiteGoesSilentStaysCounted(t *testing.T) { // C11
	w, sw := watchWorld(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	w.mover.Now = func() time.Time { return now }
	sw.MaxRestarts, sw.Window = 1, time.Hour
	w.siteH.die(testVM)
	sw.Tick(ctx)
	sw.Tick(ctx)
	w.siteH.die(testVM)
	sw.Tick(ctx)
	sw.Tick(ctx) // gave up
	w.srv.Close()
	sw.Tick(ctx)
	got := sw.Unsure()
	if len(got) != 1 || !strings.Contains(got[0].Why, "stopped restarting") {
		t.Fatalf("a silent site cleared the give-up: %+v", got)
	}
}
