package platform

// Failure list for hydrating only the requested stories in
// PodcastPassageHints, written before the code:
//
//  HS1. A story the request does not name is built anyway, so an unreadable
//       one (newer or older than the requested story) fails the request.
//  HS2. An unreadable story the request does name is silently dropped instead
//       of failing the request.
//  HS3. A story whose latest version is private gets hints from its older
//       public version.
//  HS4. Unknown, malformed or withdrawn routes get hints, or cost the valid
//       routes beside them theirs; duplicate routes are answered differently
//       from one.

import (
	"context"
	"testing"
)

func podcastHintScopeFixture(t *testing.T) *vecFixture {
	t.Helper()
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	f.svc.SetAutopaperOwners([]string{"paper-owner"})
	f.emb.Override = func(string) []float32 { return basisVec(5) }
	ep := putTestEpisode(t, f.svc, "Scope Show", "Harbor", "2026-12-24T12:00:00Z")
	putTestTranscriptSegments(t, f.svc, ep, []PodcastSegment{{Start: 0, End: 30, Text: "Harbor dredging vessel arrives."}}, false)
	return f
}

// breakStory removes the latest version's manifest edge, so building the story
// is an error.
func breakStory(t *testing.T, f *vecFixture, doc string) {
	t.Helper()
	ident, err := publicationIdentityFor("paper-owner", doc)
	if err != nil {
		t.Fatal(err)
	}
	versions, err := publishedVersions(context.Background(), f.svc.ogStore(), ident.CanonicalID)
	if err != nil || len(versions) == 0 {
		t.Fatalf("versions of %s: %v %v", doc, versions, err)
	}
	if _, err := f.store.corpus().Exec(`DELETE FROM og_edges WHERE from_id = ? AND kind = 'has_manifest'`, versions[len(versions)-1].CanonicalID); err != nil {
		t.Fatal(err)
	}
}

func TestPodcastPassageHintsBuildsOnlyRequestedStories(t *testing.T) { // HS1, HS2
	f := podcastHintScopeFixture(t)
	ctx := context.Background()
	older := publishStoryRevision(t, f.svc, "doc-scope-older", 1, "Older broken", "Older body.", nil)
	wanted := publishStoryRevision(t, f.svc, "doc-scope-wanted", 1, "Wanted", "Harbor channel deepened.", nil)
	newer := publishStoryRevision(t, f.svc, "doc-scope-newer", 1, "Newer broken", "Newer body.", nil)
	f.pass(t)
	breakStory(t, f, "doc-scope-older")
	breakStory(t, f, "doc-scope-newer")

	// The unknown route makes the walk cover the whole window.
	got, err := f.svc.PodcastPassageHints(ctx, PodcastPassageHintsRequest{
		Stories: []string{wanted.RoutePath, "/pub/texture/does-not-exist"},
	})
	if err != nil {
		t.Fatalf("a story that was not requested failed the request: %v", err)
	}
	if len(got.Hints) != 1 || len(got.Hints[wanted.RoutePath]) == 0 {
		t.Fatalf("hints = %+v (unavailable %q), want only %s", got.Hints, got.Unavailable, wanted.RoutePath)
	}
	for _, route := range []string{older.RoutePath, newer.RoutePath} {
		if _, err := f.svc.PodcastPassageHints(ctx, PodcastPassageHintsRequest{Stories: []string{route}}); err == nil {
			t.Fatalf("requested unreadable story %s returned no error", route)
		}
	}
}

func TestPodcastPassageHintsRequestedRoutePrivacyAndShape(t *testing.T) { // HS3, HS4
	f := podcastHintScopeFixture(t)
	ctx := context.Background()
	good := publishStoryRevision(t, f.svc, "doc-scope-good", 1, "Good", "Harbor channel deepened.", nil)
	hidden := publishStoryRevision(t, f.svc, "doc-scope-hidden", 1, "Hidden", "Harbor v1 public.", nil)
	publishStoryRevision(t, f.svc, "doc-scope-hidden", 2, "Hidden v2", "Harbor v2 private.", nil)
	withdrawn := publishStoryRevision(t, f.svc, "doc-scope-withdrawn", 1, "Withdrawn", "Harbor withdrawn.", nil)
	f.pass(t)
	setLatestVersionManifestPrivate(t, frontFixture{svc: f.svc, store: f.store}, "doc-scope-hidden")
	ident, err := publicationIdentityFor("paper-owner", "doc-scope-withdrawn")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET metadata = jsonb_set(metadata::jsonb, '{state}', '"withdrawn"')::text WHERE canonical_id = ?`, ident.CanonicalID); err != nil {
		t.Fatal(err)
	}

	got, err := f.svc.PodcastPassageHints(ctx, PodcastPassageHintsRequest{Stories: []string{
		hidden.RoutePath, withdrawn.RoutePath, "no-slash", good.RoutePath + "/", "/pub/texture/%zz",
		good.RoutePath, "  " + good.RoutePath + "  ", good.RoutePath,
	}})
	if err != nil {
		t.Fatalf("PodcastPassageHints: %v", err)
	}
	if len(got.Hints) != 1 || len(got.Hints[good.RoutePath]) != 1 {
		t.Fatalf("hints = %+v (unavailable %q), want one hit for %s only", got.Hints, got.Unavailable, good.RoutePath)
	}
}
