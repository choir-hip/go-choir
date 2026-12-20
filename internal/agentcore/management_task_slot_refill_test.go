package agentcore

import (
	"bytes"
	"context"
	"log"
	"regexp"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list (docs/problems/management-task-queue-backlog-2026-12-20.md; the
// paper's queue held 2,780 tasks, 2.7 days old, with 3.07 of 4 slots busy):
// S1 a task's run ends and its slot stays idle until the durable start wake
// crosses the shared wake sweep, which waited 1 to 4 minutes on the paper;
// S2 the default K is 4, below the 4.9 slots the paper's arrivals (27 tasks
// an hour) times its cost (648 slot-seconds a task) need: provideriface's
// config test and the task lane test in actorruntime;
// S3 the queue line does not say how many captures wait, so whether the queue
// is tiny tasks or full ones is read from nothing.

// TestARunsEndStartsTheNextQueuedTaskAtOnce (S1): with no starter call and no
// wake delivered, the end of the running task's run starts the oldest queued
// task. The durable wake the closure mints stays, as the backstop.
func TestARunsEndStartsTheNextQueuedTaskAtOnce(t *testing.T) {
	f, queued, gate := queueFixture(t, "owner-task-refill", 3)
	defer close(gate)
	ctx := context.Background()
	f.rt.managementTaskRefillOff = false

	rec, err := f.rt.startQueuedManagementTasks(ctx, f.owner, f.computer)
	if err != nil || rec == nil {
		t.Fatalf("starter: %v, %v", rec, err)
	}
	if got := f.task(queued[0].TaskID); got.State != types.ManagementTaskRunning {
		t.Fatalf("oldest task is %s, want running", got.State)
	}
	if got := f.task(queued[1].TaskID); got.State != types.ManagementTaskQueued {
		t.Fatalf("second task is %s before any slot freed, want queued", got.State)
	}
	if err := f.rt.CancelRun(ctx, rec.RunID, f.owner); err != nil {
		t.Fatalf("cancel the running task's run: %v", err)
	}
	// No WakeRecordsInbox and no sweep: the run's end alone refills the slot.
	eventually(t, func() bool { return f.task(queued[1].TaskID).State == types.ManagementTaskRunning })
	if got := f.task(queued[2].TaskID); got.State != types.ManagementTaskQueued {
		t.Fatalf("third task is %s, want queued behind the one slot", got.State)
	}
	if f.outboxWakes(queued[1].TaskInbox, "start_after") == 0 {
		t.Fatalf("the closure's durable start wake is gone: it is the backstop when the direct start cannot run")
	}
}

// TestTheQueueLineCountsTheCapturesThatWait (S3).
func TestTheQueueLineCountsTheCapturesThatWait(t *testing.T) {
	f, _, gate := queueFixture(t, "owner-task-queue-captures", 3)
	defer close(gate)
	ctx := context.Background()
	f.rt.managementTaskNow = func() time.Time { return time.Now().Add(time.Hour) }
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(prev)
	if _, err := f.rt.startQueuedManagementTasks(ctx, f.owner, f.computer); err != nil {
		t.Fatal(err)
	}
	line := regexp.MustCompile(`runtime: management task queue: queued=3 oldest_age_s=\d+ running=0 slots=1 queued_captures=3 `)
	if !line.MatchString(buf.String()) {
		t.Fatalf("queue line lacks queued_captures=3 after slots:\n%s", buf.String())
	}
	if obs := f.rt.managementTaskObservability(ctx, f.owner, f.computer); obs.QueuedCaptures != 2 {
		t.Fatalf("observability queued_captures = %d, want 2 (one task started)", obs.QueuedCaptures)
	}
}
