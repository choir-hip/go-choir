package historycatalog

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

// A catalog created before run-record tracking cannot prove that its verified
// tape steps were scanned for choir.run rows; it must report incomplete
// run-record coverage instead of an authoritative empty stream. A fresh
// catalog with complete verified coverage and no matching runs is an
// authoritative empty stream.
func TestLegacyCatalogWithoutRunRecordMarkerIsIncompleteNotEmpty(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "catalog.db")
	cat, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var marker string
	if err := cat.db.QueryRow(`SELECT value FROM history_catalog_meta WHERE key='run_record_schema'`).Scan(&marker); err != nil || marker != "1" {
		t.Fatalf("fresh catalog run record marker=%q err=%v", marker, err)
	}
	head := recordCursorTestSteps(t, cat, &recordingBatchVerifier{}, "computer-1", 1)
	auth := Authz{ComputerID: "computer-1", OwnerID: "owner-1", Capability: CapabilityRead}
	if records, err := cat.LookupRunRecords(ctx, auth, "owner-1", "agent-1", 1, head); err != nil || len(records) != 0 {
		t.Fatalf("fresh covered run record query = %v err=%v, want authoritative empty", records, err)
	}
	if err := cat.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DELETE FROM history_catalog_meta WHERE key='run_record_schema'`); err != nil {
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
	if _, err := reopened.LookupRunRecords(ctx, auth, "owner-1", "agent-1", 1, head); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("legacy catalog run record lookup = %v, want ErrIncomplete", err)
	}
}
