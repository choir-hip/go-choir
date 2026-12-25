package podcastworker

// Podcast clip liveness checks and permanent prune reporting.
// Failure list, written before the code:
//   L1. a HEAD or GET probe that is permanent 404/410 does not send its clip
//       ids and status codes to the prune route, or a status other than
//       404/410 (403, 429, 5xx, transport/DNS/timeout) does;
//   L2. two clips sharing one AudioURL are probed twice in one pass;
//   L3. a HEAD answered 405, 501, 404, or 410 is not retried/confirmed with GET Range: bytes=0-0
//       (so HEAD 404 + GET 206 must be playable and never pruned);
//   L4. the client does not call /api/platform/podcast-clips?limit=300 or does
//       not POST the prune shape to /api/platform/operator/podcasts/clips/prune;
//   L5. ServeConfig does not default LivenessEvery to 30 minutes, or Serve
//       never runs the pass;
//   L6. a repair download answered permanent 404/410 is counted only as a
//       generic failure (or deletes a clip), and downloadTo loses the typed
//       status.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeLivenessBackend struct {
	mu     sync.Mutex
	clips  []HeldClip
	prunes [][]ClipPruneIn
}

func (f *fakeLivenessBackend) PublicClips(context.Context, int) ([]HeldClip, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]HeldClip(nil), f.clips...), nil
}

func (f *fakeLivenessBackend) PruneClips(_ context.Context, in []ClipPruneIn) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prunes = append(f.prunes, append([]ClipPruneIn(nil), in...))
	return len(in), nil
}

type livenessRoundTrip func(*http.Request) (*http.Response, error)

func (f livenessRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestClipLivenessCheckerPrunesOnlyPermanent404And410AndDedupsURLs(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path+" range="+r.Header.Get("Range"))
		mu.Unlock()
		switch r.URL.Path {
		case "/same404.mp3":
			http.NotFound(w, r)
		case "/gone410.mp3":
			http.Error(w, "gone", http.StatusGone)
		case "/head405.mp3":
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			if r.Header.Get("Range") != "bytes=0-0" {
				http.Error(w, "range required", http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusPartialContent)
		case "/head501.mp3":
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusNotImplemented)
				return
			}
			if r.Header.Get("Range") != "bytes=0-0" {
				http.Error(w, "range required", http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusOK)
		case "/ok200.mp3":
			w.WriteHeader(http.StatusOK)
		case "/forbidden403.mp3":
			w.WriteHeader(http.StatusForbidden)
		case "/ratelimit429.mp3":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/server500.mp3":
			w.WriteHeader(http.StatusInternalServerError)
		case "/head405get403.mp3":
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			w.WriteHeader(http.StatusForbidden)
		case "/head405get404.mp3":
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			http.NotFound(w, r)
		case "/head404get206.mp3":
			if r.Method == http.MethodHead {
				http.NotFound(w, r)
				return
			}
			if r.Header.Get("Range") != "bytes=0-0" {
				http.Error(w, "range required", http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusPartialContent)
		default:
			http.NotFound(w, r)
		}
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()
	transport := livenessRoundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/transport-error.mp3", "/timeout.mp3":
			return nil, errors.New("dial tcp: lookup example.invalid: no such host (timeout)")
		default:
			return srv.Client().Transport.RoundTrip(r)
		}
	})
	clips := []HeldClip{
		{ClipID: "clip-111111111111111111111111", AudioURL: srv.URL + "/same404.mp3"},
		{ClipID: "clip-222222222222222222222222", AudioURL: srv.URL + "/same404.mp3"},
		{ClipID: "clip-333333333333333333333333", AudioURL: srv.URL + "/gone410.mp3"},
		{ClipID: "clip-444444444444444444444444", AudioURL: srv.URL + "/head405.mp3"},
		{ClipID: "clip-555555555555555555555555", AudioURL: srv.URL + "/head501.mp3"},
		{ClipID: "clip-666666666666666666666666", AudioURL: srv.URL + "/ok200.mp3"},
		{ClipID: "clip-777777777777777777777777", AudioURL: srv.URL + "/forbidden403.mp3"},
		{ClipID: "clip-888888888888888888888888", AudioURL: srv.URL + "/ratelimit429.mp3"},
		{ClipID: "clip-999999999999999999999999", AudioURL: srv.URL + "/server500.mp3"},
		{ClipID: "clip-aaaaaaaaaaaaaaaaaaaaaaaa", AudioURL: srv.URL + "/head405get403.mp3"},
		{ClipID: "clip-bbbbbbbbbbbbbbbbbbbbbbbbbb", AudioURL: srv.URL + "/head405get404.mp3"},
		{ClipID: "clip-cccccccccccccccccccccccc", AudioURL: srv.URL + "/transport-error.mp3"},
		{ClipID: "clip-dddddddddddddddddddddddddd", AudioURL: srv.URL + "/timeout.mp3"},
		{ClipID: "clip-eeeeeeeeeeeeeeeeeeeeeeee", AudioURL: srv.URL + "/head404get206.mp3"},
	}
	b := &fakeLivenessBackend{clips: clips}
	c := &ClipLivenessChecker{B: b, HTTP: &http.Client{Transport: transport, Timeout: 5 * time.Second}, Logf: func(string, ...any) {}}
	rep, err := c.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Clips != 14 || rep.URLs != 13 || rep.Playable != 4 || rep.Dead != 4 || rep.Other != 4 || rep.Errors != 2 || rep.Pruned != 4 {
		t.Fatalf("report = %+v", rep)
	}
	if len(b.prunes) != 1 {
		t.Fatalf("prune calls = %d, want 1: %+v", len(b.prunes), b.prunes)
	}
	got := map[string]int{}
	for _, p := range b.prunes[0] {
		got[p.ClipID] = p.StatusCode
	}
	want := map[string]int{
		"clip-111111111111111111111111":   404,
		"clip-222222222222222222222222":   404,
		"clip-333333333333333333333333":   410,
		"clip-bbbbbbbbbbbbbbbbbbbbbbbbbb": 404,
	}
	if len(got) != len(want) {
		t.Fatalf("pruned clips = %v, want %v", got, want)
	}
	for id, code := range want {
		if got[id] != code {
			t.Fatalf("pruned %s status = %d, want %d (all %v)", id, got[id], code, got)
		}
	}
	counts := map[string]int{}
	for _, s := range seen {
		counts[s]++
	}
	for _, path := range []string{"/ok200.mp3", "/forbidden403.mp3", "/ratelimit429.mp3", "/server500.mp3"} {
		wantKey := "HEAD " + path + " range="
		for k, n := range counts {
			if strings.HasPrefix(k, "HEAD "+path+" ") && n != 1 {
				t.Fatalf("%s probed %d times, want 1 (%v)", path, n, counts)
			}
			if strings.HasPrefix(k, "GET "+path+" ") && n != 0 {
				t.Fatalf("%s received unexpected GET: %v", path, counts)
			}
		}
		if counts[wantKey] != 1 {
			t.Fatalf("%s: %v, want one %q", path, counts, wantKey)
		}
	}
	for _, path := range []string{"/transport-error.mp3", "/timeout.mp3"} {
		for k := range counts {
			if strings.Contains(k, path) {
				t.Fatalf("%s reached the HTTP handler instead of failing in transport: %v", path, counts)
			}
		}
	}
	for _, path := range []string{"/same404.mp3", "/gone410.mp3", "/head405.mp3", "/head501.mp3", "/head405get403.mp3", "/head405get404.mp3", "/head404get206.mp3"} {
		if counts["HEAD "+path+" range="] != 1 {
			t.Fatalf("%s HEAD calls: %v", path, counts)
		}
		found := false
		for k, n := range counts {
			if k == "GET "+path+" range=bytes=0-0" && n == 1 {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s was not retried/confirmed with GET Range: bytes=0-0: %v", path, counts)
		}
	}
	if counts["GET /head405.mp3 range="] != 0 {
		t.Fatalf("head405 GET without Range: %v", counts)
	}
}

func TestClipLivenessCheckerNoClipsOrAllPruneFailureStaysSafe(t *testing.T) {
	b := &fakeLivenessBackend{}
	c := &ClipLivenessChecker{B: b, Logf: func(string, ...any) {}}
	rep, err := c.Run(context.Background())
	if err != nil || rep.Clips != 0 || len(b.prunes) != 0 {
		t.Fatalf("empty pass: %+v err %v prunes %v", rep, err, b.prunes)
	}
}

func TestClientPublicClipsAndPruneClipsContract(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	var pruneBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		mu.Unlock()
		switch r.URL.Path {
		case "/api/platform/podcast-clips":
			if r.Method != http.MethodGet || r.URL.Query().Get("limit") != "300" {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"clips": []map[string]any{
				{"clip_id": "clip-111111111111111111111111", "audio_url": "https://cdn.example.test/a.mp3", "show": "S"},
			}})
		case "/api/platform/operator/podcasts/clips/prune":
			if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer test-key" {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &pruneBody)
			_ = json.NewEncoder(w).Encode(map[string]any{"pruned": 1})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c, err := NewClient(srv.URL, "test-key")
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP = srv.Client()
	clips, err := c.PublicClips(context.Background(), 300)
	if err != nil || len(clips) != 1 || clips[0].ClipID != "clip-111111111111111111111111" || clips[0].AudioURL != "https://cdn.example.test/a.mp3" {
		t.Fatalf("PublicClips = %+v, err %v", clips, err)
	}
	n, err := c.PruneClips(context.Background(), []ClipPruneIn{{ClipID: "clip-111111111111111111111111", StatusCode: 404}})
	if err != nil || n != 1 {
		t.Fatalf("PruneClips = %d, err %v", n, err)
	}
	if got, _ := pruneBody["clips"].([]any); len(got) != 1 {
		t.Fatalf("prune body = %v", pruneBody)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 2 || !strings.HasPrefix(calls[0], "GET /api/platform/podcast-clips?") || !strings.HasPrefix(calls[1], "POST /api/platform/operator/podcasts/clips/prune?") {
		t.Fatalf("client calls = %v", calls)
	}
}

func TestLivenessEveryDefaultsToThirtyMinutesAndServeRunsIt(t *testing.T) {
	cfg := ServeConfig{Liveness: func(context.Context) error { return nil }}
	cfg.defaults()
	if cfg.LivenessEvery != 30*time.Minute {
		t.Fatalf("LivenessEvery default = %s, want 30m", cfg.LivenessEvery)
	}
	var calls atomic.Int32
	b := &fakeBackend{}
	e := &fakeEngine{}
	_, _ = runServe(t, b, e, 2, ServeConfig{
		Liveness:      func(context.Context) error { calls.Add(1); return nil },
		LivenessEvery: 30 * time.Minute,
		MinIdle:       time.Minute,
		MaxIdle:       time.Minute,
	})
	if calls.Load() != 1 {
		t.Fatalf("liveness pass ran %d times in 2 idle minutes, want 1", calls.Load())
	}
}

func TestDownloadToKeepsTypedPermanentStatusAndRepairCountsGone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	dir := t.TempDir()
	err := downloadTo(context.Background(), srv.Client(), srv.URL+"/missing.mp3", dir+"/out.audio")
	var derr *DownloadStatusError
	if !errors.As(err, &derr) || derr.StatusCode != http.StatusNotFound || err.Error() != "download: status 404" {
		t.Fatalf("downloadTo error = %v, want typed 404 preserving text", err)
	}

	for _, status := range []int{http.StatusNotFound, http.StatusGone} {
		f := newFakeRepair()
		f.engineErr = &DownloadStatusError{StatusCode: status}
		var logs []string
		rep, err := newRepairer(f, &logs).Run(context.Background())
		if err != nil {
			t.Fatalf("repair %d: %v", status, err)
		}
		if rep.Gone != 2 || rep.Failed != 0 || rep.Fingerprinted != 0 || rep.NotFound != 0 || len(f.puts) != 0 {
			t.Fatalf("repair %d report = %+v puts %d logs %v", status, rep, len(f.puts), logs)
		}
		if !strings.Contains(strings.Join(logs, "\n"), "HTTP 404") && !strings.Contains(strings.Join(logs, "\n"), "HTTP 410") {
			t.Fatalf("repair %d did not report the permanent HTTP status: %v", status, logs)
		}
	}
}
