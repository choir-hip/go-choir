package agentcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// supersededClosureNote is the note on each superseded task's closing Report:
// the tape's own account of why the row closed.
const supersededClosureNote = "superseded by Capture Desk local-region routing cutover"

const (
	// supersedeBatchSize is how many closing Reports one commit holds: one task
	// per transaction took about 13 s each on the live paper
	// (2026-12-23), hours for the backlog.
	supersedeBatchSize = 50
	// supersedeRequeueWindow bounds how old a closed task's captures record may
	// be for its undisposed captures to be sent to the Capture Desk.
	supersedeRequeueWindow = 24 * time.Hour
)

// SupersedeSweepResult is what one SupersedeLegacyIntakeTasks pass did.
type SupersedeSweepResult struct {
	// Queued is how many queued tasks the pass listed.
	Queued int `json:"queued"`
	// Closed is how many of them it closed on the tape.
	Closed int `json:"closed"`
	// Skipped is how many it left alone: not intake, or refused at close.
	Skipped int `json:"skipped"`
	// Remaining is how many intake tasks the pass did not reach because limit
	// was met or ctx ended.
	Remaining int `json:"remaining"`
	// RequeuedCaptures is how many recent undisposed captures of the closed
	// tasks it queued for the Capture Desk router.
	RequeuedCaptures int `json:"requeued_captures"`
	// RequeueFailed is how many it could not read or verify, and so did not
	// queue.
	RequeueFailed int `json:"requeue_failed"`
}

// isRetiredIntakeTask reports whether task is of the retired intake kind,
// whether the host minted it from an arrival (no ParentRunID) or management
// delegated it.
func isRetiredIntakeTask(task types.ManagementTask) bool {
	return task.Kind == types.ManagementTaskIntake
}

// taskRetired is the rule the starter and choir.Delegate apply.
func (rt *Runtime) taskRetired(task types.ManagementTask) bool {
	if rt.managementTaskRetired != nil {
		return rt.managementTaskRetired(task)
	}
	return isRetiredIntakeTask(task)
}

// isSupersededTaskReport reports the closing Report of a superseded task.
func isSupersededTaskReport(rec types.CommitmentRecord) bool {
	return rec.TaskOutcome != nil && rec.TaskOutcome.Reason == types.TaskClosureSuperseded
}

// SupersedeLegacyIntakeTasks closes every queued intake task, host-minted or
// delegated, with the closure reason "superseded" (K19 D3; owner 2026-12-21:
// "Yes, mark old tasks superseded"), since intake is retired and the Capture
// Desk serves captures.
//
//   - It is the tape's own closure: each task's final Report commits under the
//     management_task custodian, up to supersedeBatchSize per commit, falling
//     back to one per commit when a batch is refused, so one bad task blocks no
//     other. No row is deleted and no capture is fated.
//   - The round closes with the task, which releases the capture lease. The
//     closure starts no next task, wakes no one (store.RecordWakesReader), and
//     its Report is never shown to management (loadCellRecords).
//   - Running and closed tasks are left as they are; the store refuses to
//     supersede a task that is no longer queued.
//   - The closed tasks' captures from the last supersedeRequeueWindow with no
//     disposition and no event are queued for the Capture Desk router, in
//     memory only.
//   - It is idempotent and resumable (a closed task is not listed again) and
//     resumes nothing at a boot: it is a host-callable act, never a boot-time
//     resumer (Law L6).
//
// limit bounds how many tasks one pass closes; zero or less closes every
// queued intake task. It stops early, without error, when ctx ends.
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
	var due []types.ManagementTask
	for _, task := range queued { // oldest first
		switch {
		case !isRetiredIntakeTask(task):
			out.Skipped++
		case limit > 0 && len(due) >= limit:
			out.Remaining++
		default:
			due = append(due, task)
		}
	}
	seen := map[string]bool{}
	for lo := 0; lo < len(due); lo += supersedeBatchSize {
		if ctx.Err() != nil {
			out.Remaining += len(due) - lo
			break
		}
		batch := due[lo:min(lo+supersedeBatchSize, len(due))]
		// A batch begun is finished, its captures queued with it: a caller
		// that goes away between the two would lose them.
		work := context.WithoutCancel(ctx)
		closed := rt.supersedeTasks(work, batch)
		out.Closed += len(closed)
		out.Skipped += len(batch) - len(closed)
		rt.requeueSupersededCaptures(work, closed, seen, &out)
	}
	log.Printf("runtime: superseded legacy intake tasks computer=%s queued=%d closed=%d skipped=%d remaining=%d requeued_captures=%d requeue_failed=%d", computerID, out.Queued, out.Closed, out.Skipped, out.Remaining, out.RequeuedCaptures, out.RequeueFailed)
	return out, nil
}

// supersedeTasks commits the closing Reports of batch and returns the tasks it
// closed.
func (rt *Runtime) supersedeTasks(ctx context.Context, batch []types.ManagementTask) []types.ManagementTask {
	records := make([]types.CommitmentRecord, len(batch))
	for i, task := range batch {
		records[i] = rt.taskClosingReport(ctx, task, types.TaskClosureSuperseded, supersededClosureNote, "", "")
	}
	err := rt.commitSupersede(ctx, batch[0], records)
	if err == nil {
		return batch
	}
	log.Printf("runtime: supersede batch of %d tasks refused, closing one at a time: %v", len(batch), err)
	var closed []types.ManagementTask
	for i, task := range batch {
		if err := rt.commitSupersede(ctx, task, records[i:i+1]); err != nil {
			log.Printf("runtime: supersede management task %s: %v", task.TaskID, err)
			continue
		}
		closed = append(closed, task)
	}
	return closed
}

// commitSupersede commits closing Reports as one command; first names the
// scope.
func (rt *Runtime) commitSupersede(ctx context.Context, first types.ManagementTask, records []types.CommitmentRecord) error {
	commandID := "task-closure:" + records[0].RecordID
	if len(records) > 1 {
		sum := sha256.New()
		for _, rec := range records {
			sum.Write([]byte(rec.RecordID + "\x00"))
		}
		commandID = "task-closure-batch:" + hex.EncodeToString(sum.Sum(nil)[:16])
	}
	req := types.CommitInboxRecordsRequest{OwnerID: first.OwnerID, ComputerID: first.ComputerID, CommandID: commandID, Records: records}
	digest, err := store.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		return err
	}
	req.CommandDigest = digest
	if rt.commitTaskClosures != nil {
		return rt.commitTaskClosures(ctx, req)
	}
	_, err = rt.store.CommitInboxRecords(ctx, req)
	return err
}

// requeueSupersededCaptures queues for the Capture Desk router the captures of
// closed tasks that arrived within supersedeRequeueWindow and that nothing has
// settled or placed on an event. Each is read and label-checked as the router's
// own recovery sweep does; one that cannot be is counted and left.
func (rt *Runtime) requeueSupersededCaptures(ctx context.Context, closed []types.ManagementTask, seen map[string]bool, out *SupersedeSweepResult) {
	if len(closed) == 0 {
		return
	}
	ownerID, computerID := closed[0].OwnerID, closed[0].ComputerID
	cutoff := time.Now().UTC().Add(-supersedeRequeueWindow)
	var inputs []eventInput
	for _, task := range closed {
		leased := map[string]bool{}
		for _, id := range task.LeasedCaptures {
			leased[id] = true
		}
		for _, recordID := range task.DelegatedRecordIDs {
			rec, err := rt.store.GetCommitmentRecord(ctx, ownerID, computerID, recordID)
			if err != nil || rec == nil {
				out.RequeueFailed++
				log.Printf("runtime: supersede requeue: task %s record %s: %v", task.TaskID, recordID, err)
				continue
			}
			if rec.Captures == nil {
				continue
			}
			committed, err := time.Parse(time.RFC3339Nano, rec.Provenance.CommittedAt)
			if err != nil {
				out.RequeueFailed++
				log.Printf("runtime: supersede requeue: task %s record %s committed_at %q: %v", task.TaskID, recordID, rec.Provenance.CommittedAt, err)
				continue
			}
			if committed.Before(cutoff) {
				continue
			}
			for _, item := range rec.Captures.Items {
				id := strings.TrimSpace(item.CaptureID)
				if !leased[id] || seen[id] {
					continue
				}
				seen[id] = true
				free, err := rt.captureDelegable(ctx, ownerID, computerID, id)
				if err != nil {
					out.RequeueFailed++
					log.Printf("runtime: supersede requeue: capture %s: %v", id, err)
					continue
				}
				if !free {
					continue
				}
				settled, _, onEvent, err := rt.captureRouteCaptureStatus(ctx, ownerID, computerID, id)
				if err != nil {
					out.RequeueFailed++
					log.Printf("runtime: supersede requeue: capture %s: %v", id, err)
					continue
				}
				if settled || onEvent {
					continue
				}
				hydrated := rt.hydrateRecoveryCapture(ctx, &types.CaptureRoutePending{
					ArrivalRecordID: rec.RecordID, SourceID: firstNonEmpty(item.SourceID, rec.Captures.SourceID),
				}, item)
				if !hydrated.OK {
					out.RequeueFailed++
					log.Printf("runtime: supersede requeue: capture %s not queued: %s", id, hydrated.Reason)
					continue
				}
				inputs = append(inputs, hydrated.Input)
			}
		}
	}
	if rt.enqueueEventInputs(ownerID, computerID, inputs) {
		out.RequeuedCaptures += len(inputs)
	} else {
		out.RequeueFailed += len(inputs)
	}
}
