package objectgraph

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// S2 failure-list tests (written before implementation):
//  1. ScopedBackend.LoadScope calls ReadObjectSnapshot (full-computer scan)
//     even when the underlying store implements FilteredSnapshotStore.
//  2. Non-WM objects in SQLStore (including kinds the reader cannot read,
//     such as another desk's or a package's kind) are scanned/loaded when
//     LoadScope requests only the 6 choir.wm_* kinds.
type filteredSnapshotSpy struct {
	*SQLStore
	fullCalls     int
	filteredCalls int
	filteredKinds []ObjectKind
}

func (s *filteredSnapshotSpy) ReadObjectSnapshot(ctx context.Context, ownerID, computerID string) ([]Object, error) {
	s.fullCalls++
	return s.SQLStore.ReadObjectSnapshot(ctx, ownerID, computerID)
}

func (s *filteredSnapshotSpy) ReadObjectSnapshotFiltered(ctx context.Context, ownerID, computerID string, kinds []ObjectKind, keep func(kind ObjectKind, metadata json.RawMessage) bool) ([]Object, error) {
	s.filteredCalls++
	s.filteredKinds = append([]ObjectKind(nil), kinds...)
	return s.SQLStore.ReadObjectSnapshotFiltered(ctx, ownerID, computerID, kinds, keep)
}

func TestScopedBackendLoadScopeUsesFilteredSnapshotStore(t *testing.T) {
	db := openTestDB(t)
	sqlStore := NewSQLStore(db)
	ctx := context.Background()
	if err := sqlStore.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	owner, computer := "owner-s2", "computer-s2"

	// Put a WM entity and a WM event in scope.
	wmKinds := []ObjectKind{
		"choir.wm_entity",
		"choir.wm_source",
		"choir.wm_event",
		"choir.wm_backing",
		"choir.wm_citation",
		"choir.wm_settlement",
	}
	wmObj := Object{
		CanonicalID: "obj:choir.wm_entity:owner-s2:ent1",
		ObjectKind:  "choir.wm_entity",
		OwnerID:     owner,
		ComputerID:  computer,
		ContentHash: "sha256:wm1",
		Body:        []byte(`{"id":"desk:management"}`),
		Metadata:    json.RawMessage(`{"wm_id":"desk:management"}`),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := sqlStore.PutObject(WithWriter(ctx, WriterKernel), wmObj); err != nil {
		t.Fatal(err)
	}

	// Put non-WM objects in the same (owner, computer) scope, including a
	// Texture-custodied document and a management world event.
	nonWM := []struct {
		writer Writer
		obj    Object
	}{
		{
			writer: WriterTexture,
			obj: Object{
				CanonicalID: "obj:choir.texture_document:owner-s2:doc1",
				ObjectKind:  "choir.texture_document",
				OwnerID:     owner,
				ComputerID:  computer,
				ContentHash: "sha256:doc1",
				Body:        []byte(`{"doc_id":"doc1","body":"huge non-wm document"}`),
				Metadata:    json.RawMessage(`{"doc_id":"doc1"}`),
				CreatedAt:   now,
				UpdatedAt:   now,
			},
		},
		{
			writer: WriterManagement,
			obj: Object{
				CanonicalID: "obj:choir.world_event:owner-s2:we1",
				ObjectKind:  "choir.world_event",
				OwnerID:     owner,
				ComputerID:  computer,
				ContentHash: "sha256:we1",
				Body:        []byte(`{"event_id":"we1"}`),
				Metadata:    json.RawMessage(`{"event_id":"we1"}`),
				CreatedAt:   now,
				UpdatedAt:   now,
			},
		},
	}
	for _, item := range nonWM {
		if err := sqlStore.PutObject(WithWriter(ctx, item.writer), item.obj); err != nil {
			t.Fatal(err)
		}
	}

	// Prove via spy that ScopedBackend routes through ReadObjectSnapshotFiltered
	// and NEVER invokes full-graph ReadObjectSnapshot.
	spy := &filteredSnapshotSpy{SQLStore: sqlStore}
	backend := NewScopedBackend(spy)

	// Compile-time check that *SQLStore satisfies FilteredSnapshotStore.
	var _ FilteredSnapshotStore = sqlStore

	// Use a desk reader (WriterResearch) that is NOT admitted to read
	// choir.texture_document or choir.world_event; if LoadScope scanned
	// non-WM objects or called ReadObjectSnapshot without kind filtering,
	// it would scan or hit non-WM rows.
	got, err := backend.LoadScope(WithReader(ctx, WriterResearch), owner, computer, wmKinds)
	if err != nil {
		t.Fatalf("LoadScope failed: %v", err)
	}
	if spy.fullCalls != 0 {
		t.Fatalf("LoadScope called ReadObjectSnapshot %d times, want 0 (must use ReadObjectSnapshotFiltered)", spy.fullCalls)
	}
	if spy.filteredCalls != 1 {
		t.Fatalf("LoadScope called ReadObjectSnapshotFiltered %d times, want 1", spy.filteredCalls)
	}
	if len(spy.filteredKinds) != len(wmKinds) {
		t.Fatalf("LoadScope passed %d kinds to ReadObjectSnapshotFiltered, want %d", len(spy.filteredKinds), len(wmKinds))
	}
	if len(got) != 1 || got[0].CanonicalID != wmObj.CanonicalID {
		t.Fatalf("LoadScope returned %+v, want only %s", got, wmObj.CanonicalID)
	}

	// Also prove directly on *SQLStore (without spy) that tombstoned WM rows
	// are excluded and non-WM rows are never loaded.
	tombWM := wmObj
	tombWM.CanonicalID = fmt.Sprintf("obj:choir.wm_entity:%s:ent-tomb", owner)
	tombWM.ContentHash = "sha256:wmtomb"
	tombWM.Tombstone = true
	if err := sqlStore.PutObject(WithWriter(ctx, WriterKernel), tombWM); err != nil {
		t.Fatal(err)
	}
	directGot, err := NewScopedBackend(sqlStore).LoadScope(WithReader(ctx, WriterResearch), owner, computer, wmKinds)
	if err != nil {
		t.Fatalf("direct SQLStore LoadScope failed: %v", err)
	}
	if len(directGot) != 1 || directGot[0].CanonicalID != wmObj.CanonicalID {
		t.Fatalf("direct SQLStore LoadScope returned %+v, want only live %s", directGot, wmObj.CanonicalID)
	}
}

type splitSpyRead struct {
	*SQLStore
	gets     atomic.Int32
	filtered atomic.Int32
}

func (s *splitSpyRead) GetObject(ctx context.Context, id string) (Object, error) {
	s.gets.Add(1)
	return s.SQLStore.GetObject(ctx, id)
}

func (s *splitSpyRead) ReadObjectSnapshotFiltered(ctx context.Context, ownerID, computerID string, kinds []ObjectKind, keep func(kind ObjectKind, metadata json.RawMessage) bool) ([]Object, error) {
	s.filtered.Add(1)
	return s.SQLStore.ReadObjectSnapshotFiltered(ctx, ownerID, computerID, kinds, keep)
}

type splitSpyWrite struct {
	*SQLStore
	conditional atomic.Int32
}

func (s *splitSpyWrite) PutBatchConditional(ctx context.Context, conditions []ObjectCondition, batch Batch) error {
	s.conditional.Add(1)
	return s.SQLStore.PutBatchConditional(ctx, conditions, batch)
}

// Failure list (written before the fix):
//  1. A ScopedBackend over separate read and write stores routes reads to
//     the write store (holding the one writer connection).
//  2. NewScopedBackend(store) stops behaving as read == write.
func TestScopedBackendReadWriteSplit(t *testing.T) {
	writeDB, readDB := openTestDBs(t)
	writeSQL := NewSQLStore(writeDB)
	ctx := context.Background()
	if err := writeSQL.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	readSQL := NewSQLStore(readDB)
	readSQL.ShareDerivedKeys(writeSQL)
	now := time.Now().UTC()
	owner, computer := "owner-split", "computer-split"
	obj := Object{
		CanonicalID: "obj:choir.wm_entity:owner-split:split-1",
		ObjectKind:  "choir.wm_entity",
		OwnerID:     owner, ComputerID: computer,
		ContentHash: "sha256:split1", Body: []byte(`{"id":"split-1"}`), Metadata: json.RawMessage(`{"wm_id":"split-1"}`),
		CreatedAt: now, UpdatedAt: now,
	}
	if err := writeSQL.PutObject(WithWriter(ctx, WriterKernel), obj); err != nil {
		t.Fatal(err)
	}
	readSpy := &splitSpyRead{SQLStore: readSQL}
	writeSpy := &splitSpyWrite{SQLStore: writeSQL}
	backend := NewScopedBackendReadWrite(readSpy, writeSpy)

	if _, err := backend.LoadObject(ctx, obj.CanonicalID); err != nil {
		t.Fatalf("LoadObject: %v", err)
	}
	if readSpy.gets.Load() != 1 {
		t.Fatalf("read GetObject calls = %d, want 1", readSpy.gets.Load())
	}
	if _, err := backend.LoadScope(ctx, owner, computer, []ObjectKind{"choir.wm_entity"}); err != nil {
		t.Fatalf("LoadScope: %v", err)
	}
	if readSpy.filtered.Load() != 1 {
		t.Fatalf("read ReadObjectSnapshotFiltered calls = %d, want 1", readSpy.filtered.Load())
	}
	next := obj
	next.CanonicalID = "obj:choir.wm_entity:owner-split:split-2"
	next.ContentHash = "sha256:split2"
	next.Body = []byte(`{"id":"split-2"}`)
	if err := backend.CommitConditional(ctx, nil, Batch{Objects: []Object{next}}); err != nil {
		t.Fatalf("CommitConditional: %v", err)
	}
	if writeSpy.conditional.Load() != 1 {
		t.Fatalf("write PutBatchConditional calls = %d, want 1", writeSpy.conditional.Load())
	}

	// Backward compatibility: NewScopedBackend(store) reads and writes the
	// same store.
	compat := NewScopedBackend(readSpy)
	if _, err := compat.LoadObject(ctx, obj.CanonicalID); err != nil {
		t.Fatalf("compat LoadObject: %v", err)
	}
	if readSpy.gets.Load() != 2 {
		t.Fatalf("compat GetObject calls on passed store = %d, want 2", readSpy.gets.Load())
	}
}

func TestMemoryStoreImplementsFilteredSnapshotStore(t *testing.T) {
	mem := NewMemoryStore()
	var _ FilteredSnapshotStore = mem

	ctx := context.Background()
	now := time.Now().UTC()
	owner, computer := "owner-mem", "comp-mem"
	objs := []Object{
		{
			CanonicalID: "obj:choir.wm_entity:owner-mem:e1",
			ObjectKind:  "choir.wm_entity",
			OwnerID:     owner,
			ComputerID:  computer,
			ContentHash: "sha256:e1",
			Metadata:    json.RawMessage(`{"keep":true}`),
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			CanonicalID: "obj:choir.wm_event:owner-mem:ev1",
			ObjectKind:  "choir.wm_event",
			OwnerID:     owner,
			ComputerID:  computer,
			ContentHash: "sha256:ev1",
			Metadata:    json.RawMessage(`{"keep":false}`),
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		{
			CanonicalID: "obj:choir.texture_document:owner-mem:doc1",
			ObjectKind:  "choir.texture_document",
			OwnerID:     owner,
			ComputerID:  computer,
			ContentHash: "sha256:doc1",
			Metadata:    json.RawMessage(`{"keep":true}`),
			CreatedAt:   now,
			UpdatedAt:   now,
		},
	}
	for _, o := range objs {
		if err := mem.PutObject(ctx, o); err != nil {
			t.Fatal(err)
		}
	}

	wmKinds := []ObjectKind{"choir.wm_entity", "choir.wm_event"}
	got, err := mem.ReadObjectSnapshotFiltered(ctx, owner, computer, wmKinds, func(_ ObjectKind, meta json.RawMessage) bool {
		return string(meta) == `{"keep":true}`
	})
	if err != nil {
		t.Fatalf("ReadObjectSnapshotFiltered: %v", err)
	}
	if len(got) != 1 || got[0].CanonicalID != "obj:choir.wm_entity:owner-mem:e1" {
		t.Fatalf("filtered snapshot = %+v, want only e1", got)
	}

	loaded, err := NewScopedBackend(mem).LoadScope(ctx, owner, computer, wmKinds)
	if err != nil {
		t.Fatalf("ScopedBackend.LoadScope on MemoryStore: %v", err)
	}
	if len(loaded) != 2 {
		t.Fatalf("LoadScope on MemoryStore = %d objects, want 2 WM objects", len(loaded))
	}
}

func TestLoadBeatRoutingUsesOwnerComputerKindIndex(t *testing.T) {
	db := openTestDB(t)
	sqlStore := NewSQLStore(db)
	ctx := context.Background()
	if err := sqlStore.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	owner, computer := "owner-paper", "comp-paper"
	checkPlan := func(stage string) {
		t.Helper()
		rows, err := db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+beatRoutingSQL, owner, computer, owner, computer)
		if err != nil {
			t.Fatalf("%s explain: %v", stage, err)
		}
		defer rows.Close()
		var details []string
		seeks := 0
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatalf("%s scan: %v", stage, err)
			}
			details = append(details, detail)
			if strings.Contains(detail, "SCAN h") || strings.Contains(detail, "TEMP B-TREE") {
				t.Fatalf("%s degraded to full header scan: %s\nfull plan:\n%s", stage, detail, strings.Join(details, "\n"))
			}
			if strings.Contains(detail, "SEARCH h USING INDEX idx_og_objects_owner_computer_kind") {
				seeks++
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("%s rows: %v", stage, err)
		}
		if seeks != 2 {
			t.Fatalf("%s expected 2 idx_og_objects_owner_computer_kind seeks, got %d\nfull plan:\n%s", stage, seeks, strings.Join(details, "\n"))
		}
	}
	checkPlan("empty")

	// Seed a skewed Paper-shaped DB and run ANALYZE to confirm SQLite still
	// seeks idx_og_objects_owner_computer_kind rather than scanning og_objects.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2000 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO og_objects(canonical_id,object_kind,owner_id,computer_id,content_hash,metadata,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
			fmt.Sprintf("obj:choir.event:%d", i), "choir.event", owner, computer, fmt.Sprintf("h%d", i), `{}`, now, now); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		if err := sqlStore.PutObject(WithWriter(ctx, WriterKernel), Object{
			CanonicalID: fmt.Sprintf("obj:choir.wm_entity:%d", i),
			ObjectKind:  "choir.wm_entity",
			OwnerID:     owner,
			ComputerID:  computer,
			ContentHash: fmt.Sprintf("he%d", i),
			Body:        []byte(`{"id":"desk:newsroom:beat:world"}`),
			Metadata:    json.RawMessage(`{"entity_kind":"desk"}`),
			CreatedAt:   time.Now().UTC(),
			UpdatedAt:   time.Now().UTC(),
		}); err != nil {
			t.Fatal(err)
		}
		if err := sqlStore.PutObject(WithWriter(ctx, WriterKernel), Object{
			CanonicalID: fmt.Sprintf("obj:choir.wm_event:%d", i),
			ObjectKind:  "choir.wm_event",
			OwnerID:     owner,
			ComputerID:  computer,
			ContentHash: fmt.Sprintf("hv%d", i),
			Body:        []byte(`{"stroke":"forecast"}`),
			Metadata:    json.RawMessage(`{"stroke":"forecast","author_entity_id":"desk:newsroom:beat:world"}`),
			CreatedAt:   time.Now().UTC(),
			UpdatedAt:   time.Now().UTC(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, "ANALYZE"); err != nil {
		t.Fatal(err)
	}
	checkPlan("analyzed")

	got, err := NewScopedBackend(sqlStore).LoadBeatRouting(WithReader(ctx, WriterKernel), " "+owner+" ", " "+computer+" ")
	if err != nil {
		t.Fatalf("LoadBeatRouting: %v", err)
	}
	if len(got) != 40 {
		t.Fatalf("LoadBeatRouting returned %d objects, want 40 (20 desks + 20 beat events)", len(got))
	}
}
