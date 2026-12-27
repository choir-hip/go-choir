package proxy

// Failure list for proxy cacheability of Ask/Related responses bearing
// revocable podcast clips, written before the runtime change on Web main:
//
//  C1. A complete public Ask response with PodcastClips is marked cacheable
//      (public, max-age=60), so a browser or HTTP cache could replay its
//      clip quote, audio URL, story route and podcast:clip: handle after the
//      story is withdrawn.
//  C2. A complete public Related response with PodcastClips is marked
//      cacheable (public, max-age=300), with the same stale-disclosure risk.
//  C3. Positive controls: complete Ask answers without PodcastClips keep
//      public, max-age=60 and complete Related answers without PodcastClips
//      keep public, max-age=300; clip-free passages, links and stories are
//      preserved. Both endpoints still pass through clip-bearing JSON intact
//      when they answer a request.

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/platform"
)

func TestWebPlatformClipResponsesAreNoStore(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("ask/related reached a computer: %s %s", r.Method, r.URL.Path)
		http.Error(w, "computer stopped", http.StatusServiceUnavailable)
	}))
	defer guest.Close()

	askClip := platform.AskedPodcastClip{
		ClipID:       "clip-web-target",
		EpisodeID:    "ep-web-target",
		StoryRoute:   "/pub/texture/web-target",
		Show:         "Parity Target Show",
		EpisodeTitle: "Target Episode",
		AudioURL:     "https://cdn.podcasts.example/web-parity/target.mp3",
		StartSec:     0,
		EndSec:       30,
		Quote:        "Target clip quote withheld words about the port.",
		Handle:       "podcast:clip:clip-web-target",
	}
	passage := platform.AskedPodcastPassage{
		EpisodeID:    "ep-web-control",
		Show:         "Parity Control Show",
		EpisodeTitle: "Control Episode",
		Snippet:      "Unrelated passage words for the episode shelf.",
		Handle:       "podcast:ep:ep-web-control#t=0-30000",
	}
	var mu sync.Mutex
	askAnswer := platform.PublishedAsk{
		Query:        "parity",
		Vector:       "answered",
		Stories:      []platform.AskedStory{{FrontStory: platform.FrontStory{PublicationID: "pub-control", Title: "Harbor control story"}, KeywordRank: 1}},
		PodcastClips: []platform.AskedPodcastClip{askClip},
	}
	relatedAnswer := platform.RelatedStories{
		Route: "/pub/texture/harbor-control",
		Links: []platform.RelatedLink{{
			FrontStory: platform.FrontStory{PublicationID: "pub-control", Title: "Harbor control story"},
			Reason:     "capture",
		}},
		Basis:        platform.RelatedBasis{Mode: "captures"},
		PodcastClips: []platform.AskedPodcastClip{askClip},
	}
	var gotInternal, gotPath string
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		gotInternal = r.Header.Get("X-Internal-Caller")
		gotPath = r.URL.Path
		switch r.URL.Path {
		case "/internal/platform/published/ask":
			_ = json.NewEncoder(w).Encode(askAnswer)
		case "/internal/platform/publications/related":
			_ = json.NewEncoder(w).Encode(relatedAnswer)
		default:
			t.Errorf("unexpected corpusd path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer corpusd.Close()

	h, err := NewHandler(&Config{AllowDirectAutoputerForTests: true, Port: "0",
		ComputerURL:       guest.URL,
		AuthPublicKeyPath: "/unused/in/test",
		CorpusdURL:        corpusd.URL}, pub)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	get := func(target string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.HandleAPI(w, httptest.NewRequest(http.MethodGet, target, nil))
		return w
	}
	setAsk := func(v platform.PublishedAsk) {
		mu.Lock()
		askAnswer = v
		mu.Unlock()
	}
	setRelated := func(v platform.RelatedStories) {
		mu.Lock()
		relatedAnswer = v
		mu.Unlock()
	}

	// C1 negative control: a complete Ask answer carrying a revocable clip
	// must not be stored by any cache after withdrawal.
	w := get("/api/platform/publications/ask?q=parity")
	if w.Code != http.StatusOK {
		t.Fatalf("ask with clip status %d body %s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("ask with clip Cache-Control = %q, want no-store", cc)
	}
	var askGot platform.PublishedAsk
	if err := json.Unmarshal(w.Body.Bytes(), &askGot); err != nil {
		t.Fatalf("decode ask with clip: %v (%s)", err, w.Body.String())
	}
	if len(askGot.PodcastClips) != 1 || askGot.PodcastClips[0].ClipID != askClip.ClipID ||
		askGot.PodcastClips[0].Quote != askClip.Quote || askGot.PodcastClips[0].AudioURL != askClip.AudioURL ||
		askGot.PodcastClips[0].StoryRoute != askClip.StoryRoute || askGot.PodcastClips[0].Handle != askClip.Handle {
		t.Fatalf("ask clip response changed: %+v", askGot.PodcastClips)
	}
	mu.Lock()
	if gotInternal != "true" || gotPath != "/internal/platform/published/ask" {
		t.Fatalf("corpusd ask got internal=%q path=%q", gotInternal, gotPath)
	}
	mu.Unlock()

	// C3 Ask positive control: with no clips (passages alone), the complete
	// answer keeps its 60 s cache and passes stories/passages through.
	setAsk(platform.PublishedAsk{
		Query:           "parity",
		Vector:          "answered",
		Stories:         []platform.AskedStory{{FrontStory: platform.FrontStory{PublicationID: "pub-control", Title: "Harbor control story"}, KeywordRank: 1}},
		PodcastPassages: []platform.AskedPodcastPassage{passage},
	})
	w = get("/api/platform/publications/ask?q=parity")
	if w.Code != http.StatusOK {
		t.Fatalf("ask without clip status %d body %s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=60" {
		t.Fatalf("clip-free ask Cache-Control = %q, want public, max-age=60", cc)
	}
	askGot = platform.PublishedAsk{}
	if err := json.Unmarshal(w.Body.Bytes(), &askGot); err != nil {
		t.Fatalf("decode clip-free ask: %v (%s)", err, w.Body.String())
	}
	if len(askGot.PodcastClips) != 0 || len(askGot.Stories) != 1 || len(askGot.PodcastPassages) != 1 || askGot.PodcastPassages[0].EpisodeID != passage.EpisodeID {
		t.Fatalf("clip-free ask response = %+v", askGot)
	}

	// C2 negative control: a complete Related answer carrying a revocable clip
	// must not be stored by any cache after withdrawal.
	w = get("/api/platform/publications/related?route=/pub/texture/harbor-control")
	if w.Code != http.StatusOK {
		t.Fatalf("related with clip status %d body %s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("related with clip Cache-Control = %q, want no-store", cc)
	}
	var relGot platform.RelatedStories
	if err := json.Unmarshal(w.Body.Bytes(), &relGot); err != nil {
		t.Fatalf("decode related with clip: %v (%s)", err, w.Body.String())
	}
	if len(relGot.PodcastClips) != 1 || relGot.PodcastClips[0].ClipID != askClip.ClipID ||
		relGot.PodcastClips[0].Quote != askClip.Quote || relGot.PodcastClips[0].AudioURL != askClip.AudioURL ||
		relGot.PodcastClips[0].StoryRoute != askClip.StoryRoute || relGot.PodcastClips[0].Handle != askClip.Handle {
		t.Fatalf("related clip response changed: %+v", relGot.PodcastClips)
	}
	mu.Lock()
	if gotInternal != "true" || gotPath != "/internal/platform/publications/related" {
		t.Fatalf("corpusd related got internal=%q path=%q", gotInternal, gotPath)
	}
	mu.Unlock()

	// C3 Related positive control: without clips the complete answer keeps its
	// 300 s cache and preserves links/passages.
	setRelated(platform.RelatedStories{
		Route: "/pub/texture/harbor-control",
		Links: []platform.RelatedLink{{
			FrontStory: platform.FrontStory{PublicationID: "pub-control", Title: "Harbor control story"},
			Reason:     "capture",
		}},
		Basis:           platform.RelatedBasis{Mode: "captures"},
		PodcastPassages: []platform.AskedPodcastPassage{passage},
	})
	w = get("/api/platform/publications/related?route=/pub/texture/harbor-control")
	if w.Code != http.StatusOK {
		t.Fatalf("related without clip status %d body %s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=300" {
		t.Fatalf("clip-free related Cache-Control = %q, want public, max-age=300", cc)
	}
	relGot = platform.RelatedStories{}
	if err := json.Unmarshal(w.Body.Bytes(), &relGot); err != nil {
		t.Fatalf("decode clip-free related: %v (%s)", err, w.Body.String())
	}
	if len(relGot.PodcastClips) != 0 || len(relGot.Links) != 1 || len(relGot.PodcastPassages) != 1 || relGot.PodcastPassages[0].EpisodeID != passage.EpisodeID {
		t.Fatalf("clip-free related response = %+v", relGot)
	}
	if strings.Contains(w.Body.String(), askClip.ClipID) || strings.Contains(w.Body.String(), askClip.Quote) {
		t.Fatalf("clip-free related response leaked clip: %s", w.Body.String())
	}
}
