package platform

// Failure list for host-internal semantic podcast passage hints (V-Host-1b),
// written before the code:
//
//  H1. PodcastPassageHints invokes the embedder, returns canonical
//      obj:choir.podcast_episode:... ids instead of bare ep-... ids, or fails
//      to sort best-first and cap at PerStory.
//  H2. Non-featured (private subscribed) podcast episodes, tombstoned
//      episodes, opinion pieces, owner-mode publications, or unknown routes
//      produce hints.
//  H3. Since/Until UTC day window filtering is ignored.
//  H4. Missing vector tables (or dropped vec_podcast_passages) return an error
//      instead of a nil error with Unavailable set.
//  H5. The HTTP handler accepts non-POST methods, non-internal guest callers,
//      unknown JSON fields, empty/oversized story lists, negative per_story,
//      malformed RFC 3339 timestamps, or until <= since.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPodcastPassageHintsStoredVectorsPrivacyAndWindow(t *testing.T) { // H1, H2, H3
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	ctx := context.Background()
	f.svc.SetAutopaperOwners([]string{"paper-owner"})

	story := publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-grid-storage", 1, "Battery grid storage expands", "Utilities deploy long-duration iron-air banks.", nil)
	opinion, err := f.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-grid-opinion", SourceRevisionID: "doc-grid-opinion-rev-1", RevisionNumber: 1,
		Title: "Opinion on iron-air storage", Content: "Iron-air opinion essay.",
		RequestedBy: "paper-owner", PublishMode: PublishModeOpinion, AuthorLabel: "Editorial Desk",
	})
	if err != nil {
		t.Fatalf("publish opinion: %v", err)
	}
	ownerPub := publishAs(t, f.svc, "paper-owner", PublishModeOwner, "doc-grid-owner", 1, "Owner storage memo", "Private iron-air note.", nil)

	// Featured live episode (matching vector), featured tombstoned episode, and private unfeatured episode.
	epPub := putTestEpisode(t, f.svc, "Grid Radio", "Storage Boom", "2026-12-24T12:00:00Z")
	putTestTranscriptSegments(t, f.svc, epPub, []PodcastSegment{
		{Start: 10, End: 42, Text: "Long-duration iron-air batteries anchor the substation."},
	}, false)
	epLower := putTestEpisode(t, f.svc, "Grid Radio", "Storage Partial", "2026-12-24T12:00:00Z")
	putTestTranscriptSegments(t, f.svc, epLower, []PodcastSegment{
		{Start: 50, End: 82, Text: "Long-duration iron-air partial storage update."},
	}, false)
	epTomb := putTestEpisode(t, f.svc, "Grid Radio", "Deleted Storage", "2026-12-24T12:00:00Z")
	putTestTranscriptSegments(t, f.svc, epTomb, []PodcastSegment{
		{Start: 5, End: 35, Text: "Iron-air storage remarks later removed."},
	}, false)
	epPriv := setPrivatePodcastEpisode(t, f.svc, "Private Grid", "Secret Battery", []PodcastSegment{
		{Start: 15, End: 45, Text: "Subscriber-only iron-air battery briefing."},
	})

	f.emb.Override = func(input string) []float32 {
		switch {
		case strings.Contains(input, "partial storage"):
			v := basisVec(5)
			s := float32(math.Sqrt(0.5))
			v[5], v[13] = s, s
			return v
		case strings.Contains(input, "iron-air"),
			strings.Contains(input, "Battery grid"),
			strings.Contains(input, "Opinion on iron-air"),
			strings.Contains(input, "Owner storage"):
			return basisVec(5)
		default:
			return basisVec(13)
		}
	}
	f.pass(t)

	// Tombstone epTomb after embedding so query-time filtering must exclude it too.
	og, err := f.svc.podcastStore()
	if err != nil {
		t.Fatal(err)
	}
	epTombCanon, err := podcastCanonical(ogKindPodcastEpisode, epTomb.EpisodeID)
	if err != nil {
		t.Fatal(err)
	}
	tombObj, err := og.GetObject(ctx, epTombCanon)
	if err != nil {
		t.Fatal(err)
	}
	tombObj.Tombstone = true
	if err := og.PutObject(corpusdWriter(ctx), tombObj); err != nil {
		t.Fatal(err)
	}

	// Pin the embedder down and count calls: PodcastPassageHints must never call it.
	f.emb.Down.Store(true)
	callsBefore := f.emb.Calls.Load()
	got, err := f.svc.PodcastPassageHints(ctx, PodcastPassageHintsRequest{
		Stories:  []string{story.RoutePath, opinion.RoutePath, ownerPub.RoutePath, "/pub/texture/does-not-exist"},
		Since:    "2026-12-23T00:00:00Z",
		Until:    "2026-12-25T00:00:00Z",
		PerStory: 5,
	})
	if err != nil {
		t.Fatalf("PodcastPassageHints: %v", err)
	}
	if diff := f.emb.Calls.Load() - callsBefore; diff != 0 {
		t.Fatalf("PodcastPassageHints called embedder %d times, want 0", diff)
	}
	if got.Unavailable != "" {
		t.Fatalf("unexpected Unavailable: %q", got.Unavailable)
	}
	if len(got.Hints[opinion.RoutePath]) != 0 {
		t.Fatalf("opinion piece received hints: %+v", got.Hints[opinion.RoutePath])
	}
	if len(got.Hints[ownerPub.RoutePath]) != 0 {
		t.Fatalf("owner publication received hints: %+v", got.Hints[ownerPub.RoutePath])
	}
	if len(got.Hints["/pub/texture/does-not-exist"]) != 0 {
		t.Fatalf("unknown route received hints: %+v", got.Hints["/pub/texture/does-not-exist"])
	}
	hints := got.Hints[story.RoutePath]
	if len(hints) != 2 {
		t.Fatalf("story hints = %+v, want 2 featured live hits (%s and %s)", hints, epPub.EpisodeID, epLower.EpisodeID)
	}
	if hints[0].EpisodeID != epPub.EpisodeID || hints[1].EpisodeID != epLower.EpisodeID {
		t.Fatalf("hints order = [%s (%.3f), %s (%.3f)], want [%s, %s] best-first",
			hints[0].EpisodeID, hints[0].Score, hints[1].EpisodeID, hints[1].Score, epPub.EpisodeID, epLower.EpisodeID)
	}
	if hints[0].Score <= hints[1].Score {
		t.Fatalf("expected strictly descending scores, got %.4f <= %.4f", hints[0].Score, hints[1].Score)
	}
	for _, h := range hints {
		if strings.HasPrefix(h.EpisodeID, "obj:") {
			t.Fatalf("hint returned canonical id %q instead of bare episode id", h.EpisodeID)
		}
		if h.EpisodeID == epPriv.EpisodeID || h.EpisodeID == epTomb.EpisodeID {
			t.Fatalf("ineligible episode leaked into hints: %+v", hints)
		}
	}
	// PerStory: 1 caps to the top-scoring featured passage only.
	capped, err := f.svc.PodcastPassageHints(ctx, PodcastPassageHintsRequest{
		Stories:  []string{story.RoutePath},
		Since:    "2026-12-23T00:00:00Z",
		Until:    "2026-12-25T00:00:00Z",
		PerStory: 1,
	})
	if err != nil {
		t.Fatalf("PodcastPassageHints PerStory=1: %v", err)
	}
	if gotCap := capped.Hints[story.RoutePath]; len(gotCap) != 1 || gotCap[0].EpisodeID != epPub.EpisodeID {
		t.Fatalf("PerStory=1 hints = %+v, want only top hit %s", gotCap, epPub.EpisodeID)
	}

	// Out-of-window day filter excludes the 2026-12-24 passage.
	outside, err := f.svc.PodcastPassageHints(ctx, PodcastPassageHintsRequest{
		Stories: []string{story.RoutePath},
		Since:   "2026-12-20T00:00:00Z",
		Until:   "2026-12-22T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("PodcastPassageHints outside window: %v", err)
	}
	if len(outside.Hints[story.RoutePath]) != 0 {
		t.Fatalf("outside day window returned hints: %+v", outside.Hints[story.RoutePath])
	}
}

func TestPodcastPassageHintsDegradesWhenPodcastVectorsMissing(t *testing.T) { // H4
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	ctx := context.Background()
	f.svc.SetAutopaperOwners([]string{"paper-owner"})
	story := publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-missing-vpp", 1, "Port dredging begins", "Harbor channel deepened.", nil)
	ep := putTestEpisode(t, f.svc, "Port Show", "Dredging", "2026-12-24T00:00:00Z")
	putTestTranscriptSegments(t, f.svc, ep, []PodcastSegment{{Start: 0, End: 30, Text: "Harbor dredging vessel arrives."}}, false)
	f.pass(t)

	if _, err := f.store.corpus().Exec(`DROP TABLE vec_podcast_passages`); err != nil {
		t.Fatalf("drop vec_podcast_passages: %v", err)
	}
	got, err := f.svc.PodcastPassageHints(ctx, PodcastPassageHintsRequest{Stories: []string{story.RoutePath}})
	if err != nil {
		t.Fatalf("missing vec_podcast_passages returned error: %v", err)
	}
	if got.Unavailable == "" {
		t.Fatalf("expected Unavailable to be set when vec_podcast_passages is missing: %+v", got)
	}
}

func TestPodcastPassageHintsHandlerRefusalsAndValidation(t *testing.T) { // H5
	f := newFrontFixture(t)
	h := NewHandler(f.svc)
	call := func(method, body string, internal bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, PodcastPassageHintsPath, strings.NewReader(body))
		if internal {
			req.RemoteAddr = "127.0.0.1:40000"
			req.Header.Set("X-Internal-Caller", "true")
		} else {
			req.RemoteAddr = "10.200.0.9:4444"
		}
		rec := httptest.NewRecorder()
		h.HandlePodcastPassageHints(rec, req)
		return rec
	}
	if rec := call(http.MethodGet, `{"stories":["/pub/texture/a"]}`, true); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET = %d, want 405", rec.Code)
	}
	if rec := call(http.MethodPost, `{"stories":["/pub/texture/a"]}`, false); rec.Code != http.StatusForbidden {
		t.Fatalf("guest POST = %d, want 403", rec.Code)
	}
	tooMany := make([]string, podcastMaxHintStoriesPerRequest+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("/pub/texture/s-%d", i)
	}
	tooManyJSON, _ := json.Marshal(map[string]any{"stories": tooMany})
	for _, body := range []string{
		`{}`,
		`{"stories":[]}`,
		`{"stories":[""]}`,
		string(tooManyJSON),
		`{"stories":["/pub/texture/a"],"per_story":-1}`,
		`{"stories":["/pub/texture/a"],"since":"not-a-time"}`,
		`{"stories":["/pub/texture/a"],"until":"not-a-time"}`,
		`{"stories":["/pub/texture/a"],"since":"2026-12-25T00:00:00Z","until":"2026-12-25T00:00:00Z"}`,
		`{"stories":["/pub/texture/a"],"since":"2026-12-26T00:00:00Z","until":"2026-12-25T00:00:00Z"}`,
		`{"stories":["/pub/texture/a"],"extra":1}`,
	} {
		if rec := call(http.MethodPost, body, true); rec.Code != http.StatusBadRequest {
			t.Fatalf("POST %s = %d %s, want 400", body, rec.Code, rec.Body)
		}
	}
	// Valid request on a store without vectors degrades gracefully with HTTP 200 and Unavailable.
	if _, err := f.svc.PodcastPassageHints(context.Background(), PodcastPassageHintsRequest{
		Stories: []string{"/pub/texture/a"},
		Since:   time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC).Format(time.RFC3339),
	}); errors.Is(err, ErrPodcastInvalid) {
		t.Fatalf("valid request rejected: %v", err)
	}
	rec := call(http.MethodPost, `{"stories":["/pub/texture/a"]}`, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid POST = %d %s, want 200", rec.Code, rec.Body)
	}
}
