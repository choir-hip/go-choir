package store

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The story-index incremental paths must equal a full reconcile. Ways they
// could fail:
//   - opening a story re-lists and decodes every story row (the 12% CPU
//     profile on the live Paper) instead of writing only the row that changed;
//   - an open row or library mirror differs from what a full reconcile writes;
//   - a retitle, a merged revision or an archived story leaves the index
//     disagreeing with the story documents;
//   - a full reconcile rewrites rows that already match the source.

func storyIndexScopeObjects(t *testing.T, s *Store, ownerID, computerID string) map[string]objectgraph.Object {
	t.Helper()
	objs, err := s.ogListAllObjectsByKind(textureCustodianCtx(context.Background()), ogKindStoryIndex)
	if err != nil {
		t.Fatalf("list story index rows: %v", err)
	}
	out := map[string]objectgraph.Object{}
	for _, obj := range objs {
		if obj.OwnerID != ownerID || strings.TrimSpace(obj.ComputerID) != computerID {
			continue
		}
		out[obj.CanonicalID] = obj
	}
	return out
}

func storyIndexObjectFingerprints(objs map[string]objectgraph.Object) map[string]string {
	out := make(map[string]string, len(objs))
	for id, obj := range objs {
		out[id] = fmt.Sprintf("hash=%s tombstone=%v body=%s", obj.ContentHash, obj.Tombstone, string(obj.Body))
	}
	return out
}

// assertFullReconcileChangesNothing proves the stored index already equals the
// full reconcile's result: running the full reconcile writes no row and leaves
// every content hash and updated_at untouched.
func assertFullReconcileChangesNothing(t *testing.T, s *Store, ownerID, computerID string) {
	t.Helper()
	before := storyIndexObjectFingerprints(storyIndexScopeObjects(t, s, ownerID, computerID))
	if err := s.reconcileStoryIndex(textureCustodianCtx(context.Background()), ownerID, computerID); err != nil {
		t.Fatalf("full reconcile: %v", err)
	}
	after := storyIndexObjectFingerprints(storyIndexScopeObjects(t, s, ownerID, computerID))
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("full reconcile changed the stored index:\nbefore=%v\nafter=%v", before, after)
	}
}

// assertListMatchesSource reads the published index as management and compares
// every listed summary with the story documents it projects.
func assertListMatchesSource(t *testing.T, s *Store, ownerID, computerID string) {
	t.Helper()
	mgmt := objectgraph.WithReader(context.Background(), objectgraph.WriterManagement)
	if err := s.PublishStoryIndex(mgmt, ownerID, computerID); err != nil {
		t.Fatalf("publish story index: %v", err)
	}
	got, err := s.ListStoryIndex(mgmt, ownerID, computerID, time.Time{}, "", 0)
	if err != nil {
		t.Fatalf("list story index: %v", err)
	}
	ctx := context.Background()
	docs, err := s.ListStoryDocuments(ctx, ownerID, computerID, time.Time{}, "", 0)
	if err != nil {
		t.Fatalf("list story documents: %v", err)
	}
	want := s.StorySummariesOf(ctx, docs)
	for i := range want {
		want[i].UpdatedAt = want[i].UpdatedAt.UTC()
	}
	if got == nil {
		got = []StorySummary{}
	}
	if want == nil {
		want = []StorySummary{}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("story index list differs from the source stories:\ngot=%+v\nwant=%+v", got, want)
	}
	assertFullReconcileChangesNothing(t, s, ownerID, computerID)
}

func TestStoryOpenIndexesOnlyTheChangedStory(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for i := 0; i < 8; i++ {
		mustCommitInbox(t, s, fmt.Sprintf("cell-records:inc-seed-%d", i), nil, openingCast(fmt.Sprintf("inc-seed-%d:cast:c1", i)))
	}
	assertListMatchesSource(t, s, storyOwner, storyComputer)

	scansBefore := s.storyIndexCache.rowScans.Load()
	receipt := mustCommitInbox(t, s, "cell-records:inc-open-last", nil, openingCast("inc-open-last:cast:c1"))
	docID := strings.TrimPrefix(receipt.Records[0].Inbox, "texture:")
	if delta := s.storyIndexCache.rowScans.Load() - scansBefore; delta != 0 {
		t.Fatalf("opening a story scanned the scope's story index %d times; want 0 (only its own row and the library mirror are written)", delta)
	}
	// The row written by the opening batch and its library mirror already
	// equal what a full reconcile produces.
	assertFullReconcileChangesNothing(t, s, storyOwner, storyComputer)
	// The newly opened row is in the projection as opened.
	mgmt := objectgraph.WithReader(ctx, objectgraph.WriterManagement)
	if err := s.PublishStoryIndex(mgmt, storyOwner, storyComputer); err != nil {
		t.Fatalf("publish: %v", err)
	}
	list, err := s.ListStoryIndex(mgmt, storyOwner, storyComputer, time.Time{}, "", 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	found := false
	for _, sum := range list {
		if sum.DocID == docID {
			found = true
			if sum.Headline != "Harbor reopens after the storm" || sum.Version != 1 || sum.RevisionID == "" {
				t.Fatalf("opened row = %+v", sum)
			}
		}
	}
	if !found {
		t.Fatalf("opened story %s missing from the index list", docID)
	}
	assertListMatchesSource(t, s, storyOwner, storyComputer)
}

func TestStoryIndexMatchesFullReconcileAcrossChanges(t *testing.T) {
	t.Run("retitle", func(t *testing.T) {
		s := openTestStore(t)
		docID, _ := storyResearchFixture(t, s, "inc-retitle")
		assertListMatchesSource(t, s, storyOwner, storyComputer)
		if _, err := s.UpdateTextureDocumentTitleAuthority(context.Background(), docID, storyOwner, storyComputer, "Harbor reopens on Tuesday"); err != nil {
			t.Fatalf("retitle: %v", err)
		}
		assertListMatchesSource(t, s, storyOwner, storyComputer)
		mgmt := objectgraph.WithReader(context.Background(), objectgraph.WriterManagement)
		if err := s.PublishStoryIndex(mgmt, storyOwner, storyComputer); err != nil {
			t.Fatalf("publish: %v", err)
		}
		list, err := s.ListStoryIndex(mgmt, storyOwner, storyComputer, time.Time{}, "", 0)
		if err != nil || len(list) != 1 || list[0].Headline != "Harbor reopens on Tuesday" {
			t.Fatalf("list after retitle = %+v, %v", list, err)
		}
	})

	t.Run("merge revision", func(t *testing.T) {
		s, start, caller, _ := setupLifecycleTextureTargetFixtureWith(t, openTestStore(t), func(req *types.StartLifecycleRequest) {
			req.Kind = types.TrajectoryKindStory
		})
		ownerID, computerID := start.OwnerID, start.ComputerID
		assertListMatchesSource(t, s, ownerID, computerID)
		ctx := context.Background()
		req := textureTurnBaseRequest(t, s, start, caller, types.TextureTurnRevision)
		rev := start.InitialRevision
		rev.RevisionID = "inc-merge-revision"
		rev.AuthorKind = types.AuthorAppAgent
		rev.AuthorLabel = "appagent"
		rev.ParentRevisionID = start.InitialRevision.RevisionID
		body := texturedoc.StructuredTextureDoc{
			Schema: texturedoc.SchemaV1,
			Doc: texturedoc.Node{
				Type:  "doc",
				Attrs: map[string]any{"id": "doc-inc-merge"},
				Content: []texturedoc.Node{
					{Type: "heading", Attrs: map[string]any{"id": "h-inc-merge", "level": 1}, Content: []texturedoc.Node{{Type: "text", Text: "Merged headline"}}},
					{Type: "paragraph", Attrs: map[string]any{"id": "p-inc-merge"}, Content: []texturedoc.Node{{Type: "text", Text: "Merged lede from the fused sources."}}},
				},
			},
		}
		bodyDoc, _ := json.Marshal(body)
		rev.BodyDoc, rev.Content = bodyDoc, "# Merged headline\n\nMerged lede from the fused sources."
		req.Revision = rev
		setTextureTurnDigest(t, &req, TextureSourceGraphWriteSet{})
		if _, err := s.ApplyTextureTurn(ctx, req); err != nil {
			t.Fatalf("apply merged revision: %v", err)
		}
		assertListMatchesSource(t, s, ownerID, computerID)
		mgmt := objectgraph.WithReader(ctx, objectgraph.WriterManagement)
		list, err := s.ListStoryIndex(mgmt, ownerID, computerID, time.Time{}, "", 0)
		if err != nil || len(list) != 1 || list[0].Headline != "Merged headline" || list[0].Version != 2 {
			t.Fatalf("list after merge revision = %+v, %v", list, err)
		}
	})

	t.Run("delete", func(t *testing.T) {
		s := openTestStore(t)
		ctx := context.Background()
		docID, _ := storyResearchFixture(t, s, "inc-delete")
		assertListMatchesSource(t, s, storyOwner, storyComputer)
		doc, err := s.GetLifecycleDocument(ctx, storyOwner, storyComputer, docID)
		if err != nil {
			t.Fatalf("story document: %v", err)
		}
		snap, err := s.GetLifecycleSnapshot(ctx, storyOwner, storyComputer, doc.TrajectoryID)
		if err != nil {
			t.Fatalf("story snapshot: %v", err)
		}
		cancel := types.CancelLifecycleRequest{
			OwnerID: storyOwner, ComputerID: storyComputer, CommandID: "cancel-inc-delete",
			TrajectoryID: doc.TrajectoryID, ExpectedLifecycleVersion: snap.Trajectory.LifecycleVersion,
			ExpectedHeadRevisionID: doc.CurrentRevisionID, Reason: "cancel for delete index test",
		}
		cancel.CommandDigest, _ = ComputeCancelLifecycleDigest(cancel)
		if _, err := s.CancelLifecycleTrajectory(ctx, cancel); err != nil {
			t.Fatalf("cancel story trajectory: %v", err)
		}
		archived, err := s.ArchiveTextureDocumentAuthority(ctx, docID, storyOwner, storyComputer)
		if err != nil || archived.ArchivedAt == nil {
			t.Fatalf("archive story document = %+v, %v", archived, err)
		}
		assertListMatchesSource(t, s, storyOwner, storyComputer)
		mgmt := objectgraph.WithReader(ctx, objectgraph.WriterManagement)
		list, err := s.ListStoryIndex(mgmt, storyOwner, storyComputer, time.Time{}, "", 0)
		if err != nil || len(list) != 0 {
			t.Fatalf("list after delete = %+v, %v; want empty", list, err)
		}
		// The row stays in the projection marked archived.
		raw := storyIndexScopeObjects(t, s, storyOwner, storyComputer)
		foundArchived := false
		for _, obj := range raw {
			var entry types.StoryIndexEntry
			if json.Unmarshal(obj.Body, &entry) == nil && entry.DocID == docID && entry.Archived {
				foundArchived = true
			}
		}
		if !foundArchived {
			t.Fatalf("archived story row for %s missing from the projection", docID)
		}
	})
}
