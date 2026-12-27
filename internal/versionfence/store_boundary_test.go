package versionfence_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/yusefmosiah/go-choir/internal/isolatedmigration"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/storeschema"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/versionfence"
)

// Failure list, written before the implementation:
//   - a version fence accepts a real store/restore boundary with a future
//     schema marker, unknown content-sharing marker, future floor or receipt;
//   - a real restore manifest omits or mismatches snapshot identity, computer,
//     head or sequence, or reads an ambiguous/missing projection head as valid;
//   - the fence cannot read the real production-schema store/workspace, so
//     only synthetic structs are proven;
//   - an isolated restore/reopen loses shared-body byte parity or cannot roll
//     back to exact original bytes with the fence still passing.

const boundaryOwner = "owner-boundary"

func boundaryHash(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func makeBoundaryStore(t *testing.T, dir string) (sealedPath, workspace string, revisionBodies map[string][]byte) {
	t.Helper()
	_ = objectgraph.SetModeForTest(objectgraph.WriterGateObserve)
	storePath := filepath.Join(dir, "state.db")
	s, err := store.OpenFresh(storePath)
	if err != nil {
		t.Fatalf("open fresh boundary store: %v", err)
	}
	ctx := context.Background()
	doc := types.Document{DocID: "boundary-doc", OwnerID: boundaryOwner, Title: "Boundary"}
	if err := s.CreateDocument(ctx, doc); err != nil {
		t.Fatalf("create boundary doc: %v", err)
	}
	paras := []string{
		strings.Repeat("Boundary shared paragraph one. ", 35),
		strings.Repeat("Boundary shared paragraph two. ", 35),
	}
	revisionBodies = map[string][]byte{}
	prev := ""
	for i, revID := range []string{"boundary-rev-0", "boundary-rev-1"} {
		texts := append(append([]string{}, paras...), fmt.Sprintf("Boundary unique tail %d.", i))
		nodes := make([]any, 0, len(texts))
		for j, text := range texts {
			nodes = append(nodes, map[string]any{
				"type":    "paragraph",
				"attrs":   map[string]any{"id": fmt.Sprintf("p-%d", j)},
				"content": []any{map[string]any{"type": "text", "text": text}},
			})
		}
		bodyDoc, _ := json.Marshal(map[string]any{
			"schema": "choir.texture_doc.v1",
			"doc": map[string]any{
				"type":    "doc",
				"attrs":   map[string]any{"id": "boundary-doc-root"},
				"content": nodes,
			},
		})
		rev := types.Revision{
			RevisionID: revID, DocID: "boundary-doc", OwnerID: boundaryOwner,
			AuthorKind: types.AuthorUser, AuthorLabel: "boundary-user",
			ParentRevisionID: prev, BodyDoc: bodyDoc,
		}
		if err := s.CreateRevision(ctx, rev); err != nil {
			t.Fatalf("create %s: %v", revID, err)
		}
		prev = revID
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Capture the exact canonical stored bodies before sealing.
	sealedPath = storePath
	db, err := sql.Open("sqlite", sealedPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	rows, err := db.Query(`SELECT CAST(json_extract(h.metadata, '$.revision_id') AS TEXT), b.body
		FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id
		WHERE h.object_kind = 'choir.texture_revision' ORDER BY h.canonical_id`)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	for rows.Next() {
		var revID string
		var body []byte
		if err := rows.Scan(&revID, &body); err != nil {
			rows.Close()
			db.Close()
			t.Fatal(err)
		}
		revisionBodies[revID] = append([]byte(nil), body...)
	}
	rows.Close()
	if len(revisionBodies) != 2 {
		db.Close()
		t.Fatalf("captured %d revision bodies, want 2", len(revisionBodies))
	}
	if _, err := db.Exec(`DELETE FROM computer_event_projection_heads`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	head := strings.Repeat("a", 64)
	now := "2026-12-27T12:00:00Z"
	if _, err := db.Exec(`INSERT INTO computer_event_projection_heads
		(computer_id, sequence, canonical_event_head, desired_event_head, effective_event_head, pending_transition_ref,
		 desired_state_commitment, effective_state_commitment, reducer_version, credential_revocation_epoch, updated_at)
		VALUES (?,?,?,?,?,NULL,?,?,?,?,?)`,
		"computer-boundary", 11, head, head, head, head, head, 7, 129, now); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		_ = os.Remove(sealedPath + suffix)
	}
	workspace = versionfence.WorkspaceForStatePath(sealedPath)
	return sealedPath, workspace, revisionBodies
}

func copyBoundaryState(t *testing.T, src, targetDir string) string {
	t.Helper()
	if err := os.MkdirAll(targetDir, 0o750); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(targetDir, "state.db")
	if err := os.WriteFile(dst, raw, 0o640); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		_ = os.Remove(dst + suffix)
	}
	return dst
}

func mutateBoundarySQL(t *testing.T, path string, queries ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			db.Close()
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		_ = os.Remove(path + suffix)
	}
}

func rawSharedRevisionCount(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id
		WHERE h.object_kind = 'choir.texture_revision'
		  AND instr(CAST(b.body AS TEXT), 'choir.content-manifest-reference.v1') > 0`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func assertBoundaryParity(t *testing.T, s *store.Store, want map[string][]byte) {
	t.Helper()
	ctx := context.Background()
	for revID, body := range want {
		got, err := s.ReconstructTextureRevisionBody(ctx, boundaryOwner, "", revID)
		if err != nil {
			t.Fatalf("reconstruct %s: %v", revID, err)
		}
		if !bytes.Equal(got, body) {
			t.Fatalf("revision %s bytes differ after restore/reopen", revID)
		}
		rev, err := s.GetRevision(ctx, revID, boundaryOwner)
		if err != nil {
			t.Fatalf("get revision %s: %v", revID, err)
		}
		if rev.RevisionID != revID {
			t.Fatalf("revision %s identity changed: %+v", revID, rev)
		}
	}
}

func TestVersionFenceAtRealIsolatedRestoreAndReopenBoundaries(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	sealedPath, origWorkspace, revisionBodies := makeBoundaryStore(t, dir)
	sealedSHA := boundaryHash(t, sealedPath)
	reg, err := versionfence.ProductionStoreRegistry()
	if err != nil {
		t.Fatal(err)
	}

	// Real sealed store boundary: markers, receipt, floor and exact head.
	if err := versionfence.CheckStorePath(ctx, sealedPath, origWorkspace, reg); err != nil {
		t.Fatalf("original store fence refused: %v", err)
	}
	origRef, err := versionfence.SnapshotRefFromStore(ctx, sealedPath, "snap-boundary-original")
	if err != nil {
		t.Fatalf("original snapshot ref: %v", err)
	}
	if origRef.ComputerID != "computer-boundary" || origRef.Sequence != 11 || origRef.CanonicalHead != strings.Repeat("a", 64) {
		t.Fatalf("snapshot ref = %+v", origRef)
	}
	if err := versionfence.CheckRestorePath(ctx, sealedPath, origWorkspace, "snap-boundary-original", origRef, reg); err != nil {
		t.Fatalf("original restore fence refused: %v", err)
	}

	// Restore identity/head mismatches refuse before replay.
	for _, tc := range []struct {
		name string
		mut  func(*versionfence.SnapshotRef)
		want error
	}{
		{"snapshot id", func(r *versionfence.SnapshotRef) { r.SnapshotID = "other-snapshot" }, versionfence.ErrRestoreIdentity},
		{"computer", func(r *versionfence.SnapshotRef) { r.ComputerID = "computer-other" }, versionfence.ErrRestoreIdentity},
		{"head", func(r *versionfence.SnapshotRef) { r.CanonicalHead = strings.Repeat("b", 64) }, versionfence.ErrRestoreHead},
		{"sequence", func(r *versionfence.SnapshotRef) { r.Sequence = 10 }, versionfence.ErrRestoreHead},
	} {
		bad := origRef
		tc.mut(&bad)
		if err := versionfence.CheckRestorePath(ctx, sealedPath, origWorkspace, "snap-boundary-original", bad, reg); !errors.Is(err, tc.want) {
			t.Fatalf("%s mismatch = %v, want %v", tc.name, err, tc.want)
		}
	}

	// Missing and ambiguous projection heads are refused, never treated as a
	// compatible exact head.
	missingHead := copyBoundaryState(t, sealedPath, filepath.Join(dir, "missing-head"))
	mutateBoundarySQL(t, missingHead, `DELETE FROM computer_event_projection_heads`)
	if _, err := versionfence.SnapshotRefFromStore(ctx, missingHead, "snap-missing"); !errors.Is(err, versionfence.ErrRestoreIdentity) {
		t.Fatalf("missing head = %v", err)
	}
	ambiguousHead := copyBoundaryState(t, sealedPath, filepath.Join(dir, "ambiguous-head"))
	mutateBoundarySQL(t, ambiguousHead, `INSERT INTO computer_event_projection_heads
		(computer_id, sequence, canonical_event_head, desired_event_head, effective_event_head, pending_transition_ref,
		 desired_state_commitment, effective_state_commitment, reducer_version, credential_revocation_epoch, updated_at)
		VALUES ('computer-second', 12, 'head2', 'head2', 'head2', NULL, 'd', 'e', 7, 129, '2026-12-27T12:00:00Z')`)
	if _, err := versionfence.SnapshotRefFromStore(ctx, ambiguousHead, "snap-ambiguous"); !errors.Is(err, versionfence.ErrRestoreIdentity) {
		t.Fatalf("ambiguous head = %v", err)
	}

	// Isolated migration on a disposable sealed copy: enable sharing on the
	// working copy, reopen it, prove byte parity and fence both boundaries.
	ws, err := isolatedmigration.Prepare(sealedPath, filepath.Join(dir, "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	origFP, err := isolatedmigration.Fingerprint(ctx, ws.OriginalPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := versionfence.CheckStorePath(ctx, ws.WorkingPath, versionfence.WorkspaceForStatePath(ws.WorkingPath), reg); err != nil {
		t.Fatalf("working copy fence before migration refused: %v", err)
	}
	receipt, err := isolatedmigration.Apply(ctx, ws, "enable-content-sharing", func(ctx context.Context, workingPath string) error {
		work, err := store.Open(workingPath)
		if err != nil {
			return err
		}
		if _, err := work.EnableTextureContentSharing(ctx); err != nil {
			_ = work.Close()
			return err
		}
		assertBoundaryParity(t, work, revisionBodies)
		if err := work.Close(); err != nil {
			return err
		}
		workingWorkspace := versionfence.WorkspaceForStatePath(workingPath)
		if err := versionfence.CheckStorePath(ctx, workingPath, workingWorkspace, reg); err != nil {
			return fmt.Errorf("working store fence after migration: %w", err)
		}
		if err := versionfence.CheckRestorePath(ctx, workingPath, workingWorkspace, "snap-boundary-original", origRef, reg); err != nil {
			return fmt.Errorf("working restore fence after migration: %w", err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("isolated migration apply: %v", err)
	}
	if receipt.Status != "applied" || receipt.AfterFingerprint == receipt.BeforeFingerprint {
		t.Fatalf("migration receipt = %+v", receipt)
	}
	if got := boundaryHash(t, sealedPath); got != sealedSHA {
		t.Fatal("sealed source changed during isolated migration")
	}
	if n := rawSharedRevisionCount(t, ws.WorkingPath); n != len(revisionBodies) {
		t.Fatalf("working copy has %d shared revision references, want %d", n, len(revisionBodies))
	}

	// Real reopen of the migrated working copy.
	work, err := store.Open(ws.WorkingPath)
	if err != nil {
		t.Fatalf("reopen migrated working copy: %v", err)
	}
	if !work.TextureContentSharingEnabled() {
		_ = work.Close()
		t.Fatal("reopened migrated copy lost sharing marker")
	}
	assertBoundaryParity(t, work, revisionBodies)
	if err := work.Close(); err != nil {
		t.Fatal(err)
	}
	workingWorkspace := versionfence.WorkspaceForStatePath(ws.WorkingPath)
	if err := versionfence.CheckStorePath(ctx, ws.WorkingPath, workingWorkspace, reg); err != nil {
		t.Fatalf("reopened working store fence refused: %v", err)
	}
	if err := versionfence.CheckRestorePath(ctx, ws.WorkingPath, workingWorkspace, "snap-boundary-original", origRef, reg); err != nil {
		t.Fatalf("reopened working restore fence refused: %v", err)
	}

	// Real Store.Reopen adopts a restored isolated copy at a restore/reopen
	// boundary only after the same fence facts pass; the adopted store reads
	// shared revision bodies with exact byte parity.
	reopenTarget := copyBoundaryState(t, ws.WorkingPath, filepath.Join(dir, "reopen-target"))
	if err := versionfence.CheckStorePath(ctx, reopenTarget, versionfence.WorkspaceForStatePath(reopenTarget), reg); err != nil {
		t.Fatalf("reopen target fence refused: %v", err)
	}
	reopenSource := copyBoundaryState(t, sealedPath, filepath.Join(dir, "reopen-source"))
	base, err := store.Open(reopenSource)
	if err != nil {
		t.Fatalf("open reopen base: %v", err)
	}
	if err := base.Close(); err != nil {
		t.Fatal(err)
	}
	if err := base.Reopen(reopenTarget); err != nil {
		t.Fatalf("Store.Reopen of restored copy: %v", err)
	}
	if !base.TextureContentSharingEnabled() {
		_ = base.Close()
		t.Fatal("reopened adopted store lost sharing marker")
	}
	assertBoundaryParity(t, base, revisionBodies)
	if err := base.Close(); err != nil {
		t.Fatal(err)
	}

	// Unknown content-sharing marker: fence refuses unknown schema and the
	// real store reopen refuses the unknown marker.
	unknownMarker := copyBoundaryState(t, ws.WorkingPath, filepath.Join(dir, "unknown-marker"))
	mutateBoundarySQL(t, unknownMarker, `UPDATE store_meta SET value = 'texture_revision_manifests_v2' WHERE key = 'content_sharing'`)
	if err := versionfence.CheckStorePath(ctx, unknownMarker, versionfence.WorkspaceForStatePath(unknownMarker), reg); !errors.Is(err, versionfence.ErrUnknownSchema) {
		t.Fatalf("unknown content marker fence = %v", err)
	}
	if s, err := store.Open(unknownMarker); err == nil {
		_ = s.Close()
		t.Fatal("store reopen accepted an unknown content-sharing marker")
	} else if !strings.Contains(err.Error(), "unknown marker") {
		t.Fatalf("store reopen unknown marker error = %v", err)
	}

	// Future schema marker: fence refuses unknown schema and real Open
	// refuses the newer store_meta schema version.
	futureSchema := copyBoundaryState(t, ws.WorkingPath, filepath.Join(dir, "future-schema"))
	mutateBoundarySQL(t, futureSchema, `UPDATE store_meta SET value = '3' WHERE key = 'schema_version'`)
	if err := versionfence.CheckStorePath(ctx, futureSchema, versionfence.WorkspaceForStatePath(futureSchema), reg); !errors.Is(err, versionfence.ErrUnknownSchema) {
		t.Fatalf("future schema fence = %v", err)
	}
	if s, err := store.Open(futureSchema); err == nil {
		_ = s.Close()
		t.Fatal("store reopen accepted a future schema version")
	} else if !strings.Contains(err.Error(), "newer than this build") {
		t.Fatalf("store reopen future schema error = %v", err)
	}

	// Marker present but its content table missing: fence and real reopen
	// both refuse visibly.
	missingTable := copyBoundaryState(t, ws.WorkingPath, filepath.Join(dir, "missing-table"))
	mutateBoundarySQL(t, missingTable, `DROP TABLE content_blocks`)
	if err := versionfence.CheckStorePath(ctx, missingTable, versionfence.WorkspaceForStatePath(missingTable), reg); !errors.Is(err, versionfence.ErrMalformed) {
		t.Fatalf("missing content table fence = %v", err)
	}
	if s, err := store.Open(missingTable); err == nil {
		_ = s.Close()
		t.Fatal("store reopen accepted a shared store with a missing table")
	}

	// Future floor and future receipt on a real workspace.
	futureFloor := copyBoundaryState(t, sealedPath, filepath.Join(dir, "future-floor"))
	floorWorkspace := versionfence.WorkspaceForStatePath(futureFloor)
	if err := os.MkdirAll(floorWorkspace, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := storeschema.WriteFloor(floorWorkspace, storeschema.ReaderEpoch()+1, "later binary"); err != nil {
		t.Fatal(err)
	}
	if err := versionfence.CheckStorePath(ctx, futureFloor, floorWorkspace, reg); !errors.Is(err, versionfence.ErrStoreEpoch) {
		t.Fatalf("future floor fence = %v", err)
	}
	if s, err := store.Open(futureFloor); err == nil {
		_ = s.Close()
		t.Fatal("store reopen ran under a future floor")
	} else if !strings.Contains(err.Error(), "floor") {
		t.Fatalf("store reopen future floor error = %v", err)
	}

	futureReceipt := copyBoundaryState(t, sealedPath, filepath.Join(dir, "future-receipt"))
	receiptWorkspace := versionfence.WorkspaceForStatePath(futureReceipt)
	if err := os.MkdirAll(receiptWorkspace, 0o750); err != nil {
		t.Fatal(err)
	}
	badReceipt, _ := json.Marshal(storeschema.Receipt{Schema: storeschema.Name, Version: storeschema.ReaderEpoch() + 1})
	if err := os.WriteFile(filepath.Join(receiptWorkspace, storeschema.File), badReceipt, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := versionfence.CheckStorePath(ctx, futureReceipt, receiptWorkspace, reg); !errors.Is(err, versionfence.ErrStoreEpoch) {
		t.Fatalf("future receipt fence = %v", err)
	}

	// Rollback restores exact original bytes and fingerprint; the fence and
	// real reopen pass again on the rolled-back working copy with inline
	// bodies and canonical byte parity.
	rb, err := isolatedmigration.Rollback(ctx, ws)
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if rb.Status != "rolled_back" || rb.RolledBackFingerprint != origFP.SHA256 || rb.RolledBackSHA256 != sealedSHA {
		t.Fatalf("rollback receipt = %+v", rb)
	}
	if got := boundaryHash(t, ws.WorkingPath); got != sealedSHA {
		t.Fatalf("rolled-back working hash %s != original %s", got, sealedSHA)
	}
	if got := boundaryHash(t, sealedPath); got != sealedSHA {
		t.Fatal("sealed source changed after rollback")
	}
	if err := versionfence.CheckStorePath(ctx, ws.WorkingPath, versionfence.WorkspaceForStatePath(ws.WorkingPath), reg); err != nil {
		t.Fatalf("rolled-back store fence refused: %v", err)
	}
	if err := versionfence.CheckRestorePath(ctx, ws.WorkingPath, versionfence.WorkspaceForStatePath(ws.WorkingPath), "snap-boundary-original", origRef, reg); err != nil {
		t.Fatalf("rolled-back restore fence refused: %v", err)
	}
	rolled, err := store.Open(ws.WorkingPath)
	if err != nil {
		t.Fatalf("reopen rolled-back working copy: %v", err)
	}
	if rolled.TextureContentSharingEnabled() {
		_ = rolled.Close()
		t.Fatal("rolled-back copy still has content-sharing marker")
	}
	assertBoundaryParity(t, rolled, revisionBodies)
	if err := rolled.Close(); err != nil {
		t.Fatal(err)
	}
	if n := rawSharedRevisionCount(t, ws.WorkingPath); n != 0 {
		t.Fatalf("rolled-back copy still has %d shared references", n)
	}
}
