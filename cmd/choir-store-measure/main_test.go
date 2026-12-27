package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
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
}
