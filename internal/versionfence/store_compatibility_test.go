package versionfence_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/storeschema"
	"github.com/yusefmosiah/go-choir/internal/versionfence"
)

// Failure list, written before the implementation:
//   - CheckStore on a nil registry dereferences the nil receiver instead of
//     refusing with ErrMalformed;
//   - a store last opened by a safe older writer receipt (6, reader 7) fails
//     the real store and restore boundary checks;
//   - an empty content_sharing marker in store_meta is treated as absent even
//     though the store itself refuses it as an unknown marker.

func TestFenceNilRegistryDoesNotPanicAndRefuses(t *testing.T) {
	var reg *versionfence.Registry
	err := reg.CheckStore(versionfence.StoreFence{})
	if !errors.Is(err, versionfence.ErrMalformed) {
		t.Fatalf("nil registry CheckStore = %v, want ErrMalformed", err)
	}
}

func TestFenceAcceptsOlderWriterReceiptAsSafeLegacyUpgrade(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	sealedPath, _, _ := makeBoundaryStore(t, dir)
	reg, err := versionfence.ProductionStoreRegistry()
	if err != nil {
		t.Fatal(err)
	}
	origRef, err := versionfence.SnapshotRefFromStore(ctx, sealedPath, "snap-old-receipt")
	if err != nil {
		t.Fatal(err)
	}
	oldState := copyBoundaryState(t, sealedPath, filepath.Join(dir, "older-receipt"))
	oldWorkspace := versionfence.WorkspaceForStatePath(oldState)
	if err := os.MkdirAll(oldWorkspace, 0o750); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(storeschema.Receipt{Schema: storeschema.Name, Version: storeschema.Version - 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldWorkspace, storeschema.File), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := versionfence.CheckStorePath(ctx, oldState, oldWorkspace, reg); err != nil {
		t.Fatalf("safe older writer receipt refused by store fence: %v", err)
	}
	if err := versionfence.CheckRestorePath(ctx, oldState, oldWorkspace, "snap-old-receipt", origRef, reg); err != nil {
		t.Fatalf("safe older writer receipt refused by restore fence: %v", err)
	}
}

func TestFenceTreatsEmptyContentSharingMarkerAsMalformed(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	sealedPath, _, _ := makeBoundaryStore(t, dir)
	reg, err := versionfence.ProductionStoreRegistry()
	if err != nil {
		t.Fatal(err)
	}
	emptyMarker := copyBoundaryState(t, sealedPath, filepath.Join(dir, "empty-content-marker"))
	mutateBoundarySQL(t, emptyMarker, `INSERT INTO store_meta (key, value) VALUES ('content_sharing', '')`)
	if err := versionfence.CheckStorePath(ctx, emptyMarker, versionfence.WorkspaceForStatePath(emptyMarker), reg); !errors.Is(err, versionfence.ErrMalformed) {
		t.Fatalf("empty content_sharing marker fence = %v, want ErrMalformed", err)
	}
}
