package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOpenRouterImageGenerationWire(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/v1/images" ||
			r.Header.Get("Authorization") != "Bearer test-fixture-key" {
			t.Errorf("unexpected generation request: %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil ||
			body["model"] != "image-fixture" || body["size"] != "1024x1024" || body["prompt"] != "Abstract harbor" ||
			body["response_format"] != "b64_json" || body["n"] != float64(1) {
			t.Errorf("unexpected generation body: %v %v", body, err)
		}
		_, _ = w.Write([]byte(`{"id":"gen-test","model":"image-fixture-resolved","data":[{"b64_json":"/9j/","media_type":"image/png"}],"usage":{"cost":0.023}}`))
	}))
	t.Cleanup(server.Close)
	t.Setenv("OPENROUTER_API_KEY", "test-fixture-key")
	t.Setenv("OPENROUTER_BASE_URL", server.URL+"/api/v1")
	p, err := NewOpenRouterImageProviderFromEnv("image-fixture")
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.Generate(context.Background(), ImageGenRequest{Prompt: "Abstract harbor", Width: 1024, Height: 1024})
	if err != nil || got.Model != "image-fixture-resolved" || got.MediaType != "image/jpeg" || got.CostUSD == nil || *got.CostUSD != 0.023 {
		t.Fatalf("generation response: %+v %v", got, err)
	}
}
