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
// P7 A passage search error or partial scan, a featured-feed read error, a
//    hydration error or a deadline discards captures and stories, or returns an
//    empty passage list that reads as a successful one.
// P8 Hydrating k episodes at a time drops a passage that a rejected better
//    episode should have made room for.
// P9 A digest's passage-only read still searches the capture and story lists.
// P10 A seed with no stored vector leaves a titled story without passages, or
//    the fallback embeds more than once.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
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
	partial := func(name string) {
		t.Helper()
		r, err := f.store.CorpusNear(context.Background(), q)
		requireKeptPartial(t, name, r, err)
	}
	partial("broken query")
	if _, err := f.store.corpus().Exec("DROP TABLE vec_podcast_passages"); err != nil {
		t.Fatal(err)
	}
	for _, ready := range []bool{true, false} {
		f.store.vec.ready.Store(ready)
		partial(fmt.Sprintf("absent table ready=%t", ready))
		if f.store.VectorsReady() != ready {
			t.Fatalf("a read changed the worker's readiness from %t", ready)
		}
	}
}

// requireKeptPartial: captures and stories are answered, no passage is, and
// the answer says the passage list is partial.
func requireKeptPartial(t *testing.T, name string, r CorpusNearResponse, err error) {
	t.Helper()
	if err != nil || len(r.Captures) != 1 || len(r.Stories) != 1 || len(r.PodcastPassages) != 0 || r.State != "partial" || !strings.Contains(r.Partial, "podcast_passages: ") {
		t.Fatalf("%s: %+v %v", name, r, err)
	}
}

func TestCorpusNearPodcastReadFailures(t *testing.T) {
	f := newRankFixture(t)
	f.page(t, "seed", "harbor", 10, time.Now().UTC())
	f.story(t, "doc", 1, "Strike", "Harbor strike vec10", time.Time{})
	ep := putTestEpisode(t, f.svc, "Harbor", "At the quay", "2026-12-24T00:00:00Z")
	putTestTranscriptSegments(t, f.svc, ep, []PodcastSegment{{Start: 1, End: 19, Text: "A union delegate spoke. vec10"}}, false)
	f.pass(t)
	q := CorpusNearRequest{OwnerID: f.owner, ComputerID: f.computer, Text: "harbor"}

	t.Run("hydration error", func(t *testing.T) {
		graphStatementHook = func(op string) error {
			if op == "objects_get" {
				return errors.New("injected fault")
			}
			return nil
		}
		defer func() { graphStatementHook = nil }()
		r, err := f.store.CorpusNear(context.Background(), q)
		requireKeptPartial(t, "hydration", r, err)
	})
	t.Run("hydration deadline", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		graphStatementHook = func(op string) error {
			if op == "objects_get" {
				cancel()
				return ctx.Err()
			}
			return nil
		}
		defer func() { graphStatementHook = nil }()
		r, err := f.store.CorpusNear(ctx, q)
		requireKeptPartial(t, "deadline in hydration", r, err)
	})
	t.Run("search deadline", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		lists := 0
		old := vectorSearchTxHook
		vectorSearchTxHook = func(c context.Context, _ *sql.Tx) error {
			// stories, captures, then passages
			if lists++; lists == 3 {
				cancel()
			}
			return c.Err()
		}
		defer func() { vectorSearchTxHook = old }()
		r, err := f.store.CorpusNear(ctx, q)
		requireKeptPartial(t, "deadline in search", r, err)
		if !strings.Contains(r.Partial, "the passage search failed") {
			t.Fatalf("deadline reason: %q", r.Partial)
		}
	})
	t.Run("search error", func(t *testing.T) {
		lists := 0
		old := vectorSearchTxHook
		vectorSearchTxHook = func(context.Context, *sql.Tx) error {
			// stories, captures, then passages
			if lists++; lists == 3 {
				return errors.New("injected search fault")
			}
			return nil
		}
		defer func() { vectorSearchTxHook = old }()
		r, err := f.store.CorpusNear(context.Background(), q)
		requireKeptPartial(t, "search error", r, err)
		if !strings.Contains(r.Partial, "the passage search failed") {
			t.Fatalf("search error reason: %q", r.Partial)
		}
	})
	t.Run("partial count keeps verified passages", func(t *testing.T) {
		counts := 0
		old := vectorSearchStageHook
		vectorSearchStageHook = func(_ context.Context, _ *sql.Tx, stage string) error {
			if stage == "count" {
				// stories, captures, then passages
				if counts++; counts == 3 {
					return errors.New("injected count fault")
				}
			}
			return nil
		}
		defer func() { vectorSearchStageHook = old }()
		r, err := f.store.CorpusNear(context.Background(), q)
		if err != nil || len(r.Captures) != 1 || len(r.Stories) != 1 || len(r.PodcastPassages) != 1 || r.State != "partial" || !strings.Contains(r.Partial, "podcast_passages: ") || !strings.Contains(r.Partial, "could not be counted") {
			t.Fatalf("partial count: %+v %v", r, err)
		}
		if r.PodcastPassages[0].EpisodeID != ep.EpisodeID {
			t.Fatalf("partial count took an unverified passage: %+v", r.PodcastPassages)
		}
	})
	t.Run("partial exact keeps savepoints", func(t *testing.T) {
		exacts := 0
		old := vectorSearchStageHook
		vectorSearchStageHook = func(_ context.Context, _ *sql.Tx, stage string) error {
			if stage == "exact" {
				// stories, captures, then passages
				if exacts++; exacts == 3 {
					return errors.New("injected exact fault")
				}
			}
			return nil
		}
		defer func() { vectorSearchStageHook = old }()
		r, err := f.store.CorpusNear(context.Background(), q)
		if err != nil || len(r.Captures) != 1 || len(r.Stories) != 1 || len(r.PodcastPassages) != 1 || r.State != "partial" || !strings.Contains(r.Partial, "podcast_passages: ") || !strings.Contains(r.Partial, "exact scan did not finish") {
			t.Fatalf("partial exact: %+v %v", r, err)
		}
		if r.PodcastPassages[0].EpisodeID != ep.EpisodeID {
			t.Fatalf("partial exact took an unverified passage: %+v", r.PodcastPassages)
		}
	})
	t.Run("featured feeds unreadable", func(t *testing.T) {
		id, err := podcastCanonical(ogKindPodcastIndex, "meta")
		if err != nil {
			t.Fatal(err)
		}
		res, err := f.store.corpus().Exec("UPDATE og_objects SET body=? WHERE canonical_id=?", []byte("[]"), id)
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			t.Fatalf("meta rows %d", n)
		}
		r, err := f.store.CorpusNear(context.Background(), q)
		requireKeptPartial(t, "featured", r, err)
	})
}

func TestCorpusNearPodcastRefillAndPassagesOnly(t *testing.T) {
	f := newRankFixture(t)
	f.page(t, "seed", "harbor", 10, time.Now().UTC())
	f.story(t, "doc", 1, "Strike", "Harbor strike vec10", time.Time{})
	best := putTestEpisode(t, f.svc, "Harbor", "At the quay", "2026-12-24T00:00:00Z")
	putTestTranscriptSegments(t, f.svc, best, []PodcastSegment{{Start: 1, End: 19, Text: "A union delegate spoke. vec10"}}, false)
	next := putTestEpisode(t, f.svc, "Quay", "Second voice", "2026-12-24T00:00:00Z")
	putTestTranscriptSegments(t, f.svc, next, []PodcastSegment{{Start: 1, End: 19, Text: "A port official answered. vec11"}}, false)
	f.pass(t)
	if _, err := f.svc.SetPodcastFeedsListed(context.Background(), []PodcastFeedListing{{FeedURL: best.FeedURL, Title: best.Show}}, false); err != nil {
		t.Fatal(err)
	}
	// vec10 ranks the unfeatured best episode first, so the k=1 read must
	// reject it and hydrate the next episode rather than stop empty.
	q := CorpusNearRequest{OwnerID: f.owner, ComputerID: f.computer, Text: "vec10", K: 1}
	r, err := f.store.CorpusNear(context.Background(), q)
	if err != nil || r.Partial != "" || len(r.PodcastPassages) != 1 || r.PodcastPassages[0].EpisodeID != next.EpisodeID {
		t.Fatalf("refill: %+v %v", r, err)
	}
	q.PodcastOnly = true
	lists := 0
	old := vectorSearchTxHook
	vectorSearchTxHook = func(context.Context, *sql.Tx) error { lists++; return nil }
	defer func() { vectorSearchTxHook = old }()
	r, err = f.store.CorpusNear(context.Background(), q)
	if err != nil || lists != 1 || len(r.Captures) != 0 || len(r.Stories) != 0 || len(r.PodcastPassages) != 1 {
		t.Fatalf("passages only: %d lists %+v %v", lists, r, err)
	}
}
