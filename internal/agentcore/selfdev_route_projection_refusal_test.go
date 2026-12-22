package agentcore

// A site relay does not carry the ComputerVersion route-projection control
// routes (403 service_restricted; internal/siterelay/routes.go,
// internal/siterelay/routes_parity_test.go). A site-placed computer's clean
// rebase therefore applies its layered release and then cannot promote the
// route. Before this, the materializer retried the 403 forever, spent the
// guest apply starts and held the operation in materializing (and
// selfdev_active_operations at 1) until an owner abandoned it.
//
// The failure list, written before the code:
//  1. a 403 service_restricted on route projection is classified as a
//     placement refusal: the operation settles forward applied/rolled_back
//     with a note (the applied release stays live, the route promotion is
//     skipped, the operation is not busy), and the route-projection placement
//     refusal is recorded
//     (TestCleanRebaseRouteProjectionRestrictedSettlesForwardAndStopsFutureRebases);
//  2. while the refusal stands, later materializer passes do not re-drive the
//     tail or spend another guest apply start, and later base changes start no
//     clean-rebase and mint no rebase notice (same test);
//  3. when the relay begins serving route projection, the probe lifts the
//     record and the next base's clean rebase runs and records its route
//     promotion (same test, and TestRouteProjectionPlacementRefusalKeepsAChangedAnswerWaiting).
//
// The relay allowlist is not changed: the boundary stays closed on purpose.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/selfdev"
	"github.com/yusefmosiah/go-choir/internal/sourceproj"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/updater"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

func TestCleanRebaseRouteProjectionRestrictedSettlesForwardAndStopsFutureRebases(t *testing.T) {
	f := newCleanRebaseE2E(t)
	ctx := context.Background()
	f.routeProjectionRestricted.Store(true)
	var retryWakes atomic.Int32
	f.configure(func(rt *Runtime) {
		rt.scheduleActor = func(_ context.Context, _, _, _, kind, _, _, _ string, _ time.Time) error {
			if kind == selfdevMaterializationRetryKind {
				retryWakes.Add(1)
			}
			return nil
		}
	})

	b2 := f.commitPlatform(t, map[string]string{"frontend/public/long.txt": cleanLong(map[int]string{35: "platform line 35"})})
	f.boot(t, b2)
	if result, err := f.rt.ReconcileSourceProjection(ctx, rebaseReconcileReason); err != nil || result.State != sourceproj.StateBaseMoved {
		t.Fatalf("the deploy did not move the stack's base: %+v %v", result, err)
	}
	out := f.fire(t)
	if out.Minted != "" || f.noticeMinted(t, b2) {
		t.Fatalf("a restricted clean rebase minted a notice: %+v", out)
	}
	op, found := f.cleanOp(t, b2)
	if !found {
		t.Fatalf("no clean rebase operation: %+v", out)
	}
	settled := f.waitForState(t, op.OperationID, selfdev.StateApplied)
	if settled.State != selfdev.StateApplied {
		t.Fatalf("operation = %s, want applied without route promotion", settled.State)
	}
	if !strings.Contains(settled.TerminalError, routeProjectionRefusalSentence) || !strings.Contains(settled.TerminalError, "route promotion is not applied") {
		t.Fatalf("terminal note does not name the route-projection placement refusal: %q", settled.TerminalError)
	}
	if settled.RouteReceipt != "" || settled.RouteGeneration != nil {
		t.Fatalf("a restricted operation recorded a route promotion: receipt=%q generation=%v", settled.RouteReceipt, settled.RouteGeneration)
	}
	if settled.ReleaseDigest == "" || settled.MaterializationReceipt == "" {
		t.Fatalf("the forward settlement lost the applied release bindings: %+v", settled)
	}
	if !f.rt.placementRefusalRecorded() {
		t.Fatal("the route-projection placement refusal was not recorded")
	}
	if raw, err := os.ReadFile(f.rt.routeProjectionRefusalPath()); err != nil || !strings.Contains(string(raw), routeProjectionRefusalSentence) {
		t.Fatalf("route-projection refusal record = %q (%v)", raw, err)
	}
	if n := f.rt.activeSelfdevOperations(ctx); n != 0 {
		t.Fatalf("selfdev_active_operations = %d, want 0", n)
	}
	if open, found, err := f.operations.OpenOperation(ctx, f.computerID); err != nil || found {
		t.Fatalf("operation left open after forward settlement: %+v found=%v err=%v", open, found, err)
	}
	kinds := f.countEventKinds()
	if kinds[computerevent.EventMaterializationApplied] < 2 {
		t.Fatalf("the clean rebase's applied event is not on the tape: %v", kinds)
	}
	// The applied release stayed current even though the route tail failed.
	current, err := updater.ReadCurrentManifest(f.updaterRoot)
	if err != nil || current.ContentDigest != settled.ReleaseDigest {
		t.Fatalf("current release after the restricted apply = %+v, operation release %s (%v)", current, settled.ReleaseDigest, err)
	}
	if retryWakes.Load() != 0 {
		t.Fatalf("a restricted route-projection failure armed %d retry wake(s)", retryWakes.Load())
	}

	// Later materializer passes hold the closed operation without re-driving
	// the updater or the route projection.
	applyCalls := f.applyCalls.Load()
	for i := 0; i < 3; i++ {
		f.rt.reconcileSelfDevelopmentMaterialization(ctx)
	}
	again, err := f.operations.Get(ctx, f.computerID, op.OperationID)
	if err != nil || again.State != selfdev.StateApplied || again.TerminalError != settled.TerminalError {
		t.Fatalf("repeated pass changed the settled operation: %+v (%v)", again, err)
	}
	if f.applyCalls.Load() != applyCalls {
		t.Fatalf("a repeated pass called the updater (%d -> %d)", applyCalls, f.applyCalls.Load())
	}
	if retryWakes.Load() != 0 {
		t.Fatalf("a repeated pass armed %d retry wake(s)", retryWakes.Load())
	}

	// A new candidate is refused with the placement sentence.
	if err := f.rt.selfDevelopmentProposalAuthorized(ctx); err == nil || !strings.Contains(err.Error(), routeProjectionRefusalSentence) {
		t.Fatalf("a new candidate was not refused as a route-projection placement refusal: %v", err)
	}

	// The next base deploy starts no clean rebase and sends no engineering notice.
	b3 := f.commitPlatform(t, map[string]string{"frontend/public/long.txt": cleanLong(map[int]string{36: "platform line 36"})})
	f.boot(t, b3)
	if result, err := f.rt.ReconcileSourceProjection(ctx, rebaseReconcileReason); err != nil || result.State != sourceproj.StateBaseMoved {
		t.Fatalf("the next deploy did not move the stack's base: %+v %v", result, err)
	}
	out3 := f.fire(t)
	if _, found := f.cleanOp(t, b3); found {
		t.Fatal("a later base started a clean rebase the placement cannot finish")
	}
	if out3.Minted != "" || f.noticeMinted(t, b3) || out3.Rearm != 0 {
		t.Fatalf("a later base minted a notice or armed a retry: %+v", out3)
	}
	if !strings.Contains(out3.Reason, routeProjectionRefusalSentence) {
		t.Fatalf("the reason does not name the route-projection placement refusal: %q", out3.Reason)
	}

	// The relay now carries the route: the probe lifts the record and the next
	// base's clean rebase completes with its route promotion.
	f.routeProjectionRestricted.Store(false)
	out4 := f.fire(t)
	if out4.Minted != "" || f.noticeMinted(t, b3) {
		t.Fatalf("the lifted clean rebase minted a notice: %+v", out4)
	}
	if !strings.Contains(out4.Reason, "a clean rebase started") {
		t.Fatalf("the lifted base started no clean rebase: %+v", out4)
	}
	all, err := f.operations.ListByStates(ctx, f.computerID, selfdev.AllStates...)
	if err != nil {
		t.Fatal(err)
	}
	var next *selfdev.Operation
	for i := range all {
		if strings.HasPrefix(all[i].OperationID, cleanRebaseOperationPrefix) && all[i].OperationID != op.OperationID {
			next = &all[i]
		}
	}
	if next == nil {
		t.Fatalf("no second clean rebase operation was recorded: %+v", all)
	}
	nextApplied := f.waitForState(t, next.OperationID, selfdev.StateApplied)
	if nextApplied.RouteReceipt == "" || nextApplied.RouteGeneration == nil {
		t.Fatalf("the lifted clean rebase did not record its route promotion: %+v", nextApplied)
	}
	if f.rt.placementRefusalRecorded() {
		t.Fatal("the placement refusal outlived the relay's answer")
	}
}

func TestRouteProjectionPlacementRefusalKeepsAChangedAnswerWaiting(t *testing.T) {
	f := newCleanRebaseE2E(t)
	ctx := context.Background()
	// A recorded refusal whose probe gets a refusal from the relay stays in
	// force; only a served route lifts it.
	f.rt.recordRouteProjectionPlacementRefusal()
	if f.rt.routeProjectionRefusalPath() == "" {
		t.Fatal("fixture has no updater root")
	}
	f.routeProjectionRestricted.Store(true)
	if err := f.rt.selfDevelopmentProposalAuthorized(ctx); err == nil || !strings.Contains(err.Error(), routeProjectionRefusalSentence) {
		t.Fatalf("a refused route projection did not refuse a proposal: %v", err)
	}
	if !f.rt.placementRefusalRecorded() {
		t.Fatal("a refused probe lifted the record")
	}
	f.routeProjectionRestricted.Store(false)
	if err := f.rt.selfDevelopmentProposalAuthorized(ctx); err != nil || f.rt.placementRefusalRecorded() {
		t.Fatalf("a served route projection did not lift the refusal: %v (recorded %v)", err, f.rt.placementRefusalRecorded())
	}
}

// The route-projection probe carries the computer's own guest id in
// projection.computer_id so the real vmctl handler binds the guest before
// validating; only that handler validation rejection lifts the refusal. With
// no computer id the probe sends nothing and keeps the refusal.
func TestRouteProjectionPlacementRefusalProbeCarriesComputerID(t *testing.T) {
	ctx := context.Background()
	const computerID = "computer-probe-bound"
	var mu sync.Mutex
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Projection struct {
				ComputerID string `json:"computer_id"`
			} `json:"projection"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Projection.ComputerID != computerID {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "caller not bound to projection computer"})
			return
		}
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid route projection"})
	}))
	defer server.Close()
	rt := &Runtime{
		selfdevUpdaterRoot: t.TempDir(),
		selfdevRoute:       vmctl.NewClient(server.URL),
		selfdevComputerID:  computerID,
	}
	rt.recordRouteProjectionPlacementRefusal()
	if msg, refused := rt.routeProjectionPlacementRefusal(ctx); refused || msg != "" {
		t.Fatalf("bound-guest probe kept the refusal: %q", msg)
	}
	if rt.placementRefusalRecorded() {
		t.Fatal("the route-projection refusal outlived the bound-guest validation rejection")
	}
	mu.Lock()
	got := append([]string(nil), paths...)
	mu.Unlock()
	want := []string{
		"/internal/vmctl/computer-version-routes/apply-self-development",
		"/internal/vmctl/computer-version-routes/apply-platform-follow",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("probed paths = %v, want %v", got, want)
	}

	var calls atomic.Int32
	emptyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid route projection"})
	}))
	defer emptyServer.Close()
	noID := &Runtime{selfdevUpdaterRoot: t.TempDir(), selfdevRoute: vmctl.NewClient(emptyServer.URL)}
	noID.recordRouteProjectionPlacementRefusal()
	if _, refused := noID.routeProjectionPlacementRefusal(ctx); !refused {
		t.Fatal("a probe without a computer id lifted the refusal")
	}
	if !noID.placementRefusalRecorded() {
		t.Fatal("a probe without a computer id deleted the refusal record")
	}
	if calls.Load() != 0 {
		t.Fatalf("a probe without a computer id sent %d request(s)", calls.Load())
	}
}

func TestRouteProjectionRefusalRecordIsWrittenAtomically(t *testing.T) {
	f := newCleanRebaseE2E(t)
	f.rt.recordRouteProjectionPlacementRefusal()
	entries, err := os.ReadDir(f.rt.selfdevUpdaterRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), "placement-refusal") && e.Name() != routeProjectionRefusalFile {
			t.Fatalf("a temp file was left: %s", e.Name())
		}
	}
	raw, err := os.ReadFile(f.rt.routeProjectionRefusalPath())
	if err != nil || !strings.Contains(string(raw), "ComputerVersion route projection") {
		t.Fatalf("record = %q %v", raw, err)
	}
}

// A rollback whose immutable inputs cannot be resolved because the site relay
// refuses computer-version-inputs/resolve (403 service_restricted) installs
// nothing: it records the placement refusal and settles failed, never
// rolled_back/forward.
func TestRollbackResolveInputsRestrictedBeforeInstallSettlesFailed(t *testing.T) {
	fx, first := rollbackFixture(t, "rb-resolve-pre")
	ctx := context.Background()
	fx.routeProjectionRestricted.Store(true)
	currentBefore, err := updater.ReadCurrentManifest(fx.updaterRoot)
	if err != nil {
		t.Fatal(err)
	}
	callsBefore := fx.applyCalls.Load()

	rollback := fx.startRollbackTo(t, first, "rollback-resolve-pre")
	got := fx.waitForState(t, rollback.OperationID, selfdev.StateFailed, selfdev.StateRolledBack)
	if got.State != selfdev.StateFailed {
		t.Fatalf("pre-install restricted rollback settled %s (%q), want failed", got.State, got.TerminalError)
	}
	if !strings.Contains(got.TerminalError, routeProjectionRefusalSentence) || !strings.Contains(got.TerminalError, "rollback immutable inputs unavailable") {
		t.Fatalf("terminal error %q does not name the route-projection refusal and the unresolved inputs", got.TerminalError)
	}
	if n := fx.rt.activeSelfdevOperations(ctx); n != 0 {
		t.Fatalf("selfdev_active_operations = %d, want 0", n)
	}
	if !fx.rt.placementRefusalRecorded() {
		t.Fatal("the route-projection placement refusal was not recorded")
	}
	if raw, err := os.ReadFile(fx.rt.routeProjectionRefusalPath()); err != nil || !strings.Contains(string(raw), routeProjectionRefusalSentence) {
		t.Fatalf("route-projection refusal record = %q (%v)", raw, err)
	}
	if calls := fx.applyCalls.Load(); calls != callsBefore {
		t.Fatalf("pre-install restricted rollback called the updater (%d -> %d)", callsBefore, calls)
	}
	if currentAfter, err := updater.ReadCurrentManifest(fx.updaterRoot); err != nil || currentAfter.ContentDigest != currentBefore.ContentDigest {
		t.Fatalf("pre-install restricted rollback changed the current release: before=%s after=%+v (%v)", currentBefore.ContentDigest, currentAfter, err)
	}
	kinds := fx.countEventKinds()
	if kinds[computerevent.EventRollbackApplied] != 0 {
		t.Fatalf("pre-install restricted rollback recorded rollback_applied: %v", kinds)
	}
	if kinds[computerevent.EventMaterializationFailed] != 1 {
		t.Fatalf("events = %v; want one materialization_failed discharge", kinds)
	}
	if open, found, err := fx.operations.OpenOperation(ctx, fx.computerID); err != nil || found {
		t.Fatalf("open operation after the failed rollback = %+v found=%v err=%v", open, found, err)
	}
	if head, err := fx.store.Head(ctx, fx.computerID); err != nil || head == nil || head.PendingTransitionRef != "" {
		t.Fatalf("head after the failed rollback = %+v err=%v; the pending transition must be discharged", head, err)
	}
	requireReducerReplay(t, fx)
}

// A rollback whose release applied and journaled applied, then cannot resolve
// its immutable inputs because the site relay refuses the route
// (403 service_restricted): its applied event is recorded, the placement
// refusal is recorded, and it settles forward rolled_back.
func TestRollbackResolveInputsRestrictedAfterInstallSettlesRolledBack(t *testing.T) {
	fx, first := rollbackFixture(t, "rb-resolve-post")
	ctx := context.Background()
	fx.routeProjectionInputsRestrictedAfter.Store(1)
	routeEventsBefore := fx.countEventKinds()[computerevent.EventRouteProjectionUpdated]

	rollback := fx.startRollbackTo(t, first, "rollback-resolve-post")
	got := fx.waitForState(t, rollback.OperationID, selfdev.StateRolledBack, selfdev.StateFailed, selfdev.StateDegraded)
	if got.State != selfdev.StateRolledBack {
		t.Fatalf("post-install restricted rollback settled %s (%q), want rolled_back", got.State, got.TerminalError)
	}
	if !strings.Contains(got.TerminalError, routeProjectionRefusalSentence) || !strings.Contains(got.TerminalError, "the rollback is installed") {
		t.Fatalf("terminal error %q does not name the route-projection refusal and the installed rollback", got.TerminalError)
	}
	if n := fx.rt.activeSelfdevOperations(ctx); n != 0 {
		t.Fatalf("selfdev_active_operations = %d, want 0", n)
	}
	if !fx.rt.placementRefusalRecorded() {
		t.Fatal("the route-projection placement refusal was not recorded")
	}
	if raw, err := os.ReadFile(fx.rt.routeProjectionRefusalPath()); err != nil || !strings.Contains(string(raw), routeProjectionRefusalSentence) {
		t.Fatalf("route-projection refusal record = %q (%v)", raw, err)
	}
	kinds := fx.countEventKinds()
	if kinds[computerevent.EventRollbackApplied] != 1 {
		t.Fatalf("events = %v; want the rollback's applied event recorded cleanly once", kinds)
	}
	if kinds[computerevent.EventMaterializationFailed] != 0 {
		t.Fatalf("events = %v; a settled rollback must not discharge as failed", kinds)
	}
	if kinds[computerevent.EventRouteProjectionUpdated] != routeEventsBefore {
		t.Fatalf("route projection events %d -> %d; a restricted site rollback cannot promote the route", routeEventsBefore, kinds[computerevent.EventRouteProjectionUpdated])
	}
	if current, err := updater.ReadCurrentManifest(fx.updaterRoot); err != nil || current.ContentDigest != got.ReleaseDigest {
		t.Fatalf("current release after the restricted rollback = %+v, operation release %s (%v)", current, got.ReleaseDigest, err)
	}
	if open, found, err := fx.operations.OpenOperation(ctx, fx.computerID); err != nil || found {
		t.Fatalf("open operation after the rolled-back settle = %+v found=%v err=%v", open, found, err)
	}
	if head, err := fx.store.Head(ctx, fx.computerID); err != nil || head == nil || head.PendingTransitionRef != "" {
		t.Fatalf("head after the rolled-back settle = %+v err=%v; the pending transition must be discharged", head, err)
	}
	requireReducerReplay(t, fx)
}

// A crash-interrupted operation is settled from its journal before the
// route-projection degraded hold is considered: a degraded operation carrying
// the refusal cause still settles.
func TestCrashSettlementRunsBeforeRouteProjectionDegradedHold(t *testing.T) {
	fx, rollback := degradedRollbackProductionShape(t, "rb-crash-route-skip", func(t *testing.T, _ string) {})
	ctx := context.Background()
	if _, err := fx.store.DB().Exec(`UPDATE self_development_operations SET terminal_error = ? WHERE operation_id = ?`,
		routeProjectionRefusalSentence, rollback.OperationID); err != nil {
		t.Fatal(err)
	}
	fx.rt.cfg.StorePath = filepath.Join(t.TempDir(), "runtime.db")
	fx.routeProjectionRestricted.Store(true)
	fx.rt.recordRouteProjectionPlacementRefusal()

	fx.bootAfterCrash(t)

	got, err := fx.operations.Get(ctx, fx.computerID, rollback.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != selfdev.StateRolledBack {
		t.Fatalf("crash-held degraded rollback settled %s (%q), want rolled_back (crash settlement runs before the degraded hold)", got.State, got.TerminalError)
	}
	if n := fx.rt.activeSelfdevOperations(ctx); n != 0 {
		t.Fatalf("selfdev_active_operations = %d, want 0", n)
	}
	if !fx.rt.placementRefusalRecorded() {
		t.Fatal("the route-projection refusal record must stand while the relay refuses")
	}
	requireReducerReplay(t, fx)
}

// The degraded skip is scoped to operations degraded by the route-projection
// refusal: an unrelated degraded operation keeps its normal settlement path
// even while the refusal record stands.
func TestRouteProjectionRefusalDoesNotHoldUnrelatedDegradedOperation(t *testing.T) {
	fx, rollback := degradedRollbackProductionShape(t, "rb-unrelated-degraded", removePinnedRelease)
	ctx := context.Background()
	fx.routeProjectionRestricted.Store(true)
	fx.rt.recordRouteProjectionPlacementRefusal()

	fx.rt.reconcileSelfDevelopmentMaterialization(ctx)

	got, err := fx.operations.Get(ctx, fx.computerID, rollback.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != selfdev.StateRolledBack {
		t.Fatalf("unrelated degraded rollback stayed %s (%q); only route-refusal degraded operations are held", got.State, got.TerminalError)
	}
	requireReducerReplay(t, fx)
}

// A forward settle on a site still wakes the candidate's Texture with the
// apply act: the refusal path returns nil after settling, so the live apply's
// normal follow-up runs.
func TestRouteProjectionRefusalForwardSettleStillWakesTexture(t *testing.T) {
	fx := newDerivableSelfDevFixture(t, "computer-route-refusal-wake")
	trajectoryID, inbox := seedOwnerActDocument(t, fx.store, "owner", fx.computerID, "doc-route-refusal")
	fx.trajectoryID = trajectoryID
	fx.routeProjectionRestricted.Store(true)
	operation, bundleDigest, _ := fx.seedOperationToAwaitingApproval(t, "op-route-refusal-wake")
	fx.appendDecision(t, operation, bundleDigest, "decision-route-refusal-wake")

	applied := fx.waitForState(t, operation.OperationID, selfdev.StateApplied)
	if applied.State != selfdev.StateApplied || !strings.Contains(applied.TerminalError, routeProjectionRefusalSentence) {
		t.Fatalf("restricted apply settled %+v", applied)
	}
	records := ownerActRecords(t, fx.store, "owner", fx.computerID, inbox)
	if len(records) != 1 {
		t.Fatalf("Texture inbox holds %d owner-act records after the site forward settle, want 1: %+v", len(records), records)
	}
	checkOwnerActRecord(t, records[0], inbox, operation.OperationID, types.OwnerActApply)
	requireReducerReplay(t, fx)
}
