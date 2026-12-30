package objectgraph

// Failure list for narrow typed kind-scoped live projection
// (ProjectedScopeObject / ProjectedSnapshotStore / ReadObjectSnapshotProjected /
// ScopedBackend.LoadScopeProjected; claim 20261230T0522Z-k23-wm-projected-cold-load):
//   - SP1 (Custody & scope validation): ReadObjectSnapshotProjected bypasses
//     checkReadKinds custody checks or accepts nil store / empty owner / empty
//     computer / empty kinds.
//   - SP2 (No-ANALYZE populated plans): On a normal populated DB without
//     ANALYZE (sqlite_stat1 absent), Step 1 or Step 2 (actual 256 placeholders)
//     uses a table scan or USE TEMP B-TREE instead of COVERING INDEX +
//     INTEGER PRIMARY KEY (rowid=?) LEFT-JOIN.
//   - SP3 (Multi-batch >512 scrambled parity & order): Across >512 scrambled
//     rows spanning 3+ batches, duplicate/unsorted kinds, SQL NULL / X'' bodies,
//     tombstones, noise kinds, and other scopes, output diverges from
//     ScopedBackend.LoadScope in order or ProjectedScopeObject fields.
//   - SP4 (Single ReadOnly tx isolation & tx closed BEFORE canonical sort):
//     Concurrent INSERT/UPDATE/DELETE after ID selection leaks into the read;
//     OR the SQLite read transaction remains open during canonical sorting
//     (proved directly via PRAGMA wal_checkpoint(TRUNCATE) returning busy=0
//     inside snapshotBeforeSortHook vs busy=1 inside snapshotAfterIDsHook).
//   - SP5 (Slot serialization & beforeSnapshot WAL handoff): Projected path
//     skips acquireSnapshotSlot or beforeSnapshot, or fails to attribute
//     phase=slot / phase=snapshot_gap.
//   - SP6 (Failure timings, counters, redaction, error wrapping, cancellation):
//     (a) Batch-2 missing og_bodies row (for BOTH a live row and a tombstoned
//     row) fails to return ErrMissingBody with phase=body_fetch, exact partial
//     counters, full IDsSelected, and redacted log output;
//     (b) Pre-query cancel -> phase=header_query;
//     (c) Post-ID cancel -> phase=body_fetch;
//     (d) Pre-sort and post-sort cancel -> phase=canon_sort after tx commit.
//   - SP7 (Fallback & generic LoadScope intact): Non-ProjectedSnapshotStore
//     (MemoryStore and FilteredSnapshotStore-only wrapper) falls back cleanly
//     through LoadScopeProjected; generic ScopedBackend.LoadScope stays intact.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxplan"
)

type filteredOnlyWrapper struct {
	Store
	fs    FilteredSnapshotStore
	calls atomic.Int32
}

func (w *filteredOnlyWrapper) ReadObjectSnapshotFiltered(ctx context.Context, ownerID, computerID string, kinds []ObjectKind, keep func(kind ObjectKind, metadata json.RawMessage) bool) ([]Object, error) {
	w.calls.Add(1)
	return w.fs.ReadObjectSnapshotFiltered(ctx, ownerID, computerID, kinds, keep)
}

func TestReadObjectSnapshotProjectedCustodyAndScope(t *testing.T) {
	ctx := context.Background()
	writeDB, readDB := openTestDBs(t)
	writer := NewSQLStore(writeDB)
	if err := writer.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	reader := NewSQLStore(readDB)
	reader.ShareDerivedKeys(writer)

	// Nil store & invalid scope arguments.
	var nilStore *SQLStore
	if _, err := nilStore.ReadObjectSnapshotProjected(ctx, "o", "c", testUnfilteredWMKinds); err == nil {
		t.Fatal("SP1: nil store succeeded")
	}
	if _, err := reader.ReadObjectSnapshotProjected(ctx, "", "c", testUnfilteredWMKinds); err == nil {
		t.Fatal("SP1: empty owner succeeded")
	}
	if _, err := reader.ReadObjectSnapshotProjected(ctx, "o", "", testUnfilteredWMKinds); err == nil {
		t.Fatal("SP1: empty computer succeeded")
	}
	if _, err := reader.ReadObjectSnapshotProjected(ctx, "o", "c", nil); err == nil {
		t.Fatal("SP1: empty kinds succeeded")
	}

	for _, backend := range []*ScopedBackend{NewScopedBackend(reader), NewScopedBackend(NewMemoryStore())} {
		if _, err := backend.LoadScopeProjected(ctx, "o", "c", nil); err == nil {
			t.Fatal("empty projected kinds widened to all objects")
		}
	}

	// Custody check: a private package-owned kind must refuse another desk,
	// kernel, and undeclared reader, while admitting the owning desk and owner.
	const pkg = "projcustody"
	k := pkgKind(pkg, "secret")
	if err := RegisterPackageKind(pkg, k); err != nil {
		t.Fatalf("RegisterPackageKind: %v", err)
	}
	if _, err := reader.ReadObjectSnapshotProjected(WithReader(ctx, Writer("desk:"+pkg)), "o", "c", []ObjectKind{k.Kind}); err != nil {
		t.Fatalf("SP1: owning desk refused: %v", err)
	}
	if _, err := reader.ReadObjectSnapshotProjected(WithReader(ctx, WriterOwner), "o", "c", []ObjectKind{k.Kind}); err != nil {
		t.Fatalf("SP1: owner refused: %v", err)
	}
	for label, rctx := range map[string]context.Context{
		"other_desk": WithReader(ctx, WriterManagement),
		"kernel":     WithReader(ctx, WriterKernel),
		"undeclared": ctx,
	} {
		if _, err := reader.ReadObjectSnapshotProjected(rctx, "o", "c", []ObjectKind{k.Kind}); !errors.Is(err, ErrWrongReader) && !errors.Is(err, ErrUndeclaredReader) {
			t.Fatalf("SP1: %s got err=%v, want custody refusal", label, err)
		}
	}
}

func TestReadObjectSnapshotProjectedNoAnalyzePlans(t *testing.T) {
	ctx := context.Background()
	writeDB, readDB := openTestDBs(t)
	writer := NewSQLStore(writeDB)
	if err := writer.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	const (
		owner = "owner-proj-plan"
		comp  = "comp-proj-plan"
	)
	baseTime := time.Date(2026, 12, 30, 5, 22, 0, 0, time.UTC)
	objs := make([]Object, 0, 2400)
	for i := 0; i < 2400; i++ {
		k := testUnfilteredWMKinds[i%len(testUnfilteredWMKinds)]
		if i%5 >= 3 {
			k = "choir.event"
		}
		id, err := BuildCanonicalID(k, owner, StableSuffixFromKey(fmt.Sprintf("proj-plan:%d", i)))
		if err != nil {
			t.Fatal(err)
		}
		body := []byte(fmt.Sprintf(`{"i":%d}`, i))
		objs = append(objs, Object{
			CanonicalID: id, ObjectKind: k, OwnerID: owner, ComputerID: comp,
			VersionID: "v1", ContentHash: SHA256(body), Body: body,
			Metadata: json.RawMessage(`{}`), CreatedAt: baseTime, UpdatedAt: baseTime,
		})
	}
	if err := writer.PutBatch(WithWriter(ctx, WriterKernel), Batch{Objects: objs}); err != nil {
		t.Fatalf("PutBatch: %v", err)
	}
	var statCount int
	if err := readDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE name = 'sqlite_stat1'`).Scan(&statCount); err != nil {
		t.Fatal(err)
	}
	if statCount != 0 {
		t.Fatalf("SP2: expected no ANALYZE (sqlite_stat1=0), got %d", statCount)
	}

	// Step 1 covering-index plan.
	p1 := dbxplan.HeaderOnly(t, readDB, "idx_og_objects_kind_owner_computer", snapshotKindObjIDsSQL, string(testUnfilteredWMKinds[0]), owner, comp)
	if !strings.Contains(p1, "COVERING INDEX idx_og_objects_kind_owner_computer") || strings.Contains(p1, "TEMP B-TREE") {
		t.Fatalf("SP2: Step 1 no-ANALYZE plan failed:\n%s", p1)
	}
	// Step 2 actual 256-placeholder projected LEFT JOIN plan.
	ids := make([]any, 0, snapshotFetchBatch)
	rows, err := readDB.QueryContext(ctx, `SELECT obj_id FROM og_objects ORDER BY obj_id LIMIT ?`, snapshotFetchBatch)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) != snapshotFetchBatch {
		t.Fatalf("got %d ids, want %d", len(ids), snapshotFetchBatch)
	}
	p2 := dbxplan.Plan(t, readDB, snapshotProjectedByIDSQL(len(ids)), ids...)
	if !strings.Contains(p2, "SEARCH h USING INTEGER PRIMARY KEY (rowid=?)") ||
		!strings.Contains(p2, "SEARCH b USING INTEGER PRIMARY KEY (rowid=?)") ||
		strings.Contains(p2, "TEMP B-TREE") {
		t.Fatalf("SP2: Step 2 256-ID no-ANALYZE plan failed:\n%s", p2)
	}
}

func TestReadObjectSnapshotProjectedMultiBatchParityAndFallback(t *testing.T) {
	ctx := context.Background()
	writeDB, readDB := openTestDBs(t)
	writer := NewSQLStore(writeDB)
	if err := writer.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	reader := NewSQLStore(readDB)
	reader.ShareDerivedKeys(writer)

	const (
		owner = "owner-proj-mb"
		comp  = "comp-proj-mb"
		total = 700 // > 2 * 256 batches
	)
	baseTime := time.Date(2026, 12, 30, 5, 23, 0, 0, time.UTC)
	objs := make([]Object, 0, total+120)
	var nullIDs, emptyIDs []string
	for i := 0; i < total; i++ {
		k := testUnfilteredWMKinds[i%len(testUnfilteredWMKinds)]
		id, err := BuildCanonicalID(k, owner, StableSuffixFromKey(fmt.Sprintf("proj-mb:%04d", i)))
		if err != nil {
			t.Fatal(err)
		}
		body := []byte(fmt.Sprintf(`{"i":%d}`, i))
		if i == 11 || i == 310 {
			body = nil
			nullIDs = append(nullIDs, id)
		} else if i == 12 || i == 311 {
			body = []byte{}
			emptyIDs = append(emptyIDs, id)
		}
		objs = append(objs, Object{
			CanonicalID: id, ObjectKind: k, OwnerID: owner, ComputerID: comp,
			VersionID: "v1", ContentHash: SHA256(body), Body: body,
			Metadata:  json.RawMessage(fmt.Sprintf(`{"i":%d}`, i)),
			CreatedAt: baseTime, UpdatedAt: baseTime, Tombstone: i%19 == 0,
		})
	}
	// Interleaved noise kind, other owner, other computer.
	for i := 0; i < 120; i++ {
		k := ObjectKind("choir.event")
		o, c := owner, comp
		if i%3 == 1 {
			k, o = testUnfilteredWMKinds[0], "other-owner"
		} else if i%3 == 2 {
			k, c = testUnfilteredWMKinds[1], "other-comp"
		}
		id, err := BuildCanonicalID(k, o, StableSuffixFromKey(fmt.Sprintf("proj-noise:%04d", i)))
		if err != nil {
			t.Fatal(err)
		}
		objs = append(objs, Object{
			CanonicalID: id, ObjectKind: k, OwnerID: o, ComputerID: c,
			VersionID: "v1", ContentHash: "h", Body: []byte(`{"n":1}`),
			Metadata: json.RawMessage(`{}`), CreatedAt: baseTime, UpdatedAt: baseTime,
		})
	}
	if err := writer.PutBatch(WithWriter(ctx, WriterKernel), Batch{Objects: objs}); err != nil {
		t.Fatalf("PutBatch: %v", err)
	}
	for _, id := range nullIDs {
		if _, err := writeDB.ExecContext(ctx, `UPDATE og_bodies SET body = NULL WHERE obj_id = (SELECT obj_id FROM og_objects WHERE canonical_id = ?)`, id); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range emptyIDs {
		if _, err := writeDB.ExecContext(ctx, `UPDATE og_bodies SET body = X'' WHERE obj_id = (SELECT obj_id FROM og_objects WHERE canonical_id = ?)`, id); err != nil {
			t.Fatal(err)
		}
	}

	// Duplicate and unsorted kinds must deduplicate and still match LoadScope exactly.
	dupKinds := append([]ObjectKind{testUnfilteredWMKinds[5], testUnfilteredWMKinds[0]}, testUnfilteredWMKinds...)
	readCtx := WithReader(ctx, WriterKernel)
	backend := NewScopedBackendReadWrite(reader, writer)

	wantObjs, err := backend.LoadScope(readCtx, owner, comp, dupKinds)
	if err != nil {
		t.Fatalf("LoadScope: %v", err)
	}
	beforeCalls := ReadObjectSnapshotFilteredCalls()
	gotProj, err := backend.LoadScopeProjected(readCtx, owner, comp, dupKinds)
	if err != nil {
		t.Fatalf("LoadScopeProjected: %v", err)
	}
	if ReadObjectSnapshotFilteredCalls() != beforeCalls+1 {
		t.Fatalf("SP3: ReadObjectSnapshotFilteredCalls did not increment")
	}
	if len(gotProj) != len(wantObjs) {
		t.Fatalf("SP3: len = %d, want %d", len(gotProj), len(wantObjs))
	}
	for i := range wantObjs {
		g, w := gotProj[i], wantObjs[i]
		if g.CanonicalID != w.CanonicalID || g.ObjectKind != w.ObjectKind || g.ContentHash != w.ContentHash || !bytes.Equal(g.Body, w.Body) {
			t.Fatalf("SP3 mismatch at %d: got=%+v want={%s %s %s %d}", i, g, w.CanonicalID, w.ObjectKind, w.ContentHash, len(w.Body))
		}
		if i > 0 && gotProj[i-1].CanonicalID >= g.CanonicalID {
			t.Fatalf("SP3: non-canonical order at %d: %s >= %s", i, gotProj[i-1].CanonicalID, g.CanonicalID)
		}
	}

	// SP7: Fallback on FilteredSnapshotStore-only wrapper (does NOT implement ProjectedSnapshotStore).
	wrap := &filteredOnlyWrapper{Store: reader, fs: reader}
	wrapProj, err := NewScopedBackend(wrap).LoadScopeProjected(readCtx, owner, comp, dupKinds)
	if err != nil {
		t.Fatalf("SP7 fallback filtered-only: %v", err)
	}
	if wrap.calls.Load() != 1 || len(wrapProj) != len(wantObjs) {
		t.Fatalf("SP7 filtered-only fallback calls=%d len=%d want=1/%d", wrap.calls.Load(), len(wrapProj), len(wantObjs))
	}

	// SP7: Fallback on MemoryStore.
	mem := NewMemoryStore()
	for _, o := range objs {
		if err := mem.PutObject(WithWriter(ctx, WriterKernel), o); err != nil {
			t.Fatal(err)
		}
	}
	memProj, err := NewScopedBackend(mem).LoadScopeProjected(readCtx, owner, comp, dupKinds)
	if err != nil {
		t.Fatalf("SP7 MemoryStore fallback: %v", err)
	}
	if len(memProj) != len(wantObjs) {
		t.Fatalf("SP7 MemoryStore len=%d want=%d", len(memProj), len(wantObjs))
	}
}

func TestReadObjectSnapshotProjectedTxClosedBeforeSortAndIsolation(t *testing.T) {
	ctx := context.Background()
	writeDB, readDB := openTestDBs(t)
	writer := NewSQLStore(writeDB)
	if err := writer.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	reader := NewSQLStore(readDB)
	reader.ShareDerivedKeys(writer)

	const (
		owner = "owner-proj-tx"
		comp  = "comp-proj-tx"
	)
	baseTime := time.Date(2026, 12, 30, 5, 24, 0, 0, time.UTC)
	var seed []Object
	for i := 0; i < 320; i++ {
		k := testUnfilteredWMKinds[i%len(testUnfilteredWMKinds)]
		id, _ := BuildCanonicalID(k, owner, StableSuffixFromKey(fmt.Sprintf("tx-seed:%04d", i)))
		body := []byte(fmt.Sprintf(`{"v":"orig-%d"}`, i))
		seed = append(seed, Object{
			CanonicalID: id, ObjectKind: k, OwnerID: owner, ComputerID: comp,
			VersionID: "v1", ContentHash: SHA256(body), Body: body,
			Metadata: json.RawMessage(`{}`), CreatedAt: baseTime, UpdatedAt: baseTime,
		})
	}
	if err := writer.PutBatch(WithWriter(ctx, WriterKernel), Batch{Objects: seed}); err != nil {
		t.Fatal(err)
	}
	if _, err := writeDB.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}

	var (
		busyDuringFetch int
		busyBeforeSort  int
		beforeSnapCount atomic.Int32
	)
	reader.SetBeforeSnapshot(func(context.Context) {
		beforeSnapCount.Add(1)
	})
	reader.snapshotAfterIDsHook = func() {
		// Mutate writeDB while reader tx is open: must NOT leak into in-flight
		// projected read, AND WAL TRUNCATE checkpoint MUST see busy=1 because
		// the reader tx is holding a WAL snapshot!
		newID, _ := BuildCanonicalID(testUnfilteredWMKinds[0], owner, "late-insert")
		late := Object{
			CanonicalID: newID, ObjectKind: testUnfilteredWMKinds[0], OwnerID: owner, ComputerID: comp,
			VersionID: "v1", ContentHash: "h-late", Body: []byte(`{"v":"late"}`),
			Metadata: json.RawMessage(`{}`), CreatedAt: baseTime, UpdatedAt: baseTime,
		}
		if err := writer.PutObject(WithWriter(ctx, WriterKernel), late); err != nil {
			t.Errorf("late PutObject: %v", err)
		}
		updated := seed[0]
		updated.Body = []byte(`{"v":"mutated"}`)
		if err := writer.PutObject(WithWriter(ctx, WriterKernel), updated); err != nil {
			t.Errorf("late update: %v", err)
		}
		if _, err := writeDB.ExecContext(ctx, `DELETE FROM og_objects WHERE canonical_id = ?`, seed[1].CanonicalID); err != nil {
			t.Errorf("late delete: %v", err)
		}
		var logF, chkF int
		if err := writeDB.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busyDuringFetch, &logF, &chkF); err != nil {
			t.Errorf("wal_checkpoint during fetch: %v", err)
		}
	}
	reader.snapshotBeforeSortHook = func() {
		// By snapshotBeforeSortHook, the ReadOnly tx MUST already be closed,
		// so PRAGMA wal_checkpoint(TRUNCATE) MUST succeed with busy=0!
		var logF, chkF int
		if err := writeDB.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busyBeforeSort, &logF, &chkF); err != nil {
			t.Errorf("wal_checkpoint before sort: %v", err)
		}
	}

	got, err := reader.ReadObjectSnapshotProjected(WithReader(ctx, WriterKernel), owner, comp, testUnfilteredWMKinds)
	if err != nil {
		t.Fatalf("SP4: ReadObjectSnapshotProjected failed: %v", err)
	}
	if beforeSnapCount.Load() != 1 {
		t.Fatalf("SP5: beforeSnapshot calls=%d, want 1", beforeSnapCount.Load())
	}
	if busyDuringFetch == 0 {
		t.Fatalf("SP4 sanity: expected WAL checkpoint busy=1 while ReadOnly tx is open, got 0")
	}
	if busyBeforeSort != 0 {
		t.Fatalf("SP4: expected ReadOnly tx closed BEFORE canonical sort (WAL checkpoint busy=0), got busy=%d", busyBeforeSort)
	}
	if len(got) != len(seed) {
		t.Fatalf("SP4 isolation: len=%d, want %d (concurrent insert/delete leaked)", len(got), len(seed))
	}
	for _, r := range got {
		if r.CanonicalID == seed[0].CanonicalID && string(r.Body) != `{"v":"orig-0"}` {
			t.Fatalf("SP4 isolation: concurrent update leaked into snapshot: %s", string(r.Body))
		}
	}
}

func TestReadObjectSnapshotProjectedFailureTimingsRedactionAndCancel(t *testing.T) {
	const (
		secretOwner = "owner-proj-secret-999"
		secretComp  = "comp-proj-secret-888"
		secretBody  = "body-proj-secret-555"
	)
	baseTime := time.Date(2026, 12, 30, 5, 25, 0, 0, time.UTC)

	seedStore := func(t *testing.T, n int, tombstoneIdx int) (*SQLStore, *SQLStore, []Object) {
		t.Helper()
		ctx := context.Background()
		writeDB, readDB := openTestDBs(t)
		writer := NewSQLStore(writeDB)
		if err := writer.EnsureSchema(ctx); err != nil {
			t.Fatal(err)
		}
		reader := NewSQLStore(readDB)
		reader.ShareDerivedKeys(writer)
		objs := make([]Object, 0, n)
		for i := 0; i < n; i++ {
			k := testUnfilteredWMKinds[i%len(testUnfilteredWMKinds)]
			id, _ := BuildCanonicalID(k, secretOwner, StableSuffixFromKey(fmt.Sprintf("ft:%04d", i)))
			body := []byte(fmt.Sprintf(`{"s":%q,"i":%d}`, secretBody, i))
			objs = append(objs, Object{
				CanonicalID: id, ObjectKind: k, OwnerID: secretOwner, ComputerID: secretComp,
				VersionID: "v1", ContentHash: SHA256(body), Body: body,
				Metadata:  json.RawMessage(`{"secret":"meta-proj-secret-777"}`),
				CreatedAt: baseTime, UpdatedAt: baseTime, Tombstone: i == tombstoneIdx,
			})
		}
		if err := writer.PutBatch(WithWriter(ctx, WriterKernel), Batch{Objects: objs}); err != nil {
			t.Fatal(err)
		}
		return writer, reader, objs
	}

	// SP6a: Batch-2 ErrMissingBody on live row AND on tombstoned row + redaction.
	for _, tomb := range []bool{false, true} {
		name := "SP6a_MissingBodyLive"
		if tomb {
			name = "SP6a_MissingBodyTombstoned"
		}
		t.Run(name, func(t *testing.T) {
			tombIdx := -1
			if tomb {
				tombIdx = 300
			}
			writer, reader, objs := seedStore(t, 600, tombIdx)
			mu, got := captureSnapshotFailures(reader)
			victim := objs[300].CanonicalID
			if _, err := writer.db.ExecContext(context.Background(), `DELETE FROM og_bodies WHERE obj_id = (SELECT obj_id FROM og_objects WHERE canonical_id = ?)`, victim); err != nil {
				t.Fatal(err)
			}
			_, err := reader.ReadObjectSnapshotProjected(WithReader(context.Background(), WriterKernel), secretOwner, secretComp, testUnfilteredWMKinds)
			if !errors.Is(err, ErrMissingBody) || !strings.Contains(err.Error(), victim) {
				t.Fatalf("err = %v, want ErrMissingBody naming %s", err, victim)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(*got) != 1 {
				t.Fatalf("failure records = %d, want 1", len(*got))
			}
			rec := (*got)[0]
			if rec.Phase != "body_fetch" || rec.ErrKind != "missing_body" || rec.IDsSelected != 600 || rec.BodyBatches != 2 || rec.CanonSort != 0 {
				t.Fatalf("unexpected failure timing: %+v", rec)
			}
			if rec.HeadersScanned != 301 || rec.HeadersKept != 300 || rec.BodiesFetched != 300 ||
				!strings.Contains(rec.LogLine(), "ReadObjectSnapshotProjected failed") {
				t.Errorf("projected row accounting: %s", rec.LogLine())
			}
			if tomb && rec.HeadersTombstone != 1 {
				t.Fatalf("expected HeadersTombstone=1 for tombstoned victim, got %+v", rec)
			}
			assertNoSensitiveOrSQL(t, rec.LogLine(), secretOwner, secretComp, secretBody, "meta-proj-secret-777", victim)
		})
	}

	// SP6b: Deterministic snapshot_gap cancel (via beforeSnapshot) and header_query error (no SQL leak).
	t.Run("SP6b_SnapshotGapCancelAndHeaderQueryError", func(t *testing.T) {
		_, reader, _ := seedStore(t, 10, -1)
		mu, got := captureSnapshotFailures(reader)
		cctx, cancel := context.WithCancel(WithReader(context.Background(), WriterKernel))
		reader.SetBeforeSnapshot(func(context.Context) { cancel() })
		if _, err := reader.ReadObjectSnapshotProjected(cctx, secretOwner, secretComp, testUnfilteredWMKinds); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want Canceled", err)
		}
		mu.Lock()
		if len(*got) != 1 || (*got)[0].Phase != "snapshot_gap" || (*got)[0].ErrKind != "canceled" {
			t.Fatalf("unexpected snapshot_gap timing: %+v", *got)
		}
		mu.Unlock()

		// Header query error (dropped table) must attribute phase=header_query without leaking SQL.
		w2, r2, _ := seedStore(t, 5, -1)
		mu2, got2 := captureSnapshotFailures(r2)
		if _, err := w2.db.ExecContext(context.Background(), `DROP TABLE og_objects`); err != nil {
			t.Fatal(err)
		}
		if _, err := r2.ReadObjectSnapshotProjected(WithReader(context.Background(), WriterKernel), secretOwner, secretComp, testUnfilteredWMKinds); err == nil {
			t.Fatal("expected header_query error on dropped og_objects")
		}
		mu2.Lock()
		defer mu2.Unlock()
		if len(*got2) != 1 || (*got2)[0].Phase != "header_query" {
			t.Fatalf("unexpected header_query timing: %+v", *got2)
		}
		assertNoSensitiveOrSQL(t, (*got2)[0].LogLine(), secretOwner, secretComp, "no such table")
	})

	// SP6c: Post-ID cancel -> phase=body_fetch.
	t.Run("SP6c_PostIDCancel", func(t *testing.T) {
		_, reader, _ := seedStore(t, 300, -1)
		mu, got := captureSnapshotFailures(reader)
		cctx, cancel := context.WithCancel(WithReader(context.Background(), WriterKernel))
		reader.snapshotAfterIDsHook = cancel
		if _, err := reader.ReadObjectSnapshotProjected(cctx, secretOwner, secretComp, testUnfilteredWMKinds); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want Canceled", err)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(*got) != 1 || (*got)[0].Phase != "body_fetch" || (*got)[0].IDsSelected != 300 || (*got)[0].BodiesFetched != 0 {
			t.Fatalf("unexpected timing: %+v", *got)
		}
	})

	// SP6d: Pre-sort and post-sort cancel -> phase=canon_sort (after tx commit!).
	for _, afterSort := range []bool{false, true} {
		name := "SP6d_PreSortCancel"
		if afterSort {
			name = "SP6d_PostSortCancel"
		}
		t.Run(name, func(t *testing.T) {
			_, reader, _ := seedStore(t, 300, -1)
			mu, got := captureSnapshotFailures(reader)
			cctx, cancel := context.WithCancel(WithReader(context.Background(), WriterKernel))
			if afterSort {
				reader.snapshotAfterSortHook = cancel
			} else {
				reader.snapshotBeforeSortHook = cancel
			}
			if _, err := reader.ReadObjectSnapshotProjected(cctx, secretOwner, secretComp, testUnfilteredWMKinds); !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want Canceled", err)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(*got) != 1 || (*got)[0].Phase != "canon_sort" || (*got)[0].IDsSelected != 300 || (*got)[0].BodiesFetched != 300 {
				t.Fatalf("unexpected timing: %+v", *got)
			}
		})
	}

	// SP5: Slot wait timeout -> phase=slot.
	t.Run("SP5_SlotWaitTimeout", func(t *testing.T) {
		_, reader, _ := seedStore(t, 5, -1)
		mu, got := captureSnapshotFailures(reader)
		rel, err := reader.acquireSnapshotSlot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer rel()
		tctx, cancel := context.WithTimeout(WithReader(context.Background(), WriterKernel), 15*time.Millisecond)
		defer cancel()
		if _, err := reader.ReadObjectSnapshotProjected(tctx, secretOwner, secretComp, testUnfilteredWMKinds); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want DeadlineExceeded", err)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(*got) != 1 || (*got)[0].Phase != "slot" || (*got)[0].ErrKind != "deadline_exceeded" {
			t.Fatalf("unexpected timing: %+v", *got)
		}
	})
}
