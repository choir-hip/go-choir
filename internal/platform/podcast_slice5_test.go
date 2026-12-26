package platform

// Podcast Slice 5: malformed ?route= query parameters containing NUL bytes or
// invalid UTF-8 must not reach PostgreSQL JSONB metadata lookup (error 22021 /
// HTTP 500). Ways it can fail, written before the code:
//   RF1. ?route=%00 (or a route containing an embedded NUL byte) triggers a
//        database error / HTTP 500 instead of returning HTTP 200 with empty clips.
//   RF2. ?route=%FF (or a route containing invalid UTF-8) triggers a database
//        error / HTTP 500 instead of returning HTTP 200 with empty clips.
//   RF3. Mixing malformed routes (%00, %FF) with a valid public sibling route
//        errors out or drops the valid sibling route's clips.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestPodcastSlice5_MalformedRoutesSkipCleanlyAndKeepValidSiblings(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	feed := "https://feeds.example.test/slice5-routes.xml"
	listFeeds(t, f, feed)
	ep := podcastFixtureEpisode("s5-1", 900)
	ep.FeedURL = feed
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{ep}); err != nil {
		t.Fatal(err)
	}
	epID := PodcastEpisodeID(feed, "s5-1")
	seedTranscript(t, f, epID, 900, "shipping lanes stayed clear", nil)

	pubResp := publishStoryRevision(t, f.svc, "doc-s5-valid", 1, "Valid Shipping", "Body.", nil)
	if _, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{{
		StoryRoute: pubResp.RoutePath, EpisodeID: epID, Start: 10, End: 40,
		Quote: "shipping lanes stayed clear", Support: 0.9,
	}}); err != nil {
		t.Fatal(err)
	}

	h := NewHandler(f.svc)
	doGet := func(rawQuery string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, PublishedPodcastClipsPath+"?"+rawQuery, nil)
		req.RemoteAddr = "127.0.0.1:40000"
		req.Header.Set("X-Internal-Caller", "true")
		rec := httptest.NewRecorder()
		h.HandleInternalPublishedPodcastClips(rec, req)
		return rec
	}

	// RF1: NUL byte alone returns HTTP 200 with empty clips.
	for name, q := range map[string]string{
		"RF1_nul_only":      "route=%00",
		"RF1_nul_embedded":  "route=/pub/bad%00route",
		"RF2_invalid_utf8":  "route=%FF",
		"RF2_utf8_embedded": "route=/pub/bad%FE%FFroute",
		"RF1_RF2_both":      "route=%00&route=%FF",
	} {
		t.Run(name, func(t *testing.T) {
			f.svc.podcastCache.reset()
			rec := doGet(q)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: status = %d, body = %s, want 200", name, rec.Code, rec.Body.String())
			}
			var got PodcastClipsResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("%s: decode response: %v (body=%s)", name, err, rec.Body.String())
			}
			if len(got.Clips) != 0 {
				t.Fatalf("%s: got %d clips, want 0", name, len(got.Clips))
			}
		})
	}

	// RF3: valid sibling route still returns its clips alongside malformed routes.
	t.Run("RF3_malformed_with_valid_sibling", func(t *testing.T) {
		f.svc.podcastCache.reset()
		rec := doGet("route=%00&route=%FF&route=/pub/bad%00x&route=" + url.QueryEscape(pubResp.RoutePath))
		if rec.Code != http.StatusOK {
			t.Fatalf("RF3: status = %d, body = %s, want 200", rec.Code, rec.Body.String())
		}
		var got PodcastClipsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("RF3: decode response: %v (body=%s)", err, rec.Body.String())
		}
		if len(got.Clips) != 1 || got.Clips[0].Story.Route != pubResp.RoutePath {
			t.Fatalf("RF3: got %+v, want single clip for %s", got.Clips, pubResp.RoutePath)
		}
	})

	// Direct filterPublicRoutes check with raw strings.
	t.Run("filterPublicRoutes_direct", func(t *testing.T) {
		og, err := f.svc.podcastStore()
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.svc.filterPublicRoutes(ctx, og, []string{
			"/\x00",
			"/pub/a\x00b",
			"/\xff",
			string([]byte{'/', 'p', 'u', 'b', '/', 0xfe, 0xff}),
			pubResp.RoutePath,
		})
		if err != nil {
			t.Fatalf("filterPublicRoutes: %v", err)
		}
		if len(got) != 1 || got[0] != pubResp.RoutePath {
			t.Fatalf("filterPublicRoutes got %q, want [%q]", got, pubResp.RoutePath)
		}
	})
}

func TestPodcastSlice5_NewlineRouteDoesNotPoisonMultiRouteCache(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	feed := "https://feeds.example.test/slice5-nl.xml"
	listFeeds(t, f, feed)
	ep := podcastFixtureEpisode("s5-nl-1", 900)
	ep.FeedURL = feed
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{ep}); err != nil {
		t.Fatal(err)
	}
	epID := PodcastEpisodeID(feed, "s5-nl-1")
	seedTranscript(t, f, epID, 900, "harbor cranes moved cargo steadily", nil)

	pubA := publishStoryRevision(t, f.svc, "doc-s5-nl-a", 1, "Slice 5 NL A", "Body A.", nil)
	pubB := publishStoryRevision(t, f.svc, "doc-s5-nl-b", 1, "Slice 5 NL B", "Body B.", nil)
	for _, r := range []struct {
		route string
		start float64
		end   float64
	}{
		{pubA.RoutePath, 10, 40},
		{pubB.RoutePath, 50, 80},
	} {
		if _, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{{
			StoryRoute: r.route, EpisodeID: epID, Start: r.start, End: r.end,
			Quote: "harbor cranes moved cargo steadily", Support: 0.9,
		}}); err != nil {
			t.Fatal(err)
		}
	}

	pair := []string{pubA.RoutePath, pubB.RoutePath}
	resp, err := f.svc.ListPodcastClips(ctx, pair, nil, 10)
	if err != nil {
		t.Fatalf("initial pair read: %v", err)
	}
	if len(resp.Clips) != 2 {
		t.Fatalf("initial pair read: got %d clips, want 2", len(resp.Clips))
	}

	f.svc.podcastCache.reset()
	poison := []string{pubA.RoutePath + "\n" + pubB.RoutePath}
	pResp, err := f.svc.ListPodcastClips(ctx, poison, nil, 10)
	if err != nil {
		t.Fatalf("newline route read: %v", err)
	}
	if len(pResp.Clips) != 0 {
		t.Fatalf("newline route read: got %d clips, want 0", len(pResp.Clips))
	}

	// Must NOT reset cache here: verifies the newline request did not poison pair's key.
	afterResp, err := f.svc.ListPodcastClips(ctx, pair, nil, 10)
	if err != nil {
		t.Fatalf("pair read after newline request: %v", err)
	}
	if len(afterResp.Clips) != 2 {
		t.Fatalf("pair read after newline request: got %d clips, want 2 (cache poisoned)", len(afterResp.Clips))
	}

	// Valid sibling preserved alongside CRLF route.
	sibResp, err := f.svc.ListPodcastClips(ctx, []string{pubA.RoutePath + "\r\n" + pubB.RoutePath, pubA.RoutePath}, nil, 10)
	if err != nil {
		t.Fatalf("sibling read: %v", err)
	}
	if len(sibResp.Clips) != 1 || sibResp.Clips[0].Story.Route != pubA.RoutePath {
		t.Fatalf("sibling read: got %+v, want 1 clip for %s", sibResp.Clips, pubA.RoutePath)
	}

	// All-invalid explicit routes return empty response (never unfiltered "*").
	for name, bad := range map[string][]string{
		"nul":          {"\x00"},
		"invalid_utf8": {"/pub/texture/\xff"},
	} {
		badResp, err := f.svc.ListPodcastClips(ctx, bad, nil, 10)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if badResp.GeneratedAt.IsZero() {
			t.Fatalf("%s: GeneratedAt is zero", name)
		}
		if len(badResp.Clips) != 0 {
			t.Fatalf("%s: got %d clips, want 0", name, len(badResp.Clips))
		}
	}
}
