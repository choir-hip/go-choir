package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/yusefmosiah/go-choir/internal/storeschema"
	"github.com/yusefmosiah/go-choir/internal/versionfence"
)

// ensureRequiredFloorBeforeOpen raises the workspace floor to a permanent
// feature floor (the shared-body reader epoch) when the sealed state already
// carries that feature's marker, before SQLite opens or any shared reference is
// read. Ordinary inline stores (including legacy schema v1/pre-receipt) carry
// no such marker and are left unchanged.
func ensureRequiredFloorBeforeOpen(statePath, workspacePath string) error {
	info, err := os.Stat(statePath)
	if errors.Is(err, os.ErrNotExist) || (err == nil && info.Size() == 0) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: stat state file: %v", versionfence.ErrMalformed, err)
	}
	reg, err := versionfence.ProductionStoreRegistry()
	if err != nil {
		return err
	}
	required, err := versionfence.RequiredRestoreFloor(context.Background(), statePath, 0, reg)
	if err != nil {
		return err
	}
	if required == 0 {
		return nil
	}
	floor, found, err := storeschema.ReadFloor(filepath.Join(workspacePath, storeschema.FloorFile))
	if err != nil {
		return err
	}
	if found && floor.Version >= required {
		return nil
	}
	if err := os.MkdirAll(workspacePath, 0o755); err != nil {
		return fmt.Errorf("runtime store: create workspace for shared floor: %w", err)
	}
	if err := storeschema.WriteFloor(workspacePath, required, "shared Texture content manifests (texture_revision_manifests_v1)"); err != nil {
		return fmt.Errorf("runtime store: write shared reader floor: %w", err)
	}
	return nil
}

// checkStoreVersionFenceBeforeOpen enforces the real store/workspace version
// fence before Open mutates anything (split recovery, DDL, receipt/floor
// writes). A present state file is checked with its markers, receipt, floor
// and (during an interrupted swap) the old file kept as .presplit. A truly
// fresh or missing state has only the workspace receipt/floor checked; genesis
// has neither and passes.
func checkStoreVersionFenceBeforeOpen(statePath, workspacePath string) error {
	ctx := context.Background()
	reg, err := versionfence.ProductionStoreRegistry()
	if err != nil {
		return err
	}
	info, statErr := os.Stat(statePath)
	if statErr == nil && info.Size() > 0 {
		if err := versionfence.CheckStorePath(ctx, statePath, workspacePath, reg); err != nil {
			return err
		}
		return nil
	}
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("%w: stat state file: %v", versionfence.ErrMalformed, statErr)
	}
	presplit := statePath + presplitSuffix
	if preInfo, preErr := os.Stat(presplit); preErr == nil && preInfo.Size() > 0 {
		if err := versionfence.CheckStorePath(ctx, presplit, workspacePath, reg); err != nil {
			return err
		}
		return nil
	} else if preErr != nil && !errors.Is(preErr, os.ErrNotExist) {
		return fmt.Errorf("%w: stat presplit state: %v", versionfence.ErrMalformed, preErr)
	}
	return versionfence.CheckWorkspacePath(ctx, workspacePath, reg)
}

// checkStoreVersionFenceAfterSplit re-checks a real state file after split
// recovery/migration and before SQLite opens/DDL runs.
func checkStoreVersionFenceAfterSplit(statePath, workspacePath string) error {
	info, err := os.Stat(statePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: stat state file: %v", versionfence.ErrMalformed, err)
	}
	if info.Size() == 0 {
		return nil
	}
	reg, err := versionfence.ProductionStoreRegistry()
	if err != nil {
		return err
	}
	return versionfence.CheckStorePath(context.Background(), statePath, workspacePath, reg)
}
