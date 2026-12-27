package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/storeschema"
)

// Failure list, written before the implementation:
//   - a Reopen failure deletes the original backup before reporting the error;
//   - a WAL/SHM rename error is ignored and leaves mixed state/partitions;
//   - recovery after an interrupted swap does not restore the exact original
//     state, partitions and floor (or does not keep a committed restore).

func restoreSwapFixture(t *testing.T) (storePath, statePath, partDir, workspace string, originalState, originalPart []byte) {
	t.Helper()
	dir := t.TempDir()
	storePath = filepath.Join(dir, "runtime.db")
	statePath = StateDBPath(storePath)
	workspace = TextureWorkspacePath(storePath)
	partDir = TelemetryPartitionDir(storePath)
	if err := os.MkdirAll(partDir, 0o755); err != nil {
		t.Fatal(err)
	}
	originalState = []byte("original state pages")
	originalPart = []byte("original partition rows")
	if err := os.WriteFile(statePath, originalState, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.WriteFile(statePath+suffix, []byte("original"+suffix), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(partDir, "tool_result-20200101.db"), originalPart, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, storeschema.FloorFile), []byte(`{"schema":"choir-store-floor-v1","version":4,"reason":"original"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return
}

func stageRestoreSwap(t *testing.T) (stagingState, stagingPartitions string) {
	t.Helper()
	dir := t.TempDir()
	stagingState = filepath.Join(dir, "restore-staging-state.db")
	stagingPartitions = filepath.Join(dir, "restore-staging-partitions")
	if err := os.WriteFile(stagingState, []byte("new restored state pages"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stagingPartitions, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stagingPartitions, "tool_result-20261001.db"), []byte("new partition rows"), 0o644); err != nil {
		t.Fatal(err)
	}
	return
}

func TestRestoreSwapReopenFailurePreservesBackupsAndRecoversOriginal(t *testing.T) {
	storePath, statePath, partDir, workspace, originalState, originalPart := restoreSwapFixture(t)
	stagingState, stagingPartitions := stageRestoreSwap(t)
	floorBefore, err := os.ReadFile(filepath.Join(workspace, storeschema.FloorFile))
	if err != nil {
		t.Fatal(err)
	}
	reopenErr := errors.New("injected reopen failure")
	err = SwapRestoredStore(RestoreSwapConfig{
		StorePath: storePath, StagingState: stagingState, StagingPartitions: stagingPartitions,
		RequiredFloor: storeschema.SharedReaderEpoch,
		Reopen:        func() error { return reopenErr },
	})
	if !errors.Is(err, reopenErr) {
		t.Fatalf("reopen failure = %v, want %v", err, reopenErr)
	}
	// The error preserved the journal, the original backups and the complete
	// new files (not a mixed state).
	if !RestoreSwapPending(storePath) {
		t.Fatal("reopen failure removed the restore swap journal")
	}
	backupState, err := os.ReadFile(statePath + restoreSwapStateBackupSuffix)
	if err != nil || !bytes.Equal(backupState, originalState) {
		t.Fatalf("original state backup = %q err=%v", backupState, err)
	}
	backupPart, err := os.ReadFile(filepath.Join(partDir+restoreSwapPartitionsBackupSuffix, "tool_result-20200101.db"))
	if err != nil || !bytes.Equal(backupPart, originalPart) {
		t.Fatalf("original partition backup = %q err=%v", backupPart, err)
	}
	liveState, err := os.ReadFile(statePath)
	if err != nil || string(liveState) != "new restored state pages" {
		t.Fatalf("live new state = %q err=%v", liveState, err)
	}
	livePart, err := os.ReadFile(filepath.Join(partDir, "tool_result-20261001.db"))
	if err != nil || string(livePart) != "new partition rows" {
		t.Fatalf("live new partition = %q err=%v", livePart, err)
	}

	handled, err := RecoverRestoreSwap(storePath)
	if err != nil || !handled {
		t.Fatalf("recover after reopen failure = handled %v err=%v", handled, err)
	}
	if got, err := os.ReadFile(statePath); err != nil || !bytes.Equal(got, originalState) {
		t.Fatalf("recovered state = %q err=%v", got, err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if got, err := os.ReadFile(statePath + suffix); err != nil || string(got) != "original"+suffix {
			t.Fatalf("recovered %s = %q err=%v", suffix, got, err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(partDir, "tool_result-20200101.db")); err != nil || !bytes.Equal(got, originalPart) {
		t.Fatalf("recovered partition = %q err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(partDir, "tool_result-20261001.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("new partition survived rollback: %v", err)
	}
	floorAfter, err := os.ReadFile(filepath.Join(workspace, storeschema.FloorFile))
	if err != nil || !bytes.Equal(floorAfter, floorBefore) {
		t.Fatalf("recovered floor = %q err=%v, want %q", floorAfter, err, floorBefore)
	}
	if RestoreSwapPending(storePath) {
		t.Fatal("journal survived successful rollback")
	}
}

func TestRestoreSwapRenameErrorsRollBackWALAndSHM(t *testing.T) {
	for _, suffix := range []string{"-wal", "-shm"} {
		t.Run(suffix, func(t *testing.T) {
			storePath, statePath, partDir, workspace, originalState, originalPart := restoreSwapFixture(t)
			stagingState, stagingPartitions := stageRestoreSwap(t)
			floorBefore, err := os.ReadFile(filepath.Join(workspace, storeschema.FloorFile))
			if err != nil {
				t.Fatal(err)
			}
			prev := restoreSwapRename
			restoreSwapRename = func(from, to string) error {
				if from == statePath+suffix {
					return errors.New("injected rename error")
				}
				return os.Rename(from, to)
			}
			defer func() { restoreSwapRename = prev }()
			err = SwapRestoredStore(RestoreSwapConfig{
				StorePath: storePath, StagingState: stagingState, StagingPartitions: stagingPartitions,
				RequiredFloor: storeschema.SharedReaderEpoch,
			})
			wantName := "WAL"
			if suffix == "-shm" {
				wantName = "SHM"
			}
			if err == nil || !bytes.Contains([]byte(err.Error()), []byte(wantName)) {
				t.Fatalf("rename failure%s = %v, want an error naming %s", suffix, err, wantName)
			}
			if got, err := os.ReadFile(statePath); err != nil || !bytes.Equal(got, originalState) {
				t.Fatalf("state after rollback = %q err=%v", got, err)
			}
			for _, s := range []string{"-wal", "-shm"} {
				if got, err := os.ReadFile(statePath + s); err != nil || string(got) != "original"+s {
					t.Fatalf("%s after rollback = %q err=%v", s, got, err)
				}
			}
			if got, err := os.ReadFile(filepath.Join(partDir, "tool_result-20200101.db")); err != nil || !bytes.Equal(got, originalPart) {
				t.Fatalf("partition after rollback = %q err=%v", got, err)
			}
			floorAfter, err := os.ReadFile(filepath.Join(workspace, storeschema.FloorFile))
			if err != nil || !bytes.Equal(floorAfter, floorBefore) {
				t.Fatalf("floor after rollback = %q err=%v, want %q", floorAfter, err, floorBefore)
			}
			if RestoreSwapPending(storePath) {
				t.Fatal("journal survived rollback after rename error")
			}
		})
	}
}
