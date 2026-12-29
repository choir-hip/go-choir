package versionfence_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/store"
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

func TestSharedContentRequiresPermanentSharedReaderEpoch(t *testing.T) {
	ctx := context.Background()
	if storeschema.SharedReaderEpoch <= storeschema.Version {
		t.Fatalf("SharedReaderEpoch = %d, Version = %d; must be distinct and above", storeschema.SharedReaderEpoch, storeschema.Version)
	}
	reg, err := versionfence.ProductionStoreRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if reg.Epoch != storeschema.ReaderEpoch() || reg.Epoch < storeschema.SharedReaderEpoch {
		t.Fatalf("registry epoch = %d, want reader epoch %d covering shared reader %d", reg.Epoch, storeschema.ReaderEpoch(), storeschema.SharedReaderEpoch)
	}

	storePath := filepath.Join(t.TempDir(), "state")
	s, err := store.OpenFresh(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnableTextureContentSharing(ctx); err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	statePath, workspace := s.StatePath(), s.TexturePath()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	floor, found, err := storeschema.ReadFloor(filepath.Join(workspace, storeschema.FloorFile))
	if err != nil || !found || floor.Version != storeschema.SharedReaderEpoch {
		t.Fatalf("shared activation floor = %+v found=%v err=%v, want %d", floor, found, err, storeschema.SharedReaderEpoch)
	}
	if err := versionfence.CheckStorePath(ctx, statePath, workspace, reg); err != nil {
		t.Fatalf("current reader refused shared store: %v", err)
	}
	if err := storeschema.CheckFloorForEpoch(workspace, storeschema.Version); err == nil {
		t.Fatalf("epoch-%d reader accepted shared floor %d", storeschema.Version, floor.Version)
	}

	// Even with the floor file gone, a reader that knows the content marker
	// but is below the shared-reader epoch must refuse it before reading data.
	if err := os.Remove(filepath.Join(workspace, storeschema.FloorFile)); err != nil {
		t.Fatal(err)
	}
	oldReg, err := versionfence.NewRegistry(storeschema.Version, []versionfence.KindSpec{
		{Kind: versionfence.StoreKind, Schema: versionfence.StoreSchemaV1, MinReaderEpoch: 1},
		{Kind: versionfence.StoreKind, Schema: versionfence.StoreSchemaV2, MinReaderEpoch: 2},
		{Kind: versionfence.ContentSharingKind, Schema: versionfence.ContentSharingSchema, MinReaderEpoch: storeschema.SharedReaderEpoch},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := versionfence.CheckStorePath(ctx, statePath, workspace, oldReg); !errors.Is(err, versionfence.ErrFutureSchema) {
		t.Fatalf("epoch-%d registry with shared marker = %v, want ErrFutureSchema", storeschema.Version, err)
	}

	required, err := versionfence.RequiredRestoreFloor(ctx, statePath, 0, reg)
	if err != nil || required != storeschema.SharedReaderEpoch {
		t.Fatalf("RequiredRestoreFloor(shared, 0) = %d err=%v, want %d", required, err, storeschema.SharedReaderEpoch)
	}
	required, err = versionfence.RequiredRestoreFloor(ctx, statePath, storeschema.Version, reg)
	if err != nil || required != storeschema.SharedReaderEpoch {
		t.Fatalf("RequiredRestoreFloor(shared, captured %d) = %d err=%v, want %d", storeschema.Version, required, err, storeschema.SharedReaderEpoch)
	}
	// Inline stores do not acquire the shared floor; a captured floor is carried.
	dir := t.TempDir()
	sealedPath, _, _ := makeBoundaryStore(t, dir)
	required, err = versionfence.RequiredRestoreFloor(ctx, sealedPath, 0, reg)
	if err != nil || required != 0 {
		t.Fatalf("RequiredRestoreFloor(inline, 0) = %d err=%v, want 0", required, err)
	}
	required, err = versionfence.RequiredRestoreFloor(ctx, sealedPath, storeschema.Version, reg)
	if err != nil || required != storeschema.Version {
		t.Fatalf("RequiredRestoreFloor(inline, captured %d) = %d err=%v", storeschema.Version, required, err)
	}
	// A captured floor above this reader refuses.
	if _, err := versionfence.RequiredRestoreFloor(ctx, sealedPath, storeschema.ReaderEpoch()+1, reg); !errors.Is(err, versionfence.ErrStoreEpoch) {
		t.Fatalf("RequiredRestoreFloor future captured = %v, want ErrStoreEpoch", err)
	}
}
