package newsroom

// Failure list (written before bounded reopen implementation; see
// docs/problems/durable-newsroom-bounded-reopen-2026-12-29.md):
//   1. Cold OpenDurable across increasing N (anchor-aligned and max-tail) reads
//      O(N) snapshot records and scans O(N) batch intents instead of staying
//      bounded (<= K*(desks+2) snapshot reads, 0 clean intents).
//   2. Anchored cold reopen diverges from full historical delta replay (v=1..V)
//      or deletes/overwrites historical delta records.
//   3. Tampering anchor payloads, forging/mismatching anchor_* refs, or
//      substituting post-anchor full snapshots is accepted silently.
//   4. Forging intent_inbox_seq past InboxHead, mismatching intent_inbox refs,
//      introducing an uncommitted intent sequence gap, or deleting a retained
//      interrupted intent is accepted silently.
//   5. Mid-batch crashes on and around anchor boundaries lose projection events,
//      fail to close obligations, repeat research, or break reopen.
//   6. Deleting editorial.db across multiple anchors fails to rebuild byte-for-byte.
//   7. Legacy un-anchored / pre-intent-inbox stores and mixed v1/v2 chains fail
//      to reopen or upgrade cleanly.
//   8. Duplicate batches/captures/conflicts across anchor boundaries regress.
//   9. Keyset pagination silently truncates multi-page subject-ref results.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func deleteCommitmentRecordInDB(t *testing.T, guestDir, recordID string) {
	t.Helper()
	db := openTestStateSQL(t, guestDir)
	rows, err := db.Query(`SELECT h.obj_id, b.body FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id WHERE h.object_kind = 'choir.commitment_record' AND h.tombstone = 0`)
	if err != nil {
		t.Fatalf("query commitment records: %v", err)
	}
	var targetObjID int64
	found := false
	for rows.Next() {
		var objID int64
		var raw []byte
		if err := rows.Scan(&objID, &raw); err != nil {
			rows.Close()
			t.Fatalf("scan commitment record: %v", err)
		}
		var rec types.CommitmentRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			continue
		}
		if rec.RecordID == recordID {
			targetObjID = objID
			found = true
			break
		}
	}
	rows.Close()
	if !found {
		t.Fatalf("commitment record %q not found in %s", recordID, guestDir)
	}
	if _, err := db.Exec(`DELETE FROM og_bodies WHERE obj_id = ?`, targetObjID); err != nil {
		t.Fatalf("delete og_bodies: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM og_objects WHERE obj_id = ?`, targetObjID); err != nil {
		t.Fatalf("delete og_objects: %v", err)
	}
}

func deleteTrajectorySubjectRefKeysInDB(t *testing.T, guestDir, trajectoryID string, keys ...string) {
	t.Helper()
	db := openTestStateSQL(t, guestDir)
	rows, err := db.Query(`SELECT h.obj_id, b.body FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id WHERE h.object_kind = 'choir.trajectory' AND h.tombstone = 0`)
	if err != nil {
		t.Fatalf("query trajectories: %v", err)
	}
	var targetObjID int64
	var targetRec types.TrajectoryRecord
	found := false
	for rows.Next() {
		var objID int64
		var raw []byte
		if err := rows.Scan(&objID, &raw); err != nil {
			rows.Close()
			t.Fatalf("scan trajectory: %v", err)
		}
		var rec types.TrajectoryRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			continue
		}
		if rec.TrajectoryID == trajectoryID {
			targetObjID = objID
			targetRec = rec
			found = true
			break
		}
	}
	rows.Close()
	if !found {
		t.Fatalf("trajectory %q not found in %s", trajectoryID, guestDir)
	}
	for _, k := range keys {
		delete(targetRec.SubjectRefs, k)
	}
	updated, err := json.Marshal(targetRec)
	if err != nil {
		t.Fatalf("marshal updated trajectory: %v", err)
	}
	if _, err := db.Exec(`UPDATE og_bodies SET body = ? WHERE obj_id = ?`, updated, targetObjID); err != nil {
		t.Fatalf("update trajectory body: %v", err)
	}
	if _, err := db.Exec(`UPDATE og_objects SET content_hash = ? WHERE obj_id = ?`, shaHex(updated), targetObjID); err != nil {
		t.Fatalf("update trajectory hash: %v", err)
	}
}

func TestDurableBoundedColdReopenScaling(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	const maxPerLineage = int(durableAnchorInterval)
	desks := len(sc.Beats)
	maxSnapshots := maxPerLineage * (desks + 2)

	// Measure both anchor-aligned (8, 16, 32, 64, 128) and worst-case max-tail (7, 15, 31, 63, 127).
	counts := []int{7, 8, 15, 16, 31, 32, 63, 64, 127, 128}
	for _, n := range counts {
		dir := t.TempDir()
		eng := openDurableTest(t, sc, dir, true, nil)
		for i := 0; i < 3; i++ {
			if err := eng.ProcessBatch(ctx, i); err != nil {
				t.Fatalf("n=%d batch %d: %v", n, i, err)
			}
		}
		at := eng.lastBatchAt.Add(time.Second)
		for i := 3; i < n; i++ {
			cb := CaptureBatch{
				ID:   fmt.Sprintf("bounded-scale-%03d-%03d", n, i),
				At:   at.Add(time.Duration(i) * time.Second),
				Tick: true,
			}
			if err := eng.Adapter().Submit(ctx, cb); err != nil {
				t.Fatalf("n=%d tick %d: %v", n, i, err)
			}
		}
		wantDigest := eng.BuildReceipt().Digest
		wantVer := eng.persistVer
		wantJournalLen := len(eng.ProjectionEvents())
		if err := eng.Close(); err != nil {
			t.Fatalf("n=%d close: %v", n, err)
		}

		opts := DurableOptions{
			GuestStorePath: filepath.Join(dir, "guest"),
			ProjectionPath: filepath.Join(dir, "editorial.db"),
		}
		m, err := measureDurableColdReload(ctx, sc, opts)
		if err != nil {
			t.Fatalf("n=%d measure: %v", n, err)
		}
		if m.TotalSnapshotRecords > maxSnapshots {
			t.Fatalf("n=%d total snapshot reads = %d, exceeds bounded budget %d (base=%d ver=%d)",
				n, m.TotalSnapshotRecords, maxSnapshots, m.BaseVersion, m.PersistVersion)
		}
		if m.BatchIntentsListed != 0 {
			t.Fatalf("n=%d clean reopen listed %d batch intents, want 0", n, m.BatchIntentsListed)
		}
		if m.IntentInboxHead != int64(n) || m.IntentInboxCursor != int64(n) {
			t.Fatalf("n=%d intent inbox head=%d cursor=%d, want %d", n, m.IntentInboxHead, m.IntentInboxCursor, n)
		}
		if m.ProjectionEventsRead > 1 && n >= 8 {
			t.Fatalf("n=%d caught-up reopen read %d editorial_events rows, want <= 1", n, m.ProjectionEventsRead)
		}

		reopened, err := OpenDurable(ctx, sc, opts)
		if err != nil {
			t.Fatalf("n=%d reopen: %v", n, err)
		}
		if got := reopened.BuildReceipt().Digest; got != wantDigest {
			_ = reopened.Close()
			t.Fatalf("n=%d reopen digest %s != %s", n, got, wantDigest)
		}
		if len(reopened.projEvents) != 0 {
			_ = reopened.Close()
			t.Fatalf("n=%d cold reopen retained %d projEvents in RAM, want 0", n, len(reopened.projEvents))
		}
		if got := len(reopened.ProjectionEvents()); got != wantJournalLen {
			_ = reopened.Close()
			t.Fatalf("n=%d lazy ProjectionEvents() = %d, want %d", n, got, wantJournalLen)
		}

		// Verify unbroken historical delta chain parity on a representative multi-anchor run.
		if n == 31 || n == 32 {
			fullSnap, fullJournal, fullBase, fullReads, err := loadEngineCheckpointChainVerified(ctx, reopened.guest, sc.OwnerID, sc.ComputerID, engineRecordID(wantVer), wantVer)
			if err != nil {
				_ = reopened.Close()
				t.Fatalf("n=%d full historical delta replay failed: %v", n, err)
			}
			if fullBase != 1 || fullReads != int(wantVer) {
				_ = reopened.Close()
				t.Fatalf("n=%d unbroken delta history expected base=1 reads=%d, got base=%d reads=%d", n, wantVer, fullBase, fullReads)
			}
			if len(fullJournal) != wantJournalLen {
				_ = reopened.Close()
				t.Fatalf("n=%d full delta journal=%d want %d", n, len(fullJournal), wantJournalLen)
			}
			if gotFull, gotAnchor := shaHex(mustJSON(fullSnap)), shaHex(mustJSON(reopened.durable.prevEngine)); gotFull != gotAnchor {
				_ = reopened.Close()
				t.Fatalf("n=%d anchored state digest %s != full delta replay %s", n, gotAnchor, gotFull)
			}
		}
		_ = reopened.Close()

		t.Logf("scale n=%3d ver=%3d anchored=%v anchor=%3d snap_reads=%2d (eng=%d front=%d desks=%d) intents_listed=%d proj_rows_read=%d eng_anchor_bytes=%d snap_bytes=%d elapsed=%s",
			n, m.PersistVersion, m.Anchored, m.BaseVersion, m.TotalSnapshotRecords, m.EngineRecordsRead, m.FrontRecordsRead, m.DeskRecordsRead, m.BatchIntentsListed, m.ProjectionEventsRead, m.EngineAnchorBytes, m.TotalSnapshotBytes, m.Elapsed)
	}
}

func TestDurableBoundedProjectionScanAndDeletedProjectionRebuildAcrossAnchors(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	dir := t.TempDir()
	eng := openDurableTest(t, sc, dir, true, nil)
	// Run the entire scenario (15 batches with publications, revisions, editions)
	// plus additional ticks so multiple anchors (v=9, v=17, v=25) are crossed.
	for i := range sc.Batches {
		if err := eng.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("scenario batch %d (%s): %v", i, sc.Batches[i].ID, err)
		}
	}
	at := eng.lastBatchAt.Add(time.Hour)
	if len(eng.editions) > 0 && eng.editions[len(eng.editions)-1].Clock.After(at) {
		at = eng.editions[len(eng.editions)-1].Clock.Add(time.Minute)
	}
	for i := 0; i < 12; i++ {
		cb := CaptureBatch{
			ID:   fmt.Sprintf("post-scenario-tick-%02d", i),
			At:   at.Add(time.Duration(i) * time.Minute),
			Tick: true,
		}
		if err := eng.Adapter().Submit(ctx, cb); err != nil {
			t.Fatalf("post-scenario tick %d: %v", i, err)
		}
	}
	wantReceipt := eng.BuildReceipt()
	wantCursor := eng.projCursor
	wantEvents := eng.ProjectionEvents()
	if len(wantEvents) < 4 || eng.persistVer < 25 {
		t.Fatalf("expected >= 4 projection events and persistVer >= 25, got events=%d ver=%d", len(wantEvents), eng.persistVer)
	}
	wantWitness, err := eng.WitnessEdition(ctx, len(eng.editions)-1)
	if err != nil {
		t.Fatalf("witness before close: %v", err)
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	opts := DurableOptions{
		GuestStorePath: filepath.Join(dir, "guest"),
		ProjectionPath: filepath.Join(dir, "editorial.db"),
	}
	// Caught-up reopen reads <= 1 editorial_events row, NOT all len(wantEvents).
	m, err := measureDurableColdReload(ctx, sc, opts)
	if err != nil {
		t.Fatalf("measure: %v", err)
	}
	if m.ProjectionEventsRead > 1 {
		t.Fatalf("caught-up reopen read %d projection events out of %d, want <= 1", m.ProjectionEventsRead, len(wantEvents))
	}

	// Disaster recovery: delete editorial.db completely and reopen across 3 anchors.
	rebuildDir := t.TempDir()
	copyDirContents(t, dir, rebuildDir)
	projPath := filepath.Join(rebuildDir, "editorial.db")
	for _, p := range []string{projPath, projPath + "-wal", projPath + "-shm", projPath + "-journal"} {
		_ = os.Remove(p)
	}
	rebuilt, err := OpenDurable(ctx, sc, DurableOptions{
		GuestStorePath: filepath.Join(rebuildDir, "guest"),
		ProjectionPath: projPath,
	})
	if err != nil {
		t.Fatalf("rebuild deleted editorial.db across anchors failed: %v", err)
	}
	defer rebuilt.Close()
	if rebuilt.projCursor.HeadSequence != wantCursor.HeadSequence || rebuilt.projCursor.Digest != wantCursor.Digest || rebuilt.projCursor.HeadDigest != wantCursor.HeadDigest {
		t.Fatalf("rebuilt cursor %+v != want %+v", rebuilt.projCursor, wantCursor)
	}
	if got := rebuilt.BuildReceipt().Digest; got != wantReceipt.Digest {
		t.Fatalf("rebuilt receipt %s != want %s", got, wantReceipt.Digest)
	}
	gotWitness, err := rebuilt.WitnessEdition(ctx, len(rebuilt.editions)-1)
	if err != nil {
		t.Fatalf("rebuilt witness: %v", err)
	}
	if gotWitness.Digest != wantWitness.Digest {
		t.Fatalf("rebuilt witness digest %s != want %s", gotWitness.Digest, wantWitness.Digest)
	}
	if gotEvs := rebuilt.ProjectionEvents(); len(gotEvs) != len(wantEvents) {
		t.Fatalf("rebuilt events %d != want %d", len(gotEvs), len(wantEvents))
	}

	// The latest row alone cannot prove completeness of a full-history request.
	db, err := openSQLiteForTest(projPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DELETE FROM editorial_events WHERE sequence=(SELECT MIN(sequence) FROM editorial_events)"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if events := rebuilt.ProjectionEvents(); events != nil {
		t.Errorf("accepted truncated history of %d events", len(events))
	}
	if _, err := rebuilt.WitnessEdition(ctx, len(rebuilt.editions)-1); err == nil {
		t.Error("built witness from truncated history")
	}

	// Refusal: deleting editorial_events rows behind a matching editorial_cursor must be refused.
	tamperDir := t.TempDir()
	copyDirContents(t, dir, tamperDir)
	tProjDB, err := openSQLiteForTest(filepath.Join(tamperDir, "editorial.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tProjDB.Exec(`DELETE FROM editorial_events`); err != nil {
		tProjDB.Close()
		t.Fatal(err)
	}
	tProjDB.Close()
	if engBad, err := OpenDurable(ctx, sc, DurableOptions{
		GuestStorePath: filepath.Join(tamperDir, "guest"),
		ProjectionPath: filepath.Join(tamperDir, "editorial.db"),
	}); err == nil {
		_ = engBad.Close()
		t.Fatalf("OpenDurable accepted deleted editorial_events behind matching cursor")
	}

	// Refusal: editorial.db ahead of committed guest checkpoint must be refused.
	aheadDir := t.TempDir()
	copyDirContents(t, dir, aheadDir)
	aProjDB, err := openSQLiteForTest(filepath.Join(aheadDir, "editorial.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := aProjDB.Exec(`UPDATE editorial_cursor SET head_sequence = head_sequence + 1 WHERE id = 1`); err != nil {
		aProjDB.Close()
		t.Fatal(err)
	}
	aProjDB.Close()
	if engBad, err := OpenDurable(ctx, sc, DurableOptions{
		GuestStorePath: filepath.Join(aheadDir, "guest"),
		ProjectionPath: filepath.Join(aheadDir, "editorial.db"),
	}); err == nil {
		_ = engBad.Close()
		t.Fatalf("OpenDurable accepted editorial_cursor ahead of guest checkpoint")
	}
}

func openSQLiteForTest(path string) (*sql.DB, error) {
	return sql.Open("sqlite", path)
}

func TestDurableAnchorAndIntentInboxCorruptionRefusals(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)

	// Build a multi-anchor store: 18 batches -> persistVer = 19, anchored at v = 17
	// with 2 post-anchor tail deltas (v = 18, v = 19).
	baseDir := t.TempDir()
	eng := openDurableTest(t, sc, baseDir, true, nil)
	for i := 0; i < 6; i++ {
		if err := eng.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("batch %d: %v", i, err)
		}
	}
	at := eng.lastBatchAt.Add(time.Hour)
	for i := 6; i < 18; i++ {
		cb := CaptureBatch{ID: fmt.Sprintf("anchor-tamper-tick-%02d", i), At: at.Add(time.Duration(i) * time.Minute), Tick: true}
		if err := eng.Adapter().Submit(ctx, cb); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
	}
	persistVer := eng.persistVer
	baseDigest := eng.BuildReceipt().Digest
	if persistVer != 19 {
		t.Fatalf("persistVer = %d, want 19", persistVer)
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	const anchorVer uint64 = 17
	sportsID := worldmachine.NewsroomBeatEntityID("sports")
	geoID := worldmachine.NewsroomBeatEntityID("geography")
	frontID := worldmachine.NewsroomFrontEntityID
	sportsTID := deskTrajectoryID(sc.OwnerID, sc.ComputerID, sportsID)
	frontTID := deskTrajectoryID(sc.OwnerID, sc.ComputerID, frontID)

	// Control: clean clone reopens and matches digest.
	ctrlDir := t.TempDir()
	copyDirContents(t, baseDir, ctrlDir)
	ctrl := openDurableTest(t, sc, ctrlDir, false, nil)
	if got := ctrl.BuildReceipt().Digest; got != baseDigest {
		t.Fatalf("control digest %s != %s", got, baseDigest)
	}
	_ = ctrl.Close()

	cases := []struct {
		name   string
		mutate func(t *testing.T, guestDir string)
	}{
		{
			name: "engine_anchor_payload_1byte_tamper",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, engineAnchorRecordID(anchorVer), func(rec *types.CommitmentRecord) {
					var s durableEngineSnapshot
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &s)
					s.ProcessedBatches++
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(s)
				})
			},
		},
		{
			name: "front_anchor_payload_1byte_tamper",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotAnchorRecordID(frontID, anchorVer), func(rec *types.CommitmentRecord) {
					var s durableFrontSnapshot
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &s)
					s.NoOpNominations++
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(s)
				})
			},
		},
		{
			name: "desk_anchor_payload_1byte_tamper",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotAnchorRecordID(sportsID, anchorVer), func(rec *types.CommitmentRecord) {
					var s durableDeskSnapshot
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &s)
					s.Label = "Sportz"
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(s)
				})
			},
		},
		{
			name: "engine_anchor_wrong_action",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, engineAnchorRecordID(anchorVer), func(rec *types.CommitmentRecord) {
					rec.Learning.Action = durableEngineAction
				})
			},
		},
		{
			name: "desk_anchor_wrong_action",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotAnchorRecordID(sportsID, anchorVer), func(rec *types.CommitmentRecord) {
					rec.Learning.Action = durableSnapshotAction
				})
			},
		},
		{
			name: "front_anchor_wrong_action",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotAnchorRecordID(frontID, anchorVer), func(rec *types.CommitmentRecord) {
					rec.Learning.Action = durableSnapshotAction
				})
			},
		},
		{
			name: "engine_post_anchor_replaced_with_full_snapshot",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, engineRecordID(18), func(rec *types.CommitmentRecord) {
					raw, _ := json.Marshal(durableEngineSnapshot{Schema: DurableStateSchema, Version: 1, PersistVersion: 18})
					rec.Learning.DeskTrajectory.State = raw
				})
			},
		},
		{
			name: "desk_post_anchor_replaced_with_schemaless_snapshot",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, 18), func(rec *types.CommitmentRecord) {
					raw, _ := json.Marshal(durableDeskSnapshot{ID: sportsID, Slug: "sports", Label: "Sports"})
					rec.Learning.DeskTrajectory.State = raw
				})
			},
		},
		{
			name: "front_post_anchor_replaced_with_schemaless_snapshot",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(frontID, 18), func(rec *types.CommitmentRecord) {
					raw, _ := json.Marshal(durableFrontSnapshot{DeskID: frontID})
					rec.Learning.DeskTrajectory.State = raw
				})
			},
		},
		{
			name: "desk_anchor_version_disagrees_with_front",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, sportsTID, map[string]string{
					durableAnchorVersionRef:  "9",
					durableAnchorEngineRef:   engineAnchorRecordID(9),
					durableAnchorSnapshotRef: snapshotAnchorRecordID(sportsID, 9),
				})
			},
		},
		{
			name: "desk_anchor_engine_digest_disagrees_with_front",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, sportsTID, map[string]string{
					durableAnchorEngineDigestRef: strings.Repeat("a", 64),
				})
			},
		},
		{
			name: "desk_missing_anchor_refs_while_front_anchored",
			mutate: func(t *testing.T, guestDir string) {
				deleteTrajectorySubjectRefKeysInDB(t, guestDir, sportsTID,
					durableAnchorVersionRef, durableAnchorEngineRef, durableAnchorSnapshotRef,
					durableAnchorEngineDigestRef, durableAnchorStateDigestRef)
			},
		},
		{
			name: "front_partial_anchor_refs",
			mutate: func(t *testing.T, guestDir string) {
				deleteTrajectorySubjectRefKeysInDB(t, guestDir, frontTID, durableAnchorStateDigestRef)
			},
		},
		{
			name: "front_anchor_version_exceeds_state_version",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, frontTID, map[string]string{
					durableAnchorVersionRef: "99",
				})
			},
		},
		{
			name: "front_anchor_version_zero",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, frontTID, map[string]string{
					durableAnchorVersionRef: "0",
				})
			},
		},
		{
			name: "desk_anchor_snapshot_record_swapped_to_other_desk",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, sportsTID, map[string]string{
					durableAnchorSnapshotRef: snapshotAnchorRecordID(geoID, anchorVer),
				})
			},
		},
		{
			name: "front_intent_inbox_seq_exceeds_head",
			mutate: func(t *testing.T, guestDir string) {
				// Advance both trajectory and delta seq past actual InboxHead (18) to try to hide intents.
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, frontTID, map[string]string{
					durableIntentInboxSeqRef: "999",
				})
				tamperCommitmentRecordInDB(t, guestDir, engineRecordID(persistVer), func(rec *types.CommitmentRecord) {
					var d durableEngineDelta
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &d)
					d.IntentInboxSeq = 999
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(d)
				})
			},
		},
		{
			name: "front_intent_inbox_seq_disagrees_with_engine",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, frontTID, map[string]string{
					durableIntentInboxSeqRef: "10",
				})
			},
		},
		{
			name: "front_intent_inbox_wrong_scope",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, frontTID, map[string]string{
					durableIntentInboxRef: "newsroom-intents:other-owner:other-comp",
				})
			},
		},
		{
			name: "front_partial_intent_inbox_refs",
			mutate: func(t *testing.T, guestDir string) {
				deleteTrajectorySubjectRefKeysInDB(t, guestDir, frontTID, durableIntentInboxSeqRef)
			},
		},
		{
			name: "beat_trajectory_unexpectedly_carries_intent_inbox_refs",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, sportsTID, map[string]string{
					durableIntentInboxRef:    newsroomIntentInbox(sc.OwnerID, sc.ComputerID),
					durableIntentInboxSeqRef: "18",
				})
			},
		},
		{
			name: "forged_anchor_digest_and_payload_breaks_lineage_parity",
			mutate: func(t *testing.T, guestDir string) {
				// Rewrite BOTH the sports anchor payload (dropping its incidents) AND
				// sports trajectory anchor_state_digest; cross-lineage parity must still refuse.
				var forgedRaw []byte
				tamperCommitmentRecordInDB(t, guestDir, snapshotAnchorRecordID(sportsID, anchorVer), func(rec *types.CommitmentRecord) {
					var s durableDeskSnapshot
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &s)
					s.Incidents = nil
					s.IncidentOrder = nil
					forgedRaw, _ = json.Marshal(s)
					rec.Learning.DeskTrajectory.State = forgedRaw
				})
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, sportsTID, map[string]string{
					durableAnchorStateDigestRef: shaHex(forgedRaw),
				})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workDir := t.TempDir()
			copyDirContents(t, baseDir, workDir)
			guestDir := filepath.Join(workDir, "guest")
			tc.mutate(t, guestDir)
			e, err := OpenDurable(ctx, sc, DurableOptions{
				GuestStorePath: guestDir,
				ProjectionPath: filepath.Join(workDir, "editorial.db"),
			})
			if e != nil {
				_ = e.Close()
			}
			if err == nil {
				t.Fatalf("case %s: OpenDurable accepted corrupted/forged state", tc.name)
			}
		})
	}

	// Sequence gap in uncommitted intent inbox must be refused.
	t.Run("uncommitted_intent_sequence_gap_refused", func(t *testing.T) {
		workDir := t.TempDir()
		copyDirContents(t, baseDir, workDir)
		crashID := "gap-crash-batch"
		e := openDurableWithHooks(t, sc, workDir, false, nil, crashHooks("after_intent", crashID, ""))
		cb := CaptureBatch{ID: crashID, At: e.lastBatchAt.Add(time.Hour), Tick: true}
		if err := e.Adapter().Submit(ctx, cb); !errors.Is(err, errCrashInjected) {
			t.Fatalf("expected injected crash, got %v", err)
		}
		_ = e.Close()
		deleteCommitmentRecordInDB(t, filepath.Join(workDir, "guest"), "newsroom:batch:"+crashID)
		bad, err := OpenDurable(ctx, sc, DurableOptions{
			GuestStorePath: filepath.Join(workDir, "guest"),
			ProjectionPath: filepath.Join(workDir, "editorial.db"),
		})
		if bad != nil {
			_ = bad.Close()
		}
		if err == nil {
			t.Fatalf("OpenDurable accepted sequence gap in uncommitted intent inbox")
		}
	})

	// Deleted retained intent for an already-recorded interrupted batch must be refused.
	t.Run("deleted_retained_interrupted_intent_refused", func(t *testing.T) {
		workDir := t.TempDir()
		copyDirContents(t, baseDir, workDir)
		crashID := "retained-interrupted-batch"
		e := openDurableWithHooks(t, sc, workDir, false, nil, crashHooks("after_intent", crashID, ""))
		cb := CaptureBatch{ID: crashID, At: e.lastBatchAt.Add(time.Hour), Tick: true}
		if err := e.Adapter().Submit(ctx, cb); !errors.Is(err, errCrashInjected) {
			t.Fatalf("expected injected crash, got %v", err)
		}
		_ = e.Close()
		// First reopen closes and records the interrupted batch.
		recovered := openDurableTest(t, sc, workDir, false, nil)
		if _, ok := recovered.interruptedBatches[crashID]; !ok {
			t.Fatalf("expected interrupted batch %s recorded", crashID)
		}
		_ = recovered.Close()
		// Deleting the retained intent record must be refused on next reopen.
		deleteCommitmentRecordInDB(t, filepath.Join(workDir, "guest"), "newsroom:batch:"+crashID)
		bad, err := OpenDurable(ctx, sc, DurableOptions{
			GuestStorePath: filepath.Join(workDir, "guest"),
			ProjectionPath: filepath.Join(workDir, "editorial.db"),
		})
		if bad != nil {
			_ = bad.Close()
		}
		if err == nil {
			t.Fatalf("OpenDurable accepted missing retained interrupted intent record")
		}
	})
}

func TestDurableAnchorBoundaryMidBatchCrashes(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	// Batch 0 is v=2; add 6 ticks (v=3..8) so that scenario batch 1 (b02-three-deliveries,
	// which opens research "arena-closure-cause" AND writes a publication/projection event!)
	// lands RIGHT ON periodic anchor v = 9!
	const targetIdx = 1
	const question = "arena-closure-cause"
	targetBatch := sc.Batches[targetIdx]
	targetBatch.Deliveries = append([]Delivery(nil), targetBatch.Deliveries...)
	targetBatch.At = sc.Batches[0].At.Add(2 * time.Hour)
	for i := range targetBatch.Deliveries {
		targetBatch.Deliveries[i].DeliveredAt = targetBatch.At
		if targetBatch.Deliveries[i].AvailableAt.After(targetBatch.At) {
			targetBatch.Deliveries[i].AvailableAt = targetBatch.At
		}
	}

	buildPrefixToV8 := func(t *testing.T, dir string, exec ResearchExecutor, hooks *durableHooks) *Engine {
		t.Helper()
		eng := openDurableWithHooks(t, sc, dir, true, exec, hooks)
		if err := eng.ProcessBatch(ctx, 0); err != nil {
			t.Fatalf("batch 0: %v", err)
		}
		at := eng.lastBatchAt.Add(time.Minute)
		for i := 0; i < 6; i++ {
			cb := CaptureBatch{ID: fmt.Sprintf("pre-anchor-tick-%d", i), At: at.Add(time.Duration(i) * time.Minute), Tick: true}
			if err := eng.Adapter().Submit(ctx, cb); err != nil {
				t.Fatalf("tick %d: %v", i, err)
			}
		}
		if eng.persistVer != 8 {
			t.Fatalf("expected persistVer=8 before anchor batch, got %d", eng.persistVer)
		}
		return eng
	}

	// Clean control at v=9 (anchored!).
	cleanDir := t.TempDir()
	cleanEng := buildPrefixToV8(t, cleanDir, nil, nil)
	if err := cleanEng.Adapter().Submit(ctx, batchToCaptureBatch(targetBatch)); err != nil {
		t.Fatalf("clean anchor batch: %v", err)
	}
	if cleanEng.persistVer != 9 {
		t.Fatalf("clean persistVer=%d want 9", cleanEng.persistVer)
	}
	cleanDigest := cleanEng.BuildReceipt().Digest
	cleanCursor := cleanEng.projCursor
	_ = cleanEng.Close()

	for _, boundary := range []string{
		"after_intent",
		"after_precommit",
		"after_report",
		"before_checkpoint",
		"after_checkpoint",
		"before_projection",
		"after_projection",
	} {
		t.Run("on_anchor_v9_"+boundary, func(t *testing.T) {
			dir := t.TempDir()
			exec := newCountingResearchExecutor()
			eng := buildPrefixToV8(t, dir, exec, crashHooks(boundary, targetBatch.ID, question))
			if err := eng.Adapter().Submit(ctx, batchToCaptureBatch(targetBatch)); !errors.Is(err, errCrashInjected) {
				t.Fatalf("boundary %s err=%v want injected crash", boundary, err)
			}
			_ = eng.Close()

			opts := DurableOptions{
				GuestStorePath: filepath.Join(dir, "guest"),
				ProjectionPath: filepath.Join(dir, "editorial.db"),
			}
			m, err := measureDurableColdReload(ctx, sc, opts)
			if err != nil {
				t.Fatalf("%s measure before reopen: %v", boundary, err)
			}
			committed := boundary == "after_checkpoint" || boundary == "before_projection" || boundary == "after_projection"
			if committed {
				if !m.Anchored || m.BaseVersion != 9 || m.TotalSnapshotRecords != len(sc.Beats)+2 {
					t.Fatalf("%s expected anchored v9 with 1 read/lineage, got %+v", boundary, m)
				}
				if m.BatchIntentsListed != 0 {
					t.Fatalf("%s committed anchor batch listed %d uncommitted intents, want 0", boundary, m.BatchIntentsListed)
				}
			} else {
				// Only the 1 uncommitted intent is returned by the inbox seek, not all 7 prior intents!
				if m.BatchIntentsListed != 1 {
					t.Fatalf("%s uncommitted anchor batch listed %d intents, want 1", boundary, m.BatchIntentsListed)
				}
			}

			reopenExec := newCountingResearchExecutor()
			reopened := openDurableWithHooks(t, sc, dir, false, reopenExec, nil)
			if reopenExec.total() != 0 {
				_ = reopened.Close()
				t.Fatalf("%s reopen repeated research %d times", boundary, reopenExec.total())
			}
			if committed {
				if got := reopened.BuildReceipt().Digest; got != cleanDigest {
					_ = reopened.Close()
					t.Fatalf("%s reopened digest %s != clean %s", boundary, got, cleanDigest)
				}
				if reopened.projCursor.HeadSequence != cleanCursor.HeadSequence || reopened.projCursor.Digest != cleanCursor.Digest {
					_ = reopened.Close()
					t.Fatalf("%s projection catch-up on anchor v9 cursor %+v != clean %+v", boundary, reopened.projCursor, cleanCursor)
				}
			} else {
				if _, ok := reopened.interruptedBatches[targetBatch.ID]; !ok {
					_ = reopened.Close()
					t.Fatalf("%s did not record interrupted batch", boundary)
				}
				if reopened.persistVer != 9 {
					_ = reopened.Close()
					t.Fatalf("%s recovery commit expected v9, got %d", boundary, reopened.persistVer)
				}
			}
			_ = reopened.Close()

			// Second reopen must see 0 uncommitted intents and stay anchored at v=9.
			m2, err := measureDurableColdReload(ctx, sc, opts)
			if err != nil {
				t.Fatalf("%s second measure: %v", boundary, err)
			}
			if !m2.Anchored || m2.BaseVersion != 9 || m2.BatchIntentsListed != 0 {
				t.Fatalf("%s second reopen metrics unexpected: %+v", boundary, m2)
			}
			if !committed && m2.InterruptedBatchIntentsRead != 1 {
				t.Fatalf("%s second reopen interrupted intent point lookups = %d, want 1", boundary, m2.InterruptedBatchIntentsRead)
			}
		})
	}
}

func TestDurableMixedChainsLegacyUpgradeAndDuplicatesAcrossAnchors(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	dir := t.TempDir()
	eng := openDurableTest(t, sc, dir, true, nil)
	for i := 0; i < 3; i++ {
		if err := eng.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("batch %d: %v", i, err)
		}
	}
	lastAt := eng.lastBatchAt
	persistVer := eng.persistVer
	_ = eng.Close()

	// Downgrade the store into a legacy pre-intent-inbox, mixed v1/v2 delta store,
	// AND inject a legacy AppendCommitmentRecord uncommitted intent (without inbox).
	guestDir := filepath.Join(dir, "guest")
	frontTID := deskTrajectoryID(sc.OwnerID, sc.ComputerID, worldmachine.NewsroomFrontEntityID)
	sportsID := worldmachine.NewsroomBeatEntityID("sports")
	deleteTrajectorySubjectRefKeysInDB(t, guestDir, frontTID, durableIntentInboxRef, durableIntentInboxSeqRef)
	for v := uint64(1); v <= persistVer; v++ {
		tamperCommitmentRecordInDB(t, guestDir, engineRecordID(v), func(rec *types.CommitmentRecord) {
			if v == 1 {
				var s durableEngineSnapshot
				if err := json.Unmarshal(rec.Learning.DeskTrajectory.State, &s); err != nil {
					t.Fatal(err)
				}
				s.IntentInbox = ""
				s.IntentInboxSeq = 0
				rec.Learning.DeskTrajectory.State, _ = json.Marshal(s)
				return
			}
			var d durableEngineDelta
			if err := json.Unmarshal(rec.Learning.DeskTrajectory.State, &d); err != nil {
				t.Fatal(err)
			}
			d.IntentInbox = ""
			d.IntentInboxSeq = 0
			if v == 2 {
				d.Schema = legacyEngineDeltaSchema
			}
			rec.Learning.DeskTrajectory.State, _ = json.Marshal(d)
		})
	}
	tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, 2), func(rec *types.CommitmentRecord) {
		var d durableDeskDelta
		_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &d)
		d.Schema = legacyDeskDeltaSchema
		rec.Learning.DeskTrajectory.State, _ = json.Marshal(d)
	})
	// A mixed upgrade can have sequenced intents before the first cursor.
	// Deleting only the head leaves those intents stranded and must fail.
	broken := t.TempDir()
	copyDirContents(t, dir, broken)
	brokenGuest := filepath.Join(broken, "guest")
	db := openTestStateSQL(t, brokenGuest)
	if _, err := db.Exec(`DELETE FROM og_objects WHERE object_kind = 'choir.inbox_head' AND canonical_id LIKE '%newsroom-intents%'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM og_objects WHERE object_kind = 'choir.inbox_head' AND json_extract(metadata, '$.inbox') = ?`, newsroomIntentInbox(sc.OwnerID, sc.ComputerID)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if bad, err := OpenDurable(ctx, sc, DurableOptions{GuestStorePath: brokenGuest, ProjectionPath: filepath.Join(broken, "editorial.db")}); err == nil {
		bad.Close()
		t.Fatal("accepted sequenced intents after head reset")
	} else if !strings.Contains(err.Error(), "invalid legacy intent sequence") {
		t.Fatal(err)
	}
	// Append a legacy uncommitted intent directly via AppendCommitmentRecord (no inbox).
	legacyUncommitted := Batch{
		ID: "legacy-uncommitted-batch",
		At: lastAt.Add(time.Minute),
		Deliveries: []Delivery{{
			DeliveryID: "d-legacy-int", CaptureID: "cap-legacy-interrupted",
			Publisher: "wire", URL: "https://example.invalid/wire/legacy-int",
			Title: "Legacy interrupted capture", Body: "Legacy body",
			Entities: []string{"entity:basketball"}, Kind: "report",
			AvailableAt: lastAt.Add(time.Minute), DeliveredAt: lastAt.Add(time.Minute),
		}},
	}
	legacyDigest := shaHex(mustJSON(legacyUncommitted))
	legacyRec := newBatchIntentRecord(sc.OwnerID, sc.ComputerID, durableBatchIntent{
		BatchID:                  legacyUncommitted.ID,
		BatchDigest:              legacyDigest,
		PreviousProcessedBatches: 3,
		Batch:                    legacyUncommitted,
		RecordedAt:               legacyUncommitted.At,
	})
	legacyRec.Inbox = ""
	legacyRec.SenderInbox = ""
	legacyRec.Addressee = durableLearningSender
	guest, err := choirstore.Open(guestDir)
	if err != nil {
		t.Fatal(err)
	}
	tx := guest.BeginGuestTx(sc.OwnerID, sc.ComputerID)
	if _, err := tx.AppendCommitmentRecord(durableCtx(ctx), sc.OwnerID, sc.ComputerID, legacyRec, legacyUncommitted.At); err != nil {
		guest.Close()
		t.Fatal(err)
	}
	if err := tx.Commit(durableCtx(ctx)); err != nil {
		guest.Close()
		t.Fatal(err)
	}
	guest.Close()

	// Reopen legacy store: must recover legacy uncommitted intent via unbounded pagination.
	reopened := openDurableTest(t, sc, dir, false, nil)
	if _, ok := reopened.interruptedBatches[legacyUncommitted.ID]; !ok {
		_ = reopened.Close()
		t.Fatalf("legacy reopen missed uncommitted legacy intent")
	}

	// Process 16 more batches across two periodic anchors (v=9, v=17) to upgrade cleanly.
	at := reopened.lastBatchAt.Add(time.Minute)
	for i := 0; i < 16; i++ {
		cb := CaptureBatch{ID: fmt.Sprintf("post-upgrade-%02d", i), At: at.Add(time.Duration(i) * time.Minute), Tick: true}
		if err := reopened.Adapter().Submit(ctx, cb); err != nil {
			_ = reopened.Close()
			t.Fatalf("post-upgrade tick %d: %v", i, err)
		}
	}
	wantDigest := reopened.BuildReceipt().Digest
	_ = reopened.Close()

	// Cold reopen after upgrade is now anchored AND uses bounded intent inbox (0 intents scanned)!
	opts := DurableOptions{
		GuestStorePath: guestDir,
		ProjectionPath: filepath.Join(dir, "editorial.db"),
	}
	m, err := measureDurableColdReload(ctx, sc, opts)
	if err != nil {
		t.Fatalf("measure after upgrade: %v", err)
	}
	if !m.Anchored || m.BaseVersion != 17 || m.BatchIntentsListed != 0 || m.InterruptedBatchIntentsRead != 1 {
		t.Fatalf("upgraded store metrics unexpected: %+v", m)
	}

	after := openDurableTest(t, sc, dir, false, nil)
	defer after.Close()
	if got := after.BuildReceipt().Digest; got != wantDigest {
		t.Fatalf("post-upgrade reopen digest %s != %s", got, wantDigest)
	}

	// Duplicate batch from BEFORE anchor v=9 is an idempotent no-op.
	beforeVer := after.persistVer
	if err := after.Adapter().Submit(ctx, batchToCaptureBatch(sc.Batches[0])); err != nil {
		t.Fatalf("duplicate pre-anchor batch failed: %v", err)
	}
	if after.persistVer != beforeVer {
		t.Fatalf("duplicate pre-anchor batch advanced persistVer %d -> %d", beforeVer, after.persistVer)
	}

	// Conflicting content for a pre-anchor batch is refused.
	conflictPre := batchToCaptureBatch(sc.Batches[0])
	conflictPre.Captures[0].Title = "mutated pre-anchor title"
	if err := after.Adapter().Submit(ctx, conflictPre); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("conflicting pre-anchor batch err=%v want conflict", err)
	}

	// Re-delivering the legacy interrupted capture in a new batch after two anchors
	// is recognized as duplicate_capture via retained intent lookup (no wake, never cited).
	nOutcomes := len(after.deliveryOutcomes)
	dupInterrupted := CaptureBatch{
		ID:       "redeliver-legacy-interrupted-capture",
		At:       after.lastBatchAt.Add(time.Minute),
		Captures: []worldmachine.CaptureIngestInput{captureInputFromDelivery(legacyUncommitted.Deliveries[0])},
	}
	if err := after.Adapter().Submit(ctx, dupInterrupted); err != nil {
		t.Fatalf("redeliver interrupted capture: %v", err)
	}
	if got := after.deliveryOutcomes[nOutcomes:]; len(got) != 1 || got[0].Status != "duplicate_capture" || got[0].Material {
		t.Fatalf("redelivered interrupted capture outcome = %+v, want non-material duplicate_capture", got)
	}
	if _, ok := after.captures[legacyUncommitted.Deliveries[0].CaptureID]; ok {
		t.Fatalf("interrupted capture entered committed captures map")
	}

	// Conflicting content for the legacy interrupted batch ID is refused across anchors.
	conflictInt := batchToCaptureBatch(legacyUncommitted)
	conflictInt.Captures[0].Title = "mutated interrupted batch"
	if err := after.Adapter().Submit(ctx, conflictInt); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("conflicting interrupted batch err=%v want conflict", err)
	}
}

func TestIntentUpgradeContinuity(t *testing.T) {
	const box = "newsroom-intents:a:b"
	// Pre-inbox writers left both fields empty. The first inbox writer
	// used CommitInboxRecords, which assigned a positive sequence.
	if err := checkLegacyIntentRange([]types.CommitmentRecord{{}}, box, 0); err != nil {
		t.Fatal(err)
	}
	one := types.CommitmentRecord{Inbox: box, InboxSeq: 1}
	two := types.CommitmentRecord{Inbox: box, InboxSeq: 2}
	if err := checkLegacyIntentRange([]types.CommitmentRecord{two, {}, one}, box, 2); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		head int64
		rows []types.CommitmentRecord
	}{
		{0, []types.CommitmentRecord{{Inbox: box}}}, {0, []types.CommitmentRecord{{InboxSeq: 1}}},
		{2, []types.CommitmentRecord{two}}, {0, []types.CommitmentRecord{one}}, {1, []types.CommitmentRecord{two}},
		{2, []types.CommitmentRecord{two, two}}, {0, []types.CommitmentRecord{{Inbox: "newsroom-intents:c:d", InboxSeq: 1}}},
	} {
		if checkLegacyIntentRange(tc.rows, box, tc.head) == nil {
			t.Fatalf("accepted invalid range %+v", tc)
		}
	}
	rec := types.CommitmentRecord{RecordID: "intent", Inbox: box}
	good := types.InboxRecordReceipt{RecordID: "intent", Inbox: box, InboxSeq: 2}
	if _, err := nextIntentSequence([]types.InboxRecordReceipt{good}, rec, 1); err != nil {
		t.Fatal(err)
	}
	for _, seq := range []int64{0, 1, 3} {
		bad := good
		bad.InboxSeq = seq
		if _, err := nextIntentSequence([]types.InboxRecordReceipt{bad}, rec, 1); err == nil {
			t.Fatalf("accepted %d", seq)
		}
	}
	if _, err := nextIntentSequence(nil, rec, 0); err == nil {
		t.Fatal("accepted empty receipt")
	}
}
