package agentcore

import (
	"bytes"
	"context"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// TestRefusedTaskClosureIsLoggedAndLeavesTheTaskRetryable: the paper
// redesign's contract tests (C6, DESIGN-FIX 9) found closeManagementTask
// dropping store.ErrInboxRefused with no log line: the closing Report was
// refused, the task stayed running, and nothing said so
// (docs/problems/refused-task-closure-is-silent-2026-12-09.md). The refusal
// is now one log line naming the task, the reason and the store's text. The
// task row stays running (nothing closes a round the store refused), holds
// no slot, and the next slot-starter pass is the one retry path; no loop.
func TestRefusedTaskClosureIsLoggedAndLeavesTheTaskRetryable(t *testing.T) {
	f := newDelegationFixture(t, "owner-closure-refused")
	ctx := context.Background()
	seedArrival(t, f.s, f.owner, f.computer, "rss:refused", []types.CaptureArrival{
		{CaptureID: "cap-refused-1", Title: "Listing", URL: "https://refused.example/1"}})
	f.parentTurn()
	queued := f.tasks(types.ManagementTaskQueued)
	if len(queued) != 1 {
		t.Fatalf("queued = %d tasks, want 1", len(queued))
	}
	tctx := withKindCustodian(ctx, "choir.management_task")
	task, err := f.s.ClaimManagementTask(tctx, f.owner, f.computer, queued[0].TaskID, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	// Take the closing Report's record id with another record, so the store
	// refuses the closure as already committed.
	closingID := types.NewTaskClosingReport(task, types.TaskClosureCancelled, "", "", "", "").RecordID
	collide := types.CommitInboxRecordsRequest{OwnerID: f.owner, ComputerID: f.computer, CommandID: "collide-" + closingID, Records: []types.CommitmentRecord{{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: closingID, Kind: types.CommitmentKindDirective,
		Provenance:  types.CommitmentProvenance{AgentID: "texture:collider", CommittedAt: time.Now().UTC().Format(time.RFC3339Nano)},
		Observation: types.CommitmentObservation{Excerpt: "collides", ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)},
		Inbox:       f.management(), SenderInbox: "texture:collider",
		Directive: &types.CommitmentDirective{Subtype: types.CommitmentDirectiveNotice, Objective: "n", Body: "collides with the task's closing record id"},
	}}}
	if collide.CommandDigest, err = store.ComputeCommitInboxRecordsDigest(collide); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.CommitInboxRecords(ctx, collide); err != nil {
		t.Fatalf("seed colliding record: %v", err)
	}

	var buf bytes.Buffer
	previous := log.Writer()
	defer log.SetOutput(previous)
	log.SetOutput(&buf)
	f.rt.closeManagementTask(ctx, task, types.TaskClosureCancelled, "", "the run never started", "")
	log.SetOutput(previous)

	line := ""
	for _, l := range strings.Split(buf.String(), "\n") {
		if strings.Contains(l, "closing Report refused") {
			line = l
		}
	}
	if line == "" {
		t.Fatalf("no refusal line in the log:\n%s", buf.String())
	}
	for _, want := range []string{task.TaskID, types.TaskClosureCancelled, "already committed", "stays running"} {
		if !strings.Contains(line, want) {
			t.Fatalf("refusal line %q lacks %q", line, want)
		}
	}
	if got := f.task(task.TaskID); got.State != types.ManagementTaskRunning {
		t.Fatalf("task after a refused closure is %s, want running (nothing closed it)", got.State)
	}
	// The row holds no slot, and one more starter pass retries the closure
	// once and logs its refusal again.
	buf.Reset()
	log.SetOutput(&buf)
	held := f.rt.managementTaskHoldsSlot(ctx, f.owner, f.task(task.TaskID))
	log.SetOutput(previous)
	if held {
		t.Fatal("a task whose closure is refused holds a slot")
	}
	if n := strings.Count(buf.String(), "closing Report refused"); n != 1 {
		t.Fatalf("a starter pass logged %d refusal lines, want 1:\n%s", n, buf.String())
	}
}
