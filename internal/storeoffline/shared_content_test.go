package storeoffline

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list, written before the implementation:
//   - the offline logical measurement counts a shared content-manifest
//     reference as the choir.texture_revision body instead of reconstructing
//     the canonical body, so shared and inline readings disagree;
//   - a corrupt shared block or missing shared content table is reported as a
//     complete logical reading instead of refusing;
//   - the shared reading loses exact physical reconciliation or leaks content.

func buildTimedProductionStore(t *testing.T, path string, share bool) {
	t.Helper()
	_ = objectgraph.SetModeForTest(objectgraph.WriterGateObserve)
	storeDir := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	storePath := filepath.Join(filepath.Dir(path), storeDir, "state.db")
	s, err := store.OpenFresh(storePath)
	if err != nil {
		t.Fatalf("open fresh production store: %v", err)
	}
	ctx := context.Background()
	if share {
		if _, err := s.EnableTextureContentSharing(ctx); err != nil {
			t.Fatalf("enable sharing: %v", err)
		}
	}
	doc := types.Document{DocID: "offline-doc", OwnerID: "offline-owner", Title: "Offline " + secretMarker}
	if err := s.CreateDocument(ctx, doc); err != nil {
		t.Fatalf("create document: %v", err)
	}
	para := strings.Repeat("offline shared body "+secretMarker+" ", 30)
	bodyDoc, _ := json.Marshal(map[string]any{
		"schema": "choir.texture_doc.v1",
		"doc": map[string]any{
			"type":  "doc",
			"attrs": map[string]any{"id": "offline-doc-root"},
			"content": []any{map[string]any{
				"type":    "paragraph",
				"attrs":   map[string]any{"id": "p-0"},
				"content": []any{map[string]any{"type": "text", "text": para}},
			}},
		},
	})
	rev := types.Revision{
		RevisionID: "offline-rev-1", DocID: "offline-doc", OwnerID: "offline-owner",
		AuthorKind: types.AuthorUser, AuthorLabel: "offline-user", BodyDoc: bodyDoc,
	}
	if err := s.CreateRevision(ctx, rev); err != nil {
		t.Fatalf("create revision: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", storePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
		db.Close()
		t.Fatal(err)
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
		"computer-offline-shared", 9, head, head, head, head, head, 7, 129, now); err != nil {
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
	raw, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o640); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		_ = os.Remove(path + suffix)
	}
}

func runOffline(t *testing.T, path string) *Report {
	t.Helper()
	rep, err := Run(context.Background(), Options{
		Path: path, SnapshotID: "shared-offline-1",
		ExpectedHeadSequence: 9, ExpectedHead: strings.Repeat("a", 64),
		ExpectedComputerID: "computer-offline-shared",
	})
	if err != nil {
		t.Fatalf("offline reading: %v", err)
	}
	return rep
}

func textureRevisionKind(t *testing.T, objects *LogicalObjects) LogicalKind {
	t.Helper()
	if objects == nil {
		t.Fatal("objects logical reading missing")
	}
	for _, k := range objects.Kinds {
		if k.Kind == "choir.texture_revision" {
			return k
		}
	}
	t.Fatalf("choir.texture_revision not in logical kinds: %+v", objects.Kinds)
	return LogicalKind{}
}

func TestOfflineMeasurementReconstructsSharedTextureBodiesAndRefusesCorruption(t *testing.T) {
	dir := t.TempDir()
	inlinePath := filepath.Join(dir, "inline.db")
	sharedPath := filepath.Join(dir, "shared.db")
	buildTimedProductionStore(t, inlinePath, false)
	buildTimedProductionStore(t, sharedPath, true)

	inlineRep := runOffline(t, inlinePath)
	sharedRep := runOffline(t, sharedPath)
	if !inlineRep.Physical.Reconciliation.Exact || !sharedRep.Physical.Reconciliation.Exact {
		t.Fatalf("physical reconciliation not exact: inline=%+v shared=%+v", inlineRep.Physical.Reconciliation, sharedRep.Physical.Reconciliation)
	}
	inlineRev := textureRevisionKind(t, inlineRep.Logical.Objects)
	sharedRev := textureRevisionKind(t, sharedRep.Logical.Objects)
	if sharedRev.Objects != inlineRev.Objects || sharedRev.BodyBytes != inlineRev.BodyBytes || sharedRev.LogicalPayloadBytes != inlineRev.LogicalPayloadBytes {
		t.Fatalf("shared logical revision payload differs from inline: shared=%+v inline=%+v", sharedRev, inlineRev)
	}
	if sharedRev.BodyBytes <= 1000 {
		t.Fatalf("shared logical body was not reconstructed: %+v", sharedRev)
	}
	if sharedRep.Logical.Objects.SharedBodies == 0 || sharedRep.Logical.Objects.SharedLogicalBytes != sharedRev.BodyBytes {
		t.Fatalf("shared body accounting = %+v", sharedRep.Logical.Objects)
	}
	if sharedRep.Logical.Coverage.ContentSharingMarker != "texture_revision_manifests_v1" {
		t.Fatalf("shared content marker = %q", sharedRep.Logical.Coverage.ContentSharingMarker)
	}
	raw, err := json.Marshal(sharedRep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secretMarker) {
		t.Fatal("offline shared report leaked content")
	}
	if _, err := DecodeAndValidateReport(raw); err != nil {
		t.Fatalf("shared report invalid: %v", err)
	}

	// Corrupt one shared block: the reading must fail visibly, not report a
	// small reference body as a complete logical measurement.
	corruptPath := filepath.Join(dir, "corrupt.db")
	rawShared, err := os.ReadFile(sharedPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(corruptPath, rawShared, 0o640); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", corruptPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE content_blocks SET body = zeroblob(length(body)) WHERE length(body) > 0`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		_ = os.Remove(corruptPath + suffix)
	}
	if _, err := Run(context.Background(), Options{
		Path: corruptPath, SnapshotID: "shared-offline-corrupt",
		ExpectedHeadSequence: 9, ExpectedHead: strings.Repeat("a", 64),
		ExpectedComputerID: "computer-offline-shared",
	}); err == nil {
		t.Fatal("offline measurement accepted a corrupt shared content block")
	}
}

func TestSharedReportAccountingBoundary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.db")
	buildTimedProductionStore(t, path, true)
	rep := runOffline(t, path)
	if _, err := EvaluateClaimAttribution(rep); err == nil {
		t.Fatal("mixed reconstructed and stored byte attribution")
	}
	for name, mutate := range map[string]func(*Report){
		"negative":  func(r *Report) { r.Logical.Objects.SharedBodies = -1 },
		"oversized": func(r *Report) { r.Logical.Objects.SharedLogicalBytes++ },
		"unmarked":  func(r *Report) { r.Logical.Coverage.ContentSharingMarker = "" },
		"events":    func(r *Report) { r.Logical.Events.SharedBodies = 1 },
		"empty":     func(r *Report) { r.Logical.Objects.SharedBodies = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			if ValidateReport(cloneAndRehash(t, rep, mutate)) == nil {
				t.Fatal("accepted inconsistent expansion")
			}
		})
	}
}
