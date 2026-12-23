package store

// K23-B1: the readers of the version 2 (backfill) source_set marker. No writer
// stamps version 2 yet; these tests stamp it by hand. Failure list, each with
// what makes its test fail:
//
//  1. a v2 revision, with or without a run id, answers another set than its
//     literal rows held, in any field, in any reader:
//     TestVersion2ReadsTheSetItsRowsHeld;
//  2. a leftover row (stale, partial, or the same ids with other content)
//     is returned for a v2 revision by any reader, or leaks into a batch:
//     TestVersion2IsAuthoritativeOverLeftoverRows;
//  3. a v2 revision that cannot be projected falls back to its rows or reads
//     empty: TestBadMarkersFailClosed;
//  4. v1 changes (empty run id accepted, or rows no longer win):
//     TestVersion1StaysUnchanged;
//  5. v0, v3, another form or a malformed marker reads as empty, or is
//     answered from leftover rows: TestBadMarkersFailClosed;
//  6. an unmarked revision stops reading its rows, or one without rows stops
//     being empty: TestUnmarkedRevisionsReadRowsOrNothing;
//  7. a metadata rewrite strips the marker, or invents one:
//     TestRevisionRewritePreservesSourceSetMarker;
//  8. a fabricated or stale ref resolves because it targets an entity of the
//     projection: TestVersion2RefusesRefsOutsideItsSet;
//  9. a rewrite with another body or other entities keeps the marker:
//     TestRevisionRewritePreservesSourceSetMarker;
//  10. the preserving rewrite does not replay from the tape:
//     TestRevisionRewritePreservedMarkerReplays.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func v2Marker(runID string) map[string]any {
	return map[string]any{"form": "projected", "version": 2, "run_id": runID}
}

func v2Entities() []texturedoc.SourceEntity {
	return []texturedoc.SourceEntity{
		projectedEntity("src-a", "https://example.com/a"),
		projectedEntity("src-b", "https://example.com/b"),
	}
}

// rowsFor builds the write set the rows of rev held for the given run id
// (empty: rows without created_run_id).
func rowsFor(t *testing.T, rev types.Revision, entities []texturedoc.SourceEntity, refs []string, runID string) TextureSourceGraphWriteSet {
	t.Helper()
	var graph TextureSourceGraphWriteSet
	byLegacy := map[string]TextureSourceEntityGraphRecord{}
	for _, entity := range entities {
		rec, err := textureTurnExpectedSourceEntity(rev, entity, runID)
		if err != nil {
			t.Fatal(err)
		}
		byLegacy[entity.SourceEntityID] = rec
		graph.SourceEntities = append(graph.SourceEntities, rec)
	}
	var err error
	graph.SourceRefs, err = textureTurnExpectedSourceRefs(rev, projectedBody("Text.", refs), byLegacy, runID)
	if err != nil {
		t.Fatal(err)
	}
	return graph
}

// putRows writes literal rows into the fixture's own store.
func (f *projectedFixture) putRows(t *testing.T, rev types.Revision, graph TextureSourceGraphWriteSet) {
	t.Helper()
	ctx := context.Background()
	objects, conditions, err := f.s.lifecycleSourceGraphBatch(ctx, rev, graph, rev.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.ogStore.PutBatchConditional(ctx, conditions, objectgraph.Batch{Objects: objects}); err != nil {
		t.Fatal(err)
	}
}

// everyReader is every reader's answer for one revision.
type everyReader struct {
	Answers      sourceSetAnswers
	ByRefs       []TextureSourceEntityGraphRecord
	Unlimited    []TextureSourceRefGraphRecord
	RevisionPath []TextureSourceEntityGraphRecord
}

func (f *projectedFixture) everyReader(t *testing.T, revisionID string) everyReader {
	t.Helper()
	ctx := context.Background()
	st, doc := f.start, f.start.InitialDocument.DocID
	out := everyReader{Answers: f.answers(t, revisionID)}
	var err error
	out.Unlimited, err = f.s.ListTextureSourceRefsByRevisionAndScopeOG(ctx, st.OwnerID, st.ComputerID, doc, revisionID, 0)
	if err != nil {
		t.Fatal(err)
	}
	out.ByRefs, _, err = f.s.ListTextureSourceEntitiesForRefsByScope(ctx, st.OwnerID, st.ComputerID, doc, revisionID, out.Answers.Refs)
	if err != nil {
		t.Fatal(err)
	}
	out.RevisionPath, err = f.s.listTextureSourceEntitiesForRevision(ctx, st.OwnerID, st.ComputerID, doc, revisionID)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func requireEveryReader(t *testing.T, got everyReader, want sourceSetAnswers) {
	t.Helper()
	requireSameJSON(t, "refs", got.Answers.Refs, want.Refs)
	requireSameJSON(t, "refs with default limit", got.Unlimited, want.Refs)
	requireSameJSON(t, "pinned entities", got.Answers.Pinned, want.Pinned)
	requireSameJSON(t, "entities by refs", got.ByRefs, want.Pinned)
	requireSameJSON(t, "entities for revision", got.RevisionPath, want.Pinned)
	requireSameJSON(t, "batch", got.Answers.BatchSet, want.BatchSet)
}

func TestVersion2ReadsTheSetItsRowsHeld(t *testing.T) {
	for name, withRun := range map[string]bool{"empty run id": false, "run id": true} {
		t.Run(name, func(t *testing.T) {
			f := newProjectedFixture(t)
			runID := ""
			if withRun {
				runID = f.caller.RunID
			}
			entities, refs := v2Entities(), []string{"src-b", "src-a", "src-a"}
			rev := f.commit(t, "rev-v2", "Text.", entities, refs)
			want := f.oracle(t, rev, rowsFor(t, rev, entities, refs, runID))
			requireSizes(t, "oracle", want, 3, 2)
			f.setMarker(t, rev.RevisionID, v2Marker(runID))
			requireEveryReader(t, f.everyReader(t, rev.RevisionID), want)
		})
	}
}

func TestVersion2IsAuthoritativeOverLeftoverRows(t *testing.T) {
	f := newProjectedFixture(t)
	ctx := context.Background()
	st := f.start
	entities, refs := v2Entities(), []string{"src-a", "src-b"}
	rev := f.commit(t, "rev-v2", "Text.", entities, refs)
	want := f.oracle(t, rev, rowsFor(t, rev, entities, refs, f.caller.RunID))

	// Partial leftovers under the true ids but with other content (one ref,
	// one entity), and a stale source the revision does not hold.
	leftover := rowsFor(t, rev, entities[:1], refs[:1], f.caller.RunID)
	later := rev.CreatedAt.Add(time.Hour)
	leftover.SourceEntities[0].CreatedAt, leftover.SourceRefs[0].CreatedAt = later, later
	f.putRows(t, rev, leftover)
	stale := []texturedoc.SourceEntity{projectedEntity("src-stale", "https://example.com/stale")}
	f.putRows(t, rev, rowsFor(t, rev, stale, []string{"src-stale"}, f.caller.RunID))
	if r, e := sourceRowCount(t, f.s, st.OwnerID, st.ComputerID); r != 2 || e != 2 {
		t.Fatalf("setup: %d ref rows and %d entity rows, want 2 and 2", r, e)
	}

	// Control: under version 1 these rows win, so they are visible to a reader.
	if got := f.answers(t, rev.RevisionID); len(got.Refs) != 2 || got.BatchSet.SourceRefs[0].CanonicalID == "" {
		t.Fatalf("setup: v1 did not read the rows: %+v", got)
	}
	if got := f.answers(t, rev.RevisionID); len(got.BatchSet.SourceEntities) != 2 {
		t.Fatalf("setup: v1 batch read %d entities, want the 2 leftover rows", len(got.BatchSet.SourceEntities))
	}

	f.setMarker(t, rev.RevisionID, v2Marker(f.caller.RunID))
	requireEveryReader(t, f.everyReader(t, rev.RevisionID), want)

	// Beside a rows-form revision in one batch, each keeps its own set.
	other := f.commit(t, "rev-other", "Other.", entities[:1], refs[:1])
	otherRows := rowsFor(t, other, entities[:1], refs[:1], f.caller.RunID)
	f.putRows(t, other, otherRows)
	batch, err := f.s.ListTextureSourceGraphForRevisionsByScope(ctx, st.OwnerID, st.ComputerID, st.InitialDocument.DocID, []string{other.RevisionID, rev.RevisionID})
	if err != nil {
		t.Fatal(err)
	}
	requireSameJSON(t, "v2 in a mixed batch", batch[rev.RevisionID], want.BatchSet)
	if got := batch[other.RevisionID]; len(got.SourceRefs) != 1 || got.SourceRefs[0].TextureRevisionID != other.RevisionID || len(got.SourceEntities) != 1 {
		t.Fatalf("rows revision in a mixed batch: %+v", got)
	}

	// A ref that is not of the projection is refused, not answered from rows.
	staleRefs := rowsFor(t, rev, stale, []string{"src-stale"}, f.caller.RunID).SourceRefs
	if got, _, err := f.s.ListTextureSourceEntitiesForRefsByScope(ctx, st.OwnerID, st.ComputerID, st.InitialDocument.DocID, rev.RevisionID, staleRefs); err == nil {
		t.Fatalf("a leftover ref resolved from rows: %+v", got)
	}
}

func TestVersion2WithoutSourcesIgnoresLeftoverRows(t *testing.T) {
	f := newProjectedFixture(t)
	rev := f.commit(t, "rev-none", "Text.", nil, nil)
	f.putRows(t, rev, rowsFor(t, rev, v2Entities()[:1], []string{"src-a"}, ""))
	f.setMarker(t, rev.RevisionID, v2Marker(""))
	requireSizes(t, "sourceless v2", f.answers(t, rev.RevisionID), 0, 0)
}

func TestVersion2RefusesRefsOutsideItsSet(t *testing.T) {
	f := newProjectedFixture(t)
	ctx := context.Background()
	st, doc := f.start, f.start.InitialDocument.DocID
	rev := f.commit(t, "rev-v2-refs", "Text.", v2Entities()[:1], []string{"src-a"})
	f.setMarker(t, rev.RevisionID, v2Marker(f.caller.RunID))
	refs, err := f.s.ListTextureSourceRefsForRevisionByScope(ctx, st.OwnerID, st.ComputerID, doc, rev.RevisionID)
	if err != nil || len(refs) != 1 {
		t.Fatalf("setup: %+v, %v", refs, err)
	}
	// Each forgery still pins the one entity of the projection.
	for name, forge := range map[string]func(*TextureSourceRefGraphRecord){
		"fabricated id":   func(r *TextureSourceRefGraphRecord) { r.CanonicalID += "-forged" },
		"stale version":   func(r *TextureSourceRefGraphRecord) { r.VersionID = "ver-stale" },
		"other entity id": func(r *TextureSourceRefGraphRecord) { r.SourceEntityVersionID = "ver-other" },
	} {
		t.Run(name, func(t *testing.T) {
			forged := refs[0]
			forge(&forged)
			// Alone, and after a genuine ref that already answered the entity.
			for _, asked := range [][]TextureSourceRefGraphRecord{{forged}, {refs[0], forged}} {
				if got, _, err := f.s.ListTextureSourceEntitiesForRefsByScope(ctx, st.OwnerID, st.ComputerID, doc, rev.RevisionID, asked); err == nil {
					t.Fatalf("out-of-set ref resolved: %+v", got)
				}
			}
		})
	}
}

func TestVersion1StaysUnchanged(t *testing.T) {
	f := newProjectedFixture(t)
	ctx := context.Background()
	st := f.start
	entities, refs := v2Entities()[:1], []string{"src-a"}
	rev := f.commit(t, "rev-v1", "Text.", entities, refs)
	requireEveryReader(t, f.everyReader(t, rev.RevisionID), f.oracle(t, rev, rowsFor(t, rev, entities, refs, f.caller.RunID)))

	stale := []texturedoc.SourceEntity{projectedEntity("src-stale", "https://example.com/stale")}
	staleRows := rowsFor(t, rev, stale, []string{"src-stale"}, f.caller.RunID)
	f.putRows(t, rev, staleRows)
	if got := f.answers(t, rev.RevisionID); len(got.Refs) != 1 || got.Refs[0].CanonicalID != staleRows.SourceRefs[0].CanonicalID {
		t.Fatalf("v1 rows no longer win: %+v", got.Refs)
	}

	empty := f.commit(t, "rev-v1-empty", "Text.", entities, refs)
	f.setMarker(t, empty.RevisionID, map[string]any{"form": "projected", "version": 1, "run_id": ""})
	if got, err := f.s.ListTextureSourceRefsForRevisionByScope(ctx, st.OwnerID, st.ComputerID, st.InitialDocument.DocID, empty.RevisionID); err == nil {
		t.Fatalf("v1 without a run id read as %+v", got)
	}
}

func TestBadMarkersFailClosed(t *testing.T) {
	ctx := context.Background()
	cases := map[string]struct {
		marker   any
		nullBody bool
	}{
		"version 0":           {marker: map[string]any{"form": "projected", "version": 0, "run_id": "run"}},
		"version 3":           {marker: map[string]any{"form": "projected", "version": 3, "run_id": "run"}},
		"wrong form v2":       {marker: map[string]any{"form": "inherited", "version": 2, "run_id": "run"}},
		"not an object":       {marker: "projected"},
		"run id not a string": {marker: map[string]any{"form": "projected", "version": 2, "run_id": 5}},
		"run id null":         {marker: map[string]any{"form": "projected", "version": 2, "run_id": nil}},
		"v2 unprojectable":    {marker: v2Marker(""), nullBody: true},
		"null":                {marker: nil},
		"v1 without run id":   {marker: map[string]any{"form": "projected", "version": 1, "run_id": ""}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newProjectedFixture(t)
			st, doc := f.start, f.start.InitialDocument.DocID
			rev := f.commit(t, "rev-bad", "Text.", v2Entities()[:1], []string{"src-a"})
			f.setMarker(t, rev.RevisionID, tc.marker)
			if tc.nullBody {
				rev.BodyDoc = json.RawMessage("null")
				f.rewriteRevisionBody(t, rev)
			}
			// Leftover rows are no fallback for any bad marker.
			f.putRows(t, rev, rowsFor(t, rev, v2Entities()[:1], []string{"src-a"}, ""))
			if r, e := sourceRowCount(t, f.s, st.OwnerID, st.ComputerID); r != 1 || e != 1 {
				t.Fatalf("setup: %d ref rows and %d entity rows, want 1 and 1", r, e)
			}
			if got, err := f.s.ListTextureSourceRefsForRevisionByScope(ctx, st.OwnerID, st.ComputerID, doc, rev.RevisionID); err == nil {
				t.Fatalf("refs read as %+v with no error", got)
			}
			if got, err := f.s.ListTextureSourceEntitiesForRevisionByScope(ctx, st.OwnerID, st.ComputerID, doc, rev.RevisionID); err == nil {
				t.Fatalf("entities read as %+v with no error", got)
			}
			ref := rowsFor(t, types.Revision{RevisionID: rev.RevisionID, DocID: rev.DocID, OwnerID: rev.OwnerID, ComputerID: rev.ComputerID},
				v2Entities()[:1], []string{"src-a"}, "nobody").SourceRefs
			if got, _, err := f.s.ListTextureSourceEntitiesForRefsByScope(ctx, st.OwnerID, st.ComputerID, doc, rev.RevisionID, ref); err == nil {
				t.Fatalf("entities by refs read as %+v with no error", got)
			}
			batch, err := f.s.ListTextureSourceGraphForRevisionsByScope(ctx, st.OwnerID, st.ComputerID, doc, []string{rev.RevisionID})
			var bad *TextureSourceSetError
			if !errors.As(err, &bad) || bad.Revisions[rev.RevisionID] == nil {
				t.Fatalf("batch error = %v, want a per-revision source set error", err)
			}
			if got, present := batch[rev.RevisionID]; present {
				t.Fatalf("unreadable revision answered as %+v", got)
			}
		})
	}
}

func TestUnmarkedRevisionsReadRowsOrNothing(t *testing.T) {
	f := newProjectedFixture(t)
	entities, refs := v2Entities()[:1], []string{"src-a"}
	rev := f.commit(t, "rev-unmarked", "Text.", entities, refs)
	f.setMarkerAbsent(t, rev.RevisionID)
	requireSizes(t, "unmarked, no rows", f.answers(t, rev.RevisionID), 0, 0)
	rows := rowsFor(t, rev, entities, refs, "")
	want := f.oracle(t, rev, rows)
	f.putRows(t, rev, rows)
	requireEveryReader(t, f.everyReader(t, rev.RevisionID), want)
}

func (f *projectedFixture) setMarkerAbsent(t *testing.T, revisionID string) {
	t.Helper()
	ctx := context.Background()
	obj, err := f.s.lifecycleGetObject(objectgraph.WithCustodianReader(ctx, ogKindTexRev), ogKindTexRev, f.start.OwnerID, f.start.ComputerID, revisionID)
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(obj.Metadata, &meta); err != nil {
		t.Fatal(err)
	}
	delete(meta, textureSourceSetMarkerKey)
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.DB().ExecContext(ctx, `UPDATE og_objects SET metadata = ? WHERE canonical_id = ?`, string(raw), obj.CanonicalID); err != nil {
		t.Fatal(err)
	}
}

func TestRevisionRewritePreservesSourceSetMarker(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	const owner = "owner-preserve"
	now := time.Now().UTC()
	doc := types.Document{DocID: "doc-preserve", OwnerID: owner, Title: "Preserve", CreatedAt: now, UpdatedAt: now}
	if err := s.CreateDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	for name, marker := range map[string]map[string]any{
		"v1": textureSourceSetMarker("run-1"), "v2": v2Marker(""), "none": nil,
	} {
		t.Run(name, func(t *testing.T) {
			rev := types.Revision{RevisionID: "rev-preserve-" + name, DocID: doc.DocID, OwnerID: owner,
				AuthorKind: types.AuthorUser, AuthorLabel: "user", Content: "Text.", CreatedAt: now,
				BodyDoc: json.RawMessage(`{"text":"one"}`)}
			if err := s.CreateTextureRevisionOG(ctx, rev); err != nil {
				t.Fatal(err)
			}
			stored := func() map[string]json.RawMessage {
				obj, err := s.ogGetByIdentityKey(ctx, ogKindTexRev, owner, "", rev.RevisionID)
				if err != nil {
					t.Fatal(err)
				}
				var meta map[string]json.RawMessage
				if err := json.Unmarshal(obj.Metadata, &meta); err != nil {
					t.Fatal(err)
				}
				return meta
			}
			setMarker := func() {
				stampOwnerLevelMarker(t, s, owner, rev.RevisionID, marker)
			}
			if marker != nil {
				setMarker()
			}
			check := func(step string) {
				got, present := stored()[textureSourceSetMarkerKey]
				if marker == nil {
					if present {
						t.Fatalf("%s invented a marker: %s", step, got)
					}
					return
				}
				var gotMarker, wantMarker any
				raw, _ := json.Marshal(marker)
				if err := json.Unmarshal(raw, &wantMarker); err != nil {
					t.Fatal(err)
				}
				if !present || json.Unmarshal(got, &gotMarker) != nil {
					t.Fatalf("%s stripped the marker", step)
				}
				requireSameJSON(t, step, gotMarker, wantMarker)
			}
			check("setup")
			if err := s.PatchRevisionMetadata(ctx, owner, rev.RevisionID, map[string]any{"publication": "p-1"}); err != nil {
				t.Fatal(err)
			}
			check("PatchRevisionMetadata")
			patched, err := s.GetRevision(ctx, rev.RevisionID, owner)
			if err != nil {
				t.Fatal(err)
			}
			var body map[string]any
			if err := json.Unmarshal(patched.Metadata, &body); err != nil || body["publication"] != "p-1" {
				t.Fatalf("patch lost: %s %v", patched.Metadata, err)
			}
			if err := s.CreateTextureRevisionOG(ctx, patched); err != nil {
				t.Fatal(err)
			}
			check("CreateTextureRevisionOG")

			// Another projection input: the old marker says nothing about it.
			for step, change := range map[string]func(*types.Revision){
				"changed body_doc":        func(r *types.Revision) { r.BodyDoc = json.RawMessage(`{"text":"two"}`) },
				"changed source_entities": func(r *types.Revision) { r.SourceEntities = json.RawMessage(`[]`) },
			} {
				if marker != nil {
					setMarker()
				}
				changed := patched
				change(&changed)
				if err := s.CreateTextureRevisionOG(ctx, changed); err != nil {
					t.Fatal(err)
				}
				if got, present := stored()[textureSourceSetMarkerKey]; present {
					t.Fatalf("%s kept the stale marker %s", step, got)
				}
				if err := s.CreateTextureRevisionOG(ctx, patched); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// stampOwnerLevelMarker stamps a source_set marker on an owner-level revision
// object by a conditional write, so that a tape-bound store records it.
func stampOwnerLevelMarker(t *testing.T, s *Store, ownerID, revisionID string, marker map[string]any) {
	t.Helper()
	ctx := context.Background()
	obj, err := s.ogGetByIdentityKey(ctx, ogKindTexRev, ownerID, "", revisionID)
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(obj.Metadata, &meta); err != nil {
		t.Fatal(err)
	}
	meta[textureSourceSetMarkerKey] = marker
	updated := obj
	if updated.Metadata, err = objectgraph.NormalizeMetadata(meta); err != nil {
		t.Fatal(err)
	}
	updated.ContentHash = objectgraph.ContentHash(updated.ObjectKind, updated.Body, updated.Metadata)
	if err := s.ogStore.PutBatchConditional(objectgraph.WithWriter(ctx, objectgraph.WriterTexture),
		[]objectgraph.ObjectCondition{{CanonicalID: obj.CanonicalID, Exists: true, ExpectedContentHash: obj.ContentHash}},
		objectgraph.Batch{Objects: []objectgraph.Object{updated}}); err != nil {
		t.Fatal(err)
	}
}

func TestRevisionRewritePreservedMarkerReplays(t *testing.T) {
	ctx := context.Background()
	h := newWebCaptureReplayHarness(t, "computer-lifecycle")
	s := h.live
	const owner = "owner-preserve-replay"
	now := time.Date(2026, 8, 16, 18, 0, 0, 0, time.UTC)
	doc := types.Document{DocID: "document-preserve-replay", OwnerID: owner, Title: "Preserve", CreatedAt: now, UpdatedAt: now}
	if err := s.CreateDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	rev := types.Revision{RevisionID: "revision-preserve-replay", DocID: doc.DocID, OwnerID: owner,
		AuthorKind: types.AuthorUser, AuthorLabel: "user", Content: "Text.", CreatedAt: now,
		BodyDoc: json.RawMessage(`{"text":"one"}`)}
	if err := s.CreateTextureRevisionOG(ctx, rev); err != nil {
		t.Fatal(err)
	}
	stampOwnerLevelMarker(t, s, owner, rev.RevisionID, v2Marker(""))
	if err := s.PatchRevisionMetadata(ctx, owner, rev.RevisionID, map[string]any{"publication": "p-1"}); err != nil {
		t.Fatal(err)
	}
	live, err := s.ogGetByIdentityKey(ctx, ogKindTexRev, owner, "", rev.RevisionID)
	if err != nil {
		t.Fatal(err)
	}

	replay := openProjectStore(t)
	if err := h.appender.ReconstructInto(ctx, replay); err != nil {
		t.Fatalf("replay the tape into a fresh store: %v", err)
	}
	got, err := replay.ogGetByIdentityKey(ctx, ogKindTexRev, owner, "", rev.RevisionID)
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]json.RawMessage
	if err := json.Unmarshal(got.Metadata, &meta); err != nil || meta[textureSourceSetMarkerKey] == nil {
		t.Fatalf("replayed metadata lost the marker: %s %v", got.Metadata, err)
	}
	requireSameJSON(t, "replayed metadata", got.Metadata, live.Metadata)
	requireSameJSON(t, "replayed body", got.Body, live.Body)
	if got.ContentHash != live.ContentHash {
		t.Fatalf("replayed content hash %s, live %s", got.ContentHash, live.ContentHash)
	}
	liveWitness, replayWitness := textureReplayWitness(t, s), textureReplayWitness(t, replay)
	if liveWitness.ContentRoot != replayWitness.ContentRoot {
		t.Fatalf("store witness differs: live %s replay %s", liveWitness.ContentRoot, replayWitness.ContentRoot)
	}
}
