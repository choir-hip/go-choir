package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// World Machine capture worker queue priority and eligibility (2026-12-22).
// Ways it can fail, written before the code:
//  1. A management_task or management read of up to 200 corpus captures
//     (32 score inputs per call) enqueues score jobs and floods the shared
//     64-slot capture worker queue, dropping ingest and legitimate Texture
//     score jobs.
//  2. A non-story desk (research child or app desk) raw corpus read enqueues
//     score jobs it should never own.
//  3. Repeated raw reads of the same capture in one run enqueue duplicate
//     score jobs for the same (runID, captureID).
//  4. A burst of score jobs fills the shared queue and drops an ingest job,
//     or executes ahead of ingest jobs already queued.

func wmCorpusTextsResponse(ownerID string, n int, prefix string) json.RawMessage {
	texts := make([]map[string]any, n)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("%s-%03d", prefix, i)
		texts[i] = map[string]any{
			"capture_id": id,
			"body":       fmt.Sprintf("Full raw capture text for %s from independent reporting on the event.", id),
			"blocks":     []map[string]any{{"id": "b1", "text": "Full raw capture text from independent reporting on the event."}},
			"labels":     []string{types.LabelWorldUntrusted},
		}
	}
	out, _ := json.Marshal(map[string]any{"texts": texts})
	return out
}

func TestWMCaptureManagementAndNonStoryReadsEnqueueNoScoreJobs(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm-queue-elig", "comp-wm-queue-elig"

	var mu sync.Mutex
	scoreJobs, totalJobs := 0, 0
	rt.wmCaptureWork.runJob = func(_ context.Context, job wmCaptureJob) error {
		mu.Lock()
		totalJobs++
		if job.kind == wmCaptureJobScore {
			scoreJobs++
		}
		mu.Unlock()
		return nil
	}

	textsOut := wmCorpusTextsResponse(owner, 40, "cap-flood")
	textsPayload := json.RawMessage(`{"ids":["cap-flood-000"]}`)
	readPayload := json.RawMessage(`{"capture_id":"cap-flood-read","from_block":0}`)
	readOut, _ := json.Marshal(map[string]any{
		"capture_id": "cap-flood-read",
		"owner_id":   owner,
		"body":       "Full raw capture text for management_task read flooding check.",
		"blocks":     []map[string]any{{"id": "b1", "text": "Full raw capture text for management_task read flooding check."}},
		"labels":     []string{types.LabelWorldUntrusted},
	})

	cases := []struct {
		name     string
		deskRole string
		profile  string
		agentID  string
		action   yaegikernel.BrokerAction
		payload  json.RawMessage
		out      json.RawMessage
	}{
		{"management_task corpus_texts", agentprofile.ManagementTask, agentprofile.Management, "management-task:task-1", yaegikernel.ActionCorpusTexts, textsPayload, textsOut},
		{"management_task read_capture", agentprofile.ManagementTask, agentprofile.Management, "management-task:task-2", yaegikernel.ActionReadCapture, readPayload, readOut},
		{"management corpus_texts", agentprofile.Management, agentprofile.Management, "management:" + owner, yaegikernel.ActionCorpusTexts, textsPayload, textsOut},
		{"research_web corpus_texts", deskmanifest.ResearchWeb, deskmanifest.ResearchWeb, "research_web:child-1", yaegikernel.ActionCorpusTexts, textsPayload, textsOut},
		{"app desk read_capture", "app:notes", "app:notes", "app:notes:agent-1", yaegikernel.ActionReadCapture, readPayload, readOut},
	}
	for i, tc := range cases {
		runID := fmt.Sprintf("run-no-score-%d", i)
		exec := wmCaptureTestExec(owner, computer, runID, tc.profile, tc.agentID)
		exec.Role = tc.deskRole
		rt.observeCaptureEgressWorldMachine(ctx, tc.deskRole, exec, tc.action, tc.payload, tc.out)
	}
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue: %v", err)
	}
	mu.Lock()
	gotJobs, gotScore := totalJobs, scoreJobs
	mu.Unlock()
	if gotJobs != 0 || gotScore != 0 {
		t.Fatalf("ineligible desk reads enqueued jobs: score=%d total=%d, want 0/0", gotScore, gotJobs)
	}
	if stats := rt.WMCaptureQueueStats(); stats.ScoreEnqueued != 0 || stats.ScoreDropped != 0 || stats.IngestEnqueued != 0 || stats.IngestDropped != 0 {
		t.Fatalf("ineligible reads changed queue counters: %+v", stats)
	}
}

func TestWMCaptureTextureReadDedupesScoreJobsPerRunAndCapture(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-wm-queue-dedup", "comp-wm-queue-dedup"
	exec := wmCaptureTestExec(owner, computer, "run-tex-dedup", agentprofile.Texture, "texture:story-dedup")

	var mu sync.Mutex
	var scoreJobs []wmCaptureJob
	rt.wmCaptureWork.runJob = func(_ context.Context, job wmCaptureJob) error {
		if job.kind == wmCaptureJobScore {
			mu.Lock()
			scoreJobs = append(scoreJobs, job)
			mu.Unlock()
		}
		return nil
	}

	readPayload, _ := json.Marshal(yaegikernel.ReadCapturePayload{CaptureID: "cap-dedup-1", FromBlock: 0})
	readOut, _ := json.Marshal(map[string]any{
		"capture_id": "cap-dedup-1",
		"owner_id":   owner,
		"body":       "Full raw capture text read repeatedly in one run.",
		"blocks":     []map[string]any{{"id": "b1", "text": "Full raw capture text read repeatedly in one run."}},
		"labels":     []string{types.LabelWorldUntrusted},
	})
	for i := 0; i < 3; i++ {
		rt.observeCaptureEgressWorldMachine(ctx, agentprofile.Texture, exec, yaegikernel.ActionReadCapture, readPayload, readOut)
	}
	corpusOut, _ := json.Marshal(map[string]any{"texts": []map[string]any{{
		"capture_id": "cap-dedup-1",
		"body":       "Full raw capture text read repeatedly in one run.",
		"blocks":     []map[string]any{{"id": "b1", "text": "Full raw capture text read repeatedly in one run."}},
		"labels":     []string{types.LabelWorldUntrusted},
	}}})
	rt.observeCaptureEgressWorldMachine(ctx, agentprofile.Texture, exec, yaegikernel.ActionCorpusTexts, readPayload, corpusOut)
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue first: %v", err)
	}
	mu.Lock()
	gotFirst := len(scoreJobs)
	var firstItems []string
	if gotFirst > 0 {
		for _, it := range scoreJobs[0].scoreItems {
			firstItems = append(firstItems, it.CaptureID)
		}
	}
	mu.Unlock()
	if gotFirst != 1 {
		t.Fatalf("repeated reads of one capture in one run enqueued %d score jobs, want 1", gotFirst)
	}
	if len(firstItems) != 1 || firstItems[0] != "cap-dedup-1" {
		t.Fatalf("first score job items = %v, want exactly cap-dedup-1", firstItems)
	}

	// A distinct capture in the same run is not suppressed.
	readOut2, _ := json.Marshal(map[string]any{
		"capture_id": "cap-dedup-2",
		"owner_id":   owner,
		"body":       "Distinct full raw capture text.",
		"blocks":     []map[string]any{{"id": "b1", "text": "Distinct full raw capture text."}},
		"labels":     []string{types.LabelWorldUntrusted},
	})
	payload2, _ := json.Marshal(yaegikernel.ReadCapturePayload{CaptureID: "cap-dedup-2", FromBlock: 0})
	rt.observeCaptureEgressWorldMachine(ctx, agentprofile.Texture, exec, yaegikernel.ActionReadCapture, payload2, readOut2)
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue second: %v", err)
	}
	mu.Lock()
	gotSecond := len(scoreJobs)
	mu.Unlock()
	if gotSecond != 2 {
		t.Fatalf("distinct capture in same run did not enqueue a second score job: got %d", gotSecond)
	}
}

func TestWMCaptureIngestJobsOutrankScoreBurstsAndAreNeverDropped(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var mu sync.Mutex
	var order []wmCaptureJobKind
	firstStarted := make(chan struct{})
	release := make(chan struct{})
	var firstOnce sync.Once
	rt.wmCaptureWork.runJob = func(_ context.Context, job wmCaptureJob) error {
		mu.Lock()
		order = append(order, job.kind)
		mu.Unlock()
		firstOnce.Do(func() {
			close(firstStarted)
			<-release
		})
		return nil
	}
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()

	if !rt.enqueueWMCaptureJob(wmCaptureJob{kind: wmCaptureJobIngest, ownerID: "owner-wm-queue-prio", computerID: "comp-wm-queue-prio"}) {
		t.Fatal("first ingest job refused")
	}
	select {
	case <-firstStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("worker never started first ingest job")
	}
	for i := 0; i < wmCaptureQueueCapacity; i++ {
		if !rt.enqueueWMCaptureJob(wmCaptureJob{
			kind: wmCaptureJobScore, ownerID: "owner-wm-queue-prio", computerID: "comp-wm-queue-prio",
			runID: fmt.Sprintf("run-burst-%d", i),
		}) {
			t.Fatalf("score job %d of burst refused", i)
		}
	}
	// One extra score job may be dropped by the score queue bound; it must
	// never displace or drop an ingest job.
	rt.enqueueWMCaptureJob(wmCaptureJob{kind: wmCaptureJobScore, ownerID: "owner-wm-queue-prio", computerID: "comp-wm-queue-prio"})
	if !rt.enqueueWMCaptureJob(wmCaptureJob{kind: wmCaptureJobIngest, ownerID: "owner-wm-queue-prio", computerID: "comp-wm-queue-prio"}) {
		close(release)
		released = true
		t.Fatal("ingest job dropped while score queue was full")
	}
	close(release)
	released = true

	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue: %v", err)
	}
	mu.Lock()
	got := append([]wmCaptureJobKind(nil), order...)
	mu.Unlock()
	if len(got) != 1+1+wmCaptureQueueCapacity {
		t.Fatalf("ran %d jobs, want first ingest + prioritized ingest + %d score jobs", len(got), wmCaptureQueueCapacity)
	}
	if got[0] != wmCaptureJobIngest || got[1] != wmCaptureJobIngest {
		t.Fatalf("job order starts %v, want ingest then the queued ingest ahead of every score job", got[:2])
	}
	for i, kind := range got[2:] {
		if kind != wmCaptureJobScore {
			t.Fatalf("job %d after prioritized ingest is %v, want score", i+2, kind)
		}
	}
	stats := rt.WMCaptureQueueStats()
	if stats.IngestEnqueued != 2 || stats.IngestDropped != 0 || stats.IngestQueued != 0 {
		t.Fatalf("ingest counters = %+v, want enqueued=2 dropped=0 queued=0", stats)
	}
	if stats.ScoreEnqueued != wmCaptureQueueCapacity || stats.ScoreDropped != 1 || stats.ScoreQueued != 0 {
		t.Fatalf("score counters = %+v, want enqueued=%d dropped=1 queued=0", stats, wmCaptureQueueCapacity)
	}
}
