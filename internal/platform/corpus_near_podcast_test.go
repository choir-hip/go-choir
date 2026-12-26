package platform

// Failure list for podcast sources in CorpusNear and Research, before implementation.
//
// P1 A capture, publication or text misses a matching transcript, embeds twice,
//    loses the time window or returns a link with incorrectly rounded timestamps.
// P2 An account-only feed, a newly unfeatured episode or a tombstoned transcript
//    or episode leaks through a stale vector. A byte cut goes unreported.
// P3 An absent passage table hides captures and stories, or a different SQL
//    failure or timeout masquerades as an empty podcast list.
// P4 A cell cannot inspect a passage or prints the quote in the result summary.
// P5 Research sends the wrong scope, exceeds the shared deadline or budget,
//    repeats a show or episode, or places outside speech in a trusted frame.
// P6 An unavailable or malformed near response loses other digest sections or
//    silently omits the degradation and podcast count.

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func TestCorpusNearPodcastSources(t *testing.T) {
	f := newRankFixture(t)
	ctx := context.Background()
	f.page(t, "seed", "harbor", 10, time.Now().UTC())
	f.story(t, "doc", 1, "Strike", "Harbor strike vec10", time.Time{})
	const published = "2026-12-24T00:00:00Z"
	ep := putTestEpisode(t, f.svc, "Harbor", "At the quay", published)
	segs := []PodcastSegment{{Start: 1.2346, End: 19.9874, Text: "A union delegate spoke. vec10"}}
	putTestTranscriptSegments(t, f.svc, ep, segs, false)
	setPrivatePodcastEpisode(t, f.svc, "Private", "Confidential", segs)
	f.pass(t)
	pub, _ := f.versionOf(t, "Strike", 1)
	for _, q := range []CorpusNearRequest{{CaptureID: f.id(t, "seed")}, {StoryID: pub}, {Text: "harbor"}} {
		q.OwnerID, q.ComputerID, q.K = f.owner, f.computer, 2
		before := f.emb.Calls.Load()
		r, err := f.store.CorpusNear(ctx, q)
		if err != nil || len(r.PodcastPassages) != 1 {
			t.Fatalf("near %+v: %+v %v", q, r, err)
		}
		p := r.PodcastPassages[0]
		if p.EpisodeID != ep.EpisodeID || p.Show != ep.Show || p.EpisodeTitle != ep.Title || p.Published != published || p.Quote != segs[0].Text || p.StartSec != segs[0].Start || p.EndSec != segs[0].End || p.Score < 0.89 || p.URL != "podcast:ep:"+ep.EpisodeID+"#t=1235-19987" {
			t.Fatalf("bad source: %+v", p)
		}
		if calls := f.emb.Calls.Load() - before; q.Text == "" && calls != 0 || q.Text != "" && calls != 1 {
			t.Fatalf("near %+v made %d embedding calls", q, calls)
		}
	}
	q := CorpusNearRequest{OwnerID: f.owner, ComputerID: f.computer, CaptureID: f.id(t, "seed")}
	check := func(want int) {
		t.Helper()
		r, err := f.store.CorpusNear(ctx, q)
		if err != nil || r.Unavailable != "" || len(r.PodcastPassages) != want {
			t.Fatalf("want %d passages: %+v %v", want, r, err)
		}
	}
	q.Until = "2026-12-24"
	check(0)
	q.Until = ""
	q.Since = "2026-12-25"
	check(0)
	q.Since = ""
	old := corpusAnswerBytesVar
	corpusAnswerBytesVar = corpusAnswerSlack + 1
	r, err := f.store.CorpusNear(ctx, q)
	corpusAnswerBytesVar = old
	raw, _ := json.Marshal(r)
	if err != nil || len(raw) > corpusAnswerSlack+1 || !slices.Contains(r.Cut, "podcast_passages") || len(r.PodcastPassages) != 0 {
		t.Fatalf("cut: %s %v", raw, err)
	}
	for _, listed := range []bool{false, true} {
		if _, err := f.svc.SetPodcastFeedsListed(ctx, []PodcastFeedListing{{FeedURL: ep.FeedURL, Title: ep.Show}}, listed); err != nil {
			t.Fatal(err)
		}
		if listed {
			check(1)
		} else {
			check(0)
		}
	}
	for _, kind := range []objectgraph.ObjectKind{ogKindPodcastTranscript, ogKindPodcastEpisode} {
		id, err := podcastCanonical(kind, ep.EpisodeID)
		if err != nil {
			t.Fatal(err)
		}
		for _, gone := range []bool{true, false} {
			if _, err := f.store.corpus().Exec("UPDATE og_objects SET tombstone=? WHERE canonical_id=?", gone, id); err != nil {
				t.Fatal(err)
			}
			if gone {
				check(0)
			} else {
				check(1)
			}
		}
	}
}

func TestCorpusNearPodcastTableIsolation(t *testing.T) {
	f := newRankFixture(t)
	f.page(t, "seed", "harbor", 10, time.Now().UTC())
	f.story(t, "doc", 1, "Strike", "Harbor strike vec10", time.Time{})
	f.pass(t)
	q := CorpusNearRequest{OwnerID: f.owner, ComputerID: f.computer, Text: "harbor"}
	if _, err := f.store.corpus().Exec("ALTER TABLE vec_podcast_passages RENAME COLUMN ordinal TO broken_ordinal"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.CorpusNear(context.Background(), q); err == nil {
		t.Fatal("a broken query silently lost the passage list")
	}
	if _, err := f.store.corpus().Exec("DROP TABLE vec_podcast_passages"); err != nil {
		t.Fatal(err)
	}
	for _, ready := range []bool{true, false} {
		f.store.vec.ready.Store(ready)
		r, err := f.store.CorpusNear(context.Background(), q)
		if err != nil || len(r.Captures) != 1 || len(r.Stories) != 1 || len(r.PodcastPassages) != 0 || r.Partial != "" || f.store.VectorsReady() != ready {
			t.Fatalf("absent passage table (ready=%t): %+v %v", ready, r, err)
		}
	}
}
