package platform

// The clip matcher's listing. Failure list:
//   T1. a feed with many episodes is cut to its share of a fair batch, so the
//       matcher never sees most transcribed episodes (the transcription queue's
//       listing was used: 500 at most, untranscribed included);
//   T2. an untranscribed episode, one older than since, or one of a feed that
//       is not featured is listed;
//   T3. the answer is not newest first, or a limit does not keep the newest;
//   T4. the HTTP read need=transcribed is clamped to the queue's 500;
//   T5. a featured feed with no episode index is silently left out.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestT1_T2_T3_TheMatcherListingHoldsEveryTranscribedEpisode(t *testing.T) {
	f := newFrontFixture(t)
	ctx := context.Background()
	busy, quiet := "https://busy.example.test/b.xml", "https://quiet.example.test/q.xml"
	listFeeds(t, f, busy, quiet)
	var eps []PodcastEpisodeIn
	mk := func(feed, guid string, ago time.Duration) {
		e := podcastFixtureEpisode(guid, 100)
		e.FeedURL, e.Published = feed, time.Now().UTC().Add(-ago).Format(time.RFC3339)
		eps = append(eps, e)
	}
	// 30 busy-feed episodes (more than one round), one quiet, one too old.
	for i := 0; i < 30; i++ {
		mk(busy, fmt.Sprintf("b%02d", i), time.Duration(i+1)*time.Minute)
	}
	mk(quiet, "q1", 2*time.Hour)
	mk(quiet, "old", 100*time.Hour)
	mk(busy, "untranscribed", 30*time.Second)
	if _, _, _, err := f.svc.RecordPodcastEpisodes(ctx, eps); err != nil {
		t.Fatal(err)
	}
	for _, e := range eps {
		if e.GUID != "untranscribed" {
			seedTranscript(t, f, PodcastEpisodeID(e.FeedURL, e.GUID), 100, "words", nil)
		}
	}
	got, err := f.svc.ListTranscribedPodcastEpisodes(ctx, time.Now().Add(-48*time.Hour), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 31 {
		t.Fatalf("T1/T2: %d episodes, want the 31 transcribed ones inside the window", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i].Published.After(got[i-1].Published) {
			t.Fatalf("T3: not newest first at %d", i)
		}
	}
	two, err := f.svc.ListTranscribedPodcastEpisodes(ctx, time.Now().Add(-48*time.Hour), 2)
	if err != nil || len(two) != 2 || two[0].GUID != "b00" || two[1].GUID != "b01" {
		t.Fatalf("T3: limit 2 = %v, %v", two, err)
	}
	// T4: the HTTP read, asked for more than the queue's 500, answers them all.
	req := httptest.NewRequest(http.MethodGet, PodcastEpisodesPath+"?need=transcribed&limit=3000&scope=featured", nil)
	req.Header.Set("X-Internal-Caller", "true")
	w := httptest.NewRecorder()
	NewHandler(f.svc).HandlePodcastEpisodes(w, req)
	var ans struct {
		Episodes []PodcastEpisode `json:"episodes"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &ans) != nil || len(ans.Episodes) != 32 {
		t.Fatalf("T4: %d, %d episodes (want 32 with no since)", w.Code, len(ans.Episodes))
	}
	// T5: the quiet feed loses its index, as one written before it existed.
	norm, err := NormalizeFeedURL(quiet)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.deletePodcastIndex(ctx, f.svc.ogStore(), podcastFeedEpisodeIndexKey(norm)); err != nil {
		t.Fatal(err)
	}
	all, err := f.svc.ListTranscribedPodcastEpisodes(ctx, time.Now().Add(-48*time.Hour), 0)
	if err != nil || len(all) != 31 {
		t.Fatalf("T5: %d episodes without the quiet feed's index, want 31; %v", len(all), err)
	}
	// An unfeatured feed's episodes are never offered to the public matcher.
	if _, err := f.svc.SetPodcastFeedsListed(ctx, []PodcastFeedListing{{FeedURL: busy, Title: "Listed"}}, false); err != nil {
		t.Fatal(err)
	}
	rest, err := f.svc.ListTranscribedPodcastEpisodes(ctx, time.Now().Add(-48*time.Hour), 0)
	if err != nil || len(rest) != 1 || rest[0].GUID != "q1" {
		t.Fatalf("T2: after unlisting the busy feed: %v, %v", rest, err)
	}
}
