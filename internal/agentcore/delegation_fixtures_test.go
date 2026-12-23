package agentcore

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Fixtures for the delegated-task runtime and the supersede drain. The product
// no longer mints a task from a capture arrival (the host start was deleted in
// K9 WM11); computers' tapes still hold the queued tasks it minted, so the
// tests rebuild that shape here.

// legacyHostStarts reports whether a captures record is one the host starts
// a task for: those a task can fully dispose of (plain poll arrivals and
// corroborated, unresolved and released event records). Held records wait on
// their events. An event-aged record (official_single_outlet) needs a second
// source, which a task cannot ask research for (13.6): it stays management's,
// which asks research, then re-delegates with the clean stamp or declines.
func legacyHostStarts(rec types.CommitmentRecord) bool {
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

type legacyArrivalItem struct{ id, title string }

// legacyIntakeRequest returns req with the intake tasks of its captures records
// minted into it, or req unchanged when none is due. An error leaves req
// unchanged for the caller to commit as the plain arrival.
func (rt *Runtime) legacyIntakeRequest(ctx context.Context, req types.CommitInboxRecordsRequest) (types.CommitInboxRecordsRequest, bool, error) {
	if rt == nil || rt.store == nil || len(req.Tasks) > 0 {
		return req, false, nil
	}
	var due []int
	for i, rec := range req.Records {
		if legacyHostStarts(rec) {
			due = append(due, i)
		}
	}
	if len(due) == 0 {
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
		var free []legacyArrivalItem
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
				free = append(free, legacyArrivalItem{id, strings.TrimSpace(it.Title)})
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

var computersLabel = types.OwnerPrivateLabel("computers")

func hasString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// arriveAt is arrive with the captures record committed at committedAt.
func (f *delegationFixture) arriveAt(committedAt time.Time, source string, items ...types.CaptureArrival) string {
	f.t.Helper()
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.CaptureID
	}
	req, err := captureArrivalRequest(f.owner, f.computer, source, items)
	if err != nil {
		f.t.Fatal(err)
	}
	req.Records[0].Provenance.CommittedAt = committedAt.UTC().Format(time.RFC3339Nano)
	if req.CommandDigest, err = store.ComputeCommitInboxRecordsDigest(req); err != nil {
		f.t.Fatal(err)
	}
	ctx := withKindCustodian(context.Background(), "choir.management_task")
	planned, started, err := f.rt.legacyIntakeRequest(ctx, req)
	if err != nil || !started {
		f.t.Fatalf("plan %s: %v %v", source, started, err)
	}
	if _, err := f.s.CommitInboxRecords(ctx, planned); err != nil {
		f.t.Fatalf("arrival %s: %v", source, err)
	}
	return types.CaptureArrivalRecordID(source, ids)
}

// arrive commits captures in the retired host-start shape: Slice 3's
// product path stamps live arrivals routed_to capture_desk and mints no
// legacy task, so legacy task-runtime tests build their queued tasks here.
func (f *delegationFixture) arrive(source string, items ...types.CaptureArrival) string {
	f.t.Helper()
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.CaptureID
	}
	req, err := captureArrivalRequest(f.owner, f.computer, source, items)
	if err != nil {
		f.t.Fatal(err)
	}
	defer objectgraph.SetModeForTest(objectgraph.WriterGateEnforce)()
	ctx := withKindCustodian(context.Background(), "choir.management_task")
	planned, started, err := f.rt.legacyIntakeRequest(ctx, req)
	if err != nil {
		f.t.Fatalf("legacy intake task %s: %v", source, err)
	}
	if started {
		req = planned
	} else {
		ctx = context.Background()
	}
	if _, err := f.s.CommitInboxRecords(ctx, req); err != nil {
		f.t.Fatalf("arrival %s: %v", source, err)
	}
	return types.CaptureArrivalRecordID(source, ids)
}

func (f *delegationFixture) record(id string) *types.CommitmentRecord {
	f.t.Helper()
	rec, err := f.s.GetCommitmentRecord(context.Background(), f.owner, f.computer, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return rec
}

// taintManagement taints the management main run on each of its turns with
// the computers label, as its own product reads of /api/computers do.
func (f *delegationFixture) taintManagement() {
	f.model.mu.Lock()
	f.model.onParent = func(runID string) { f.rt.taintRun(runID, types.NewLabelSet(computersLabel)) }
	f.model.mu.Unlock()
}

// runTask starts a queued task with the given cell and waits for its closure.
func (f *delegationFixture) runTask(task types.ManagementTask, cell string) types.ManagementTask {
	f.t.Helper()
	f.model.mu.Lock()
	f.model.taskCell = cell
	f.model.mu.Unlock()
	rec, err := f.rt.WakeRecordsInbox(context.Background(), f.owner, f.computer, task.TaskInbox)
	if err != nil || rec == nil {
		f.t.Fatalf("start %s: %v, %v", task.TaskID, rec, err)
	}
	waitForStoredRunTerminalState(f.t, f.s, rec.RunID, 60*time.Second)
	eventually(f.t, func() bool { return f.task(task.TaskID).State == types.ManagementTaskClosed })
	return f.task(task.TaskID)
}

const openStoryTaskCell = `var ids []string
for _, r := range choir.Records() { if r.Captures != nil { for _, c := range r.Captures.Items { ids = append(ids, c.CaptureID) } } }
p, _ := choir.Stories(50, "")
fmt.Println("stories", len(p.Stories))
choir.Cast("texture:new", "Harbor strike begins", map[string]any{"captures": ids, "publish": "auto", "main_point": "A sentence long enough to be the main point", "hypotheses": []any{map[string]any{"statement": "the strike lasts a week", "probability": 0.5}}}, map[string]any{"p_success": 0.8, "weight": 0.3, "settlement": "recipient"})
choir.Done("opened the strike story")`

const delegateResidualsCell = `var ids []string
for _, r := range choir.Records() { if r.TaskOutcome != nil && len(r.TaskOutcome.Residuals) > 0 { ids = append(ids, r.RecordID) } }
choir.Delegate("intake", ids, "per_record")`

// putOwnerSchedule stores the owner-stamped schedule the publish-auto walk
// ends at.
func (f *delegationFixture) putOwnerSchedule(source string) {
	f.t.Helper()
	sched := store.SourceSchedule{OwnerID: f.owner, ComputerID: f.computer, SourceID: source, IntervalSeconds: 900, State: store.SourceScheduleActive, Generation: 1, CreatedByOwnerAct: "req-owner-" + source}
	if err := f.s.PutSourceSchedule(objectgraph.WithWriter(context.Background(), objectgraph.WriterOwner), sched); err != nil {
		f.t.Fatal(err)
	}
}

// storyOpening returns the Cast that opened the story a capture went to.
func (f *delegationFixture) storyOpening(capture string) (inbox string, cast types.CommitmentRecord) {
	f.t.Helper()
	d, found, err := f.s.CaptureDispositionOf(context.Background(), f.owner, f.computer, capture)
	if err != nil || !found || d.Inbox == "" {
		f.t.Fatalf("capture %s: disposition %+v, %v", capture, d, err)
	}
	recs, err := f.s.ListInboxRecords(context.Background(), f.owner, f.computer, d.Inbox, 0, 0)
	if err != nil || len(recs) == 0 {
		f.t.Fatalf("story inbox %s: %v, %v", d.Inbox, recs, err)
	}
	return d.Inbox, recs[0]
}

// requireStoryPublishesWithoutAsk is the publication sink's decision for the
// story's Texture run: every owner-private label it carries must be admitted.
// The run reads its opening Cast, so it carries that Cast's labels, and its
// frame adds the document and evidence labels by construction.
func (f *delegationFixture) requireStoryPublishesWithoutAsk(inbox string, cast types.CommitmentRecord) {
	f.t.Helper()
	labels := types.NewLabelSet(cast.Provenance.Labels...).Union(types.NewLabelSet(types.OwnerPrivateLabel("document"), types.OwnerPrivateLabel("evidence")))
	if hasString(labels, computersLabel) {
		f.t.Fatalf("the story %s opening Cast carries computers: %v", inbox, cast.Provenance.Labels)
	}
	call := disclosureCall{exec: toolregistry.ExecutionContext{OwnerID: f.owner, ComputerID: f.computer}, deskRole: agentprofile.Texture, target: strings.TrimPrefix(inbox, "texture:")}
	admit := f.rt.publishAutoAdmission(context.Background(), call)
	for _, l := range labels {
		if strings.HasPrefix(l, "owner_private:") && !admit(l) {
			f.t.Errorf("publication of %s would ask on %s (the Cast carries %v)", inbox, l, cast.Provenance.Labels)
		}
	}
}

// openTestStory opens a story the way management's Cast to texture:new
// does and returns its doc id.
func openTestStory(t *testing.T, s *store.Store, owner, computer, headline string) string {
	t.Helper()
	management := agentprofile.Management + ":" + owner
	id := fmt.Sprintf("cell-%x:cast:c1", headline)
	cast := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: id, Kind: types.CommitmentKindDirective,
		Directive: &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: headline},
		Cast:      &types.CommitmentCast{Publish: types.CastPublishAuto},
		Inbox:     types.StoryOpenInbox(), SenderInbox: management, EmitterKind: types.CommitmentEmitterAgent,
		Discrepancy: types.DiscrepancyUnresolved, Provenance: types.CommitmentProvenance{AgentID: management},
	}
	req := types.CommitInboxRecordsRequest{OwnerID: owner, ComputerID: computer, CommandID: "cell-records:" + id, Records: []types.CommitmentRecord{cast}}
	req.CommandDigest, _ = store.ComputeCommitInboxRecordsDigest(req)
	receipt, err := s.CommitInboxRecords(context.Background(), req)
	if err != nil {
		t.Fatalf("open story %q: %v", headline, err)
	}
	return strings.TrimPrefix(receipt.Records[0].Inbox, "texture:")
}

type writerFunc func([]byte) (int, error)

func (w writerFunc) Write(p []byte) (int, error) { return w(p) }
