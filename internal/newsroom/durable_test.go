package newsroom

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// Failure list, written before implementing the durable guest-store adapter:
//   - durable open writes no guest-store state.db/worldmachine/commitments/trajectories;
//   - durable research still returns the scripted Scenario.Research answer instead of evidence from guest captures;
//   - two desks asking the same question persist two precommitment records instead of one deduped cast;
//   - Sports or front trajectory has no durable choir.trajectory record or latest snapshot pointer;
//   - stop/reopen replays processed batches, duplicates worldmachine events/wakes/revisions/research calls, or loses matches/editions/witnesses;
//   - reopening a clean checkpoint writes new trajectory/learning/worldmachine records (history replay);
//   - an open research obligation survives reopen or is resumed, or completed research/publications are repeated;
//   - production-shaped CaptureIngestInput adapter drifts from the scenario path or duplicates capture delivery after reopen;
//   - revision identity is re-created (v1 duplicated) or a correction after reopen creates a duplicate route/revision.
//
// Tests first: these fail before durable.go/durable_state.go/adapter.go exist.

type countingResearchExecutor struct {
	inner EvidenceResearchExecutor
	mu    sync.Mutex
	calls map[string]int
	order []string
}

func newCountingResearchExecutor() *countingResearchExecutor {
	return &countingResearchExecutor{calls: map[string]int{}}
}

func (c *countingResearchExecutor) Execute(ctx context.Context, in ResearchInput) (ResearchResult, error) {
	c.mu.Lock()
	c.calls[in.QuestionKey]++
	c.order = append(c.order, in.QuestionKey)
	c.mu.Unlock()
	return c.inner.Execute(ctx, in)
}

func (c *countingResearchExecutor) total() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, v := range c.calls {
		n += v
	}
	return n
}

func (c *countingResearchExecutor) count(key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls[key]
}

func openDurableTest(t *testing.T, sc Scenario, dir string, fresh bool, exec ResearchExecutor) *Engine {
	t.Helper()
	opts := DurableOptions{
		GuestStorePath: filepath.Join(dir, "guest"),
		ProjectionPath: filepath.Join(dir, "editorial.db"),
		Fresh:          fresh,
		Research:       exec,
	}
	eng, err := OpenDurable(context.Background(), sc, opts)
	if err != nil {
		t.Fatalf("OpenDurable fresh=%v: %v", fresh, err)
	}
	return eng
}

func durableWorkingSet(t *testing.T, eng *Engine) string {
	t.Helper()
	snap, err := eng.wm.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("worldmachine snapshot: %v", err)
	}
	return shaHex(mustJSON(worldSnapshotDigest(snap)))
}

func captureInputFromDelivery(d Delivery) worldmachine.CaptureIngestInput {
	meta := map[string]string{
		"delivery_id":  d.DeliveryID,
		"body":         d.Body,
		"kind":         d.Kind,
		"delivered_at": d.DeliveredAt.UTC().Format(time.RFC3339Nano),
		"available_at": d.AvailableAt.UTC().Format(time.RFC3339Nano),
	}
	if len(d.Questions) > 0 {
		raw, _ := json.Marshal(d.Questions)
		meta["questions"] = string(raw)
	}
	return worldmachine.CaptureIngestInput{
		CaptureID:       d.CaptureID,
		URL:             d.URL,
		Title:           d.Title,
		Summary:         d.Body,
		OriginPublisher: d.Publisher,
		ExtraMetadata:   meta,
		ArrivedAt:       d.DeliveredAt,
		PublishedAt:     d.AvailableAt.UTC().Format(time.RFC3339Nano),
		Mentions:        append([]string(nil), d.Entities...),
	}
}

func batchToCaptureBatch(b Batch) CaptureBatch {
	cb := CaptureBatch{
		ID:                      b.ID,
		At:                      b.At,
		Tick:                    b.Tick,
		Edition:                 b.Edition,
		RedeliverLastNomination: b.RedeliverLastNomination,
	}
	for _, d := range b.Deliveries {
		cb.Captures = append(cb.Captures, captureInputFromDelivery(d))
	}
	return cb
}

func TestDurableGuestStorageTrajectoriesResearchAndRevisionIdentity(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	sc.Research[0].Answer = "SCRIPTED FIXTURE ANSWER MUST NOT APPEAR"
	dir := t.TempDir()
	eng := openDurableTest(t, sc, dir, true, nil)
	for i := range sc.Batches {
		if err := eng.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("ProcessBatch %s: %v", sc.Batches[i].ID, err)
		}
	}
	r := eng.BuildReceipt()

	// Real guest state.db was written, with worldmachine relations persisted.
	statePath := eng.guest.StatePath()
	if st, err := os.Stat(statePath); err != nil || st.Size() == 0 {
		t.Fatalf("guest state.db missing or empty at %s: %v", statePath, err)
	}
	guestWM := eng.guest.WorldMachine(sc.OwnerID, sc.ComputerID)
	snap, err := guestWM.Snapshot(ctx)
	if err != nil {
		t.Fatalf("guest worldmachine snapshot: %v", err)
	}
	if len(snap.Sources) == 0 || len(snap.Events) == 0 || len(snap.Citations) == 0 || len(snap.Settlements) == 0 {
		t.Fatalf("guest worldmachine missing persisted relations: sources=%d events=%d citations=%d settlements=%d",
			len(snap.Sources), len(snap.Events), len(snap.Citations), len(snap.Settlements))
	}
	if len(snap.Sources) != r.Head.WorldMachineSources || len(snap.Events) != r.Head.WorldMachineEvents {
		t.Fatalf("guest worldmachine counts differ from receipt head: sources %d/%d events %d/%d",
			len(snap.Sources), r.Head.WorldMachineSources, len(snap.Events), r.Head.WorldMachineEvents)
	}
	bodyPersisted := false
	for _, src := range snap.Sources {
		if strings.Contains(src.Metadata["title"], "Storm warning closes Crypto.com Arena") && strings.Contains(src.Metadata["body"], "storm warning closed Crypto.com Arena") {
			bodyPersisted = true
		}
	}
	if !bodyPersisted {
		t.Fatalf("capture title/body not persisted in guest worldmachine source metadata")
	}

	// Durable Sports and front trajectories are real choir.trajectory records
	// pointing to persisted snapshot records, and snapshot bodies decode.
	for deskID, role := range map[string]string{
		worldmachine.NewsroomBeatEntityID("sports"): "beat",
		worldmachine.NewsroomFrontEntityID:          "front",
	} {
		tid := deskTrajectoryID(sc.OwnerID, sc.ComputerID, deskID)
		traj, err := eng.guest.GetTrajectory(ctx, sc.OwnerID, tid)
		if err != nil {
			t.Fatalf("GetTrajectory(%s): %v", deskID, err)
		}
		if traj.SubjectRefs["desk_id"] != deskID || traj.SubjectRefs["role"] != role {
			t.Fatalf("trajectory %s subject refs = %+v", deskID, traj.SubjectRefs)
		}
		if traj.SubjectRefs["latest_snapshot_record"] == "" || traj.SubjectRefs["latest_engine_record"] == "" {
			t.Fatalf("trajectory %s missing latest snapshot pointers: %+v", deskID, traj.SubjectRefs)
		}
		rec, err := eng.guest.GetCommitmentRecord(ctx, sc.OwnerID, sc.ComputerID, traj.SubjectRefs["latest_snapshot_record"])
		if err != nil || rec == nil || rec.Learning == nil || rec.Learning.DeskTrajectory == nil {
			t.Fatalf("trajectory snapshot record for %s missing: rec=%v err=%v", deskID, rec, err)
		}
		dt := rec.Learning.DeskTrajectory
		if dt.Schema != DurableTrajectorySchema || dt.DeskID != deskID || dt.Role != role || len(dt.State) == 0 {
			t.Fatalf("trajectory snapshot for %s = schema %q desk %q role %q state bytes %d", deskID, dt.Schema, dt.DeskID, dt.Role, len(dt.State))
		}
	}

	// Research answers come from durable captures, not the scripted fixture.
	run := findResearch(t, r, "arena-closure-cause")
	if strings.Contains(run.Answer, "SCRIPTED FIXTURE ANSWER") {
		t.Fatalf("durable research used scripted fixture answer: %q", run.Answer)
	}
	if !strings.Contains(run.Answer, "Storm warning closes Crypto.com Arena") || !containsString(run.EvidenceCaptureIDs, "cap-geo-1") {
		t.Fatalf("durable research answer/evidence not derived from capture: answer=%q evidence=%v", run.Answer, run.EvidenceCaptureIDs)
	}
	// Cross-desk equivalent question has one deduped precommitment and both
	// interested desks receive attributed reports, all persisted in guest store.
	if len(run.Casts) != 1 {
		t.Fatalf("durable cross-desk research casts = %d, want 1 deduped precommitment", len(run.Casts))
	}
	if len(run.Reports) != 2 || len(run.Attributions) != 2 {
		t.Fatalf("durable research reports=%d attributions=%d, want 2 each", len(run.Reports), len(run.Attributions))
	}
	if len(run.Reuses) < 1 || len(run.Requests) < 3 {
		t.Fatalf("durable research reuse not persisted: reuses=%d requests=%d", len(run.Reuses), len(run.Requests))
	}
	cast := run.Casts[0]
	if !strings.HasPrefix(run.ID, inquiryKind+":") || cast.Provenance.AgentID != fixtureResearchActor || cast.RecordID != inquiryKind+":cast:"+run.ID || strings.Contains(string(mustJSON(run)), "desk:research") {
		t.Fatal("durable receipt attributed an offline inquiry to the registered desk")
	}
	if cast.Kind != types.CommitmentKindPrecommit || cast.Precommit == nil {
		t.Fatalf("durable research cast is not a precommitment record: %+v", cast)
	}
	if cast.SubjectRefs["question_key"] != "arena-closure-cause" || !strings.Contains(cast.SubjectRefs["desk_ids"], worldmachine.NewsroomBeatEntityID("sports")) || !strings.Contains(cast.SubjectRefs["desk_ids"], worldmachine.NewsroomBeatEntityID("geography")) {
		t.Fatalf("durable deduped precommit subject refs = %+v", cast.SubjectRefs)
	}
	storedCast, err := eng.guest.GetCommitmentRecord(ctx, sc.OwnerID, sc.ComputerID, cast.RecordID)
	if err != nil || storedCast == nil || storedCast.Precommit == nil {
		t.Fatalf("deduped research precommit not in guest store: rec=%v err=%v", storedCast, err)
	}
	for _, rep := range run.Reports {
		storedRep, err := eng.guest.GetCommitmentRecord(ctx, sc.OwnerID, sc.ComputerID, rep.RecordID)
		if err != nil || storedRep == nil || storedRep.Report == nil {
			t.Fatalf("research report %s not in guest store: rec=%v err=%v", rep.RecordID, storedRep, err)
		}
	}

	// Learning records from the existing learning inbox machinery include
	// Sports and front desk trajectory updates and snapshots.
	learning, err := eng.guest.ListInboxRecords(ctx, sc.OwnerID, sc.ComputerID, "learning:"+sc.OwnerID, 0, 0)
	if err != nil {
		t.Fatalf("list learning inbox: %v", err)
	}
	sawBeatAction, sawFrontAction, sawSnapshot := false, false, false
	for _, rec := range learning {
		if rec.Learning == nil {
			continue
		}
		if rec.Learning.DeskTrajectory != nil {
			sawSnapshot = true
		}
		if rec.Learning.Action == "desk_trajectory_update" && rec.Learning.Desk == worldmachine.NewsroomBeatEntityID("sports") {
			sawBeatAction = true
		}
		if rec.Learning.Action == "front_edition" && rec.Learning.Desk == worldmachine.NewsroomFrontEntityID {
			sawFrontAction = true
		}
	}
	if !sawBeatAction || !sawFrontAction || !sawSnapshot {
		t.Fatalf("learning records missing: beat_action=%v front_action=%v snapshot=%v (total %d)", sawBeatAction, sawFrontAction, sawSnapshot, len(learning))
	}

	// Revision identity is durable in guest worldmachine revision events with
	// one event per revision identity, never duplicated.
	revEvents := map[string]int{}
	for _, ev := range snap.Events {
		if strings.HasPrefix(ev.Envelope.ID, "wm:texture_rev:") {
			revEvents[ev.Envelope.ID]++
		}
	}
	final := findPublication(t, r, "sports", "Lakers beat Celtics")
	if len(final.Revisions) != 2 || len(revEvents) < 5 {
		t.Fatalf("revision identity persisted events=%d publications revisions=%d", len(revEvents), len(final.Revisions))
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestDurableStopReopenIncrementalParityNoHistoryReplay(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	prefix := 10 // through edition-2; leaves correction/delayed/edition-3/4/noop after restart

	fullExec := newCountingResearchExecutor()
	fullDir := t.TempDir()
	full := openDurableTest(t, sc, fullDir, true, fullExec)
	for i := range sc.Batches {
		if err := full.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("full ProcessBatch %s: %v", sc.Batches[i].ID, err)
		}
	}
	fullReceipt := full.BuildReceipt()
	if err := full.Close(); err != nil {
		t.Fatalf("close full: %v", err)
	}

	partDir := t.TempDir()
	firstExec := newCountingResearchExecutor()
	part := openDurableTest(t, sc, partDir, true, firstExec)
	for i := 0; i < prefix; i++ {
		if err := part.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("prefix ProcessBatch %s: %v", sc.Batches[i].ID, err)
		}
	}
	beforeCloseDigest := durableWorkingSet(t, part)
	wakesBefore := len(part.wakes)
	learningBefore, err := part.guest.ListInboxRecords(ctx, sc.OwnerID, sc.ComputerID, "learning:"+sc.OwnerID, 0, 0)
	if err != nil {
		t.Fatalf("learning before close: %v", err)
	}
	witnessBefore, err := part.WitnessEdition(ctx, 1)
	if err != nil {
		t.Fatalf("witness before close: %v", err)
	}
	if err := part.Close(); err != nil {
		t.Fatalf("close prefix: %v", err)
	}

	reopenExec := newCountingResearchExecutor()
	reopened := openDurableTest(t, sc, partDir, false, reopenExec)
	defer reopened.Close()
	if reopened.processedBatches != prefix {
		t.Fatalf("reopened processedBatches = %d, want %d", reopened.processedBatches, prefix)
	}
	// Clean reopen reads the latest checkpoint and writes nothing / replays nothing.
	if got := durableWorkingSet(t, reopened); got != beforeCloseDigest {
		t.Fatalf("clean reopen changed worldmachine working set: %s != %s", got, beforeCloseDigest)
	}
	if len(reopened.wakes) != wakesBefore {
		t.Fatalf("clean reopen replayed wakes: %d != %d", len(reopened.wakes), wakesBefore)
	}
	learningAfter, err := reopened.guest.ListInboxRecords(ctx, sc.OwnerID, sc.ComputerID, "learning:"+sc.OwnerID, 0, 0)
	if err != nil {
		t.Fatalf("learning after reopen: %v", err)
	}
	if len(learningAfter) != len(learningBefore) {
		t.Fatalf("clean reopen wrote %d new learning records", len(learningAfter)-len(learningBefore))
	}
	witnessAfter, err := reopened.WitnessEdition(ctx, 1)
	if err != nil {
		t.Fatalf("witness after reopen: %v", err)
	}
	if witnessAfter.Digest != witnessBefore.Digest {
		t.Fatalf("reopened earlier edition witness changed: %s != %s", witnessAfter.Digest, witnessBefore.Digest)
	}
	if reopenExec.total() != 0 {
		t.Fatalf("clean reopen called research executor %d times", reopenExec.total())
	}

	// Continue the suffix incrementally from the persisted state.
	for i := prefix; i < len(sc.Batches); i++ {
		if err := reopened.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("reopened ProcessBatch %s: %v", sc.Batches[i].ID, err)
		}
	}
	resumedReceipt := reopened.BuildReceipt()
	if resumedReceipt.Digest != fullReceipt.Digest {
		t.Fatalf("incremental resumed receipt digest %s != full %s", resumedReceipt.Digest, fullReceipt.Digest)
	}
	if resumedReceipt.Restart != nil {
		t.Fatalf("clean reopen recorded restart closure: %+v", resumedReceipt.Restart)
	}
	// Only the new closure-extension question was called after reopen; prior
	// equivalent research and duplicate captures did not re-call the executor.
	if reopenExec.count("closure-extension") != 1 || reopenExec.count("arena-closure-cause") != 0 {
		t.Fatalf("post-reopen research calls = %+v, want only closure-extension once", reopenExec.calls)
	}
	if firstExec.count("arena-closure-cause") != 1 {
		t.Fatalf("prefix research calls = %+v, want arena-closure-cause once", firstExec.calls)
	}
	// Revision identity after reopen: correction creates v2 on the existing
	// route exactly once; the duplicate correction/repost batch changes nothing.
	final := findPublication(t, resumedReceipt, "sports", "Lakers beat Celtics")
	if len(final.Revisions) != 2 || final.Revisions[1].SupersedesRevisionID != final.Revisions[0].RevisionID {
		t.Fatalf("reopened revision identity = %+v, want v2 superseding v1", final.Revisions)
	}
	if got := wakesInBatch(resumedReceipt, "b12-duplicate-correction-and-repost"); len(got) != 0 {
		t.Fatalf("duplicate correction/repost woke desks after reopen: %+v", got)
	}
}

func TestDurableInterruptedObligationClosesWithoutRestoreOrRepeat(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	// Add an unmatched question to b08; the evidence executor leaves it pending.
	for i := range sc.Batches {
		if sc.Batches[i].ID == "b08-geo-corroboration" {
			sc.Batches[i].Deliveries[0].Questions = append(sc.Batches[i].Deliveries[0].Questions, "unmatched-obligation-question")
		}
	}
	prefix := 8
	dir := t.TempDir()
	exec := newCountingResearchExecutor()
	eng1 := openDurableTest(t, sc, dir, true, exec)
	for i := 0; i < prefix; i++ {
		if err := eng1.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("prefix ProcessBatch %s: %v", sc.Batches[i].ID, err)
		}
	}
	arc := eng1.Archive()
	if len(arc.OpenObligations) == 0 {
		t.Fatalf("expected a persisted open obligation before interruption")
	}
	// The deduped research precommitment is durable before the answer exists.
	precommit, err := eng1.guest.GetCommitmentRecord(ctx, sc.OwnerID, sc.ComputerID, "inquiry:cast:inquiry:unmatched-obligation-question")
	if err != nil || precommit == nil || precommit.Precommit == nil {
		t.Fatalf("pending research precommit not persisted before answer: rec=%v err=%v", precommit, err)
	}
	eventsBefore, err := eng1.guest.WorldMachine(sc.OwnerID, sc.ComputerID).Snapshot(ctx)
	if err != nil {
		t.Fatalf("snapshot before close: %v", err)
	}
	beforeEvents := len(eventsBefore.Events)
	if err := eng1.Close(); err != nil {
		t.Fatalf("close prefix: %v", err)
	}

	reopenExec := newCountingResearchExecutor()
	eng2 := openDurableTest(t, sc, dir, false, reopenExec)
	// Reopen closes the persisted obligation without resuming it and without
	// calling the research executor.
	if eng2.restart == nil || len(eng2.restart.ClosedObligations) == 0 {
		t.Fatalf("interrupted reopen did not close persisted obligation: %+v", eng2.restart)
	}
	for _, ob := range eng2.restart.ClosedObligations {
		if ob.Reason != "interrupted by a restart" || ob.Resumed {
			t.Fatalf("closed obligation = %+v, want interrupted and not resumed", ob)
		}
	}
	if len(eng2.openObligations) != 0 {
		t.Fatalf("reopen restored in-flight obligations: %+v", eng2.openObligations)
	}
	if reopenExec.total() != 0 {
		t.Fatalf("reopen called research executor for interrupted obligation: %+v", reopenExec.calls)
	}
	snapAfterReopen, err := eng2.guest.WorldMachine(sc.OwnerID, sc.ComputerID).Snapshot(ctx)
	if err != nil {
		t.Fatalf("snapshot after reopen: %v", err)
	}
	if len(snapAfterReopen.Events) != beforeEvents {
		t.Fatalf("reopen replayed worldmachine events: %d -> %d", beforeEvents, len(snapAfterReopen.Events))
	}
	for i := prefix; i < len(sc.Batches); i++ {
		if err := eng2.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("resumed ProcessBatch %s: %v", sc.Batches[i].ID, err)
		}
	}
	receipt := eng2.BuildReceipt()
	pending := findResearch(t, receipt, "unmatched-obligation-question")
	if pending.Status != "interrupted_by_restart" || pending.ClosedReason != "interrupted by a restart" {
		t.Fatalf("pending research = status %q reason %q", pending.Status, pending.ClosedReason)
	}
	if exec.count("unmatched-obligation-question") != 1 || reopenExec.count("unmatched-obligation-question") != 0 {
		t.Fatalf("pending research call counts prefix=%d reopen=%d, want 1/0", exec.count("unmatched-obligation-question"), reopenExec.count("unmatched-obligation-question"))
	}
	// Completed research/publications were not repeated by the restart.
	arenaRuns := 0
	for _, run := range receipt.ResearchRuns {
		if run.QuestionKey == "arena-closure-cause" {
			arenaRuns++
			if run.Status != "completed" || len(run.Casts) != 1 {
				t.Fatalf("completed research changed after restart: %+v", run)
			}
		}
	}
	if arenaRuns != 1 {
		t.Fatalf("completed research runs = %d, want 1", arenaRuns)
	}
	if len(receipt.Publications) != 4 {
		t.Fatalf("publications after restart = %d, want 4", len(receipt.Publications))
	}
	// Persisted obligation closure survives another clean open (no restore).
	if err := eng2.Close(); err != nil {
		t.Fatalf("close eng2: %v", err)
	}
	eng3 := openDurableTest(t, sc, dir, false, nil)
	defer eng3.Close()
	if len(eng3.openObligations) != 0 {
		t.Fatalf("second reopen restored closed obligation: %+v", eng3.openObligations)
	}
	if len(eng3.wakes) != len(receipt.Wakes) {
		t.Fatalf("second reopen replayed wakes: %d != %d", len(eng3.wakes), len(receipt.Wakes))
	}
}

func TestProductionCaptureAdapterWithDisposableStore(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	// Durable scenario path baseline in its own disposable store.
	baseDir := t.TempDir()
	base := openDurableTest(t, sc, baseDir, true, nil)
	for i := range sc.Batches {
		if err := base.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("baseline ProcessBatch %s: %v", sc.Batches[i].ID, err)
		}
	}
	baseReceipt := base.BuildReceipt()
	if err := base.Close(); err != nil {
		t.Fatalf("close baseline: %v", err)
	}

	// Production-shaped worldmachine.CaptureIngestInput batches through the
	// capture-to-desk adapter on a disposable real guest store.
	adDir := t.TempDir()
	adExec := newCountingResearchExecutor()
	ad := openDurableTest(t, sc, adDir, true, adExec)
	adapter := ad.Adapter()
	prefix := 10
	for i := 0; i < prefix; i++ {
		if err := adapter.Submit(ctx, batchToCaptureBatch(sc.Batches[i])); err != nil {
			t.Fatalf("adapter prefix Submit %s: %v", sc.Batches[i].ID, err)
		}
	}
	// Reopen the same disposable guest store and continue through the adapter.
	if err := ad.Close(); err != nil {
		t.Fatalf("close adapter prefix: %v", err)
	}
	adReopen := openDurableTest(t, sc, adDir, false, adExec)
	adapter = adReopen.Adapter()
	for i := prefix; i < len(sc.Batches); i++ {
		if err := adapter.Submit(ctx, batchToCaptureBatch(sc.Batches[i])); err != nil {
			t.Fatalf("adapter Submit %s: %v", sc.Batches[i].ID, err)
		}
	}
	adReceipt := adReopen.BuildReceipt()
	if adReceipt.Digest != baseReceipt.Digest {
		t.Fatalf("adapter receipt digest %s != scenario baseline %s", adReceipt.Digest, baseReceipt.Digest)
	}
	// Submitting an already processed batch ID is an idempotent no-op.
	beforeEvents := len(adReopen.wmEventsForTest(t))
	if err := adapter.Submit(ctx, batchToCaptureBatch(sc.Batches[0])); err != nil {
		t.Fatalf("duplicate batch Submit: %v", err)
	}
	if got := len(adReopen.wmEventsForTest(t)); got != beforeEvents {
		t.Fatalf("duplicate batch changed worldmachine events: %d -> %d", beforeEvents, got)
	}
	// A duplicate capture delivered as a new batch after reopen is a no-op:
	// no wake, no revision, no research call.
	if err := adapter.Submit(ctx, CaptureBatch{
		ID: "adapter-duplicate-after-reopen",
		At: time.Date(2026, 12, 27, 13, 35, 0, 0, time.UTC),
		Captures: []worldmachine.CaptureIngestInput{captureInputFromDelivery(Delivery{
			DeliveryID: "d-sports-3-dup-adapter", CaptureID: "cap-sports-3", Publisher: "la-times",
			URL:      "https://example.invalid/la-times/correction-lakers-celtics-score",
			Title:    "Correction: Lakers beat Celtics 112-110 in NBA final",
			Body:     "Correction: an earlier report said 112-108. The final score was 112-110.",
			Entities: []string{"entity:basketball", "entity:nba", "entity:team:lakers", "entity:team:celtics", "entity:venue:crypto-arena"},
			Kind:     "correction",
		})},
	}); err != nil {
		t.Fatalf("duplicate capture Submit: %v", err)
	}
	afterDup := adReopen.BuildReceipt()
	if len(afterDup.Wakes) != len(adReceipt.Wakes) || len(afterDup.Publications) != len(adReceipt.Publications) || len(afterDup.Editions) != len(adReceipt.Editions) {
		t.Fatalf("duplicate capture after reopen changed effects: wakes %d/%d pubs %d/%d editions %d/%d",
			len(afterDup.Wakes), len(adReceipt.Wakes), len(afterDup.Publications), len(adReceipt.Publications), len(afterDup.Editions), len(adReceipt.Editions))
	}
	if len(afterDup.DeliveryOutcomes) == 0 || afterDup.DeliveryOutcomes[len(afterDup.DeliveryOutcomes)-1].Status != "duplicate_capture" {
		t.Fatalf("duplicate capture after reopen outcome = %+v", afterDup.DeliveryOutcomes[len(afterDup.DeliveryOutcomes)-1])
	}
	if adExec.count("arena-closure-cause") != 1 || adExec.count("closure-extension") != 1 {
		t.Fatalf("adapter research calls across reopen = %+v, want each unique question once", adExec.calls)
	}
	if err := adReopen.Close(); err != nil {
		t.Fatalf("close adapter: %v", err)
	}
}

func TestDurableSubscriptionMatchesOnlyCaptureDeltasAfterReopen(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	dir := t.TempDir()
	eng := openDurableTest(t, sc, dir, true, nil)
	defer func() { _ = eng.Close() }()
	// Through b02: the sports corroboration prediction is open with no matches.
	for i := 0; i < 2; i++ {
		if err := eng.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("prefix ProcessBatch %s: %v", sc.Batches[i].ID, err)
		}
	}
	sportsFinal := findIncident(t, eng.BuildReceipt(), "sports", "Lakers beat Celtics")
	predBefore := findPrediction(t, eng.BuildReceipt(), "corroboration", sportsFinal.IncidentID)
	if predBefore.Status != "open" || len(predBefore.Matches) != 0 {
		t.Fatalf("prefix sports corroboration = %+v, want open with no matches", predBefore)
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("close prefix: %v", err)
	}
	// Reopen: the forecast subscription is durable in guest worldmachine.
	reopen := openDurableTest(t, sc, dir, false, nil)
	defer func() { _ = reopen.Close() }()
	snap, err := reopen.wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("snapshot after reopen: %v", err)
	}
	if _, ok := snap.Events[predBefore.EventID]; !ok {
		t.Fatalf("subscription %s did not survive guest-store reopen", predBefore.EventID)
	}
	// b03 delivers the new corroborating capture; only that delta matches.
	if err := reopen.ProcessBatch(ctx, 2); err != nil {
		t.Fatalf("b03 after reopen: %v", err)
	}
	r := reopen.BuildReceipt()
	predAfter := findPrediction(t, r, "corroboration", sportsFinal.IncidentID)
	if len(predAfter.Matches) != 1 || predAfter.Matches[0].CaptureID != "cap-sports-2" || predAfter.Status != "open_matched" {
		t.Fatalf("subscription delta match after reopen = %+v, want one cap-sports-2 match and open_matched", predAfter)
	}
	// Duplicate capture and duplicate batch after reopen add no matches/calls.
	if err := reopen.ProcessBatch(ctx, 3); err != nil {
		t.Fatalf("b04 duplicate after reopen: %v", err)
	}
	dup := reopen.BuildReceipt()
	if len(findPrediction(t, dup, "corroboration", sportsFinal.IncidentID).Matches) != 1 {
		t.Fatalf("duplicate capture added a subscription match: %+v", findPrediction(t, dup, "corroboration", sportsFinal.IncidentID).Matches)
	}
	if got := wakesInBatch(dup, "b04-duplicate-sports"); len(got) != 0 {
		t.Fatalf("duplicate capture woke desk after reopen: %+v", got)
	}
}

func (e *Engine) wmEventsForTest(t *testing.T) map[string]worldmachine.Event {
	t.Helper()
	snap, err := e.wm.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("wm snapshot: %v", err)
	}
	return snap.Events
}

func TestAdapterEditionNeedsCommittedEvidenceAndAdvancingClock(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	dir := t.TempDir()
	e := openDurableTest(t, sc, dir, true, newCountingResearchExecutor())
	first := batchToCaptureBatch(sc.Batches[0])
	edition := CaptureBatch{ID: "edition-only", At: first.At.Add(time.Hour), Edition: &EditionRequest{ID: "edition", Clock: first.At.Add(2 * time.Hour)}}
	if err := e.Adapter().Submit(ctx, edition); err == nil {
		t.Fatal("accepted edition without evidence")
	}
	for _, b := range sc.Batches[:2] {
		if err := e.Adapter().Submit(ctx, batchToCaptureBatch(b)); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e = openDurableTest(t, sc, dir, false, newCountingResearchExecutor())
	defer e.Close()
	if err := e.Adapter().Submit(ctx, CaptureBatch{ID: "stale", At: first.At, Tick: true}); err == nil {
		t.Fatal("accepted stale batch after reopen")
	}
	if err := e.Adapter().Submit(ctx, edition); err != nil {
		t.Fatal(err)
	}
	if err := e.Adapter().Submit(ctx, CaptureBatch{ID: "before-edition", At: edition.Edition.Clock, Tick: true}); err == nil {
		t.Fatal("accepted batch at preceding edition clock")
	}
	if err := e.Adapter().Submit(ctx, first); err != nil {
		t.Fatalf("refused identical retry: %v", err)
	}
}
