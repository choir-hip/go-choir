package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/filecas"
	"github.com/yusefmosiah/go-choir/internal/snapshot"
	"github.com/yusefmosiah/go-choir/internal/storeoffline"
)

func tinySealed(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE computer_event_projection_heads (
		computer_id TEXT PRIMARY KEY, sequence INTEGER NOT NULL, canonical_event_head TEXT NOT NULL,
		desired_event_head TEXT NOT NULL, effective_event_head TEXT NOT NULL, pending_transition_ref TEXT NULL,
		desired_state_commitment TEXT NOT NULL, effective_state_commitment TEXT NOT NULL,
		reducer_version INTEGER NOT NULL, credential_revocation_epoch INTEGER NOT NULL, updated_at DATETIME NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO computer_event_projection_heads VALUES ('c',7,'head','d','e',NULL,'d','e',7,129,'2026-12-27')`); err != nil {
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
	return path
}

func TestCLIWritesReportAndNeverWritesOnFailure(t *testing.T) {
	path := tinySealed(t)
	out := filepath.Join(t.TempDir(), "report.json")
	var stdout, stderr bytes.Buffer
	code := run([]string{"--db", path, "--snapshot-id", "snap-cli", "--expected-head-sequence", "7", "--expected-head", "head", "--out", out}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr.String())
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got["state"] != "complete" {
		t.Fatalf("report = %s", data)
	}
	// A mismatch must fail and must not replace/create the output file.
	bad := filepath.Join(t.TempDir(), "bad.json")
	stderr.Reset()
	code = run([]string{"--db", path, "--snapshot-id", "snap-cli", "--expected-head-sequence", "8", "--out", bad}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("head mismatch succeeded")
	}
	if _, err := os.Stat(bad); !os.IsNotExist(err) {
		t.Fatalf("failed run wrote output: %v", err)
	}
	if !strings.Contains(stderr.String(), "not expected") {
		t.Fatalf("stderr = %s", stderr.String())
	}
	// Wrong expected file hash fails without writing output.
	badHash := filepath.Join(t.TempDir(), "bad-hash.json")
	stderr.Reset()
	code = run([]string{"--db", path, "--snapshot-id", "snap-cli", "--expected-sha256", strings.Repeat("0", 64), "--out", badHash}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("content hash mismatch succeeded")
	}
	if _, err := os.Stat(badHash); !os.IsNotExist(err) {
		t.Fatalf("failed content hash run wrote output: %v", err)
	}
}

func TestCLIVerifyReportAndAttribution(t *testing.T) {
	path := tinySealed(t)
	reportPath := filepath.Join(t.TempDir(), "report.json")
	var stdout, stderr bytes.Buffer
	code := run([]string{"--db", path, "--snapshot-id", "snap-verify", "--expected-head-sequence", "7", "--expected-head", "head", "--out", reportPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("measure failed: code=%d stderr=%s", code, stderr.String())
	}
	// Verify valid report succeeds and emits attribution summary JSON.
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"--verify", reportPath, "--snapshot-id", "snap-verify", "--expected-computer", "c", "--expected-head-sequence", "7", "--expected-head", "head"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("verify failed: code=%d stderr=%s", code, stderr.String())
	}
	var attr map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &attr); err != nil {
		t.Fatalf("decode verify output: %v (%s)", err, stdout.String())
	}
	if attr["claim_id"] != "20261227T1520Z-paper-offline-sealed-measurement-attribution" {
		t.Fatalf("unexpected claim_id: %+v", attr)
	}
	// Mismatched expected head sequence is refused.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--verify", reportPath, "--expected-head-sequence", "99"}, &stdout, &stderr); code != 1 {
		t.Fatalf("expected mismatch exit 1, got %d stderr=%s", code, stderr.String())
	}
	// Mismatched snapshot id is refused.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--verify", reportPath, "--snapshot-id", "other"}, &stdout, &stderr); code != 1 {
		t.Fatalf("expected snapshot mismatch exit 1, got %d stderr=%s", code, stderr.String())
	}
	// --db and --verify together are mutually exclusive.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--db", path, "--verify", reportPath, "--snapshot-id", "snap-verify"}, &stdout, &stderr); code != 2 {
		t.Fatalf("expected usage error exit 2, got %d", code)
	}
	// Tampered report JSON is refused.
	raw, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	tampered := filepath.Join(t.TempDir(), "tampered.json")
	if err := os.WriteFile(tampered, []byte(strings.Replace(string(raw), `"complete"`, `"partial"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--verify", tampered}, &stdout, &stderr); code != 1 {
		t.Fatalf("expected tampered report exit 1, got %d", code)
	}
}

func TestCLISealedDirMeasureVerifyAndShrinkSummary(t *testing.T) {
	path := tinySealed(t)
	// Add store_meta so the compatibility fence reads schema_version cleanly.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE store_meta (key TEXT PRIMARY KEY, value TEXT); INSERT INTO store_meta VALUES ('schema_version', '2')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	cipher, err := computerevent.NewPrivateArtifactCipher("c", key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	const pagesPerChunk = 3
	rec := snapshot.Record{
		Version:           snapshot.VersionPageDigest,
		ComputerID:        "c",
		StoreHeadSequence: 7,
		StoreHead:         "head",
		PageSize:          4096,
		PagesPerChunk:     pagesPerChunk,
		PlaintextSize:     info.Size(),
		PageCount:         info.Size() / 4096,
		CreatedAt:         now.Format(time.RFC3339Nano),
	}
	pages := snapshot.NewPageDigest(rec.PageSize, rec.PageCount)
	entry := filecas.FileEntry{Path: snapshot.StateFileName, Mode: 0o600, Size: rec.PlaintextSize}
	sealedDir := t.TempDir()
	in, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, rec.PageSize*rec.PagesPerChunk)
	for {
		n, rerr := io.ReadFull(in, buf)
		if rerr == io.EOF {
			break
		}
		if rerr != nil && rerr != io.ErrUnexpectedEOF {
			t.Fatal(rerr)
		}
		_, _ = pages.Write(buf[:n])
		sealed, id, err := filecas.SealChunk(key, "c", buf[:n])
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sealedDir, id), sealed, 0o400); err != nil {
			t.Fatal(err)
		}
		entry.Chunks = append(entry.Chunks, id)
	}
	if err := in.Close(); err != nil {
		t.Fatal(err)
	}
	// Delete the plaintext database before invoking --sealed-dir to prove no
	// plaintext fallback exists.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	m, err := filecas.BuildManifest("c", []filecas.FileEntry{entry}, now)
	if err != nil {
		t.Fatal(err)
	}
	rec.Manifest = *m
	rec.PageDigest = pages.Sum()
	rawRec, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	const eventID = "ev-snap-cli-1"
	env, _, err := cipher.Encrypt(context.Background(), "c", eventID, snapshot.RecordMediaType, "private", rawRec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sealedDir, "record"), env, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sealedDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sealedDir, 0o700) })

	pinSum := sha256.Sum256(env)
	pinHex := hex.EncodeToString(pinSum[:])

	keyDir := t.TempDir()
	keyPath := filepath.Join(keyDir, "dek.hex")
	if err := os.WriteFile(keyPath, []byte(hex.EncodeToString(key)+"\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	// Group/world-readable key file must be refused without writing output.
	badKeyPath := filepath.Join(keyDir, "bad-perms.key")
	if err := os.WriteFile(badKeyPath, key, 0o644); err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	badOut := filepath.Join(outDir, "should-not-exist.json")
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"--sealed-dir", sealedDir,
		"--computer", "c",
		"--record-event-id", eventID,
		"--record-sha256", pinHex,
		"--key-file", badKeyPath,
		"--out", badOut,
	}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("world-readable key file code = %d, want 1", code)
	}
	if _, err := os.Stat(badOut); !os.IsNotExist(err) {
		t.Fatalf("failed sealed run wrote output: %v", err)
	}

	// Happy path: bounded sealed-dir measurement + io stats + verify + shrink summary.
	reportOut := filepath.Join(outDir, "sealed-report.json")
	ioOut := filepath.Join(outDir, "io-stats.json")
	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"--sealed-dir", sealedDir,
		"--computer", "c",
		"--record-event-id", eventID,
		"--record-sha256", pinHex,
		"--key-file", keyPath,
		"--cache-chunks", "4",
		"--io-stats-out", ioOut,
		"--out", reportOut,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("sealed-dir measure failed: code=%d stderr=%s", code, stderr.String())
	}
	repRaw, err := os.ReadFile(reportOut)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(repRaw, []byte(`"file":`)) {
		t.Fatal("sealed-dir report invented regular file stamp")
	}
	rep, err := storeoffline.DecodeAndValidateSealedChunkReport(repRaw)
	if err != nil {
		t.Fatalf("validate emitted sealed report: %v", err)
	}
	if rep.Schema != storeoffline.SealedChunkSchema || rep.Snapshot.ID != pinHex {
		t.Fatalf("unexpected report header: schema=%q id=%q", rep.Schema, rep.Snapshot.ID)
	}
	var ioStats storeoffline.SealedIOStats
	ioRaw, err := os.ReadFile(ioOut)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(ioRaw, &ioStats); err != nil {
		t.Fatal(err)
	}
	if ioStats.CacheCapacityChunks != 4 || ioStats.PlaintextBytes != rec.PlaintextSize || ioStats.ChunkOpens == 0 {
		t.Fatalf("unexpected io stats: %+v", ioStats)
	}

	// --verify validates the sealed-chunk report and prints claim attribution.
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"--verify", reportOut, "--snapshot-id", pinHex, "--expected-computer", "c", "--expected-head-sequence", "7", "--expected-head", "head"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("verify sealed report failed: code=%d stderr=%s", code, stderr.String())
	}
	var attr storeoffline.ClaimAttribution
	if err := json.Unmarshal(stdout.Bytes(), &attr); err != nil {
		t.Fatalf("decode attribution: %v", err)
	}
	if !attr.PhysicalReconciled || attr.SnapshotID != pinHex {
		t.Fatalf("unexpected attribution: %+v", attr)
	}

	// --verify --shrink-summary emits the shrink diagnostic.
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"--verify", reportOut, "--shrink-summary"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("verify --shrink-summary failed: code=%d stderr=%s", code, stderr.String())
	}
	var shrink storeoffline.ShrinkSummary
	if err := json.Unmarshal(stdout.Bytes(), &shrink); err != nil {
		t.Fatalf("decode shrink summary: %v", err)
	}
	if shrink.ReportSchema != storeoffline.SealedChunkSchema || shrink.PhysicalFileBytes != rec.PlaintextSize || shrink.AutoVacuumMode != "none" || shrink.IncrementalVacuumCapable {
		t.Fatalf("unexpected shrink summary: %+v", shrink)
	}
}
