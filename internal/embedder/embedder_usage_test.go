package embedder

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Failure list (E1):
//   - EmbedWithUsage makes more than one HTTP call, or loses vector ordering.
//   - Server-reported usage.prompt_tokens / total_tokens / model are dropped.
//   - Missing usage is fabricated as Reported=true instead of Reported=false.
//   - Malformed negative token counts are accepted as Reported=true.
//   - Failed / refused calls fabricate Reported=true.

func TestClientEmbedWithUsageReportsServerTokensInSingleCall(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var req embeddingsRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode req: %v", err)
		}
		type d struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		data := make([]d, len(req.Input))
		for i := range req.Input {
			e := make([]float32, 768)
			e[i] = 2
			data[i] = d{Index: i, Embedding: e}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "embeddinggemma-2-Q8_0.gguf",
			"data":  data,
			"usage": map[string]any{
				"prompt_tokens": 412,
				"total_tokens":  412,
			},
		})
	}))
	defer srv.Close()

	c := NewClient(srv.URL)
	var ue UsageEmbedder = c
	vecs, usage, err := ue.EmbedWithUsage(context.Background(), []string{"first", "second"})
	if err != nil {
		t.Fatalf("EmbedWithUsage: %v", err)
	}
	if calls != 1 {
		t.Fatalf("http calls = %d, want 1 (no duplicate model calls)", calls)
	}
	if len(vecs) != 2 {
		t.Fatalf("vectors = %d, want 2", len(vecs))
	}
	if !usage.Reported {
		t.Fatalf("usage.Reported = false, want true")
	}
	if usage.PromptTokens != 412 || usage.TotalTokens != 412 {
		t.Fatalf("usage tokens = (%d, %d), want (412, 412)", usage.PromptTokens, usage.TotalTokens)
	}
	if usage.ServedModel != "embeddinggemma-2-Q8_0.gguf" {
		t.Fatalf("served model = %q, want embeddinggemma-2-Q8_0.gguf", usage.ServedModel)
	}
}

func TestClientEmbedWithUsageMarksMissingAndMalformedUsageUnreported(t *testing.T) {
	cases := []struct {
		name string
		body map[string]any
	}{
		{
			name: "omitted usage",
			body: map[string]any{
				"data": []map[string]any{{"index": 0, "embedding": full(768, func(i int) float32 { return 1 })}},
			},
		},
		{
			name: "negative prompt tokens",
			body: map[string]any{
				"data":  []map[string]any{{"index": 0, "embedding": full(768, func(i int) float32 { return 1 })}},
				"usage": map[string]any{"prompt_tokens": -5, "total_tokens": 10},
			},
		},
		{
			name: "empty usage object",
			body: map[string]any{
				"data":  []map[string]any{{"index": 0, "embedding": full(768, func(i int) float32 { return 1 })}},
				"usage": map[string]any{},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(tc.body)
			}))
			defer srv.Close()
			c := NewClient(srv.URL)
			vecs, usage, err := c.EmbedWithUsage(context.Background(), []string{"hello"})
			if err != nil {
				t.Fatalf("EmbedWithUsage: %v", err)
			}
			if len(vecs) != 1 {
				t.Fatalf("vectors = %d, want 1", len(vecs))
			}
			if usage.Reported || usage.PromptTokens != 0 || usage.TotalTokens != 0 {
				t.Fatalf("usage = %+v, want unreported zeros", usage)
			}
		})
	}
}
