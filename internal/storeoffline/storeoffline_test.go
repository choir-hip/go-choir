package storeoffline

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/yusefmosiah/go-choir/internal/storecomposition"
	"github.com/yusefmosiah/go-choir/internal/storetables"
)

// Failure list, written before implementation:
//   - accepts a copy with a sidecar (-wal, -shm or -journal), or a symlink/dir;
//   - returns a partial report on cancellation, a missing/ambiguous head or a file size/header disagreement;
//   - reconciles pages by hiding overflow, freelist or unattributed pages;
//   - reports a kind's logical payload as its physical page allocation;
//   - copies row text, bodies, metadata or secrets into the report;
//   - changes the input file or creates a sidecar;
//   - invents growth from one reading or applies the live storetables 15s tree cap.

const secretMarker = "SECRET-CONTENT-MUST-NOT-APPEAR"

type fixture struct {
	path     string
	hash     string
	headSeq  uint64
	head     string
	computer string
}

func buildFixture(t *testing.T, autoVacuum bool) fixture {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "state.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	stmts := []string{
		`PRAGMA page_size=4096`,
		`PRAGMA journal_mode=DELETE`,
		`PRAGMA auto_vacuum=` + map[bool]string{true: "1", false: "0"}[autoVacuum],
		`CREATE TABLE computer_event_projection_heads (
			computer_id TEXT PRIMARY KEY, sequence INTEGER NOT NULL, canonical_event_head TEXT NOT NULL,
			desired_event_head TEXT NOT NULL, effective_event_head TEXT NOT NULL, pending_transition_ref TEXT NULL,
			desired_state_commitment TEXT NOT NULL, effective_state_commitment TEXT NOT NULL,
			reducer_version INTEGER NOT NULL, credential_revocation_epoch INTEGER NOT NULL, updated_at DATETIME NOT NULL)`,
		`CREATE TABLE og_objects (
			obj_id INTEGER PRIMARY KEY, canonical_id TEXT NOT NULL UNIQUE, object_kind TEXT NOT NULL,
			owner_id TEXT NOT NULL, computer_id TEXT NOT NULL DEFAULT '', version_id TEXT NOT NULL DEFAULT '',
			content_hash TEXT NOT NULL, metadata TEXT NOT NULL, created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL, tombstone INTEGER NOT NULL DEFAULT 0, superseded_by TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE og_bodies (obj_id INTEGER PRIMARY KEY, body BLOB)`,
		`CREATE INDEX idx_og_objects_kind ON og_objects(object_kind, obj_id)`,
		`CREATE TABLE choir_events (
			ev_id INTEGER PRIMARY KEY, tape_seq INTEGER NOT NULL, op_index INTEGER NOT NULL,
			canonical_id TEXT NOT NULL, object_kind TEXT NOT NULL, owner_id TEXT NOT NULL,
			computer_id TEXT NOT NULL DEFAULT '', version_id TEXT NOT NULL DEFAULT '', content_hash TEXT NOT NULL,
			metadata TEXT NOT NULL, created_at DATETIME NOT NULL, updated_at DATETIME NOT NULL,
			tombstone INTEGER NOT NULL DEFAULT 0, superseded_by TEXT NOT NULL DEFAULT '',
			run_id TEXT NOT NULL DEFAULT '', seq INTEGER NOT NULL DEFAULT 0, stream_seq INTEGER NOT NULL DEFAULT 0,
			trajectory_id TEXT NOT NULL DEFAULT '', event_kind TEXT NOT NULL DEFAULT '', event_phase TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE choir_event_bodies (ev_id INTEGER PRIMARY KEY, body BLOB NOT NULL)`,
		`CREATE INDEX idx_choir_events_kind_updated_phase ON choir_events(event_kind, updated_at, event_phase)`,
		`CREATE TABLE run_memory_entries (
			entry_id TEXT PRIMARY KEY, loop_id TEXT NOT NULL, owner_id TEXT NOT NULL DEFAULT '',
			agent_id TEXT NOT NULL DEFAULT '', parent_entry_id TEXT NOT NULL DEFAULT '', seq INTEGER NOT NULL,
			kind TEXT NOT NULL, role TEXT NOT NULL DEFAULT '', message_json TEXT NOT NULL DEFAULT '',
			summary TEXT NOT NULL DEFAULT '', first_kept_entry_id TEXT NOT NULL DEFAULT '',
			tokens_before INTEGER NOT NULL DEFAULT 0, reason TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '',
			details_json TEXT NOT NULL DEFAULT '{}', created_at DATETIME NOT NULL)`,
		`CREATE INDEX idx_run_memory_entries_kind ON run_memory_entries(owner_id, agent_id, kind, created_at)`,
		`CREATE TABLE og_key_index (canonical_id TEXT NOT NULL, key_name TEXT NOT NULL, PRIMARY KEY(canonical_id, key_name)) WITHOUT ROWID`,
		`CREATE TABLE "odd ""table" (a TEXT)`,
	}
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	now := "2026-12-27T12:00:00Z"
	old := "2026-12-01T12:00:00Z"
	if _, err := db.Exec(`INSERT INTO computer_event_projection_heads VALUES (?,?,?,?,?,NULL,?,?,?,?,?)`,
		"computer-test-1", 4242, strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64),
		"desired", "effective", 7, 129, now); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("B", 12000) + secretMarker // forces overflow pages
	small := strings.Repeat("x", 800)
	for i := 1; i <= 40; i++ {
		id := int64(i)
		kind := "choir.run"
		body := []byte(small)
		if i%3 == 0 {
			kind = "choir.texture_revision"
			body = []byte(big)
		}
		if i%7 == 0 {
			kind = "weird kind with spaces"
		}
		sup := ""
		tomb := 0
		if i == 39 {
			sup = "later"
		}
		if i == 40 {
			tomb = 1
		}
		if _, err := tx.Exec(`INSERT INTO og_objects(obj_id,canonical_id,object_kind,owner_id,computer_id,version_id,content_hash,metadata,created_at,updated_at,tombstone,superseded_by)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, id, fmt.Sprintf("obj:%s:o:%d", kind, i), kind, "owner-secret", "computer-test-1", "v1", "h"+string(rune('a'+i%20)), `{"note":"`+secretMarker+`"}`, old, now, tomb, sup); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO og_bodies(obj_id, body) VALUES (?,?)`, id, body); err != nil {
			t.Fatal(err)
		}
		if i%2 == 0 {
			evKind := "loop.progress"
			if i%4 == 0 {
				evKind = "texture.decision.recorded"
			}
			if _, err := tx.Exec(`INSERT INTO choir_events(ev_id,tape_seq,op_index,canonical_id,object_kind,owner_id,computer_id,content_hash,metadata,created_at,updated_at,event_kind)
				VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, id, i, 0, "ev:"+string(rune('a'+i%10)), "choir.event", "owner-secret", "computer-test-1", "eh", `{"secret":"`+secretMarker+`"}`, old, now, evKind); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(`INSERT INTO choir_event_bodies(ev_id, body) VALUES (?,?)`, id, []byte(`{"payload":"`+secretMarker+` `+strings.Repeat("E", 5000)+`"}`)); err != nil {
				t.Fatal(err)
			}
		}
		created := now
		if i%2 == 0 {
			created = old
		}
		if _, err := tx.Exec(`INSERT INTO run_memory_entries(entry_id,loop_id,owner_id,agent_id,seq,kind,role,message_json,created_at)
			VALUES (?,?,?,?,?,?,?,?,?)`, fmt.Sprintf("e%d", i), "run-1", "owner-secret", "agent-1", i, map[int]string{0: "message", 1: "compaction", 2: "cell_fate"}[i%3], "user", `{"content":"`+secretMarker+strings.Repeat("M", 600)+`"}`, created); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO og_key_index VALUES (?,?)`, fmt.Sprintf("k%d", i), "key"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(`INSERT INTO "odd ""table" VALUES (?)`, secretMarker); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`DELETE FROM og_bodies WHERE obj_id IN (1,2,4,5,7,8)`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`DELETE FROM og_objects WHERE obj_id IN (1,2,4,5,7,8)`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// Mark the snapshot read-only; the reading must still work and change nothing.
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	return fixture{path: path, hash: fileHash(t, path), headSeq: 4242, head: strings.Repeat("a", 64), computer: "computer-test-1"}
}

func fileHash(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func TestSealedCompleteReadingReconcilesAndSeparatesKindsFromPages(t *testing.T) {
	f := buildFixture(t, false)
	rep, err := Run(context.Background(), Options{Path: f.path, SnapshotID: "snap-1", ExpectedHeadSequence: f.headSeq, ExpectedHead: f.head, ExpectedComputerID: f.computer, Now: func() time.Time { return time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC) }})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.State != StateComplete || !rep.Bounds.Complete || !rep.Bounds.InputUnchanged || !rep.Bounds.SidecarsAbsent {
		t.Fatalf("bad report state: %+v %+v", rep.State, rep.Bounds)
	}
	if rep.Bounds.PerTreeCapMillis != 0 {
		t.Fatalf("offline reading must not have a per-tree cap: %+v", rep.Bounds)
	}
	if rep.Snapshot.ID != "snap-1" || rep.Snapshot.ComputerID != f.computer || rep.Snapshot.HeadSequence != f.headSeq || rep.Snapshot.CanonicalEventHead != f.head {
		t.Fatalf("snapshot = %+v", rep.Snapshot)
	}
	p := rep.Physical
	if !p.Reconciliation.Exact || p.Reconciliation.SumPages != p.PageCount || p.Reconciliation.SumBytes != p.FileBytes {
		t.Fatalf("reconciliation = %+v physical page_count=%d file=%d", p.Reconciliation, p.PageCount, p.FileBytes)
	}
	if p.FreelistPages == 0 {
		t.Fatalf("fixture should leave freelist pages after deletes")
	}
	if p.TableOverflowPages == 0 && p.IndexOverflowPages == 0 {
		t.Fatalf("fixture should have overflow pages from large bodies")
	}
	if p.CellOverheadBytes < 0 || p.OtherPages < 0 {
		t.Fatalf("headroom accounting negative: %+v", p)
	}
	if p.FreelistPages+p.OtherPages+p.TableBTreePages+p.IndexBTreePages+p.TableOverflowPages+p.IndexOverflowPages != p.PageCount {
		t.Fatalf("page categories do not sum: %+v", p)
	}
	// Every tree is complete and physical bytes are pages, not logical payload.
	for _, tr := range p.Trees {
		if !tr.Complete {
			t.Fatalf("incomplete tree in complete report: %+v", tr)
		}
	}
	if rep.Logical.Objects == nil || !rep.Logical.Objects.Complete || rep.Logical.Objects.Total.Objects != 34 {
		t.Fatalf("object logical total = %+v", rep.Logical.Objects)
	}
	var rev LogicalKind
	for _, k := range rep.Logical.Objects.Kinds {
		if k.Kind == "choir.texture_revision" {
			rev = k
		}
		if k.Kind == "weird kind with spaces" {
			t.Fatalf("hostile kind leaked raw: %+v", k)
		}
	}
	if rev.Objects == 0 || rev.BodyBytes <= rev.Objects*12000 || rev.LogicalPayloadBytes != rev.HeaderBytes+rev.BodyBytes {
		t.Fatalf("texture revision logical estimate = %+v", rev)
	}
	if rep.Logical.Events == nil || len(rep.Logical.Events.Kinds) == 0 {
		t.Fatalf("events breakdown missing: %+v", rep.Logical.Events)
	}
	var sawLoop bool
	for _, k := range rep.Logical.Events.Kinds {
		if k.Kind == "choir.event.loop.progress" {
			sawLoop = true
		}
	}
	if !sawLoop {
		t.Fatalf("event kinds were not split: %+v", rep.Logical.Events.Kinds)
	}
	if rep.Logical.RunMemory == nil || len(rep.Logical.RunMemory.ByKind) == 0 || len(rep.Logical.RunMemory.ByAge) == 0 {
		t.Fatalf("run memory breakdown missing: %+v", rep.Logical.RunMemory)
	}
	if p.TableBTreeBytes+p.IndexBTreeBytes == 0 {
		t.Fatalf("physical tree bytes missing")
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{secretMarker, "owner-secret", "12000"} {
		if strings.Contains(string(raw), forbidden) {
			// "12000" may legitimately appear in a size; check only secrets/content markers.
			if forbidden != "12000" {
				t.Fatalf("report leaked content %q", forbidden)
			}
		}
	}
	if strings.Contains(string(raw), "SECRET") {
		t.Fatalf("report leaked a secret marker")
	}
	if got := fileHash(t, f.path); got != f.hash {
		t.Fatalf("input file changed: %s -> %s", f.hash, got)
	}
	for _, s := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Stat(f.path + s); !os.IsNotExist(err) {
			t.Fatalf("sidecar %s appeared: %v", s, err)
		}
	}
}

func TestRefusesSidecarsAndNonRegularInputs(t *testing.T) {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		f := buildFixture(t, false)
		if err := os.WriteFile(f.path+suffix, []byte("sidecar"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Run(context.Background(), Options{Path: f.path, SnapshotID: "s"}); err == nil || !strings.Contains(err.Error(), suffix) {
			t.Fatalf("%s: got %v", suffix, err)
		}
		if got := fileHash(t, f.path); got != f.hash {
			t.Fatalf("%s: input changed", suffix)
		}
	}
	f := buildFixture(t, false)
	link := filepath.Join(t.TempDir(), "link.db")
	if err := os.Symlink(f.path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), Options{Path: link, SnapshotID: "s"}); err == nil {
		t.Fatal("accepted a symlink")
	}
	if _, err := Run(context.Background(), Options{Path: t.TempDir(), SnapshotID: "s"}); err == nil {
		t.Fatal("accepted a directory")
	}
	if _, err := Run(context.Background(), Options{Path: filepath.Join(t.TempDir(), "missing.db"), SnapshotID: "s"}); err == nil {
		t.Fatal("accepted a missing file")
	}
	if _, err := Run(context.Background(), Options{Path: f.path}); err == nil {
		t.Fatal("accepted an empty snapshot id")
	}
	if _, err := Run(context.Background(), Options{Path: f.path, SnapshotID: "s\nx"}); err == nil {
		t.Fatal("accepted a malformed snapshot id")
	}
}

func TestRefusesIncompleteInterruptedAndMismatchedReadings(t *testing.T) {
	f := buildFixture(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if rep, err := Run(ctx, Options{Path: f.path, SnapshotID: "s"}); err == nil || rep != nil {
		t.Fatalf("cancelled reading returned %+v, %v", rep, err)
	}
	got, err := Run(context.Background(), Options{Path: f.path, SnapshotID: "s", ExpectedHeadSequence: f.headSeq + 1})
	if err == nil || got != nil {
		t.Fatalf("head sequence mismatch accepted: %v", err)
	}
	if _, err := Run(context.Background(), Options{Path: f.path, SnapshotID: "s", ExpectedHead: "other"}); err == nil {
		t.Fatal("head mismatch accepted")
	}
	if _, err := Run(context.Background(), Options{Path: f.path, SnapshotID: "s", ExpectedComputerID: "other"}); err == nil {
		t.Fatal("computer mismatch accepted")
	}
	// Trailing bytes make the stat size disagree with SQLite page geometry.
	f2 := buildFixture(t, false)
	if err := os.Chmod(f2.path, 0o644); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(f2.path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("extra")); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if _, err := Run(context.Background(), Options{Path: f2.path, SnapshotID: "s"}); err == nil {
		t.Fatal("trailing bytes accepted")
	}
}

func TestRefusesMissingAmbiguousOrZeroHeads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE og_objects (obj_id INTEGER PRIMARY KEY, canonical_id TEXT, object_kind TEXT, owner_id TEXT, content_hash TEXT, metadata TEXT, created_at DATETIME, updated_at DATETIME, tombstone INTEGER DEFAULT 0, superseded_by TEXT DEFAULT '')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE og_bodies (obj_id INTEGER PRIMARY KEY, body BLOB)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE choir_events (ev_id INTEGER PRIMARY KEY, object_kind TEXT, tombstone INTEGER DEFAULT 0, superseded_by TEXT DEFAULT '', metadata TEXT, created_at DATETIME, updated_at DATETIME, content_hash TEXT, canonical_id TEXT, owner_id TEXT, event_kind TEXT DEFAULT '')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE choir_event_bodies (ev_id INTEGER PRIMARY KEY, body BLOB)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), Options{Path: path, SnapshotID: "s"}); err == nil {
		t.Fatal("missing projection head table accepted")
	}
	// Add an empty head table.
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE computer_event_projection_heads (computer_id TEXT PRIMARY KEY, sequence INTEGER NOT NULL, canonical_event_head TEXT NOT NULL, desired_event_head TEXT NOT NULL, effective_event_head TEXT NOT NULL, pending_transition_ref TEXT NULL, desired_state_commitment TEXT NOT NULL, effective_state_commitment TEXT NOT NULL, reducer_version INTEGER NOT NULL, credential_revocation_epoch INTEGER NOT NULL, updated_at DATETIME NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), Options{Path: path, SnapshotID: "s"}); err == nil {
		t.Fatal("zero head rows accepted")
	}
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	ins := `INSERT INTO computer_event_projection_heads VALUES (?,?,?,?,?,NULL,?,?,?,?,?)`
	if _, err := db.Exec(ins, "c1", 1, "h1", "d", "e", "d", "e", 1, 0, "2026-12-27"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ins, "c2", 2, "h2", "d", "e", "d", "e", 1, 0, "2026-12-27"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), Options{Path: path, SnapshotID: "s"}); err == nil {
		t.Fatal("two head rows accepted")
	}
}

func TestStoreTablesReadCompleteRefusesCancellation(t *testing.T) {
	f := buildFixture(t, false)
	db, err := sql.Open("sqlite", sealedDSN(f.path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, err := storetables.ReadComplete(ctx, db)
	if err == nil || r != nil {
		t.Fatalf("cancelled complete reading returned %+v, %v", r, err)
	}
}

func TestAutoVacuumReadingStillReconciles(t *testing.T) {
	f := buildFixture(t, true)
	rep, err := Run(context.Background(), Options{Path: f.path, SnapshotID: "av"})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Physical.Reconciliation.Exact {
		t.Fatalf("auto_vacuum file did not reconcile: %+v", rep.Physical)
	}
}

func TestSealedCopyWithWALHeaderAndNoSidecarReads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wal-header.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE computer_event_projection_heads (computer_id TEXT PRIMARY KEY, sequence INTEGER NOT NULL, canonical_event_head TEXT NOT NULL, desired_event_head TEXT NOT NULL, effective_event_head TEXT NOT NULL, pending_transition_ref TEXT NULL, desired_state_commitment TEXT NOT NULL, effective_state_commitment TEXT NOT NULL, reducer_version INTEGER NOT NULL, credential_revocation_epoch INTEGER NOT NULL, updated_at DATETIME NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO computer_event_projection_heads VALUES ('c',1,'h','d','e',NULL,'d','e',1,0,'2026-12-27')`); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE og_objects (obj_id INTEGER PRIMARY KEY, canonical_id TEXT, object_kind TEXT, owner_id TEXT, content_hash TEXT, metadata TEXT, created_at DATETIME, updated_at DATETIME, tombstone INTEGER DEFAULT 0, superseded_by TEXT DEFAULT '')`,
		`CREATE TABLE og_bodies (obj_id INTEGER PRIMARY KEY, body BLOB)`,
		`CREATE TABLE choir_events (ev_id INTEGER PRIMARY KEY, tape_seq INTEGER NOT NULL, op_index INTEGER NOT NULL, canonical_id TEXT, object_kind TEXT, owner_id TEXT, content_hash TEXT, metadata TEXT, created_at DATETIME, updated_at DATETIME, tombstone INTEGER DEFAULT 0, superseded_by TEXT DEFAULT '', run_id TEXT DEFAULT '', seq INTEGER DEFAULT 0, stream_seq INTEGER DEFAULT 0, trajectory_id TEXT DEFAULT '', event_kind TEXT DEFAULT '', event_phase TEXT DEFAULT '')`,
		`CREATE TABLE choir_event_bodies (ev_id INTEGER PRIMARY KEY, body BLOB)`,
		`CREATE TABLE run_memory_entries (entry_id TEXT PRIMARY KEY, loop_id TEXT, owner_id TEXT, agent_id TEXT, parent_entry_id TEXT, seq INTEGER, kind TEXT, role TEXT, message_json TEXT, summary TEXT, first_kept_entry_id TEXT, tokens_before INTEGER, reason TEXT, model TEXT, details_json TEXT, created_at DATETIME)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Stat(path + s); err == nil {
			t.Fatalf("closed fixture left %s", s)
		}
	}
	before := fileHash(t, path)
	rep, err := Run(context.Background(), Options{Path: path, SnapshotID: "wal-sealed"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.State != StateComplete || !rep.Physical.Reconciliation.Exact {
		t.Fatalf("report = %+v", rep)
	}
	if got := fileHash(t, path); got != before {
		t.Fatal("input changed")
	}
	for _, s := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Stat(path + s); err == nil {
			t.Fatalf("reading created %s", s)
		}
	}
}

func TestLogicalCoverageIsRefusedNotSilentlyOmitted(t *testing.T) {
	cases := []struct {
		name string
		stmt string
	}{
		{"missing required table", `DROP TABLE run_memory_entries`},
		{"unpaired header/body", `DROP TABLE choir_event_bodies`},
		{"missing required column", `ALTER TABLE og_objects DROP COLUMN superseded_by`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := buildFixture(t, false)
			if err := os.Chmod(f.path, 0o644); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", f.path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(tc.stmt); err != nil {
				db.Close()
				t.Fatalf("%s: %v", tc.stmt, err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			for _, s := range []string{"-wal", "-shm", "-journal"} {
				_ = os.Remove(f.path + s)
			}
			rep, err := Run(context.Background(), Options{Path: f.path, SnapshotID: "refuse"})
			if err == nil || rep != nil {
				t.Fatalf("accepted incomplete logical coverage: %+v %v", rep, err)
			}
			if !strings.Contains(err.Error(), "logical coverage refused") {
				t.Fatalf("error does not name logical coverage refusal: %v", err)
			}
		})
	}
}

func TestReportIsSchemaNamedHashBoundAndValidated(t *testing.T) {
	f := buildFixture(t, false)
	rep, err := Run(context.Background(), Options{Path: f.path, SnapshotID: "snap-hash", ExpectedContentSHA256: f.hash})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Schema != SchemaName || rep.SchemaVersion != SchemaVersion {
		t.Fatalf("schema = %q %d", rep.Schema, rep.SchemaVersion)
	}
	if rep.Snapshot.ContentSHA256 != f.hash || !validSHA256(rep.ReportSHA256) {
		t.Fatalf("hashes missing: %+v", rep.Snapshot)
	}
	if _, err := Run(context.Background(), Options{Path: f.path, SnapshotID: "snap-hash", ExpectedContentSHA256: strings.Repeat("0", 64)}); err == nil {
		t.Fatal("wrong expected content hash accepted")
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeAndValidateReport(raw)
	if err != nil {
		t.Fatalf("valid report rejected: %v", err)
	}
	if decoded.ReportSHA256 != rep.ReportSHA256 {
		t.Fatalf("digest changed")
	}
	// Tampering with input hash, report digest, schema, denominator or a table
	// must fail validation.
	for name, mutate := range map[string]func(*Report){
		"input hash":                  func(r *Report) { r.Snapshot.ContentSHA256 = strings.Repeat("1", 64) },
		"report hash":                 func(r *Report) { r.ReportSHA256 = strings.Repeat("2", 64) },
		"schema":                      func(r *Report) { r.Schema = "other.schema" },
		"version":                     func(r *Report) { r.SchemaVersion = 99 },
		"denominator shadow included": func(r *Report) { r.Logical.Denominator.IncludesShadowTables = true },
		"denominator bytes":           func(r *Report) { r.Logical.Denominator.NonShadowPayloadBytes++ },
		"coverage incomplete":         func(r *Report) { r.Logical.Coverage.Complete = false },
		"incomplete table":            func(r *Report) { r.Logical.Tables[0].Complete = false },
	} {
		t.Run(name, func(t *testing.T) {
			bad := *rep
			bad.Logical = rep.Logical
			bad.Logical.Tables = append([]storecomposition.TableStat(nil), rep.Logical.Tables...)
			mutate(&bad)
			if err := ValidateReport(&bad); err == nil {
				t.Fatalf("%s tamper accepted", name)
			}
		})
	}
	// Decode refuses unknown fields rather than ignoring them.
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["unexpected"] = true
	badRaw, _ := json.Marshal(doc)
	if _, err := DecodeAndValidateReport(badRaw); err == nil {
		t.Fatal("unknown report field accepted")
	}
}

func TestExplicitNonShadowDenominatorExcludesFTSShadowTables(t *testing.T) {
	f := buildFixture(t, false)
	if err := os.Chmod(f.path, 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", f.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE VIRTUAL TABLE fts_demo USING fts5(content)`); err != nil {
		db.Close()
		t.Fatalf("create fts5: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO fts_demo(content) VALUES (?)`, strings.Repeat(secretMarker, 20)); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE extra_non_shadow (id INTEGER PRIMARY KEY, value TEXT)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO extra_non_shadow(value) VALUES ('small')`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"-wal", "-shm", "-journal"} {
		_ = os.Remove(f.path + s)
	}
	rep, err := Run(context.Background(), Options{Path: f.path, SnapshotID: "fts"})
	if err != nil {
		t.Fatal(err)
	}
	d := rep.Logical.Denominator
	if d.Name != DenominatorName || d.IncludesShadowTables {
		t.Fatalf("denominator = %+v", d)
	}
	if len(d.ShadowTables) == 0 {
		t.Fatalf("expected FTS shadow tables in denominator, got %+v", d)
	}
	var sawFTSShadow bool
	for _, name := range d.ShadowTables {
		if strings.HasPrefix(name, "fts_demo_") {
			sawFTSShadow = true
		}
	}
	if !sawFTSShadow {
		t.Fatalf("FTS shadow tables not listed: %v", d.ShadowTables)
	}
	if containsString(d.NonShadowTables, "fts_demo_data") || !containsString(d.NonShadowTables, "extra_non_shadow") {
		t.Fatalf("non-shadow table classification wrong: %v", d.NonShadowTables)
	}
	if d.NonShadowPayloadBytes+d.ShadowPayloadBytes != d.AllTablesPayloadBytes || d.ShadowPayloadBytes <= 0 {
		t.Fatalf("denominator bytes inconsistent: %+v", d)
	}
	if err := ValidateReport(rep); err != nil {
		t.Fatalf("report invalid: %v", err)
	}
	raw, _ := json.Marshal(rep)
	if strings.Contains(string(raw), secretMarker) {
		t.Fatal("report leaked shadow table content")
	}
}

func TestRehashedPhysicalContradictions(t *testing.T) {
	f := buildFixture(t, false)
	rep, err := Run(context.Background(), Options{Path: f.path, SnapshotID: "geometry"})
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Report){
		"negative":  func(r *Report) { tr := &r.Physical.Trees[0]; tr.InternalPages += tr.LeafPages + 1; tr.LeafPages = -1 },
		"oversized": func(r *Report) { tr := &r.Physical.Trees[0]; tr.LeafPages += 1 << 62 },
		"overflow":  func(r *Report) { r.Physical.TableOverflowPages++ },
		"free":      func(r *Report) { r.Physical.FreelistBytes++ },
		"tree":      func(r *Report) { r.Physical.Trees[0].Complete = false },
		"file":      func(r *Report) { r.Snapshot.File.Bytes++ },
		"sum":       func(r *Report) { r.Physical.Reconciliation.IndexBTreePages++ },
		"table":     func(r *Report) { r.Physical.TableBreakdown[0].TotalBytes++ },
		"total":     func(r *Report) { r.Physical.Tables[0].Bytes++ },
	} {
		t.Run(name, func(t *testing.T) {
			raw, err := json.Marshal(rep)
			if err != nil {
				t.Fatal(err)
			}
			var bad Report
			if err := json.Unmarshal(raw, &bad); err != nil {
				t.Fatal(err)
			}
			change(&bad)
			bad.ReportSHA256, err = CanonicalReportSHA256(&bad)
			if err != nil {
				t.Fatal(err)
			}
			if ValidateReport(&bad) == nil {
				t.Fatal("accepted conflicting physical totals")
			}
		})
	}
}
