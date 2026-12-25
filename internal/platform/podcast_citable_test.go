package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/podcastfp"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
)

type podcastCitableFixture struct {
	lab               *relatedLab
	storyRoute        string
	feedURL           string
	episodeID         string
	audioURL          string
	show              string
	episodeTitle      string
	clip1ID           string
	clip1Canon        string
	clip1Hash         string
	clip1Quote        string
	clip2ID           string
	clip2Canon        string
	clip2Hash         string
	clip2Quote        string
	transcriptCanon   string
	transcriptHash    string
	segments          []PodcastSegment
	privateFeedURL    string
	privateEpisodeID  string
	privateTransCanon string
	privateTransHash  string
}

func newPodcastCitableFixture(t *testing.T) *podcastCitableFixture {
	t.Helper()
	l := newRelatedLab(t)
	ctx := context.Background()

	// Seed a front story so PutPodcastClips accepts clips linked to it.
	cap1 := l.capture("https://wire.example/port-deal", "", "Dockworkers ratified the port agreement on Tuesday.")
	front := l.publish("doc-port-front", 1, "Port agreement reached", cap1)

	feedURL := "https://podcasts.example/maritime/feed.xml"
	audioURL := "https://cdn.podcasts.example/maritime/ep-42.mp3"
	show := "The Maritime Briefing"
	episodeTitle := "Episode 42: Harbor Deal"
	if _, err := l.svc.SetPodcastFeedsListed(ctx, []PodcastFeedListing{{FeedURL: feedURL, Title: show}}, true); err != nil {
		t.Fatalf("SetPodcastFeedsListed: %v", err)
	}
	pubTime := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	if _, _, _, err := l.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{{
		FeedURL:         feedURL,
		GUID:            "ep-42-guid",
		Show:            show,
		Title:           episodeTitle,
		Published:       pubTime.Format(time.RFC3339),
		DurationSeconds: 1800,
		EnclosureURL:    audioURL,
	}}); err != nil {
		t.Fatalf("RecordPodcastEpisodes: %v", err)
	}
	epID := PodcastEpisodeID(feedURL, "ep-42-guid")
	segments := []PodcastSegment{
		{Start: 0, End: 10, Text: "Welcome to the morning maritime briefing."},
		{Start: 10, End: 25, Text: "Dockworkers ratified the port agreement on Tuesday morning."},
		{Start: 25, End: 40, Text: "Container terminals will reopen at midnight with new safety rules."},
		{Start: 40, End: 60, Text: "Shipping analysts expect backlog clearing over two weeks."},
		{Start: 60, End: 80, Text: "That wraps up today's maritime desk report."},
	}
	if _, _, err := l.svc.PutPodcastTranscript(ctx, PodcastTranscript{
		EpisodeID:    epID,
		Engine:       "whisper-test",
		AudioSeconds: 1800,
		FileSeconds:  1800,
		Segments:     segments,
	}); err != nil {
		t.Fatalf("PutPodcastTranscript: %v", err)
	}

	track := podcastfp.Frames(podcastfp.FixturePCM(45 * podcastfp.SampleRate))
	fp, err := podcastfp.Cut(track, 0, 10, 40, podcastfp.FileInfo{
		Bytes:             28800000,
		Seconds:           1800,
		BitrateKbps:       128,
		SeekableByBitrate: true,
	})
	if err != nil {
		t.Fatalf("podcastfp.Cut: %v", err)
	}
	quote1 := segments[1].Text
	quote2 := segments[3].Text
	if n, err := l.svc.PutPodcastClips(ctx, []PodcastClipIn{
		{
			StoryRoute:  front.RoutePath,
			EpisodeID:   epID,
			Start:       10,
			End:         40,
			Quote:       quote1,
			Support:     0.91,
			Fingerprint: fp,
		},
		{
			StoryRoute: front.RoutePath,
			EpisodeID:  epID,
			Start:      40,
			End:        60,
			Quote:      quote2,
			Support:    0.84,
		},
	}); err != nil || n != 2 {
		t.Fatalf("PutPodcastClips = %d, %v; want 2, nil", n, err)
	}

	clip1ID := podcastClipID(front.RoutePath, epID, 10)
	clip2ID := podcastClipID(front.RoutePath, epID, 40)
	clip1Canon, err := podcastCanonical(ogKindPodcastClip, clip1ID)
	if err != nil {
		t.Fatal(err)
	}
	clip2Canon, err := podcastCanonical(ogKindPodcastClip, clip2ID)
	if err != nil {
		t.Fatal(err)
	}
	transCanon, err := podcastCanonical(ogKindPodcastTranscript, epID)
	if err != nil {
		t.Fatal(err)
	}
	og := l.svc.ogStore()
	c1Obj, err := og.GetObject(ctx, clip1Canon)
	if err != nil {
		t.Fatal(err)
	}
	c2Obj, err := og.GetObject(ctx, clip2Canon)
	if err != nil {
		t.Fatal(err)
	}
	trObj, err := og.GetObject(ctx, transCanon)
	if err != nil {
		t.Fatal(err)
	}

	// Seed a non-featured account-subscribed feed (PC4 privacy check).
	privFeed := "https://private-feeds.example/member/rss.xml"
	if _, err := l.svc.ReportPodcastFeeds(ctx, "listener-1", PodcastFeedsRequest{
		Feeds: []PodcastFeedReport{{FeedURL: privFeed, Title: "Private Member Show"}},
	}); err != nil {
		t.Fatalf("ReportPodcastFeeds: %v", err)
	}
	if _, _, _, err := l.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{{
		FeedURL:         privFeed,
		GUID:            "priv-ep-1",
		Show:            "Private Member Show",
		Title:           "Confidential Briefing",
		Published:       pubTime.Format(time.RFC3339),
		DurationSeconds: 600,
		EnclosureURL:    "https://private-feeds.example/member/ep-1.mp3",
	}}); err != nil {
		t.Fatalf("RecordPodcastEpisodes(private): %v", err)
	}
	privEpID := PodcastEpisodeID(privFeed, "priv-ep-1")
	if _, _, err := l.svc.PutPodcastTranscript(ctx, PodcastTranscript{
		EpisodeID:    privEpID,
		Engine:       "whisper-test",
		AudioSeconds: 600,
		FileSeconds:  600,
		Segments: []PodcastSegment{
			{Start: 0, End: 20, Text: "Private subscriber only words."},
		},
	}); err != nil {
		t.Fatalf("PutPodcastTranscript(private): %v", err)
	}
	privTransCanon, err := podcastCanonical(ogKindPodcastTranscript, privEpID)
	if err != nil {
		t.Fatal(err)
	}
	privTransObj, err := og.GetObject(ctx, privTransCanon)
	if err != nil {
		t.Fatal(err)
	}

	return &podcastCitableFixture{
		lab:               l,
		storyRoute:        front.RoutePath,
		feedURL:           feedURL,
		episodeID:         epID,
		audioURL:          audioURL,
		show:              show,
		episodeTitle:      episodeTitle,
		clip1ID:           clip1ID,
		clip1Canon:        clip1Canon,
		clip1Hash:         c1Obj.ContentHash,
		clip1Quote:        quote1,
		clip2ID:           clip2ID,
		clip2Canon:        clip2Canon,
		clip2Hash:         c2Obj.ContentHash,
		clip2Quote:        quote2,
		transcriptCanon:   transCanon,
		transcriptHash:    trObj.ContentHash,
		segments:          segments,
		privateFeedURL:    privFeed,
		privateEpisodeID:  privEpID,
		privateTransCanon: privTransCanon,
		privateTransHash:  privTransObj.ContentHash,
	}
}

func f64p(v float64) *float64 { return &v }

func TestPodcastCitableReadClipAndBoundedTranscript(t *testing.T) {
	f := newPodcastCitableFixture(t)
	ctx := context.Background()

	// PC1: Clip read by bare clip_id and canonical ID.
	for _, selector := range []string{f.clip1ID, f.clip1Canon} {
		out, err := f.lab.svc.ReadPublishedPodcast(ctx, PublishedPodcastQuery{ClipID: selector})
		if err != nil {
			t.Fatalf("ReadPublishedPodcast(clip %q): %v", selector, err)
		}
		if out.SourceKind != "podcast_clip" || out.CanonicalID != f.clip1Canon || out.VersionHash != f.clip1Hash {
			t.Fatalf("unexpected clip identity: %+v", out)
		}
		if out.ClipID != f.clip1ID || out.EpisodeID != f.episodeID || out.AudioURL != f.audioURL || out.Show != f.show || out.EpisodeTitle != f.episodeTitle {
			t.Fatalf("unexpected clip metadata: %+v", out)
		}
		if out.StartSec != 10 || out.EndSec != 40 || out.Quote != f.clip1Quote || out.Fingerprint == nil {
			t.Fatalf("unexpected clip bounds/fp: %+v", out)
		}
		if len(out.Blocks) < 3 || out.Blocks[0].ID != "clip:0" || out.Blocks[1].ID != "seg:1" || out.Blocks[2].ID != "seg:2" {
			t.Fatalf("unexpected clip blocks (want clip:0, seg:1, seg:2 preserving original indices): %+v", out.Blocks)
		}
	}

	// PC2: Bounded transcript span read by bare episode_id and canonical transcript ID, preserving true indices.
	for _, selector := range []string{f.episodeID, f.transcriptCanon} {
		out, err := f.lab.svc.ReadPublishedPodcast(ctx, PublishedPodcastQuery{
			EpisodeID: selector,
			Start:     f64p(26),
			End:       f64p(55),
		})
		if err != nil {
			t.Fatalf("ReadPublishedPodcast(transcript %q): %v", selector, err)
		}
		if out.SourceKind != "podcast_transcript" || out.CanonicalID != f.transcriptCanon || out.VersionHash != f.transcriptHash {
			t.Fatalf("unexpected transcript identity: %+v", out)
		}
		if len(out.Blocks) != 2 || out.Blocks[0].ID != "seg:2" || out.Blocks[1].ID != "seg:3" {
			t.Fatalf("expected [seg:2, seg:3] preserving true segment indices, got %+v", out.Blocks)
		}
	}

	// PC2 truncation flag when max_chars caps output.
	trunc, err := f.lab.svc.ReadPublishedPodcast(ctx, PublishedPodcastQuery{
		EpisodeID: f.episodeID,
		Start:     f64p(10),
		End:       f64p(79),
		MaxChars:  len(f.segments[1].Text) + 5,
	})
	if err != nil {
		t.Fatalf("ReadPublishedPodcast(truncated): %v", err)
	}
	if !trunc.Truncated || len(trunc.Blocks) != 1 || trunc.Blocks[0].ID != "seg:1" {
		t.Fatalf("expected truncated single block seg:1, got %+v", trunc)
	}

	// PC3: Bounds enforcement & no full-transcript dump.
	badQueries := []PublishedPodcastQuery{
		{},
		{ClipID: f.clip1ID, EpisodeID: f.episodeID, Start: f64p(10), End: f64p(20)},
		{ClipID: f.clip1ID, Start: f64p(10)},
		{EpisodeID: f.episodeID},
		{EpisodeID: f.episodeID, Start: f64p(10)},
		{EpisodeID: f.episodeID, End: f64p(20)},
		{EpisodeID: f.episodeID, Start: f64p(10), End: f64p(14)},     // < 5s
		{EpisodeID: f.episodeID, Start: f64p(10), End: f64p(911)},    // > 900s
		{EpisodeID: f.episodeID, Start: f64p(0), End: f64p(4.9996)},  // < 5s exact
		{EpisodeID: f.episodeID, Start: f64p(0), End: f64p(900.0004)}, // > 900s exact
		{EpisodeID: f.episodeID, Start: f64p(1790), End: f64p(1820)}, // > duration + 5
		{EpisodeID: f.episodeID, Start: f64p(-1), End: f64p(10)},
		{EpisodeID: f.episodeID, Start: f64p(math.NaN()), End: f64p(10)},
		{EpisodeID: f.episodeID, Start: f64p(0), End: f64p(math.Inf(1))},
	}
	for i, q := range badQueries {
		if _, err := f.lab.svc.ReadPublishedPodcast(ctx, q); !errors.Is(err, ErrPodcastInvalid) {
			t.Fatalf("bad query %d (%+v): err = %v, want ErrPodcastInvalid", i, q, err)
		}
	}

	// F5: Exact rational duration bounds accept exact 5.000s and 900.000s spans
	// even when IEEE-754 float subtraction drifts below 5 or above 900.
	for _, span := range []struct{ start, end float64 }{
		{3.008, 8.008},
		{3.008, 903.008},
	} {
		out, err := f.lab.svc.ReadPublishedPodcast(ctx, PublishedPodcastQuery{
			EpisodeID: f.episodeID,
			Start:     f64p(span.start),
			End:       f64p(span.end),
		})
		if err != nil {
			t.Fatalf("F5 exact span %v..%v rejected: %v", span.start, span.end, err)
		}
		if out.SourceKind != "podcast_transcript" {
			t.Fatalf("F5 exact span %v..%v source_kind = %q", span.start, span.end, out.SourceKind)
		}
	}

	// PC3: max_chars > 16384 is capped to 16384. Seed a long transcript with 20x 1000-byte segments inside 600s.
	longEpGUID := "ep-long-cap"
	if _, _, _, err := f.lab.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{{
		FeedURL: f.feedURL, GUID: longEpGUID, Show: f.show, Title: "Long Episode",
		Published: time.Date(2026, 12, 24, 13, 0, 0, 0, time.UTC).Format(time.RFC3339),
		DurationSeconds: 1800, EnclosureURL: "https://cdn.podcasts.example/maritime/ep-long.mp3",
	}}); err != nil {
		t.Fatal(err)
	}
	longEpID := PodcastEpisodeID(f.feedURL, longEpGUID)
	longSegs := make([]PodcastSegment, 22)
	for i := range longSegs {
		longSegs[i] = PodcastSegment{Start: float64(i * 10), End: float64((i + 1) * 10), Text: strings.Repeat("a", 1000)}
	}
	if _, _, err := f.lab.svc.PutPodcastTranscript(ctx, PodcastTranscript{
		EpisodeID: longEpID, Engine: "whisper-test", AudioSeconds: 1800, FileSeconds: 1800, Segments: longSegs,
	}); err != nil {
		t.Fatal(err)
	}
	capped, err := f.lab.svc.ReadPublishedPodcast(ctx, PublishedPodcastQuery{
		EpisodeID: longEpID, Start: f64p(0), End: f64p(220), MaxChars: 1000000,
	})
	if err != nil {
		t.Fatalf("ReadPublishedPodcast(long): %v", err)
	}
	totalBytes := 0
	for _, b := range capped.Blocks {
		totalBytes += len(b.Text)
	}
	if !capped.Truncated || totalBytes > podcastCitableCapMaxChars {
		t.Fatalf("expected truncated <= %d bytes, got truncated=%v bytes=%d", podcastCitableCapMaxChars, capped.Truncated, totalBytes)
	}
}

func TestPodcastCitableFeaturedFeedPrivacyAndHTTPAdmission(t *testing.T) {
	f := newPodcastCitableFixture(t)
	ctx := context.Background()

	// PC4: Private account-subscribed feed cannot be read via ReadPublishedPodcast or resolveAnchors.
	if _, err := f.lab.svc.ReadPublishedPodcast(ctx, PublishedPodcastQuery{
		EpisodeID: f.privateEpisodeID, Start: f64p(0), End: f64p(20),
	}); !errors.Is(err, errPodcastNotReadable) {
		t.Fatalf("private subscribed feed read err = %v, want errPodcastNotReadable", err)
	}
	if _, _, err := f.lab.svc.resolveAnchors(ctx, []PublicationAnchor{{
		AnchorID: "priv-a1",
		Relation: anchorRelationCites,
		Ref:      types.Ref{Doc: f.privateTransCanon, Version: f.privateTransHash, CID: "seg:0", Hash: blockTextHash("Private subscriber only words.")},
	}}); err == nil {
		t.Fatal("expected resolveAnchors to refuse citing private subscribed feed transcript")
	}

	// PC5: HTTP handler admission and error mapping.
	h := NewHandler(f.lab.svc)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		req := httptest.NewRequest(method, PublishedPodcastPath+"?clip_id="+f.clip1ID, nil)
		req.Header.Set("X-Internal-Caller", "true")
		rec := httptest.NewRecorder()
		h.HandleInternalPublishedPodcast(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s status = %d, want 405", method, rec.Code)
		}
	}
	unauth := httptest.NewRequest(http.MethodGet, PublishedPodcastPath+"?clip_id="+f.clip1ID, nil)
	rec := httptest.NewRecorder()
	h.HandleInternalPublishedPodcast(rec, unauth)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unauthenticated status = %d, want 403", rec.Code)
	}
	missing := httptest.NewRequest(http.MethodGet, PublishedPodcastPath, nil)
	missing.Header.Set("X-Internal-Caller", "true")
	rec = httptest.NewRecorder()
	h.HandleInternalPublishedPodcast(rec, missing)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing selector status = %d, want 400", rec.Code)
	}
	priv := httptest.NewRequest(http.MethodGet, PublishedPodcastPath+"?episode_id="+f.privateEpisodeID+"&start=0&end=20", nil)
	priv.Header.Set("X-Internal-Caller", "true")
	rec = httptest.NewRecorder()
	h.HandleInternalPublishedPodcast(rec, priv)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("private feed HTTP status = %d, want 404", rec.Code)
	}
	okReq := httptest.NewRequest(http.MethodGet, PublishedPodcastPath+"?clip_id="+f.clip1ID, nil)
	okReq.Header.Set("X-Internal-Caller", "true")
	rec = httptest.NewRecorder()
	h.HandleInternalPublishedPodcast(rec, okReq)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"source_kind":"podcast_clip"`) {
		t.Fatalf("valid HTTP clip read = %d %s", rec.Code, rec.Body)
	}

	// Tombstoned clip row (SQL tombstone = TRUE) returns 404.
	if _, err := f.lab.store.corpus().Exec(`UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, f.clip2Canon); err != nil {
		t.Fatal(err)
	}
	if _, err := f.lab.svc.ReadPublishedPodcast(ctx, PublishedPodcastQuery{ClipID: f.clip2ID}); !errors.Is(err, errPodcastNotReadable) {
		t.Fatalf("SQL-tombstoned clip err = %v, want errPodcastNotReadable", err)
	}
	// Hard-deleted clip also returns 404.
	if err := f.lab.svc.ogStore().DeleteObject(ctx, f.clip2Canon); err != nil {
		t.Fatal(err)
	}
	if _, err := f.lab.svc.ReadPublishedPodcast(ctx, PublishedPodcastQuery{ClipID: f.clip2ID}); !errors.Is(err, errPodcastNotReadable) {
		t.Fatalf("deleted clip err = %v, want errPodcastNotReadable", err)
	}

	// B3: Tombstoned transcript row is never served or pinned via its active clip.
	if _, err := f.lab.store.corpus().Exec(`UPDATE og_objects SET tombstone = TRUE WHERE canonical_id = ?`, f.transcriptCanon); err != nil {
		t.Fatal(err)
	}
	clipOnly, err := f.lab.svc.ReadPublishedPodcast(ctx, PublishedPodcastQuery{ClipID: f.clip1ID})
	if err != nil {
		t.Fatalf("active clip with tombstoned transcript err = %v", err)
	}
	if len(clipOnly.Blocks) != 1 || clipOnly.Blocks[0].ID != "clip:0" {
		t.Fatalf("expected only clip:0 when transcript tombstoned, got %+v", clipOnly.Blocks)
	}
	if _, _, err := f.lab.svc.resolveAnchors(ctx, []PublicationAnchor{{
		AnchorID: "tomb-seg",
		Relation: anchorRelationCites,
		Ref:      types.Ref{Doc: f.clip1Canon, Version: f.clip1Hash, CID: "seg:1", Hash: blockTextHash(f.segments[1].Text)},
	}}); err == nil {
		t.Fatal("expected resolveAnchors to refuse pinning tombstoned transcript segment through clip")
	}

	// NB: MaxChars=1 on clip sets Truncated=false when no transcript segment overlaps,
	// and Truncated=true when an overlapping segment exists.
	if clipOnly.Truncated {
		t.Fatalf("expected Truncated=false with no active transcript segments, got %+v", clipOnly)
	}
	if _, err := f.lab.store.corpus().Exec(`UPDATE og_objects SET tombstone = FALSE WHERE canonical_id = ?`, f.transcriptCanon); err != nil {
		t.Fatal(err)
	}
	clipTrunc, err := f.lab.svc.ReadPublishedPodcast(ctx, PublishedPodcastQuery{ClipID: f.clip1ID, MaxChars: 1})
	if err != nil {
		t.Fatalf("clip MaxChars=1 err = %v", err)
	}
	if !clipTrunc.Truncated || len(clipTrunc.Blocks) != 1 {
		t.Fatalf("expected clip MaxChars=1 with overlapping segments to return Truncated=true and clip:0 only, got %+v", clipTrunc)
	}
	// Confirm non-overlapping query window with MaxChars=1 reports Truncated=false.
	noSegs, err := f.lab.svc.ReadPublishedPodcast(ctx, PublishedPodcastQuery{EpisodeID: f.episodeID, Start: f64p(500), End: f64p(520), MaxChars: 1})
	if err != nil {
		t.Fatal(err)
	}
	if noSegs.Truncated || len(noSegs.Blocks) != 0 {
		t.Fatalf("expected Truncated=false and 0 blocks for empty window with MaxChars=1, got %+v", noSegs)
	}
}

func TestPodcastCitablePublishClipTranscriptAndTamperGuards(t *testing.T) {
	f := newPodcastCitableFixture(t)
	ctx := context.Background()

	// PC6 + PC7 + PC10: Publish a story citing clip1, clip2 (same episode!), and transcript segments seg:1+seg:2.
	entities := []any{
		map[string]any{
			"source_entity_id": "src_clip_1",
			"target":           map[string]any{"kind": "audio", "uri": "podcast:clip:" + f.clip1ID, "id": f.clip1Canon},
			"selectors":        []any{map[string]any{"kind": "timestamp_range", "start_ms": 10000, "end_ms": 40000}},
			"display":          map[string]any{"mode": "numbered_ref", "title": "Maritime clip 1"},
			"evidence":         map[string]any{"state": "available", "open_surface": "audio"},
			"provenance":       map[string]any{"created_by": "texture_write"},
		},
		map[string]any{
			"source_entity_id": "src_clip_2",
			"target":           map[string]any{"kind": "audio", "uri": "podcast:clip:" + f.clip2ID, "id": f.clip2Canon},
			"selectors":        []any{map[string]any{"kind": "timestamp_range", "start_ms": 40000, "end_ms": 60000}},
			"display":          map[string]any{"mode": "numbered_ref", "title": "Maritime clip 2"},
			"evidence":         map[string]any{"state": "available", "open_surface": "audio"},
			"provenance":       map[string]any{"created_by": "texture_write"},
		},
		map[string]any{
			"source_entity_id": "src_tr_span",
			"target":           map[string]any{"kind": "transcript", "uri": "podcast:ep:" + f.episodeID, "id": f.transcriptCanon},
			"selectors":        []any{map[string]any{"kind": "transcript_segment", "start_ms": 10000, "end_ms": 40000}},
			"display":          map[string]any{"mode": "numbered_ref", "title": "Maritime transcript span"},
			"evidence":         map[string]any{"state": "available", "open_surface": "transcript"},
			"provenance":       map[string]any{"created_by": "texture_write"},
		},
	}
	rawEntities, err := json.Marshal(entities)
	if err != nil {
		t.Fatal(err)
	}
	refNode := func(anchorID, entityID string, ref types.Ref) map[string]any {
		return map[string]any{
			"type": "source_ref",
			"attrs": map[string]any{
				"id":               anchorID,
				"source_entity_id": entityID,
				"display_mode":     "numbered_ref",
				"ref":              ref,
			},
		}
	}
	bodyDoc := testTextureBodyDoc(t, "doc-podcast-story",
		testTextureHeading("h1", 1, testTextureText("Maritime briefing confirms port reopening")),
		testTextureParagraph("p1",
			testTextureText("Clip one "),
			refNode("a-c1", "src_clip_1", types.Ref{Doc: f.clip1Canon, Version: f.clip1Hash, CID: "clip:0", Hash: blockTextHash(f.clip1Quote), Quote: f.clip1Quote}),
			testTextureText(" clip two "),
			refNode("a-c2", "src_clip_2", types.Ref{Doc: f.clip2Canon, Version: f.clip2Hash, CID: "clip:0", Hash: blockTextHash(f.clip2Quote), Quote: f.clip2Quote}),
			testTextureText(" transcript "),
			refNode("a-t1", "src_tr_span", types.Ref{Doc: f.transcriptCanon, Version: f.transcriptHash, CID: "seg:1", Hash: blockTextHash(f.segments[1].Text), Quote: f.segments[1].Text}),
			testTextureText(" and "),
			refNode("a-t2", "src_tr_span", types.Ref{Doc: f.transcriptCanon, Version: f.transcriptHash, CID: "seg:2", Hash: blockTextHash(f.segments[2].Text), Quote: f.segments[2].Text}),
			testTextureText("."),
		),
	)
	beforeCaps, err := f.lab.svc.ogStore().ListObjects(ctx, objectgraph.ListFilter{Kind: objectgraph.WebCaptureObjectKind, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	pub, err := f.lab.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID:          labOwner,
		SourceDocID:      "doc-podcast-story",
		SourceRevisionID: "doc-podcast-story-rev-1",
		RevisionNumber:   1,
		Title:            "Maritime briefing confirms port reopening",
		Content:          "",
		BodyDoc:          bodyDoc,
		SourceEntities:   rawEntities,
		RequestedBy:      labOwner,
		PublishMode:      PublishModeAuto,
	})
	if err != nil {
		t.Fatalf("PublishTexture(podcast sources): %v", err)
	}
	afterCaps, err := f.lab.svc.ogStore().ListObjects(ctx, objectgraph.ListFilter{Kind: objectgraph.WebCaptureObjectKind, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(afterCaps) != len(beforeCaps) {
		t.Fatalf("web_capture count grew from %d to %d", len(beforeCaps), len(afterCaps))
	}
	verID := f.lab.versionCanonicalID(labOwner, pub)
	if caps := f.lab.citesCapture(verID); len(caps) != 0 {
		t.Fatalf("cites_capture = %v, want empty", caps)
	}
	if rel := f.lab.reliesOn(f.lab.pubID("doc-podcast-story")); len(rel) != 0 {
		t.Fatalf("relies_on = %+v, want empty", rel)
	}

	bundle, err := f.lab.svc.GetPublicationBundleByRoute(ctx, pub.RoutePath)
	if err != nil {
		t.Fatalf("GetPublicationBundleByRoute: %v", err)
	}
	if len(bundle.References) != 3 {
		t.Fatalf("references len = %d, want 3: %+v", len(bundle.References), bundle.References)
	}
	r0, r1, r2 := bundle.References[0], bundle.References[1], bundle.References[2]
	wantTitle := f.show + " — " + f.episodeTitle
	if r0.TargetKind != "podcast_clip" || r0.ClipID != f.clip1ID || r0.EpisodeID != f.episodeID || r0.AudioURL != f.audioURL || r0.URL != f.audioURL || r0.Title != wantTitle || r0.StartSec == nil || *r0.StartSec != 10 || r0.EndSec == nil || *r0.EndSec != 40 || r0.Fingerprint == nil {
		t.Fatalf("unexpected clip1 ref: %+v", r0)
	}
	if r1.TargetKind != "podcast_clip" || r1.ClipID != f.clip2ID || r1.StartSec == nil || *r1.StartSec != 40 || r1.EndSec == nil || *r1.EndSec != 60 {
		t.Fatalf("unexpected clip2 ref: %+v", r1)
	}
	if r2.TargetKind != "podcast_transcript" || r2.EpisodeID != f.episodeID || r2.AudioURL != f.audioURL || r2.StartSec == nil || *r2.StartSec != 10 || r2.EndSec == nil || *r2.EndSec != 40 || r2.Title != wantTitle {
		t.Fatalf("unexpected transcript span ref: %+v", r2)
	}
	if len(bundle.Payload.ResolvedBlocks) != 4 || bundle.Payload.ResolvedBlocks[0].Doc != f.clip1Canon || bundle.Payload.ResolvedBlocks[0].CID != "clip:0" {
		t.Fatalf("unexpected resolved blocks: %+v", bundle.Payload.ResolvedBlocks)
	}

	// PC8: Tamper and transcript-dump defenses in resolveAnchors.
	badVer := types.Ref{Doc: f.clip1Canon, Version: "sha256:tampered", CID: "clip:0", Hash: blockTextHash(f.clip1Quote)}
	if _, _, err := f.lab.svc.resolveAnchors(ctx, []PublicationAnchor{{AnchorID: "b1", Relation: anchorRelationCites, Ref: badVer}}); err == nil {
		t.Fatal("expected resolveAnchors to refuse tampered clip version hash")
	}
	badHash := types.Ref{Doc: f.clip1Canon, Version: f.clip1Hash, CID: "clip:0", Hash: texturewrite.TextHash("forged")}
	if _, _, err := f.lab.svc.resolveAnchors(ctx, []PublicationAnchor{{AnchorID: "b2", Relation: anchorRelationCites, Ref: badHash}}); err == nil {
		t.Fatal("expected resolveAnchors to refuse tampered clip block hash")
	}
	missingSeg := types.Ref{Doc: f.transcriptCanon, Version: f.transcriptHash, CID: "seg:99999", Hash: blockTextHash("x")}
	if _, _, err := f.lab.svc.resolveAnchors(ctx, []PublicationAnchor{{AnchorID: "b3", Relation: anchorRelationCites, Ref: missingSeg}}); err == nil {
		t.Fatal("expected resolveAnchors to refuse missing segment cid")
	}
	wholeTranscript := types.Ref{Doc: f.transcriptCanon, Version: f.transcriptHash, CID: ""}
	if _, _, err := f.lab.svc.resolveAnchors(ctx, []PublicationAnchor{{AnchorID: "b4", Relation: anchorRelationEmbeds, Ref: wholeTranscript}}); err == nil {
		t.Fatal("expected resolveAnchors to refuse empty-CID embed of podcast_transcript")
	}

	// PC8: Exceeding 16384 total bytes from one podcast_transcript in one publication is refused.
	bigGUID := "ep-big-transcript"
	if _, _, _, err := f.lab.svc.RecordPodcastEpisodes(ctx, []PodcastEpisodeIn{{
		FeedURL: f.feedURL, GUID: bigGUID, Show: f.show, Title: "Big Transcript",
		Published: time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC).Format(time.RFC3339),
		DurationSeconds: 1800, EnclosureURL: "https://cdn.podcasts.example/maritime/ep-big.mp3",
	}}); err != nil {
		t.Fatal(err)
	}
	bigEpID := PodcastEpisodeID(f.feedURL, bigGUID)
	bigSegs := make([]PodcastSegment, 12)
	for i := range bigSegs {
		bigSegs[i] = PodcastSegment{Start: float64(i * 10), End: float64((i + 1) * 10), Text: strings.Repeat("b", 1800)}
	}
	if _, _, err := f.lab.svc.PutPodcastTranscript(ctx, PodcastTranscript{
		EpisodeID: bigEpID, Engine: "whisper-test", AudioSeconds: 1800, FileSeconds: 1800, Segments: bigSegs,
	}); err != nil {
		t.Fatal(err)
	}
	bigCanon, err := podcastCanonical(ogKindPodcastTranscript, bigEpID)
	if err != nil {
		t.Fatal(err)
	}
	bigObj, err := f.lab.svc.ogStore().GetObject(ctx, bigCanon)
	if err != nil {
		t.Fatal(err)
	}
	var many []PublicationAnchor
	for i := 0; i < 10; i++ {
		many = append(many, PublicationAnchor{
			AnchorID: fmt.Sprintf("big-%d", i),
			Relation: anchorRelationCites,
			Ref:      types.Ref{Doc: bigCanon, Version: bigObj.ContentHash, CID: fmt.Sprintf("seg:%d", i), Hash: blockTextHash(bigSegs[i].Text)},
		})
	}
	if _, _, err := f.lab.svc.resolveAnchors(ctx, many); err == nil {
		t.Fatal("expected resolveAnchors to refuse pinning > 16384 bytes from one podcast_transcript")
	}

	// B1: Whitespace-padded Ref.Doc is refused (cannot open a fresh byte budget).
	for _, padded := range []string{" " + bigCanon, bigCanon + " ", " " + f.clip1Canon} {
		if _, _, err := f.lab.svc.resolveAnchors(ctx, []PublicationAnchor{{
			AnchorID: "ws",
			Relation: anchorRelationCites,
			Ref:      types.Ref{Doc: padded, Version: bigObj.ContentHash, CID: "seg:0", Hash: blockTextHash(bigSegs[0].Text)},
		}}); err == nil {
			t.Fatalf("expected resolveAnchors to refuse whitespace-padded Ref.Doc %q", padded)
		}
	}
	var wsMany []PublicationAnchor
	for i := 0; i < 10; i++ {
		wsMany = append(wsMany, PublicationAnchor{
			AnchorID: fmt.Sprintf("ws-%d", i),
			Relation: anchorRelationCites,
			Ref:      types.Ref{Doc: strings.Repeat(" ", i) + bigCanon, Version: bigObj.ContentHash, CID: "seg:0", Hash: blockTextHash(bigSegs[0].Text)},
		})
	}
	if _, _, err := f.lab.svc.resolveAnchors(ctx, wsMany); err == nil {
		t.Fatal("expected resolveAnchors to refuse whitespace-variant cap bypass")
	}

	// B2: Cross-clip transcript segment byte cap is enforced per episode across clips and direct transcript refs.
	bigCap := f.lab.capture("https://wire.example/big-ep", "", "Long transcript story coverage.")
	bigFront := f.lab.publish("doc-big-front", 1, "Big episode front story", bigCap)
	if n, err := f.lab.svc.PutPodcastClips(ctx, []PodcastClipIn{
		{StoryRoute: bigFront.RoutePath, EpisodeID: bigEpID, Start: 0, End: 40, Quote: "bbbbbbbbbb", Support: 0.9},
		{StoryRoute: bigFront.RoutePath, EpisodeID: bigEpID, Start: 40, End: 80, Quote: "bbbbbbbbbb", Support: 0.8},
		{StoryRoute: bigFront.RoutePath, EpisodeID: bigEpID, Start: 80, End: 120, Quote: "bbbbbbbbbb", Support: 0.7},
	}); err != nil || n != 3 {
		t.Fatalf("PutPodcastClips(big) = %d, %v; want 3, nil", n, err)
	}
	bigClipID := func(start float64) (string, string) {
		id := podcastClipID(bigFront.RoutePath, bigEpID, start)
		canon, cerr := podcastCanonical(ogKindPodcastClip, id)
		if cerr != nil {
			t.Fatal(cerr)
		}
		obj, gerr := f.lab.svc.ogStore().GetObject(ctx, canon)
		if gerr != nil {
			t.Fatal(gerr)
		}
		return canon, obj.ContentHash
	}
	bcA, bhA := bigClipID(0)
	bcB, bhB := bigClipID(40)
	bcC, bhC := bigClipID(80)
	// Three clips spanning 12 x 1800 = 21600 bytes (>16384) must be refused.
	if _, _, err := f.lab.svc.resolveAnchors(ctx, []PublicationAnchor{
		{AnchorID: "bc-a", Relation: anchorRelationEmbeds, Ref: types.Ref{Doc: bcA, Version: bhA}},
		{AnchorID: "bc-b", Relation: anchorRelationEmbeds, Ref: types.Ref{Doc: bcB, Version: bhB}},
		{AnchorID: "bc-c", Relation: anchorRelationEmbeds, Ref: types.Ref{Doc: bcC, Version: bhC}},
	}); err == nil {
		t.Fatal("expected resolveAnchors to refuse 3 clips totaling >16384 transcript segment bytes")
	}
	// One clip (7200 bytes) + 6 distinct direct transcript segments (10800 bytes) = 18000 bytes (>16384) must be refused.
	mixed := []PublicationAnchor{{AnchorID: "mix-clip", Relation: anchorRelationEmbeds, Ref: types.Ref{Doc: bcA, Version: bhA}}}
	for i := 4; i < 10; i++ {
		mixed = append(mixed, PublicationAnchor{
			AnchorID: fmt.Sprintf("mix-%d", i),
			Relation: anchorRelationCites,
			Ref:      types.Ref{Doc: bigCanon, Version: bigObj.ContentHash, CID: fmt.Sprintf("seg:%d", i), Hash: blockTextHash(bigSegs[i].Text)},
		})
	}
	if _, _, err := f.lab.svc.resolveAnchors(ctx, mixed); err == nil {
		t.Fatal("expected resolveAnchors to refuse clip + direct transcript totaling >16384 bytes")
	}
	// One clip (seg:0..3) + same segments cited directly deduplicate to 7200 bytes (<=16384) and succeed.
	deduped := []PublicationAnchor{{AnchorID: "dedup-clip", Relation: anchorRelationEmbeds, Ref: types.Ref{Doc: bcA, Version: bhA}}}
	for i := 0; i < 4; i++ {
		deduped = append(deduped, PublicationAnchor{
			AnchorID: fmt.Sprintf("dedup-%d", i),
			Relation: anchorRelationCites,
			Ref:      types.Ref{Doc: bigCanon, Version: bigObj.ContentHash, CID: fmt.Sprintf("seg:%d", i), Hash: blockTextHash(bigSegs[i].Text)},
		})
	}
	if _, _, err := f.lab.svc.resolveAnchors(ctx, deduped); err != nil {
		t.Fatalf("expected deduplicated clip + same transcript segments to pass cap, got %v", err)
	}
}

func TestPodcastCitableForgedMetadataAndUnfeaturedDegrade(t *testing.T) {
	f := newPodcastCitableFixture(t)
	ctx := context.Background()

	// PC9a: External web_url carrying REAL active featured clip/transcript IDs in target.id and target.metadata
	// without a verified tr.Ref.Doc anchor MUST stay external.
	forged, err := json.Marshal(map[string]any{
		"source_entity_id": "src_forged_pod",
		"target": map[string]any{
			"kind": "web_url",
			"uri":  "https://evil.example/post",
			"id":   f.clip1Canon,
			"metadata": map[string]any{
				"podcast_clip_id":       f.clip1ID,
				"podcast_transcript_id": f.transcriptCanon,
				"audio_url":             f.audioURL,
				"start_sec":             10,
				"end_sec":               40,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	refs, _ := f.lab.svc.enrichPublicationCitations(ctx, f.lab.svc.ogStore(), labOwner, nil, nil, []PublicationSourceEntity{{
		SourceEntityID: "src_forged_pod",
		Entity:         forged,
	}}, nil)
	if len(refs) != 1 || refs[0].TargetKind != "external" || refs[0].AudioURL != "" || refs[0].ClipID != "" || refs[0].StartSec != nil || refs[0].EndSec != nil {
		t.Fatalf("forged podcast metadata promoted external web_url: %+v", refs)
	}

	// PC9b: Valid clip anchor whose feed is later un-featured degrades to external with no audio/show/podcast: leak.
	if _, err := f.lab.svc.SetPodcastFeedsListed(ctx, []PodcastFeedListing{{FeedURL: f.feedURL, Title: f.show}}, false); err != nil {
		t.Fatal(err)
	}
	ent, err := json.Marshal(map[string]any{
		"source_entity_id": "src_unfeatured",
		"target":           map[string]any{"kind": "audio", "uri": "podcast:clip:" + f.clip1ID, "id": f.clip1Canon},
		"display":          map[string]any{"title": "Unfeatured clip"},
	})
	if err != nil {
		t.Fatal(err)
	}
	degraded, _ := f.lab.svc.enrichPublicationCitations(ctx, f.lab.svc.ogStore(), labOwner, nil, nil, []PublicationSourceEntity{{
		SourceEntityID: "src_unfeatured",
		Entity:         ent,
	}}, []PublicationTransclusion{{
		SourceEntityID: "src_unfeatured",
		Ref:            &types.Ref{Doc: f.clip1Canon, CID: "clip:0"},
	}})
	if len(degraded) != 1 || degraded[0].TargetKind != "external" || degraded[0].AudioURL != "" || degraded[0].Show != "" || degraded[0].URL != "" || degraded[0].ClipID != "" {
		t.Fatalf("un-featured podcast clip leaked metadata or podcast: URI: %+v", degraded)
	}

	// B4: Untrusted target.uri with podcast: scheme (mixed case) and NO transclusion never leaks URL or own-host Host.
	for _, rawURI := range []string{"podcast:clip:" + f.clip1ID, "PODCAST:ep:" + f.episodeID} {
		untrusted, merr := json.Marshal(map[string]any{
			"source_entity_id": "src_raw_pod_uri",
			"target":           map[string]any{"kind": "web_url", "uri": rawURI},
		})
		if merr != nil {
			t.Fatal(merr)
		}
		got, _ := f.lab.svc.enrichPublicationCitations(ctx, f.lab.svc.ogStore(), labOwner, nil, nil, []PublicationSourceEntity{{
			SourceEntityID: "src_raw_pod_uri",
			Entity:         untrusted,
		}}, nil)
		if len(got) != 1 || got[0].TargetKind != "external" || got[0].URL != "" || got[0].Host != "" {
			t.Fatalf("untrusted podcast pseudo-URI %q leaked URL/host: %+v", rawURI, got)
		}
	}

	// NB: Re-feature feed and verify drifted ResolvedBlock.Version omits timestamps/fingerprint.
	if _, err := f.lab.svc.SetPodcastFeedsListed(ctx, []PodcastFeedListing{{FeedURL: f.feedURL, Title: f.show}}, true); err != nil {
		t.Fatal(err)
	}
	drifted, _ := f.lab.svc.enrichPublicationCitations(ctx, f.lab.svc.ogStore(), labOwner, nil, []ResolvedBlock{{
		Doc: f.clip1Canon, Version: "sha256:older-version", CID: "clip:0", Text: f.clip1Quote,
	}}, []PublicationSourceEntity{{
		SourceEntityID: "src_drifted",
		Entity:         ent,
	}}, []PublicationTransclusion{{
		SourceEntityID: "src_drifted",
		Ref:            &types.Ref{Doc: f.clip1Canon, CID: "clip:0"},
	}})
	if len(drifted) != 1 || drifted[0].TargetKind != "podcast_clip" || drifted[0].StartSec != nil || drifted[0].EndSec != nil || drifted[0].Fingerprint != nil {
		t.Fatalf("drifted clip version leaked current timestamps/fingerprint: %+v", drifted)
	}
}
