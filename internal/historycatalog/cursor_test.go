package historycatalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// Failure list, written before implementation:
//   - open/reopen accepts a catalog whose durable verified cursor was lost or
//     whose tape step was changed, deleted or inserted behind its back;
//   - ordinary LastTapeStep/TapeCoverageStatus/CoverageStatus reads scan the
//     whole verified prefix instead of using a durable indexed cursor;
//   - a gap, lineage break or stale head is accepted as complete coverage.

func recordCursorTestSteps(t *testing.T, c *Catalog, verifier ReceiptVerifier, computerID string, count int) string {
	t.Helper()
	ctx := context.Background()
	prev := strings.Repeat("0", 64)
	eventJSON := []byte("cursor-test-event")
	payloadJSON := []byte("cursor-test-payload")
	eventDigest := digest(eventJSON)
	payloadDigest := digest(payloadJSON)
	for i := 1; i <= count; i++ {
		seq := uint64(i)
		eventID := fmt.Sprintf("ev-%d", seq)
		stepDigest := digest([]byte(fmt.Sprintf("step-%d-%s", seq, prev)))
		step := TapeStep{
			ComputerID: computerID, Sequence: seq, EventID: eventID,
			EventDigest: stepDigest, PreviousHead: prev,
			EventKind: "projection_batch_recorded", PrivacyClass: "private",
			PayloadDigest: payloadDigest, EventHeadReceiptDigest: digest([]byte("head-" + eventID)),
			EventPinReceiptDigest: eventDigest, PayloadPinReceiptDigest: payloadDigest,
			OpCount: 0,
		}
		if err := c.RecordBatch(ctx, verifier, step, eventJSON, payloadJSON, nil); err != nil {
			t.Fatalf("record step %d: %v", seq, err)
		}
		prev = stepDigest
	}
	return prev
}

func TestCatalogOpenRejectsLostOrMutatedVerifiedCursor(t *testing.T) {
	ctx := context.Background()
	verifier := &recordingBatchVerifier{}
	path := filepath.Join(t.TempDir(), "catalog.db")
	c, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	head := recordCursorTestSteps(t, c, verifier, "computer-1", 5)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}

	// A normal reopen validates the durable cursor and serves the exact head.
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("clean reopen: %v", err)
	}
	last, found, err := reopened.LastTapeStep(ctx, "computer-1")
	if err != nil || !found || last.Sequence != 5 || last.EventDigest != head {
		t.Fatalf("clean last step = %+v found=%v err=%v", last, found, err)
	}
	if err := reopened.TapeCoverageStatus(ctx, "computer-1", 5, head); err != nil {
		t.Fatalf("clean coverage: %v", err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}

	// Replace the last step in place while closed. Triggers invalidate the
	// durable cursor; open must refuse instead of rebuilding a false prefix.
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	replacement := digest([]byte("replacement-step-5"))
	if _, err := raw.Exec(`UPDATE history_catalog_tape_steps SET event_digest=? WHERE computer_id=? AND tape_seq=5`, replacement, "computer-1"); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if bad, err := Open(path); err == nil {
		_ = bad.Close()
		t.Fatal("open accepted a replaced tape step after cursor invalidation")
	} else if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("open replacement error = %v, want ErrCorrupt", err)
	}
}

func TestCatalogLiveMutationInvalidatesCursorAndRefusesReads(t *testing.T) {
	ctx := context.Background()
	verifier := &recordingBatchVerifier{}
	path := filepath.Join(t.TempDir(), "catalog.db")
	c, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	head := recordCursorTestSteps(t, c, verifier, "computer-1", 6)
	ident := testIdentity("stream")
	auth := Authz{ComputerID: ident.ComputerID, OwnerID: ident.OwnerID, Capability: CapabilityRead}
	if err := c.CoverageStatus(ctx, auth, ident, 6, head); err != nil {
		t.Fatalf("baseline coverage: %v", err)
	}
	// Mutate the middle step outside RecordBatch. The durable cursor is
	// invalidated in the same SQLite transaction, so an ordinary read must
	// refuse corruption, not accept a stale prefix.
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DELETE FROM history_catalog_tape_steps WHERE computer_id=? AND tape_seq=3`, "computer-1"); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.CoverageStatus(ctx, auth, ident, 6, head); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("coverage after mutation = %v, want ErrCorrupt", err)
	}
	if _, _, err := c.LastTapeStep(ctx, "computer-1"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("last step after mutation = %v, want ErrCorrupt", err)
	}
	if err := c.TapeCoverageStatus(ctx, "computer-1", 6, head); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("tape coverage after mutation = %v, want ErrCorrupt", err)
	}
}

func TestCatalogOrdinaryReadsUseIndexedQueries(t *testing.T) {
	ctx := context.Background()
	verifier := &recordingBatchVerifier{}
	path := filepath.Join(t.TempDir(), "catalog.db")
	c, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	head := recordCursorTestSteps(t, c, verifier, "computer-1", 200)
	ident := testIdentity("stream")
	auth := Authz{ComputerID: ident.ComputerID, OwnerID: ident.OwnerID, Capability: CapabilityRead}
	for i := 0; i < 20; i++ {
		last, found, err := c.LastTapeStep(ctx, "computer-1")
		if err != nil || !found || last.Sequence != 200 || last.EventDigest != head {
			t.Fatalf("last step iteration %d = %+v found=%v err=%v", i, last, found, err)
		}
		if err := c.TapeCoverageStatus(ctx, "computer-1", 200, head); err != nil {
			t.Fatalf("tape coverage iteration %d: %v", i, err)
		}
		if err := c.CoverageStatus(ctx, auth, ident, 200, head); err != nil {
			t.Fatalf("coverage iteration %d: %v", i, err)
		}
	}
	// Query plans for the ordinary read paths must search by key/index rather
	// than scan the whole tape step prefix.
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	for _, tc := range []struct {
		query string
		args  []any
	}{
		{`SELECT tape_seq, event_digest, unreadable_count FROM history_catalog_verified_cursors WHERE computer_id=?`, []any{"computer-1"}},
		{`SELECT computer_id, tape_seq, event_id, event_digest, previous_head, event_kind, privacy_class, payload_digest, event_head_receipt_digest, event_pin_receipt_digest, payload_pin_receipt_digest, op_count, unreadable FROM history_catalog_tape_steps WHERE computer_id=? AND tape_seq=?`, []any{"computer-1", 200}},
		{`SELECT COALESCE(MAX(tape_seq), 0) FROM history_catalog_tape_steps WHERE computer_id=?`, []any{"computer-1"}},
	} {
		rows, err := raw.Query(`EXPLAIN QUERY PLAN `+tc.query, tc.args...)
		if err != nil {
			t.Fatalf("explain %q: %v", tc.query, err)
		}
		var detail strings.Builder
		for rows.Next() {
			var id, parent, notused int
			var text string
			if err := rows.Scan(&id, &parent, &notused, &text); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			detail.WriteString(text)
		}
		rows.Close()
		if strings.Contains(detail.String(), "SCAN history_catalog_tape_steps") {
			t.Fatalf("query scans tape steps: %s plan=%s", tc.query, detail.String())
		}
	}
}
