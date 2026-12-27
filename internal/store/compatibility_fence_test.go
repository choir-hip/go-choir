package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/yusefmosiah/go-choir/internal/storeschema"
	"github.com/yusefmosiah/go-choir/internal/versionfence"
)

// Failure list, written before the implementation:
//   - existing-store Open accepts a future/future-missing schema marker,
//     empty/unknown content_sharing marker or future/malformed receipt and
//     writes to the file/sidecar before refusing or succeeds;
//   - failed Store.Reopen mutates the original source or incompatible target;
//   - EnableTextureContentSharing creates a shared-body copy without raising
//     the store floor before the first reference, so an older release can
//     open it.

func compatibilityStorePaths(t *testing.T) (storePath, statePath, workspace string) {
	t.Helper()
	dir := t.TempDir()
	storePath = filepath.Join(dir, "state")
	s, err := OpenFresh(storePath)
	if err != nil {
		t.Fatalf("open fresh compatibility store: %v", err)
	}
	if _, err := s.DB().Exec(`CREATE TABLE fence_sentinel (id INTEGER PRIMARY KEY, note TEXT); INSERT INTO fence_sentinel (id, note) VALUES (1, 'kept')`); err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	statePath = s.StatePath()
	workspace = s.TexturePath()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return storePath, statePath, workspace
}

func compatibilityFileSHA(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func compatibilityWorkspaceHashes(t *testing.T, workspace string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(workspace, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(workspace, path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		out[rel] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func compatibilitySameHashes(got, want map[string]string) bool {
	if len(got) != len(want) {
		return false
	}
	keys := make([]string, 0, len(want))
	for k := range want {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if got[k] != want[k] {
			return false
		}
	}
	return true
}

func compatibilityMutateState(t *testing.T, statePath string, queries ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+statePath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=DELETE`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			_ = db.Close()
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		_ = os.Remove(statePath + suffix)
	}
}

func compatibilityWriteReceipt(t *testing.T, workspace string, version uint64) {
	t.Helper()
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(storeschema.Receipt{Schema: storeschema.Name, Version: version})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, storeschema.File), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestOpenRefusesIncompatibleExistingStoreBeforeMutation(t *testing.T) {
	cases := []struct {
		name     string
		mutate   func(t *testing.T, statePath, workspace string)
		wantErr  error
		wantText string
	}{
		{
			name: "future store schema",
			mutate: func(t *testing.T, statePath, _ string) {
				compatibilityMutateState(t, statePath, `UPDATE store_meta SET value = '3' WHERE key = 'schema_version'`)
			},
			wantErr: versionfence.ErrUnknownSchema,
		},
		{
			name: "missing schema marker",
			mutate: func(t *testing.T, statePath, _ string) {
				compatibilityMutateState(t, statePath, `DELETE FROM store_meta WHERE key = 'schema_version'`)
			},
			wantErr: versionfence.ErrMalformed,
		},
		{
			name: "unknown content sharing marker",
			mutate: func(t *testing.T, statePath, _ string) {
				compatibilityMutateState(t, statePath, `INSERT INTO store_meta (key, value) VALUES ('content_sharing', 'texture_revision_manifests_v2')`)
			},
			wantErr: versionfence.ErrUnknownSchema,
		},
		{
			name: "empty content sharing marker",
			mutate: func(t *testing.T, statePath, _ string) {
				compatibilityMutateState(t, statePath, `INSERT INTO store_meta (key, value) VALUES ('content_sharing', '')`)
			},
			wantErr: versionfence.ErrMalformed,
		},
		{
			name: "future writer receipt",
			mutate: func(t *testing.T, _, workspace string) {
				compatibilityWriteReceipt(t, workspace, storeschema.Version+1)
			},
			wantErr: versionfence.ErrStoreEpoch,
		},
		{
			name: "malformed writer receipt",
			mutate: func(t *testing.T, _, workspace string) {
				if err := os.WriteFile(filepath.Join(workspace, storeschema.File), []byte("{not json"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: versionfence.ErrMalformed,
		},
		{
			name: "future floor",
			mutate: func(t *testing.T, _, workspace string) {
				if err := storeschema.WriteFloor(workspace, storeschema.Version+1, "a later binary"); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: versionfence.ErrStoreEpoch,
		},
		{
			name: "malformed floor",
			mutate: func(t *testing.T, _, workspace string) {
				if err := os.WriteFile(filepath.Join(workspace, storeschema.FloorFile), []byte("{not json"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: versionfence.ErrMalformed,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			storePath, statePath, workspace := compatibilityStorePaths(t)
			tc.mutate(t, statePath, workspace)
			beforeState := compatibilityFileSHA(t, statePath)
			beforeWorkspace := compatibilityWorkspaceHashes(t, workspace)
			s, err := Open(storePath)
			if err == nil {
				_ = s.Close()
				t.Fatalf("Open accepted incompatible store %q", tc.name)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("Open error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantText != "" && !strings.Contains(err.Error(), tc.wantText) {
				t.Fatalf("Open error = %v, want text %q", err, tc.wantText)
			}
			if got := compatibilityFileSHA(t, statePath); got != beforeState {
				t.Fatalf("%s changed state file bytes before refusing", tc.name)
			}
			if got := compatibilityWorkspaceHashes(t, workspace); !compatibilitySameHashes(got, beforeWorkspace) {
				t.Fatalf("%s changed workspace files before refusing: got %v want %v", tc.name, got, beforeWorkspace)
			}
		})
	}
}

func TestOpenReopenAllowLegacyAndCurrentAndFailedReopenLeavesStoresUntouched(t *testing.T) {
	storePath, _, workspace := compatibilityStorePaths(t)
	compatibilityWriteReceipt(t, workspace, storeschema.Version-1)
	legacy, err := Open(storePath)
	if err != nil {
		t.Fatalf("Open with safe older writer receipt refused: %v", err)
	}
	var note string
	if err := legacy.DB().QueryRow(`SELECT note FROM fence_sentinel WHERE id = 1`).Scan(&note); err != nil || note != "kept" {
		t.Fatalf("sentinel after legacy open = %q err=%v", note, err)
	}
	receipt, found, err := storeschema.Read(filepath.Join(workspace, storeschema.File))
	if err != nil || !found || receipt.Version != storeschema.Version {
		t.Fatalf("receipt after legacy open = %+v found=%v err=%v, want %d", receipt, found, err, storeschema.Version)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}

	// A failed Reopen of an incompatible target leaves the source bytes and
	// the incompatible target bytes unchanged.
	sourcePath, sourceState, sourceWorkspace := compatibilityStorePaths(t)
	base, err := Open(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := base.Close(); err != nil {
		t.Fatal(err)
	}
	targetPath, targetState, targetWorkspace := compatibilityStorePaths(t)
	compatibilityMutateState(t, targetState, `INSERT INTO store_meta (key, value) VALUES ('content_sharing', 'texture_revision_manifests_v2')`)
	sourceStateBefore := compatibilityFileSHA(t, sourceState)
	sourceWorkspaceBefore := compatibilityWorkspaceHashes(t, sourceWorkspace)
	targetStateBefore := compatibilityFileSHA(t, targetState)
	targetWorkspaceBefore := compatibilityWorkspaceHashes(t, targetWorkspace)
	if err := base.Reopen(targetPath); err == nil {
		_ = base.Close()
		t.Fatal("Reopen accepted an incompatible target")
	} else if !errors.Is(err, versionfence.ErrUnknownSchema) {
		t.Fatalf("Reopen error = %v, want ErrUnknownSchema", err)
	}
	if got := compatibilityFileSHA(t, sourceState); got != sourceStateBefore {
		t.Fatal("failed Reopen changed the original source state file")
	}
	if got := compatibilityWorkspaceHashes(t, sourceWorkspace); !compatibilitySameHashes(got, sourceWorkspaceBefore) {
		t.Fatal("failed Reopen changed the original source workspace")
	}
	if got := compatibilityFileSHA(t, targetState); got != targetStateBefore {
		t.Fatal("failed Reopen changed the incompatible target state file")
	}
	if got := compatibilityWorkspaceHashes(t, targetWorkspace); !compatibilitySameHashes(got, targetWorkspaceBefore) {
		t.Fatal("failed Reopen changed the incompatible target workspace")
	}

	// Positive Reopen control: reopen a compatible store and read its row.
	otherPath, _, _ := compatibilityStorePaths(t)
	reopened, err := Open(otherPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Reopen(sourcePath); err != nil {
		t.Fatalf("Reopen compatible store: %v", err)
	}
	if err := reopened.DB().QueryRow(`SELECT note FROM fence_sentinel WHERE id = 1`).Scan(&note); err != nil || note != "kept" {
		t.Fatalf("sentinel after reopen = %q err=%v", note, err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestEnableTextureContentSharingFloorsBeforeFirstReference(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	storePath := filepath.Join(dir, "state")
	s, err := OpenFresh(storePath)
	if err != nil {
		t.Fatal(err)
	}
	workspace := s.TexturePath()
	if _, found, err := storeschema.ReadFloor(filepath.Join(workspace, storeschema.FloorFile)); err != nil {
		t.Fatal(err)
	} else if found {
		t.Fatal("fresh store unexpectedly carries a floor")
	}
	report, err := s.EnableTextureContentSharing(ctx)
	if err != nil {
		_ = s.Close()
		t.Fatalf("enable sharing on an empty store: %v", err)
	}
	if report.RevisionsScanned != 0 || report.RevisionsMigrated != 0 {
		t.Fatalf("empty-store activation report = %+v, want no revisions", report)
	}
	floor, found, err := storeschema.ReadFloor(filepath.Join(workspace, storeschema.FloorFile))
	if err != nil || !found {
		_ = s.Close()
		t.Fatalf("activation floor found=%v err=%v", found, err)
	}
	if floor.Version != storeschema.Version {
		_ = s.Close()
		t.Fatalf("activation floor = %d, want reader epoch %d before the first shared reference", floor.Version, storeschema.Version)
	}
	statePath := s.StatePath()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reg, err := versionfence.ProductionStoreRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if err := versionfence.CheckStorePath(ctx, statePath, workspace, reg); err != nil {
		t.Fatalf("version fence refused the floored shared-body copy: %v", err)
	}
}
