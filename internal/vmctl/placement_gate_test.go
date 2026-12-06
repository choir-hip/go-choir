package vmctl

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/purgeguard"
)

func TestMain(m *testing.M) { os.Exit(dbxtest.Main(m)) }

// placementFixture is a registry with a mock manager and a placement gate on
// a fresh control database, as vmctl runs on node-b.
type placementFixture struct {
	t     *testing.T
	db    *sql.DB
	store *placement.Store
	gate  *StorePlacementGate
	reg   *OwnershipRegistry
	mgr   *mockVMManager
}

func newPlacementFixture(t *testing.T) *placementFixture {
	t.Helper()
	db := dbxtest.Postgres(t)
	store := placement.NewStore(db)
	if err := store.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	f := &placementFixture{t: t, db: db, store: store, gate: NewStorePlacementGate(store, placement.DefaultHomeSiteID)}
	f.mgr = &mockVMManager{getVMs: map[string]*VMInstanceInfo{}}
	f.reg = f.newRegistry()
	return f
}

func (f *placementFixture) newRegistry() *OwnershipRegistry {
	reg := NewOwnershipRegistry("http://127.0.0.1:8085")
	reg.SetVMManager(f.mgr)
	reg.SetPlacementGate(f.gate)
	return reg
}

func (f *placementFixture) computerID(user string) string {
	own := f.reg.GetOwnership(user)
	if own == nil {
		f.t.Fatalf("no ownership for %s", user)
	}
	return stableComputerID(own.UserID, own.DesktopID, own.ComputerID)
}

// sleep leaves the user's computer stopped, with no tracked VM.
func (f *placementFixture) sleep(user string) {
	f.t.Helper()
	if err := f.reg.StopVM(user); err != nil {
		f.t.Fatalf("StopVM: %v", err)
	}
	f.mgr.mu.Lock()
	f.mgr.getVMs = map[string]*VMInstanceInfo{}
	f.mgr.mu.Unlock()
}

func (f *placementFixture) noSpawn() {
	f.t.Helper()
	m := f.mgr
	m.mu.Lock()
	defer m.mu.Unlock()
	if n := len(m.boots) + len(m.resumes) + len(m.recovers) + len(m.refreshes); n != 0 {
		f.t.Fatalf("a refused start spawned: boots %d resumes %v recovers %v refreshes %v", len(m.boots), m.resumes, m.recovers, m.refreshes)
	}
}

func TestPlacementNewComputerIsPlacedInTheStepThatCreatesIt(t *testing.T) {
	f := newPlacementFixture(t)
	var atBoot placement.Placement
	f.mgr.bootHook = func(cfg VMManagerConfig) {
		p, err := f.store.Get(context.Background(), cfg.ComputerID)
		if err != nil {
			t.Errorf("no placement when the VM booted: %v", err)
		}
		atBoot = p
	}
	if _, err := f.reg.ResolveOrAssign("user-new"); err != nil {
		t.Fatal(err)
	}
	if atBoot.SiteID != placement.DefaultHomeSiteID || atBoot.Epoch != 1 || atBoot.State != placement.StatePlaced {
		t.Fatalf("placement at boot = %+v", atBoot)
	}
}

func TestPlacementRowCannotBeWrittenRefusesTheNewComputerAndLeavesNothing(t *testing.T) {
	f := newPlacementFixture(t)
	setPlacementRetryWindow(t, 100*time.Millisecond)
	_ = f.db.Close() // the control database is gone
	_, err := f.reg.ResolveOrAssign("user-nodb")
	if err == nil {
		t.Fatal("a computer was created with no placement")
	}
	if f.reg.GetOwnership("user-nodb") != nil || len(f.mgr.boots) != 0 {
		t.Fatalf("refused creation left an ownership or a boot: %v boots=%d", f.reg.GetOwnership("user-nodb"), len(f.mgr.boots))
	}
}

func TestPlacementMissingRowDoesNotBootAndSaysWhy(t *testing.T) {
	f := newPlacementFixture(t)
	if _, err := f.reg.ResolveOrAssign("user-norow"); err != nil {
		t.Fatal(err)
	}
	id := f.computerID("user-norow")
	f.sleep("user-norow")
	if _, err := f.db.Exec(`DELETE FROM placements WHERE computer_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	before := len(f.mgr.boots)
	_, err := f.reg.ResumeVM("user-norow")
	if err == nil {
		t.Fatal("a computer with no placement row booted")
	}
	var refusal *PlacementRefusal
	if !asPlacementRefusal(err, &refusal) || !strings.Contains(err.Error(), "no placement") || !strings.Contains(err.Error(), id) {
		t.Fatalf("error does not say the placement is missing: %v", err)
	}
	if len(f.mgr.boots) != before {
		t.Fatal("the manager was asked to boot")
	}
	if IsTransientStartRefusal(err) {
		t.Fatal("a missing placement is not transient")
	}
}

func TestPlacementNamingAnotherSiteRefusesBootWakeAndRefresh(t *testing.T) {
	f := newPlacementFixture(t)
	if _, err := f.reg.ResolveOrAssign("user-away"); err != nil {
		t.Fatal(err)
	}
	id := f.computerID("user-away")
	if _, err := f.db.Exec(`INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','server','site','active',1,now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Move(context.Background(), id, 1, "node-a", placement.StatePlaced, "", "test"); err != nil {
		t.Fatal(err)
	}
	f.sleep("user-away")
	f.mgr.mu.Lock()
	f.mgr.boots = nil
	f.mgr.mu.Unlock()

	if _, err := f.reg.ResumeVM("user-away"); err == nil || !strings.Contains(err.Error(), "node-a") {
		t.Fatalf("wake: %v, want a refusal naming node-a", err)
	}
	if _, err := f.reg.RefreshVMForDesktop("user-away", PrimaryDesktopID); err == nil || !strings.Contains(err.Error(), "node-a") {
		t.Fatalf("refresh: %v, want a refusal naming node-a", err)
	}
	if err := f.reg.MarkUnhealthy("user-away"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.reg.RecoverVM("user-away"); err == nil || !strings.Contains(err.Error(), "node-a") {
		t.Fatalf("recover: %v, want a refusal naming node-a", err)
	}
	f.noSpawn()
}

func TestPlacementRestartChangesNoPlacement(t *testing.T) {
	f := newPlacementFixture(t)
	for _, u := range []string{"user-1", "user-2"} {
		if _, err := f.reg.ResolveOrAssign(u); err != nil {
			t.Fatal(err)
		}
	}
	before, _ := f.store.List(context.Background())
	// A vmctl restart: the schema step, the backfill from the ownerships and a
	// wake, all again, on a new registry.
	if err := f.store.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	reg2 := f.newRegistry()
	reg2.ownerships = f.reg.ownerships
	reg2.vmByID = f.reg.vmByID
	if _, err := reg2.BackfillPlacements(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.reg.StopVM("user-1")
	if _, err := reg2.ResumeVM("user-1"); err != nil {
		t.Fatal(err)
	}
	after, _ := f.store.List(context.Background())
	if len(before) != 2 || len(after) != 2 {
		t.Fatalf("rows before %d after %d", len(before), len(after))
	}
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("a restart changed a placement: %+v -> %+v", before[i], after[i])
		}
	}
}

func TestPlacementDeployRefreshChangesNoPlacement(t *testing.T) {
	f := newPlacementFixture(t)
	if _, err := f.reg.ResolveOrAssign("user-dr"); err != nil {
		t.Fatal(err)
	}
	f.mgr.mu.Lock()
	f.mgr.getVMs[f.reg.GetOwnership("user-dr").VMID] = &VMInstanceInfo{HostURL: "http://127.0.0.1:9001", Epoch: 1, Healthy: true, State: "running"}
	f.mgr.mu.Unlock()
	before, _ := f.store.List(context.Background())
	if _, err := f.reg.RefreshVMForDesktop("user-dr", PrimaryDesktopID); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if len(f.mgr.refreshes) != 1 {
		t.Fatalf("the refresh did not run: %d", len(f.mgr.refreshes))
	}
	after, _ := f.store.List(context.Background())
	if len(before) != 1 || len(after) != 1 || before[0] != after[0] {
		t.Fatalf("a refresh changed a placement: %+v -> %+v", before, after)
	}
}

func TestPlacementBackfillIsIdempotentAndNeverBumpsAnEpoch(t *testing.T) {
	db := dbxtest.Postgres(t)
	store := placement.NewStore(db)
	ctx := context.Background()
	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	reg := NewOwnershipRegistry("")
	for _, u := range []string{"u1", "u2", "u3"} {
		reg.ownerships[ownershipKey(u, PrimaryDesktopID)] = &VMOwnership{VMID: "vm-" + u, UserID: u, DesktopID: PrimaryDesktopID, State: VMStateStopped}
	}
	reg.SetPlacementGate(NewStorePlacementGate(store, placement.DefaultHomeSiteID))
	n, err := reg.BackfillPlacements(ctx)
	if err != nil || n != 3 {
		t.Fatalf("first backfill wrote %d: %v", n, err)
	}
	rows, _ := store.List(ctx)
	// One computer was moved on by the placer before the next start.
	if _, err := store.Move(ctx, rows[0].ComputerID, 1, placement.DefaultHomeSiteID, placement.StatePlaced, "", "test"); err != nil {
		t.Fatal(err)
	}
	rows, _ = store.List(ctx)
	for i := 0; i < 3; i++ {
		if n, err := reg.BackfillPlacements(ctx); err != nil || n != 0 {
			t.Fatalf("backfill #%d wrote %d: %v", i, n, err)
		}
	}
	again, _ := store.List(ctx)
	for i := range rows {
		if rows[i] != again[i] {
			t.Fatalf("backfill changed %+v -> %+v", rows[i], again[i])
		}
	}
}

func TestPlacementRemovingAComputerTombstonesItsPlacement(t *testing.T) {
	f := newPlacementFixture(t)
	if _, err := f.reg.ResolveOrAssign("user-rm"); err != nil {
		t.Fatal(err)
	}
	id := f.computerID("user-rm")
	if err := f.reg.RemoveOwnership("user-rm"); err != nil {
		t.Fatal(err)
	}
	p, err := f.store.Get(context.Background(), id)
	if err != nil || p.State != placement.StateRemoved {
		t.Fatalf("placement after removal = %+v err=%v", p, err)
	}
	// The same user comes back: the same stable id, the next epoch.
	if _, err := f.reg.ResolveOrAssign("user-rm"); err != nil {
		t.Fatal(err)
	}
	p, _ = f.store.Get(context.Background(), id)
	if p.State != placement.StatePlaced || p.Epoch != 3 {
		t.Fatalf("placement after recreation = %+v", p)
	}
}

func TestPlacementDatabaseUnreachableRefusesAWakeAsTransient(t *testing.T) {
	f := newPlacementFixture(t)
	setPlacementRetryWindow(t, 100*time.Millisecond)
	if _, err := f.reg.ResolveOrAssign("user-pg"); err != nil {
		t.Fatal(err)
	}
	f.sleep("user-pg")
	_ = f.db.Close()
	_, err := f.reg.ResumeVM("user-pg")
	if err == nil {
		t.Fatal("a wake went ahead with no way to read its placement")
	}
	if !IsTransientStartRefusal(err) {
		t.Fatalf("an unreachable control database must be retriable, got %v", err)
	}
}

func TestPlacementInitFailsLoudlyWhenTheDatabaseOrTheSiteIsWrong(t *testing.T) {
	ctx := context.Background()
	reg := NewOwnershipRegistry("")
	// Unreachable database: no gate is installed and the error is returned,
	// so the caller keeps retrying and vmctl never serves.
	db := dbxtest.Postgres(t)
	_ = db.Close()
	if _, err := InitPlacements(ctx, reg, db, placement.DefaultHomeSiteID); err == nil {
		t.Fatal("InitPlacements succeeded on a closed database")
	}
	if reg.placementGateHandle() != nil {
		t.Fatal("a gate was installed after a failed init")
	}
	// A configured site id that has no row is a configuration error.
	db2 := dbxtest.Postgres(t)
	// Today's database: node-b is home. (On a FRESH database a home vmctl seeds
	// its own id, so a typo there is seeded, not refused: see home_site_id_test.)
	if err := placement.NewStore(db2).EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := InitPlacements(ctx, reg, db2, "node-typo"); err == nil || !strings.Contains(err.Error(), "node-typo") {
		t.Fatalf("unknown site: %v", err)
	}
	if reg.placementGateHandle() != nil {
		t.Fatal("a gate was installed for an unknown site")
	}
	// The good case installs the gate and backfills.
	reg.ownerships[ownershipKey("u", PrimaryDesktopID)] = &VMOwnership{VMID: "vm-u", UserID: "u", DesktopID: PrimaryDesktopID, State: VMStateStopped}
	store, err := InitPlacements(ctx, reg, db2, placement.DefaultHomeSiteID)
	if err != nil || reg.placementGateHandle() == nil {
		t.Fatalf("init: %v", err)
	}
	if rows, _ := store.List(ctx); len(rows) != 1 || rows[0].Epoch != 1 {
		t.Fatalf("backfill = %+v", rows)
	}
}

func placementRoutesFixture(t *testing.T) (*placementFixture, *Handler) {
	f := newPlacementFixture(t)
	h := NewHandler(f.reg)
	h.SetPlacements(f.store, placement.DefaultHomeSiteID)
	return f, h
}

func internalReq(method, path, body string) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-Internal-Caller", "true")
	r.SetPathValue("id", strings.TrimSuffix(strings.TrimPrefix(path, "/internal/vmctl/sites/"), "/state"))
	return r
}

func TestPlacementRoutesListAndSiteStateCompareAndSwap(t *testing.T) {
	f, h := placementRoutesFixture(t)
	if _, err := f.reg.ResolveOrAssign("user-rt"); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.HandlePlacements(w, internalReq(http.MethodGet, "/internal/vmctl/placements", ""))
	var list struct {
		Placements []placement.Placement `json:"placements"`
		Sites      []placement.Site      `json:"sites"`
		SiteID     string                `json:"site_id"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Placements) != 1 || list.Placements[0].SiteID != "node-b" || len(list.Sites) != 1 || list.SiteID != "node-b" {
		t.Fatalf("list = %d %s", w.Code, w.Body)
	}

	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.HandleSiteState(w, internalReq(http.MethodPost, "/internal/vmctl/sites/node-b/state", body))
		return w
	}
	if w := post(`{"state":"draining","expected_epoch":1}`); w.Code != 200 {
		t.Fatalf("state write = %d %s", w.Code, w.Body)
	}
	if w := post(`{"state":"active","expected_epoch":1}`); w.Code != http.StatusConflict {
		t.Fatalf("stale state write = %d %s, want 409", w.Code, w.Body)
	}
	if w := post(`{"state":"bogus","expected_epoch":2}`); w.Code != http.StatusBadRequest {
		t.Fatalf("bogus state = %d", w.Code)
	}
	if w := post(`{"state":"active"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("missing expected_epoch = %d, want 400", w.Code)
	}
	// Not an internal caller: refused.
	w = httptest.NewRecorder()
	r := internalReq(http.MethodGet, "/internal/vmctl/placements", "")
	r.Header.Del("X-Internal-Caller")
	r.RemoteAddr = "203.0.113.9:4444"
	h.HandlePlacements(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("public caller = %d", w.Code)
	}
}

func TestPlacementOnlyTheHomeWritesSiteState(t *testing.T) {
	f, h := placementRoutesFixture(t)
	if _, err := f.db.Exec(`INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','server','site,edge','active',1,now())`); err != nil {
		t.Fatal(err)
	}
	h.SetPlacements(f.store, "node-a") // a vmctl that is a site but not the home
	w := httptest.NewRecorder()
	h.HandleSiteState(w, internalReq(http.MethodPost, "/internal/vmctl/sites/node-a/state", `{"state":"draining","expected_epoch":1}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("non-home write = %d %s, want 403", w.Code, w.Body)
	}
	if s, _ := f.store.Site(context.Background(), "node-a"); s.State != "active" || s.Epoch != 1 {
		t.Fatalf("a non-home vmctl wrote the site row: %+v", s)
	}
}

// hookGate wraps the real gate with test hooks.
type hookGate struct {
	PlacementGate
	onAdmit     func(id string) error
	onRemove    func(id string)
	onEnsureAll func(ids []string)
	onEnsure    func(id string) error
	ensureAlls  int
}

func (g *hookGate) Admit(ctx context.Context, id string) (placement.Placement, error) {
	if g.onAdmit != nil {
		if err := g.onAdmit(id); err != nil {
			return placement.Placement{}, err
		}
	}
	return g.PlacementGate.Admit(ctx, id)
}
func (g *hookGate) Ensure(ctx context.Context, id string) error {
	if g.onEnsure != nil {
		if err := g.onEnsure(id); err != nil {
			return err
		}
	}
	return g.PlacementGate.Ensure(ctx, id)
}
func (g *hookGate) Remove(ctx context.Context, id string) error {
	if g.onRemove != nil {
		g.onRemove(id)
	}
	return g.PlacementGate.Remove(ctx, id)
}
func (g *hookGate) EnsureAll(ctx context.Context, ids []string) (int, error) {
	g.ensureAlls++
	if g.onEnsureAll != nil {
		g.onEnsureAll(ids)
	}
	return g.PlacementGate.EnsureAll(ctx, ids)
}

func setPlacementRetryWindow(t *testing.T, d time.Duration) {
	t.Helper()
	old := placementRetryWindow
	placementRetryWindow = d
	t.Cleanup(func() { placementRetryWindow = old })
}

// Item 1: every call that starts a VM is in spawnClaimed or in one of the two
// first boots that place the computer first. A new VM kind added later fails
// this test until it is placed or named here.
func TestPlacementEveryVMStartIsGatedOrPlacedFirst(t *testing.T) {
	starts := map[string]bool{"BootVM": true, "RecoverVM": true, "RefreshVM": true, "ResumeVM": true, "ResumeVMFromSnapshot": true}
	placedFirst := map[string]bool{"resolveDesktopContext": true, "ensureUniversalWirePlatformOwnership": true}
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi os.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]int{}
	for _, pkg := range pkgs {
		for _, file := range pkg.Files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				var walk func(n ast.Node, inSpawn bool)
				walk = func(n ast.Node, inSpawn bool) {
					ast.Inspect(n, func(c ast.Node) bool {
						call, ok := c.(*ast.CallExpr)
						if !ok {
							return true
						}
						sel, _ := call.Fun.(*ast.SelectorExpr)
						// bootTracked is the one helper that starts a VM for its
						// callers; its own calls are allowed, and each of its callers
						// must be inside spawnClaimed.
						if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "bootTracked" && !inSpawn {
							t.Errorf("%s calls bootTracked outside spawnClaimed", fn.Name.Name)
						}
						if fn.Name.Name == "bootTracked" {
							return true
						}
						if sel != nil && sel.Sel.Name == "spawnClaimed" {
							for _, a := range call.Args {
								walk(a, true)
							}
							return false
						}
						if sel != nil && starts[sel.Sel.Name] && !inSpawn {
							// Declarations and the interface adapters are not calls on mgr.
							if id, ok := sel.X.(*ast.Ident); ok && (id.Name == "mgr" || id.Name == "resumer") {
								name := fn.Name.Name
								found[name]++
								if !placedFirst[name] {
									t.Errorf("%s starts a VM (%s) outside spawnClaimed and is not a first boot that places the computer first", name, sel.Sel.Name)
								}
							}
						}
						return true
					})
				}
				walk(fn.Body, false)
			}
		}
	}
	for name := range placedFirst {
		if found[name] == 0 {
			t.Errorf("first-boot site %s no longer starts a VM directly; update the allowlist", name)
		}
	}
}

// Item 1: the platform computer. First boot places it; a failed placement
// leaves no ownership and no row, so the next ensure places it again; a stopped
// platform computer wakes through the gate.
func TestPlacementPlatformComputerIsPlacedAndWakesThroughTheGate(t *testing.T) {
	f := newPlacementFixture(t)
	ctx := context.Background()
	// A failed placement at first boot (the database is unreachable).
	setPlacementRetryWindow(t, 100*time.Millisecond) // a closed handle fails at once; restored below for the retry
	good := f.gate
	f.reg.SetPlacementGate(NewStorePlacementGate(placement.NewStore(closedDB(t)), placement.DefaultHomeSiteID))
	if err := f.reg.EnsureUniversalWirePlatformComputer(ctx); err == nil {
		t.Fatal("platform computer booted with no placement")
	}
	f.reg.mu.RLock()
	left := len(f.reg.ownerships) + len(f.reg.vmByID) + len(f.reg.pendingWaiters)
	f.reg.mu.RUnlock()
	if left != 0 || len(f.mgr.boots) != 0 {
		t.Fatalf("a refused first boot left %d registry entries and %d boots", left, len(f.mgr.boots))
	}
	// The retry places and boots it.
	setPlacementRetryWindow(t, 10*time.Second)
	f.reg.SetPlacementGate(good)
	if err := f.reg.EnsureUniversalWirePlatformComputer(ctx); err != nil {
		t.Fatalf("second ensure: %v", err)
	}
	own := f.reg.GetOwnershipForDesktop(UniversalWirePlatformOwnerID, UniversalWirePlatformDesktopID)
	if own == nil {
		t.Fatal("no platform ownership")
	}
	id := stableComputerID(own.UserID, own.DesktopID, own.ComputerID)
	if p, err := f.store.Get(ctx, id); err != nil || p.SiteID != placement.DefaultHomeSiteID || p.Epoch != 1 {
		t.Fatalf("platform placement = %+v %v", p, err)
	}
	// Stopped, it wakes (the warm path spawns through the gate) ...
	f.reg.mu.Lock()
	f.reg.vmByID[own.VMID].State = VMStateStopped
	f.reg.mu.Unlock()
	pass := func(context.Context, string, string) error { return nil }
	if n := f.reg.WarmUniversalWirePlatformComputer(ctx, pass); n != 1 {
		t.Fatalf("warm = %d, want 1", n)
	}
	// ... and with its placement on another site it does not.
	if _, err := f.db.Exec(`INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','server','site','active',1,now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Move(ctx, id, 1, "node-a", placement.StatePlaced, "", "t"); err != nil {
		t.Fatal(err)
	}
	f.reg.mu.Lock()
	f.reg.vmByID[own.VMID].State = VMStateStopped
	f.reg.mu.Unlock()
	if n := f.reg.WarmUniversalWirePlatformComputer(ctx, pass); n != 0 {
		t.Fatalf("warm on another site's placement = %d, want 0", n)
	}
}

func closedDB(t *testing.T) *sql.DB {
	t.Helper()
	db := dbxtest.Postgres(t)
	_ = db.Close()
	return db
}

// Item 1: a rescue boot (deploy rescue) is gated and a placed computer rescues.
func TestPlacementRescueBootIsGated(t *testing.T) {
	f := newPlacementFixture(t)
	ctx := context.Background()
	if _, err := f.reg.ResolveOrAssign("user-rescue"); err != nil {
		t.Fatal(err)
	}
	id := f.computerID("user-rescue")
	own := *f.reg.GetOwnership("user-rescue")
	f.sleep("user-rescue")
	if _, err := f.reg.rescueBoot(own, f.mgr); err != nil {
		t.Fatalf("rescue of a placed computer: %v", err)
	}
	f.sleep("user-rescue")
	if _, err := f.db.Exec(`DELETE FROM placements WHERE computer_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	before := len(f.mgr.boots) + len(f.mgr.refreshes)
	if _, err := f.reg.rescueBoot(own, f.mgr); err == nil || !strings.Contains(err.Error(), "no placement") {
		t.Fatalf("rescue with no placement: %v", err)
	}
	if len(f.mgr.boots)+len(f.mgr.refreshes) != before {
		t.Fatal("a refused rescue spawned")
	}
	_ = ctx
}

// A VM that is in no ownership is refused by name: no kind of VM reaches the
// gate without an ownership row (the source scan above).
func TestPlacementVMWithNoOwnershipIsRefusedByName(t *testing.T) {
	f := newPlacementFixture(t)
	called := false
	_, err := f.reg.spawnClaimed("vm-stranger", bootClaimBoot, 1, func() (*VMInstanceInfo, error) { called = true; return nil, nil })
	var refusal *PlacementRefusal
	if called || !asPlacementRefusal(err, &refusal) || !strings.Contains(err.Error(), "vm-stranger") {
		t.Fatalf("stranger: called=%v err=%v", called, err)
	}
}

// Item 2: remove then recreate the same id: it boots, the epoch advanced,
// exactly one row.
func TestPlacementRecreateAfterRemoveBootsAtTheNextEpochWithOneRow(t *testing.T) {
	f := newPlacementFixture(t)
	ctx := context.Background()
	if _, err := f.reg.ResolveOrAssign("user-again"); err != nil {
		t.Fatal(err)
	}
	id := f.computerID("user-again")
	if err := f.reg.RemoveOwnership("user-again"); err != nil {
		t.Fatal(err)
	}
	boots := len(f.mgr.boots)
	if _, err := f.reg.ResolveOrAssign("user-again"); err != nil {
		t.Fatalf("recreate: %v", err)
	}
	if f.computerID("user-again") != id {
		t.Fatal("the id is not deterministic; the premise changed")
	}
	if len(f.mgr.boots) != boots+1 {
		t.Fatalf("recreated computer did not boot")
	}
	rows, _ := f.store.List(ctx)
	if len(rows) != 1 || rows[0].Epoch != 3 || rows[0].State != placement.StatePlaced {
		t.Fatalf("rows = %+v", rows)
	}
	// It wakes through the gate like any other.
	f.sleep("user-again")
	if _, err := f.reg.ResumeVM("user-again"); err != nil {
		t.Fatalf("wake of the recreated computer: %v", err)
	}
}

// Item 2: a recreation that arrives while the removal's tombstone is still
// being written is told to retry; it is never tombstoned by the earlier removal.
func TestPlacementRecreateWaitsForThePendingTombstone(t *testing.T) {
	f := newPlacementFixture(t)
	ctx := context.Background()
	hg := &hookGate{PlacementGate: f.gate}
	entered, release := make(chan struct{}), make(chan struct{})
	hg.onRemove = func(string) { close(entered); <-release }
	f.reg.SetPlacementGate(hg)
	if _, err := f.reg.ResolveOrAssign("user-race"); err != nil {
		t.Fatal(err)
	}
	id := f.computerID("user-race")
	done := make(chan error, 1)
	go func() { done <- f.reg.RemoveOwnership("user-race") }()
	<-entered
	_, err := f.reg.ResolveOrAssign("user-race")
	if err == nil || !IsTransientStartRefusal(err) {
		t.Fatalf("recreate during the pending tombstone = %v, want a transient refusal", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := f.reg.ResolveOrAssign("user-race"); err != nil {
		t.Fatalf("recreate after the tombstone: %v", err)
	}
	p, _ := f.store.Get(ctx, id)
	if p.State != placement.StatePlaced || p.Epoch != 3 {
		t.Fatalf("after the race: %+v", p)
	}
}

// Item 3: backfill runs before the gate is installed, and a second pass after
// it catches a computer created in between.
func TestPlacementBackfillRunsBeforeTheGateIsInstalled(t *testing.T) {
	db := dbxtest.Postgres(t)
	store := placement.NewStore(db)
	if err := store.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	reg := NewOwnershipRegistry("")
	reg.ownerships[ownershipKey("u", PrimaryDesktopID)] = &VMOwnership{VMID: "vm-u", UserID: "u", DesktopID: PrimaryDesktopID, State: VMStateStopped}
	hg := &hookGate{PlacementGate: NewStorePlacementGate(store, placement.DefaultHomeSiteID)}
	var gateDuringFirst, gateDuringSecond bool
	hg.onEnsureAll = func([]string) {
		if hg.ensureAlls == 1 {
			gateDuringFirst = reg.placementGateHandle() != nil
			// a computer created while the first pass ran
			reg.ownerships[ownershipKey("late", PrimaryDesktopID)] = &VMOwnership{VMID: "vm-late", UserID: "late", DesktopID: PrimaryDesktopID, State: VMStateStopped}
		} else {
			gateDuringSecond = reg.placementGateHandle() != nil
		}
	}
	if err := installPlacements(context.Background(), reg, hg); err != nil {
		t.Fatal(err)
	}
	if gateDuringFirst || !gateDuringSecond || hg.ensureAlls != 2 {
		t.Fatalf("first pass gated=%v, second pass gated=%v, passes=%d", gateDuringFirst, gateDuringSecond, hg.ensureAlls)
	}
	if rows, _ := store.List(context.Background()); len(rows) != 2 {
		t.Fatalf("rows = %+v, want both computers placed", rows)
	}
}

func TestPlacementSiteIDIsResolvedOnce(t *testing.T) {
	if DefaultSiteID != placement.DefaultHomeSiteID {
		t.Fatalf("DefaultSiteID %q is not the seeded site %q", DefaultSiteID, placement.DefaultHomeSiteID)
	}
	if ResolveSiteID("  ") != DefaultSiteID || ResolveSiteID(" node-a ") != "node-a" {
		t.Fatal("ResolveSiteID does not default and trim")
	}
}

// Item 4: a database blip inside the bounded window does not fail the wake;
// outside it, the person gets a typed, retriable refusal.
func TestPlacementBlipInsideTheWindowDoesNotFailTheWake(t *testing.T) {
	f := newPlacementFixture(t)
	if _, err := f.reg.ResolveOrAssign("user-blip"); err != nil {
		t.Fatal(err)
	}
	f.sleep("user-blip")
	setPlacementRetryWindow(t, 5*time.Second)
	var fails int
	hg := &hookGate{PlacementGate: f.gate}
	hg.onAdmit = func(string) error {
		fails++
		if fails <= 2 {
			return fmt.Errorf("%w: connection reset", errPlacementUnavailable)
		}
		return nil
	}
	f.reg.SetPlacementGate(hg)
	if _, err := f.reg.ResumeVM("user-blip"); err != nil {
		t.Fatalf("a two-read blip failed the wake: %v", err)
	}
	if fails != 3 {
		t.Fatalf("admit reads = %d, want 3", fails)
	}
}

func TestPlacementOutageBeyondTheWindowIsATypedRetriableRefusal(t *testing.T) {
	f := newPlacementFixture(t)
	if _, err := f.reg.ResolveOrAssign("user-out"); err != nil {
		t.Fatal(err)
	}
	f.sleep("user-out")
	setPlacementRetryWindow(t, 400*time.Millisecond)
	hg := &hookGate{PlacementGate: f.gate, onAdmit: func(string) error { return fmt.Errorf("%w: down", errPlacementUnavailable) }}
	f.reg.SetPlacementGate(hg)
	bootsBefore := len(f.mgr.boots) + len(f.mgr.resumes) + len(f.mgr.refreshes)
	start := time.Now()
	_, err := f.reg.ResumeVM("user-out")
	refusal := RecoveryRefusalFrom(err)
	if refusal == nil || refusal.Kind != RecoveryRefusalPlacementUnavailable || refusal.RetryAfterSeconds <= 0 || !IsTransientStartRefusal(err) {
		t.Fatalf("err = %v, want a typed transient refusal with Retry-After", err)
	}
	if took := time.Since(start); took < 150*time.Millisecond || took > 5*time.Second {
		t.Fatalf("the admit took %s, want about the 400 ms window", took)
	}
	if len(f.mgr.boots)+len(f.mgr.resumes)+len(f.mgr.refreshes) != bootsBefore {
		t.Fatal("a refused wake spawned")
	}
}

// Item 7: the tombstone is written outside r.mu, for the stable id, by every
// removal path.
func TestPlacementTombstoneIsWrittenOutsideTheRegistryLock(t *testing.T) {
	e := newAcctEnv(t)
	db := dbxtest.Postgres(t)
	store := placement.NewStore(db)
	ctx := context.Background()
	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	hg := &hookGate{PlacementGate: NewStorePlacementGate(store, placement.DefaultHomeSiteID)}
	var lockedDuringRemove bool
	hg.onRemove = func(string) {
		if !e.reg.mu.TryLock() {
			lockedDuringRemove = true
			return
		}
		e.reg.mu.Unlock()
	}
	e.reg.SetPlacementGate(hg)
	if _, err := e.reg.BackfillPlacements(ctx); err != nil {
		t.Fatal(err)
	}
	id := stableComputerID(e.own.UserID, e.own.DesktopID, e.own.ComputerID)
	now := time.Now().UTC()
	e.request(t, now.Add(-purgeguard.GracePeriod-time.Hour))
	if _, err := e.reg.DestroyAccountComputers(e.user, now); err != nil {
		t.Fatalf("destroy: %v", err)
	}
	if lockedDuringRemove {
		t.Fatal("r.mu was held across the placement write")
	}
	if p, err := store.Get(ctx, id); err != nil || p.State != placement.StateRemoved {
		t.Fatalf("placement after account deletion = %+v %v (id %s)", p, err, id)
	}
}

func unavailable() error { return fmt.Errorf("%w: connection refused", errPlacementUnavailable) }

func resolveReq(t *testing.T, h *Handler, user string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/internal/vmctl/resolve", strings.NewReader(`{"user_id":"`+user+`","desktop_id":"primary"}`))
	req.Header.Set("X-Internal-Caller", "true")
	rec := httptest.NewRecorder()
	h.HandleResolve(rec, req)
	return rec
}

func assertPlacementOutage503(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body=%s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Retry-After"); got != "5" {
		t.Fatalf("Retry-After = %q, want 5", got)
	}
	var body struct {
		Error string `json:"error"`
		Kind  string `json:"kind"`
		Retry int    `json:"retry_after_seconds"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Kind != "placement_unavailable" || body.Retry != 5 {
		t.Fatalf("body = %s (%v)", rec.Body, err)
	}
}

// Item 2: what the person's request gets on a database outage: a 503 with a
// typed code and Retry-After, never a 500. A new computer and a wake.
func TestPlacementOutageAnswersResolveWith503TypedRetryAfter(t *testing.T) {
	f := newPlacementFixture(t)
	setPlacementRetryWindow(t, 100*time.Millisecond)
	h := NewHandler(f.reg)
	if _, err := f.reg.ResolveOrAssign("user-wake503"); err != nil {
		t.Fatal(err)
	}
	f.sleep("user-wake503")
	f.reg.SetPlacementGate(&hookGate{PlacementGate: f.gate, onAdmit: func(string) error { return unavailable() }, onEnsure: func(string) error { return unavailable() }})
	assertPlacementOutage503(t, resolveReq(t, h, "user-wake503")) // a wake
	rec := resolveReq(t, h, "user-new503")                        // a new computer
	assertPlacementOutage503(t, rec)
	if f.reg.GetOwnership("user-new503") != nil {
		t.Fatal("the refused creation left an ownership")
	}
}

// Item 2: a planned deploy refresh that meets the outage is deferred (409,
// retried by the sweep), its marker cleared, and nothing is killed.
func TestPlacementOutageDefersADeployRefresh(t *testing.T) {
	h, mgr, fake := newDeployRefreshFixture(t, "owner-outage")
	setPlacementRetryWindow(t, 100*time.Millisecond)
	f := newPlacementFixture(t)
	h.registry.SetPlacementGate(&hookGate{PlacementGate: f.gate, onAdmit: func(string) error { return unavailable() }})
	fake.outcome = guestMarkWritten
	code, resp := postDeployRefresh(t, h, `{"user_id":"owner-outage","desktop_id":"primary","target":"761d94c5"}`)
	if code != http.StatusConflict || resp.Outcome != deployRefreshDeferred {
		t.Fatalf("refresh during an outage: %d %+v, want 409 deferred", code, resp)
	}
	if len(mgr.refreshes) != 0 || fake.clears != 1 {
		t.Fatalf("refreshes=%v clears=%d", mgr.refreshes, fake.clears)
	}
}

// Item 3: the caller's context and a stopping host end the wait; the bound is
// the window, not window plus an attempt.
func TestPlacementRetryEndsOnCancelAndOnHostStop(t *testing.T) {
	f := newPlacementFixture(t)
	setPlacementRetryWindow(t, 10*time.Second)
	f.reg.SetPlacementGate(&hookGate{PlacementGate: f.gate, onEnsure: func(string) error { return unavailable() }})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(150 * time.Millisecond); cancel() }()
	start := time.Now()
	err := f.reg.ensurePlacementFor(ctx, &VMOwnership{UserID: "u", DesktopID: PrimaryDesktopID})
	if !errors.Is(err, context.Canceled) || time.Since(start) > 2*time.Second {
		t.Fatalf("cancelled ensure = %v after %s", err, time.Since(start))
	}
	f.reg.SetPlacementGate(&hookGate{PlacementGate: f.gate, onAdmit: func(string) error { return unavailable() }})
	f.reg.hostStopping.Store(true)
	start = time.Now()
	err = f.reg.admitPlacementFor("vm-x")
	if time.Since(start) > 2*time.Second || err == nil {
		t.Fatalf("admit on a stopping host = %v after %s", err, time.Since(start))
	}
}

func TestPlacementRetryNeverOutlastsTheWindow(t *testing.T) {
	setPlacementRetryWindow(t, 700*time.Millisecond)
	start := time.Now()
	err := retryPlacement(context.Background(), nil, "t", func(ctx context.Context) error {
		// an attempt that would run far longer than the window
		<-ctx.Done()
		return unavailable()
	})
	if took := time.Since(start); took > 1500*time.Millisecond || RecoveryRefusalFrom(err) == nil {
		t.Fatalf("took %s, err %v; the bound is the window", took, err)
	}
}

// Item 3: one computer retrying holds nothing another computer's start needs.
// Call sites: spawnClaimed (no r.mu, no per-VM claim beyond its own computer's
// lifecycle), ensurePlacementFor in resolveDesktopContext after r.mu.Unlock,
// releasePlacement outside r.mu, the platform first boot before r.mu.Lock.
func TestPlacementOneComputerRetryingDoesNotBlockAnother(t *testing.T) {
	f := newPlacementFixture(t)
	for _, u := range []string{"user-slow", "user-fast"} {
		if _, err := f.reg.ResolveOrAssign(u); err != nil {
			t.Fatal(err)
		}
		f.sleep(u)
	}
	slow := f.computerID("user-slow")
	setPlacementRetryWindow(t, 5*time.Second)
	entered := make(chan struct{})
	var once sync.Once
	f.reg.SetPlacementGate(&hookGate{PlacementGate: f.gate, onAdmit: func(id string) error {
		if id == slow {
			once.Do(func() { close(entered) })
			return unavailable()
		}
		return nil
	}})
	done := make(chan error, 1)
	go func() { _, err := f.reg.ResumeVM("user-slow"); done <- err }()
	<-entered
	fast := make(chan error, 1)
	go func() { _, err := f.reg.ResumeVM("user-fast"); fast <- err }()
	select {
	case err := <-fast:
		if err != nil {
			t.Fatalf("the other computer's wake failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the other computer's wake waited on a retrying computer")
	}
	// Registry reads and the lock stay free meanwhile.
	if !f.reg.mu.TryLock() {
		t.Fatal("r.mu is held across the retry")
	}
	f.reg.mu.Unlock()
	f.reg.hostStopping.Store(true) // lets the slow one go
	<-done
}

// Item 4: only database trouble is retried; permanent answers return at once.
func TestPlacementGateClassifiesStoreErrors(t *testing.T) {
	if classifyPlacementErr(placement.ErrInvalid) != placement.ErrInvalid || !errors.Is(classifyPlacementErr(placement.ErrStale), placement.ErrStale) {
		t.Fatal("permanent store errors were rewritten")
	}
	if !errors.Is(classifyPlacementErr(errors.New("conn reset")), errPlacementUnavailable) {
		t.Fatal("a database error was not classed unavailable")
	}
	if classifyPlacementErr(nil) != nil {
		t.Fatal("nil became an error")
	}
	// End to end: a site the table does not know is permanent, immediately.
	f := newPlacementFixture(t)
	setPlacementRetryWindow(t, 5*time.Second)
	f.reg.SetPlacementGate(NewStorePlacementGate(f.store, "node-ghost"))
	start := time.Now()
	err := f.reg.ensurePlacementFor(context.Background(), &VMOwnership{UserID: "u-ghost", DesktopID: PrimaryDesktopID})
	if !errors.Is(err, placement.ErrInvalid) || RecoveryRefusalFrom(err) != nil || time.Since(start) > time.Second {
		t.Fatalf("ensure at an unknown site = %v after %s", err, time.Since(start))
	}
}

// Item 1: the key the creation check uses and the key a removal marks are one
// function of the ownership, for every shape that can reach either.
func TestPlacementMarkerKeyMatchesCreationKey(t *testing.T) {
	derived := stableComputerID("u", PrimaryDesktopID, "")
	for name, stored := range map[string]string{"none": "", "derived": derived, "the desktop id": PrimaryDesktopID, "the vm id": "vm-123"} {
		own := &VMOwnership{VMID: "vm-123", UserID: "u", DesktopID: PrimaryDesktopID, ComputerID: stored}
		if got := ownershipComputerID(own); got != newComputerID("u", PrimaryDesktopID) {
			t.Errorf("stored %s: mark key %q != creation key %q", name, got, newComputerID("u", PrimaryDesktopID))
		}
	}
}

// A legacy ownership with a stored id that is not the derived one: its marker
// and the new computer's id differ, so a recreation during its pending
// tombstone is a different row and neither touches the other.
func TestPlacementLegacyStoredIdDoesNotCrossTombstones(t *testing.T) {
	f := newPlacementFixture(t)
	ctx := context.Background()
	legacy := "computer-legacy0123456789"
	f.reg.ownerships[ownershipKey("user-legacy", PrimaryDesktopID)] = &VMOwnership{VMID: "vm-legacy", UserID: "user-legacy", DesktopID: PrimaryDesktopID, ComputerID: legacy, State: VMStateStopped}
	f.reg.vmByID["vm-legacy"] = f.reg.ownerships[ownershipKey("user-legacy", PrimaryDesktopID)]
	if _, err := f.reg.BackfillPlacements(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Get(ctx, legacy); err != nil {
		t.Fatalf("legacy id not placed: %v", err)
	}
	hg := &hookGate{PlacementGate: f.gate}
	entered, release := make(chan struct{}), make(chan struct{})
	hg.onRemove = func(string) { close(entered); <-release }
	f.reg.SetPlacementGate(hg)
	done := make(chan error, 1)
	go func() { done <- f.reg.RemoveOwnership("user-legacy") }()
	<-entered
	if _, err := f.reg.ResolveOrAssign("user-legacy"); err != nil {
		t.Fatalf("recreation under the derived id: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	old, _ := f.store.Get(ctx, legacy)
	neu, _ := f.store.Get(ctx, stableComputerID("user-legacy", PrimaryDesktopID, ""))
	if old.State != placement.StateRemoved || neu.State != placement.StatePlaced {
		t.Fatalf("legacy %+v, new %+v", old, neu)
	}
}

// Item 5: the retention prune path that marks always releases.
func TestPlacementRetentionPruneReleasesItsMark(t *testing.T) {
	src, err := os.ReadFile("retention_prune.go")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	mark := strings.Index(s, "markPlacementReleasingLocked(removedComputerID)")
	deferRelease := strings.Index(s, "defer func() { r.releasePlacement(removedComputerID) }()")
	lock := strings.LastIndex(s[:mark], "r.mu.Lock()")
	if mark < 0 || deferRelease < 0 || deferRelease > lock {
		t.Fatalf("the release must be deferred before the lock that precedes the mark (defer %d, lock %d, mark %d)", deferRelease, lock, mark)
	}
}

// A legacy ownership whose VM id starts with "candidate-" (retention_prune.go
// knows the prefix) is an ordinary ownership: the backfill places it, and its
// boot at vmctl start goes through spawnClaimed and the gate.
func TestPlacementLegacyCandidateNamedVMIsPlacedAndGated(t *testing.T) {
	f := newPlacementFixture(t)
	ctx := context.Background()
	own := &VMOwnership{VMID: "candidate-fleet-20260101-a", UserID: "user-cand", DesktopID: PrimaryDesktopID, State: VMStateStopped, Kind: VMKindInteractive}
	f.reg.ownerships[ownershipKey(own.UserID, own.DesktopID)] = own
	f.reg.vmByID[own.VMID] = own
	if n, err := f.reg.BackfillPlacements(ctx); err != nil || n != 1 {
		t.Fatalf("backfill = %d %v", n, err)
	}
	id := ownershipComputerID(own)
	if p, err := f.store.Get(ctx, id); err != nil || p.Epoch != 1 || p.SiteID != placement.DefaultHomeSiteID {
		t.Fatalf("placement = %+v %v", p, err)
	}
	if _, err := f.reg.ResumeVM("user-cand"); err != nil {
		t.Fatalf("boot of the candidate-named VM: %v", err)
	}
	f.sleep("user-cand")
	if _, err := f.db.Exec(`DELETE FROM placements WHERE computer_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.reg.ResumeVM("user-cand"); err == nil || !strings.Contains(err.Error(), "no placement") {
		t.Fatalf("the gate did not refuse it without a placement: %v", err)
	}
}

// The only caller of the VM manager's start methods outside the registry is
// vmctl's adapter, which forwards the registry's own calls.
func TestPlacementNoStartPathBypassesTheRegistry(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, "../../cmd/vmctl", func(fi os.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	starts := map[string]bool{"BootVM": true, "RecoverVM": true, "RefreshVM": true, "ResumeVM": true, "ResumeVMFromSnapshot": true}
	for _, pkg := range pkgs {
		for _, file := range pkg.Files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok && starts[sel.Sel.Name] && fn.Name.Name != sel.Sel.Name {
						t.Errorf("cmd/vmctl %s calls %s outside the adapter method of that name", fn.Name.Name, sel.Sel.Name)
					}
					return true
				})
			}
		}
	}
}

// Station P3: resolve answers where a computer is when it is not served here.

func resolveBody(user string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/internal/vmctl/resolve", strings.NewReader(`{"user_id":"`+user+`"}`))
	r.Header.Set("X-Internal-Caller", "true")
	return r
}

func TestPlacementResolveAnswersPlacedElsewhereForAnotherSiteMovingAndRecovering(t *testing.T) {
	f, h := placementRoutesFixture(t)
	if _, err := f.reg.ResolveOrAssign("user-p3"); err != nil {
		t.Fatal(err)
	}
	id := f.computerID("user-p3")
	if _, err := f.db.Exec(`INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','server','site','active',1,now())`); err != nil {
		t.Fatal(err)
	}
	// Placed here: the resolve is as before.
	w := httptest.NewRecorder()
	h.HandleResolve(w, resolveBody("user-p3"))
	if w.Code != http.StatusOK {
		t.Fatalf("placed here = %d %s", w.Code, w.Body)
	}
	cur, _ := f.store.Get(context.Background(), id)
	f.mgr.mu.Lock()
	f.mgr.boots = nil
	f.mgr.mu.Unlock()
	for _, step := range []struct{ site, state, target string }{
		{"node-b", placement.StateMoving, "node-a"},
		{"node-a", placement.StatePlaced, ""},
		{"node-a", placement.StateRecovering, ""},
	} {
		var moved placement.Placement
		var err error
		if cur.State == placement.StateMoving {
			// A moving row is overwritten by nothing but the move's own completion.
			moved, err = f.store.CompleteMove(context.Background(), id, cur.Epoch, step.site, "test", "")
		} else if step.state == placement.StateRecovering {
			// Only the mover writes recovering; the test makes the row by hand.
			if _, err = f.db.ExecContext(context.Background(), `UPDATE placements SET state='recovering', stuck='abandoning@test', epoch=epoch+1 WHERE computer_id=?`, id); err == nil {
				moved, err = f.store.Get(context.Background(), id)
			}
		} else {
			moved, err = f.store.Move(context.Background(), id, cur.Epoch, step.site, step.state, step.target, "test")
		}
		if err != nil {
			t.Fatal(err)
		}
		cur = moved
		f.noSpawn()
		w = httptest.NewRecorder()
		h.HandleResolve(w, resolveBody("user-p3"))
		var got struct {
			Kind       string
			ComputerID string `json:"computer_id"`
			SiteID     string `json:"site_id"`
			Epoch      int64  `json:"placement_epoch"`
			State      string `json:"placement_state"`
		}
		if w.Code != http.StatusConflict || json.Unmarshal(w.Body.Bytes(), &got) != nil ||
			got.Kind != PlacedElsewhereKind || got.ComputerID != id || got.SiteID != step.site || got.Epoch != cur.Epoch || got.State != step.state {
			t.Fatalf("%s/%s: resolve = %d %s", step.site, step.state, w.Code, w.Body)
		}
	}
}

func TestPlacementResolveGoesOnWhenThePlacementCannotBeRead(t *testing.T) {
	f, h := placementRoutesFixture(t)
	if _, err := f.reg.ResolveOrAssign("user-p3b"); err != nil {
		t.Fatal(err)
	}
	// A broken read must not fail a resolve that succeeded before P3.
	h.SetPlacements(placement.NewStore(closedDB(t)), placement.DefaultHomeSiteID)
	w := httptest.NewRecorder()
	h.HandleResolve(w, resolveBody("user-p3b"))
	if w.Code != http.StatusOK {
		t.Fatalf("resolve with an unreadable placement = %d %s, want 200", w.Code, w.Body)
	}
}

func TestPlacementClientDecodesPlacedElsewhere(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"x","kind":"placed_elsewhere","computer_id":"computer-1","site_id":"node-a","placement_epoch":4,"placement_state":"moving","target_site_id":"node-b"}`))
	}))
	defer srv.Close()
	_, err := NewClient(srv.URL).ResolveDesktopContext(context.Background(), "u", "primary")
	var pe *PlacedElsewhereError
	if !errors.As(err, &pe) || pe.SiteID != "node-a" || pe.Epoch != 4 || pe.State != "moving" || pe.TargetSiteID != "node-b" {
		t.Fatalf("err = %v", err)
	}
}

// Review of station P3.

func TestPlacementResolveIsNotAnsweredElsewhereWithoutASiteIdOrForARemovedRow(t *testing.T) {
	f, h := placementRoutesFixture(t)
	if _, err := f.reg.ResolveOrAssign("user-nosite"); err != nil {
		t.Fatal(err)
	}
	// A handler with placements but no site id has nothing to compare with.
	h.SetPlacements(f.store, "")
	w := httptest.NewRecorder()
	h.HandleResolve(w, resolveBody("user-nosite"))
	if w.Code != http.StatusOK {
		t.Fatalf("empty site id = %d %s, want 200", w.Code, w.Body)
	}
	// No placements installed at all: as before.
	bare := NewHandler(f.reg)
	w = httptest.NewRecorder()
	bare.HandleResolve(w, resolveBody("user-nosite"))
	if w.Code != http.StatusOK {
		t.Fatalf("no placements = %d %s, want 200", w.Code, w.Body)
	}
	// A home-placed, owned desktop is a plain 200.
	h.SetPlacements(f.store, placement.DefaultHomeSiteID)
	w = httptest.NewRecorder()
	h.HandleResolve(w, resolveBody("user-nosite"))
	if w.Code != http.StatusOK {
		t.Fatalf("home placed = %d %s, want 200", w.Code, w.Body)
	}
	// A tombstone is not "elsewhere": the resolve goes on as before.
	id := f.computerID("user-nosite")
	cur, _ := f.store.Get(context.Background(), id)
	if err := f.store.Remove(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if now, _ := f.store.Get(context.Background(), id); now.State != placement.StateRemoved || now.Epoch <= cur.Epoch {
		t.Fatalf("not removed: %+v", now)
	}
	if got := h.placedElsewhere(context.Background(), "user-nosite", PrimaryDesktopID); got != nil {
		t.Fatalf("removed row answered elsewhere: %+v", got)
	}
}

func TestPlacementResolveReadOfAStalledStoreCostsOnceNotEveryResolve(t *testing.T) {
	f, h := placementRoutesFixture(t)
	if _, err := f.reg.ResolveOrAssign("user-slow"); err != nil {
		t.Fatal(err)
	}
	var reads atomic.Int64
	h.placementGet = func(ctx context.Context, id string) (placement.Placement, error) {
		reads.Add(1)
		<-ctx.Done() // a store that does not answer
		return placement.Placement{}, ctx.Err()
	}
	timed := func() time.Duration {
		start := time.Now()
		w := httptest.NewRecorder()
		h.HandleResolve(w, resolveBody("user-slow"))
		if w.Code != http.StatusOK {
			t.Fatalf("resolve with a stalled store = %d %s, want 200", w.Code, w.Body)
		}
		return time.Since(start)
	}
	if d := timed(); d > placementResolveReadBound+400*time.Millisecond {
		t.Fatalf("first resolve took %v, want about the %v read bound", d, placementResolveReadBound)
	}
	for i := 0; i < 20; i++ {
		if d := timed(); d > 150*time.Millisecond {
			t.Fatalf("resolve %d took %v during the cooldown, want none of the read", i, d)
		}
	}
	if reads.Load() != 1 {
		t.Fatalf("reads = %d, want 1: a stalled store must not be read by every resolve", reads.Load())
	}
}

func TestPlacementClientRefusesAnOversizedPlacementsAnswer(t *testing.T) {
	var written atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := make([]byte, 1<<20)
		for i := 0; i < 64; i++ { // 64 MiB offered
			n, err := w.Write(chunk)
			written.Add(int64(n))
			if err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	_, err := NewClient(srv.URL).Placements(context.Background())
	if err == nil || !strings.Contains(err.Error(), "over") {
		t.Fatalf("err = %v, want a refusal for size", err)
	}
	if written.Load() > 32<<20 {
		t.Fatalf("the client drew %d bytes before refusing", written.Load())
	}
}

func TestPlacementClientRefusesGarbageAndNon200Placements(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"garbage": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{not json")) },
		"500":     func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) },
	} {
		srv := httptest.NewServer(h)
		if _, err := NewClient(srv.URL).Placements(context.Background()); err == nil {
			t.Fatalf("%s accepted", name)
		}
		srv.Close()
	}
}

// A caller going away is not a failing store: it must not pause the reads for
// everyone else.
func TestPlacementResolveReadPauseIsNotTrippedByAClientDisconnect(t *testing.T) {
	f, h := placementRoutesFixture(t)
	if _, err := f.reg.ResolveOrAssign("user-gone"); err != nil {
		t.Fatal(err)
	}
	var reads atomic.Int64
	h.placementGet = func(ctx context.Context, id string) (placement.Placement, error) {
		reads.Add(1)
		<-ctx.Done()
		return placement.Placement{}, ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the caller has gone
	_ = h.placedElsewhere(ctx, "user-gone", PrimaryDesktopID)
	_ = h.placedElsewhere(context.Background(), "user-gone", PrimaryDesktopID) // a real deadline: pauses
	_ = h.placedElsewhere(context.Background(), "user-gone", PrimaryDesktopID) // paused
	if reads.Load() != 2 {
		t.Fatalf("reads = %d, want 2: the disconnect must not start the pause, the real timeout must", reads.Load())
	}
}

// A removed row claims no site: vmctl, the router's decision and the fact path
// read it the same way.
func TestPlacementRemovedClaimsNoSite(t *testing.T) {
	if (placement.Placement{State: placement.StateRemoved}).ClaimsSite() {
		t.Fatal("a removed row claims a site")
	}
	for _, s := range []string{placement.StatePlaced, placement.StateMoving, placement.StateRecovering} {
		if !(placement.Placement{State: s}).ClaimsSite() {
			t.Fatalf("%s claims no site", s)
		}
	}
}
