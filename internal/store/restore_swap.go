package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/yusefmosiah/go-choir/internal/storeschema"
)

// RestoreSwap is the durable staged swap used by the guest boot restore
// (docs/problems/shared-content-reader-epoch-and-boot-restore-swap-2026-12-27.md).
// It mirrors the header/body split and compact-rebase swap patterns: the new
// state, its partitions and the required workspace floor are staged beside the
// live files, a journal is written durably before any live rename, the old
// state (+ WAL/SHM), partitions and floor are kept as backups until the new
// store has reopened and the swap has committed, and the next boot calls
// RecoverRestoreSwap before opening the store. A crash at any step recovers
// the exact original or keeps the complete committed restore, never a mix.
const restoreSwapJournalSchema = "choir.restore-swap.v1"

const (
	restoreSwapStateBackupSuffix      = ".restore-old"
	restoreSwapPartitionsBackupSuffix = ".restore-old"
	restoreSwapJournalSuffix          = ".restore-swap.json"
)

// restoreSwapRename is os.Rename, a seam for testing rename failures.
var restoreSwapRename = os.Rename

type restoreSwapJournal struct {
	Schema                   string `json:"schema"`
	StatePath                string `json:"state_path"`
	StateBackup              string `json:"state_backup"`
	OriginalStatePresent     bool   `json:"original_state_present"`
	OriginalStateID          string `json:"original_state_id,omitempty"`
	OriginalWalPresent       bool   `json:"original_wal_present"`
	OriginalSHMPresent       bool   `json:"original_shm_present"`
	PartitionsPath           string `json:"partitions_path"`
	PartitionsBackup         string `json:"partitions_backup"`
	OriginalPartitionsExists bool   `json:"original_partitions_present"`
	StagingState             string `json:"staging_state"`
	StagingStateID           string `json:"staging_state_id,omitempty"`
	StagingPartitions        string `json:"staging_partitions"`
	StagingPartitionsPresent bool   `json:"staging_partitions_present"`
	FloorPath                string `json:"floor_path"`
	FloorWritten             bool   `json:"floor_written"`
	FloorPresent             bool   `json:"floor_present"`
	FloorData                []byte `json:"floor_data,omitempty"`
	RequiredFloor            uint64 `json:"required_floor"`
	FloorReason              string `json:"floor_reason,omitempty"`
	Phase                    string `json:"phase"`
}

// RestoreSwapConfig is one verified staged boot restore to install.
type RestoreSwapConfig struct {
	StorePath         string
	StagingState      string
	StagingPartitions string
	RequiredFloor     uint64
	FloorReason       string
	Live              *Store
	reopen            func() error // test-only injection
	StepHook          func(step string) error
}

func restoreSwapPaths(storePath string) (statePath, workspace, partitionsPath, floorPath, journalPath string) {
	statePath = StateDBPath(storePath)
	workspace = deriveTextureWorkspacePath(storePath)
	partitionsPath = TelemetryPartitionDir(storePath)
	floorPath = filepath.Join(workspace, storeschema.FloorFile)
	journalPath = statePath + restoreSwapJournalSuffix
	return
}

// RestoreStagingPaths is the sole staging layout accepted by both installation
// and recovery. Journal contents must never select arbitrary cleanup targets.
func RestoreStagingPaths(storePath string) (string, string) {
	state := StateDBPath(storePath)
	dir := filepath.Dir(state)
	return filepath.Join(dir, "restore-staging-"+filepath.Base(state)), filepath.Join(dir, "restore-staging-partitions")
}

func restoreSwapStep(cfg RestoreSwapConfig, step string) error {
	if cfg.StepHook != nil {
		return cfg.StepHook(step)
	}
	return nil
}

func writeRestoreSwapJournal(path string, j restoreSwapJournal) error {
	raw, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return writeFileDurable(path, raw)
}

// RestoreSwapPending reports whether a durable restore swap journal exists at
// storePath (a crash or a failed Reopen left one).
func RestoreSwapPending(storePath string) bool {
	statePath := StateDBPath(storePath)
	_, err := os.Stat(statePath + restoreSwapJournalSuffix)
	return err == nil
}

// RecoverRestoreSwap handles an interrupted or failed restore swap before the
// store opens. An uncommitted swap restores the exact original state (+
// WAL/SHM), partitions and floor; a committed swap verifies the complete new
// state/partitions and only removes the backups and journal. It returns
// handled=true when a journal was present. Errors leave the journal and
// backups in place for a later retry.
func RecoverRestoreSwap(storePath string) (handled bool, err error) {
	statePath, _, partitionsPath, floorPath, journalPath := restoreSwapPaths(storePath)
	raw, err := os.ReadFile(journalPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return true, fmt.Errorf("restore swap: read journal: %w", err)
	}
	var j restoreSwapJournal
	if err := json.Unmarshal(raw, &j); err != nil {
		return true, fmt.Errorf("restore swap: decode journal: %w", err)
	}
	if j.Schema != restoreSwapJournalSchema {
		return true, fmt.Errorf("restore swap: unrecognised journal schema %q", j.Schema)
	}
	stagingState, stagingPartitions := RestoreStagingPaths(storePath)
	if j.Phase != "prepared" && j.Phase != "committed" {
		return true, fmt.Errorf("restore swap: unknown journal phase %q", j.Phase)
	}
	// Compare exact derived names. Cleaning journal input before comparison
	// would accept alternate paths that traverse symlinks before a parent step.
	if j.StatePath != statePath || j.PartitionsPath != partitionsPath || j.FloorPath != floorPath ||
		j.StateBackup != statePath+restoreSwapStateBackupSuffix ||
		j.PartitionsBackup != partitionsPath+restoreSwapPartitionsBackupSuffix ||
		j.StagingState != stagingState || j.StagingPartitions != stagingPartitions {
		return true, fmt.Errorf("restore swap: journal paths do not name this store")
	}
	if j.Phase == "committed" {
		if err := finishCommittedRestoreSwap(j); err != nil {
			return true, err
		}
		return true, nil
	}
	if err := rollbackRestoreSwap(j); err != nil {
		return true, err
	}
	return true, nil
}

func finishCommittedRestoreSwap(j restoreSwapJournal) error {
	id := fileIdentity(j.StatePath)
	if _, err := os.Lstat(j.StatePath); err != nil {
		return fmt.Errorf("restore swap: committed state missing: %w", err)
	}
	if j.StagingStateID != "" && id != j.StagingStateID {
		return fmt.Errorf("restore swap: committed state identity %q is not the restored state %q", id, j.StagingStateID)
	}
	if j.StagingPartitionsPresent {
		if info, err := os.Stat(j.PartitionsPath); err != nil || !info.IsDir() {
			return fmt.Errorf("restore swap: committed partitions missing at %s: %v", j.PartitionsPath, err)
		}
	} else if _, err := os.Lstat(j.PartitionsPath); err == nil {
		return fmt.Errorf("restore swap: committed snapshot has no partitions but %s exists", j.PartitionsPath)
	}
	if j.RequiredFloor > 0 {
		floor, found, err := storeschema.ReadFloor(j.FloorPath)
		if err != nil || !found || floor.Version < j.RequiredFloor {
			return fmt.Errorf("restore swap: committed floor missing or below %d: %+v found=%v err=%v", j.RequiredFloor, floor, found, err)
		}
	}
	return cleanupRestoreSwapBackups(j)
}

// HistoryCatalogPath names the disposable index for this boot lineage.
func HistoryCatalogPath(storePath string) string {
	return filepath.Join(filepath.Dir(StateDBPath(storePath)), "history-catalog.db")
}

// The catalog is closed during boot replacement. Preserve the old lineage
// for inspection and start with no cursor. Only committed swaps reach here.
// Derive the destination from the installed inode, never a journal string.
func quarantineRestoreCatalog(state string) error {
	base := HistoryCatalogPath(state)
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		src := base + suffix
		exists, err := fileExistsLstat(src)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		id := fileIdentity(state)
		if id == "" {
			return errors.New("restore swap: cannot identify installed state")
		}
		dst := base + ".before-restore-" + id + suffix
		if exists, err := fileExistsLstat(dst); err != nil {
			return err
		} else if exists {
			return fmt.Errorf("restore swap: prior catalog already exists at %s", dst)
		}
		if err := os.Rename(src, dst); err != nil {
			return fmt.Errorf("restore swap: preserve catalog: %w", err)
		}
	}
	return nil
}

func cleanupRestoreSwapBackups(j restoreSwapJournal) error {
	if err := quarantineRestoreCatalog(j.StatePath); err != nil {
		return err
	}
	for _, base := range []string{j.StateBackup, j.StagingState} {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if err := os.Remove(base + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("restore swap: cleanup: %w", err)
			}
		}
	}
	for _, dir := range []string{j.PartitionsBackup, j.StagingPartitions} {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("restore swap: cleanup partitions: %w", err)
		}
	}
	syncDir(filepath.Dir(j.StatePath))
	syncDir(filepath.Dir(j.PartitionsPath))
	if err := os.Remove(j.StatePath + restoreSwapJournalSuffix); err != nil {
		return fmt.Errorf("restore swap: cleanup journal: %w", err)
	}
	syncDir(filepath.Dir(j.StatePath))
	return nil
}

func fileExistsLstat(path string) (bool, error) {
	_, err := os.Lstat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func rollbackRestoreSwap(j restoreSwapJournal) error {
	// Restore the original state main and its WAL/SHM as one group. A crash
	// during rollback is idempotent: already-restored pieces stay in place.
	liveMain := fileIdentity(j.StatePath)
	backupMain := fileIdentity(j.StateBackup)
	liveMainExists, err := fileExistsLstat(j.StatePath)
	if err != nil {
		return err
	}
	if j.OriginalStatePresent {
		if !liveMainExists || liveMain != j.OriginalStateID {
			if liveMainExists && (j.StagingStateID == "" || liveMain != j.StagingStateID) {
				return fmt.Errorf("restore swap: rollback refused: live state identity %q is neither original %q nor staged %q", liveMain, j.OriginalStateID, j.StagingStateID)
			}
			// Check the source before replacing the installed state. Rename
			// atomically replaces the destination on the guest filesystem.
			if backupMain == "" || backupMain != j.OriginalStateID {
				return fmt.Errorf("restore swap: rollback cannot find original state backup at %s", j.StateBackup)
			}
			if err := restoreSwapRename(j.StateBackup, j.StatePath); err != nil {
				return err
			}
		}
	} else {
		if liveMainExists {
			if j.StagingStateID == "" || liveMain != j.StagingStateID {
				return fmt.Errorf("restore swap: rollback refused: live state identity %q is not staged %q", liveMain, j.StagingStateID)
			}
			if err := os.Remove(j.StatePath); err != nil {
				return err
			}
		}
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		livePath := j.StatePath + suffix
		backupPath := j.StateBackup + suffix
		origPresent := j.OriginalWalPresent
		if suffix == "-shm" {
			origPresent = j.OriginalSHMPresent
		}
		backupExists, err := fileExistsLstat(backupPath)
		if err != nil {
			return err
		}
		liveExists, err := fileExistsLstat(livePath)
		if err != nil {
			return err
		}
		if backupExists {
			if liveExists {
				if err := os.Remove(livePath); err != nil {
					return err
				}
			}
			if err := restoreSwapRename(backupPath, livePath); err != nil {
				return err
			}
			continue
		}
		if origPresent {
			if !liveExists {
				return fmt.Errorf("restore swap: rollback cannot find original %s", suffix)
			}
			continue
		}
		if liveExists {
			if err := os.Remove(livePath); err != nil {
				return err
			}
		}
	}

	// Restore partitions: the original directory replaces any new one; an
	// original with no directory means no live directory survives.
	backupParts, err := fileExistsLstat(j.PartitionsBackup)
	if err != nil {
		return err
	}
	liveParts, err := fileExistsLstat(j.PartitionsPath)
	if err != nil {
		return err
	}
	if backupParts {
		if liveParts {
			if err := os.RemoveAll(j.PartitionsPath); err != nil {
				return err
			}
		}
		if err := os.MkdirAll(filepath.Dir(j.PartitionsPath), 0o755); err != nil {
			return err
		}
		if err := restoreSwapRename(j.PartitionsBackup, j.PartitionsPath); err != nil {
			return err
		}
	} else if j.OriginalPartitionsExists {
		if !liveParts {
			return fmt.Errorf("restore swap: rollback cannot find original partitions at %s", j.PartitionsPath)
		}
	} else if liveParts {
		if err := os.RemoveAll(j.PartitionsPath); err != nil {
			return err
		}
	}

	// Restore the exact pre-swap floor (the floor was raised as part of this
	// uncommitted swap, not by an independent store write).
	if j.FloorWritten {
		if j.FloorPresent {
			if err := os.MkdirAll(filepath.Dir(j.FloorPath), 0o755); err != nil {
				return err
			}
			if err := writeFileDurable(j.FloorPath, j.FloorData); err != nil {
				return err
			}
		} else if err := os.Remove(j.FloorPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		syncDir(filepath.Dir(j.FloorPath))
	}

	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(j.StagingState + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := os.RemoveAll(j.StagingPartitions); err != nil {
		return err
	}
	syncDir(filepath.Dir(j.StatePath))
	if err := os.Remove(j.StatePath + restoreSwapJournalSuffix); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	syncDir(filepath.Dir(j.StatePath))
	return nil
}

func moveRestoreSwapPath(from, to string) error {
	exists, err := fileExistsLstat(from)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	return restoreSwapRename(from, to)
}

// SwapRestoredStore installs a verified staged snapshot over storePath. On a
// normal error it rolls back to the exact original state, partitions and
// floor; a hook error simulates a crash and leaves the journal and backups for
// RecoverRestoreSwap. A Reopen error also leaves the journal and backups (and
// the complete new state) so recovery restores the original rather than
// deleting the only copy. Backups are deleted only after Reopen succeeds and
// the committed journal has been written.
func SwapRestoredStore(cfg RestoreSwapConfig) error {
	if cfg.StorePath == "" || cfg.StagingState == "" || cfg.StagingPartitions == "" {
		return fmt.Errorf("restore swap: store path and staged state/partitions are required")
	}
	statePath, workspace, partitionsPath, floorPath, journalPath := restoreSwapPaths(cfg.StorePath)
	stagingState, stagingPartitions := RestoreStagingPaths(cfg.StorePath)
	if cfg.StagingState != stagingState || cfg.StagingPartitions != stagingPartitions {
		return fmt.Errorf("restore swap: staging paths do not name this store")
	}
	if _, err := os.Stat(journalPath); err == nil {
		return fmt.Errorf("restore swap: a journal already exists at %s; recover it first", journalPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := os.Stat(cfg.StagingState); err != nil {
		return fmt.Errorf("restore swap: staged state: %w", err)
	}
	if exists, err := fileExistsLstat(cfg.StagingPartitions); err != nil {
		return err
	} else if exists {
		if info, err := os.Stat(cfg.StagingPartitions); err != nil || !info.IsDir() {
			return fmt.Errorf("restore swap: staged partitions %s is not a directory", cfg.StagingPartitions)
		}
	}
	// Journal-less backups are ambiguous even when a live state exists.
	stateExists, err := fileExistsLstat(statePath)
	if err != nil {
		return err
	}
	stateBackup := statePath + restoreSwapStateBackupSuffix
	partitionsBackup := partitionsPath + restoreSwapPartitionsBackupSuffix
	for _, path := range []string{stateBackup, stateBackup + "-wal", stateBackup + "-shm", partitionsBackup} {
		if exists, err := fileExistsLstat(path); err != nil {
			return err
		} else if exists {
			return fmt.Errorf("restore swap: orphan backup %s requires recovery", path)
		}
	}
	originalWal, err := fileExistsLstat(statePath + "-wal")
	if err != nil {
		return err
	}
	originalSHM, err := fileExistsLstat(statePath + "-shm")
	if err != nil {
		return err
	}
	originalPartitions, err := fileExistsLstat(partitionsPath)
	if err != nil {
		return err
	}
	stagedPartitions, err := fileExistsLstat(cfg.StagingPartitions)
	if err != nil {
		return err
	}
	floor, floorFound, err := storeschema.ReadFloor(floorPath)
	if err != nil {
		return err
	}
	// Read the exact pre-swap floor bytes for rollback.
	var floorRaw []byte
	floorPresent := false
	if _, statErr := os.Lstat(floorPath); statErr == nil {
		floorPresent = true
		floorRaw, err = os.ReadFile(floorPath)
		if err != nil {
			return err
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	floorWritten := false
	if cfg.RequiredFloor > 0 && (!floorFound || floor.Version < cfg.RequiredFloor) {
		floorWritten = true
	}
	reason := cfg.FloorReason
	if reason == "" {
		reason = "snapshot restore minimum reader floor"
	}
	j := restoreSwapJournal{
		Schema:                   restoreSwapJournalSchema,
		StatePath:                statePath,
		StateBackup:              stateBackup,
		OriginalStatePresent:     stateExists,
		OriginalStateID:          fileIdentity(statePath),
		OriginalWalPresent:       originalWal,
		OriginalSHMPresent:       originalSHM,
		PartitionsPath:           partitionsPath,
		PartitionsBackup:         partitionsBackup,
		OriginalPartitionsExists: originalPartitions,
		StagingState:             cfg.StagingState,
		StagingStateID:           fileIdentity(cfg.StagingState),
		StagingPartitions:        cfg.StagingPartitions,
		StagingPartitionsPresent: stagedPartitions,
		FloorPath:                floorPath,
		FloorWritten:             floorWritten,
		FloorPresent:             floorPresent,
		FloorData:                floorRaw,
		RequiredFloor:            cfg.RequiredFloor,
		FloorReason:              reason,
		Phase:                    "prepared",
	}
	if err := writeRestoreSwapJournal(journalPath, j); err != nil {
		return fmt.Errorf("restore swap: write journal: %w", err)
	}
	if err := restoreSwapStep(cfg, "prepared"); err != nil {
		return err
	}
	fail := func(cause error) error {
		if rbErr := rollbackRestoreSwap(j); rbErr != nil {
			return errors.Join(cause, fmt.Errorf("restore swap: rollback failed: %w", rbErr))
		}
		return cause
	}
	// Move the original state and WAL/SHM aside as one group. Rename errors
	// are never ignored; a partial move is rolled back to the original.
	if err := moveRestoreSwapPath(statePath, stateBackup); err != nil {
		return fail(fmt.Errorf("restore swap: move old state aside: %w", err))
	}
	if err := restoreSwapStep(cfg, "renamed-old-state"); err != nil {
		return err
	}
	if err := moveRestoreSwapPath(statePath+"-wal", stateBackup+"-wal"); err != nil {
		return fail(fmt.Errorf("restore swap: move old WAL aside: %w", err))
	}
	if err := restoreSwapStep(cfg, "renamed-old-wal"); err != nil {
		return err
	}
	if err := moveRestoreSwapPath(statePath+"-shm", stateBackup+"-shm"); err != nil {
		return fail(fmt.Errorf("restore swap: move old SHM aside: %w", err))
	}
	if err := restoreSwapStep(cfg, "renamed-old-shm"); err != nil {
		return err
	}
	if err := moveRestoreSwapPath(partitionsPath, partitionsBackup); err != nil {
		return fail(fmt.Errorf("restore swap: move old partitions aside: %w", err))
	}
	if err := restoreSwapStep(cfg, "renamed-old-partitions"); err != nil {
		return err
	}
	// The permanent shared-reader floor must be durable before the restored
	// state (which may hold shared references) appears at the live path.
	if floorWritten {
		if err := os.MkdirAll(workspace, 0o755); err != nil {
			return fail(fmt.Errorf("restore swap: create workspace for restored floor: %w", err))
		}
		if err := storeschema.WriteFloor(workspace, cfg.RequiredFloor, reason); err != nil {
			return fail(fmt.Errorf("restore swap: write restored minimum floor: %w", err))
		}
	}
	if err := restoreSwapStep(cfg, "wrote-floor"); err != nil {
		return err
	}
	// Install the staged state (and any staged WAL/SHM).
	if err := restoreSwapRename(cfg.StagingState, statePath); err != nil {
		return fail(fmt.Errorf("restore swap: install state file: %w", err))
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := moveRestoreSwapPath(cfg.StagingState+suffix, statePath+suffix); err != nil {
			return fail(fmt.Errorf("restore swap: install state%s: %w", suffix, err))
		}
	}
	syncDir(filepath.Dir(statePath))
	if err := restoreSwapStep(cfg, "installed-state"); err != nil {
		return err
	}
	if stagedPartitions {
		if err := os.MkdirAll(filepath.Dir(partitionsPath), 0o755); err != nil {
			return fail(fmt.Errorf("restore swap: create partition parent: %w", err))
		}
		if err := restoreSwapRename(cfg.StagingPartitions, partitionsPath); err != nil {
			return fail(fmt.Errorf("restore swap: install partitions: %w", err))
		}
		syncDir(filepath.Dir(partitionsPath))
	}
	if err := restoreSwapStep(cfg, "installed-partitions"); err != nil {
		return err
	}
	syncDir(filepath.Dir(partitionsPath))
	syncDir(filepath.Dir(statePath))

	// This journal belongs to the current operation, not a previous crash.
	reopen := cfg.reopen
	if cfg.Live != nil {
		reopen = func() error { return cfg.Live.reopen(cfg.StorePath, openStoreAfterRecovery) }
	}
	if reopen != nil {
		if err := reopen(); err != nil {
			// Keep the journal, backups and complete new files: the next boot's
			// RecoverRestoreSwap restores the original instead of losing it.
			return fmt.Errorf("restore swap: reopen restored store: %w", err)
		}
	}
	j.Phase = "committed"
	if err := writeRestoreSwapJournal(journalPath, j); err != nil {
		return fmt.Errorf("restore swap: commit journal: %w", err)
	}
	if err := restoreSwapStep(cfg, "committed"); err != nil {
		return err
	}
	// Only after Reopen and the committed journal are the backups discarded.
	log.Printf("store: restore swap committed (state=%s partitions=%v floor=%d)", filepath.Base(statePath), stagedPartitions, cfg.RequiredFloor)
	return cleanupRestoreSwapBackups(j)
}
