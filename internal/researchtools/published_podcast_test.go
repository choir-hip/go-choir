package researchtools

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturewrite"
)

// Failure list (written before code):
//  R1 CorpusdCaptureSink.ReadCapture routes podcast:clip:<id> and bounded podcast:ep:<id>#t=<ms>-<ms> to GET /internal/platform/published/podcast (never /internal/platform/captures).
//  R2 TextureCaptures.CaptureBlocks populates Doc, Version, URL, Title, Blocks, and all Podcast* fields; 404 or empty blocks map to texturewrite.ErrNotCaptured.
//  R3 readPage routes valid podcast handles to PublishedPodcastReader with zero external HTTP and zero WriteCaptures calls.
//  R4 Bare episode/transcript handles are rejected without calling corpusd or external HTTP.

func TestCorpusdPublishedPodcastReader(t *testing.T) {
	var hitPaths []string
	var hitQueries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitPaths = append(hitPaths, r.URL.Path)
		hitQueries = append(hitQueries, r.URL.RawQuery)
		switch {
		case r.URL.Path != "/internal/platform/published/podcast":
			http.Error(w, "wrong path: "+r.URL.Path, http.StatusBadRequest)
		case r.URL.Query().Get("clip_id") == "clip-missing":
			http.NotFound(w, r)
		case r.URL.Query().Get("clip_id") == "clip-1" || r.URL.Query().Get("clip_id") == "obj:choir.podcast_clip:cGxhdGZvcm0:abc123":
			_ = json.NewEncoder(w).Encode(PublishedPodcastResult{
				SourceKind:   "podcast_clip",
				CanonicalID:  "obj:choir.podcast_clip:podcast:clip-1",
				VersionHash:  "sha256:cliphash",
				ClipID:       "clip-1",
				EpisodeID:    "ep-1",
				Show:         "NPR News",
				EpisodeTitle: "Morning Brief",
				FeedURL:      "https://feeds.npr.org/500005/podcast.xml",
				AudioURL:     "https://audio.npr.org/ep-1.mp3",
				StartSec:     120,
				EndSec:       180,
				Quote:        "Harbor reopened.",
				URL:          "podcast:clip:clip-1",
				Blocks:       []PublishedPodcastBlock{{ID: "clip:0", Kind: "podcast_clip", Text: "Harbor reopened."}},
			})
		case r.URL.Query().Get("episode_id") == "ep-1":
			blocks := []PublishedPodcastBlock{{ID: "seg:3", Kind: "transcript_segment", Text: "East channel cleared."}}
			truncated := true
			if r.URL.Query().Get("max_chars") == "16384" {
				blocks = append(blocks, PublishedPodcastBlock{ID: "seg:4", Kind: "transcript_segment", Text: strings.Repeat("a", 8200) + " tail quote past 8000"})
				truncated = false
			}
			_ = json.NewEncoder(w).Encode(PublishedPodcastResult{
				SourceKind:   "podcast_transcript",
				CanonicalID:  "obj:choir.podcast_transcript:podcast:ep-1",
				VersionHash:  "sha256:trhash",
				EpisodeID:    "ep-1",
				Show:         "NPR News",
				EpisodeTitle: "Morning Brief",
				FeedURL:      "https://feeds.npr.org/500005/podcast.xml",
				AudioURL:     "https://audio.npr.org/ep-1.mp3",
				StartSec:     10,
				EndSec:       40,
				URL:          "podcast:ep:ep-1#t=10000-40000",
				Truncated:    truncated,
				Blocks:       blocks,
			})
		case r.URL.Query().Get("episode_id") == "ep-empty":
			_ = json.NewEncoder(w).Encode(PublishedPodcastResult{
				SourceKind:  "podcast_transcript",
				CanonicalID: "obj:choir.podcast_transcript:podcast:ep-empty",
				EpisodeID:   "ep-empty",
				URL:         "podcast:ep:ep-empty#t=10000-40000",
				Blocks:      []PublishedPodcastBlock{},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sink := NewCorpusdCaptureSink(srv.URL)
	ctx := context.Background()

	// R1: ReadCapture routes podcast clip directly to published/podcast.
	raw, err := sink.ReadCapture(ctx, "podcast:clip:clip-1", 0, 4096)
	if err != nil {
		t.Fatalf("ReadCapture clip: %v", err)
	}
	if !strings.Contains(string(raw), `"source_kind":"podcast_clip"`) {
		t.Fatalf("unexpected clip JSON: %s", raw)
	}
	if hitPaths[0] != "/internal/platform/published/podcast" || !strings.Contains(hitQueries[0], "clip_id=clip-1") || !strings.Contains(hitQueries[0], "max_chars=4096") {
		t.Fatalf("unexpected clip request: path=%s query=%s", hitPaths[0], hitQueries[0])
	}

	// R1b: canonical clip ID passes through whole (never strips hashed suffix).
	if _, err := sink.ReadCapture(ctx, "obj:choir.podcast_clip:cGxhdGZvcm0:abc123", 0, 0); err != nil {
		t.Fatalf("ReadCapture canonical clip: %v", err)
	}
	lastQuery := hitQueries[len(hitQueries)-1]
	if !strings.Contains(lastQuery, "clip_id=obj%3Achoir.podcast_clip%3AcGxhdGZvcm0%3Aabc123") {
		t.Fatalf("canonical clip ID stripped or mis-encoded: query=%s", lastQuery)
	}

	// R2: TextureCaptures populates Podcast* fields for clip and span; 404 maps to ErrNotCaptured.
	tc := NewTextureCaptures(sink, "comp-1")
	clipCap, err := tc.CaptureBlocks(ctx, "owner-1", "podcast:clip:clip-1")
	if err != nil {
		t.Fatalf("CaptureBlocks clip: %v", err)
	}
	if !clipCap.IsPublishedPodcast() || !clipCap.IsPublishedPodcastClip() || clipCap.PodcastFeedURL != "https://feeds.npr.org/500005/podcast.xml" || clipCap.Title != "NPR News — Morning Brief" || len(clipCap.Blocks) != 1 || clipCap.Blocks[0].ID != "clip:0" {
		t.Fatalf("clipCap = %+v", clipCap)
	}
	spanCap, err := tc.CaptureBlocks(ctx, "owner-1", "podcast:ep:ep-1#t=10000-40000")
	if err != nil {
		t.Fatalf("CaptureBlocks span: %v", err)
	}
	if !spanCap.IsPublishedPodcast() || spanCap.IsPublishedPodcastClip() || spanCap.PodcastStartSec != 10 || spanCap.PodcastEndSec != 40 || spanCap.Doc != "obj:choir.podcast_transcript:podcast:ep-1" {
		t.Fatalf("spanCap = %+v", spanCap)
	}
	if _, err := tc.CaptureBlocks(ctx, "owner-1", "podcast:clip:clip-missing"); !errors.Is(err, texturewrite.ErrNotCaptured) {
		t.Fatalf("missing clip err = %v, want ErrNotCaptured", err)
	}

	// R3: readPage routes valid podcast handle directly to corpusd with zero external HTTP,
	// requests max_chars=16384, and returns the bounded span URI (not unreadable transcript ID).
	readRes, err := readPage(ctx, Dependencies{Captures: sink}, "owner-1", "comp-1", "podcast:ep:ep-1#t=10000-40000")
	if err != nil {
		t.Fatalf("readPage span: %v", err)
	}
	if readRes.CaptureID != "podcast:ep:ep-1#t=10000-40000" || readRes.SourceKind != "podcast_transcript" || readRes.Extractor != "corpus" || readRes.New || readRes.Truncated || len(readRes.Blocks) != 2 || readRes.Blocks[1].ID != "seg:4" {
		t.Fatalf("readRes = %+v", readRes)
	}
	if !strings.Contains(hitQueries[len(hitQueries)-1], "max_chars=16384") {
		t.Fatalf("readPage did not request max_chars=16384: %s", hitQueries[len(hitQueries)-1])
	}
	// R3b: empty overlapping blocks fail cleanly in readPage.
	if _, err := readPage(ctx, Dependencies{Captures: sink}, "owner-1", "comp-1", "podcast:ep:ep-empty#t=10000-40000"); err == nil {
		t.Fatal("empty podcast span should return an error from readPage")
	}
	// R3c: nonzero fromBlock is explicitly rejected for podcast handles.
	if _, err := sink.ReadCapture(ctx, "podcast:ep:ep-1#t=10000-40000", 5, 4096); err == nil || !strings.Contains(err.Error(), "from_block") {
		t.Fatalf("nonzero fromBlock err = %v, want explicit refusal", err)
	}
	// R3d: CaptureBlocks requests max_chars=16384 so segments past 8,000 chars stay citable.
	if len(spanCap.Blocks) != 2 || !strings.Contains(spanCap.Blocks[1].Text, "tail quote past 8000") {
		t.Fatalf("CaptureBlocks span did not fetch past 8000 chars: len=%d", len(spanCap.Blocks))
	}

	// R4: bare episode/transcript handles are never routed as unbounded transcript reads.
	beforeHits := len(hitPaths)
	if _, err := readPage(ctx, Dependencies{Captures: sink}, "owner-1", "comp-1", "podcast:ep:ep-1"); err == nil {
		t.Fatal("bare podcast:ep:ep-1 should be rejected by readPage")
	}
	if len(hitPaths) != beforeHits {
		t.Fatalf("bare podcast:ep:ep-1 hit corpusd: %v", hitPaths[beforeHits:])
	}
}
