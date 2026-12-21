package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func largeTestPNG(t *testing.T) []byte {
	t.Helper()
	// Build a PNG whose base64 encoding comfortably exceeds bufio.Scanner's
	// 64 KiB default token limit so SSE parsing must handle multi-hundred-KiB
	// data lines without truncation.
	img := image.NewRGBA(image.Rect(0, 0, 260, 260))
	for y := 0; y < 260; y++ {
		for x := 0; x < 260; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x*37 + y*17) & 0xff),
				G: uint8((x*13 + y*53) & 0xff),
				B: uint8((x*29 + y*71) & 0xff),
				A: 0xff,
			})
		}
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if base64.StdEncoding.EncodedLen(buf.Len()) <= 80*1024 {
		t.Fatalf("expected base64 payload > 80 KiB, got %d", base64.StdEncoding.EncodedLen(buf.Len()))
	}
	return buf.Bytes()
}

func writeImageTestCodexAuth(t *testing.T, token string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "codex-auth.json")
	raw := fmt.Sprintf(`{"tokens":{"access_token":%q,"refresh_token":"rt-test","account_id":"acct-test"}}`, token)
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Failure list for multi-provider image generation and ChatGPT gpt-6-luna (med):
//  1. ParseImageModelSpec splits known Choir providers (chatgpt, openrouter, synthetic, river, opencode-go, opencode-zen) and defaults bare model names to openrouter.
//  2. ChatGPTImageProvider calls the Codex Responses endpoint with model gpt-6-luna, reasoning.effort=medium, tools=[{type:image_generation,quality:medium,size:1024x1024}], handles >64 KiB SSE data lines, and returns decoded PNG bytes + usage.
//  3. ChatGPTImageProvider refuses HTTP redirects and rejects invalid image bytes.
//  4. OpenAICompatImageProvider posts to <baseURL>/images/generations and decodes b64_json.
//  5. ImageGenPool fails over from a failing primary member to the next healthy member and reports the serving provider and model.
func TestParseImageModelSpec(t *testing.T) {
	cases := []struct {
		raw          string
		wantProvider string
		wantModel    string
	}{
		{"chatgpt/gpt-6-luna", "chatgpt", "gpt-6-luna"},
		{"openrouter/google/gemini-2.5-flash-image", "openrouter", "google/gemini-2.5-flash-image"},
		{"synthetic/flux-pro", "synthetic", "flux-pro"},
		{"river/img-1", "river", "img-1"},
		{"opencode-go/img-free", "opencode-go", "img-free"},
		{"opencode-zen/img-zen", "opencode-zen", "img-zen"},
		{"google/gemini-2.5-flash-image", "openrouter", "google/gemini-2.5-flash-image"},
		{"editorial-test", "openrouter", "editorial-test"},
	}
	for _, tc := range cases {
		p, m := ParseImageModelSpec(tc.raw)
		if p != tc.wantProvider || m != tc.wantModel {
			t.Errorf("ParseImageModelSpec(%q) = (%q, %q), want (%q, %q)", tc.raw, p, m, tc.wantProvider, tc.wantModel)
		}
	}
}

func TestChatGPTImageProviderGenerateLargeSSEAndMediumDefaults(t *testing.T) {
	rawPNG := largeTestPNG(t)
	encoded := base64.StdEncoding.EncodeToString(rawPNG)
	var gotBody map[string]any
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"image_generation_call\",\"status\":\"completed\",\"result\":%q}}\n\n", encoded)
		fmt.Fprintf(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp-img-1\",\"model\":\"gpt-6-luna\",\"usage\":{\"input_tokens\":2298,\"output_tokens\":120,\"input_tokens_details\":{\"cached_tokens\":64}}}}\n\n")
	}))
	t.Cleanup(srv.Close)

	p, err := NewChatGPTImageProvider(ChatGPTImageConfig{
		ModelID:  "gpt-6-luna",
		BaseURL:  srv.URL,
		AuthPath: writeImageTestCodexAuth(t, "tok-img-test"),
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.Generate(context.Background(), ImageGenRequest{
		Prompt: "Minimalist editorial illustration of a harbor sunrise",
		Width:  1024,
		Height: 1024,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if gotAuth != "Bearer tok-img-test" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if gotBody["model"] != "gpt-6-luna" {
		t.Fatalf("model = %v", gotBody["model"])
	}
	reasoning, _ := gotBody["reasoning"].(map[string]any)
	if reasoning["effort"] != "medium" {
		t.Fatalf("reasoning.effort = %v, want medium", reasoning["effort"])
	}
	tools, _ := gotBody["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %v", tools)
	}
	tool0, _ := tools[0].(map[string]any)
	if tool0["type"] != "image_generation" || tool0["quality"] != "medium" || tool0["size"] != "1024x1024" {
		t.Fatalf("tool[0] = %+v", tool0)
	}
	if res.Provider != "chatgpt" || res.Model != "gpt-6-luna" || res.RequestID != "resp-img-1" {
		t.Fatalf("metadata = %+v", res)
	}
	if res.MediaType != "image/png" || !bytes.Equal(res.Data, rawPNG) {
		t.Fatalf("decoded image mismatch: media=%q len=%d want=%d", res.MediaType, len(res.Data), len(rawPNG))
	}
	if res.Usage.InputTokens != 2298 || res.Usage.OutputTokens != 120 || res.Usage.CachedInputTokens != 64 {
		t.Fatalf("usage = %+v", res.Usage)
	}
}

func TestChatGPTImageProviderRejectsRedirectsAndBadBytes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/redirect") {
			http.Redirect(w, r, "/other", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"image_generation_call\",\"status\":\"completed\",\"result\":%q}}\n\n", base64.StdEncoding.EncodeToString([]byte("not-an-image")))
		fmt.Fprintf(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r2\",\"model\":\"gpt-6-luna\"}}\n\n")
	}))
	t.Cleanup(srv.Close)

	authPath := writeImageTestCodexAuth(t, "tok-redir")
	pRedir, err := NewChatGPTImageProvider(ChatGPTImageConfig{ModelID: "gpt-6-luna", BaseURL: srv.URL + "/redirect", AuthPath: authPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pRedir.Generate(context.Background(), ImageGenRequest{Prompt: "x", Width: 1024, Height: 1024}); err == nil {
		t.Fatal("expected redirect refusal")
	}

	pBad, err := NewChatGPTImageProvider(ChatGPTImageConfig{ModelID: "gpt-6-luna", BaseURL: srv.URL + "/bad", AuthPath: authPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pBad.Generate(context.Background(), ImageGenRequest{Prompt: "x", Width: 1024, Height: 1024}); err == nil {
		t.Fatal("expected bad-image refusal")
	}
}

func TestOpenAICompatImageProviderAndPoolFailover(t *testing.T) {
	jpegBytes := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/images/generations" || r.Header.Get("Authorization") != "Bearer compat-key" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"b64_json": base64.StdEncoding.EncodeToString(jpegBytes)}},
		})
	}))
	t.Cleanup(srv.Close)

	failing := &OpenRouterImageProvider{client: &OpenRouterProvider{apiKey: "k", baseURL: srv.URL + "/nope", modelID: "m1", httpClient: srv.Client()}}
	compat, err := NewOpenAICompatImageProvider(OpenAICompatImageConfig{
		ProviderName: "synthetic",
		APIKey:       "compat-key",
		BaseURL:      srv.URL + "/v1",
		ModelID:      "synth-img-1",
		Quality:      "medium",
	})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := NewImageGenPool(
		ImageGenPoolEntry{Provider: failing, Model: "m1"},
		ImageGenPoolEntry{Provider: compat, Model: "synth-img-1"},
	)
	if err != nil {
		t.Fatal(err)
	}
	res, err := pool.Generate(context.Background(), ImageGenRequest{Prompt: "Abstract skyline", Width: 1024, Height: 1024})
	if err != nil {
		t.Fatalf("pool Generate: %v", err)
	}
	if res.Provider != "synthetic" || res.Model != "synth-img-1" || res.MediaType != "image/jpeg" || !bytes.Equal(res.Data, jpegBytes) {
		t.Fatalf("unexpected pool result: %+v", res)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 server calls (1 failed primary + 1 healthy secondary), got %d", calls.Load())
	}
}
