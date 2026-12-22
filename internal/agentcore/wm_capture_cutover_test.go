package agentcore

// Capture Desk routing and the legacy task supersede sweep (Slice 3,
// 2026-12-21; red). The premature cutover (cb4a68cc4) stopped minting the
// per-arrival choir.management_task before the Capture Desk opened or fed
// stories, and the paper stopped publishing. Live arrivals mint their intake
// task again while still reaching the Capture Desk's world-machine local
// region; the supersede sweep remains for the legacy queued backlog. Ways
// this can fail (failure list first):
//
//  C1 A live poll's arrival fails to mint or lease its queued intake task, or
//     wakes management's main run in the task's place.
//  C2 The arrival does not reach the Capture Desk: no world-machine source for
//     its captures, so collisions, attach/backs and forecasts never see them.
//  C3 A capture that collides with a parent forecast no longer casts its
//     surprise to the beat.
//  C4 A replay of the same arrival commits a second record, mints a second
//     task, or appends world-machine events it already appended (crash
//     safety, L6).
//  C5 A raw read of a captured item by a Texture stops scoring the Capture
//     Desk's compression (the audit floor).
//  C6 The supersede sweep deletes a row, closes a running, closed or
//     management-delegated task, leaves a lease held, fates a capture, wakes
//     management, starts the next queued task, or closes different rows on a
//     second pass.
//  C7 An official_single_outlet event record, which only management can ask
//     research about, is routed away from management.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/sourcefetch"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// cutoverPoll runs one live source poll over a feed with the given titles and
// returns the runtime, store, owner, computer, source and the capture ids the
// sink assigned (by title).
type cutoverPollResult struct {
	rt       *Runtime
	s        *store.Store
	owner    string
	computer string
	sourceID string
	sink     *arrivalSink
	wakes    []armedWake
}

func runCutoverPoll(t *testing.T, owner string, titles ...string) *cutoverPollResult {
	t.Helper()
	ctx := context.Background()
	prev := sourcefetch.SetAllowPrivateNetworkForTests(true)
	t.Cleanup(func() { sourcefetch.SetAllowPrivateNetworkForTests(prev) })
	var items strings.Builder
	for i, title := range titles {
		fmt.Fprintf(&items, `<item><title>%s</title><link>https://wire.example/%d</link><description>Body %d</description><guid>cut-%d</guid></item>`, title, i+1, i+1, i+1)
	}
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		fmt.Fprint(w, `<?xml version="1.0"?><rss version="2.0"><channel><title>Wire</title>`+items.String()+`</channel></rss>`)
	}))
	t.Cleanup(feed.Close)
	rt, s := testRuntime(t)
	rt.selfdevRouteOwnerID = owner
	out := &cutoverPollResult{rt: rt, s: s, owner: owner, computer: rt.TextureComputerID(), sourceID: "rss:wire", sink: &arrivalSink{seen: map[string]string{}}}
	reg := &sources.Registry{UserAgent: "test", Sources: []sources.Source{{ID: out.sourceID, Type: sources.SourceTypeRSS, Name: "Wire", URL: feed.URL}}}
	rt.researchDeps = &researchtools.Dependencies{Sources: reg, Captures: out.sink}
	rt.SetScheduleActor(func(_ context.Context, _, _, toAgentID, kind, content, _, _ string, notBefore time.Time) error {
		out.wakes = append(out.wakes, armedWake{mailbox: toAgentID, kind: kind, content: content, notBefore: notBefore})
		return nil
	})
	if _, err := rt.StartSourceSchedule(ctx, owner, out.computer, out.sourceID, 10*time.Minute, 10); err != nil {
		t.Fatal(err)
	}
	if err := rt.HandleSourcePollDue(ctx, owner, out.computer, out.wakes[0].content); err != nil {
		t.Fatal(err)
	}
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue: %v", err)
	}
	return out
}

func cutoverTaskCounts(t *testing.T, s *store.Store, owner, computer string) map[types.ManagementTaskState]int {
	t.Helper()
	counts := map[types.ManagementTaskState]int{}
	for _, state := range []types.ManagementTaskState{types.ManagementTaskQueued, types.ManagementTaskRunning, types.ManagementTaskClosed} {
		rows, err := s.ListManagementTasks(context.Background(), owner, computer, state)
		if err != nil {
			t.Fatal(err)
		}
		counts[state] = len(rows)
	}
	return counts
}

// C1, C2: a live poll's arrival mints its queued intake task again and still
// routes its captures through the Capture Desk's world-machine local region.
func TestCaptureCutoverLiveArrivalMintsIntakeTaskAndReachesCaptureDesk(t *testing.T) {
	ctx := context.Background()
	p := runCutoverPoll(t, "owner-cutover-live", "Harbor reopens after the storm", "Ferries resume across the bay")
	management := agentprofile.Management + ":" + p.owner

	counts := cutoverTaskCounts(t, p.s, p.owner, p.computer)
	if counts[types.ManagementTaskQueued] != 1 || counts[types.ManagementTaskRunning] != 0 || counts[types.ManagementTaskClosed] != 0 {
		t.Fatalf("C1: task counts = %v; want one queued intake task", counts)
	}
	records, err := p.s.ListInboxRecords(ctx, p.owner, p.computer, management, 0, 0)
	if err != nil || len(records) != 1 {
		t.Fatalf("management inbox = %+v, %v; want the one arrival record", records, err)
	}
	arrival := records[0]
	if arrival.Captures == nil || len(arrival.Captures.Items) != 2 || len(arrival.Captures.StartedTasks) != 1 || arrival.Captures.RoutedTo != "" {
		t.Fatalf("C1: arrival = %+v; want a record that started its intake task and is not routed away", arrival.Captures)
	}
	if store.RecordWakesReader(arrival) {
		t.Fatal("C1: the arrival that started a task wakes management's main run")
	}
	taskID := arrival.Captures.StartedTasks[0]
	pending, err := p.s.ListUnprojectedActorWakes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	taskWakes := 0
	for _, w := range pending {
		if w.Kind != store.InboxRecordWakeKind {
			continue
		}
		if w.TargetAgentID == management {
			t.Fatalf("C1: the arrival minted a management main-run wake")
		}
		if w.TargetAgentID == types.ManagementTaskInbox(taskID) {
			taskWakes++
		}
	}
	if taskWakes != 1 {
		t.Fatalf("C1: task wakes = %d; want the opening Cast's one wake", taskWakes)
	}
	for _, item := range arrival.Captures.Items {
		d, _, err := p.s.CaptureDispositionOf(ctx, p.owner, p.computer, item.CaptureID)
		if err != nil || d.LeaseTask != taskID {
			t.Fatalf("C1: capture %s disposition = %+v, %v; want leased to %s", item.CaptureID, d, err, taskID)
		}
	}

	// C2: both captures reached the Capture Desk's collision graph.
	snap, err := p.rt.store.WorldMachine(p.owner, p.computer).Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range arrival.Captures.Items {
		if _, ok := snap.Sources[worldmachine.CaptureSourceID(item.CaptureID)]; !ok {
			t.Fatalf("C2: capture %s has no world-machine source after the cutover", item.CaptureID)
		}
		if _, ok := snap.Events[worldmachine.CaptureReadEventID(item.CaptureID)]; !ok {
			t.Fatalf("C2: capture %s has no Capture Desk compression commitment", item.CaptureID)
		}
	}

	// C4: a replay of the same arrival is idempotent: no second record, no
	// second task, no new world-machine events.
	before := len(snap.Events)
	err = p.rt.appendCaptureArrival(ctx, p.owner, p.computer, p.sourceID, arrival.Captures.Items)
	if err != nil && !strings.Contains(err.Error(), store.ErrLifecycleCommandConflict.Error()) {
		t.Fatalf("C4: replayed arrival = %v", err)
	}
	p.rt.ingestCapturesWorldMachine(ctx, p.owner, p.computer, p.sourceID, nil)
	if err := p.rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatal(err)
	}
	if again, _ := p.s.ListInboxRecords(ctx, p.owner, p.computer, management, 0, 0); len(again) != 1 {
		t.Fatalf("C4: a replayed arrival left %d records", len(again))
	}
	if c := cutoverTaskCounts(t, p.s, p.owner, p.computer); c[types.ManagementTaskQueued] != 1 {
		t.Fatalf("C4: a replayed arrival changed tasks to %v; want the one original", c)
	}
	snapAfter, _ := p.rt.store.WorldMachine(p.owner, p.computer).Snapshot(wmKernelContext(ctx))
	if len(snapAfter.Events) != before {
		t.Fatalf("C4: replay appended world-machine events %d -> %d", before, len(snapAfter.Events))
	}
}

// C3: a capture that collides with a parent forecast still casts its surprise
// to the beat, and the live arrival mints its intake task again.
func TestCaptureCutoverForecastSurpriseStillCastsBeat(t *testing.T) {
	ctx := context.Background()
	prev := sourcefetch.SetAllowPrivateNetworkForTests(true)
	t.Cleanup(func() { sourcefetch.SetAllowPrivateNetworkForTests(prev) })
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>Wire</title>` +
			`<item><title>ERCOT declares sudden grid reserve emergency</title><link>https://www.reuters.com/energy/ercot-cut-1</link><description>ERCOT issued an emergency alert across Texas power grids.</description><guid>e-1</guid></item>` +
			`</channel></rss>`))
	}))
	t.Cleanup(feed.Close)

	rt, s := testRuntime(t)
	owner, computer, sourceID := "owner-cutover-surprise", rt.TextureComputerID(), "rss:wire"
	rt.selfdevRouteOwnerID = owner
	if _, err := rt.BootstrapNewsroomTree(ctx, owner, computer, []worldmachine.NewsroomBeatSpec{
		{Slug: "energy", Label: "Energy", TopicEntities: []string{"entity:ercot"}, TopicTags: []string{"energy"}},
	}); err != nil {
		t.Fatalf("BootstrapNewsroomTree: %v", err)
	}
	fc, err := rt.RecordNewsroomGroundForecast(ctx, owner, computer, worldmachine.ParentGroundForecastInput{
		ForecastID:     "wm:ground:front:cutover-ercot",
		ParentDeskID:   worldmachine.NewsroomFrontEntityID,
		JoinedEntities: []string{"entity:ercot"},
		Probability:    0.10,
		Horizon:        time.Now().UTC().Add(6 * time.Hour),
		CreatedAt:      time.Now().UTC().Add(-10 * time.Minute),
		Summary:        "ERCOT emergency unlikely today",
	})
	if err != nil {
		t.Fatalf("RecordNewsroomGroundForecast: %v", err)
	}
	reg := &sources.Registry{UserAgent: "test", Sources: []sources.Source{{ID: sourceID, Type: sources.SourceTypeRSS, Name: "Wire", URL: feed.URL}}}
	rt.researchDeps = &researchtools.Dependencies{Sources: reg, Captures: &arrivalSink{seen: map[string]string{}}}
	var wakes []armedWake
	rt.SetScheduleActor(func(_ context.Context, _, _, toAgentID, kind, content, _, _ string, notBefore time.Time) error {
		wakes = append(wakes, armedWake{mailbox: toAgentID, kind: kind, content: content, notBefore: notBefore})
		return nil
	})
	if _, err := rt.StartSourceSchedule(ctx, owner, computer, sourceID, 10*time.Minute, 5); err != nil {
		t.Fatal(err)
	}
	if err := rt.HandleSourcePollDue(ctx, owner, computer, wakes[0].content); err != nil {
		t.Fatal(err)
	}
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue: %v", err)
	}

	tree, err := rt.WorldMachineNewsroomTree(ctx, owner, computer)
	if err != nil {
		t.Fatal(err)
	}
	saw := false
	for _, c := range tree.RecentSurpriseCasts {
		if c.ParentForecastID == fc.Envelope.ID && c.TargetChildDeskID == worldmachine.NewsroomBeatEntityID("energy") {
			saw = true
		}
	}
	if !saw {
		t.Fatalf("C3: the cutover arrival cast no surprise to the energy beat: %+v", tree.RecentSurpriseCasts)
	}
	if c := cutoverTaskCounts(t, s, owner, computer); c[types.ManagementTaskQueued] != 1 || c[types.ManagementTaskRunning] != 0 || c[types.ManagementTaskClosed] != 0 {
		t.Fatalf("C1: a surprising arrival tasks = %v; want one queued intake task", c)
	}
}

// C5: a Texture's raw read of a capture that arrived through the cutover path
// still scores the Capture Desk's compression (the audit floor).
func TestCaptureCutoverRawReadStillScoresCompression(t *testing.T) {
	ctx := context.Background()
	p := runCutoverPoll(t, "owner-cutover-score", "Rail union and freight carriers sign wage agreement")
	var captureID string
	for _, id := range p.sink.seen {
		captureID = id
	}
	if captureID == "" {
		t.Fatal("the poll captured nothing")
	}
	p.rt.researchDeps = &researchtools.Dependencies{Store: p.rt.store, Captures: wmStubCaptureSink{read: func(id string) (json.RawMessage, error) {
		if id != captureID {
			return nil, fmt.Errorf("not found")
		}
		return json.Marshal(map[string]any{
			"capture_id": captureID, "owner_id": p.owner, "title": "Rail union and freight carriers sign wage agreement",
			"blocks":      []map[string]any{{"id": "b1", "text": "Rail union negotiators and freight carriers signed a three-year wage agreement late Tuesday, ending the freight strike."}},
			"block_count": 1, "labels": []string{types.LabelWorldUntrusted},
		})
	}}}
	texExec := wmCaptureTestExec(p.owner, p.computer, "run-cutover-tex", agentprofile.Texture, "texture:cutover-story")
	texCtx := toolregistry.WithExecutionContext(ctx, texExec)
	if _, err := p.rt.deskEgress(texCtx, agentprofile.Texture, texExec, yaegikernel.ActionReadCapture, json.RawMessage(`{"capture_id":"`+captureID+`"}`)); err != nil {
		t.Fatalf("ActionReadCapture: %v", err)
	}
	if err := p.rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatal(err)
	}
	_, raw, scored := p.rt.CaptureReadAuditCounts("run-cutover-tex")
	if raw != 1 || scored != 1 {
		t.Fatalf("C5: audit counts raw=%d scored=%d; want the raw read scored once", raw, scored)
	}
	snap, err := p.rt.store.WorldMachine(p.owner, p.computer).Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	diff, err := worldmachine.SelfVsExternalDifference(snap, worldmachine.CaptureReadEventID(captureID))
	if err != nil || diff.ExternalCount != 1 {
		t.Fatalf("C5: external score count = %+v, %v; want 1", diff, err)
	}
}

// C7: an official_single_outlet event record is not routed away from
// management, which asks research for the second source; it still wakes.
func TestCaptureCutoverOfficialSingleOutletStillWakesManagement(t *testing.T) {
	f := newDelegationFixture(t, "owner-cutover-official")
	event := &types.CaptureEvent{EventID: "ev-official", Reason: types.CaptureEventOfficial, Headline: "Ministry statement", Origins: []string{"ministry.example"}}
	req, err := capturesRecordRequest(f.owner, f.computer, "event:ev-official", "event-official:ev-official", false, event,
		[]types.CaptureArrival{{CaptureID: "cap-off1", Title: "Ministry statement", URL: "https://ministry.example/1", SourceID: "rss:m"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.rt.commitCapturesRecord(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	rec := f.record("event-official:ev-official")
	if rec == nil || rec.Captures.RoutedTo != "" || !store.RecordWakesReader(*rec) {
		t.Fatalf("C7: official record = %+v; want it unrouted and waking management", rec.Captures)
	}
	if n := len(f.tasks(types.ManagementTaskQueued)); n != 0 {
		t.Fatalf("C7: %d tasks minted", n)
	}
	// A corroborated event record mints its intake task like a poll's arrival.
	corr := &types.CaptureEvent{EventID: "ev-corr", Reason: types.CaptureEventCorroborated, Origins: []string{"a.example", "b.example"}}
	creq, _ := capturesRecordRequest(f.owner, f.computer, "event:ev-corr", "event-corr:ev-corr", false, corr,
		[]types.CaptureArrival{{CaptureID: "cap-cor1", Title: "Harbor strike", URL: "https://a.example/1", SourceID: "rss:a"}})
	if err := f.rt.commitCapturesRecord(context.Background(), creq); err != nil {
		t.Fatal(err)
	}
	if c := f.record("event-corr:ev-corr"); c == nil || c.Captures.RoutedTo != "" || len(c.Captures.StartedTasks) != 1 || store.RecordWakesReader(*c) {
		t.Fatalf("a corroborated event record = %+v; want an intake task started and no main-run wake", c.Captures)
	}
	if n := len(f.tasks(types.ManagementTaskQueued)); n != 1 {
		t.Fatalf("a corroborated event record minted %d tasks, want 1", n)
	}
}

// legacyDelegatedTask commits an arrival whose task names a delegating run, as
// choir.Delegate's tasks do, so it is not legacy arrival backlog.
func (f *delegationFixture) legacyDelegatedTask(source, parentRun string, items ...types.CaptureArrival) types.ManagementTask {
	f.t.Helper()
	req, err := captureArrivalRequest(f.owner, f.computer, source, items)
	if err != nil {
		f.t.Fatal(err)
	}
	ctx := withKindCustodian(context.Background(), "choir.management_task")
	planned, started, err := f.rt.withIntakeTask(ctx, req)
	if err != nil || !started {
		f.t.Fatalf("plan %s: %v %v", source, started, err)
	}
	for i := range planned.Tasks {
		planned.Tasks[i].ParentRunID = parentRun
	}
	if planned.CommandDigest, err = store.ComputeCommitInboxRecordsDigest(planned); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.s.CommitInboxRecords(ctx, planned); err != nil {
		f.t.Fatal(err)
	}
	return f.task(planned.Tasks[0].TaskID)
}

// C6: the supersede sweep closes only the legacy queued arrival intake tasks.
func TestCaptureCutoverSupersedeLegacyIntakeTasks(t *testing.T) {
	f := newDelegationFixture(t, "owner-cutover-supersede")
	ctx := context.Background()
	cap := func(id string) types.CaptureArrival {
		return types.CaptureArrival{CaptureID: id, Title: id, URL: "https://sup.example/" + id}
	}
	f.arrive("rss:s1", cap("cap-s1a"), cap("cap-s1b"))
	f.arrive("rss:s2", cap("cap-s2"))
	f.arrive("rss:s3", cap("cap-s3"))
	f.arrive("rss:s4", cap("cap-s4"))
	delegated := f.legacyDelegatedTask("rss:dg", "run-management-1", cap("cap-dg"))
	queued := f.tasks(types.ManagementTaskQueued)
	if len(queued) != 5 {
		t.Fatalf("setup: %d queued tasks, want 5", len(queued))
	}
	// One legacy task is running: not ours to close.
	running, err := f.s.ClaimManagementTask(withKindCustodian(ctx, "choir.management_task"), f.owner, f.computer, queued[0].TaskID, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	wakesBefore := f.outboxWakes(f.management(), "")

	// A bounded pass closes only its limit, oldest first.
	res, err := f.rt.SupersedeLegacyIntakeTasks(ctx, f.owner, f.computer, 2)
	if err != nil {
		t.Fatal(err)
	}
	if res.Superseded != 2 || res.Remaining != 1 {
		t.Fatalf("bounded pass = %+v; want 2 superseded, 1 remaining", res)
	}
	// An unbounded pass closes the rest of the legacy backlog.
	res, err = f.rt.SupersedeLegacyIntakeTasks(ctx, f.owner, f.computer, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Superseded != 1 || res.Remaining != 0 {
		t.Fatalf("second pass = %+v; want the last legacy task superseded", res)
	}
	// Idempotent: a third pass closes nothing.
	if res, err = f.rt.SupersedeLegacyIntakeTasks(ctx, f.owner, f.computer, 0); err != nil || res.Superseded != 0 {
		t.Fatalf("third pass = %+v, %v; want nothing closed", res, err)
	}

	closed := f.tasks(types.ManagementTaskClosed)
	if len(closed) != 3 {
		t.Fatalf("closed tasks = %d, want 3 (rows kept, not deleted)", len(closed))
	}
	for _, task := range closed {
		if task.ClosureReason != types.TaskClosureSuperseded || task.State != types.ManagementTaskClosed || task.ClosingRecordID == "" {
			t.Fatalf("closed task = %+v; want closure reason superseded with its closing Report", task)
		}
		report := f.closingReport(task)
		if report.TaskOutcome == nil || report.TaskOutcome.Reason != types.TaskClosureSuperseded || !strings.Contains(report.TaskOutcome.Note, "Capture Desk") {
			t.Fatalf("closing Report = %+v; want the superseded reason and its note on the tape", report.TaskOutcome)
		}
		if store.RecordWakesReader(report) {
			t.Fatal("a superseded closing Report wakes management")
		}
		for _, id := range task.LeasedCaptures {
			d, _, err := f.s.CaptureDispositionOf(ctx, f.owner, f.computer, id)
			if err != nil || d.Fate != "" || d.Kind != "" {
				t.Fatalf("capture %s after supersede = %+v, %v; want released, unfated and undisposed", id, d, err)
			}
			// The lease is released: the capture can be delegated again.
			if ok, err := f.rt.captureDelegable(ctx, f.owner, f.computer, id); err != nil || !ok {
				t.Fatalf("capture %s is not delegable again after supersede: %v, %v", id, ok, err)
			}
		}
	}
	// The running task and the management-delegated task are untouched.
	if got := f.task(running.TaskID); got.State != types.ManagementTaskRunning {
		t.Fatalf("running task = %+v; want it left running", got)
	}
	if got := f.task(delegated.TaskID); got.State != types.ManagementTaskQueued {
		t.Fatalf("delegated task = %+v; want it left queued", got)
	}
	// The sweep woke no one and started no next task.
	if after := f.outboxWakes(f.management(), ""); after != wakesBefore {
		t.Fatalf("management wakes %d -> %d across the sweep", wakesBefore, after)
	}
	if n := len(f.tasks(types.ManagementTaskRunning)); n != 1 {
		t.Fatalf("running tasks = %d after the sweep, want only the one already running", n)
	}
}

// C6-race: store.taskPlan.closeTask enforces the queued precondition under its
// commit lock, so a superseded closure can never close a running task directly
// or under concurrent ClaimManagementTask + SupersedeLegacyIntakeTasks races.
func TestCaptureCutoverSupersedeStoreGuardAndConcurrentClaim(t *testing.T) {
	f := newDelegationFixture(t, "owner-cutover-supersede-race")
	ctx := context.Background()
	custCtx := withKindCustodian(ctx, "choir.management_task")
	const nTasks = 12
	for i := 0; i < nTasks; i++ {
		id := fmt.Sprintf("cap-race-%02d", i)
		f.arrive(fmt.Sprintf("rss:r%02d", i), types.CaptureArrival{
			CaptureID: id, Title: id, URL: "https://race.example/" + id,
		})
	}
	queued := f.tasks(types.ManagementTaskQueued)
	if len(queued) != nTasks {
		t.Fatalf("setup: %d queued tasks, want %d", len(queued), nTasks)
	}

	// 1. Direct store commit of a superseded closure against a running task is refused atomically.
	claimed0, err := f.s.ClaimManagementTask(custCtx, f.owner, f.computer, queued[0].TaskID, time.Now().UTC())
	if err != nil {
		t.Fatalf("claim task 0: %v", err)
	}
	closing := types.NewTaskClosingReport(claimed0, types.TaskClosureSuperseded, supersededClosureNote, "", claimed0.RunID, time.Now().UTC().Format(time.RFC3339Nano))
	closing.ComputerID = f.computer
	req := types.CommitInboxRecordsRequest{
		OwnerID: f.owner, ComputerID: f.computer,
		CommandID: "task-closure:" + closing.RecordID,
		Records:   []types.CommitmentRecord{closing},
	}
	if req.CommandDigest, err = store.ComputeCommitInboxRecordsDigest(req); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.CommitInboxRecords(custCtx, req); !errors.Is(err, store.ErrInboxRefused) {
		t.Fatalf("direct supersede commit on running task: err=%v, want ErrInboxRefused", err)
	}
	if got := f.task(claimed0.TaskID); got.State != types.ManagementTaskRunning {
		t.Fatalf("task 0 after refused supersede = %+v, want running", got)
	}

	// 2. Concurrent ClaimManagementTask vs SupersedeLegacyIntakeTasks across remaining queued tasks.
	rest := queued[1:]
	claimed := make([]string, 0, len(rest))
	var claimedMu sync.Mutex
	var wg sync.WaitGroup
	start := make(chan struct{})
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		for _, task := range rest {
			if _, err := f.s.ClaimManagementTask(custCtx, f.owner, f.computer, task.TaskID, time.Now().UTC()); err == nil {
				claimedMu.Lock()
				claimed = append(claimed, task.TaskID)
				claimedMu.Unlock()
			}
		}
	}()
	var sweepRes SupersedeSweepResult
	var sweepErr error
	go func() {
		defer wg.Done()
		<-start
		sweepRes, sweepErr = f.rt.SupersedeLegacyIntakeTasks(ctx, f.owner, f.computer, 0)
	}()
	close(start)
	wg.Wait()
	if sweepErr != nil {
		t.Fatalf("concurrent supersede sweep: %v", sweepErr)
	}

	// Every task whose ClaimManagementTask succeeded MUST still be running (never overwritten by superseded).
	claimedSet := map[string]bool{claimed0.TaskID: true}
	for _, id := range claimed {
		claimedSet[id] = true
		if got := f.task(id); got.State != types.ManagementTaskRunning {
			t.Fatalf("claimed task %s ended in state=%s reason=%s, want running", id, got.State, got.ClosureReason)
		}
	}
	// Every unclaimed task must be closed with superseded; none may remain queued.
	for _, task := range rest {
		got := f.task(task.TaskID)
		if claimedSet[task.TaskID] {
			continue
		}
		if got.State != types.ManagementTaskClosed || got.ClosureReason != types.TaskClosureSuperseded {
			t.Fatalf("unclaimed task %s = state:%s reason:%s, want closed/superseded (sweep=%+v)", task.TaskID, got.State, got.ClosureReason, sweepRes)
		}
	}
	if left := len(f.tasks(types.ManagementTaskQueued)); left != 0 {
		t.Fatalf("%d queued tasks left after concurrent claim + sweep", left)
	}
}
