package store

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The story library (L2a A2,
// docs/archive/reports/l2a-synthesis-intake-design-2026-10-14.md): every living
// story of one computer, newest first, with no cap. The ProductAPI document
// list keeps its cap for the UI; intake labels and management's
// choir.Stories read this.

// StorySummary is one story as the library lists it.
type StorySummary struct {
	DocID        string    `json:"doc_id"`
	TrajectoryID string    `json:"trajectory_id,omitempty"`
	Headline     string    `json:"headline"`
	Lede         string    `json:"lede,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
	// Version is the head revision's number, counted from 1; the seed a
	// story opens with is 1.
	Version    int    `json:"version"`
	RevisionID string `json:"revision_id,omitempty"`
	// MainPoint and Succeeds are the story's main point and the document it
	// succeeds, written once into the trajectory's subject refs at open by
	// management's opening Cast and never again; "" for a story opened before
	// the main-point judgment (its headline and lede stand in).
	MainPoint string `json:"main_point,omitempty"`
	Succeeds  string `json:"succeeds,omitempty"`
}

// storyLedeMaxRunes bounds a lede.
const storyLedeMaxRunes = 400

// ListStoryDocuments returns the computer's story documents (trajectory
// kind story), newest first (ties by doc id), after the cursor (before,
// beforeDoc): those updated strictly before before, or at before with a
// doc id after beforeDoc. A zero before is no bound. At most limit (0:
// all).
func (s *Store) ListStoryDocuments(ctx context.Context, ownerID, computerID string, before time.Time, beforeDoc string, limit int) ([]types.Document, error) {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return nil, fmt.Errorf("stories: owner_id and computer_id are required")
	}
	docs, err := s.ListTextureDocumentsByScopeOG(ctx, ownerID, computerID, 1<<30)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(docs, func(i, j int) bool {
		if !docs[i].UpdatedAt.Equal(docs[j].UpdatedAt) {
			return docs[i].UpdatedAt.After(docs[j].UpdatedAt)
		}
		return docs[i].DocID < docs[j].DocID
	})
	out := make([]types.Document, 0)
	for _, doc := range docs {
		if strings.TrimSpace(doc.TrajectoryID) == "" || doc.ArchivedAt != nil {
			continue
		}
		if !before.IsZero() && (doc.UpdatedAt.After(before) || (doc.UpdatedAt.Equal(before) && doc.DocID <= beforeDoc)) {
			continue
		}
		kind, err := s.storyTrajectoryKind(ctx, ownerID, computerID, doc.TrajectoryID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if kind != types.TrajectoryKindStory {
			continue
		}
		out = append(out, doc)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

// StoryDocument is a live story: its document and its trajectory.
type StoryDocument struct {
	Document   types.Document
	Trajectory types.TrajectoryRecord
}

// RecentStoryDocuments returns the computer's live stories updated at or after
// since, newest first, at most limit. It reads the owner's newest documents
// (the kind, owner and update-time index), then each one's trajectory by
// primary key. It starts with page documents and doubles the read while newer
// documents that are no stories leave the answer short and the read has not
// passed since: its cost grows with what was written since then, not with the
// library.
func (s *Store) RecentStoryDocuments(ctx context.Context, ownerID, computerID string, since time.Time, page, limit int) ([]StoryDocument, error) {
	var out []StoryDocument
	err := s.VisitRecentStoryDocuments(ctx, ownerID, computerID, since, page, limit, func(story StoryDocument) bool {
		out = append(out, story)
		return len(out) < limit
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// VisitRecentStoryDocuments scans the same pages as RecentStoryDocuments.
// A visitor may stop early by returning false or finish the already fetched
// page to replace rejected entries. Rejections never trigger another page.
func (s *Store) VisitRecentStoryDocuments(ctx context.Context, ownerID, computerID string, since time.Time, page, limit int, visit func(StoryDocument) bool) error {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return fmt.Errorf("stories: owner_id and computer_id are required")
	}
	if page <= 0 || limit <= 0 {
		return nil
	}
	live := false
	liveCount := 0
	seen := map[string]bool{}
	for read := page; ; read *= 2 {
		objs, err := s.ogListObjectsRead(ctx, objectgraph.ListFilter{Kind: ogKindTexDoc, OwnerID: ownerID, ComputerID: computerID, Tombstone: &live, Limit: read})
		if err != nil {
			return err
		}
		for _, obj := range objs {
			if obj.UpdatedAt.Before(since) {
				return nil
			}
			if seen[obj.CanonicalID] {
				continue
			}
			seen[obj.CanonicalID] = true
			story, ok, err := s.liveStory(ctx, ownerID, computerID, obj)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			liveCount++
			if !visit(story) {
				return nil
			}
		}
		if liveCount >= limit || len(objs) < read {
			return nil
		}
	}
}

// LiveStoryDocument is one live story of this owner and computer, read by
// primary key. ok is false when there is none under that id: another owner's
// or computer's document, a tombstoned or archived one, or no story.
func (s *Store) LiveStoryDocument(ctx context.Context, ownerID, computerID, docID string) (StoryDocument, bool, error) {
	ownerID, computerID, docID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(docID)
	if ownerID == "" || computerID == "" || docID == "" {
		return StoryDocument{}, false, nil
	}
	obj, err := s.lifecycleGetObject(ctx, ogKindTexDoc, ownerID, computerID, docID)
	if errors.Is(err, ErrNotFound) {
		return StoryDocument{}, false, nil
	}
	if err != nil {
		return StoryDocument{}, false, err
	}
	return s.liveStory(ctx, ownerID, computerID, obj)
}

// liveStory reads a document object as a live story of the scope.
func (s *Store) liveStory(ctx context.Context, ownerID, computerID string, obj objectgraph.Object) (StoryDocument, bool, error) {
	if obj.Tombstone || obj.SupersededBy != "" || obj.OwnerID != ownerID || strings.TrimSpace(obj.ComputerID) != computerID {
		return StoryDocument{}, false, nil
	}
	var doc types.Document
	if err := ogDecode(obj, &doc); err != nil {
		return StoryDocument{}, false, err
	}
	if doc.OwnerID != ownerID || doc.ComputerID != computerID || doc.ArchivedAt != nil || strings.TrimSpace(doc.TrajectoryID) == "" {
		return StoryDocument{}, false, nil
	}
	trajectory, err := s.GetLifecycleTrajectory(ctx, ownerID, computerID, doc.TrajectoryID)
	if errors.Is(err, ErrNotFound) {
		return StoryDocument{}, false, nil
	}
	if err != nil {
		return StoryDocument{}, false, err
	}
	if trajectory.Kind != types.TrajectoryKindStory || trajectory.OwnerID != ownerID || trajectory.ComputerID != computerID {
		return StoryDocument{}, false, nil
	}
	return StoryDocument{Document: doc, Trajectory: trajectory}, true, nil
}

// StorySummaryOf is one story's summary (StorySummariesOf).
func (s *Store) StorySummaryOf(ctx context.Context, doc types.Document) StorySummary {
	return s.StorySummariesOf(ctx, []types.Document{doc})[0]
}

// StorySummariesOf gives each story its head's lede and version, from the
// head entries the corpus search keeps by revision id (search_index.go), so a
// head is read once however often the library is listed, and a few at a time
// when it is (docs/problems/tool-call-failures-dual-model-2026-10-21.md T1).
// A head that cannot be read leaves both empty; the story is still listed.
func (s *Store) StorySummariesOf(ctx context.Context, docs []types.Document) []StorySummary {
	entries := s.headEntries(ctx, docs)
	out := make([]StorySummary, len(docs))
	for i, doc := range docs {
		out[i] = StorySummary{DocID: doc.DocID, TrajectoryID: doc.TrajectoryID, Headline: doc.Title, UpdatedAt: doc.UpdatedAt, RevisionID: doc.CurrentRevisionID}
		out[i].MainPoint, out[i].Succeeds = s.storyPointOf(ctx, doc.OwnerID, doc.ComputerID, doc.TrajectoryID)
		if e := entries[i]; e != nil {
			out[i].Version = types.RevisionNumber(e.version)
			out[i].Lede = StoryLede(e.content)
		}
	}
	return out
}

// storyKindCache keeps each trajectory's kind, which never changes after the
// trajectory is created, so the library reads a trajectory once.
type storyKindCache struct {
	mu    sync.Mutex
	kinds map[string]types.TrajectoryKind
	// points keeps each trajectory's main point and successor ref, written once
	// at open and never changed, read with the kind.
	points map[string][2]string
	// reads counts trajectories read to fill the cache.
	reads atomic.Uint64
}

func (s *Store) storyTrajectoryKind(ctx context.Context, ownerID, computerID, trajectoryID string) (types.TrajectoryKind, error) {
	key := ownerID + "\x00" + computerID + "\x00" + trajectoryID
	s.storyKinds.mu.Lock()
	kind, ok := s.storyKinds.kinds[key]
	s.storyKinds.mu.Unlock()
	if ok {
		return kind, nil
	}
	s.storyKinds.reads.Add(1)
	trajectory, err := s.GetLifecycleTrajectory(ctx, ownerID, computerID, trajectoryID)
	if err != nil {
		return "", err
	}
	s.storyKinds.mu.Lock()
	if s.storyKinds.kinds == nil {
		s.storyKinds.kinds = map[string]types.TrajectoryKind{}
	}
	s.storyKinds.kinds[key] = trajectory.Kind
	if s.storyKinds.points == nil {
		s.storyKinds.points = map[string][2]string{}
	}
	s.storyKinds.points[key] = [2]string{trajectory.SubjectRefs[types.StoryRefMainPoint], trajectory.SubjectRefs[types.StoryRefSucceeds]}
	s.storyKinds.mu.Unlock()
	return trajectory.Kind, nil
}

// StoryPointOf is a story document's main point and the document it succeeds,
// read from its trajectory ("" for each when it has none or cannot be read).
func (s *Store) StoryPointOf(ctx context.Context, ownerID, computerID, docID string) (mainPoint, succeeds string) {
	doc, err := s.GetLifecycleDocument(ctx, ownerID, computerID, docID)
	if err != nil {
		return "", ""
	}
	return s.storyPointOf(ctx, ownerID, computerID, doc.TrajectoryID)
}

// storyPointOf is a story trajectory's main point and the document it
// succeeds ("" for each when the story was opened without them, or the
// trajectory cannot be read).
func (s *Store) storyPointOf(ctx context.Context, ownerID, computerID, trajectoryID string) (mainPoint, succeeds string) {
	if strings.TrimSpace(trajectoryID) == "" || strings.TrimSpace(computerID) == "" {
		return "", ""
	}
	if _, err := s.storyTrajectoryKind(ctx, ownerID, computerID, trajectoryID); err != nil {
		return "", ""
	}
	s.storyKinds.mu.Lock()
	defer s.storyKinds.mu.Unlock()
	p := s.storyKinds.points[ownerID+"\x00"+computerID+"\x00"+trajectoryID]
	return p[0], p[1]
}

// warmStoryKinds reads the kinds of the listed documents' trajectories a few
// at a time, so the first library page after a boot does not read them one
// by one.
func (s *Store) warmStoryKinds(ctx context.Context, docs []types.Document) {
	work := make(chan types.Document)
	var wg sync.WaitGroup
	for w := 0; w < searchHeadReadPool; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for doc := range work {
				_, _ = s.storyTrajectoryKind(ctx, doc.OwnerID, doc.ComputerID, doc.TrajectoryID)
			}
		}()
	}
	for _, doc := range docs {
		if ctx.Err() != nil {
			break
		}
		if strings.TrimSpace(doc.TrajectoryID) == "" || strings.TrimSpace(doc.ComputerID) == "" || doc.ArchivedAt != nil {
			continue
		}
		work <- doc
	}
	close(work)
	wg.Wait()
}

// StoryLede is the first paragraph of a story's text that is not a
// heading, bounded.
func StoryLede(content string) string {
	for _, para := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n\n") {
		para = strings.TrimSpace(para)
		if para == "" || strings.HasPrefix(para, "#") {
			continue
		}
		para = strings.Join(strings.Fields(para), " ")
		if runes := []rune(para); len(runes) > storyLedeMaxRunes {
			para = strings.TrimSpace(string(runes[:storyLedeMaxRunes])) + "…"
		}
		return para
	}
	return ""
}
