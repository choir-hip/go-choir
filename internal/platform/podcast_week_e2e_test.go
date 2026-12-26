package platform

// A story stays matchable and served for seven days. Failure list, written
// first:
//   WK1. Matcher.Run, over the real platform routes, drops a story updated 160h
//        ago or an episode published 159h after it;
//   WK2. the unfiltered clips read omits that clip;
//   WK3. a story updated 169h ago is matched (the named-route read, before any
//        direct write, shows a clip), or the unfiltered read serves its clip
//        (stored by a direct write: the named-route read then shows it).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/podcastmatch"
	"github.com/yusefmosiah/go-choir/internal/podcastworker"
)

// operatorShim is the proxy's path mapping onto corpusd's internal routes.
func operatorShim(t *testing.T, svc *Service) *httptest.Server {
	t.Helper()
	h := NewHandler(svc)
	const op = "/api/platform/operator/podcasts/"
	routes := map[string]http.HandlerFunc{
		"/api/platform/publications/front": h.HandleInternalFrontStories,
		"/api/platform/podcast-clips":      h.HandlePodcastClips,
		"/api/platform/podcast-transcript": h.HandlePodcastTranscript,
		op + "episodes":                    h.HandlePodcastEpisodes,
		op + "clips":                       h.HandlePodcastClipsWrite,
		op + "passage-hints":               h.HandlePodcastPassageHints,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handle, ok := routes[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		r.Header.Set("X-Internal-Caller", "true")
		handle(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestPodcastWeekWindowThroughMatcherAndUnfilteredRead(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	story := func(doc, title, body string, age time.Duration) string {
		resp := publishStoryRevision(t, f.svc, doc, 1, title, body, nil)
		setFrontStoryTime(t, f.store, "paper-owner", doc, now.Add(-age))
		return resp.RoutePath
	}
	inside := story("doc-week-ferry", "Harborview ferry Marlin strikes pier in Tessaly Bay, 40 hurt",
		"The coast guard says the vessel lost steering during its morning crossing.", 160*time.Hour)
	outside := story("doc-week-bridge", "Valdoria bans night freight on Merrow Bridge after cracks found",
		"Inspectors found fatigue cracks in the steel deck of the Merrow Bridge in Valdoria.", 169*time.Hour)

	feed := "https://feeds.example.test/week.xml"
	listFeeds(t, f, feed)
	episode := func(guid string, sentences ...string) string {
		t.Helper()
		if _, _, _, err := recordFeatured(f, ctx, []PodcastEpisodeIn{{
			FeedURL: feed, GUID: guid, Show: "Week Show", Title: guid,
			Published: now.Add(-time.Hour).Format(time.RFC3339), DurationSeconds: 900,
			EnclosureURL: "https://cdn.example.test/" + guid + ".mp3",
		}}); err != nil {
			t.Fatal(err)
		}
		fill := []string{"Good morning and welcome.", "The weather stays mild today.", "A listener asks about gardens.", "Traffic is normal this hour.", "More after the break.", "Sports are next.", "Thanks for listening.", "That is all for now."}
		var segs []PodcastSegment
		for i, text := range append(append(append([]string{}, fill...), sentences...), fill...) {
			at := float64(i) * 7
			segs = append(segs, PodcastSegment{Start: at, End: at + 6.5, Text: text})
		}
		id := PodcastEpisodeID(feed, guid)
		if _, _, err := f.svc.PutPodcastTranscript(ctx, PodcastTranscript{EpisodeID: id, Engine: "test", AudioSeconds: 900, Segments: segs}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	episode("week-ferry",
		"A passenger ferry called the Marlin hit a pier in Tessaly Bay this morning.",
		"Forty people were hurt, most of them with minor injuries.",
		"The coast guard says the Harborview vessel lost steering during its crossing.",
		"Rescue boats reached the ferry within minutes of the collision.",
		"Investigators will examine the steering gear in the coming days.")
	bridgeEp := episode("week-bridge",
		"Valdoria has banned night freight on the Merrow Bridge.",
		"Inspectors found fatigue cracks in the steel deck of the crossing.",
		"The Merrow Bridge dates from the nineteen sixties.",
		"Valdoria says trucks must detour until the deck is repaired.",
		"Freight operators warned that the ban will raise costs.")
	for i := 0; i < 120; i++ { // a corpus around them, so rare words are rare
		episode(fmt.Sprintf("week-pad-%d", i), "Nothing to report from the garden club.", "The fair opens on Saturday.", "Apples are in season.")
	}

	srv := operatorShim(t, f.svc)
	client, err := podcastworker.NewClient(srv.URL, "test-key")
	if err != nil {
		t.Fatal(err)
	}
	m := &podcastworker.Matcher{B: client, Params: podcastmatch.DefaultParams, Logf: t.Logf}
	rep, err := m.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Written < 1 {
		t.Fatalf("WK1: nothing written for the 160h story: %+v", rep)
	}

	read := func(query string) map[string]bool {
		t.Helper()
		res, err := http.Get(srv.URL + "/api/platform/podcast-clips?" + query)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("clips read %q: status %d", query, res.StatusCode)
		}
		var ans PodcastClipsResponse
		if err := json.NewDecoder(res.Body).Decode(&ans); err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, c := range ans.Clips {
			got[strings.TrimSpace(c.Story.Route)] = true
		}
		return got
	}
	// The named route skips the unfiltered window, so an empty answer here means
	// the matcher stored nothing for the 169h story. The write below resets the
	// read cache.
	if read("route=" + outside)[outside] {
		t.Fatalf("WK3: the matcher wrote a clip for the 169h story")
	}

	// A clip for the 169h story, written directly: the store takes it (30 days).
	if n, err := f.svc.PutPodcastClips(ctx, []PodcastClipIn{{
		StoryRoute: outside, EpisodeID: bridgeEp, Start: 56, End: 90, Quote: "Valdoria has banned night freight", Support: 0.9,
	}}); err != nil || n != 1 {
		t.Fatalf("WK3 setup: n=%d err=%v", n, err)
	}

	unfiltered := read("limit=300")
	if !unfiltered[inside] {
		t.Fatalf("WK2: unfiltered read omits the 160h story: %v", unfiltered)
	}
	if unfiltered[outside] {
		t.Fatalf("WK3: unfiltered read serves the 169h story")
	}
	if !read("route=" + outside)[outside] {
		t.Fatalf("WK3: the 169h clip is not stored, so the exclusion proves nothing")
	}
}
