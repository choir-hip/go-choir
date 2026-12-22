package agentcore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/persistentdisk"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// F1 (docs/problems/paper-unreachable-minutes-after-every-boot-2026-10-22.md):
// /health reads the store on its one-connection write pool. A holder of that
// connection must not turn /health into a silent hang, and a stalled store
// must never answer 200.

// healthAnswerWait bounds how long a test waits for /health: the 1 s store
// budget plus slack for -race. Today's handler never answers while the
// connection is held, so the wait is what fails it.
const healthAnswerWait = 3 * time.Second

func newBoundedHealthFixture(t *testing.T) (*APIHandler, *choirstore.Store) {
	t.Helper()
	productStore, err := choirstore.Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = productStore.Close() })
	// A stalled poll costs the whole store budget; half a second still dwarfs
	// a healthy read, and halves every stall test's wall time.
	previousBudget := healthStoreBudget
	healthStoreBudget = 500 * time.Millisecond
	t.Cleanup(func() { healthStoreBudget = previousBudget })
	rt := &Runtime{
		cfg:                 provideriface.Config{ComputerID: "computer-health"},
		store:               productStore,
		provider:            healthStubProvider{},
		selfdevRouteOwnerID: "owner-health",
	}
	rt.health = types.HealthReady
	return &APIHandler{rt: rt}, productStore
}

// serveHealth runs /health and waits a bounded time for the answer.
func serveHealth(t *testing.T, handler *APIHandler) (*httptest.ResponseRecorder, time.Duration) {
	t.Helper()
	rec := httptest.NewRecorder()
	answered := make(chan time.Duration, 1)
	start := time.Now()
	go func() {
		handler.HandleHealth(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
		answered <- time.Since(start)
	}()
	timer := time.NewTimer(healthAnswerWait)
	defer timer.Stop()
	select {
	case took := <-answered:
		return rec, took
	case <-timer.C:
		t.Fatalf("/health did not answer within %s while the store was held", healthAnswerWait)
		return nil, 0
	}
}

// holdReadPool takes every connection of the read pool, so that no read can
// answer. The returned release gives them back.
func holdReadPool(t *testing.T, productStore *choirstore.Store) (release func()) {
	t.Helper()
	db := productStore.ReadDB()
	var conns []*sql.Conn
	release = func() {
		for _, conn := range conns {
			_ = conn.Close()
		}
		conns = nil
	}
	t.Cleanup(release)
	for range db.Stats().MaxOpenConnections {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		conn, err := db.Conn(ctx)
		cancel()
		if err != nil {
			t.Fatalf("take a read connection: %v", err)
		}
		conns = append(conns, conn)
	}
	return release
}

// holdStore stalls the whole store: it takes the read pool and the write
// pool's only connection, then starts a write-pool read that waits behind it.
// The returned release frees them and waits, bounded, for that read to end.
func holdStore(t *testing.T, productStore *choirstore.Store) (release func()) {
	t.Helper()
	ctx := context.Background()
	releaseReads := holdReadPool(t, productStore)
	conn, err := productStore.DB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	readEnded := make(chan struct{})
	go func() {
		defer close(readEnded)
		var one int
		_ = productStore.DB().QueryRowContext(ctx, `SELECT 1`).Scan(&one)
	}()
	waitFor(t, "a waiter on the write connection", func() bool {
		return productStore.PoolStats().Write.InUse > 0 && productStore.DB().Stats().WaitCount > 0
	})
	var released bool
	release = func() {
		if released {
			return
		}
		released = true
		releaseReads()
		_ = conn.Close()
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		select {
		case <-readEnded:
		case <-timer.C:
			t.Errorf("the held object-graph read did not end after the connection was released")
		}
	}
	t.Cleanup(release)
	return release
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// healthReadGoroutines counts the goroutines /health's bounded store reads
// started: those whose stack names readHealthStore. Unrelated goroutines
// (Dolt's, the runtime's, other tests') do not count.
func healthReadGoroutines() int {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	count := 0
	for _, stack := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(stack, "readHealthStore") {
			count++
		}
	}
	return count
}

// waitHealthReadsAtMost polls, bounded, until at most limit health-read
// goroutines remain, and reports the last count.
func waitHealthReadsAtMost(limit int, within time.Duration) int {
	deadline := time.Now().Add(within)
	for {
		n := healthReadGoroutines()
		if n <= limit || time.Now().After(deadline) {
			return n
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestHandleHealthAnswers503NamingHolderWhenStoreStalled(t *testing.T) {
	handler, productStore := newBoundedHealthFixture(t)
	holdStore(t, productStore)

	rec, took := serveHealth(t, handler)
	if took > 2*time.Second {
		t.Fatalf("/health took %s on a stalled store; the proxy's probe gives up at 2s", took)
	}
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("stalled store /health status=%d want 503 body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Status        string                     `json:"status"`
		Service       string                     `json:"service"`
		ComputerID    string                     `json:"computer_id"`
		RuntimeHealth string                     `json:"runtime_health"`
		Build         map[string]any             `json:"build"`
		StoreStalled  *healthStoreStalledForTest `json:"store_stalled"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode 503 body: %v: %s", err, rec.Body.String())
	}
	if body.Status != "store_stalled" || body.Service != "autoputer" || body.ComputerID != "computer-health" {
		t.Fatalf("503 body status=%q service=%q computer=%q", body.Status, body.Service, body.ComputerID)
	}
	if body.RuntimeHealth != string(types.HealthReady) || body.Build == nil {
		t.Fatalf("503 body runtime_health=%q build=%v", body.RuntimeHealth, body.Build)
	}
	if body.StoreStalled == nil || len(body.StoreStalled.Unanswered) == 0 || body.StoreStalled.BudgetMS <= 0 {
		t.Fatalf("503 body store_stalled=%+v", body.StoreStalled)
	}
	// Counts that were not read are absent, never a 0 that reads as idle.
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &keys); err != nil {
		t.Fatal(err)
	}
	for _, unknown := range []string{"desk_pending_mutations", "selfdev_active_operations", "live_capsules", "effective_release"} {
		if _, ok := keys[unknown]; ok {
			t.Fatalf("503 body carries %q, which was not read: %s", unknown, rec.Body.String())
		}
	}
}

// A write transaction, however long, is not a stalled store: /health reads
// committed state from the read pool and never queues behind the writer.
func TestHandleHealthAnswers200WhileTheWriteConnectionIsHeld(t *testing.T) {
	handler, productStore := newBoundedHealthFixture(t)
	conn, err := productStore.DB().Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	rec, _ := serveHealth(t, handler)
	if rec.Code != http.StatusOK {
		t.Fatalf("/health status=%d want 200 body=%s", rec.Code, rec.Body.String())
	}
	if waits := productStore.DB().Stats().WaitCount; waits != 0 {
		t.Fatalf("/health queued %d times on the write connection", waits)
	}
}

type healthStoreStalledForTest struct {
	Unanswered []string `json:"unanswered"`
	BudgetMS   int64    `json:"budget_ms"`
}

// The 200 body is today's: the same keys, in runtimeHealthResponse's order.
func TestHandleHealthUnheldStoreAnswers200WithUnchangedBody(t *testing.T) {
	handler, productStore := newBoundedHealthFixture(t)
	// A head row, so effective_release.event_head comes from a store read.
	if _, err := productStore.DB().Exec(`INSERT INTO computer_event_projection_heads (computer_id, sequence, canonical_event_head, desired_event_head, effective_event_head, desired_state_commitment, effective_state_commitment, reducer_version, credential_revocation_epoch, updated_at) VALUES (?, 7, 'canon', 'desired', 'effective', 'dsc', 'esc', 1, 0, ?)`, "computer-health", time.Now().UTC()); err != nil {
		t.Fatalf("seed head: %v", err)
	}

	rec, _ := serveHealth(t, handler)
	if rec.Code != http.StatusOK {
		t.Fatalf("/health status=%d want 200 body=%s", rec.Code, rec.Body.String())
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &keys); err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(keys))
	for key := range keys {
		got = append(got, key)
	}
	sort.Strings(got)
	want := []string{"active_provider", "build", "computer_id", "effective_release", "engine_mutex", "live_capsules", "persistent_disk", "running_runs", "runtime_health", "service", "status"}
	// persistent_disk and engine_mutex depend on the host and the store; keep
	// the comparison to keys that today's handler always or never writes.
	optional := map[string]bool{"persistent_disk": true, "engine_mutex": true, "dolt_gc": true}
	filter := func(in []string) []string {
		out := []string{}
		for _, key := range in {
			if !optional[key] {
				out = append(out, key)
			}
		}
		return out
	}
	if strings.Join(filter(got), ",") != strings.Join(filter(want), ",") {
		t.Fatalf("200 body keys=%v want %v (optional %v)", got, want, optional)
	}
	if _, ok := keys["store_stalled"]; ok {
		t.Fatalf("200 body carries store_stalled: %s", rec.Body.String())
	}
	var decoded runtimeHealthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Status != string(types.HealthReady) || decoded.EffectiveRelease == nil || decoded.EffectiveRelease.EventHead == nil || decoded.EffectiveRelease.EventHead.Sequence != 7 {
		t.Fatalf("200 body status=%q effective_release=%+v", decoded.Status, decoded.EffectiveRelease)
	}
	// Byte-compatible: the body is exactly runtimeHealthResponse encoded.
	var reencoded bytes.Buffer
	if err := json.NewEncoder(&reencoded).Encode(decoded); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(reencoded.Bytes(), rec.Body.Bytes()) {
		t.Fatalf("200 body is not runtimeHealthResponse's encoding\n got: %s\nwant: %s", rec.Body.String(), reencoded.String())
	}
}

// Polls during a stall must not pile up goroutines, and none may outlive the
// stall once the holder lets go.
func TestHandleHealthStalledStoreLeaksNoGoroutines(t *testing.T) {
	handler, productStore := newBoundedHealthFixture(t)
	if rec, _ := serveHealth(t, handler); rec.Code != http.StatusOK {
		t.Fatalf("warm-up /health status=%d body=%s", rec.Code, rec.Body.String())
	}

	release := holdStore(t, productStore)
	for i := 0; i < 5; i++ {
		rec, _ := serveHealth(t, handler)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("poll %d during the stall: status=%d want 503", i, rec.Code)
		}
	}
	// Five polls of three reads each: every read was waiting for the held
	// connection, so cancelling its context at the deadline ends it while
	// the store is still held.
	if n := waitHealthReadsAtMost(0, 3*time.Second); n != 0 {
		t.Fatalf("%d /health read goroutines remain during the stall: abandoned reads are piling up", n)
	}

	release()
	if n := waitHealthReadsAtMost(0, 5*time.Second); n != 0 {
		t.Fatalf("%d /health read goroutines outlived the stall", n)
	}
	if rec, _ := serveHealth(t, handler); rec.Code != http.StatusOK {
		t.Fatalf("/health after release status=%d want 200 body=%s", rec.Code, rec.Body.String())
	}
}

// P0 (docs/problems/paper-health-blocked-on-running-mu-during-tape-commit-2026-12-22.md):
// a lifecycle transition holds its lock across SQLite and the tape commit.
// /health counts the running map and must never wait for that.

// A held transition lock must not delay a healthy /health.
func TestHandleHealthAnswers200WhileRunTransitionHoldsLifecycleLock(t *testing.T) {
	handler, _ := newBoundedHealthFixture(t)
	handler.rt.running = map[string]context.CancelFunc{"run-resident": func() {}}
	handler.rt.runTransitionMu.Lock()
	defer handler.rt.runTransitionMu.Unlock()

	rec, took := serveHealth(t, handler)
	if took > healthStoreBudget {
		t.Fatalf("/health took %s while a transition held its lock", took)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("/health status=%d want 200 body=%s", rec.Code, rec.Body.String())
	}
	var body runtimeHealthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.RunningRuns != 1 {
		t.Fatalf("running_runs=%d want 1", body.RunningRuns)
	}
}

// The 503 path counts running runs too.
func TestHandleHealthAnswers503StoreStalledWhileRunTransitionIsHeld(t *testing.T) {
	handler, productStore := newBoundedHealthFixture(t)
	holdStore(t, productStore)
	handler.rt.runTransitionMu.Lock()
	defer handler.rt.runTransitionMu.Unlock()

	rec, took := serveHealth(t, handler)
	if took > 2*time.Second {
		t.Fatalf("/health took %s on a stalled store with a held transition", took)
	}
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"store_stalled"`) {
		t.Fatalf("/health status=%d want 503 store_stalled body=%s", rec.Code, rec.Body.String())
	}
}

// A statfs stuck in the guest's block layer costs /health its persistent_disk
// field, never its answer, and concurrent probes share one stuck call.
func TestHandleHealthSlowStatfsDoesNotHangHealth(t *testing.T) {
	handler, _ := newBoundedHealthFixture(t)
	var calls atomic.Int32
	unblock := make(chan struct{})
	returned := make(chan struct{})
	handler.rt.persistentDisk.statfsFn = func(string) (persistentdisk.Usage, error) {
		calls.Add(1)
		defer close(returned)
		select {
		case <-unblock:
		case <-time.After(2 * time.Second):
		}
		return persistentdisk.Usage{TotalBytes: 100, UsedBytes: 10, AvailBytes: 90}, nil
	}

	const probes = 4
	type result struct {
		rec  *httptest.ResponseRecorder
		took time.Duration
	}
	results := make(chan result, probes)
	for range probes {
		go func() {
			rec := httptest.NewRecorder()
			start := time.Now()
			handler.HandleHealth(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
			results <- result{rec, time.Since(start)}
		}()
	}
	for range probes {
		select {
		case got := <-results:
			if got.took > healthStoreBudget+time.Second {
				t.Fatalf("/health took %s behind a slow statfs", got.took)
			}
			if got.rec.Code != http.StatusOK {
				t.Fatalf("/health status=%d want 200 body=%s", got.rec.Code, got.rec.Body.String())
			}
			var body runtimeHealthResponse
			if err := json.Unmarshal(got.rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.PersistentDisk != nil {
				t.Fatalf("persistent_disk=%+v from a statfs that had not returned", body.PersistentDisk)
			}
		case <-time.After(healthAnswerWait):
			t.Fatal("/health did not answer behind a slow statfs")
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("statfs calls=%d want 1 flight for %d probes", n, probes)
	}

	close(unblock)
	<-returned
	waitFor(t, "the finished flight's answer in /health", func() bool {
		rec, _ := serveHealth(t, handler)
		return strings.Contains(rec.Body.String(), `"persistent_disk"`)
	})
	if n := calls.Load(); n != 1 {
		t.Fatalf("statfs calls=%d want the cached answer reused", n)
	}
}

// startsAndWaits runs act in a goroutine and fails unless it is still waiting
// after a short while; the returned channel closes when it ends.
func startsAndWaits(t *testing.T, what string, act func()) <-chan struct{} {
	t.Helper()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		act()
	}()
	select {
	case <-ended:
		t.Fatalf("%s did not wait for the held transition lock", what)
	case <-time.After(200 * time.Millisecond):
	}
	return ended
}

func awaitEnd(t *testing.T, what string, ended <-chan struct{}) {
	t.Helper()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not finish after the transition lock was released", what)
	}
}

// Activation writes and cancellation stay mutually exclusive: each waits for
// the transition lock, and a cancelled run stays cancelled.
func TestPersistActivationStateSerializesWithTerminalizeRun(t *testing.T) {
	rt, s := testRuntime(t)
	ctx := context.Background()
	now := time.Now().UTC()
	run := types.RunRecord{
		RunID: "run-serialize", AgentID: "agent-serialize", OwnerID: "user-serialize",
		ComputerID: "autoputer-test", State: types.RunRunning, Prompt: "serialize",
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}

	rt.runTransitionMu.Lock()
	write := run
	write.State = types.RunCompleted
	persisted := startsAndWaits(t, "persistActivationState", func() {
		if _, err := rt.persistActivationState(ctx, &write); err != nil {
			t.Errorf("persist: %v", err)
		}
	})
	rt.runTransitionMu.Unlock()
	awaitEnd(t, "persistActivationState", persisted)

	run.RunID = "run-serialize-cancel"
	if err := s.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	rt.runTransitionMu.Lock()
	cancelled := startsAndWaits(t, "CancelRun", func() {
		if err := rt.CancelRun(ctx, run.RunID, run.OwnerID); err != nil {
			t.Errorf("cancel: %v", err)
		}
	})
	rt.runTransitionMu.Unlock()
	awaitEnd(t, "CancelRun", cancelled)

	late := run
	late.State = types.RunCompleted
	wrote, err := rt.persistActivationState(ctx, &late)
	if err != nil {
		t.Fatal(err)
	}
	if wrote || late.State != types.RunCancelled {
		t.Fatalf("late write persisted=%v state=%q over a cancelled run", wrote, late.State)
	}
}

// An activation between its terminal check and its registration holds only the
// transition lock. A sweep of the running map that ends runs must wait for it,
// or the run registers after the sweep and is never cancelled.
func TestRunningSweepsWaitForActivationAdmissionInFlight(t *testing.T) {
	rt, s := testRuntime(t)
	ctx := context.Background()
	const runID = "run-admitting"
	stale := types.RunRecord{RunID: runID, State: types.RunRunning, UpdatedAt: time.Now().Add(-2 * deadRunGrace)}
	now := time.Now().UTC()
	terminal := types.RunRecord{
		RunID: runID, AgentID: "agent-admitting", OwnerID: "user-admitting",
		ComputerID: "autoputer-test", State: types.RunCancelled, Prompt: "admit",
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.CreateRun(ctx, terminal); err != nil {
		t.Fatal(err)
	}

	var cancelled atomic.Bool
	admit := func() {
		rt.runningMu.Lock()
		rt.running[runID] = func() { cancelled.Store(true) }
		rt.runningMu.Unlock()
		rt.runTransitionMu.Unlock()
	}

	rt.runTransitionMu.Lock()
	var drained []string
	drain := startsAndWaits(t, "drainCancelledTrajectoryActivations", func() {
		var err error
		drained, err = rt.drainCancelledTrajectoryActivations(ctx, terminal.OwnerID, "", "trajectory-admitting")
		if err != nil {
			t.Errorf("drain: %v", err)
		}
	})
	admit()
	awaitEnd(t, "drainCancelledTrajectoryActivations", drain)
	if len(drained) != 0 {
		t.Fatalf("drain cancelled unrelated runs: %v", drained)
	}

	rt.runTransitionMu.Lock()
	var noLoop bool
	read := startsAndWaits(t, "runHasNoLiveLoop", func() { noLoop = rt.runHasNoLiveLoop(stale, time.Now()) })
	admit()
	awaitEnd(t, "runHasNoLiveLoop", read)
	if noLoop {
		t.Fatal("a run being admitted was reported as having no live loop")
	}

	rt.runTransitionMu.Lock()
	var assignment types.EngineeringAssignment
	assignment.BoundRunID = runID
	assignment.Binding.OwnerID, assignment.Binding.ComputerID = terminal.OwnerID, terminal.ComputerID
	swept := startsAndWaits(t, "stopCancelledAssignmentRun", func() { rt.stopCancelledAssignmentRun(ctx, assignment, "test") })
	admit()
	awaitEnd(t, "stopCancelledAssignmentRun", swept)
	if !cancelled.Load() {
		t.Fatal("assignment sweep missed the run being admitted")
	}
}

// Stop must not wait for the transition lock: a transition blocked in a
// detached projection is released only by Stop's own interrupt. It cancels live
// runs at once, and an activation admitted afterwards never registers.
func TestStopCancelsActiveRunsAndRejectsLateAdmissionsWhileLifecycleLocked(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()

	liveCtx, liveCancel := context.WithCancel(ctx)
	defer liveCancel()
	rt.runningMu.Lock()
	rt.running["run-live"] = liveCancel
	rt.runningMu.Unlock()

	rt.runTransitionMu.Lock()
	held := true
	defer func() {
		if held {
			rt.runTransitionMu.Unlock()
		}
	}()
	late := types.RunRecord{
		RunID: "run-late", AgentID: "agent-late", OwnerID: "user-late",
		ComputerID: "autoputer-test", State: types.RunPending, Prompt: "late",
	}
	admitted := startsAndWaits(t, "ExecuteActivationSync", func() { rt.ExecuteActivationSync(ctx, &late) })

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		rt.Stop()
	}()
	awaitEnd(t, "Stop with the transition lock held", stopped)
	if liveCtx.Err() == nil {
		t.Fatal("Stop did not cancel the live run")
	}

	held = false
	rt.runTransitionMu.Unlock()
	awaitEnd(t, "ExecuteActivationSync", admitted)
	if n := rt.RunningCount(); n != 0 {
		t.Fatalf("running=%d: a late activation registered after Stop", n)
	}
	if late.State != types.RunPending {
		t.Fatalf("late activation ran after Stop: state=%q", late.State)
	}
}
