// Package storeschema is the single authority for the guest persistent
// store's schema epoch. internal/store writes the receipt in the sidecar
// directory beside the SQLite state file ("<base>.texture", kept from the
// Dolt era so the updater's path and the floor survive the migration) on Open; the updater reads it pre-mutation for the S2-d
// state-compat gate; the builder stamps it on release receipts. It is a
// leaf package so the updater daemon and host builder binaries need not
// link the embedded-Dolt engine.
package storeschema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Version is the persistent-store schema epoch of this build. It MUST be
// bumped whenever the runtime/texture/object-graph schema changes in a way
// that is not freely backward compatible for older binaries — new required
// columns, changed semantics, changed event encoding. A release declares
// the epoch it was built against (store_schema_version) and the oldest
// epoch it can migrate from (min_store_schema_version); the updater refuses
// before mutation when the persisted epoch falls outside that window. That
// is the pre-mutation fence for the failure the vm-3dc68688 crash-loop
// exposed — an August binary exec'ing against an October store.
//
// Epochs:
//   - 1: the unified Dolt workspace.
//   - 2: choir_events, run telemetry in its own table
//     (docs/archive/design/choir-event-table-f-c-2026-10-22.md, deploy 1). An older
//     binary ignores ProjectionOp.Table and calls the table unknown. The
//     epoch fences only the updater's Apply of a release that declares an
//     epoch: Apply refuses an epoch-1 release on an epoch-2 store. A CI
//     revert (deploy-refresh), a platform-follow offer that declares no epoch
//     and the updater's own restorePrior after a failed health probe reach
//     the older binary unfenced; its Open rewrites the receipt to 1. That
//     binary runs, but checkpoint publication is refused until a forward
//     deploy or the design's rollback recipe. The minimum epoch a release
//     migrates from stays 1: deploy 1 migrates an epoch-1 store by creating
//     the empty table.
//   - 3: the stream_seq lease
//     (docs/problems/stream-seq-high-water-mark-design-2026-10-23.md). An
//     object of kind choir.stream_seq_lease on the tape holds the highest
//     stream_seq the computer may hand out. An older binary ignores the row
//     and seeds by its own bounded read; it can allocate a number above the
//     lease and rewrites the receipt to 2. The receipt is therefore read by
//     Open before it is rewritten: a prior receipt below 3 (or absent on a
//     workspace that holds rows) writes the lease untrust marker first
//     (LeaseUntrustedFile), and a marked workspace seeds by the exact read of
//     the event history once. The epoch fences only the updater's Apply of a
//     release that declares one: Apply refuses an epoch-2 release on an
//     epoch-3 store. The epoch-3 release keeps min_store_schema_version at 2
//     or below.
//   - 4: the event index is windowed (internal/store/event_index_trim.go).
//     A finalized projection_batch_recorded row older than the trim boundary
//     is deleted from computer_event_index, deterministically from the head
//     sequence, so the content witness of a live store and of a replay agree.
//     An older binary keeps every such row, so its witness over a trimmed
//     index differs and its replay-completeness probe fails: the store floor
//     is raised to 4 before the first delete and an older binary refuses to
//     open the store. An older snapshot restored under this binary is
//     re-derived at Open (the catch-up trim), logged, not refused.
//   - 5: telemetry partitions (internal/store/telemetry_partition.go,
//     docs/design/one-tape-durability-2026-10-31.md section 6c). Ops stamped
//     "telemetry_partition" land in per-day SQLite files in the workspace's
//     telemetry directory, and a retire op covering a day retires the file.
//     An older binary projects a stamped op into og_objects, reads no
//     partition and retires none, so its replay and reads disagree with this
//     one: the floor is raised to 5 before the writer first stamps, and an
//     older binary refuses to open the store.
//   - 6: the header/body split (docs/design/store-header-body-split-2026-11-01.md).
//     og_objects and choir_events keep only their header columns; the bodies
//     live in og_bodies and choir_event_bodies, keyed by the header's
//     explicit rowid alias. The boot migrates an old-layout file into a new
//     file and swaps it in (internal/store/header_body_split.go), keeping the
//     old file as state.db.presplit until split-finalize. After the swap the
//     floor is raised to 6, and the file's store_meta.schema_version is 2, so
//     an older binary refuses the split store twice over. The rollback is a
//     manual recipe (scripts/rollback/header-body-split-rollback.sh): the
//     presplit file back, the floor rewritten to 5, the prior release.
//   - 7: object bodies inline on the tape, the reader
//     (docs/design/object-bodies-inline-on-the-tape-2026-11-15.md). An object
//     op may carry its body as raw JSON in "body_json", and a batch holding
//     one is version 3. A binary below 7 refuses a version 3 batch at
//     Validate (and would read the field as an empty body if it did not), so
//     the reader must carry an epoch above every binary that lacks it: a floor
//     of 7 then means exactly "a binary that reads this". This release reads
//     the form and writes no floor and no version 3 batch; the writer release
//     asserts floor 7 at every Open and Reopen. This release writes receipt 7
//     on every Open and writes no floor of 7 (older floors, up to 6, are
//     written as before). A binary at epoch 6 still boots a receipt-7 store,
//     because boot checks only the floor. The updater's Apply refuses a
//     release that declares an epoch below the persisted one
//     (checkStateCompatibility, "refusing stale binary"). The rollback is to
//     roll forward. A commit that lowers Version is not a supported rollback;
//     scripts/check-store-schema-floor.sh refuses one without a
//     Store-Floor-Override trailer when it is run, and it is not run by CI or
//     by the landing script today. For the writer release: the epoch does not prove
//     a layer has the reader (a release can declare no epoch), so the
//     writer's gate must check the binary.
const Version uint64 = 7

// SharedReaderEpoch is the permanent minimum reader epoch for a store that
// carries shared Texture content bodies (the explicit content_sharing marker
// and content-manifest references). It is distinct from Version because epoch
// 7 belongs to binaries that predate the shared-body reader: they parse a
// manifest reference as inline revision JSON. A shared store writes this floor
// before its marker, tables or first reference, so an epoch-7 binary refuses
// at CheckFloor before touching shared data. The constant never lowers; a
// restore must carry at least this floor into a restored workspace before the
// first shared reference is read. Version and the writer receipt stay 7 so
// ordinary inline stores keep their normal downgrade behaviour.
const SharedReaderEpoch uint64 = 8

// ReaderEpoch is the highest reader epoch this build understands: the general
// schema epoch and every permanent feature floor. Keep it above or equal to
// both; old binaries compare the floor against their compiled Version.
func ReaderEpoch() uint64 {
	if SharedReaderEpoch > Version {
		return SharedReaderEpoch
	}
	return Version
}

// File is the receipt filename inside the store's sidecar directory
// (deriveTextureWorkspacePath(StorePath)).
const File = "store-schema.json"

// Name is the receipt schema contract tag.
const Name = "choir-store-schema-v1"

// Receipt is the on-disk state-compat receipt. It lives inside the
// workspace so a quarantined/replaced store carries its own epoch and a
// fresh workspace starts absent (callers decide whether absent means
// unproven or epoch 0).
type Receipt struct {
	Schema  string `json:"schema"`
	Version uint64 `json:"version"`
}

// Write records the running build's store schema epoch inside
// workspacePath, atomically. It never lowers a newer receipt: a store a
// later binary opened keeps that binary's epoch, so the updater's check
// still sees it (review finding A on F-c deploy 1). A binary that predates
// this rule still lowers it; the floor (floor.go) is the fence for that.
func Write(workspacePath string) error {
	if existing, found, err := Read(filepath.Join(workspacePath, File)); err == nil && found && existing.Version > Version {
		return nil
	}
	raw, err := json.Marshal(Receipt{Schema: Name, Version: Version})
	if err != nil {
		return err
	}
	temporary := filepath.Join(workspacePath, ".store-schema.tmp")
	if err := os.WriteFile(temporary, raw, 0o644); err != nil {
		return fmt.Errorf("runtime store: write schema receipt: %w", err)
	}
	if err := os.Rename(temporary, filepath.Join(workspacePath, File)); err != nil {
		return fmt.Errorf("runtime store: publish schema receipt: %w", err)
	}
	return nil
}

// Read loads a persisted receipt. found=false means none exists — the store
// predates the contract or the workspace is fresh.
func Read(path string) (Receipt, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Receipt{}, false, nil
		}
		return Receipt{}, false, fmt.Errorf("read store schema receipt: %w", err)
	}
	var receipt Receipt
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&receipt); err != nil {
		return Receipt{}, false, fmt.Errorf("decode store schema receipt: %w", err)
	}
	return receipt, true, nil
}
