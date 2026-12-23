package objectgraph

// The resumable derived-key validation cursor: a pass interrupted by a
// restart resumes from its last checkpointed page instead of walking the whole
// family from row zero again, but only while the family definition and the
// store's projection head still match the checkpoint. Anything else fails
// closed: the cursor is dropped and the pass validates every row.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func setCursorCheckpointForTest(t *testing.T, pages int, every time.Duration) {
	t.Helper()
	oldPages, oldEvery := derivedKeyCheckpointPages, derivedKeyCheckpointEvery
	derivedKeyCheckpointPages, derivedKeyCheckpointEvery = pages, every
	t.Cleanup(func() {
		derivedKeyCheckpointPages, derivedKeyCheckpointEvery = oldPages, oldEvery
	})
}

func reopenDerivedStore(t *testing.T, db *sql.DB, head *string) *SQLStore {
	t.Helper()
	s := NewSQLStore(db)
	if err := s.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	if head != nil {
		bindTestHead(s, head)
	}
	return s
}

func cursorRow(t *testing.T, db *sql.DB, family string) (identity string, cur derivedKeyCursor, ok bool) {
	t.Helper()
	var content string
	err := db.QueryRow(`SELECT owner_id, content_hash FROM `+DerivedKeysTable+` WHERE canonical_id = ? AND key_name = ?`, derivedKeyCursorID, family).Scan(&identity, &content)
	if errors.Is(err, sql.ErrNoRows) {
		return "", derivedKeyCursor{}, false
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(content), &cur); err != nil {
		t.Fatalf("cursor row content %q: %v", content, err)
	}
	return identity, cur, true
}

func seedSourceRefs(t *testing.T, store *SQLStore, n int) []string {
	t.Helper()
	ctx := context.Background()
	at := time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC)
	ids := make([]string, 0, n)
	for i := 0; i < n; i++ {
		id, err := BuildCanonicalID(testSourceRefKind, "o1", fmt.Sprintf("k-%04d", i))
		if err != nil {
			t.Fatal(err)
		}
		if err := store.PutObject(ctx, keyedObj{id: id, kind: testSourceRefKind, meta: map[string]any{"doc_id": fmt.Sprintf("d%d", i%3)}, body: `{}`, at: at.Add(time.Duration(i) * time.Second)}.object(t)); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids
}

// interruptFamilyPass runs a validation pass that cancels itself after the
// first checkpoint at or past stopAt rows checked.
func interruptFamilyPass(t *testing.T, store *SQLStore, family string, pageSize int, stopAt int64, readDB *sql.DB) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store.derived.afterCheckpoint = func(name, last string, checked int64) {
		if name == family && checked >= stopAt {
			cancel()
		}
	}
	err := store.ValidateDerivedKeys(ctx, DerivedKeyValidation{PageSize: pageSize, ReadDB: readDB})
	store.derived.afterCheckpoint = nil
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted pass error = %v, want context.Canceled", err)
	}
}

func familySideRows(t *testing.T, db *sql.DB, family string) map[string]sideRow {
	t.Helper()
	rows, err := db.Query(`SELECT canonical_id, key_name, key_value, owner_id, updated_at, content_hash, derive_ok FROM `+DerivedKeysTable+`
		WHERE key_name = ? AND canonical_id <> '' AND canonical_id <> ?`, family, derivedKeyCursorID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]sideRow{}
	for rows.Next() {
		var id string
		var r sideRow
		if err := rows.Scan(&id, &r.Key, &r.Value, &r.Owner, &r.UpdatedAt, &r.Hash, &r.OK); err != nil {
			t.Fatal(err)
		}
		out[id] = r
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// Case 1: a pass interrupted at 40% leaves a head-bound cursor; the next open
// resumes from it, checks only the remaining 60%, stamps the full mark and
// deletes the cursor; the open after that validates zero rows.
func TestDerivedKeyValidationResumesFromCursorAcrossRestart(t *testing.T) {
	t.Cleanup(SetModeForTest(WriterGateObserve))
	ctx := context.Background()
	write, read := openTestDBs(t)
	store := NewSQLStore(write)
	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	head := "head-1"
	bindTestHead(store, &head)
	ids := seedSourceRefs(t, store, 10)
	setCursorCheckpointForTest(t, 1, time.Hour)
	interruptFamilyPass(t, store, KeySourceRefDocID, 4, 4, read)

	fam := derivedFamilyByName(KeySourceRefDocID)
	identity, cur, ok := cursorRow(t, write, KeySourceRefDocID)
	if !ok {
		t.Fatal("no progress cursor after an interrupted pass")
	}
	if identity != fam.markIdentity() || cur.Version != derivedKeyCursorVersion || cur.Head != "head-1" || cur.Last != ids[3] || cur.Checked != 4 {
		t.Fatalf("cursor after 40%% = %+v identity %q, want last %s checked 4 head head-1", cur, identity, ids[3])
	}
	if _, _, ok := markRow(t, write, KeySourceRefDocID); ok {
		t.Fatal("a mark was stamped while the pass was interrupted")
	}

	// The next boot: fresh process state on the same database and head.
	resumed := reopenDerivedStore(t, write, &head)
	var lines []string
	if err := resumed.ValidateDerivedKeys(ctx, DerivedKeyValidation{PageSize: 4, ReadDB: read, Logf: func(f string, a ...any) {
		lines = append(lines, fmt.Sprintf(f, a...))
	}}); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, KeySourceRefDocID+": validation pass resumes at "+ids[3]) {
		t.Fatalf("the resumed pass did not resume from the cursor:\n%s", joined)
	}
	if !strings.Contains(joined, KeySourceRefDocID+": validated 6 rows") {
		t.Fatalf("the resumed pass did not check exactly the remaining 6 rows:\n%s", joined)
	}
	if strings.Contains(joined, KeySourceRefDocID+": validation pass starts over") {
		t.Fatalf("the resumed pass started over:\n%s", joined)
	}
	if _, _, ok := cursorRow(t, write, KeySourceRefDocID); ok {
		t.Fatal("the completed pass left its progress cursor")
	}
	identity, markHead, ok := markRow(t, write, KeySourceRefDocID)
	if !ok || identity != fam.markIdentity() || markHead != "head-1" {
		t.Fatalf("mark after completion = %q %q %t, want %q head-1", identity, markHead, ok, fam.markIdentity())
	}
	assertSideMatchesTruth(t, write)

	// The open after that trusts the stamped mark and runs no pass at all.
	next := reopenDerivedStore(t, write, &head)
	trusted := next.TrustDerivedKeyMarks(ctx)
	if !contains(trusted, KeySourceRefDocID) {
		t.Fatalf("the next open did not trust the stamped source_ref mark: %v", trusted)
	}
	var nextLines []string
	if err := next.ValidateDerivedKeys(ctx, DerivedKeyValidation{OnlyNeeded: true, Logf: func(f string, a ...any) {
		nextLines = append(nextLines, fmt.Sprintf(f, a...))
	}}); err != nil {
		t.Fatal(err)
	}
	if pages := next.derived.PassPages(); pages != 0 {
		t.Fatalf("the trusted open validated %d pages, want 0", pages)
	}
	if strings.Contains(strings.Join(nextLines, "\n"), "validation pass") {
		t.Fatalf("the trusted open ran a pass:\n%s", strings.Join(nextLines, "\n"))
	}
}

// Case 2: an unmaintained out-of-band head advance between restarts (an older
// binary's write) makes the cursor's head stale: the pass fails closed, drops
// the cursor and validates 100% of the rows, repairing the row below the old
// cursor.
func TestResumeFailsClosedOnOutOfBandHeadAdvance(t *testing.T) {
	t.Cleanup(SetModeForTest(WriterGateObserve))
	ctx := context.Background()
	db, store := openDerivedStore(t)
	head := "head-1"
	bindTestHead(store, &head)
	ids := seedSourceRefs(t, store, 10)
	setCursorCheckpointForTest(t, 1, time.Hour)
	interruptFamilyPass(t, store, KeySourceRefDocID, 4, 4, nil)
	if _, _, ok := cursorRow(t, db, KeySourceRefDocID); !ok {
		t.Fatal("premise: no cursor after the interrupted pass")
	}
	// An older binary changes a row below the cursor without maintaining the
	// table and moves the projection head without stamping or touching the
	// cursor.
	changed := keyedObj{id: ids[0], kind: testSourceRefKind, meta: map[string]any{"doc_id": "moved"}, body: `{}`, at: time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC)}
	rawOldBinaryPut(t, db, changed.object(t))
	head = "head-2"

	resumed := reopenDerivedStore(t, db, &head)
	var lines []string
	if err := resumed.ValidateDerivedKeys(ctx, DerivedKeyValidation{PageSize: 4, Logf: func(f string, a ...any) {
		lines = append(lines, fmt.Sprintf(f, a...))
	}}); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, KeySourceRefDocID+": progress cursor discarded") {
		t.Fatalf("the stale cursor was not discarded:\n%s", joined)
	}
	if !strings.Contains(joined, KeySourceRefDocID+": validated 10 rows") {
		t.Fatalf("the failed-closed pass did not validate all 10 rows:\n%s", joined)
	}
	if _, _, ok := cursorRow(t, db, KeySourceRefDocID); ok {
		t.Fatal("the stale cursor survived")
	}
	assertSideMatchesTruth(t, db)
	got, err := pageIDs(t, resumed, testSourceRefKind, "doc_id", "moved", 10)
	if err != nil || !reflect.DeepEqual(got, []string{ids[0]}) {
		t.Fatalf("the moved row below the old cursor reads %v, %v; want [%s]", got, err, ids[0])
	}
	if _, markHead, ok := markRow(t, db, KeySourceRefDocID); !ok || markHead != "head-2" {
		t.Fatalf("mark after the failed-closed pass = %q (%t), want head-2", markHead, ok)
	}
}

// Case 2b: a cursor whose family identity no longer matches this binary's
// definition fails closed the same way.
func TestResumeFailsClosedOnChangedMarkIdentity(t *testing.T) {
	t.Cleanup(SetModeForTest(WriterGateObserve))
	ctx := context.Background()
	db, store := openDerivedStore(t)
	head := "head-1"
	bindTestHead(store, &head)
	seedSourceRefs(t, store, 10)
	setCursorCheckpointForTest(t, 1, time.Hour)
	interruptFamilyPass(t, store, KeySourceRefDocID, 4, 4, nil)
	if _, err := db.Exec(`UPDATE `+DerivedKeysTable+` SET owner_id = 'og_key_index mark g0 0000' WHERE canonical_id = ? AND key_name = ?`, derivedKeyCursorID, KeySourceRefDocID); err != nil {
		t.Fatal(err)
	}
	resumed := reopenDerivedStore(t, db, &head)
	var lines []string
	if err := resumed.ValidateDerivedKeys(ctx, DerivedKeyValidation{PageSize: 4, Logf: func(f string, a ...any) {
		lines = append(lines, fmt.Sprintf(f, a...))
	}}); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, KeySourceRefDocID+": progress cursor discarded") || !strings.Contains(joined, KeySourceRefDocID+": validated 10 rows") {
		t.Fatalf("a foreign cursor was not failed closed:\n%s", joined)
	}
	if _, _, ok := cursorRow(t, db, KeySourceRefDocID); ok {
		t.Fatal("the foreign cursor survived")
	}
	assertSideMatchesTruth(t, db)
	if identity, markHead, ok := markRow(t, db, KeySourceRefDocID); !ok || markHead != "head-1" || identity != derivedFamilyByName(KeySourceRefDocID).markIdentity() {
		t.Fatalf("mark after the failed-closed pass = %q %q %t", identity, markHead, ok)
	}
}

// Case 2c: a family withdrawn between restarts (a read tripwire's durable
// withdrawal) drops its progress cursor, so the next boot validates every row
// instead of resuming past the row that withdrew the family.
func TestWithdrawnFamilyDropsProgressCursor(t *testing.T) {
	t.Cleanup(SetModeForTest(WriterGateObserve))
	ctx := context.Background()
	db, store := openDerivedStore(t)
	head := "head-1"
	bindTestHead(store, &head)
	seedSourceRefs(t, store, 10)
	setCursorCheckpointForTest(t, 1, time.Hour)
	interruptFamilyPass(t, store, KeySourceRefDocID, 4, 4, nil)
	if _, _, ok := cursorRow(t, db, KeySourceRefDocID); !ok {
		t.Fatal("premise: no cursor after the interrupted pass")
	}
	store.derived.Invalidate(KeySourceRefDocID, "test: a tripwire")
	store.derived.dropMarkDurably(ctx, KeySourceRefDocID)
	if _, _, ok := cursorRow(t, db, KeySourceRefDocID); ok {
		t.Fatal("a withdrawal left the progress cursor")
	}
	resumed := reopenDerivedStore(t, db, &head)
	var lines []string
	if err := resumed.ValidateDerivedKeys(ctx, DerivedKeyValidation{PageSize: 4, Logf: func(f string, a ...any) {
		lines = append(lines, fmt.Sprintf(f, a...))
	}}); err != nil {
		t.Fatal(err)
	}
	if joined := strings.Join(lines, "\n"); !strings.Contains(joined, KeySourceRefDocID+": validated 10 rows") {
		t.Fatalf("the pass after a withdrawal did not validate all 10 rows:\n%s", joined)
	}
	if _, _, ok := cursorRow(t, db, KeySourceRefDocID); ok {
		t.Fatal("cursor left after the pass")
	}
	assertSideMatchesTruth(t, db)
}

// Case 2d: a maintained write that makes a row malformed (a head-neutral
// write that withdraws the family) deletes the progress cursor in its own
// transaction, so a restart cannot resume past the malformed row.
func TestMalformedMaintainedWriteDeletesProgressCursor(t *testing.T) {
	t.Cleanup(SetModeForTest(WriterGateObserve))
	ctx := context.Background()
	db, store := openDerivedStore(t)
	head := "head-1"
	bindTestHead(store, &head)
	at := time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC)
	var ids []string
	for i := 0; i < 10; i++ {
		id, err := BuildCanonicalID(commitmentRecordKind, "o1", fmt.Sprintf("k-%04d", i))
		if err != nil {
			t.Fatal(err)
		}
		body := mustJSON(map[string]any{"addressee": fmt.Sprintf("a%d", i%3)})
		if err := store.PutObject(ctx, keyedObj{id: id, kind: commitmentRecordKind, meta: map[string]any{}, body: body, at: at.Add(time.Duration(i) * time.Second)}.object(t)); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	setCursorCheckpointForTest(t, 1, time.Hour)
	interruptFamilyPass(t, store, KeyCommitmentAddressee, 4, 4, nil)
	if _, _, ok := cursorRow(t, db, KeyCommitmentAddressee); !ok {
		t.Fatal("premise: no cursor after the interrupted pass")
	}
	// A row below the cursor whose body is not JSON: Maintain stores the
	// derive_ok = false row and withdraws the family, and must take the cursor
	// with the mark.
	bad := keyedObj{id: ids[1], kind: commitmentRecordKind, meta: map[string]any{}, body: `not json`, at: at.Add(time.Hour)}
	if err := store.PutObject(ctx, bad.object(t)); err != nil {
		t.Fatalf("a malformed body write failed: %v", err)
	}
	if _, _, ok := cursorRow(t, db, KeyCommitmentAddressee); ok {
		t.Fatal("a malformed write left the progress cursor")
	}
	if rows := readSideRows(t, db); rows[ids[1]+"|"+KeyCommitmentAddressee].OK {
		t.Fatalf("premise: the malformed row is not marked derive_ok = false: %+v", rows[ids[1]+"|"+KeyCommitmentAddressee])
	}
	resumed := reopenDerivedStore(t, db, &head)
	var lines []string
	if err := resumed.ValidateDerivedKeys(ctx, DerivedKeyValidation{PageSize: 4, Logf: func(f string, a ...any) {
		lines = append(lines, fmt.Sprintf(f, a...))
	}}); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, KeyCommitmentAddressee+": validated 10 rows") {
		t.Fatalf("the pass after a malformed write did not validate all 10 rows:\n%s", joined)
	}
	if _, _, ok := markRow(t, db, KeyCommitmentAddressee); ok {
		t.Fatal("the pass stamped a mark over a malformed row")
	}
	if resumed.derived.readable(KeyCommitmentAddressee) {
		t.Fatal("the family became readable over a malformed row")
	}
}

// Case 3: maintained writes above and below the cursor across a restart (both
// head-neutral PutObject/DeleteObject and a head-moving transaction that
// stamps and advances the cursor) leave zero missed rows, zero re-derivations
// and an identical side table after the resumed pass.
func TestResumeWithWritesAboveAndBelowCursor(t *testing.T) {
	t.Cleanup(SetModeForTest(WriterGateObserve))
	ctx := context.Background()
	db, store := openDerivedStore(t)
	head := "head-1"
	bindTestHead(store, &head)
	at := time.Date(2026, 12, 23, 4, 0, 0, 0, time.UTC)
	ids := seedSourceRefs(t, store, 30)
	setCursorCheckpointForTest(t, 1, time.Hour)
	interruptFamilyPass(t, store, KeySourceRefDocID, 6, 12, nil)
	_, cur, ok := cursorRow(t, db, KeySourceRefDocID)
	if !ok || cur.Last != ids[11] || cur.Checked != 12 || cur.Head != "head-1" {
		t.Fatalf("cursor after 40%% = %+v (%t), want last %s checked 12 head head-1", cur, ok, ids[11])
	}

	idOf := func(suffix string) string {
		id, err := BuildCanonicalID(testSourceRefKind, "o1", suffix)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	newBelow, newAbove := idOf("k-0005b"), idOf("k-0012b")
	newBelowHead, newAboveHead := idOf("k-0003b"), idOf("k-0028b")
	put := func(id, docID string, when time.Time) {
		t.Helper()
		if err := store.PutObject(ctx, keyedObj{id: id, kind: testSourceRefKind, meta: map[string]any{"doc_id": docID}, body: `{}`, at: when}.object(t)); err != nil {
			t.Fatal(err)
		}
	}
	// Head-neutral maintained writes below and above the cursor.
	put(newBelow, "new-below", at.Add(time.Hour))
	put(newAbove, "new-above", at.Add(time.Hour))
	put(ids[2], "below-updated", at.Add(2*time.Hour))
	put(ids[20], "above-updated", at.Add(2*time.Hour))
	for _, id := range []string{ids[8], ids[25]} {
		if err := store.DeleteObject(ctx, id); err != nil {
			t.Fatal(err)
		}
	}

	// A head-moving maintained transaction: writes above and below, Maintain
	// / Drop in the same transaction, then StampMarks moves the head to
	// head-2 and advances the existing cursor with it.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	head = "head-2"
	write := func(id, docID string, when time.Time) {
		t.Helper()
		obj := keyedObj{id: id, kind: testSourceRefKind, meta: map[string]any{"doc_id": docID}, body: `{}`, at: when}.object(t)
		if _, err := WriteObjectTx(ctx, tx, obj); err != nil {
			t.Fatal(err)
		}
		store.derived.Maintain(ctx, tx, id, testSourceRefKind)
	}
	write(newBelowHead, "new-below-head", at.Add(3*time.Hour))
	write(newAboveHead, "new-above-head", at.Add(3*time.Hour))
	write(ids[1], "below-head-updated", at.Add(3*time.Hour))
	write(ids[21], "above-head-updated", at.Add(3*time.Hour))
	for _, id := range []string{ids[9], ids[26]} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM og_objects WHERE canonical_id = ?`, id); err != nil {
			t.Fatal(err)
		}
		store.derived.Drop(ctx, tx, id)
	}
	store.derived.StampMarks(ctx, tx)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	_, cur, ok = cursorRow(t, db, KeySourceRefDocID)
	if !ok || cur.Head != "head-2" || cur.Last != ids[11] || cur.Checked != 12 {
		t.Fatalf("cursor after a head-moving maintained write = %+v (%t), want last %s checked 12 head head-2", cur, ok, ids[11])
	}
	before := familySideRows(t, db, KeySourceRefDocID)

	resumed := reopenDerivedStore(t, db, &head)
	var lines []string
	if err := resumed.ValidateDerivedKeys(ctx, DerivedKeyValidation{PageSize: 6, Logf: func(f string, a ...any) {
		lines = append(lines, fmt.Sprintf(f, a...))
	}}); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, KeySourceRefDocID+": validation pass resumes at "+ids[11]) {
		t.Fatalf("the pass did not resume after the maintained writes:\n%s", joined)
	}
	// Above the cursor: 18 rows (original 18 less two deletes plus two inserts).
	if !strings.Contains(joined, KeySourceRefDocID+": validated 18 rows") {
		t.Fatalf("the resumed pass did not check exactly the 18 rows above the cursor:\n%s", joined)
	}
	if !strings.Contains(joined, "(0 re-derived, 0 orphans dropped") {
		t.Fatalf("the resumed pass re-derived or dropped rows maintained by the writers:\n%s", joined)
	}
	if _, _, ok := cursorRow(t, db, KeySourceRefDocID); ok {
		t.Fatal("the completed pass left its cursor")
	}
	if _, markHead, ok := markRow(t, db, KeySourceRefDocID); !ok || markHead != "head-2" {
		t.Fatalf("mark after the resumed pass = %q (%t), want head-2", markHead, ok)
	}
	after := familySideRows(t, db, KeySourceRefDocID)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("the resumed pass changed maintained key rows:\nbefore %v\nafter  %v", before, after)
	}
	assertSideMatchesTruth(t, db)
	for doc, want := range map[string]string{
		"new-below": newBelow, "new-above": newAbove,
		"new-below-head": newBelowHead, "new-above-head": newAboveHead,
		"below-updated": ids[2], "above-updated": ids[20],
		"below-head-updated": ids[1], "above-head-updated": ids[21],
	} {
		got, err := pageIDs(t, resumed, testSourceRefKind, "doc_id", doc, 10)
		if err != nil || !reflect.DeepEqual(got, []string{want}) {
			t.Fatalf("doc_id %q reads %v, %v; want [%s]", doc, got, err, want)
		}
	}
}

// Case 4: the progress sentinel row is never an equality/range read answer,
// never a stray or orphan to this binary's pass, and is cleaned up when the
// pass completes.
func TestProgressCursorIsNeverAReadAnswerOrAStray(t *testing.T) {
	t.Cleanup(SetModeForTest(WriterGateObserve))
	ctx := context.Background()
	db, store := openDerivedStore(t)
	head := "head-1"
	bindTestHead(store, &head)
	ids := seedSourceRefs(t, store, 10)
	// First pass validates the family and stamps its mark.
	if err := store.ValidateDerivedKeys(ctx, DerivedKeyValidation{PageSize: 4}); err != nil {
		t.Fatal(err)
	}
	// A second (periodic) pass is interrupted mid-way: the family stays
	// readable in memory, the mark is deleted at start, and a cursor exists.
	setCursorCheckpointForTest(t, 1, time.Hour)
	interruptFamilyPass(t, store, KeySourceRefDocID, 4, 4, nil)
	if !store.derived.Validated(KeySourceRefDocID) {
		t.Fatal("premise: the family is not readable during the interrupted second pass")
	}
	identity, cur, ok := cursorRow(t, db, KeySourceRefDocID)
	if !ok || cur.Last != ids[3] || cur.Head != "head-1" || identity != derivedFamilyByName(KeySourceRefDocID).markIdentity() {
		t.Fatalf("premise: cursor = %+v (%t), want a checkpoint at %s", cur, ok, ids[3])
	}
	var raw string
	if err := db.QueryRow(`SELECT content_hash FROM `+DerivedKeysTable+` WHERE canonical_id = ? AND key_name = ?`, derivedKeyCursorID, KeySourceRefDocID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"", derivedKeyCursorID, "head-1", raw, ids[3]} {
		before := sideCalls(store)
		got, err := pageIDs(t, store, testSourceRefKind, "doc_id", v, 50)
		if err != nil {
			t.Fatalf("doc_id %q: %v", v, err)
		}
		if sideCalls(store) == before {
			t.Fatalf("doc_id %q did not use the side table while the cursor existed", v)
		}
		for _, id := range got {
			if id == derivedKeyCursorID {
				t.Fatalf("doc_id %q returned the progress cursor", v)
			}
		}
	}
	fam := derivedFamilyByName(KeySourceRefDocID)
	lo, hi := derivedKeyRange(fam.Kind)
	strays, err := derivedStrayIDs(ctx, db, fam, lo, hi)
	if err != nil {
		t.Fatal(err)
	}
	if contains(strays, derivedKeyCursorID) {
		t.Fatalf("derivedStrayIDs returned the progress cursor: %v", strays)
	}

	// The next boot resumes from the cursor, its stray phase skips the
	// sentinel, and completion deletes it.
	resumed := reopenDerivedStore(t, db, &head)
	var lines []string
	if err := resumed.ValidateDerivedKeys(ctx, DerivedKeyValidation{PageSize: 4, Logf: func(f string, a ...any) {
		lines = append(lines, fmt.Sprintf(f, a...))
	}}); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, KeySourceRefDocID+": validation pass resumes at "+ids[3]) {
		t.Fatalf("the pass did not resume:\n%s", joined)
	}
	if strings.Contains(joined, "outside") {
		t.Fatalf("the pass saw the progress cursor as a stray:\n%s", joined)
	}
	if !strings.Contains(joined, "(0 re-derived, 0 orphans dropped") {
		t.Fatalf("the pass treated the progress cursor as an orphan:\n%s", joined)
	}
	if _, _, ok := cursorRow(t, db, KeySourceRefDocID); ok {
		t.Fatal("the completed pass left the progress cursor")
	}
	assertSideMatchesTruth(t, db)
}

// Case 4b: an older binary's pass (its stray query has no sentinel exclusion)
// finds the cursor outside the kind's range and drops it as an orphan.
func TestOlderPassDropsTheProgressCursorAsAnOrphan(t *testing.T) {
	t.Cleanup(SetModeForTest(WriterGateObserve))
	ctx := context.Background()
	db, store := openDerivedStore(t)
	head := "head-1"
	bindTestHead(store, &head)
	seedSourceRefs(t, store, 10)
	setCursorCheckpointForTest(t, 1, time.Hour)
	interruptFamilyPass(t, store, KeySourceRefDocID, 4, 4, nil)
	if _, _, ok := cursorRow(t, db, KeySourceRefDocID); !ok {
		t.Fatal("premise: no cursor after the interrupted pass")
	}
	fam := derivedFamilyByName(KeySourceRefDocID)
	lo, hi := derivedKeyRange(fam.Kind)
	rows, err := db.Query(`SELECT canonical_id FROM `+DerivedKeysTable+` WHERE key_name = ? AND (canonical_id <= ? OR canonical_id >= ?)`, fam.Name, lo, hi)
	if err != nil {
		t.Fatal(err)
	}
	var strays []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		strays = append(strays, id)
	}
	rows.Close()
	if !contains(strays, derivedKeyCursorID) {
		t.Fatalf("the older stray query finds %q, want the progress cursor", strays)
	}
	if _, _, dropped, _, err := store.validateIDs(ctx, fam, strays); err != nil || dropped != 1 {
		t.Fatalf("the older reconcile dropped %d (%v), want the progress cursor", dropped, err)
	}
	if _, _, ok := cursorRow(t, db, KeySourceRefDocID); ok {
		t.Fatal("the progress cursor survived the older stray reconcile")
	}
}

// Case 5: checkpoints are periodic, not one write per page.
func TestValidationCheckpointsPeriodicallyNotEveryPage(t *testing.T) {
	t.Cleanup(SetModeForTest(WriterGateObserve))
	ctx := context.Background()
	db, store := openDerivedStore(t)
	head := "head-1"
	bindTestHead(store, &head)
	seedSourceRefs(t, store, 10)
	setCursorCheckpointForTest(t, 2, time.Hour)
	checkpoints := 0
	store.derived.afterCheckpoint = func(name, last string, checked int64) {
		if name == KeySourceRefDocID {
			checkpoints++
		}
	}
	if err := store.ValidateDerivedKeys(ctx, DerivedKeyValidation{PageSize: 2}); err != nil {
		t.Fatal(err)
	}
	store.derived.afterCheckpoint = nil
	// 10 rows at 2 a page is 5 pages; the last page finishes the walk and
	// publishes, so checkpoints land after pages 2 and 4 only.
	if checkpoints != 2 {
		t.Fatalf("10 rows in 5 pages at a 2-page checkpoint interval wrote %d checkpoints, want 2", checkpoints)
	}
	if _, _, ok := cursorRow(t, db, KeySourceRefDocID); ok {
		t.Fatal("the completed pass left the progress cursor")
	}
	assertSideMatchesTruth(t, db)
}

// Case 6: a failed open-time TrustDerivedKeyMarks leaves any persisted cursor
// unverified, so StampMarks deletes it rather than laundering an older head
// onto a new head and letting the next pass skip an unmaintained row.
func TestDerivedKeyCursorNeverLaundersStaleHeadAfterFailedTrustRead(t *testing.T) {
	t.Cleanup(SetModeForTest(WriterGateObserve))
	ctx := context.Background()
	db, store := openDerivedStore(t)
	head := "head-1"
	bindTestHead(store, &head)
	ids := seedSourceRefs(t, store, 30)
	setCursorCheckpointForTest(t, 1, time.Hour)
	interruptFamilyPass(t, store, KeySourceRefDocID, 6, 12, nil)
	if _, cur, ok := cursorRow(t, db, KeySourceRefDocID); !ok || cur.Head != "head-1" || cur.Checked != 12 {
		t.Fatalf("premise: cursor after interrupt = %+v (%t)", cur, ok)
	}

	// Non-maintaining writer advances head to head-2 and drops a key row below
	// the cursor (inside the already-checked prefix ids[0..11]).
	head = "head-2"
	if _, err := db.ExecContext(ctx, `DELETE FROM og_key_index WHERE canonical_id = ? AND key_name = ?`, ids[2], KeySourceRefDocID); err != nil {
		t.Fatal(err)
	}

	// Reopen with a failed open-time TrustDerivedKeyMarks (cancelled ctx),
	// leaving the stale head-1 cursor in the table unverified.
	reopened := NewSQLStore(db)
	reopened.derived.tableReady.Store(true)
	reopened.derived.markDB.Store(db)
	bindTestHead(reopened, &head)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if trusted := reopened.TrustDerivedKeyMarks(cancelled); len(trusted) != 0 {
		t.Fatalf("failed trust read trusted %v", trusted)
	}
	if _, _, ok := cursorRow(t, db, KeySourceRefDocID); !ok {
		t.Fatal("premise: failed trust read should leave the stale row for StampMarks to reject")
	}

	// A maintained head-moving transaction advances to head-3 and calls
	// StampMarks. Because the cursor was never verified against the current
	// head in this process, StampMarks must delete it instead of laundering it.
	head = "head-3"
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	reopened.derived.StampMarks(ctx, tx)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, cur, ok := cursorRow(t, db, KeySourceRefDocID); ok {
		t.Fatalf("StampMarks laundered an unverified stale cursor onto head-3: %+v", cur)
	}

	// The next validation pass must walk all 30 rows and repair ids[2].
	var lines []string
	if err := reopened.ValidateDerivedKeys(ctx, DerivedKeyValidation{PageSize: 6, Logf: func(f string, a ...any) {
		lines = append(lines, fmt.Sprintf(f, a...))
	}}); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, KeySourceRefDocID+": validated 30 rows") {
		t.Fatalf("expected full 30-row pass after deleting unverified cursor:\n%s", joined)
	}
	if rows := readSideRows(t, db); !rows[ids[2]+"|"+KeySourceRefDocID].OK {
		t.Fatalf("missing key row %s was not repaired", ids[2])
	}
	assertSideMatchesTruth(t, db)
}
