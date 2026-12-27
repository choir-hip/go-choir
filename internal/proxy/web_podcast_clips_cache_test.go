package proxy

// Failure list for public bulk podcast clip proxy cacheability, written before
// the runtime change on Web main:
//
//  PC1. A 200 public GET /api/platform/podcast-clips carrying non-empty clips
//       is marked public, max-age=60, so a browser or intermediate cache can
//       replay a clip after its story is withdrawn or made private.
//  PC2. Positive control: a 200 answer with "clips":[] keeps its existing
//       public, max-age=60 cacheability and body passthrough.
//  PC3. The clip-bearing body must pass through unchanged when no-store is set.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestWebPlatformPodcastClipsClipResponsesAreNoStore(t *testing.T) {
	var mu sync.Mutex
	answer := `{"clips":[]}`
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/platform/podcast-clips" {
			t.Errorf("unexpected corpusd path %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		body := answer
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer corpusd.Close()
	autoputer := httptest.NewServer(http.NewServeMux())
	defer autoputer.Close()
	h, _ := opinionTestHandler(t, autoputer.URL, corpusd.URL)

	setAnswer := func(raw string) {
		mu.Lock()
		answer = raw
		mu.Unlock()
	}
	get := func(target string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.HandleAPI(w, httptest.NewRequest(http.MethodGet, "https://choir.news"+target, nil))
		return w
	}

	clipRaw := `{"clips":[{"clip_id":"clip-web-revoked","story":{"route":"/pub/texture/hidden-story","version":1,"title":"Hidden"},"show":"Show","episode_title":"Episode","audio_url":"https://cdn.example.test/hidden.mp3","quote":"Revoked clip quote."}]}`
	setAnswer(clipRaw)
	w := get("/api/platform/podcast-clips?route=/pub/texture/hidden-story&limit=200")
	if w.Code != http.StatusOK {
		t.Fatalf("clip-bearing proxy status %d body %s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("clip-bearing proxy Cache-Control = %q, want no-store", cc)
	}
	if w.Body.String() != clipRaw {
		t.Fatalf("clip-bearing body changed:\n got %s\nwant %s", w.Body.String(), clipRaw)
	}
	var decoded struct {
		Clips []struct {
			ClipID string `json:"clip_id"`
			Quote  string `json:"quote"`
		} `json:"clips"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &decoded); err != nil || len(decoded.Clips) != 1 || decoded.Clips[0].ClipID != "clip-web-revoked" || decoded.Clips[0].Quote != "Revoked clip quote." {
		t.Fatalf("clip-bearing body decode = %+v err=%v", decoded, err)
	}

	emptyRaw := `{"clips":[]}`
	setAnswer(emptyRaw)
	w = get("/api/platform/podcast-clips?route=/pub/texture/control-story")
	if w.Code != http.StatusOK {
		t.Fatalf("clip-free proxy status %d body %s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=60" {
		t.Fatalf("clip-free proxy Cache-Control = %q, want public, max-age=60", cc)
	}
	if w.Body.String() != emptyRaw {
		t.Fatalf("clip-free body changed: %s", w.Body.String())
	}
}
