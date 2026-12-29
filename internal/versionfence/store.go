package versionfence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/yusefmosiah/go-choir/internal/storeschema"
)

// Real production-store marker kinds. The store marker names the
// store_meta.schema_version contract (v1 is the migratable pre-split schema,
// v2 the current split schema); the content-manifest marker names the
// explicit isolated content-sharing marker a store copy may carry.
const (
	StoreKind             = "choir.store"
	StoreSchemaV1         = "choir.guest-store.v1"
	StoreSchemaV2         = "choir.guest-store.v2"
	ContentSharingKind    = "choir.content_manifest"
	ContentSharingSchema  = "choir.content-manifest-reference.v1"
	contentSharingMarker  = "texture_revision_manifests_v1"
	contentSharingStorage = "choir.content-manifest."
)

// ProductionStoreRegistry is the reader declaration for the current guest
// store: storeschema.ReaderEpoch() is the highest reader epoch this build
// understands (general schema Version plus permanent feature floors); a store
// marker is the store_meta schema version contract (v1 legacy pre-split is
// migratable, v2 is current) and a content-sharing marker is the explicit
// content-manifest reference schema, which requires the permanent shared
// reader epoch above every pre-shared binary.
func ProductionStoreRegistry() (*Registry, error) {
	return NewRegistry(storeschema.ReaderEpoch(), []KindSpec{
		{Kind: StoreKind, Schema: StoreSchemaV1, MinReaderEpoch: 1},
		{Kind: StoreKind, Schema: StoreSchemaV2, MinReaderEpoch: 2},
		{Kind: ContentSharingKind, Schema: ContentSharingSchema, MinReaderEpoch: storeschema.SharedReaderEpoch},
	})
}

// WorkspaceForStatePath is the sidecar directory store.Open uses for a state
// file path (the legacy "<base>.texture" name beside state.db).
func WorkspaceForStatePath(statePath string) string {
	trimmed := strings.TrimSuffix(statePath, filepath.Ext(statePath))
	if trimmed == "" {
		trimmed = statePath
	}
	return trimmed + ".texture"
}

// StatePathForWorkspace is the state.db path beside a sidecar workspace
// directory (<dir>/<base>.texture -> <dir>/state.db). It derives the state
// path from the workspace layout the updater and store share.
func StatePathForWorkspace(workspacePath string) string {
	cleaned := filepath.Clean(workspacePath)
	return filepath.Join(filepath.Dir(cleaned), "state.db")
}

func openReadOnly(ctx context.Context, statePath string) (*sql.DB, error) {
	abs, err := filepath.Abs(statePath)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: abs}
	q := u.Query()
	q.Set("mode", "ro")
	q.Set("_pragma", "query_only(1)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// StoreReader is an open connection or read transaction over one store.
type StoreReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// ReadStoreMarkers reads the same markers for path-based and VFS readers.
// The returned bool identifies a genesis store. Callers must still check
// the markers and captured floor against the reader registry.
func ReadStoreMarkers(ctx context.Context, db StoreReader) ([]KindMarker, bool, error) {
	var hasMeta int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'store_meta'`).Scan(&hasMeta); err != nil {
		return nil, false, fmt.Errorf("%w: inspect store_meta: %v", ErrMalformed, err)
	}
	if hasMeta == 0 {
		legacy, legacyErr := legacyPresplitStore(ctx, db)
		if legacyErr != nil {
			return nil, false, fmt.Errorf("%w: inspect legacy store layout: %v", ErrMalformed, legacyErr)
		}
		if legacy {
			return []KindMarker{{Kind: StoreKind, Schema: StoreSchemaV1, Version: 1}}, false, nil
		}
		var known int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN ('og_objects','choir_events','events','content_blocks','content_manifests','computer_event_projection_heads')`).Scan(&known); err != nil {
			return nil, false, fmt.Errorf("%w: inspect store tables: %v", ErrMalformed, err)
		}
		if known > 0 {
			return nil, false, fmt.Errorf("%w: store_meta table is missing beside existing store tables", ErrMalformed)
		}
		// A non-empty seed file before bootstrap (for example auto_vacuum seed
		// metadata) has no store_meta yet: genesis, with only workspace bounds.
		return nil, true, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT key, value FROM store_meta`)
	if err != nil {
		return nil, false, fmt.Errorf("%w: read store_meta: %v", ErrMalformed, err)
	}
	defer rows.Close()
	var schemaRaw, contentMarker string
	var haveSchema, haveContent bool
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, false, fmt.Errorf("%w: scan store_meta: %v", ErrMalformed, err)
		}
		switch key {
		case "schema_version":
			schemaRaw, haveSchema = value, true
		case "content_sharing":
			contentMarker, haveContent = value, true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("%w: iterate store_meta: %v", ErrMalformed, err)
	}
	var markers []KindMarker
	if !haveSchema {
		legacy, legacyErr := legacyPresplitStore(ctx, db)
		if legacyErr != nil {
			return nil, false, fmt.Errorf("%w: inspect legacy store layout: %v", ErrMalformed, legacyErr)
		}
		if !legacy {
			return nil, false, fmt.Errorf("%w: store_meta schema_version marker is missing", ErrMalformed)
		}
		// The frozen pre-split schema (old body columns, no schema_version
		// row) is the legacy migratable v1 store; the split migration writes
		// schema_version 2 and the floor.
		markers = append(markers, KindMarker{Kind: StoreKind, Schema: StoreSchemaV1, Version: 1})
	} else {
		version, err := strconv.Atoi(strings.TrimSpace(schemaRaw))
		if err != nil || version <= 0 {
			return nil, false, fmt.Errorf("%w: store_meta schema_version %q is invalid", ErrMalformed, schemaRaw)
		}
		markers = append(markers, KindMarker{
			Kind: StoreKind, Schema: fmt.Sprintf("choir.guest-store.v%d", version), Version: uint64(version),
		})
	}
	if haveContent {
		if strings.TrimSpace(contentMarker) == "" {
			return nil, false, fmt.Errorf("%w: store_meta content_sharing marker is empty", ErrMalformed)
		}
		schema := contentSharingStorage + contentMarker
		if contentMarker == contentSharingMarker {
			schema = ContentSharingSchema
			for _, table := range []string{"content_blocks", "content_manifests"} {
				var name string
				err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name)
				if errors.Is(err, sql.ErrNoRows) {
					return nil, false, fmt.Errorf("%w: content sharing marker present but table %s is missing", ErrMalformed, table)
				}
				if err != nil {
					return nil, false, fmt.Errorf("%w: check content table %s: %v", ErrMalformed, table, err)
				}
			}
		}
		markers = append(markers, KindMarker{Kind: ContentSharingKind, Schema: schema, Version: 1})
	}
	return markers, false, nil
}

func legacyPresplitStore(ctx context.Context, db StoreReader) (bool, error) {
	for _, table := range []string{"og_objects", "choir_events"} {
		var count int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = 'body'`, table).Scan(&count); err != nil {
			return false, err
		}
		if count > 0 {
			return true, nil
		}
	}
	return false, nil
}

func storeMarkersFromPath(ctx context.Context, statePath string) ([]KindMarker, bool, error) {
	if strings.TrimSpace(statePath) == "" {
		return nil, false, fmt.Errorf("%w: state path is required", ErrMalformed)
	}
	db, err := openReadOnly(ctx, statePath)
	if err != nil {
		return nil, false, fmt.Errorf("%w: open state: %v", ErrMalformed, err)
	}
	defer db.Close()
	return ReadStoreMarkers(ctx, db)
}

func readWorkspaceBounds(workspacePath string) (epoch, floorVersion uint64, err error) {
	if strings.TrimSpace(workspacePath) == "" {
		return 0, 0, nil
	}
	receipt, found, err := storeschema.Read(filepath.Join(workspacePath, storeschema.File))
	if err != nil {
		return 0, 0, fmt.Errorf("%w: read schema receipt: %v", ErrMalformed, err)
	}
	if found {
		if receipt.Schema != storeschema.Name || receipt.Version == 0 {
			return 0, 0, fmt.Errorf("%w: invalid schema receipt %+v", ErrMalformed, receipt)
		}
		epoch = receipt.Version
	}
	floor, found, err := storeschema.ReadFloor(filepath.Join(workspacePath, storeschema.FloorFile))
	if err != nil {
		return 0, 0, fmt.Errorf("%w: read store floor: %v", ErrMalformed, err)
	}
	if found {
		floorVersion = floor.Version
	}
	return epoch, floorVersion, nil
}

// RequiredRestoreFloor returns the minimum workspace floor a restored store
// must carry before it is opened: the greater of the snapshot's captured floor
// and the feature floors required by markers that demand a reader epoch above
// the general storeschema.Version (currently the shared-body content marker).
// Inline stores do not acquire the shared floor; a captured floor is carried
// unchanged. It reads the sealed state file read-only and refuses malformed,
// unknown, future markers or a captured floor above this reader.
func RequiredRestoreFloor(ctx context.Context, statePath string, capturedFloor uint64, r *Registry) (uint64, error) {
	if r == nil {
		return 0, fmt.Errorf("%w: nil registry", ErrMalformed)
	}
	if capturedFloor > r.Epoch {
		return 0, fmt.Errorf("%w: captured floor %d is above reader epoch %d", ErrStoreEpoch, capturedFloor, r.Epoch)
	}
	markers, _, err := storeMarkersFromPath(ctx, statePath)
	if err != nil {
		return 0, err
	}
	if err := r.CheckMarkers(markers, nil); err != nil {
		return 0, err
	}
	return r.requiredFloor(markers, capturedFloor)
}

// RequiredMarkerFloor validates the store and returns the floor imposed by
// its markers alone, without reopening SQLite. Callers must also enforce
// the workspace floor, which can be raised before a feature is activated.
func (r *Registry) RequiredMarkerFloor(f StoreFence) (uint64, error) {
	if err := r.CheckStore(f); err != nil {
		return 0, err
	}
	return r.requiredFloor(f.Markers, 0)
}

func (r *Registry) requiredFloor(markers []KindMarker, floor uint64) (uint64, error) {
	for _, marker := range markers {
		for _, spec := range r.kinds[marker.Kind] {
			if spec.Schema != marker.Schema {
				continue
			}
			if spec.MinReaderEpoch > storeschema.Version && spec.MinReaderEpoch > floor {
				floor = spec.MinReaderEpoch
			}
		}
	}
	if floor > r.Epoch {
		return 0, fmt.Errorf("%w: required floor %d is above reader epoch %d", ErrStoreEpoch, floor, r.Epoch)
	}
	return floor, nil
}

// StoreFenceFromStore reads the real store/workspace version state at an
// open, restore or reopen boundary: store_meta schema/enabled content-sharing
// markers from the SQLite state file, the persisted schema receipt epoch and
// the persisted store floor from the sidecar workspace. An absent receipt is
// epoch 0 (a legacy workspace before the receipt contract, not the reader's
// current epoch); an absent floor is 0. A corrupt/missing marker is an error,
// never an empty compatible store.
func StoreFenceFromStore(ctx context.Context, statePath, workspacePath string) (StoreFence, error) {
	if strings.TrimSpace(workspacePath) == "" {
		workspacePath = WorkspaceForStatePath(statePath)
	}
	markers, genesis, err := storeMarkersFromPath(ctx, statePath)
	if err != nil {
		return StoreFence{}, err
	}
	epoch, floorVersion, err := readWorkspaceBounds(workspacePath)
	if err != nil {
		return StoreFence{}, err
	}
	return StoreFence{Epoch: epoch, Floor: floorVersion, Markers: markers, Genesis: genesis}, nil
}

// CheckWorkspacePath checks only the workspace receipt and floor (for a
// boundary where the state file is not present yet, such as a boot snapshot
// restore into a missing disk). Absent files are epoch 0/floor 0; malformed or
// future bounds refuse.
func CheckWorkspacePath(ctx context.Context, workspacePath string, r *Registry) error {
	_ = ctx
	if r == nil {
		return fmt.Errorf("%w: nil registry", ErrMalformed)
	}
	epoch, floor, err := readWorkspaceBounds(workspacePath)
	if err != nil {
		return err
	}
	if epoch > r.Epoch {
		return fmt.Errorf("%w: store writer receipt epoch %d is above reader epoch %d", ErrStoreEpoch, epoch, r.Epoch)
	}
	if floor > r.Epoch {
		return fmt.Errorf("%w: store floor %d is above reader epoch %d", ErrStoreEpoch, floor, r.Epoch)
	}
	return nil
}

// SnapshotRefFromStore reads the exact projection head a real store carries
// (single computer_event_projection_heads row) into a restore snapshot
// reference. A missing, ambiguous or incomplete head is refused.
func SnapshotRefFromStore(ctx context.Context, statePath, snapshotID string) (SnapshotRef, error) {
	if strings.TrimSpace(statePath) == "" {
		return SnapshotRef{}, fmt.Errorf("%w: state path is required", ErrRestoreIdentity)
	}
	db, err := openReadOnly(ctx, statePath)
	if err != nil {
		return SnapshotRef{}, fmt.Errorf("%w: open state: %v", ErrRestoreIdentity, err)
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT computer_id, canonical_event_head, sequence FROM computer_event_projection_heads ORDER BY computer_id`)
	if err != nil {
		return SnapshotRef{}, fmt.Errorf("%w: read projection head: %v", ErrRestoreIdentity, err)
	}
	defer rows.Close()
	var refs []SnapshotRef
	for rows.Next() {
		var computer, head string
		var seq uint64
		if err := rows.Scan(&computer, &head, &seq); err != nil {
			return SnapshotRef{}, fmt.Errorf("%w: scan projection head: %v", ErrRestoreIdentity, err)
		}
		refs = append(refs, SnapshotRef{SnapshotID: snapshotID, ComputerID: computer, CanonicalHead: head, Sequence: seq})
	}
	if err := rows.Err(); err != nil {
		return SnapshotRef{}, fmt.Errorf("%w: iterate projection head: %v", ErrRestoreIdentity, err)
	}
	if len(refs) == 0 {
		return SnapshotRef{}, fmt.Errorf("%w: no head row: expected exactly one projection head, found 0", ErrRestoreIdentity)
	}
	if len(refs) != 1 {
		return SnapshotRef{}, fmt.Errorf("%w: expected exactly one projection head, found %d", ErrRestoreIdentity, len(refs))
	}
	ref := refs[0]
	if err := ref.Validate(); err != nil {
		return SnapshotRef{}, fmt.Errorf("%w: %v", ErrRestoreIdentity, err)
	}
	return ref, nil
}

// RestoreManifestFromStore reads the full restore manifest from a real store
// and workspace: exact snapshot identity/head, epoch, floor and kind markers.
func RestoreManifestFromStore(ctx context.Context, statePath, workspacePath, snapshotID string) (RestoreManifest, SnapshotRef, error) {
	fence, err := StoreFenceFromStore(ctx, statePath, workspacePath)
	if err != nil {
		return RestoreManifest{}, SnapshotRef{}, err
	}
	ref, err := SnapshotRefFromStore(ctx, statePath, snapshotID)
	if err != nil {
		return RestoreManifest{}, SnapshotRef{}, err
	}
	manifest := RestoreManifest{Snapshot: ref, Epoch: fence.Epoch, Floor: fence.Floor, Markers: fence.Markers}
	return manifest, ref, nil
}

// CheckStorePath verifies the real store at statePath against r before it is
// opened/reopened. It reads only the sealed state file and sidecar receipt,
// floor and markers; it does not open the store for writing.
func CheckStorePath(ctx context.Context, statePath, workspacePath string, r *Registry) error {
	fence, err := StoreFenceFromStore(ctx, statePath, workspacePath)
	if err != nil {
		return err
	}
	return r.CheckStore(fence)
}

// CheckRestoreStorePath verifies a real isolated restore with an additional
// lower bound (for example the store floor captured in a snapshot record):
// the manifest is read from the restored store and checked against the exact
// expected snapshot reference, epoch, floor and kind markers before any
// replay. An empty workspacePath means no sidecar receipt/floor is available.
func CheckRestoreStorePath(ctx context.Context, statePath, workspacePath, snapshotID string, expected SnapshotRef, extraFloor uint64, r *Registry) error {
	if r == nil {
		return fmt.Errorf("%w: nil registry", ErrMalformed)
	}
	markers, genesis, err := storeMarkersFromPath(ctx, statePath)
	if err != nil {
		return err
	}
	epoch, floor, err := readWorkspaceBounds(workspacePath)
	if err != nil {
		return err
	}
	if extraFloor > floor {
		floor = extraFloor
	}
	ref, err := SnapshotRefFromStore(ctx, statePath, snapshotID)
	if err != nil {
		return err
	}
	manifest := RestoreManifest{Snapshot: ref, Epoch: epoch, Floor: floor, Markers: markers}
	if genesis {
		if floor > r.Epoch {
			return fmt.Errorf("%w: restore floor %d is above reader epoch %d", ErrStoreEpoch, floor, r.Epoch)
		}
		if epoch > r.Epoch {
			return fmt.Errorf("%w: restore writer receipt epoch %d is above reader epoch %d", ErrStoreEpoch, epoch, r.Epoch)
		}
	}
	return r.CheckRestore(manifest, expected)
}

// CheckRestoreMarkersPath checks the store markers, workspace bounds and an
// extra floor bound without requiring a projection-head row (an empty-store
// snapshot). Callers verify the file carries no head of its own.
func CheckRestoreMarkersPath(ctx context.Context, statePath, workspacePath string, extraFloor uint64, r *Registry) error {
	if r == nil {
		return fmt.Errorf("%w: nil registry", ErrMalformed)
	}
	markers, genesis, err := storeMarkersFromPath(ctx, statePath)
	if err != nil {
		return err
	}
	epoch, floor, err := readWorkspaceBounds(workspacePath)
	if err != nil {
		return err
	}
	if extraFloor > floor {
		floor = extraFloor
	}
	return r.CheckStore(StoreFence{Epoch: epoch, Floor: floor, Markers: markers, Genesis: genesis})
}

// CheckRestorePath verifies a real isolated restore: the manifest is read
// from the restored store and checked against the exact expected snapshot
// reference, epoch, floor and kind markers before any replay.
func CheckRestorePath(ctx context.Context, statePath, workspacePath, snapshotID string, expected SnapshotRef, r *Registry) error {
	if strings.TrimSpace(workspacePath) == "" {
		workspacePath = WorkspaceForStatePath(statePath)
	}
	return CheckRestoreStorePath(ctx, statePath, workspacePath, snapshotID, expected, 0, r)
}
