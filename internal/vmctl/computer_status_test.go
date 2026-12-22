package vmctl

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/server"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// csStatusEndpoint is a MoveEndpoint that answers only Status (and counts
// calls). Any mutating method promoted from the nil embedded interface panics,
// so a status read that tried to wake or start would fail the test loudly.
type csStatusEndpoint struct {
	MoveEndpoint
	site string

	mu     sync.Mutex
	calls  int
	starts int
	status EndpointStatus
	err    error
	block  bool
	onCall func(ctx context.Context, c MoveComputer, epoch int64)
}

func (e *csStatusEndpoint) SiteID() string { return e.site }

func (e *csStatusEndpoint) Status(ctx context.Context, c MoveComputer, epoch int64) (EndpointStatus, error) {
	e.mu.Lock()
	e.calls++
	block, err, st, onCall := e.block, e.err, e.status, e.onCall
	e.mu.Unlock()
	if onCall != nil {
		onCall(ctx, c, epoch)
	}
	if block {
		<-ctx.Done()
		return EndpointStatus{}, ctx.Err()
	}
	if err != nil {
		return EndpointStatus{}, err
	}
	return st, nil
}

func (e *csStatusEndpoint) Start(ctx context.Context, spec StartSpec) error {
	e.mu.Lock()
	e.starts++
	e.mu.Unlock()
	return nil
}

func (e *csStatusEndpoint) callCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls
}

type csFixture struct {
	t         *testing.T
	f         *placementFixture
	h         *Handler
	endpoints map[string]*csStatusEndpoint
	epErr     map[string]error
}

func newCSFixture(t *testing.T) *csFixture {
	t.Helper()
	f := newPlacementFixture(t)
	h := NewHandler(f.reg)
	h.SetPlacements(f.store, placement.DefaultHomeSiteID)
	if _, err := f.db.Exec(`INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','server','site','active',1,now())`); err != nil {
		t.Fatal(err)
	}
	cf := &csFixture{t: t, f: f, h: h, endpoints: map[string]*csStatusEndpoint{}, epErr: map[string]error{}}
	mover := &Mover{
		Store: f.store,
		Endpoints: func(_ context.Context, site string) (MoveEndpoint, error) {
			if ep, ok := cf.endpoints[site]; ok {
				return ep, nil
			}
			if err := cf.epErr[site]; err != nil {
				return nil, err
			}
			return nil, errors.New("no such site " + site)
		},
		Computer: func(ctx context.Context, computerID string) (MoveComputer, error) {
			own := f.reg.GetOwnershipByComputerID(computerID)
			if own == nil {
				return MoveComputer{}, errors.New("no computer " + computerID)
			}
			return MoveComputer{ComputerID: computerID, VMID: own.VMID, OwnerID: own.UserID, DesktopID: own.DesktopID, ComputerKind: computerKindForOwnership(own)}, nil
		},
	}
	h.SetMover(mover)
	return cf
}

func (c *csFixture) seedOwnership(user string, state VMState, epoch int64) *VMOwnership {
	c.t.Helper()
	cid := stableComputerID(user, PrimaryDesktopID, "")
	own := &VMOwnership{
		VMID: "vm-" + user, ComputerID: cid, UserID: user, DesktopID: PrimaryDesktopID,
		Kind: VMKindInteractive, WarmnessClass: WarmnessClassPrimary,
		State: state, Epoch: epoch, ComputerURL: "http://10.9.9.9:8085",
		CreatedAt: time.Now().UTC(), LastActiveAt: time.Now().UTC(),
	}
	c.f.reg.mu.Lock()
	c.f.reg.ownerships[ownershipKey(user, PrimaryDesktopID)] = own
	c.f.reg.mu.Unlock()
	return c.f.reg.GetOwnershipForComputer(user, cid)
}

func (c *csFixture) seedPlacement(cid, site string, epoch int64, state, target string) {
	c.t.Helper()
	stuck := ""
	if state == placement.StateRecovering {
		stuck = placement.StuckMark(placement.StuckAbandoning, "test")
	}
	_, err := c.f.db.Exec(`INSERT INTO placements (computer_id, site_id, epoch, state, target_site_id, reason, stuck, kind, updated_at)
		VALUES (?, ?, ?, ?, ?, 'test', ?, 'computer', now())`, cid, site, epoch, state, target, stuck)
	if err != nil {
		c.t.Fatal(err)
	}
}

func (c *csFixture) setHold(cid, reason, heldBy string) {
	c.t.Helper()
	c.f.reg.mu.Lock()
	for _, own := range c.f.reg.ownerships {
		if own != nil && stableComputerID(own.UserID, own.DesktopID, own.ComputerID) == cid {
			own.HoldStatus = &MaintenanceHold{Reason: reason, HeldBy: heldBy, HeldAt: time.Now().UTC()}
		}
	}
	c.f.reg.mu.Unlock()
}

func (c *csFixture) statusRequest(user, cid string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/internal/vmctl/computers/"+url.PathEscape(cid)+"/status?user_id="+url.QueryEscape(user), nil)
	r.RemoteAddr = "127.0.0.1:41100"
	r.Header.Set("X-Internal-Caller", "true")
	r.SetPathValue("computerID", cid)
	return r
}

func (c *csFixture) listRequest(user string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/internal/vmctl/computers/status?user_id="+url.QueryEscape(user), nil)
	r.RemoteAddr = "127.0.0.1:41100"
	r.Header.Set("X-Internal-Caller", "true")
	return r
}

func (c *csFixture) getStatus(user, cid string) (int, ComputerStatus, string) {
	c.t.Helper()
	w := httptest.NewRecorder()
	c.h.HandleComputerStatus(w, c.statusRequest(user, cid))
	var st ComputerStatus
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
			c.t.Fatalf("decode status: %v body=%s", err, w.Body)
		}
	}
	return w.Code, st, w.Body.String()
}

func (c *csFixture) getStatuses(user string) (int, []ComputerStatus, string) {
	c.t.Helper()
	w := httptest.NewRecorder()
	c.h.HandleComputerStatuses(w, c.listRequest(user))
	var body ComputerStatuses
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			c.t.Fatalf("decode statuses: %v body=%s", err, w.Body)
		}
	}
	return w.Code, body.Computers, w.Body.String()
}

func (c *csFixture) assertNoSpawn() {
	c.t.Helper()
	c.f.mgr.mu.Lock()
	defer c.f.mgr.mu.Unlock()
	if n := len(c.f.mgr.boots) + len(c.f.mgr.resumes) + len(c.f.mgr.recovers) + len(c.f.mgr.refreshes); n != 0 {
		c.t.Fatalf("a status read spawned: boots=%d resumes=%v recovers=%v refreshes=%v", len(c.f.mgr.boots), c.f.mgr.resumes, c.f.mgr.recovers, c.f.mgr.refreshes)
	}
}

func TestComputerStatusHomePlacedUsesHomeRowWithoutSiteCall(t *testing.T) {
	c := newCSFixture(t)
	own := c.seedOwnership("user-home", VMStateActive, 9)
	c.seedPlacement(stableComputerID("user-home", PrimaryDesktopID, ""), placement.DefaultHomeSiteID, 1, placement.StatePlaced, "")
	ep := &csStatusEndpoint{site: placement.DefaultHomeSiteID}
	c.endpoints[placement.DefaultHomeSiteID] = ep

	code, st, body := c.getStatus("user-home", own.ComputerID)
	if code != http.StatusOK {
		t.Fatalf("status = %d %s", code, body)
	}
	if st.State != string(VMStateActive) || st.Epoch != 9 || !st.OnHome || st.PlacementState != placement.StatePlaced || st.SiteID != placement.DefaultHomeSiteID {
		t.Fatalf("home status = %+v", st)
	}
	if !st.Observed || st.Held || st.SiteStatus != nil {
		t.Fatalf("home status observed/site = %+v", st)
	}
	if ep.callCount() != 0 {
		t.Fatalf("home placed status called site %d times", ep.callCount())
	}
	c.assertNoSpawn()
}

func TestComputerStatusRemotePlacedReportsSiteStateNotStaleHomeRow(t *testing.T) {
	c := newCSFixture(t)
	own := c.seedOwnership("user-remote", VMStateStopped, 2065)
	cid := own.ComputerID
	c.seedPlacement(cid, "node-a", 7, placement.StatePlaced, "")
	c.setHold(cid, "operator maintenance", "operator")
	ep := &csStatusEndpoint{site: "node-a", status: EndpointStatus{
		Site: "node-a", Running: true, Healthy: true, BootEpoch: 2144,
		RecordPhase: "running", GuestAddress: "10.200.0.2",
	}}
	c.endpoints["node-a"] = ep

	code, st, body := c.getStatus("user-remote", cid)
	if code != http.StatusOK {
		t.Fatalf("status = %d %s", code, body)
	}
	if st.OnHome || st.State != "" || st.Epoch != 0 {
		t.Fatalf("remote status copied stale home row: %+v", st)
	}
	if st.PlacementState != placement.StatePlaced || st.SiteID != "node-a" || st.PlacementEpoch != 7 || !st.Observed || st.SiteStatus == nil {
		t.Fatalf("remote placement/observation = %+v", st)
	}
	if !st.SiteStatus.Running || !st.SiteStatus.Healthy || st.SiteStatus.BootEpoch != 2144 || st.SiteStatus.Site != "node-a" {
		t.Fatalf("remote site status = %+v", st.SiteStatus)
	}
	if !st.Held || st.HoldReason != "operator maintenance" || st.HeldBy != "operator" {
		t.Fatalf("home registry hold not carried: %+v", st)
	}
	if ep.callCount() != 1 {
		t.Fatalf("site status calls = %d, want 1", ep.callCount())
	}
	c.assertNoSpawn()
}

func TestComputerStatusRemotePlacedCarriesRecordPhaseForStartingVM(t *testing.T) {
	c := newCSFixture(t)
	own := c.seedOwnership("user-starting", VMStateStopped, 100)
	c.seedPlacement(own.ComputerID, "node-a", 4, placement.StatePlaced, "")
	c.endpoints["node-a"] = &csStatusEndpoint{site: "node-a", status: EndpointStatus{
		Site: "node-a", Running: false, Healthy: false, BootEpoch: 301, RecordPhase: "starting",
	}}
	code, st, body := c.getStatus("user-starting", own.ComputerID)
	if code != http.StatusOK || !st.Observed || st.SiteStatus == nil || st.SiteStatus.RecordPhase != "starting" {
		t.Fatalf("starting status = %d %+v %s", code, st, body)
	}
}

func TestComputerStatusMovingRecoveringRemovedNeverDialSite(t *testing.T) {
	for _, state := range []string{placement.StateMoving, placement.StateRecovering, placement.StateRemoved} {
		t.Run(state, func(t *testing.T) {
			c := newCSFixture(t)
			own := c.seedOwnership("user-"+state, VMStateStopped, 2065)
			c.seedPlacement(own.ComputerID, "node-a", 8, state, "node-a")
			ep := &csStatusEndpoint{site: "node-a", status: EndpointStatus{Site: "node-a", Running: true, Healthy: true, BootEpoch: 999}}
			c.endpoints["node-a"] = ep

			code, st, body := c.getStatus("user-"+state, own.ComputerID)
			if code != http.StatusOK {
				t.Fatalf("status = %d %s", code, body)
			}
			if st.PlacementState != state || st.State != state || st.Epoch != 0 || st.Observed || st.SiteStatus != nil || st.OnHome {
				t.Fatalf("%s status = %+v", state, st)
			}
			if st.PlacementEpoch != 8 || st.SiteID != "node-a" {
				t.Fatalf("%s placement = %+v", state, st)
			}
			if ep.callCount() != 0 {
				t.Fatalf("%s status dialed the site %d times", state, ep.callCount())
			}
			c.assertNoSpawn()
		})
	}
}

func TestComputerStatusUnobservedSiteErrorsAreSanitizedAndNeverPanic(t *testing.T) {
	c := newCSFixture(t)
	own := c.seedOwnership("user-err", VMStateStopped, 2065)
	c.seedPlacement(own.ComputerID, "node-a", 5, placement.StatePlaced, "")
	c.endpoints["node-a"] = &csStatusEndpoint{site: "node-a", err: errors.New("dial tcp 10.200.0.9:8443: connect: connection refused")}

	code, st, body := c.getStatus("user-err", own.ComputerID)
	if code != http.StatusOK {
		t.Fatalf("status = %d %s", code, body)
	}
	if st.Observed || st.SiteStatus != nil || st.State != "" || st.Epoch != 0 {
		t.Fatalf("unobserved status = %+v", st)
	}
	if st.ObservationError == "" || strings.Contains(st.ObservationError, "10.200") || strings.Contains(st.ObservationError, "8443") || strings.Contains(st.ObservationError, "dial") {
		t.Fatalf("observation_error not sanitized: %q", st.ObservationError)
	}
	if st.PlacementState != placement.StatePlaced || st.SiteID != "node-a" || st.PlacementEpoch != 5 {
		t.Fatalf("placement kept while unobserved: %+v", st)
	}

	// No mover installed at all: structured unobserved, no panic.
	c.h.SetMover(nil)
	code, st, body = c.getStatus("user-err", own.ComputerID)
	if code != http.StatusOK || st.Observed || st.ObservationError == "" {
		t.Fatalf("nil mover status = %d %+v %s", code, st, body)
	}

	// Endpoint whose answer names another site is not believed.
	c = newCSFixture(t)
	own = c.seedOwnership("user-mm", VMStateStopped, 2065)
	c.seedPlacement(own.ComputerID, "node-a", 5, placement.StatePlaced, "")
	c.endpoints["node-a"] = &csStatusEndpoint{site: "node-a", status: EndpointStatus{Site: "node-c", Running: true, Healthy: true, BootEpoch: 12}}
	code, st, _ = c.getStatus("user-mm", own.ComputerID)
	if code != http.StatusOK || st.Observed || st.SiteStatus != nil || !strings.Contains(st.ObservationError, "mismatch") {
		t.Fatalf("site mismatch status = %d %+v", code, st)
	}
	c.assertNoSpawn()
}

func TestComputerStatusConcurrentMoveDoesNotMixSiteStateWithNewEpoch(t *testing.T) {
	c := newCSFixture(t)
	own := c.seedOwnership("user-race", VMStateStopped, 2065)
	cid := own.ComputerID
	c.seedPlacement(cid, "node-a", 5, placement.StatePlaced, "")
	ep := &csStatusEndpoint{site: "node-a", status: EndpointStatus{Site: "node-a", Running: true, Healthy: true, BootEpoch: 2144}}
	ep.onCall = func(ctx context.Context, _ MoveComputer, _ int64) {
		if _, err := c.f.db.ExecContext(ctx, `UPDATE placements SET state=?, epoch=?, target_site_id='' WHERE computer_id=?`, placement.StateMoving, 6, cid); err != nil {
			t.Errorf("update placement: %v", err)
		}
	}
	c.endpoints["node-a"] = ep

	code, st, body := c.getStatus("user-race", cid)
	if code != http.StatusOK {
		t.Fatalf("status = %d %s", code, body)
	}
	if st.Observed || st.SiteStatus != nil || st.ObservationError != "placement changed during status read" {
		t.Fatalf("race status = %+v", st)
	}
	if st.PlacementState != placement.StateMoving || st.PlacementEpoch != 6 || st.Epoch != 0 {
		t.Fatalf("race placement = %+v", st)
	}
}

func TestComputerStatusListBoundsSiteTimeoutOncePerSite(t *testing.T) {
	oldSite, oldList := computerStatusSiteCallTimeout, computerStatusListTimeout
	computerStatusSiteCallTimeout = 40 * time.Millisecond
	computerStatusListTimeout = 2 * time.Second
	defer func() { computerStatusSiteCallTimeout, computerStatusListTimeout = oldSite, oldList }()

	// Both computers belong to the same user and the same silent site: the
	// first row pays one timeout, the second asks the site nothing.
	c := newCSFixture(t)
	x := c.seedOwnership("user-two", VMStateStopped, 1)
	yOwn := &VMOwnership{VMID: "vm-user-two-branch", ComputerID: stableComputerID("user-two", "branch", ""),
		UserID: "user-two", DesktopID: "branch", Kind: VMKindInteractive, WarmnessClass: WarmnessClassPrimary,
		State: VMStateStopped, Epoch: 2, ComputerURL: "http://10.9.9.9:8085"}
	c.f.reg.mu.Lock()
	c.f.reg.ownerships[ownershipKey("user-two", "branch")] = yOwn
	c.f.reg.mu.Unlock()
	c.seedPlacement(x.ComputerID, "node-a", 5, placement.StatePlaced, "")
	c.seedPlacement(yOwn.ComputerID, "node-a", 5, placement.StatePlaced, "")
	ep := &csStatusEndpoint{site: "node-a", block: true}
	c.endpoints["node-a"] = ep

	start := time.Now()
	code, statuses, body := c.getStatuses("user-two")
	elapsed := time.Since(start)
	if code != http.StatusOK {
		t.Fatalf("list = %d %s", code, body)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("list took %s; dead site timeout was not bounded once", elapsed)
	}
	if ep.callCount() != 1 {
		t.Fatalf("dead site dialed %d times in one list, want 1", ep.callCount())
	}
	if len(statuses) != 2 {
		t.Fatalf("statuses = %d, want 2", len(statuses))
	}
	for _, st := range statuses {
		if st.Observed || st.SiteStatus != nil || st.ObservationError != "site status observation timed out" || st.Epoch != 0 {
			t.Fatalf("timed-out status = %+v", st)
		}
	}
}

func TestComputerStatusRefusesServiceIDsForeignUsersAndPublicCallers(t *testing.T) {
	c := newCSFixture(t)
	own := c.seedOwnership("user-auth", VMStateStopped, 1)

	// Service principal is refused with the typed wrong-kind refusal, never read.
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/internal/vmctl/computers/service:probe/status?user_id=user-auth", nil)
	r.RemoteAddr = "127.0.0.1:41100"
	r.Header.Set("X-Internal-Caller", "true")
	r.SetPathValue("computerID", "service:probe")
	c.h.HandleComputerStatus(w, r)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), sc.CodeWrongKind) {
		t.Fatalf("service id status = %d %s, want 403 wrong_kind", w.Code, w.Body.String())
	}

	if code, _, _ := c.getStatus("other-user", own.ComputerID); code != http.StatusNotFound {
		t.Fatalf("foreign user status = %d, want 404", code)
	}
	if code, _, _ := c.getStatus("user-auth", "computer-unknown"); code != http.StatusNotFound {
		t.Fatalf("unknown computer status = %d, want 404", code)
	}
	if code, _, _ := c.getStatus("user-auth", own.ComputerID); code != http.StatusOK {
		t.Fatalf("owner status = %d, want 200", code)
	}

	// Public caller, relayed request and wrong method are refused.
	for name, mutate := range map[string]func(*http.Request){
		"public":  func(r *http.Request) { r.RemoteAddr = "203.0.113.9:4444" },
		"relayed": func(r *http.Request) { r.Header.Set("X-Choir-Relayed-Site", "node-a") },
		"method":  func(r *http.Request) { r.Method = http.MethodPost },
	} {
		req := c.statusRequest("user-auth", own.ComputerID)
		mutate(req)
		w := httptest.NewRecorder()
		c.h.HandleComputerStatus(w, req)
		want := http.StatusForbidden
		if name == "method" {
			want = http.StatusMethodNotAllowed
		}
		if w.Code != want {
			t.Errorf("%s status = %d, want %d", name, w.Code, want)
		}
	}
}

func TestComputerStatusListIsScopedToUserAndInteractiveKind(t *testing.T) {
	c := newCSFixture(t)
	a := c.seedOwnership("user-list", VMStateActive, 3)
	b := c.seedOwnership("user-other", VMStateActive, 4)
	c.endpoints[placement.DefaultHomeSiteID] = &csStatusEndpoint{site: placement.DefaultHomeSiteID}
	// No placement rows: home placement mode is exercised via Ensure.
	if _, _, err := c.f.store.Ensure(context.Background(), a.ComputerID, placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.f.store.Ensure(context.Background(), b.ComputerID, placement.DefaultHomeSiteID); err != nil {
		t.Fatal(err)
	}
	code, statuses, body := c.getStatuses("user-list")
	if code != http.StatusOK || len(statuses) != 1 || statuses[0].ComputerID != a.ComputerID {
		t.Fatalf("list = %d %+v %s", code, statuses, body)
	}
	// Missing user_id is a bad request.
	w := httptest.NewRecorder()
	c.h.HandleComputerStatuses(w, c.listRequest(""))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("list without user = %d, want 400", w.Code)
	}
}

func TestSiteStatusReadVerifiesWithoutBindingOrWritingHostState(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	// newSiteFixture has no state file; build one with a state file to prove no
	// write occurs on the status path.
	stateFile := filepath.Join(t.TempDir(), "site-state.json")
	ctl, err := NewSiteController(SiteConfig{
		SiteID: "node-a", StateDir: t.TempDir(), StateFile: stateFile,
		Verifier: NewInstructionVerifier(f.pub, "node-a"), Host: f.host,
		FreeDisk:   func(string) (uint64, error) { return 1 << 40, nil },
		FreeMemMiB: func() (int, error) { return 1 << 20, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ctl.images.WriteChunk("vm1", 2, 4, 0, []byte("abcd"), false, 0); err != nil {
		t.Fatal(err)
	}
	if err := ctl.images.Finish("vm1", 2, 4, "t1:27b22cabdd1cacb0d951ccdad1f90e38676f94e1e9491ed5e9f7e4361cf46be8"); err != nil {
		t.Fatal(err)
	}
	// Seed a record mid-boot so status must expose the record phase.
	ctl.hc.mu.Lock()
	ctl.hc.st.VMs["vm1"] = &siteVMRecord{ComputerID: "c1", VMID: "vm1", Kind: sc.KindComputer, PlacementEpoch: 2, BootEpoch: 2144, Phase: "starting"}
	ctl.hc.mu.Unlock()

	// Signed status works, reports record_phase, and never binds or writes.
	// Serve ctl itself on a server.
	s := server.NewServer("site-status-test", "0")
	ctl.RegisterSiteRoutes(s)
	srv := httptest.NewServer(s)
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/internal/site/status?vm_id=vm1", nil)
	if err := f.signer.Sign(req, "status", "c1", 2, "node-a", nil); err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || body["record_phase"] != "starting" {
		t.Fatalf("site status = %d %v, want record_phase starting", resp.StatusCode, body)
	}
	ctl.hc.mu.Lock()
	bound := len(ctl.hc.st.Bound)
	ctl.hc.mu.Unlock()
	if bound != 0 {
		t.Fatalf("status bound vm id on host: %v", ctl.hc.st.Bound)
	}
	if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
		t.Fatalf("status wrote host state file: %v", err)
	}

	// VerifyVM itself validates canonical ids and refuses a different computer
	// only once a binding exists, without creating one.
	if err := ctl.hc.VerifyVM("vm1", "c1"); err != nil {
		t.Fatalf("VerifyVM unbound = %v", err)
	}
	if err := ctl.hc.VerifyVM("bad/id", "c1"); err == nil {
		t.Fatal("VerifyVM accepted a non-canonical vm id")
	}
	if err := ctl.hc.VerifyVM("vm1", "service:probe"); err == nil {
		t.Fatal("VerifyVM accepted a service computer id")
	}
	if err := ctl.hc.Touch("vm1", "c1"); err != nil {
		t.Fatalf("Touch bind = %v", err)
	}
	if err := ctl.hc.VerifyVM("vm1", "c2"); err == nil {
		t.Fatal("VerifyVM accepted another computer after binding")
	}
}
