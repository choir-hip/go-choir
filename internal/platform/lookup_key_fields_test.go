package platform

// Failure list for the two publication metadata lookups as lookup keys,
// written before the code:
//
//   L1  `source_doc_id` (image_editorial.go) and `merged_into`
//       (publication_merge.go) scan og_objects by a JSON comparison instead
//       of seeking a registered lookup key.
//   L2  Before and during a backfill a lookup must still answer from the
//       JSON comparison: a key row not yet written must never read as "no
//       match". The existing one-field-per-kind table and one global live flag
//       cannot express a new field that is not backfilled yet.
//   L3  The backfill must be restartable in bounded batches, hold no lock
//       across batches and not block writes or corpusd's boot.
//   L4  Answers must be the same before, during and after the backfill for
//       strings, numbers, long values sharing the 255-rune key prefix,
//       missing/null fields, multiple matches and limits; updates replace and
//       deletes remove the key rows.
//   L5  Seeks and primary-key pages of the new field keys use their own
//       primary key index, and an object lookup through them reads og_objects
//       by primary key.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func TestPublicationFieldLookupsUseKeysAndMatchJSONScan(t *testing.T) {
	store, _ := openTestPlatformStore(t)
	og := NewObjectGraphStore(store)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	long := "doc-" + strings.Repeat("ü", 400)
	longTwin := "doc-" + strings.Repeat("ü", 400) + "x"
	p1 := putTestObject(t, og, "choir.publication", "paper-owner", "", "p1", now.Add(-4*time.Hour), map[string]any{
		"publication_id": "pub-1", "source_doc_id": "doc-shared", "merged_into": "pub-surv",
	})
	p2 := putTestObject(t, og, "choir.publication", "paper-owner", "", "p2", now.Add(-3*time.Hour), map[string]any{
		"publication_id": "pub-2", "source_doc_id": "doc-shared",
	})
	p3 := putTestObject(t, og, "choir.publication", "paper-owner", "", "p3", now.Add(-2*time.Hour), map[string]any{
		"publication_id": "pub-3", "source_doc_id": long,
	})
	p3twin := putTestObject(t, og, "choir.publication", "paper-owner", "", "p3-twin", now.Add(-90*time.Minute), map[string]any{
		"publication_id": "pub-3-twin", "source_doc_id": longTwin,
	})
	p4 := putTestObject(t, og, "choir.publication", "paper-owner", "", "p4", now.Add(-time.Hour), map[string]any{
		"publication_id": "pub-4", "source_doc_id": 123,
	})
	putTestObject(t, og, "choir.publication", "paper-owner", "", "p5", now.Add(-30*time.Minute), map[string]any{
		"publication_id": "pub-5", "source_doc_id": nil,
	})
	p6 := putTestObject(t, og, "choir.publication", "paper-owner", "", "p6", now.Add(-10*time.Minute), map[string]any{
		"publication_id": "pub-6", "source_doc_id": "doc-other", "merged_into": "pub-surv",
	})

	for _, path := range []string{"$.source_doc_id", "$.merged_into", "$.publication_id"} {
		if !lookupKeyFor("choir.publication", path) {
			t.Fatalf("%s is not a registered lookup key", path)
		}
	}

	// Simulate a database before this migration: no field key rows and the
	// field keys not live. The legacy publication_id key stays live.
	if _, err := store.corpus().ExecContext(ctx, `DELETE FROM og_lookup_field_keys`); err != nil {
		t.Fatal(err)
	}
	store.clearExtraLookupKeysLive()

	check := func(field, value string, want []objectgraph.Object, wantShape, wantField string) {
		t.Helper()
		where, _, shape, none, err := og.metadataPredicate(ctx, "choir.publication", "$."+field, value)
		if err != nil {
			t.Fatalf("%s=%q: %v", field, value, err)
		}
		if shape != wantShape || (none && len(want) != 0) {
			t.Fatalf("%s=%q: shape=%q none=%v, want %q", field, value, shape, none, wantShape)
		}
		if wantField != "" && !none && !strings.Contains(where, "object_kind = ?") {
			t.Fatalf("%s=%q: predicate %q", field, value, where)
		}
		list, err := og.ListObjectsByMetadata(ctx, "choir.publication", "$."+field, value, 10)
		if err != nil {
			t.Fatalf("%s=%q list: %v", field, value, err)
		}
		if strings.Join(ids(list), ",") != strings.Join(ids(want), ",") {
			t.Fatalf("%s=%q: got %v want %v", field, value, ids(list), ids(want))
		}
	}

	// Before backfill: every new-field lookup still answers through the JSON
	// scan, including a field with no match.
	check("source_doc_id", "doc-shared", []objectgraph.Object{p2, p1}, "json_scan", "")
	check("source_doc_id", long, []objectgraph.Object{p3}, "json_scan", "")
	check("source_doc_id", longTwin, []objectgraph.Object{p3twin}, "json_scan", "")
	check("source_doc_id", "123", []objectgraph.Object{p4}, "json_scan", "")
	check("source_doc_id", "no-such-doc", nil, "json_scan", "")
	check("merged_into", "pub-surv", []objectgraph.Object{p6, p1}, "json_scan", "")
	check("merged_into", "no-such-pub", nil, "json_scan", "")
	// publication_id is an old registered key and still uses the old table.
	check("publication_id", "pub-1", []objectgraph.Object{p1}, "lookup_key", "publication_id")

	if err := store.ensureLookupKeys(ctx); err != nil {
		t.Fatalf("ensureLookupKeys: %v", err)
	}
	if !store.allLookupKeysLive() {
		t.Fatal("the lookup keys are not live after the backfill")
	}
	// After the backfill the same answers come through the field keys.
	check("source_doc_id", "doc-shared", []objectgraph.Object{p2, p1}, "lookup_key", "source_doc_id")
	check("source_doc_id", long, []objectgraph.Object{p3}, "lookup_key", "source_doc_id")
	check("source_doc_id", longTwin, []objectgraph.Object{p3twin}, "lookup_key", "source_doc_id")
	check("source_doc_id", "123", []objectgraph.Object{p4}, "lookup_key", "source_doc_id")
	check("source_doc_id", "no-such-doc", nil, "lookup_key", "source_doc_id")
	check("merged_into", "pub-surv", []objectgraph.Object{p6, p1}, "lookup_key", "merged_into")
	check("merged_into", "no-such-pub", nil, "lookup_key", "merged_into")
	check("publication_id", "pub-1", []objectgraph.Object{p1}, "lookup_key", "publication_id")

	// An update replaces the field keys.
	putTestObject(t, og, "choir.publication", "paper-owner", "", "p1", now.Add(time.Minute), map[string]any{
		"publication_id": "pub-1", "source_doc_id": "doc-changed", "merged_into": "pub-surv",
	})
	check("source_doc_id", "doc-shared", []objectgraph.Object{p2}, "lookup_key", "source_doc_id")
	check("source_doc_id", "doc-changed", []objectgraph.Object{p1}, "lookup_key", "source_doc_id")
	check("merged_into", "pub-surv", []objectgraph.Object{p1, p6}, "lookup_key", "merged_into")

	// A delete removes both the legacy and the field key rows.
	if err := og.DeleteObject(ctx, p2.CanonicalID); err != nil {
		t.Fatalf("DeleteObject: %v", err)
	}
	check("source_doc_id", "doc-shared", nil, "lookup_key", "source_doc_id")
	var n int
	if err := store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM og_lookup_field_keys WHERE canonical_id = ?`, p2.CanonicalID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("field keys after delete: %d %v", n, err)
	}
}

func TestLookupFieldBackfillIsBoundedRestartableAndNeverReadsHalfAsEmpty(t *testing.T) {
	store, _ := openTestPlatformStore(t)
	og := NewObjectGraphStore(store)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	var objs []objectgraph.Object
	for i := 0; i < 7; i++ {
		objs = append(objs, putTestObject(t, og, "choir.publication", "paper-owner", "", fmt.Sprintf("bf-%d", i), now.Add(time.Duration(i)*time.Minute), map[string]any{
			"publication_id": fmt.Sprintf("pub-bf-%d", i),
			"source_doc_id":  fmt.Sprintf("doc-bf-%d", i),
			"merged_into":    fmt.Sprintf("pub-surv-%d", i%3),
		}))
	}
	if _, err := store.corpus().ExecContext(ctx, `DELETE FROM og_lookup_field_keys`); err != nil {
		t.Fatal(err)
	}
	store.clearExtraLookupKeysLive()

	oldBatch, oldHook := lookupKeyBackfillBatch, lookupKeyBackfillAfterBatch
	t.Cleanup(func() { lookupKeyBackfillBatch, lookupKeyBackfillAfterBatch = oldBatch, oldHook })
	lookupKeyBackfillBatch = 2
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	batches := 0
	lookupKeyBackfillAfterBatch = func(kind, field string) {
		if kind == "choir.publication" && field == "source_doc_id" {
			batches++
			if batches == 1 {
				cancel()
			}
		}
	}
	if err := store.ensureLookupKeys(runCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted ensureLookupKeys err = %v, want context.Canceled", err)
	}
	if store.lookupKeyLiveFor("choir.publication", "source_doc_id") || store.lookupKeyLiveFor("choir.publication", "merged_into") {
		t.Fatal("an interrupted key backfill marked its field live")
	}
	// The last object was not in the first batch; before the restart its
	// lookup must still find it through the JSON scan, never as no match.
	last := objs[len(objs)-1]
	list, err := og.ListObjectsByMetadata(ctx, "choir.publication", "$.source_doc_id", "doc-bf-6", 10)
	if err != nil || len(list) != 1 || list[0].CanonicalID != last.CanonicalID {
		t.Fatalf("half-filled source_doc_id lookup = %v %v, want %s", ids(list), err, last.CanonicalID)
	}
	_, _, shape, _, err := og.metadataPredicate(ctx, "choir.publication", "$.source_doc_id", "doc-bf-6")
	if err != nil || shape != "json_scan" {
		t.Fatalf("half-filled predicate shape = %q %v, want json_scan", shape, err)
	}

	lookupKeyBackfillAfterBatch = nil
	if err := store.ensureLookupKeys(ctx); err != nil {
		t.Fatalf("restart ensureLookupKeys: %v", err)
	}
	if !store.allLookupKeysLive() {
		t.Fatal("keys are not live after the restart completed")
	}
	_, _, shape, _, err = og.metadataPredicate(ctx, "choir.publication", "$.source_doc_id", "doc-bf-6")
	if err != nil || shape != "lookup_key" {
		t.Fatalf("completed predicate shape = %q %v, want lookup_key", shape, err)
	}
	list, err = og.ListObjectsByMetadata(ctx, "choir.publication", "$.source_doc_id", "doc-bf-6", 10)
	if err != nil || len(list) != 1 || list[0].CanonicalID != last.CanonicalID {
		t.Fatalf("completed source_doc_id lookup = %v %v, want %s", ids(list), err, last.CanonicalID)
	}
	list, err = og.ListObjectsByMetadata(ctx, "choir.publication", "$.merged_into", "pub-surv-0", 10)
	if err != nil || len(list) != 3 {
		t.Fatalf("completed merged_into lookup = %v %v, want 3", ids(list), err)
	}
	var keyRows int
	if err := store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM og_lookup_field_keys`).Scan(&keyRows); err != nil || keyRows < 14 {
		t.Fatalf("field key rows = %d %v, want at least 14", keyRows, err)
	}
}

func TestLookupFieldBackfillHoldsNoLockBetweenBatchesAndWritesProceed(t *testing.T) {
	store, _ := openTestPlatformStore(t)
	og := NewObjectGraphStore(store)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	for i := 0; i < 6; i++ {
		putTestObject(t, og, "choir.publication", "paper-owner", "", fmt.Sprintf("lock-%d", i), now.Add(time.Duration(i)*time.Minute), map[string]any{
			"publication_id": fmt.Sprintf("pub-lock-%d", i), "source_doc_id": fmt.Sprintf("doc-lock-%d", i),
		})
	}
	if _, err := store.corpus().ExecContext(ctx, `DELETE FROM og_lookup_field_keys`); err != nil {
		t.Fatal(err)
	}
	store.clearExtraLookupKeysLive()

	oldBatch, oldHook := lookupKeyBackfillBatch, lookupKeyBackfillAfterBatch
	t.Cleanup(func() { lookupKeyBackfillBatch, lookupKeyBackfillAfterBatch = oldBatch, oldHook })
	lookupKeyBackfillBatch = 2
	reached := make(chan struct{})
	release := make(chan struct{})
	var once, releaseOnce sync.Once
	lookupKeyBackfillAfterBatch = func(kind, field string) {
		if kind == "choir.publication" && field == "source_doc_id" {
			once.Do(func() {
				close(reached)
				<-release
			})
		}
	}
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	done := make(chan error, 1)
	go func() { done <- store.ensureLookupKeys(ctx) }()
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("backfill did not reach its first batch boundary")
	}

	// Between batches no transaction or table lock is held: a write and a
	// read complete while the backfill is paused.
	writeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	id, err := objectgraph.BuildCanonicalID("choir.publication", "paper-owner", "during-backfill")
	if err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(map[string]any{"publication_id": "pub-during", "source_doc_id": "doc-during"})
	if err := og.PutObject(writeCtx, objectgraph.Object{
		CanonicalID: id, ObjectKind: "choir.publication", OwnerID: "paper-owner", ContentHash: "h", Metadata: meta,
		CreatedAt: now.Add(time.Hour), UpdatedAt: now.Add(time.Hour),
	}); err != nil {
		t.Fatalf("write during backfill did not proceed: %v", err)
	}
	var n int
	if err := store.corpus().QueryRowContext(writeCtx, `SELECT COUNT(*) FROM og_lookup_field_keys WHERE canonical_id = ? AND lookup_field = 'source_doc_id' AND lookup_key = 'doc-during'`, id).Scan(&n); err != nil || n != 1 {
		t.Fatalf("key written during backfill = %d %v, want 1", n, err)
	}
	list, err := og.ListObjectsByMetadata(writeCtx, "choir.publication", "$.source_doc_id", "doc-during", 5)
	if err != nil || len(list) != 1 || list[0].CanonicalID != id {
		t.Fatalf("lookup during backfill = %v %v, want the new object", ids(list), err)
	}

	releaseOnce.Do(func() { close(release) })
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ensureLookupKeys: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("backfill did not finish after release")
	}
	if !store.allLookupKeysLive() {
		t.Fatal("keys not live after backfill")
	}
	list, err = og.ListObjectsByMetadata(ctx, "choir.publication", "$.source_doc_id", "doc-during", 5)
	if err != nil || len(list) != 1 || list[0].CanonicalID != id {
		t.Fatalf("lookup after backfill = %v %v, want the new object", ids(list), err)
	}
}

func TestPublicationFieldLookupKeyPlansUseTheirPrimaryKeyIndex(t *testing.T) {
	store, _ := openTestPlatformStore(t)
	og := NewObjectGraphStore(store)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	for i := 0; i < 30; i++ {
		putTestObject(t, og, "choir.publication", "paper-owner", "", fmt.Sprintf("plan-%d", i), now.Add(time.Duration(i)*time.Minute), map[string]any{
			"publication_id": fmt.Sprintf("pub-plan-%d", i),
			"source_doc_id":  fmt.Sprintf("doc-plan-%d", i%5),
			"merged_into":    "pub-survivor",
		})
	}
	db := store.corpus()
	assertPlanIndex(t, "field lookup key seek",
		explainPlan(t, db, lookupFieldKeySeekSQL, "choir.publication", "source_doc_id", "doc-plan-1", ogLookupKeyMaxIDs),
		"og_lookup_field_keys_pkey")
	assertPlanIndex(t, "field lookup key page",
		explainPlan(t, db, lookupFieldKeyPageSQL, "choir.publication", "source_doc_id", "doc-plan-1", "", 50),
		"og_lookup_field_keys_pkey")
	where, args, shape, none, err := og.metadataPredicate(ctx, "choir.publication", "$.source_doc_id", "doc-plan-1")
	if err != nil || none || shape != "lookup_key" {
		t.Fatalf("metadataPredicate = %q none=%v err=%v, want lookup_key", shape, none, err)
	}
	assertPlanIndex(t, "objects named by a field key",
		explainPlan(t, db, `SELECT canonical_id FROM og_objects WHERE `+where+` ORDER BY updated_at DESC LIMIT 1`, args...),
		"og_objects_pkey")
}
