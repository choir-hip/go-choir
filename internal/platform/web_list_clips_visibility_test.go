package platform

// Failure list for the Web bulk podcast clips visibility fix, written before
// the runtime change on top of 569a51a546:
//
//  LC1. ListPodcastClips explicit ?route= returns a clip of a withdrawn,
//       unpublished, tombstoned, missing/tombstoned-route, private/tombstoned/
//       missing-latest-manifest, missing/tombstoned-latest-version or
//       superseded-by-private-latest story; filtering named routes by the
//       authoritative latest version/manifest fails to hide them.
//  LC2. A warm 30 s podcastReadCache entry (named route, named control pair or
//       unfiltered "*") keeps serving a revoked clip after the story state
//       changes, because cache hits skip story-route revalidation; the stored
//       clips:<route> index is stale too.
//  LC3. A clip of an unfeatured/delisted feed is exposed, or featured-feed
//       clipping and standalone featured episode transcript reads stop working.
//  LC4. Older public explicit-route positives, newer-public superseded
//       positives and unrelated control clips are dropped; unfiltered 72 h
//       window exclusions stay intentional.
//  LC5. Guest/public handlers (HandlePodcastClips and
//       HandleInternalPublishedPodcastClips) leak a revoked clip from the warm
//       cache; malformed NUL/invalid-UTF-8 route names error or poison a valid
//       sibling.
//  LC6. Concurrent warm cache hits after withdrawal leak a revoked clip or
//       drop the unrelated control clip.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

type webListClipsFixture struct {
	f               frontFixture
	controlRoute    string
	targetRoute     string
	unfeaturedRoute string
	controlClipID   string
	targetClipID    string
	unfeaturedID    string
	controlEpID     string
	targetEpID      string
	unfeaturedEpID  string
	targetFeed      string
	targetShow      string
	controlQuote    string
	targetQuote     string
	unfeaturedQuote string
	controlAudio    string
	targetAudio     string
}

func newWebListClipsFixture(t *testing.T) *webListClipsFixture {
	t.Helper()
	f := newFrontFixture(t)
	ctx := context.Background()
	const (
		controlFeed    = "https://feeds.example.test/web-list-control.xml"
		targetFeed     = "https://feeds.example.test/web-list-target.xml"
		unfeaturedFeed = "https://feeds.example.test/web-list-unfeatured.xml"
		controlShow    = "Web List Control Show"
		targetShow     = "Web List Target Show"
		unfeaturedShow = "Web List Unfeatured Show"
		controlAudio   = "https://cdn.example.test/web-list-control.mp3"
		targetAudio    = "https://cdn.example.test/web-list-target.mp3"
		unfeaturedAud  = "https://cdn.example.test/web-list-unfeatured.mp3"
		controlQuote   = "Control clip quote public words about the harbor."
		targetQuote    = "Target clip quote withheld words about the port."
		unfeatQuote    = "Unfeatured clip quote hidden words about the canal."
	)
	if _, err := f.svc.SetPodcastFeedsListed(ctx, []PodcastFeedListing{
		{FeedURL: controlFeed, Title: controlShow},
		{FeedURL: targetFeed, Title: targetShow},
		{FeedURL: unfeaturedFeed, Title: unfeaturedShow},
	}, true); err != nil {
		t.Fatalf("SetPodcastFeedsListed: %v", err)
	}
	if recorded, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{
		{FeedURL: controlFeed, GUID: "control-ep", Show: controlShow, Title: "Control Episode", Published: "2026-12-24T00:00:00Z", DurationSeconds: 600, EnclosureURL: controlAudio},
		{FeedURL: targetFeed, GUID: "target-ep", Show: targetShow, Title: "Target Episode", Published: "2026-12-24T00:00:00Z", DurationSeconds: 600, EnclosureURL: targetAudio},
		{FeedURL: unfeaturedFeed, GUID: "unfeatured-ep", Show: unfeaturedShow, Title: "Unfeatured Episode", Published: "2026-12-24T00:00:00Z", DurationSeconds: 600, EnclosureURL: unfeaturedAud},
	}); err != nil || recorded != 3 {
		t.Fatalf("RecordPodcastEpisodes: recorded=%d err=%v", recorded, err)
	}
	controlEp := PodcastEpisodeID(controlFeed, "control-ep")
	targetEp := PodcastEpisodeID(targetFeed, "target-ep")
	unfeaturedEp := PodcastEpisodeID(unfeaturedFeed, "unfeatured-ep")
	for _, tc := range []struct {
		ep    string
		quote string
	}{
		{controlEp, controlQuote},
		{targetEp, targetQuote},
		{unfeaturedEp, unfeatQuote},
	} {
		if _, _, err := f.svc.PutPodcastTranscript(ctx, PodcastTranscript{
			EpisodeID:    tc.ep,
			Engine:       "test",
			AudioSeconds: 600,
			FileSeconds:  600,
			Segments:     []PodcastSegment{{Start: 0, End: 30, Text: tc.quote + " More episode words."}},
		}); err != nil {
			t.Fatalf("PutPodcastTranscript(%s): %v", tc.ep, err)
		}
	}
	controlRoute := f.routes["doc-harbor"]
	targetRoute := f.routes["doc-bridge"]
	unfeaturedRoute := f.routes["doc-canal"]
	if n, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{
		{StoryRoute: controlRoute, EpisodeID: controlEp, Start: 0, End: 30, Quote: controlQuote, Support: 0.9},
		{StoryRoute: targetRoute, EpisodeID: targetEp, Start: 0, End: 30, Quote: targetQuote, Support: 0.9},
		{StoryRoute: unfeaturedRoute, EpisodeID: unfeaturedEp, Start: 0, End: 30, Quote: unfeatQuote, Support: 0.9},
	}); err != nil || n != 3 {
		t.Fatalf("PutPodcastClips: n=%d err=%v", n, err)
	}
	// Remove one feed from featured after its clip was stored: public reads
	// must filter that clip even though the stored index still names it.
	if _, err := f.svc.SetPodcastFeedsListed(ctx, []PodcastFeedListing{{FeedURL: unfeaturedFeed, Title: unfeaturedShow}}, false); err != nil {
		t.Fatalf("delist unfeatured feed: %v", err)
	}
	return &webListClipsFixture{
		f:               f,
		controlRoute:    controlRoute,
		targetRoute:     targetRoute,
		unfeaturedRoute: unfeaturedRoute,
		controlClipID:   podcastClipID(controlRoute, controlEp, 0),
		targetClipID:    podcastClipID(targetRoute, targetEp, 0),
		unfeaturedID:    podcastClipID(unfeaturedRoute, unfeaturedEp, 0),
		controlEpID:     controlEp,
		targetEpID:      targetEp,
		unfeaturedEpID:  unfeaturedEp,
		targetFeed:      targetFeed,
		targetShow:      targetShow,
		controlQuote:    controlQuote,
		targetQuote:     targetQuote,
		unfeaturedQuote: unfeatQuote,
		controlAudio:    controlAudio,
		targetAudio:     targetAudio,
	}
}

func webListExecOne(t *testing.T, f frontFixture, query string, args ...any) {
	t.Helper()
	res, err := f.store.corpus().Exec(query, args...)
	if err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		t.Fatalf("exec %q rows=%d err=%v, want 1", query, n, err)
	}
}

func webListPublicationCanonical(t *testing.T, doc string) string {
	t.Helper()
	ident, err := publicationIdentityFor("paper-owner", doc)
	if err != nil {
		t.Fatal(err)
	}
	return ident.CanonicalID
}

func webListSetPublicationState(t *testing.T, f frontFixture, canonical, state string) {
	t.Helper()
	webListExecOne(t, f, `UPDATE og_objects SET metadata = jsonb_set(metadata::jsonb, '{state}', to_jsonb(?::text))::text WHERE canonical_id = ?`, state, canonical)
}

func webListTombstone(t *testing.T, f frontFixture, canonical string) {
	t.Helper()
	webListExecOne(t, f, `UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, canonical)
}

func webListDeleteObject(t *testing.T, f frontFixture, canonical string) {
	t.Helper()
	webListExecOne(t, f, `DELETE FROM og_objects WHERE canonical_id = ?`, canonical)
}

func webListTombstoneRoute(t *testing.T, f frontFixture, route string) {
	t.Helper()
	obj, err := f.svc.ogStore().GetObjectByMetadata(context.Background(), "choir.public_route", "$.route_path", route)
	if err != nil {
		t.Fatalf("route %s: %v", route, err)
	}
	webListTombstone(t, f, obj.CanonicalID)
}

func webListDeleteRoute(t *testing.T, f frontFixture, route string) {
	t.Helper()
	obj, err := f.svc.ogStore().GetObjectByMetadata(context.Background(), "choir.public_route", "$.route_path", route)
	if err != nil {
		t.Fatalf("route %s: %v", route, err)
	}
	webListDeleteObject(t, f, obj.CanonicalID)
}

func webListLatestVersion(t *testing.T, f frontFixture, doc string) string {
	t.Helper()
	versions, err := publishedVersions(context.Background(), f.svc.ogStore(), webListPublicationCanonical(t, doc))
	if err != nil || len(versions) == 0 {
		t.Fatalf("versions of %s: %+v %v", doc, versions, err)
	}
	return versions[len(versions)-1].CanonicalID
}

func webListManifestID(t *testing.T, f frontFixture, versionID string) string {
	t.Helper()
	edges, err := f.svc.ogStore().ListEdgesByKind(context.Background(), versionID, "has_manifest")
	if err != nil || len(edges) == 0 {
		t.Fatalf("manifest of %s: %+v %v", versionID, edges, err)
	}
	return edges[0].ToID
}

func webListSetManifestPrivate(t *testing.T, f frontFixture, manifestID string) {
	t.Helper()
	manifest, err := f.svc.ogStore().GetObject(context.Background(), manifestID)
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
	webListExecOne(t, f, `UPDATE og_objects SET body = ?, body_ref = '' WHERE canonical_id = ?`, raw, manifestID)
}

func webListDeleteManifestEdge(t *testing.T, f frontFixture, versionID string) {
	t.Helper()
	webListExecOne(t, f, `DELETE FROM og_edges WHERE from_id = ? AND kind = 'has_manifest'`, versionID)
}

func webListRepublish(t *testing.T, f frontFixture, doc string, revision int, policy json.RawMessage) {
	t.Helper()
	if _, err := f.svc.PublishTexture(context.Background(), PublishTextureRequest{
		OwnerID:          "paper-owner",
		SourceDocID:      doc,
		SourceRevisionID: fmt.Sprintf("%s-rev-%d", doc, revision),
		RevisionNumber:   revision,
		Title:            "Bridge closes revised",
		Content:          "The old bridge closes again for the web list fixture.",
		AccessPolicy:     policy,
		RequestedBy:      "paper-owner",
		PublishMode:      PublishModeAuto,
	}); err != nil {
		t.Fatalf("republish %s v%d: %v", doc, revision, err)
	}
}

func webListClipByID(clips []PodcastClip, id string) *PodcastClip {
	for i := range clips {
		if clips[i].ClipID == id {
			return &clips[i]
		}
	}
	return nil
}

func webListAssertClips(t *testing.T, label string, got *PodcastClipsResponse, p *webListClipsFixture, wantTarget, wantControl bool) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: nil response", label)
	}
	target := webListClipByID(got.Clips, p.targetClipID)
	if wantTarget {
		if target == nil {
			t.Fatalf("%s: missing target clip %s in %+v", label, p.targetClipID, got.Clips)
		}
		if target.Quote != p.targetQuote || target.AudioURL != p.targetAudio || target.Story.Route != p.targetRoute || target.FeedURL != p.targetFeed {
			t.Fatalf("%s: target clip fields = %+v", label, *target)
		}
	} else if target != nil {
		t.Fatalf("%s: leaked target clip %s: %+v", label, p.targetClipID, *target)
	}
	control := webListClipByID(got.Clips, p.controlClipID)
	if wantControl {
		if control == nil {
			t.Fatalf("%s: missing control clip %s in %+v", label, p.controlClipID, got.Clips)
		}
		if control.Quote != p.controlQuote || control.AudioURL != p.controlAudio || control.Story.Route != p.controlRoute {
			t.Fatalf("%s: control clip fields = %+v", label, *control)
		}
	} else if control != nil {
		t.Fatalf("%s: unexpected control clip in target-only read: %+v", label, *control)
	}
	if unfeat := webListClipByID(got.Clips, p.unfeaturedID); unfeat != nil {
		t.Fatalf("%s: unfeatured clip leaked: %+v", label, *unfeat)
	}
}

func TestWebListPodcastClipsVisibilityAndWarmCache(t *testing.T) {
	private := json.RawMessage(`{"visibility":"private","route":"public"}`)
	public := json.RawMessage(`{"visibility":"public","route":"public"}`)
	targetDoc := "doc-bridge"

	cases := []struct {
		name              string
		namedVisible      bool
		unfilteredVisible bool
		mutate            func(t *testing.T, p *webListClipsFixture)
	}{
		{name: "superseded by newer public version positive", namedVisible: true, unfilteredVisible: true, mutate: func(t *testing.T, p *webListClipsFixture) {
			webListRepublish(t, p.f, targetDoc, 2, public)
		}},
		{name: "withdrawn story", mutate: func(t *testing.T, p *webListClipsFixture) {
			webListSetPublicationState(t, p.f, webListPublicationCanonical(t, targetDoc), "withdrawn")
		}},
		{name: "unpublished story", mutate: func(t *testing.T, p *webListClipsFixture) {
			webListSetPublicationState(t, p.f, webListPublicationCanonical(t, targetDoc), "unpublished")
		}},
		{name: "tombstoned story", mutate: func(t *testing.T, p *webListClipsFixture) {
			webListTombstone(t, p.f, webListPublicationCanonical(t, targetDoc))
		}},
		{name: "tombstoned route", mutate: func(t *testing.T, p *webListClipsFixture) {
			webListTombstoneRoute(t, p.f, p.targetRoute)
		}},
		{name: "missing route", mutate: func(t *testing.T, p *webListClipsFixture) {
			webListDeleteRoute(t, p.f, p.targetRoute)
		}},
		{name: "superseded by private latest version", mutate: func(t *testing.T, p *webListClipsFixture) {
			webListRepublish(t, p.f, targetDoc, 2, private)
		}},
		{name: "private latest manifest", mutate: func(t *testing.T, p *webListClipsFixture) {
			webListSetManifestPrivate(t, p.f, webListManifestID(t, p.f, webListLatestVersion(t, p.f, targetDoc)))
		}},
		{name: "tombstoned latest manifest", mutate: func(t *testing.T, p *webListClipsFixture) {
			webListTombstone(t, p.f, webListManifestID(t, p.f, webListLatestVersion(t, p.f, targetDoc)))
		}},
		{name: "missing latest manifest", mutate: func(t *testing.T, p *webListClipsFixture) {
			webListDeleteObject(t, p.f, webListManifestID(t, p.f, webListLatestVersion(t, p.f, targetDoc)))
		}},
		{name: "missing latest manifest edge", mutate: func(t *testing.T, p *webListClipsFixture) {
			webListDeleteManifestEdge(t, p.f, webListLatestVersion(t, p.f, targetDoc))
		}},
		{name: "tombstoned latest version", mutate: func(t *testing.T, p *webListClipsFixture) {
			webListTombstone(t, p.f, webListLatestVersion(t, p.f, targetDoc))
		}},
		{name: "missing latest version", mutate: func(t *testing.T, p *webListClipsFixture) {
			webListDeleteObject(t, p.f, webListLatestVersion(t, p.f, targetDoc))
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newWebListClipsFixture(t)
			s := p.f.svc
			ctx := context.Background()

			// Warm named target, named control and unfiltered caches while public.
			warmTarget, err := s.ListPodcastClips(ctx, []string{p.targetRoute}, nil, 0)
			if err != nil {
				t.Fatalf("warm named target: %v", err)
			}
			webListAssertClips(t, "warm named target", warmTarget, p, true, false)
			warmControl, err := s.ListPodcastClips(ctx, []string{p.controlRoute}, nil, 0)
			if err != nil {
				t.Fatalf("warm named control: %v", err)
			}
			webListAssertClips(t, "warm named control", warmControl, p, false, true)
			warmAll, err := s.ListPodcastClips(ctx, nil, nil, 0)
			if err != nil {
				t.Fatalf("warm unfiltered: %v", err)
			}
			webListAssertClips(t, "warm unfiltered", warmAll, p, true, true)

			tc.mutate(t, p)

			// The stored clip index still names the target clip: only a
			// delivery-time stored-route visibility check can hide it.
			idx, err := s.getPodcastIndex(ctx, s.ogStore(), "clips:"+p.targetRoute)
			if err != nil || !podcastContains(idx.Clips, p.targetClipID) {
				t.Fatalf("stale index precondition: %v %v", idx.Clips, err)
			}

			namedHit, err := s.ListPodcastClips(ctx, []string{p.targetRoute}, nil, 0)
			if err != nil {
				t.Fatalf("named cache hit: %v", err)
			}
			webListAssertClips(t, "named cache hit", namedHit, p, tc.namedVisible, false)

			controlHit, err := s.ListPodcastClips(ctx, []string{p.controlRoute}, nil, 0)
			if err != nil {
				t.Fatalf("control cache hit: %v", err)
			}
			webListAssertClips(t, "control cache hit", controlHit, p, false, true)

			allHit, err := s.ListPodcastClips(ctx, nil, nil, 0)
			if err != nil {
				t.Fatalf("unfiltered cache hit: %v", err)
			}
			webListAssertClips(t, "unfiltered cache hit", allHit, p, tc.unfilteredVisible, true)

			s.podcastCache.reset()
			namedCold, err := s.ListPodcastClips(ctx, []string{p.targetRoute}, nil, 0)
			if err != nil {
				t.Fatalf("named cold: %v", err)
			}
			webListAssertClips(t, "named cold", namedCold, p, tc.namedVisible, false)

			allCold, err := s.ListPodcastClips(ctx, nil, nil, 0)
			if err != nil {
				t.Fatalf("unfiltered cold: %v", err)
			}
			webListAssertClips(t, "unfiltered cold", allCold, p, tc.unfilteredVisible, true)

			s.podcastCache.reset()
			controlCold, err := s.ListPodcastClips(ctx, []string{p.controlRoute}, nil, 0)
			if err != nil {
				t.Fatalf("control cold: %v", err)
			}
			webListAssertClips(t, "control cold", controlCold, p, false, true)

			clipRead, clipErr := s.ReadPublishedPodcast(ctx, PublishedPodcastQuery{ClipID: p.targetClipID})
			if tc.namedVisible {
				if clipErr != nil || clipRead == nil || clipRead.ClipID != p.targetClipID || clipRead.Quote != p.targetQuote {
					t.Fatalf("direct clip read: %+v %v", clipRead, clipErr)
				}
			} else if !errors.Is(clipErr, errPodcastNotReadable) {
				t.Fatalf("direct clip read err = %v, want errPodcastNotReadable", clipErr)
			}

			epRead, epErr := s.ReadPublishedPodcast(ctx, PublishedPodcastQuery{
				EpisodeID: p.targetEpID,
				Start:     f64p(0),
				End:       f64p(30),
			})
			if epErr != nil || epRead == nil || epRead.SourceKind != "podcast_transcript" || len(epRead.Blocks) == 0 {
				t.Fatalf("standalone episode read: %+v %v", epRead, epErr)
			}
		})
	}
}

func TestWebListPodcastClipsOlderPublicNamedPositiveAndWindow(t *testing.T) {
	p := newWebListClipsFixture(t)
	s := p.f.svc
	ctx := context.Background()
	setFrontStoryTime(t, p.f.store, "paper-owner", "doc-bridge", time.Now().AddDate(0, -6, 0))
	s.podcastCache.reset()

	named, err := s.ListPodcastClips(ctx, []string{p.targetRoute}, nil, 0)
	if err != nil {
		t.Fatalf("named older public: %v", err)
	}
	webListAssertClips(t, "named older public", named, p, true, false)

	all, err := s.ListPodcastClips(ctx, nil, nil, 0)
	if err != nil {
		t.Fatalf("unfiltered older public: %v", err)
	}
	// The unfiltered 72 h window still excludes the six-month-old story; the
	// recent control remains, not because of visibility.
	webListAssertClips(t, "unfiltered older public", all, p, false, true)

	ep, err := s.ReadPublishedPodcast(ctx, PublishedPodcastQuery{EpisodeID: p.targetEpID, Start: f64p(0), End: f64p(30)})
	if err != nil || ep == nil || len(ep.Blocks) == 0 {
		t.Fatalf("older public episode read: %+v %v", ep, err)
	}
}

func TestWebListPodcastClipsFeaturedFeedAndEpisodeControls(t *testing.T) {
	p := newWebListClipsFixture(t)
	s := p.f.svc
	ctx := context.Background()
	if got, err := s.ListPodcastClips(ctx, []string{p.unfeaturedRoute}, nil, 0); err != nil || len(got.Clips) != 0 {
		t.Fatalf("unfeatured named read = %+v %v, want empty", got, err)
	}
	// Warm target and unfiltered while both featured.
	if got, err := s.ListPodcastClips(ctx, []string{p.targetRoute}, nil, 0); err != nil || len(got.Clips) != 1 {
		t.Fatalf("warm target: %+v %v", got, err)
	}
	if got, err := s.ListPodcastClips(ctx, nil, nil, 0); err != nil || len(got.Clips) != 2 {
		t.Fatalf("warm unfiltered: %+v %v", got, err)
	}
	if _, err := s.SetPodcastFeedsListed(ctx, []PodcastFeedListing{{FeedURL: p.targetFeed, Title: p.targetShow}}, false); err != nil {
		t.Fatalf("delist target feed: %v", err)
	}
	named, err := s.ListPodcastClips(ctx, []string{p.targetRoute}, nil, 0)
	if err != nil || len(named.Clips) != 0 {
		t.Fatalf("delisted named read = %+v %v, want empty", named, err)
	}
	all, err := s.ListPodcastClips(ctx, nil, nil, 0)
	if err != nil {
		t.Fatalf("delisted unfiltered read: %v", err)
	}
	webListAssertClips(t, "delisted unfiltered", all, p, false, true)
	if _, err := s.ReadPublishedPodcast(ctx, PublishedPodcastQuery{EpisodeID: p.targetEpID, Start: f64p(0), End: f64p(30)}); !errors.Is(err, errPodcastNotReadable) {
		t.Fatalf("delisted target episode read err = %v, want errPodcastNotReadable", err)
	}
	if ep, err := s.ReadPublishedPodcast(ctx, PublishedPodcastQuery{EpisodeID: p.controlEpID, Start: f64p(0), End: f64p(30)}); err != nil || ep == nil || len(ep.Blocks) == 0 {
		t.Fatalf("control episode read: %+v %v", ep, err)
	}
}

func TestWebListPodcastClipsGuestAndHostHandlersHideWarmRevokedClips(t *testing.T) {
	p := newWebListClipsFixture(t)
	s := p.f.svc
	ctx := context.Background()
	if _, err := s.ListPodcastClips(ctx, []string{p.targetRoute, p.controlRoute}, nil, 0); err != nil {
		t.Fatalf("warm named pair: %v", err)
	}
	if _, err := s.ListPodcastClips(ctx, nil, nil, 0); err != nil {
		t.Fatalf("warm unfiltered: %v", err)
	}
	webListSetPublicationState(t, p.f, webListPublicationCanonical(t, "doc-bridge"), "withdrawn")

	h := NewHandler(s)
	decoded := func(rec *httptest.ResponseRecorder, label string) *PodcastClipsResponse {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status %d body %s", label, rec.Code, rec.Body.String())
		}
		var out PodcastClipsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s decode: %v (%s)", label, err, rec.Body.String())
		}
		return &out
	}
	namedQuery := "?route=" + url.QueryEscape(p.targetRoute) + "&route=" + url.QueryEscape(p.controlRoute) + "&limit=200"
	hostPair := httptest.NewRequest(http.MethodGet, PodcastClipsPath+namedQuery, nil)
	hostPair.RemoteAddr = "127.0.0.1:40000"
	hostPair.Header.Set("X-Internal-Caller", "true")
	rec := httptest.NewRecorder()
	h.HandlePodcastClips(rec, hostPair)
	webListAssertClips(t, "host named pair", decoded(rec, "host named pair"), p, false, true)

	hostAll := httptest.NewRequest(http.MethodGet, PodcastClipsPath+"?limit=200", nil)
	hostAll.RemoteAddr = "127.0.0.1:40000"
	hostAll.Header.Set("X-Internal-Caller", "true")
	rec = httptest.NewRecorder()
	h.HandlePodcastClips(rec, hostAll)
	webListAssertClips(t, "host unfiltered", decoded(rec, "host unfiltered"), p, false, true)

	reader := &vmctl.GuestOwnership{Found: true, UserID: "reader-owner", ComputerID: "computer-reader"}
	if err := h.ConfigureGuestBinding(fakeGuestLookup{"10.200.1.2": reader}); err != nil {
		t.Fatal(err)
	}
	guestPair := httptest.NewRequest(http.MethodGet, PublishedPodcastClipsPath+namedQuery, nil)
	guestPair.RemoteAddr = "10.200.1.2:40000"
	rec = httptest.NewRecorder()
	h.HandleInternalPublishedPodcastClips(rec, guestPair)
	webListAssertClips(t, "guest named pair", decoded(rec, "guest named pair"), p, false, true)

	guestAll := httptest.NewRequest(http.MethodGet, PublishedPodcastClipsPath+"?limit=200", nil)
	guestAll.RemoteAddr = "10.200.1.2:40000"
	rec = httptest.NewRecorder()
	h.HandleInternalPublishedPodcastClips(rec, guestAll)
	webListAssertClips(t, "guest unfiltered", decoded(rec, "guest unfiltered"), p, false, true)
}

func TestWebListPodcastClipsSkipsMalformedNamedRoutes(t *testing.T) {
	p := newWebListClipsFixture(t)
	s := p.f.svc
	ctx := context.Background()
	if got, err := s.ListPodcastClips(ctx, []string{"/\x00", "/\xff"}, nil, 0); err != nil || len(got.Clips) != 0 {
		t.Fatalf("malformed-only read = %+v %v, want empty", got, err)
	}
	got, err := s.ListPodcastClips(ctx, []string{"/\x00", "/pub/a\x00b", "/\xff", p.controlRoute}, nil, 0)
	if err != nil {
		t.Fatalf("malformed mixed read: %v", err)
	}
	webListAssertClips(t, "malformed mixed", got, p, false, true)
}

func TestWebListPodcastClipsConcurrentWarmHitsAfterWithdrawal(t *testing.T) {
	p := newWebListClipsFixture(t)
	s := p.f.svc
	ctx := context.Background()
	if _, err := s.ListPodcastClips(ctx, []string{p.targetRoute}, nil, 0); err != nil {
		t.Fatalf("warm named target: %v", err)
	}
	if _, err := s.ListPodcastClips(ctx, nil, nil, 0); err != nil {
		t.Fatalf("warm unfiltered: %v", err)
	}
	webListSetPublicationState(t, p.f, webListPublicationCanonical(t, "doc-bridge"), "withdrawn")

	const workers = 6
	var wg sync.WaitGroup
	errs := make(chan error, workers*2)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			named, err := s.ListPodcastClips(ctx, []string{p.targetRoute}, nil, 0)
			if err != nil {
				errs <- fmt.Errorf("worker %d named: %w", i, err)
				return
			}
			if webListClipByID(named.Clips, p.targetClipID) != nil {
				errs <- fmt.Errorf("worker %d named leaked target", i)
				return
			}
			all, err := s.ListPodcastClips(ctx, nil, nil, 0)
			if err != nil {
				errs <- fmt.Errorf("worker %d unfiltered: %w", i, err)
				return
			}
			if webListClipByID(all.Clips, p.targetClipID) != nil {
				errs <- fmt.Errorf("worker %d unfiltered leaked target", i)
				return
			}
			if webListClipByID(all.Clips, p.controlClipID) == nil {
				errs <- fmt.Errorf("worker %d unfiltered dropped control", i)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}
