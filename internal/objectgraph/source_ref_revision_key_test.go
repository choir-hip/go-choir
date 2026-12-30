package objectgraph

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// Failure list for adding KeySourceRefRevisionID ("source_ref.texture_revision_id")
// as a second derived-key family on choir.source_ref, written before code:
//  1. DerivedKeys.Maintain only derives the first family for choir.source_ref
//     (source_ref.doc_id) and leaves source_ref.texture_revision_id missing.
//  2. source_ref.texture_revision_id expression disagrees with
//     textureSourceSetRetireRevFilterSQL on padded text, empty/whitespace text,
//     non-text JSON values (number/bool/array/object), missing/null fields, or
//     malformed JSON metadata (must store derive_ok=0, key_value=NULL).
//  3. Drop / DropBatch fails to remove both source_ref.doc_id and
//     source_ref.texture_revision_id rows for deleted choir.source_ref objects.
//  4. ValidateDerivedKeys fails to backfill and validate source_ref.texture_revision_id
//     independently (with OnlyNeeded=true skipping already-validated families)
//     or breaks the existing four pre-split mark identities.

func TestSourceRefRevisionDerivedKeyMaintenanceValidationAndDrop(t *testing.T) {
	t.Cleanup(SetModeForTest(WriterGateObserve))
	ctx := context.Background()
	db, st := openSplitStore(t)
	at := time.Date(2026, 12, 30, 2, 0, 0, 0, time.UTC)

	putRef := func(id, meta string) {
		t.Helper()
		obj := Object{
			CanonicalID: id,
			ObjectKind:  "choir.source_ref",
			OwnerID:     "owner-1",
			ComputerID:  "comp-1",
			VersionID:   "v1",
			ContentHash: "h-" + id,
			Body:        []byte(`{"canonical_id":"` + id + `"}`),
			Metadata:    json.RawMessage(meta),
			CreatedAt:   at,
			UpdatedAt:   at,
		}
		if err := st.PutObject(ctx, obj); err != nil {
			t.Fatalf("put %s: %v", id, err)
		}
	}

	// F1 & F2: Maintain writes BOTH source_ref.doc_id and source_ref.texture_revision_id,
	// matching exact trimmed-text / NULL / derive_ok=0 semantics.
	putRef("obj:choir.source_ref:owner-1:k-normal", `{"doc_id":"doc-1","texture_revision_id":"rev-1"}`)
	putRef("obj:choir.source_ref:owner-1:k-padded", `{"doc_id":"doc-1","texture_revision_id":" \trev-2\r\n "}`)
	putRef("obj:choir.source_ref:owner-1:k-empty", `{"doc_id":"doc-1","texture_revision_id":""}`)
	putRef("obj:choir.source_ref:owner-1:k-spaces", `{"doc_id":"doc-1","texture_revision_id":" \t\n\r "}`)
	putRef("obj:choir.source_ref:owner-1:k-number", `{"doc_id":"doc-1","texture_revision_id":42}`)
	putRef("obj:choir.source_ref:owner-1:k-bool", `{"doc_id":"doc-1","texture_revision_id":true}`)
	putRef("obj:choir.source_ref:owner-1:k-missing", `{"doc_id":"doc-1"}`)

	type wantKey struct {
		val    string
		isNull bool
		ok     bool
	}
	checkRevKey := func(phase, id string, want wantKey) {
		t.Helper()
		var raw *string
		var okInt int
		err := db.QueryRowContext(ctx,
			`SELECT key_value, derive_ok FROM og_key_index WHERE canonical_id = ? AND key_name = ?`,
			id, KeySourceRefRevisionID,
		).Scan(&raw, &okInt)
		if err != nil {
			t.Fatalf("%s: read %s for %s: %v", phase, KeySourceRefRevisionID, id, err)
		}
		if (okInt == 1) != want.ok {
			t.Fatalf("%s: %s derive_ok=%d want %v", phase, id, okInt, want.ok)
		}
		if want.isNull {
			if raw != nil {
				t.Fatalf("%s: %s key_value=%q want NULL", phase, id, *raw)
			}
			return
		}
		if raw == nil || *raw != want.val {
			t.Fatalf("%s: %s key_value=%v want %q", phase, id, raw, want.val)
		}
	}

	wants := map[string]wantKey{
		"obj:choir.source_ref:owner-1:k-normal":  {val: "rev-1", ok: true},
		"obj:choir.source_ref:owner-1:k-padded":  {val: "rev-2", ok: true},
		"obj:choir.source_ref:owner-1:k-empty":   {isNull: true, ok: true},
		"obj:choir.source_ref:owner-1:k-spaces":  {isNull: true, ok: true},
		"obj:choir.source_ref:owner-1:k-number":  {isNull: true, ok: true},
		"obj:choir.source_ref:owner-1:k-bool":    {isNull: true, ok: true},
		"obj:choir.source_ref:owner-1:k-missing": {isNull: true, ok: true},
	}
	for id, want := range wants {
		checkRevKey("maintain", id, want)
		// Verify source_ref.doc_id was also maintained alongside it.
		var docVal string
		if err := db.QueryRowContext(ctx,
			`SELECT key_value FROM og_key_index WHERE canonical_id = ? AND key_name = ?`,
			id, KeySourceRefDocID,
		).Scan(&docVal); err != nil || docVal != "doc-1" {
			t.Fatalf("maintain: %s doc_id=%q err=%v, want doc-1", id, docVal, err)
		}
	}

	// F4: Delete only source_ref.texture_revision_id rows, keep source_ref.doc_id
	// validated, and verify ValidateDerivedKeys(OnlyNeeded: true) with ReadDB,
	// WriteBatchSize, and WriteDutyCycle backfills and validates
	// source_ref.texture_revision_id cleanly in bounded write chunks.
	if err := st.ValidateDerivedKeys(ctx, DerivedKeyValidation{PageSize: 3}); err != nil {
		t.Fatalf("initial ValidateDerivedKeys: %v", err)
	}
	if !st.DerivedKeys().Validated(KeySourceRefDocID) || !st.DerivedKeys().Validated(KeySourceRefRevisionID) {
		t.Fatalf("expected both source_ref families validated: doc=%v rev=%v",
			st.DerivedKeys().Validated(KeySourceRefDocID), st.DerivedKeys().Validated(KeySourceRefRevisionID))
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM og_key_index WHERE key_name = ?`, KeySourceRefRevisionID); err != nil {
		t.Fatal(err)
	}
	st.DerivedKeys().Invalidate(KeySourceRefRevisionID, "test: backfill only new family")
	if err := st.ValidateDerivedKeys(ctx, DerivedKeyValidation{
		PageSize:       4,
		DutyCycle:      0.5,
		WriteBatchSize: 2,
		WriteDutyCycle: 0.25,
		ReadDB:         db,
		OnlyNeeded:     true,
	}); err != nil {
		t.Fatalf("OnlyNeeded ReadDB ValidateDerivedKeys: %v", err)
	}
	if !st.DerivedKeys().Validated(KeySourceRefRevisionID) {
		t.Fatalf("expected %s validated after OnlyNeeded backfill", KeySourceRefRevisionID)
	}
	for id, want := range wants {
		checkRevKey("backfill", id, want)
	}

	// F2 non-object JSON array metadata: produces key_value=NULL, derive_ok=1
	// (SQLite's og_objects virtual metadata indexes already reject invalid JSON at insert).
	arrID := "obj:choir.source_ref:owner-1:k-array-meta"
	putRef(arrID, `[]`)
	checkRevKey("array-meta", arrID, wantKey{isNull: true, ok: true})

	// F3: DropBatch removes BOTH families for deleted source_ref rows and leaves untouched rows intact.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	dropIDs := []string{"obj:choir.source_ref:owner-1:k-normal", arrID}
	st.DerivedKeys().DropBatch(ctx, tx, dropIDs)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM og_key_index WHERE canonical_id IN (?, ?)`,
		dropIDs[0], dropIDs[1],
	).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("F3: DropBatch left %d key rows for dropped source_refs (err=%v)", remaining, err)
	}
	checkRevKey("after-drop-untouched", "obj:choir.source_ref:owner-1:k-padded", wantKey{val: "rev-2", ok: true})
}
