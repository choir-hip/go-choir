package newsroom

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func buildAnchoredAuditBindingStore(t *testing.T, sc Scenario) (dir string, tickRecVer uint64, liveReceipt Receipt) {
	t.Helper()
	ctx := context.Background()
	dir = t.TempDir()
	eng := openDurableTest(t, sc, dir, true, nil)
	for i := 0; i < 3; i++ {
		if err := eng.ProcessBatch(ctx, i); err != nil {
			_ = eng.Close()
			t.Fatalf("batch %d: %v", i, err)
		}
	}
	at := eng.lastBatchAt.Add(time.Minute)
	for i := 0; i < 16; i++ {
		cb := CaptureBatch{
			ID:   fmt.Sprintf("audit-bind-tick-%02d", i),
			At:   at.Add(time.Duration(i) * time.Minute),
			Tick: true,
		}
		if err := eng.Adapter().Submit(ctx, cb); err != nil {
			_ = eng.Close()
			t.Fatalf("tick %d: %v", i, err)
		}
		if i == 3 {
			tickRecVer = eng.persistVer
		}
	}
	liveReceipt = eng.BuildReceipt()
	if liveReceipt.Digest == "" || len(liveReceipt.NoOps) < 16 {
		_ = eng.Close()
		t.Fatalf("unexpected live receipt: digest=%q noops=%d", liveReceipt.Digest, len(liveReceipt.NoOps))
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("close base store: %v", err)
	}
	return dir, tickRecVer, liveReceipt
}

func TestDurableBatchCoherentRewriteIncludingAllLocalSelfDigestsRefused(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	baseDir, _, _ := buildAnchoredAuditBindingStore(t, sc)

	targetBatch := sc.Batches[0]
	forgedBatch := targetBatch
	forgedBatch.Deliveries = append([]Delivery(nil), targetBatch.Deliveries...)
	forgedBatch.Deliveries[0].Title = "Coherently forged accepted batch title"
	forgedDigest := shaHex(mustJSON(forgedBatch))

	workDir := t.TempDir()
	copyDirContents(t, baseDir, workDir)
	guestDir := filepath.Join(workDir, "guest")

	// Coherently rewrite the stored batch intent record AND every local self-digest
	// (BatchDigest, Observation.SourceRef, SubjectRefs["batch_digest"]).
	tamperCommitmentRecordInDB(t, guestDir, "newsroom:batch:"+targetBatch.ID, func(rec *types.CommitmentRecord) {
		var intent durableBatchIntent
		if err := json.Unmarshal([]byte(rec.Observation.Excerpt), &intent); err != nil {
			t.Fatalf("unmarshal intent: %v", err)
		}
		intent.Batch = forgedBatch
		intent.BatchDigest = forgedDigest
		raw, err := json.Marshal(intent)
		if err != nil {
			t.Fatalf("marshal forged intent: %v", err)
		}
		rec.Observation.Excerpt = string(raw)
		rec.Observation.SourceRef = forgedDigest
		rec.SubjectRefs["batch_digest"] = forgedDigest
	})

	reopened := openDurableTest(t, sc, workDir, false, nil)
	defer reopened.Close()

	// Attack 1: Submitting the forged payload under targetBatch.ID must NOT be
	// accepted as an idempotent duplicate.
	if err := reopened.Adapter().Submit(ctx, batchToCaptureBatch(forgedBatch)); err == nil {
		t.Fatalf("Submit accepted forged payload as duplicate after coherent batch intent rewrite")
	}
	// Attack 2: Re-submitting the original payload must ALSO refuse because the
	// backing record disagrees with the checkpoint-bound batch index.
	if err := reopened.Adapter().Submit(ctx, batchToCaptureBatch(targetBatch)); err == nil {
		t.Fatalf("Submit silently accepted original batch despite coherent batch intent rewrite")
	}
}

func deleteInboxCommandInDB(t *testing.T, guestDir, commandID string) {
	t.Helper()
	db := openTestStateSQL(t, guestDir)
	defer db.Close()
	rows, err := db.Query(`SELECT h.obj_id, b.body FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id WHERE h.object_kind = 'choir.inbox_command' AND h.tombstone = 0`)
	if err != nil {
		t.Fatalf("query inbox commands: %v", err)
	}
	var ids []int64
	for rows.Next() {
		var objID int64
		var raw []byte
		if err := rows.Scan(&objID, &raw); err != nil {
			rows.Close()
			t.Fatalf("scan inbox command: %v", err)
		}
		if strings.Contains(string(raw), `"`+commandID+`"`) {
			ids = append(ids, objID)
		}
	}
	rows.Close()
	for _, id := range ids {
		if _, err := db.Exec(`DELETE FROM og_bodies WHERE obj_id = ?`, id); err != nil {
			t.Fatalf("delete inbox command og_bodies: %v", err)
		}
		if _, err := db.Exec(`DELETE FROM og_objects WHERE obj_id = ?`, id); err != nil {
			t.Fatalf("delete inbox command og_objects: %v", err)
		}
	}
}

func TestDurableMissingAcceptedBatchCannotReplay(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	baseDir, _, _ := buildAnchoredAuditBindingStore(t, sc)

	targetBatch := sc.Batches[0]

	t.Run("lookup_and_replay_same_payload_after_intent_deletion_refused", func(t *testing.T) {
		workDir := t.TempDir()
		copyDirContents(t, baseDir, workDir)
		guestDir := filepath.Join(workDir, "guest")
		deleteCommitmentRecordInDB(t, guestDir, "newsroom:batch:"+targetBatch.ID)

		reopened := openDurableTest(t, sc, workDir, false, nil)
		defer reopened.Close()
		beforeVer := reopened.persistVer
		beforeProcessed := reopened.processedBatches

		// Even before any clock or inbox-command check, lookupAcceptedBatchDigest
		// must NOT report the deleted accepted batch as absent.
		if _, found, err := reopened.lookupAcceptedBatchDigest(ctx, targetBatch.ID); err == nil {
			t.Fatalf("lookupAcceptedBatchDigest returned err=nil (found=%v) for deleted accepted batch %s", found, targetBatch.ID)
		}
		if err := reopened.Adapter().Submit(ctx, batchToCaptureBatch(targetBatch)); err == nil {
			t.Fatalf("Submit accepted deleted accepted batch %s", targetBatch.ID)
		}
		if reopened.persistVer != beforeVer || reopened.processedBatches != beforeProcessed {
			t.Fatalf("deleted accepted batch mutated state: ver %d->%d processed %d->%d",
				beforeVer, reopened.persistVer, beforeProcessed, reopened.processedBatches)
		}
	})

	t.Run("replay_new_tick_under_deleted_accepted_id_and_command_refused", func(t *testing.T) {
		workDir := t.TempDir()
		copyDirContents(t, baseDir, workDir)
		guestDir := filepath.Join(workDir, "guest")
		deleteCommitmentRecordInDB(t, guestDir, "newsroom:batch:"+targetBatch.ID)
		deleteInboxCommandInDB(t, guestDir, "newsroom:batch-intent:"+targetBatch.ID)

		reopened := openDurableTest(t, sc, workDir, false, nil)
		defer reopened.Close()
		beforeVer := reopened.persistVer
		beforeProcessed := reopened.processedBatches

		// Even with both the intent row and unanchored inbox command deleted and a
		// newer timestamp, reusing an accepted batch ID must fail closed and never execute.
		reused := CaptureBatch{
			ID:   targetBatch.ID,
			At:   reopened.lastBatchAt.Add(time.Minute),
			Tick: true,
		}
		if err := reopened.Adapter().Submit(ctx, reused); err == nil {
			t.Fatalf("Submit executed fresh payload under deleted accepted batch ID %s", targetBatch.ID)
		}
		if reopened.persistVer != beforeVer || reopened.processedBatches != beforeProcessed {
			t.Fatalf("reused deleted accepted batch ID executed: ver %d->%d processed %d->%d",
				beforeVer, reopened.persistVer, beforeProcessed, reopened.processedBatches)
		}
	})
}

func TestDurableCrossInboxAndScopeSubstitutionRefused(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	baseDir, tickRecVer, _ := buildAnchoredAuditBindingStore(t, sc)

	t.Run("batch_intent_cross_inbox_substitution_refused", func(t *testing.T) {
		workDir := t.TempDir()
		copyDirContents(t, baseDir, workDir)
		tamperCommitmentRecordInDB(t, filepath.Join(workDir, "guest"), "newsroom:batch:"+sc.Batches[0].ID, func(rec *types.CommitmentRecord) {
			rec.Inbox = "newsroom-intents:other-owner:other-computer"
			rec.Addressee = rec.Inbox
		})
		reopened := openDurableTest(t, sc, workDir, false, nil)
		defer reopened.Close()
		if err := reopened.Adapter().Submit(ctx, batchToCaptureBatch(sc.Batches[0])); err == nil {
			t.Fatalf("Submit accepted batch intent substituted from foreign inbox")
		}
	})

	t.Run("batch_intent_wrong_computer_scope_refused", func(t *testing.T) {
		workDir := t.TempDir()
		copyDirContents(t, baseDir, workDir)
		tamperCommitmentRecordInDB(t, filepath.Join(workDir, "guest"), "newsroom:batch:"+sc.Batches[0].ID, func(rec *types.CommitmentRecord) {
			rec.ComputerID = "foreign-computer"
		})
		reopened := openDurableTest(t, sc, workDir, false, nil)
		defer reopened.Close()
		if err := reopened.Adapter().Submit(ctx, batchToCaptureBatch(sc.Batches[0])); err == nil {
			t.Fatalf("Submit accepted batch intent with foreign computer_id")
		}
	})

	t.Run("noop_audit_cross_scope_and_version_substitution_refused", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			mutate func(rec *types.CommitmentRecord)
		}{
			{
				name: "foreign_computer_id",
				mutate: func(rec *types.CommitmentRecord) {
					rec.ComputerID = "foreign-computer"
				},
			},
			{
				name: "foreign_addressee_inbox",
				mutate: func(rec *types.CommitmentRecord) {
					rec.Addressee = "newsroom-noops:other-owner:other-computer"
				},
			},
			{
				name: "mismatched_state_version",
				mutate: func(rec *types.CommitmentRecord) {
					rec.SubjectRefs["state_version"] = "9999"
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				workDir := t.TempDir()
				copyDirContents(t, baseDir, workDir)
				tamperCommitmentRecordInDB(t, filepath.Join(workDir, "guest"), noOpAuditRecordID(tickRecVer), tc.mutate)
				reopened := openDurableTest(t, sc, workDir, false, nil)
				defer reopened.Close()
				if _, err := reopened.loadDurableNoOps(ctx); err == nil {
					t.Fatalf("%s: loadDurableNoOps accepted substituted noop audit record", tc.name)
				}
				if r := reopened.BuildReceipt(); r.Schema != "" {
					t.Fatalf("%s: BuildReceipt returned non-zero receipt despite substituted noop audit record", tc.name)
				}
			})
		}
	})
}

func TestDurableNoOpCoherentRewriteChangedReasonRefused(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	baseDir, tickRecVer, _ := buildAnchoredAuditBindingStore(t, sc)

	workDir := t.TempDir()
	copyDirContents(t, baseDir, workDir)
	guestDir := filepath.Join(workDir, "guest")

	// Coherently rewrite the noop audit record: change Reason AND recompute
	// every local self-digest (noops_digest and Observation.SourceRef).
	tamperCommitmentRecordInDB(t, guestDir, noOpAuditRecordID(tickRecVer), func(rec *types.CommitmentRecord) {
		var noops []NoOpRecord
		if err := json.Unmarshal([]byte(rec.Observation.Excerpt), &noops); err != nil {
			t.Fatalf("unmarshal noops: %v", err)
		}
		if len(noops) == 0 {
			t.Fatalf("expected non-empty noops at v%d", tickRecVer)
		}
		noops[0].Reason = "coherently rewritten noop reason with valid local digests"
		raw, err := json.Marshal(noops)
		if err != nil {
			t.Fatalf("marshal rewritten noops: %v", err)
		}
		newDig := shaHex(raw)
		rec.Observation.Excerpt = string(raw)
		rec.Observation.SourceRef = newDig
		rec.SubjectRefs["noops_digest"] = newDig
	})

	reopened := openDurableTest(t, sc, workDir, false, nil)
	defer reopened.Close()

	if _, err := reopened.loadDurableNoOps(ctx); err == nil {
		t.Fatalf("loadDurableNoOps accepted coherently rewritten noop record with changed reason")
	}
	if r := reopened.BuildReceipt(); r.Schema != "" {
		t.Fatalf("BuildReceipt returned non-zero receipt after coherent noop reason rewrite")
	}
}

func TestDurableMixedLegacyInterruptedUpgradeAndAuthenticatedBinding(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	dir := t.TempDir()
	eng := openDurableTest(t, sc, dir, true, nil)
	for i := 0; i < 3; i++ {
		if err := eng.ProcessBatch(ctx, i); err != nil {
			_ = eng.Close()
			t.Fatalf("batch %d: %v", i, err)
		}
	}
	lastAt := eng.lastBatchAt
	persistVer := eng.persistVer
	_ = eng.Close()

	// Construct a mixed legacy store:
	// - 3 legacy committed batches (inline ProcessedBatchIDs/ProcessedBatchDigests,
	//   with sequenced intents still present in the intent inbox)
	// - 1 already-recorded legacy interrupted batch (unsequenced Inbox="", InboxSeq=0)
	// - 1 uncommitted crashed legacy batch (unsequenced Inbox="", InboxSeq=0)
	// - 1 legacy inline NoOpRecord
	guestDir := filepath.Join(dir, "guest")
	frontTID := deskTrajectoryID(sc.OwnerID, sc.ComputerID, worldmachine.NewsroomFrontEntityID)
	deleteTrajectorySubjectRefKeysInDB(
		t, guestDir, frontTID,
		durableIntentInboxRef, durableIntentInboxSeqRef,
		durableNoOpInboxRef, durableNoOpInboxSeqRef,
		"noop_audit_digest", "batch_index_root", "batch_index_count",
	)

	priorLegacyIntBatch := Batch{
		ID: "legacy-prior-interrupted",
		At: lastAt.Add(30 * time.Second),
		Deliveries: []Delivery{{
			DeliveryID: "d-prior-legacy-int", CaptureID: "cap-prior-legacy-int",
			Publisher: "wire", URL: "https://example.invalid/wire/prior-legacy-int",
			Title: "Prior legacy interrupted capture", Body: "Prior legacy body",
			Entities: []string{"entity:basketball"}, Kind: "report",
			AvailableAt: lastAt.Add(30 * time.Second), DeliveredAt: lastAt.Add(30 * time.Second),
		}},
	}
	priorLegacyIntDigest := shaHex(mustJSON(priorLegacyIntBatch))
	priorLegacyRec := newBatchIntentRecord(sc.OwnerID, sc.ComputerID, durableBatchIntent{
		BatchID: priorLegacyIntBatch.ID, BatchDigest: priorLegacyIntDigest,
		PreviousProcessedBatches: 3, Batch: priorLegacyIntBatch, RecordedAt: priorLegacyIntBatch.At,
	})
	priorLegacyRec.Inbox = ""
	priorLegacyRec.SenderInbox = ""
	priorLegacyRec.Addressee = durableLearningSender

	uncommittedLegacyBatch := Batch{
		ID: "legacy-uncommitted-crash",
		At: lastAt.Add(time.Minute),
		Deliveries: []Delivery{{
			DeliveryID: "d-uncommitted-legacy", CaptureID: "cap-uncommitted-legacy",
			Publisher: "wire", URL: "https://example.invalid/wire/uncommitted-legacy",
			Title: "Uncommitted legacy interrupted capture", Body: "Uncommitted legacy body",
			Entities: []string{"entity:basketball"}, Kind: "report",
			AvailableAt: lastAt.Add(time.Minute), DeliveredAt: lastAt.Add(time.Minute),
		}},
	}
	uncommittedLegacyDigest := shaHex(mustJSON(uncommittedLegacyBatch))
	uncommittedLegacyRec := newBatchIntentRecord(sc.OwnerID, sc.ComputerID, durableBatchIntent{
		BatchID: uncommittedLegacyBatch.ID, BatchDigest: uncommittedLegacyDigest,
		PreviousProcessedBatches: 4, Batch: uncommittedLegacyBatch, RecordedAt: uncommittedLegacyBatch.At,
	})
	uncommittedLegacyRec.Inbox = ""
	uncommittedLegacyRec.SenderInbox = ""
	uncommittedLegacyRec.Addressee = durableLearningSender

	legacyNoOp := NoOpRecord{
		BatchID: sc.Batches[0].ID, At: sc.Batches[0].At,
		Kind: "legacy_mixed_marker", Reason: "inherited legacy noop before upgrade",
	}

	for v := uint64(1); v <= persistVer; v++ {
		tamperCommitmentRecordInDB(t, guestDir, engineRecordID(v), func(rec *types.CommitmentRecord) {
			if v == 1 {
				var s durableEngineSnapshot
				if err := json.Unmarshal(rec.Learning.DeskTrajectory.State, &s); err != nil {
					t.Fatal(err)
				}
				s.IntentInbox = ""
				s.IntentInboxSeq = 0
				s.NoOpInbox = ""
				s.NoOpInboxSeq = 0
				s.NoOpAuditDigest = ""
				s.BatchIndexRoot = ""
				s.BatchIndexCount = 0
				rec.Learning.DeskTrajectory.State, _ = json.Marshal(s)
				return
			}
			var d durableEngineDelta
			if err := json.Unmarshal(rec.Learning.DeskTrajectory.State, &d); err != nil {
				t.Fatal(err)
			}
			d.IntentInbox = ""
			d.IntentInboxSeq = 0
			d.NoOpInbox = ""
			d.NoOpInboxSeq = 0
			d.NoOpAuditDigest = ""
			d.BatchIndexRoot = ""
			d.BatchIndexCount = 0
			if d.BatchID != "" {
				d.ProcessedBatchIDsAdd = []string{d.BatchID}
				d.ProcessedBatchDigestsAdd = map[string]string{d.BatchID: d.BatchDigest}
			}
			if v == 2 {
				d.NoOpsAppend = []NoOpRecord{legacyNoOp}
			}
			if v == persistVer {
				d.InterruptedBatchesAdd = map[string]InterruptedBatchRecord{
					priorLegacyIntBatch.ID: {
						ID: priorLegacyIntBatch.ID, Digest: priorLegacyIntDigest,
						InputRecordID: priorLegacyRec.RecordID,
						At:            priorLegacyIntBatch.At, InterruptedAt: priorLegacyIntBatch.At,
						Reason: "interrupted by a restart",
					},
				}
			}
			rec.Learning.DeskTrajectory.State, _ = json.Marshal(d)
		})
	}

	guest, err := choirstore.Open(guestDir)
	if err != nil {
		t.Fatal(err)
	}
	tx := guest.BeginGuestTx(sc.OwnerID, sc.ComputerID)
	if _, err := tx.AppendCommitmentRecord(durableCtx(ctx), sc.OwnerID, sc.ComputerID, priorLegacyRec, priorLegacyIntBatch.At); err != nil {
		guest.Close()
		t.Fatal(err)
	}
	if _, err := tx.AppendCommitmentRecord(durableCtx(ctx), sc.OwnerID, sc.ComputerID, uncommittedLegacyRec, uncommittedLegacyBatch.At); err != nil {
		guest.Close()
		t.Fatal(err)
	}
	if err := tx.Commit(durableCtx(ctx)); err != nil {
		guest.Close()
		t.Fatal(err)
	}
	guest.Close()

	// Reopen mixed legacy store: must recover uncommitted legacy batch and preserve prior legacy interrupted batch.
	reopened := openDurableTest(t, sc, dir, false, nil)
	if _, ok := reopened.interruptedBatches[priorLegacyIntBatch.ID]; !ok {
		_ = reopened.Close()
		t.Fatalf("missing prior legacy interrupted batch after upgrade reopen")
	}
	if _, ok := reopened.interruptedBatches[uncommittedLegacyBatch.ID]; !ok {
		_ = reopened.Close()
		t.Fatalf("missing uncommitted legacy interrupted batch after upgrade reopen")
	}
	upgradeNoOpVer := reopened.persistVer

	// Run 16 post-upgrade ticks across two periodic anchors.
	at := reopened.lastBatchAt.Add(time.Minute)
	for i := 0; i < 16; i++ {
		cb := CaptureBatch{
			ID:   fmt.Sprintf("mixed-post-upgrade-%02d", i),
			At:   at.Add(time.Duration(i) * time.Minute),
			Tick: true,
		}
		if err := reopened.Adapter().Submit(ctx, cb); err != nil {
			_ = reopened.Close()
			t.Fatalf("post-upgrade tick %d: %v", i, err)
		}
	}
	liveReceipt := reopened.BuildReceipt()
	liveRaw := mustJSON(liveReceipt)
	_ = reopened.Close()

	// Cold reopen must match exact full receipt parity and hold 0 hot-memory audit maps.
	cold := openDurableTest(t, sc, dir, false, nil)
	if len(cold.processedIDs) != 0 || len(cold.batchDigests) != 0 || len(cold.noops) != 0 {
		_ = cold.Close()
		t.Fatalf("upgraded cold reopen retained inline audit state: ids=%d digests=%d noops=%d",
			len(cold.processedIDs), len(cold.batchDigests), len(cold.noops))
	}
	coldReceipt := cold.BuildReceipt()
	if coldReceipt.Digest != liveReceipt.Digest || !bytes.Equal(mustJSON(coldReceipt), liveRaw) {
		_ = cold.Close()
		t.Fatalf("mixed legacy upgrade cold receipt mismatch: cold=%s live=%s", coldReceipt.Digest, liveReceipt.Digest)
	}
	if len(coldReceipt.NoOps) != 17 || coldReceipt.NoOps[0].Kind != "legacy_mixed_marker" {
		_ = cold.Close()
		t.Fatalf("legacy noop missing or reordered after upgrade: len=%d first=%+v", len(coldReceipt.NoOps), coldReceipt.NoOps)
	}
	// Duplicate / conflict checks against BOTH migrated legacy committed AND migrated legacy interrupted batches.
	if err := cold.Adapter().Submit(ctx, batchToCaptureBatch(sc.Batches[0])); err != nil {
		_ = cold.Close()
		t.Fatalf("duplicate migrated legacy committed batch failed: %v", err)
	}
	if err := cold.Adapter().Submit(ctx, batchToCaptureBatch(priorLegacyIntBatch)); err != nil {
		_ = cold.Close()
		t.Fatalf("duplicate migrated legacy interrupted batch failed: %v", err)
	}
	conflictLegacy := batchToCaptureBatch(sc.Batches[0])
	conflictLegacy.Captures[0].Title = "mutated legacy batch"
	if err := cold.Adapter().Submit(ctx, conflictLegacy); err == nil || !strings.Contains(err.Error(), "conflict") {
		_ = cold.Close()
		t.Fatalf("conflicting migrated legacy batch err=%v want conflict", err)
	}
	_ = cold.Close()

	t.Run("migrated intent cannot acquire a sequence", func(t *testing.T) {
		moved := t.TempDir()
		copyDirContents(t, dir, moved)
		guestDir := filepath.Join(moved, "guest")
		tamperCommitmentRecordInDB(t, guestDir, priorLegacyRec.RecordID, func(r *types.CommitmentRecord) {
			r.Inbox = newsroomIntentInbox(sc.OwnerID, sc.ComputerID)
			r.Addressee = r.Inbox
			r.SenderInbox = durableLearningSender
			r.InboxSeq = 1
		})
		bad, err := OpenDurable(ctx, sc, DurableOptions{GuestStorePath: guestDir, ProjectionPath: filepath.Join(moved, "editorial.db")})
		if err == nil {
			bad.Close()
			t.Fatal("migrated intent gained an inbox position")
		}
		if !strings.Contains(err.Error(), "indexed batch") {
			t.Fatal(err)
		}
	})
	// Post-upgrade binding proof 1: deleting migrated legacy batch intent cannot allow replay.
	delDir := t.TempDir()
	copyDirContents(t, dir, delDir)
	deleteCommitmentRecordInDB(t, filepath.Join(delDir, "guest"), "newsroom:batch:"+sc.Batches[0].ID)
	deleteInboxCommandInDB(t, filepath.Join(delDir, "guest"), "newsroom:batch-intent:"+sc.Batches[0].ID)
	afterDel := openDurableTest(t, sc, delDir, false, nil)
	if err := afterDel.Adapter().Submit(ctx, CaptureBatch{ID: sc.Batches[0].ID, At: afterDel.lastBatchAt.Add(time.Minute), Tick: true}); err == nil {
		_ = afterDel.Close()
		t.Fatalf("deleted migrated legacy batch ID was allowed to execute again after upgrade")
	}
	_ = afterDel.Close()

	// Post-upgrade binding proof 2: coherently rewriting migrated legacy noop reason fails closed.
	noopDir := t.TempDir()
	copyDirContents(t, dir, noopDir)
	tamperCommitmentRecordInDB(t, filepath.Join(noopDir, "guest"), noOpAuditRecordID(upgradeNoOpVer), func(rec *types.CommitmentRecord) {
		var noops []NoOpRecord
		if err := json.Unmarshal([]byte(rec.Observation.Excerpt), &noops); err != nil {
			t.Fatal(err)
		}
		noops[0].Reason = "rewritten inherited legacy noop reason"
		raw, _ := json.Marshal(noops)
		dig := shaHex(raw)
		rec.Observation.Excerpt = string(raw)
		rec.Observation.SourceRef = dig
		rec.SubjectRefs["noops_digest"] = dig
	})
	afterNoOp := openDurableTest(t, sc, noopDir, false, nil)
	if _, err := afterNoOp.loadDurableNoOps(ctx); err == nil {
		_ = afterNoOp.Close()
		t.Fatalf("loadDurableNoOps accepted coherently rewritten migrated legacy noop")
	}
	if r := afterNoOp.BuildReceipt(); r.Schema != "" {
		_ = afterNoOp.Close()
		t.Fatalf("BuildReceipt returned non-zero receipt after migrated legacy noop rewrite")
	}
	_ = afterNoOp.Close()
}

func TestDurableAuthenticatedIndexNodeAndTrajectoryBindingRefusals(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	baseDir, _, _ := buildAnchoredAuditBindingStore(t, sc)

	// Inspect the valid root hash from the base store.
	baseEng := openDurableTest(t, sc, baseDir, false, nil)
	rootHash := baseEng.batchIndexRoot
	rootCount := baseEng.batchIndexCount
	_ = baseEng.Close()
	if !isValidSHA256Hex(rootHash) || rootCount < 19 {
		t.Fatalf("unexpected batch index root=%q count=%d", rootHash, rootCount)
	}

	frontTID := deskTrajectoryID(sc.OwnerID, sc.ComputerID, worldmachine.NewsroomFrontEntityID)
	beatTID := deskTrajectoryID(sc.OwnerID, sc.ComputerID, worldmachine.NewsroomBeatEntityID(sc.Beats[0].Slug))

	t.Run("deleted_batch_index_root_node_refused_on_open", func(t *testing.T) {
		workDir := t.TempDir()
		copyDirContents(t, baseDir, workDir)
		deleteCommitmentRecordInDB(t, filepath.Join(workDir, "guest"), batchIndexNodeRecordID(rootHash))
		bad, err := OpenDurable(ctx, sc, DurableOptions{
			GuestStorePath: filepath.Join(workDir, "guest"),
			ProjectionPath: filepath.Join(workDir, "editorial.db"),
		})
		if bad != nil {
			_ = bad.Close()
		}
		if err == nil {
			t.Fatalf("OpenDurable accepted missing batch index root node")
		}
	})

	t.Run("tampered_batch_index_node_payload_refused", func(t *testing.T) {
		workDir := t.TempDir()
		copyDirContents(t, baseDir, workDir)
		tamperCommitmentRecordInDB(t, filepath.Join(workDir, "guest"), batchIndexNodeRecordID(rootHash), func(rec *types.CommitmentRecord) {
			rec.Observation.Excerpt = strings.Replace(rec.Observation.Excerpt, `"branch"`, `"branch" `, 1)
		})
		bad, err := OpenDurable(ctx, sc, DurableOptions{
			GuestStorePath: filepath.Join(workDir, "guest"),
			ProjectionPath: filepath.Join(workDir, "editorial.db"),
		})
		if bad != nil {
			_ = bad.Close()
		}
		if err == nil {
			t.Fatalf("OpenDurable accepted tampered batch index root node")
		}
	})

	t.Run("cross_inbox_batch_index_node_refused", func(t *testing.T) {
		workDir := t.TempDir()
		copyDirContents(t, baseDir, workDir)
		tamperCommitmentRecordInDB(t, filepath.Join(workDir, "guest"), batchIndexNodeRecordID(rootHash), func(rec *types.CommitmentRecord) {
			rec.Inbox = "newsroom-intents:other:other"
			rec.InboxSeq = 1
		})
		bad, err := OpenDurable(ctx, sc, DurableOptions{
			GuestStorePath: filepath.Join(workDir, "guest"),
			ProjectionPath: filepath.Join(workDir, "editorial.db"),
		})
		if bad != nil {
			_ = bad.Close()
		}
		if err == nil {
			t.Fatalf("OpenDurable accepted cross-inbox batch index node")
		}
	})

	for _, tc := range []struct {
		name  string
		tid   string
		patch map[string]string
	}{
		{
			name:  "forged_noop_audit_digest_on_front",
			tid:   frontTID,
			patch: map[string]string{durableNoOpAuditDigestRef: strings.Repeat("a", 64)},
		},
		{
			name:  "forged_batch_index_root_on_front",
			tid:   frontTID,
			patch: map[string]string{durableBatchIndexRootRef: strings.Repeat("b", 64)},
		},
		{
			name:  "forged_batch_index_count_on_front",
			tid:   frontTID,
			patch: map[string]string{durableBatchIndexCountRef: "999"},
		},
		{
			name:  "unexpected_batch_index_root_on_beat",
			tid:   beatTID,
			patch: map[string]string{durableBatchIndexRootRef: rootHash},
		},
		{
			name:  "unexpected_noop_audit_digest_on_beat",
			tid:   beatTID,
			patch: map[string]string{durableNoOpAuditDigestRef: strings.Repeat("c", 64)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workDir := t.TempDir()
			copyDirContents(t, baseDir, workDir)
			updateTrajectoryRefsInGuest(t, filepath.Join(workDir, "guest"), sc.OwnerID, sc.ComputerID, tc.tid, tc.patch)
			bad, err := OpenDurable(ctx, sc, DurableOptions{
				GuestStorePath: filepath.Join(workDir, "guest"),
				ProjectionPath: filepath.Join(workDir, "editorial.db"),
			})
			if bad != nil {
				_ = bad.Close()
			}
			if err == nil {
				t.Fatalf("%s: OpenDurable accepted forged trajectory ref", tc.name)
			}
		})
	}
}

func TestDurableAuthenticatedBindingBoundedLookupAndReceiptParityAtScale(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	dir := t.TempDir()
	eng := openDurableTest(t, sc, dir, true, nil)
	for i := 0; i < 3; i++ {
		if err := eng.ProcessBatch(ctx, i); err != nil {
			_ = eng.Close()
			t.Fatalf("batch %d: %v", i, err)
		}
	}
	at := eng.lastBatchAt.Add(2 * time.Hour)
	for i := 0; i < 5; i++ {
		cb := CaptureBatch{ID: fmt.Sprintf("auth-scale-warm-%02d", i), At: at.Add(time.Duration(i) * time.Minute), Tick: true}
		if err := eng.Adapter().Submit(ctx, cb); err != nil {
			_ = eng.Close()
			t.Fatalf("warm %d: %v", i, err)
		}
	}

	at = eng.lastBatchAt.Add(time.Minute)
	type point struct {
		ticks      int
		ver        uint64
		anchors    int
		engAnchor  int
		cumAnchor  int
		hitReads   int
		missReads  int
		indexCount uint64
	}
	var pts []point
	deskIDs := []string{worldmachine.NewsroomFrontEntityID}
	for _, b := range sc.Beats {
		deskIDs = append(deskIDs, worldmachine.NewsroomBeatEntityID(b.Slug))
	}
	for i := 1; i <= 128; i++ {
		cb := CaptureBatch{
			ID:   fmt.Sprintf("auth-scale-tick-%04d", i),
			At:   at.Add(time.Duration(i) * time.Minute),
			Tick: true,
		}
		if err := eng.Adapter().Submit(ctx, cb); err != nil {
			_ = eng.Close()
			t.Fatalf("tick %d: %v", i, err)
		}
		if i == 16 || i == 32 || i == 64 || i == 128 {
			cum, cnt, lastEng := sumCommittedAnchorBytes(t, eng.guest, sc.OwnerID, sc.ComputerID, deskIDs, eng.persistVer)
			entry, found, hitReads, err := lookupBatchIndexEntry(ctx, eng.guest, sc.OwnerID, sc.ComputerID, eng.batchIndexRoot, sc.Batches[0].ID)
			if err != nil || !found || entry == nil {
				_ = eng.Close()
				t.Fatalf("ticks=%d hit lookup failed: found=%v err=%v", i, found, err)
			}
			_, missFound, missReads, err := lookupBatchIndexEntry(ctx, eng.guest, sc.OwnerID, sc.ComputerID, eng.batchIndexRoot, fmt.Sprintf("never-seen-batch-%04d", i))
			if err != nil || missFound {
				_ = eng.Close()
				t.Fatalf("ticks=%d miss lookup failed: found=%v err=%v", i, missFound, err)
			}
			p := point{
				ticks: i, ver: eng.persistVer, anchors: cnt, engAnchor: lastEng, cumAnchor: cum,
				hitReads: hitReads, missReads: missReads, indexCount: eng.batchIndexCount,
			}
			pts = append(pts, p)
			t.Logf("auth-scale ticks=%3d ver=%3d anchors=%2d eng_anchor_bytes=%d cum_anchor_bytes=%d bytes_per_anchor=%.1f index_count=%d hit_reads=%d miss_reads=%d",
				p.ticks, p.ver, p.anchors, p.engAnchor, p.cumAnchor, float64(p.cumAnchor)/float64(p.anchors), p.indexCount, p.hitReads, p.missReads)
		}
	}
	liveReceipt := eng.BuildReceipt()
	liveRaw := mustJSON(liveReceipt)
	_ = eng.Close()

	// Constant hot anchor bytes and strictly linear cumulative anchor bytes.
	if drift := pts[len(pts)-1].engAnchor - pts[0].engAnchor; drift < 0 || drift > 32 {
		t.Fatalf("hot engine anchor drifted %d bytes across 16..128 ticks (%d -> %d)", drift, pts[0].engAnchor, pts[len(pts)-1].engAnchor)
	}
	bpa16 := float64(pts[0].cumAnchor) / float64(pts[0].anchors)
	bpa128 := float64(pts[len(pts)-1].cumAnchor) / float64(pts[len(pts)-1].anchors)
	if bpa128 > bpa16*1.01 {
		t.Fatalf("bytes/anchor grew superlinearly: %.1f -> %.1f", bpa16, bpa128)
	}
	// Bounded O(log_16 N) trie depth at N=136 indexed batches (never full scan!).
	if last := pts[len(pts)-1]; last.hitReads > 6 || last.missReads > 6 {
		t.Fatalf("batch index lookup reads not bounded at count=%d: hit=%d miss=%d", last.indexCount, last.hitReads, last.missReads)
	}

	// Clean cold reopen stays O(1) and reproduces exact full receipt parity.
	opts := DurableOptions{
		GuestStorePath: filepath.Join(dir, "guest"),
		ProjectionPath: filepath.Join(dir, "editorial.db"),
	}
	m, err := measureDurableColdReload(ctx, sc, opts)
	if err != nil {
		t.Fatalf("measure cold reload: %v", err)
	}
	if m.TotalSnapshotRecords > int(durableAnchorInterval)*(len(sc.Beats)+2) ||
		m.BatchIntentsListed != 0 || m.InterruptedBatchIntentsRead != 0 || m.InterruptedBatchIntentBytes != 0 || m.BatchIndexRootReads != 1 {
		t.Fatalf("unexpected clean cold reload metrics: %+v", m)
	}
	cold := openDurableTest(t, sc, dir, false, nil)
	defer cold.Close()
	if len(cold.processedIDs) != 0 || len(cold.batchDigests) != 0 || len(cold.noops) != 0 {
		t.Fatalf("cold reopen retained hot inline audit state: ids=%d digests=%d noops=%d",
			len(cold.processedIDs), len(cold.batchDigests), len(cold.noops))
	}
	coldReceipt := cold.BuildReceipt()
	if coldReceipt.Digest != liveReceipt.Digest || !bytes.Equal(mustJSON(coldReceipt), liveRaw) {
		t.Fatalf("128-tick cold receipt parity mismatch: cold=%s live=%s", coldReceipt.Digest, liveReceipt.Digest)
	}
}

func TestRecoveryRejectsPartialBatchHistory(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	dir := t.TempDir()
	e := openDurableTest(t, sc, dir, true, nil)
	if err := e.ProcessBatch(ctx, 0); err != nil {
		t.Fatal(err)
	}
	b := sc.Batches[1]
	if _, err := e.persistBatchIntent(ctx, b, shaHex(mustJSON(b))); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	m, err := measureDurableColdReload(ctx, sc, DurableOptions{GuestStorePath: filepath.Join(dir, "guest"), ProjectionPath: filepath.Join(dir, "editorial.db")})
	if err != nil {
		t.Fatal(err)
	}
	if m.BatchIntentsListed != 1 || m.TailIndexReads != 1 || m.InterruptedIndexReads != 0 {
		t.Fatalf("unexpected crash tail measurement: %+v", m)
	}
	e = openDurableTest(t, sc, dir, false, nil)
	defer e.Close()
	if e.processedBatches != 2 || len(e.interruptedBatches) != 1 || len(e.processedIDs) != 0 {
		t.Fatal("unexpected fixture")
	}
	e.processedBatches++
	if err := e.recoverDurableState(ctx); err == nil {
		t.Error("index count below processed count accepted")
	}
	e.processedBatches--
	// Restore the pre-index shape that retained only the interruption.
	e.batchIndexRoot, e.batchIndexCount = "", 0
	if err := e.recoverDurableState(ctx); err == nil {
		t.Fatal("interruption masked missing committed identity")
	}
	e.processedIDs = map[string]bool{b.ID: true}
	if err := e.recoverDurableState(ctx); err == nil {
		t.Error("overlapping interruption counted twice")
	}
	e.processedIDs = map[string]bool{"": true}
	if err := e.recoverDurableState(ctx); err == nil {
		t.Error("blank ID counted as committed")
	}
	e.processedIDs = map[string]bool{b.ID: true, sc.Batches[0].ID: true}
	if err := e.recoverDurableState(ctx); err != nil {
		t.Fatalf("complete overlapping legacy set: %v", err)
	}
}

func TestRecoveryRejectsRepositionedBatch(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	dir := t.TempDir()
	e := openDurableTest(t, sc, dir, true, nil)
	if err := e.ProcessBatch(ctx, 0); err != nil {
		t.Fatal(err)
	}
	b := sc.Batches[0]
	opts := DurableOptions{GuestStorePath: filepath.Join(dir, "guest"), ProjectionPath: filepath.Join(dir, "editorial.db")}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	deleteCommitmentRecordInDB(t, opts.GuestStorePath, "newsroom:batch:"+b.ID)
	g, err := choirstore.Open(opts.GuestStorePath)
	if err != nil {
		t.Fatal(err)
	}
	rec := newBatchIntentRecord(sc.OwnerID, sc.ComputerID, durableBatchIntent{BatchID: b.ID, Batch: b, BatchDigest: shaHex(mustJSON(b)), RecordedAt: b.At})
	req := types.CommitInboxRecordsRequest{OwnerID: sc.OwnerID, ComputerID: sc.ComputerID, CommandID: "reposition-test", Records: []types.CommitmentRecord{rec}}
	req.CommandDigest, err = choirstore.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		t.Fatal(err)
	}
	tx := g.BeginGuestTx(sc.OwnerID, sc.ComputerID)
	receipt, err := tx.CommitInboxRecords(durableCtx(ctx), req)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Records[0].InboxSeq != 2 {
		t.Fatal("expected moved intent")
	}
	if err := tx.Commit(durableCtx(ctx)); err != nil {
		t.Fatal(err)
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	e, err = OpenDurable(ctx, sc, opts)
	if err == nil {
		defer e.Close()
		t.Fatal("repositioned intent advanced recovery cursor")
	}
	if !strings.Contains(err.Error(), "indexed batch") {
		t.Fatal(err)
	}
}

func TestCheckpointBatchIdentityCoverage(t *testing.T) {
	for _, tc := range []struct {
		name        string
		processed   int
		indexed     uint64
		ids         []string
		interrupted string
		ok          bool
	}{
		{"padded duplicate", 2, 0, []string{" b "}, "b", false},
		{"padded interruption", 2, 0, []string{"b"}, " b ", false},
		{"invalid extra ID", 1, 0, []string{"b", "  "}, "", false},
		{"repeated list entry", 2, 0, []string{"b", "b"}, "", false},
		{"complete overlap", 2, 0, []string{"a", "b"}, "b", true},
		{"interruption only", 1, 0, nil, "b", true},
		{"negative count", -1, 0, nil, "", false},
		{"indexed interruption", 1, 1, nil, "b", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			interrupted := map[string]InterruptedBatchRecord{}
			if tc.interrupted != "" {
				interrupted[tc.interrupted] = InterruptedBatchRecord{ID: tc.interrupted}
			}
			err := checkBatchCoverage(tc.processed, tc.indexed, slices.Values(tc.ids), interrupted)
			if (err == nil) != tc.ok {
				t.Fatalf("want ok=%v, got %v", tc.ok, err)
			}
		})
	}
}

func TestCheckpointInterruptionIdentity(t *testing.T) {
	for _, format := range []struct {
		name    string
		indexed uint64
	}{{"legacy", 0}, {"indexed", 2}} {
		t.Run(format.name, func(t *testing.T) {
			for _, tc := range []struct {
				name, key, id string
				ok            bool
			}{
				{"distinct", "C", "C", true},
				{"duplicate record", "C", "B", false},
				{"mismatch", "C", "D", false},
				{"padded key", " B ", "B", false},
				{"padded pair", " C ", " C ", false},
				{"padded record", "C", " C ", false},
				{"blank record", "C", "", false},
				{"blank pair", "", "", false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					interrupted := map[string]InterruptedBatchRecord{"B": {ID: "B"}, tc.key: {ID: tc.id}}
					err := checkBatchCoverage(2, format.indexed, slices.Values([]string{}), interrupted)
					if (err == nil) != tc.ok {
						t.Fatalf("key %q record %q: want ok=%v, got %v", tc.key, tc.id, tc.ok, err)
					}
				})
			}
		})
	}
}
