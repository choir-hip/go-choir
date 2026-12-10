package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/siteforward"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// Owner ruling R13 (docs/definitions/choir-durable-hosts-2026-12-08.md), the
// rest of the owner's and the operator's acts. The publish, the proposal, the
// package release and the expand ask reached a computer on a site on
// 2026-12-10 (owner_publish_site_test.go); the self-development reads and
// acts, the lifecycle acts, producer reports, the operator's computer reads
// and the diagnostic no-wake read still resolved a URL only (urlOnly) and
// answered computer_on_another_site, or, for a session, read home's stale
// hibernated row for the computer and answered 502 "computer authority
// unavailable". Failure list, each a test below (the same list is in
// docs/changes/2026-12-10-owner-acts-and-operator-reads-on-a-site.md); each of
// 1 to 9 failed on the old code:
//
//  1. a self-development read of a computer on a site (a session, home's row
//     stale and hibernated) reaches the guest through the signed forward,
//     bound to the computer, even when the placement view is cold;
//  2. a self-development act (the owner's rollback) and the package update
//     sync (which also reads the computer's installed list) reach it the same
//     way, the installed read included;
//  3. the replay-completeness probe reaches it;
//  4. every lifecycle act that rewrites guest state (restore,
//     replace-workspace, rematerialize-from-tape, bootstrap-chain) reaches it,
//     never answers with a cold recovery on home, and another owner's act is
//     403 before any placement is read or dial is made;
//  5. a producer report read reaches it;
//  6. the operator's read of a platform computer on a site reaches it, a
//     non-operator is 403 before that, and an operator write (which needs the
//     receipt the forward cannot carry) is refused typed and never sent;
//  7. a key's no-wake diagnostic read and a key's lifecycle act reach it;
//  8. a placement that does not serve the computer here is a typed refusal
//     (nothing is sent) for every one of these acts;
//  9. a local computer's acts are unchanged: its own URL, no site header, no
//     dial, and a stale row is the same 502.

// ownerActsEnv is a computer on site-a whose home row is stale (hibernated, no
// address), as home's vmctl keeps it, with a guest that answers every path.
func ownerActsEnv(t *testing.T) (*pubEnv, *homeRows) {
	t.Helper()
	e := ownerPublishEnv(t)
	e.guest.mu.Lock()
	e.guest.raw = `{"ok":true,"packages":[],"operations":[]}`
	e.guest.mu.Unlock()
	rows := homeRowsFor(e, map[string]map[string]any{
		pubComputer: {"computer_id": pubComputer, "user_id": pubOwner, "desktop_id": "primary", "vm_id": "vm-paper", "state": "hibernated", "kind": "interactive", "epoch": 2},
	})
	return e, rows
}

// homeRows is home's vmctl as the proxy reads it for ownership: one row per
// computer, for the user it belongs to, and the calls vmctl was asked.
type homeRows struct {
	mu    sync.Mutex
	rows  map[string]map[string]any
	paths []string
	srv   *httptest.Server
}

func homeRowsFor(e *pubEnv, rows map[string]map[string]any) *homeRows {
	h := &homeRows{rows: rows}
	front, _ := url.Parse(e.front.URL)
	back := httputil.NewSingleHostReverseProxy(front)
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.paths = append(h.paths, r.URL.Path)
		h.mu.Unlock()
		if r.URL.Path != "/internal/vmctl/lookup" {
			back.ServeHTTP(w, r)
			return
		}
		id, user := r.URL.Query().Get("computer_id"), r.URL.Query().Get("user_id")
		h.mu.Lock()
		row := h.rows[id]
		h.mu.Unlock()
		if row == nil || (user != "" && row["user_id"] != user) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(row)
	}))
	e.t.Cleanup(h.srv.Close)
	e.h.vmctlClient = vmctl.NewClient(h.srv.URL)
	return h
}

func (h *homeRows) asked(part string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range h.paths {
		if strings.Contains(p, part) {
			return true
		}
	}
	return false
}

func (e *pubEnv) ownerDo(user, method, path, body string) *httptest.ResponseRecorder {
	r := e.req(user, path)
	r.Method = method
	if body != "" {
		r.Body = httptestBody(body)
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	e.h.HandleAPI(w, r)
	return w
}

// reached: the guest on the site was sent method path, through a signed forward
// for the computer at its epoch, bound to the computer, and nothing the owner
// holds crossed.
func (e *pubEnv) reached(t *testing.T, method, path, computer, user string) {
	t.Helper()
	e.reachedBound(t, method, path, computer, user, true)
}

// reachedBound is reached; bound says whether the guest is told the computer
// (every /api/computers/<id>/ route is, a proxied /api read is not).
func (e *pubEnv) reachedBound(t *testing.T, method, path, computer, user string, bound bool) {
	t.Helper()
	want := method + " " + path
	e.guest.mu.Lock()
	var got http.Header
	for i, p := range e.guest.paths {
		if p == want {
			got = e.guest.headers[i]
		}
	}
	e.guest.mu.Unlock()
	if got == nil {
		t.Fatalf("the computer on the site never saw %q: saw %v", want, e.guest.seen())
	}
	if bound && got.Get("X-Authenticated-Computer") != computer {
		t.Fatalf("%s reached the guest with X-Authenticated-Computer %q, want %q", want, got.Get("X-Authenticated-Computer"), computer)
	}
	if got.Get("X-Authenticated-User") != user {
		t.Fatalf("%s reached the guest as %q, want %q", want, got.Get("X-Authenticated-User"), user)
	}
	if got.Get("Cookie") != "" || got.Get("Authorization") != "" {
		t.Fatalf("a credential crossed to the guest: %v", got)
	}
	if d := e.dials(); len(d) == 0 {
		t.Fatal("nothing was dialled: the computer was reached some other way")
	}
	e.site.mu.Lock()
	in := append([]http.Header(nil), e.site.incoming...)
	e.site.mu.Unlock()
	if len(in) == 0 {
		t.Fatal("the site saw no forward")
	}
	for _, h := range in {
		if h.Get(siteforward.HeaderComputer) != computer || h.Get(siteforward.HeaderEpoch) != "3" || h.Get(siteforward.HeaderSite) != "site-a" || h.Get(siteforward.HeaderSignature) == "" {
			t.Fatalf("a forward was not for the computer at its epoch: %v", h)
		}
	}
}

func (e *pubEnv) nothingSent(t *testing.T, what string) {
	t.Helper()
	if s := e.guest.seen(); len(s) != 0 {
		t.Fatalf("%s: the computer was reached: %v", what, s)
	}
	if d := e.dials(); len(d) != 0 {
		t.Fatalf("%s: a site was dialled: %v", what, d)
	}
}

func selfDev(id, rest string) string {
	return "/api/computers/" + id + "/self-development/" + rest
}

// 1.
func TestASelfDevelopmentReadOfAComputerOnASiteReachesItThroughTheForward(t *testing.T) {
	e, rows := ownerActsEnv(t)
	for _, cold := range []bool{false, true} {
		if cold {
			// A cold placement view on a host with a stale hibernated home row:
			// the read must refresh the view, not fall back to the stale row.
			e.h.placementRouter().view.mu.Lock()
			e.h.placementRouter().view.fetchedAt = time.Time{}
			e.h.placementRouter().view.mu.Unlock()
		}
		w := e.ownerDo(pubOwner, http.MethodGet, selfDev(pubComputer, "operations"), "")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"operations"`) {
			t.Fatalf("cold=%v self-development read of a computer on a site = %d %s", cold, w.Code, w.Body)
		}
		e.reached(t, http.MethodGet, selfDev(pubComputer, "operations"), pubComputer, pubOwner)
	}
	if !rows.asked("/internal/vmctl/lookup") {
		t.Fatal("ownership was not checked against vmctl")
	}
}

// 2.
func TestASelfDevelopmentActAndThePackageUpdateSyncOfAComputerOnASiteReachIt(t *testing.T) {
	e, _ := ownerActsEnv(t)
	w := e.ownerDo(pubOwner, http.MethodPost, selfDev(pubComputer, "operations/op-1/revert"), `{"reason":"back"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("the owner's revert of a computer on a site = %d %s", w.Code, w.Body)
	}
	e.reached(t, http.MethodPost, selfDev(pubComputer, "operations/op-1/revert"), pubComputer, pubOwner)

	// The update sync reads the computer's installed list, then posts the offers.
	w = e.ownerDo(pubOwner, http.MethodPost, "/api/computers/"+pubComputer+"/packages/updates", "")
	if w.Code != http.StatusOK {
		t.Fatalf("the package update sync of a computer on a site = %d %s", w.Code, w.Body)
	}
	e.reached(t, http.MethodGet, "/api/packages/installed", pubComputer, pubOwner)
	e.reached(t, http.MethodPost, "/api/computers/"+pubComputer+"/packages/updates", pubComputer, pubOwner)
}

// 3.
func TestTheReplayCompletenessProbeOfAComputerOnASiteReachesIt(t *testing.T) {
	e, _ := ownerActsEnv(t)
	w := e.ownerDo(pubOwner, http.MethodGet, selfDev(pubComputer, "replay-completeness"), "")
	if w.Code != http.StatusOK {
		t.Fatalf("replay completeness of a computer on a site = %d %s", w.Code, w.Body)
	}
	e.reached(t, http.MethodGet, selfDev(pubComputer, "replay-completeness"), pubComputer, pubOwner)
}

// 4.
func TestTheLifecycleActsOnAComputerOnASiteReachItAndWrongOwnersAreRefusedFirst(t *testing.T) {
	for _, act := range []string{"restore", "replace-workspace", "rematerialize-from-tape", "bootstrap-chain"} {
		t.Run(act, func(t *testing.T) {
			e, rows := ownerActsEnv(t)
			path := "/api/computers/" + pubComputer + "/lifecycle/" + act

			// Another owner's act is refused before any placement is read.
			w := e.ownerDo("someone-else", http.MethodPost, path, `{}`)
			if w.Code != http.StatusForbidden {
				t.Fatalf("another owner's %s = %d %s", act, w.Code, w.Body)
			}
			e.nothingSent(t, "another owner's "+act)

			w = e.ownerDo(pubOwner, http.MethodPost, path, `{}`)
			if w.Code != http.StatusOK {
				t.Fatalf("%s of a computer on a site = %d %s", act, w.Code, w.Body)
			}
			e.reached(t, http.MethodPost, path, pubComputer, pubOwner)
			// A computer on a site is never cold-recovered through home's vmctl.
			if rows.asked("cold-recover") || rows.asked("computer-version-routes") {
				t.Fatalf("%s of a computer on a site asked home's vmctl to cold-recover it: %v", act, rows.paths)
			}
		})
	}
}

// 5.
func TestAProducerReportReadOfAComputerOnASiteReachesIt(t *testing.T) {
	e, _ := ownerActsEnv(t)
	path := "/api/computers/" + pubComputer + "/lifecycle/producer-reports"
	w := e.ownerDo(pubOwner, http.MethodGet, path, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("producer reports of a computer on a site = %d %s", w.Code, w.Body)
	}
	e.reached(t, http.MethodGet, path, pubComputer, pubOwner)
	w = e.ownerDo("someone-else", http.MethodGet, path, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("another owner's producer reports = %d %s", w.Code, w.Body)
	}
}

// operatorSiteEnv is the paper (a platform computer) on site-a, home's row for
// it stale, an operator account corpusd admits, and a guest that answers every
// path.
func operatorSiteEnv(t *testing.T) *pubEnv {
	t.Helper()
	e := newPubEnv(t)
	e.guest.mu.Lock()
	e.guest.raw = `{"policy":"ok"}`
	e.guest.mu.Unlock()
	e.site.runs(paperComputer, 3)
	e.setRows(routerSites, row(paperComputer, "site-a", "placed", 3))
	e.refresh()
	e.routerEnv.mu.Lock()
	e.elsewhere[paperOwner] = &vmctl.PlacedElsewhereError{ComputerID: paperComputer, SiteID: "site-a", Epoch: 3, State: "placed"}
	e.routerEnv.mu.Unlock()
	homeRowsFor(e, map[string]map[string]any{
		paperComputer: {"computer_id": paperComputer, "user_id": paperOwner, "desktop_id": "primary", "vm_id": "vm-paper", "state": "hibernated", "kind": "interactive", "epoch": 2},
	})
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(platform.PlatformOperatorCheck{Operator: r.URL.Query().Get("user_id") == opAccount})
	}))
	t.Cleanup(corpusd.Close)
	e.h.cfg.CorpusdURL = corpusd.URL
	return e
}

// 6.
func TestAnOperatorReadOfAPlatformComputerOnASiteReachesItAndWritesAreRefused(t *testing.T) {
	e := operatorSiteEnv(t)
	get := policyURL(paperComputer)

	// A non-operator is refused before any placement is read.
	if w := e.ownerDo(otherAccount, http.MethodGet, get, ""); w.Code != http.StatusForbidden {
		t.Fatalf("a non-operator's read = %d %s", w.Code, w.Body)
	}
	e.nothingSent(t, "a non-operator's read")

	w := e.ownerDo(opAccount, http.MethodGet, get, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"policy":"ok"`) {
		t.Fatalf("the operator's read of a platform computer on a site = %d %s", w.Code, w.Body)
	}
	e.reached(t, http.MethodGet, policyGuest, paperComputer, paperOwner)

	// A write needs the operator's receipt on the computer's tape, and the
	// marker that asks for it does not cross the forward: refused typed, and
	// nothing is sent (not even the probe).
	before := len(e.guest.seen())
	w = e.ownerDo(opAccount, http.MethodPut, get, "# edited\n")
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), routeKindOtherSite) {
		t.Fatalf("an operator write to a computer on a site = %d %s, want the typed other-site refusal", w.Code, w.Body)
	}
	if after := e.guest.seen(); len(after) != before {
		t.Fatalf("a refused operator write reached the computer: %v", after[before:])
	}
}

// 7.
func TestAKeysDiagnosticReadAndLifecycleActOnAComputerOnASiteReachIt(t *testing.T) {
	e, _ := ownerActsEnv(t)
	e.h.SetAPIKeyValidator(opKeys{"choir_sk_site": {ID: "k-site", UserID: pubOwner, Scopes: []string{"admin"}, ComputerID: pubComputer}})
	key := func(r *http.Request) { r.Header.Set("Authorization", "Bearer choir_sk_site") }

	// The data-volume diagnostic never wakes: it reaches the site's computer
	// as a read on a forward, home's row being stale and hibernated.
	r := httptest.NewRequest(http.MethodGet, "/api/runtime/observability?data_volume=detail", nil)
	key(r)
	w := httptest.NewRecorder()
	e.h.HandleAPI(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("the diagnostic read of a computer on a site = %d %s", w.Code, w.Body)
	}
	e.reachedBound(t, http.MethodGet, "/api/runtime/observability", pubComputer, pubOwner, false)

	path := "/api/computers/" + pubComputer + "/lifecycle/replace-workspace"
	r = httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`))
	r.Header.Set("Content-Type", "application/json")
	key(r)
	w = httptest.NewRecorder()
	e.h.HandleAPI(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("a key's replace-workspace of a computer on a site = %d %s", w.Code, w.Body)
	}
	e.reached(t, http.MethodPost, path, pubComputer, pubOwner)
}

// 8.
func TestAPlacementThatDoesNotServeTheComputerRefusesEveryActTyped(t *testing.T) {
	e, rows := ownerActsEnv(t)
	// The site's row says the computer is moving away: nothing may be sent.
	e.setRows(routerSites, row(pubComputer, "site-a", "moving", 3))
	e.refresh()
	cases := []struct{ method, path, body string }{
		{http.MethodGet, selfDev(pubComputer, "operations"), ""},
		{http.MethodPost, selfDev(pubComputer, "operations/op-1/revert"), `{}`},
		{http.MethodGet, selfDev(pubComputer, "replay-completeness"), ""},
		{http.MethodPost, "/api/computers/" + pubComputer + "/lifecycle/replace-workspace", `{}`},
		{http.MethodPost, "/api/computers/" + pubComputer + "/lifecycle/rematerialize-from-tape", ""},
		{http.MethodPost, "/api/computers/" + pubComputer + "/lifecycle/bootstrap-chain", `{}`},
		{http.MethodGet, "/api/computers/" + pubComputer + "/lifecycle/producer-reports", ""},
	}
	for _, c := range cases {
		w := e.ownerDo(pubOwner, c.method, c.path, c.body)
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s with a moving placement = %d %s, want a typed 503", c.method, c.path, w.Code, w.Body)
		}
		e.nothingSent(t, c.method+" "+c.path)
	}
	// Not even the cold recovery the rematerialize act falls back to on a
	// computer that is not here: it runs on home's vmctl.
	if rows.asked("cold-recover") || rows.asked("computer-version-routes") {
		t.Fatalf("a refused act asked home's vmctl to cold-recover: %v", rows.paths)
	}
}

// 9.
func TestALocalComputersOwnerActsAreUnchanged(t *testing.T) {
	e := newPubEnv(t)
	e.local.mu.Lock()
	e.local.raw = `{"ok":true,"packages":[]}`
	e.local.mu.Unlock()
	e.setRows(routerSites, row(pubComputer, "node-b", "placed", 1))
	e.refresh()
	homeRowsFor(e, map[string]map[string]any{
		pubComputer: {"computer_id": pubComputer, "user_id": pubOwner, "desktop_id": "primary", "vm_id": "vm-home", "state": "active", "kind": "interactive", "epoch": 1,
			"computer_url": e.local.srv.URL},
	})

	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, selfDev(pubComputer, "operations"), ""},
		{http.MethodPost, selfDev(pubComputer, "operations/op-1/revert"), `{}`},
		{http.MethodGet, selfDev(pubComputer, "replay-completeness"), ""},
		{http.MethodPost, "/api/computers/" + pubComputer + "/lifecycle/replace-workspace", `{}`},
		{http.MethodPost, "/api/computers/" + pubComputer + "/lifecycle/bootstrap-chain", `{}`},
		{http.MethodGet, "/api/computers/" + pubComputer + "/lifecycle/producer-reports", ""},
	} {
		w := e.ownerDo(pubOwner, c.method, c.path, c.body)
		if w.Code != http.StatusOK {
			t.Fatalf("local %s %s = %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
	if d := e.dials(); len(d) != 0 {
		t.Fatalf("a local owner act dialled a site: %v", d)
	}
	e.local.mu.Lock()
	hs := e.local.headers
	e.local.mu.Unlock()
	if len(hs) != 6 {
		t.Fatalf("the local computer saw %d requests, want 6", len(hs))
	}
	for _, h := range hs {
		if h.Get("X-Authenticated-Computer") != pubComputer || h.Get("X-Authenticated-User") != pubOwner {
			t.Fatalf("a local read lost its binding: %v", h)
		}
		for _, k := range siteforward.Headers {
			if h.Get(k) != "" {
				t.Fatalf("a local read carried the site header %s", k)
			}
		}
	}

	// A stale row (not active) is the same refusal as before: 502, no read.
	e2, _ := ownerActsEnv(t)
	e2.setRows(routerSites, row(pubComputer, "node-b", "placed", 1))
	e2.refresh()
	w := e2.ownerDo(pubOwner, http.MethodGet, selfDev(pubComputer, "operations"), "")
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "computer authority unavailable") {
		t.Fatalf("a local computer that is not active = %d %s, want 502 computer authority unavailable", w.Code, w.Body)
	}
	e2.nothingSent(t, "a local computer that is not active")
}
