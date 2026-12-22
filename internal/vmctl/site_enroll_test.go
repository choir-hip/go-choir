package vmctl

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

func tunnel() placement.Tunnel {
	return placement.Tunnel{Net: netip.MustParsePrefix("10.66.0.0/30"), Home: netip.MustParseAddr("10.66.0.1")}
}

func enrollBody(over string) string {
	b := `{"site_id":"node-a","host_key_id":"key-a","endpoint":"http://10.66.0.2:8093","arch":"x86_64","backend":"firecracker","capacity":"{\"guests\":8}"}`
	if over != "" {
		b = over
	}
	return b
}

func sitesReq(method, body string) *http.Request {
	r := httptest.NewRequest(method, "/internal/vmctl/sites", strings.NewReader(body))
	r.Header.Set("X-Internal-Caller", "true")
	return r
}

func TestSiteEnrolmentRouteUpsertsAndListsSites(t *testing.T) {
	f, h := placementRoutesFixture(t)
	f.store.SetTunnel(tunnel())
	w := httptest.NewRecorder()
	h.HandleSites(w, sitesReq(http.MethodPost, enrollBody("")))
	if w.Code != http.StatusCreated {
		t.Fatalf("enrol = %d %s, want 201", w.Code, w.Body)
	}
	var site placement.Site
	if json.Unmarshal(w.Body.Bytes(), &site) != nil || site.ID != "node-a" || site.State != placement.SiteJoining || site.Endpoint != "http://10.66.0.2:8093" {
		t.Fatalf("answer = %s", w.Body)
	}
	w = httptest.NewRecorder()
	h.HandleSites(w, sitesReq(http.MethodPost, enrollBody("")))
	if w.Code != http.StatusOK {
		t.Fatalf("the same enrolment again = %d %s, want 200", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	h.HandleSites(w, sitesReq(http.MethodGet, ""))
	var list struct {
		Sites []placement.Site `json:"sites"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Sites) != 2 {
		t.Fatalf("list = %d %s", w.Code, w.Body)
	}
	got, _ := f.store.Site(context.Background(), "node-a")
	if got.HostKeyID != "key-a" {
		t.Fatalf("row = %+v", got)
	}
}

func TestSiteEnrolmentRouteRefusals(t *testing.T) {
	f, h := placementRoutesFixture(t)
	f.store.SetTunnel(tunnel())
	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.HandleSites(w, sitesReq(http.MethodPost, body))
		return w
	}
	if w := post(`{"site_id":"node-b","host_key_id":"k","endpoint":"http://10.66.0.2:1"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("enrolling the home row = %d %s, want 400", w.Code, w.Body)
	}
	if w := post(strings.Replace(enrollBody(""), "http://10.66.0.2:8093", "https://evil.example:443", 1)); w.Code != http.StatusBadRequest {
		t.Fatalf("an endpoint outside the tunnel = %d %s, want 400", w.Code, w.Body)
	}
	if w := post(`{"site_id":"node-a"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("missing fields = %d, want 400", w.Code)
	}
	if w := post(`not json`); w.Code != http.StatusBadRequest {
		t.Fatalf("bad json = %d", w.Code)
	}
	if w := post(enrollBody("")); w.Code != http.StatusCreated {
		t.Fatalf("setup = %d %s", w.Code, w.Body)
	}
	if _, _, err := f.store.Ensure(context.Background(), "computer-x", "node-a"); err != nil {
		t.Fatal(err)
	}
	if w := post(strings.Replace(enrollBody(""), "8093", "8094", 1)); w.Code != http.StatusConflict {
		t.Fatalf("changing a site with a computer = %d %s, want 409", w.Code, w.Body)
	}
	// A public caller, a relayed caller, a non-home vmctl.
	w := httptest.NewRecorder()
	r := sitesReq(http.MethodPost, enrollBody(""))
	r.Header.Del("X-Internal-Caller")
	r.RemoteAddr = "203.0.113.9:4444"
	h.HandleSites(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("public caller = %d", w.Code)
	}
	h.SetPlacements(f.store, "node-a")
	w = httptest.NewRecorder()
	h.HandleSites(w, sitesReq(http.MethodPost, enrollBody("")))
	if w.Code != http.StatusForbidden {
		t.Fatalf("a vmctl that is not the home = %d %s, want 403", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	h.HandleSites(w, sitesReq(http.MethodPut, ""))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT = %d", w.Code)
	}
}

func TestSiteEndpointsAreReadFromTheSitesTableAtTheTimeOfAMove(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	w.store.SetTunnel(tunnel())
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	local := w.home
	resolve := NewSiteEndpoints(w.store, placement.DefaultHomeSiteID, local, NewInstructionSigner(priv))

	if ep, err := resolve(ctx, placement.DefaultHomeSiteID); err != nil || ep != MoveEndpoint(local) {
		t.Fatalf("home = %v %v", ep, err)
	}
	if _, err := resolve(ctx, "node-a"); err == nil || !strings.Contains(err.Error(), "no endpoint") {
		t.Fatalf("a site row with no endpoint = %v, want a typed refusal naming the endpoint", err)
	}
	if _, err := resolve(ctx, "node-zz"); err == nil {
		t.Fatal("an unknown site resolved")
	}
	if _, _, err := w.store.EnrollSite(ctx, placement.SiteEnrollment{ID: "node-c", HostKeyID: "k", Endpoint: "http://10.66.0.2:8093"}); err != nil {
		t.Fatal(err)
	}
	ep, err := resolve(ctx, "node-c")
	c, ok := ep.(*SiteClient)
	if err != nil || !ok || c.BaseURL != "http://10.66.0.2:8093" || c.Site != "node-c" {
		t.Fatalf("enrolled site = %#v %v", ep, err)
	}
	// The lookup gives up with its caller.
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := resolve(gone, "node-c"); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled caller = %v", err)
	}
	// A later enrolment of a changed endpoint is seen by the next move, no restart.
	if _, _, err := w.store.EnrollSite(ctx, placement.SiteEnrollment{ID: "node-c", HostKeyID: "k", Endpoint: "http://10.66.0.2:8099"}); err != nil {
		t.Fatal(err)
	}
	ep, _ = resolve(ctx, "node-c")
	if ep.(*SiteClient).BaseURL != "http://10.66.0.2:8099" {
		t.Fatalf("the resolver cached the endpoint: %#v", ep)
	}
	// A row written by hand, past the enrolment's checks, is refused at the move.
	for _, bad := range []string{"https://evil.example:443", "http://127.0.0.1:8093", "http://10.66.0.1:8093", "http://10.200.0.2:8093", "http://10.66.0.2"} {
		if _, err := w.db.ExecContext(ctx, `UPDATE sites SET endpoint = ? WHERE site_id = 'node-c'`, bad); err != nil {
			t.Fatal(err)
		}
		if _, err := resolve(ctx, "node-c"); err == nil || !strings.Contains(err.Error(), "endpoint") {
			t.Fatalf("hand-written endpoint %q resolved: %v", bad, err)
		}
	}
	// With no tunnel configured no endpoint is valid at all.
	w.store.SetTunnel(placement.Tunnel{})
	if _, err := w.db.ExecContext(ctx, `UPDATE sites SET endpoint = 'http://10.66.0.2:8093' WHERE site_id = 'node-c'`); err != nil {
		t.Fatal(err)
	}
	if _, err := resolve(ctx, "node-c"); err == nil {
		t.Fatal("a site resolved with no tunnel configured")
	}
	w.store.SetTunnel(tunnel())
	// No instruction key: a site is refused with that reason, the home is not.
	noKey := NewSiteEndpoints(w.store, placement.DefaultHomeSiteID, local, nil)
	if _, err := noKey(ctx, "node-c"); err == nil || !strings.Contains(err.Error(), "instruction key") {
		t.Fatalf("no key = %v", err)
	}
	if _, err := noKey(ctx, placement.DefaultHomeSiteID); err != nil {
		t.Fatalf("home with no key = %v", err)
	}
}

// ---- G6: the guest release a cold move boots on the site --------------------------

func TestAMoveToASiteWithoutTheHomesGuestReleaseIsRefusedBeforeAnythingChanges(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.HomeRelease = func() string { return "release-home" }
	w.site.cfg.HasRelease = func(id string) bool { return id == "release-site" }
	w.site.cfg.CurrentRelease = func() string { return "release-site" }
	_, err := w.move()
	if !errors.Is(err, ErrPreflight) || !strings.Contains(err.Error(), "release-home") {
		t.Fatalf("err = %v, want a typed preflight refusal naming release-home", err)
	}
	if p := w.row(); p.State != placement.StatePlaced || p.SiteID != placement.DefaultHomeSiteID || p.Epoch != 1 {
		t.Fatalf("a refused preflight changed the row: %+v", p)
	}
	if w.siteRunning() || !w.homeRunning() {
		t.Fatal("a refused preflight started or stopped something")
	}
}

func TestAMoveWithNoNamedReleaseBootsTheHomesReleaseOrIsRefused(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.HomeRelease = func() string { return "" }
	if _, err := w.move(); !errors.Is(err, ErrPreflight) {
		t.Fatalf("home cannot say its release: err = %v, want ErrPreflight", err)
	}
	w.mover.HomeRelease = nil
	if _, err := w.move(); !errors.Is(err, ErrPreflight) {
		t.Fatalf("no release source: err = %v, want ErrPreflight", err)
	}
	if p := w.row(); p.State != placement.StatePlaced || p.Epoch != 1 {
		t.Fatalf("row = %+v", p)
	}
	w.mover.HomeRelease = func() string { return "release-1" }
	w.site.cfg.HasRelease = func(id string) bool { return id == "release-1" }
	if _, err := w.move(); err != nil {
		t.Fatalf("matching release: %v", err)
	}
	if p := w.row(); p.SiteID != "node-a" || p.State != placement.StatePlaced {
		t.Fatalf("row = %+v", p)
	}
}

func TestANamedReleaseOverridesTheHomesAndTheSiteMustHoldIt(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.HomeRelease = func() string { return "release-1" }
	w.site.cfg.HasRelease = func(id string) bool { return id == "release-1" }
	_, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: 1, GuestRelease: "release-2"})
	if !errors.Is(err, ErrPreflight) {
		t.Fatalf("err = %v, want ErrPreflight", err)
	}
}

// ---- the release a move names is recorded and reused ------------------------------

func TestTheReleaseOfAMoveIsRecordedInTheRowAndAResumeReusesIt(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.HomeRelease = func() string { return "release-1" }
	w.site.cfg.HasRelease = func(id string) bool { return id == "release-1" }
	w.siteH.failBoot = errors.New("no kernel")
	_, err := w.move()
	w.failedAt(StepStart, err)
	p := w.row()
	if !strings.Contains(p.Reason, "release:release-1") {
		t.Fatalf("the moving row does not record the release: %q", p.Reason)
	}
	// A deploy of home between the steps: it now says another release. The site
	// still holds only the first.
	w.mover.HomeRelease = func() string { return "release-2" }
	w.siteH.failBoot = nil
	if _, err := w.mover.Resume(context.Background(), testComputer, p.Epoch, MoveRequest{ComputerID: testComputer, TargetSite: "node-a"}); err != nil {
		t.Fatalf("the resume did not reuse the recorded release: %v", err)
	}
	if got := w.row(); got.SiteID != "node-a" || got.State != placement.StatePlaced {
		t.Fatalf("row = %+v", got)
	}
}

func TestAHeldMovesReleaseSurvivesAHomeDeployToo(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.HomeRelease = func() string { return "release-1" }
	w.site.cfg.HasRelease = func(id string) bool { return id == "release-1" }
	pm, err := w.mover.Prepare(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: 1})
	if err != nil {
		t.Fatal(err)
	}
	_ = pm
	if p := w.row(); !strings.Contains(p.Reason, "release:release-1") {
		t.Fatalf("the hold does not record the release: %q", p.Reason)
	}
}

func TestAHoldRecordsTheResolvedReleaseAndAResumeAfterAHomeDeployKeepsIt(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.HomeRelease = func() string { return "release-1" }
	w.site.cfg.HasRelease = func(id string) bool { return id == "release-1" }
	// The operator names no release: the hold must record home's, as resolved.
	w.mover.hook = func(step string) error {
		if step == StepHold {
			return errCrashed
		}
		return nil
	}
	if _, err := w.move(); !errors.Is(err, errCrashed) {
		t.Fatalf("err = %v, want the crash after the hold", err)
	}
	w.mover.hook = nil
	held := w.row()
	if !strings.Contains(held.Reason, "release:release-1") || !strings.Contains(held.Reason, "relepoch:1") {
		t.Fatalf("the hold's reason = %q, want the resolved release bound to epoch 1", held.Reason)
	}
	// Home deploys between the hold and the resume: the site still holds the first.
	w.mover.HomeRelease = func() string { return "release-2" }
	if _, err := w.mover.Resume(context.Background(), testComputer, held.Epoch, MoveRequest{ComputerID: testComputer, TargetSite: "node-a"}); err != nil {
		t.Fatalf("a resume after a home deploy: %v", err)
	}
	if got := w.row(); got.SiteID != "node-a" || got.State != placement.StatePlaced {
		t.Fatalf("row = %+v", got)
	}
}

func TestARecordedReleaseIsBoundToThisMovesEpoch(t *testing.T) {
	moving := placement.Placement{State: placement.StateMoving, Epoch: 3, Reason: "move:m head:h sha:s release:r1 relepoch:2"}
	if got := recordedRelease(moving); got != "r1" {
		t.Fatalf("moving row at epoch 3 from a move at epoch 2 = %q", got)
	}
	holding := placement.Placement{State: placement.StatePlaced, Epoch: 2, Reason: "move:m hold target:node-a release:r1 relepoch:2"}
	if got := recordedRelease(holding); got != "r1" {
		t.Fatalf("hold at epoch 2 = %q", got)
	}
	// A reason left by an earlier hold that was rolled back: the row's epoch moved on.
	stale := placement.Placement{State: placement.StatePlaced, Epoch: 4, Reason: "move:m hold target:node-a release:r1 relepoch:2"}
	if got := recordedRelease(stale); got != "" {
		t.Fatalf("a stale hold's release was replayed: %q", got)
	}
	staleMoving := placement.Placement{State: placement.StateMoving, Epoch: 5, Reason: "move:m head:h sha:s release:r1 relepoch:2"}
	if got := recordedRelease(staleMoving); got != "" {
		t.Fatalf("a stale moving row's release was replayed: %q", got)
	}
}

func TestASitesRedirectIsATypedFailureAndIsNeverFollowed(t *testing.T) {
	var hits int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer target.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/elsewhere", http.StatusTemporaryRedirect)
	}))
	defer site.Close()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	// Even a client the caller supplied, which would follow redirects, does not.
	c := &SiteClient{Site: "node-a", BaseURL: site.URL, Signer: NewInstructionSigner(priv), HTTP: &http.Client{}}
	_, err := c.Status(context.Background(), MoveComputer{ComputerID: "c", VMID: "v"}, 1)
	if !errors.Is(err, ErrSiteRedirect) {
		t.Fatalf("err = %v, want ErrSiteRedirect", err)
	}
	if hits != 0 {
		t.Fatalf("the redirect was followed (%d hits)", hits)
	}
}
