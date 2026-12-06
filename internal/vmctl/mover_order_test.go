package vmctl

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Stack B review. The failure list, written first:
//
//  1. the binding exists before the guest's address-only calls can arrive: it is made
//     the moment the target's start returns, before the guest is healthy;
//  2. a bind of the same computer, epoch and address is success; a rebooted target
//     with a different address replaces the old binding;
//  4. an abandon's rebind failure is typed and re-running abandon finishes it;
//  5. a reported address that is loopback, unspecified, multicast or outside the site's
//     declared pools is a typed stuck kind whose exit is resume;
//  6. a stopped guest's binding is released before the stop, never after.

type unhealthyAfterStart struct {
	MoveEndpoint
	w        *moveWorld
	started  bool
	polls    int
	boundAt2 bool
}

func (u *unhealthyAfterStart) Start(ctx context.Context, spec StartSpec) error {
	u.started = true
	return u.MoveEndpoint.Start(ctx, spec)
}

func (u *unhealthyAfterStart) Status(ctx context.Context, c MoveComputer, e int64) (EndpointStatus, error) {
	st, err := u.MoveEndpoint.Status(ctx, c, e)
	if u.started && u.polls < 3 {
		u.polls++
		st.Healthy = false
		if u.polls == 2 {
			u.boundAt2 = u.w.resolves() // the guest is up and not yet healthy: home must know it
		}
	}
	return st, err
}

func TestTheGuestIsBoundBeforeItIsHealthy(t *testing.T) {
	w := newMoveWorld(t)
	w.tape.head = "h"
	u := &unhealthyAfterStart{MoveEndpoint: w.client, w: w}
	w.wrapped["node-a"] = u
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	if !u.boundAt2 {
		t.Fatal("the guest ran and was not yet healthy while home did not know its address: its first address-only calls would be refused")
	}
}

func TestABindOfTheSameComputerEpochAndAddressIsSuccessAndANewAddressReplacesTheOld(t *testing.T) {
	ctx := context.Background()
	w := newMoveWorld(t)
	w.tape.head = "h"
	w.mover.hook = func(s string) error {
		if s == StepBind {
			return errCrashed
		}
		return nil
	}
	_, _ = w.move()
	w.mover.hook = nil
	row := w.row()
	if !w.resolves() {
		t.Fatal("not bound at the crash")
	}
	// The same bind again (a resume) is success, never ErrAddressHeld.
	if err := w.store.BindSiteGuest(ctx, placement.SiteGuest{SiteID: "node-a", Address: guestAddr, ComputerID: testComputer, Epoch: row.Epoch}); err != nil {
		t.Fatalf("a repeated bind: %v", err)
	}
	// The target rebooted and came up with another address at the same epoch.
	w.siteH.mu.Lock()
	w.siteH.vms[testVM].HostURL = "http://10.200.0.9:8080"
	w.siteH.mu.Unlock()
	if _, err := w.mover.Resume(ctx, testComputer, row.Epoch, MoveRequest{}); err != nil {
		t.Fatal(err)
	}
	if w.resolves() {
		t.Fatal("the old address still resolves to the computer after it came up elsewhere")
	}
	if _, err := w.store.ResolveRelayed(ctx, "node-a", "10.200.0.9"); err != nil {
		t.Fatalf("the new address does not resolve: %v", err)
	}
}

func TestAnAbandonsRebindFailureIsTypedAndRerunningItFinishes(t *testing.T) {
	ctx := context.Background()
	w := newMoveWorld(t)
	w.tape.head = "h"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	w.home.startErr = errors.New("home cannot start")
	_, err := w.mover.Move(ctx, MoveRequest{ComputerID: testComputer, TargetSite: placement.DefaultHomeSiteID, ExpectedEpoch: w.row().Epoch})
	w.failedAt(StepStart, err)
	// Another computer, placed on node-a, takes the address the restarted source will have.
	row := w.row()
	if _, _, err := w.store.Ensure(ctx, "computer-squat", "node-a"); err != nil {
		t.Fatal(err)
	}
	holdOther := func() {
		if err := w.store.BindSiteGuest(ctx, placement.SiteGuest{SiteID: "node-a", Address: guestAddr, ComputerID: "computer-squat", Epoch: 1}); err != nil {
			t.Fatal(err)
		}
	}
	w.wrapped["node-a"] = &afterStart{MoveEndpoint: w.client, after: holdOther}
	_, err = w.mover.Abandon(ctx, testComputer, row.Epoch)
	if !errors.Is(err, placement.ErrAddressHeld) {
		t.Fatalf("an abandon whose rebind is refused = %v, want ErrAddressHeld", err)
	}
	p := w.row()
	if p.State != placement.StatePlaced || p.Stuck != placement.StuckMark(placement.StuckAbandoning, "restart") {
		t.Fatalf("row = %+v, want placed abandoning@restart", p)
	}
	if err := w.store.ReleaseSiteGuests(ctx, "computer-squat"); err != nil {
		t.Fatal(err)
	}
	delete(w.wrapped, "node-a")
	if _, err := w.mover.Abandon(ctx, testComputer, p.Epoch); err != nil {
		t.Fatalf("re-running the abandon: %v", err)
	}
	if q := w.row(); q.Stuck != "" || !w.resolves() {
		t.Fatalf("%+v resolves %v", q, w.resolves())
	}
}

type afterStart struct {
	MoveEndpoint
	after func()
}

func (a *afterStart) Start(ctx context.Context, spec StartSpec) error {
	err := a.MoveEndpoint.Start(ctx, spec)
	a.after()
	return err
}

func TestAnAddressThatIsNotAGuestAddressIsATypedStuckWithOneExit(t *testing.T) {
	ctx := context.Background()
	for name, setup := range map[string]func(w *moveWorld){
		"loopback":    func(w *moveWorld) { w.siteH.addr = "127.0.0.1" },
		"unspecified": func(w *moveWorld) { w.siteH.addr = "0.0.0.0" },
		"multicast":   func(w *moveWorld) { w.siteH.addr = "224.0.0.5" },
		"outside the site's declared pools": func(w *moveWorld) {
			if _, err := w.db.ExecContext(ctx, `UPDATE sites SET capacity = '{"guest_pools":["10.208.0.0/13"]}' WHERE site_id = 'node-a'`); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newMoveWorld(t)
			w.tape.head = "h"
			setup(w)
			_, err := w.move()
			w.failedAt(StepStart, err)
			p := w.row()
			if p.State != placement.StateMoving || p.Stuck != placement.StuckMark(placement.StuckAddressRefused, StepStart) {
				t.Fatalf("row = %+v, want moving address_refused@start", p)
			}
			if w.resolves() {
				t.Fatal("a refused address was bound")
			}
			// The exit: the site is fixed (here: the address and the pools), then resume.
			w.siteH.addr = ""
			if _, err := w.db.ExecContext(ctx, `UPDATE sites SET capacity = '{}' WHERE site_id = 'node-a'`); err != nil {
				t.Fatal(err)
			}
			w.siteH.mu.Lock()
			w.siteH.vms[testVM].HostURL = "http://10.200.0.2:8080"
			w.siteH.mu.Unlock()
			if _, err := w.mover.Resume(ctx, testComputer, p.Epoch, MoveRequest{}); err != nil {
				t.Fatalf("resume: %v", err)
			}
			if q := w.row(); q.SiteID != "node-a" || q.Stuck != "" {
				t.Fatalf("%+v", q)
			}
		})
	}
}

type holdProbe struct {
	MoveEndpoint
	w           *moveWorld
	boundAtHold bool
}

func (h *holdProbe) QuiesceAndHold(ctx context.Context, c MoveComputer, e, m int64, busy bool) (ImageInfo, error) {
	h.boundAtHold = h.w.resolves()
	return h.MoveEndpoint.QuiesceAndHold(ctx, c, e, m, busy)
}

func TestAStoppedGuestsBindingIsReleasedBeforeTheStopNotAfter(t *testing.T) {
	ctx := context.Background()
	w := newMoveWorld(t)
	w.tape.head = "h"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	probe := &holdProbe{MoveEndpoint: w.client, w: w}
	w.wrapped["node-a"] = probe
	_, _ = w.mover.Move(ctx, MoveRequest{ComputerID: testComputer, TargetSite: placement.DefaultHomeSiteID, ExpectedEpoch: w.row().Epoch})
	if probe.boundAtHold {
		t.Fatal("the binding was still live when the guest was stopped: a failed release after the stop would leave an address a successor may reuse bound to a stopped computer")
	}
}

func TestTheStuckRouteNamesOnlyRowsThatNeedAnOperator(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := newMoveWorld(t)
	w.tape.head = "h"
	reached, release, a := w.blockAt(StepRouteLag)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = a.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: 1})
	}()
	<-reached
	h := moveHandler(t, w)
	mux := http.NewServeMux()
	mux.HandleFunc("/internal/vmctl/cold-moves/stuck", h.HandleColdMovesStuck)
	get := func() (int, string) {
		req := httptest.NewRequest("GET", "/internal/vmctl/cold-moves/stuck", nil)
		req.RemoteAddr = "127.0.0.1:5000"
		req.Header.Set(hostauth.Header, opToken)
		rec := httptest.NewRecorder()
		hostauth.Middleware(mux).ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	if code, body := get(); code != http.StatusOK || strings.Contains(body, testComputer) {
		t.Fatalf("a healthy move in flight is named: %d %s", code, body)
	}
	close(release)
	<-done
	// A dead move is named.
	w2 := newMoveWorld(t)
	w2.mover.hook = func(s string) error {
		if s == StepRouteLag {
			return errCrashed
		}
		return nil
	}
	_, _ = w2.move()
	h2 := moveHandler(t, w2)
	mux2 := http.NewServeMux()
	mux2.HandleFunc("/internal/vmctl/cold-moves/stuck", h2.HandleColdMovesStuck)
	req := httptest.NewRequest("GET", "/internal/vmctl/cold-moves/stuck", nil)
	req.RemoteAddr = "127.0.0.1:5000"
	req.Header.Set(hostauth.Header, opToken)
	rec := httptest.NewRecorder()
	hostauth.Middleware(mux2).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), testComputer) {
		t.Fatalf("a dead move is not named: %d %s", rec.Code, rec.Body)
	}
	// And only an internal caller reads it.
	req = httptest.NewRequest("GET", "/internal/vmctl/cold-moves/stuck", nil)
	req.RemoteAddr = "10.200.0.2:5000"
	rec = httptest.NewRecorder()
	hostauth.Middleware(mux2).ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatal("a guest read the stuck rows")
	}
}
