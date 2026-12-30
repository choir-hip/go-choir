package store

// K23-B2: tape-backed retirement of verified historical Texture source sets
// (`ProjectionOpTextureSourceSetRetire`). Failure list, written before the
// code:
//
//  1. a verified, computer-scoped, unmarked historical revision with surviving
//     `choir.source_ref` / `choir.source_entity` rows is not stamped with the
//     authoritative version 2 marker (and recomputed content_hash), or its
//     verified source_ref rows and `source_ref.doc_id` derived keys are not
//     removed (choir.source_entity rows stay untouched: Case B), or any
//     K23-B1 source-graph reader changes its answer field for field:
//     TestTextureSourceSetRetireRetiresVerifiedRevision;
//  2. historical rows with empty `created_run_id` are not retired with a
//     version 2 marker `run_id: ""`: TestTextureSourceSetRetireEmptyRunID;
//  3. a revision whose surviving row fields disagree with the derived
//     projection (extra/missing/legacy metadata, conflicting created_run_id)
//     is stamped or has rows deleted instead of being spared intact:
//     TestTextureSourceSetRetireSparesMismatchedRows;
//  4. an owner-level revision (empty computer_id) is touched by the planner or
//     a tape op naming it: TestTextureSourceSetRetireSparesOwnerLevelRevision;
//  5. a `choir.source_entity` row referenced by another revision's surviving
//     `choir.source_ref` row is deleted when a sharing revision is retired
//     (K23-B2 Case B leaves every source_entity row untouched):
//     TestTextureSourceSetRetireKeepsEntityStillReferenced;
//  6. an invalid op (empty, unsorted, duplicate, non-revision canonical id,
//     over 128 entries, blank run id, malformed JSON, v1 batch) reaches the
//     canonical CAS or moves the tape head instead of failing before CAS:
//     TestTextureSourceSetRetireRefusesInvalidOpsBeforeCAS;
//  7. live apply and tape replay disagree on marker, refs, entities, derived
//     keys or the full store witness: TestTextureSourceSetRetireReplaysExactly;
//  8. a store with no bound projection tape retires rows, or a nil store
//     panics: TestTextureSourceSetRetireNeedsTape;
//  9. a revision carrying a malformed/unknown marker or an already-version-2
//     marker with zero surviving refs is touched:
//     TestTextureSourceSetRetireSkipsMalformedAndV2Markers;
// 10. the planner/apply selects candidate refs or entities through an
//     unindexed full-table scan: TestTextureSourceSetRetirePlanUsesIndexes;
// 11. `TestOnlyMaintainedWritersTouchOgObjects` fails because a new
//     og_objects writer is unlisted or does not maintain/drop derived keys;
// 12. an unmatched ref row whose outer revision id names two targets in one op
//     is attached to only one of them instead of sparing EVERY matching target,
//     so apply or replay is nondeterministic:
//     TestTextureSourceSetRetireSparesAllTargetsSharingRevisionID;
// 13. on a validated source_ref.doc_id store the planner/apply reads unrelated
//     documents' refs or scans every entity row: TestTextureSourceSetRetireScaleBoundedWork;
// 14. the planner re-scans spared documents from the front instead of advancing
//     its (key_value, canonical_id) cursor, or the backlog loop stops after one
//     bounded pass: TestTextureSourceSetRetireCursorAdvancesPastSpared,
//     TestTextureSourceSetRetireBacklogDrains;
// 15. a leftover resumable-validation progress cursor sentinel row
//     ('og_key_index/cursor', key value NULL) is misread as a malformed
//     source_ref key and spares the revision in the planner, live apply or
//     replay: TestTextureSourceSetRetireIgnoresCursorSentinel.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/dbx/dbxplan"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

type textureRetireReaders struct {
	Refs   []TextureSourceRefGraphRecord
	Pinned []TextureSourceEntityGraphRecord
	Batch  TextureSourceGraphWriteSet
}

func newTextureRetireHarness(t *testing.T) (*webCaptureReplayHarness, types.StartLifecycleRequest, types.RunRecord) {
	t.Helper()
	h := newWebCaptureReplayHarness(t, "computer-lifecycle")
	start, caller := setupWebCaptureReplayFixture(t, h.live)
	return h, start, caller
}

// validateTextureRetireDerivedKeys validates the derived-key families so the
// live planner (which requires a validated source_ref.doc_id family) may run.
func validateTextureRetireDerivedKeys(t *testing.T, s *Store) {
	t.Helper()
	if err := s.ValidateDerivedKeys(context.Background(), objectgraph.DerivedKeyValidation{PageSize: 64}); err != nil {
		t.Fatalf("ValidateDerivedKeys: %v", err)
	}
	if !s.textureSourceSetRetireDerivedKeysValidated() {
		t.Fatal("source_ref.doc_id was not validated")
	}
}

// textureRetireSeedRevision writes one historical (unmarked) lifecycle
// Texture revision and its exact source-graph rows through the bound tape, so
// live and replay see the same starting state.
func textureRetireSeedRevision(t *testing.T, s *Store, start types.StartLifecycleRequest, caller types.RunRecord,
	revisionID, text string, entities []texturedoc.SourceEntity, refs []string, runID string,
	mutate func(types.Revision, *TextureSourceGraphWriteSet) error,
) (types.Revision, TextureSourceGraphWriteSet) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	rev := types.Revision{
		RevisionID: revisionID, ParentRevisionID: start.InitialRevision.RevisionID,
		AuthorKind: types.AuthorAppAgent, AuthorLabel: "appagent",
		BodyDoc: mustJSONRawT(projectedBody(text, refs)), SourceEntities: mustJSONRawT(entities),
		OwnerID: start.OwnerID, ComputerID: start.ComputerID, DocID: start.InitialDocument.DocID,
		TrajectoryID: start.TrajectoryID, CreatedAt: now,
	}
	prepared, _, _, err := prepareTextureRevisionV2(rev)
	if err != nil {
		t.Fatalf("prepare historical revision %s: %v", revisionID, err)
	}
	rev = prepared
	rev.OwnerID, rev.ComputerID, rev.DocID, rev.TrajectoryID = start.OwnerID, start.ComputerID, start.InitialDocument.DocID, start.TrajectoryID
	rev.CreatedAt = now
	var doc texturedoc.StructuredTextureDoc
	if err := json.Unmarshal(rev.BodyDoc, &doc); err != nil {
		t.Fatal(err)
	}
	byLegacy := map[string]TextureSourceEntityGraphRecord{}
	var graph TextureSourceGraphWriteSet
	for _, entity := range entities {
		rec, err := textureTurnExpectedSourceEntity(rev, entity, runID)
		if err != nil {
			t.Fatal(err)
		}
		byLegacy[entity.SourceEntityID] = rec
		graph.SourceEntities = append(graph.SourceEntities, rec)
	}
	graph.SourceRefs, err = textureTurnExpectedSourceRefs(rev, doc, byLegacy, runID)
	if err != nil {
		t.Fatal(err)
	}
	if mutate != nil {
		if err := mutate(rev, &graph); err != nil {
			t.Fatal(err)
		}
	}
	revMeta := lifecycleMetadata("revision_id", rev.RevisionID, start.ComputerID, start.TrajectoryID, 1)
	revMeta["doc_id"], revMeta["revision_hash"] = rev.DocID, rev.RevisionHash
	revObj, err := lifecycleObject(ogKindTexRev, start.OwnerID, start.ComputerID, rev.RevisionID, rev, revMeta, rev.CreatedAt, rev.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	sourceObjects, _, err := s.lifecycleSourceGraphBatch(ctx, rev, graph, rev.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	objects := append([]objectgraph.Object{revObj}, sourceObjects...)
	ops := make([]computerevent.ProjectionOp, 0, len(objects))
	for _, obj := range objects {
		body, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		ops = append(ops, computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: body})
	}
	if err := s.AppendProjectionOps(ctx, ops); err != nil {
		t.Fatalf("append historical revision %s: %v", revisionID, err)
	}
	return rev, graph
}

// textureRetireSeedRevisionScoped writes one historical revision and its exact
// source-graph rows for an arbitrary owner/computer/document.
func textureRetireSeedRevisionScoped(t *testing.T, s *Store, owner, computer, docID, revisionID, runID, text string,
	entities []texturedoc.SourceEntity, refs []string,
) (types.Revision, TextureSourceGraphWriteSet) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	rev := types.Revision{
		RevisionID: revisionID, ParentRevisionID: "parent-" + revisionID,
		AuthorKind: types.AuthorAppAgent, AuthorLabel: "appagent",
		BodyDoc: mustJSONRawT(projectedBody(text, refs)), SourceEntities: mustJSONRawT(entities),
		OwnerID: owner, ComputerID: computer, DocID: docID,
		TrajectoryID: "trajectory-" + docID, CreatedAt: now,
	}
	prepared, _, _, err := prepareTextureRevisionV2(rev)
	if err != nil {
		t.Fatalf("prepare historical revision %s: %v", revisionID, err)
	}
	prepared.OwnerID, prepared.ComputerID, prepared.DocID, prepared.TrajectoryID, prepared.CreatedAt =
		owner, computer, docID, "trajectory-"+docID, now
	var doc texturedoc.StructuredTextureDoc
	if err := json.Unmarshal(prepared.BodyDoc, &doc); err != nil {
		t.Fatal(err)
	}
	byLegacy := map[string]TextureSourceEntityGraphRecord{}
	var graph TextureSourceGraphWriteSet
	for _, entity := range entities {
		rec, err := textureTurnExpectedSourceEntity(prepared, entity, runID)
		if err != nil {
			t.Fatal(err)
		}
		byLegacy[entity.SourceEntityID] = rec
		graph.SourceEntities = append(graph.SourceEntities, rec)
	}
	graph.SourceRefs, err = textureTurnExpectedSourceRefs(prepared, doc, byLegacy, runID)
	if err != nil {
		t.Fatal(err)
	}
	revMeta := lifecycleMetadata("revision_id", prepared.RevisionID, computer, prepared.TrajectoryID, 1)
	revMeta["doc_id"], revMeta["revision_hash"] = docID, prepared.RevisionHash
	revObj, err := lifecycleObject(ogKindTexRev, owner, computer, revisionID, prepared, revMeta, now, now)
	if err != nil {
		t.Fatal(err)
	}
	sourceObjects, _, err := s.lifecycleSourceGraphBatch(ctx, prepared, graph, now)
	if err != nil {
		t.Fatal(err)
	}
	ops := make([]computerevent.ProjectionOp, 0, 1+len(sourceObjects))
	for _, obj := range append([]objectgraph.Object{revObj}, sourceObjects...) {
		body, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		ops = append(ops, computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: body})
	}
	if err := s.AppendProjectionOps(ctx, ops); err != nil {
		t.Fatalf("append historical revision %s: %v", revisionID, err)
	}
	return prepared, graph
}

func textureRetireRevisionObject(t *testing.T, s *Store, ownerID, computerID, revisionID string) objectgraph.Object {
	t.Helper()
	obj, err := s.lifecycleGetObject(objectgraph.WithCustodianReader(context.Background(), ogKindTexRev), ogKindTexRev, ownerID, computerID, revisionID)
	if err != nil {
		t.Fatalf("read revision object %s: %v", revisionID, err)
	}
	return obj
}

func textureRetireMarker(t *testing.T, obj objectgraph.Object) (present bool, version int, runID string) {
	t.Helper()
	var meta map[string]json.RawMessage
	if err := json.Unmarshal(obj.Metadata, &meta); err != nil {
		t.Fatal(err)
	}
	raw, ok := meta[textureSourceSetMarkerKey]
	if !ok {
		return false, 0, ""
	}
	var m struct {
		Form    string `json:"form"`
		Version int    `json:"version"`
		RunID   string `json:"run_id"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("decode source_set marker %s: %v", raw, err)
	}
	if m.Form != "projected" {
		t.Fatalf("source_set marker form %q, want projected", m.Form)
	}
	return true, m.Version, m.RunID
}

func textureRetireReaderAnswers(t *testing.T, s *Store, start types.StartLifecycleRequest, revisionID string, refs []TextureSourceRefGraphRecord) textureRetireReaders {
	t.Helper()
	ctx := context.Background()
	out := textureRetireReaders{}
	var err error
	out.Refs, err = s.ListTextureSourceRefsByRevisionAndScopeOG(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, revisionID, 0)
	if err != nil {
		t.Fatalf("refs of %s: %v", revisionID, err)
	}
	asked := refs
	if asked == nil {
		asked = out.Refs
	}
	out.Pinned, _, err = s.ListTextureSourceEntitiesForRefsByScope(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, revisionID, asked)
	if err != nil {
		t.Fatalf("pinned entities of %s: %v", revisionID, err)
	}
	batch, err := s.ListTextureSourceGraphForRevisionsByScope(ctx, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, []string{revisionID})
	if err != nil {
		t.Fatalf("batch of %s: %v", revisionID, err)
	}
	out.Batch = batch[revisionID]
	return out
}

func TestTextureSourceSetRetireRetiresVerifiedRevision(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	a, b := projectedEntity("src-a", "https://example.com/a"), projectedEntity("src-b", "https://example.com/b")
	rev, _ := textureRetireSeedRevision(t, s, start, caller, "rev-retire-1", "Retire.", []texturedoc.SourceEntity{a, b},
		[]string{"src-b", "src-a", "src-b"}, caller.RunID, nil)

	if present, _, _ := textureRetireMarker(t, textureRetireRevisionObject(t, s, start.OwnerID, start.ComputerID, rev.RevisionID)); present {
		t.Fatal("setup: historical revision already carries a marker")
	}
	if refs, entities := sourceRowCount(t, s, start.OwnerID, start.ComputerID); refs != 3 || entities != 2 {
		t.Fatalf("setup rows: refs=%d entities=%d, want 3 and 2", refs, entities)
	}
	var beforeKeys int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_key_index WHERE key_name = ? AND canonical_id <> ''`, objectgraph.KeySourceRefDocID).Scan(&beforeKeys); err != nil {
		t.Fatal(err)
	}
	if beforeKeys != 3 {
		t.Fatalf("setup derived keys = %d, want 3", beforeKeys)
	}
	before := textureRetireReaderAnswers(t, s, start, rev.RevisionID, nil)
	requireSizes(t, "before", sourceSetAnswers{Refs: before.Refs, Pinned: before.Pinned, BatchSet: before.Batch}, 3, 2)
	validateTextureRetireDerivedKeys(t, s)

	ops, err := s.RetireTextureSourceSets(ctx, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if ops != 1 {
		t.Fatalf("RetireTextureSourceSets appended %d ops, want 1", ops)
	}
	obj := textureRetireRevisionObject(t, s, start.OwnerID, start.ComputerID, rev.RevisionID)
	present, version, runID := textureRetireMarker(t, obj)
	if !present || version != 2 || runID != caller.RunID {
		t.Fatalf("marker = present %v version %d run_id %q, want v2 %q", present, version, runID, caller.RunID)
	}
	if want := objectgraph.ContentHash(obj.ObjectKind, obj.Body, obj.Metadata); obj.ContentHash != want {
		t.Fatalf("content_hash = %s, want recomputed %s", obj.ContentHash, want)
	}
	if refs, entities := sourceRowCount(t, s, start.OwnerID, start.ComputerID); refs != 0 || entities != 2 {
		t.Fatalf("after retirement rows: refs=%d entities=%d, want 0 and 2 (entities untouched, Case B)", refs, entities)
	}
	var keys int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_key_index WHERE key_name = ? AND canonical_id <> ''`, objectgraph.KeySourceRefDocID).Scan(&keys); err != nil {
		t.Fatal(err)
	}
	if keys != 0 {
		t.Fatalf("after retirement derived keys = %d, want 0", keys)
	}
	if err := s.ValidateDerivedKeys(ctx, objectgraph.DerivedKeyValidation{PageSize: 16}); err != nil {
		t.Fatalf("ValidateDerivedKeys after retirement: %v", err)
	}
	after := textureRetireReaderAnswers(t, s, start, rev.RevisionID, before.Refs)
	requireSameJSON(t, "refs after retirement", after.Refs, before.Refs)
	requireSameJSON(t, "pinned entities after retirement", after.Pinned, before.Pinned)
	requireSameJSON(t, "batch after retirement", after.Batch, before.Batch)

	// A second pass finds no surviving ref rows and appends nothing.
	tapeBefore := len(h.cas.events)
	ops, err = s.RetireTextureSourceSets(ctx, time.Now().UTC())
	if err != nil || ops != 0 || len(h.cas.events) != tapeBefore {
		t.Fatalf("second pass: ops=%d err=%v tape %d -> %d", ops, err, tapeBefore, len(h.cas.events))
	}
}

func TestTextureSourceSetRetireEmptyRunID(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	a := projectedEntity("src-a", "https://example.com/a")
	rev, _ := textureRetireSeedRevision(t, s, start, caller, "rev-retire-empty-run", "Empty run.", []texturedoc.SourceEntity{a},
		[]string{"src-a"}, "", nil)
	before := textureRetireReaderAnswers(t, s, start, rev.RevisionID, nil)
	validateTextureRetireDerivedKeys(t, s)
	ops, err := s.RetireTextureSourceSets(ctx, time.Now().UTC())
	if err != nil || ops != 1 {
		t.Fatalf("RetireTextureSourceSets = %d, %v; want 1, nil", ops, err)
	}
	obj := textureRetireRevisionObject(t, s, start.OwnerID, start.ComputerID, rev.RevisionID)
	present, version, runID := textureRetireMarker(t, obj)
	if !present || version != 2 || runID != "" {
		t.Fatalf("marker = present %v version %d run_id %q, want v2 empty run id", present, version, runID)
	}
	if refs, entities := sourceRowCount(t, s, start.OwnerID, start.ComputerID); refs != 0 || entities != 1 {
		t.Fatalf("after empty-run retirement rows: refs=%d entities=%d, want 0 and 1", refs, entities)
	}
	after := textureRetireReaderAnswers(t, s, start, rev.RevisionID, before.Refs)
	requireSameJSON(t, "empty-run refs", after.Refs, before.Refs)
	requireSameJSON(t, "empty-run pinned", after.Pinned, before.Pinned)
	requireSameJSON(t, "empty-run batch", after.Batch, before.Batch)
}

func TestTextureSourceSetRetireSparesMismatchedRows(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	for name, tc := range map[string]struct {
		mutate func(types.Revision, *TextureSourceGraphWriteSet) error
	}{
		"extra legacy ref metadata": {
			mutate: func(rev types.Revision, g *TextureSourceGraphWriteSet) error {
				rec := g.SourceRefs[0]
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
				g.SourceRefs[0] = normalized
				return nil
			},
		},
		"extra legacy entity metadata": {
			mutate: func(rev types.Revision, g *TextureSourceGraphWriteSet) error {
				rec := g.SourceEntities[0]
				oldVersion := rec.VersionID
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
				normalized, err := normalizeTextureSourceEntityGraphRecord(rec, rev.OwnerID, rev.ComputerID, rev.CreatedAt)
				if err != nil {
					return err
				}
				g.SourceEntities[0] = normalized
				for i := range g.SourceRefs {
					if g.SourceRefs[i].SourceEntityVersionID == oldVersion {
						g.SourceRefs[i].SourceEntityVersionID = normalized.VersionID
						g.SourceRefs[i].VersionID, g.SourceRefs[i].ContentHash = "", ""
						g.SourceRefs[i], err = normalizeTextureSourceRefGraphRecord(g.SourceRefs[i], rev, rev.CreatedAt)
						if err != nil {
							return err
						}
					}
				}
				return nil
			},
		},
		"conflicting created_run_id": {
			mutate: func(rev types.Revision, g *TextureSourceGraphWriteSet) error {
				rec := g.SourceRefs[0]
				var meta map[string]any
				if err := json.Unmarshal(rec.Metadata, &meta); err != nil {
					return err
				}
				meta["created_run_id"] = "run-conflict"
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
				g.SourceRefs[0] = normalized
				return nil
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, start, caller := newTextureRetireHarness(t)
			s := h.live
			a := projectedEntity("src-a", "https://example.com/a")
			rev, _ := textureRetireSeedRevision(t, s, start, caller, "rev-spare-"+strings.ReplaceAll(name, " ", "-"),
				"Spare.", []texturedoc.SourceEntity{a}, []string{"src-a"}, caller.RunID, tc.mutate)
			validateTextureRetireDerivedKeys(t, s)
			ops, err := s.RetireTextureSourceSets(ctx, time.Now().UTC())
			if err != nil {
				t.Fatal(err)
			}
			if ops != 0 {
				t.Fatalf("mismatched revision was retired with %d ops", ops)
			}
			obj := textureRetireRevisionObject(t, s, start.OwnerID, start.ComputerID, rev.RevisionID)
			if present, _, _ := textureRetireMarker(t, obj); present {
				t.Fatal("mismatched revision was stamped with a marker")
			}
			if refs, entities := sourceRowCount(t, s, start.OwnerID, start.ComputerID); refs != 1 || entities != 1 {
				t.Fatalf("mismatched rows changed: refs=%d entities=%d, want 1 and 1", refs, entities)
			}
			// Apply must spare the same revision deterministically even when a
			// structurally valid op names it.
			canonicalID, err := lifecycleCanonicalID(ogKindTexRev, start.OwnerID, start.ComputerID, rev.RevisionID)
			if err != nil {
				t.Fatal(err)
			}
			body, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
				Revisions: []computerevent.TextureSourceSetRetireEntry{{RevisionCanonicalID: canonicalID, RunID: caller.RunID}},
				Reason:    "direct apply parity refusal",
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: body}}); err != nil {
				t.Fatalf("structurally valid retire op refused: %v", err)
			}
			obj = textureRetireRevisionObject(t, s, start.OwnerID, start.ComputerID, rev.RevisionID)
			if present, _, _ := textureRetireMarker(t, obj); present {
				t.Fatal("direct apply stamped a mismatched revision")
			}
			if refs, entities := sourceRowCount(t, s, start.OwnerID, start.ComputerID); refs != 1 || entities != 1 {
				t.Fatalf("direct apply changed mismatched rows: refs=%d entities=%d", refs, entities)
			}
		})
	}
}

func TestTextureSourceSetRetireApplySparesRunIDMismatch(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	a := projectedEntity("src-a", "https://example.com/a")
	rev, _ := textureRetireSeedRevision(t, s, start, caller, "rev-retire-runid", "Run id.",
		[]texturedoc.SourceEntity{a}, []string{"src-a"}, caller.RunID, nil)
	canonicalID, err := lifecycleCanonicalID(ogKindTexRev, start.OwnerID, start.ComputerID, rev.RevisionID)
	if err != nil {
		t.Fatal(err)
	}
	wrong, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
		Revisions: []computerevent.TextureSourceSetRetireEntry{{RevisionCanonicalID: canonicalID, RunID: "run-other"}},
		Reason:    "wrong run id",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: wrong}}); err != nil {
		t.Fatalf("append wrong run id op: %v", err)
	}
	obj := textureRetireRevisionObject(t, s, start.OwnerID, start.ComputerID, rev.RevisionID)
	if present, _, _ := textureRetireMarker(t, obj); present {
		t.Fatal("apply retired a revision with a mismatched run id")
	}
	if refs, entities := sourceRowCount(t, s, start.OwnerID, start.ComputerID); refs != 1 || entities != 1 {
		t.Fatalf("wrong run id changed rows: refs=%d entities=%d", refs, entities)
	}
	right, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
		Revisions: []computerevent.TextureSourceSetRetireEntry{{RevisionCanonicalID: canonicalID, RunID: caller.RunID}},
		Reason:    "right run id",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: right}}); err != nil {
		t.Fatalf("append right run id op: %v", err)
	}
	obj = textureRetireRevisionObject(t, s, start.OwnerID, start.ComputerID, rev.RevisionID)
	if present, version, runID := textureRetireMarker(t, obj); !present || version != 2 || runID != caller.RunID {
		t.Fatalf("right run id marker = present %v version %d run %q", present, version, runID)
	}
	if refs, entities := sourceRowCount(t, s, start.OwnerID, start.ComputerID); refs != 0 || entities != 1 {
		t.Fatalf("right run id left rows refs=%d entities=%d, want 0 and 1", refs, entities)
	}
}

func TestTextureSourceSetRetireSparesOwnerLevelRevision(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	s := openTestStore(t)
	ownerID := "owner-level-retire"
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	a := projectedEntity("src-a", "https://example.com/a")
	rev := types.Revision{
		RevisionID: "rev-owner-level", DocID: "doc-owner-level", OwnerID: ownerID, ComputerID: "",
		ParentRevisionID: "rev-owner-parent", AuthorKind: types.AuthorUser, AuthorLabel: "user",
		BodyDoc:        mustJSONRawT(projectedBody("Owner.", []string{"src-a"})),
		SourceEntities: mustJSONRawT([]texturedoc.SourceEntity{a}),
		CreatedAt:      now,
	}
	prepared, _, _, err := prepareTextureRevisionV2(rev)
	if err != nil {
		t.Fatal(err)
	}
	prepared.OwnerID, prepared.DocID, prepared.ComputerID, prepared.CreatedAt = ownerID, "doc-owner-level", "", now
	var doc texturedoc.StructuredTextureDoc
	if err := json.Unmarshal(prepared.BodyDoc, &doc); err != nil {
		t.Fatal(err)
	}
	byLegacy := map[string]TextureSourceEntityGraphRecord{}
	var graph TextureSourceGraphWriteSet
	for _, entity := range []texturedoc.SourceEntity{a} {
		rec, err := textureTurnExpectedSourceEntity(prepared, entity, "run-owner-level")
		if err != nil {
			t.Fatal(err)
		}
		byLegacy[entity.SourceEntityID] = rec
		graph.SourceEntities = append(graph.SourceEntities, rec)
	}
	graph.SourceRefs, err = textureTurnExpectedSourceRefs(prepared, doc, byLegacy, "run-owner-level")
	if err != nil {
		t.Fatal(err)
	}
	revObj, err := unscopedGraphObject(ogKindTexRev, ownerID, rev.RevisionID, prepared, map[string]any{
		"revision_id": prepared.RevisionID, "doc_id": prepared.DocID, "author_kind": string(prepared.AuthorKind),
		"author_label": prepared.AuthorLabel, "version_number": prepared.VersionNumber,
		"parent_revision_id": prepared.ParentRevisionID, "revision_hash": prepared.RevisionHash,
		"created_at": now.Format(time.RFC3339Nano),
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	sourceObjects, _, err := s.lifecycleSourceGraphBatch(ctx, prepared, graph, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, obj := range append([]objectgraph.Object{revObj}, sourceObjects...) {
		if err := s.ogStore.PutObject(ctx, obj); err != nil {
			t.Fatal(err)
		}
	}
	beforeRefs, beforeEntities := sourceRowCount(t, s, ownerID, "")
	if beforeRefs != 1 || beforeEntities != 1 {
		t.Fatalf("setup owner-level rows refs=%d entities=%d, want 1 and 1", beforeRefs, beforeEntities)
	}
	// The planner on a bound store must not name an owner-level revision.
	ops, err := s.RetireTextureSourceSets(ctx, time.Now().UTC())
	if err != nil || ops != 0 {
		t.Fatalf("unbound store planner = %d, %v; want 0, nil", ops, err)
	}
	// Even a hand-written valid op naming the owner-level revision's canonical
	// ID must spare it in deterministic apply.
	body, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
		Revisions: []computerevent.TextureSourceSetRetireEntry{{RevisionCanonicalID: revObj.CanonicalID, RunID: "run-owner-level"}},
		Reason:    "owner-level refusal test",
	})
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	removed, applyErr := projectTextureSourceSetRetire(ctx, tx, body, s.derivedKeys())
	_ = tx.Rollback()
	if applyErr != nil {
		t.Fatalf("apply owner-level op: %v", applyErr)
	}
	if removed != 0 {
		t.Fatalf("owner-level apply removed %d rows, want 0", removed)
	}
	obj, err := s.ogGetByIdentityKey(ctx, ogKindTexRev, ownerID, "", rev.RevisionID)
	if err != nil {
		t.Fatal(err)
	}
	if present, _, _ := textureRetireMarker(t, obj); present {
		t.Fatal("owner-level revision was stamped")
	}
	if refs, entities := sourceRowCount(t, s, ownerID, ""); refs != 1 || entities != 1 {
		t.Fatalf("owner-level rows changed: refs=%d entities=%d", refs, entities)
	}
}

func TestTextureSourceSetRetireKeepsEntityStillReferenced(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")
	// Revision A is eligible and owns the entity row.
	revA, graphA := textureRetireSeedRevision(t, s, start, caller, "rev-retire-share-a", "Share A.",
		[]texturedoc.SourceEntity{a}, []string{"src-a"}, caller.RunID, nil)

	// Revision B is a second historical revision whose body has no sources,
	// but whose legacy-looking surviving source_ref points at A's entity row.
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	revB := types.Revision{
		RevisionID: "rev-retire-share-b", ParentRevisionID: revA.RevisionID,
		AuthorKind: types.AuthorAppAgent, AuthorLabel: "appagent",
		BodyDoc: mustJSONRawT(projectedBody("Empty B.", nil)), SourceEntities: json.RawMessage(`[]`),
		OwnerID: owner, ComputerID: computer, DocID: start.InitialDocument.DocID,
		TrajectoryID: start.TrajectoryID, CreatedAt: now,
	}
	preparedB, _, _, err := prepareTextureRevisionV2(revB)
	if err != nil {
		t.Fatal(err)
	}
	preparedB.OwnerID, preparedB.ComputerID, preparedB.DocID, preparedB.TrajectoryID, preparedB.CreatedAt =
		owner, computer, start.InitialDocument.DocID, start.TrajectoryID, now
	revBMeta := lifecycleMetadata("revision_id", preparedB.RevisionID, computer, start.TrajectoryID, 1)
	revBMeta["doc_id"], revBMeta["revision_hash"] = preparedB.DocID, preparedB.RevisionHash
	revBObj, err := lifecycleObject(ogKindTexRev, owner, computer, preparedB.RevisionID, preparedB, revBMeta, now, now)
	if err != nil {
		t.Fatal(err)
	}
	entityRec := graphA.SourceEntities[0]
	identityKey := objectgraph.SHA256([]byte("path")) + "\x00ref-shared\x00src-a"
	refCanonicalID, err := BuildTextureSourceRefCanonicalIDByScope(owner, computer, preparedB.RevisionID, identityKey)
	if err != nil {
		t.Fatal(err)
	}
	refMeta, err := objectgraph.NormalizeMetadata(map[string]any{
		"identity_key": identityKey, "schema_version": "choir.source_ref.v1", "doc_id": preparedB.DocID,
		"texture_revision_id": preparedB.RevisionID, "body_node_id": "ref-shared",
		"body_node_path_hash": objectgraph.SHA256([]byte("path")), "legacy_source_entity_id": "src-a",
		"source_entity_canonical_id": entityRec.CanonicalID, "source_entity_version_id": entityRec.VersionID,
		"display_mode": "numbered_ref", "citation_state": "cited", "computer_id": computer,
		"created_run_id": caller.RunID, "texture_parent_revision_id": revA.RevisionID,
	})
	if err != nil {
		t.Fatal(err)
	}
	refRec := TextureSourceRefGraphRecord{
		CanonicalID: refCanonicalID, OwnerID: owner, ComputerID: computer,
		DocID: preparedB.DocID, TextureRevisionID: preparedB.RevisionID, BodyNodeID: "ref-shared",
		BodyNodePathHash: objectgraph.SHA256([]byte("path")), LegacySourceEntityID: "src-a",
		SourceEntityCanonicalID: entityRec.CanonicalID, SourceEntityVersionID: entityRec.VersionID,
		DisplayMode: "numbered_ref", CitationState: "cited", Metadata: refMeta, CreatedAt: now,
	}
	refRec, err = normalizeTextureSourceRefGraphRecord(refRec, preparedB, now)
	if err != nil {
		t.Fatal(err)
	}
	refObjects, _, err := s.lifecycleSourceGraphBatch(ctx, preparedB, TextureSourceGraphWriteSet{SourceRefs: []TextureSourceRefGraphRecord{refRec}}, now)
	if err != nil {
		t.Fatal(err)
	}
	opsSeed := make([]computerevent.ProjectionOp, 0, 1+len(refObjects))
	for _, obj := range append([]objectgraph.Object{revBObj}, refObjects...) {
		body, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		opsSeed = append(opsSeed, computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: body})
	}
	if err := s.AppendProjectionOps(ctx, opsSeed); err != nil {
		t.Fatal(err)
	}

	// Retire A: its refs go, but its entity row is still referenced by B.
	validateTextureRetireDerivedKeys(t, s)
	if _, err := s.RetireTextureSourceSets(ctx, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	objA := textureRetireRevisionObject(t, s, owner, computer, revA.RevisionID)
	if present, version, _ := textureRetireMarker(t, objA); !present || version != 2 {
		t.Fatalf("A marker = present %v version %d, want v2", present, version)
	}
	refs, entities := sourceRowCount(t, s, owner, computer)
	if refs != 1 || entities != 1 {
		t.Fatalf("after A retirement rows refs=%d entities=%d, want B's ref and shared entity (1 and 1)", refs, entities)
	}
	entityObjID, err := lifecycleSourceGraphCanonicalID(TextureSourceEntityObjectKind, entityRec.OwnerID, entityRec.ComputerID, entityRec.CanonicalID+"\x00"+entityRec.VersionID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ogGetByIdentityKey(ctx, TextureSourceEntityObjectKind, owner, computer, entityRec.CanonicalID+"\x00"+entityRec.VersionID); err != nil {
		t.Fatalf("shared entity row %s was deleted: %v", entityObjID, err)
	}
	// B remains unmarked (it failed parity) with its ref intact.
	objB := textureRetireRevisionObject(t, s, owner, computer, preparedB.RevisionID)
	if present, _, _ := textureRetireMarker(t, objB); present {
		t.Fatal("ineligible shared-ref revision B was stamped")
	}
}

func TestTextureSourceSetRetireRefusesInvalidOpsBeforeCAS(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h := newTapeHarness(t)
	s := h.store
	ownerID := "owner-validate"
	computerID := h.computerID
	validRevID := "rev-valid-order"
	validCanonical, err := lifecycleCanonicalID(ogKindTexRev, ownerID, computerID, validRevID)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	a := projectedEntity("src-a", "https://example.com/a")
	// Seed one real historical revision on the harness's computer id.
	start := lifecycleStartFixture()
	start.OwnerID, start.ComputerID = ownerID, computerID
	start.InitialDocument.DocID = "doc-validate-retire"
	start.InitialRevision.RevisionID = "rev-initial-validate-retire"
	start.Agent.AgentID = "texture:" + start.InitialDocument.DocID
	start.Agent.ChannelID = start.InitialDocument.DocID
	start.SubjectRefs["doc_id"] = start.InitialDocument.DocID
	start.SubjectRefs["artifact"] = "texture://" + start.InitialDocument.DocID
	rev := types.Revision{
		RevisionID: validRevID, ParentRevisionID: start.InitialRevision.RevisionID,
		AuthorKind: types.AuthorAppAgent, AuthorLabel: "appagent",
		BodyDoc:        mustJSONRawT(projectedBody("Validate.", []string{"src-a"})),
		SourceEntities: mustJSONRawT([]texturedoc.SourceEntity{a}),
		OwnerID:        ownerID, ComputerID: computerID, DocID: start.InitialDocument.DocID,
		TrajectoryID: start.TrajectoryID, CreatedAt: clock,
	}
	prepared, _, _, err := prepareTextureRevisionV2(rev)
	if err != nil {
		t.Fatal(err)
	}
	prepared.OwnerID, prepared.ComputerID, prepared.DocID, prepared.TrajectoryID, prepared.CreatedAt = ownerID, computerID, start.InitialDocument.DocID, start.TrajectoryID, clock
	var doc texturedoc.StructuredTextureDoc
	if err := json.Unmarshal(prepared.BodyDoc, &doc); err != nil {
		t.Fatal(err)
	}
	byLegacy := map[string]TextureSourceEntityGraphRecord{}
	var graph TextureSourceGraphWriteSet
	for _, entity := range []texturedoc.SourceEntity{a} {
		rec, err := textureTurnExpectedSourceEntity(prepared, entity, "run-validate")
		if err != nil {
			t.Fatal(err)
		}
		byLegacy[entity.SourceEntityID] = rec
		graph.SourceEntities = append(graph.SourceEntities, rec)
	}
	graph.SourceRefs, err = textureTurnExpectedSourceRefs(prepared, doc, byLegacy, "run-validate")
	if err != nil {
		t.Fatal(err)
	}
	revMeta := lifecycleMetadata("revision_id", prepared.RevisionID, computerID, start.TrajectoryID, 1)
	revMeta["doc_id"], revMeta["revision_hash"] = prepared.DocID, prepared.RevisionHash
	revObj, err := lifecycleObject(ogKindTexRev, ownerID, computerID, prepared.RevisionID, prepared, revMeta, clock, clock)
	if err != nil {
		t.Fatal(err)
	}
	sourceObjects, _, err := s.lifecycleSourceGraphBatch(ctx, prepared, graph, clock)
	if err != nil {
		t.Fatal(err)
	}
	seedOps := make([]computerevent.ProjectionOp, 0, 1+len(sourceObjects))
	for _, obj := range append([]objectgraph.Object{revObj}, sourceObjects...) {
		body, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		seedOps = append(seedOps, computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: body})
	}
	if err := s.AppendProjectionOps(ctx, seedOps); err != nil {
		t.Fatal(err)
	}

	entry := func(id string) computerevent.TextureSourceSetRetireEntry {
		return computerevent.TextureSourceSetRetireEntry{RevisionCanonicalID: id, RunID: "run-validate"}
	}
	secondCanonical, err := lifecycleCanonicalID(ogKindTexRev, ownerID, computerID, "rev-second-order")
	if err != nil {
		t.Fatal(err)
	}
	ordered := []computerevent.TextureSourceSetRetireEntry{entry(validCanonical), entry(secondCanonical)}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].RevisionCanonicalID < ordered[j].RevisionCanonicalID })
	if len(ordered) != 2 || !(ordered[0].RevisionCanonicalID < ordered[1].RevisionCanonicalID) {
		t.Fatal("setup ordering failed")
	}
	nonRevisionCanonical, err := objectgraph.BuildCanonicalID(TextureSourceRefObjectKind, ownerID, objectgraph.StableSuffixFromKey("not-a-revision"))
	if err != nil {
		t.Fatal(err)
	}
	many := make([]computerevent.TextureSourceSetRetireEntry, 0, computerevent.TextureSourceSetRetireMaxRevisions+1)
	for i := 0; i <= computerevent.TextureSourceSetRetireMaxRevisions; i++ {
		many = append(many, computerevent.TextureSourceSetRetireEntry{
			RevisionCanonicalID: fmt.Sprintf("obj:choir.texture_revision:%s:key-%064x", "b3duZXItdmFsaWRhdGU", i),
			RunID:               "run-validate",
		})
	}
	cases := map[string]computerevent.TextureSourceSetRetireProjection{
		"empty revisions":  {Reason: "bad"},
		"unsorted":         {Revisions: []computerevent.TextureSourceSetRetireEntry{ordered[1], ordered[0]}, Reason: "bad"},
		"duplicate":        {Revisions: []computerevent.TextureSourceSetRetireEntry{entry(validCanonical), entry(validCanonical)}, Reason: "bad"},
		"non-revision id":  {Revisions: []computerevent.TextureSourceSetRetireEntry{entry(validCanonical), entry(nonRevisionCanonical)}, Reason: "bad"},
		"too many entries": {Revisions: many, Reason: "bad"},
		"blank run id":     {Revisions: []computerevent.TextureSourceSetRetireEntry{{RevisionCanonicalID: validCanonical, RunID: " "}}, Reason: "bad"},
		"padded run id":    {Revisions: []computerevent.TextureSourceSetRetireEntry{{RevisionCanonicalID: validCanonical, RunID: " run"}}, Reason: "bad"},
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			headBefore, err := s.Head(ctx, computerID)
			if err != nil || headBefore == nil {
				t.Fatalf("head before: %+v %v", headBefore, err)
			}
			tapeBefore := len(h.tape.snapshot())
			body, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			err = s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: body}})
			if err == nil {
				t.Fatal("invalid op was accepted")
			}
			if !errors.Is(err, computerevent.ErrProjectionBatchInvalid) && !errors.Is(err, computerevent.ErrBatchRefused) {
				t.Fatalf("error = %v, want invalid/batch refused", err)
			}
			headAfter, headErr := s.Head(ctx, computerID)
			if headErr != nil || headAfter == nil {
				t.Fatalf("head after: %+v %v", headAfter, headErr)
			}
			if *headAfter != *headBefore {
				t.Fatalf("head moved on refused op: before %+v after %+v", *headBefore, *headAfter)
			}
			if got := len(h.tape.snapshot()); got != tapeBefore {
				t.Fatalf("tape accepted a refused op: %d -> %d", tapeBefore, got)
			}
			obj := textureRetireRevisionObject(t, s, ownerID, computerID, validRevID)
			if present, _, _ := textureRetireMarker(t, obj); present {
				t.Fatal("refused op stamped the revision")
			}
			if refs, entities := sourceRowCount(t, s, ownerID, computerID); refs != 1 || entities != 1 {
				t.Fatalf("refused op changed rows: refs=%d entities=%d", refs, entities)
			}
		})
	}
	// Malformed JSON body and v1 batch carrying the op.
	headBefore, _ := s.Head(ctx, computerID)
	tapeBefore := len(h.tape.snapshot())
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: json.RawMessage(`not json`)}}); err == nil {
		t.Fatal("malformed body was accepted")
	}
	v1 := &computerevent.ProjectionBatch{
		Version: computerevent.ProjectionBatchV1, ProjectorVersion: computerevent.ProjectorVersionV1,
		ComputerID: computerID, EventID: "v1-retire",
		Ops: []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: mustJSONRawT(computerevent.TextureSourceSetRetireProjection{
			Revisions: []computerevent.TextureSourceSetRetireEntry{{RevisionCanonicalID: validCanonical, RunID: "run-validate"}},
		})}},
	}
	if err := v1.Validate(); err == nil {
		t.Fatal("v1 batch carrying texture source set retire validated")
	}
	headAfter, _ := s.Head(ctx, computerID)
	if headAfter == nil || headBefore == nil || *headAfter != *headBefore || len(h.tape.snapshot()) != tapeBefore {
		t.Fatalf("malformed/v1 refusals moved head or tape")
	}

	// A subsequent valid planner pass succeeds and retires the revision.
	validateTextureRetireDerivedKeys(t, s)
	ops, err := s.RetireTextureSourceSets(ctx, time.Now().UTC())
	if err != nil || ops != 1 {
		t.Fatalf("subsequent valid pass = %d, %v; want 1, nil", ops, err)
	}
	if refs, entities := sourceRowCount(t, s, ownerID, computerID); refs != 0 || entities != 1 {
		t.Fatalf("valid pass left rows refs=%d entities=%d, want 0 and 1", refs, entities)
	}
}

func TestTextureSourceSetRetireReplaysExactly(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	a, b := projectedEntity("src-a", "https://example.com/a"), projectedEntity("src-b", "https://example.com/b")
	rev, _ := textureRetireSeedRevision(t, s, start, caller, "rev-retire-replay", "Replay.", []texturedoc.SourceEntity{a, b},
		[]string{"src-b", "src-a", "src-b"}, caller.RunID, nil)
	// A second revision whose row metadata disagrees: spared identically live
	// and on replay.
	spared, _ := textureRetireSeedRevision(t, s, start, caller, "rev-retire-replay-spared", "Spare replay.", []texturedoc.SourceEntity{a},
		[]string{"src-a"}, caller.RunID, func(rev types.Revision, g *TextureSourceGraphWriteSet) error {
			rec := g.SourceRefs[0]
			var meta map[string]any
			if err := json.Unmarshal(rec.Metadata, &meta); err != nil {
				return err
			}
			meta["created_run_id"] = "other"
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
			g.SourceRefs[0] = normalized
			return nil
		})
	before := textureRetireReaderAnswers(t, s, start, rev.RevisionID, nil)
	validateTextureRetireDerivedKeys(t, s)
	ops, err := s.RetireTextureSourceSets(ctx, time.Now().UTC())
	if err != nil || ops == 0 {
		t.Fatalf("RetireTextureSourceSets = %d, %v", ops, err)
	}
	replay := openProjectStore(t)
	if err := h.appender.ReconstructInto(ctx, replay); err != nil {
		t.Fatalf("replay the tape: %v", err)
	}
	liveObj := textureRetireRevisionObject(t, s, start.OwnerID, start.ComputerID, rev.RevisionID)
	replayObj := textureRetireRevisionObject(t, replay, start.OwnerID, start.ComputerID, rev.RevisionID)
	requireSameJSON(t, "replay metadata", replayObj.Metadata, liveObj.Metadata)
	if replayObj.ContentHash != liveObj.ContentHash {
		t.Fatalf("replay content_hash %s, live %s", replayObj.ContentHash, liveObj.ContentHash)
	}
	if refs, entities := sourceRowCount(t, replay, start.OwnerID, start.ComputerID); refs != 1 || entities != 3 {
		t.Fatalf("replay rows refs=%d entities=%d, want spared ref and all 3 entity rows (1 and 3)", refs, entities)
	}
	liveSpared := textureRetireRevisionObject(t, s, start.OwnerID, start.ComputerID, spared.RevisionID)
	replaySpared := textureRetireRevisionObject(t, replay, start.OwnerID, start.ComputerID, spared.RevisionID)
	requireSameJSON(t, "replay spared metadata", replaySpared.Metadata, liveSpared.Metadata)
	if present, _, _ := textureRetireMarker(t, replaySpared); present {
		t.Fatal("replay stamped the spared revision")
	}
	liveAfter := textureRetireReaderAnswers(t, s, start, rev.RevisionID, before.Refs)
	replayAfter := textureRetireReaderAnswers(t, replay, start, rev.RevisionID, before.Refs)
	requireSameJSON(t, "live refs after", liveAfter.Refs, before.Refs)
	requireSameJSON(t, "replay refs after", replayAfter.Refs, before.Refs)
	requireSameJSON(t, "replay pinned after", replayAfter.Pinned, liveAfter.Pinned)
	requireSameJSON(t, "replay batch after", replayAfter.Batch, liveAfter.Batch)

	// Derive-key side table equality (witness excludes it).
	dumpKeys := func(st *Store) []string {
		rows, err := st.ReadDB().QueryContext(ctx, `SELECT canonical_id, key_name, COALESCE(CAST(key_value AS TEXT), '<null>'), owner_id, content_hash, derive_ok FROM og_key_index WHERE canonical_id <> '' ORDER BY canonical_id, key_name`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var id, name, value, owner, hash string
			var ok int
			if err := rows.Scan(&id, &name, &value, &owner, &hash, &ok); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%s|%s|%s|%s|%s|%d", id, name, value, owner, hash, ok))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if liveKeys, replayKeys := dumpKeys(s), dumpKeys(replay); !reflect.DeepEqual(liveKeys, replayKeys) {
		t.Fatalf("derived keys differ:\nlive   %v\nreplay %v", liveKeys, replayKeys)
	}
	liveWitness, replayWitness := textureReplayWitness(t, s), textureReplayWitness(t, replay)
	if liveWitness.SchemaHash != replayWitness.SchemaHash || liveWitness.ContentRoot != replayWitness.ContentRoot ||
		!reflect.DeepEqual(liveWitness.Tables, replayWitness.Tables) || !reflect.DeepEqual(liveWitness.TableSchemas, replayWitness.TableSchemas) {
		var differing []string
		for name, want := range liveWitness.Tables {
			if got := replayWitness.Tables[name]; got != want {
				differing = append(differing, name)
			}
		}
		for name, want := range liveWitness.TableSchemas {
			if got := replayWitness.TableSchemas[name]; got != want {
				differing = append(differing, name+"(schema)")
			}
		}
		t.Fatalf("store witness differs: live %s/%s replay %s/%s differing %v",
			liveWitness.SchemaHash, liveWitness.ContentRoot, replayWitness.SchemaHash, replayWitness.ContentRoot, differing)
	}
}

func TestTextureSourceSetRetireNeedsTape(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	s := openTestStore(t)
	start := lifecycleStartFixture()
	ownerID, computerID := start.OwnerID, start.ComputerID
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	a := projectedEntity("src-a", "https://example.com/a")
	rev := types.Revision{
		RevisionID: "rev-unbound", DocID: "doc-unbound", OwnerID: ownerID, ComputerID: computerID,
		AuthorKind: types.AuthorAppAgent, AuthorLabel: "appagent",
		BodyDoc:        mustJSONRawT(projectedBody("Unbound.", []string{"src-a"})),
		SourceEntities: mustJSONRawT([]texturedoc.SourceEntity{a}),
		CreatedAt:      now,
	}
	prepared, _, _, err := prepareTextureRevisionV2(rev)
	if err != nil {
		t.Fatal(err)
	}
	prepared.OwnerID, prepared.DocID, prepared.ComputerID, prepared.CreatedAt = ownerID, "doc-unbound", computerID, now
	var doc texturedoc.StructuredTextureDoc
	if err := json.Unmarshal(prepared.BodyDoc, &doc); err != nil {
		t.Fatal(err)
	}
	byLegacy := map[string]TextureSourceEntityGraphRecord{}
	var graph TextureSourceGraphWriteSet
	for _, entity := range []texturedoc.SourceEntity{a} {
		rec, err := textureTurnExpectedSourceEntity(prepared, entity, "run-unbound")
		if err != nil {
			t.Fatal(err)
		}
		byLegacy[entity.SourceEntityID] = rec
		graph.SourceEntities = append(graph.SourceEntities, rec)
	}
	graph.SourceRefs, err = textureTurnExpectedSourceRefs(prepared, doc, byLegacy, "run-unbound")
	if err != nil {
		t.Fatal(err)
	}
	revMeta := lifecycleMetadata("revision_id", prepared.RevisionID, computerID, "", 1)
	revMeta["doc_id"], revMeta["revision_hash"] = prepared.DocID, prepared.RevisionHash
	revObj, err := lifecycleObject(ogKindTexRev, ownerID, computerID, prepared.RevisionID, prepared, revMeta, now, now)
	if err != nil {
		t.Fatal(err)
	}
	sourceObjects, _, err := s.lifecycleSourceGraphBatch(ctx, prepared, graph, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, obj := range append([]objectgraph.Object{revObj}, sourceObjects...) {
		if err := s.ogStore.PutObject(ctx, obj); err != nil {
			t.Fatal(err)
		}
	}
	beforeRefs, beforeEntities := sourceRowCount(t, s, ownerID, computerID)
	ops, err := s.RetireTextureSourceSets(ctx, time.Now().UTC())
	if err != nil || ops != 0 {
		t.Fatalf("unbound store planner = %d, %v; want 0, nil", ops, err)
	}
	var nilStore *Store
	if ops, err := nilStore.RetireTextureSourceSets(ctx, time.Now().UTC()); err != nil || ops != 0 {
		t.Fatalf("nil store planner = %d, %v; want 0, nil", ops, err)
	}
	obj, err := s.lifecycleGetObject(ctx, ogKindTexRev, ownerID, computerID, prepared.RevisionID)
	if err == nil {
		if present, _, _ := textureRetireMarker(t, obj); present {
			t.Fatal("unbound store retired the revision")
		}
	}
	if refs, entities := sourceRowCount(t, s, ownerID, computerID); refs != beforeRefs || entities != beforeEntities {
		t.Fatalf("unbound store changed rows: refs=%d entities=%d", refs, entities)
	}
}

func TestTextureSourceSetRetireSkipsMalformedAndV2Markers(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	a := projectedEntity("src-a", "https://example.com/a")
	rev, _ := textureRetireSeedRevision(t, s, start, caller, "rev-retire-bad-marker", "Bad marker.",
		[]texturedoc.SourceEntity{a}, []string{"src-a"}, caller.RunID, nil)
	obj0 := textureRetireRevisionObject(t, s, start.OwnerID, start.ComputerID, rev.RevisionID)
	setMeta := func(meta map[string]any) {
		raw, err := json.Marshal(meta)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE og_objects SET metadata = ? WHERE canonical_id = ?`, string(raw), obj0.CanonicalID); err != nil {
			t.Fatal(err)
		}
	}
	var meta map[string]any
	if err := json.Unmarshal(obj0.Metadata, &meta); err != nil {
		t.Fatal(err)
	}
	meta[textureSourceSetMarkerKey] = map[string]any{"form": "projected", "version": 9, "run_id": caller.RunID}
	setMeta(meta)
	validateTextureRetireDerivedKeys(t, s)
	ops, err := s.RetireTextureSourceSets(ctx, time.Now().UTC())
	if err != nil || ops != 0 {
		t.Fatalf("malformed marker: ops=%d err=%v, want 0", ops, err)
	}
	if refs, entities := sourceRowCount(t, s, start.OwnerID, start.ComputerID); refs != 1 || entities != 1 {
		t.Fatalf("malformed marker rows changed: refs=%d entities=%d", refs, entities)
	}

	// A revision already carrying a valid v2 marker with zero surviving ref
	// rows is skipped with no op.
	h2, start2, caller2 := newTextureRetireHarness(t)
	s2 := h2.live
	rev2, _ := textureRetireSeedRevision(t, s2, start2, caller2, "rev-retire-v2-empty", "V2 empty.",
		[]texturedoc.SourceEntity{a}, []string{"src-a"}, caller2.RunID, nil)
	obj2 := textureRetireRevisionObject(t, s2, start2.OwnerID, start2.ComputerID, rev2.RevisionID)
	var meta2 map[string]json.RawMessage
	if err := json.Unmarshal(obj2.Metadata, &meta2); err != nil {
		t.Fatal(err)
	}
	meta2[textureSourceSetMarkerKey] = mustJSONRawT(map[string]any{"form": "projected", "version": 2, "run_id": caller2.RunID})
	raw2, err := json.Marshal(meta2)
	if err != nil {
		t.Fatal(err)
	}
	obj2.Metadata = raw2
	obj2.ContentHash = objectgraph.ContentHash(obj2.ObjectKind, obj2.Body, obj2.Metadata)
	if _, err := s2.db.ExecContext(ctx, `UPDATE og_objects SET metadata = ?, content_hash = ? WHERE canonical_id = ?`, string(obj2.Metadata), obj2.ContentHash, obj2.CanonicalID); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []objectgraph.ObjectKind{TextureSourceRefObjectKind, TextureSourceEntityObjectKind} {
		objs, err := s2.ogStore.ListObjects(ctx, objectgraph.ListFilter{Kind: kind, OwnerID: start2.OwnerID, ComputerID: start2.ComputerID, Limit: 1000})
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range objs {
			if _, err := s2.db.ExecContext(ctx, `DELETE FROM og_objects WHERE canonical_id = ?`, o.CanonicalID); err != nil {
				t.Fatal(err)
			}
			if _, err := s2.db.ExecContext(ctx, `DELETE FROM og_key_index WHERE canonical_id = ?`, o.CanonicalID); err != nil {
				t.Fatal(err)
			}
		}
	}
	validateTextureRetireDerivedKeys(t, s2)
	tapeBefore := len(h2.cas.events)
	ops, err = s2.RetireTextureSourceSets(ctx, time.Now().UTC())
	if err != nil || ops != 0 || len(h2.cas.events) != tapeBefore {
		t.Fatalf("v2 zero-row revision: ops=%d err=%v tape %d -> %d", ops, err, tapeBefore, len(h2.cas.events))
	}
}

func TestTextureSourceSetRetirePlanUsesIndexes(t *testing.T) {
	withRetireKnobs(t)
	s := openTestStore(t)

	candQ, candArgs := textureSourceSetRetireCandidateSQL("doc-a", "obj:choir.source_ref:o:key-1", true, false, 64)
	candPlan := dbxplan.Plan(t, s.db, candQ, candArgs...)
	t.Logf("candidates plan: %s", candPlan)
	if !strings.Contains(candPlan, "idx_og_key_index_lookup") {
		t.Fatalf("candidates plan does not use idx_og_key_index_lookup: %s", candPlan)
	}
	if strings.Contains(strings.ToUpper(candPlan), "SCAN OG_OBJECTS") || strings.Contains(strings.ToUpper(candPlan), "SCAN OG_KEY_INDEX") || strings.Contains(strings.ToUpper(candPlan), "TEMP B-TREE") {
		t.Fatalf("candidates plan scans or sorts instead of seeking: %s", candPlan)
	}

	skipCandQ, skipCandArgs := textureSourceSetRetireCandidateSQL("doc-a", "", true, true, 64)
	skipCandPlan := dbxplan.Plan(t, s.db, skipCandQ, skipCandArgs...)
	t.Logf("candidates skip-doc plan: %s", skipCandPlan)
	if !strings.Contains(skipCandPlan, "idx_og_key_index_lookup") {
		t.Fatalf("candidates skip-doc plan does not use idx_og_key_index_lookup: %s", skipCandPlan)
	}
	if strings.Contains(strings.ToUpper(skipCandPlan), "SCAN OG_OBJECTS") || strings.Contains(strings.ToUpper(skipCandPlan), "SCAN OG_KEY_INDEX") || strings.Contains(strings.ToUpper(skipCandPlan), "TEMP B-TREE") {
		t.Fatalf("candidates skip-doc plan scans or sorts instead of seeking: %s", skipCandPlan)
	}

	countQ, countArgs := textureSourceSetRetireDocRefCountSQL()
	countArgs[1], countArgs[2] = "doc-a", 50001
	countPlan := dbxplan.Plan(t, s.db, countQ, countArgs...)
	t.Logf("doc ref count plan: %s", countPlan)
	if !strings.Contains(countPlan, "COVERING INDEX idx_og_key_index_lookup") {
		t.Fatalf("doc ref count plan does not use COVERING INDEX idx_og_key_index_lookup: %s", countPlan)
	}
	if !strings.Contains(countQ, "LIMIT ?") {
		t.Fatalf("doc ref count query is not bounded by LIMIT ?: %s", countQ)
	}

	refsQ, refsArgs := textureSourceSetRetireRefsByDocSQL("doc-a", []string{"rev-1", "rev-2"})
	refsPlan := dbxplan.BodyByRowid(t, s.db, "b", refsQ, refsArgs...)
	t.Logf("refs plan: %s", refsPlan)
	if !strings.Contains(refsPlan, "COVERING INDEX idx_og_key_index_lookup") {
		t.Fatalf("refs plan does not use COVERING INDEX idx_og_key_index_lookup: %s", refsPlan)
	}
	if !strings.Contains(refsPlan, "idx_og_objects_kind_id") {
		t.Fatalf("refs plan does not use idx_og_objects_kind_id: %s", refsPlan)
	}
	if strings.Contains(strings.ToUpper(refsPlan), "SCAN OG_OBJECTS") || strings.Contains(strings.ToUpper(refsPlan), "SCAN OG_KEY_INDEX") {
		t.Fatalf("refs plan scans instead of seeking: %s", refsPlan)
	}
	if strings.Contains(strings.ToUpper(refsPlan), "TEMP B-TREE") {
		t.Fatalf("refs plan uses TEMP B-TREE: %s", refsPlan)
	}
	if !strings.HasPrefix(refsPlan, "SEARCH k ") {
		t.Fatalf("refs plan does not drive from the key index: %s", refsPlan)
	}

	unQ, unArgs := textureSourceSetRetireRefsUnindexedProbeSQL()
	unPlan := dbxplan.Plan(t, s.db, unQ, unArgs...)
	t.Logf("unindexed probe plan: %s", unPlan)
	if !strings.Contains(unPlan, "idx_og_key_index_lookup") {
		t.Fatalf("unindexed probe plan does not use idx_og_key_index_lookup: %s", unPlan)
	}
	if strings.Contains(strings.ToUpper(unPlan), "SCAN OG_OBJECTS") || strings.Contains(strings.ToUpper(unPlan), "SCAN OG_KEY_INDEX") {
		t.Fatalf("unindexed probe plan scans: %s", unPlan)
	}
	if !strings.Contains(unQ, "LIMIT 1") {
		t.Fatalf("unindexed probe is not bounded LIMIT 1: %s", unQ)
	}
	if !strings.Contains(unQ, "'og_key_index/cursor'") || !strings.Contains(unQ, "h.object_kind = 'choir.source_ref'") {
		t.Fatalf("unindexed probe does not ignore sentinels or restrict to source_ref rows: %s", unQ)
	}

	badQ, badArgs := textureSourceSetRetireBadKeyProbeSQL()
	badPlan := dbxplan.Plan(t, s.db, badQ, badArgs...)
	t.Logf("bad key probe plan: %s", badPlan)
	if !strings.Contains(badPlan, "idx_og_key_index_bad") {
		t.Fatalf("bad key probe plan does not use idx_og_key_index_bad: %s", badPlan)
	}
	if strings.Contains(strings.ToUpper(badPlan), "SCAN OG_OBJECTS") || strings.Contains(strings.ToUpper(badPlan), "SCAN OG_KEY_INDEX") {
		t.Fatalf("bad key probe plan scans: %s", badPlan)
	}
	if !strings.Contains(badQ, "LIMIT 1") {
		t.Fatalf("bad key probe is not bounded LIMIT 1: %s", badQ)
	}

	headerQ := textureSourceSetRetireHeaderTargetSQL
	headerPlan := dbxplan.Plan(t, s.db, headerQ, "obj:choir.texture_revision:owner:key-1")
	t.Logf("header target plan: %s", headerPlan)
	if !strings.Contains(headerPlan, "USING INDEX") || !strings.Contains(headerPlan, "canonical_id=?") {
		t.Fatalf("header target plan does not seek og_objects by canonical_id: %s", headerPlan)
	}
	if strings.Contains(strings.ToUpper(headerPlan), "SCAN OG_OBJECTS") || strings.Contains(strings.ToLower(headerPlan), "og_bodies") {
		t.Fatalf("header target plan scans og_objects or joins og_bodies: %s", headerPlan)
	}
	if strings.Contains(headerQ, "og_bodies") {
		t.Fatalf("header target query reads og_bodies: %s", headerQ)
	}

	entQ := textureSourceSetRetireEntitiesByIDSQL(2)
	entPlan := dbxplan.BodyByRowid(t, s.db, "b", entQ, "id-1", "id-2")
	t.Logf("entities plan: %s", entPlan)
	if strings.Contains(strings.ToUpper(entPlan), "SCAN OG_OBJECTS") {
		t.Fatalf("entities plan scans og_objects instead of a primary-key seek: %s", entPlan)
	}
	if !strings.Contains(entPlan, "PRIMARY KEY") {
		t.Fatalf("entities plan does not use the og_objects primary key: %s", entPlan)
	}

	refByIDPlan := dbxplan.BodyByRowid(t, s.db, "b", textureSourceSetRetireRefByIDSQL, "id-1")
	t.Logf("ref-by-id plan: %s", refByIDPlan)
	if strings.Contains(strings.ToUpper(refByIDPlan), "SCAN OG_OBJECTS") {
		t.Fatalf("ref-by-id plan scans og_objects instead of seeking canonical_id: %s", refByIDPlan)
	}
	if !strings.Contains(refByIDPlan, "INDEX") || !strings.Contains(refByIDPlan, "canonical_id=?") {
		t.Fatalf("ref-by-id plan does not seek og_objects by canonical_id: %s", refByIDPlan)
	}

	legQ, legArgs := textureSourceSetRetireLegacyRefsSQL(map[string]bool{"doc-a": true}, []string{"rev-1"})
	legPlan := dbxplan.Plan(t, s.db, legQ, legArgs...)
	t.Logf("legacy refs plan: %s", legPlan)
	if !strings.Contains(legPlan, "idx_og_objects_kind_id") {
		t.Fatalf("legacy refs plan does not use idx_og_objects_kind_id: %s", legPlan)
	}
	legProbeQ, legProbeArgs := textureSourceSetRetireLegacyNullDocProbeSQL()
	legProbePlan := dbxplan.Plan(t, s.db, legProbeQ, legProbeArgs...)
	t.Logf("legacy null probe plan: %s", legProbePlan)
	if !strings.Contains(legProbePlan, "idx_og_objects_kind_id") {
		t.Fatalf("legacy null probe plan does not use idx_og_objects_kind_id: %s", legProbePlan)
	}
	if !strings.Contains(legProbeQ, "LIMIT 1") {
		t.Fatalf("legacy null probe is not bounded LIMIT 1: %s", legProbeQ)
	}
}

// B1 regression: two targets in one op share a revision_id across two
// owners/computers and an unmatched foreign ref row names that revision_id.
// Every matching target must be spared, deterministically, live and on replay.
func TestTextureSourceSetRetireSparesAllTargetsSharingRevisionID(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	ownerA, computerA := start.OwnerID, start.ComputerID
	ownerB, computerB := "owner-b1-other", "computer-b1-other"
	docA, docB := "doc-b1-a", "doc-b1-b"
	revID := "rev-b1-shared"
	a := projectedEntity("src-a", "https://example.com/a")
	revA, _ := textureRetireSeedRevisionScoped(t, s, ownerA, computerA, docA, revID, caller.RunID, "A.", []texturedoc.SourceEntity{a}, []string{"src-a"})
	revB, _ := textureRetireSeedRevisionScoped(t, s, ownerB, computerB, docB, revID, caller.RunID, "B.", []texturedoc.SourceEntity{a}, []string{"src-a"})

	// A foreign row (another computer) in doc A whose outer revision id names
	// the shared revision id. Its record does not match either target scope.
	foreignOwner, foreignComputer := ownerA, "foreign-computer"
	foreignCanonical, err := BuildTextureSourceRefCanonicalIDByScope(foreignOwner, foreignComputer, revID, "foreign-occurrence")
	if err != nil {
		t.Fatal(err)
	}
	foreignBody := map[string]any{
		"canonical_id": foreignCanonical, "owner_id": foreignOwner, "computer_id": foreignComputer,
		"doc_id": docA, "texture_revision_id": revID,
	}
	foreignObj, err := lifecycleObject(TextureSourceRefObjectKind, foreignOwner, foreignComputer, foreignCanonical+"\x00foreign", foreignBody, map[string]any{
		"canonical_id": foreignCanonical, "doc_id": docA, "texture_revision_id": revID, "computer_id": foreignComputer,
	}, revA.CreatedAt, revA.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	foreignRaw, err := json.Marshal(foreignObj)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpObject, CanonicalID: foreignObj.CanonicalID, Body: foreignRaw,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateDerivedKeys(ctx, objectgraph.DerivedKeyValidation{PageSize: 64}); err != nil {
		t.Fatalf("ValidateDerivedKeys: %v", err)
	}
	if !s.derivedKeys().Validated(objectgraph.KeySourceRefDocID) {
		t.Fatal("source_ref.doc_id was not validated")
	}

	canonicalA, err := lifecycleCanonicalID(ogKindTexRev, ownerA, computerA, revID)
	if err != nil {
		t.Fatal(err)
	}
	canonicalB, err := lifecycleCanonicalID(ogKindTexRev, ownerB, computerB, revID)
	if err != nil {
		t.Fatal(err)
	}
	entries := []computerevent.TextureSourceSetRetireEntry{
		{RevisionCanonicalID: canonicalA, RunID: caller.RunID},
		{RevisionCanonicalID: canonicalB, RunID: caller.RunID},
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].RevisionCanonicalID < entries[j].RevisionCanonicalID })
	body, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{Revisions: entries, Reason: "B1 determinism"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: body,
	}}); err != nil {
		t.Fatalf("append deterministic retire op: %v", err)
	}
	assertBothSpared := func(label string, st *Store) {
		t.Helper()
		for _, tc := range []struct{ owner, computer, revision string }{
			{ownerA, computerA, revA.RevisionID},
			{ownerB, computerB, revB.RevisionID},
		} {
			obj := textureRetireRevisionObject(t, st, tc.owner, tc.computer, tc.revision)
			if present, _, _ := textureRetireMarker(t, obj); present {
				t.Fatalf("%s: revision %s/%s/%s was stamped although a foreign ref names its shared revision_id", label, tc.owner, tc.computer, tc.revision)
			}
		}
		if refs, entities := sourceRowCount(t, st, ownerA, computerA); refs != 1 || entities != 1 {
			t.Fatalf("%s: A rows refs=%d entities=%d, want 1 and 1", label, refs, entities)
		}
		if refs, entities := sourceRowCount(t, st, ownerB, computerB); refs != 1 || entities != 1 {
			t.Fatalf("%s: B rows refs=%d entities=%d, want 1 and 1", label, refs, entities)
		}
		var foreignCount int
		if err := st.retireReader().QueryRowContext(ctx, `SELECT COUNT(*) FROM og_objects WHERE canonical_id = ?`, foreignObj.CanonicalID).Scan(&foreignCount); err != nil {
			t.Fatal(err)
		}
		if foreignCount != 1 {
			t.Fatalf("%s: foreign ref count=%d, want 1", label, foreignCount)
		}
	}
	assertBothSpared("live", s)
	// The planner must also spare both (no op appended) on repeated passes.
	for i := 0; i < 5; i++ {
		ops, err := s.RetireTextureSourceSets(ctx, time.Now().UTC())
		if err != nil || ops != 0 {
			t.Fatalf("planner pass %d = %d, %v; want 0, nil", i, ops, err)
		}
	}
	assertBothSpared("planner", s)

	replay := openProjectStore(t)
	if err := h.appender.ReconstructInto(ctx, replay); err != nil {
		t.Fatalf("replay the tape: %v", err)
	}
	assertBothSpared("replay", replay)
}

// An unindexed/malformed source_ref row whose outer metadata lacks doc_id but
// whose outer texture_revision_id names the target revision must not silently
// escape parity on a validated store: the indexed NULL-key probe reads it and
// spares the revision.
func TestTextureSourceSetRetireUnindexedMalformedRefSpares(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")
	rev, _ := textureRetireSeedRevision(t, s, start, caller, "rev-unindexed-target", "Unindexed.",
		[]texturedoc.SourceEntity{a}, []string{"src-a"}, caller.RunID, nil)
	foreignOwner, foreignComputer := owner, "foreign-unindexed"
	canonical, err := BuildTextureSourceRefCanonicalIDByScope(foreignOwner, foreignComputer, rev.RevisionID, "unindexed-occurrence")
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]any{
		"canonical_id": canonical, "owner_id": foreignOwner, "computer_id": foreignComputer,
		"texture_revision_id": rev.RevisionID,
	}
	// Outer metadata is valid JSON, has texture_revision_id, and has NO doc_id,
	// so its source_ref.doc_id key row is derive_ok=1 with key_value NULL.
	obj, err := lifecycleObject(TextureSourceRefObjectKind, foreignOwner, foreignComputer, canonical+"\x00unindexed", body,
		map[string]any{"texture_revision_id": rev.RevisionID, "computer_id": foreignComputer}, rev.CreatedAt, rev.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: raw,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateDerivedKeys(ctx, objectgraph.DerivedKeyValidation{PageSize: 64}); err != nil {
		t.Fatalf("ValidateDerivedKeys: %v", err)
	}
	if !s.derivedKeys().Validated(objectgraph.KeySourceRefDocID) {
		t.Fatal("source_ref.doc_id was not validated")
	}
	var nullKeys int
	if err := s.retireReader().QueryRowContext(ctx, `SELECT COUNT(*) FROM og_key_index WHERE key_name = ? AND key_value IS NULL AND canonical_id <> ''`, objectgraph.KeySourceRefDocID).Scan(&nullKeys); err != nil || nullKeys != 1 {
		t.Fatalf("NULL-key source_ref rows = %d, %v; want 1", nullKeys, err)
	}
	counts := map[string]int{}
	oldHook := textureRetireScanHook
	textureRetireScanHook = func(phase string, rows int) { counts[phase] += rows }
	t.Cleanup(func() { textureRetireScanHook = oldHook })
	ops, err := s.RetireTextureSourceSets(ctx, time.Now().UTC())
	if err != nil || ops != 0 {
		t.Fatalf("planner = %d, %v; want 0, nil (scans %v)", ops, err, counts)
	}
	objRev := textureRetireRevisionObject(t, s, owner, computer, rev.RevisionID)
	if present, _, _ := textureRetireMarker(t, objRev); present {
		t.Fatal("revision with an unindexed missing-doc_id ref was stamped")
	}
	if counts["refs_unindexed"] != 1 {
		t.Fatalf("unindexed NULL-key probe did not find the NULL key: scans %v", counts)
	}
	if counts["refs"] != 0 {
		t.Fatalf("fail-closed NULL-key probe still read ref bodies: scans %v", counts)
	}
	if refs, _ := sourceRowCount(t, s, owner, computer); refs != 1 {
		t.Fatalf("target refs = %d, want 1", refs)
	}
}

// retireReplaySeedProjection runs a hook just before the replay applies a
// texture source-set retirement batch, so the test can seed the cursor
// sentinel at the same point the live apply sees it.
type retireReplaySeedProjection struct {
	*Store
	beforeRetire func()
}

func (p *retireReplaySeedProjection) FinalizeReplayBatch(ctx context.Context, computerID, eventDigest string, receipt computerevent.Receipt, batch *computerevent.ProjectionBatch) error {
	if batch != nil && p.beforeRetire != nil {
		for _, op := range batch.Ops {
			if op.Kind == computerevent.ProjectionOpTextureSourceSetRetire {
				p.beforeRetire()
				break
			}
		}
	}
	return p.Store.FinalizeReplayBatch(ctx, computerID, eventDigest, receipt, batch)
}

// K23-B2 rev4: a surviving derived-key progress cursor sentinel row
// ('og_key_index/cursor', key_name 'source_ref.doc_id', key_value NULL) has
// the same NULL-key shape as a malformed/missing-doc_id source_ref key. The
// indexed NULL-key probe must ignore it (as it already ignores family marks
// and orphan key rows), so the planner retires an eligible verified revision,
// live apply retires it, and tape replay reaches the identical final state and
// witness.
func TestTextureSourceSetRetireIgnoresCursorSentinel(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a, b := projectedEntity("src-a", "https://example.com/a"), projectedEntity("src-b", "https://example.com/b")
	rev, _ := textureRetireSeedRevision(t, s, start, caller, "rev-retire-cursor-sentinel", "Cursor sentinel.",
		[]texturedoc.SourceEntity{a, b}, []string{"src-b", "src-a", "src-b"}, caller.RunID, nil)
	before := textureRetireReaderAnswers(t, s, start, rev.RevisionID, nil)
	validateTextureRetireDerivedKeys(t, s)
	seedCursorSentinel := func(st *Store) {
		t.Helper()
		if _, err := st.db.ExecContext(ctx, `INSERT OR REPLACE INTO og_key_index
			(canonical_id, key_name, key_value, owner_id, updated_at, content_hash, derive_ok)
			VALUES ('og_key_index/cursor', ?, NULL, ?, ?, ?, 1)`,
			objectgraph.KeySourceRefDocID, "cursor-sentinel-owner",
			time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), `{"v":1}`); err != nil {
			t.Fatalf("seed cursor sentinel: %v", err)
		}
	}
	seedCursorSentinel(s)
	var sentinels int
	if err := s.retireReader().QueryRowContext(ctx, `SELECT COUNT(*) FROM og_key_index
		WHERE canonical_id = 'og_key_index/cursor' AND key_name = ? AND key_value IS NULL`,
		objectgraph.KeySourceRefDocID).Scan(&sentinels); err != nil || sentinels != 1 {
		t.Fatalf("cursor sentinel rows = %d, %v; want 1", sentinels, err)
	}

	counts := map[string]int{}
	probeCalls := 0
	oldHook := textureRetireScanHook
	textureRetireScanHook = func(phase string, rows int) {
		counts[phase] += rows
		if phase == "refs_unindexed" {
			probeCalls++
		}
	}
	t.Cleanup(func() { textureRetireScanHook = oldHook })

	// Planner: the sentinel must not spare the revision.
	candidates, _, _, _, err := s.textureSourceSetRetireFindCandidates(ctx, 64, 64, nil)
	if err != nil {
		t.Fatalf("find candidates: %v", err)
	}
	if len(candidates) != 1 {
		t.Fatalf("candidates = %d, want 1: %+v", len(candidates), candidates)
	}
	revCanonical, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, rev.RevisionID)
	if err != nil {
		t.Fatal(err)
	}
	planned, newlySpared, err := s.textureSourceSetRetirePlan(ctx, candidates)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(newlySpared) != 0 {
		t.Fatalf("planner spared with only a cursor sentinel present: %v", newlySpared)
	}
	if len(planned) != 1 || planned[0].entry.RevisionCanonicalID != revCanonical || planned[0].entry.RunID != caller.RunID {
		t.Fatalf("planned = %+v, want %s run %q", planned, revCanonical, caller.RunID)
	}
	if probeCalls == 0 {
		t.Fatal("validated planner did not run the indexed NULL-key probe")
	}
	if counts["refs_unindexed"] != 0 {
		t.Fatalf("NULL-key probe matched a cursor sentinel row: scans %v", counts)
	}
	if counts["refs"] != 3 {
		t.Fatalf("planner refs scan = %d, want 3 (scans %v)", counts["refs"], counts)
	}
	if err := s.retireReader().QueryRowContext(ctx, `SELECT COUNT(*) FROM og_key_index
		WHERE canonical_id = 'og_key_index/cursor' AND key_name = ? AND key_value IS NULL`,
		objectgraph.KeySourceRefDocID).Scan(&sentinels); err != nil || sentinels != 1 {
		t.Fatalf("cursor sentinel vanished before live apply: rows=%d err=%v", sentinels, err)
	}

	// Live apply: RetireTextureSourceSets plans and applies the retirement op.
	counts = map[string]int{}
	probeCalls = 0
	ops, err := s.RetireTextureSourceSets(ctx, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if ops != 1 {
		t.Fatalf("RetireTextureSourceSets appended %d ops, want 1", ops)
	}
	if probeCalls < 2 {
		t.Fatalf("planner and live apply NULL-key probes ran %d times, want 2: scans %v", probeCalls, counts)
	}
	if counts["refs_unindexed"] != 0 {
		t.Fatalf("live planner or apply NULL-key probe matched the cursor sentinel: scans %v", counts)
	}
	assertRetired := func(label string, st *Store) {
		t.Helper()
		obj := textureRetireRevisionObject(t, st, owner, computer, rev.RevisionID)
		present, version, runID := textureRetireMarker(t, obj)
		if !present || version != 2 || runID != caller.RunID {
			t.Fatalf("%s marker = present %v version %d run_id %q; want v2 %q", label, present, version, runID, caller.RunID)
		}
		if want := objectgraph.ContentHash(obj.ObjectKind, obj.Body, obj.Metadata); obj.ContentHash != want {
			t.Fatalf("%s content_hash = %s, want %s", label, obj.ContentHash, want)
		}
		if refs, entities := sourceRowCount(t, st, owner, computer); refs != 0 || entities != 2 {
			t.Fatalf("%s rows: refs=%d entities=%d, want 0 and 2", label, refs, entities)
		}
		var keys int
		if err := st.retireReader().QueryRowContext(ctx, `SELECT COUNT(*) FROM og_key_index
			WHERE key_name = ? AND canonical_id NOT IN ('', 'og_key_index/cursor')`,
			objectgraph.KeySourceRefDocID).Scan(&keys); err != nil {
			t.Fatal(err)
		}
		if keys != 0 {
			t.Fatalf("%s derived source_ref.doc_id keys = %d, want 0", label, keys)
		}
	}
	assertRetired("live", s)
	after := textureRetireReaderAnswers(t, s, start, rev.RevisionID, before.Refs)
	requireSameJSON(t, "live refs after retirement", after.Refs, before.Refs)
	requireSameJSON(t, "live pinned after retirement", after.Pinned, before.Pinned)
	requireSameJSON(t, "live batch after retirement", after.Batch, before.Batch)

	// Tape replay: validate the replayed derived keys and seed the same cursor
	// sentinel just before the replayed retirement op, then compare final state
	// and witness.
	replay := openProjectStore(t)
	projection := &retireReplaySeedProjection{
		Store: replay,
		beforeRetire: func() {
			if err := replay.ValidateDerivedKeys(ctx, objectgraph.DerivedKeyValidation{PageSize: 64}); err != nil {
				t.Fatalf("replay ValidateDerivedKeys: %v", err)
			}
			seedCursorSentinel(replay)
		},
	}
	if err := h.appender.ReconstructInto(ctx, projection); err != nil {
		t.Fatalf("replay the tape: %v", err)
	}
	assertRetired("replay", replay)
	replayAfter := textureRetireReaderAnswers(t, replay, start, rev.RevisionID, before.Refs)
	requireSameJSON(t, "replay refs after retirement", replayAfter.Refs, before.Refs)
	requireSameJSON(t, "replay pinned after retirement", replayAfter.Pinned, after.Pinned)
	requireSameJSON(t, "replay batch after retirement", replayAfter.Batch, after.Batch)

	liveWitness, replayWitness := textureReplayWitness(t, s), textureReplayWitness(t, replay)
	if liveWitness.SchemaHash != replayWitness.SchemaHash || liveWitness.ContentRoot != replayWitness.ContentRoot ||
		!reflect.DeepEqual(liveWitness.Tables, replayWitness.Tables) || !reflect.DeepEqual(liveWitness.TableSchemas, replayWitness.TableSchemas) {
		var differing []string
		for name, want := range liveWitness.Tables {
			if got := replayWitness.Tables[name]; got != want {
				differing = append(differing, name)
			}
		}
		for name, want := range liveWitness.TableSchemas {
			if got := replayWitness.TableSchemas[name]; got != want {
				differing = append(differing, name+"(schema)")
			}
		}
		t.Fatalf("store witness differs: live %s/%s replay %s/%s differing %v",
			liveWitness.SchemaHash, liveWitness.ContentRoot, replayWitness.SchemaHash, replayWitness.ContentRoot, differing)
	}
}

// Scale/bounded-work proof: 20,000 unrelated source_ref rows across other
// documents must not be scanned by the planner candidate page or apply; every
// query runs through the validated source_ref.doc_id index and point reads.
func TestTextureSourceSetRetireScaleBoundedWork(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")
	// Document ids: "document-webcaptures" sorts before "other-doc-...".
	textureRetireSeedRevision(t, s, start, caller, "rev-scale-target", "Scale.", []texturedoc.SourceEntity{a},
		[]string{"src-a"}, caller.RunID, nil)

	const unrelated = 20000
	now := time.Date(2026, 12, 1, 13, 0, 0, 0, time.UTC)
	// Bulk-seed the unrelated source_ref rows (headers, bodies, and their
	// source_ref.doc_id key rows) in one transaction; only the fact that they
	// exist and are indexed matters to the bounded-work assertion.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	metaExpr := `json_object(
		'canonical_id', 'obj:choir.source_ref:test:key-' || printf('%064x', i+1),
		'doc_id', printf('other-doc-%03d', i/100),
		'texture_revision_id', printf('missing-rev-%05d', i),
		'computer_id', ?)`
	if _, err := tx.ExecContext(ctx, `WITH RECURSIVE seq(i) AS (
			SELECT 0 UNION ALL SELECT i+1 FROM seq WHERE i < ? - 1
		)
		INSERT INTO og_objects
			(canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, metadata, created_at, updated_at, tombstone, superseded_by, og_rec_claim, event_phase)
		SELECT 'obj:choir.source_ref:test:key-' || printf('%064x', i+1),
			'choir.source_ref', ?, ?, '', 'sha256:scale', `+metaExpr+`, ?, ?, 0, '', NULL, NULL
		FROM seq`, unrelated, owner, computer, computer, now, now); err != nil {
		t.Fatalf("seed unrelated ref headers: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO og_bodies (obj_id, body)
		SELECT obj_id, CAST('{}' AS BLOB) FROM og_objects
		WHERE canonical_id LIKE 'obj:choir.source_ref:test:key-%'`); err != nil {
		t.Fatalf("seed unrelated ref bodies: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO og_key_index
			(canonical_id, key_name, key_value, owner_id, updated_at, content_hash, derive_ok)
		SELECT canonical_id, ?, json_extract(metadata, '$.doc_id'), owner_id, updated_at, content_hash, 1
		FROM og_objects WHERE canonical_id LIKE 'obj:choir.source_ref:test:key-%'`, objectgraph.KeySourceRefDocID); err != nil {
		t.Fatalf("seed unrelated ref keys: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	validateStart := time.Now()
	if err := s.ValidateDerivedKeys(ctx, objectgraph.DerivedKeyValidation{PageSize: 100000, Logf: func(string, ...any) {}}); err != nil {
		t.Fatalf("ValidateDerivedKeys: %v", err)
	}
	t.Logf("scale validate 20k rows: %s", time.Since(validateStart).Round(time.Millisecond))
	if !s.derivedKeys().Validated(objectgraph.KeySourceRefDocID) {
		t.Fatal("source_ref.doc_id was not validated")
	}

	oldPerOp, oldMaxOps, oldDocs := textureSourceSetRetireRevisionsPerOp, textureSourceSetRetireMaxOps, textureSourceSetRetireDocumentsPerOp
	textureSourceSetRetireRevisionsPerOp, textureSourceSetRetireMaxOps, textureSourceSetRetireDocumentsPerOp = 1, 1, 1
	t.Cleanup(func() {
		textureSourceSetRetireRevisionsPerOp, textureSourceSetRetireMaxOps, textureSourceSetRetireDocumentsPerOp = oldPerOp, oldMaxOps, oldDocs
	})
	counts := map[string]int{}
	oldHook := textureRetireScanHook
	textureRetireScanHook = func(phase string, rows int) { counts[phase] += rows }
	t.Cleanup(func() { textureRetireScanHook = oldHook })

	started := time.Now()
	ops, err := s.RetireTextureSourceSets(ctx, time.Now().UTC())
	elapsed := time.Since(started)
	if err != nil || ops != 1 {
		t.Fatalf("RetireTextureSourceSets = %d, %v; want 1, nil (elapsed %s, scans %v)", ops, err, elapsed, counts)
	}
	obj := textureRetireRevisionObject(t, s, owner, computer, "rev-scale-target")
	if present, version, _ := textureRetireMarker(t, obj); !present || version != 2 {
		t.Fatalf("target marker = present %v version %d, want v2", present, version)
	}
	t.Logf("scale 20k unrelated refs: planner+apply %s, scan rows %v", elapsed.Round(time.Millisecond), counts)
	if counts["candidates"] > 64 || counts["refs"] > 4 || counts["entities"] > 4 || counts["refs_legacy"] != 0 || counts["candidates_legacy"] != 0 {
		t.Fatalf("bounded work violated: scan rows %v (candidates must be bounded, refs/entities O(doc refs), no legacy kind scan)", counts)
	}
	var remaining int
	if err := s.retireReader().QueryRowContext(ctx, `SELECT COUNT(*) FROM og_objects WHERE object_kind = 'choir.source_ref'`).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != unrelated {
		t.Fatalf("remaining unrelated refs = %d, want %d", remaining, unrelated)
	}
	if refs, entities := sourceRowCount(t, s, owner, computer); refs != unrelated || entities != 1 {
		t.Fatalf("rows after scale retirement refs=%d entities=%d, want %d and 1", refs, entities, unrelated)
	}
}

// Cursor proof: a spared document is not re-scanned from the front on the next
// pass; the persisted (key_value, canonical_id) cursor resumes after it.
func TestTextureSourceSetRetireCursorAdvancesPastSpared(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")
	// Spared document sorts first (doc-a-spared < doc-b-target).
	textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-a-spared", "rev-a-spared", caller.RunID, "Spare.",
		[]texturedoc.SourceEntity{a}, []string{"src-a"})
	textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-b-target", "rev-b-target", caller.RunID, "Retire.",
		[]texturedoc.SourceEntity{a}, []string{"src-a"})
	// Corrupt doc-a's ref record metadata inside its body so it fails parity
	// and is spared; its outer doc_id key stays valid and indexed.
	patchSourceBodies(t, s, `object_kind = 'choir.source_ref' AND json_extract(metadata, '$.doc_id') = 'doc-a-spared'`, "$.metadata.legacy_writer_note", "not derivable")
	if err := s.ValidateDerivedKeys(ctx, objectgraph.DerivedKeyValidation{PageSize: 64}); err != nil {
		t.Fatalf("ValidateDerivedKeys: %v", err)
	}
	if !s.derivedKeys().Validated(objectgraph.KeySourceRefDocID) {
		t.Fatal("source_ref.doc_id was not validated")
	}
	oldPerOp, oldMaxOps, oldDocs := textureSourceSetRetireRevisionsPerOp, textureSourceSetRetireMaxOps, textureSourceSetRetireDocumentsPerOp
	textureSourceSetRetireRevisionsPerOp, textureSourceSetRetireMaxOps, textureSourceSetRetireDocumentsPerOp = 1, 1, 1
	t.Cleanup(func() {
		textureSourceSetRetireRevisionsPerOp, textureSourceSetRetireMaxOps, textureSourceSetRetireDocumentsPerOp = oldPerOp, oldMaxOps, oldDocs
	})
	counts := map[string]int{}
	oldHook := textureRetireScanHook
	textureRetireScanHook = func(phase string, rows int) { counts[phase] += rows }
	t.Cleanup(func() { textureRetireScanHook = oldHook })

	ops, err := s.RetireTextureSourceSets(ctx, time.Now().UTC())
	if err != nil || ops != 0 {
		t.Fatalf("first pass (spared doc) = %d, %v; want 0, nil", ops, err)
	}
	if counts["candidates"] > 32 {
		t.Fatalf("first pass candidate rows = %d, want bounded page", counts["candidates"])
	}
	counts = map[string]int{}
	ops, err = s.RetireTextureSourceSets(ctx, time.Now().UTC())
	if err != nil || ops != 1 {
		t.Fatalf("second pass (target doc) = %d, %v; want 1, nil", ops, err)
	}
	if counts["candidates"] > 32 {
		t.Fatalf("second pass candidate rows = %d, want bounded page", counts["candidates"])
	}
	// The cursor advanced past the spared doc: its row was not read again.
	var sparedKey int
	if err := s.retireReader().QueryRowContext(ctx, `SELECT COUNT(*) FROM og_key_index WHERE key_name = 'source_ref.doc_id' AND key_value = 'doc-a-spared'`).Scan(&sparedKey); err != nil || sparedKey != 1 {
		t.Fatalf("spared key rows = %d, %v; want 1", sparedKey, err)
	}
}

// Backlog proof: the drain loop runs bounded passes until a pass retires
// nothing instead of waiting a day between passes.
func TestTextureSourceSetRetireBacklogDrains(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	a := projectedEntity("src-a", "https://example.com/a")
	for i := 0; i < 3; i++ {
		textureRetireSeedRevision(t, s, start, caller, fmt.Sprintf("rev-backlog-%d", i), fmt.Sprintf("Backlog %d.", i),
			[]texturedoc.SourceEntity{a}, []string{"src-a"}, caller.RunID, nil)
	}
	oldPerOp, oldMaxOps, oldDocs := textureSourceSetRetireRevisionsPerOp, textureSourceSetRetireMaxOps, textureSourceSetRetireDocumentsPerOp
	textureSourceSetRetireRevisionsPerOp, textureSourceSetRetireMaxOps, textureSourceSetRetireDocumentsPerOp = 1, 1, 1
	t.Cleanup(func() {
		textureSourceSetRetireRevisionsPerOp, textureSourceSetRetireMaxOps, textureSourceSetRetireDocumentsPerOp = oldPerOp, oldMaxOps, oldDocs
	})
	validateTextureRetireDerivedKeys(t, s)
	ops, passes, err := s.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), time.Millisecond, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ops != 3 || passes != 4 {
		t.Fatalf("backlog drain = %d ops in %d passes, want 3 ops in 4 passes", ops, passes)
	}
	if refs, _ := sourceRowCount(t, s, start.OwnerID, start.ComputerID); refs != 0 {
		t.Fatalf("backlog left %d refs, want 0", refs)
	}
	// ready=false stops after the current pass without looping again.
	if ops, passes, err := s.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), time.Millisecond, func() bool { return false }); err != nil || ops != 0 || passes != 1 {
		t.Fatalf("ready=false backlog = %d ops in %d passes, %v; want 0 in 1", ops, passes, err)
	}
	var nilStore *Store
	if ops, passes, err := nilStore.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), time.Millisecond, nil); err != nil || ops != 0 || passes != 0 {
		t.Fatalf("nil store backlog = %d ops in %d passes, %v", ops, passes, err)
	}
}

// Planner guard: before source_ref.doc_id is validated the live planner does
// nothing (no kind scan inside the writer lock); apply still replays on an
// unvalidated store.
func TestTextureSourceSetRetirePlannerWaitsForValidatedDocIndex(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	a := projectedEntity("src-a", "https://example.com/a")
	textureRetireSeedRevision(t, s, start, caller, "rev-wait-validate", "Wait.", []texturedoc.SourceEntity{a},
		[]string{"src-a"}, caller.RunID, nil)
	if s.textureSourceSetRetireDerivedKeysValidated() {
		t.Fatal("setup: source_ref.doc_id already validated")
	}
	counts := map[string]int{}
	oldHook := textureRetireScanHook
	textureRetireScanHook = func(phase string, rows int) { counts[phase] += rows }
	t.Cleanup(func() { textureRetireScanHook = oldHook })
	tapeBefore := len(h.cas.events)
	ops, err := s.RetireTextureSourceSets(ctx, time.Now().UTC())
	if err != nil || ops != 0 {
		t.Fatalf("unvalidated planner = %d, %v; want 0, nil (scans %v)", ops, err, counts)
	}
	if len(counts) != 0 {
		t.Fatalf("unvalidated planner scanned despite guard: %v", counts)
	}
	if len(h.cas.events) != tapeBefore {
		t.Fatalf("unvalidated planner moved the tape")
	}
	if present, _, _ := textureRetireMarker(t, textureRetireRevisionObject(t, s, start.OwnerID, start.ComputerID, "rev-wait-validate")); present {
		t.Fatal("unvalidated planner stamped the revision")
	}
}

// Backlog readiness is re-checked after the yield before another pass starts.
func TestTextureSourceSetRetireBacklogRechecksReadyAfterYield(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	a := projectedEntity("src-a", "https://example.com/a")
	for i := 0; i < 2; i++ {
		textureRetireSeedRevision(t, s, start, caller, fmt.Sprintf("rev-ready-%d", i), fmt.Sprintf("Ready %d.", i),
			[]texturedoc.SourceEntity{a}, []string{"src-a"}, caller.RunID, nil)
	}
	oldPerOp, oldMaxOps, oldDocs := textureSourceSetRetireRevisionsPerOp, textureSourceSetRetireMaxOps, textureSourceSetRetireDocumentsPerOp
	textureSourceSetRetireRevisionsPerOp, textureSourceSetRetireMaxOps, textureSourceSetRetireDocumentsPerOp = 1, 1, 1
	t.Cleanup(func() {
		textureSourceSetRetireRevisionsPerOp, textureSourceSetRetireMaxOps, textureSourceSetRetireDocumentsPerOp = oldPerOp, oldMaxOps, oldDocs
	})
	validateTextureRetireDerivedKeys(t, s)
	calls := 0
	ready := func() bool {
		calls++
		return calls == 1
	}
	ops, passes, err := s.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), time.Millisecond, ready)
	if err != nil {
		t.Fatal(err)
	}
	if ops != 1 || passes != 1 {
		t.Fatalf("backlog with ready turning false during yield = %d ops in %d passes, want 1 in 1", ops, passes)
	}
	if calls != 2 {
		t.Fatalf("ready calls = %d, want 2 (before and after yield)", calls)
	}
}

// The legacy and indexed SQL expressions both mirror objectgraph's
// derived_keys jsonTextSQL extractor for source_ref.doc_id.
func TestTextureSourceSetRetireDocKeyExprMatchesDerivedExtractor(t *testing.T) {
	s := openTestStore(t)
	query := `SELECT (` + textureSourceSetRetireMetadataDocExpr + `) FROM (SELECT ? AS metadata) h`
	cases := []struct {
		raw  string
		want sql.NullString
	}{
		{`{"doc_id":"doc-a"}`, sql.NullString{String: "doc-a", Valid: true}},
		{`{"doc_id":true}`, sql.NullString{String: "true", Valid: true}},
		{`{"doc_id":false}`, sql.NullString{String: "false", Valid: true}},
		{`{"doc_id":123}`, sql.NullString{String: "123", Valid: true}},
		{`{"doc_id":["x"]}`, sql.NullString{String: `["x"]`, Valid: true}},
		{`{}`, sql.NullString{}},
		{`{"doc_id":null}`, sql.NullString{}},
		{`null`, sql.NullString{}},
		{`{"doc_id":`, sql.NullString{}},
	}
	for _, tc := range cases {
		var got sql.NullString
		if err := s.db.QueryRowContext(context.Background(), query, tc.raw).Scan(&got); err != nil {
			t.Fatalf("evaluate doc key expr for %q: %v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("doc key expr for %q = %+v, want %+v", tc.raw, got, tc.want)
		}
	}
}

// B2 regression: a choir.source_ref whose outer metadata has {"doc_id": true},
// a numeric doc_id, a missing/null doc_id or malformed JSON must produce the
// exact same retirement decision on a validated (og_key_index) store and an
// unvalidated (replay) store. Boolean true is the word "true", never "1".
func TestTextureSourceSetRetireDocKeyParityValidatedAndUnvalidated(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	type testCase struct {
		name             string
		goodDocID        string
		metadataOverride string
		mutate           func(map[string]any, string)
		wantRetired      bool
	}
	cases := []testCase{
		{
			name:        "valid doc_id retires",
			goodDocID:   "doc-b2-good",
			wantRetired: true,
		},
		{
			name:        "boolean true doc_id retires unrelated target on both",
			goodDocID:   "doc-b2-good",
			mutate:      func(m map[string]any, _ string) { m["doc_id"] = true },
			wantRetired: true,
		},
		{
			name:        "numeric doc_id retires unrelated target on both",
			goodDocID:   "doc-b2-good",
			mutate:      func(m map[string]any, _ string) { m["doc_id"] = 123 },
			wantRetired: true,
		},
		{
			name:      "boolean true doc_id does not match document 1 as 1",
			goodDocID: "1",
			mutate: func(m map[string]any, goodRevID string) {
				m["doc_id"] = true
				m["texture_revision_id"] = goodRevID
			},
			wantRetired: true,
		},
		{
			name:        "missing doc_id spares all targets on both",
			goodDocID:   "doc-b2-good",
			mutate:      func(m map[string]any, _ string) { delete(m, "doc_id") },
			wantRetired: false,
		},
		{
			name:        "malformed doc_id array retires unrelated target on both",
			goodDocID:   "doc-b2-good",
			mutate:      func(m map[string]any, _ string) { m["doc_id"] = []string{"x"} },
			wantRetired: true,
		},
		{
			name:             "non-object metadata JSON spares all targets on both",
			goodDocID:        "doc-b2-good",
			metadataOverride: `null`,
			wantRetired:      false,
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			run := func(t *testing.T, validated bool) bool {
				h, start, caller := newTextureRetireHarness(t)
				s := h.live
				owner, computer := start.OwnerID, start.ComputerID
				a := projectedEntity("src-a", "https://example.com/a")
				textureRetireSeedRevisionScoped(t, s, owner, computer, tc.goodDocID, "rev-b2-good", caller.RunID,
					"Good.", []texturedoc.SourceEntity{a}, []string{"src-a"})
				_, otherGraph := textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-b2-other", "rev-b2-other", caller.RunID,
					"Other.", []texturedoc.SourceEntity{a}, []string{"src-a"})
				otherRec := otherGraph.SourceRefs[0]
				otherObjID, err := lifecycleSourceGraphCanonicalID(TextureSourceRefObjectKind, otherRec.OwnerID, otherRec.ComputerID, otherRec.CanonicalID+"\x00"+otherRec.VersionID)
				if err != nil {
					t.Fatal(err)
				}
				var metadata string
				var body []byte
				if err := s.db.QueryRowContext(ctx, `SELECT CAST(h.metadata AS TEXT), b.body
					FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id WHERE h.canonical_id = ?`, otherObjID).Scan(&metadata, objectgraph.ScanBody(&body)); err != nil {
					t.Fatalf("read other ref %s: %v", otherObjID, err)
				}
				rawMeta := []byte(metadata)
				if tc.metadataOverride != "" {
					rawMeta = []byte(tc.metadataOverride)
				} else if tc.mutate != nil {
					var meta map[string]any
					if err := json.Unmarshal([]byte(metadata), &meta); err != nil {
						t.Fatal(err)
					}
					tc.mutate(meta, "rev-b2-good")
					rawMeta, err = json.Marshal(meta)
					if err != nil {
						t.Fatal(err)
					}
				}
				hash := objectgraph.ContentHash(TextureSourceRefObjectKind, body, rawMeta)
				if _, err := s.db.ExecContext(ctx, `UPDATE og_objects SET metadata = ?, content_hash = ? WHERE canonical_id = ?`,
					string(rawMeta), hash, otherObjID); err != nil {
					t.Fatalf("mutate other ref metadata: %v", err)
				}
				if validated {
					validateTextureRetireDerivedKeys(t, s)
				} else if s.textureSourceSetRetireDerivedKeysValidated() {
					t.Fatal("setup: unvalidated store source_ref.doc_id unexpectedly validated")
				}
				targetCanonical, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, "rev-b2-good")
				if err != nil {
					t.Fatal(err)
				}
				opBody, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
					Revisions: []computerevent.TextureSourceSetRetireEntry{{RevisionCanonicalID: targetCanonical, RunID: caller.RunID}},
					Reason:    "B2 doc key parity",
				})
				if err != nil {
					t.Fatal(err)
				}
				if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
					Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: opBody,
				}}); err != nil {
					t.Fatalf("apply retire op: %v", err)
				}
				obj := textureRetireRevisionObject(t, s, owner, computer, "rev-b2-good")
				present, version, _ := textureRetireMarker(t, obj)
				if present && version != 2 {
					t.Fatalf("marker version = %d, want 2", version)
				}
				return present
			}
			validatedRetired := run(t, true)
			unvalidatedRetired := run(t, false)
			if validatedRetired != tc.wantRetired {
				t.Fatalf("validated store retired=%v, want %v", validatedRetired, tc.wantRetired)
			}
			if unvalidatedRetired != tc.wantRetired {
				t.Fatalf("unvalidated store retired=%v, want %v", unvalidatedRetired, tc.wantRetired)
			}
			if validatedRetired != unvalidatedRetired {
				t.Fatalf("validated retired=%v, unvalidated retired=%v: decision diverges", validatedRetired, unvalidatedRetired)
			}
		})
	}
}

func TestTextureSourceSetRetireRejectsBadBodyDirect(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	s := openTestStore(t)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for name, body := range map[string][]byte{
		"malformed": []byte(`{"revisions":`),
		"empty":     []byte(`{"revisions":[]}`),
		"oversize":  []byte(`{"revisions":[` + strings.Repeat(`{"revision_canonical_id":"obj:choir.texture_revision:b3duZXI6a2V5:key-00000000000000000000000000000000000000000000000000000000000000","run_id":""},`, 129) + `{}]}`),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := projectTextureSourceSetRetire(ctx, tx, body, s.derivedKeys()); err == nil || !errors.Is(err, computerevent.ErrProjectionBatchInvalid) {
				t.Fatalf("apply %s body err = %v, want ErrProjectionBatchInvalid", name, err)
			}
		})
	}
}

// Failure list for streaming retirement (live Paper 2026-12-25 OOM, 3.03 GiB
// retained in textureSourceSetRetirePlan across 362 revisions):
//  1. textureSourceSetRetirePlan retains all candidate obj.Body and decoded
//     types.Revision structs simultaneously (N * revision_size live heap).
//  2. projectTextureSourceSetRetire retains all op entry obj.Body and decoded
//     types.Revision structs simultaneously during apply.
//  3. Header metadata omitting doc_id breaks candidate target resolution or
//     spares a valid revision.
//  4. Header metadata whose doc_id disagrees with body rev.DocID causes the
//     planner or apply to miss the revision's true refs or wrongly retire it.
//  5. A corrupt revision body or mismatched ref breaks planning/apply or fails
//     to spare only the bad revision while retiring valid ones.
//  6. Live apply and tape replay disagree on markers, refs, derived keys, or
//     store witness.
func TestTextureSourceSetRetireStreamsRevisionsBoundedMemory(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")

	const totalValid = 48
	const bodySize = 256 << 10
	bigText := strings.Repeat("p", bodySize)
	bigEntity := projectedEntity("src-a", "https://example.com/a")
	bigEntity.ReaderSnapshot = map[string]any{"text": strings.Repeat("s", bodySize)}

	var candidates []textureSourceSetRetireCandidate
	validIDs := make([]string, 0, totalValid)
	rewriteMeta := func(revID string, mutate func(map[string]any)) {
		t.Helper()
		cid, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, revID)
		if err != nil {
			t.Fatal(err)
		}
		var metaRaw string
		var body []byte
		if err := s.db.QueryRowContext(ctx, `SELECT CAST(h.metadata AS TEXT), b.body
			FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id WHERE h.canonical_id = ?`, cid).Scan(&metaRaw, objectgraph.ScanBody(&body)); err != nil {
			t.Fatalf("read rev %s: %v", revID, err)
		}
		var meta map[string]any
		if err := json.Unmarshal([]byte(metaRaw), &meta); err != nil {
			t.Fatal(err)
		}
		mutate(meta)
		rawMeta, err := json.Marshal(meta)
		if err != nil {
			t.Fatal(err)
		}
		hash := objectgraph.ContentHash(ogKindTexRev, body, rawMeta)
		if _, err := s.db.ExecContext(ctx, `UPDATE og_objects SET metadata = ?, content_hash = ? WHERE canonical_id = ?`,
			string(rawMeta), hash, cid); err != nil {
			t.Fatalf("rewrite rev %s metadata: %v", revID, err)
		}
	}
	addCand := func(docID, revID string) string {
		cid, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, revID)
		if err != nil {
			t.Fatal(err)
		}
		candidates = append(candidates, textureSourceSetRetireCandidate{target: textureRetireTarget{
			Scope: textureRetireScope{OwnerID: owner, ComputerID: computer}, RevisionID: revID, DocID: docID, CanonicalID: cid,
		}})
		return cid
	}

	for i := 0; i < totalValid; i++ {
		docID := fmt.Sprintf("doc-stream-%d", i%4)
		revID := fmt.Sprintf("rev-stream-%03d", i)
		textureRetireSeedRevisionScoped(t, s, owner, computer, docID, revID, caller.RunID, bigText,
			[]texturedoc.SourceEntity{bigEntity}, []string{"src-a"})
		validIDs = append(validIDs, revID)
		addCand(docID, revID)
	}
	// Missing doc_id in outer metadata on more than one revision: each must
	// fall back to a discarded body read and retire.
	rewriteMeta("rev-stream-000", func(m map[string]any) { delete(m, "doc_id") })
	rewriteMeta("rev-stream-002", func(m map[string]any) { delete(m, "doc_id") })
	// Wrong doc_id in outer metadata: must reload refs for true body rev.DocID and retire.
	rewriteMeta("rev-stream-001", func(m map[string]any) { m["doc_id"] = "doc-stream-wrong-header" })

	// Corrupt revision body: must be spared as revision_unusable.
	corruptRevID := "rev-stream-corrupt"
	corruptCID, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, corruptRevID)
	if err != nil {
		t.Fatal(err)
	}
	corruptMeta := lifecycleMetadata("revision_id", corruptRevID, computer, "traj-corrupt", 1)
	corruptMeta["doc_id"] = "doc-stream-0"
	corruptMetaRaw, err := json.Marshal(corruptMeta)
	if err != nil {
		t.Fatal(err)
	}
	corruptBody := []byte("{not-json")
	corruptObj := objectgraph.Object{
		CanonicalID: corruptCID, ObjectKind: ogKindTexRev, OwnerID: owner, ComputerID: computer,
		VersionID: "v-corrupt", ContentHash: objectgraph.ContentHash(ogKindTexRev, corruptBody, corruptMetaRaw),
		Body: corruptBody, Metadata: corruptMetaRaw, CreatedAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
		UpdatedAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
	}
	corruptRaw, err := json.Marshal(corruptObj)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpObject, CanonicalID: corruptObj.CanonicalID, Body: corruptRaw,
	}}); err != nil {
		t.Fatalf("seed corrupt revision: %v", err)
	}
	addCand("doc-stream-0", corruptRevID)

	// Mismatched ref metadata on its own document: must be spared as
	// ref_field_metadata_source_entity_version_id (the derived run id moves the
	// expected entity version, named before created_run_id).
	sparedDoc, sparedRevID := "doc-stream-spared", "rev-stream-spared"
	sparedRev, sparedGraph := textureRetireSeedRevisionScoped(t, s, owner, computer, sparedDoc, sparedRevID, caller.RunID,
		"Spared.", []texturedoc.SourceEntity{a}, []string{"src-a"})
	sparedRef := sparedGraph.SourceRefs[0]
	sparedRefCID, err := lifecycleSourceGraphCanonicalID(TextureSourceRefObjectKind, sparedRef.OwnerID, sparedRef.ComputerID, sparedRef.CanonicalID+"\x00"+sparedRef.VersionID)
	if err != nil {
		t.Fatal(err)
	}
	var sparedRefMeta map[string]any
	if err := json.Unmarshal(sparedRef.Metadata, &sparedRefMeta); err != nil {
		t.Fatal(err)
	}
	sparedRefMeta["created_run_id"] = "other-run"
	sparedRef.Metadata, err = json.Marshal(sparedRefMeta)
	if err != nil {
		t.Fatal(err)
	}
	sparedRef.VersionID, sparedRef.ContentHash = "", ""
	normRef, err := normalizeTextureSourceRefGraphRecord(sparedRef, sparedRev, sparedRev.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	normObjs, _, err := s.lifecycleSourceGraphBatch(ctx, sparedRev, TextureSourceGraphWriteSet{SourceRefs: []TextureSourceRefGraphRecord{normRef}}, sparedRev.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	// Replace the original ref row with the mismatched one via direct update (same setup pattern as parity tests).
	if _, err := s.db.ExecContext(ctx, `DELETE FROM og_objects WHERE canonical_id = ?`, sparedRefCID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM og_key_index WHERE canonical_id = ?`, sparedRefCID); err != nil {
		t.Fatal(err)
	}
	normRaw, err := json.Marshal(normObjs[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpObject, CanonicalID: normObjs[0].CanonicalID, Body: normRaw,
	}}); err != nil {
		t.Fatal(err)
	}
	addCand(sparedDoc, sparedRevID)

	validateTextureRetireDerivedKeys(t, s)

	// Measure peak live heap growth during planning and apply, both after
	// prepare and after entity load/verification. Snapshot text alone is
	// 48 * 256 KiB = 12 MiB, and retained expectedEntities + loaded entity
	// rows together are ~24 MiB; streaming stays well under 8 MiB.
	const maxAllowedDelta = 8 << 20
	var baseHeap, peakPlanDelta, peakApplyDelta uint64
	var planPrepareSamples, planVerifySamples, applyPrepareSamples, applyVerifySamples int
	samplePeak := func(phase string) {
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		var delta uint64
		if ms.HeapAlloc > baseHeap {
			delta = ms.HeapAlloc - baseHeap
		}
		switch phase {
		case "plan":
			planPrepareSamples++
			if delta > peakPlanDelta {
				peakPlanDelta = delta
			}
		case "plan_verify":
			planVerifySamples++
			if delta > peakPlanDelta {
				peakPlanDelta = delta
			}
		case "apply":
			applyPrepareSamples++
			if delta > peakApplyDelta {
				peakApplyDelta = delta
			}
		case "apply_verify":
			applyVerifySamples++
			if delta > peakApplyDelta {
				peakApplyDelta = delta
			}
		}
	}
	oldAfter := textureRetireAfterPrepareHook
	oldVerify := textureRetireAfterVerifyHook
	textureRetireAfterPrepareHook = samplePeak
	textureRetireAfterVerifyHook = samplePeak
	t.Cleanup(func() {
		textureRetireAfterPrepareHook = oldAfter
		textureRetireAfterVerifyHook = oldVerify
	})

	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	baseHeap = ms.HeapAlloc

	planned, newlySpared, err := s.textureSourceSetRetirePlan(ctx, candidates)
	if err != nil {
		t.Fatalf("textureSourceSetRetirePlan: %v", err)
	}
	if len(planned) != totalValid {
		t.Fatalf("planned = %d, want %d (spared=%v)", len(planned), totalValid, newlySpared)
	}
	if len(newlySpared) != 2 {
		t.Fatalf("newlySpared = %v, want 2 (corrupt + mismatched ref)", newlySpared)
	}
	sparedByID := map[string]textureRetireSpareReason{}
	for _, sp := range newlySpared {
		sparedByID[sp.canonicalID] = sp.reason
	}
	sparedRevCID, _ := lifecycleCanonicalID(ogKindTexRev, owner, computer, sparedRevID)
	if sparedByID[corruptCID] != textureRetireSpareRevisionUnusable {
		t.Fatalf("corrupt spare reason = %q, want %q", sparedByID[corruptCID], textureRetireSpareRevisionUnusable)
	}
	if want := textureRetireSpareReason("ref_field_metadata_source_entity_version_id"); sparedByID[sparedRevCID] != want {
		t.Fatalf("mismatched ref spare reason = %q, want %q", sparedByID[sparedRevCID], want)
	}

	// Build one op containing all planned revisions plus both spared ones to test apply streaming too.
	entries := make([]computerevent.TextureSourceSetRetireEntry, 0, len(planned)+2)
	for _, p := range planned {
		entries = append(entries, p.entry)
	}
	entries = append(entries,
		computerevent.TextureSourceSetRetireEntry{RevisionCanonicalID: corruptCID, RunID: caller.RunID},
		computerevent.TextureSourceSetRetireEntry{RevisionCanonicalID: sparedRevCID, RunID: caller.RunID},
	)
	sort.Slice(entries, func(i, j int) bool { return entries[i].RevisionCanonicalID < entries[j].RevisionCanonicalID })
	opBody, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
		Revisions: entries,
		Reason:    "streaming memory test",
	})
	if err != nil {
		t.Fatal(err)
	}

	runtime.GC()
	runtime.ReadMemStats(&ms)
	baseHeap = ms.HeapAlloc
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: opBody,
	}}); err != nil {
		t.Fatalf("apply streaming retire op: %v", err)
	}

	t.Logf("planner peak live heap delta = %.2f MiB (prepare samples=%d verify samples=%d); apply peak = %.2f MiB (prepare samples=%d verify samples=%d)",
		float64(peakPlanDelta)/(1<<20), planPrepareSamples, planVerifySamples,
		float64(peakApplyDelta)/(1<<20), applyPrepareSamples, applyVerifySamples)
	if planPrepareSamples == 0 || planVerifySamples == 0 || applyPrepareSamples == 0 || applyVerifySamples == 0 {
		t.Errorf("heap samples missing: plan prepare=%d verify=%d, apply prepare=%d verify=%d",
			planPrepareSamples, planVerifySamples, applyPrepareSamples, applyVerifySamples)
	}
	if peakPlanDelta > maxAllowedDelta {
		t.Errorf("planner peak live heap delta = %.2f MiB, want <= %.2f MiB", float64(peakPlanDelta)/(1<<20), float64(maxAllowedDelta)/(1<<20))
	}
	if peakApplyDelta > maxAllowedDelta {
		t.Errorf("apply peak live heap delta = %.2f MiB, want <= %.2f MiB", float64(peakApplyDelta)/(1<<20), float64(maxAllowedDelta)/(1<<20))
	}

	// Verify all valid revisions (including missing/wrong metadata doc_id) retired, bad ones spared.
	for _, revID := range validIDs {
		obj := textureRetireRevisionObject(t, s, owner, computer, revID)
		if present, version, _ := textureRetireMarker(t, obj); !present || version != 2 {
			t.Fatalf("valid rev %s marker present=%v version=%d, want v2", revID, present, version)
		}
	}
	if present, _, _ := textureRetireMarker(t, textureRetireRevisionObject(t, s, owner, computer, sparedRevID)); present {
		t.Fatalf("mismatched ref revision was stamped")
	}
}

// TestTextureSourceSetRetireStreamsReplaysMissingDocIDAndCorrupt verifies
// live/replay parity through the tape only (no direct UPDATE og_objects edits)
// when a batch mixes a normal revision, a revision whose metadata omits doc_id
// (header fallback), and a corrupt-body revision whose header looks valid
// (batch-level mismatch reconciliation).
func TestTextureSourceSetRetireStreamsReplaysMissingDocIDAndCorrupt(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// 1. Normal verified revision.
	normalRev, _ := textureRetireSeedRevision(t, s, start, caller, "rev-stream-replay-normal", "Normal.",
		[]texturedoc.SourceEntity{a}, []string{"src-a"}, caller.RunID, nil)

	// 2. Verified revision whose outer metadata omits doc_id (forces header fallback).
	noDocRevID := "rev-stream-replay-nodoc"
	rawRev := types.Revision{
		RevisionID: noDocRevID, ParentRevisionID: start.InitialRevision.RevisionID,
		AuthorKind: types.AuthorAppAgent, AuthorLabel: "appagent",
		BodyDoc: mustJSONRawT(projectedBody("No doc_id header.", []string{"src-a"})), SourceEntities: mustJSONRawT([]texturedoc.SourceEntity{a}),
		OwnerID: owner, ComputerID: computer, DocID: start.InitialDocument.DocID,
		TrajectoryID: start.TrajectoryID, CreatedAt: now,
	}
	noDocRev, _, _, err := prepareTextureRevisionV2(rawRev)
	if err != nil {
		t.Fatal(err)
	}
	noDocRev.OwnerID, noDocRev.ComputerID, noDocRev.DocID, noDocRev.TrajectoryID, noDocRev.CreatedAt =
		owner, computer, start.InitialDocument.DocID, start.TrajectoryID, now
	var noDocBody texturedoc.StructuredTextureDoc
	if err := json.Unmarshal(noDocRev.BodyDoc, &noDocBody); err != nil {
		t.Fatal(err)
	}
	entRec, err := textureTurnExpectedSourceEntity(noDocRev, a, caller.RunID)
	if err != nil {
		t.Fatal(err)
	}
	refRecs, err := textureTurnExpectedSourceRefs(noDocRev, noDocBody, map[string]TextureSourceEntityGraphRecord{a.SourceEntityID: entRec}, caller.RunID)
	if err != nil {
		t.Fatal(err)
	}
	noDocMeta := lifecycleMetadata("revision_id", noDocRev.RevisionID, computer, start.TrajectoryID, 1)
	noDocMeta["revision_hash"] = noDocRev.RevisionHash // doc_id intentionally omitted
	noDocObj, err := lifecycleObject(ogKindTexRev, owner, computer, noDocRev.RevisionID, noDocRev, noDocMeta, now, now)
	if err != nil {
		t.Fatal(err)
	}
	noDocSourceObjs, _, err := s.lifecycleSourceGraphBatch(ctx, noDocRev, TextureSourceGraphWriteSet{
		SourceEntities: []TextureSourceEntityGraphRecord{entRec}, SourceRefs: refRecs,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	ops := make([]computerevent.ProjectionOp, 0, 1+len(noDocSourceObjs))
	for _, obj := range append([]objectgraph.Object{noDocObj}, noDocSourceObjs...) {
		raw, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		ops = append(ops, computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: raw})
	}
	if err := s.AppendProjectionOps(ctx, ops); err != nil {
		t.Fatalf("seed missing-doc_id revision: %v", err)
	}

	// 3. Corrupt-body revision whose outer metadata looks valid (triggers batch reconciliation).
	corruptRevID := "rev-stream-replay-corrupt"
	corruptCID, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, corruptRevID)
	if err != nil {
		t.Fatal(err)
	}
	corruptMeta := lifecycleMetadata("revision_id", corruptRevID, computer, start.TrajectoryID, 1)
	corruptMeta["doc_id"] = start.InitialDocument.DocID
	corruptMetaRaw, err := json.Marshal(corruptMeta)
	if err != nil {
		t.Fatal(err)
	}
	corruptBody := []byte("{corrupt")
	corruptObj := objectgraph.Object{
		CanonicalID: corruptCID, ObjectKind: ogKindTexRev, OwnerID: owner, ComputerID: computer,
		VersionID: "v-corrupt-replay", ContentHash: objectgraph.ContentHash(ogKindTexRev, corruptBody, corruptMetaRaw),
		Body: corruptBody, Metadata: corruptMetaRaw, CreatedAt: now, UpdatedAt: now,
	}
	corruptRaw, err := json.Marshal(corruptObj)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpObject, CanonicalID: corruptObj.CanonicalID, Body: corruptRaw,
	}}); err != nil {
		t.Fatalf("seed corrupt revision: %v", err)
	}

	validateTextureRetireDerivedKeys(t, s)

	// Run planner including all three candidates (corrupt header-valid revision triggers attempt 1).
	normalCID, _ := lifecycleCanonicalID(ogKindTexRev, owner, computer, normalRev.RevisionID)
	noDocCID, _ := lifecycleCanonicalID(ogKindTexRev, owner, computer, noDocRevID)
	cands := []textureSourceSetRetireCandidate{
		{target: textureRetireTarget{Scope: textureRetireScope{OwnerID: owner, ComputerID: computer}, RevisionID: normalRev.RevisionID, DocID: start.InitialDocument.DocID, CanonicalID: normalCID}},
		{target: textureRetireTarget{Scope: textureRetireScope{OwnerID: owner, ComputerID: computer}, RevisionID: noDocRevID, DocID: start.InitialDocument.DocID, CanonicalID: noDocCID}},
		{target: textureRetireTarget{Scope: textureRetireScope{OwnerID: owner, ComputerID: computer}, RevisionID: corruptRevID, DocID: start.InitialDocument.DocID, CanonicalID: corruptCID}},
	}
	planned, newlySpared, err := s.textureSourceSetRetirePlan(ctx, cands)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(planned) != 2 || len(newlySpared) != 1 || newlySpared[0].canonicalID != corruptCID || newlySpared[0].reason != textureRetireSpareRevisionUnusable {
		t.Fatalf("plan got planned=%+v spared=%+v, want 2 planned + corrupt spared", planned, newlySpared)
	}

	entries := []computerevent.TextureSourceSetRetireEntry{
		{RevisionCanonicalID: normalCID, RunID: caller.RunID},
		{RevisionCanonicalID: noDocCID, RunID: caller.RunID},
		{RevisionCanonicalID: corruptCID, RunID: caller.RunID},
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].RevisionCanonicalID < entries[j].RevisionCanonicalID })
	opBody, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
		Revisions: entries,
		Reason:    "streaming replay parity",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: opBody,
	}}); err != nil {
		t.Fatalf("apply retire op: %v", err)
	}

	replay := openProjectStore(t)
	if err := h.appender.ReconstructInto(ctx, replay); err != nil {
		t.Fatalf("replay the tape: %v", err)
	}
	for _, revID := range []string{normalRev.RevisionID, noDocRevID} {
		liveObj := textureRetireRevisionObject(t, s, owner, computer, revID)
		replayObj := textureRetireRevisionObject(t, replay, owner, computer, revID)
		if present, version, _ := textureRetireMarker(t, liveObj); !present || version != 2 {
			t.Fatalf("live %s marker present=%v version=%d, want v2", revID, present, version)
		}
		requireSameJSON(t, revID+" replay metadata", replayObj.Metadata, liveObj.Metadata)
		if replayObj.ContentHash != liveObj.ContentHash {
			t.Fatalf("%s replay content_hash %s != live %s", revID, replayObj.ContentHash, liveObj.ContentHash)
		}
	}
	liveCorrupt := textureRetireRevisionObject(t, s, owner, computer, corruptRevID)
	replayCorrupt := textureRetireRevisionObject(t, replay, owner, computer, corruptRevID)
	requireSameJSON(t, "corrupt replay metadata", replayCorrupt.Metadata, liveCorrupt.Metadata)
	if present, _, _ := textureRetireMarker(t, replayCorrupt); present {
		t.Fatal("replay stamped corrupt revision")
	}

	dumpKeys := func(st *Store) []string {
		rows, err := st.ReadDB().QueryContext(ctx, `SELECT canonical_id, key_name, COALESCE(CAST(key_value AS TEXT), '<null>'), owner_id, content_hash, derive_ok FROM og_key_index WHERE canonical_id <> '' ORDER BY canonical_id, key_name`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var id, name, value, own, hash string
			var ok int
			if err := rows.Scan(&id, &name, &value, &own, &hash, &ok); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%s|%s|%s|%s|%s|%d", id, name, value, own, hash, ok))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if liveKeys, replayKeys := dumpKeys(s), dumpKeys(replay); !reflect.DeepEqual(liveKeys, replayKeys) {
		t.Fatalf("derived keys differ:\nlive   %v\nreplay %v", liveKeys, replayKeys)
	}
	liveWitness, replayWitness := textureReplayWitness(t, s), textureReplayWitness(t, replay)
	if liveWitness.SchemaHash != replayWitness.SchemaHash || liveWitness.ContentRoot != replayWitness.ContentRoot ||
		!reflect.DeepEqual(liveWitness.Tables, replayWitness.Tables) || !reflect.DeepEqual(liveWitness.TableSchemas, replayWitness.TableSchemas) {
		t.Fatalf("store witness differs: live %s/%s replay %s/%s",
			liveWitness.SchemaHash, liveWitness.ContentRoot, replayWitness.SchemaHash, replayWitness.ContentRoot)
	}
}

// A NULL source_ref.doc_id key combined with a second-attempt ref reload
// (wrong header doc_id forces attempt 1) must still fail closed for every
// target on both the planner and apply.
func TestTextureSourceSetRetireNullDocKeyWithSecondAttemptReload(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")
	textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-nullkey-good", "rev-nullkey-good", caller.RunID, "Good.",
		[]texturedoc.SourceEntity{a}, []string{"src-a"})
	wrongRev, _ := textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-nullkey-wrong", "rev-nullkey-wrong", caller.RunID, "Wrong.",
		[]texturedoc.SourceEntity{a}, []string{"src-a"})
	wrongCID, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, "rev-nullkey-wrong")
	if err != nil {
		t.Fatal(err)
	}
	var wrongMetaRaw string
	var wrongBody []byte
	if err := s.db.QueryRowContext(ctx, `SELECT CAST(h.metadata AS TEXT), b.body
		FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id WHERE h.canonical_id = ?`, wrongCID).Scan(&wrongMetaRaw, objectgraph.ScanBody(&wrongBody)); err != nil {
		t.Fatalf("read wrong-header revision: %v", err)
	}
	var wrongMeta map[string]any
	if err := json.Unmarshal([]byte(wrongMetaRaw), &wrongMeta); err != nil {
		t.Fatal(err)
	}
	wrongMeta["doc_id"] = "doc-nullkey-header-wrong"
	newWrongMeta, err := json.Marshal(wrongMeta)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE og_objects SET metadata = ?, content_hash = ? WHERE canonical_id = ?`,
		string(newWrongMeta), objectgraph.ContentHash(ogKindTexRev, wrongBody, newWrongMeta), wrongCID); err != nil {
		t.Fatalf("rewrite wrong-header revision: %v", err)
	}

	// A malformed source_ref with no doc_id yields a NULL source_ref.doc_id key.
	foreignComputer := "foreign-nullkey-computer"
	foreignCanonical, err := BuildTextureSourceRefCanonicalIDByScope(owner, foreignComputer, "rev-foreign-nullkey", "nullkey-occ")
	if err != nil {
		t.Fatal(err)
	}
	foreignBody := map[string]any{
		"canonical_id": foreignCanonical, "owner_id": owner, "computer_id": foreignComputer,
		"texture_revision_id": "rev-foreign-nullkey",
	}
	foreignObj, err := lifecycleObject(TextureSourceRefObjectKind, owner, foreignComputer, foreignCanonical+"\x00nullkey", foreignBody,
		map[string]any{"texture_revision_id": "rev-foreign-nullkey", "computer_id": foreignComputer}, wrongRev.CreatedAt, wrongRev.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	foreignRaw, err := json.Marshal(foreignObj)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpObject, CanonicalID: foreignObj.CanonicalID, Body: foreignRaw,
	}}); err != nil {
		t.Fatal(err)
	}
	validateTextureRetireDerivedKeys(t, s)
	var nullKeys int
	if err := s.retireReader().QueryRowContext(ctx, `SELECT COUNT(*) FROM og_key_index
		WHERE key_name = ? AND key_value IS NULL AND canonical_id <> ''`, objectgraph.KeySourceRefDocID).Scan(&nullKeys); err != nil || nullKeys != 1 {
		t.Fatalf("NULL-key source_ref rows = %d, %v; want 1", nullKeys, err)
	}

	goodCID, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, "rev-nullkey-good")
	if err != nil {
		t.Fatal(err)
	}
	cands := []textureSourceSetRetireCandidate{
		{target: textureRetireTarget{Scope: textureRetireScope{OwnerID: owner, ComputerID: computer}, RevisionID: "rev-nullkey-good", CanonicalID: goodCID}},
		{target: textureRetireTarget{Scope: textureRetireScope{OwnerID: owner, ComputerID: computer}, RevisionID: "rev-nullkey-wrong", CanonicalID: wrongCID}},
	}
	counts := map[string]int{}
	oldHook := textureRetireScanHook
	textureRetireScanHook = func(phase string, rows int) { counts[phase] += rows }
	t.Cleanup(func() { textureRetireScanHook = oldHook })

	planned, newlySpared, err := s.textureSourceSetRetirePlan(ctx, cands)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(planned) != 0 {
		t.Fatalf("planned = %+v, want none with a NULL ref key", planned)
	}
	if len(newlySpared) != 2 {
		t.Fatalf("newlySpared = %+v, want both revisions spared as %q", newlySpared, textureRetireSpareNullDocKey)
	}
	for _, sp := range newlySpared {
		if sp.reason != textureRetireSpareNullDocKey {
			t.Fatalf("spare %s reason = %q, want %q", sp.canonicalID, sp.reason, textureRetireSpareNullDocKey)
		}
	}
	if counts["refs_unindexed"] == 0 {
		t.Fatalf("NULL-key probe did not run: scans %v", counts)
	}
	if counts["refs"] != 0 {
		t.Fatalf("fail-closed NULL-key path read ref bodies: scans %v", counts)
	}

	entries := []computerevent.TextureSourceSetRetireEntry{
		{RevisionCanonicalID: goodCID, RunID: caller.RunID},
		{RevisionCanonicalID: wrongCID, RunID: caller.RunID},
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].RevisionCanonicalID < entries[j].RevisionCanonicalID })
	opBody, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
		Revisions: entries, Reason: "NULL doc key with second attempt reload",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: opBody,
	}}); err != nil {
		t.Fatalf("apply NULL-key op: %v", err)
	}
	for _, revID := range []string{"rev-nullkey-good", "rev-nullkey-wrong"} {
		if present, _, _ := textureRetireMarker(t, textureRetireRevisionObject(t, s, owner, computer, revID)); present {
			t.Fatalf("apply stamped %s despite a NULL ref key", revID)
		}
	}
	if refs, entities := sourceRowCount(t, s, owner, computer); refs != 2 || entities != 2 {
		t.Fatalf("rows after NULL-key apply: refs=%d entities=%d, want 2 and 2", refs, entities)
	}
}

// Cross-target byRev ambiguity with a wrong header: two owners/computers share
// a revision id, one header names a wrong doc_id (forcing a second-attempt
// ref reload), and a foreign row names the shared revision id. Both targets
// must be spared deterministically live.
func TestTextureSourceSetRetireSharedRevisionIDWithWrongHeaderSparesAll(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	ownerA, computerA := start.OwnerID, start.ComputerID
	ownerB, computerB := "owner-b1-wrong-header", "computer-b1-wrong-header"
	docA, docB := "doc-b1-wrong-a", "doc-b1-wrong-b"
	revID := "rev-b1-wrong-shared"
	a := projectedEntity("src-a", "https://example.com/a")
	revA, _ := textureRetireSeedRevisionScoped(t, s, ownerA, computerA, docA, revID, caller.RunID, "A.", []texturedoc.SourceEntity{a}, []string{"src-a"})
	textureRetireSeedRevisionScoped(t, s, ownerB, computerB, docB, revID, caller.RunID, "B.", []texturedoc.SourceEntity{a}, []string{"src-a"})

	canonicalA, err := lifecycleCanonicalID(ogKindTexRev, ownerA, computerA, revID)
	if err != nil {
		t.Fatal(err)
	}
	canonicalB, err := lifecycleCanonicalID(ogKindTexRev, ownerB, computerB, revID)
	if err != nil {
		t.Fatal(err)
	}
	var metaRaw string
	var body []byte
	if err := s.db.QueryRowContext(ctx, `SELECT CAST(h.metadata AS TEXT), b.body
		FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id WHERE h.canonical_id = ?`, canonicalA).Scan(&metaRaw, objectgraph.ScanBody(&body)); err != nil {
		t.Fatalf("read rev A header: %v", err)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(metaRaw), &meta); err != nil {
		t.Fatal(err)
	}
	meta["doc_id"] = "doc-b1-wrong-header"
	wrongMeta, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE og_objects SET metadata = ?, content_hash = ? WHERE canonical_id = ?`,
		string(wrongMeta), objectgraph.ContentHash(ogKindTexRev, body, wrongMeta), canonicalA); err != nil {
		t.Fatalf("rewrite rev A header: %v", err)
	}

	foreignOwner, foreignComputer := ownerA, "foreign-b1-wrong-header"
	foreignCanonical, err := BuildTextureSourceRefCanonicalIDByScope(foreignOwner, foreignComputer, revID, "foreign-wrong-occ")
	if err != nil {
		t.Fatal(err)
	}
	foreignBody := map[string]any{
		"canonical_id": foreignCanonical, "owner_id": foreignOwner, "computer_id": foreignComputer,
		"doc_id": docA, "texture_revision_id": revID,
	}
	foreignObj, err := lifecycleObject(TextureSourceRefObjectKind, foreignOwner, foreignComputer, foreignCanonical+"\x00foreign-wrong", foreignBody, map[string]any{
		"canonical_id": foreignCanonical, "doc_id": docA, "texture_revision_id": revID, "computer_id": foreignComputer,
	}, revA.CreatedAt, revA.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	foreignRaw, err := json.Marshal(foreignObj)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpObject, CanonicalID: foreignObj.CanonicalID, Body: foreignRaw,
	}}); err != nil {
		t.Fatal(err)
	}
	validateTextureRetireDerivedKeys(t, s)

	cands := []textureSourceSetRetireCandidate{
		{target: textureRetireTarget{Scope: textureRetireScope{OwnerID: ownerA, ComputerID: computerA}, RevisionID: revID, CanonicalID: canonicalA}},
		{target: textureRetireTarget{Scope: textureRetireScope{OwnerID: ownerB, ComputerID: computerB}, RevisionID: revID, CanonicalID: canonicalB}},
	}
	planned, newlySpared, err := s.textureSourceSetRetirePlan(ctx, cands)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(planned) != 0 {
		t.Fatalf("planned = %+v, want none with a shared revision id and wrong header", planned)
	}
	if len(newlySpared) != 2 {
		t.Fatalf("newlySpared = %+v, want both targets spared", newlySpared)
	}
	for _, sp := range newlySpared {
		if sp.reason != textureRetireSpareRunIDs {
			t.Fatalf("spare %s reason = %q, want %q", sp.canonicalID, sp.reason, textureRetireSpareRunIDs)
		}
	}
	entries := []computerevent.TextureSourceSetRetireEntry{
		{RevisionCanonicalID: canonicalA, RunID: caller.RunID},
		{RevisionCanonicalID: canonicalB, RunID: caller.RunID},
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].RevisionCanonicalID < entries[j].RevisionCanonicalID })
	opBody, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
		Revisions: entries, Reason: "shared rev id with wrong header",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: opBody,
	}}); err != nil {
		t.Fatalf("append apply op: %v", err)
	}
	for _, tc := range []struct{ owner, computer string }{{ownerA, computerA}, {ownerB, computerB}} {
		obj := textureRetireRevisionObject(t, s, tc.owner, tc.computer, revID)
		if present, _, _ := textureRetireMarker(t, obj); present {
			t.Fatalf("revision %s/%s was stamped despite shared rev id ambiguity", tc.owner, tc.computer)
		}
		if refs, entities := sourceRowCount(t, s, tc.owner, tc.computer); refs != 1 || entities != 1 {
			t.Fatalf("rows %s/%s refs=%d entities=%d, want 1 and 1", tc.owner, tc.computer, refs, entities)
		}
	}
	var foreignCount int
	if err := s.retireReader().QueryRowContext(ctx, `SELECT COUNT(*) FROM og_objects WHERE canonical_id = ?`, foreignObj.CanonicalID).Scan(&foreignCount); err != nil || foreignCount != 1 {
		t.Fatalf("foreign ref count=%d err=%v, want 1", foreignCount, err)
	}
}

// A valid header whose body names a different owner or revision must be
// unusable (spared as revision_unusable and refused by apply).
func TestTextureSourceSetRetireValidHeaderBodyIdentityMismatchSpares(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	for name, tc := range map[string]struct {
		field string
		value string
	}{
		"body different owner":    {field: "owner_id", value: "owner-not-in-header"},
		"body different revision": {field: "revision_id", value: "rev-not-in-header"},
	} {
		t.Run(name, func(t *testing.T) {
			h, start, caller := newTextureRetireHarness(t)
			s := h.live
			owner, computer := start.OwnerID, start.ComputerID
			a := projectedEntity("src-a", "https://example.com/a")
			revID := "rev-header-body-mismatch"
			textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-header-body-mismatch", revID, caller.RunID, "Mismatch.",
				[]texturedoc.SourceEntity{a}, []string{"src-a"})
			cid, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, revID)
			if err != nil {
				t.Fatal(err)
			}
			var body []byte
			if err := s.db.QueryRowContext(ctx, `SELECT b.body FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id
				WHERE h.canonical_id = ?`, cid).Scan(objectgraph.ScanBody(&body)); err != nil {
				t.Fatalf("read revision body: %v", err)
			}
			var fields map[string]any
			if err := json.Unmarshal(body, &fields); err != nil {
				t.Fatal(err)
			}
			fields[tc.field] = tc.value
			mutated, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.ExecContext(ctx, `UPDATE og_bodies SET body = ?
				WHERE obj_id IN (SELECT obj_id FROM og_objects WHERE canonical_id = ?)`, mutated, cid); err != nil {
				t.Fatalf("mutate revision body: %v", err)
			}
			validateTextureRetireDerivedKeys(t, s)

			cands := []textureSourceSetRetireCandidate{
				{target: textureRetireTarget{Scope: textureRetireScope{OwnerID: owner, ComputerID: computer}, RevisionID: revID, CanonicalID: cid}},
			}
			planned, newlySpared, err := s.textureSourceSetRetirePlan(ctx, cands)
			if err != nil {
				t.Fatalf("plan: %v", err)
			}
			if len(planned) != 0 || len(newlySpared) != 1 || newlySpared[0].canonicalID != cid || newlySpared[0].reason != textureRetireSpareRevisionUnusable {
				t.Fatalf("plan got planned=%+v spared=%+v, want one revision_unusable spare", planned, newlySpared)
			}
			opBody, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
				Revisions: []computerevent.TextureSourceSetRetireEntry{{RevisionCanonicalID: cid, RunID: caller.RunID}},
				Reason:    "header/body identity mismatch",
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
				Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: opBody,
			}}); err != nil {
				t.Fatalf("apply identity-mismatch op: %v", err)
			}
			if present, _, _ := textureRetireMarker(t, textureRetireRevisionObject(t, s, owner, computer, revID)); present {
				t.Fatal("apply stamped a revision whose body names a different identity")
			}
			if refs, entities := sourceRowCount(t, s, owner, computer); refs != 1 || entities != 1 {
				t.Fatalf("rows after apply refs=%d entities=%d, want 1 and 1", refs, entities)
			}
		})
	}
}

// An apply op where every named revision is unusable (missing, corrupt body,
// and body owner mismatch) must cleanly remove nothing and stamp nothing.
func TestTextureSourceSetRetireOpAllRevisionsUnusable(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	mismatchRevID := "rev-all-unusable-mismatch"
	textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-all-unusable", mismatchRevID, caller.RunID, "Mismatch.",
		[]texturedoc.SourceEntity{a}, []string{"src-a"})
	mismatchCID, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, mismatchRevID)
	if err != nil {
		t.Fatal(err)
	}
	var body []byte
	if err := s.db.QueryRowContext(ctx, `SELECT b.body FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id
		WHERE h.canonical_id = ?`, mismatchCID).Scan(objectgraph.ScanBody(&body)); err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	fields["owner_id"] = "owner-all-unusable-mismatch"
	mutated, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE og_bodies SET body = ?
		WHERE obj_id IN (SELECT obj_id FROM og_objects WHERE canonical_id = ?)`, mutated, mismatchCID); err != nil {
		t.Fatal(err)
	}

	corruptRevID := "rev-all-unusable-corrupt"
	corruptCID, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, corruptRevID)
	if err != nil {
		t.Fatal(err)
	}
	corruptMeta := lifecycleMetadata("revision_id", corruptRevID, computer, start.TrajectoryID, 1)
	corruptMeta["doc_id"] = "doc-all-unusable"
	corruptMetaRaw, err := json.Marshal(corruptMeta)
	if err != nil {
		t.Fatal(err)
	}
	corruptBody := []byte("{not-json")
	corruptObj := objectgraph.Object{
		CanonicalID: corruptCID, ObjectKind: ogKindTexRev, OwnerID: owner, ComputerID: computer,
		VersionID: "v-all-unusable", ContentHash: objectgraph.ContentHash(ogKindTexRev, corruptBody, corruptMetaRaw),
		Body: corruptBody, Metadata: corruptMetaRaw, CreatedAt: now, UpdatedAt: now,
	}
	corruptRaw, err := json.Marshal(corruptObj)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpObject, CanonicalID: corruptObj.CanonicalID, Body: corruptRaw,
	}}); err != nil {
		t.Fatal(err)
	}
	missingCID, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, "rev-all-unusable-missing")
	if err != nil {
		t.Fatal(err)
	}
	validateTextureRetireDerivedKeys(t, s)

	entries := []computerevent.TextureSourceSetRetireEntry{
		{RevisionCanonicalID: mismatchCID, RunID: caller.RunID},
		{RevisionCanonicalID: corruptCID, RunID: caller.RunID},
		{RevisionCanonicalID: missingCID, RunID: caller.RunID},
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].RevisionCanonicalID < entries[j].RevisionCanonicalID })
	opBody, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
		Revisions: entries, Reason: "all revisions unusable",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: opBody,
	}}); err != nil {
		t.Fatalf("apply all-unusable op: %v", err)
	}
	for _, revID := range []string{mismatchRevID, corruptRevID} {
		if present, _, _ := textureRetireMarker(t, textureRetireRevisionObject(t, s, owner, computer, revID)); present {
			t.Fatalf("apply all-unusable op stamped %s", revID)
		}
	}
	if refs, entities := sourceRowCount(t, s, owner, computer); refs != 1 || entities != 1 {
		t.Fatalf("rows after all-unusable op refs=%d entities=%d, want 1 and 1", refs, entities)
	}
}

func TestTextureSourceSetRetireOneDocPerOpKeepsPassWindow(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")
	for i := 0; i < 30; i++ {
		docID := fmt.Sprintf("doc-window-%02d", i)
		revID := fmt.Sprintf("rev-window-%02d", i)
		textureRetireSeedRevisionScoped(t, s, owner, computer, docID, revID, caller.RunID, "Text.",
			[]texturedoc.SourceEntity{a}, []string{"src-a"})
	}
	validateTextureRetireDerivedKeys(t, s)

	pass, err := s.retireTextureSourceSetsPass(ctx)
	if err != nil {
		t.Fatalf("retireTextureSourceSetsPass: %v", err)
	}
	if pass.scanned != 30 || pass.revisions != 30 || pass.ops != 30 {
		t.Fatalf("pass = scanned %d revisions %d ops %d, want 30/30/30 with 1 doc/op and 50-doc pass window", pass.scanned, pass.revisions, pass.ops)
	}
	if refs, _ := sourceRowCount(t, s, owner, computer); refs != 0 {
		t.Fatalf("remaining source_ref rows = %d, want 0", refs)
	}
}

func TestTextureSourceSetRetireFiltersBodiesToTargetRevisions(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	docID := "doc-rev-filter"
	a := projectedEntity("src-a", "https://example.com/a")
	b := projectedEntity("src-b", "https://example.com/b")
	targetRev := "rev-filter-target"
	textureRetireSeedRevisionScoped(t, s, owner, computer, docID, targetRev, caller.RunID, "Target.",
		[]texturedoc.SourceEntity{a, b}, []string{"src-a", "src-b"})
	for i := 0; i < 50; i++ {
		textureRetireSeedRevisionScoped(t, s, owner, computer, docID, fmt.Sprintf("rev-other-%02d", i), caller.RunID, "Other.",
			[]texturedoc.SourceEntity{a, b}, []string{"src-a", "src-b"})
	}
	validateTextureRetireDerivedKeys(t, s)

	targetCID, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, targetRev)
	if err != nil {
		t.Fatal(err)
	}
	opBody, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
		Revisions: []computerevent.TextureSourceSetRetireEntry{{RevisionCanonicalID: targetCID, RunID: caller.RunID}},
		Reason:    "revision filter proof",
	})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	oldHook := textureRetireScanHook
	textureRetireScanHook = func(phase string, rows int) { counts[phase] += rows }
	t.Cleanup(func() { textureRetireScanHook = oldHook })

	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: opBody,
	}}); err != nil {
		t.Fatalf("apply filtered retire op: %v", err)
	}
	if counts["refs"] != 2 {
		t.Fatalf("indexed apply scanned %d ref rows, want 2 (must skip 100 non-target rows)", counts["refs"])
	}
	if refs, _ := sourceRowCount(t, s, owner, computer); refs != 100 {
		t.Fatalf("remaining refs = %d, want 100", refs)
	}

	// Replay with validated derived keys and verify identical witness.
	replayIdx := openProjectStore(t)
	projIdx := &retireReplaySeedProjection{
		Store: replayIdx,
		beforeRetire: func() {
			if err := replayIdx.ValidateDerivedKeys(ctx, objectgraph.DerivedKeyValidation{PageSize: 200}); err != nil {
				t.Fatalf("replayIdx ValidateDerivedKeys: %v", err)
			}
		},
	}
	if err := h.appender.ReconstructInto(ctx, projIdx); err != nil {
		t.Fatalf("replay indexed: %v", err)
	}
	// Replay on an unvalidated legacy store (force replayKeysTried so
	// FinalizeReplayBatch stays on the legacy fallback path).
	counts = map[string]int{}
	replayLegacy := openProjectStore(t)
	replayLegacy.replayKeysTried.Store(true)
	if err := h.appender.ReconstructInto(ctx, replayLegacy); err != nil {
		t.Fatalf("replay legacy: %v", err)
	}
	if counts["refs_legacy"] != 2 {
		t.Fatalf("legacy replay scanned %d ref rows, want 2 (must match indexed filter)", counts["refs_legacy"])
	}

	liveW := textureReplayWitness(t, s)
	for label, rep := range map[string]*Store{"indexed": replayIdx, "legacy": replayLegacy} {
		repW := textureReplayWitness(t, rep)
		if liveW.SchemaHash != repW.SchemaHash || liveW.ContentRoot != repW.ContentRoot || !reflect.DeepEqual(liveW.Tables, repW.Tables) {
			t.Fatalf("%s replay witness differs from live", label)
		}
	}
}

func TestTextureSourceSetRetireMalformedMetaAndBadKeyFailClosed(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	a := projectedEntity("src-a", "https://example.com/a")

	for _, tc := range []struct {
		name      string
		metaPatch string
		useIndex  bool
	}{
		{name: "indexed_non_object_metadata", metaPatch: `'[]'`, useIndex: true},
		{name: "indexed_missing_rev_id", metaPatch: `json_remove(metadata, '$.texture_revision_id')`, useIndex: true},
		{name: "indexed_non_text_rev_id", metaPatch: `json_set(metadata, '$.texture_revision_id', 123)`, useIndex: true},
		{name: "indexed_empty_rev_id", metaPatch: `json_set(metadata, '$.texture_revision_id', '   ')`, useIndex: true},
		{name: "legacy_missing_rev_id", metaPatch: `json_remove(metadata, '$.texture_revision_id')`, useIndex: false},
		{name: "legacy_non_text_rev_id", metaPatch: `json_set(metadata, '$.texture_revision_id', 123)`, useIndex: false},
		{name: "legacy_empty_rev_id", metaPatch: `json_set(metadata, '$.texture_revision_id', '   ')`, useIndex: false},
		{name: "indexed_empty_tab_newline_rev_id", metaPatch: `json_set(metadata, '$.texture_revision_id', char(9, 10, 13))`, useIndex: true},
		{name: "legacy_empty_tab_newline_rev_id", metaPatch: `json_set(metadata, '$.texture_revision_id', char(9, 10, 13))`, useIndex: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, start, caller := newTextureRetireHarness(t)
			s := h.live
			owner, computer := start.OwnerID, start.ComputerID
			docID, revID := "doc-bad-meta", "rev-bad-meta"
			textureRetireSeedRevisionScoped(t, s, owner, computer, docID, revID, caller.RunID, "Text.",
				[]texturedoc.SourceEntity{a}, []string{"src-a"})
			// Insert a stray row in the same doc whose body names revID but
			// whose outer metadata is malformed/missing/non-text.
			strayID, err := BuildTextureSourceRefCanonicalIDByScope(owner, computer, revID, "stray-occ")
			if err != nil {
				t.Fatal(err)
			}
			strayBody := fmt.Sprintf(`{"canonical_id":%q,"owner_id":%q,"computer_id":%q,"doc_id":%q,"texture_revision_id":%q}`,
				strayID, owner, computer, docID, revID)
			strayMeta := fmt.Sprintf(`{"canonical_id":%q,"doc_id":%q,"texture_revision_id":"ignored","computer_id":%q}`, strayID, docID, computer)
			now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
			if _, err := s.db.ExecContext(ctx, `INSERT INTO og_objects (canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, metadata, created_at, updated_at, tombstone, superseded_by)
				VALUES (?, 'choir.source_ref', ?, ?, 'v-stray', 'sha256:stray', ?, ?, ?, 0, '')`,
				strayID, owner, computer, strayMeta, now, now); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.ExecContext(ctx, `INSERT INTO og_bodies (obj_id, body) SELECT obj_id, CAST(? AS BLOB) FROM og_objects WHERE canonical_id = ?`, strayBody, strayID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.ExecContext(ctx, `UPDATE og_objects SET metadata = `+tc.metaPatch+` WHERE canonical_id = ?`, strayID); err != nil {
				t.Fatal(err)
			}
			if tc.useIndex {
				if err := s.ValidateDerivedKeys(ctx, objectgraph.DerivedKeyValidation{PageSize: 64}); err != nil {
					t.Fatalf("ValidateDerivedKeys: %v", err)
				}
				// invalid_json_metadata leaves key_value NULL which the null probe also catches;
				// missing/non-text/empty rev_id keeps key_value=docID and must pass the SQL rev filter!
				if strings.Contains(tc.name, "missing") || strings.Contains(tc.name, "non_text") || strings.Contains(tc.name, "empty") {
					var kv string
					if err := s.retireReader().QueryRowContext(ctx, `SELECT key_value FROM og_key_index WHERE canonical_id = ? AND key_name = ?`, strayID, objectgraph.KeySourceRefDocID).Scan(&kv); err != nil || kv != docID {
						t.Fatalf("expected stray key_value=%q, got %q err=%v", docID, kv, err)
					}
				}
			}
			revCID, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, revID)
			if err != nil {
				t.Fatal(err)
			}
			opBody, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
				Revisions: []computerevent.TextureSourceSetRetireEntry{{RevisionCanonicalID: revCID, RunID: caller.RunID}},
				Reason:    "fail closed on malformed metadata",
			})
			if err != nil {
				t.Fatal(err)
			}
			tx, err := s.db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback() }()
			derived := s.derivedKeys()
			if !tc.useIndex {
				derived = nil
			}
			removed, err := projectTextureSourceSetRetire(ctx, tx, opBody, derived)
			if err != nil {
				t.Fatalf("projectTextureSourceSetRetire: %v", err)
			}
			if removed != 0 {
				t.Fatalf("removed = %d, want 0 (must fail closed on %s)", removed, tc.name)
			}
		})
	}

	t.Run("bad_key_non_null_derive_ok_zero_spares_all", func(t *testing.T) {
		h, start, caller := newTextureRetireHarness(t)
		s := h.live
		owner, computer := start.OwnerID, start.ComputerID
		textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-good-1", "rev-good-1", caller.RunID, "One.",
			[]texturedoc.SourceEntity{a}, []string{"src-a"})
		textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-good-2", "rev-good-2", caller.RunID, "Two.",
			[]texturedoc.SourceEntity{a}, []string{"src-a"})
		validateTextureRetireDerivedKeys(t, s)
		if _, err := s.db.ExecContext(ctx, `UPDATE og_key_index SET derive_ok = 0 WHERE key_name = ? AND key_value = 'doc-good-2'`, objectgraph.KeySourceRefDocID); err != nil {
			t.Fatal(err)
		}
		badProbeHits := 0
		oldHook := textureRetireScanHook
		textureRetireScanHook = func(phase string, rows int) {
			if phase == "refs_bad_key" {
				badProbeHits += rows
			}
		}
		t.Cleanup(func() { textureRetireScanHook = oldHook })

		revCID, _ := lifecycleCanonicalID(ogKindTexRev, owner, computer, "rev-good-1")
		opBody, _ := json.Marshal(computerevent.TextureSourceSetRetireProjection{
			Revisions: []computerevent.TextureSourceSetRetireEntry{{RevisionCanonicalID: revCID, RunID: caller.RunID}},
			Reason:    "bad key probe",
		})
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		removed, err := projectTextureSourceSetRetire(ctx, tx, opBody, s.derivedKeys())
		if err != nil {
			t.Fatalf("projectTextureSourceSetRetire: %v", err)
		}
		if removed != 0 || badProbeHits != 1 {
			t.Fatalf("removed=%d badProbeHits=%d, want 0 and 1", removed, badProbeHits)
		}
	})
}

func TestTextureSourceSetRetireSkipsMegaDocAndDrainsNormalDocs(t *testing.T) {
	withRetireKnobs(t)
	textureSourceSetRetireMaxDocRefs = 5
	textureSourceSetRetireMaxRefsPerPass = 50
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")
	// doc-a-mega sorts before doc-b-small and has 8 refs (> 5).
	megaRev := "rev-mega-0"
	textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-a-mega", megaRev, caller.RunID, "Mega.",
		[]texturedoc.SourceEntity{a}, []string{"src-a", "src-a", "src-a", "src-a", "src-a", "src-a", "src-a", "src-a"})
	textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-b-small", "rev-small-0", caller.RunID, "Small.",
		[]texturedoc.SourceEntity{a}, []string{"src-a", "src-a"})
	validateTextureRetireDerivedKeys(t, s)
	// Pin the fallback mega-doc guard when source_ref.texture_revision_id is
	// not yet validated (when validated, multi-rev large docs retire in bounded
	// revision batches and single >MaxRevRefs revisions are spared as rev_too_large).
	s.derivedKeys().Invalidate(objectgraph.KeySourceRefRevisionID, "test: exercise doc_too_large fallback")

	out := captureRetireLog(t)
	ops, _, err := s.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), time.Millisecond, nil)
	if err != nil || ops != 1 {
		t.Fatalf("backlog = %d ops, %v; want 1\n%s", ops, err, out)
	}
	line := out.String()
	if !strings.Contains(line, "stopped=end") || !strings.Contains(line, "doc_too_large:1") {
		t.Fatalf("drain log missing stopped=end or doc_too_large:1:\n%s", line)
	}
	if refs, _ := sourceRowCount(t, s, owner, computer); refs != 8 {
		t.Fatalf("remaining refs after planner skip = %d, want 8 (mega-doc intact)", refs)
	}

	// Direct apply/replay never skips mega-docs.
	megaCID, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, megaRev)
	if err != nil {
		t.Fatal(err)
	}
	opBody, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
		Revisions: []computerevent.TextureSourceSetRetireEntry{{RevisionCanonicalID: megaCID, RunID: caller.RunID}},
		Reason:    "apply mega-doc",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: opBody,
	}}); err != nil {
		t.Fatalf("apply mega-doc: %v", err)
	}
	if refs, _ := sourceRowCount(t, s, owner, computer); refs != 0 {
		t.Fatalf("remaining refs after direct apply of mega-doc = %d, want 0", refs)
	}
}

func TestTextureSourceSetRetirePassRefBudgetAdvancesCleanly(t *testing.T) {
	withRetireKnobs(t)
	textureSourceSetRetireMaxDocRefs = 4
	textureSourceSetRetireMaxRefsPerPass = 4
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")
	for d := 0; d < 3; d++ {
		for r := 0; r < 3; r++ {
			textureRetireSeedRevisionScoped(t, s, owner, computer, fmt.Sprintf("doc-budget-%d", d), fmt.Sprintf("rev-budget-%d-%d", d, r),
				caller.RunID, "Text.", []texturedoc.SourceEntity{a}, []string{"src-a"})
		}
	}
	validateTextureRetireDerivedKeys(t, s)

	var passOps []int
	for i := 0; i < 3; i++ {
		pass, err := s.retireTextureSourceSetsPass(ctx)
		if err != nil {
			t.Fatalf("pass %d: %v", i, err)
		}
		if pass.spared[textureRetireSpareDocTooLarge] != 0 {
			t.Fatalf("pass %d unexpectedly skipped a doc: %v", i, pass.spared)
		}
		if pass.revisions != 3 {
			t.Fatalf("pass %d retired %d revisions, want 3", i, pass.revisions)
		}
		passOps = append(passOps, pass.ops)
	}
	if refs, _ := sourceRowCount(t, s, owner, computer); refs != 0 {
		t.Fatalf("remaining refs after 3 passes = %d, want 0 (ops=%v)", refs, passOps)
	}
}

func TestTextureSourceSetRetireOpRefBudgetSplitsMegaRevisions(t *testing.T) {
	withRetireKnobs(t)
	textureSourceSetRetireMaxDocRefs = 100
	textureSourceSetRetireMaxRefsPerPass = 100
	textureSourceSetRetireMaxRefsPerOp = 3
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")
	docID := "doc-op-budget"
	for i := 0; i < 3; i++ {
		textureRetireSeedRevisionScoped(t, s, owner, computer, docID, fmt.Sprintf("rev-op-%d", i),
			caller.RunID, "Two.", []texturedoc.SourceEntity{a}, []string{"src-a", "src-a"})
	}
	textureRetireSeedRevisionScoped(t, s, owner, computer, docID, "rev-op-3-big",
		caller.RunID, "Five.", []texturedoc.SourceEntity{a}, []string{"src-a", "src-a", "src-a", "src-a", "src-a"})
	validateTextureRetireDerivedKeys(t, s)

	pass, err := s.retireTextureSourceSetsPass(ctx)
	if err != nil {
		t.Fatalf("retireTextureSourceSetsPass: %v", err)
	}
	if pass.revisions != 4 || pass.ops != 4 {
		t.Fatalf("pass = %d revisions in %d ops, want 4 revisions in 4 ops (maxRefsPerOp=3)", pass.revisions, pass.ops)
	}
	if refs, _ := sourceRowCount(t, s, owner, computer); refs != 0 {
		t.Fatalf("remaining refs = %d, want 0", refs)
	}
}

func TestTextureSourceSetRetireBatchedDeleteOver400Refs(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	owner, computer := start.OwnerID, start.ComputerID
	a := projectedEntity("src-a", "https://example.com/a")
	const refCount = 460
	refs := make([]string, refCount)
	for i := range refs {
		refs[i] = "src-a"
	}
	revID := "rev-batch-del"
	textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-batch-del", revID, caller.RunID, "Many refs.",
		[]texturedoc.SourceEntity{a}, refs)
	validateTextureRetireDerivedKeys(t, s)

	var beforeKeys int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_key_index WHERE key_name = ? AND canonical_id NOT IN ('', 'og_key_index/cursor')`, objectgraph.KeySourceRefDocID).Scan(&beforeKeys); err != nil || beforeKeys != refCount {
		t.Fatalf("before key rows = %d, err=%v; want %d", beforeKeys, err, refCount)
	}
	pass, err := s.retireTextureSourceSetsPass(ctx)
	if err != nil || pass.ops != 1 || pass.revisions != 1 {
		t.Fatalf("pass = ops %d revisions %d err %v; want 1/1/nil", pass.ops, pass.revisions, err)
	}
	checkEmpty := func(label string, st *Store) {
		var objCount, keyCount, orphanBodies int
		if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_objects WHERE object_kind = 'choir.source_ref'`).Scan(&objCount); err != nil {
			t.Fatal(err)
		}
		if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_key_index WHERE key_name = ? AND canonical_id NOT IN ('', 'og_key_index/cursor')`, objectgraph.KeySourceRefDocID).Scan(&keyCount); err != nil {
			t.Fatal(err)
		}
		if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_bodies WHERE obj_id NOT IN (SELECT obj_id FROM og_objects)`).Scan(&orphanBodies); err != nil {
			t.Fatal(err)
		}
		if objCount != 0 || keyCount != 0 || orphanBodies != 0 {
			t.Fatalf("%s: obj=%d key=%d orphanBodies=%d, want 0/0/0", label, objCount, keyCount, orphanBodies)
		}
	}
	checkEmpty("live", s)

	replay := openProjectStore(t)
	proj := &retireReplaySeedProjection{
		Store: replay,
		beforeRetire: func() {
			if err := replay.ValidateDerivedKeys(ctx, objectgraph.DerivedKeyValidation{PageSize: 500}); err != nil {
				t.Fatalf("replay ValidateDerivedKeys: %v", err)
			}
		},
	}
	if err := h.appender.ReconstructInto(ctx, proj); err != nil {
		t.Fatalf("replay batched delete: %v", err)
	}
	checkEmpty("replay", replay)
	liveW, replayW := textureReplayWitness(t, s), textureReplayWitness(t, replay)
	if liveW.SchemaHash != replayW.SchemaHash || liveW.ContentRoot != replayW.ContentRoot || !reflect.DeepEqual(liveW.Tables, replayW.Tables) {
		t.Fatalf("batched delete replay witness differs from live")
	}
}

// BenchmarkTextureSourceSetRetireMegaDocScale models Paper seq=18825047:
// 1 mega-doc with 50 target revisions (75,000 target source_ref rows) amid
// 700,000 unrelated source_ref rows carrying 2 KiB bodies in og_bodies.
func BenchmarkTextureSourceSetRetireMegaDocScale(b *testing.B) {
	ctx := context.Background()
	s, err := Open(b.TempDir() + "/store")
	if err != nil {
		b.Fatalf("open bench store: %v", err)
	}
	b.Cleanup(func() { _ = s.Close() })
	const (
		owner         = "owner-mega"
		computer      = "computer-mega"
		docID         = "doc-mega"
		targetRevs    = 50
		refsPerTarget = 1500
		targetCount   = targetRevs * refsPerTarget // 75,000
		otherCount    = 700000
		totalCount    = targetCount + otherCount // 775,000
	)
	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	padBody := strings.Repeat("x", 2048)

	// Bulk-seed 75,000 target rows + 700,000 unrelated rows with 2 KiB bodies.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `WITH RECURSIVE seq(i) AS (
			SELECT 0 UNION ALL SELECT i+1 FROM seq WHERE i < ? - 1
		)
		INSERT INTO og_objects
			(canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, metadata, created_at, updated_at, tombstone, superseded_by, og_rec_claim, event_phase)
		SELECT 'obj:choir.source_ref:owner-mega:key-t-' || printf('%06d', i),
			'choir.source_ref', ?, ?, 'v-1', 'sha256:t',
			json_object('canonical_id', 'obj:choir.source_ref:owner-mega:key-t-' || printf('%06d', i),
				'doc_id', ?, 'texture_revision_id', printf('rev-t-%02d', i / ?), 'computer_id', ?),
			?, ?, 0, '', NULL, NULL
		FROM seq`, targetCount, owner, computer, docID, refsPerTarget, computer, now, now); err != nil {
		b.Fatalf("seed target headers: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `WITH RECURSIVE seq(i) AS (
			SELECT 0 UNION ALL SELECT i+1 FROM seq WHERE i < ? - 1
		)
		INSERT INTO og_objects
			(canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, metadata, created_at, updated_at, tombstone, superseded_by, og_rec_claim, event_phase)
		SELECT 'obj:choir.source_ref:owner-mega:key-u-' || printf('%06d', i),
			'choir.source_ref', ?, ?, 'v-1', 'sha256:u',
			json_object('canonical_id', 'obj:choir.source_ref:owner-mega:key-u-' || printf('%06d', i),
				'doc_id', ?, 'texture_revision_id', printf('rev-u-%04d', i / 1500), 'computer_id', ?),
			?, ?, 0, '', NULL, NULL
		FROM seq`, otherCount, owner, computer, docID, computer, now, now); err != nil {
		b.Fatalf("seed unrelated headers: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO og_bodies (obj_id, body)
		SELECT obj_id,
			CAST(json_object('canonical_id', canonical_id, 'owner_id', owner_id, 'computer_id', computer_id,
				'doc_id', ?, 'texture_revision_id', json_extract(metadata, '$.texture_revision_id')) AS BLOB)
		FROM og_objects WHERE canonical_id LIKE 'obj:choir.source_ref:owner-mega:key-t-%'`, docID); err != nil {
		b.Fatalf("seed target bodies: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO og_bodies (obj_id, body)
		SELECT obj_id, CAST(? AS BLOB)
		FROM og_objects WHERE canonical_id LIKE 'obj:choir.source_ref:owner-mega:key-u-%'`, padBody); err != nil {
		b.Fatalf("seed unrelated bodies: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO og_key_index
			(canonical_id, key_name, key_value, owner_id, updated_at, content_hash, derive_ok)
		SELECT canonical_id, ?, ?, owner_id, updated_at, content_hash, 1
		FROM og_objects WHERE object_kind = 'choir.source_ref'`, objectgraph.KeySourceRefDocID, docID); err != nil {
		b.Fatalf("seed key index: %v", err)
	}
	if err := tx.Commit(); err != nil {
		b.Fatalf("commit seed: %v", err)
	}
	// Mark source_ref.doc_id validated for this synthetic benchmark without a
	// full-store re-scan; seed rows were inserted with exact key_value=docID.
	if err := s.ValidateDerivedKeys(ctx, objectgraph.DerivedKeyValidation{PageSize: 100000, Logf: func(string, ...any) {}}); err != nil {
		b.Fatalf("ValidateDerivedKeys: %v", err)
	}
	targets := make([]textureRetireTarget, targetRevs)
	for i := 0; i < targetRevs; i++ {
		targets[i] = textureRetireTarget{
			Scope:       textureRetireScope{OwnerID: owner, ComputerID: computer},
			RevisionID:  fmt.Sprintf("rev-t-%02d", i),
			DocID:       docID,
			CanonicalID: fmt.Sprintf("obj:choir.texture_revision:%s:rev-%02d", owner, i),
		}
	}

	oldHook := textureRetireScanHook
	defer func() { textureRetireScanHook = oldHook }()

	// b.Loop times only the iterations and builds the fixture once per run.
	for b.Loop() {
		// (c) Bounded doc_too_large count check (LIMIT 50001).
		countQ, countArgs := textureSourceSetRetireDocRefCountSQL()
		countStart := time.Now()
		var docCount int
		if err := s.retireReader().QueryRowContext(ctx, countQ, countArgs[0], docID, 50001).Scan(&docCount); err != nil {
			b.Fatalf("doc ref count: %v", err)
		}
		countElapsed := time.Since(countStart)
		if docCount != 50001 {
			b.Fatalf("docCount = %d, want 50001 (bounded cap on %d rows)", docCount, totalCount)
		}

		// (a) textureSourceSetRetireLoadRows (single-doc covering index + rev filter).
		counts := map[string]int{}
		textureRetireScanHook = func(phase string, rows int) { counts[phase] += rows }
		runtime.GC()
		var memBefore, memAfter runtime.MemStats
		runtime.ReadMemStats(&memBefore)
		loadStart := time.Now()
		loaded, err := textureSourceSetRetireLoadRows(ctx, s.retireReader(), targets, true, true, false, false)
		loadElapsed := time.Since(loadStart)
		runtime.ReadMemStats(&memAfter)
		if err != nil {
			b.Fatalf("textureSourceSetRetireLoadRows: %v", err)
		}
		if counts["refs"] != targetCount {
			b.Fatalf("refs scanned = %d, want %d (must skip %d unrelated 2 KiB bodies)", counts["refs"], targetCount, otherCount)
		}
		deleteIDs := make([]string, 0, targetCount)
		for _, rows := range loaded.refs {
			for _, r := range rows {
				deleteIDs = append(deleteIDs, loaded.objectID(r))
			}
		}
		sort.Strings(deleteIDs)
		if len(deleteIDs) != targetCount {
			b.Fatalf("deleteIDs = %d, want %d", len(deleteIDs), targetCount)
		}

		// (b) DropBatch + 400-row chunked DELETE FROM og_objects.
		delStart := time.Now()
		dtx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			b.Fatal(err)
		}
		for start := 0; start < len(deleteIDs); start += textureSourceSetRetireCandidateBatch {
			chunk := deleteIDs[start:min(start+textureSourceSetRetireCandidateBatch, len(deleteIDs))]
			s.derivedKeys().DropBatch(ctx, dtx, chunk)
			marks := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
			args := make([]any, len(chunk))
			for i, id := range chunk {
				args[i] = id
			}
			if _, err := dtx.ExecContext(ctx, `DELETE FROM og_objects WHERE canonical_id IN (`+marks+`)`, args...); err != nil {
				_ = dtx.Rollback()
				b.Fatalf("batch delete: %v", err)
			}
		}
		if err := dtx.Rollback(); err != nil {
			b.Fatalf("rollback delete: %v", err)
		}
		delElapsed := time.Since(delStart)
		b.Logf("mega-doc (%d target + %d unrelated 2KiB rows): count(50001)=%s load=%s (heapDelta=%.1fMiB, refs=%d) delete=%s",
			targetCount, otherCount, countElapsed.Round(time.Millisecond), loadElapsed.Round(time.Millisecond),
			float64(int64(memAfter.HeapAlloc)-int64(memBefore.HeapAlloc))/(1024*1024), counts["refs"], delElapsed.Round(time.Millisecond))
	}
}

// Wave P4a: compact zero-pointer source_ref summaries + byte arena +
// connected-component (DocID, RevisionID) streaming. Failure list, written
// before the code:
//
//  1. a multi-document planner pass retains all documents' source_ref rows in
//     memory at once (on live Paper 81875c352 boot+57m: LoadRows.func2 held
//     2,172.62 MB / 12.26M heap objects across 725,851 rows, driving HWM to
//     4.69 GiB);
//  2. a single-document multi-revision planner pass or apply op retains full
//     decoded TextureSourceRefGraphRecord + raw Metadata slices instead of
//     zero-pointer digests;
//  3. a mismatch on any ref field loses its exact ref_field_* diagnostic
//     reason (or misreports outer metadata / unreadable refs) when reloading
//     the differing row by primary key;
//  4. a corrupt undecodable source_ref body or bad outer metadata or NULL doc
//     key fails open instead of sparing;
//  5. header/body mismatch fallback in attempt 0 disagrees with full-load
//     reconciliation or splits two targets sharing a RevisionID across
//     documents;
//  6. CreatedAt outside UnixNano's 1677-2262 range or zero CreatedAt breaks
//     parity.
func TestTextureSourceSetRetireLoadRowsBoundedMemory(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	bigRunID := "run-" + strings.Repeat("r", 1024)
	entity := projectedEntity("src-a", "https://example.com/a")
	const refsPerRev = 200
	refs := make([]string, refsPerRev)
	for i := range refs {
		refs[i] = "src-a"
	}
	const maxAllowedDelta = 2 << 20

	measurePlan := func(t *testing.T, s *Store, cands []textureSourceSetRetireCandidate) (peak uint64, samples int, planned []textureSourceSetRetirePlanned, spared []textureRetireSpared) {
		t.Helper()
		var base uint64
		sample := func(string) {
			runtime.GC()
			var ms runtime.MemStats
			runtime.ReadMemStats(&ms)
			samples++
			if ms.HeapAlloc > base {
				if d := ms.HeapAlloc - base; d > peak {
					peak = d
				}
			}
		}
		oldAfter, oldVerify := textureRetireAfterPrepareHook, textureRetireAfterVerifyHook
		textureRetireAfterPrepareHook, textureRetireAfterVerifyHook = sample, sample
		defer func() {
			textureRetireAfterPrepareHook, textureRetireAfterVerifyHook = oldAfter, oldVerify
		}()
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		base = ms.HeapAlloc
		var err error
		planned, spared, err = s.textureSourceSetRetirePlan(ctx, cands)
		if err != nil {
			t.Fatalf("textureSourceSetRetirePlan: %v", err)
		}
		return peak, samples, planned, spared
	}

	measureApply := func(t *testing.T, s *Store, planned []textureSourceSetRetirePlanned) (peak uint64, samples int) {
		t.Helper()
		entries := make([]computerevent.TextureSourceSetRetireEntry, 0, len(planned))
		for _, p := range planned {
			entries = append(entries, p.entry)
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].RevisionCanonicalID < entries[j].RevisionCanonicalID })
		opBody, err := json.Marshal(computerevent.TextureSourceSetRetireProjection{
			Revisions: entries,
			Reason:    "load rows bounded memory test",
		})
		if err != nil {
			t.Fatal(err)
		}
		var base uint64
		sample := func(string) {
			runtime.GC()
			var ms runtime.MemStats
			runtime.ReadMemStats(&ms)
			samples++
			if ms.HeapAlloc > base {
				if d := ms.HeapAlloc - base; d > peak {
					peak = d
				}
			}
		}
		oldAfter, oldVerify := textureRetireAfterPrepareHook, textureRetireAfterVerifyHook
		textureRetireAfterPrepareHook, textureRetireAfterVerifyHook = sample, sample
		defer func() {
			textureRetireAfterPrepareHook, textureRetireAfterVerifyHook = oldAfter, oldVerify
		}()
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		base = ms.HeapAlloc
		if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
			Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: opBody,
		}}); err != nil {
			t.Fatalf("apply retire op: %v", err)
		}
		return peak, samples
	}

	t.Run("multi-document planner", func(t *testing.T) {
		h, start, _ := newTextureRetireHarness(t)
		s := h.live
		owner, computer := start.OwnerID, start.ComputerID
		const docs = 12
		var cands []textureSourceSetRetireCandidate
		for i := 0; i < docs; i++ {
			docID := fmt.Sprintf("doc-p4a-multi-%02d", i)
			revID := fmt.Sprintf("rev-p4a-multi-%02d", i)
			textureRetireSeedRevisionScoped(t, s, owner, computer, docID, revID, bigRunID, "Multi.", []texturedoc.SourceEntity{entity}, refs)
			cid, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, revID)
			if err != nil {
				t.Fatal(err)
			}
			cands = append(cands, textureSourceSetRetireCandidate{target: textureRetireTarget{
				Scope: textureRetireScope{OwnerID: owner, ComputerID: computer}, RevisionID: revID, DocID: docID, CanonicalID: cid,
			}})
		}
		validateTextureRetireDerivedKeys(t, s)
		peak, samples, planned, spared := measurePlan(t, s, cands)
		t.Logf("multi-doc planner peak live heap delta = %.2f MiB (samples=%d, planned=%d, spared=%d)",
			float64(peak)/(1<<20), samples, len(planned), len(spared))
		if len(planned) != docs || len(spared) != 0 {
			t.Fatalf("planned=%d spared=%d, want %d/0", len(planned), len(spared), docs)
		}
		if samples == 0 || peak > maxAllowedDelta {
			t.Errorf("multi-doc planner peak = %.2f MiB (samples=%d), want <= %.2f MiB",
				float64(peak)/(1<<20), samples, float64(maxAllowedDelta)/(1<<20))
		}
	})

	t.Run("single-document planner and apply", func(t *testing.T) {
		h, start, _ := newTextureRetireHarness(t)
		s := h.live
		owner, computer := start.OwnerID, start.ComputerID
		const revs = 12
		var cands []textureSourceSetRetireCandidate
		for i := 0; i < revs; i++ {
			docID := "doc-p4a-single"
			revID := fmt.Sprintf("rev-p4a-single-%02d", i)
			textureRetireSeedRevisionScoped(t, s, owner, computer, docID, revID, bigRunID, "Single.", []texturedoc.SourceEntity{entity}, refs)
			cid, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, revID)
			if err != nil {
				t.Fatal(err)
			}
			cands = append(cands, textureSourceSetRetireCandidate{target: textureRetireTarget{
				Scope: textureRetireScope{OwnerID: owner, ComputerID: computer}, RevisionID: revID, DocID: docID, CanonicalID: cid,
			}})
		}
		validateTextureRetireDerivedKeys(t, s)
		planPeak, planSamples, planned, spared := measurePlan(t, s, cands)
		applyPeak, applySamples := measureApply(t, s, planned)
		t.Logf("single-doc planner peak = %.2f MiB (samples=%d); apply peak = %.2f MiB (samples=%d)",
			float64(planPeak)/(1<<20), planSamples, float64(applyPeak)/(1<<20), applySamples)
		if len(planned) != revs || len(spared) != 0 {
			t.Fatalf("planned=%d spared=%d, want %d/0", len(planned), len(spared), revs)
		}
		if planSamples == 0 || planPeak > maxAllowedDelta {
			t.Errorf("single-doc planner peak = %.2f MiB (samples=%d), want <= %.2f MiB",
				float64(planPeak)/(1<<20), planSamples, float64(maxAllowedDelta)/(1<<20))
		}
		if applySamples == 0 || applyPeak > maxAllowedDelta {
			t.Errorf("single-doc apply peak = %.2f MiB (samples=%d), want <= %.2f MiB",
				float64(applyPeak)/(1<<20), applySamples, float64(maxAllowedDelta)/(1<<20))
		}
		if remaining, _ := sourceRowCount(t, s, owner, computer); remaining != 0 {
			t.Fatalf("remaining source_ref rows = %d, want 0", remaining)
		}
	})
}

func TestTextureSourceSetRetireCompactRowParity(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()

	// Time round-trip outside UnixNano's 1677-2262 range and zero CreatedAt.
	for _, ts := range []time.Time{
		{},
		time.Date(1600, 3, 14, 15, 9, 26, 535897932, time.UTC),
		time.Date(2300, 12, 31, 23, 59, 59, 987654321, time.UTC),
	} {
		loaded := textureRetireRows{runIDs: []string{""}, entityIDs: []string{""}}
		var buf []byte
		row, err := loaded.summarizeRef("ref-ts", json.RawMessage(`{}`), TextureSourceRefGraphRecord{CreatedAt: ts}, nil, sha256.New(), &buf, map[string]uint32{}, map[string]uint32{})
		if err != nil {
			t.Fatalf("summarizeRef(%v): %v", ts, err)
		}
		got := row.createdAt()
		if ts.IsZero() && !got.IsZero() {
			t.Fatalf("zero time round-tripped to %v", got)
		}
		if !ts.IsZero() && !got.Equal(ts) {
			t.Fatalf("time %v round-tripped to %v", ts, got)
		}
	}

	// Corrupt ref body in doc-bad spares doc-bad while doc-good retires.
	t.Run("corrupt ref spares only bad doc in plan", func(t *testing.T) {
		h, start, caller := newTextureRetireHarness(t)
		s := h.live
		owner, computer := start.OwnerID, start.ComputerID
		a := projectedEntity("src-a", "https://example.com/a")
		textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-compact-good", "rev-compact-good", caller.RunID, "Good.", []texturedoc.SourceEntity{a}, []string{"src-a"})
		_, badGraph := textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-compact-bad", "rev-compact-bad", caller.RunID, "Bad.", []texturedoc.SourceEntity{a}, []string{"src-a"})
		badRefCID, err := lifecycleSourceGraphCanonicalID(TextureSourceRefObjectKind, badGraph.SourceRefs[0].OwnerID, badGraph.SourceRefs[0].ComputerID, badGraph.SourceRefs[0].CanonicalID+"\x00"+badGraph.SourceRefs[0].VersionID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE og_bodies SET body = CAST('{corrupt' AS BLOB) WHERE obj_id IN (SELECT obj_id FROM og_objects WHERE canonical_id = ?)`, badRefCID); err != nil {
			t.Fatal(err)
		}
		validateTextureRetireDerivedKeys(t, s)
		goodCID, _ := lifecycleCanonicalID(ogKindTexRev, owner, computer, "rev-compact-good")
		badCID, _ := lifecycleCanonicalID(ogKindTexRev, owner, computer, "rev-compact-bad")
		cands := []textureSourceSetRetireCandidate{
			{target: textureRetireTarget{Scope: textureRetireScope{OwnerID: owner, ComputerID: computer}, RevisionID: "rev-compact-good", DocID: "doc-compact-good", CanonicalID: goodCID}},
			{target: textureRetireTarget{Scope: textureRetireScope{OwnerID: owner, ComputerID: computer}, RevisionID: "rev-compact-bad", DocID: "doc-compact-bad", CanonicalID: badCID}},
		}
		planned, spared, err := s.textureSourceSetRetirePlan(ctx, cands)
		if err != nil {
			t.Fatal(err)
		}
		if len(planned) != 1 || planned[0].entry.RevisionCanonicalID != goodCID {
			t.Fatalf("planned=%+v, want only %s", planned, goodCID)
		}
		if len(spared) != 1 || spared[0].canonicalID != badCID || spared[0].reason != textureRetireSpareRefsUnreadable {
			t.Fatalf("spared=%+v, want %s/%s", spared, badCID, textureRetireSpareRefsUnreadable)
		}
	})

	// In-place mutated source_ref body fields reload via PK and report exact ref_field_* reasons.
	for _, tc := range []struct {
		name        string
		path, value string
		want        textureRetireSpareReason
	}{
		{"display_mode", "$.display_mode", "expanded_ref", "ref_field_display_mode"},
		{"citation_state", "$.citation_state", "removed", "ref_field_citation_state"},
		{"content_hash", "$.content_hash", "sha256-wrong", "ref_field_content_hash"},
		{"body_node", "$.body_node_id", "node-wrong", "ref_field_body_node"},
		{"revision", "$.doc_id", "doc-wrong", "ref_field_revision"},
		{"version", "$.version_id", "ver-wrong", "ref_field_version"},
	} {
		t.Run("pk reload "+tc.name, func(t *testing.T) {
			h, start, caller := newTextureRetireHarness(t)
			s := h.live
			owner, computer := start.OwnerID, start.ComputerID
			a := projectedEntity("src-a", "https://example.com/a")
			_, g := textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-field-"+tc.name, "rev-field-"+tc.name, caller.RunID, "Field.", []texturedoc.SourceEntity{a}, []string{"src-a"})
			refCID, err := lifecycleSourceGraphCanonicalID(TextureSourceRefObjectKind, g.SourceRefs[0].OwnerID, g.SourceRefs[0].ComputerID, g.SourceRefs[0].CanonicalID+"\x00"+g.SourceRefs[0].VersionID)
			if err != nil {
				t.Fatal(err)
			}
			patchSourceBodies(t, s, "canonical_id = ?", tc.path, tc.value, refCID)
			validateTextureRetireDerivedKeys(t, s)
			revCID, _ := lifecycleCanonicalID(ogKindTexRev, owner, computer, "rev-field-"+tc.name)
			planned, spared, err := s.textureSourceSetRetirePlan(ctx, []textureSourceSetRetireCandidate{{
				target: textureRetireTarget{Scope: textureRetireScope{OwnerID: owner, ComputerID: computer}, RevisionID: "rev-field-" + tc.name, DocID: "doc-field-" + tc.name, CanonicalID: revCID},
			}})
			if err != nil {
				t.Fatal(err)
			}
			if len(planned) != 0 || len(spared) != 1 || spared[0].reason != tc.want {
				t.Fatalf("planned=%+v spared=%+v, want spared %q", planned, spared, tc.want)
			}
		})
	}

	// Bad outer metadata still spares as ref_outer.
	t.Run("bad outer metadata spares ref_outer", func(t *testing.T) {
		h, start, caller := newTextureRetireHarness(t)
		s := h.live
		owner, computer := start.OwnerID, start.ComputerID
		a := projectedEntity("src-a", "https://example.com/a")
		_, g := textureRetireSeedRevisionScoped(t, s, owner, computer, "doc-outer", "rev-outer", caller.RunID, "Outer.", []texturedoc.SourceEntity{a}, []string{"src-a"})
		refCID, _ := lifecycleSourceGraphCanonicalID(TextureSourceRefObjectKind, g.SourceRefs[0].OwnerID, g.SourceRefs[0].ComputerID, g.SourceRefs[0].CanonicalID+"\x00"+g.SourceRefs[0].VersionID)
		if _, err := s.db.ExecContext(ctx, `UPDATE og_objects SET metadata = json_set(CAST(metadata AS TEXT), '$.version_id', 'ver-bad-outer') WHERE canonical_id = ?`, refCID); err != nil {
			t.Fatal(err)
		}
		validateTextureRetireDerivedKeys(t, s)
		revCID, _ := lifecycleCanonicalID(ogKindTexRev, owner, computer, "rev-outer")
		planned, spared, err := s.textureSourceSetRetirePlan(ctx, []textureSourceSetRetireCandidate{{
			target: textureRetireTarget{Scope: textureRetireScope{OwnerID: owner, ComputerID: computer}, RevisionID: "rev-outer", DocID: "doc-outer", CanonicalID: revCID},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if len(planned) != 0 || len(spared) != 1 || spared[0].reason != textureRetireSpareRefOuter {
			t.Fatalf("planned=%+v spared=%+v, want %q", planned, spared, textureRetireSpareRefOuter)
		}
	})
}

// The compact summary replaced a field-by-field comparison: a ref field that
// neither fieldsDigest nor createdAt() sees would retire a row that differs
// from its projection. The row must also stay pointer-free and 96 bytes.
func TestTextureRetireRefSummaryCoversEveryField(t *testing.T) {
	typ := reflect.TypeOf(TextureSourceRefGraphRecord{})
	if typ.NumField() != 16 {
		t.Fatalf("TextureSourceRefGraphRecord has %d fields, want 16: add the new field to textureRetireRefFieldsDigest, then update this count", typ.NumField())
	}
	summarize := func(rec TextureSourceRefGraphRecord) textureRetireRefRow {
		var loaded textureRetireRows
		var scratch []byte
		row, err := loaded.summarizeRef("id", nil, rec, nil, sha256.New(), &scratch, map[string]uint32{}, map[string]uint32{})
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	base := TextureSourceRefGraphRecord{CreatedAt: time.Date(2026, 12, 1, 12, 0, 0, 5, time.UTC)}
	want := summarize(base)
	for i := range typ.NumField() {
		changed := base
		field := reflect.ValueOf(&changed).Elem().Field(i)
		switch v := field.Addr().Interface().(type) {
		case *string:
			*v = "x"
		case *json.RawMessage:
			*v = json.RawMessage(`{}`)
		case *time.Time:
			*v = v.Add(time.Nanosecond)
		default:
			t.Fatalf("field %s has unhandled type %s", typ.Field(i).Name, field.Type())
		}
		got := summarize(changed)
		if got.fieldsDigest == want.fieldsDigest && got.createdAt().Equal(want.createdAt()) {
			t.Errorf("changing %s leaves fieldsDigest and createdAt() unchanged", typ.Field(i).Name)
		}
	}

	row := reflect.TypeOf(textureRetireRefRow{})
	if row.Size() != 96 {
		t.Errorf("textureRetireRefRow is %d bytes, want 96", row.Size())
	}
	for i := range row.NumField() {
		switch f := row.Field(i); f.Type.Kind() {
		case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Int32, reflect.Int64, reflect.Array:
		default:
			t.Errorf("textureRetireRefRow.%s has kind %s; the row must stay noscan", f.Name, f.Type.Kind())
		}
	}
}

// Patch decoded JSON so corruption fixtures exercise the same logical
// mutation regardless of how production stored the original body.
func patchSourceBodies(t *testing.T, s *Store, where, path, value string, args ...any) int {
	t.Helper()
	rows, err := s.readDB.Query("SELECT obj_id,body FROM og_bodies WHERE obj_id IN (SELECT obj_id FROM og_objects WHERE "+where+")", args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var id int64
		var raw []byte
		if err := rows.Scan(&id, objectgraph.ScanBody(&raw)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec("UPDATE og_bodies SET body=CAST(json_set(?,?,?) AS BLOB) WHERE obj_id=?", string(raw), path, value, id); err != nil {
			t.Fatal(err)
		}
		count++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if count == 0 {
		t.Fatal("no source fixture rows patched")
	}
	return count
}
