package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/siteforward"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// Owner ruling R13 (docs/definitions/choir-durable-hosts-2026-12-08.md): a
// computer's abilities do not depend on which server carries it. P1 made a
// computer's own story publish work from a site; the owner's own acts on the
// same computer still answered computer_on_another_site, because they resolved
// a URL only (urlOnly) where the guest path resolved a route. Failure list,
// each a test below (the same list is in
// docs/changes/2026-12-10-owner-publishing-from-a-site.md):
//
//  1. the owner's Texture publish (POST /api/platform/texture/publications) of
//     a computer on a site publishes, in mode owner, with every read a signed
//     forward for that computer at its placement epoch, made as the owner;
//  2. the opinion publish (POST /api/platform/texture/opinions) likewise, in
//     mode opinion;
//  3. the revision proposal (POST /api/platform/publications/<id>/proposals) reads the
//     document through the same forward;
//  4. the owned-computer route the package publish, the listing act, the force
//     request and the verifier repin take (host_calls.go) reaches a computer on
//     a site through the signed forward, for a session and for a key;
//  5. a local computer's owner publish is unchanged: no dial, no site header;
//  6. a reader's expand ask reaches the paper (platform_expand.go) on a site
//     through the same forward, made as the story's owner.

func ownerPublishEnv(t *testing.T) *pubEnv {
	t.Helper()
	e := newPubEnv(t)
	e.routerEnv.mu.Lock()
	// vmctl's resolve for the owner says the computer is placed elsewhere, as
	// home's vmctl does for a computer on a site.
	e.elsewhere[pubOwner] = &vmctl.PlacedElsewhereError{ComputerID: pubComputer, SiteID: "site-a", Epoch: 3, State: "placed"}
	e.routerEnv.mu.Unlock()
	return e
}

func (e *pubEnv) ownerPost(path, body string) *httptest.ResponseRecorder {
	r := e.req(pubOwner, path)
	r.Method = http.MethodPost
	r.Body = httptestBody(body)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.h.HandleAPI(w, r)
	return w
}

func httptestBody(s string) *readCloser { return &readCloser{strings.NewReader(s)} }

type readCloser struct{ *strings.Reader }

func (readCloser) Close() error { return nil }

// everyForwardIsForTheComputer: the site saw only signed forwards for the
// computer at its epoch, made as the owner, with no session.
func (e *pubEnv) everyForwardIsForTheComputer(t *testing.T, min int) {
	t.Helper()
	if d := e.dials(); len(d) == 0 {
		t.Fatal("nothing was dialled: the computer was reached some other way")
	}
	e.site.mu.Lock()
	in := append([]http.Header(nil), e.site.incoming...)
	e.site.mu.Unlock()
	if len(in) < min {
		t.Fatalf("the site saw %d forwards, want at least %d", len(in), min)
	}
	for _, h := range in {
		if h.Get(siteforward.HeaderComputer) != pubComputer || h.Get(siteforward.HeaderEpoch) != "3" || h.Get(siteforward.HeaderSite) != "site-a" || h.Get(siteforward.HeaderSignature) == "" {
			t.Fatalf("a forward was not for the computer at its epoch: %v", h)
		}
		if h.Get("X-Authenticated-User") != pubOwner {
			t.Fatalf("a read was made as %q, want the owner", h.Get("X-Authenticated-User"))
		}
		if h.Get("Cookie") != "" || h.Get("Authorization") != "" {
			t.Fatalf("a session crossed to the site: %v", h)
		}
	}
}

// 1.
func TestTheOwnersPublishOfAComputerOnASitePublishes(t *testing.T) {
	e := ownerPublishEnv(t)
	w := e.ownerPost("/api/platform/texture/publications", `{"doc_id":"doc-story","revision_id":"rev-2"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("owner publish of a computer on a site = %d %s", w.Code, w.Body)
	}
	posts := e.posted()
	if len(posts) != 1 {
		t.Fatalf("posts = %+v", posts)
	}
	p := posts[0]
	if p.OwnerID != pubOwner || p.SourceDocID != "doc-story" || p.SourceRevisionID != "rev-2" || p.PublishMode != platform.PublishModeOwner || p.Content != "The harbor reopens Monday." {
		t.Fatalf("the publication is not the owner's: %+v", p)
	}
	e.everyForwardIsForTheComputer(t, 3)
	select {
	case who := <-e.guest.notices:
		if who != pubOwner {
			t.Fatalf("notice as %q", who)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the published notice never reached the computer on the site")
	}
}

// 2.
func TestTheOpinionPublishOfAComputerOnASitePublishes(t *testing.T) {
	e := ownerPublishEnv(t)
	w := e.ownerPost("/api/platform/texture/opinions", `{"doc_id":"doc-story","revision_id":"rev-2"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("opinion publish of a computer on a site = %d %s", w.Code, w.Body)
	}
	posts := e.posted()
	if len(posts) != 1 || posts[0].PublishMode != platform.PublishModeOpinion || posts[0].OwnerID != pubOwner {
		t.Fatalf("posts = %+v", posts)
	}
	e.everyForwardIsForTheComputer(t, 2)
}

// 3.
func TestTheProposalOfAComputerOnASiteReadsThroughTheForward(t *testing.T) {
	e := ownerPublishEnv(t)
	w := e.ownerPost("/api/platform/publications/pub-1/proposals", `{"doc_id":"doc-story","revision_id":"rev-2"}`)
	if body := w.Body.String(); strings.Contains(body, routeKindOtherSite) {
		t.Fatalf("the proposal refused a computer on a site: %d %s", w.Code, body)
	}
	seen := e.guest.seen()
	if len(seen) < 2 || seen[0] != "GET /api/texture/documents/doc-story" || seen[1] != "GET /api/texture/revisions/rev-2" {
		t.Fatalf("the computer on the site was not read for the proposal: %v (answer %d %s)", seen, w.Code, w.Body)
	}
	e.everyForwardIsForTheComputer(t, 2)
}

// 4.
func TestTheOwnedComputerRouteReachesAComputerOnASite(t *testing.T) {
	e := ownerPublishEnv(t)
	// home's vmctl keeps a row for the computer (hibernated, no address), as it
	// does for a computer placed on a site.
	var lookups atomic.Int64
	front := e.frontHandler()
	e.setFrontHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/vmctl/lookup" {
			lookups.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"computer_id": pubComputer, "user_id": pubOwner, "desktop_id": "primary",
				"vm_id": "vm-paper", "state": "hibernated", "found": true})
			return
		}
		front.ServeHTTP(w, r)
	}))
	r := e.req(pubOwner, "/api/computers/"+pubComputer+"/packages/releases")
	auth, err := e.h.authenticate(r)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	fetchR, base, release, ok := e.h.ownedComputerRoute(w, r, auth, pubComputer)
	if !ok {
		t.Fatalf("the owned computer on a site was refused: %d %s", w.Code, w.Body)
	}
	defer release()
	if lookups.Load() == 0 {
		t.Fatal("ownership was not checked against vmctl")
	}
	status, raw, err := e.h.guestJSON(fetchR.Context(), base, http.MethodGet, "/api/texture/documents/doc-story?x="+url.QueryEscape("y"), auth, pubComputer, nil)
	if err != nil || status != http.StatusOK || !strings.Contains(string(raw), "doc-story") {
		t.Fatalf("read of the computer on a site = %d %v %s", status, err, raw)
	}
	e.everyForwardIsForTheComputer(t, 1)
	e.guest.mu.Lock()
	h := e.guest.headers[len(e.guest.headers)-1]
	e.guest.mu.Unlock()
	if h.Get("X-Authenticated-Computer") != pubComputer {
		t.Fatalf("the computer saw X-Authenticated-Computer %q", h.Get("X-Authenticated-Computer"))
	}

	// Cold/expired placement view with a stale hibernated home row: ownedComputerRoute
	// (fail-fast / no-wake) must refresh the placement view synchronously instead of
	// falling back to the hibernated local row and answering 502.
	e.h.placementRouter().view.mu.Lock()
	e.h.placementRouter().view.fetchedAt = time.Time{}
	e.h.placementRouter().view.mu.Unlock()
	wCold := httptest.NewRecorder()
	fetchRCold, baseCold, releaseCold, okCold := e.h.ownedComputerRoute(wCold, r, auth, pubComputer)
	if !okCold {
		t.Fatalf("the owned computer on a site with a cold placement view was refused: %d %s", wCold.Code, wCold.Body)
	}
	defer releaseCold()
	statusCold, rawCold, errCold := e.h.guestJSON(fetchRCold.Context(), baseCold, http.MethodGet, "/api/texture/documents/doc-story", auth, pubComputer, nil)
	if errCold != nil || statusCold != http.StatusOK || !strings.Contains(string(rawCold), "doc-story") {
		t.Fatalf("cold-view read of the computer on a site = %d %v %s", statusCold, errCold, rawCold)
	}

	// Another owner's computer is refused before anything is read.
	e.setFrontHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/vmctl/lookup" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		front.ServeHTTP(w, r)
	}))
	w = httptest.NewRecorder()
	if _, _, _, ok := e.h.ownedComputerRoute(w, r, auth, "computer-of-someone-else"); ok || w.Code != http.StatusForbidden {
		t.Fatalf("another owner's computer = %v %d", ok, w.Code)
	}
}

// 5.
func TestALocalComputersOwnerPublishIsUnchanged(t *testing.T) {
	e := newPubEnv(t)
	e.homeURLOverride(e.local.srv.URL)
	w := e.ownerPost("/api/platform/texture/publications", `{"doc_id":"doc-story","revision_id":"rev-2"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("local owner publish = %d %s", w.Code, w.Body)
	}
	if d := e.dials(); len(d) != 0 {
		t.Fatalf("a local owner publish dialled a site: %v", d)
	}
	e.local.mu.Lock()
	hs := e.local.headers
	e.local.mu.Unlock()
	if len(hs) < 3 {
		t.Fatalf("the local computer saw %d requests", len(hs))
	}
	for _, h := range hs {
		for _, k := range siteforward.Headers {
			if h.Get(k) != "" {
				t.Fatalf("a local read carried the site header %s", k)
			}
		}
	}
	if p := e.posted(); len(p) != 1 || p[0].PublishMode != platform.PublishModeOwner {
		t.Fatalf("posts = %+v", p)
	}
}

// 6.
func TestTheExpandAskReachesThePaperOnASite(t *testing.T) {
	e := ownerPublishEnv(t)
	ctx, base, release, err := e.h.paperRoute(context.Background(), pubOwner)
	if err != nil {
		t.Fatalf("the paper on a site was not resolved: %v", err)
	}
	defer release()
	status, raw, err := e.h.paperCall(ctx, base, http.MethodGet, "/api/texture/documents/doc-story", pubOwner, nil)
	if err != nil || status != http.StatusOK || !strings.Contains(string(raw), "doc-story") {
		t.Fatalf("read of the paper on a site = %d %v %s", status, err, raw)
	}
	e.everyForwardIsForTheComputer(t, 1)
}
