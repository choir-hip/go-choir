package historycatalog

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

// A catalog created before run-memory catalog tracking cannot prove that its
// verified tape steps were scanned for run-memory rows; it must report
// incomplete run-memory coverage instead of an authoritative empty history.
func TestLegacyCatalogWithoutRunMemoryMarkerIsIncompleteNotEmpty(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "catalog.db")
	cat, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var marker string
	if err := cat.db.QueryRow(`SELECT value FROM history_catalog_meta WHERE key='run_memory_schema'`).Scan(&marker); err != nil || marker != "1" {
		t.Fatalf("fresh catalog run memory marker=%q err=%v", marker, err)
	}
	head := recordCursorTestSteps(t, cat, &recordingBatchVerifier{}, "computer-1", 1)
	if err := cat.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DELETE FROM history_catalog_meta WHERE key='run_memory_schema'`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen legacy-marker catalog: %v", err)
	}
	defer reopened.Close()
	auth := Authz{ComputerID: "computer-1", OwnerID: "owner-1", Capability: CapabilityRead}
	if _, err := reopened.LookupRunMemoryEntries(ctx, auth, "owner-1", "run-1", 1, head); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("legacy catalog run memory lookup = %v, want ErrIncomplete", err)
	}
	if _, err := reopened.LookupRunMemoryEntriesForAgent(ctx, auth, "owner-1", "agent-1", nil, 1, head); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("legacy catalog agent run memory lookup = %v, want ErrIncomplete", err)
	}
}

func TestRetirementKeepPolicyPerOperation(t *testing.T) {
	step := TapeStep{Sequence: 1, OpCount: 2, EventDigest: hex64('a')}
	a := RunMemoryRetireRecord{TapeSeq: 1, RunID: "a", KeepKinds: []string{"pin"}, EventDigest: step.EventDigest}
	b := a
	b.RunID = "b"
	b.KeepKinds = nil
	if err := validateRunMemoryBatch(step, nil, []RunMemoryRetireRecord{a, b}, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("inconsistent op policy: %v", err)
	}
	b.OpIndex = 1
	if err := validateRunMemoryBatch(step, nil, []RunMemoryRetireRecord{a, b}, true); err != nil {
		t.Fatal(err)
	}
}
