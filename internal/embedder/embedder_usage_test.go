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

func TestClientEmbedWithUsageDoesNotSynthesizePartialFields(t *testing.T) {
	t.Run("prompt_tokens only", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "embeddinggemma-2-Q8_0.gguf",
				"data":  []map[string]any{{"index": 0, "embedding": full(768, func(i int) float32 { return 1 })}},
				"usage": map[string]any{"prompt_tokens": 77},
			})
		}))
		defer srv.Close()
		_, usage, err := NewClient(srv.URL).EmbedWithUsage(context.Background(), []string{"hello"})
		if err != nil {
			t.Fatalf("EmbedWithUsage: %v", err)
		}
		if !usage.Reported || !usage.PromptTokensReported || usage.PromptTokens != 77 {
			t.Fatalf("prompt usage = %+v, want Reported=true PromptTokensReported=true PromptTokens=77", usage)
		}
		if usage.TotalTokensReported || usage.TotalTokens != 0 {
			t.Fatalf("total tokens synthesized: %+v, want TotalTokensReported=false TotalTokens=0", usage)
		}
	})
	t.Run("total_tokens only", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data":  []map[string]any{{"index": 0, "embedding": full(768, func(i int) float32 { return 1 })}},
				"usage": map[string]any{"total_tokens": 91},
			})
		}))
		defer srv.Close()
		_, usage, err := NewClient(srv.URL).EmbedWithUsage(context.Background(), []string{"hello"})
		if err != nil {
			t.Fatalf("EmbedWithUsage: %v", err)
		}
		if !usage.Reported || !usage.TotalTokensReported || usage.TotalTokens != 91 {
			t.Fatalf("total usage = %+v, want Reported=true TotalTokensReported=true TotalTokens=91", usage)
		}
		if usage.PromptTokensReported || usage.PromptTokens != 0 {
			t.Fatalf("prompt tokens synthesized: %+v, want PromptTokensReported=false PromptTokens=0", usage)
		}
	})
}

func TestClientEmbedWithUsagePreservesUsageOnHTTP200ValidationFailure(t *testing.T) {
	cases := []struct {
		name string
		body map[string]any
	}{
		{
			name: "wrong vector count",
			body: map[string]any{
				"model": "embeddinggemma-2-Q8_0.gguf",
				"data":  []map[string]any{},
				"usage": map[string]any{"prompt_tokens": 88, "total_tokens": 88},
			},
		},
		{
			name: "bad index",
			body: map[string]any{
				"model": "embeddinggemma-2-Q8_0.gguf",
				"data":  []map[string]any{{"index": 5, "embedding": full(768, func(i int) float32 { return 1 })}},
				"usage": map[string]any{"prompt_tokens": 88, "total_tokens": 88},
			},
		},
		{
			name: "reduce failure short vector",
			body: map[string]any{
				"model": "embeddinggemma-2-Q8_0.gguf",
				"data":  []map[string]any{{"index": 0, "embedding": full(10, func(i int) float32 { return 1 })}},
				"usage": map[string]any{"prompt_tokens": 88, "total_tokens": 88},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(tc.body)
			}))
			defer srv.Close()
			_, usage, err := NewClient(srv.URL).EmbedWithUsage(context.Background(), []string{"hello"})
			if err == nil {
				t.Fatalf("expected validation error")
			}
			if !usage.Reported || !usage.PromptTokensReported || usage.PromptTokens != 88 || !usage.TotalTokensReported || usage.TotalTokens != 88 || usage.ServedModel != "embeddinggemma-2-Q8_0.gguf" {
				t.Fatalf("HTTP 200 validation failure dropped usage: %+v", usage)
			}
		})
	}
}

func TestClientEmbedWithUsageIgnoresMalformedUsageWithoutFailingVectors(t *testing.T) {
	vecJSON, _ := json.Marshal(full(768, func(i int) float32 { return 1 }))
	cases := []struct {
		name               string
		usageJSON          string
		wantReported       bool
		wantPromptReported bool
		wantPrompt         int64
		wantTotalReported  bool
		wantTotal          int64
	}{
		{name: "string tokens", usageJSON: `{"prompt_tokens":"abc","total_tokens":"def"}`},
		{name: "fractional tokens", usageJSON: `{"prompt_tokens":12.5,"total_tokens":12.5}`},
		{name: "int64 overflow", usageJSON: `{"prompt_tokens":999999999999999999999999999,"total_tokens":999999999999999999999999999}`},
		{name: "non-object string", usageJSON: `"not-an-object"`},
		{name: "non-object array", usageJSON: `[1,2,3]`},
		{
			name:      "one malformed fails closed whole usage",
			usageJSON: `{"prompt_tokens":"bad","total_tokens":55}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rawBody := `{"model":"embeddinggemma-2","data":[{"index":0,"embedding":` + string(vecJSON) + `}],"usage":` + tc.usageJSON + `}`
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(rawBody))
			}))
			defer srv.Close()
			vecs, usage, err := NewClient(srv.URL).EmbedWithUsage(context.Background(), []string{"hello"})
			if err != nil {
				t.Fatalf("malformed usage broke valid vector response: %v", err)
			}
			if len(vecs) != 1 || len(vecs[0]) != Dim {
				t.Fatalf("got %d vectors, want 1 of dim %d", len(vecs), Dim)
			}
			if usage.ServedModel != "embeddinggemma-2" {
				t.Fatalf("ServedModel = %q, want embeddinggemma-2", usage.ServedModel)
			}
			if usage.Reported != tc.wantReported ||
				usage.PromptTokensReported != tc.wantPromptReported || usage.PromptTokens != tc.wantPrompt ||
				usage.TotalTokensReported != tc.wantTotalReported || usage.TotalTokens != tc.wantTotal {
				t.Fatalf("usage = %+v, want reported=%v prompt=(%v,%d) total=(%v,%d)",
					usage, tc.wantReported, tc.wantPromptReported, tc.wantPrompt, tc.wantTotalReported, tc.wantTotal)
			}
		})
	}
}
