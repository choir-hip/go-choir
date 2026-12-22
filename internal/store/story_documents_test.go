package store

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The scoped story reads the event layer and the Capture Router use. Ways they
// can fail: another owner's or computer's story, an archived or tombstoned
// one, a document that is no story, or an old one is returned.
func TestWorldEventRecentAndLiveStoryDocumentsAreScoped(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	put := func(owner, computer, docID string, kind types.TrajectoryKind, updated time.Time, mutate func(*types.Document), tombstone bool) {
		t.Helper()
		trajectoryID := "traj-" + docID
		trajectory := types.TrajectoryRecord{TrajectoryID: trajectoryID, OwnerID: owner, ComputerID: computer, Kind: kind,
			Status: types.TrajectoryLive, LifecycleVersion: 1, CreatedAt: updated, UpdatedAt: updated}
		doc := types.Document{DocID: docID, OwnerID: owner, ComputerID: computer, TrajectoryID: trajectoryID, Title: docID, CreatedAt: updated, UpdatedAt: updated}
		if mutate != nil {
			mutate(&doc)
		}
		trajectoryObj, err := lifecycleObject(ogKindTrajectory, owner, computer, trajectoryID, trajectory, lifecycleMetadata("trajectory_id", trajectoryID, computer, trajectoryID, 1), updated, updated)
		if err != nil {
			t.Fatal(err)
		}
		docObj, err := lifecycleObject(ogKindTexDoc, owner, computer, docID, doc, lifecycleMetadata("doc_id", docID, computer, trajectoryID, 1), updated, updated)
		if err != nil {
			t.Fatal(err)
		}
		docObj.Tombstone = tombstone
		batch := objectgraph.Batch{Objects: []objectgraph.Object{trajectoryObj, docObj}}
		conditions := []objectgraph.ObjectCondition{{CanonicalID: trajectoryObj.CanonicalID}, {CanonicalID: docObj.CanonicalID}}
		if err := s.ogStore.PutBatchConditional(objectgraph.WithWriter(ctx, objectgraph.WriterKernel), conditions, batch); err != nil {
			t.Fatalf("put %s: %v", docID, err)
		}
	}
	const owner, computer = "owner-s", "computer-s"
	put(owner, computer, "newest", types.TrajectoryKindStory, now, nil, false)
	put(owner, computer, "older", types.TrajectoryKindStory, now.Add(-time.Hour), nil, false)
	put(owner, computer, "stale", types.TrajectoryKindStory, now.Add(-100*time.Hour), nil, false)
	put(owner, computer, "archived", types.TrajectoryKindStory, now, func(d *types.Document) { d.ArchivedAt = &now }, false)
	put(owner, computer, "gone", types.TrajectoryKindStory, now, nil, true)
	put(owner, computer, "not-a-story", types.TrajectoryKind("chat"), now, nil, false)
	put("owner-other", computer, "theirs", types.TrajectoryKindStory, now, nil, false)
	put(owner, "computer-other", "elsewhere", types.TrajectoryKindStory, now, nil, false)

	ctx = objectgraph.WithReader(ctx, objectgraph.WriterKernel)
	got, err := s.RecentStoryDocuments(ctx, owner, computer, now.Add(-72*time.Hour), 100, 10)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, story := range got {
		ids = append(ids, story.Document.DocID)
	}
	if raw, _ := json.Marshal(ids); string(raw) != `["newest","older"]` {
		t.Fatalf("recent stories = %s; want newest, older", raw)
	}
	// Newer documents that are no stories never crowd the stories out.
	for i := range 7 {
		put(owner, computer, fmt.Sprintf("note-%d", i), types.TrajectoryKind("chat"), now.Add(time.Minute), nil, false)
	}
	if got, err := s.RecentStoryDocuments(ctx, owner, computer, now.Add(-72*time.Hour), 2, 10); err != nil || len(got) != 2 {
		t.Fatalf("behind 7 newer documents, first page 2 = %d, %v; want 2", len(got), err)
	}
	if got, err := s.RecentStoryDocuments(ctx, owner, computer, now.Add(-72*time.Hour), 100, 1); err != nil || len(got) != 1 {
		t.Fatalf("limit 1 = %d, %v", len(got), err)
	}
	for docID, want := range map[string]bool{"newest": true, "stale": true, "archived": false, "gone": false, "not-a-story": false, "theirs": false, "elsewhere": false, "missing": false} {
		_, ok, err := s.LiveStoryDocument(ctx, owner, computer, docID)
		if err != nil || ok != want {
			t.Errorf("LiveStoryDocument(%s) = %v, %v; want %v", docID, ok, err, want)
		}
	}
}
