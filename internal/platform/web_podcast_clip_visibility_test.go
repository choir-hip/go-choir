package platform

// Failure list for the standalone Web port of the Ask/Related clip story
// visibility parity fix, written before the runtime change on Web main
// e3ad8eaa15:
//
//  W1. AskPublished (internal HTTP response and service) returns a featured
//      clip (quote, audio_url, story_route, clip_id and podcast:clip: handle)
//      whose story is withdrawn, unpublished, tombstoned, has a missing or
//      tombstoned route, has a private/tombstoned/missing latest manifest, a
//      private/tombstoned/missing latest version, is superseded by a private
//      latest version, or whose show feed is delisted.
//  W2. RelatedStories returns that clip on both the memoized story-link cache
//      hit (podcast fields refilled per request) and the fresh walk, even
//      though the vector index and the related cache are stale after the
//      story change.
//  W3. Public positive controls (an older public story; a story superseded by
//      a newer public version) keep their clip in both Ask and Related.
//  W4. ReadPublishedPodcast returns the clip directly for a hidden story; a
//      standalone featured episode read stays authorized for every hidden
//      story except a delisted show. Unrelated control clips, passages and
//      stories stay present.
//  W5. Raw JSON from the internal Ask and Related handlers carries no target
//      clip quote, audio URL, story_route, clip_id or podcast:clip: handle
//      when the clip is withheld.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type webParityFixture struct {
	f                *vecFixture
	control          *PublishTextureResponse
	target           *PublishTextureResponse
	controlEp        PodcastEpisode
	targetEp         PodcastEpisode
	unrelatedEp      PodcastEpisode
	controlClipID    string
	targetClipID     string
	controlClipQuote string
	targetClipQuote  string
	controlAudioURL  string
	targetAudioURL   string
	targetFeed       string
	targetShow       string
}

func putWebParityEpisode(t *testing.T, svc *Service, feed, guid, show, title, audioURL string) PodcastEpisode {
	t.Helper()
	ctx := context.Background()
	if _, err := svc.SetPodcastFeedsListed(ctx, []PodcastFeedListing{{FeedURL: feed, Title: show}}, true); err != nil {
		t.Fatalf("SetPodcastFeedsListed(%s): %v", feed, err)
	}
	if _, _, _, err := svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{{
		FeedURL: feed, GUID: guid, Show: show, Title: title,
		Published: "2026-12-24T00:00:00Z", DurationSeconds: 600, EnclosureURL: audioURL,
	}}); err != nil {
		t.Fatalf("RecordPodcastEpisodes(%s): %v", guid, err)
	}
	epID := PodcastEpisodeID(feed, guid)
	og, err := svc.podcastStore()
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.getPodcastEpisode(ctx, og, epID)
	if err != nil || got == nil {
		t.Fatalf("episode %s: %v %v", epID, got, err)
	}
	return *got
}

func newWebParityFixture(t *testing.T) *webParityFixture {
	t.Helper()
	f := newVecFixture(t)
	ensureVectorTablesForTest(t, f)
	f.svc.SetAutopaperOwners([]string{"paper-owner"})
	f.svc.related.tuning.Budget = 30 * time.Second
	f.svc.related.tuning.MinLinks = 0
	ctx := context.Background()

	control := publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-web-parity-control", 1, "Harbor control story", "Harbor control story body for the parity fixture.", nil)
	target := publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-web-parity-target", 1, "Port target story", "Port target story body for the parity fixture.", nil)

	const controlFeed = "https://podcasts.example/web-parity/control.xml"
	const targetFeed = "https://podcasts.example/web-parity/target.xml"
	const unrelatedFeed = "https://podcasts.example/web-parity/unrelated.xml"
	const controlAudio = "https://cdn.podcasts.example/web-parity/control.mp3"
	const targetAudio = "https://cdn.podcasts.example/web-parity/target.mp3"
	const unrelatedAudio = "https://cdn.podcasts.example/web-parity/unrelated.mp3"
	const controlQuote = "Control clip quote public words about the harbor."
	const targetQuote = "Target clip quote withheld words about the port."
	const targetShow = "Parity Target Show"

	controlEp := putWebParityEpisode(t, f.svc, controlFeed, "control-ep", "Parity Control Show", "Control Episode", controlAudio)
	targetEp := putWebParityEpisode(t, f.svc, targetFeed, "target-ep", targetShow, "Target Episode", targetAudio)
	unrelatedEp := putWebParityEpisode(t, f.svc, unrelatedFeed, "unrelated-ep", "Parity Unrelated Show", "Unrelated Episode", unrelatedAudio)

	putTestTranscriptSegments(t, f.svc, controlEp, []PodcastSegment{
		{Start: 0, End: 30, Text: controlQuote + " More control episode words."},
	}, false)
	// Keep the target quote late in the segment so the bounded transcript
	// passage snippet never contains it; only a leaked clip carries it.
	putTestTranscriptSegments(t, f.svc, targetEp, []PodcastSegment{
		{Start: 0, End: 30, Text: strings.Repeat("filler words about the port ", 30) + targetQuote},
	}, false)
	putTestTranscriptSegments(t, f.svc, unrelatedEp, []PodcastSegment{
		{Start: 0, End: 30, Text: "Unrelated passage words for the episode shelf."},
	}, false)

	if _, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{
		{StoryRoute: control.RoutePath, EpisodeID: controlEp.EpisodeID, Start: 0, End: 30, Quote: controlQuote, Support: 0.9},
		{StoryRoute: target.RoutePath, EpisodeID: targetEp.EpisodeID, Start: 0, End: 30, Quote: targetQuote, Support: 0.9},
	}); err != nil {
		t.Fatalf("PutPodcastClips: %v", err)
	}

	f.emb.Override = func(input string) []float32 {
		switch {
		// Clip embedding input carries the quote twice (quote plus overlapping
		// transcript segment); the transcript passage carries it once.
		case strings.Count(input, targetQuote) >= 2:
			return basisVec(3)
		case strings.Contains(input, targetQuote), strings.Contains(input, "filler words about the port"):
			return basisVec(7)
		case strings.Contains(input, controlQuote),
			strings.Contains(input, "Unrelated passage words"),
			strings.Contains(input, "Parity witness query"),
			strings.Contains(input, "Harbor control story"),
			strings.Contains(input, "Port target story"),
			strings.Contains(input, "Port target story revised"):
			return basisVec(3)
		default:
			return basisVec(9)
		}
	}
	f.pass(t)

	return &webParityFixture{
		f:                f,
		control:          control,
		target:           target,
		controlEp:        controlEp,
		targetEp:         targetEp,
		unrelatedEp:      unrelatedEp,
		controlClipID:    podcastClipID(control.RoutePath, controlEp.EpisodeID, 0),
		targetClipID:     podcastClipID(target.RoutePath, targetEp.EpisodeID, 0),
		controlClipQuote: controlQuote,
		targetClipQuote:  targetQuote,
		controlAudioURL:  controlAudio,
		targetAudioURL:   targetAudio,
		targetFeed:       targetFeed,
		targetShow:       targetShow,
	}
}

func webParityPublicationCanonical(t *testing.T, doc string) string {
	t.Helper()
	ident, err := publicationIdentityFor("paper-owner", doc)
	if err != nil {
		t.Fatal(err)
	}
	return ident.CanonicalID
}

func webParityExecOne(t *testing.T, f *vecFixture, query string, args ...any) {
	t.Helper()
	res, err := f.store.corpus().Exec(query, args...)
	if err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		t.Fatalf("exec %q rows=%d err=%v, want 1", query, n, err)
	}
}

func webParityTombstone(t *testing.T, f *vecFixture, canonical string) {
	t.Helper()
	webParityExecOne(t, f, `UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, canonical)
}

func webParityDeleteObject(t *testing.T, f *vecFixture, canonical string) {
	t.Helper()
	webParityExecOne(t, f, `DELETE FROM og_objects WHERE canonical_id = ?`, canonical)
}

func webParitySetPublicationState(t *testing.T, f *vecFixture, canonical, state string) {
	t.Helper()
	webParityExecOne(t, f,
		`UPDATE og_objects SET metadata = jsonb_set(metadata::jsonb, '{state}', to_jsonb(?::text))::text WHERE canonical_id = ?`,
		state, canonical)
}

func webParityTombstoneRoute(t *testing.T, f *vecFixture, route string) {
	t.Helper()
	obj, err := f.svc.ogStore().GetObjectByMetadata(context.Background(), "choir.public_route", "$.route_path", route)
	if err != nil {
		t.Fatalf("route %s: %v", route, err)
	}
	webParityTombstone(t, f, obj.CanonicalID)
}

func webParityDeleteRoute(t *testing.T, f *vecFixture, route string) {
	t.Helper()
	obj, err := f.svc.ogStore().GetObjectByMetadata(context.Background(), "choir.public_route", "$.route_path", route)
	if err != nil {
		t.Fatalf("route %s: %v", route, err)
	}
	webParityDeleteObject(t, f, obj.CanonicalID)
}

func webParityLatestVersion(t *testing.T, p *webParityFixture) string {
	t.Helper()
	versions, err := publishedVersions(context.Background(), p.f.og, webParityPublicationCanonical(t, "doc-web-parity-target"))
	if err != nil || len(versions) == 0 {
		t.Fatalf("target versions: %+v %v", versions, err)
	}
	return versions[len(versions)-1].CanonicalID
}

func webParityManifestID(t *testing.T, f *vecFixture, versionID string) string {
	t.Helper()
	edges, err := f.og.ListEdgesByKind(context.Background(), versionID, "has_manifest")
	if err != nil || len(edges) == 0 {
		t.Fatalf("manifest of %s: %+v %v", versionID, edges, err)
	}
	return edges[0].ToID
}

func webParitySetManifestPrivate(t *testing.T, f *vecFixture, manifestID string) {
	t.Helper()
	manifest, err := f.og.GetObject(context.Background(), manifestID)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(manifest.Body, &body); err != nil {
		t.Fatal(err)
	}
	body["access_policy"] = map[string]any{"visibility": "private"}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	// Bodies over 1 KiB live in the CAS: drop the ref so the edit is read.
	webParityExecOne(t, f, `UPDATE og_objects SET body = ?, body_ref = '' WHERE canonical_id = ?`, raw, manifestID)
}

func webParityDeleteManifestEdge(t *testing.T, f *vecFixture, versionID string) {
	t.Helper()
	webParityExecOne(t, f, `DELETE FROM og_edges WHERE from_id = ? AND kind = 'has_manifest'`, versionID)
}

func republishWebParityStory(t *testing.T, f *vecFixture, doc string, revision int, policy json.RawMessage) {
	t.Helper()
	if _, err := f.svc.PublishTexture(context.Background(), PublishTextureRequest{
		OwnerID:          "paper-owner",
		SourceDocID:      doc,
		SourceRevisionID: fmt.Sprintf("%s-rev-%d", doc, revision),
		RevisionNumber:   revision,
		Title:            "Port target story revised",
		Content:          "Port target story revised body for the parity fixture.",
		AccessPolicy:     policy,
		RequestedBy:      "paper-owner",
		PublishMode:      PublishModeAuto,
	}); err != nil {
		t.Fatalf("republish %s v%d: %v", doc, revision, err)
	}
}

func webParityClipByID(clips []AskedPodcastClip, id string) *AskedPodcastClip {
	for i := range clips {
		if clips[i].ClipID == id {
			return &clips[i]
		}
	}
	return nil
}

func webParityPassageByEpisode(passages []AskedPodcastPassage, id string) *AskedPodcastPassage {
	for i := range passages {
		if passages[i].EpisodeID == id {
			return &passages[i]
		}
	}
	return nil
}

func webParityAskHTTP(t *testing.T, svc *Service, query string) (*PublishedAsk, string) {
	t.Helper()
	h := NewHandler(svc)
	req := httptest.NewRequest(http.MethodGet,
		"/internal/platform/published/ask?q="+url.QueryEscape(query)+"&limit=10", nil)
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set("X-Internal-Caller", "true")
	rec := httptest.NewRecorder()
	h.HandleInternalPublishedAsk(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("internal ask status %d body %s", rec.Code, rec.Body.String())
	}
	raw := rec.Body.String()
	var out PublishedAsk
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("decode ask response %s: %v", raw, err)
	}
	return &out, raw
}

func webParityRelatedHTTP(t *testing.T, svc *Service, route string) (*RelatedStories, string) {
	t.Helper()
	h := NewHandler(svc)
	req := httptest.NewRequest(http.MethodGet,
		"/internal/platform/publications/related?route="+url.QueryEscape(route)+"&limit=10", nil)
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set("X-Internal-Caller", "true")
	rec := httptest.NewRecorder()
	h.HandleInternalRelatedStories(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("internal related status %d body %s", rec.Code, rec.Body.String())
	}
	raw := rec.Body.String()
	var out RelatedStories
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("decode related response %s: %v", raw, err)
	}
	return &out, raw
}

func assertWebParityClipsResponse(t *testing.T, label, raw string, clips []AskedPodcastClip, p *webParityFixture, visible bool) {
	t.Helper()
	control := webParityClipByID(clips, p.controlClipID)
	if control == nil {
		t.Fatalf("%s dropped the still-public control clip %s: %+v", label, p.controlClipID, clips)
	}
	if control.Quote != p.controlClipQuote || control.AudioURL != p.controlAudioURL || control.Handle != "podcast:clip:"+p.controlClipID || control.StoryRoute != p.control.RoutePath {
		t.Fatalf("%s control clip fields = %+v", label, *control)
	}
	target := webParityClipByID(clips, p.targetClipID)
	wantedFields := []string{
		`"clip_id":"` + p.targetClipID + `"`,
		`"story_route":"` + p.target.RoutePath + `"`,
		`"audio_url":"` + p.targetAudioURL + `"`,
		`"quote":"` + p.targetClipQuote + `"`,
		`"handle":"podcast:clip:` + p.targetClipID + `"`,
	}
	if visible {
		if target == nil {
			t.Fatalf("%s dropped the still-public target clip %s: %+v", label, p.targetClipID, clips)
		}
		if target.Quote != p.targetClipQuote || target.AudioURL != p.targetAudioURL || target.Handle != "podcast:clip:"+p.targetClipID || target.StoryRoute != p.target.RoutePath {
			t.Fatalf("%s target clip fields = %+v", label, *target)
		}
		for _, want := range wantedFields {
			if !strings.Contains(raw, want) {
				t.Fatalf("%s response JSON missing %s: %s", label, want, raw)
			}
		}
		return
	}
	if target != nil {
		t.Fatalf("%s exposed the withheld clip %s: %+v", label, p.targetClipID, *target)
	}
	for _, forbidden := range append(append([]string{}, wantedFields...),
		p.targetClipQuote,
		"podcast:clip:"+p.targetClipID,
	) {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("%s response JSON leaked %q", label, forbidden)
		}
	}
}

func assertWebParityPreserved(t *testing.T, label string, clips []AskedPodcastClip, passages []AskedPodcastPassage, p *webParityFixture) {
	t.Helper()
	if webParityClipByID(clips, p.controlClipID) == nil {
		t.Fatalf("%s dropped unrelated control clip", label)
	}
	if webParityPassageByEpisode(passages, p.unrelatedEp.EpisodeID) == nil {
		t.Fatalf("%s dropped unrelated featured passage from %s: %+v", label, p.unrelatedEp.EpisodeID, passages)
	}
}

func TestWebPodcastClipVisibilityInAskAndRelated(t *testing.T) {
	private := json.RawMessage(`{"visibility":"private","route":"public"}`)
	public := json.RawMessage(`{"visibility":"public","route":"public"}`)

	cases := []struct {
		name            string
		visible         bool
		episodeReadable bool
		mutate          func(t *testing.T, p *webParityFixture)
	}{
		{name: "older public story control", visible: true, episodeReadable: true, mutate: func(t *testing.T, p *webParityFixture) {
			setFrontStoryTime(t, p.f.store, "paper-owner", "doc-web-parity-target", time.Now().AddDate(0, -6, 0))
		}},
		{name: "superseded by newer public version control", visible: true, episodeReadable: true, mutate: func(t *testing.T, p *webParityFixture) {
			republishWebParityStory(t, p.f, "doc-web-parity-target", 2, public)
		}},
		{name: "withdrawn story", episodeReadable: true, mutate: func(t *testing.T, p *webParityFixture) {
			webParitySetPublicationState(t, p.f, webParityPublicationCanonical(t, "doc-web-parity-target"), "withdrawn")
		}},
		{name: "unpublished story", episodeReadable: true, mutate: func(t *testing.T, p *webParityFixture) {
			webParitySetPublicationState(t, p.f, webParityPublicationCanonical(t, "doc-web-parity-target"), "unpublished")
		}},
		{name: "tombstoned story", episodeReadable: true, mutate: func(t *testing.T, p *webParityFixture) {
			webParityTombstone(t, p.f, webParityPublicationCanonical(t, "doc-web-parity-target"))
		}},
		{name: "tombstoned route", episodeReadable: true, mutate: func(t *testing.T, p *webParityFixture) {
			webParityTombstoneRoute(t, p.f, p.target.RoutePath)
		}},
		{name: "missing route", episodeReadable: true, mutate: func(t *testing.T, p *webParityFixture) {
			webParityDeleteRoute(t, p.f, p.target.RoutePath)
		}},
		{name: "superseded by private latest version", episodeReadable: true, mutate: func(t *testing.T, p *webParityFixture) {
			republishWebParityStory(t, p.f, "doc-web-parity-target", 2, private)
		}},
		{name: "private latest manifest", episodeReadable: true, mutate: func(t *testing.T, p *webParityFixture) {
			webParitySetManifestPrivate(t, p.f, webParityManifestID(t, p.f, webParityLatestVersion(t, p)))
		}},
		{name: "tombstoned latest version", episodeReadable: true, mutate: func(t *testing.T, p *webParityFixture) {
			webParityTombstone(t, p.f, webParityLatestVersion(t, p))
		}},
		{name: "missing latest version", episodeReadable: true, mutate: func(t *testing.T, p *webParityFixture) {
			webParityDeleteObject(t, p.f, webParityLatestVersion(t, p))
		}},
		{name: "tombstoned latest manifest", episodeReadable: true, mutate: func(t *testing.T, p *webParityFixture) {
			webParityTombstone(t, p.f, webParityManifestID(t, p.f, webParityLatestVersion(t, p)))
		}},
		{name: "missing latest manifest", episodeReadable: true, mutate: func(t *testing.T, p *webParityFixture) {
			webParityDeleteObject(t, p.f, webParityManifestID(t, p.f, webParityLatestVersion(t, p)))
		}},
		{name: "missing latest manifest edge", episodeReadable: true, mutate: func(t *testing.T, p *webParityFixture) {
			webParityDeleteManifestEdge(t, p.f, webParityLatestVersion(t, p))
		}},
		{name: "delisted show feed", episodeReadable: false, mutate: func(t *testing.T, p *webParityFixture) {
			if _, err := p.f.svc.SetPodcastFeedsListed(context.Background(), []PodcastFeedListing{{FeedURL: p.targetFeed, Title: p.targetShow}}, false); err != nil {
				t.Fatal(err)
			}
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newWebParityFixture(t)
			s := p.f.svc
			ctx := context.Background()

			// Warm the related story-link cache and run the vector pass while
			// the target is public: both are stale after the mutation below.
			warm, _ := webParityRelatedHTTP(t, s, p.control.RoutePath)
			if webParityClipByID(warm.PodcastClips, p.targetClipID) == nil {
				t.Fatalf("precondition: target clip absent from related before mutation: %+v", warm.PodcastClips)
			}
			if s.related.size() == 0 {
				t.Fatal("precondition: related answer cache was not warmed")
			}

			tc.mutate(t, p)

			ask, rawAsk := webParityAskHTTP(t, s, "Parity witness query")
			if askByTitle(ask, "Harbor control story") == nil {
				t.Fatalf("AskPublished dropped unrelated control story: %v", askTitles(ask))
			}
			assertWebParityClipsResponse(t, "ask", rawAsk, ask.PodcastClips, p, tc.visible)
			assertWebParityPreserved(t, "ask", ask.PodcastClips, ask.PodcastPassages, p)

			// Memoized path: the same revision key is still in the cache for
			// mutations that do not republish; fresh path resets the cache.
			relCached, rawRelCached := webParityRelatedHTTP(t, s, p.control.RoutePath)
			assertWebParityClipsResponse(t, "related cached", rawRelCached, relCached.PodcastClips, p, tc.visible)
			assertWebParityPreserved(t, "related cached", relCached.PodcastClips, relCached.PodcastPassages, p)

			s.related.reset()
			relFresh, rawRelFresh := webParityRelatedHTTP(t, s, p.control.RoutePath)
			assertWebParityClipsResponse(t, "related fresh", rawRelFresh, relFresh.PodcastClips, p, tc.visible)
			assertWebParityPreserved(t, "related fresh", relFresh.PodcastClips, relFresh.PodcastPassages, p)

			clipRead, clipErr := s.ReadPublishedPodcast(ctx, PublishedPodcastQuery{ClipID: p.targetClipID})
			if tc.visible {
				if clipErr != nil || clipRead == nil {
					t.Fatalf("direct clip read: %+v %v", clipRead, clipErr)
				}
				if clipRead.ClipID != p.targetClipID || clipRead.Quote != p.targetClipQuote || clipRead.AudioURL != p.targetAudioURL || clipRead.URL != "podcast:clip:"+p.targetClipID {
					t.Fatalf("direct clip response = %+v", clipRead)
				}
			} else if !errors.Is(clipErr, errPodcastNotReadable) {
				t.Fatalf("direct clip read err = %v, want errPodcastNotReadable", clipErr)
			}

			epRead, epErr := s.ReadPublishedPodcast(ctx, PublishedPodcastQuery{
				EpisodeID: p.targetEp.EpisodeID,
				Start:     f64p(0),
				End:       f64p(30),
			})
			if tc.episodeReadable {
				if epErr != nil || epRead == nil || epRead.SourceKind != "podcast_transcript" || len(epRead.Blocks) == 0 {
					t.Fatalf("standalone episode read: %+v %v", epRead, epErr)
				}
			} else if !errors.Is(epErr, errPodcastNotReadable) {
				t.Fatalf("delisted episode read err = %v, want errPodcastNotReadable", epErr)
			}
		})
	}
}
