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
