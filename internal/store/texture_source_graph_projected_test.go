package store

// K7 station W2, commit 1 (the readers). A revision whose object carries the
// source_set marker has no source rows and its set is derived from the
// revision. No writer writes the marker yet; these tests make one by taking a
// revision the old writer wrote WITH rows, recording what every reader
// answers from those rows (the independent oracle: the real writer's rows,
// read through the real readers), then deleting the rows and marking the
// revision. Failure list, each with what makes its test fail:
//
//  1. a reader finds nothing or another set for a marked revision (fails if a
//     reader is not taught the marker): TestMarkedRevisionsReadTheSetTheirRowsHeld;
//  2. order, created_at, ids differ from the rows (fails if the projection
//     differs from the old writer's records in any field): same test, whose
//     oracle is the rows read back, and whose sets are asserted non-empty;
//  3. a removed source still shown, a revert showing the older ids, a first and
//     a sourceless revision: TestMarkedRevisionsFollowChangedRemovedAndRevertedSources,
//     TestFirstAndSourcelessRevisionsHaveEmptySets;
//  4. old rows beside marked revisions in one batch:
//     TestOldFormRowsAndMarkedRevisionsReadSideBySide;
//  5. a malformed or unknown marker, a missing run id, a null body with
//     entities, an unreadable revision read as an empty set (fails if any is
//     answered empty or accepted): TestMarkerErrorsAreNotEmptySets;
//  6. another document's revision answered for this document:
//     TestMarkedRevisionOfAnotherDocumentHasNoSetHere;
//  7. a missing revision is an empty set, not an error: TestMissingRevisionHasNoSet;
//  8. one marked revision with a bad marker hiding every other revision's
//     set in a batch read: TestOneBadMarkerDoesNotHideTheOtherRevisions;
//  9. a legacy revision object whose metadata is not an object with the
//     marker read as an error: TestLegacyRevisionMetadataReadsAsUnmarked;
// 10. version 1 silently re-ided or reshaped, and the derived path differing
//     from the rows path: TestProjectedSourceSetVersion1IsFrozenAsLiteralRecords
//     (literal expected records, compared with both paths);
// 11. a revision a replay could change marked and derived (fails if the safety
//     test is dropped or weakened): TestWriterMarksOnlyReplaySafeRevisions,
//     TestReplaySafetyOfEveryInput;
// 12. a marker the writer emits that its readers refuse:
//     TestEveryMarkerTheWriterEmitsIsReadable.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

type projectedFixture struct {
	s      *Store
	start  types.StartLifecycleRequest
	caller types.RunRecord
	n      int
}

func newProjectedFixture(t *testing.T) *projectedFixture {
	s, start, caller, _ := setupLifecycleTextureTargetFixture(t)
	return &projectedFixture{s: s, start: start, caller: caller}
}

func projectedEntity(id, uri string) texturedoc.SourceEntity {
	return texturedoc.SourceEntity{
		SourceEntityID: id, Target: texturedoc.SourceTarget{Kind: "web_url", URI: uri},
		Selectors:  []texturedoc.SourceSelector{{Kind: "text_quote", Data: map[string]any{"exact": id}}},
		Display:    texturedoc.SourceDisplay{Mode: "numbered_ref", Title: "Title " + id},
		Evidence:   texturedoc.SourceEvidence{State: "confirms", OpenSurface: "source"},
		Provenance: texturedoc.SourceEntityProvenance{CreatedBy: "agent-" + id}, ReaderSnapshot: map[string]any{"text": "snapshot " + id},
	}
}

func projectedBody(text string, refs []string) texturedoc.StructuredTextureDoc {
	content := []texturedoc.Node{{Type: "text", Text: text}}
	for i, id := range refs {
		content = append(content, texturedoc.Node{Type: "source_ref", Attrs: map[string]any{"id": fmt.Sprintf("ref-%d", i), "source_entity_id": id}})
	}
	return texturedoc.StructuredTextureDoc{Schema: texturedoc.SchemaV1, Doc: texturedoc.Node{Type: "doc", Attrs: map[string]any{"id": "doc-root"},
		Content: []texturedoc.Node{{Type: "paragraph", Attrs: map[string]any{"id": "p-one"}, Content: content}}}}
}

func (f *projectedFixture) commit(t *testing.T, revisionID, text string, entities []texturedoc.SourceEntity, refs []string) types.Revision {
	t.Helper()
	rev, _ := f.commitGraph(t, revisionID, text, entities, refs)
	return rev
}

// commitGraph commits one turn revision through the writer (which writes the
// marker and no rows) and returns it with the write set the caller supplied.
func (f *projectedFixture) commitGraph(t *testing.T, revisionID, text string, entities []texturedoc.SourceEntity, refs []string) (types.Revision, TextureSourceGraphWriteSet) {
	t.Helper()
	f.n++
	req := textureTurnBaseRequest(t, f.s, f.start, f.caller, types.TextureTurnRevision)
	req.CommandID, req.Reason = fmt.Sprintf("texture-turn-projected-%d", f.n), "source set"
	doc := projectedBody(text, refs)
	req.Revision = types.Revision{RevisionID: revisionID, ParentRevisionID: req.ExpectedHeadRevisionID,
		AuthorKind: types.AuthorAppAgent, AuthorLabel: "appagent", BodyDoc: mustJSONRaw(t, doc), SourceEntities: mustJSONRaw(t, entities)}
	preview := req.Revision
	preview.OwnerID, preview.ComputerID, preview.TrajectoryID, preview.DocID = f.start.OwnerID, f.start.ComputerID, f.start.TrajectoryID, f.start.InitialDocument.DocID
	preview, _, _, err := prepareTextureRevisionV2(preview)
	if err != nil {
		t.Fatal(err)
	}
	byLegacy := map[string]TextureSourceEntityGraphRecord{}
	var graph TextureSourceGraphWriteSet
	for _, entity := range entities {
		rec, err := textureTurnExpectedSourceEntity(preview, entity, f.caller.RunID)
		if err != nil {
			t.Fatal(err)
		}
		byLegacy[entity.SourceEntityID] = rec
		graph.SourceEntities = append(graph.SourceEntities, rec)
	}
	graph.SourceRefs, err = textureTurnExpectedSourceRefs(preview, doc, byLegacy, f.caller.RunID)
	if err != nil {
		t.Fatal(err)
	}
	setTextureTurnDigest(t, &req, graph)
	result, err := f.s.ApplyTextureTurnWithSourceGraph(context.Background(), req, graph)
	if err != nil {
		t.Fatalf("apply turn %s: %v", revisionID, err)
	}
	return *result.Revision, graph
}

// oracle is what the readers answered when the old writer wrote the rows: the
// real lifecycleSourceGraphBatch (still the writer of the owner-editor and
// update paths) writes the revision's rows into a second store, and the real
// readers read them back. Independent of the projection.
func (f *projectedFixture) oracle(t *testing.T, rev types.Revision, graph TextureSourceGraphWriteSet) sourceSetAnswers {
	t.Helper()
	ctx := context.Background()
	b := openTestStore(t)
	objects, conditions, err := b.lifecycleSourceGraphBatch(ctx, rev, graph, rev.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ogStore.PutBatchConditional(ctx, conditions, objectgraph.Batch{Objects: objects}); err != nil {
		t.Fatal(err)
	}
	return answersOn(t, b, f.start, rev.RevisionID)
}

type sourceSetAnswers struct {
	Refs     []TextureSourceRefGraphRecord
	Pinned   []TextureSourceEntityGraphRecord
	BatchSet TextureSourceGraphWriteSet
}

func (f *projectedFixture) answers(t *testing.T, revisionID string) sourceSetAnswers {
	t.Helper()
	return answersOn(t, f.s, f.start, revisionID)
}

func answersOn(t *testing.T, s *Store, st types.StartLifecycleRequest, revisionID string) sourceSetAnswers {
	t.Helper()
	ctx := context.Background()
	doc := st.InitialDocument.DocID
	refs, err := s.ListTextureSourceRefsForRevisionByScope(ctx, st.OwnerID, st.ComputerID, doc, revisionID)
	if err != nil {
		t.Fatalf("refs of %s: %v", revisionID, err)
	}
	pinned, err := s.ListTextureSourceEntitiesForRevisionByScope(ctx, st.OwnerID, st.ComputerID, doc, revisionID)
	if err != nil {
		t.Fatalf("entities of %s: %v", revisionID, err)
	}
	batch, err := s.ListTextureSourceGraphForRevisionsByScope(ctx, st.OwnerID, st.ComputerID, doc, []string{revisionID})
	if err != nil {
		t.Fatalf("batch of %s: %v", revisionID, err)
	}
	return sourceSetAnswers{Refs: refs, Pinned: pinned, BatchSet: batch[revisionID]}
}

// markProjected deletes every source row of the scope and marks the given
// revisions: what the writer of commit 2 leaves behind.
func (f *projectedFixture) markProjected(t *testing.T, revisionIDs ...string) {
	t.Helper()
	ctx := context.Background()
	st := f.start
	for _, kind := range []objectgraph.ObjectKind{TextureSourceRefObjectKind, TextureSourceEntityObjectKind} {
		objs, err := f.s.ogStore.ListObjects(ctx, objectgraph.ListFilter{Kind: kind, OwnerID: st.OwnerID, ComputerID: st.ComputerID, Limit: 100000})
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range objs {
			if err := f.s.ogDelete(ctx, o.CanonicalID); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, id := range revisionIDs {
		f.setMarker(t, id, textureSourceSetMarker(f.caller.RunID))
	}
}

func (f *projectedFixture) setMarker(t *testing.T, revisionID string, marker any) {
	t.Helper()
	ctx := context.Background()
	st := f.start
	obj, err := f.s.lifecycleGetObject(objectgraph.WithCustodianReader(ctx, ogKindTexRev), ogKindTexRev, st.OwnerID, st.ComputerID, revisionID)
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
	if err := f.s.ogStore.PutBatchConditional(objectgraph.WithWriter(ctx, objectgraph.WriterTexture),
		[]objectgraph.ObjectCondition{{CanonicalID: obj.CanonicalID, Exists: true, ExpectedContentHash: obj.ContentHash}},
		objectgraph.Batch{Objects: []objectgraph.Object{updated}}); err != nil {
		t.Fatal(err)
	}
}

func requireSameJSON(t *testing.T, label string, got, want any) {
	t.Helper()
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Fatalf("%s differs:\n got %s\nwant %s", label, g, w)
	}
}

func requireSizes(t *testing.T, label string, a sourceSetAnswers, refs, entities int) {
	t.Helper()
	if len(a.Refs) != refs || len(a.BatchSet.SourceRefs) != refs || len(a.Pinned) != entities || len(a.BatchSet.SourceEntities) != entities {
		t.Fatalf("%s: refs=%d/%d entities=%d/%d, want %d refs and %d entities", label,
			len(a.Refs), len(a.BatchSet.SourceRefs), len(a.Pinned), len(a.BatchSet.SourceEntities), refs, entities)
	}
}

func TestTurnRevisionWritesNoSourceRows(t *testing.T) {
	f := newProjectedFixture(t)
	a, b := projectedEntity("src-a", "https://example.com/a"), projectedEntity("src-b", "https://example.com/b")
	f.commit(t, "rev-n1", "One.", []texturedoc.SourceEntity{a, b}, []string{"src-b", "src-a", "src-b"})
	refs, entities := sourceRowCount(t, f.s, f.start.OwnerID, f.start.ComputerID)
	// Measured on the writer before this change (the same revision, 2 entities
	// and 3 refs): 3 refs and 2 entities, 5 rows.
	t.Logf("source rows written by one revision of 2 entities and 3 refs: refs=%d entities=%d (5 before the change)", refs, entities)
	if refs != 0 || entities != 0 {
		t.Fatalf("a turn revision wrote %d source-ref and %d source-entity rows; want 0 and 0", refs, entities)
	}
}

func TestMarkedRevisionsReadTheSetTheirRowsHeld(t *testing.T) {
	f := newProjectedFixture(t)
	a, b := projectedEntity("src-a", "https://example.com/a"), projectedEntity("src-b", "https://example.com/b")
	r1, g1 := f.commitGraph(t, "rev-p1", "One.", []texturedoc.SourceEntity{a, b}, []string{"src-b", "src-a", "src-b"})
	want := f.oracle(t, r1, g1)
	requireSizes(t, "oracle rows", want, 3, 2)
	got := f.answers(t, r1.RevisionID)
	requireSizes(t, "derived", got, 3, 2)
	requireSameJSON(t, "refs", got.Refs, want.Refs)
	requireSameJSON(t, "pinned entities", got.Pinned, want.Pinned)
	requireSameJSON(t, "batch refs", got.BatchSet.SourceRefs, want.BatchSet.SourceRefs)
	requireSameJSON(t, "batch entities", got.BatchSet.SourceEntities, want.BatchSet.SourceEntities)
	// created_at is the transaction time the old writer used (the revision's).
	for _, ref := range got.Refs {
		if !ref.CreatedAt.Equal(r1.CreatedAt) {
			t.Fatalf("derived created_at %v, revision created_at %v", ref.CreatedAt, r1.CreatedAt)
		}
	}
}

func TestMarkedRevisionsFollowChangedRemovedAndRevertedSources(t *testing.T) {
	f := newProjectedFixture(t)
	a, b, c := projectedEntity("src-a", "https://example.com/a"), projectedEntity("src-b", "https://example.com/b"), projectedEntity("src-c", "https://example.com/c")
	ids := []string{"rev-q1", "rev-q2", "rev-q3", "rev-q4"}
	want := map[string]sourceSetAnswers{}
	for i, x := range []struct {
		text     string
		entities []texturedoc.SourceEntity
		refs     []string
	}{
		{"One.", []texturedoc.SourceEntity{a, b}, []string{"src-a", "src-b"}},
		{"Two, same sources.", []texturedoc.SourceEntity{a, b}, []string{"src-a", "src-b"}},
		{"Three, b removed, c added.", []texturedoc.SourceEntity{a, c}, []string{"src-a", "src-c"}},
		{"One.", []texturedoc.SourceEntity{a, b}, []string{"src-a", "src-b"}},
	} {
		rev, graph := f.commitGraph(t, ids[i], x.text, x.entities, x.refs)
		want[ids[i]] = f.oracle(t, rev, graph)
		requireSizes(t, ids[i]+" oracle", want[ids[i]], 2, 2)
	}
	if refs, entities := sourceRowCount(t, f.s, f.start.OwnerID, f.start.ComputerID); refs != 0 || entities != 0 {
		t.Fatalf("four revisions left %d source-ref and %d source-entity rows", refs, entities)
	}
	for _, id := range ids {
		got := f.answers(t, id)
		requireSizes(t, id+" derived", got, 2, 2)
		requireSameJSON(t, id, got, want[id])
		for _, ref := range got.Refs {
			if ref.TextureRevisionID != id {
				t.Fatalf("%s shows %s's ref", id, ref.TextureRevisionID)
			}
			if id == ids[2] && ref.LegacySourceEntityID == "src-b" {
				t.Fatalf("revision 3 shows the removed source b")
			}
		}
	}
	if want[ids[0]].Refs[0].CanonicalID == want[ids[3]].Refs[0].CanonicalID {
		t.Fatal("setup: a revert shares ids with the revision it reverts to")
	}
	// One batch call over all four.
	st := f.start
	batch, err := f.s.ListTextureSourceGraphForRevisionsByScope(context.Background(), st.OwnerID, st.ComputerID, st.InitialDocument.DocID, ids)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		requireSameJSON(t, "batch "+id, batch[id], want[id].BatchSet)
	}
}

func TestFirstAndSourcelessRevisionsHaveEmptySets(t *testing.T) {
	f := newProjectedFixture(t)
	first := f.start.InitialRevision.RevisionID
	if a := f.answers(t, first); len(a.Refs) != 0 || len(a.Pinned) != 0 || len(a.BatchSet.SourceRefs) != 0 {
		t.Fatalf("first revision has a set: %+v", a)
	}
	r, g := f.commitGraph(t, "rev-none", "No sources.", nil, nil)
	requireSameJSON(t, "sourceless", f.answers(t, r.RevisionID), f.oracle(t, r, g))
}

func TestOldFormRowsAndMarkedRevisionsReadSideBySide(t *testing.T) {
	f := newProjectedFixture(t)
	ctx := context.Background()
	st := f.start
	a := projectedEntity("src-a", "https://example.com/a")
	old := writeRevisionSourceGraph(t, f.s, st.OwnerID, st.ComputerID, st.InitialDocument.DocID, "rev-old", "https://example.com/old")
	r, g := f.commitGraph(t, "rev-new", "New.", []texturedoc.SourceEntity{a}, []string{"src-a"})
	want := f.oracle(t, r, g)
	batch, err := f.s.ListTextureSourceGraphForRevisionsByScope(ctx, st.OwnerID, st.ComputerID, st.InitialDocument.DocID, []string{"rev-old", "rev-new"})
	if err != nil {
		t.Fatal(err)
	}
	if len(batch["rev-old"].SourceRefs) != 1 || len(batch["rev-old"].SourceEntities) != 1 || batch["rev-old"].SourceEntities[0].CanonicalID != old.CanonicalID {
		t.Fatalf("old-form revision read %+v", batch["rev-old"])
	}
	requireSameJSON(t, "marked beside old", batch["rev-new"], want.BatchSet)
	requireSameJSON(t, "marked single", f.answers(t, "rev-new"), want)
}

func TestMarkerErrorsAreNotEmptySets(t *testing.T) {
	ctx := context.Background()
	a := projectedEntity("src-a", "https://example.com/a")
	cases := map[string]struct {
		marker any
		mutate func(t *testing.T, f *projectedFixture, rev types.Revision)
	}{
		"unknown version":   {marker: map[string]any{"form": "projected", "version": 3, "run_id": "run"}},
		"unknown form":      {marker: map[string]any{"form": "inherited", "version": 1, "run_id": "run"}},
		"marker not object": {marker: "projected"},
		"no run id":         {marker: map[string]any{"form": "projected", "version": 1}},
		"null body with entities": {marker: map[string]any{"form": "projected", "version": 1, "run_id": "run"},
			mutate: func(t *testing.T, f *projectedFixture, rev types.Revision) {
				rev.BodyDoc = json.RawMessage("null")
				f.rewriteRevisionBody(t, rev)
			}},
		"unreadable body": {marker: map[string]any{"form": "projected", "version": 1, "run_id": "run"},
			mutate: func(t *testing.T, f *projectedFixture, rev types.Revision) {
				rev.BodyDoc = json.RawMessage(`"not a doc"`)
				f.rewriteRevisionBody(t, rev)
			}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newProjectedFixture(t)
			rev := f.commit(t, "rev-bad", "Bad.", []texturedoc.SourceEntity{a}, []string{"src-a"})
			f.markProjected(t, rev.RevisionID)
			f.setMarker(t, rev.RevisionID, tc.marker)
			if tc.mutate != nil {
				tc.mutate(t, f, rev)
			}
			st := f.start
			doc := st.InitialDocument.DocID
			if refs, err := f.s.ListTextureSourceRefsForRevisionByScope(ctx, st.OwnerID, st.ComputerID, doc, rev.RevisionID); err == nil {
				t.Fatalf("refs read as %+v with no error", refs)
			}
			if ents, err := f.s.ListTextureSourceEntitiesForRevisionByScope(ctx, st.OwnerID, st.ComputerID, doc, rev.RevisionID); err == nil {
				t.Fatalf("entities read as %+v with no error", ents)
			}
			set, err := f.s.ListTextureSourceGraphForRevisionsByScope(ctx, st.OwnerID, st.ComputerID, doc, []string{rev.RevisionID})
			var bad *TextureSourceSetError
			if !errors.As(err, &bad) || bad.Revisions[rev.RevisionID] == nil {
				t.Fatalf("batch read as %+v with error %v, want a per-revision source set error", set, err)
			}
		})
	}
}

// rewriteRevisionBody replaces the stored revision object's body (and keeps
// its marker), as a corrupted or hand-made revision.
func (f *projectedFixture) rewriteRevisionBody(t *testing.T, rev types.Revision) {
	t.Helper()
	ctx := context.Background()
	st := f.start
	obj, err := f.s.lifecycleGetObject(objectgraph.WithCustodianReader(ctx, ogKindTexRev), ogKindTexRev, st.OwnerID, st.ComputerID, rev.RevisionID)
	if err != nil {
		t.Fatal(err)
	}
	updated := obj
	if updated.Body, err = json.Marshal(rev); err != nil {
		t.Fatal(err)
	}
	updated.ContentHash = objectgraph.ContentHash(updated.ObjectKind, updated.Body, updated.Metadata)
	if err := f.s.ogStore.PutBatchConditional(objectgraph.WithWriter(ctx, objectgraph.WriterTexture),
		[]objectgraph.ObjectCondition{{CanonicalID: obj.CanonicalID, Exists: true, ExpectedContentHash: obj.ContentHash}},
		objectgraph.Batch{Objects: []objectgraph.Object{updated}}); err != nil {
		t.Fatal(err)
	}
}

func TestMarkedRevisionOfAnotherDocumentHasNoSetHere(t *testing.T) {
	f := newProjectedFixture(t)
	a := projectedEntity("src-a", "https://example.com/a")
	r := f.commit(t, "rev-doc", "Doc.", []texturedoc.SourceEntity{a}, []string{"src-a"})
	f.markProjected(t, r.RevisionID)
	st := f.start
	ctx := context.Background()
	refs, err := f.s.ListTextureSourceRefsForRevisionByScope(ctx, st.OwnerID, st.ComputerID, "doc-other", r.RevisionID)
	if err != nil || len(refs) != 0 {
		t.Fatalf("another document read %+v, %v", refs, err)
	}
	batch, err := f.s.ListTextureSourceGraphForRevisionsByScope(ctx, st.OwnerID, st.ComputerID, "doc-other", []string{r.RevisionID})
	if err != nil || len(batch[r.RevisionID].SourceRefs) != 0 || len(batch[r.RevisionID].SourceEntities) != 0 {
		t.Fatalf("another document batch read %+v, %v", batch, err)
	}
}

func TestMissingRevisionHasNoSet(t *testing.T) {
	f := newProjectedFixture(t)
	st := f.start
	ctx := context.Background()
	refs, err := f.s.ListTextureSourceRefsForRevisionByScope(ctx, st.OwnerID, st.ComputerID, st.InitialDocument.DocID, "rev-never-written")
	if err != nil || len(refs) != 0 {
		t.Fatalf("missing revision read %+v, %v", refs, err)
	}
	ents, err := f.s.ListTextureSourceEntitiesForRevisionByScope(ctx, st.OwnerID, st.ComputerID, st.InitialDocument.DocID, "rev-never-written")
	if err != nil || len(ents) != 0 {
		t.Fatalf("missing revision entities %+v, %v", ents, err)
	}
}

func sourceRowCount(t *testing.T, s *Store, owner, computer string) (refs, entities int) {
	t.Helper()
	for kind, dst := range map[objectgraph.ObjectKind]*int{TextureSourceRefObjectKind: &refs, TextureSourceEntityObjectKind: &entities} {
		objs, err := s.ogStore.ListObjects(context.Background(), objectgraph.ListFilter{Kind: kind, OwnerID: owner, ComputerID: computer, Limit: 100000})
		if err != nil {
			t.Fatal(err)
		}
		*dst = len(objs)
	}
	return refs, entities
}

func TestOneBadMarkerDoesNotHideTheOtherRevisions(t *testing.T) {
	f := newProjectedFixture(t)
	st := f.start
	a := projectedEntity("src-a", "https://example.com/a")
	r1, g1 := f.commitGraph(t, "rev-b1", "One.", []texturedoc.SourceEntity{a}, []string{"src-a"})
	r2 := f.commit(t, "rev-b2", "Two.", []texturedoc.SourceEntity{a}, []string{"src-a"})
	r3, g3 := f.commitGraph(t, "rev-b3", "Three.", []texturedoc.SourceEntity{a}, []string{"src-a"})
	want := map[string]sourceSetAnswers{r1.RevisionID: f.oracle(t, r1, g1), r3.RevisionID: f.oracle(t, r3, g3)}
	f.setMarker(t, r2.RevisionID, map[string]any{"form": "projected", "version": 3, "run_id": "run"})
	batch, err := f.s.ListTextureSourceGraphForRevisionsByScope(context.Background(), st.OwnerID, st.ComputerID, st.InitialDocument.DocID,
		[]string{r1.RevisionID, r2.RevisionID, r3.RevisionID})
	var bad *TextureSourceSetError
	if !errors.As(err, &bad) || len(bad.Revisions) != 1 || bad.Revisions[r2.RevisionID] == nil {
		t.Fatalf("error = %v, want one per-revision error naming %s", err, r2.RevisionID)
	}
	if got, present := batch[r2.RevisionID]; present {
		t.Fatalf("the unreadable revision is in the result as %+v; it must be absent, not an empty set", got)
	}
	for id, w := range want {
		requireSameJSON(t, "good revision "+id, batch[id], w.BatchSet)
		if len(batch[id].SourceRefs) != 1 {
			t.Fatalf("good revision %s lost its set", id)
		}
	}
}

// og_objects.metadata is a JSON column (SQLite refuses text that is not JSON), so
// the legacy shapes that can exist are the JSON ones below; the reader also
// treats empty or non-JSON metadata as unmarked.
func TestLegacyRevisionMetadataReadsAsUnmarked(t *testing.T) {
	f := newProjectedFixture(t)
	st := f.start
	ctx := context.Background()
	for name, metadata := range map[string]string{"null": "null", "array": "[]", "object without a marker": "{}"} {
		t.Run(name, func(t *testing.T) {
			obj, err := f.s.lifecycleGetObject(objectgraph.WithCustodianReader(ctx, ogKindTexRev), ogKindTexRev, st.OwnerID, st.ComputerID, st.InitialRevision.RevisionID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.s.DB().ExecContext(ctx, `UPDATE og_objects SET metadata = ? WHERE canonical_id = ?`, metadata, obj.CanonicalID); err != nil {
				t.Fatal(err)
			}
			refs, err := f.s.ListTextureSourceRefsForRevisionByScope(ctx, st.OwnerID, st.ComputerID, st.InitialDocument.DocID, st.InitialRevision.RevisionID)
			if err != nil || len(refs) != 0 {
				t.Fatalf("legacy metadata %q read %+v, %v; want unmarked and empty", metadata, refs, err)
			}
			batch, err := f.s.ListTextureSourceGraphForRevisionsByScope(ctx, st.OwnerID, st.ComputerID, st.InitialDocument.DocID, []string{st.InitialRevision.RevisionID})
			if err != nil || len(batch[st.InitialRevision.RevisionID].SourceRefs) != 0 {
				t.Fatalf("legacy metadata %q batch %+v, %v", metadata, batch, err)
			}
		})
	}
}

// The expected records of one fixed input, written out. Both the real rows
// path (lifecycleSourceGraphBatch, then the real readers) and the derived
// path must return exactly these, so a change to a canonical id, a metadata
// field, created_at or the order moves a literal here and nowhere else.
func frozenRevision() types.Revision {
	entity := projectedEntity("src-a", "https://example.com/a")
	return types.Revision{RevisionID: "rev-frozen", DocID: "doc-frozen", OwnerID: "owner-frozen", ComputerID: "computer-frozen", ParentRevisionID: "rev-parent",
		BodyDoc:        mustJSONRawT(projectedBody("Frozen.", []string{"src-a", "src-a"})),
		SourceEntities: mustJSONRawT([]texturedoc.SourceEntity{entity}),
		CreatedAt:      time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)}
}

func mustJSONRawT(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return raw
}

func TestProjectedSourceSetVersion1IsFrozenAsLiteralRecords(t *testing.T) {
	rev := frozenRevision()
	ctx := context.Background()
	derived, err := textureTurnProjectSourceSet(rev, "run-frozen")
	if err != nil {
		t.Fatal(err)
	}
	// The rows path: the writer's function writes the rows of the same
	// revision into a second store and the readers read them back.
	b := openTestStore(t)
	byLegacy := map[string]TextureSourceEntityGraphRecord{}
	var graph TextureSourceGraphWriteSet
	for _, e := range []texturedoc.SourceEntity{projectedEntity("src-a", "https://example.com/a")} {
		rec, err := textureTurnExpectedSourceEntity(rev, e, "run-frozen")
		if err != nil {
			t.Fatal(err)
		}
		byLegacy[e.SourceEntityID] = rec
		graph.SourceEntities = append(graph.SourceEntities, rec)
	}
	var doc texturedoc.StructuredTextureDoc
	if err := json.Unmarshal(rev.BodyDoc, &doc); err != nil {
		t.Fatal(err)
	}
	if graph.SourceRefs, err = textureTurnExpectedSourceRefs(rev, doc, byLegacy, "run-frozen"); err != nil {
		t.Fatal(err)
	}
	objects, conditions, err := b.lifecycleSourceGraphBatch(ctx, rev, graph, rev.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ogStore.PutBatchConditional(ctx, conditions, objectgraph.Batch{Objects: objects}); err != nil {
		t.Fatal(err)
	}
	rows := sourceSetAnswers{}
	if rows.Refs, err = b.ListTextureSourceRefsForRevisionByScope(ctx, rev.OwnerID, rev.ComputerID, rev.DocID, rev.RevisionID); err != nil {
		t.Fatal(err)
	}
	if rows.Pinned, err = b.ListTextureSourceEntitiesForRevisionByScope(ctx, rev.OwnerID, rev.ComputerID, rev.DocID, rev.RevisionID); err != nil {
		t.Fatal(err)
	}
	got, _ := json.MarshalIndent(derived, "", " ")
	rowsJSON, _ := json.MarshalIndent(TextureSourceGraphWriteSet{SourceEntities: rows.Pinned, SourceRefs: rows.Refs}, "", " ")
	if string(got) != string(rowsJSON) {
		t.Fatalf("derived path differs from the rows path:\n derived %s\n rows %s", got, rowsJSON)
	}
	if string(got) != frozenVersion1Records {
		t.Fatalf("version 1 records changed:\n%s", got)
	}
}

const frozenVersion1Records = `{
 "SourceEntities": [
  {
   "canonical_id": "obj:choir.source_entity:b3duZXItZnJvemVu:key-21d02cc67d6dc3248b699019f228d06c4230dbcdf9106bfb40352b590ddc79dd",
   "owner_id": "owner-frozen",
   "computer_id": "computer-frozen",
   "version_id": "ver-dd4d237fe0254abecd6b92b9399a0117d811840313cdc1bfa4f1231da9334594",
   "content_hash": "sha256:dd4d237fe0254abecd6b92b9399a0117d811840313cdc1bfa4f1231da9334594",
   "body": "c25hcHNob3Qgc3JjLWE=",
   "metadata": {
    "computer_id": "computer-frozen",
    "created_run_id": "run-frozen",
    "display": {
     "display_mode": "numbered_ref",
     "title": "Title src-a"
    },
    "evidence": {
     "open_surface": "source",
     "state": "confirms"
    },
    "legacy_entity_id": "src-a",
    "provenance": {
     "created_by": "agent-src-a"
    },
    "schema_version": "choir.source_entity.v1",
    "selectors": [
     {
      "data": {
       "exact": "src-a"
      },
      "kind": "text_quote"
     }
    ],
    "source_kind": "web_url",
    "target": {
     "identity": "https://example.com/a",
     "kind": "web_url",
     "uri": "https://example.com/a"
    },
    "texture_doc_id": "doc-frozen",
    "texture_parent_revision": "rev-parent",
    "texture_revision_id": "rev-frozen"
   },
   "legacy_source_entity_id": "src-a",
   "created_at": "2026-12-08T12:00:00Z"
  }
 ],
 "SourceRefs": [
  {
   "canonical_id": "obj:choir.source_ref:b3duZXItZnJvemVu:key-e4caf9310bd559f3e0cde62b9e46dcf7cc2237ae8f649dfdc542a805769d05d3",
   "owner_id": "owner-frozen",
   "computer_id": "computer-frozen",
   "version_id": "ver-f50976066772c35fa7081e624c1558506cfac4553229647ce8d27bc407e7538d",
   "content_hash": "sha256:f50976066772c35fa7081e624c1558506cfac4553229647ce8d27bc407e7538d",
   "doc_id": "doc-frozen",
   "texture_revision_id": "rev-frozen",
   "body_node_id": "ref-1",
   "body_node_path_hash": "sha256:57dfd24e3e901bcbcbce586a301753d45689496cde4f1452b19c5807bb166543",
   "legacy_source_entity_id": "src-a",
   "source_entity_canonical_id": "obj:choir.source_entity:b3duZXItZnJvemVu:key-21d02cc67d6dc3248b699019f228d06c4230dbcdf9106bfb40352b590ddc79dd",
   "source_entity_version_id": "ver-dd4d237fe0254abecd6b92b9399a0117d811840313cdc1bfa4f1231da9334594",
   "display_mode": "numbered_ref",
   "citation_state": "cited",
   "metadata": {
    "body_node_id": "ref-1",
    "body_node_path_hash": "sha256:57dfd24e3e901bcbcbce586a301753d45689496cde4f1452b19c5807bb166543",
    "citation_state": "cited",
    "computer_id": "computer-frozen",
    "created_run_id": "run-frozen",
    "display_mode": "numbered_ref",
    "doc_id": "doc-frozen",
    "identity_key": "sha256:57dfd24e3e901bcbcbce586a301753d45689496cde4f1452b19c5807bb166543\u0000ref-1\u0000src-a",
    "legacy_source_entity_id": "src-a",
    "schema_version": "choir.source_ref.v1",
    "source_entity_canonical_id": "obj:choir.source_entity:b3duZXItZnJvemVu:key-21d02cc67d6dc3248b699019f228d06c4230dbcdf9106bfb40352b590ddc79dd",
    "source_entity_version_id": "ver-dd4d237fe0254abecd6b92b9399a0117d811840313cdc1bfa4f1231da9334594",
    "texture_parent_revision_id": "rev-parent",
    "texture_revision_id": "rev-frozen"
   },
   "created_at": "2026-12-08T12:00:00Z"
  },
  {
   "canonical_id": "obj:choir.source_ref:b3duZXItZnJvemVu:key-f3caa87baf8920473cbf29f0c99024f0dae3e7f1da149c718b8ac595e50bb1a4",
   "owner_id": "owner-frozen",
   "computer_id": "computer-frozen",
   "version_id": "ver-8cc5a0aea0c0c4859727b3518409369bc68595e4269fb79de20d26437882fc4f",
   "content_hash": "sha256:8cc5a0aea0c0c4859727b3518409369bc68595e4269fb79de20d26437882fc4f",
   "doc_id": "doc-frozen",
   "texture_revision_id": "rev-frozen",
   "body_node_id": "ref-0",
   "body_node_path_hash": "sha256:03f5c856498a881be5f77f0dec7f705905cfadc0654de0e3a7ebd6af1c9c977d",
   "legacy_source_entity_id": "src-a",
   "source_entity_canonical_id": "obj:choir.source_entity:b3duZXItZnJvemVu:key-21d02cc67d6dc3248b699019f228d06c4230dbcdf9106bfb40352b590ddc79dd",
   "source_entity_version_id": "ver-dd4d237fe0254abecd6b92b9399a0117d811840313cdc1bfa4f1231da9334594",
   "display_mode": "numbered_ref",
   "citation_state": "cited",
   "metadata": {
    "body_node_id": "ref-0",
    "body_node_path_hash": "sha256:03f5c856498a881be5f77f0dec7f705905cfadc0654de0e3a7ebd6af1c9c977d",
    "citation_state": "cited",
    "computer_id": "computer-frozen",
    "created_run_id": "run-frozen",
    "display_mode": "numbered_ref",
    "doc_id": "doc-frozen",
    "identity_key": "sha256:03f5c856498a881be5f77f0dec7f705905cfadc0654de0e3a7ebd6af1c9c977d\u0000ref-0\u0000src-a",
    "legacy_source_entity_id": "src-a",
    "schema_version": "choir.source_ref.v1",
    "source_entity_canonical_id": "obj:choir.source_entity:b3duZXItZnJvemVu:key-21d02cc67d6dc3248b699019f228d06c4230dbcdf9106bfb40352b590ddc79dd",
    "source_entity_version_id": "ver-dd4d237fe0254abecd6b92b9399a0117d811840313cdc1bfa4f1231da9334594",
    "texture_parent_revision_id": "rev-parent",
    "texture_revision_id": "rev-frozen"
   },
   "created_at": "2026-12-08T12:00:00Z"
  }
 ]
}`

// revisionHasMarker reads the revision object the writer stored.
func (f *projectedFixture) revisionHasMarker(t *testing.T, revisionID string) bool {
	t.Helper()
	obj, err := f.s.lifecycleGetObject(objectgraph.WithCustodianReader(context.Background(), ogKindTexRev), ogKindTexRev, f.start.OwnerID, f.start.ComputerID, revisionID)
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]json.RawMessage
	if err := json.Unmarshal(obj.Metadata, &meta); err != nil {
		t.Fatal(err)
	}
	_, ok := meta[textureSourceSetMarkerKey]
	return ok
}

// The writer marks a revision (and writes no rows) only when a replay could
// change no input of the projection; any other revision writes its rows as
// before, with no marker, and its readers answer from the rows.
func TestWriterMarksOnlyReplaySafeRevisions(t *testing.T) {
	captureID := projectedWebCaptureID(t, "owner-lifecycle", "autopaper:capture:https://example.com/a#hash-a")
	contentCaptureID, err := objectgraph.BuildCanonicalID(objectgraph.WebCaptureObjectKind, "owner-lifecycle", objectgraph.StableSuffixFromContent("sha256:"+strings.Repeat("c", 64)))
	if err != nil {
		t.Fatal(err)
	}
	edgeToken := "edge:doc_revision:" + strings.Repeat("d", 64)
	cases := []struct {
		name   string
		mutate func(e *texturedoc.SourceEntity)
		marked bool
	}{
		{"plain strings", func(e *texturedoc.SourceEntity) {}, true},
		{"a canonical web_capture id in the target", func(e *texturedoc.SourceEntity) {
			e.Target.ID = captureID
			e.Target.Metadata = map[string]any{"capture_doc": captureID}
		}, true},
		{"a web_capture id and prose with knowledge:", func(e *texturedoc.SourceEntity) {
			e.Target.ID = captureID
			e.Display.Description = "knowledge: pledge: " + captureID
		}, true},
		{"prose with edge: inside a word", func(e *texturedoc.SourceEntity) { e.Display.Label = "the knowledge: label" }, true},
		{"a title equal to a desk token", func(e *texturedoc.SourceEntity) { e.Display.Title = "Research" }, false},
		{"created_by equal to a desk token", func(e *texturedoc.SourceEntity) { e.Provenance.CreatedBy = "Texture" }, false},
		{"a researcher: prefix", func(e *texturedoc.SourceEntity) { e.Display.Description = "researcher:doc-1" }, false},
		{"an obj: id quoted in a command_output snapshot", func(e *texturedoc.SourceEntity) {
			e.Target.Kind = "command_output"
			e.ReaderSnapshot = map[string]any{"text": "see obj:choir.texture_revision:b3duZXI:key-abc for details"}
		}, false},
		{"a content-hash web_capture id", func(e *texturedoc.SourceEntity) { e.Target.ID = contentCaptureID }, false},
		{"a canonical edge: token in prose", func(e *texturedoc.SourceEntity) { e.Display.Label = "the " + edgeToken + " link" }, false},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newProjectedFixture(t)
			e := projectedEntity("src-a", "https://example.com/a")
			tc.mutate(&e)
			id := fmt.Sprintf("rev-safe-%d", i)
			rev, graph := f.commitGraph(t, id, "Safe.", []texturedoc.SourceEntity{e}, []string{"src-a"})
			refs, entities := sourceRowCount(t, f.s, f.start.OwnerID, f.start.ComputerID)
			if got := f.revisionHasMarker(t, id); got != tc.marked {
				t.Fatalf("marker = %v, want %v", got, tc.marked)
			}
			if tc.marked && (refs != 0 || entities != 0) {
				t.Fatalf("a marked revision wrote %d refs and %d entities", refs, entities)
			}
			if !tc.marked && (refs != 1 || entities != 1) {
				t.Fatalf("an unmarked revision wrote %d refs and %d entities, want its rows (1 and 1)", refs, entities)
			}
			// Either way the readers answer what the old writer's rows say.
			requireSameJSON(t, "readers", f.answers(t, id), f.oracle(t, rev, graph))
		})
	}
}

func TestReplaySafetyOfEveryInput(t *testing.T) {
	base := func() types.Revision {
		return types.Revision{RevisionID: "rev-1", DocID: "doc-1", OwnerID: "owner-1", ComputerID: "computer-1", ParentRevisionID: "rev-0",
			BodyDoc: mustJSONRawT(projectedBody("Plain text.", []string{"src-a"})), SourceEntities: mustJSONRawT([]texturedoc.SourceEntity{projectedEntity("src-a", "https://example.com/a")})}
	}
	if !textureSourceSetReplaySafe(base(), "run-1") {
		t.Fatal("setup: the plain revision is not safe")
	}
	if textureSourceSetReplaySafe(base(), "") || textureSourceSetReplaySafe(base(), "  ") {
		t.Fatal("an empty run id is safe; the marker needs one")
	}
	if textureSourceSetReplaySafe(base(), "researcher:run-1") {
		t.Fatal("a run id the replay rewrites is safe")
	}
	captureID := projectedWebCaptureID(t, "owner-1", "autopaper:capture:https://example.com/a#hash")
	safeCapture := base()
	safeCapture.BodyDoc = mustJSONRawT(projectedBody("knowledge: pledge: "+captureID, []string{"src-a"}))
	captureEntity := projectedEntity("src-a", "https://example.com/a")
	captureEntity.Target.ID = captureID
	captureEntity.Target.Metadata = map[string]any{"capture_doc": captureID}
	safeCapture.SourceEntities = mustJSONRawT([]texturedoc.SourceEntity{captureEntity})
	if !textureSourceSetReplaySafe(safeCapture, "run-1") {
		t.Fatal("a revision carrying a key-suffixed frozen web_capture id and prose with knowledge: was judged unsafe")
	}
	edgeToken := "edge:doc_revision:" + strings.Repeat("e", 64)
	contentCapture, err := objectgraph.BuildCanonicalID(objectgraph.WebCaptureObjectKind, "owner-1", objectgraph.StableSuffixFromContent("sha256:"+strings.Repeat("f", 64)))
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(r *types.Revision){
		"owner":    func(r *types.Revision) { r.OwnerID = "Texture" },
		"computer": func(r *types.Revision) { r.ComputerID = "Email" },
		"doc":      func(r *types.Revision) { r.DocID = "Research" },
		"revision": func(r *types.Revision) { r.RevisionID = "Engineering" },
		"parent":   func(r *types.Revision) { r.ParentRevisionID = "Verifier" },
		"body": func(r *types.Revision) {
			r.BodyDoc = mustJSONRawT(projectedBody("Texture", []string{"src-a"}))
		},
		"body obj token": func(r *types.Revision) {
			r.BodyDoc = mustJSONRawT(projectedBody("see obj:choir.x:abc:key-1 here", []string{"src-a"}))
		},
		"body legacy obj token": func(r *types.Revision) {
			r.BodyDoc = mustJSONRawT(projectedBody("see "+projectedLegacyAgentID(t, "owner-1", "computer-1", "super:a")+" here", []string{"src-a"}))
		},
		"body content-hash capture token": func(r *types.Revision) {
			r.BodyDoc = mustJSONRawT(projectedBody("see "+contentCapture+" here", []string{"src-a"}))
		},
		"body edge token": func(r *types.Revision) {
			r.BodyDoc = mustJSONRawT(projectedBody("see "+edgeToken+" here", []string{"src-a"}))
		},
		"entities not json": func(r *types.Revision) { r.SourceEntities = json.RawMessage("{") },
		"body not json":     func(r *types.Revision) { r.BodyDoc = json.RawMessage("{") },
	} {
		r := base()
		mutate(&r)
		if textureSourceSetReplaySafe(r, "run-1") {
			t.Fatalf("%s: a revision a replay could change was judged safe", name)
		}
	}
}

// Every marker the writer can emit is one the readers accept: the writer's
// own test decides, and the reader accepts exactly the marker form it writes.
func TestEveryMarkerTheWriterEmitsIsReadable(t *testing.T) {
	f := newProjectedFixture(t)
	a := projectedEntity("src-a", "https://example.com/a")
	for i, runID := range []string{f.caller.RunID} {
		if !textureSourceSetReplaySafe(types.Revision{RevisionID: "r", DocID: "d", OwnerID: "o", ComputerID: "c", BodyDoc: mustJSONRawT(projectedBody("x", []string{"src-a"})), SourceEntities: mustJSONRawT([]texturedoc.SourceEntity{a})}, runID) {
			t.Fatalf("setup %d", i)
		}
	}
	rev := f.commit(t, "rev-readable", "Readable.", []texturedoc.SourceEntity{a}, []string{"src-a"})
	if !f.revisionHasMarker(t, rev.RevisionID) {
		t.Fatal("setup: no marker")
	}
	if got := f.answers(t, rev.RevisionID); len(got.Refs) != 1 {
		t.Fatalf("the marker the writer wrote did not read: %+v", got)
	}
	// A run id the safety test refuses never reaches a marker.
	for _, runID := range []string{"", " ", "run obj:choir.agent:abc:key-1", "researcher:run"} {
		if textureSourceSetReplaySafe(rev, runID) {
			t.Fatalf("run id %q judged safe", runID)
		}
	}
}

// The writer never marks a revision whose derivation then fails. Each malformed
// input is refused exactly as the turn refuses it (prepareTextureRevisionV2 and
// validateTextureTurnSourceManifest, before any marker is built) or is written
// on the rows path; and every revision the writer does mark derives right after
// the write.
func TestWriterNeverMarksARevisionItCannotDerive(t *testing.T) {
	entity := projectedEntity("src-a", "https://example.com/a")
	good := mustJSONRawT(projectedBody("Body.", []string{"src-a"}))
	goodEntities := mustJSONRawT([]texturedoc.SourceEntity{entity})
	cases := map[string]struct{ body, entities json.RawMessage }{
		"body is a JSON string":             {json.RawMessage(`"hello"`), goodEntities},
		"body is JSON null with an entity":  {json.RawMessage(`null`), goodEntities},
		"body is not a structured doc":      {json.RawMessage(`{"schema":"x"}`), goodEntities},
		"entities is an empty object":       {good, json.RawMessage(`{}`)},
		"entities is a number":              {good, json.RawMessage(`5`)},
		"entities is null":                  {good, json.RawMessage(`null`)},
		"entities not an array of entities": {good, json.RawMessage(`["x"]`)},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newProjectedFixture(t)
			req := textureTurnBaseRequest(t, f.s, f.start, f.caller, types.TextureTurnRevision)
			req.CommandID, req.Reason = "texture-turn-malformed", "malformed"
			req.Revision = types.Revision{RevisionID: "rev-malformed", ParentRevisionID: req.ExpectedHeadRevisionID,
				AuthorKind: types.AuthorAppAgent, AuthorLabel: "appagent", BodyDoc: tc.body, SourceEntities: tc.entities}
			setTextureTurnDigest(t, &req, TextureSourceGraphWriteSet{})
			result, err := f.s.ApplyTextureTurnWithSourceGraph(context.Background(), req, TextureSourceGraphWriteSet{})
			if err != nil {
				t.Logf("refused as the turn always refuses it: %v", err)
				return
			}
			// Written: it must not be marked unless it derives.
			if f.revisionHasMarker(t, result.Revision.RevisionID) {
				set, derived, derr := f.s.derivedTextureSourceSet(context.Background(), f.start.OwnerID, f.start.ComputerID, f.start.InitialDocument.DocID, result.Revision.RevisionID)
				if derr != nil || !derived {
					t.Fatalf("marked but not derivable: derived=%v err=%v set=%+v", derived, derr, set)
				}
			}
		})
	}
}

// Every revision the writer marks derives at once (the readers' preconditions
// hold for what the writer writes): a plain turn, with and without sources.
func TestEveryMarkedRevisionDerivesRightAfterTheWrite(t *testing.T) {
	f := newProjectedFixture(t)
	a := projectedEntity("src-a", "https://example.com/a")
	for i, entities := range [][]texturedoc.SourceEntity{nil, {a}} {
		refs := []string{}
		if len(entities) > 0 {
			refs = []string{"src-a"}
		}
		id := fmt.Sprintf("rev-derive-%d", i)
		rev, graph := f.commitGraph(t, id, "Derive.", entities, refs)
		if !f.revisionHasMarker(t, id) {
			t.Fatalf("%s: a plain revision was not marked", id)
		}
		set, derived, err := f.s.derivedTextureSourceSet(context.Background(), f.start.OwnerID, f.start.ComputerID, f.start.InitialDocument.DocID, id)
		if err != nil || !derived || len(set.SourceRefs) != len(refs) {
			t.Fatalf("%s: derived=%v err=%v set=%+v", id, derived, err, set)
		}
		requireSameJSON(t, id, f.answers(t, id), f.oracle(t, rev, graph))
	}
}

// The turn refuses a missing owner, computer, document or revision id before
// it builds a marker (so the readers' "not derived for an empty computer" never
// meets a marked revision), or writes it on the rows path.
func TestWriterRefusesOrUnmarksMissingIdentifiers(t *testing.T) {
	good := mustJSONRawT(projectedBody("Body.", nil))
	for name, mutate := range map[string]func(req *types.ApplyTextureTurnRequest){
		"empty computer": func(req *types.ApplyTextureTurnRequest) { req.ComputerID = "" },
		"empty owner":    func(req *types.ApplyTextureTurnRequest) { req.OwnerID = "" },
		"empty document": func(req *types.ApplyTextureTurnRequest) { req.DocumentID = "" },
		"empty revision": func(req *types.ApplyTextureTurnRequest) { req.Revision.RevisionID = "" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newProjectedFixture(t)
			req := textureTurnBaseRequest(t, f.s, f.start, f.caller, types.TextureTurnRevision)
			req.CommandID, req.Reason = "texture-turn-ids", "ids"
			req.Revision = types.Revision{RevisionID: "rev-ids", ParentRevisionID: req.ExpectedHeadRevisionID,
				AuthorKind: types.AuthorAppAgent, AuthorLabel: "appagent", BodyDoc: good, SourceEntities: json.RawMessage(`[]`)}
			mutate(&req)
			setTextureTurnDigest(t, &req, TextureSourceGraphWriteSet{})
			result, err := f.s.ApplyTextureTurnWithSourceGraph(context.Background(), req, TextureSourceGraphWriteSet{})
			if err != nil {
				return // refused
			}
			id := result.Revision.RevisionID
			if f.revisionHasMarker(t, id) {
				if _, derived, derr := f.s.derivedTextureSourceSet(context.Background(), f.start.OwnerID, f.start.ComputerID, f.start.InitialDocument.DocID, id); derr != nil || !derived {
					t.Fatalf("%s: marked but not derivable (derived=%v err=%v)", name, derived, derr)
				}
			}
		})
	}
}

// An unknown marker may stand on a revision whose rows were retired, so rows
// still stored beside it are not its set: every reader fails instead.
func TestRowsDoNotAnswerForAMalformedMarker(t *testing.T) {
	f := newProjectedFixture(t)
	e := projectedEntity("src-a", "https://example.com/a")
	e.Display.Title = "Research" // unsafe: rows are written whatever the writer's rule is
	rev, graph := f.commitGraph(t, "rev-rows-marker", "Rows.", []texturedoc.SourceEntity{e}, []string{"src-a"})
	if f.revisionHasMarker(t, rev.RevisionID) {
		t.Fatal("setup: the unsafe revision was marked")
	}
	requireSizes(t, "rows before the marker", f.oracle(t, rev, graph), 1, 1)
	f.setMarker(t, rev.RevisionID, map[string]any{"form": "projected", "version": 99})
	st := f.start
	if got, err := f.s.ListTextureSourceRefsForRevisionByScope(context.Background(), st.OwnerID, st.ComputerID, st.InitialDocument.DocID, rev.RevisionID); err == nil {
		t.Fatalf("rows beside an unknown marker read as %+v", got)
	}
}
