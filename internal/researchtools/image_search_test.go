package researchtools

// Failure list for the editorial image tools:
//  1. image_search drops the query, entities, limit, owner or computer, or
//     returns corpusd's JSON only for the happy path.
//  2. corpusd being down or refusing turns a research run into an error
//     instead of a JSON note with no candidates.
//  3. StoryImage posts anywhere but the publication image route or drops the
//     action/document fields Texture and corpusd agree on.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/toolregistry"
)

func imageTestContext() context.Context {
	return toolregistry.WithExecutionContext(context.Background(), toolregistry.ExecutionContext{
		RunID: "run-image", OwnerID: "owner-image", ComputerID: "computer-image",
	})
}

func TestImageSearchToolForwardsQueryAndScope(t *testing.T) { // 1
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/internal/platform/images/search" {
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"query": got["query"], "candidates": []any{}, "corpus_hits": 0, "commons_hits": 0, "rejected_rights": 0})
	}))
	t.Cleanup(srv.Close)
	deps := Dependencies{Captures: NewCorpusdCaptureSink(srv.URL)}
	raw, _ := json.Marshal(map[string]any{"query": "Harbor solar array", "entities": []string{"Harbor Authority", "Solar"}, "limit": 4})
	out, err := deps.HostEgress(imageTestContext(), "image_search", raw)
	if err != nil || !strings.Contains(string(out), "Harbor solar array") {
		t.Fatalf("image_search = %s, %v", out, err)
	}
	if got["owner_id"] != "owner-image" || got["computer_id"] != "computer-image" || got["query"] != "Harbor solar array" {
		t.Fatalf("forwarded body: %v", got)
	}
	if entities, _ := got["entities"].([]any); len(entities) != 2 || got["limit"] != float64(4) {
		t.Fatalf("forwarded entities/limit: %v", got)
	}
}

func TestImageSearchToolDegradesGracefullyWhenCorpusdFails(t *testing.T) { // 2
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	deps := Dependencies{Captures: NewCorpusdCaptureSink(srv.URL)}
	raw, _ := json.Marshal(map[string]any{"query": "Harbor solar array"})
	out, err := deps.HostEgress(imageTestContext(), "image_search", raw)
	if err != nil {
		t.Fatalf("a corpusd outage failed the tool: %v", err)
	}
	var body struct {
		Candidates []any  `json:"candidates"`
		Note       string `json:"note"`
	}
	if err := json.Unmarshal(out, &body); err != nil {
		t.Fatalf("degraded answer is not JSON: %s", out)
	}
	if len(body.Candidates) != 0 || body.Note == "" || !strings.Contains(body.Note, "unavailable") {
		t.Fatalf("degraded answer: %+v", body)
	}
	// No configured sink is also a note, never a failure.
	empty := Dependencies{}
	raw, _ = json.Marshal(map[string]any{"query": "Harbor solar array"})
	out, err = empty.HostEgress(imageTestContext(), "image_search", raw)
	if err != nil || !strings.Contains(string(out), "not configured") {
		t.Fatalf("unconfigured image_search = %s, %v", out, err)
	}
}

func TestStoryImageClientPostsSelectionAndRefusal(t *testing.T) { // 3
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/internal/platform/publications/image" {
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(map[string]any{"action": got["action"], "publication_version_id": "v1"})
	}))
	t.Cleanup(srv.Close)
	sink := NewCorpusdCaptureSink(srv.URL)
	out, err := sink.StoryImage(context.Background(), map[string]any{
		"owner_id": "o", "computer_id": "c", "doc_id": "doc", "action": "select",
		"candidate_id": "commons:File:Harbor.jpg", "alt_text": "Harbor solar array", "label": "File photo",
	})
	if err != nil || !strings.Contains(string(out), "select") || got["doc_id"] != "doc" || got["candidate_id"] != "commons:File:Harbor.jpg" {
		t.Fatalf("StoryImage = %s, %v, body %v", out, err, got)
	}
	got = nil
	if _, err := sink.StoryImage(context.Background(), map[string]any{
		"owner_id": "o", "computer_id": "c", "doc_id": "doc", "action": "refuse", "reason": "no honest photo fits",
	}); err != nil || got["action"] != "refuse" || got["reason"] != "no honest photo fits" {
		t.Fatalf("refusal = %v, body %v", err, got)
	}
	if _, err := NewCorpusdCaptureSink("").StoryImage(context.Background(), map[string]any{}); err == nil {
		t.Fatal("an unconfigured sink accepted StoryImage")
	}
}
