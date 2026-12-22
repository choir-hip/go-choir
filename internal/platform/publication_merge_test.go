package platform

// Reversible duplicate-story merge. Failure list, written before the code:
//
//  1. Merging a duplicate leaves it on the front page or in related stories.
//  2. A merged duplicate's route 404s or its immutable versions/manifests are
//     lost, so old permalinks break.
//  3. The merge is not auditable (missing merged_into, route, reason, at, by,
//     prior_state) or is not idempotent, or can silently change its survivor.
//  4. A merge is allowed into itself, a tombstoned publication, a non-story,
//     another owner's story, or a merged/retracted survivor, or creates a
//     chain (a duplicate that is already the survivor of another merge).
//  5. Unmerge does not restore state "published", leaves merged_* fields
//     behind, fails to return the duplicate to the front, or is not idempotent.
//  6. The host-internal corpusd merge route is reachable without the host
//     credential (guest/ordinary caller).

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func newMergeFixture(t *testing.T) (*Service, *Store) {
	t.Helper()
	store, root := openTestPlatformStore(t)
	svc := NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "signing.key"))
	return svc, store
}

func publicationMetaOf(t *testing.T, svc *Service, owner, doc string) (frontPublicationMeta, objectgraph.Object) {
	t.Helper()
	ident, err := publicationIdentityFor(owner, doc)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := svc.ogStore().GetObject(context.Background(), ident.CanonicalID)
	if err != nil {
		t.Fatalf("get publication %s/%s: %v", owner, doc, err)
	}
	var meta frontPublicationMeta
	if err := json.Unmarshal(obj.Metadata, &meta); err != nil {
		t.Fatalf("decode publication metadata: %v", err)
	}
	return meta, obj
}

func TestMergeDuplicateHidesItReversiblyAndKeepsItsVersions(t *testing.T) {
	svc, _ := newMergeFixture(t)
	ctx := context.Background()
	dup := publishStoryRevision(t, svc, "doc-dup", 1, "Duplicate quake report", "The duplicate report opened.", nil)
	publishStoryRevision(t, svc, "doc-dup", 2, "Duplicate quake report", "The duplicate report was revised.", nil)
	survivor := publishStoryRevision(t, svc, "doc-survivor", 1, "Canonical quake report", "The canonical report opened.", nil)
	publishStoryRevision(t, svc, "doc-other", 1, "Other harbor report", "Another story on the front.", nil)

	if titles := frontTitles(t, svc); !hasTitle(titles, "Duplicate quake report") || !hasTitle(titles, "Canonical quake report") {
		t.Fatalf("front before merge = %v, want both stories", titles)
	}

	merged, err := svc.MergeDuplicatePublication(ctx, MergeDuplicateRequest{
		DuplicatePublicationID: dup.PublicationID,
		SurvivorPublicationID:  survivor.PublicationID,
		Reason:                 "same Hokkaido earthquake",
		ActorID:                "operator-1",
	})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if merged.State != "merged" || merged.MergedInto != survivor.PublicationID || merged.MergedIntoRoute != survivor.RoutePath ||
		merged.SurvivorPublicationID != survivor.PublicationID || merged.PriorState != "published" || merged.MergedBy != "operator-1" ||
		merged.MergedReason != "same Hokkaido earthquake" || merged.MergedAt == "" || merged.Replayed {
		t.Fatalf("merge response = %+v", merged)
	}
	meta, obj := publicationMetaOf(t, svc, "paper-owner", "doc-dup")
	if meta.State != "merged" || meta.MergedInto != survivor.PublicationID || meta.MergedIntoRoute != survivor.RoutePath ||
		meta.MergedReason != "same Hokkaido earthquake" || meta.MergedBy != "operator-1" || meta.MergedAt == "" || meta.PriorState != "published" {
		t.Fatalf("duplicate metadata after merge = %+v", meta)
	}
	if meta.FrontUpdatedAt == "" || obj.Tombstone {
		t.Fatalf("duplicate front_updated_at=%q tombstone=%v; want preserved front time and not tombstoned", meta.FrontUpdatedAt, obj.Tombstone)
	}

	// Front page hides the duplicate immediately and keeps its survivor.
	if titles := frontTitles(t, svc); hasTitle(titles, "Duplicate quake report") || !hasTitle(titles, "Canonical quake report") {
		t.Fatalf("front after merge = %v, want duplicate hidden and survivor listed", titles)
	}
	// Paging past the hidden duplicate does not repeat or drop the rest.
	seen := map[string]int{}
	cursor := ""
	for i := 0; i < 10; i++ {
		page, err := svc.ListFrontStories(ctx, 1, cursor)
		if err != nil {
			t.Fatalf("front page %d: %v", i, err)
		}
		for _, s := range page.Stories {
			seen[s.Title]++
		}
		if cursor = page.NextCursor; cursor == "" {
			break
		}
	}
	if seen["Canonical quake report"] != 1 || seen["Other harbor report"] != 1 || seen["Duplicate quake report"] != 0 {
		t.Fatalf("paged front after merge = %v", seen)
	}

	// The duplicate's old route still resolves its immutable version history
	// and names where the surviving story lives.
	bundle, err := svc.GetPublicationBundleByRoute(ctx, dup.RoutePath)
	if err != nil {
		t.Fatalf("resolve merged duplicate route: %v", err)
	}
	if bundle.Publication.State != "merged" || bundle.Payload.Revision != 2 || bundle.Artifact.Content != "The duplicate report was revised." {
		t.Fatalf("merged bundle = state %q rev %d content %q", bundle.Publication.State, bundle.Payload.Revision, bundle.Artifact.Content)
	}
	if bundle.MergedInto != survivor.PublicationID || bundle.MergedIntoRoute != survivor.RoutePath || bundle.CanonicalRoute != survivor.RoutePath ||
		bundle.Publication.MergedInto != survivor.PublicationID || bundle.Publication.CanonicalRoute != survivor.RoutePath {
		t.Fatalf("merged bundle redirect metadata = %+v / %+v", bundle, bundle.Publication)
	}
	nav, err := svc.GetPublicationNavByRoute(ctx, dup.RoutePath)
	if err != nil || nav.MergedIntoRoute != survivor.RoutePath || nav.Nav.Latest != 2 {
		t.Fatalf("merged nav = %+v err=%v", nav, err)
	}
	versionRead, err := svc.ReadPublicationVersion(ctx, dup.PublicationVersionID)
	if err != nil {
		t.Fatalf("read merged version: %v", err)
	}
	if versionRead.MergedInto != survivor.PublicationID || versionRead.MergedIntoRoute != survivor.RoutePath || versionRead.CanonicalRoute != survivor.RoutePath {
		t.Fatalf("merged version read metadata = %+v", versionRead)
	}
	// Publishing a new version onto a merged duplicate is refused until it
	// is unmerged.
	if _, err := svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-dup", SourceRevisionID: "doc-dup-rev-3",
		RevisionNumber: 3, Title: "Duplicate quake report", Content: "Later copy.", PublishMode: PublishModeAuto,
	}); err == nil {
		t.Fatal("published a new version onto a merged duplicate")
	}

	// Merge is idempotent for the same survivor, and refuses a different one.
	replay, err := svc.MergeDuplicatePublication(ctx, MergeDuplicateRequest{
		DuplicatePublicationID: dup.PublicationID, SurvivorPublicationID: survivor.PublicationID, Reason: "again", ActorID: "operator-2",
	})
	if err != nil || !replay.Replayed || replay.MergedInto != survivor.PublicationID || replay.MergedBy != "operator-1" {
		t.Fatalf("idempotent merge replay = %+v err=%v", replay, err)
	}
	if _, err := svc.MergeDuplicatePublication(ctx, MergeDuplicateRequest{
		DuplicatePublicationID: dup.PublicationID, SurvivorPublicationID: "pub-not-the-same", Reason: "different", ActorID: "operator-2",
	}); !errors.Is(err, ErrPublicationNotFound) {
		// an unknown survivor is not found; a different known survivor is
		// refused below
		t.Fatalf("merge into an unknown survivor err = %v, want not found", err)
	}
	otherID := publishStoryRevision(t, svc, "doc-third", 1, "Third quake report", "A third story.", nil).PublicationID
	if _, err := svc.MergeDuplicatePublication(ctx, MergeDuplicateRequest{
		DuplicatePublicationID: dup.PublicationID, SurvivorPublicationID: otherID, Reason: "different", ActorID: "operator-2",
	}); !errors.Is(err, ErrPublicationMergeRefused) {
		t.Fatalf("merge into a different survivor err = %v, want refused", err)
	}

	// Unmerge restores published, clears merge fields, returns it to the
	// front, and is idempotent.
	unmerged, err := svc.UnmergeDuplicatePublication(ctx, UnmergeDuplicateRequest{
		DuplicatePublicationID: dup.PublicationID, Reason: "wrong pair", ActorID: "operator-3",
	})
	if err != nil || unmerged.State != "published" || unmerged.Replayed {
		t.Fatalf("unmerge = %+v err=%v", unmerged, err)
	}
	meta, _ = publicationMetaOf(t, svc, "paper-owner", "doc-dup")
	if meta.State != "published" || meta.MergedInto != "" || meta.MergedIntoRoute != "" || meta.MergedReason != "" ||
		meta.MergedAt != "" || meta.MergedBy != "" || meta.PriorState != "" {
		t.Fatalf("duplicate metadata after unmerge = %+v", meta)
	}
	if titles := frontTitles(t, svc); !hasTitle(titles, "Duplicate quake report") {
		t.Fatalf("front after unmerge = %v, want duplicate restored", titles)
	}
	bundle, err = svc.GetPublicationBundleByRoute(ctx, dup.RoutePath)
	if err != nil || bundle.MergedInto != "" || bundle.MergedIntoRoute != "" || bundle.CanonicalRoute != "" || bundle.Publication.State != "published" {
		t.Fatalf("unmerged bundle = %+v err=%v", bundle, err)
	}
	again, err := svc.UnmergeDuplicatePublication(ctx, UnmergeDuplicateRequest{DuplicatePublicationID: dup.PublicationID, ActorID: "operator-3"})
	if err != nil || !again.Replayed || again.State != "published" {
		t.Fatalf("idempotent unmerge = %+v err=%v", again, err)
	}
}

func TestMergeDuplicateUnmergeRestoresPieceSearchAfterReload(t *testing.T) {
	store, root := openTestPlatformStore(t)
	newSvc := func() *Service {
		return NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "signing.key"))
	}
	svc := newSvc()
	ctx := context.Background()
	dup := publishStoryRevision(t, svc, "doc-dup-search", 1, "Duplicate quake report", "The duplicate report mentions krakenwatch near the coast.", nil)
	survivor := publishStoryRevision(t, svc, "doc-survivor-search", 1, "Canonical quake report", "The canonical report covers the coast.", nil)

	search := func(s *Service, want int) {
		t.Helper()
		res, err := s.SearchPublishedPieces(ctx, "krakenwatch", 10)
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		if len(res.Pieces) != want {
			t.Fatalf("search pieces = %d (%v), want %d", len(res.Pieces), pieceTitles(res), want)
		}
	}
	search(svc, 1)
	if _, err := svc.MergeDuplicatePublication(ctx, MergeDuplicateRequest{
		DuplicatePublicationID: dup.PublicationID, SurvivorPublicationID: survivor.PublicationID,
		Reason: "same coast quake", ActorID: "operator-1",
	}); err != nil {
		t.Fatalf("merge: %v", err)
	}
	// The merged duplicate leaves search immediately and after a restart's
	// rebuild from the store.
	search(svc, 0)
	restarted := newSvc()
	search(restarted, 0)

	if _, err := restarted.UnmergeDuplicatePublication(ctx, UnmergeDuplicateRequest{
		DuplicatePublicationID: dup.PublicationID, Reason: "wrong pair", ActorID: "operator-2",
	}); err != nil {
		t.Fatalf("unmerge: %v", err)
	}
	// Unmerge keeps updated_at for front ordering, so the search index must
	// re-read the row explicitly; a fresh service also sees it after rebuild.
	search(restarted, 1)
	search(newSvc(), 1)
}

func TestMergeDuplicateRefusesUnsafeRequests(t *testing.T) {
	svc, _ := newMergeFixture(t)
	ctx := context.Background()
	dup := publishStoryRevision(t, svc, "doc-a", 1, "Story A", "Body A.", nil)
	survivor := publishStoryRevision(t, svc, "doc-b", 1, "Story B", "Body B.", nil)
	other := publishStoryRevision(t, svc, "doc-c", 1, "Story C", "Body C.", nil)
	ownerStory := publishAs(t, svc, "paper-owner", PublishModeOwner, "doc-owner", 1, "Owner essay", "Hand published.", nil)
	otherOwner := publishAs(t, svc, "other-owner", PublishModeAuto, "doc-rival", 1, "Rival story", "Another owner's story.", nil)

	refused := func(name string, req MergeDuplicateRequest, wantNotFound bool) {
		t.Helper()
		_, err := svc.MergeDuplicatePublication(ctx, req)
		if wantNotFound {
			if !errors.Is(err, ErrPublicationNotFound) {
				t.Errorf("%s: err = %v, want ErrPublicationNotFound", name, err)
			}
			return
		}
		if !errors.Is(err, ErrPublicationMergeRefused) {
			t.Errorf("%s: err = %v, want ErrPublicationMergeRefused", name, err)
		}
	}
	refused("missing duplicate", MergeDuplicateRequest{SurvivorPublicationID: survivor.PublicationID, Reason: "r", ActorID: "op"}, false)
	refused("missing survivor", MergeDuplicateRequest{DuplicatePublicationID: dup.PublicationID, Reason: "r", ActorID: "op"}, false)
	refused("empty reason", MergeDuplicateRequest{DuplicatePublicationID: dup.PublicationID, SurvivorPublicationID: survivor.PublicationID, ActorID: "op"}, false)
	refused("self merge", MergeDuplicateRequest{DuplicatePublicationID: dup.PublicationID, SurvivorPublicationID: dup.PublicationID, Reason: "r", ActorID: "op"}, false)
	refused("unknown duplicate", MergeDuplicateRequest{DuplicatePublicationID: "pub-doesnotexist", SurvivorPublicationID: survivor.PublicationID, Reason: "r", ActorID: "op"}, true)
	refused("non-autopaper duplicate", MergeDuplicateRequest{DuplicatePublicationID: ownerStory.PublicationID, SurvivorPublicationID: survivor.PublicationID, Reason: "r", ActorID: "op"}, false)
	refused("non-autopaper survivor", MergeDuplicateRequest{DuplicatePublicationID: dup.PublicationID, SurvivorPublicationID: ownerStory.PublicationID, Reason: "r", ActorID: "op"}, false)
	refused("different owner", MergeDuplicateRequest{DuplicatePublicationID: otherOwner.PublicationID, SurvivorPublicationID: survivor.PublicationID, Reason: "r", ActorID: "op"}, false)

	// A tombstoned duplicate is refused.
	ident, err := publicationIdentityFor("paper-owner", "doc-a")
	if err != nil {
		t.Fatal(err)
	}
	obj, err := svc.ogStore().GetObject(ctx, ident.CanonicalID)
	if err != nil {
		t.Fatal(err)
	}
	obj.Tombstone = true
	if err := svc.ogStore().PutObject(ctx, obj); err != nil {
		t.Fatal(err)
	}
	refused("tombstoned duplicate", MergeDuplicateRequest{DuplicatePublicationID: dup.PublicationID, SurvivorPublicationID: survivor.PublicationID, Reason: "r", ActorID: "op"}, false)
	// Restore it for the merge-chain checks.
	obj.Tombstone = false
	if err := svc.ogStore().PutObject(ctx, obj); err != nil {
		t.Fatal(err)
	}

	// Merge A into B, then refuse B into C (chain), B into A (cycle: A is
	// merged, not a published survivor), and C into B is allowed? no: make B
	// merged first for survivor-not-published refusal.
	if _, err := svc.MergeDuplicatePublication(ctx, MergeDuplicateRequest{
		DuplicatePublicationID: dup.PublicationID, SurvivorPublicationID: survivor.PublicationID, Reason: "same event", ActorID: "op",
	}); err != nil {
		t.Fatalf("seed merge: %v", err)
	}
	refused("chain: survivor is already a merge target", MergeDuplicateRequest{DuplicatePublicationID: survivor.PublicationID, SurvivorPublicationID: other.PublicationID, Reason: "chain", ActorID: "op"}, false)
	refused("cycle: survivor is merged", MergeDuplicateRequest{DuplicatePublicationID: other.PublicationID, SurvivorPublicationID: dup.PublicationID, Reason: "cycle", ActorID: "op"}, false)
	// A duplicate that is not the survivor of another merge can still fold
	// into the same survivor (two duplicates to one canonical story).
	if _, err := svc.MergeDuplicatePublication(ctx, MergeDuplicateRequest{
		DuplicatePublicationID: other.PublicationID, SurvivorPublicationID: survivor.PublicationID, Reason: "also same event", ActorID: "op",
	}); err != nil {
		t.Fatalf("second duplicate into the same survivor: %v", err)
	}
	// Unmerge refuses a publication that was never merged.
	neverMerged := publishStoryRevision(t, svc, "doc-d", 1, "Story D", "Body D.", nil)
	if _, err := svc.UnmergeDuplicatePublication(ctx, UnmergeDuplicateRequest{DuplicatePublicationID: neverMerged.PublicationID, ActorID: "op"}); err != nil {
		// published with no merge fields is an idempotent success
		t.Fatalf("unmerge of an unmerged published story: %v", err)
	}
	if _, err := svc.UnmergeDuplicatePublication(ctx, UnmergeDuplicateRequest{DuplicatePublicationID: "pub-doesnotexist", ActorID: "op"}); !errors.Is(err, ErrPublicationNotFound) {
		t.Fatalf("unmerge unknown err = %v, want ErrPublicationNotFound", err)
	}
}
