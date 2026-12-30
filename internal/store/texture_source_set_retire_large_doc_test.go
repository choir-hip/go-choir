package store

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/dbx/dbxplan"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list for K23-B2 large-document source_ref retirement in bounded
// revision batches via source_ref.texture_revision_id, written before code:
//  1. Revision-indexed SQL queries (RefsByRev, RevRefCount, RevUnindexedProbe,
//     RevBadKeyProbe) scan og_objects/og_key_index or use TEMP B-TREE instead
//     of seeking COVERING INDEX idx_og_key_index_lookup / idx_og_key_index_bad.
//  2. A multi-revision large document (> MaxDocRefs total refs, each revision
//     <= MaxRevRefs) is still skipped forever as doc_too_large instead of
//     retiring across bounded passes and ops with O(target_rev_refs) reads.
//  3. Large-doc retirement deletes choir.source_entity rows, deletes untouched
//     sibling revisions' source_ref rows, stamps a v2 marker on a sibling
//     revision that fails parity, breaks v2 reader answers, or blocks normal
//     sibling revisions when one single revision exceeds MaxRevRefs (rev_too_large).
//  4. Live apply (validated doc_id + texture_revision_id) diverges from replay
//     with doc_id only, replay with both keys, or unvalidated legacy replay —
//     including when an unrelated document holds a NULL/non-text/empty
//     texture_revision_id row (must fall back cleanly to doc_id without
//     sparing unrelated documents).
//  5. While source_ref.texture_revision_id is unvalidated, large docs still
//     bypass the doc_too_large safety guard instead of deferring cleanly while
//     normal docs drain; or validateSourceRefKeysForReplay fails to validate
//     source_ref.texture_revision_id when source_ref.doc_id is already valid.
//  6. An all-spared large document causes FindCandidatesDerived to scan
//     unboundedly in a single pass instead of respecting MaxCandidateScanRows
//     and resuming via the persisted cursor.
//  7. Large-doc retirement + bounded incremental vacuum on an auto_vacuum=2
//     store fails to physically shrink state.db, breaks PRAGMA integrity_check,
//     or changes SQLiteStateExtractor SchemaHash/TableSchemas.

func TestTextureSourceSetRetireRevIndexPlansUseCoveringIndexes(t *testing.T) {
	withRetireKnobs(t)
	s := openTestStore(t)

	revCountQ, revCountArgs := textureSourceSetRetireRevRefCountSQL()
	revCountArgs[1], revCountArgs[2] = "rev-1", 50001
	revCountPlan := dbxplan.Plan(t, s.db, revCountQ, revCountArgs...)
	t.Logf("rev ref count plan: %s", revCountPlan)
	if !strings.Contains(revCountPlan, "COVERING INDEX idx_og_key_index_lookup") {
		t.Fatalf("F1: rev ref count plan missing COVERING INDEX idx_og_key_index_lookup: %s", revCountPlan)
	}
	if !strings.Contains(revCountQ, "LIMIT ?") {
		t.Fatalf("F1: rev ref count query missing LIMIT ?: %s", revCountQ)
	}

	refsRevQ, refsRevArgs := textureSourceSetRetireRefsByRevSQL("rev-1", map[string]bool{"doc-a": true})
	refsRevPlan := dbxplan.BodyByRowid(t, s.db, "b", refsRevQ, refsRevArgs...)
	t.Logf("refs by rev plan: %s", refsRevPlan)
	if !strings.Contains(refsRevPlan, "COVERING INDEX idx_og_key_index_lookup") {
		t.Fatalf("F1: refs by rev plan missing COVERING INDEX idx_og_key_index_lookup: %s", refsRevPlan)
	}
	if !strings.Contains(refsRevPlan, "idx_og_objects_kind_id") {
		t.Fatalf("F1: refs by rev plan missing idx_og_objects_kind_id: %s", refsRevPlan)
	}
	if strings.Contains(strings.ToUpper(refsRevPlan), "SCAN OG_OBJECTS") ||
		strings.Contains(strings.ToUpper(refsRevPlan), "SCAN OG_KEY_INDEX") ||
		strings.Contains(strings.ToUpper(refsRevPlan), "TEMP B-TREE") {
		t.Fatalf("F1: refs by rev plan scans or uses TEMP B-TREE: %s", refsRevPlan)
	}
	if !strings.HasPrefix(refsRevPlan, "SEARCH k ") {
		t.Fatalf("F1: refs by rev plan does not drive from key index: %s", refsRevPlan)
	}

	unRevQ, unRevArgs := textureSourceSetRetireRevUnindexedProbeSQL()
	unRevPlan := dbxplan.Plan(t, s.db, unRevQ, unRevArgs...)
	t.Logf("rev unindexed probe plan: %s", unRevPlan)
	if !strings.Contains(unRevPlan, "idx_og_key_index_lookup") || !strings.Contains(unRevQ, "LIMIT ?") {
		t.Fatalf("F1: rev unindexed probe not bounded indexed LIMIT ?: %s\n%s", unRevPlan, unRevQ)
	}

	badRevQ, badRevArgs := textureSourceSetRetireRevBadKeyProbeSQL()
	badRevPlan := dbxplan.Plan(t, s.db, badRevQ, badRevArgs...)
	t.Logf("rev bad key probe plan: %s", badRevPlan)
	if !strings.Contains(badRevPlan, "idx_og_key_index_bad") || !strings.Contains(badRevQ, "LIMIT ?") {
		t.Fatalf("F1: rev bad key probe not bounded indexed LIMIT ?: %s\n%s", badRevPlan, badRevQ)
	}
}

func TestTextureSourceSetRetireLargeDocInBoundedRevisionBatchesAndReplayParity(t *testing.T) {
	withRetireKnobs(t)
	// Configure tight caps to model a mega-doc (> MaxDocRefs total refs) made
	// of multiple normal revisions (<= MaxRevRefs each), plus one parity-bad
	// sibling revision and one single oversized revision (> MaxRevRefs).
	textureSourceSetRetireMaxDocRefs = 10
	textureSourceSetRetireMaxRevRefs = 5
	textureSourceSetRetireMaxRefsPerPass = 8
	textureSourceSetRetireMaxRefsPerOp = 4

	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")
	b := projectedEntity("src-b", "https://example.com/b")

	// Seed all revisions through the real tape onto start.InitialDocument.DocID
	// so ReconstructInto replays every revision, source_ref, source_entity, and
	// retirement op identically from genesis.
	retirableRevs := make([]string, 6)
	beforeAnswers := make(map[string]any, 6)
	for i := 0; i < 6; i++ {
		revID := fmt.Sprintf("rev-ok-%02d", i)
		retirableRevs[i] = revID
		textureRetireSeedRevision(t, s, start, caller, revID,
			fmt.Sprintf("Revision %d.", i), []texturedoc.SourceEntity{a, b}, []string{"src-a", "src-b", "src-a"}, caller.RunID, nil)
		beforeAnswers[revID] = textureRetireReaderAnswers(t, s, start, revID, nil)
	}
	// 1 parity-bad sibling revision (3 refs) — add an extra non-derivable
	// metadata field in its tape batch so live and replay both see the exact
	// same parity failure and spare this revision completely.
	badRevID := "rev-bad-parity"
	textureRetireSeedRevision(t, s, start, caller, badRevID,
		"Bad parity.", []texturedoc.SourceEntity{a}, []string{"src-a", "src-a", "src-a"}, caller.RunID,
		func(rev types.Revision, batch *TextureSourceGraphWriteSet) error {
			rec := batch.SourceRefs[0]
			var meta map[string]any
			if err := json.Unmarshal(rec.Metadata, &meta); err != nil {
				return err
			}
			meta["legacy_writer_note"] = "not derivable"
			raw, err := json.Marshal(meta)
			if err != nil {
				return err
			}
			rec.Metadata = raw
			rec.VersionID, rec.ContentHash = "", ""
			normalized, err := normalizeTextureSourceRefGraphRecord(rec, rev, rev.CreatedAt)
			if err != nil {
				return err
			}
			batch.SourceRefs[0] = normalized
			return nil
		})
	// 1 single oversized revision (7 refs > MaxRevRefs=5) in the SAME mega-doc.
	giantRevID := "rev-giant-single"
	textureRetireSeedRevision(t, s, start, caller, giantRevID,
		"Giant rev.", []texturedoc.SourceEntity{a}, []string{"src-a", "src-a", "src-a", "src-a", "src-a", "src-a", "src-a"}, caller.RunID, nil)

	// Total refs in this single document: 18 + 3 + 7 = 28 refs (2.8x MaxDocRefs=10).
	refsBefore, entitiesBefore := sourceRowCount(t, s, owner, computer)
	if refsBefore != 28 || entitiesBefore == 0 {
		t.Fatalf("seeded counts = %d refs, %d entities; want 28 refs and >0 entities", refsBefore, entitiesBefore)
	}
	witnessSchemaBefore := textureReplayWitness(t, s).SchemaHash
	validateTextureRetireDerivedKeys(t, s)

	// Observe scan counts: each ref query inside planner/apply MUST read ONLY
	// the target revision's refs (3 rows per rev), NEVER all 28 doc rows.
	maxSingleRefQueryRows := 0
	oldHook := textureRetireScanHook
	textureRetireScanHook = func(phase string, rows int) {
		if phase == "refs" && rows > maxSingleRefQueryRows {
			maxSingleRefQueryRows = rows
		}
	}
	t.Cleanup(func() { textureRetireScanHook = oldHook })

	out := captureRetireLog(t)
	ops, passes, err := s.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), time.Millisecond, nil)
	if err != nil {
		t.Fatalf("RetireTextureSourceSetsBacklog: %v\n%s", err, out)
	}
	logText := out.String()
	// With MaxRefsPerOp=4 and 3 refs/rev, each of the 6 retirable revisions
	// packs into its own 1-revision op (6 ops total across multiple passes).
	if ops != 6 || passes < 2 {
		t.Fatalf("F2: ops=%d passes=%d, want 6 ops across >=2 passes\n%s", ops, passes, logText)
	}
	if !strings.Contains(logText, "stopped=end") {
		t.Fatalf("F2: drain did not reach end:\n%s", logText)
	}
	if strings.Contains(logText, "doc_too_large:") {
		t.Fatalf("F2: large multi-rev doc was unexpectedly skipped as doc_too_large:\n%s", logText)
	}
	if !strings.Contains(logText, "rev_too_large:1") {
		t.Fatalf("F3: single oversized revision was not reported as rev_too_large:1:\n%s", logText)
	}
	// F2 O(batch) scan proof: every single refs query read <= 3 rows (one
	// revision), never the 28-row document.
	if maxSingleRefQueryRows != 3 {
		t.Fatalf("F2: maxSingleRefQueryRows = %d, want 3 (must not scan whole 28-row doc)", maxSingleRefQueryRows)
	}

	// F3 preservation checks:
	// - All 6 retirable revisions' 18 refs deleted; 3 (bad parity) + 7 (giant) = 10 refs remain.
	// - ZERO source_entity rows deleted.
	// - Every retired revision answers identically through v2 readers.
	refsAfter, entitiesAfter := sourceRowCount(t, s, owner, computer)
	if refsAfter != 10 {
		t.Fatalf("F3: remaining refs = %d, want 10 (3 bad-parity + 7 rev_too_large)", refsAfter)
	}
	if entitiesAfter != entitiesBefore {
		t.Fatalf("F3: source_entity count changed: %d -> %d (entities must never be deleted)", entitiesBefore, entitiesAfter)
	}
	for _, revID := range retirableRevs {
		cid, _ := lifecycleCanonicalID(ogKindTexRev, owner, computer, revID)
		obj, found, err := loadTextureSourceSetRetireRevision(ctx, s.db, cid)
		if err != nil || !found {
			t.Fatalf("load retired rev %s: found=%v err=%v", revID, found, err)
		}
		m, err := parseTextureSourceSetMarker(obj.Metadata)
		if err != nil || !m.Present || m.Version != textureSourceSetVersion2 {
			t.Fatalf("F2: retired rev %s missing v2 marker: %+v err=%v", revID, m, err)
		}
		after := textureRetireReaderAnswers(t, s, start, revID, nil)
		if !reflect.DeepEqual(after, beforeAnswers[revID]) {
			t.Fatalf("F3: reader answers changed after large-doc retirement for %s", revID)
		}
	}
	for _, untouchedRev := range []string{badRevID, giantRevID} {
		cid, _ := lifecycleCanonicalID(ogKindTexRev, owner, computer, untouchedRev)
		obj, found, err := loadTextureSourceSetRetireRevision(ctx, s.db, cid)
		if err != nil || !found {
			t.Fatalf("load untouched rev %s: found=%v err=%v", untouchedRev, found, err)
		}
		m, err := parseTextureSourceSetMarker(obj.Metadata)
		if err != nil {
			t.Fatalf("parse marker for %s: %v", untouchedRev, err)
		}
		if m.Present && m.Version == textureSourceSetVersion2 {
			t.Fatalf("F3: untouched rev %s was stamped with v2 marker", untouchedRev)
		}
	}
	// Verify both derived-key families for remaining refs equal 10 (no orphans).
	for _, fam := range []string{objectgraph.KeySourceRefDocID, objectgraph.KeySourceRefRevisionID} {
		var keyCnt int
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM og_key_index WHERE key_name = ? AND canonical_id NOT IN ('', 'og_key_index/cursor')`,
			fam,
		).Scan(&keyCnt); err != nil || keyCnt != 10 {
			t.Fatalf("F3: %s remaining key rows = %d (err=%v), want 10", fam, keyCnt, err)
		}
	}

	// F4, F5, F7: SchemaHash unchanged, AND full tape replay from genesis via
	// (a) both keys validated, (b) doc_id only pre-validated (proving
	// validateSourceRefKeysForReplay validates KeySourceRefRevisionID once),
	// and (c) unvalidated legacy scan (replayKeysTried pre-set so legacy runs)
	// ALL produce the bit-for-bit identical witness as live.
	liveW := textureReplayWitness(t, s)
	if liveW.SchemaHash != witnessSchemaBefore {
		t.Fatalf("F7: SchemaHash drifted: %s -> %s", witnessSchemaBefore, liveW.SchemaHash)
	}
	for _, mode := range []string{"both_keys", "doc_only_triggers_rev_validate", "unvalidated_legacy"} {
		t.Run("replay_"+mode, func(t *testing.T) {
			replay := openProjectStore(t)
			var once bool
			proj := &retireReplaySeedProjection{
				Store: replay,
				beforeRetire: func() {
					if once {
						return
					}
					once = true
					switch mode {
					case "both_keys":
						validateTextureRetireDerivedKeys(t, replay)
					case "doc_only_triggers_rev_validate":
						validateTextureRetireDerivedKeys(t, replay)
						replay.derivedKeys().Invalidate(objectgraph.KeySourceRefRevisionID, "test: pre-upgrade snapshot")
					case "unvalidated_legacy":
						replay.replayKeysTried.Store(true)
					}
				},
			}
			if err := h.appender.ReconstructInto(ctx, proj); err != nil {
				t.Fatalf("replay %s: %v", mode, err)
			}
			if mode == "doc_only_triggers_rev_validate" && !replay.textureSourceSetRetireRevKeysValidated() {
				t.Fatalf("F5: validateSourceRefKeysForReplay did not validate %s when only %s was valid",
					objectgraph.KeySourceRefRevisionID, objectgraph.KeySourceRefDocID)
			}
			replayW := textureReplayWitness(t, replay)
			if liveW.SchemaHash != replayW.SchemaHash || liveW.ContentRoot != replayW.ContentRoot || !reflect.DeepEqual(liveW.Tables, replayW.Tables) {
				t.Fatalf("F4: replay %s witness differs from live:\n  live:   schema=%s root=%s\n  replay: schema=%s root=%s",
					mode, liveW.SchemaHash, liveW.ContentRoot, replayW.SchemaHash, replayW.ContentRoot)
			}
		})
	}
}

func TestTextureSourceSetRetireRevIndexReplayParityWithUnrelatedNullRevRow(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()

	// Build ONE tape harness with:
	//  - doc-target (2 retirable revisions x 3 refs = 6 refs on start.InitialDocument.DocID)
	//  - doc-other (1 source_ref row with valid doc_id="doc-other" but NULL texture_revision_id!)
	// Verify that live apply AND all three replay modes (both keys, doc_id key
	// only, unvalidated legacy) produce the BIT-FOR-BIT IDENTICAL full witness
	// (SchemaHash, ContentRoot, Tables) and retire doc-target cleanly without
	// letting doc-other's NULL rev key spare doc-target or cause divergence.
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")
	textureRetireSeedRevision(t, s, start, caller, "rev-t-1",
		"Target 1.", []texturedoc.SourceEntity{a}, []string{"src-a", "src-a", "src-a"}, caller.RunID, nil)
	textureRetireSeedRevision(t, s, start, caller, "rev-t-2",
		"Target 2.", []texturedoc.SourceEntity{a}, []string{"src-a", "src-a", "src-a"}, caller.RunID, nil)

	now := time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC)
	insertUnrelatedNullRevRow := func(st *Store) {
		t.Helper()
		t.Cleanup(objectgraph.SetModeForTest(objectgraph.WriterGateObserve))
		badObj := objectgraph.Object{
			CanonicalID: "obj:choir.source_ref:owner-x:null-rev-other-doc",
			ObjectKind:  TextureSourceRefObjectKind,
			OwnerID:     owner,
			ComputerID:  computer,
			VersionID:   "v1",
			ContentHash: "h-null-rev",
			Body:        []byte(`{"canonical_id":"null-rev","doc_id":"doc-other"}`),
			Metadata:    json.RawMessage(`{"doc_id":"doc-other"}`),
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		if err := st.ogStore.PutObject(ctx, badObj); err != nil {
			t.Fatal(err)
		}
	}
	insertUnrelatedNullRevRow(s)
	validateTextureRetireDerivedKeys(t, s)

	// Confirm the unrelated NULL-rev row does NOT disable large-doc rev-index
	// retirement for clean doc-target (RefsByRevSQL reads 3 rows per rev, not 6).
	maxRefRows := 0
	oldHook := textureRetireScanHook
	textureRetireScanHook = func(phase string, rows int) {
		if phase == "refs" && rows > maxRefRows {
			maxRefRows = rows
		}
	}
	t.Cleanup(func() { textureRetireScanHook = oldHook })

	cid1, _ := lifecycleCanonicalID(ogKindTexRev, owner, computer, "rev-t-1")
	cid2, _ := lifecycleCanonicalID(ogKindTexRev, owner, computer, "rev-t-2")
	entries := []computerevent.TextureSourceSetRetireEntry{
		{RevisionCanonicalID: cid1, RunID: caller.RunID},
		{RevisionCanonicalID: cid2, RunID: caller.RunID},
	}
	if entries[0].RevisionCanonicalID > entries[1].RevisionCanonicalID {
		entries[0], entries[1] = entries[1], entries[0]
	}
	opBody, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
		Revisions:             entries,
		Reason:                "replay parity check",
		AcceptEarlierRowTimes: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: opBody,
	}}); err != nil {
		t.Fatalf("live apply: %v", err)
	}
	if maxRefRows != 3 {
		t.Fatalf("F4: maxRefRows = %d, want 3 (unrelated NULL rev row must not disable RefsByRevSQL on clean doc)", maxRefRows)
	}
	textureRetireScanHook = nil
	refsLeft, _ := sourceRowCount(t, s, owner, computer)
	if refsLeft != 1 {
		t.Fatalf("F4: live refsLeft = %d, want 1 (doc-other untouched, 6 doc-target refs retired)", refsLeft)
	}
	liveW := textureReplayWitness(t, s)

	for _, mode := range []string{"both_keys", "doc_key_only", "unvalidated_legacy"} {
		t.Run(mode, func(t *testing.T) {
			replay := openProjectStore(t)
			var once bool
			proj := &retireReplaySeedProjection{
				Store: replay,
				beforeRetire: func() {
					if once {
						return
					}
					once = true
					insertUnrelatedNullRevRow(replay)
					switch mode {
					case "both_keys":
						validateTextureRetireDerivedKeys(t, replay)
					case "doc_key_only":
						validateTextureRetireDerivedKeys(t, replay)
						replay.derivedKeys().Invalidate(objectgraph.KeySourceRefRevisionID, "test: doc key only")
						replay.replayKeysTried.Store(true)
					case "unvalidated_legacy":
						replay.replayKeysTried.Store(true)
					}
				},
			}
			if err := h.appender.ReconstructInto(ctx, proj); err != nil {
				t.Fatalf("%s: ReconstructInto: %v", mode, err)
			}
			replayW := textureReplayWitness(t, replay)
			if liveW.SchemaHash != replayW.SchemaHash || liveW.ContentRoot != replayW.ContentRoot || !reflect.DeepEqual(liveW.Tables, replayW.Tables) {
				t.Fatalf("F4: replay %s diverged from live:\n  live:   schema=%s root=%s\n  replay: schema=%s root=%s",
					mode, liveW.SchemaHash, liveW.ContentRoot, replayW.SchemaHash, replayW.ContentRoot)
			}
		})
	}
}

func TestTextureSourceSetRetireFallbackDocTooLargeWhenRevKeyUnvalidated(t *testing.T) {
	withRetireKnobs(t)
	textureSourceSetRetireMaxDocRefs = 5
	textureSourceSetRetireMaxRevRefs = 50
	textureSourceSetRetireMaxRefsPerPass = 50

	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")

	// doc-a-large has 3 revisions x 3 refs = 9 refs (> MaxDocRefs=5, each rev=3 <= MaxRevRefs=50).
	for i := 0; i < 3; i++ {
		textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-a-large", fmt.Sprintf("rev-large-%d", i), caller.RunID,
			"Large.", []texturedoc.SourceEntity{a}, []string{"src-a", "src-a", "src-a"})
	}
	textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-b-small", "rev-small-0", caller.RunID,
		"Small.", []texturedoc.SourceEntity{a}, []string{"src-a", "src-a"})

	// Validate doc_id only, leave texture_revision_id unvalidated -> MUST skip
	// doc-a-large with doc_too_large and drain doc-b-small safely.
	validateTextureRetireDerivedKeys(t, s)
	s.derivedKeys().Invalidate(objectgraph.KeySourceRefRevisionID, "test: simulate pre-backfill boot")

	out := captureRetireLog(t)
	ops, _, err := s.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), time.Millisecond, nil)
	if err != nil || ops != 1 {
		t.Fatalf("F5: unvalidated rev key backlog = %d ops, %v; want 1\n%s", ops, err, out)
	}
	if !strings.Contains(out.String(), "doc_too_large:1") {
		t.Fatalf("F5: expected doc_too_large:1 while rev key unvalidated:\n%s", out)
	}
	if refs, _ := sourceRowCount(t, s, owner, computer); refs != 9 {
		t.Fatalf("F5: remaining refs = %d, want 9 (large doc deferred until rev key validated)", refs)
	}

	// Now validate texture_revision_id online -> doc-a-large retires completely.
	if err := s.ValidateDerivedKeys(ctx, objectgraph.DerivedKeyValidation{PageSize: 64, OnlyNeeded: true}); err != nil {
		t.Fatalf("ValidateDerivedKeys(OnlyNeeded): %v", err)
	}
	ops2, _, err := s.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), time.Millisecond, nil)
	if err != nil || ops2 == 0 {
		t.Fatalf("F5: post-validation backlog = %d ops, %v; want >0", ops2, err)
	}
	if refs, _ := sourceRowCount(t, s, owner, computer); refs != 0 {
		t.Fatalf("F5: remaining refs after rev key validation = %d, want 0", refs)
	}
}

func TestTextureSourceSetRetireAllSparedLargeDocBoundedCandidateScan(t *testing.T) {
	withRetireKnobs(t)
	textureSourceSetRetireMaxDocRefs = 4
	textureSourceSetRetireMaxRevRefs = 50
	textureSourceSetRetireMaxRefsPerPass = 50
	textureSourceSetRetireCandidatePage = 4
	textureSourceSetRetireMaxCandidateScanRows = 8

	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")

	for i := 0; i < 4; i++ {
		revID := fmt.Sprintf("rev-spared-%d", i)
		textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-spared-mega", revID, caller.RunID,
			"Spared.", []texturedoc.SourceEntity{a}, []string{"src-a", "src-a", "src-a", "src-a"})
		cid, _ := lifecycleCanonicalID(ogKindTexRev, owner, computer, revID)
		s.textureSourceSetRetire.add(cid)
	}
	textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-z-after", "rev-after-0", caller.RunID,
		"After.", []texturedoc.SourceEntity{a}, []string{"src-a", "src-a"})
	validateTextureRetireDerivedKeys(t, s)

	candRowsPass1 := 0
	oldHook := textureRetireScanHook
	textureRetireScanHook = func(phase string, rows int) {
		if phase == "candidates" {
			candRowsPass1 += rows
		}
	}
	t.Cleanup(func() { textureRetireScanHook = oldHook })

	pass1, err := s.retireTextureSourceSetsPass(ctx)
	if err != nil {
		t.Fatalf("pass 1: %v", err)
	}
	if candRowsPass1 > 8 || pass1.ops != 0 || pass1.stop != "" {
		t.Fatalf("F6: pass 1 scanned=%d ops=%d stop=%q; want <=8, 0, empty (resume next pass)", candRowsPass1, pass1.ops, pass1.stop)
	}
	textureRetireScanHook = nil

	ops, _, err := s.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), time.Millisecond, nil)
	if err != nil || ops != 1 {
		t.Fatalf("F6: resumed backlog = %d ops, %v; want 1 (doc-z-after retired)", ops, err)
	}
	if refs, _ := sourceRowCount(t, s, owner, computer); refs != 16 {
		t.Fatalf("F6: remaining refs = %d, want 16 (spared mega-doc intact, doc-z-after retired)", refs)
	}
}

func TestTextureSourceSetRetireLiveOpNeverExceedsMaxRevRefs(t *testing.T) {
	withRetireKnobs(t)
	// Confirm default MaxRevRefs matches MaxRefsPerOp so live planning never
	// emits a single-revision op that bypasses the single-writer ref cap.
	if textureSourceSetRetireMaxRevRefs > textureSourceSetRetireMaxRefsPerOp {
		t.Fatalf("default MaxRevRefs (%d) > MaxRefsPerOp (%d)", textureSourceSetRetireMaxRevRefs, textureSourceSetRetireMaxRefsPerOp)
	}
	// Model a NORMAL document (<= MaxDocRefs) containing one giant revision
	// (> MaxRevRefs) and one small revision (<= MaxRevRefs). Live planning must
	// spare the giant revision as rev_too_large and emit an op for only the
	// small revision, while replay/apply still handles any giant op if already
	// committed on the tape.
	textureSourceSetRetireMaxDocRefs = 100
	textureSourceSetRetireMaxRevRefs = 4
	textureSourceSetRetireMaxRefsPerOp = 4
	textureSourceSetRetireMaxRefsPerPass = 100

	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")

	textureRetireSeedRevision(t, s, start, caller, "rev-normal-small",
		"Small.", []texturedoc.SourceEntity{a}, []string{"src-a", "src-a"}, caller.RunID, nil)
	textureRetireSeedRevision(t, s, start, caller, "rev-normal-giant",
		"Giant.", []texturedoc.SourceEntity{a}, []string{"src-a", "src-a", "src-a", "src-a", "src-a", "src-a"}, caller.RunID, nil)
	validateTextureRetireDerivedKeys(t, s)

	out := captureRetireLog(t)
	ops, _, err := s.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), time.Millisecond, nil)
	if err != nil || ops != 1 {
		t.Fatalf("backlog = %d ops, %v; want 1\n%s", ops, err, out)
	}
	if !strings.Contains(out.String(), "rev_too_large:1") {
		t.Fatalf("expected rev_too_large:1 for oversized single revision in normal doc:\n%s", out)
	}
	if refs, _ := sourceRowCount(t, s, owner, computer); refs != 6 {
		t.Fatalf("remaining refs = %d, want 6 (giant rev spared, 2 small refs retired)", refs)
	}

	// Verify apply/replay STILL executes a historical oversized op on the tape.
	giantCID, _ := lifecycleCanonicalID(ogKindTexRev, owner, computer, "rev-normal-giant")
	opBody, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
		Revisions:             []computerevent.TextureSourceSetRetireEntry{{RevisionCanonicalID: giantCID, RunID: caller.RunID}},
		Reason:                "historical tape op replay check",
		AcceptEarlierRowTimes: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: opBody,
	}}); err != nil {
		t.Fatalf("apply historical oversized op: %v", err)
	}
	if refs, _ := sourceRowCount(t, s, owner, computer); refs != 0 {
		t.Fatalf("remaining refs after historical apply = %d, want 0", refs)
	}
}

func bindTestTapeOnStore(t *testing.T, s *Store, computerID string) {
	t.Helper()
	ctx := context.Background()
	eventID, err := computerevent.NewEventID()
	if err != nil {
		t.Fatal(err)
	}
	event := computerevent.Event{
		SchemaVersion: computerevent.SchemaVersionV1, EventID: eventID, ComputerID: computerID,
		Sequence: 1, PreviousHead: computerevent.ZeroHead, EventKind: computerevent.EventGenesisImported,
		OccurredAt:     time.Date(2026, 8, 16, 17, 0, 0, 0, time.UTC).Format(time.RFC3339Nano),
		IdempotencyKey: "genesis-" + computerID, ActorProfile: "trusted-core", AuthorityRef: "authority:test",
		PayloadCommitment: storeTestDigest('a'), PrivacyClass: "private", ReducerVersion: computerevent.ReducerVersionV1,
		ExpectedDesiredEventHead: computerevent.ZeroHead, ExpectedEffectiveEventHead: computerevent.ZeroHead,
		ExpectedDesiredStateCommitment: computerevent.ZeroHead, ExpectedEffectiveStateCommitment: computerevent.ZeroHead,
		ResultingEffectiveCommitment: storeTestDigest('b'),
	}
	input := computerevent.TransitionInput{TargetStateCommitment: storeTestDigest('b')}
	pinIntent, err := computerevent.ComputePinIntentCommitment(event, input)
	if err != nil {
		t.Fatal(err)
	}
	event.RequestCommitment, err = computerevent.ComputeRequestCommitment(event, input, pinIntent, nil)
	if err != nil {
		t.Fatal(err)
	}
	next, err := computerevent.Reduce(nil, event, input)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := event.Digest()
	if err != nil {
		t.Fatal(err)
	}
	request := computerevent.CASRequest{
		Event: event, EventDigest: digest, EventArtifactDigest: digest,
		EventPinReceiptDigest: storeTestDigest('c'), Input: input, Next: next, PinIntentCommitment: pinIntent,
	}
	if err := s.Prepare(ctx, request); err != nil {
		t.Fatal(err)
	}
	receipt := signedReceipt(t, computerID, digest, 1)
	if err := s.Finalize(ctx, computerID, digest, receipt); err != nil {
		t.Fatal(err)
	}
	genesis := computerevent.DurableEvent{Request: request, Receipt: receipt}
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer := computerevent.SigningKey{SignerRef: computerevent.SignerRef{SignerDomain: "platform-control", KeyID: "test"}, PrivateKey: privateKey}
	cas := &tapeRecorder{liveTapeCAS: liveTapeCAS{signer: signer, projection: s}}
	cas.events = append(cas.events, genesis)
	reader := computerevent.NewMemoryArtifactReader()
	appender, err := computerevent.NewComputerEventAppender(computerID, payloadKeepingPinner{liveTapePinner{signer: signer}, reader}, s, cas, liveTapeVerifier{})
	if err != nil {
		t.Fatal(err)
	}
	s.BindProjectionTape(computerID, appender)
}

func TestTextureSourceSetRetireLargeDocPhysicalShrinkOnIncrementalVacuumStore(t *testing.T) {
	withRetireKnobs(t)
	textureSourceSetRetireMaxDocRefs = 10
	textureSourceSetRetireMaxRevRefs = 200
	textureSourceSetRetireMaxRefsPerPass = 60
	textureSourceSetRetireMaxRefsPerOp = 30
	origPause := incrementalVacuumPause
	incrementalVacuumPause = 0
	t.Cleanup(func() { incrementalVacuumPause = origPause })
	t.Cleanup(objectgraph.SetModeForTest(objectgraph.WriterGateObserve))

	ctx := context.Background()
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.db")

	// Pre-initialize auto_vacuum=2 (INCREMENTAL) before production schema DDL.
	initDB, err := sql.Open("sqlite", statePath)
	if err != nil {
		t.Fatal(err)
	}
	initDB.SetMaxOpenConns(1)
	for _, q := range []string{
		`PRAGMA page_size=4096`,
		`PRAGMA auto_vacuum=INCREMENTAL`,
		`CREATE TABLE _init(id INTEGER PRIMARY KEY)`,
		`DROP TABLE _init`,
		`PRAGMA journal_mode=DELETE`,
	} {
		if _, err := initDB.Exec(q); err != nil {
			initDB.Close()
			t.Fatalf("preinit %q: %v", q, err)
		}
	}
	if err := initDB.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(statePath)
	if err != nil {
		t.Fatalf("Open incremental store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	owner := "owner-shrink"
	computer := "computer-shrink"
	bindTestTapeOnStore(t, s, computer)

	// Seed a large doc with 12 revisions x 15 refs = 180 refs (> MaxDocRefs=10)
	// carrying substantial metadata/bodies so retiring them frees many 4 KiB pages.
	bigText := strings.Repeat("cited evidence payload ", 40)
	a := projectedEntity("src-a", "https://example.com/a?q="+strings.Repeat("a", 200))
	b := projectedEntity("src-b", "https://example.com/b?q="+strings.Repeat("b", 200))
	refsPerRev := []string{
		"src-a", "src-b", "src-a", "src-b", "src-a",
		"src-b", "src-a", "src-b", "src-a", "src-b",
		"src-a", "src-b", "src-a", "src-b", "src-a",
	}
	for i := 0; i < 12; i++ {
		textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-mega-shrink", fmt.Sprintf("rev-shrink-%02d", i),
			"run-shrink", fmt.Sprintf("Rev %d %s", i, bigText), []texturedoc.SourceEntity{a, b}, refsPerRev)
	}
	validateTextureRetireDerivedKeys(t, s)
	if _, err := s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	fiBefore, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var pagesBefore int64
	if err := s.reader().QueryRow(`PRAGMA page_count`).Scan(&pagesBefore); err != nil {
		t.Fatal(err)
	}
	wBefore := textureReplayWitness(t, s)
	_, entitiesBefore := sourceRowCount(t, s, owner, computer)

	ops, passes, err := s.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), time.Millisecond, nil)
	if err != nil || ops == 0 || passes < 2 {
		t.Fatalf("F7: backlog ops=%d passes=%d err=%v; want ops>0, passes>=2", ops, passes, err)
	}
	if _, err := s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	fiAfter, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var pagesAfter, freelistAfter int64
	if err := s.reader().QueryRow(`PRAGMA page_count`).Scan(&pagesAfter); err != nil {
		t.Fatal(err)
	}
	if err := s.reader().QueryRow(`PRAGMA freelist_count`).Scan(&freelistAfter); err != nil {
		t.Fatal(err)
	}
	var integrity string
	if err := s.reader().QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("F7: integrity_check = %q err=%v", integrity, err)
	}
	refsAfter, entitiesAfter := sourceRowCount(t, s, owner, computer)
	if refsAfter != 0 || entitiesAfter != entitiesBefore {
		t.Fatalf("F7: refs=%d (want 0), entities=%d (want %d)", refsAfter, entitiesAfter, entitiesBefore)
	}
	if pagesAfter >= pagesBefore || fiAfter.Size() >= fiBefore.Size() {
		t.Fatalf("F7: state.db did not physically shrink: pages %d->%d, bytes %d->%d, freelist=%d",
			pagesBefore, pagesAfter, fiBefore.Size(), fiAfter.Size(), freelistAfter)
	}
	wAfter := textureReplayWitness(t, s)
	if wAfter.SchemaHash != wBefore.SchemaHash || !reflect.DeepEqual(wAfter.TableSchemas, wBefore.TableSchemas) {
		t.Fatalf("F7: SchemaHash/TableSchemas drifted: %s -> %s", wBefore.SchemaHash, wAfter.SchemaHash)
	}
	t.Logf("F7 large-doc physical shrink proof: ops=%d passes=%d pages %d->%d, file_bytes %d->%d (saved=%d B), freelist=%d, entities_preserved=%d",
		ops, passes, pagesBefore, pagesAfter, fiBefore.Size(), fiAfter.Size(), fiBefore.Size()-fiAfter.Size(), freelistAfter, entitiesAfter)
}
