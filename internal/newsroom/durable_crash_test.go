package newsroom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/editorial"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// Failure list, written before implementing the mid-batch crash/crash-recovery
// and incremental-checkpoint fixes:
//   - a crash before or after the batch intent, research precommit, research
//     report, editorial projection commit or guest checkpoint commit leaves
//     worldmachine, editorial cursor, trajectory/learning checkpoint and
//     commitment records out of sync (reopen refuses cursor mismatch or
//     replays/repeats accepted input and research);
//   - a crash after a precommit or report leaves an orphaned obligation that
//     reopen never closes, or closes on every reopen, or repeat-calls the
//     research executor;
//   - a crash after the guest checkpoint and before the editorial projection
//     commit loses committed projection events or exposes a stale witness;
//   - an interrupted batch loses its accepted input silently or allows a
//     different body under the same batch/capture/record id;
//   - reusing a guest/editorial store path for another owner/computer/epoch/
//     scenario mixes scopes instead of refusing;
//   - every batch writes a whole new engine/desk/front checkpoint record, so
//     checkpoint storage grows superlinearly with batch history.
// Tests first: these fail before the staged guest/editorial transaction and
// delta-checkpoint implementation below.

var errCrashInjected = errors.New("injected crash at durable boundary")

func openDurableWithHooks(t *testing.T, sc Scenario, dir string, fresh bool, exec ResearchExecutor, hooks *durableHooks) *Engine {
	t.Helper()
	eng, err := OpenDurable(context.Background(), sc, DurableOptions{
		GuestStorePath: filepath.Join(dir, "guest"),
		ProjectionPath: filepath.Join(dir, "editorial.db"),
		Fresh:          fresh,
		Research:       exec,
		hooks:          hooks,
	})
	if err != nil {
		t.Fatalf("OpenDurable fresh=%v hooks=%v: %v", fresh, hooks != nil, err)
	}
	return eng
}

func crashHooks(boundary, batchID, questionKey string) *durableHooks {
	errFn := func() error { return errCrashInjected }
	h := &durableHooks{}
	switch boundary {
	case "before_intent":
		h.BeforeIntent = func(id string) error {
			if id == batchID {
				return errFn()
			}
			return nil
		}
	case "after_intent":
		h.AfterIntent = func(id string) error {
			if id == batchID {
				return errFn()
			}
			return nil
		}
	case "before_precommit":
		h.BeforePrecommit = func(id, key string) error {
			if id == batchID && key == questionKey {
				return errFn()
			}
			return nil
		}
	case "after_precommit":
		h.AfterPrecommit = func(id, key string) error {
			if id == batchID && key == questionKey {
				return errFn()
			}
			return nil
		}
	case "before_report":
		h.BeforeReport = func(id, key, _ string) error {
			if id == batchID && key == questionKey {
				return errFn()
			}
			return nil
		}
	case "after_report":
		h.AfterReport = func(id, key, _ string) error {
			if id == batchID && key == questionKey {
				return errFn()
			}
			return nil
		}
	case "before_checkpoint":
		h.BeforeCheckpointCommit = func(id string, _ uint64) error {
			if id == batchID {
				return errFn()
			}
			return nil
		}
	case "after_checkpoint":
		h.AfterCheckpointCommit = func(id string, _ uint64) error {
			if id == batchID {
				return errFn()
			}
			return nil
		}
	case "before_projection":
		h.BeforeProjectionCommit = func(id string) error {
			if id == batchID {
				return errFn()
			}
			return nil
		}
	case "after_projection":
		h.AfterProjectionCommit = func(id string) error {
			if id == batchID {
				return errFn()
			}
			return nil
		}
	default:
		panic("unknown boundary " + boundary)
	}
	return h
}

func cleanDurablePrefix(t *testing.T, sc Scenario, n int) Receipt {
	t.Helper()
	eng := openDurableWithHooks(t, sc, t.TempDir(), true, nil, nil)
	defer func() { _ = eng.Close() }()
	for i := 0; i < n; i++ {
		if err := eng.ProcessBatch(context.Background(), i); err != nil {
			t.Fatalf("clean ProcessBatch %s: %v", sc.Batches[i].ID, err)
		}
	}
	return eng.BuildReceipt()
}

func TestDurableMidBatchCrashBoundariesReopenWithoutRepeatOrLoss(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	const crashIdx = 1 // b02-three-deliveries: research question + publication/projection
	const question = "arena-closure-cause"
	crashBatchID := sc.Batches[crashIdx].ID
	clean := cleanDurablePrefix(t, sc, crashIdx+1)

	for _, boundary := range []string{
		"before_intent",
		"after_intent",
		"before_precommit",
		"after_precommit",
		"before_report",
		"after_report",
		"before_checkpoint",
		"after_checkpoint",
		"before_projection",
		"after_projection",
	} {
		t.Run(boundary, func(t *testing.T) {
			dir := t.TempDir()
			exec := newCountingResearchExecutor()
			eng := openDurableWithHooks(t, sc, dir, true, exec, crashHooks(boundary, crashBatchID, question))
			if err := eng.ProcessBatch(ctx, 0); err != nil {
				t.Fatalf("prefix ProcessBatch: %v", err)
			}
			err := eng.ProcessBatch(ctx, crashIdx)
			if !errors.Is(err, errCrashInjected) {
				t.Fatalf("ProcessBatch at %s err = %v, want injected crash", boundary, err)
			}
			if err := eng.Close(); err != nil {
				t.Fatalf("close crashed engine: %v", err)
			}
			callsAtCrash := exec.count(question)
			switch boundary {
			case "before_intent":
				if callsAtCrash != 0 {
					t.Fatalf("before_intent research calls = %d, want 0", callsAtCrash)
				}
			case "after_precommit":
				if callsAtCrash != 0 {
					// after_precommit fires after the durable cast commit and
					// before the executor call.
					t.Fatalf("after_precommit research calls = %d, want 0", callsAtCrash)
				}
			case "before_report", "after_report", "before_checkpoint", "after_checkpoint", "before_projection", "after_projection":
				if callsAtCrash != 1 {
					t.Fatalf("%s research calls = %d, want 1", boundary, callsAtCrash)
				}
			}

			reopenExec := newCountingResearchExecutor()
			reopened := openDurableWithHooks(t, sc, dir, false, reopenExec, nil)
			defer func() { _ = reopened.Close() }()
			if reopenExec.total() != 0 {
				t.Fatalf("reopen repeated research %d times: %+v", reopenExec.total(), reopenExec.calls)
			}
			// Canonical batch input intent must survive every post-intent crash.
			if boundary != "before_intent" {
				intent, err := reopened.guest.GetCommitmentRecord(ctx, sc.OwnerID, sc.ComputerID, "newsroom:batch:"+crashBatchID)
				if err != nil || intent == nil {
					t.Fatalf("accepted batch intent lost after %s: rec=%v err=%v", boundary, intent, err)
				}
				if !strings.Contains(intent.Observation.Excerpt, crashBatchID) {
					t.Fatalf("batch intent for %s has excerpt %q", crashBatchID, intent.Observation.Excerpt)
				}
			}
			// Canonical research precommit/report evidence must be intact.
			castRec, castErr := reopened.guest.GetCommitmentRecord(ctx, sc.OwnerID, sc.ComputerID, "inquiry:cast:inquiry:"+question)
			reportRec := func() *types.CommitmentRecord {
				recs, _ := reopened.guest.ListCommitmentRecordsBySubjectRef(ctx, sc.OwnerID, sc.ComputerID, "batch_id", crashBatchID, 1000)
				for i := range recs {
					if recs[i].Kind == types.CommitmentKindReport && recs[i].Report != nil {
						return &recs[i]
					}
				}
				return nil
			}()
			switch boundary {
			case "before_intent", "before_precommit":
				if castErr != nil || castRec != nil {
					t.Fatalf("%s persisted precommit unexpectedly: rec=%v err=%v", boundary, castRec, castErr)
				}
			case "after_precommit", "before_report":
				if castErr != nil || castRec == nil || castRec.Precommit == nil {
					t.Fatalf("%s lost canonical precommit: rec=%v err=%v", boundary, castRec, castErr)
				}
				if reportRec != nil {
					t.Fatalf("%s persisted report unexpectedly: %+v", boundary, reportRec)
				}
			case "after_report", "before_checkpoint", "after_checkpoint", "before_projection", "after_projection":
				if castErr != nil || castRec == nil || castRec.Precommit == nil {
					t.Fatalf("%s lost canonical precommit: rec=%v err=%v", boundary, castRec, castErr)
				}
				if reportRec == nil {
					t.Fatalf("%s lost canonical report", boundary)
				}
			}

			committed := boundary == "after_checkpoint" || boundary == "before_projection" || boundary == "after_projection"
			if boundary == "before_intent" {
				if reopened.processedBatches != crashIdx {
					t.Fatalf("before_intent processedBatches = %d, want %d", reopened.processedBatches, crashIdx)
				}
				if len(reopened.interruptedBatches) != 0 {
					t.Fatalf("before_intent recorded interrupted batch: %+v", reopened.interruptedBatches)
				}
				// Not accepted: the same input can still be submitted cleanly.
				retryExec := newCountingResearchExecutor()
				if err := reopened.Close(); err != nil {
					t.Fatalf("close before retry: %v", err)
				}
				retry := openDurableWithHooks(t, sc, dir, false, retryExec, nil)
				if err := retry.ProcessBatch(ctx, crashIdx); err != nil {
					t.Fatalf("retry batch after before_intent crash: %v", err)
				}
				if retryExec.count(question) != 1 {
					t.Fatalf("retry research calls = %d, want 1", retryExec.count(question))
				}
				r := retry.BuildReceipt()
				if r.Digest != clean.Digest {
					t.Fatalf("retry receipt digest %s != clean prefix %s", r.Digest, clean.Digest)
				}
				if r.Restart != nil || len(r.InterruptedBatches) != 0 {
					t.Fatalf("clean retry has restart/interrupted record: %+v %+v", r.Restart, r.InterruptedBatches)
				}
				_ = retry.Close()
				return
			}

			if committed {
				if reopened.processedBatches != crashIdx+1 {
					t.Fatalf("%s processedBatches = %d, want %d", boundary, reopened.processedBatches, crashIdx+1)
				}
				if len(reopened.interruptedBatches) != 0 {
					t.Fatalf("%s marked committed batch interrupted: %+v", boundary, reopened.interruptedBatches)
				}
				if reopened.restart != nil {
					t.Fatalf("%s clean committed reopen recorded restart: %+v", boundary, reopened.restart)
				}
				receipt := reopened.BuildReceipt()
				if receipt.Digest != clean.Digest {
					t.Fatalf("%s receipt digest %s != clean prefix %s", boundary, receipt.Digest, clean.Digest)
				}
				// The committed prefix restores exactly; continuing through the
				// remaining batches (including editions and witnesses) matches a
				// clean uninterrupted run byte for byte.
				if len(reopened.ProjectionEvents()) == 0 || len(reopened.ProjectionEvents()) != len(cleanEngForPrefix(t, sc, crashIdx+1).ProjectionEvents()) {
					t.Fatalf("%s projection journal length mismatch", boundary)
				}
				cleanEng := openDurableWithHooks(t, sc, t.TempDir(), true, nil, nil)
				for i := 0; i <= crashIdx; i++ {
					if err := cleanEng.ProcessBatch(ctx, i); err != nil {
						t.Fatalf("clean witness run: %v", err)
					}
				}
				for i := crashIdx + 1; i < len(sc.Batches); i++ {
					if err := reopened.ProcessBatch(ctx, i); err != nil {
						t.Fatalf("%s reopened suffix ProcessBatch %s: %v", boundary, sc.Batches[i].ID, err)
					}
					if err := cleanEng.ProcessBatch(ctx, i); err != nil {
						t.Fatalf("clean suffix ProcessBatch %s: %v", sc.Batches[i].ID, err)
					}
				}
				finalReopened := reopened.BuildReceipt()
				finalClean := cleanEng.BuildReceipt()
				if finalReopened.Digest != finalClean.Digest {
					t.Fatalf("%s full receipt digest %s != clean %s", boundary, finalReopened.Digest, finalClean.Digest)
				}
				witness, err := reopened.WitnessEdition(ctx, 0)
				if err != nil {
					t.Fatalf("%s witness after reopen: %v", boundary, err)
				}
				cleanWitness, err := cleanEng.WitnessEdition(ctx, 0)
				if err != nil {
					t.Fatalf("clean witness: %v", err)
				}
				if witness.Digest != cleanWitness.Digest {
					t.Fatalf("%s witness digest %s != clean %s", boundary, witness.Digest, cleanWitness.Digest)
				}
				_ = cleanEng.Close()
				return
			}

			// Crashed before the atomic guest checkpoint: accepted input is
			// explicitly interrupted, processed once, never resumed.
			if reopened.processedBatches != crashIdx+1 {
				t.Fatalf("%s interrupted processedBatches = %d, want %d", boundary, reopened.processedBatches, crashIdx+1)
			}
			ib, ok := reopened.interruptedBatches[crashBatchID]
			if !ok {
				t.Fatalf("%s did not record interrupted batch %s", boundary, crashBatchID)
			}
			if ib.Reason != "interrupted by a restart" || ib.Digest == "" || ib.InputRecordID == "" {
				t.Fatalf("%s interrupted batch record = %+v", boundary, ib)
			}
			receipt := reopened.BuildReceipt()
			if len(receipt.InterruptedBatches) != 1 || receipt.InterruptedBatches[0].ID != crashBatchID {
				t.Fatalf("%s receipt interrupted batches = %+v", boundary, receipt.InterruptedBatches)
			}
			hasCast := boundary == "after_precommit" || boundary == "before_report" || boundary == "after_report" || boundary == "before_checkpoint"
			if hasCast {
				if reopened.restart == nil || len(reopened.restart.ClosedObligations) == 0 {
					t.Fatalf("%s reopen did not close interrupted obligation: %+v", boundary, reopened.restart)
				}
				closed := 0
				for _, ob := range reopened.restart.ClosedObligations {
					if ob.QuestionKey == question {
						closed++
						if ob.Reason != "interrupted by a restart" || ob.Resumed {
							t.Fatalf("%s closed obligation = %+v", boundary, ob)
						}
					}
				}
				if closed != 1 {
					t.Fatalf("%s closed %d obligations for %s, want 1", boundary, closed, question)
				}
			}
			// Duplicate delivery of the interrupted batch is an idempotent
			// no-op; changed content under the same id is refused.
			adapter := reopened.Adapter()
			if err := adapter.Submit(ctx, batchToCaptureBatch(sc.Batches[crashIdx])); err != nil {
				t.Fatalf("%s duplicate interrupted batch submit: %v", boundary, err)
			}
			changedBatch := batchToCaptureBatch(sc.Batches[crashIdx])
			changedBatch.Captures[0].Title = "changed title under interrupted batch id"
			if err := adapter.Submit(ctx, changedBatch); err == nil || !strings.Contains(err.Error(), "conflicts") {
				t.Fatalf("%s changed content under interrupted batch id err = %v, want conflict", boundary, err)
			}
			// Next batch still processes; interrupted run does not resume or
			// repeat the research question.
			nextExec := newCountingResearchExecutor()
			reopened.durable.executor = nextExec
			for i := crashIdx + 1; i < crashIdx+3 && i < len(sc.Batches); i++ {
				if err := reopened.ProcessBatch(ctx, i); err != nil {
					t.Fatalf("%s next ProcessBatch %s: %v", boundary, sc.Batches[i].ID, err)
				}
			}
			if nextExec.count(question) != 0 {
				t.Fatalf("%s repeated interrupted question research %d times", boundary, nextExec.count(question))
			}
			if err := reopened.Close(); err != nil {
				t.Fatalf("close reopened: %v", err)
			}
			// Closure survives a second clean open without duplicate closure.
			closedLen := func(r *RestartRecord) int {
				if r == nil {
					return 0
				}
				return len(r.ClosedObligations)
			}
			beforeClosed := closedLen(reopened.restart)
			eng3 := openDurableWithHooks(t, sc, dir, false, nil, nil)
			if closedLen(eng3.restart) != beforeClosed {
				t.Fatalf("%s second reopen changed closed obligations: %d -> %d", boundary, beforeClosed, closedLen(eng3.restart))
			}
			if _, ok := eng3.interruptedBatches[crashBatchID]; !ok {
				t.Fatalf("%s second reopen lost interrupted batch record", boundary)
			}
			_ = eng3.Close()
		})
	}
}

func TestDurableRecoveryClosureCommitCrashRetriesOnce(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	const crashIdx = 1
	const question = "arena-closure-cause"
	crashBatchID := sc.Batches[crashIdx].ID
	for _, boundary := range []string{"before_recovery", "after_recovery"} {
		t.Run(boundary, func(t *testing.T) {
			dir := t.TempDir()
			eng := openDurableWithHooks(t, sc, dir, true, newCountingResearchExecutor(), crashHooks("after_report", crashBatchID, question))
			if err := eng.ProcessBatch(ctx, 0); err != nil {
				t.Fatalf("prefix: %v", err)
			}
			if err := eng.ProcessBatch(ctx, crashIdx); !errors.Is(err, errCrashInjected) {
				t.Fatalf("crash err = %v", err)
			}
			_ = eng.Close()
			recoverErr := errors.New("injected recovery crash")
			h := &durableHooks{}
			if boundary == "before_recovery" {
				h.BeforeRecoveryCommit = func(uint64) error { return recoverErr }
			} else {
				h.AfterRecoveryCommit = func(uint64) error { return recoverErr }
			}
			if _, err := OpenDurable(ctx, sc, DurableOptions{
				GuestStorePath: filepath.Join(dir, "guest"),
				ProjectionPath: filepath.Join(dir, "editorial.db"),
				Research:       newCountingResearchExecutor(),
				hooks:          h,
			}); !errors.Is(err, recoverErr) {
				t.Fatalf("recovery crash open err = %v, want injected", err)
			}
			finalExec := newCountingResearchExecutor()
			final := openDurableWithHooks(t, sc, dir, false, finalExec, nil)
			if finalExec.total() != 0 {
				t.Fatalf("final reopen repeated research: %+v", finalExec.calls)
			}
			if _, ok := final.interruptedBatches[crashBatchID]; !ok {
				t.Fatalf("final reopen lost interrupted batch")
			}
			if final.restart == nil {
				t.Fatalf("final reopen missing restart closure")
			}
			closed := 0
			for _, ob := range final.restart.ClosedObligations {
				if ob.QuestionKey == question && ob.Reason == "interrupted by a restart" && !ob.Resumed {
					closed++
				}
			}
			if closed != 1 {
				t.Fatalf("final reopen closed %d obligations, want 1: %+v", closed, final.restart.ClosedObligations)
			}
			_ = final.Close()
			// And once again cleanly: no duplicate closure persisted.
			again := openDurableWithHooks(t, sc, dir, false, nil, nil)
			if len(again.restart.ClosedObligations) != len(final.restart.ClosedObligations) {
				t.Fatalf("clean final reopen changed closures: %d -> %d", len(final.restart.ClosedObligations), len(again.restart.ClosedObligations))
			}
			_ = again.Close()
		})
	}
}

func TestDurableDuplicateDeliveryAndContentConflict(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	dir := t.TempDir()
	exec := newCountingResearchExecutor()
	eng := openDurableWithHooks(t, sc, dir, true, exec, nil)
	defer func() { _ = eng.Close() }()
	adapter := eng.Adapter()
	if err := adapter.Submit(ctx, batchToCaptureBatch(sc.Batches[0])); err != nil {
		t.Fatalf("first submit: %v", err)
	}
	afterFirst := eng.BuildReceipt()
	inboxBefore, err := eng.guest.ListInboxRecords(ctx, sc.OwnerID, sc.ComputerID, "learning:"+sc.OwnerID, 0, 0)
	if err != nil {
		t.Fatalf("list inbox: %v", err)
	}
	eventsBefore := len(eng.wmEventsForTest(t))
	// Same batch id + same content is an idempotent no-op.
	if err := adapter.Submit(ctx, batchToCaptureBatch(sc.Batches[0])); err != nil {
		t.Fatalf("duplicate batch submit: %v", err)
	}
	if got := eng.BuildReceipt(); got.Digest != afterFirst.Digest {
		t.Fatalf("duplicate batch changed receipt: %s != %s", got.Digest, afterFirst.Digest)
	}
	if len(eng.wmEventsForTest(t)) != eventsBefore {
		t.Fatalf("duplicate batch changed worldmachine events")
	}
	inboxAfter, _ := eng.guest.ListInboxRecords(ctx, sc.OwnerID, sc.ComputerID, "learning:"+sc.OwnerID, 0, 0)
	if len(inboxAfter) != len(inboxBefore) {
		t.Fatalf("duplicate batch wrote learning records: %d -> %d", len(inboxBefore), len(inboxAfter))
	}
	// Same batch id + changed content is refused.
	changed := batchToCaptureBatch(sc.Batches[0])
	changed.Captures[0].Title = "Changed title under the same batch id"
	if err := adapter.Submit(ctx, changed); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("changed batch content under same id err = %v, want conflict", err)
	}
	// Same capture id + changed content in a new batch is refused by the
	// duplicate capture policy, retaining the first canonical evidence.
	dupChanged := batchToCaptureBatch(sc.Batches[0])
	dupChanged.ID = "dup-changed-capture"
	dupChanged.At = dupChanged.At.Add(time.Minute)
	dupChanged.Captures[0].ExtraMetadata["delivery_id"] = "delivery-changed-capture"
	dupChanged.Captures[0].ExtraMetadata["body"] = "Changed body for an already accepted capture id"
	dupChanged.Captures[0].Summary = "Changed body for an already accepted capture id"
	if err := adapter.Submit(ctx, dupChanged); err != nil {
		t.Fatalf("changed capture submit: %v", err)
	}
	r := eng.BuildReceipt()
	if len(r.Conflicts) == 0 {
		t.Fatalf("changed duplicate capture added no conflict record: %+v", r.DeliveryOutcomes)
	}
	last := r.DeliveryOutcomes[len(r.DeliveryOutcomes)-1]
	if last.Status != "conflict" || last.CaptureID != sc.Batches[0].Deliveries[0].CaptureID {
		t.Fatalf("changed duplicate capture outcome = %+v", last)
	}
	// A changed commitment record under the same record id is refused; the
	// identical record body is idempotent.
	writeCtx := durableCtx(ctx)
	rec := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: "newsroom:test:conflict",
		Kind: types.CommitmentKindReport, Discrepancy: types.DiscrepancyUnresolved,
		Provenance:  types.CommitmentProvenance{AgentID: durableLearningSender, ModelID: "offline-newsroom-policy", CommittedAt: "2026-12-27T00:00:00Z"},
		SubjectRefs: map[string]string{"record_kind": "test"}, EmitterKind: types.CommitmentEmitterSystem,
	}
	tx := eng.guest.BeginGuestTx(sc.OwnerID, sc.ComputerID)
	if _, err := tx.AppendCommitmentRecord(writeCtx, sc.OwnerID, sc.ComputerID, rec, sc.Start); err != nil {
		t.Fatalf("append record: %v", err)
	}
	if err := tx.Commit(writeCtx); err != nil {
		t.Fatalf("commit record: %v", err)
	}
	tx2 := eng.guest.BeginGuestTx(sc.OwnerID, sc.ComputerID)
	if _, err := tx2.AppendCommitmentRecord(writeCtx, sc.OwnerID, sc.ComputerID, rec, sc.Start); err != nil {
		t.Fatalf("idempotent same record: %v", err)
	}
	changedRec := rec
	changedRec.Prediction.Hypothesis = "changed body under same record id"
	if _, err := tx2.AppendCommitmentRecord(writeCtx, sc.OwnerID, sc.ComputerID, changedRec, sc.Start); !errors.Is(err, choirstore.ErrCommitmentRecordConflict) {
		t.Fatalf("changed record body under same id err = %v, want ErrCommitmentRecordConflict", err)
	}
}

func TestDurableScopedIdentityIsolation(t *testing.T) {
	ctx := context.Background()
	base := mustScenario(t)
	dir := t.TempDir()
	scA := base
	scB := base
	scB.OwnerID = "owner-other"
	scB.ComputerID = "computer-other"
	scB.Epoch = "epoch-other"
	optsA := DurableOptions{GuestStorePath: filepath.Join(dir, "guest"), ProjectionPath: filepath.Join(dir, "editorial-a.db"), Fresh: true}
	optsB := DurableOptions{GuestStorePath: filepath.Join(dir, "guest"), ProjectionPath: filepath.Join(dir, "editorial-b.db")}
	engA, err := OpenDurable(ctx, scA, optsA)
	if err != nil {
		t.Fatalf("open A: %v", err)
	}
	if err := engA.ProcessBatch(ctx, 0); err != nil {
		t.Fatalf("A batch0: %v", err)
	}
	recA := engA.BuildReceipt()
	eventsA := len(engA.wmEventsForTest(t))
	onlyA := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: "newsroom:test:only-a",
		Kind: types.CommitmentKindReport, Discrepancy: types.DiscrepancyUnresolved,
		Provenance:  types.CommitmentProvenance{AgentID: durableLearningSender, ModelID: "offline-newsroom-policy", CommittedAt: scA.Start.Format(time.RFC3339Nano)},
		SubjectRefs: map[string]string{"record_kind": "test", "owner_scope": scA.OwnerID},
		EmitterKind: types.CommitmentEmitterSystem, ComputerID: scA.ComputerID,
	}
	atx := engA.guest.BeginGuestTx(scA.OwnerID, scA.ComputerID)
	if _, err := atx.AppendCommitmentRecord(durableCtx(ctx), scA.OwnerID, scA.ComputerID, onlyA, scA.Start); err != nil {
		t.Fatalf("append A-only record: %v", err)
	}
	if err := atx.Commit(durableCtx(ctx)); err != nil {
		t.Fatalf("commit A-only record: %v", err)
	}
	_ = engA.Close()
	engB, err := OpenDurable(ctx, scB, optsB)
	if err != nil {
		t.Fatalf("open B same guest store: %v", err)
	}
	if err := engB.ProcessBatch(ctx, 0); err != nil {
		t.Fatalf("B batch0: %v", err)
	}
	// B must not see A's worldmachine history or checkpoints.
	snapA := map[string]worldmachine.Event{}
	_ = snapA
	snapB, err := engB.wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("B snapshot: %v", err)
	}
	if len(snapB.Events) != eventsA {
		t.Fatalf("cross-scope worldmachine bleed: B=%d want %d", len(snapB.Events), eventsA)
	}
	// A's exclusion records are invisible to B's scope.
	if rec, err := engB.guest.GetCommitmentRecord(ctx, scB.OwnerID, scB.ComputerID, onlyA.RecordID); err != nil || rec != nil {
		t.Fatalf("B read A-only record: rec=%v err=%v", rec, err)
	}
	deskID := worldmachine.NewsroomBeatEntityID("sports")
	if _, err := engB.guest.GetTrajectory(ctx, scB.OwnerID, deskTrajectoryID(scA.OwnerID, scA.ComputerID, deskID)); err == nil {
		t.Fatalf("B read A trajectory under A id")
	}
	// A reopen is unchanged by B's writes.
	_ = engB.Close()
	reopenedA, err := OpenDurable(ctx, scA, DurableOptions{GuestStorePath: optsA.GuestStorePath, ProjectionPath: optsA.ProjectionPath})
	if err != nil {
		t.Fatalf("reopen A: %v", err)
	}
	if got := reopenedA.BuildReceipt().Digest; got != recA.Digest {
		t.Fatalf("A receipt changed after B opened same guest store: %s != %s", got, recA.Digest)
	}
	reopenedASnap, err := reopenedA.wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("A snapshot: %v", err)
	}
	if len(reopenedASnap.Events) != eventsA {
		t.Fatalf("A snapshot events = %d, want %d", len(reopenedASnap.Events), eventsA)
	}
	_ = reopenedA.Close()
	// Reusing A's editorial projection path for a fresh bootstrap is refused
	// before SQLite opens it, and reopening B against A's projection refuses
	// with ErrScopeMismatch.
	if _, err := OpenDurable(ctx, scB, DurableOptions{GuestStorePath: filepath.Join(dir, "other", "guest"), ProjectionPath: optsA.ProjectionPath, Fresh: true}); !errors.Is(err, os.ErrExist) {
		t.Fatalf("fresh bootstrap on existing projection err = %v, want os.ErrExist", err)
	}
	if _, err := OpenDurable(ctx, scB, DurableOptions{GuestStorePath: optsA.GuestStorePath, ProjectionPath: optsA.ProjectionPath}); !errors.Is(err, editorial.ErrScopeMismatch) {
		t.Fatalf("cross-scope projection reuse on reopen err = %v, want ErrScopeMismatch", err)
	}
	// Same guest+projection path with changed scenario core is refused.
	scChanged := scA
	scChanged.Name = "another-scenario-name"
	if _, err := OpenDurable(ctx, scChanged, DurableOptions{GuestStorePath: optsA.GuestStorePath, ProjectionPath: optsA.ProjectionPath}); !errors.Is(err, editorial.ErrScopeMismatch) {
		t.Fatalf("changed scenario reuse err = %v, want ErrScopeMismatch", err)
	}
}

func TestDurableCheckpointDeltasBoundedNotWholeCopies(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	dir := t.TempDir()
	eng := openDurableWithHooks(t, sc, dir, true, nil, nil)
	defer func() { _ = eng.Close() }()
	for i := 0; i < 2; i++ {
		if err := eng.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("prefix batch %d: %v", i, err)
		}
	}
	baselineRec, err := eng.guest.GetCommitmentRecord(ctx, sc.OwnerID, sc.ComputerID, engineRecordID(1))
	if err != nil || baselineRec == nil || baselineRec.Learning == nil || baselineRec.Learning.DeskTrajectory == nil {
		t.Fatalf("baseline engine record missing: rec=%v err=%v", baselineRec, err)
	}
	baselineSize := len(baselineRec.Learning.DeskTrajectory.State)
	var deltaSizes []int
	at := eng.lastBatchAt.Add(time.Second)
	for i := 0; i < 12; i++ {
		cb := CaptureBatch{ID: fmt.Sprintf("tick-delta-%02d", i), At: at.Add(time.Duration(i) * time.Second), Tick: true}
		if err := eng.Adapter().Submit(ctx, cb); err != nil {
			t.Fatalf("tick %d submit: %v", i, err)
		}
		ver := eng.persistVer
		rec, err := eng.guest.GetCommitmentRecord(ctx, sc.OwnerID, sc.ComputerID, engineRecordID(ver))
		if err != nil || rec == nil || rec.Learning == nil || rec.Learning.DeskTrajectory == nil {
			t.Fatalf("engine delta v%d missing: rec=%v err=%v", ver, rec, err)
		}
		raw := rec.Learning.DeskTrajectory.State
		var probe stateSchemaProbe
		if err := json.Unmarshal(raw, &probe); err != nil {
			t.Fatalf("decode engine delta v%d: %v", ver, err)
		}
		if probe.Schema != durableEngineDeltaSchema {
			t.Fatalf("engine record v%d schema = %q, want delta schema", ver, probe.Schema)
		}
		deltaSizes = append(deltaSizes, len(raw))
		// Desk/front snapshot records are deltas too, not whole copies.
		for deskID := range eng.trajectoryDesks() {
			srec, err := eng.guest.GetCommitmentRecord(ctx, sc.OwnerID, sc.ComputerID, snapshotRecordID(deskID, ver))
			if err != nil || srec == nil || srec.Learning == nil || srec.Learning.DeskTrajectory == nil {
				t.Fatalf("snapshot delta %s v%d missing: %v", deskID, ver, err)
			}
			var sp stateSchemaProbe
			if err := json.Unmarshal(srec.Learning.DeskTrajectory.State, &sp); err != nil {
				t.Fatalf("decode snapshot delta: %v", err)
			}
			if sp.Schema != durableDeskDeltaSchema && sp.Schema != durableFrontDeltaSchema {
				t.Fatalf("snapshot %s v%d is not a delta: schema=%q", deskID, ver, sp.Schema)
			}
		}
	}
	if len(deltaSizes) != 12 {
		t.Fatalf("delta count = %d, want 12", len(deltaSizes))
	}
	maxDelta := 0
	for _, n := range deltaSizes {
		if n > maxDelta {
			maxDelta = n
		}
	}
	if maxDelta > 4096 {
		t.Fatalf("engine delta size %d bytes exceeds bounded delta budget (baseline %d)", maxDelta, baselineSize)
	}
	if deltaSizes[len(deltaSizes)-1] > deltaSizes[0]+1024 {
		t.Fatalf("engine delta grew with history: first=%d last=%d", deltaSizes[0], deltaSizes[len(deltaSizes)-1])
	}
	fullSnap := eng.captureEngineSnapshot(eng.persistVer)
	fullRaw, err := json.Marshal(fullSnap)
	if err != nil {
		t.Fatalf("marshal full snapshot: %v", err)
	}
	if maxDelta >= len(fullRaw)/2 {
		t.Fatalf("delta size %d is not incremental against full state %d", maxDelta, len(fullRaw))
	}
	// No per-batch whole store copies live beside state.db.
	entries, err := os.ReadDir(filepath.Dir(eng.guest.StatePath()))
	if err != nil {
		t.Fatalf("read guest dir: %v", err)
	}
	var dbfiles []string
	for _, ent := range entries {
		if strings.HasSuffix(ent.Name(), ".db") {
			dbfiles = append(dbfiles, ent.Name())
		}
	}
	if len(dbfiles) != 2 || !containsString(dbfiles, "state.db") || !containsString(dbfiles, "editorial.db") {
		t.Fatalf("guest dir has unexpected .db files %v (want one live state.db and one editorial.db): %v", dbfiles, entries)
	}
	// Clean reopen after the delta history restores the same receipt.
	before := eng.BuildReceipt().Digest
	expectedBatches := eng.processedBatches
	_ = eng.Close()
	reopened := openDurableWithHooks(t, sc, dir, false, nil, nil)
	defer func() { _ = reopened.Close() }()
	if got := reopened.BuildReceipt().Digest; got != before {
		t.Fatalf("reopen after delta history digest %s != %s", got, before)
	}
	if reopened.processedBatches != expectedBatches {
		t.Fatalf("reopen processed batches = %d, want %d", reopened.processedBatches, expectedBatches)
	}
}

func cleanEngForPrefix(t *testing.T, sc Scenario, n int) *Engine {
	t.Helper()
	eng := openDurableWithHooks(t, sc, t.TempDir(), true, nil, nil)
	for i := 0; i < n; i++ {
		if err := eng.ProcessBatch(context.Background(), i); err != nil {
			t.Fatalf("clean prefix ProcessBatch %s: %v", sc.Batches[i].ID, err)
		}
	}
	return eng
}

// Failure list: a failed commit can acknowledge a retry, publish a speculative
// receipt, or let the next batch run against a stale projection.
func TestFailedBatchRequiresReopen(t *testing.T) {
	for _, b := range []string{"before_checkpoint", "after_checkpoint", "before_projection", "after_projection"} {
		t.Run(b, func(t *testing.T) {
			ctx := context.Background()
			sc := mustScenario(t)
			e := openDurableWithHooks(t, sc, t.TempDir(), true, newCountingResearchExecutor(), crashHooks(b, sc.Batches[1].ID, "arena-closure-cause"))
			defer e.Close()
			if err := e.ProcessBatch(ctx, 0); err != nil {
				t.Fatal(err)
			}
			cb := batchToCaptureBatch(sc.Batches[1])
			if err := e.Adapter().Submit(ctx, cb); !errors.Is(err, errCrashInjected) {
				t.Fatal(err)
			}
			if err := e.Adapter().Submit(ctx, cb); err == nil {
				t.Error("retry acknowledged")
			}
			if e.Archive().Schema != "" || len(e.ProjectionEvents()) != 0 || e.BuildReceipt().Schema != "" {
				t.Error("speculative evidence escaped")
			}
			if err := e.ProcessBatch(ctx, 2); err == nil {
				t.Error("next batch accepted")
			}
		})
	}
}

// A restart closes work, but does not erase the accepted input identity.
// A new envelope must not cause a repeat wake, nor hide changed content.
func TestInterruptedCaptureAcrossBatchIDs(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	dir := t.TempDir()
	b := sc.Batches[1]
	e := openDurableWithHooks(t, sc, dir, true, newCountingResearchExecutor(), crashHooks("after_intent", b.ID, "arena-closure-cause"))
	if err := e.ProcessBatch(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.ProcessBatch(ctx, 1); !errors.Is(err, errCrashInjected) {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"duplicate_capture", "conflict", "duplicate_source", "material"} {
		exec := newCountingResearchExecutor()
		e = openDurableWithHooks(t, sc, dir, false, exec, nil)
		cb := batchToCaptureBatch(b)
		cb.ID = fmt.Sprintf("new-envelope-%d", i)
		cb.At = b.At.Add(time.Duration(i+1) * time.Minute)
		cb.Captures = cb.Captures[:1]
		if i == 1 {
			cb.Captures[0].Title += " changed"
		}
		if i == 2 {
			cb.Captures[0].CaptureID = "new-source-copy"
		}
		if i == 3 {
			cb.Captures[0].CaptureID = "updated-source"
			cb.Captures[0].Title += " reopened after inspection"
		}
		n := len(e.deliveryOutcomes)
		if err := e.Adapter().Submit(ctx, cb); err != nil {
			t.Fatal(err)
		}
		if got := e.deliveryOutcomes[n:]; len(got) != 1 || got[0].Status != want || got[0].Material != (want == "material") || (want != "material" && exec.total() != 0) {
			t.Fatalf("want %s, got %+v calls=%d", want, got, exec.total())
		}
		if _, ok := e.captures[b.Deliveries[0].CaptureID]; ok {
			t.Fatal("interrupted input became research evidence")
		}
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDurableQuestionScope(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	dir := t.TempDir()
	opts := DurableOptions{GuestStorePath: filepath.Join(dir, "guest"), ProjectionPath: filepath.Join(dir, "editorial.db"), Fresh: true}
	e, err := OpenDurable(ctx, sc, opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	opts.Fresh = false
	sc.Research[0].Answer += " ignored answer"
	last := len(sc.Research) - 1
	sc.Research[0], sc.Research[last] = sc.Research[last], sc.Research[0]
	e, err = OpenDurable(ctx, sc, opts)
	if err != nil {
		t.Fatalf("unused answer or fixture order changed scope: %v", err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	sc.Research[last].Question += " changed question"
	e, err = OpenDurable(ctx, sc, opts)
	if e != nil {
		_ = e.Close()
	}
	if !errors.Is(err, editorial.ErrScopeMismatch) {
		t.Fatalf("changed research question: got %v, want ErrScopeMismatch", err)
	}
}

func TestNewEvidenceAfterInterruptedResearch(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	b := sc.Batches[1]
	const key = "arena-closure-cause"
	dir := t.TempDir()
	exec := newCountingResearchExecutor()
	e := openDurableWithHooks(t, sc, dir, true, exec, crashHooks("after_precommit", b.ID, key))
	if err := e.ProcessBatch(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.ProcessBatch(ctx, 1); !errors.Is(err, errCrashInjected) {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		cb := batchToCaptureBatch(b)
		cb.ID = fmt.Sprintf("fresh-%d", i)
		cb.At = b.At.Add(time.Duration(i) * time.Minute)
		for j := range cb.Captures {
			c := &cb.Captures[j]
			c.CaptureID = fmt.Sprintf("fresh-%d-%d", i, j)
			c.Title += fmt.Sprintf(" new inspection %d", i)
		}
		var hooks *durableHooks
		if i == 1 {
			hooks = crashHooks("after_precommit", cb.ID, key)
		}
		e = openDurableWithHooks(t, sc, dir, false, exec, hooks)
		if err := e.Adapter().Submit(ctx, batchToCaptureBatch(b)); err != nil {
			t.Fatal(err)
		}
		if exec.count(key) != 0 {
			t.Fatal("replayed old investigation")
		}
		err := e.Adapter().Submit(ctx, cb)
		if i == 1 && !errors.Is(err, errCrashInjected) {
			t.Fatalf("fresh evidence never reached a new cast: %v", err)
		}
		if i == 2 && err != nil {
			t.Fatal(err)
		}
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
	}
	e = openDurableWithHooks(t, sc, dir, false, exec, nil)
	defer e.Close()
	ids := map[string]bool{}
	for _, r := range e.buildResearchRuns() {
		if r.QuestionKey != key {
			continue
		}
		want := "interrupted_by_restart"
		if len(ids) == 2 {
			want = "completed"
		}
		if ids[r.ID] || r.Status != want {
			t.Fatalf("unexpected run %s %s", r.ID, r.Status)
		}
		ids[r.ID] = true
	}
	closed := map[string]bool{}
	for _, ob := range e.restart.ClosedObligations {
		if ob.QuestionKey == key {
			closed[ob.ID] = true
		}
	}
	if len(ids) != 3 || len(closed) != 2 || exec.count(key) != 1 {
		t.Fatalf("runs=%v closures=%v calls=%d", ids, closed, exec.count(key))
	}
}

type partialResearchExecutor struct{ requests []ResearchRequest }

func (x *partialResearchExecutor) Execute(ctx context.Context, in ResearchInput) (ResearchResult, error) {
	if in.QuestionKey == "arena-closure-cause" {
		x.requests = append(x.requests, in.Requests...)
		return ResearchResult{Answer: "Inspection pending; no finding yet", Sufficient: false, EvidenceCaptureIDs: []string{in.Requests[0].CaptureID}}, nil
	}
	return EvidenceResearchExecutor{}.Execute(ctx, in)
}

func TestPartialResearchReceipt(t *testing.T) {
	for _, boundary := range []string{"after_report", "before_checkpoint"} {
		t.Run(boundary, func(t *testing.T) {
			ctx := context.Background()
			sc := mustScenario(t)
			dir := t.TempDir()
			const key = "arena-closure-cause"
			x := &partialResearchExecutor{}
			e := openDurableWithHooks(t, sc, dir, true, x, crashHooks(boundary, sc.Batches[1].ID, key))
			if err := e.ProcessBatch(ctx, 0); err != nil {
				t.Fatal(err)
			}
			if err := e.ProcessBatch(ctx, 1); !errors.Is(err, errCrashInjected) {
				t.Fatal(err)
			}
			if err := e.Close(); err != nil {
				t.Fatal(err)
			}
			if len(x.requests) < 2 {
				t.Fatal("need multiple requests")
			}
			for i := 0; i < 2; i++ {
				exec := newCountingResearchExecutor()
				e = openDurableWithHooks(t, sc, dir, false, exec, nil)
				r := e.latestDurableRun(key)
				if r == nil {
					t.Fatal("missing investigation")
				}
				if r.Sufficient || r.Answer == "" || r.Status != "interrupted_by_restart" {
					t.Errorf("answer=%q sufficient=%v status=%v", r.Answer, r.Sufficient, r.Status)
				}
				if string(mustJSON(r.Requests)) != string(mustJSON(x.requests)) || r.Justification == "" {
					t.Errorf("lost request details: got %d want %d", len(r.Requests), len(x.requests))
				}
				want := len(x.requests)
				if boundary == "after_report" {
					want = 1
				}
				if len(r.Attributions) != want || len(r.Reports) != want || exec.total() != 0 {
					t.Fatal("wrong report count or executor replay")
				}
				for _, a := range r.Attributions {
					found := false
					for _, q := range x.requests {
						if a.RequestID == q.ID && a.CaptureID == q.CaptureID && a.IncidentID == q.IncidentID && a.DeskEntityID == q.DeskEntityID {
							found = true
						}
					}
					if !found {
						t.Errorf("unmatched attribution %+v", a)
					}
				}
				if err := e.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestResearchReceiptRejectsMismatchedEvidence(t *testing.T) {
	at := time.Now().UTC()
	run := &ResearchRun{ID: "r", QuestionKey: "q"}
	for _, id := range []string{"a", "b"} {
		run.Requests = append(run.Requests, ResearchRequest{ID: id, QuestionKey: "q", DeskEntityID: id, CaptureID: id})
	}
	cast := newDurableResearchCast(run, nil, at, "batch")
	result := ResearchResult{Answer: "confirmed", Sufficient: true, EvidenceCaptureIDs: []string{"a", "b"}}
	var reports []types.CommitmentRecord
	for _, req := range run.Requests {
		reports = append(reports, newDurableResearchReport(req, run, result, cast.RecordID, at, "batch"))
	}
	read := func() error {
		r := &ResearchRun{ID: "r", QuestionKey: "q"}
		if err := recoverResearchReceipt(r, cast, reports); err != nil {
			return err
		}
		if !r.Sufficient {
			t.Error("lost affirmative verdict")
		}
		return nil
	}
	if err := read(); err != nil {
		t.Fatal(err)
	}
	reports[1].EvidenceRefs = []string{"other"}
	if read() == nil {
		t.Error("accepted conflicting evidence")
	}
	reports[1].EvidenceRefs = reports[0].EvidenceRefs
	reports[1].SubjectRefs["capture_id"] = "a"
	if read() == nil {
		t.Error("accepted wrong capture")
	}
	reports[1].SubjectRefs["capture_id"] = "b"
	delete(reports[1].SubjectRefs, "sufficient")
	if read() == nil {
		t.Error("accepted missing verdict")
	}
}
