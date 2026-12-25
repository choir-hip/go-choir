package podcastworker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/podcastfp"
	"github.com/yusefmosiah/go-choir/internal/podcastmatch"
)

func TestClientPendingEpisodesClaimQueryParams(t *testing.T) {
	var mu sync.Mutex
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"episodes": []PendingEpisode{}})
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL, "secret-key")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.PendingEpisodesClaim(context.Background(), time.Time{}, 50, 5); err != nil {
		t.Fatal(err)
	}
	c.WorkerID = "podcast-worker-b-1234abcd"
	if _, err := c.PendingEpisodesClaim(context.Background(), time.Time{}, 50, 5); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(queries) != 2 {
		t.Fatalf("got %d queries: %v", len(queries), queries)
	}
	if queries[0] != "limit=50&need=transcript" {
		t.Fatalf("without WorkerID: got %q", queries[0])
	}
	wantWith := "claim=5&limit=50&need=transcript&worker=podcast-worker-b-1234abcd"
	if queries[1] != wantWith {
		t.Fatalf("with WorkerID: got %q, want %q", queries[1], wantWith)
	}
}

type sharedLeaseBackend struct {
	mu      sync.Mutex
	pending []PendingEpisode
	claimed map[string]string
	stored  map[string]int
}

func (b *sharedLeaseBackend) PendingEpisodes(ctx context.Context, since time.Time, limit int) ([]PendingEpisode, error) {
	return b.PendingEpisodesClaim(ctx, since, limit, 0)
}

func (b *sharedLeaseBackend) workerView(worker string) ClaimBackend {
	return &workerLeaseView{shared: b, worker: worker}
}

type workerLeaseView struct {
	shared *sharedLeaseBackend
	worker string
}

func (v *workerLeaseView) PendingEpisodes(ctx context.Context, since time.Time, limit int) ([]PendingEpisode, error) {
	return v.shared.claim(v.worker, 0)
}

func (v *workerLeaseView) PendingEpisodesClaim(ctx context.Context, since time.Time, limit, claim int) ([]PendingEpisode, error) {
	return v.shared.claim(v.worker, claim)
}

func (v *workerLeaseView) PutTranscript(ctx context.Context, episodeID, engine string, r Result) error {
	return v.shared.PutTranscript(ctx, episodeID, engine, r)
}

func (b *sharedLeaseBackend) claim(worker string, n int) ([]PendingEpisode, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []PendingEpisode
	for _, ep := range b.pending {
		if b.stored[ep.EpisodeID] > 0 {
			continue
		}
		if _, busy := b.claimed[ep.EpisodeID]; busy {
			continue
		}
		if n > 0 {
			b.claimed[ep.EpisodeID] = worker
		}
		out = append(out, ep)
		if n > 0 && len(out) >= n {
			break
		}
	}
	return out, nil
}

func (b *sharedLeaseBackend) PendingEpisodesClaim(_ context.Context, _ time.Time, _ int, claim int) ([]PendingEpisode, error) {
	return b.claim("default", claim)
}

func (b *sharedLeaseBackend) PutTranscript(_ context.Context, episodeID, _ string, _ Result) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stored[episodeID]++
	delete(b.claimed, episodeID)
	return nil
}

func TestTwoConcurrentWorkersWithClaimBackendNoDuplicates(t *testing.T) {
	shared := &sharedLeaseBackend{
		claimed: map[string]string{},
		stored:  map[string]int{},
	}
	for i := 0; i < 16; i++ {
		shared.pending = append(shared.pending, ep(fmt.Sprintf("ep-%02d", i)))
	}

	var (
		mu          sync.Mutex
		transcribed = map[string]int{}
	)
	mkEngine := func() Engine {
		return tsttEngine{
			Engine_: func() string { return "fake" },
			T: func(ctx context.Context, u string) (Result, error) {
				time.Sleep(15 * time.Millisecond)
				mu.Lock()
				transcribed[u]++
				mu.Unlock()
				return Result{Seconds: 60, Segments: []Segment{{Start: 0, End: 10, Text: "ok"}}}, nil
			},
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	doneAll := make(chan struct{})
	go func() {
		for {
			shared.mu.Lock()
			n := len(shared.stored)
			shared.mu.Unlock()
			if n == 16 {
				cancel()
				close(doneAll)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	var wg sync.WaitGroup
	for _, wid := range []string{"worker-a", "worker-b"} {
		wg.Add(1)
		go func(w string) {
			defer wg.Done()
			_ = Serve(ctx, shared.workerView(w), mkEngine(), ServeConfig{
				Concurrency: 4,
				MinIdle:     5 * time.Millisecond,
				MaxIdle:     10 * time.Millisecond,
				Logf:        func(string, ...any) {},
			})
		}(wid)
	}
	select {
	case <-doneAll:
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("timed out waiting for two workers to drain 16 episodes")
	}
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(transcribed) != 16 {
		t.Fatalf("transcribed %d unique episodes, want 16", len(transcribed))
	}
	for u, c := range transcribed {
		if c != 1 {
			t.Fatalf("episode %s transcribed %d times across two workers, want 1", u, c)
		}
	}
}

func TestMatcherLocalTracksOnlySkipsRemoteEpisodes(t *testing.T) {
	tracks := &TrackStore{Dir: t.TempDir()}
	frames := podcastfp.Frames(podcastfp.FixturePCM(16000 * 160))
	file := podcastfp.FileInfo{Bytes: 1280000, BitrateKbps: 64, SeekableByBitrate: true}
	if err := tracks.Save("ep-local", Result{Track: frames, File: file}); err != nil {
		t.Fatal(err)
	}

	b := newFakeMatch()
	b.eps[0].EpisodeID = "ep-local"
	b.eps[0].GUID = "g-local"
	b.transcripts["g-local"] = ferrySpoken()
	delete(b.transcripts, "g1")
	b.eps = append(b.eps, EpisodeInfo{
		EpisodeID: "ep-remote", FeedURL: "f-remote", GUID: "g-remote", Show: "Show B", Title: "Evening",
		Published: matchNow.Add(-4 * time.Hour), HasTranscript: true,
	})
	b.transcripts["g-remote"] = spoken(
		"Valdoria banned night freight on the Merrow Bridge today after inspectors found fatigue cracks.",
		"Engineers discovered deep cracks in the steel deck of the 1960s Merrow Bridge crossing.",
		"Heavy freight trucks in Valdoria will detour overnight while crews brace the steel deck.",
		"Transportation officials said the Merrow Bridge ban stays until fatigue repairs finish.",
		"Commuters still cross during daylight as Valdoria inspects every span of the 1960s bridge.",
	)

	m := &Matcher{
		B:               b,
		Params:          podcastmatch.DefaultParams,
		StatePath:       t.TempDir() + "/match-state.json",
		Logf:            func(string, ...any) {},
		Now:             func() time.Time { return matchNow },
		Tracks:          tracks,
		LocalTracksOnly: true,
	}
	rep, err := m.Run(context.Background())
	if err != nil {
		t.Fatalf("Matcher.Run: %v", err)
	}
	if rep.Accepted < 2 {
		t.Fatalf("expected both local and remote stories to match before LocalTracksOnly filter, got accepted=%d", rep.Accepted)
	}
	var got []ClipIn
	for _, batch := range b.puts {
		got = append(got, batch...)
	}
	if len(got) == 0 {
		t.Fatal("expected at least 1 clip from locally tracked episode")
	}
	for _, c := range got {
		if c.EpisodeID != "ep-local" {
			t.Fatalf("LocalTracksOnly matched remote episode %q", c.EpisodeID)
		}
		if c.Fingerprint == nil {
			t.Fatalf("expected fingerprint on locally tracked clip %+v", c)
		}
	}
}

// TestCrossWorkerLocalTracksOnlyDoesNotSuppressPeerFingerprint verifies that
// when both workers run with LocalTracksOnly=true, worker A running its matcher
// first never writes an unfingerprinted clip for worker B's episode, so worker
// B subsequently writes the fingerprinted clip cleanly.
func TestCrossWorkerLocalTracksOnlyDoesNotSuppressPeerFingerprint(t *testing.T) {
	tracksA := &TrackStore{Dir: t.TempDir()}
	tracksB := &TrackStore{Dir: t.TempDir()}
	frames := podcastfp.Frames(podcastfp.FixturePCM(16000 * 160))
	file := podcastfp.FileInfo{Bytes: 1280000, BitrateKbps: 64, SeekableByBitrate: true}
	// Only worker B has the fingerprint track for ep-1 (transcribed on node-b).
	if err := tracksB.Save("ep-1", Result{Track: frames, File: file}); err != nil {
		t.Fatal(err)
	}

	b := newFakeMatch()
	mA := &Matcher{
		B: b, Params: podcastmatch.DefaultParams, StatePath: t.TempDir() + "/a.json",
		Logf: func(string, ...any) {}, Now: func() time.Time { return matchNow },
		Tracks: tracksA, LocalTracksOnly: true,
	}
	if _, err := mA.Run(context.Background()); err != nil {
		t.Fatalf("worker A match: %v", err)
	}
	if len(b.puts) != 0 {
		t.Fatalf("worker A wrote unfingerprinted clips for worker B's episode: %+v", b.puts)
	}

	mB := &Matcher{
		B: b, Params: podcastmatch.DefaultParams, StatePath: t.TempDir() + "/b.json",
		Logf: func(string, ...any) {}, Now: func() time.Time { return matchNow },
		Tracks: tracksB, LocalTracksOnly: true,
	}
	if _, err := mB.Run(context.Background()); err != nil {
		t.Fatalf("worker B match: %v", err)
	}
	if len(b.puts) == 0 || len(b.puts[0]) == 0 || b.puts[0][0].Fingerprint == nil {
		t.Fatalf("worker B failed to write fingerprinted clip after worker A ran: %+v", b.puts)
	}
}

// TestContentV2InvalidatesPersistedV1WrittenStateAndUpgradesSameStartClip proves
// that starting from a persisted v1 match-state.json whose Written map already
// recorded a cramped clip at start S does NOT skip upgrading to a longer
// content-v2 clip that keeps the same starting second S.
func TestContentV2InvalidatesPersistedV1WrittenStateAndUpgradesSameStartClip(t *testing.T) {
	b := newFakeMatch()
	// Give ep-1 a sustained ~80 s discussion starting at 56.0 s (same start as a
	// cramped 28 s v1 clip [56.0, 84.0]).
	b.transcripts["g1"] = spoken(
		"A passenger ferry called the Marlin hit a pier in Tessaly Bay this morning.",
		"Forty people were hurt, most of them with minor injuries.",
		"The coast guard says the Harborview vessel lost steering during its crossing.",
		"Rescue boats reached the ferry within minutes of the collision in Tessaly Bay.",
		"Passengers described a loud jolt as the Marlin scraped along the concrete pier.",
		"Coast guard crews evacuated every passenger from the Harborview ferry safely.",
		"Harborview officials closed two berths while divers inspect the damaged pier.",
		"Investigators will examine the Marlin steering gear over the coming days.",
		"Port authorities said other Tessaly Bay ferry routes remain open with delays.",
		"A preliminary report on the Harborview steering failure is due next week.",
	)
	// Platform already holds a cramped 28 s v1 clip starting at 56.0 s.
	b.held = []HeldClip{{
		Route: "/pub/texture/ferry", FeedURL: "f", GUID: "g1",
		Start: 56.0, End: 84.0, Quote: "A passenger ferry called the Marlin hit a pier in Tessaly Bay this morning.",
	}}

	statePath := t.TempDir() + "/match-state.json"
	// Persist a legacy v1 state file (no algo_version, Written keyed on start=56).
	legacy := `{"stories":{"/pub/texture/ferry":{"version":2,"digest":"old-v1-digest"}},"written":{"/pub/texture/ferry|ep-1|56":"2026-11-16T11:00:00Z"}}`
	if err := writeAtomic(statePath, []byte(legacy)); err != nil {
		t.Fatal(err)
	}

	m := &Matcher{
		B: b, Params: podcastmatch.DefaultParams, StatePath: statePath,
		Logf: func(string, ...any) {}, Now: func() time.Time { return matchNow },
	}
	rep, err := m.Run(context.Background())
	if err != nil {
		t.Fatalf("Matcher.Run: %v", err)
	}
	if rep.Written == 0 {
		t.Fatalf("expected content-v2 to upgrade same-start cramped clip from v1 state, got rep=%+v", rep)
	}
	got := b.puts[0][0]
	if got.End-got.Start < 55 {
		t.Fatalf("upgraded clip duration = %.1f s, want >= 55 s", got.End-got.Start)
	}
}

// TestFullSegmentV4InvalidatesPersistedFullSegmentV3State proves that bumping
// matcherAlgoVersion forces recent stories to re-match once under the upgraded
// algorithm version (invalidating both "full-segment-v3" and "full-segment-v4").
func TestFullSegmentV4InvalidatesPersistedFullSegmentV3State(t *testing.T) {
	b := newFakeMatch()
	statePath := t.TempDir() + "/match-state.json"
	m := &Matcher{B: b, Params: podcastmatch.DefaultParams, StatePath: statePath, Logf: func(string, ...any) {}, Now: func() time.Time { return matchNow }}
	if _, err := m.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	wantLine := `"algo_version": "` + matcherAlgoVersion + `"`
	for _, oldVer := range []string{"full-segment-v3", "full-segment-v4"} {
		persisted := strings.Replace(string(raw), wantLine, `"algo_version": "`+oldVer+`"`, 1)
		if persisted == string(raw) {
			t.Fatalf("state file did not carry %s: %s", matcherAlgoVersion, raw)
		}
		if err := os.WriteFile(statePath, []byte(persisted), 0o600); err != nil {
			t.Fatal(err)
		}
		b.held = nil
		m2 := &Matcher{B: b, Params: podcastmatch.DefaultParams, StatePath: statePath, Logf: func(string, ...any) {}, Now: func() time.Time { return matchNow }}
		rep, err := m2.Run(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if rep.Unchanged != 0 || rep.Stories == 0 || rep.Written == 0 {
			t.Fatalf("%s did not invalidate %s state: %+v", matcherAlgoVersion, oldVer, rep)
		}
		rewritten, err := os.ReadFile(statePath)
		if err != nil || !strings.Contains(string(rewritten), wantLine) {
			t.Fatalf("state was not rewritten with %s: %s (%v)", matcherAlgoVersion, rewritten, err)
		}
	}
}

type renewingTestBackend struct {
	sharedLeaseBackend
	renewMu    sync.Mutex
	renewCalls [][]string
}

func (b *renewingTestBackend) RenewEpisodeClaims(_ context.Context, ids []string) error {
	b.renewMu.Lock()
	b.renewCalls = append(b.renewCalls, append([]string(nil), ids...))
	b.renewMu.Unlock()
	return nil
}

func TestServeRenewsLeasesWhileJobsAreInFlight(t *testing.T) {
	b := &renewingTestBackend{
		sharedLeaseBackend: sharedLeaseBackend{
			pending: []PendingEpisode{ep("slow-ep")},
			claimed: map[string]string{},
			stored:  map[string]int{},
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := tsttEngine{
		Engine_: func() string { return "fake" },
		T: func(ctx context.Context, _ string) (Result, error) {
			time.Sleep(120 * time.Millisecond)
			return Result{Seconds: 60, Segments: []Segment{{Start: 0, End: 10, Text: "ok"}}}, nil
		},
	}
	go func() {
		for {
			b.mu.Lock()
			done := len(b.stored) >= 1
			b.mu.Unlock()
			if done {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	_ = Serve(ctx, b, e, ServeConfig{
		Concurrency:     1,
		LeaseRenewEvery: 25 * time.Millisecond,
		MinIdle:         5 * time.Millisecond,
		MaxIdle:         10 * time.Millisecond,
		Logf:            func(string, ...any) {},
	})
	b.renewMu.Lock()
	defer b.renewMu.Unlock()
	if len(b.renewCalls) == 0 {
		t.Fatal("expected Serve to renew in-flight episode lease at least once")
	}
	found := false
	for _, call := range b.renewCalls {
		for _, id := range call {
			if id == "slow-ep" {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("renewCalls did not include slow-ep: %v", b.renewCalls)
	}
}
