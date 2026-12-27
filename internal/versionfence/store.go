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
// store_meta.schema_version contract; the content-manifest marker names the
// explicit isolated content-sharing marker a store copy may carry.
const (
	StoreKind             = "choir.store"
	StoreSchemaV2         = "choir.guest-store.v2"
	ContentSharingKind    = "choir.content_manifest"
	ContentSharingSchema  = "choir.content-manifest-reference.v1"
	contentSharingMarker  = "texture_revision_manifests_v1"
	contentSharingStorage = "choir.content-manifest."
)

// ProductionStoreRegistry is the reader declaration for the current guest
// store: storeschema.Version is the reader/store epoch; a store marker is the
// store_meta schema version contract and a content-sharing marker is the
// explicit content-manifest reference schema.
func ProductionStoreRegistry() (*Registry, error) {
	return NewRegistry(storeschema.Version, []KindSpec{
		{Kind: StoreKind, Schema: StoreSchemaV2, MinReaderEpoch: 2},
		{Kind: ContentSharingKind, Schema: ContentSharingSchema, MinReaderEpoch: 1},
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

func readStoreMarkers(ctx context.Context, db *sql.DB) ([]KindMarker, error) {
	rows, err := db.QueryContext(ctx, `SELECT key, value FROM store_meta`)
	if err != nil {
		return nil, fmt.Errorf("%w: read store_meta: %v", ErrMalformed, err)
	}
	defer rows.Close()
	var schemaRaw, contentMarker string
	var haveSchema bool
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, fmt.Errorf("%w: scan store_meta: %v", ErrMalformed, err)
		}
		switch key {
		case "schema_version":
			schemaRaw, haveSchema = value, true
		case "content_sharing":
			contentMarker = value
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%w: iterate store_meta: %v", ErrMalformed, err)
	}
	if !haveSchema {
		return nil, fmt.Errorf("%w: store_meta schema_version marker is missing", ErrMalformed)
	}
	version, err := strconv.Atoi(strings.TrimSpace(schemaRaw))
	if err != nil || version <= 0 {
		return nil, fmt.Errorf("%w: store_meta schema_version %q is invalid", ErrMalformed, schemaRaw)
	}
	markers := []KindMarker{{
		Kind: StoreKind, Schema: fmt.Sprintf("choir.guest-store.v%d", version), Version: uint64(version),
	}}
	if contentMarker != "" {
		schema := contentSharingStorage + contentMarker
		if contentMarker == contentSharingMarker {
			schema = ContentSharingSchema
			for _, table := range []string{"content_blocks", "content_manifests"} {
				var name string
				err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name)
				if errors.Is(err, sql.ErrNoRows) {
					return nil, fmt.Errorf("%w: content sharing marker present but table %s is missing", ErrMalformed, table)
				}
				if err != nil {
					return nil, fmt.Errorf("%w: check content table %s: %v", ErrMalformed, table, err)
				}
			}
		}
		markers = append(markers, KindMarker{Kind: ContentSharingKind, Schema: schema, Version: 1})
	}
	return markers, nil
}

// StoreFenceFromStore reads the real store/workspace version state at an
// open, restore or reopen boundary: store_meta schema/enabled content-sharing
// markers from the SQLite state file, the persisted schema receipt epoch and
// the persisted store floor from the sidecar workspace (an absent receipt
// means the current store epoch, an absent floor means 0). A corrupt/missing
// marker is an error, never an empty compatible store.
func StoreFenceFromStore(ctx context.Context, statePath, workspacePath string) (StoreFence, error) {
	if strings.TrimSpace(statePath) == "" {
		return StoreFence{}, fmt.Errorf("%w: state path is required", ErrMalformed)
	}
	if strings.TrimSpace(workspacePath) == "" {
		workspacePath = WorkspaceForStatePath(statePath)
	}
	db, err := openReadOnly(ctx, statePath)
	if err != nil {
		return StoreFence{}, fmt.Errorf("%w: open state: %v", ErrMalformed, err)
	}
	defer db.Close()
	markers, err := readStoreMarkers(ctx, db)
	if err != nil {
		return StoreFence{}, err
	}
	epoch := storeschema.Version
	receipt, found, err := storeschema.Read(filepath.Join(workspacePath, storeschema.File))
	if err != nil {
		return StoreFence{}, fmt.Errorf("%w: read schema receipt: %v", ErrMalformed, err)
	}
	if found {
		if receipt.Schema != storeschema.Name || receipt.Version == 0 {
			return StoreFence{}, fmt.Errorf("%w: invalid schema receipt %+v", ErrMalformed, receipt)
		}
		epoch = receipt.Version
	}
	floorVersion := uint64(0)
	floor, found, err := storeschema.ReadFloor(filepath.Join(workspacePath, storeschema.FloorFile))
	if err != nil {
		return StoreFence{}, fmt.Errorf("%w: read store floor: %v", ErrMalformed, err)
	}
	if found {
		floorVersion = floor.Version
	}
	return StoreFence{Epoch: epoch, Floor: floorVersion, Markers: markers}, nil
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

// CheckRestorePath verifies a real isolated restore: the manifest is read
// from the restored store and checked against the exact expected snapshot
// reference, epoch, floor and kind markers before any replay.
func CheckRestorePath(ctx context.Context, statePath, workspacePath, snapshotID string, expected SnapshotRef, r *Registry) error {
	manifest, _, err := RestoreManifestFromStore(ctx, statePath, workspacePath, snapshotID)
	if err != nil {
		return err
	}
	return r.CheckRestore(manifest, expected)
}
