package platform

// Failure list of the snapshot currency alarm (written before the code; the
// paper had no snapshot for eleven days, its tail reached 2.1 million events
// against a rebuild that refuses a base 720,000 behind, and nothing noticed):
//
//  C1  a computer whose newest snapshot root is far behind its tape head is
//      not counted in /health, so no unit can fail on it
//  C2  a computer with no snapshot root at all is not counted (tail = head)
//  C3  a computer past the rebuild's refusal bound is counted only as overdue
//      (or only as unrecoverable), not as both
//  C4  the count uses the first root it finds instead of the newest by head,
//      so an old root hides a stale newest one or the reverse
//  C5  a tombstoned computer (its tape archived or deleted) or one that has
//      not appended in seven days is counted, so a dead computer pages forever
//  C6  a healthy computer (tail under the overdue threshold) is counted
//  C7  the bound is off by one: a tail of exactly the bound is unrecoverable,
//      or one event more is not
//  C8  the thresholds are copied numbers, not the recoveryplan constants the
//      guest's producer and the rebuild read
//  C9  the route lists no computer id, head, snapshot head, tail or age, or
//      answers a caller that is not host-internal, or is not registered on
//      the real mux
//  C10 /health runs the query on every call (it is hot): a second call inside
//      the cache age must not see a row written after the first
//  C12 a computer idle for over seven days with a tail past the bound is
//      silent (its disk would still be refused); an idle one only past overdue
//      is not called overdue
//  C13 a root above the tape head makes a negative tail and silence, or the
//      newest root AT OR BELOW the head is not the base measured from, or the
//      state is not its own count (snapshots_ahead)
//  C14 the route answers a caller with the marker but no host credential, a
//      guest tap address, or a relayed request; or the site relay would carry it
//  C15 a stalled query stalls /health past the query deadline
//  C11 a query that fails reports zero (a quiet pass) instead of leaving the
//      counts out so the unit fails loudly

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/recoveryplan"
	"github.com/yusefmosiah/go-choir/internal/server"
)

func currencyHead(t *testing.T, s *Store, computer string, seq int64, updated time.Time) {
	t.Helper()
	d := strings.Repeat("a", 64)
	if _, err := s.db.ExecContext(context.Background(), `INSERT INTO computer_event_heads (computer_id, sequence, canonical_event_head, desired_event_head, effective_event_head, desired_state_commitment, effective_state_commitment, reducer_version, credential_revocation_epoch, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		computer, seq, d, d, d, d, d, 1, 0, updated, updated); err != nil {
		t.Fatal(err)
	}
}

func currencyRoot(t *testing.T, s *Store, computer, name string, head int64, made time.Time) {
	t.Helper()
	if _, err := s.db.ExecContext(context.Background(), `INSERT INTO computer_snapshot_roots (computer_id, root, head_sequence, chunks, created_at) VALUES (?,?,?,?,?)`,
		computer, gcDigest(computer+name), head, "[]", made); err != nil {
		t.Fatal(err)
	}
}

type currencyWorld struct {
	store *Store
	h     *Handler
	now   time.Time
	srv   *server.Server
}

func newCurrencyWorld(t *testing.T) *currencyWorld {
	t.Helper()
	store, root := openTestPlatformStore(t)
	svc := NewService(store, filepath.Join(root, "artifacts"), "")
	h := NewHandler(svc)
	w := &currencyWorld{store: store, h: h, now: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)}
	svc.snapshotCurrencyClock = func() time.Time { return w.now }
	w.srv = server.NewServer("platform-test", "0")
	RegisterRoutes(w.srv, h)
	return w
}

func (w *currencyWorld) health(t *testing.T) healthResponse {
	t.Helper()
	rec := httptest.NewRecorder()
	w.h.HandleHealth(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	var got healthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func (w *currencyWorld) route(trusted bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, SnapshotCurrencyPath, nil)
	if trusted {
		req.Header.Set("X-Internal-Caller", "true")
	}
	rec := httptest.NewRecorder()
	w.srv.ServeHTTP(rec, req)
	return rec
}

func TestSnapshotCurrencyCountsOverdueAndUnrecoverable(t *testing.T) {
	w := newCurrencyWorld(t)
	day := 24 * time.Hour
	recent := w.now.Add(-time.Minute)
	bound := int64(recoveryplan.MaxRecoveryTailEvents)
	overdue := int64(recoveryplan.SnapshotOverdueTailEvents)

	// the paper's condition: a root 2.1 million events behind (C1, C3)
	currencyHead(t, w.store, "computer-paper", 16_590_893, recent)
	currencyRoot(t, w.store, "computer-paper", "new", 14_492_539, w.now.Add(-11*day))
	currencyRoot(t, w.store, "computer-paper", "old", 13_000_000, w.now.Add(-20*day))
	// no root at all, a long tape (C2)
	currencyHead(t, w.store, "computer-noroot", bound+5, recent)
	// past overdue, inside the bound: overdue only (C3)
	currencyHead(t, w.store, "computer-late", 2_000_000, recent)
	currencyRoot(t, w.store, "computer-late", "r", 2_000_000-overdue-1, w.now.Add(-3*day))
	// exactly at the overdue threshold: not yet (C6, off by one)
	currencyHead(t, w.store, "computer-edge-overdue", 2_000_000, recent)
	currencyRoot(t, w.store, "computer-edge-overdue", "r", 2_000_000-overdue, w.now)
	// exactly at the bound: refused only above it (C7)
	currencyHead(t, w.store, "computer-edge-bound", 2_000_000, recent)
	currencyRoot(t, w.store, "computer-edge-bound", "r", 2_000_000-bound, w.now)
	currencyHead(t, w.store, "computer-over-bound", 2_000_000, recent)
	currencyRoot(t, w.store, "computer-over-bound", "r", 2_000_000-bound-1, w.now)
	// newest by head decides, not the newest made or the first read (C4)
	currencyHead(t, w.store, "computer-order", 3_000_000, recent)
	currencyRoot(t, w.store, "computer-order", "stale-but-made-last", 100, w.now)
	currencyRoot(t, w.store, "computer-order", "fresh", 2_990_000, w.now.Add(-5*day))
	// healthy (C6)
	currencyHead(t, w.store, "computer-fine", 216_924, recent)
	currencyRoot(t, w.store, "computer-fine", "r", 216_250, w.now.Add(-time.Hour))
	// a tombstoned computer and an idle one, both stale (C5)
	currencyHead(t, w.store, "computer-gone", 9_000_000, recent)
	if _, err := w.store.db.ExecContext(context.Background(), `INSERT INTO computer_tape_tombstones (computer_id,status,head_sequence,canonical_event_head,manifest_run,manifest_sha256,proof_json,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?)`,
		"computer-gone", tapeTombstoneDeleted, 9_000_000, strings.Repeat("a", 64), "run", strings.Repeat("b", 64), "{}", w.now, w.now); err != nil {
		t.Fatal(err)
	}
	currencyHead(t, w.store, "computer-idle", 9_000_000, w.now.Add(-8*day))
	// idle and past the bound still counts (C12); idle and only overdue does not
	currencyHead(t, w.store, "computer-idle-lost", 3_000_000, w.now.Add(-30*day))
	currencyRoot(t, w.store, "computer-idle-lost", "r", 3_000_000-bound-10, w.now.Add(-40*day))
	currencyHead(t, w.store, "computer-idle-late", 3_000_000, w.now.Add(-30*day))
	currencyRoot(t, w.store, "computer-idle-late", "r", 3_000_000-overdue-10, w.now.Add(-40*day))
	// a root above the head (C13): the base is the newest at or below it
	currencyHead(t, w.store, "computer-ahead", 1_000_000, recent)
	currencyRoot(t, w.store, "computer-ahead", "above", 2_000_000, w.now)
	currencyRoot(t, w.store, "computer-ahead", "below", 1_000_000-bound-5, w.now.Add(-day))
	currencyHead(t, w.store, "computer-ahead-fine", 1_000_000, recent)
	currencyRoot(t, w.store, "computer-ahead-fine", "above", 1_500_000, w.now)
	currencyRoot(t, w.store, "computer-ahead-fine", "below", 900_000, w.now.Add(-day))

	got := w.health(t)
	if got.SnapshotsOverdue == nil || got.SnapshotsUnrecoverable == nil {
		t.Fatalf("C1/C11 health carries no counts: %+v", got)
	}
	// overdue: paper, noroot, late, over-bound, edge-bound, idle, idle-lost, ahead
	// unrecoverable: paper, noroot, over-bound, idle, idle-lost, ahead
	if *got.SnapshotsOverdue != 8 || *got.SnapshotsUnrecoverable != 6 || got.SnapshotsAhead == nil || *got.SnapshotsAhead != 2 {
		t.Fatalf("C1-C13 counts = overdue %d unrecoverable %d ahead %v, want 8, 6 and 2\n%s", *got.SnapshotsOverdue, *got.SnapshotsUnrecoverable, got.SnapshotsAhead, w.route(true).Body.String())
	}

	rec := w.route(true)
	if rec.Code != http.StatusOK {
		t.Fatalf("C9 route = %d %s", rec.Code, rec.Body.String())
	}
	var list SnapshotCurrencyReport
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	by := map[string]SnapshotCurrencyEntry{}
	for _, e := range list.Computers {
		by[e.ComputerID] = e
	}
	paper, ok := by["computer-paper"]
	if !ok || paper.HeadSequence != 16_590_893 || paper.SnapshotHeadSequence != 14_492_539 || paper.TailEvents != 2_098_354 || !paper.Unrecoverable {
		t.Fatalf("C9 paper entry = %+v", paper)
	}
	if paper.SnapshotAgeSeconds == nil || *paper.SnapshotAgeSeconds != int64((11*day).Seconds()) {
		t.Fatalf("C9 paper snapshot age = %v", paper.SnapshotAgeSeconds)
	}
	if nr := by["computer-noroot"]; nr.SnapshotAgeSeconds != nil || nr.SnapshotHeadSequence != 0 || nr.TailEvents != bound+5 {
		t.Fatalf("C2 no-root entry = %+v", nr)
	}
	if late := by["computer-late"]; late.Unrecoverable || late.TailEvents != overdue+1 {
		t.Fatalf("C3 late entry = %+v", late)
	}
	if a := by["computer-ahead"]; !a.Ahead || !a.Unrecoverable || a.SnapshotHeadSequence != 1_000_000-bound-5 || a.TailEvents != bound+5 {
		t.Fatalf("C13 ahead entry = %+v", a)
	}
	if a := by["computer-ahead-fine"]; !a.Ahead || a.Unrecoverable || a.TailEvents != 100_000 {
		t.Fatalf("C13 ahead-only entry (listed, not counted as overdue) = %+v", a)
	}
	if _, ok := by["computer-idle"]; !ok { // 8 days idle, no root: tail = head
		t.Fatal("C12 an idle computer with no snapshot is silent")
	}
	if _, ok := by["computer-idle-lost"]; !ok {
		t.Fatal("C12 an idle computer past the bound is silent")
	}
	for _, name := range []string{"computer-idle-late", "computer-fine", "computer-gone", "computer-edge-overdue", "computer-order"} {
		if _, bad := by[name]; bad {
			t.Fatalf("C4-C6 %s listed: %+v", name, by[name])
		}
	}
	if list.RefusalBoundEvents != bound || list.OverdueTailEvents != overdue || list.DueTailEvents != int64(recoveryplan.SnapshotDueTailEvents) {
		t.Fatalf("C8 thresholds are not the constants: %+v", list)
	}
}

func TestSnapshotCurrencyThresholdsAreTheCodesOwn(t *testing.T) {
	if !(recoveryplan.SnapshotDueTailEvents < recoveryplan.SnapshotOverdueTailEvents && recoveryplan.SnapshotOverdueTailEvents < recoveryplan.MaxRecoveryTailEvents) {
		t.Fatalf("C8 due %d, overdue %d and bound %d are not in order", recoveryplan.SnapshotDueTailEvents, recoveryplan.SnapshotOverdueTailEvents, recoveryplan.MaxRecoveryTailEvents)
	}
}

func TestSnapshotCurrencyRouteIsInternalOnlyAndRegistered(t *testing.T) {
	w := newCurrencyWorld(t)
	if rec := w.route(false); rec.Code != http.StatusForbidden {
		t.Fatalf("C9 untrusted caller = %d", rec.Code)
	}
	if rec := w.route(true); rec.Code != http.StatusOK {
		t.Fatalf("C9 trusted caller = %d %s", rec.Code, rec.Body.String())
	}
}

func TestSnapshotCurrencyHealthIsCachedForAShortAge(t *testing.T) {
	w := newCurrencyWorld(t)
	recent := w.now.Add(-time.Minute)
	if got := w.health(t); got.SnapshotsOverdue == nil || *got.SnapshotsOverdue != 0 {
		t.Fatalf("C10 empty database = %+v", got.SnapshotsOverdue)
	}
	currencyHead(t, w.store, "computer-new", 5_000_000, recent)
	if got := w.health(t); *got.SnapshotsOverdue != 0 {
		t.Fatalf("C10 a second call inside the cache age ran the query again: %d", *got.SnapshotsOverdue)
	}
	w.now = w.now.Add(snapshotCurrencyCacheAge + time.Second)
	if got := w.health(t); *got.SnapshotsOverdue != 1 || *got.SnapshotsUnrecoverable != 1 {
		t.Fatalf("C10 after the cache age the row is not seen: %d %d", *got.SnapshotsOverdue, *got.SnapshotsUnrecoverable)
	}
}

func TestSnapshotCurrencyFailedQueryLeavesTheCountsOut(t *testing.T) {
	w := newCurrencyWorld(t)
	if _, err := w.store.db.ExecContext(context.Background(), `ALTER TABLE computer_snapshot_roots RENAME TO computer_snapshot_roots_gone`); err != nil {
		t.Fatal(err)
	}
	got := w.health(t)
	if got.SnapshotsOverdue != nil || got.SnapshotsUnrecoverable != nil {
		t.Fatalf("C11 a failed query reported counts: %v %v", got.SnapshotsOverdue, got.SnapshotsUnrecoverable)
	}
	if rec := w.route(true); rec.Code != http.StatusInternalServerError {
		t.Fatalf("C11 route on a failed query = %d", rec.Code)
	}
}

func TestSnapshotCurrencyRouteNeedsTheHostCredential(t *testing.T) {
	w := newCurrencyWorld(t)
	const token = "snapshot-currency-token-0123456789abcdef0123456789"
	defer hostauth.SetForTesting(hostauth.ModeEnforce, token)()
	call := func(remote string, mut func(*http.Request)) int {
		req := httptest.NewRequest(http.MethodGet, SnapshotCurrencyPath, nil)
		req.RemoteAddr = remote
		if mut != nil {
			mut(req)
		}
		rec := httptest.NewRecorder()
		w.srv.ServeHTTP(rec, req)
		return rec.Code
	}
	marker := func(r *http.Request) { r.Header.Set("X-Internal-Caller", "true") }
	both := func(r *http.Request) { marker(r); r.Header.Set(hostauth.Header, token) }
	cases := []struct {
		name   string
		remote string
		mut    func(*http.Request)
		want   int
	}{
		{"loopback, marker, no credential", "127.0.0.1:5555", marker, http.StatusForbidden},
		{"loopback, marker, wrong credential", "127.0.0.1:5555", func(r *http.Request) { marker(r); r.Header.Set(hostauth.Header, "wrong") }, http.StatusForbidden},
		{"loopback, credential, no marker", "127.0.0.1:5555", func(r *http.Request) { r.Header.Set(hostauth.Header, token) }, http.StatusForbidden},
		{"a guest tap address with marker and credential", "10.200.7.7:4000", both, http.StatusForbidden},
		{"a relayed request with marker and credential", "127.0.0.1:5555", func(r *http.Request) { both(r); r.Header.Set("X-Choir-Relayed-Site", "site-a") }, http.StatusForbidden},
		{"host caller with marker and credential", "127.0.0.1:5555", both, http.StatusOK},
	}
	for _, tc := range cases {
		if got := call(tc.remote, tc.mut); got != tc.want {
			t.Errorf("C14 %s = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestSnapshotCurrencyStalledQueryDoesNotStallHealth(t *testing.T) {
	w := newCurrencyWorld(t)
	old := snapshotCurrencyQueryTimeout
	snapshotCurrencyQueryTimeout = 400 * time.Millisecond
	defer func() { snapshotCurrencyQueryTimeout = old }()
	tx, err := w.store.db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(context.Background(), `LOCK TABLE computer_event_heads IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	got := w.health(t)
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("C15 /health took %s behind a locked table", took)
	}
	if got.SnapshotsOverdue != nil {
		t.Fatalf("C15 a stalled query reported counts")
	}
}
