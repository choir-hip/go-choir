package versionfence

import (
	"errors"
	"testing"
)

// Failure list, written before implementation:
//   - read an unknown kind marker as empty instead of refusing;
//   - let an older reader open a store or marker from a newer epoch/schema;
//   - accept a restore that omits snapshot identity/head or names another head;
//   - treat a missing marker set as an empty compatible store.

func testRegistry(t *testing.T, epoch uint64) *Registry {
	t.Helper()
	r, err := NewRegistry(epoch, []KindSpec{
		{Kind: "choir.event", Schema: "choir.event.v2", MinReaderEpoch: 2},
		{Kind: "choir.texture_revision", Schema: "choir.texture_revision.v2", MinReaderEpoch: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestFenceRefusesUnknownAndFutureKindsAndEpochs(t *testing.T) {
	r2 := testRegistry(t, 2)
	valid := KindMarker{Kind: "choir.event", Schema: "choir.event.v2", Version: 2}
	if err := r2.CheckMarker(valid); err != nil {
		t.Fatalf("valid marker refused: %v", err)
	}
	if err := r2.CheckMarker(KindMarker{Kind: "choir.unknown", Schema: "x", Version: 1}); !errors.Is(err, ErrUnknownKind) {
		t.Fatalf("unknown kind = %v", err)
	}
	if err := r2.CheckMarker(KindMarker{Kind: "choir.event", Schema: "choir.event.v3", Version: 2}); !errors.Is(err, ErrUnknownSchema) {
		t.Fatalf("unknown schema = %v", err)
	}
	// An older reader refuses a marker requiring epoch 2.
	r1 := testRegistry(t, 1)
	if err := r1.CheckMarker(valid); !errors.Is(err, ErrFutureSchema) {
		t.Fatalf("older reader marker = %v", err)
	}
	// Marker version above reader epoch is refused.
	if err := testRegistry(t, 3).CheckMarker(KindMarker{Kind: "choir.event", Schema: "choir.event.v2", Version: 5}); !errors.Is(err, ErrFutureSchema) {
		t.Fatalf("future marker version = %v", err)
	}
	// Store fence: floor above reader, mismatched epoch, empty marker set.
	if err := r2.CheckStore(StoreFence{Epoch: 2, Floor: 3, Markers: []KindMarker{valid}}); !errors.Is(err, ErrStoreEpoch) {
		t.Fatalf("floor above reader = %v", err)
	}
	if err := r2.CheckStore(StoreFence{Epoch: 3, Floor: 2, Markers: []KindMarker{valid}}); !errors.Is(err, ErrStoreEpoch) {
		t.Fatalf("mismatched epoch = %v", err)
	}
	if err := r2.CheckStore(StoreFence{Epoch: 2, Floor: 2, Markers: nil}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("empty marker set = %v", err)
	}
	if err := r2.CheckStore(StoreFence{Epoch: 2, Floor: 2, Markers: []KindMarker{valid}}); err != nil {
		t.Fatalf("valid store fence refused: %v", err)
	}
	// A required marker missing is refused.
	if err := r2.CheckMarkers([]KindMarker{valid}, []string{"choir.event", "choir.texture_revision"}); !errors.Is(err, ErrUnknownKind) {
		t.Fatalf("missing required marker = %v", err)
	}
}

func TestRestoreFenceNeedsExactSnapshotIdentityHeadAndMarkers(t *testing.T) {
	r := testRegistry(t, 2)
	expected := SnapshotRef{SnapshotID: "snap-20261227", ComputerID: "computer-1", CanonicalHead: "head-abc", Sequence: 42}
	manifest := RestoreManifest{
		Snapshot: expected, Epoch: 2, Floor: 2,
		Markers: []KindMarker{{Kind: "choir.event", Schema: "choir.event.v2", Version: 2}},
	}
	if err := r.CheckRestore(manifest, expected); err != nil {
		t.Fatalf("valid restore refused: %v", err)
	}
	// Missing snapshot id/head/sequence/computer is refused.
	for _, bad := range []SnapshotRef{
		{ComputerID: "computer-1", CanonicalHead: "head-abc", Sequence: 42},
		{SnapshotID: "snap-20261227", ComputerID: "computer-1", Sequence: 42},
		{SnapshotID: "snap-20261227", ComputerID: "computer-1", CanonicalHead: "head-abc"},
		{SnapshotID: "snap-20261227", CanonicalHead: "head-abc", Sequence: 42},
	} {
		m := manifest
		m.Snapshot = bad
		if err := r.CheckRestore(m, bad); !errors.Is(err, ErrRestoreIdentity) {
			t.Fatalf("incomplete snapshot %+v = %v", bad, err)
		}
	}
	// Wrong identity.
	m := manifest
	m.Snapshot.SnapshotID = "other-snap"
	if err := r.CheckRestore(m, expected); !errors.Is(err, ErrRestoreIdentity) {
		t.Fatalf("wrong snapshot id = %v", err)
	}
	m = manifest
	m.Snapshot.ComputerID = "computer-2"
	if err := r.CheckRestore(m, expected); !errors.Is(err, ErrRestoreIdentity) {
		t.Fatalf("wrong computer = %v", err)
	}
	// Wrong head or sequence.
	m = manifest
	m.Snapshot.CanonicalHead = "other-head"
	if err := r.CheckRestore(m, expected); !errors.Is(err, ErrRestoreHead) {
		t.Fatalf("wrong head = %v", err)
	}
	m = manifest
	m.Snapshot.Sequence = 41
	if err := r.CheckRestore(m, expected); !errors.Is(err, ErrRestoreHead) {
		t.Fatalf("wrong sequence = %v", err)
	}
	// Unknown marker kind in restore is refused before replay.
	m = manifest
	m.Markers = append(append([]KindMarker(nil), manifest.Markers...), KindMarker{Kind: "choir.future", Schema: "future.v1", Version: 1})
	if err := r.CheckRestore(m, expected); !errors.Is(err, ErrUnknownKind) {
		t.Fatalf("unknown restore marker = %v", err)
	}
	// Future store floor in restore refused.
	m = manifest
	m.Floor = 4
	if err := r.CheckRestore(m, expected); !errors.Is(err, ErrStoreEpoch) {
		t.Fatalf("future restore floor = %v", err)
	}
	// Empty markers refused.
	m = manifest
	m.Markers = nil
	if err := r.CheckRestore(m, expected); !errors.Is(err, ErrMalformed) {
		t.Fatalf("empty restore markers = %v", err)
	}
}
