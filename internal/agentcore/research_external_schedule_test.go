package agentcore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Background scheduling of external scoring after a Texture commit: the
// commit returns at once, the job has its own deadline and panic guard, one
// evaluation runs at a time per story and further commits coalesce into one
// rerun, no work is admitted once Stop has begun, every timeout/error is
// logged with story and run id and no content, and a failed learning write is
// retried by the next commit because state is derived.
// Failure list, written before the code:
//   - the scheduling call waits for settlement or blocks on a lock;
//   - a panic in a background settlement crashes the process or wedges Wait;
//   - the job ignores its deadline and outlives researchExternalSettleTimeout;
//   - two evaluations run at once for one story, or three commits queue three
//     reruns instead of one;
//   - a learning write failure loses the Cast forever instead of being
//     retried by the next commit;
//   - Schedule admits work after Stop began or touches the store after close;
//   - Wait races an Add or a timeout/error is logged without story/run id or
//     logs packet content.

type blockingCaptureSink struct {
	*ctxSink
	started chan struct{}
}

func (s *blockingCaptureSink) ReadCapture(ctx context.Context, id string, from, max int) (json.RawMessage, error) {
	select {
	case s.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

var _ researchtools.CaptureSink = (*blockingCaptureSink)(nil)

func scheduleTestCast(t *testing.T) (*Runtime, *store.Store, string, string, string) {
	t.Helper()
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-sched-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt, s, owner, computer, doc, "cast-sched", "report-sched", extPacket(extSource{captureID: "cap-sched", uri: "https://example.org/sched"}), true, 1, time.Now().UTC().Add(-20*time.Minute))
	extRevision(t, s, owner, computer, doc, "rev-sched-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute),
		extSource{captureID: "cap-sched", uri: "https://example.org/sched", quote: "q"})
	return rt, s, owner, computer, doc
}

func TestResearchExternalScheduleIsOffPathWithOwnDeadline(t *testing.T) {
	rt, _, owner, computer, doc := scheduleTestCast(t)
	started := make(chan struct{})
	release := make(chan struct{})
	rt.researchExternalRunHook = func(context.Context, string) {
		close(started)
		<-release
	}
	done := make(chan struct{})
	go func() {
		rt.ScheduleResearchExternalScore(owner, computer, doc, "run-offpath")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("ScheduleResearchExternalScore blocked the caller")
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("background settlement never started")
	}
	if got := extOutcomes(t, rt, owner, computer); len(got) != 0 {
		t.Fatalf("outcome written while hook held: %v", extVerdicts(got))
	}
	close(release)
	rt.WaitResearchExternalScores()
	if got := extVerdicts(extOutcomes(t, rt, owner, computer)); strings.Join(got, ",") != "used" {
		t.Fatalf("outcomes after release = %v, want [used]", got)
	}

	// A panic in the job is recovered and does not wedge later work.
	rt2, s2, owner2, computer2, doc2 := extSetup(t)
	base := extRevision(t, s2, owner2, computer2, doc2, "rev-panic-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt2, s2, owner2, computer2, doc2, "cast-panic", "report-panic", extPacket(extSource{captureID: "cap-panic", uri: "https://example.org/panic"}), true, 1, time.Now().UTC().Add(-20*time.Minute))
	extRevision(t, s2, owner2, computer2, doc2, "rev-panic-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute),
		extSource{captureID: "cap-panic", uri: "https://example.org/panic", quote: "q"})
	rt2.researchExternalRunHook = func(context.Context, string) { panic("injected settlement panic") }
	rt2.ScheduleResearchExternalScore(owner2, computer2, doc2, "run-panic")
	wait := make(chan struct{})
	go func() { rt2.WaitResearchExternalScores(); close(wait) }()
	select {
	case <-wait:
	case <-time.After(2 * time.Second):
		t.Fatal("WaitResearchExternalScores wedged after a panicking job")
	}
	if got := extOutcomes(t, rt2, owner2, computer2); len(got) != 0 {
		t.Fatalf("panicking job wrote outcomes: %v", extVerdicts(got))
	}
	rt2.researchExternalRunHook = nil
	rt2.ScheduleResearchExternalScore(owner2, computer2, doc2, "run-panic-retry")
	rt2.WaitResearchExternalScores()
	if got := extVerdicts(extOutcomes(t, rt2, owner2, computer2)); strings.Join(got, ",") != "used" {
		t.Fatalf("after panic cleared outcomes = %v, want [used]", got)
	}

	// The job's own deadline holds even when a capture read hangs until ctx
	// is done; a later evaluation settles the same derived state. The Report
	// and revision capture ids differ so the URL lookup is required (R6).
	rt3, s3, owner3, computer3, doc3 := extSetup(t)
	base3 := extRevision(t, s3, owner3, computer3, doc3, "rev-dl-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt3, s3, owner3, computer3, doc3, "cast-dl", "report-dl", extPacket(extSource{captureID: "cap-dl-report"}), true, 1, time.Now().UTC().Add(-20*time.Minute))
	extRevision(t, s3, owner3, computer3, doc3, "rev-dl-1", base3.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute),
		extSource{captureID: "cap-dl-revision", uri: "https://example.org/dl"})
	blocking := &blockingCaptureSink{ctxSink: &ctxSink{urls: map[string]string{"cap-dl-report": "https://example.org/dl"}}, started: make(chan struct{}, 1)}
	rt3.researchDeps = &researchtools.Dependencies{Captures: blocking}
	prevTimeout := researchExternalSettleTimeout
	researchExternalSettleTimeout = 80 * time.Millisecond
	defer func() { researchExternalSettleTimeout = prevTimeout }()
	rt3.ScheduleResearchExternalScore(owner3, computer3, doc3, "run-deadline")
	wait3 := make(chan struct{})
	go func() { rt3.WaitResearchExternalScores(); close(wait3) }()
	select {
	case <-wait3:
	case <-time.After(2 * time.Second):
		t.Fatal("settlement outlived its own deadline")
	}
	select {
	case <-blocking.started:
	default:
		t.Fatal("blocking capture read was not reached; test did not exercise the deadline")
	}
	if got := extOutcomes(t, rt3, owner3, computer3); len(got) != 0 {
		t.Fatalf("timed out settlement wrote an outcome: %v", extVerdicts(got))
	}
	researchExternalSettleTimeout = prevTimeout
	rt3.researchDeps = &researchtools.Dependencies{Captures: &ctxSink{urls: map[string]string{"cap-dl-report": "https://example.org/dl"}}}
	rt3.ScheduleResearchExternalScore(owner3, computer3, doc3, "run-deadline-retry")
	rt3.WaitResearchExternalScores()
	if got := extVerdicts(extOutcomes(t, rt3, owner3, computer3)); strings.Join(got, ",") != "used" {
		t.Fatalf("after deadline retry outcomes = %v, want [used]", got)
	}
}

func TestResearchExternalCoalescesCommitsPerStoryOneAtATime(t *testing.T) {
	rt, _, owner, computer, doc := scheduleTestCast(t)
	var calls int32
	var concurrent int32
	started := make(chan struct{})
	release := make(chan struct{})
	rt.researchExternalRunHook = func(context.Context, string) {
		if atomic.AddInt32(&concurrent, 1) != 1 {
			t.Errorf("two evaluations ran at once for one story")
		}
		defer atomic.AddInt32(&concurrent, -1)
		if atomic.AddInt32(&calls, 1) == 1 {
			close(started)
			<-release
		}
	}
	rt.ScheduleResearchExternalScore(owner, computer, doc, "run-c1")
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first evaluation did not start")
	}
	rt.ScheduleResearchExternalScore(owner, computer, doc, "run-c2")
	rt.ScheduleResearchExternalScore(owner, computer, doc, "run-c3")
	rt.ScheduleResearchExternalScore(owner, computer, doc, "run-c4")
	close(release)
	rt.WaitResearchExternalScores()
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("evaluations = %d, want 2 (first plus one coalesced rerun)", got)
	}
	if got := extVerdicts(extOutcomes(t, rt, owner, computer)); strings.Join(got, ",") != "used" {
		t.Fatalf("outcomes = %v, want [used]", got)
	}
}

func TestResearchExternalLearningWriteFailureIsRetriedByNextCommit(t *testing.T) {
	rt, _, owner, computer, doc := scheduleTestCast(t)
	failed := false
	rt.routerLearningWriteFail = func(recordID string) error {
		if strings.Contains(recordID, "research-external:") {
			failed = true
			return fmt.Errorf("learning store unavailable")
		}
		return nil
	}
	rt.ScheduleResearchExternalScore(owner, computer, doc, "run-write-fail")
	rt.WaitResearchExternalScores()
	if !failed {
		t.Fatal("test did not exercise the external learning write failure")
	}
	if got := extOutcomes(t, rt, owner, computer); len(got) != 0 {
		t.Fatalf("failed write wrote an outcome: %v", extVerdicts(got))
	}
	rt.routerLearningWriteFail = nil
	rt.ScheduleResearchExternalScore(owner, computer, doc, "run-write-retry")
	rt.WaitResearchExternalScores()
	if got := extVerdicts(extOutcomes(t, rt, owner, computer)); strings.Join(got, ",") != "used" {
		t.Fatalf("retry outcomes = %v, want [used]", got)
	}
}

func TestResearchExternalStopRejectsNewWorkAndWaitDoesNotRaceSchedule(t *testing.T) {
	rt, s, owner, computer, doc := scheduleTestCast(t)
	// Stop begins: no new evaluation is admitted, and Stop waits for the
	// in-flight one instead of letting it touch the store after close.
	entered := make(chan struct{})
	cancelled := make(chan struct{})
	rt.researchExternalRunHook = func(ctx context.Context, _ string) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
	}
	rt.ScheduleResearchExternalScore(owner, computer, doc, "run-stop")
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight evaluation did not start")
	}
	stopDone := make(chan struct{})
	go func() {
		rt.Stop()
		close(stopDone)
	}()
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not cancel the in-flight evaluation")
	}
	select {
	case <-stopDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not wait for the external evaluation to finish")
	}
	rt.researchExternalRunHook = nil
	// After Store close a scheduling call must not use the store or panic.
	if err := s.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	rt.ScheduleResearchExternalScore(owner, computer, doc, "run-after-close")
	rt.WaitResearchExternalScores()
}

func TestResearchExternalWaitConcurrentWithSchedule(t *testing.T) {
	rt, _, owner, computer, doc := scheduleTestCast(t)
	rt.researchExternalRunHook = func(context.Context, string) {}
	done := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			rt.WaitResearchExternalScores()
		}
		close(done)
	}()
	for i := 0; i < 50; i++ {
		rt.ScheduleResearchExternalScore(owner, computer, doc, fmt.Sprintf("run-wait-%d", i))
	}
	rt.WaitResearchExternalScores()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("WaitResearchExternalScores did not return")
	}
	if got := extVerdicts(extOutcomes(t, rt, owner, computer)); strings.Join(got, ",") != "used" {
		t.Fatalf("outcomes = %v, want [used]", got)
	}
}

func TestResearchExternalLogsTimeoutAndErrorWithStoryAndRunIDNoContent(t *testing.T) {
	rt, s, owner, computer, doc := extSetup(t)
	base := extRevision(t, s, owner, computer, doc, "rev-log-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	const secret = "ZEBRAQUARTZ"
	raw := extPacket(extSource{captureID: "cap-secret", uri: "https://secret.example/" + secret})
	extCastReport(t, rt, s, owner, computer, doc, "cast-log", "report-log", raw, true, 1, time.Now().UTC().Add(-20*time.Minute))
	extRevision(t, s, owner, computer, doc, "rev-log-1", base.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute),
		extSource{captureID: "cap-secret", uri: "https://secret.example/" + secret, quote: secret})
	var buf bytes.Buffer
	prevOut := log.Writer()
	prevFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() { log.SetOutput(prevOut); log.SetFlags(prevFlags) }()

	rt.routerLearningWriteFail = func(recordID string) error {
		if strings.Contains(recordID, "research-external:") {
			return fmt.Errorf("learning store unavailable")
		}
		return nil
	}
	rt.ScheduleResearchExternalScore(owner, computer, doc, "run-log-error")
	rt.WaitResearchExternalScores()
	rt.routerLearningWriteFail = nil
	if text := buf.String(); !strings.Contains(text, "story="+doc) || !strings.Contains(text, "run=run-log-error") {
		t.Fatalf("error log lacks story/run id: %q", text)
	} else if strings.Contains(text, secret) || strings.Contains(text, "secret.example") {
		t.Fatalf("error log contains packet content: %q", text)
	}
	buf.Reset()
	prevTimeout := researchExternalSettleTimeout
	researchExternalSettleTimeout = 60 * time.Millisecond
	defer func() { researchExternalSettleTimeout = prevTimeout }()
	// A blocking capture lookup forces the job's own timeout.
	rt.researchDeps = &researchtools.Dependencies{Captures: &blockingCaptureSink{ctxSink: &ctxSink{urls: map[string]string{}}, started: make(chan struct{}, 1)}}
	// Different capture ids so the URL lookup is needed and blocks.
	rt2, s2, owner2, computer2, doc2 := extSetup(t)
	base2 := extRevision(t, s2, owner2, computer2, doc2, "rev-log2-base", "", types.AuthorUser, time.Now().UTC().Add(-30*time.Minute))
	extCastReport(t, rt2, s2, owner2, computer2, doc2, "cast-log2", "report-log2", extPacket(extSource{captureID: "cap-log2-a"}), true, 1, time.Now().UTC().Add(-20*time.Minute))
	extRevision(t, s2, owner2, computer2, doc2, "rev-log2-1", base2.RevisionID, types.AuthorAppAgent, time.Now().UTC().Add(-10*time.Minute),
		extSource{captureID: "cap-log2-b"})
	rt2.researchDeps = &researchtools.Dependencies{Captures: &blockingCaptureSink{ctxSink: &ctxSink{urls: map[string]string{}}, started: make(chan struct{}, 1)}}
	rt2.ScheduleResearchExternalScore(owner2, computer2, doc2, "run-log-timeout")
	rt2.WaitResearchExternalScores()
	if text := buf.String(); !strings.Contains(text, "story="+doc2) || !strings.Contains(text, "run=run-log-timeout") || !strings.Contains(strings.ToLower(text), "deadline") && !strings.Contains(strings.ToLower(text), "timeout") && !strings.Contains(strings.ToLower(text), "canceled") {
		t.Fatalf("timeout log lacks story/run id or timeout: %q", text)
	}
}
