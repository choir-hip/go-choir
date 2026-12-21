package proxy

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/siteforward"
	"github.com/yusefmosiah/go-choir/internal/siterelay"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// Stations P1 and P2 of docs/design/the-paper-on-a-site-2026-12-07.md: a
// computer placed on a site publishes, and home reads its document and revision
// through the signed forward to THAT computer. Failure list, each a test below
// (the same list is in docs/changes/2026-12-07-publishing-from-a-site.md):
//
//  1. a relayed computer publishes; the version carries its owner, document,
//     revision and mode auto, as a local publish does; every fetch is a signed
//     forward for the bound computer at the placement epoch;
//  2. a local guest's publish is unchanged: plain requests to its own URL, no
//     site header, no dial, the same publication request;
//  3. a relayed caller cannot publish as another computer or owner: a document
//     of another owner, a document id that is not the one asked for, a revision
//     of another document, a pair no computer is bound to, a pair forged by a
//     guest, X-Authenticated-* a guest sets;
//  4. a placement that does not serve the bound pair (another site, home, moving,
//     recovering, removed, a site that is not active, no tunnel) is a typed
//     refusal and nothing is read or published;
//  5. the forward failing, timing out, answering non-200, oversize, malformed or
//     cut short is a typed error and never a publication of partial content;
//  6. the placement moving between the read and the fetch, or the site running
//     another epoch, publishes nothing;
//  7. a site that does not serve the signed forward (an old build) is a typed
//     error that names the forward;
//  8. the source snapshot import (a POST with a body) and the published notice
//     reach the computer through the same forward.

type pubGuest struct {
	mu       sync.Mutex
	paths    []string
	headers  []http.Header
	imports  []string
	notices  chan string
	docOwner string // "" = the bound owner
	docID    string // "" = the one asked for
	revDoc   string // "" = the document
	status   int    // non-zero: every answer is this status
	raw      string // non-empty: the body of every answer
	truncate bool
	hang     chan struct{}
	onDoc    func()
	onModels func()
	// endless: a path prefix whose answer never ends.
	endless      string
	entities     int // source entities in the revision
	importStatus int
	modelsStatus int
	revOwner     string // "" = the document's owner
	revID        string // "" = the one asked for
	chain        bool   // rev-2 has a parent, rev-1
	contentItems bool   // the entities name content items, not URLs
	noticeGate   chan struct{}
	onPath       string // a request path that runs onPathFn when it arrives
	onPathFn     func()
	srv          *httptest.Server
	owner        string
}

func newPubGuest(t *testing.T, owner string) *pubGuest {
	g := &pubGuest{owner: owner, notices: make(chan string, 8)}
	g.srv = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *pubGuest) reset() {
	g.mu.Lock()
	g.docOwner, g.docID, g.revDoc, g.status, g.raw, g.truncate, g.hang, g.onDoc = "", "", "", 0, "", false, nil, nil
	g.endless, g.entities, g.importStatus, g.modelsStatus = "", 0, 0, 0
	g.revOwner, g.revID, g.chain, g.contentItems, g.noticeGate, g.onPath, g.onPathFn = "", "", false, false, nil, "", nil
	g.mu.Unlock()
}

func (g *pubGuest) seen() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.paths...)
}

func (g *pubGuest) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.paths = append(g.paths, r.Method+" "+r.URL.Path)
	g.headers = append(g.headers, r.Header.Clone())
	status, raw, trunc, hang, onDoc := g.status, g.raw, g.truncate, g.hang, g.onDoc
	docOwner, docID, revDoc := g.docOwner, g.docID, g.revDoc
	g.mu.Unlock()
	if hang != nil {
		select {
		case <-hang:
		case <-r.Context().Done():
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	g.mu.Lock()
	endless, importStatus, modelsStatus, entities := g.endless, g.importStatus, g.modelsStatus, g.entities
	revOwner, revID, chain, contentItems, noticeGate, onPath, onPathFn := g.revOwner, g.revID, g.chain, g.contentItems, g.noticeGate, g.onPath, g.onPathFn
	g.mu.Unlock()
	if onPath != "" && r.URL.Path == onPath && onPathFn != nil {
		onPathFn()
	}
	if endless != "" && strings.HasPrefix(r.URL.Path, endless) {
		w.WriteHeader(200)
		_, _ = io.WriteString(w, `{"x":"`)
		chunk := strings.Repeat("a", 8192)
		for r.Context().Err() == nil {
			if _, err := io.WriteString(w, chunk); err != nil {
				return
			}
		}
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/texture/documents/doc-story") && r.Method == http.MethodGet && onDoc != nil {
		onDoc()
	}
	if trunc {
		w.Header().Set("Content-Length", "100000")
		w.WriteHeader(200)
		_, _ = io.WriteString(w, `{"doc_id":"doc-story","own`)
		return
	}
	if status != 0 {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"error":"no"}`)
		return
	}
	if raw != "" {
		_, _ = io.WriteString(w, raw)
		return
	}
	owner := g.owner
	if docOwner != "" {
		owner = docOwner
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/texture/documents/doc-story":
		id := "doc-story"
		if docID != "" {
			id = docID
		}
		_ = json.NewEncoder(w).Encode(autoputerTextureDocument{DocID: id, OwnerID: owner, Title: "Harbor reopens", CurrentRevisionID: "rev-2"})
	case r.Method == http.MethodGet && r.URL.Path == "/api/texture/documents/doc-story/models":
		if g.onModels != nil {
			g.onModels()
		}
		if modelsStatus != 0 {
			w.WriteHeader(modelsStatus)
			return
		}
		_, _ = io.WriteString(w, `{"models":["m"]}`)
	case r.Method == http.MethodGet && r.URL.Path == "/api/texture/revisions/rev-2":
		d := "doc-story"
		if revDoc != "" {
			d = revDoc
		}
		ro := owner
		if revOwner != "" {
			ro = revOwner
		}
		rid := "rev-2"
		if revID != "" {
			rid = revID
		}
		rv := autoputerTextureRevision{RevisionID: rid, DocID: d, OwnerID: ro, VersionNumber: 2,
			RevisionHash: "h2", Content: "The harbor reopens Monday.", Metadata: json.RawMessage(`{"texture_citation_checks":[]}`)}
		if entities > 0 {
			var es []string
			for i := 0; i < entities; i++ {
				target := `{"uri":"https://example.invalid/` + strconv.Itoa(i) + `"}`
				if contentItems && i%2 == 1 {
					target = `{"kind":"content_item","id":"ci-1"}`
				}
				es = append(es, `{"source_entity_id":"s`+strconv.Itoa(i)+`","provenance":{"rights_scope":"public_source"},"target":`+target+`}`)
			}
			rv.SourceEntities = json.RawMessage("[" + strings.Join(es, ",") + "]")
			rv.BodyDoc = json.RawMessage(`{"type":"doc","content":[]}`)
		}
		if chain {
			rv.ParentRevisionID = "rev-1"
		}
		_ = json.NewEncoder(w).Encode(rv)
	case r.Method == http.MethodGet && r.URL.Path == "/api/texture/revisions/rev-1":
		_ = json.NewEncoder(w).Encode(autoputerTextureRevision{RevisionID: "rev-1", DocID: "doc-story", OwnerID: owner, VersionNumber: 1})
	case r.Method == http.MethodGet && r.URL.Path == "/api/content/items/ci-1":
		_ = json.NewEncoder(w).Encode(autoputerContentItem{ContentID: "ci-1", OwnerID: owner, TextContent: "item text"})
	case r.Method == http.MethodPost && r.URL.Path == "/api/texture/documents/doc-story/published":
		if noticeGate != nil {
			<-noticeGate
		}
		select {
		case g.notices <- r.Header.Get("X-Authenticated-User"):
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && r.URL.Path == "/api/content/import-url":
		b, _ := io.ReadAll(r.Body)
		if importStatus != 0 {
			g.mu.Lock()
			g.imports = append(g.imports, string(b))
			g.mu.Unlock()
			w.WriteHeader(importStatus)
			return
		}
		g.mu.Lock()
		g.imports = append(g.imports, string(b))
		g.mu.Unlock()
		_ = json.NewEncoder(w).Encode(autoputerContentItem{ContentID: "ci-1", OwnerID: owner, TextContent: "imported text"})
	default:
		http.NotFound(w, r)
	}
}

type pubEnv struct {
	*routerEnv
	guest  *pubGuest // the computer on site-a
	local  *pubGuest // a computer on home
	front  *httptest.Server
	corpus *httptest.Server
	mu     sync.Mutex
	posts  []platform.PublishTextureRequest
	lookup map[string]vmctl.GuestOwnership
	looks  atomic.Int64
}

const (
	pubOwner = "owner-paper"
	// Autopaper paper computer from internal/computertiers/computer-tiers.json:
	// automatic guest publication is admitted only for platform-tier computers
	// (K9 WM8 explicit-publish-only boundary).
	pubComputer = "computer-1355b83bced1613eb048ee28d66688a8"
	pubAddr     = "10.200.0.2"
)

func newPubEnv(t *testing.T) *pubEnv {
	t.Helper()
	e := &pubEnv{routerEnv: newRouterEnv(t), lookup: map[string]vmctl.GuestOwnership{}}
	e.guest = newPubGuest(t, pubOwner)
	e.local = newPubGuest(t, pubOwner)
	// The site's controller reaches this guest (it is where the real site's
	// record would point).
	e.site.guestURL = e.guest.srv.URL
	e.site.runs(pubComputer, 3)

	e.corpus = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req platform.PublishTextureRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		e.mu.Lock()
		e.posts = append(e.posts, req)
		e.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(platform.PublishTextureResponse{PublicationID: "pub-1", RoutePath: "/pub/texture/harbor-pub1",
			PermalinkPath: "/pub/texture/harbor-pub1/v2", Revision: req.RevisionNumber, State: "published"})
	}))
	t.Cleanup(e.corpus.Close)

	vm, _ := url.Parse(e.vm.URL)
	back := httputil.NewSingleHostReverseProxy(vm)
	front := &swapHandler{}
	front.set(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/vmctl/lookup-guest" {
			back.ServeHTTP(w, r) // the placements the view reads
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		key := body["remote_addr"]
		if body["site"] != "" {
			key = body["site"] + "/" + key
		}
		e.mu.Lock()
		e.looks.Add(1)
		own, ok := e.lookup[key]
		e.mu.Unlock()
		if !ok {
			_ = json.NewEncoder(w).Encode(map[string]any{"found": false})
			return
		}
		own.Found = true
		_ = json.NewEncoder(w).Encode(own)
	}))
	e.front = httptest.NewServer(front)
	t.Cleanup(e.front.Close)
	// A guest hook (onDoc, onModels, onPathFn) refreshes the view through front. The
	// reader can cut the publish first, so the test returns while the hook is
	// still in flight; Close waits for it, so it must run before front closes
	// (cleanups run last-in first-out) or the hook dials a closed server.
	t.Cleanup(func() { e.guest.srv.Close(); e.local.srv.Close() })
	e.h.vmctlClient = vmctl.NewClient(e.front.URL)
	e.h.cfg.CorpusdURL = e.corpus.URL
	e.mu.Lock()
	e.lookup["site-a/"+pubAddr] = vmctl.GuestOwnership{UserID: pubOwner, ComputerID: pubComputer, DesktopID: "primary", VMID: "vm-paper"}
	e.lookup["10.200.1.2"] = vmctl.GuestOwnership{UserID: pubOwner, ComputerID: pubComputer, DesktopID: "primary", ComputerURL: e.local.srv.URL, VMID: "vm-home"}
	e.mu.Unlock()
	e.setRows(routerSites, row(pubComputer, "site-a", "placed", 3))
	e.refresh()
	return e
}

func (e *pubEnv) posted() []platform.PublishTextureRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]platform.PublishTextureRequest(nil), e.posts...)
}

// frontHandler returns the handler e.front serves now.
func (e *pubEnv) frontHandler() http.Handler {
	return *e.front.Config.Handler.(*swapHandler).h.Load()
}

// setFrontHandler replaces what e.front serves while the server is running.
// Never assign e.front.Config.Handler after Start: that is a data race with
// the server's goroutines.
func (e *pubEnv) setFrontHandler(h http.Handler) {
	e.front.Config.Handler.(*swapHandler).set(h)
}

func publishReq(site, addr string) *http.Request {
	r := relayedReq("POST", "/internal/platform/texture/publications", site, addr)
	r.Body = io.NopCloser(strings.NewReader(`{"doc_id":"doc-story","revision_id":"rev-2"}`))
	return r
}

func (e *pubEnv) publish(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.h.HandleGuestTexturePublication(w, r)
	return w
}

// nothingHappened: no document was read, nothing was published.
func (e *pubEnv) nothingHappened(t *testing.T, what string) {
	t.Helper()
	if p := e.posted(); len(p) != 0 {
		t.Fatalf("%s: published %+v", what, p)
	}
	if s := e.guest.seen(); len(s) != 0 {
		t.Fatalf("%s: the computer was read: %v", what, s)
	}
}

// 1.
func TestARelayedComputerPublishesAndIsAttributedToItsOwner(t *testing.T) {
	e := newPubEnv(t)
	r := publishReq("site-a", pubAddr)
	// What a guest can set: none of it is the owner.
	r.Header.Set("X-Authenticated-User", "someone-else")
	r.Header.Set("X-Authenticated-Computer", "computer-other")
	r.Header.Set(siteforward.HeaderComputer, "computer-other")
	w := e.publish(r)
	if w.Code != http.StatusCreated {
		t.Fatalf("publish = %d %s", w.Code, w.Body)
	}
	var resp platform.PublishTextureResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Revision != 3 {
		t.Fatalf("response %v %+v", err, resp)
	}
	posts := e.posted()
	if len(posts) != 1 {
		t.Fatalf("posts = %+v", posts)
	}
	p := posts[0]
	if p.OwnerID != pubOwner || p.RequestedBy != pubOwner || p.SourceDocID != "doc-story" || p.SourceRevisionID != "rev-2" ||
		p.Content != "The harbor reopens Monday." || p.PublishMode != platform.PublishModeAuto || p.RevisionNumber != 3 || p.Title != "Harbor reopens" {
		t.Fatalf("the publication is not the local one's: %+v", p)
	}
	// Every read went through the signed forward, for the bound computer at the
	// placement epoch, to the site's tunnel address.
	if d := e.dials(); len(d) == 0 {
		t.Fatal("nothing was dialled: the computer was reached some other way")
	}
	for _, d := range e.dials() {
		if d != "10.66.0.2:8083" {
			t.Fatalf("dialled %s", d)
		}
	}
	e.site.mu.Lock()
	in := append([]http.Header(nil), e.site.incoming...)
	e.site.mu.Unlock()
	if len(in) < 3 {
		t.Fatalf("the site saw %d forwards, want document, revision and models at least", len(in))
	}
	for _, h := range in {
		if h.Get(siteforward.HeaderComputer) != pubComputer || h.Get(siteforward.HeaderEpoch) != "3" || h.Get(siteforward.HeaderSite) != "site-a" || h.Get(siteforward.HeaderSignature) == "" {
			t.Fatalf("a forward was not for the bound computer at its epoch: %v", h)
		}
		if h.Get("X-Authenticated-User") != pubOwner {
			t.Fatalf("a read was made as %q, want the bound owner", h.Get("X-Authenticated-User"))
		}
		if h.Get("Cookie") != "" || h.Get("Authorization") != "" {
			t.Fatalf("a session crossed to the site: %v", h)
		}
	}
	e.guest.mu.Lock()
	for _, h := range e.guest.headers {
		if h.Get("X-Authenticated-User") != pubOwner || h.Get("X-Authenticated-Computer") != "" {
			t.Errorf("the computer saw %v", h)
		}
	}
	e.guest.mu.Unlock()
	// The computer hears it was published (best effort, after the answer).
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
func TestALocalGuestPublishesExactlyAsBefore(t *testing.T) {
	e := newPubEnv(t)
	r := httptest.NewRequest("POST", "/internal/platform/texture/publications", strings.NewReader(`{"doc_id":"doc-story","revision_id":"rev-2"}`))
	r.RemoteAddr = "10.200.1.2:40000"
	w := e.publish(r)
	if w.Code != http.StatusCreated {
		t.Fatalf("local publish = %d %s", w.Code, w.Body)
	}
	if d := e.dials(); len(d) != 0 {
		t.Fatalf("a local publish dialled a site: %v", d)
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
	posts := e.posted()
	if len(posts) != 1 || posts[0].OwnerID != pubOwner || posts[0].PublishMode != platform.PublishModeAuto || posts[0].SourceRevisionID != "rev-2" {
		t.Fatalf("posts = %+v", posts)
	}
	// A local guest whose vmctl record names no URL is still refused, as before.
	e.mu.Lock()
	e.lookup["10.200.1.3"] = vmctl.GuestOwnership{UserID: pubOwner, ComputerID: "computer-x"}
	e.mu.Unlock()
	r = httptest.NewRequest("POST", "/internal/platform/texture/publications", strings.NewReader(`{"doc_id":"doc-story","revision_id":"rev-2"}`))
	r.RemoteAddr = "10.200.1.3:40000"
	if w := e.publish(r); w.Code != http.StatusForbidden {
		t.Fatalf("a local guest with no URL = %d %s", w.Code, w.Body)
	}
}

// 3.
func TestARelayedCallerCannotPublishAsAnotherComputerOrOwner(t *testing.T) {
	for name, set := range map[string]func(g *pubGuest){
		"a document of another owner":          func(g *pubGuest) { g.docOwner = "owner-b" },
		"a revision of another owner":          func(g *pubGuest) { g.revOwner = "owner-b" },
		"a revision with another id":           func(g *pubGuest) { g.revID = "rev-other" },
		"a document that is not the one asked": func(g *pubGuest) { g.docID = "doc-of-computer-b" },
		"a revision of another document":       func(g *pubGuest) { g.revDoc = "doc-of-computer-b" },
	} {
		e := newPubEnv(t)
		set(e.guest)
		w := e.publish(publishReq("site-a", pubAddr))
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: = %d %s, want 403", name, w.Code, w.Body)
		}
		if p := e.posted(); len(p) != 0 {
			t.Errorf("%s: published %+v", name, p)
		}
	}

	// The attested pair of computer A with computer B's document: the forward is
	// for A, and what A's site answers for B's id is not served as B's.
	e := newPubEnv(t)
	e.mu.Lock()
	e.lookup["site-a/10.200.0.7"] = vmctl.GuestOwnership{UserID: "owner-a", ComputerID: "computer-a", DesktopID: "primary", VMID: "vm-a"}
	e.mu.Unlock()
	e.setRows(routerSites, row(pubComputer, "site-a", "placed", 3), row("computer-a", "site-a", "placed", 3))
	e.refresh()
	w := e.publish(publishReq("site-a", "10.200.0.7")) // A's pair; the computer answers as owner-paper
	if w.Code != http.StatusForbidden {
		t.Fatalf("A's pair with B's owner's document = %d %s", w.Code, w.Body)
	}
	e.site.mu.Lock()
	for _, h := range e.site.incoming {
		if h.Get(siteforward.HeaderComputer) != "computer-a" {
			t.Fatalf("a forward for %q was made on A's pair", h.Get(siteforward.HeaderComputer))
		}
	}
	e.site.mu.Unlock()
	if p := e.posted(); len(p) != 0 {
		t.Fatalf("published %+v", p)
	}

	// A pair no computer is bound to.
	e = newPubEnv(t)
	if w := e.publish(publishReq("site-a", "10.200.0.99")); w.Code != http.StatusForbidden {
		t.Fatalf("an unbound pair = %d %s", w.Code, w.Body)
	}
	e.nothingHappened(t, "an unbound pair")
	if d := e.dials(); len(d) != 0 {
		t.Fatalf("dialled %v for an unbound pair", d)
	}
}

func TestAGuestForgingTheRelayedPairPublishesNothing(t *testing.T) {
	e := newPubEnv(t)
	// A guest on home (not the ingress) sets the relay headers.
	r := publishReq("site-a", pubAddr)
	r.RemoteAddr = "10.200.1.2:40000"
	looksBefore := e.looks.Load()
	if w := e.publish(r); w.Code != http.StatusForbidden {
		t.Fatalf("forged pair from a guest = %d %s", w.Code, w.Body)
	}
	// Loopback with the headers: ignored, and a loopback caller is not a guest.
	r = publishReq("site-a", pubAddr)
	r.RemoteAddr = "127.0.0.1:5"
	if w := e.publish(r); w.Code != http.StatusForbidden {
		t.Fatalf("loopback with a relayed pair = %d %s", w.Code, w.Body)
	}
	// The ingress with a malformed pair.
	r = publishReq("site-a", pubAddr)
	r.Header.Set(guestident.HeaderGuest, "site-b/"+pubAddr)
	if w := e.publish(r); w.Code != http.StatusForbidden {
		t.Fatalf("a pair that disagrees with itself = %d %s", w.Code, w.Body)
	}
	if e.looks.Load() != looksBefore {
		t.Fatal("vmctl was asked about a forged pair")
	}
	e.nothingHappened(t, "forged pairs")
	if d := e.dials(); len(d) != 0 {
		t.Fatalf("dialled %v", d)
	}
}

// 4.
func TestAPlacementThatDoesNotServeTheBoundPairPublishesNothing(t *testing.T) {
	for name, c := range map[string]struct {
		rows  func(e *pubEnv)
		kinds []string
	}{
		"the row names home": {func(e *pubEnv) { e.setRows(routerSites, row(pubComputer, "node-b", "placed", 3)) }, []string{routeKindPlacementError}},
		"the row names another site": {func(e *pubEnv) {
			e.setRows([]placement.Site{siteRow("node-b", "active"), siteRow("site-a", "active"), {ID: "site-b", State: "active", Epoch: 1}}, row(pubComputer, "site-b", "placed", 3))
		}, []string{routeKindSiteUnset}},
		"moving":     {func(e *pubEnv) { e.setRows(routerSites, row(pubComputer, "site-a", "moving", 4)) }, []string{routeKindMoving}},
		"recovering": {func(e *pubEnv) { e.setRows(routerSites, row(pubComputer, "site-a", "recovering", 4)) }, []string{routeKindRecovering}},
		"removed":    {func(e *pubEnv) { e.setRows(routerSites, row(pubComputer, "site-a", "removed", 4)) }, []string{routeKindPlacementError}},
		"the site is not active": {func(e *pubEnv) {
			e.setRows([]placement.Site{siteRow("node-b", "active"), siteRow("site-a", "down")}, row(pubComputer, "site-a", "placed", 3))
		}, []string{routeKindSiteDown}},
		"no row at all": {func(e *pubEnv) { e.setRows(routerSites) }, []string{routeKindStale}},
	} {
		e := newPubEnv(t)
		c.rows(e)
		e.refresh()
		w := e.publish(publishReq("site-a", pubAddr))
		var b map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &b)
		ok := false
		for _, k := range c.kinds {
			ok = ok || b["kind"] == k
		}
		if w.Code != http.StatusServiceUnavailable || !ok || w.Header().Get("Retry-After") == "" {
			t.Errorf("%s: = %d %s, want a typed retryable 503 of kind %v", name, w.Code, w.Body, c.kinds)
		}
		e.nothingHappened(t, name)
		if d := e.dials(); len(d) != 0 {
			t.Errorf("%s: dialled %v", name, d)
		}
	}

	// The binding's site is not the row's site: the pair came from site-b, the
	// row says site-a. Refused before any read, and not a 2xx.
	e := newPubEnv(t)
	e.mu.Lock()
	e.lookup["site-b/10.200.0.9"] = vmctl.GuestOwnership{UserID: pubOwner, ComputerID: pubComputer, DesktopID: "primary"}
	e.mu.Unlock()
	w := e.publish(publishReq("site-b", "10.200.0.9"))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("a pair of another site bound to this computer = %d %s", w.Code, w.Body)
	}
	e.nothingHappened(t, "site mismatch")
	if d := e.dials(); len(d) != 0 {
		t.Fatalf("dialled %v", d)
	}
}

// 5.
func TestAFailingForwardIsTypedAndPublishesNothing(t *testing.T) {
	small := maxSiteFetchBytes
	t.Cleanup(func() { maxSiteFetchBytes = small })
	for name, c := range map[string]struct {
		set        func(e *pubEnv)
		ctx        time.Duration
		want       []int
		wantKind   string
		retryAfter bool
	}{
		"the computer answers 500":        {func(e *pubEnv) { e.guest.status = 500 }, 0, []int{502}, "site_fetch_failed", false},
		"the computer answers 404":        {func(e *pubEnv) { e.guest.status = 404 }, 0, []int{502}, "site_fetch_failed", false},
		"the computer answers 503":        {func(e *pubEnv) { e.guest.status = 503 }, 0, []int{503}, "site_unavailable", true},
		"a body that is not JSON":         {func(e *pubEnv) { e.guest.raw = "{not json" }, 0, []int{422}, "site_response_invalid", false},
		"a body that is not an object":    {func(e *pubEnv) { e.guest.raw = "[1,2]" }, 0, []int{422}, "site_response_invalid", false},
		"a body with trailing data":       {func(e *pubEnv) { e.guest.raw = `{"doc_id":"doc-story"} {}` }, 0, []int{422}, "site_response_invalid", false},
		"JSON that ends inside its value": {func(e *pubEnv) { e.guest.raw = `{"doc_id":"doc-story","own` }, 0, []int{502}, "site_fetch_failed", false},
		"an empty body":                   {func(e *pubEnv) { e.guest.raw = " " }, 0, []int{502}, "site_fetch_failed", false},
		"a body cut short":                {func(e *pubEnv) { e.guest.truncate = true }, 0, []int{502}, "site_fetch_failed", false},
		"a body over the bound": {func(e *pubEnv) {
			maxSiteFetchBytes = 64
			e.guest.raw = `{"doc_id":"doc-story","owner_id":"` + pubOwner + `","title":"` + strings.Repeat("x", 4096) + `"}`
		}, 0, []int{422}, "site_response_too_large", false},
		"a computer that never answers": {func(e *pubEnv) { e.guest.hang = make(chan struct{}) }, 300 * time.Millisecond, []int{502, 503, 504}, "", false},
	} {
		e := newPubEnv(t)
		maxSiteFetchBytes = small
		c.set(e)
		r := publishReq("site-a", pubAddr)
		if c.ctx > 0 {
			ctx, cancel := context.WithTimeout(r.Context(), c.ctx)
			defer cancel()
			r = r.WithContext(ctx)
		}
		w := e.publish(r)
		ok := false
		for _, s := range c.want {
			ok = ok || w.Code == s
		}
		var b map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &b)
		if !ok || (c.wantKind != "" && b["kind"] != c.wantKind) || (c.retryAfter && w.Header().Get("Retry-After") == "") {
			t.Errorf("%s: = %d %s (Retry-After %q), want %v kind %q", name, w.Code, w.Body, w.Header().Get("Retry-After"), c.want, c.wantKind)
		}
		if p := e.posted(); len(p) != 0 {
			t.Errorf("%s: published %+v", name, p)
		}
		if g := e.guest.hang; g != nil {
			close(g)
		}
	}
}

// A site that says the computer is not up, or has just started, is retried by
// the guest's queue: 503 with Retry-After, the site's kind, nothing published.
func TestASiteThatSaysTheComputerIsNotUpIsARetryable503(t *testing.T) {
	for _, kind := range []string{siteforward.KindUnavailable, siteforward.KindStarting} {
		e := newPubEnv(t)
		e.site.mu.Lock()
		e.site.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":"x","kind":"`+kind+`","retry_after_seconds":5}`)
		})
		e.site.mu.Unlock()
		w := e.publish(publishReq("site-a", pubAddr))
		var b map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &b)
		if w.Code != http.StatusServiceUnavailable || b["kind"] != kind || w.Header().Get("Retry-After") != "5" {
			t.Errorf("%s: = %d %s", kind, w.Code, w.Body)
		}
		if p := e.posted(); len(p) != 0 {
			t.Errorf("%s: published %+v", kind, p)
		}
	}
}

// 6.
func TestThePlacementMovingBetweenTheReadAndTheFetchPublishesNothing(t *testing.T) {
	e := newPubEnv(t)
	// While the computer answers the document read, the placement moves and the
	// view reads it: the fetch is cut, the revision is never read.
	e.guest.onDoc = func() {
		e.setRows(routerSites, row(pubComputer, "site-a", "moving", 4))
		e.refresh()
	}
	w := e.publish(publishReq("site-a", pubAddr))
	var b map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	if w.Code != http.StatusServiceUnavailable || b["kind"] != routeKindMoving || w.Header().Get("Retry-After") == "" {
		t.Fatalf("= %d %s, want the typed retryable moving 503", w.Code, w.Body)
	}
	for _, p := range e.guest.seen() {
		if strings.Contains(p, "/revisions/") {
			t.Fatalf("the revision was read after the placement moved: %v", e.guest.seen())
		}
	}
	if p := e.posted(); len(p) != 0 {
		t.Fatalf("published %+v", p)
	}
}

// A cut that lands on a read whose failure is tolerated (the models, which a
// computer that cannot answer publishes without) is still a cut: nothing is
// published from what was read before it.
func TestAPlacementCutDuringATolerantReadPublishesNothing(t *testing.T) {
	e := newPubEnv(t)
	e.guest.onModels = func() {
		e.setRows(routerSites, row(pubComputer, "site-a", "moving", 4))
		e.refresh()
	}
	w := e.publish(publishReq("site-a", pubAddr))
	var b map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	if w.Code != http.StatusServiceUnavailable || b["kind"] != routeKindMoving {
		t.Fatalf("= %d %s, want the typed moving 503", w.Code, w.Body)
	}
	if p := e.posted(); len(p) != 0 {
		t.Fatalf("published %+v", p)
	}
}

func TestASiteRunningAnotherEpochPublishesNothing(t *testing.T) {
	e := newPubEnv(t)
	e.site.runs(pubComputer, 4) // the site holds a newer epoch than the row home read
	w := e.publish(publishReq("site-a", pubAddr))
	var b map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	if w.Code != http.StatusServiceUnavailable || b["kind"] != routeKindStale || w.Header().Get("Retry-After") == "" {
		t.Fatalf("= %d %s, want the typed retryable stale 503", w.Code, w.Body)
	}
	e.nothingHappened(t, "a stale epoch")
}

// 7.
func TestASiteWithoutTheSignedForwardIsATypedErrorThatNamesIt(t *testing.T) {
	for name, status := range map[string]int{"an old build has no such route": 404, "the site refuses home's signature": 403} {
		e := newPubEnv(t)
		e.site.mu.Lock()
		e.site.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":"forbidden","kind":"forbidden"}`)
		})
		e.site.mu.Unlock()
		w := e.publish(publishReq("site-a", pubAddr))
		var b map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &b)
		msg, _ := b["error"].(string)
		if w.Code != http.StatusBadGateway || b["kind"] != "site_fetch_failed" || !strings.Contains(msg, "signed forward") || !strings.Contains(msg, strconv.Itoa(status)) {
			t.Errorf("%s: = %d %s", name, w.Code, w.Body)
		}
		if p := e.posted(); len(p) != 0 {
			t.Errorf("%s: published %+v", name, p)
		}
	}
}

// 8.
func TestTheSourceSnapshotImportAndTheNoticeUseTheSameForward(t *testing.T) {
	e := newPubEnv(t)
	rt := e.h.placementRouter()
	route, ref := e.h.relayedComputerRoute(context.Background(), guestident.Identity{Site: "site-a", Address: pubAddr},
		&vmctl.GuestOwnership{UserID: pubOwner, ComputerID: pubComputer, DesktopID: "primary"})
	if ref != nil || route == nil || route.Site == nil || route.Site.ComputerID != pubComputer || route.Site.Epoch != 3 || rt == nil {
		t.Fatalf("route = %+v %v", route, ref)
	}
	req, release, ref := e.h.beginRoute(httptest.NewRequest("POST", "/x", nil), route)
	if ref != nil {
		t.Fatal(ref)
	}
	defer release()
	item, err := e.h.importComputerURLContent(req, route.URL, pubOwner, "https://example.invalid/a", "q")
	if err != nil || item.ContentID != "ci-1" {
		t.Fatalf("import = %+v %v", item, err)
	}
	e.guest.mu.Lock()
	imports := append([]string(nil), e.guest.imports...)
	e.guest.mu.Unlock()
	if len(imports) != 1 || !strings.Contains(imports[0], "https://example.invalid/a") {
		t.Fatalf("the computer received %v: the POST body did not cross the forward", imports)
	}
	e.h.tellComputerPublished(req.Context(), route.URL, pubOwner, "doc-story")
	select {
	case who := <-e.guest.notices:
		if who != pubOwner {
			t.Fatalf("notice as %q", who)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no notice")
	}
}

// routeFor is a pinned fetch request for the bound computer, as the handler
// makes it, for the tests that call one read directly.
func (e *pubEnv) routeFor(t *testing.T) (*http.Request, *computerRoute) {
	t.Helper()
	route, ref := e.h.relayedComputerRoute(context.Background(), guestident.Identity{Site: "site-a", Address: pubAddr},
		&vmctl.GuestOwnership{UserID: pubOwner, ComputerID: pubComputer, DesktopID: "primary"})
	if ref != nil {
		t.Fatal(ref)
	}
	req, release, ref := e.h.beginRoute(httptest.NewRequest("POST", "/x", nil), route)
	if ref != nil {
		t.Fatal(ref)
	}
	t.Cleanup(release)
	return req, route
}

// siteRead is one request home makes of a computer on a site while it publishes.
// The list is the one place the reads are named: the bounded-read test, the
// cut-in-each-read test and the handler-level test all run over it, and the
// handler-level test fails for a request the publish path makes that is not on
// it and for an entry that no publish makes, so a new read fails all of them
// until it is covered.
type siteRead struct {
	name      string
	method    string
	path      string
	setup     func(g *pubGuest) // makes a publish perform this read
	opinion   bool              // only an opinion publish performs it
	afterPost bool              // a request after the publication, not a read of it
}

var siteReads = []siteRead{
	{name: "the document", method: "GET", path: "/api/texture/documents/doc-story"},
	{name: "the revision", method: "GET", path: "/api/texture/revisions/rev-2"},
	{name: "the models", method: "GET", path: "/api/texture/documents/doc-story/models"},
	{name: "a source snapshot import", method: "POST", path: "/api/content/import-url", setup: func(g *pubGuest) { g.entities = 1 }},
	{name: "a content item", method: "GET", path: "/api/content/items/ci-1", setup: func(g *pubGuest) { g.entities = 2; g.contentItems = true }},
	{name: "a revision chain read", method: "GET", path: "/api/texture/revisions/rev-1", setup: func(g *pubGuest) { g.chain = true }, opinion: true},
	{name: "the published notice", method: "POST", path: "/api/texture/documents/doc-story/published", afterPost: true},
}

// Every read of a computer on a site is bounded, not only the first: a computer
// that answers without end is read up to the bound and no further, whichever
// read it is. Each case would run to the client's 30 s timeout if its read were
// unbounded.
func TestEveryReadOfAComputerOnASiteIsBounded(t *testing.T) {
	small := maxSiteFetchBytes
	maxSiteFetchBytes = 1 << 16
	t.Cleanup(func() { maxSiteFetchBytes = small })
	e := newPubEnv(t)
	req, route := e.routeFor(t)
	for _, rd := range siteReads {
		e.guest.endless = rd.path
		began := time.Now()
		var err error
		switch {
		case rd.afterPost:
			// The notice's answer is never read: it must return at once.
			e.h.tellComputerPublished(req.Context(), route.URL, pubOwner, "doc-story")
			if d := time.Since(began); d > 10*time.Second {
				t.Errorf("%s took %v", rd.name, d)
			}
			continue
		case rd.method == "POST":
			_, err = e.h.importComputerURLContent(req, route.URL, pubOwner, "https://example.invalid/a", "q")
		default:
			var out any
			err = e.h.fetchAutoputerJSON(req, route.URL, rd.path, pubOwner, &out)
		}
		if !errors.Is(err, errSiteResponseTooLarge) {
			t.Errorf("%s: err = %v, want the bound", rd.name, err)
		}
		if d := time.Since(began); d > 10*time.Second {
			t.Errorf("%s: took %v: the read was not bounded", rd.name, d)
		}
	}
}

// A placement that moves during each read in turn publishes nothing, and the
// answer is the typed retryable one. Over the same list as the bound.
func TestAPlacementCutDuringEachReadPublishesNothing(t *testing.T) {
	for _, rd := range siteReads {
		if rd.afterPost {
			continue
		}
		e := newPubEnv(t)
		if rd.setup != nil {
			rd.setup(e.guest)
		}
		e.guest.onPath = rd.path
		e.guest.onPathFn = func() {
			e.setRows(routerSites, row(pubComputer, "site-a", "moving", 4))
			e.refresh()
		}
		var w *httptest.ResponseRecorder
		if rd.opinion {
			w = httptest.NewRecorder()
			r := publishReq("site-a", pubAddr)
			fetchR, _ := e.routeFor(t)
			_, route := e.routeFor(t)
			e.h.publishTextureRevisionVia(w, r, fetchR, pubOwner, route.URL,
				publishTextureRequest{DocID: "doc-story", RevisionID: "rev-2", AccessPolicy: opinionAccessPolicy, AuthorLabel: "writer-aaaaaa"}, platform.PublishModeOpinion, time.Now())
		} else {
			w = e.publish(publishReq("site-a", pubAddr))
		}
		var b map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &b)
		if w.Code != http.StatusServiceUnavailable || b["kind"] != routeKindMoving {
			t.Errorf("%s: = %d %s, want the typed moving 503", rd.name, w.Code, w.Body)
		}
		if p := e.posted(); len(p) != 0 {
			t.Errorf("%s: published %+v", rd.name, p)
		}
		if !strings.Contains(strings.Join(e.guest.seen(), " "), rd.path) {
			t.Errorf("%s: the publish never made the read it was to be cut in (%v)", rd.name, e.guest.seen())
		}
	}
}

// The decision that nothing was cut is one function, after the last read, and
// the post cannot be made without it.
func TestThePostCannotBeReachedWithoutTheDecisionThatNothingWasCut(t *testing.T) {
	e := newPubEnv(t)
	if _, _, err := e.h.postPlatformPublication(httptest.NewRequest("POST", "/x", nil), platform.PublishTextureRequest{}, readsComplete{}); err == nil {
		t.Fatal("a post was made without the reads declared complete")
	}
	fetchR, _ := e.routeFor(t)
	if _, ref := readsCompleted(fetchR); ref != nil {
		t.Fatalf("complete reads were refused: %v", ref)
	}
	e.setRows(routerSites, row(pubComputer, "site-a", "moving", 4))
	e.refresh()
	if done, ref := readsCompleted(fetchR); ref == nil || done.vouched {
		t.Fatal("reads after a cut were declared complete")
	}
	if len(e.posted()) != 0 {
		t.Fatal("posted")
	}
}

// One publish with a source URL, a content item and a notice, and one op-ed
// publish with a revision chain, through the real handlers: every request the
// computer receives came through the signed forward, every one is on the list
// of reads, every entry on the list was made, and the notice outlives the
// request's context.
func TestEveryRequestOfAHandlerLevelPublishGoesThroughThePinnedForward(t *testing.T) {
	e := newPubEnv(t)
	e.guest.entities, e.guest.contentItems, e.guest.chain = 2, true, true
	e.guest.noticeGate = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	r := publishReq("site-a", pubAddr).WithContext(ctx)
	if w := e.publish(r); w.Code != http.StatusCreated {
		t.Fatalf("publish = %d %s", w.Code, w.Body)
	}
	// The handler has returned: its pin is released and its request is over.
	cancel()
	close(e.guest.noticeGate)
	select {
	case who := <-e.guest.notices:
		if who != pubOwner {
			t.Fatalf("notice as %q", who)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the notice did not outlive the request: it was cancelled with it")
	}
	// An op-ed publish walks the revision chain.
	w := httptest.NewRecorder()
	fetchR, route := e.routeFor(t)
	e.h.publishTextureRevisionVia(w, publishReq("site-a", pubAddr), fetchR, pubOwner, route.URL,
		publishTextureRequest{DocID: "doc-story", RevisionID: "rev-2", AccessPolicy: opinionAccessPolicy, AuthorLabel: "writer-aaaaaa"}, platform.PublishModeOpinion, time.Now())
	if w.Code != http.StatusCreated {
		t.Fatalf("op-ed publish = %d %s", w.Code, w.Body)
	}
	select {
	case <-e.guest.notices:
	case <-time.After(5 * time.Second):
		t.Fatal("no second notice")
	}

	known := map[string]bool{}
	made := map[string]bool{}
	for _, rd := range siteReads {
		known[rd.method+" "+rd.path] = true
	}
	for _, p := range e.guest.seen() {
		if !known[p] {
			t.Errorf("the publish path made a request that is not on the list of reads: %s", p)
		}
		made[p] = true
	}
	for _, rd := range siteReads {
		if !made[rd.method+" "+rd.path] {
			t.Errorf("%s (%s %s) is on the list and no publish made it", rd.name, rd.method, rd.path)
		}
	}
	e.site.mu.Lock()
	forwards := len(e.site.incoming)
	e.site.mu.Unlock()
	if n := len(e.guest.seen()); forwards != n {
		t.Errorf("the site forwarded %d requests, the computer received %d", forwards, n)
	}
}

type fakeSiteRegistry map[string]siterelay.Site

func (f fakeSiteRegistry) Lookup(_ context.Context, id string) (siterelay.Site, error) {
	if s, ok := f[id]; ok {
		return s, nil
	}
	return siterelay.Site{}, siterelay.ErrUnknownSite
}

// A guest's publish through a real relay (the site's), a real ingress (home's
// door, which holds the allowlist) and the real handler. The site's relay does
// not consult the allowlist: only the ingress does.
func TestAPublishThroughARealRelayAndIngressAndHandler(t *testing.T) {
	restore := guestident.SetIngressIPForTest(net.ParseIP("127.0.0.1"))
	t.Cleanup(restore)
	e := newPubEnv(t)
	// Loopback is the ingress in this test, so the site's controller must not
	// be reached from loopback too: it listens on a unix socket.
	dir, err := os.MkdirTemp("/tmp", "pf")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	edge := &http.Server{Handler: e.site}
	go func() { _ = edge.Serve(ln) }()
	t.Cleanup(func() { _ = edge.Close() })
	e.edgeDial = func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(dir, "s"))
	}
	e.mu.Lock()
	e.lookup["site-a/127.0.0.1"] = vmctl.GuestOwnership{UserID: pubOwner, ComputerID: pubComputer, DesktopID: "primary", VMID: "vm-paper"}
	e.mu.Unlock()
	srv := server.NewServer("proxy-test", "0")
	RegisterRoutes(srv, e.h)
	front := httptest.NewServer(srv)
	t.Cleanup(front.Close)
	pub, priv, _ := ed25519.GenerateKey(nil)
	reg := fakeSiteRegistry{"site-a": {ID: "site-a", KeyID: siterelay.KeyID(pub), State: "active"}}
	ing, err := siterelay.NewIngressHandler(siterelay.IngressConfig{Service: 8082, Backend: strings.TrimPrefix(front.URL, "http://"), Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	ingSrv := httptest.NewServer(ing)
	t.Cleanup(ingSrv.Close)
	rel, err := siterelay.NewRelayHandler(siterelay.RelayConfig{Service: 8082, HomeAddr: strings.TrimPrefix(ingSrv.URL, "http://"), Signer: siterelay.Signer{SiteID: "site-a", Key: priv}})
	if err != nil {
		t.Fatal(err)
	}
	relSrv := httptest.NewServer(rel)
	t.Cleanup(relSrv.Close)

	call := func(method, target, body string) (int, string) {
		req, _ := http.NewRequest(method, relSrv.URL+target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Authenticated-User", "someone-else")
		req.Header.Set(guestident.HeaderSite, "node-b")
		req.Header.Set(guestident.HeaderGuest, "node-b/10.200.0.2")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	code, body := call("POST", "/internal/platform/texture/publications", `{"doc_id":"doc-story","revision_id":"rev-2"}`)
	if code != http.StatusCreated {
		t.Fatalf("publish through the door = %d %s", code, body)
	}
	if p := e.posted(); len(p) != 1 || p[0].OwnerID != pubOwner || p[0].PublishMode != platform.PublishModeAuto {
		t.Fatalf("posts = %+v", p)
	}
	// The door still refuses everything else at the proxy, and the route's other
	// methods and shapes.
	for _, c := range []struct{ method, target string }{
		{"GET", "/internal/platform/texture/publications"},
		{"POST", "/internal/platform/captures"},
		{"POST", "/internal/platform/texture%2fpublications"},
		{"POST", "/internal/platform/texture/publications/x"},
		{"GET", "/api/anything"},
	} {
		if code, body := call(c.method, c.target, `{}`); code != http.StatusForbidden || !strings.Contains(body, "service_restricted") {
			t.Errorf("%s %s through the door = %d %s", c.method, c.target, code, body)
		}
	}
}

// What is tolerated on the relayed path, and what is retried. A tolerated read
// (the models, a source snapshot) that fails for the site's or the forward's
// sake (a 503) refuses the publication with a retryable status, because the
// publication cannot be replaced; one the computer answered itself (a 404, a
// 500) is omitted and logged, as on this host, and a snapshot's omission is
// recorded in the version.
func TestAToleratedReadThatFailsForTheSitesSakeIsRetriedNotPublishedAround(t *testing.T) {
	for name, c := range map[string]struct {
		set       func(g *pubGuest)
		wantCode  int
		wantPosts int
	}{
		"models 503":     {func(g *pubGuest) { g.modelsStatus = 503 }, 503, 0},
		"models 404":     {func(g *pubGuest) { g.modelsStatus = 404 }, 201, 1},
		"models 500":     {func(g *pubGuest) { g.modelsStatus = 500 }, 201, 1},
		"the import 503": {func(g *pubGuest) { g.entities = 1; g.importStatus = 503 }, 503, 0},
		"the import 500": {func(g *pubGuest) { g.entities = 1; g.importStatus = 500 }, 201, 1},
		"the import 404": {func(g *pubGuest) { g.entities = 1; g.importStatus = 404 }, 201, 1},
	} {
		e := newPubEnv(t)
		c.set(e.guest)
		w := e.publish(publishReq("site-a", pubAddr))
		if w.Code != c.wantCode || len(e.posted()) != c.wantPosts {
			t.Errorf("%s: = %d %s, posts %d; want %d and %d", name, w.Code, w.Body, len(e.posted()), c.wantCode, c.wantPosts)
		}
		if c.wantCode == 503 && w.Header().Get("Retry-After") == "" {
			t.Errorf("%s: no Retry-After", name)
		}
		if strings.HasPrefix(name, "the import") && c.wantPosts == 1 && !strings.Contains(string(e.posted()[0].SourceEntities), "import_failed") {
			t.Errorf("%s: the omission is not recorded in the version: %s", name, e.posted()[0].SourceEntities)
		}
	}
}

func TestOneRelayedPublishReadsAtMostTheCapOfSourceSnapshots(t *testing.T) {
	small := maxSiteSourceReads
	maxSiteSourceReads = 2
	t.Cleanup(func() { maxSiteSourceReads = small })
	e := newPubEnv(t)
	e.guest.entities = 5
	w := e.publish(publishReq("site-a", pubAddr))
	if w.Code != http.StatusCreated {
		t.Fatalf("= %d %s", w.Code, w.Body)
	}
	e.guest.mu.Lock()
	n := len(e.guest.imports)
	e.guest.mu.Unlock()
	if n != 2 {
		t.Fatalf("%d snapshot reads went through the forward, want 2", n)
	}
	if got := strings.Count(string(e.posted()[0].SourceEntities), "source_snapshot_limit"); got != 3 {
		t.Fatalf("%d entities recorded as past the cap, want 3: %s", got, e.posted()[0].SourceEntities)
	}
}

func TestAllTheReadsOfOneRelayedPublishShareOneDeadline(t *testing.T) {
	small := relayedReadDeadline
	relayedReadDeadline = 300 * time.Millisecond
	t.Cleanup(func() { relayedReadDeadline = small })
	e := newPubEnv(t)
	e.guest.hang = make(chan struct{})
	defer close(e.guest.hang)
	began := time.Now()
	w := e.publish(publishReq("site-a", pubAddr))
	if d := time.Since(began); d > 10*time.Second {
		t.Fatalf("took %v: the reads have no deadline of their own", d)
	}
	if w.Code != http.StatusBadGateway && w.Code != http.StatusServiceUnavailable && w.Code != http.StatusGatewayTimeout {
		t.Fatalf("= %d %s, want a status the guest retries", w.Code, w.Body)
	}
	if len(e.posted()) != 0 {
		t.Fatal("published")
	}
}

func TestAnIdThatIsNotOneIdIsRefusedBeforeAnyRead(t *testing.T) {
	for _, id := range []string{"..", ".", "a/b", "../x", "a\\b", "a%2fb", "a?b", "a#b", "a\x00b"} {
		e := newPubEnv(t)
		r := relayedReq("POST", "/internal/platform/texture/publications", "site-a", pubAddr)
		raw, _ := json.Marshal(map[string]string{"doc_id": id, "revision_id": "rev-2"})
		r.Body = io.NopCloser(strings.NewReader(string(raw)))
		if w := e.publish(r); w.Code != http.StatusBadRequest {
			t.Errorf("doc id %q = %d %s", id, w.Code, w.Body)
		}
		e.nothingHappened(t, id)
		if d := e.dials(); len(d) != 0 {
			t.Errorf("%q: dialled %v", id, d)
		}
	}
}

func TestASitesBodyIsLoggedOnOneLineAndCapped(t *testing.T) {
	st := &autoputerStatusError{Status: 500, Body: "line one\nline two\r\n" + strings.Repeat("x", 5000), Site: true}
	msg := st.Error()
	if strings.ContainsAny(msg, "\r\n") || len(msg) > 300 {
		t.Fatalf("logged %d bytes: %q", len(msg), msg)
	}
	if local := (&autoputerStatusError{Status: 500, Body: "a\nb"}).Error(); local != "autoputer status 500: a\nb" {
		t.Fatalf("a local answer's text changed: %q", local)
	}
}
