package researchtools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCorpusdPublishedStoryDirectReadZeroCaptures(t *testing.T) {
	var hits []string
	var captureWrites int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		if r.URL.Path == "/internal/platform/captures" && r.Method == http.MethodPost {
			captureWrites++
			t.Errorf("unexpected web_capture write for own story: %s", r.URL.String())
			http.Error(w, "forbidden", http.StatusBadRequest)
			return
		}
		if r.URL.Path != "/internal/platform/published/story" {
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		from := r.URL.Query().Get("from_block")
		if from == "1" {
			_ = json.NewEncoder(w).Encode(PublishedStoryResult{
				SourceKind:           "publication_version",
				PublicationID:        "pub-0123456789abcdef0123456789abcdef",
				PublicationVersionID: "obj:choir.publication_version:owner:ver-1",
				ManifestHash:         "sha256:manifest-1",
				Revision:             2,
				RoutePath:            "/pub/texture/harbor-pub123",
				PermalinkPath:        "/pub/texture/harbor-pub123/v2",
				URL:                  "pub:/pub/texture/harbor-pub123/v2",
				Title:                "Harbor strike ends",
				BlockCount:           2,
				FromBlock:            1,
				Blocks:               []PublishedStoryBlock{{ID: "p2", Kind: "paragraph", Text: "Dockworkers voted to end the strike."}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(PublishedStoryResult{
			SourceKind:           "publication_version",
			PublicationID:        "pub-0123456789abcdef0123456789abcdef",
			PublicationVersionID: "obj:choir.publication_version:owner:ver-1",
			ManifestHash:         "sha256:manifest-1",
			Revision:             2,
			RoutePath:            "/pub/texture/harbor-pub123",
			PermalinkPath:        "/pub/texture/harbor-pub123/v2",
			URL:                  "pub:/pub/texture/harbor-pub123/v2",
			Title:                "Harbor strike ends",
			BlockCount:           2,
			FromBlock:            0,
			NextBlock:            1,
			Blocks:               []PublishedStoryBlock{{ID: "h1", Kind: "heading", Text: "Harbor strike ends"}},
		})
	}))
	defer srv.Close()

	sink := NewCorpusdCaptureSink(srv.URL)
	ctx := context.Background()

	// F10: CorpusdCaptureSink.ReadCapture routes own-story refs to /internal/platform/published/story.
	raw, err := sink.ReadCapture(ctx, "/pub/texture/harbor-pub123", 0, 0)
	if err != nil {
		t.Fatalf("ReadCapture(route): %v", err)
	}
	if !strings.Contains(string(raw), `"source_kind":"publication_version"`) {
		t.Fatalf("ReadCapture(route) body = %s", raw)
	}
	if _, err := sink.ReadCapture(ctx, "obj:choir.publication_version:owner:ver-1", 0, 0); err != nil {
		t.Fatalf("ReadCapture(version_id): %v", err)
	}

	// F11: TextureCaptures.CaptureBlocks paginates directly from PublishedStoryReader.
	tc := NewTextureCaptures(sink, "computer-paper")
	capDoc, err := tc.CaptureBlocks(ctx, "owner", "/pub/texture/harbor-pub123/v2")
	if err != nil {
		t.Fatalf("CaptureBlocks: %v", err)
	}
	if !capDoc.IsPublishedStory() || capDoc.Doc != "obj:choir.publication_version:owner:ver-1" || capDoc.Version != "sha256:manifest-1" {
		t.Fatalf("unexpected capDoc: %+v", capDoc)
	}
	if capDoc.Route != "/pub/texture/harbor-pub123" || capDoc.Permalink != "/pub/texture/harbor-pub123/v2" || capDoc.Revision != 2 {
		t.Fatalf("unexpected story fields: %+v", capDoc)
	}
	if len(capDoc.Blocks) != 2 || capDoc.Blocks[1].Text != "Dockworkers voted to end the strike." {
		t.Fatalf("expected 2 paginated blocks, got %+v", capDoc.Blocks)
	}

	// F12: Research readPage resolves own-story URL without external HTTP or capture write.
	extHTTP := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected external HTTP request in readPage: %s", r.URL.String())
		return nil, http.ErrAbortHandler
	})}
	readRes, err := readPage(ctx, Dependencies{Captures: sink, HTTP: extHTTP}, "owner", "computer-paper", "https://choir.news/api/platform/publications/export?route=/pub/texture/harbor-pub123&format=txt&raw=1")
	if err != nil {
		t.Fatalf("readPage: %v", err)
	}
	if readRes.SourceKind != "publication_version" || readRes.PublicationVersionID != "obj:choir.publication_version:owner:ver-1" || readRes.New {
		t.Fatalf("unexpected readRes: %+v", readRes)
	}
	if captureWrites != 0 {
		t.Fatalf("captureWrites = %d, want 0", captureWrites)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
