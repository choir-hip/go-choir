package platform

// Failure list for Wave V-Host-2b (host-only vector reader integrations,
// written before the code):
//
//  F1. SearchPublishedPieces:
//      - A semantic query with zero overlapping words fails to find a matching
//        published Autopaper story or opinion piece via vec_story_passages.
//      - A combined BM25 + vector hit does not rank ahead of a single-half hit.
//      - An owner-mode publication or withdrawn/tombstoned publication leaks
//        through the vector half.
//      - An unavailable embedder/vector index fails the search instead of
//        degrading to BM25-only.
//      - An empty query invokes the embedder.
//
//  F2. AskPublished / AskPublishedFor:
//      - The query is embedded more than once across stories, takes, podcast
//        clips, and podcast passages.
//      - Deleted, yanked, or drill takes appear; PublisherKey leaks in JSON;
//        blocked publishers or reported takes leak for callerKey.
//      - Non-featured (private subscribed) podcast feeds or tombstoned podcast
//        objects appear in podcast_clips or podcast_passages.
//      - A podcast passage snippet exceeds 280 runes or lacks a canonical
//        podcast:ep:<id>#t=<startMs>-<endMs> handle; clip lacks podcast:clip:.
//      - Unavailable/empty takes or podcast tables fail AskPublished or
//        downgrade out.Vector when the story vector half succeeded.
//
//  F3. storiesNearVersion & RelatedStories:
//      - storiesNearVersion returns neighbours when called on an owner-mode
//        version (must return empty, matching CorpusNear).
//      - RelatedStories invokes the embedder or fails to surface related
//        featured podcast clips/passages from stored story passage vectors.
//      - Non-featured podcast feeds appear in RelatedStories even with
//        identical vectors.
//      - Below-threshold podcast hits or absent podcast tables populate
//        PodcastClips / PodcastPassages instead of omitting them.
//
//  F4. SearchPublished (/api/platform/retrieval/search):
//      - Loses public auto, opinion, or owner-mode publications (freshly
//        published with no embedder or found semantically via vectors).
//      - Leaks unlisted, private, withdrawn, or tombstoned publications.
//      - Drops RetrievalSearchResult fields or falls back to scanning
//        publishedPieceScanMax rows on steady-state queries.
//
//  F5. ReadPublishedPodcast exact rational duration bounds (in
//      podcast_citable_test.go): float64 subtraction falsely rejects exact
//      5.000s / 900.000s spans or admits out-of-bounds sub-ms spans.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func basisVec(idx int) []float32 {
	v := make([]float32, embedder.Dim)
	v[idx%embedder.Dim] = 1
	return v
}

func makeTakeVector(t *testing.T, svc *Service, user, transcript string, extra int) *Take {
	t.Helper()
	audio := takeFixtureAudio(10, extra)
	in := takeIn(user, audio, 10)
	in.Transcript = transcript
	take, err := svc.PublishTake(context.Background(), in)
	if err != nil {
		t.Fatalf("PublishTake: %v", err)
	}
	return take
}

func setPrivatePodcastEpisode(t *testing.T, svc *Service, show, title string, segs []PodcastSegment) PodcastEpisode {
	t.Helper()
	ctx := context.Background()
	feed := "https://private.example/feed-" + strings.ReplaceAll(show, " ", "-") + ".xml"
	if _, err := svc.ReportPodcastFeeds(ctx, "listener-priv", PodcastFeedsRequest{
		Feeds: []PodcastFeedReport{{FeedURL: feed, Title: show}},
	}); err != nil {
		t.Fatalf("ReportPodcastFeeds: %v", err)
	}
	guid := show + "-" + title
	if _, _, _, err := svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{{
		FeedURL: feed, GUID: guid, Show: show, Title: title,
		Published: "2026-12-24T00:00:00Z", DurationSeconds: 600,
		EnclosureURL: "https://private.example/ep.mp3",
	}}); err != nil {
		t.Fatalf("RecordPodcastEpisodes: %v", err)
	}
	epID := PodcastEpisodeID(feed, guid)
	if _, _, err := svc.PutPodcastTranscript(ctx, PodcastTranscript{
		EpisodeID: epID, Engine: "test", AudioSeconds: 600, FileSeconds: 600, Segments: segs,
	}); err != nil {
		t.Fatalf("PutPodcastTranscript: %v", err)
	}
	og, err := svc.podcastStore()
	if err != nil {
		t.Fatal(err)
	}
	ep, err := svc.getPodcastEpisode(ctx, og, epID)
	if err != nil || ep == nil {
		t.Fatalf("private episode %s: %v %v", epID, ep, err)
	}
	return *ep
}

func TestSearchPublishedPiecesVectorFusionAndPrivacy(t *testing.T) { // F1
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	ctx := context.Background()
	f.svc.SetAutopaperOwners([]string{"paper-owner"})

	// Semantic-only match (zero word overlap with query "maritime blockade").
	publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-sem", 1, "Port congestion alert", "Container vessels queued outside the strait after storms.", nil)
	// Both BM25 and vector match (should outrank single-half hits).
	publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-both", 1, "Maritime blockade bulletin", "A maritime blockade halted tanker departures.", nil)
	// BM25-only match (orthogonal vector).
	publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-kw", 1, "Maritime customs", "Routine maritime customs paperwork updated.", nil)
	// Opinion piece matched semantically.
	if _, err := f.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-op", SourceRevisionID: "doc-op-rev-1", RevisionNumber: 1,
		Title: "Strait commentary", Content: "Opinion on strait logistics and rerouting.",
		RequestedBy: "paper-owner", PublishMode: PublishModeOpinion, AuthorLabel: "Editorial Desk",
	}); err != nil {
		t.Fatal(err)
	}
	// Owner-mode publication (must NEVER appear even with matching vector).
	publishAs(t, f.svc, "paper-owner", PublishModeOwner, "doc-owner", 1, "Owner harbor note", "Private owner mode note about port shipping.", nil)
	// Withdrawn story (must NEVER appear even with vector still present).
	publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-gone", 1, "Withdrawn shipping report", "Vessels stranded outside the canal.", nil)

	f.emb.Override = func(input string) []float32 {
		switch {
		case strings.Contains(input, "maritime blockade"):
			return basisVec(1)
		case strings.Contains(input, "Container vessels queued"):
			return basisVec(1)
		case strings.Contains(input, "tanker departures"):
			return basisVec(1)
		case strings.Contains(input, "strait logistics"):
			return basisVec(1)
		case strings.Contains(input, "Owner harbor note"):
			return basisVec(1)
		case strings.Contains(input, "Vessels stranded"):
			return basisVec(1)
		case strings.Contains(input, "customs paperwork"):
			return basisVec(5)
		default:
			return basisVec(9)
		}
	}
	f.pass(t)

	goneIdent, err := publicationIdentityFor("paper-owner", "doc-gone")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET metadata = jsonb_set(metadata::jsonb, '{state}', '"withdrawn"')::text WHERE canonical_id = ?`, goneIdent.CanonicalID); err != nil {
		t.Fatal(err)
	}

	// Empty query must not invoke the embedder.
	callsBefore := f.emb.Calls.Load()
	recent, err := f.svc.SearchPublishedPieces(ctx, "   ", 10)
	if err != nil {
		t.Fatal(err)
	}
	if f.emb.Calls.Load() != callsBefore {
		t.Fatalf("empty query invoked embedder (%d -> %d)", callsBefore, f.emb.Calls.Load())
	}
	if len(recent.Pieces) == 0 {
		t.Fatalf("expected recent pieces for empty query")
	}

	res, err := f.svc.SearchPublishedPieces(ctx, "maritime blockade", 10)
	if err != nil {
		t.Fatal(err)
	}
	titles := pieceTitles(res)
	if len(titles) == 0 || titles[0] != "Maritime blockade bulletin" {
		t.Fatalf("want combined BM25+vector hit first, got %v", titles)
	}
	seen := map[string]bool{}
	for _, title := range titles {
		seen[title] = true
	}
	if !seen["Port congestion alert"] {
		t.Fatalf("semantic-only story missing from %v", titles)
	}
	if !seen["Strait commentary"] {
		t.Fatalf("semantic-only opinion piece missing from %v", titles)
	}
	if seen["Owner harbor note"] {
		t.Fatalf("owner-mode publication leaked into SearchPublishedPieces: %v", titles)
	}
	if seen["Withdrawn shipping report"] {
		t.Fatalf("withdrawn publication leaked into SearchPublishedPieces: %v", titles)
	}

	// Embedder down degrades cleanly to BM25-only without error.
	f.emb.Down.Store(true)
	degraded, err := f.svc.SearchPublishedPieces(ctx, "maritime", 10)
	if err != nil {
		t.Fatalf("embedder down returned error: %v", err)
	}
	if len(pieceTitles(degraded)) == 0 {
		t.Fatalf("expected BM25 fallback results when embedder is down")
	}
}

func TestAskPublishedSingleEmbedMultiCorpusAndPrivacy(t *testing.T) { // F2
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	ctx := context.Background()
	f.svc.SetAutopaperOwners([]string{"paper-owner"})

	story := publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-semiconductor", 1, "Chip fab expansion", "New lithography lines open next quarter.", nil)
	publishAs(t, f.svc, "paper-owner", PublishModeOwner, "doc-owner-chip", 1, "Owner chip memo", "Owner-only chip essay.", nil)

	// Takes: one allowed live, one blocked publisher, one reported, one deleted.
	takeOK := makeTakeVector(t, f.svc, "speaker-ok", "Foundry capacity will tighten this winter.", 1)
	takeBlocked := makeTakeVector(t, f.svc, "speaker-blocked", "Blocked speaker foundry comment.", 2)
	takeReported := makeTakeVector(t, f.svc, "speaker-reported", "Reported speaker foundry comment.", 3)
	takeDeleted := makeTakeVector(t, f.svc, "speaker-deleted", "Deleted speaker foundry comment.", 4)

	// Featured podcast episode + long segment (>280 runes) + clip.
	longSeg := strings.Repeat("Wafer yields climbed steadily across both plants. ", 12)
	epPub := putTestEpisode(t, f.svc, "Silicon Radio", "Fab Update", "2026-12-24T00:00:00Z")
	putTestTranscriptSegments(t, f.svc, epPub, []PodcastSegment{
		{Start: 12.5, End: 45.2, Text: longSeg},
	}, false)
	if _, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{{
		StoryRoute: story.RoutePath, EpisodeID: epPub.EpisodeID,
		Start: 12.5, End: 45.2, Quote: "Wafer yields climbed steadily across both plants.", Support: 0.92,
	}}); err != nil {
		t.Fatalf("PutPodcastClips(featured): %v", err)
	}

	// Private unfeatured subscribed podcast episode + passage.
	epPriv := setPrivatePodcastEpisode(t, f.svc, "Private Silicon", "Secret Fab", []PodcastSegment{
		{Start: 5, End: 30, Text: "Private subscriber wafer commentary."},
	})

	f.emb.Override = func(input string) []float32 {
		switch {
		case strings.Contains(input, "lithography"),
			strings.Contains(input, "semiconductor outlook"),
			strings.Contains(input, "foundry"),
			strings.Contains(input, "Foundry"),
			strings.Contains(input, "Wafer yields"),
			strings.Contains(input, "Private subscriber wafer"),
			strings.Contains(input, "Owner chip memo"):
			return basisVec(3)
		default:
			return basisVec(11)
		}
	}
	f.pass(t)

	// Delete one take and remove its vector (also verify deleted take is filtered even before sweep).
	if err := f.svc.DeleteTake(ctx, takeDeleted.TakeID, types.TakePublisherKey("speaker-deleted")); err != nil {
		t.Fatalf("DeleteTake: %v", err)
	}

	callerKey := types.TakePublisherKey("listener-1")
	if _, err := f.svc.BlockTakePublisher(ctx, TakeBlockIn{TakeID: takeBlocked.TakeID, CallerKey: callerKey}); err != nil {
		t.Fatalf("BlockTakePublisher: %v", err)
	}
	if _, err := f.svc.ReportTake(ctx, TakeReportIn{TakeID: takeReported.TakeID, ReporterKey: callerKey, Reason: "spam"}); err != nil {
		t.Fatalf("ReportTake: %v", err)
	}

	// Verify exactly 1 Embed call across all four corpora!
	callsBefore := f.emb.Calls.Load()
	got, err := f.svc.AskPublishedFor(ctx, "semiconductor outlook", 10, callerKey)
	if err != nil {
		t.Fatalf("AskPublishedFor: %v", err)
	}
	callsAfter := f.emb.Calls.Load()
	if callsAfter-callsBefore != 1 {
		t.Fatalf("AskPublishedFor made %d embed calls, want exactly 1", callsAfter-callsBefore)
	}
	if got.Vector != "answered" {
		t.Fatalf("out.Vector = %q, want answered", got.Vector)
	}

	// Stories: chip fab present, owner essay absent.
	if askByTitle(got, "Chip fab expansion") == nil {
		t.Fatalf("expected story in AskPublishedFor: %v", askTitles(got))
	}
	if askByTitle(got, "Owner chip memo") != nil {
		t.Fatalf("owner-mode essay leaked into AskPublishedFor: %v", askTitles(got))
	}

	// Takes: only takeOK; blocked, reported, deleted excluded; zero PublisherKey in JSON.
	if len(got.Takes) != 1 || got.Takes[0].TakeID != takeOK.TakeID {
		t.Fatalf("got.Takes = %+v, want only %s", got.Takes, takeOK.TakeID)
	}
	rawJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(rawJSON)
	for _, secret := range []string{
		types.TakePublisherKey("speaker-ok"),
		types.TakePublisherKey("speaker-blocked"),
		types.TakePublisherKey("speaker-reported"),
		types.TakePublisherKey("speaker-deleted"),
		epPriv.EpisodeID,
		"Private subscriber wafer",
	} {
		if strings.Contains(raw, secret) {
			t.Fatalf("AskPublishedFor JSON leaked %q", secret)
		}
	}

	// Podcast clip: featured clip with canonical podcast:clip: handle.
	if len(got.PodcastClips) != 1 || got.PodcastClips[0].EpisodeID != epPub.EpisodeID {
		t.Fatalf("got.PodcastClips = %+v, want 1 featured clip from %s", got.PodcastClips, epPub.EpisodeID)
	}
	if !strings.HasPrefix(got.PodcastClips[0].Handle, "podcast:clip:") {
		t.Fatalf("clip handle = %q, want podcast:clip:...", got.PodcastClips[0].Handle)
	}

	// Podcast passage: featured episode only, bounded snippet <= 280 runes, canonical podcast:ep: handle.
	if len(got.PodcastPassages) != 1 || got.PodcastPassages[0].EpisodeID != epPub.EpisodeID {
		t.Fatalf("got.PodcastPassages = %+v, want 1 featured passage from %s", got.PodcastPassages, epPub.EpisodeID)
	}
	p := got.PodcastPassages[0]
	if utf8.RuneCountInString(p.Snippet) > podcastQuoteMaxRunes {
		t.Fatalf("passage snippet exceeds %d runes: %d", podcastQuoteMaxRunes, utf8.RuneCountInString(p.Snippet))
	}
	wantPrefix := "podcast:ep:" + epPub.EpisodeID + "#t="
	if !strings.HasPrefix(p.Handle, wantPrefix) {
		t.Fatalf("passage handle = %q, want prefix %q", p.Handle, wantPrefix)
	}

	// Invalid callerKey is rejected like ListTakesFor / TakeBlockedPublishers.
	if _, err := f.svc.AskPublishedFor(ctx, "semiconductor outlook", 10, "not-a-hex-key"); err == nil {
		t.Fatalf("expected invalid callerKey to be refused")
	}

	// Dropping the podcast tables must NOT fail AskPublished or downgrade out.Vector.
	if _, err := f.store.corpus().Exec(`DROP TABLE vec_podcast_clips, vec_podcast_passages, vec_takes`); err != nil {
		t.Fatal(err)
	}
	isolated, err := f.svc.AskPublished(ctx, "semiconductor outlook", 10)
	if err != nil {
		t.Fatalf("AskPublished failed when extra vector tables dropped: %v", err)
	}
	if isolated.Vector != "answered" {
		t.Fatalf("extra vector tables failure downgraded out.Vector to %q", isolated.Vector)
	}
	if len(isolated.Takes) != 0 || len(isolated.PodcastClips) != 0 || len(isolated.PodcastPassages) != 0 {
		t.Fatalf("expected empty extra slices when tables absent: %+v", isolated)
	}
}

func TestRelatedStoriesOwnerModeAndFeaturedPodcastsZeroEmbed(t *testing.T) { // F3
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	ctx := context.Background()
	f.svc.SetAutopaperOwners([]string{"paper-owner"})

	story := publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-grid", 1, "Grid battery surge", "Utilities installed record lithium storage capacity.", nil)
	publishAs(t, f.svc, "paper-owner", PublishModeOwner, "doc-grid-owner", 1, "Owner grid note", "Owner storage commentary.", nil)
	publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-other", 1, "Wheat harvest", "Grain shipments rose across the plains.", nil)

	epPub := putTestEpisode(t, f.svc, "Energy Weekly", "Battery Boom", "2026-12-24T00:00:00Z")
	putTestTranscriptSegments(t, f.svc, epPub, []PodcastSegment{
		{Start: 0, End: 30, Text: strings.Repeat("Lithium storage projects doubled this year. ", 10)},
	}, false)
	if _, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{{
		StoryRoute: story.RoutePath, EpisodeID: epPub.EpisodeID,
		Start: 0, End: 30, Quote: "Lithium storage projects doubled this year.", Support: 0.9,
	}}); err != nil {
		t.Fatal(err)
	}
	// Private unfeatured episode with identical vector must NEVER appear.
	epPriv := setPrivatePodcastEpisode(t, f.svc, "Private Energy", "Hidden Battery", []PodcastSegment{
		{Start: 0, End: 20, Text: "Private lithium storage briefing."},
	})

	f.emb.Override = func(input string) []float32 {
		switch {
		case strings.Contains(input, "lithium"), strings.Contains(input, "Lithium"), strings.Contains(input, "Owner grid note"):
			return basisVec(4)
		default:
			return basisVec(12)
		}
	}
	f.pass(t)

	// Owner-mode version passed directly to storiesNearVersion returns empty.
	ownerIdent, err := publicationIdentityFor("paper-owner", "doc-grid-owner")
	if err != nil {
		t.Fatal(err)
	}
	ownerVs, err := publishedVersions(ctx, f.og, ownerIdent.CanonicalID)
	if err != nil || len(ownerVs) == 0 {
		t.Fatalf("owner versions: %v %v", ownerVs, err)
	}
	nearOwner, err := f.store.storiesNearVersion(ctx, ownerVs[len(ownerVs)-1].CanonicalID, 10)
	if err != nil {
		t.Fatalf("storiesNearVersion(owner): %v", err)
	}
	if len(nearOwner) != 0 {
		t.Fatalf("storiesNearVersion(owner) returned %+v, want empty", nearOwner)
	}

	// RelatedStories surfaces featured podcast clip & passage with ZERO embedder calls.
	callsBefore := f.emb.Calls.Load()
	rel, err := f.svc.RelatedStories(ctx, story.RoutePath, 10)
	if err != nil {
		t.Fatalf("RelatedStories: %v", err)
	}
	if f.emb.Calls.Load() != callsBefore {
		t.Fatalf("RelatedStories called embedder (%d -> %d)", callsBefore, f.emb.Calls.Load())
	}
	if len(rel.PodcastClips) != 1 || rel.PodcastClips[0].EpisodeID != epPub.EpisodeID {
		t.Fatalf("rel.PodcastClips = %+v, want featured clip for %s", rel.PodcastClips, epPub.EpisodeID)
	}
	if len(rel.PodcastPassages) != 1 || rel.PodcastPassages[0].EpisodeID != epPub.EpisodeID {
		t.Fatalf("rel.PodcastPassages = %+v, want featured passage for %s", rel.PodcastPassages, epPub.EpisodeID)
	}
	if utf8.RuneCountInString(rel.PodcastPassages[0].Snippet) > podcastQuoteMaxRunes {
		t.Fatalf("related passage snippet exceeds %d runes", podcastQuoteMaxRunes)
	}
	raw, _ := json.Marshal(rel)
	if strings.Contains(string(raw), epPriv.EpisodeID) || strings.Contains(string(raw), "Private lithium storage") {
		t.Fatalf("RelatedStories leaked non-featured podcast feed: %s", string(raw))
	}

	// Unrelated story (orthogonal vector) omits PodcastClips & PodcastPassages.
	otherIdent, _ := publicationIdentityFor("paper-owner", "doc-other")
	otherObj, _ := f.og.GetObject(ctx, otherIdent.CanonicalID)
	var otherMeta struct {
		RoutePath string `json:"route_path"`
	}
	_ = json.Unmarshal(otherObj.Metadata, &otherMeta)
	relOther, err := f.svc.RelatedStories(ctx, otherMeta.RoutePath, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(relOther.PodcastClips) != 0 || len(relOther.PodcastPassages) != 0 {
		t.Fatalf("unrelated story got podcasts: clips=%+v passages=%+v", relOther.PodcastClips, relOther.PodcastPassages)
	}
	rawOther, _ := json.Marshal(relOther)
	if strings.Contains(string(rawOther), `"podcast_clips"`) || strings.Contains(string(rawOther), `"podcast_passages"`) {
		t.Fatalf("empty podcast fields were not omitted: %s", string(rawOther))
	}
}

func TestSearchPublishedUsesIndexesAndVectorsAndExcludesPrivate(t *testing.T) { // F4
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	ctx := context.Background()
	f.svc.SetAutopaperOwners([]string{"paper-owner"})

	publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-auto", 1, "Transit expansion", "New subway tunnels opened downtown.", nil)
	if _, err := f.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-opinion", SourceRevisionID: "doc-opinion-rev-1", RevisionNumber: 1,
		Title: "Subway oped", Content: "Commentary on urban rail financing.",
		RequestedBy: "paper-owner", PublishMode: PublishModeOpinion, AuthorLabel: "Editorial Desk",
	}); err != nil {
		t.Fatal(err)
	}
	publishAs(t, f.svc, "paper-owner", PublishModeOwner, "doc-owner", 1, "Owner transit note", "Fresh owner public note with unique-fresh-token.", nil)
	publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-withdrawn", 1, "Withdrawn subway", "Withdrawn transit story with unique-withdrawn-token.", nil)

	// Unlisted and private publications must NEVER appear.
	if _, err := f.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: "owner-x", SourceDocID: "doc-unlisted", SourceRevisionID: "r1", RevisionNumber: 1,
		Title: "Unlisted subway", Content: "Secret unlisted-subway-token content.",
		AccessPolicy: json.RawMessage(`{"visibility":"unlisted","route":"public"}`),
		RequestedBy:  "owner-x",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: "owner-x", SourceDocID: "doc-private", SourceRevisionID: "r1", RevisionNumber: 1,
		Title: "Private subway", Content: "Secret private-subway-token content.",
		AccessPolicy: json.RawMessage(`{"visibility":"private","route":"public"}`),
		RequestedBy:  "owner-x",
	}); err != nil {
		t.Fatal(err)
	}

	// Withdraw doc-withdrawn.
	wIdent, _ := publicationIdentityFor("paper-owner", "doc-withdrawn")
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET metadata = jsonb_set(metadata::jsonb, '{state}', '"withdrawn"')::text WHERE canonical_id = ?`, wIdent.CanonicalID); err != nil {
		t.Fatal(err)
	}

	// Fresh owner publication must be found immediately WITHOUT running vector pass or embedder.
	f.emb.Down.Store(true)
	fresh, err := f.svc.SearchPublished(ctx, "unique-fresh-token")
	if err != nil {
		t.Fatalf("SearchPublished(fresh owner): %v", err)
	}
	if len(fresh.Results) != 1 || fresh.Results[0].Title != "Owner transit note" || fresh.Results[0].SpanID == "" || fresh.Results[0].SourceID == "" {
		t.Fatalf("fresh owner result = %+v", fresh.Results)
	}

	// Unlisted/private/withdrawn must never leak.
	for _, tok := range []string{"unlisted-subway-token", "private-subway-token", "unique-withdrawn-token"} {
		res, err := f.svc.SearchPublished(ctx, tok)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Results) != 0 {
			t.Fatalf("SearchPublished(%q) leaked %+v", tok, res.Results)
		}
	}

	// Semantic search also finds public owner-mode Textures via vecStoryEligibleSQL.
	f.emb.Down.Store(false)
	f.emb.Override = func(input string) []float32 {
		switch {
		case strings.Contains(input, "commuter rail query"),
			strings.Contains(input, "subway tunnels"),
			strings.Contains(input, "Owner transit note"):
			return basisVec(7)
		default:
			return basisVec(13)
		}
	}
	f.pass(t)
	sem, err := f.svc.SearchPublished(ctx, "commuter rail query")
	if err != nil {
		t.Fatalf("SearchPublished(semantic): %v", err)
	}
	seenTitles := map[string]bool{}
	for _, r := range sem.Results {
		seenTitles[r.Title] = true
		if r.PublicationID == "" || r.PublicationVersionID == "" || r.RoutePath == "" || r.ContentHash == "" {
			t.Fatalf("missing required RetrievalSearchResult fields: %+v", r)
		}
	}
	if !seenTitles["Transit expansion"] || !seenTitles["Owner transit note"] {
		t.Fatalf("semantic SearchPublished missing expected public pubs: %+v", seenTitles)
	}
	if seenTitles["Unlisted subway"] || seenTitles["Private subway"] || seenTitles["Withdrawn subway"] {
		t.Fatalf("semantic SearchPublished leaked non-public pubs: %+v", seenTitles)
	}

	// Steady-state query must work even if publishedPieceScanMax is tiny (proves no 2000-row linear scan).
	// Disable embedder so only exact/indexed matching runs (avoids default basisVec collision).
	f.emb.Down.Store(true)
	oldMax := publishedPieceScanMax
	publishedPieceScanMax = 0
	t.Cleanup(func() { publishedPieceScanMax = oldMax })
	noScan, err := f.svc.SearchPublished(ctx, "unique-fresh-token")
	if err != nil || len(noScan.Results) != 1 || noScan.Results[0].Title != "Owner transit note" {
		t.Fatalf("SearchPublished depended on scanPublicationRows: err=%v res=%+v", err, noScan)
	}
}

func TestRelatedStoriesPodcastsNeverServedStaleFromCache(t *testing.T) { // R1 (Seat 1 B1)
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	ctx := context.Background()
	f.svc.SetAutopaperOwners([]string{"paper-owner"})

	story := publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-cache-story", 1, "Port strike update", "Dockworkers paused crane operations across Pier 4.", nil)
	ep := putTestEpisode(t, f.svc, "Harbor Show", "Strike Special", "2026-12-24T00:00:00Z")
	putTestTranscriptSegments(t, f.svc, ep, []PodcastSegment{
		{Start: 0, End: 25, Text: "Dockworkers paused crane operations across Pier 4 today."},
	}, false)
	if _, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{{
		StoryRoute: story.RoutePath, EpisodeID: ep.EpisodeID,
		Start: 0, End: 25, Quote: "Dockworkers paused crane operations across Pier 4 today.", Support: 0.9,
	}}); err != nil {
		t.Fatal(err)
	}

	f.emb.Override = func(input string) []float32 { return basisVec(6) }
	f.pass(t)

	// Warm related cache: both story and podcasts are returned.
	first, err := f.svc.RelatedStories(ctx, story.RoutePath, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.PodcastClips) != 1 || len(first.PodcastPassages) != 1 {
		t.Fatalf("initial related podcasts: clips=%d passages=%d, want 1 and 1", len(first.PodcastClips), len(first.PodcastPassages))
	}

	// Unfeature feed within the 5-minute related TTL: cache hit MUST NOT leak podcasts.
	if _, err := f.svc.SetPodcastFeedsListed(ctx, []PodcastFeedListing{{FeedURL: ep.FeedURL, Title: ep.Show}}, false); err != nil {
		t.Fatal(err)
	}
	afterUnfeature, err := f.svc.RelatedStories(ctx, story.RoutePath, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterUnfeature.PodcastClips) != 0 || len(afterUnfeature.PodcastPassages) != 0 {
		t.Fatalf("STALE LEAK after unfeature: clips=%d passages=%d", len(afterUnfeature.PodcastClips), len(afterUnfeature.PodcastPassages))
	}

	// Re-feature and tombstone the transcript: clip and passage must drop immediately.
	if _, err := f.svc.SetPodcastFeedsListed(ctx, []PodcastFeedListing{{FeedURL: ep.FeedURL, Title: ep.Show}}, true); err != nil {
		t.Fatal(err)
	}
	reloaded, err := f.svc.RelatedStories(ctx, story.RoutePath, 10)
	if err != nil || len(reloaded.PodcastClips) != 1 || len(reloaded.PodcastPassages) != 1 {
		t.Fatalf("expected podcasts restored after re-feature: err=%v clips=%d passages=%d", err, len(reloaded.PodcastClips), len(reloaded.PodcastPassages))
	}
	trCanon, err := podcastCanonical(ogKindPodcastTranscript, ep.EpisodeID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, trCanon); err != nil {
		t.Fatal(err)
	}
	afterTomb, err := f.svc.RelatedStories(ctx, story.RoutePath, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterTomb.PodcastClips) != 0 || len(afterTomb.PodcastPassages) != 0 {
		t.Fatalf("STALE LEAK after transcript tombstone: clips=%d passages=%d", len(afterTomb.PodcastClips), len(afterTomb.PodcastPassages))
	}
}

func TestSearchPublishedEmptyQueryNewestFirstBothPools(t *testing.T) { // R2 (Seat 2 B1)
	base := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)

	// Repro 1: 25 stories, then 1 newer public owner-mode Texture.
	t.Run("25 stories plus 1 newer owner texture", func(t *testing.T) {
		f := newVecFixture(t)
		ctx := context.Background()
		f.svc.SetAutopaperOwners([]string{"paper-owner"})
		for i := 0; i < 25; i++ {
			doc := fmt.Sprintf("doc-s-%02d", i)
			publishAs(t, f.svc, "paper-owner", PublishModeAuto, doc, 1, fmt.Sprintf("Story %02d", i), "Story body.", nil)
			setPublicationUpdatedAt(t, f.store, "paper-owner", doc, base.Add(time.Duration(i)*time.Minute))
		}
		publishAs(t, f.svc, "paper-owner", PublishModeOwner, "doc-owner-new", 1, "Newest Owner", "Owner body.", nil)
		setPublicationUpdatedAt(t, f.store, "paper-owner", "doc-owner-new", base.Add(100*time.Minute))

		res, err := f.svc.SearchPublished(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Results) != 20 || res.Results[0].Title != "Newest Owner" {
			t.Fatalf("expected 20 results with Newest Owner first, got len=%d first=%v", len(res.Results), res.Results)
		}
	})

	// Repro 2: 65 stories and 30 owner-mode Textures interleaved in time.
	t.Run("65 stories plus 30 owner textures newest first", func(t *testing.T) {
		f := newVecFixture(t)
		ctx := context.Background()
		f.svc.SetAutopaperOwners([]string{"paper-owner"})
		wantNewest := make([]string, 0, 95)
		type entry struct {
			title string
			at    time.Time
		}
		var all []entry
		for i := 0; i < 65; i++ {
			doc := fmt.Sprintf("doc-story-%02d", i)
			title := fmt.Sprintf("Story %02d", i)
			at := base.Add(time.Duration(i) * time.Minute)
			publishAs(t, f.svc, "paper-owner", PublishModeAuto, doc, 1, title, "Story body.", nil)
			setPublicationUpdatedAt(t, f.store, "paper-owner", doc, at)
			all = append(all, entry{title: title, at: at})
		}
		for i := 0; i < 30; i++ {
			doc := fmt.Sprintf("doc-owner-%02d", i)
			title := fmt.Sprintf("Owner %02d", i)
			at := base.Add(time.Duration(50+i) * time.Minute)
			publishAs(t, f.svc, "paper-owner", PublishModeOwner, doc, 1, title, "Owner body.", nil)
			setPublicationUpdatedAt(t, f.store, "paper-owner", doc, at)
			all = append(all, entry{title: title, at: at})
		}
		_ = wantNewest
		res, err := f.svc.SearchPublished(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Results) != 20 {
			t.Fatalf("got %d results, want 20", len(res.Results))
		}
		// Newest 20 must be Owner 20..29 (70..79m) and Story 60..64 (60..64m) + Owner 15..19 (65..69m).
		if res.Results[0].Title != "Owner 29" {
			t.Fatalf("first result = %q, want Owner 29 (got %v)", res.Results[0].Title, res.Results[:5])
		}
		seenStory := false
		for _, r := range res.Results {
			if strings.HasPrefix(r.Title, "Story ") {
				seenStory = true
			}
		}
		if !seenStory {
			t.Fatalf("expected newest stories among top 20, got %+v", res.Results)
		}
		// Verify strictly non-increasing update times matching `all`.
		atByTitle := map[string]time.Time{}
		for _, e := range all {
			atByTitle[e.title] = e.at
		}
		for i := 1; i < len(res.Results); i++ {
			prev := atByTitle[res.Results[i-1].Title]
			curr := atByTitle[res.Results[i].Title]
			if curr.After(prev) {
				t.Fatalf("out of newest-first order at %d: %s (%v) after %s (%v)", i, res.Results[i].Title, curr, res.Results[i-1].Title, prev)
			}
		}
	})
}

func TestSearchPublishedPiecesSimilarityFloorAndQueryCap(t *testing.T) { // R3 (NB5) + R4 (NB6)
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	ctx := context.Background()
	f.svc.SetAutopaperOwners([]string{"paper-owner"})
	publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-real", 1, "Harbor report", "Cargo ships unloaded grain today.", nil)
	f.emb.Override = func(input string) []float32 {
		if strings.Contains(input, "zqxjkv") {
			return basisVec(15)
		}
		return basisVec(2)
	}
	f.pass(t)

	// R3: Orthogonal nonsense query returns 0 pieces (similarity floor >= 0.50).
	res, err := f.svc.SearchPublishedPieces(ctx, "zqxjkv", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Pieces) != 0 {
		t.Fatalf("orthogonal query returned pieces despite similarity floor: %+v", res.Pieces)
	}

	// R4: SearchPublished skips embedder for > 300-byte queries.
	callsBefore := f.emb.Calls.Load()
	longQ := strings.Repeat("z", askQueryMaxBytes+10)
	if _, err := f.svc.SearchPublished(ctx, longQ); err != nil {
		t.Fatal(err)
	}
	if f.emb.Calls.Load() != callsBefore {
		t.Fatalf("SearchPublished called embedder on >300-byte query (%d -> %d)", callsBefore, f.emb.Calls.Load())
	}
}

func TestAskPublishedDropsStalePassageAfterRetranscriptionAndPutClipExactSpan(t *testing.T) { // R5 (NB8) + R6 (NB2)
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	ctx := context.Background()
	f.svc.SetAutopaperOwners([]string{"paper-owner"})

	story := publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-clip-exact", 1, "Canal traffic", "Barges moved through the locks steadily.", nil)
	ep := putTestEpisode(t, f.svc, "Canal Radio", "Lock Report", "2026-12-24T00:00:00Z")
	putTestTranscriptSegments(t, f.svc, ep, []PodcastSegment{
		{Start: 0, End: 10, Text: "Original canal transcript segment before retranscription."},
	}, false)

	// R6: PutPodcastClips accepts exact 5.000s span (3.008..8.008) despite float64 drift.
	if _, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{{
		StoryRoute: story.RoutePath, EpisodeID: ep.EpisodeID,
		Start: 3.008, End: 8.008, Quote: "Original canal transcript segment before retranscription.", Support: 0.9,
	}}); err != nil {
		t.Fatalf("R6 PutPodcastClips exact 5.000s span rejected: %v", err)
	}

	f.emb.Override = func(input string) []float32 { return basisVec(8) }
	f.pass(t)

	// R5: Replace transcript text directly without clearing stale vec_podcast_passages row.
	// AskPublished must reject the stale passage via TextSHA mismatch.
	trCanon, err := podcastCanonical(ogKindPodcastTranscript, ep.EpisodeID)
	if err != nil {
		t.Fatal(err)
	}
	og := f.svc.ogStore()
	trObj, err := og.GetObject(ctx, trCanon)
	if err != nil {
		t.Fatal(err)
	}
	var tr PodcastTranscript
	if err := json.Unmarshal(trObj.Body, &tr); err != nil {
		t.Fatal(err)
	}
	tr.Segments = []PodcastSegment{{Start: 0, End: 10, Text: "Completely replaced transcript wording after retranscription."}}
	newBody, err := json.Marshal(tr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE og_objects SET body = ? WHERE canonical_id = ?`, string(newBody), trCanon); err != nil {
		t.Fatal(err)
	}

	got, err := f.svc.AskPublished(ctx, "canal traffic", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.PodcastPassages) != 0 {
		t.Fatalf("R5 stale passage survived TextSHA mismatch: %+v", got.PodcastPassages)
	}
}
