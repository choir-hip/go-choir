package agentcore

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// supersededClosureNote is the note on each superseded task's closing Report:
// the tape's own account of why the row closed.
const supersededClosureNote = "superseded by Capture Desk local-region routing cutover"

// SupersedeSweepResult is what one SupersedeLegacyIntakeTasks pass did.
type SupersedeSweepResult struct {
	// Queued is how many queued tasks the pass listed.
	Queued int `json:"queued"`
	// Superseded is how many of them it closed on the tape.
	Superseded int `json:"superseded"`
	// Skipped is how many queued tasks it left alone: delegated by a
	// management run (not host-minted from an arrival), no longer queued when
	// re-read, or refused at close.
	Skipped int `json:"skipped"`
	// Remaining is how many legacy queued tasks the pass did not reach
	// because limit was met or ctx ended.
	Remaining int `json:"remaining"`
}

// isLegacyArrivalIntakeTask reports whether task is a queued intake task the
// retired host start minted from a capture arrival: kind intake, queued, and
// no ParentRunID (a task management delegated with choir.Delegate names the
// run that delegated it). Running and closed tasks are never legacy backlog.
func isLegacyArrivalIntakeTask(task types.ManagementTask) bool {
	return task.Kind == types.ManagementTaskIntake && task.State == types.ManagementTaskQueued &&
		strings.TrimSpace(task.ParentRunID) == ""
}

// SupersedeLegacyIntakeTasks closes the queued intake tasks the retired
// per-arrival host start left behind, with the closure reason "superseded"
// (K19 D3; owner 2026-12-21: "Yes, mark old tasks superseded"), so the paper's
// write pool and slots stop draining a backlog the Capture Desk now serves.
//
//   - It is the tape's own closure: each task's final Report goes through
//     closeManagementTask under the management_task custodian, the same path
//     an expiry or a Done takes. No row is deleted and no capture is fated, so
//     the closure is reversible: a superseded capture is delegable again and
//     its Report is on the tape.
//   - The round closes with the task, which releases the capture lease. The
//     closure starts no next task and wakes no one (store.RecordWakesReader).
//   - Running tasks, closed tasks and tasks management delegated itself are
//     left as they are; a task that started between the listing and its close
//     is no longer queued when re-read and is skipped.
//   - It is idempotent (a closed task is not listed again; a second pass
//     closes nothing) and resumes nothing at a boot: it is a host-callable act,
//     never a boot-time resumer (Law L6).
//
// limit bounds how many tasks one pass closes; zero or less closes every
// legacy queued task. It stops early, without error, when ctx ends.
func (rt *Runtime) SupersedeLegacyIntakeTasks(ctx context.Context, ownerID, computerID string, limit int) (SupersedeSweepResult, error) {
	var out SupersedeSweepResult
	if rt == nil || rt.store == nil {
		return out, fmt.Errorf("supersede legacy intake tasks: runtime store unavailable")
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return out, fmt.Errorf("supersede legacy intake tasks: owner_id and computer_id are required")
	}
	ctx = withKindCustodian(ctx, "choir.management_task")
	queued, err := rt.store.ListManagementTasks(taskCustodianReads(ctx), ownerID, computerID, types.ManagementTaskQueued)
	if err != nil {
		return out, fmt.Errorf("supersede legacy intake tasks: list queued: %w", err)
	}
	out.Queued = len(queued)
	for _, task := range queued { // oldest first
		if !isLegacyArrivalIntakeTask(task) {
			out.Skipped++
			continue
		}
		if ctx.Err() != nil || (limit > 0 && out.Superseded >= limit) {
			out.Remaining++
			continue
		}
		// Re-read: a task the starter claimed since the listing is running
		// and is not ours to close.
		current, err := rt.store.GetManagementTask(taskCustodianReads(ctx), ownerID, computerID, task.TaskID)
		if err != nil || !isLegacyArrivalIntakeTask(current) {
			out.Skipped++
			continue
		}
		rt.closeManagementTask(ctx, current, types.TaskClosureSuperseded, supersededClosureNote, "", "")
		after, err := rt.store.GetManagementTask(taskCustodianReads(ctx), ownerID, computerID, task.TaskID)
		if err != nil || after.State != types.ManagementTaskClosed || after.ClosureReason != types.TaskClosureSuperseded {
			out.Skipped++
			continue
		}
		out.Superseded++
	}
	log.Printf("runtime: superseded legacy intake tasks computer=%s queued=%d superseded=%d skipped=%d remaining=%d", computerID, out.Queued, out.Superseded, out.Skipped, out.Remaining)
	return out, nil
}
