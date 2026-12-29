package newsroom

// Failure list (written before reload/bootstrap hardening):
//   - DeepSeek #4: desk/front trajectory pointers swapped to another desk,
//     front, engine, or stale version are accepted silently on cold OpenDurable;
//   - DeepSeek #4: mid-chain desk or front deltas replaced with {}, stripped
//     of "schema", or replaced with schema-less snapshots truncate history;
//   - DeepSeek #4: corrupted envelope metadata (DeskID, Role, BeatSlug,
//     StateVersion, Schema, Action, ComputerID) or payload IDs are accepted;
//   - DeepSeek #4: restored engine IncidentOrder or Editions disagreeing with
//     restored desks or front snapshot are accepted silently;
//   - DeepSeek #4: supported mixed v1/v2 delta chains and legacy full-snapshot
//     baselines must continue to cold-reload cleanly;
//   - DeepSeek #6: Fresh:true or new-scope bootstrap accepts an existing
//     editorial.db (same or other scope), stale -wal/-shm/-journal sidecars,
//     or URI special characters in ProjectionPath;
//   - DeepSeek #6: deleting only the front trajectory while beat trajectories
//     or engine v1 remain causes silent re-bootstrap instead of refusal;
//   - DeepSeek #7: bounded cold-reload read cost across increasing N batches
//     (anchor + tail, indexed intent inbox, bounded projection journal) must be
//     measured and verified explicitly without deleting history or silently capping.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/editorial"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func copyDirContents(t *testing.T, src, dst string) {
	t.Helper()
	if err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode())
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	}); err != nil {
		t.Fatalf("copyDirContents %s -> %s: %v", src, dst, err)
	}
}

func openTestStateSQL(t *testing.T, guestDir string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", choirstore.StateDBPath(guestDir))
	if err != nil {
		t.Fatalf("open test sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func tamperCommitmentRecordInDB(t *testing.T, guestDir, recordID string, mutate func(rec *types.CommitmentRecord)) {
	t.Helper()
	db := openTestStateSQL(t, guestDir)
	rows, err := db.Query(`SELECT h.obj_id, b.body FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id WHERE h.object_kind = 'choir.commitment_record' AND h.tombstone = 0`)
	if err != nil {
		t.Fatalf("query commitment records: %v", err)
	}
	var targetObjID int64
	var targetRec types.CommitmentRecord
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
			targetRec = rec
			found = true
			break
		}
	}
	rows.Close()
	if !found {
		t.Fatalf("commitment record %q not found in %s", recordID, guestDir)
	}
	mutate(&targetRec)
	updated, err := json.Marshal(targetRec)
	if err != nil {
		t.Fatalf("marshal mutated commitment record: %v", err)
	}
	sum := sha256.Sum256(updated)
	hashHex := hex.EncodeToString(sum[:])
	if _, err := db.Exec(`UPDATE og_bodies SET body = ? WHERE obj_id = ?`, updated, targetObjID); err != nil {
		t.Fatalf("update og_bodies: %v", err)
	}
	if _, err := db.Exec(`UPDATE og_objects SET content_hash = ? WHERE obj_id = ?`, hashHex, targetObjID); err != nil {
		t.Fatalf("update og_objects hash: %v", err)
	}
}

func deleteTrajectoryRowInDB(t *testing.T, guestDir, trajectoryID string) {
	t.Helper()
	db := openTestStateSQL(t, guestDir)
	rows, err := db.Query(`SELECT h.obj_id, b.body FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id WHERE h.object_kind = 'choir.trajectory' AND h.tombstone = 0`)
	if err != nil {
		t.Fatalf("query trajectories: %v", err)
	}
	var targetObjID int64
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
			found = true
			break
		}
	}
	rows.Close()
	if !found {
		t.Fatalf("trajectory %q not found in %s", trajectoryID, guestDir)
	}
	if _, err := db.Exec(`DELETE FROM og_bodies WHERE obj_id = ?`, targetObjID); err != nil {
		t.Fatalf("delete trajectory body: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM og_objects WHERE obj_id = ?`, targetObjID); err != nil {
		t.Fatalf("delete trajectory header: %v", err)
	}
}

func updateTrajectoryRefsInGuest(t *testing.T, guestDir, ownerID, computerID, tid string, patch map[string]string) {
	t.Helper()
	guest, err := choirstore.Open(guestDir)
	if err != nil {
		t.Fatalf("open guest for trajectory patch: %v", err)
	}
	defer guest.Close()
	ctx := durableCtx(context.Background())
	tx := guest.BeginGuestTx(ownerID, computerID)
	if _, err := tx.UpdateTrajectorySubjectRefs(ctx, ownerID, tid, patch, time.Now().UTC()); err != nil {
		t.Fatalf("update trajectory refs %s: %v", tid, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit trajectory refs %s: %v", tid, err)
	}
}

func buildBaselineDurableStore(t *testing.T, sc Scenario, batches int) (dir string, persistVer uint64, digest string) {
	t.Helper()
	dir = t.TempDir()
	eng := openDurableTest(t, sc, dir, true, nil)
	ctx := context.Background()
	for i := 0; i < batches; i++ {
		if err := eng.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("ProcessBatch %d (%s): %v", i, sc.Batches[i].ID, err)
		}
	}
	persistVer = eng.persistVer
	digest = eng.BuildReceipt().Digest
	if err := eng.Close(); err != nil {
		t.Fatalf("Close baseline: %v", err)
	}
	return dir, persistVer, digest
}

func TestDurableReloadRefusesSubstitutedAndCorruptedChains(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	// Process through b06-edition-1 so sports, geography, and front all have
	// multiple delta versions, incidents, and at least one published edition.
	baseDir, persistVer, baseDigest := buildBaselineDurableStore(t, sc, 6)
	if persistVer < 4 {
		t.Fatalf("expected persistVer >= 4, got %d", persistVer)
	}
	sportsID := worldmachine.NewsroomBeatEntityID("sports")
	geoID := worldmachine.NewsroomBeatEntityID("geography")
	frontID := worldmachine.NewsroomFrontEntityID
	sportsTID := deskTrajectoryID(sc.OwnerID, sc.ComputerID, sportsID)
	frontTID := deskTrajectoryID(sc.OwnerID, sc.ComputerID, frontID)

	// Control: clean clone reopens and matches digest.
	controlDir := t.TempDir()
	copyDirContents(t, baseDir, controlDir)
	ctrl := openDurableTest(t, sc, controlDir, false, nil)
	if got := ctrl.BuildReceipt().Digest; got != baseDigest {
		t.Fatalf("control reopen digest %s != %s", got, baseDigest)
	}
	if len(ctrl.publicationOrder) < 2 {
		t.Fatal("need two publications")
	}
	first, second := ctrl.publicationOrder[0], ctrl.publicationOrder[1]
	pub := ctrl.publications[first]
	desk := snapshotDesk(ctrl.desks[pub.BeatID])
	_ = ctrl.Close()
	alterLinks := func(change func(*durableEngineDelta)) func(*testing.T, string) {
		return func(t *testing.T, guestDir string) {
			tamperCommitmentRecordInDB(t, guestDir, engineRecordID(persistVer), func(rec *types.CommitmentRecord) {
				var d durableEngineDelta
				if err := json.Unmarshal(rec.Learning.DeskTrajectory.State, &d); err != nil {
					t.Fatal(err)
				}
				change(&d)
				raw, err := json.Marshal(d)
				if err != nil {
					t.Fatal(err)
				}
				rec.Learning.DeskTrajectory.State = raw
			})
		}
	}

	alterTarget := func(change func(*durableIncidentSnapshot)) func(*testing.T, string) {
		return func(t *testing.T, guestDir string) {
			tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(pub.BeatID, persistVer), func(rec *types.CommitmentRecord) {
				var d durableDeskDelta
				if err := json.Unmarshal(rec.Learning.DeskTrajectory.State, &d); err != nil {
					t.Fatal(err)
				}
				for _, inc := range desk.Incidents {
					if inc.ID != pub.IncidentID {
						continue
					}
					change(&inc)
					d.IncidentsUpsert = append(d.IncidentsUpsert, inc)
					raw, err := json.Marshal(d)
					if err != nil {
						t.Fatal(err)
					}
					rec.Learning.DeskTrajectory.State = raw
					return
				}
				t.Fatal("missing fixture incident")
			})
		}
	}
	alterPub := func(change func(*durablePublicationMeta)) func(*testing.T, string) {
		return alterLinks(func(d *durableEngineDelta) {
			m := pubMeta(pub)
			change(&m)
			if d.PublicationsUpsert == nil {
				d.PublicationsUpsert = map[string]durablePublicationMeta{}
			}
			d.PublicationsUpsert[first] = m
		})
	}

	cases := []struct {
		name   string
		mutate func(t *testing.T, guestDir string)
	}{
		{"wrong_revision_target", alterTarget(func(i *durableIncidentSnapshot) { i.PublicationID = second })},
		{"missing_revision_target", alterTarget(func(i *durableIncidentSnapshot) { i.PublicationID = "" })},
		{"wrong_opening_list", alterTarget(func(i *durableIncidentSnapshot) { i.PublicationIDs = []string{second} })},
		{"wrong_publication_beat", alterPub(func(m *durablePublicationMeta) { m.BeatID = "other" })},
		{"future_sibling", alterPub(func(m *durablePublicationMeta) { m.SiblingOf = second })},
		{"missing_publication", alterLinks(func(d *durableEngineDelta) { d.StoryByIncidentUpsert = map[string]string{pub.IncidentID: "missing"} })},
		{"swapped_document", alterLinks(func(d *durableEngineDelta) { d.StoriesByDocUpsert = map[string]string{pub.DocID: second} })},
		{"dropped_incident_index", alterLinks(func(d *durableEngineDelta) { d.StoryByIncidentDelete = []string{pub.IncidentID} })},
		{"duplicate_publication_order", alterLinks(func(d *durableEngineDelta) { d.PublicationOrderAppend = []string{first} })},
		{
			name: "desk_points_to_other_desk_baseline",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, sportsTID, map[string]string{
					"latest_snapshot_record": snapshotRecordID(geoID, 1),
				})
			},
		},
		{
			name: "desk_points_to_other_desk_snapshot",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, sportsTID, map[string]string{
					"latest_snapshot_record": snapshotRecordID(geoID, persistVer),
				})
			},
		},
		{
			name: "desk_points_to_front_snapshot",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, sportsTID, map[string]string{
					"latest_snapshot_record": snapshotRecordID(frontID, persistVer),
				})
			},
		},
		{
			name: "front_points_to_desk_snapshot",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, frontTID, map[string]string{
					"latest_snapshot_record": snapshotRecordID(sportsID, persistVer),
				})
			},
		},
		{
			name: "desk_points_to_older_version",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, sportsTID, map[string]string{
					"latest_snapshot_record": snapshotRecordID(sportsID, persistVer-1),
				})
			},
		},
		{
			name: "desk_state_version_mismatch",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, sportsTID, map[string]string{
					"state_version": strconv.FormatUint(persistVer-1, 10),
				})
			},
		},
		{
			name: "desk_engine_pointer_mismatch",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, sportsTID, map[string]string{
					"latest_engine_record": engineRecordID(persistVer - 1),
				})
			},
		},
		{
			name: "desk_processed_batches_mismatch",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, sportsTID, map[string]string{
					"processed_batches": "0",
				})
			},
		},
		{
			name: "desk_trajectory_role_mismatch",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, sportsTID, map[string]string{
					"role": deskmanifest.Front,
				})
			},
		},
		{
			name: "front_trajectory_role_mismatch",
			mutate: func(t *testing.T, guestDir string) {
				updateTrajectoryRefsInGuest(t, guestDir, sc.OwnerID, sc.ComputerID, frontTID, map[string]string{
					"role": deskmanifest.Beat,
				})
			},
		},
		{
			name: "desk_midchain_empty_json",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, 2), func(rec *types.CommitmentRecord) {
					rec.Learning.DeskTrajectory.State = []byte(`{}`)
				})
			},
		},
		{
			name: "desk_midchain_schemaless_snapshot_truncates_history",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, 2), func(rec *types.CommitmentRecord) {
					raw, _ := json.Marshal(durableDeskSnapshot{ID: sportsID, Slug: "sports", Label: "Sports"})
					rec.Learning.DeskTrajectory.State = raw
				})
			},
		},
		{
			name: "desk_midchain_stripped_schema_delta",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, 2), func(rec *types.CommitmentRecord) {
					var obj map[string]any
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &obj)
					delete(obj, "schema")
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(obj)
				})
			},
		},
		{
			name: "front_midchain_empty_json",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(frontID, 2), func(rec *types.CommitmentRecord) {
					rec.Learning.DeskTrajectory.State = []byte(`{}`)
				})
			},
		},
		{
			name: "front_midchain_schemaless_snapshot_truncates_history",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(frontID, 2), func(rec *types.CommitmentRecord) {
					raw, _ := json.Marshal(durableFrontSnapshot{DeskID: frontID})
					rec.Learning.DeskTrajectory.State = raw
				})
			},
		},
		{
			name: "front_midchain_stripped_schema_delta",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(frontID, 2), func(rec *types.CommitmentRecord) {
					var obj map[string]any
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &obj)
					delete(obj, "schema")
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(obj)
				})
			},
		},
		{
			name: "desk_baseline_empty_json",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, 1), func(rec *types.CommitmentRecord) {
					rec.Learning.DeskTrajectory.State = []byte(`{}`)
				})
			},
		},
		{
			name: "desk_baseline_wrong_id",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, 1), func(rec *types.CommitmentRecord) {
					var s durableDeskSnapshot
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &s)
					s.ID = geoID
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(s)
				})
			},
		},
		{
			name: "desk_baseline_swapped_front_payload",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, 1), func(rec *types.CommitmentRecord) {
					raw, _ := json.Marshal(durableFrontSnapshot{DeskID: frontID})
					rec.Learning.DeskTrajectory.State = raw
				})
			},
		},
		{
			name: "front_baseline_empty_json",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(frontID, 1), func(rec *types.CommitmentRecord) {
					rec.Learning.DeskTrajectory.State = []byte(`{}`)
				})
			},
		},
		{
			name: "front_baseline_wrong_desk_id",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(frontID, 1), func(rec *types.CommitmentRecord) {
					var s durableFrontSnapshot
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &s)
					s.DeskID = sportsID
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(s)
				})
			},
		},
		{
			name: "desk_envelope_wrong_desk_id",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, persistVer), func(rec *types.CommitmentRecord) {
					rec.Learning.DeskTrajectory.DeskID = geoID
				})
			},
		},
		{
			name: "desk_envelope_wrong_role",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, persistVer), func(rec *types.CommitmentRecord) {
					rec.Learning.DeskTrajectory.Role = deskmanifest.Front
				})
			},
		},
		{
			name: "desk_envelope_wrong_state_version",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, 2), func(rec *types.CommitmentRecord) {
					rec.Learning.DeskTrajectory.StateVersion = 99
				})
			},
		},
		{
			name: "desk_envelope_wrong_action",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, persistVer), func(rec *types.CommitmentRecord) {
					rec.Learning.Action = "newsroom_engine_checkpoint"
				})
			},
		},
		{
			name: "front_envelope_wrong_desk_id",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(frontID, persistVer), func(rec *types.CommitmentRecord) {
					rec.Learning.DeskTrajectory.DeskID = sportsID
				})
			},
		},
		{
			name: "front_envelope_wrong_role",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(frontID, persistVer), func(rec *types.CommitmentRecord) {
					rec.Learning.DeskTrajectory.Role = deskmanifest.Beat
				})
			},
		},
		{
			name: "engine_envelope_wrong_role",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, engineRecordID(persistVer), func(rec *types.CommitmentRecord) {
					rec.Learning.DeskTrajectory.Role = deskmanifest.Beat
				})
			},
		},
		{
			name: "engine_delta_state_version_mismatch",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, engineRecordID(2), func(rec *types.CommitmentRecord) {
					rec.Learning.DeskTrajectory.StateVersion = 99
				})
			},
		},
		{
			name: "desk_delta_wrong_payload_id",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, persistVer), func(rec *types.CommitmentRecord) {
					var d durableDeskDelta
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &d)
					d.ID = geoID
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(d)
				})
			},
		},
		{
			name: "front_delta_wrong_payload_desk_id",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(frontID, persistVer), func(rec *types.CommitmentRecord) {
					var d durableFrontDelta
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &d)
					d.DeskID = sportsID
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(d)
				})
			},
		},
		{
			name: "front_delta_unknown_schema",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(frontID, persistVer), func(rec *types.CommitmentRecord) {
					var d durableFrontDelta
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &d)
					d.Schema = "choir.newsroom-durable-front-delta.v99"
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(d)
				})
			},
		},
		{
			name: "desk_baseline_unknown_field",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, 1), func(rec *types.CommitmentRecord) {
					var obj map[string]any
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &obj)
					obj["rogue_field"] = true
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(obj)
				})
			},
		},
		{
			name: "front_baseline_explicit_empty_schema",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(frontID, 1), func(rec *types.CommitmentRecord) {
					var obj map[string]any
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &obj)
					obj["schema"] = ""
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(obj)
				})
			},
		},
		{
			name: "engine_delta_skips_version",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, engineRecordID(3), func(rec *types.CommitmentRecord) {
					var d durableEngineDelta
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &d)
					d.BaseVersion = 1
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(d)
				})
			},
		},
		{
			name: "engine_delta_v1_carries_v2_research_append",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, engineRecordID(2), func(rec *types.CommitmentRecord) {
					var d durableEngineDelta
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &d)
					d.Schema = legacyEngineDeltaSchema
					d.ResearchAppend = map[string]researchSuffix{"q": {Base: "deadbeef"}}
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(d)
				})
			},
		},
		{
			name: "desk_delta_v1_carries_v2_incident_changes",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, 2), func(rec *types.CommitmentRecord) {
					var d durableDeskDelta
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &d)
					d.Schema = legacyDeskDeltaSchema
					d.IncidentChanges = []incidentChange{{Base: "deadbeef", Current: durableIncidentSnapshot{ID: "inc-x", BeatID: sportsID, BeatSlug: "sports"}}}
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(d)
				})
			},
		},
		{
			name: "desk_delta_foreign_incident_beat_id",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, persistVer), func(rec *types.CommitmentRecord) {
					var d durableDeskDelta
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &d)
					d.IncidentsUpsert = append(d.IncidentsUpsert, durableIncidentSnapshot{ID: "inc-foreign", BeatID: geoID, BeatSlug: "geography"})
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(d)
				})
			},
		},
		{
			name: "lineage_front_editions_mismatch",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(frontID, persistVer), func(rec *types.CommitmentRecord) {
					var d durableFrontDelta
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &d)
					d.Editions = &durableSliceDelta[string]{Replace: nil, ReplaceSet: true}
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(d)
				})
			},
		},
		{
			name: "lineage_missing_incident_from_desk",
			mutate: func(t *testing.T, guestDir string) {
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, persistVer), func(rec *types.CommitmentRecord) {
					var d durableDeskDelta
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &d)
					d.IncidentOrder = &durableSliceDelta[string]{Replace: nil, ReplaceSet: true}
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(d)
				})
				// Also clear the incident from v2 where the first sports incident was added.
				tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, 2), func(rec *types.CommitmentRecord) {
					var d durableDeskDelta
					_ = json.Unmarshal(rec.Learning.DeskTrajectory.State, &d)
					d.IncidentsUpsert = nil
					d.IncidentChanges = nil
					d.IncidentOrder = nil
					rec.Learning.DeskTrajectory.State, _ = json.Marshal(d)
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
			eng, err := OpenDurable(ctx, sc, DurableOptions{
				GuestStorePath: guestDir,
				ProjectionPath: filepath.Join(workDir, "editorial.db"),
			})
			if eng != nil {
				_ = eng.Close()
			}
			if err == nil {
				t.Fatalf("case %s: cold OpenDurable accepted corrupted/substituted state", tc.name)
			}
		})
	}
}

func TestDurableReloadPreservesSupportedMixedAndLegacyChains(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)

	t.Run("mixed_v1_v2_delta_chain_cold_reopen", func(t *testing.T) {
		dir, persistVer, baseDigest := buildBaselineDurableStore(t, sc, 6)
		if persistVer < 4 {
			t.Fatalf("expected persistVer >= 4, got %d", persistVer)
		}
		guestDir := filepath.Join(dir, "guest")
		sportsID := worldmachine.NewsroomBeatEntityID("sports")
		// Downgrade v2 (which has no research_append / incident_changes) to
		// legacy v1 delta schemas while keeping v3..persistVer on v2 schemas.
		tamperCommitmentRecordInDB(t, guestDir, engineRecordID(2), func(rec *types.CommitmentRecord) {
			var d durableEngineDelta
			if err := json.Unmarshal(rec.Learning.DeskTrajectory.State, &d); err != nil {
				t.Fatal(err)
			}
			if len(d.ResearchAppend) > 0 {
				t.Fatalf("expected v2 engine delta to have no research_append")
			}
			d.Schema = legacyEngineDeltaSchema
			rec.Learning.DeskTrajectory.State, _ = json.Marshal(d)
		})
		tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(sportsID, 2), func(rec *types.CommitmentRecord) {
			var d durableDeskDelta
			if err := json.Unmarshal(rec.Learning.DeskTrajectory.State, &d); err != nil {
				t.Fatal(err)
			}
			if len(d.IncidentChanges) > 0 {
				t.Fatalf("expected v2 sports delta to have no incident_changes")
			}
			d.Schema = legacyDeskDeltaSchema
			rec.Learning.DeskTrajectory.State, _ = json.Marshal(d)
		})
		reopened := openDurableTest(t, sc, dir, false, nil)
		defer reopened.Close()
		if got := reopened.BuildReceipt().Digest; got != baseDigest {
			t.Fatalf("mixed v1/v2 cold reopen digest %s != %s", got, baseDigest)
		}
	})

	t.Run("legacy_full_snapshot_anchor_at_version_gt_1_and_delta_suffix", func(t *testing.T) {
		// Simulate a store that wrote legacy full snapshots up to v2, then
		// upgraded to delta checkpoints on v3+.
		dir := t.TempDir()
		eng := openDurableTest(t, sc, dir, true, nil)
		if err := eng.ProcessBatch(ctx, 0); err != nil {
			t.Fatalf("batch 0: %v", err)
		}
		// Capture full snapshots at v2 (after batch 0).
		v2 := eng.persistVer
		if v2 != 2 {
			t.Fatalf("expected persistVer=2 after batch 0, got %d", v2)
		}
		fullEngineV2 := eng.captureEngineSnapshot(v2)
		fullFrontV2 := snapshotFront(eng.front)
		fullDesksV2 := map[string]*durableDeskSnapshot{}
		for _, deskID := range eng.deskOrder {
			fullDesksV2[deskID] = snapshotDesk(eng.desks[deskID])
		}
		// Process batch 1 so v3 is a real delta on top of v2.
		if err := eng.ProcessBatch(ctx, 1); err != nil {
			t.Fatalf("batch 1: %v", err)
		}
		wantDigest := eng.BuildReceipt().Digest
		if err := eng.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}

		guestDir := filepath.Join(dir, "guest")
		// Replace v2 engine, front, and desk delta records with full legacy
		// snapshots at v2 (the exact format written by 3d0e810518).
		tamperCommitmentRecordInDB(t, guestDir, engineRecordID(v2), func(rec *types.CommitmentRecord) {
			raw, err := json.Marshal(fullEngineV2)
			if err != nil {
				t.Fatal(err)
			}
			rec.Learning.DeskTrajectory.State = raw
		})
		tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(worldmachine.NewsroomFrontEntityID, v2), func(rec *types.CommitmentRecord) {
			raw, err := json.Marshal(fullFrontV2)
			if err != nil {
				t.Fatal(err)
			}
			rec.Learning.DeskTrajectory.State = raw
		})
		for deskID, ds := range fullDesksV2 {
			tamperCommitmentRecordInDB(t, guestDir, snapshotRecordID(deskID, v2), func(rec *types.CommitmentRecord) {
				raw, err := json.Marshal(ds)
				if err != nil {
					t.Fatal(err)
				}
				rec.Learning.DeskTrajectory.State = raw
			})
		}

		reopened := openDurableTest(t, sc, dir, false, nil)
		defer reopened.Close()
		if got := reopened.BuildReceipt().Digest; got != wantDigest {
			t.Fatalf("legacy full-v2 + delta-v3 reopen digest %s != %s", got, wantDigest)
		}
	})
}

func TestDurableFreshBootstrapRequiresCleanProjectionAndNoSidecars(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)

	// Build a populated projection for sc (with nonzero cursor and events).
	origDir := t.TempDir()
	orig := openDurableTest(t, sc, origDir, true, nil)
	for i := 0; i < 3; i++ {
		if err := orig.ProcessBatch(ctx, i); err != nil {
			t.Fatalf("orig batch %d: %v", i, err)
		}
	}
	origCursor := orig.projCursor
	if origCursor.HeadSequence == 0 {
		t.Fatalf("expected nonzero orig projection cursor")
	}
	if err := orig.Close(); err != nil {
		t.Fatalf("close orig: %v", err)
	}
	origProj := filepath.Join(origDir, "editorial.db")

	t.Run("fresh_true_same_scope_existing_projection_refused", func(t *testing.T) {
		freshGuest := filepath.Join(t.TempDir(), "guest")
		eng, err := OpenDurable(ctx, sc, DurableOptions{
			GuestStorePath: freshGuest,
			ProjectionPath: origProj,
			Fresh:          true,
		})
		if eng != nil {
			_ = eng.Close()
		}
		if err == nil {
			t.Fatalf("Fresh:true accepted existing same-scope editorial.db")
		}
		// Must not have created a stray guest store before refusing.
		if _, statErr := os.Stat(choirstore.StateDBPath(freshGuest)); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("failed Fresh:true left behind guest state.db: statErr=%v", statErr)
		}
	})

	t.Run("fresh_true_other_scope_existing_projection_refused", func(t *testing.T) {
		scB := sc
		scB.OwnerID = "owner-other"
		scB.ComputerID = "computer-other"
		freshGuest := filepath.Join(t.TempDir(), "guest")
		eng, err := OpenDurable(ctx, scB, DurableOptions{
			GuestStorePath: freshGuest,
			ProjectionPath: origProj,
			Fresh:          true,
		})
		if eng != nil {
			_ = eng.Close()
		}
		if err == nil {
			t.Fatalf("Fresh:true accepted existing other-scope editorial.db")
		}
	})

	t.Run("fresh_false_new_guest_existing_projection_refused", func(t *testing.T) {
		freshGuest := filepath.Join(t.TempDir(), "guest")
		eng, err := OpenDurable(ctx, sc, DurableOptions{
			GuestStorePath: freshGuest,
			ProjectionPath: origProj,
			Fresh:          false,
		})
		if eng != nil {
			_ = eng.Close()
		}
		if err == nil {
			t.Fatalf("new-guest bootstrap with Fresh:false accepted existing same-scope editorial.db")
		}
	})

	t.Run("fresh_false_new_scope_on_shared_guest_existing_projection_refused", func(t *testing.T) {
		scB := sc
		scB.OwnerID = "owner-other"
		scB.ComputerID = "computer-other"
		scB.Epoch = "epoch-other"
		eng, err := OpenDurable(ctx, scB, DurableOptions{
			GuestStorePath: filepath.Join(origDir, "guest"),
			ProjectionPath: origProj,
			Fresh:          false,
		})
		if eng != nil {
			_ = eng.Close()
		}
		if err == nil {
			t.Fatalf("new-scope bootstrap on shared guest accepted existing editorial.db")
		}
	})

	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		t.Run("fresh_bootstrap_refuses_stale_sidecar_"+strings.TrimPrefix(suffix, "-"), func(t *testing.T) {
			workDir := t.TempDir()
			projPath := filepath.Join(workDir, "editorial.db")
			if err := os.WriteFile(projPath+suffix, []byte("stale sidecar"), 0o600); err != nil {
				t.Fatal(err)
			}
			eng, err := OpenDurable(ctx, sc, DurableOptions{
				GuestStorePath: filepath.Join(workDir, "guest"),
				ProjectionPath: projPath,
				Fresh:          true,
			})
			if eng != nil {
				_ = eng.Close()
			}
			if err == nil {
				t.Fatalf("Fresh:true accepted stale projection %s sidecar", suffix)
			}
		})
	}

	t.Run("fresh_bootstrap_refuses_uri_special_chars", func(t *testing.T) {
		workDir := t.TempDir()
		eng, err := OpenDurable(ctx, sc, DurableOptions{
			GuestStorePath: filepath.Join(workDir, "guest"),
			ProjectionPath: filepath.Join(workDir, "editorial?mode=ro.db"),
			Fresh:          true,
		})
		if eng != nil {
			_ = eng.Close()
		}
		if err == nil {
			t.Fatalf("Fresh:true accepted projection path with URI metacharacter")
		}
	})

	t.Run("fresh_bootstrap_refuses_symlink_projection", func(t *testing.T) {
		workDir := t.TempDir()
		linkPath := filepath.Join(workDir, "editorial.db")
		if err := os.Symlink(filepath.Join(workDir, "nonexistent-target.db"), linkPath); err != nil {
			t.Fatal(err)
		}
		eng, err := OpenDurable(ctx, sc, DurableOptions{
			GuestStorePath: filepath.Join(workDir, "guest"),
			ProjectionPath: linkPath,
			Fresh:          true,
		})
		if eng != nil {
			_ = eng.Close()
		}
		if err == nil {
			t.Fatalf("Fresh:true accepted symlink projection path")
		}
	})

	t.Run("reopen_rebuilds_deleted_projection_from_guest_journal", func(t *testing.T) {
		workDir := t.TempDir()
		copyDirContents(t, origDir, workDir)
		projPath := filepath.Join(workDir, "editorial.db")
		for _, p := range []string{projPath, projPath + "-wal", projPath + "-shm", projPath + "-journal"} {
			_ = os.Remove(p)
		}
		reopened, err := OpenDurable(ctx, sc, DurableOptions{
			GuestStorePath: filepath.Join(workDir, "guest"),
			ProjectionPath: projPath,
			Fresh:          false,
		})
		if err != nil {
			t.Fatalf("reopen with deleted projection failed: %v", err)
		}
		defer reopened.Close()
		if reopened.projCursor.HeadSequence != origCursor.HeadSequence || reopened.projCursor.Digest != origCursor.Digest {
			t.Fatalf("rebuilt projection cursor %+v != orig %+v", reopened.projCursor, origCursor)
		}
	})

	t.Run("incomplete_guest_missing_front_trajectory_refused", func(t *testing.T) {
		workDir := t.TempDir()
		copyDirContents(t, origDir, workDir)
		guestDir := filepath.Join(workDir, "guest")
		frontTID := deskTrajectoryID(sc.OwnerID, sc.ComputerID, worldmachine.NewsroomFrontEntityID)
		deleteTrajectoryRowInDB(t, guestDir, frontTID)
		eng, err := OpenDurable(ctx, sc, DurableOptions{
			GuestStorePath: guestDir,
			ProjectionPath: filepath.Join(workDir, "brand-new-editorial.db"),
			Fresh:          false,
		})
		if eng != nil {
			_ = eng.Close()
		}
		if err == nil {
			t.Fatalf("OpenDurable silently re-bootstrapped when front trajectory was deleted from populated guest store")
		}
	})

	t.Run("reopen_existing_scope_against_other_scope_projection_returns_scope_mismatch", func(t *testing.T) {
		workDir := t.TempDir()
		copyDirContents(t, origDir, workDir)
		guestDir := filepath.Join(workDir, "guest")
		// Bootstrap scB cleanly on the shared guest store with its own projection.
		scB := sc
		scB.OwnerID = "owner-other"
		scB.ComputerID = "computer-other"
		scB.Epoch = "epoch-other"
		engB, err := OpenDurable(ctx, scB, DurableOptions{
			GuestStorePath: guestDir,
			ProjectionPath: filepath.Join(workDir, "editorial-b.db"),
		})
		if err != nil {
			t.Fatalf("bootstrap scB: %v", err)
		}
		_ = engB.Close()
		// Now reopen existing scB pointing at scA's projection -> ErrScopeMismatch.
		engBad, err := OpenDurable(ctx, scB, DurableOptions{
			GuestStorePath: guestDir,
			ProjectionPath: filepath.Join(workDir, "editorial.db"),
		})
		if engBad != nil {
			_ = engBad.Close()
		}
		if !errors.Is(err, editorial.ErrScopeMismatch) {
			t.Fatalf("reopen scB on scA projection err = %v, want editorial.ErrScopeMismatch", err)
		}
	})
}

func TestDurableLinearColdReloadCostMeasurement(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	// Measure both anchor-aligned (8, 16, 32, 64) and worst-case max-tail (15, 31, 63)
	// histories at a fixed active working set.
	counts := []int{8, 15, 16, 31, 32, 63, 64}
	desks := len(sc.Beats)
	maxSnapshots := int(durableAnchorInterval) * (desks + 2)
	var samples []durableReloadMetrics
	for _, n := range counts {
		dir := t.TempDir()
		eng := openDurableTest(t, sc, dir, true, nil)
		// Run batches 0..2 so real publications/projection events exist in the
		// engine delta journal, then fill to n committed batches with ticks.
		for i := 0; i < 3; i++ {
			if err := eng.ProcessBatch(ctx, i); err != nil {
				t.Fatalf("batch %d: %v", i, err)
			}
		}
		at := eng.lastBatchAt.Add(time.Second)
		for i := 3; i < n; i++ {
			cb := CaptureBatch{
				ID:   fmt.Sprintf("linear-measure-%02d-%03d", n, i),
				At:   at.Add(time.Duration(i) * time.Second),
				Tick: true,
			}
			if err := eng.Adapter().Submit(ctx, cb); err != nil {
				t.Fatalf("submit tick %d: %v", i, err)
			}
		}
		ver := eng.persistVer
		wantJournalLen := len(eng.ProjectionEvents())
		if err := eng.Close(); err != nil {
			t.Fatalf("close n=%d: %v", n, err)
		}

		opts := DurableOptions{
			GuestStorePath: filepath.Join(dir, "guest"),
			ProjectionPath: filepath.Join(dir, "editorial.db"),
		}
		m, err := measureDurableColdReload(ctx, sc, opts)
		if err != nil {
			t.Fatalf("measureDurableColdReload n=%d: %v", n, err)
		}
		// Verify full cold OpenDurable succeeds, does not retain full projEvents in RAM,
		// and lazy ProjectionEvents() still returns the complete projection log.
		reopened, err := OpenDurable(ctx, sc, opts)
		if err != nil {
			t.Fatalf("reopen n=%d: %v", n, err)
		}
		if len(reopened.projEvents) != 0 {
			_ = reopened.Close()
			t.Fatalf("n=%d cold reopen loaded %d historical projEvents into RAM, want 0", n, len(reopened.projEvents))
		}
		if got := len(reopened.ProjectionEvents()); got != wantJournalLen || got == 0 {
			_ = reopened.Close()
			t.Fatalf("n=%d ProjectionEvents()=%d want %d (>0)", n, got, wantJournalLen)
		}
		_ = reopened.Close()

		if m.PersistVersion != ver || int(m.PersistVersion) != n+1 {
			t.Fatalf("n=%d persistVer=%d want %d", n, m.PersistVersion, n+1)
		}
		if !m.Anchored {
			t.Fatalf("n=%d expected anchored reload at ver=%d", n, ver)
		}
		wantAnchor := uint64(1) + ((ver-1)/durableAnchorInterval)*durableAnchorInterval
		wantPerLineage := int(ver-wantAnchor) + 1
		if m.BaseVersion != wantAnchor {
			t.Fatalf("n=%d baseVer=%d want anchor %d", n, m.BaseVersion, wantAnchor)
		}
		if m.EngineRecordsRead != wantPerLineage || m.FrontRecordsRead != wantPerLineage || m.DeskRecordsRead != wantPerLineage*desks {
			t.Fatalf("n=%d unexpected anchored read counts (want %d per lineage): %+v", n, wantPerLineage, m)
		}
		if m.TotalSnapshotRecords > maxSnapshots {
			t.Fatalf("n=%d total snapshot reads=%d exceeds bounded budget %d", n, m.TotalSnapshotRecords, maxSnapshots)
		}
		if m.BatchIntentsListed != 0 || m.IntentInboxHead != int64(n) || m.IntentInboxCursor != int64(n) {
			t.Fatalf("n=%d unexpected intent metrics: listed=%d head=%d cursor=%d", n, m.BatchIntentsListed, m.IntentInboxHead, m.IntentInboxCursor)
		}
		if m.ProjectionEventsRead > 1 {
			t.Fatalf("n=%d caught-up reopen read %d editorial_events rows, want <= 1", n, m.ProjectionEventsRead)
		}
		samples = append(samples, m)
		t.Logf("DeepSeek#7 bounded cold reload n=%d ver=%d anchor=%d engine_reads=%d front_reads=%d desk_reads=%d total_snapshot_reads=%d (desks=%d) intents_listed=%d (inbox_head=%d) proj_rows_read=%d engine_anchor_bytes=%d total_snapshot_bytes=%d elapsed=%s",
			n, m.PersistVersion, m.BaseVersion, m.EngineRecordsRead, m.FrontRecordsRead, m.DeskRecordsRead, m.TotalSnapshotRecords, m.DeskCount, m.BatchIntentsListed, m.IntentInboxHead, m.ProjectionEventsRead, m.EngineAnchorBytes, m.TotalSnapshotBytes, m.Elapsed)
	}
	// Confirm bounded O(1) snapshot record reads even as N scales 8x (8 -> 64)
	// and max-tail scales from 15 -> 63 (both read exact same maxSnapshots=32).
	if samples[len(samples)-1].TotalSnapshotRecords != desks+2 {
		t.Fatalf("n=64 anchor-aligned snapshot reads=%d want %d", samples[len(samples)-1].TotalSnapshotRecords, desks+2)
	}
	if samples[1].TotalSnapshotRecords != maxSnapshots || samples[5].TotalSnapshotRecords != maxSnapshots {
		t.Fatalf("max-tail snapshot reads n=15 (%d) and n=63 (%d) want constant %d", samples[1].TotalSnapshotRecords, samples[5].TotalSnapshotRecords, maxSnapshots)
	}
}
