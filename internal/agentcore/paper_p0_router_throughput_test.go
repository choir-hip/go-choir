package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/jevbudget"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/search"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Failure list for docs/problems/paper-throughput-bottlenecks-and-health-
// stalls-2026-12-23.md, written before the fixes:
//
//	B1  a large chunk that fills the request budget offers zero active stories
//	    (stories_offered=0 stories_left_out=60), so duplicate-story matching is
//	    bypassed;
//	A1  the event layer holds idx.mu across the Jev network call, blocking the
//	    event-summary reader for the length of the model call;
//	A2  routing N parked events writes one inbox commit per learning record
//	    (2N commits) instead of batching the no-side-effect action pairs;
//	C1  a valid scheduled single-origin external capture must not be parked
//	    not_promising (hasScheduled), while an aggregator/social URL contributes
//	    no origin and a research-only event parks not_promising; Law L9 stays
//	    strict;
//	D1  a burst of Texture read_capture calls in one run enqueues one score job
//	    per read and fills the 64-slot score queue, dropping jobs.

func TestEventStoryBudgetReservedWhenChunkFillsRequest(t *testing.T) {
	idx := &eventIndex{events: map[string]*eventView{}, byCapture: map[string]string{}}
	now := time.Now().UTC()
	longStory := strings.Repeat("harbor inspection report ", 40)
	var stories []storyCandidate
	for i := 0; i < eventStoryCandidates; i++ {
		stories = append(stories, storyCandidate{
			DocID: fmt.Sprintf("doc-%d", i), Headline: longStory,
			MainPoint: longStory, Lede: longStory, Updated: now,
		})
	}
	// A chunk that fills the vendor request on its own: the old code stopped
	// dropping there and offered zero stories.
	long := strings.Repeat("A long summary sentence about the matter. ", 200)
	var chunk []eventInput
	for i := 0; ; i++ {
		next := append(chunk, capItem(fmt.Sprintf("b%d", i), fmt.Sprintf("Harbor report %d", i), "https://www.bbc.co.uk/news/b", long))
		state, questions, _ := eventBuildChunk(idx, nil, next, now)
		if !jevbudget.Fits(state, questions) {
			break
		}
		chunk = next
	}
	if len(chunk) < 8 {
		t.Fatalf("fixture chunk too small: %d", len(chunk))
	}
	var check func(part []eventInput)
	check = func(part []eventInput) {
		t.Helper()
		state, questions, alias, _, split := eventPrepareChunk(idx, nil, part, now, stories)
		if split {
			if len(part) <= 1 {
				t.Fatalf("a single capture %d still cannot offer a story", len(part))
			}
			half := len(part) / 2
			check(part[:half])
			check(part[half:])
			return
		}
		if !jevbudget.Fits(state, questions) {
			t.Fatalf("limit=%q; offering stories must not cross the vendor limit", jevbudget.Limit(state, questions))
		}
		if len(alias.stories) == 0 {
			t.Fatalf("stories_offered=0 for a full chunk of %d captures; active-story matching was starved", len(part))
		}
		if questions["k1_story"] == nil {
			t.Fatal("no story question was built despite offered stories")
		}
		if len(alias.stories) > len(stories) {
			t.Fatalf("offered %d stories, more than the %d candidates", len(alias.stories), len(stories))
		}
	}
	check(chunk)
}

// A judge that blocks until released, to prove the event-layer index readers
// do not wait behind a network call.
type blockingEventJudge struct {
	inner   *eventJudge
	mu      sync.Mutex
	start   chan struct{}
	release chan struct{}
	once    sync.Once
}

func (j *blockingEventJudge) Judge(ctx context.Context, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	j.once.Do(func() { close(j.start) })
	select {
	case <-j.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return j.inner.Judge(ctx, state, questions)
}

func TestEventLayerIndexReadableDuringJevCall(t *testing.T) {
	ctx := context.Background()
	judge := &blockingEventJudge{
		inner:   &eventJudge{answers: map[string]eventAnswer{}},
		start:   make(chan struct{}),
		release: make(chan struct{}),
	}
	rt, owner, computer := eventRuntime(t, judge.inner)
	rt.SetCandidateJudge(judge)
	// Warm the index so the reader measures only lock contention.
	if _, ok := rt.eventSummary(ctx, owner, computer, "missing"); ok {
		t.Fatal("unexpected event")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = rt.resolveEvents(ctx, owner, computer, []eventInput{
			capItem("slow", "Slow judge capture", "https://www.bbc.co.uk/news/slow", ""),
		})
	}()
	select {
	case <-judge.start:
	case <-time.After(3 * time.Second):
		t.Fatal("judge was never called")
	}
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		_, _ = rt.eventSummary(ctx, owner, computer, "missing")
	}()
	select {
	case <-readDone:
	case <-time.After(300 * time.Millisecond):
		close(judge.release)
		t.Fatal("eventSummary blocked on idx.mu during the Jev network call")
	}
	close(judge.release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("flush did not finish after the judge was released")
	}
}

func TestCaptureRouterBatchesParkLearningCommits(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	// No search client: each scheduled single-origin event parks.
	rt.researchDeps = nil
	const n = 24
	var inputs []eventInput
	for i := 0; i < n; i++ {
		inputs = append(inputs, capItem(fmt.Sprintf("bp%d", i), fmt.Sprintf("Parked report %d", i), fmt.Sprintf("https://p%d.example.com/x", i), ""))
	}
	before := rt.store.InboxCommitsWritten()
	if _, err := rt.resolveEvents(ctx, owner, computer, inputs); err != nil {
		t.Fatal(err)
	}
	after := rt.store.InboxCommitsWritten()
	if delta := after - before; delta > 3 {
		t.Fatalf("routing %d parked events wrote %d inbox commits; want the learning pairs in one batch", n, delta)
	}
	recs := routerLearningRecords(t, rt, owner, computer)
	if len(recs) < 2*n {
		t.Fatalf("learning records = %d; want at least %d forecast+outcome records", len(recs), 2*n)
	}
	// The cache still reflects the committed outcomes.
	snap, err := rt.routerLearningSnapshot(ctx, owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	if snap.counts.P0Trials < n {
		t.Fatalf("p0 trials after %d scheduled parks = %d; want at least %d", n, snap.counts.P0Trials, n)
	}
}

func TestCaptureRouterOriginAndScheduledClassification(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	t.Run("scheduled external single-origin is searchable, not not_promising", func(t *testing.T) {
		view := eventShadowView{
			EventID: "ev-scheduled", Headline: "Harbor strike ends",
			Origins:        map[string]bool{"bbc.com": true},
			Publishers:     map[string]bool{"bbc.com": true},
			Members:        []store.EventMembership{{CaptureID: "c-sched", URL: "https://www.bbc.co.uk/news/1", Outlet: "bbc.com"}},
			CountedMembers: 1,
		}
		d, err := rt.evaluateCaptureRoute(ctx, owner, computer, view, routerPosteriorCounts{}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if d.Action != captureRoutePark || d.Reason != "search_unavailable_fail_closed" {
			t.Fatalf("scheduled origin=1 without a search client = %s/%s; want park/search_unavailable_fail_closed", d.Action, d.Reason)
		}
	})
	t.Run("research-only origin=1 parks not_promising", func(t *testing.T) {
		view := eventShadowView{
			EventID: "ev-research", Headline: "Background page",
			Origins:        map[string]bool{"securelist.com": true},
			Publishers:     map[string]bool{"securelist.com": true},
			Members:        []store.EventMembership{{CaptureID: "c-research", URL: "https://securelist.com/page", Outlet: "securelist.com", Research: true}},
			CountedMembers: 1,
		}
		d, err := rt.evaluateCaptureRoute(ctx, owner, computer, view, routerPosteriorCounts{}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if d.Action != captureRoutePark || d.Reason != "not_promising" {
			t.Fatalf("research-only origin=1 = %s/%s; want park/not_promising", d.Action, d.Reason)
		}
	})
	t.Run("social and aggregator lead has zero origins", func(t *testing.T) {
		for _, rawURL := range []string{
			"https://bsky.app/profile/reuters.com/post/abc",
			"https://pubeurope.com/@fr/117832109549757343",
			"https://news.ycombinator.com/item?id=1",
			"https://choir.news/pub/texture/story/v1",
		} {
			m := store.EventMembership{CaptureID: "c-social", URL: rawURL}
			if pub, origin := eventMembershipCountedOrigin(m); pub != "" || origin != "" {
				t.Fatalf("strict Law L9 counted %q as publisher %q origin %q", rawURL, pub, origin)
			}
		}
	})
}

func TestWMCaptureReadBurstCoalescesScoreJobsWithoutDrops(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	owner, computer := "owner-wm-coalesce", "comp-wm-coalesce"
	runID := "run-texture-coalesce"
	exec := wmCaptureTestExec(owner, computer, runID, agentprofile.Texture, "texture:story-coalesce")

	started := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	jobs, items := 0, 0
	var once sync.Once
	rt.wmCaptureWork.runJob = func(_ context.Context, job wmCaptureJob) error {
		if job.kind != wmCaptureJobScore {
			return nil
		}
		once.Do(func() {
			close(started)
			<-release
		})
		mu.Lock()
		jobs++
		items += len(job.scoreItems)
		mu.Unlock()
		return nil
	}
	read := func(id string) {
		payload, _ := json.Marshal(yaegikernel.ReadCapturePayload{CaptureID: id, FromBlock: 0})
		out, _ := json.Marshal(map[string]any{
			"capture_id": id,
			"owner_id":   owner,
			"body":       "Full raw capture text for the coalescing test on " + id + ".",
			"blocks":     []map[string]any{{"id": "b1", "text": "Full raw capture text for the coalescing test on " + id + "."}},
			"labels":     []string{types.LabelWorldUntrusted},
		})
		rt.observeCaptureEgressWorldMachine(ctx, agentprofile.Texture, exec, yaegikernel.ActionReadCapture, payload, out)
	}

	const reads = 100
	read("cap-coalesce-000")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("score worker never started")
	}
	for i := 1; i < reads; i++ {
		read(fmt.Sprintf("cap-coalesce-%03d", i))
	}
	close(release)
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue: %v", err)
	}
	stats := rt.WMCaptureQueueStats()
	if stats.ScoreDropped != 0 {
		t.Fatalf("score drops during a %d-read burst = %d; want 0", reads, stats.ScoreDropped)
	}
	mu.Lock()
	gotJobs, gotItems := jobs, items
	mu.Unlock()
	maxJobs := 1 + (reads-1+wmCaptureMaxScorePerCall-1)/wmCaptureMaxScorePerCall
	if gotJobs > maxJobs {
		t.Fatalf("score jobs = %d for %d reads in one run; want at most %d coalesced jobs", gotJobs, reads, maxJobs)
	}
	if gotItems != reads {
		t.Fatalf("scored items = %d; want every %d read", gotItems, reads)
	}
}

func TestCaptureRouterTentativeJoinDoesNotRerouteSettledEvent(t *testing.T) {
	ctx := context.Background()
	judge := &eventJudge{answers: map[string]eventAnswer{}}
	rt, owner, computer := eventRuntime(t, judge)
	// Step 1: single-source event parks while search is unavailable.
	rt.researchDeps = nil
	if _, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("t1", "Port authority opens new lock", "https://www.bbc.co.uk/news/port-1", ""),
	}); err != nil {
		t.Fatal(err)
	}
	evID := eventID(computer, "t1")
	recsBefore := routerLearningRecords(t, rt, owner, computer)
	if len(recsBefore) != 2 {
		t.Fatalf("learning records after initial park = %d; want 2", len(recsBefore))
	}

	// Step 2: search becomes available, and a second capture joins ONLY
	// tentatively (p=0.70, between tentative and join thresholds). Because
	// tentative members do not alter eventMembershipFingerprint, the event's
	// routing generation is already settled and must not re-route or search.
	client := &routerSearchClient{results: []search.Result{
		{Title: "Reuters confirms new lock", URL: "https://www.reuters.com/world/port-lock", Snippet: "Confirmed."},
	}}
	rt.researchDeps = &researchtools.Dependencies{
		Search:   client,
		Captures: newRouterCaptureSink(),
		HTTP:     routerPageHTTP("Reuters confirms new lock", "Full Reuters report on the port authority lock."),
	}
	judge.answers["Possible related maritime note"] = eventAnswer{target: "Port authority opens new lock", p: 0.70}
	report, err := rt.resolveEvents(ctx, owner, computer, []eventInput{
		capItem("t2", "Possible related maritime note", "https://apnews.com/article/port-note", ""),
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Tentative != 1 {
		t.Fatalf("tentative joins = %d; want 1", report.Tentative)
	}
	if got := client.callCount(); got != 0 {
		t.Fatalf("tentative join re-routed settled event %s and ran %d search(es); want 0", evID, got)
	}
	attempts, err := rt.CorroborationAttempts(ctx, owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 0 {
		t.Fatalf("corroboration attempts after tentative join = %d; want 0", len(attempts))
	}
	// Step 3: queueCaptureRouteRetry must clear Fresh so a retried event never
	// bypasses routerEventDispositionTerminal.
	rt.queueCaptureRouteRetry(owner, computer, eventShadowView{EventID: evID, Fresh: true})
	retries := rt.takeCaptureRouteRetries(owner, computer)
	if retries[evID].Fresh {
		t.Fatal("queueCaptureRouteRetry kept Fresh=true; want Fresh=false")
	}
}
