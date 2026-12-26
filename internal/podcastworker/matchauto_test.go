package podcastworker

// The automatic matcher in the worker (no model call). Failure list, written
// first:
//   A1. a story older than the story window, an opinion piece or a story with
//       no route is matched (the served window is 168 h);
//   A2. a second run writes the clips again, or matches stories nothing changed
//       for (idempotence);
//   A3. a new transcript or a new story version is not matched, or rewrites the
//       clips already written;
//   A4. --dry-run writes to the platform or saves state;
//   A5. the run's one log line lacks the counts the lead reads (stories,
//       passages scored, accepted, rejected by rule, written);
//   A6. a story that left the window keeps state forever;
//   A7. state does not survive a restart;
//   A8. the loop runs the matcher after every transcript instead of once the
//       queue is drained, or never on the timer;
//   A9. a refusal by the platform is retried every run; a network failure is
//       given up on;
//   A10. the matcher makes a model call (it has no client for one: asserted by
//        the backend interface having only platform reads and the clips write).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/podcastmatch"
)

var matchNow = time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)

type fakeMatchBackend struct {
	mu          sync.Mutex
	front       []FrontStory
	eps         []EpisodeInfo
	transcripts map[string][]Segment
	puts        [][]ClipIn
	putErr      func(ClipIn) error
	tcalls      int
	held        []HeldClip
	clipReads   int
	reqs        int
}

func (b *fakeMatchBackend) Requests() int { b.mu.Lock(); defer b.mu.Unlock(); return b.reqs }

func (b *fakeMatchBackend) Clips(_ context.Context, routes []string) ([]HeldClip, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.clipReads++
	b.reqs++
	var out []HeldClip
	for _, h := range b.held {
		for _, r := range routes {
			if h.Route == r {
				out = append(out, h)
			}
		}
	}
	return out, nil
}

func (b *fakeMatchBackend) Front(context.Context, int) ([]FrontStory, error) {
	b.mu.Lock()
	b.reqs++
	b.mu.Unlock()
	return b.front, nil
}
func (b *fakeMatchBackend) Episodes(context.Context, time.Time, int) ([]EpisodeInfo, error) {
	b.mu.Lock()
	b.reqs++
	b.mu.Unlock()
	return b.eps, nil
}
func (b *fakeMatchBackend) Transcript(_ context.Context, _, guid string) ([]Segment, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tcalls++
	b.reqs++
	return b.transcripts[guid], nil
}
func (b *fakeMatchBackend) PutClipsEach(_ context.Context, clips []ClipIn) []error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.puts = append(b.puts, clips)
	b.reqs++
	errs := make([]error, len(clips))
	for _, c := range clips {
		if b.putErr != nil && b.putErr(c) != nil {
			continue
		}
		for _, e := range b.eps {
			if e.EpisodeID == c.EpisodeID {
				b.held = append(b.held, HeldClip{Route: c.StoryRoute, FeedURL: e.FeedURL, GUID: e.GUID, Start: c.Start, Quote: c.Quote})
			}
		}
	}
	if b.putErr != nil {
		for i, c := range clips {
			errs[i] = b.putErr(c)
		}
	}
	return errs
}

func frontStory(route, title, dek string, rev int, updated time.Time) FrontStory {
	fs := FrontStory{Title: title, Dek: dek, UpdatedAt: updated, LatestRevision: rev, Kind: "story"}
	fs.Route.Bare = route
	return fs
}

func spoken(sentences ...string) []Segment {
	var segs []Segment
	// Eight filler sentences before and after, so the passage is a clip inside an episode.
	fill := []string{"Good morning and welcome.", "The weather stays mild today.", "A listener asks about gardens.", "Traffic is normal this hour.", "More after the break.", "Sports are next.", "Thanks for listening.", "That is all for now."}
	all := append(append(append([]string{}, fill...), sentences...), fill...)
	for i, t := range all {
		at := float64(i) * 7
		segs = append(segs, Segment{Start: at, End: at + 6.5, Text: t})
	}
	return segs
}

func ferrySpoken() []Segment {
	return spoken("A passenger ferry called the Marlin hit a pier in Tessaly Bay this morning.", "Forty people were hurt, most of them with minor injuries.", "The coast guard says the Harborview vessel lost steering during its crossing.", "Rescue boats reached the ferry within minutes of the collision.", "Investigators will examine the steering gear in the coming days.")
}

func newFakeMatch() *fakeMatchBackend {
	b := &fakeMatchBackend{transcripts: map[string][]Segment{}}
	b.front = []FrontStory{
		frontStory("/pub/texture/ferry", "Harborview ferry Marlin strikes pier in Tessaly Bay, 40 hurt", "The coast guard says the vessel lost steering during its morning crossing.", 2, matchNow.Add(-2*time.Hour)),
		frontStory("/pub/texture/other", "Valdoria bans night freight on Merrow Bridge after cracks found", "Inspectors found fatigue cracks in the steel deck of the 1960s crossing.", 1, matchNow.Add(-3*time.Hour)),
	}
	b.eps = []EpisodeInfo{{EpisodeID: "ep-1", FeedURL: "f", GUID: "g1", Show: "Show A", Title: "Morning", Published: matchNow.Add(-4 * time.Hour), HasTranscript: true}}
	b.transcripts["g1"] = ferrySpoken()
	for i := 0; i < 120; i++ { // a corpus of the usual size around it
		id := fmt.Sprintf("pad-%d", i)
		b.eps = append(b.eps, EpisodeInfo{EpisodeID: id, FeedURL: "f", GUID: id, Show: "Show B", Title: id, Published: matchNow.Add(-5 * time.Hour), HasTranscript: true})
		b.transcripts[id] = spoken("Nothing to report from the garden club.", "The fair opens on Saturday.", "Apples are in season.")
	}
	return b
}

func newMatcher(b MatchBackend, logs *[]string) *Matcher {
	return &Matcher{B: b, Params: podcastmatch.DefaultParams, Now: func() time.Time { return matchNow }, Logf: func(f string, a ...any) { *logs = append(*logs, fmt.Sprintf(f, a...)) }}
}

func TestA1_StoriesOutsideTheWindowAreNotMatched(t *testing.T) {
	b := newFakeMatch()
	old := frontStory("/pub/texture/old", "Old story about Tessaly Bay ferry Marlin pier", "Harborview", 1, matchNow.Add(-169*time.Hour))
	op := frontStory("/pub/texture/op", "Opinion on the Marlin ferry in Tessaly Bay", "Harborview", 1, matchNow.Add(-1*time.Hour))
	op.Kind = "opinion"
	b.front = append(b.front, old, op, frontStory("", "No route", "x", 1, matchNow))
	var logs []string
	rep, err := newMatcher(b, &logs).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stories != 2 {
		t.Fatalf("A1: %d stories considered, want 2", rep.Stories)
	}
	for _, put := range b.puts {
		for _, c := range put {
			if strings.Contains(c.StoryRoute, "old") || strings.Contains(c.StoryRoute, "op") && !strings.Contains(c.StoryRoute, "other") {
				t.Fatalf("A1: clip for %s", c.StoryRoute)
			}
		}
	}
}

func TestA2_A3_SecondRunIsIdempotentAndNewMaterialIsMatched(t *testing.T) {
	b := newFakeMatch()
	var logs []string
	m := newMatcher(b, &logs)
	rep, err := m.Run(context.Background())
	if err != nil || rep.Written != 1 || len(b.puts) != 1 || b.puts[0][0].StoryRoute != "/pub/texture/ferry" {
		t.Fatalf("first run: %+v %v puts %v", rep, err, b.puts)
	}
	c := b.puts[0][0]
	if c.Support <= 0 || c.Support > 1 || c.End-c.Start < 20 || c.Quote == "" || c.EpisodeID != "ep-1" {
		t.Fatalf("clip %+v", c)
	}
	rep2, _ := m.Run(context.Background())
	if len(b.puts) != 1 || rep2.Written != 0 || rep2.Unchanged != 2 || rep2.Scored != 0 {
		t.Fatalf("A2: second run %+v puts %d", rep2, len(b.puts))
	}
	// A new episode of the same event arrives: matched, and the first clip is not written again.
	b.eps = append(b.eps, EpisodeInfo{EpisodeID: "ep-2", FeedURL: "f", GUID: "g2", Show: "Show C", Title: "Noon", Published: matchNow.Add(-1 * time.Hour), HasTranscript: true})
	b.transcripts["g2"] = spoken("Tessaly Bay saw a collision this morning when the Marlin, a Harborview ferry, struck a pier.", "About forty passengers were hurt and the coast guard said the vessel lost steering.", "Crews pulled the ferry clear and divers checked the damaged pier in the bay.", "The Marlin was carrying commuters across Tessaly Bay at the time of the crash.", "Harborview said it would cooperate with the coast guard inquiry.")
	rep3, _ := m.Run(context.Background())
	if rep3.Written != 1 || len(b.puts) != 2 || b.puts[1][0].EpisodeID != "ep-2" {
		t.Fatalf("A3: %+v puts %v", rep3, b.puts)
	}
	// A new story version re-matches, still without rewriting.
	b.front[0].LatestRevision = 3
	rep4, _ := m.Run(context.Background())
	if rep4.Unchanged != 1 || rep4.Written != 0 {
		t.Fatalf("A3: version bump %+v", rep4)
	}
}

func TestA4_DryRunWritesNothingAndSavesNothing(t *testing.T) {
	b := newFakeMatch()
	var logs []string
	var out strings.Builder
	dir := t.TempDir()
	m := newMatcher(b, &logs)
	m.DryRun, m.Out, m.StatePath = true, &out, filepath.Join(dir, "state.json")
	rep, err := m.Run(context.Background())
	if err != nil || len(b.puts) != 0 || rep.Written != 0 || rep.WouldWrite != 1 {
		t.Fatalf("A4: %+v %v puts %d", rep, err, len(b.puts))
	}
	if _, err := os.Stat(m.StatePath); err == nil {
		t.Fatal("A4: dry run saved state")
	}
	if !strings.Contains(out.String(), "would write") || !strings.Contains(out.String(), "Show A") {
		t.Fatalf("A4: output %q", out.String())
	}
	rep2, _ := m.Run(context.Background())
	if rep2.WouldWrite != 1 {
		t.Fatal("A4: a dry run must show the same clips again")
	}
}

func TestA5_OneLogLinePerRunWithTheCounts(t *testing.T) {
	b := newFakeMatch()
	var logs []string
	if _, err := newMatcher(b, &logs).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 {
		t.Fatalf("A5: %d log lines: %v", len(logs), logs)
	}
	for _, want := range []string{"stories considered 2", "passages scored", "accepted 1", "rejected time=", "entity=", "margin=", "score=", "clip=", "boundary=", "cap=", "written 1"} {
		if !strings.Contains(logs[0], want) {
			t.Errorf("A5: %q missing from %q", want, logs[0])
		}
	}
}

func TestA6_A7_StateSurvivesARestartAndForgetsStoriesThatLeft(t *testing.T) {
	b := newFakeMatch()
	var logs []string
	path := filepath.Join(t.TempDir(), "state.json")
	m := newMatcher(b, &logs)
	m.StatePath = path
	if _, err := m.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	m2 := newMatcher(b, &logs)
	m2.StatePath = path
	rep, _ := m2.Run(context.Background())
	if rep.Unchanged != 2 || len(b.puts) != 1 {
		t.Fatalf("A7: after a restart %+v puts %d", rep, len(b.puts))
	}
	b.front = b.front[1:] // the ferry story left the front
	m2.Run(context.Background())
	if _, ok := m2.state.Stories["/pub/texture/ferry"]; ok {
		t.Fatal("A6: a story that left the window is still in the state")
	}
	for k := range m2.state.Written {
		if strings.HasPrefix(k, "/pub/texture/ferry|") {
			t.Fatal("A6: its written clips are still in the state")
		}
	}
}

func TestA8_TheLoopMatchesWhenTheQueueIsDrainedAndOnTheTimer(t *testing.T) {
	b := &fakeBackend{pending: []PendingEpisode{ep("a"), ep("b"), ep("c")}}
	started := make(chan struct{}) // the pass at the start has looked
	e := &fakeEngine{onRun: func(string) { <-started }}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var mu sync.Mutex
	var storedWhenCalled []int
	cfg := ServeConfig{
		Now:   func() time.Time { return matchNow }, // the timer fires once, at the start
		Logf:  func(string, ...any) {},
		Sleep: func(context.Context, time.Duration) { time.Sleep(time.Millisecond) },
		Match: func(context.Context) error {
			b.mu.Lock()
			n := len(b.put)
			b.mu.Unlock()
			mu.Lock()
			defer mu.Unlock()
			storedWhenCalled = append(storedWhenCalled, n)
			if len(storedWhenCalled) == 1 {
				close(started)
			}
			if n == 3 {
				cancel()
			}
			return nil
		},
	}
	if err := Serve(ctx, b, e, cfg); !errors.Is(err, context.Canceled) {
		t.Fatalf("A8: Serve returned %v", err)
	}
	// Once at the start (the timer), once after the queue drained: never between episodes.
	if len(storedWhenCalled) != 2 || storedWhenCalled[0] != 0 || storedWhenCalled[1] != 3 {
		t.Fatalf("A8: stored at each pass: %v, want [0 3]", storedWhenCalled)
	}
}

// R3. A match pass takes minutes over thousands of transcripts. Failure list:
// it holds up the launch of new transcriptions; a second pass starts while one
// runs; Serve returns while a pass is still running.
func TestR3_ASlowMatchDoesNotHoldUpTranscriptionAndIsNotOverlapped(t *testing.T) {
	b := &fakeBackend{pending: []PendingEpisode{ep("a"), ep("b"), ep("c")}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var mu sync.Mutex
	running, most, calls := 0, 0, 0
	release := make(chan struct{})
	cfg := ServeConfig{
		MatchEvery: time.Nanosecond, // due on every turn of the loop
		Logf:       func(string, ...any) {},
		Sleep:      func(context.Context, time.Duration) { time.Sleep(time.Millisecond) },
		Match: func(context.Context) error {
			mu.Lock()
			calls++
			running++
			most = max(most, running)
			mu.Unlock()
			<-release
			mu.Lock()
			running--
			mu.Unlock()
			return nil
		},
	}
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, b, &fakeEngine{}, cfg) }()
	stored := func() int { b.mu.Lock(); defer b.mu.Unlock(); return len(b.put) }
	for stored() < 3 && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	if n := stored(); n != 3 {
		t.Fatalf("R3: %d of 3 transcripts stored while the match ran", n)
	}
	time.Sleep(20 * time.Millisecond) // the loop turns many times
	cancel()
	select {
	case <-served:
		t.Fatal("R3: Serve returned while a match was running")
	case <-time.After(50 * time.Millisecond):
	}
	mu.Lock()
	if calls != 1 || most != 1 {
		t.Errorf("R3: %d passes, %d at once, want 1 and 1", calls, most)
	}
	mu.Unlock()
	close(release)
	select {
	case <-served:
	case <-time.After(10 * time.Second):
		t.Fatal("R3: Serve did not return after the match ended")
	}
}

// R4. The packed cache must give back exactly what the platform answered.
func TestR4_APackedTranscriptOpensAsItWas(t *testing.T) {
	var p transcriptPacker
	for _, in := range [][]Segment{ferrySpoken(), {{Start: 1.5, End: 2.25, Text: "Café — «oui»."}, {Start: 3, End: 4}}, nil} {
		packed, err := p.pack(in)
		if err != nil {
			t.Fatal(err)
		}
		out, err := packed.segments()
		if err != nil || len(out) != len(in) {
			t.Fatalf("R4: %d segments, %v; want %d", len(out), err, len(in))
		}
		for i := range in {
			if out[i] != (podcastmatch.Segment{Start: in[i].Start, End: in[i].End, Text: in[i].Text}) {
				t.Fatalf("R4: segment %d is %+v, want %+v", i, out[i], in[i])
			}
		}
	}
}

func TestA9_APlatformRefusalIsFinalANetworkFailureIsRetried(t *testing.T) {
	b := newFakeMatch()
	b.putErr = func(ClipIn) error { return &HTTPError{Method: "PUT", Path: "/clips", Status: 400, Body: "refused"} }
	var logs []string
	m := newMatcher(b, &logs)
	rep, _ := m.Run(context.Background())
	if rep.Refused != 1 {
		t.Fatalf("A9: %+v", rep)
	}
	rep, _ = m.Run(context.Background())
	if len(b.puts) != 1 {
		t.Fatalf("A9: a refused clip was sent again (%d puts)", len(b.puts))
	}
	b2 := newFakeMatch()
	b2.putErr = func(ClipIn) error { return fmt.Errorf("network down") }
	m2 := newMatcher(b2, &logs)
	m2.Run(context.Background())
	m2.Run(context.Background())
	if len(b2.puts) != 2 {
		t.Fatalf("A9: a transient failure was not retried (%d puts)", len(b2.puts))
	}
}

func TestA10_TheBackendHasNoModelCall(t *testing.T) {
	// MatchBackend is the whole of what the matcher can reach.
	var _ MatchBackend = (*Client)(nil)
	var _ MatchBackend = (*fakeMatchBackend)(nil)
}

// Review of 5cc739079, written first:
//   B1. a restart with no state file writes again what the server holds, or a
//       fourth clip, or a second clip of an episode the story has;
//   B2. one audio under two feed entries gives two clips;
//   B3. a 401 or 403 marks clips written;
//   B4. the report does not count the requests of the run;
//   B5. the state file defaults to "only for this run".

func TestB1_ARestartWithNoStateDoesNotWriteWhatTheServerHolds(t *testing.T) {
	b := newFakeMatch()
	var logs []string
	if rep, _ := newMatcher(b, &logs).Run(context.Background()); rep.Written != 1 {
		t.Fatalf("first: %+v", rep)
	}
	// A new process, no state, the story's version bumped: the server's clip is the memory.
	b.front[0].LatestRevision = 9
	rep, _ := newMatcher(b, &logs).Run(context.Background())
	if rep.Written != 0 || len(b.puts) != 1 {
		t.Fatalf("B1: wrote again: %+v puts %d", rep, len(b.puts))
	}
}

func TestB1_TheServersSixClipsFillTheStory(t *testing.T) {
	b := newFakeMatch()
	for i := 0; i < 6; i++ {
		b.held = append(b.held, HeldClip{Route: "/pub/texture/ferry", FeedURL: "f", GUID: fmt.Sprintf("other-%d", i), Quote: fmt.Sprintf("something else entirely %d", i)})
	}
	var logs []string
	rep, _ := newMatcher(b, &logs).Run(context.Background())
	if rep.Written != 0 || len(b.puts) != 0 {
		t.Fatalf("B1: a seventh clip: %+v", rep)
	}
}

func TestB1_TheWrittenKeyIsTheServersClipIdentity(t *testing.T) {
	if clipKey("/r", "e", 32.6, 90.4) != clipKey("/r", "e", 32.7, 90.2) ||
		clipKey("/r", "e", 32.4, 90.0) == clipKey("/r", "e", 33.6, 90.0) ||
		clipKey("/r", "e", 32.6, 61.0) == clipKey("/r", "e", 32.6, 130.0) {
		t.Fatal("B1: the key must reflect int(round(start)) and int(round(end))")
	}
}

func TestB2_OneAudioUnderTwoFeedEntriesGivesOneClip(t *testing.T) {
	b := newFakeMatch()
	b.eps[0].EnclosureURL = "https://cdn.example.test/a.mp3?session=1"
	dup := b.eps[0]
	dup.EpisodeID, dup.GUID, dup.EnclosureURL = "ep-dup", "gdup", "https://CDN.example.test/a.mp3?session=2"
	b.eps = append(b.eps, dup)
	b.transcripts["gdup"] = ferrySpoken()
	var logs []string
	rep, _ := newMatcher(b, &logs).Run(context.Background())
	if rep.Written != 1 {
		t.Fatalf("B2: %+v", rep)
	}
}

func TestB3_AnAuthFailureIsNotAContentRefusal(t *testing.T) {
	b := newFakeMatch()
	b.putErr = func(ClipIn) error { return &HTTPError{Method: "PUT", Path: "/clips", Status: 401, Body: "no"} }
	var logs []string
	m := newMatcher(b, &logs)
	rep, _ := m.Run(context.Background())
	if rep.Refused != 0 || rep.Failed != 1 {
		t.Fatalf("B3: %+v", rep)
	}
	m.Run(context.Background())
	if len(b.puts) != 2 {
		t.Fatalf("B3: not retried after an auth failure (%d puts)", len(b.puts))
	}
}

func TestB4_TheReportCountsRequests(t *testing.T) {
	b := newFakeMatch()
	var logs []string
	rep, _ := newMatcher(b, &logs).Run(context.Background())
	// front, episodes, clips read, 31 transcripts (1 + 120 pads: all uncached), clip write
	want := 1 + 1 + 1 + len(b.eps) + 1
	if rep.Requests != want || !strings.Contains(logs[0], fmt.Sprintf("requests %d", want)) {
		t.Fatalf("B4: requests %d want %d; %s", rep.Requests, want, logs[0])
	}
}

func TestB5_TheStateFileHasAStableDefaultBesideTheWorkDir(t *testing.T) {
	if got := DefaultMatchStatePath("/data/work"); got != "/data/match-state.json" {
		t.Fatalf("B5: %q", got)
	}
	if got := DefaultMatchStatePath(""); !strings.HasSuffix(got, "match-state.json") || got == "match-state.json" {
		t.Fatalf("B5: %q", got)
	}
}

// Re-review 02ce8f5e6, written first:
//   C1. the state file is never written when its directory does not exist, and
//       the write error is swallowed;
//   C3. PutClipsEach re-sends every clip after a 401 or 403 on the batch;
//   C4. Requests counts calls to the backend, not HTTP requests.

func TestC1_TheStateFileIsWrittenInAMissingDirectoryAndErrorsAreLogged(t *testing.T) {
	b := newFakeMatch()
	var logs []string
	m := newMatcher(b, &logs)
	m.StatePath = filepath.Join(t.TempDir(), "a", "b", "state.json")
	if _, err := m.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.StatePath); err != nil {
		t.Fatalf("C1: state not written: %v", err)
	}
	// A path that cannot be written is said so.
	file := filepath.Join(t.TempDir(), "plain")
	os.WriteFile(file, []byte("x"), 0o600)
	m2 := newMatcher(newFakeMatch(), &logs)
	m2.StatePath = filepath.Join(file, "state.json")
	logs = nil
	m2.Run(context.Background())
	found := false
	for _, l := range logs {
		found = found || strings.Contains(l, "state not saved")
	}
	if !found {
		t.Fatalf("C1: the write failure was not logged: %v", logs)
	}
}

func TestC3_AnAuthFailureOnABatchIsNotRepeatedPerClip(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	c, err := NewClient(srv.URL, "k")
	if err != nil {
		t.Fatal(err)
	}
	errs := c.PutClipsEach(context.Background(), make([]ClipIn, 50))
	if calls != 1 {
		t.Fatalf("C3: %d requests after a 401 on the batch", calls)
	}
	for _, e := range errs {
		if e == nil {
			t.Fatal("C3: a clip reported stored")
		}
	}
}

func TestC4_TheClientCountsHTTPRequests(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"clips":[]}`)) }))
	defer srv.Close()
	c, _ := NewClient(srv.URL, "k")
	routes := make([]string, 120)
	c.Clips(context.Background(), routes)
	if c.Requests() != 3 {
		t.Fatalf("C4: %d requests for 120 routes, want 3", c.Requests())
	}
}

// AlreadyWritten counts a clip the state remembers writing that the platform
// no longer shows (it fell out of its top three): it is not written again.
func TestAlreadyWrittenIsTheStatesMemoryOfWhatTheServerNoLongerShows(t *testing.T) {
	b := newFakeMatch()
	var logs []string
	path := filepath.Join(t.TempDir(), "s.json")
	m := newMatcher(b, &logs)
	m.StatePath = path
	if rep, _ := m.Run(context.Background()); rep.Written != 1 {
		t.Fatal("setup")
	}
	b.held = nil // the server shows nothing now
	b.front[0].LatestRevision = 7
	m2 := newMatcher(b, &logs)
	m2.StatePath = path
	rep, _ := m2.Run(context.Background())
	if rep.AlreadyWritten != 1 || rep.Written != 0 || len(b.puts) != 1 {
		t.Fatalf("%+v puts %d", rep, len(b.puts))
	}
}

// R1. The matcher asks for only 500 episodes, so most transcribed ones are never
// seen.
type limitRecorder struct {
	*fakeMatchBackend
	limit int
}

func (l *limitRecorder) Episodes(ctx context.Context, since time.Time, limit int) ([]EpisodeInfo, error) {
	l.limit = limit
	return l.fakeMatchBackend.Episodes(ctx, since, limit)
}

func TestR1_TheMatcherAsksForEveryTranscribedEpisode(t *testing.T) {
	b := &limitRecorder{fakeMatchBackend: newFakeMatch()}
	var logs []string
	if _, err := newMatcher(b, &logs).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b.limit <= 500 {
		t.Errorf("R1: asked for %d episodes", b.limit)
	}
}

// R2. The loop's default match cadence leaves new front stories without clips
// for half an hour.
func TestR2_TheDefaultMatchCadenceIsTenMinutes(t *testing.T) {
	c := ServeConfig{Match: func(context.Context) error { return nil }}
	c.defaults()
	if c.MatchEvery != 10*time.Minute {
		t.Fatalf("R2: MatchEvery = %s", c.MatchEvery)
	}
}

// V-Host-1b failure list:
//   V1. Client.Clips still sends limit=200 (truncating 50 routes x 6 clips).
//   V2. Client.PassageHints fails to batch >25 routes, drops window/per_story,
//       fails to map episode_id -> EpisodeKey, or swallows unavailable responses.
//   V3. Matcher.Run ignores PassageHints, fails to rematch when hints arrive,
//       thrashes when hints are unchanged, or poisons storyState when hints fail.

func TestClientClipsRequestsLimit300(t *testing.T) { // V1
	var gotLimit string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotLimit = r.URL.Query().Get("limit")
		w.Write([]byte(`{"clips":[]}`))
	}))
	defer srv.Close()
	c, err := NewClient(srv.URL, "k")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Clips(context.Background(), []string{"/pub/texture/a"}); err != nil {
		t.Fatal(err)
	}
	if gotLimit != "300" {
		t.Fatalf("Clips limit = %q, want 300", gotLimit)
	}
}

func TestClientPassageHintsChunksAndMapsFields(t *testing.T) { // V2
	var batchSizes []int
	var gotSince, gotUntil string
	var gotPerStory int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/platform/operator/podcasts/passage-hints" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var body struct {
			Stories  []string `json:"stories"`
			Since    string   `json:"since"`
			Until    string   `json:"until"`
			PerStory int      `json:"per_story"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		batchSizes = append(batchSizes, len(body.Stories))
		gotSince, gotUntil, gotPerStory = body.Since, body.Until, body.PerStory
		w.Write([]byte(`{"hints":{"` + body.Stories[0] + `":[{"episode_id":"ep-1","ordinal":2,"start_sec":10,"end_sec":42,"first_seg":3,"last_seg":7,"score":0.88}]}}`))
	}))
	defer srv.Close()
	c, err := NewClient(srv.URL, "k")
	if err != nil {
		t.Fatal(err)
	}
	routes := make([]string, 26)
	for i := range routes {
		routes[i] = fmt.Sprintf("/pub/texture/r-%d", i)
	}
	since := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	until := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	got, err := c.PassageHints(context.Background(), routes, since, until, 12)
	if err != nil {
		t.Fatalf("PassageHints: %v", err)
	}
	if len(batchSizes) != 2 || batchSizes[0] != 25 || batchSizes[1] != 1 {
		t.Fatalf("batchSizes = %v, want [25 1]", batchSizes)
	}
	if gotSince != since.Format(time.RFC3339) || gotUntil != until.Format(time.RFC3339) || gotPerStory != 12 {
		t.Fatalf("forwarded params = (%q, %q, %d)", gotSince, gotUntil, gotPerStory)
	}
	if len(got["/pub/texture/r-0"]) != 1 || got["/pub/texture/r-0"][0].EpisodeKey != "ep-1" || got["/pub/texture/r-0"][0].FirstSeg != 3 || got["/pub/texture/r-0"][0].LastSeg != 7 {
		t.Fatalf("mapped hints = %+v", got["/pub/texture/r-0"])
	}
	// Unavailable must return an error so matcher does not persist an empty hint digest.
	unavail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"hints":{},"unavailable":"vectors down"}`))
	}))
	defer unavail.Close()
	c2, _ := NewClient(unavail.URL, "k")
	if _, err := c2.PassageHints(context.Background(), []string{"/pub/texture/a"}, time.Time{}, time.Time{}, 0); err == nil {
		t.Fatal("expected error on unavailable hints response")
	}
}

type hintMatchBackend struct {
	*fakeMatchBackend
	hints        map[string][]podcastmatch.PassageHint
	err          error
	calls        int
	lastSince    time.Time
	lastUntil    time.Time
	lastPerStory int
}

func (h *hintMatchBackend) PassageHints(_ context.Context, _ []string, since, until time.Time, perStory int) (map[string][]podcastmatch.PassageHint, error) {
	h.calls++
	h.lastSince = since
	h.lastUntil = until
	h.lastPerStory = perStory
	if h.err != nil {
		return nil, h.err
	}
	return h.hints, nil
}

func TestMatcherPassageHintsRematchIdempotenceAndDegradation(t *testing.T) { // V3
	b := &hintMatchBackend{
		fakeMatchBackend: newFakeMatch(),
		hints: map[string][]podcastmatch.PassageHint{
			"/pub/texture/ferry": {{EpisodeKey: "ep-1", FirstSeg: 8, LastSeg: 12, StartSec: 56, EndSec: 90.5, Score: 0.91}},
		},
	}
	var logs []string
	statePath := filepath.Join(t.TempDir(), "state.json")
	m := newMatcher(b, &logs)
	m.StatePath = statePath
	// Temporary outage first: runs BM25-only and records the distinct no-hint marker.
	b.err = errors.New("vectors down")
	rep, err := m.Run(context.Background())
	if err != nil {
		t.Fatalf("hints error should degrade, not fail: %v", err)
	}
	if rep.Written != 1 || rep.Hints != 0 {
		t.Fatalf("degraded run = %+v, want Written=1 Hints=0", rep)
	}
	wantUntil := matchNow.Add(-2*time.Hour + m.Params.After).UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
	if !b.lastUntil.Equal(wantUntil) || b.lastPerStory != defaultPassageHintsPerStory {
		t.Fatalf("PassageHints window/perStory = (%s, %s, %d), want until=%s perStory=%d", b.lastSince, b.lastUntil, b.lastPerStory, wantUntil, defaultPassageHintsPerStory)
	}
	foundLog := false
	for _, l := range logs {
		if strings.Contains(l, "passage hints unavailable") {
			foundLog = true
		}
	}
	if !foundLog {
		t.Fatalf("expected degradation log, got %v", logs)
	}

	// Repeated run during the same outage must skip unchanged stories (no CPU thrash).
	repOutage2, err := m.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if repOutage2.Unchanged != 2 || repOutage2.Stories != 0 {
		t.Fatalf("second outage run = %+v, want Unchanged=2 Stories=0", repOutage2)
	}

	// Recovery run with hints restored must rematch because "|hints:..." differs from "|nohints".
	b.err = nil
	rep2, err := m.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Stories != 2 || rep2.Hints != 1 {
		t.Fatalf("recovery run = %+v, want Stories=2 Hints=1", rep2)
	}

	// Third run with identical hints is completely unchanged.
	rep3, err := m.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rep3.Unchanged != 2 || rep3.Stories != 0 {
		t.Fatalf("unchanged run = %+v, want Unchanged=2 Stories=0", rep3)
	}

	// Adding a new hint triggers a rematch for that story only.
	b.hints["/pub/texture/other"] = []podcastmatch.PassageHint{{EpisodeKey: "pad-0", FirstSeg: 8, LastSeg: 10, StartSec: 56, EndSec: 76.5, Score: 0.77}}
	rep4, err := m.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rep4.Stories != 1 || rep4.Unchanged != 1 || rep4.Hints != 1 {
		t.Fatalf("new-hint rematch = %+v, want Stories=1 Unchanged=1 Hints=1", rep4)
	}
}
