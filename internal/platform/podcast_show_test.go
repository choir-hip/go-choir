package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

func TestPodcastShowLivingCatalog(t *testing.T) {
	f := newPodcastCitableFixture(t)
	s := f.lab.svc
	ctx := context.Background()
	norm, _ := NormalizeFeedURL(f.feedURL)
	id := podcastFeedID(norm)
	read := func(q string) podcastShowPage {
		req := httptest.NewRequest("GET", PublishedPodcastPath+"?show_id="+id+"&q="+q, nil)
		req.Header.Set("X-Internal-Caller", "true")
		w := httptest.NewRecorder()
		NewHandler(s).HandleInternalPublishedPodcast(w, req)
		var p podcastShowPage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), f.privateEpisodeID) {
			t.Fatal("private episode exposed")
		}
		if err := texturedoc.ValidateV2(p.Body, p.Sources); err != nil {
			t.Fatal(err)
		}
		if p.Body.Doc.Attrs.ID != id {
			t.Fatal("unstable show identity")
		}
		return p
	}
	p := read("")
	if len(p.Clips) == 0 || len(p.Episodes) != 1 || p.Episodes[0].Excerpt == nil || p.Review.Route != "podcast:show:"+id {
		t.Fatalf("%+v", p)
	}
	for _, src := range p.Sources {
		if src.Selectors[0].Kind != "timestamp_range" || src.Target.ID == src.SourceEntityID {
			t.Fatal(src)
		}
	}
	if _, _, _, err := s.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{{FeedURL: f.feedURL, GUID: "new", Show: f.show, Title: "Later report", Published: "2026-12-25T12:00:00Z", DurationSeconds: 600, EnclosureURL: f.audioURL}}); err != nil {
		t.Fatal(err)
	}
	next := read("")
	if next.Review != p.Review || len(next.Episodes) != 2 || next.Episodes[0].Title != "Later report" {
		t.Fatal(next)
	}
	found := read("HARBOR")
	if len(found.Episodes) != 1 || found.Episodes[0].Review.Route != "podcast:ep:"+f.episodeID {
		t.Fatal(found)
	}
	for i, target := range []TakeRespondsTo{p.Review, found.Episodes[0].Review} {
		in := takeIn("reviewer", takeFixtureAudio(10, i), 10)
		in.RespondsTo = &TakeRespondsTo{Route: target.Route, Title: "forged"}
		got, err := s.PublishTake(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		if got.RespondsTo == nil || *got.RespondsTo != target {
			t.Fatalf("wrong review target: %+v", got.RespondsTo)
		}
	}
	for _, r := range []string{"podcast:ep:" + f.privateEpisodeID, "podcast:show:bogus", "podcast:ep:bad"} {
		if _, err := s.podcastReviewTarget(ctx, r); err == nil {
			t.Fatal(r)
		}
	}
}

func TestPodcastShowCatalogBeyondIntakeIndex(t *testing.T) {
	f := newPodcastCitableFixture(t)
	ctx := context.Background()
	s := f.lab.svc
	norm, _ := NormalizeFeedURL(f.feedURL)
	id := podcastFeedID(norm)
	var rows []PodcastEpisodeIn
	for i := 0; i < 55; i++ {
		key := fmt.Sprintf("archive-%02d", i)
		rows = append(rows, PodcastEpisodeIn{FeedURL: f.feedURL, GUID: key, Show: f.show, Title: key, Published: "2026-12-25T12:00:00Z", DurationSeconds: 600, EnclosureURL: f.audioURL})
	}
	if _, _, _, err := s.RecordPodcastEpisodes(ctx, rows); err != nil {
		t.Fatal(err)
	}
	og := s.ogStore()
	ep, err := s.getPodcastEpisode(ctx, og, f.episodeID)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := podcastObject(ogKindPodcastEpisode, f.episodeID, *ep, map[string]any{"has_transcript": true}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err = og.PutObject(corpusdWriter(ctx), legacy); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for cursor := ""; ; {
		p, err := s.podcastShow(ctx, id, "", cursor)
		if err != nil {
			t.Fatal(err)
		}
		for _, ep := range p.Episodes {
			if seen[ep.Review.Route] {
				t.Fatal("duplicate", ep.Review.Route)
			}
			seen[ep.Review.Route] = true
		}
		if p.Next == "" {
			break
		}
		cursor = p.Next
	}
	if len(seen) != 56 || !seen["podcast:ep:"+f.episodeID] {
		t.Fatal(len(seen))
	}
	retry := takeIn("reviewer", takeFixtureAudio(10, 1), 10)
	retry.RespondsTo = &TakeRespondsTo{Route: "podcast:show:" + id}
	if _, err := s.PublishTake(ctx, retry); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetPodcastFeedsListed(ctx, []PodcastFeedListing{{FeedURL: f.feedURL, Title: f.show}}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.podcastShow(ctx, id, "", ""); err == nil {
		t.Fatal("delisted show still visible")
	}
	if _, err := s.PublishTake(ctx, retry); err != nil {
		t.Fatal(err)
	}
}

func TestPodcastShowAwkwardText(t *testing.T) {
	p := podcastShowPage{Review: TakeRespondsTo{Title: "<b>bad</b>"}}
	item := podcastShowItem{Title: "Title {{bad}}", Review: TakeRespondsTo{Route: "podcast:ep:x"}}
	item.cite(&PublishedPodcastResponse{Blocks: []PublishedPodcastBlock{{Text: "Here is the data: it rose"}}}, "x")
	p.Episodes = []podcastShowItem{item}
	if err := p.buildDocument("show"); err != nil || len(p.Sources) != 0 {
		t.Fatal(err, p.Sources)
	}
}

func TestShowVerbatimFallback(t *testing.T) {
	var item podcastShowItem
	item.cite(&PublishedPodcastResponse{CanonicalID: "doc", StartSec: 0, EndSec: 60, Blocks: []PublishedPodcastBlock{{Text: "data: invalid"}, {Text: "Outside the span.", EndSec: floatPtr(61)}, {Text: "An exact sentence."}}}, "ep")
	if item.Excerpt == nil || item.Excerpt.Quote != "An exact sentence." {
		t.Fatal(item)
	}
}
