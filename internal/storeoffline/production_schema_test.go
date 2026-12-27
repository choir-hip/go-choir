package storeoffline

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
)

// TestRealProductionSchemaReading builds a store with the real internal/store
// and objectgraph DDL (not a hand-copied fixture), seeds rows through the
// production tables, seals it, and runs the complete offline reading. This
// catches drift between the offline reader's column assumptions and the actual
// guest schema.
func TestRealProductionSchemaReading(t *testing.T) {
	_ = objectgraph.SetModeForTest(objectgraph.WriterGateObserve)
	dir := t.TempDir()
	path := filepath.Join(dir, "state.db")
	s, err := store.OpenFresh(path)
	if err != nil {
		t.Fatalf("open fresh production store: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close production store: %v", err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(path + suffix)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	now := "2026-12-27T12:00:00Z"
	if _, err := db.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	head := strings.Repeat("a", 64)
	if _, err := db.Exec(`INSERT INTO computer_event_projection_heads
		(computer_id, sequence, canonical_event_head, desired_event_head, effective_event_head, pending_transition_ref,
		 desired_state_commitment, effective_state_commitment, reducer_version, credential_revocation_epoch, updated_at)
		VALUES (?,?,?,?,?,NULL,?,?,?,?,?)`,
		"computer-prod-1", 17, head, head, head, head, head, 7, 129, now); err != nil {
		db.Close()
		t.Fatal(err)
	}
	// Production og_objects columns include generated derived columns; the
	// base columns suffice for insertion.
	if _, err := db.Exec(`INSERT INTO og_objects
		(canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, metadata, created_at, updated_at, tombstone, superseded_by)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		"obj:choir.run:o:1", "choir.run", "owner-1", "computer-prod-1", "v1", "h1", `{"run_id":"run-prod"}`, now, now, 0, ""); err != nil {
		db.Close()
		t.Fatal(err)
	}
	var objID int64
	if err := db.QueryRow(`SELECT obj_id FROM og_objects WHERE canonical_id=?`, "obj:choir.run:o:1").Scan(&objID); err != nil {
		db.Close()
		t.Fatal(err)
	}
	body := strings.Repeat("P", 9000) + secretMarker
	if _, err := db.Exec(`INSERT INTO og_bodies(obj_id, body) VALUES (?,?)`, objID, []byte(body)); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO choir_events
		(tape_seq, op_index, canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, metadata, created_at, updated_at, tombstone, superseded_by, run_id, seq, stream_seq, trajectory_id, event_kind, event_phase)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,0,'',?,?,?,?,?,?)`,
		17, 0, "obj:choir.event:o:2", "choir.event", "owner-1", "computer-prod-1", "v1", "h2", `{"run_id":"run-prod","seq":1,"stream_seq":1,"kind":"loop.started"}`, now, now, "run-prod", 1, 1, "traj-1", "loop.started", "execution"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	var evID int64
	if err := db.QueryRow(`SELECT ev_id FROM choir_events WHERE canonical_id=?`, "obj:choir.event:o:2").Scan(&evID); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO choir_event_bodies(ev_id, body) VALUES (?,?)`, evID, []byte(`{"event_id":"ev-prod-1","seq":1,"kind":"loop.started"}`)); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO run_memory_entries
		(entry_id, loop_id, owner_id, agent_id, seq, kind, role, message_json, created_at)
		VALUES (?,?,?,?,?,?,?,?,?)`,
		"entry-prod-1", "run-prod", "owner-1", "agent-1", 1, "message", "user", `{"content":"`+secretMarker+`"}`, now); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		_ = os.Remove(path + suffix)
	}
	before := fileHash(t, path)
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	rep, err := Run(context.Background(), Options{
		Path: path, SnapshotID: "prod-schema-1", ExpectedContentSHA256: before,
		ExpectedHeadSequence: 17, ExpectedHead: head, ExpectedComputerID: "computer-prod-1",
	})
	if err != nil {
		t.Fatalf("offline reading of production schema: %v", err)
	}
	if !rep.Physical.Reconciliation.Exact {
		t.Fatalf("reconciliation not exact: %+v", rep.Physical.Reconciliation)
	}
	if !rep.Logical.Coverage.Complete || !rep.Logical.Coverage.ObjectsPaired || !rep.Logical.Coverage.EventsPaired || !rep.Logical.Coverage.RunMemoryTable {
		t.Fatalf("logical coverage: %+v", rep.Logical.Coverage)
	}
	if rep.Logical.Objects == nil || rep.Logical.Objects.Total.Objects != 1 {
		t.Fatalf("objects = %+v", rep.Logical.Objects)
	}
	if rep.Logical.Events == nil || rep.Logical.Events.Total.Objects != 1 {
		t.Fatalf("events = %+v", rep.Logical.Events)
	}
	if rep.Logical.RunMemory == nil || len(rep.Logical.RunMemory.Cells) == 0 {
		t.Fatalf("run memory = %+v", rep.Logical.RunMemory)
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secretMarker) {
		t.Fatal("production report leaked content")
	}
	if got := fileHash(t, path); got != before {
		t.Fatal("production copy changed")
	}
	if _, err := DecodeAndValidateReport(raw); err != nil {
		t.Fatalf("production report invalid: %v", err)
	}
}
