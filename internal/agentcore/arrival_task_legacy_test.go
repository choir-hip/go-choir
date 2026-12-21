package agentcore

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// The retired host start on arrival (enforce flip 13.5), kept for tests only:
// the production arrival path no longer mints management tasks (Capture Desk
// cutover, 2026-12-21). Fixtures call legacyCommitCapturesRecord to put a
// queued legacy intake task on the tape exactly as the old arrival did, so the
// task runtime, closure, lease and supersede paths are tested against the rows
// that still exist on a paper computer.

// hostStartsIntake reports whether a captures record is one the host starts
// a task for: those a task can fully dispose of (plain poll arrivals and
// corroborated, unresolved and released event records). Held records wait on
// their events. An event-aged record (official_single_outlet) needs a second
// source, which a task cannot ask research for (13.6): it stays management's,
// which asks research, then re-delegates with the clean stamp or declines.
func hostStartsIntake(rec types.CommitmentRecord) bool {
	c := rec.Captures
	if c == nil || len(c.Items) == 0 {
		return false
	}
	// A growth page is held so it wakes no one, but the corroboration that
	// would have carried it to management now starts a task and wakes no one
	// either, so a growth page starts its own task (13.7).
	if c.Held && !(c.Event != nil && c.Event.Reason == types.CaptureEventGrew) {
		return false
	}
	if c.Event != nil {
		switch c.Event.Reason {
		case types.CaptureEventOfficial:
			return false
		}
	}
	return true
}

type arrivalItem struct{ id, title string }

// withIntakeTask returns req with the intake tasks of its captures records
// minted into it, or req unchanged when none is due. An error leaves req
// unchanged for the caller to commit as the plain arrival.
func (rt *Runtime) withIntakeTask(ctx context.Context, req types.CommitInboxRecordsRequest) (types.CommitInboxRecordsRequest, bool, error) {
	if rt == nil || rt.store == nil || len(req.Tasks) > 0 {
		return req, false, nil
	}
	var due []int
	for i, rec := range req.Records {
		if hostStartsIntake(rec) {
			due = append(due, i)
		}
	}
	if len(due) == 0 || !rt.intakeLabelsEnabled(ctx, req.OwnerID, req.ComputerID) {
		return req, false, nil
	}
	parent := persistentManagementAgentID(req.OwnerID)
	records := append([]types.CommitmentRecord(nil), req.Records...)

	// Records of one world event go to one task (as Delegate's grouping);
	// every other record is its own group.
	var groups [][]int
	byEvent := map[string]int{}
	for _, i := range due {
		if ev := records[i].Captures.Event; ev != nil && strings.TrimSpace(ev.EventID) != "" {
			if g, ok := byEvent[ev.EventID]; ok {
				groups[g] = append(groups[g], i)
				continue
			}
			byEvent[ev.EventID] = len(groups)
		}
		groups = append(groups, []int{i})
	}

	var tasks []types.ManagementTask
	var casts []types.CommitmentRecord
	started := map[int][]string{}
	taskSeq := 0 // runs across groups, so two groups never mint one id
	for _, g := range groups {
		var free []arrivalItem
		var sources []int
		seen := map[string]bool{}
		for _, i := range g {
			contributed := false
			for _, it := range records[i].Captures.Items {
				id := strings.TrimSpace(it.CaptureID)
				if id == "" || seen[id] {
					continue
				}
				ok, err := rt.captureDelegable(ctx, req.OwnerID, req.ComputerID, id)
				if err != nil {
					return req, false, fmt.Errorf("intake task: %w", err)
				}
				if !ok {
					continue
				}
				seen[id] = true
				free = append(free, arrivalItem{id, strings.TrimSpace(it.Title)})
				contributed = true
			}
			if contributed {
				sources = append(sources, i)
			}
		}
		for ; len(free) > 0; taskSeq++ {
			chunk := taskSeq
			n := min(yaegikernel.MaxTaskCaptures, len(free))
			part := free[:n]
			free = free[n:]
			var leased, titles, delegated []string
			var labels types.LabelSet
			for _, it := range part {
				leased = append(leased, it.id)
				if it.title != "" {
					titles = append(titles, it.title)
				}
			}
			for _, i := range sources {
				delegated = append(delegated, records[i].RecordID)
				labels = labels.Union(labelsOfRecord(records[i]))
			}
			first := records[sources[0]].RecordID
			taskID := managementTaskID("arrival:"+req.CommandID, "intake", chunk)
			inbox := types.ManagementTaskInbox(taskID)
			cast := types.CommitmentRecord{
				SchemaID: types.CommitmentRecordSchemaV1, RecordID: fmt.Sprintf("%s:intake:%d", first, chunk),
				Kind: types.CommitmentKindDirective, Discrepancy: types.DiscrepancyUnresolved,
				Directive: &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: managementIntakeObjective,
					Body: intakeTaskCastBody(delegated, leased, titles)},
				Cast: &types.CommitmentCast{Captures: leased},
				// A host act: no run wrote it, so no run's labels or model are
				// on it. CommittedAt is left to the commit, so a replay hashes
				// the same.
				Provenance:  types.CommitmentProvenance{AgentID: parent, Desk: parent, Origin: types.OriginSystem, Labels: labels.Strings()},
				EmitterKind: types.CommitmentEmitterAgent, ComputerID: req.ComputerID,
				Inbox: inbox, SenderInbox: parent, Addressee: inbox,
				RelatedIDs: delegated, ParentID: delegated[0],
			}
			casts = append(casts, cast)
			tasks = append(tasks, types.ManagementTask{
				TaskID: taskID, OwnerID: req.OwnerID, ComputerID: req.ComputerID, Kind: types.ManagementTaskIntake,
				Objective: managementIntakeObjective, ParentInbox: parent, TaskInbox: inbox,
				ConversationID: types.InboxConversationID(parent, inbox), OpeningRecordID: cast.RecordID,
				DelegatedRecordIDs: delegated, LeasedCaptures: leased, DeadlineSeconds: int(managementTaskDeadline / time.Second),
				State: types.ManagementTaskQueued,
			})
			for _, i := range sources {
				started[i] = append(started[i], taskID)
			}
		}
	}
	if len(tasks) == 0 {
		return req, false, nil
	}
	for i, ids := range started {
		c := *records[i].Captures
		c.StartedTasks = ids
		records[i].Captures = &c
	}
	req.Records = append(records, casts...)
	req.Tasks = tasks
	digest, err := store.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		return req, false, err
	}
	req.CommandDigest = digest
	return req, true, nil
}

// legacyCommitCapturesRecord commits req the way the retired arrival path did:
// the intake task and its opening Cast ride in the arrival's own batch.
func (rt *Runtime) legacyCommitCapturesRecord(ctx context.Context, req types.CommitInboxRecordsRequest) error {
	commit := rt.commitCaptureArrival
	if commit == nil {
		commit = func(ctx context.Context, req types.CommitInboxRecordsRequest) error {
			_, err := rt.store.CommitInboxRecords(ctx, req)
			return err
		}
	}
	if minted, started, err := rt.withIntakeTask(ctx, req); err != nil {
		return err
	} else if started {
		req = minted
		ctx = withKindCustodian(ctx, "choir.management_task")
	}
	return commit(ctx, req)
}

// legacyAppendCaptureArrival is appendCaptureArrival on the retired path.
func (rt *Runtime) legacyAppendCaptureArrival(ctx context.Context, ownerID, computerID, sourceID string, items []types.CaptureArrival) error {
	req, err := captureArrivalRequest(ownerID, computerID, sourceID, items)
	if err != nil {
		return err
	}
	return rt.legacyCommitCapturesRecord(ctx, req)
}
