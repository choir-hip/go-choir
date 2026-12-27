package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/contentmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

const (
	contentSharingMetaKey   = "content_sharing"
	contentSharingTextureV1 = "texture_revision_manifests_v1"
)

// ContentSharingReport summarizes one explicit isolated activation/migration.
// It never claims a tape rewrite or a live deployment.
type ContentSharingReport struct {
	SchemaVersion          string `json:"schema_version"`
	RevisionsScanned       int    `json:"revisions_scanned"`
	RevisionsMigrated      int    `json:"revisions_migrated"`
	RevisionsAlreadyShared int    `json:"revisions_already_shared"`
	ManifestsWritten       int    `json:"manifests_written"`
	BlocksWritten          int    `json:"blocks_written"`
	BlocksShared           int    `json:"blocks_shared"`
	OriginalBodyBytes      int64  `json:"original_body_bytes"`
	StoredReferenceBytes   int64  `json:"stored_reference_bytes"`
}

// textureContentSharingTestHook, when set by tests, runs inside the write
// transaction after a manifest is stored and before the object body update.
// Returning an error must roll the entire transaction back.
var textureContentSharingTestHook func(stage, canonicalID string) error

type textureContentBodyCodec struct{}

func revisionBodySHA256(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func revisionManifestKey(canonicalID, bodySHA256 string) string {
	return canonicalID + "/" + bodySHA256
}

func (textureContentBodyCodec) EncodeBody(ctx context.Context, tx objectgraph.BodyTx, obj objectgraph.Object) ([]byte, error) {
	if obj.ObjectKind != ogKindTexRev || len(obj.Body) == 0 || contentmanifest.IsReference(obj.Body) {
		return obj.Body, nil
	}
	ref, _, err := encodeTextureRevisionBody(ctx, tx, obj, obj.Body)
	return ref, err
}

func (textureContentBodyCodec) DecodeBody(ctx context.Context, q objectgraph.BodyQueryer, obj objectgraph.Object, stored []byte) ([]byte, error) {
	if obj.ObjectKind != ogKindTexRev {
		return stored, nil
	}
	return decodeStoredRevisionBody(ctx, q, obj, stored)
}

func encodeTextureRevisionBody(ctx context.Context, tx contentmanifest.SQLRunner, obj objectgraph.Object, body []byte) ([]byte, contentmanifest.PutStats, error) {
	var stats contentmanifest.PutStats
	if len(body) == 0 {
		return nil, stats, fmt.Errorf("content manifest: empty revision body for %s", obj.CanonicalID)
	}
	if obj.OwnerID == "" || obj.CanonicalID == "" {
		return nil, stats, fmt.Errorf("content manifest: revision scope is incomplete")
	}
	bodySHA := revisionBodySHA256(body)
	manifestKey := revisionManifestKey(obj.CanonicalID, bodySHA)
	blocks := contentmanifest.SplitRevisionBody(body)
	m, stats, err := contentmanifest.SQLPutManifestStats(ctx, tx, obj.OwnerID, obj.ComputerID, manifestKey, bodySHA, blocks)
	if err != nil {
		return nil, stats, err
	}
	if textureContentSharingTestHook != nil {
		if err := textureContentSharingTestHook("after_manifest", obj.CanonicalID); err != nil {
			return nil, stats, err
		}
	}
	ref := contentmanifest.Reference{
		Schema:         contentmanifest.ReferenceSchema,
		OwnerID:        obj.OwnerID,
		ComputerID:     obj.ComputerID,
		ManifestKey:    manifestKey,
		ManifestDigest: m.Digest,
		BodySHA256:     bodySHA,
		TotalBytes:     int64(len(body)),
	}
	raw, err := ref.Encode()
	if err != nil {
		return nil, stats, err
	}
	return raw, stats, nil
}

func decodeStoredRevisionBody(ctx context.Context, q contentmanifest.SQLReader, obj objectgraph.Object, stored []byte) ([]byte, error) {
	ref, found, err := contentmanifest.DecodeReference(stored)
	if err != nil {
		return nil, err
	}
	if !found {
		return stored, nil
	}
	if ref.OwnerID != obj.OwnerID || ref.ComputerID != obj.ComputerID ||
		ref.ManifestKey != revisionManifestKey(obj.CanonicalID, ref.BodySHA256) {
		return nil, fmt.Errorf("%w: reference scope disagrees with object %s", contentmanifest.ErrCorrupt, obj.CanonicalID)
	}
	manifest, body, err := contentmanifest.SQLReconstruct(ctx, q, ref.OwnerID, ref.ComputerID, ref.ManifestKey, ref.ManifestDigest, ref.BodySHA256)
	if err != nil {
		return nil, err
	}
	if int64(len(body)) != ref.TotalBytes || manifest.TotalBytes != ref.TotalBytes {
		return nil, fmt.Errorf("%w: reconstructed length mismatch for %s", contentmanifest.ErrCorrupt, obj.CanonicalID)
	}
	if obj.ContentHash != "" {
		if got := objectgraph.ContentHash(obj.ObjectKind, body, obj.Metadata); got != obj.ContentHash {
			return nil, fmt.Errorf("%w: reconstructed content hash mismatch for %s", contentmanifest.ErrCorrupt, obj.CanonicalID)
		}
	}
	return body, nil
}

func decodeStoredRevisionObjectBody(ctx context.Context, q contentmanifest.SQLReader, obj objectgraph.Object) (objectgraph.Object, error) {
	body, err := decodeStoredRevisionBody(ctx, q, obj, obj.Body)
	if err != nil {
		return objectgraph.Object{}, err
	}
	obj.Body = body
	return obj, nil
}

func (s *Store) setContentCodec(codec objectgraph.BodyCodec) {
	if s == nil {
		return
	}
	s.contentCodecMu.Lock()
	s.contentCodec = codec
	s.contentCodecMu.Unlock()
	if s.ogStore != nil {
		s.ogStore.SetBodyCodec(codec)
	}
	if s.ogReadStore != nil {
		s.ogReadStore.SetBodyCodec(codec)
	}
}

func (s *Store) objectBodyCodec() objectgraph.BodyCodec {
	if s == nil {
		return nil
	}
	s.contentCodecMu.RLock()
	defer s.contentCodecMu.RUnlock()
	return s.contentCodec
}

// TextureContentSharingEnabled reports whether this store copy carries the
// explicit isolated content-sharing marker.
func (s *Store) TextureContentSharingEnabled() bool {
	if s == nil || s.db == nil {
		return false
	}
	var value string
	if err := s.db.QueryRowContext(context.Background(), `SELECT value FROM store_meta WHERE key = ?`, contentSharingMetaKey).Scan(&value); err != nil {
		return false
	}
	return value == contentSharingTextureV1
}

// installContentCodecIfConfigured activates the body codec only when a copy
// already carries the explicit marker written by EnableTextureContentSharing.
// An ordinary production Open never has the marker and stays inline.
func (s *Store) installContentCodecIfConfigured(ctx context.Context) error {
	if s == nil || s.db == nil {
		return nil
	}
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM store_meta WHERE key = ?`, contentSharingMetaKey).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("content sharing: read marker: %w", err)
	}
	if value != contentSharingTextureV1 {
		return fmt.Errorf("content sharing: unknown marker %q", value)
	}
	for _, table := range []string{"content_blocks", "content_manifests"} {
		var name string
		if err := s.db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name); err != nil {
			return fmt.Errorf("content sharing: marker present but table %s missing: %w", table, err)
		}
	}
	s.setContentCodec(textureContentBodyCodec{})
	return nil
}

// EnableTextureContentSharing is the explicit isolated-activation entry point
// (tests and a future reviewed migration only; production boot never calls
// it). It creates the guest content tables, marks the store, installs the
// codec for subsequent writes/replay, and rewrites existing inline canonical
// Texture revision row bodies to verified references to shared immutable
// blocks. Every row rewrite is one transaction: an interruption leaves
// earlier rows migrated and later rows inline, both readable, and a retry
// completes idempotently. The canonical tape and object headers/content
// hashes are never changed.
func (s *Store) EnableTextureContentSharing(ctx context.Context) (ContentSharingReport, error) {
	report := ContentSharingReport{SchemaVersion: contentSharingTextureV1}
	if s == nil || s.db == nil {
		return report, fmt.Errorf("content sharing: nil store")
	}
	if err := contentmanifest.EnsureSQLSchema(ctx, s.db); err != nil {
		return report, err
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO store_meta (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		contentSharingMetaKey, contentSharingTextureV1); err != nil {
		return report, fmt.Errorf("content sharing: write marker: %w", err)
	}
	s.setContentCodec(textureContentBodyCodec{})

	cursor := ""
	for {
		type row struct {
			canonicalID, ownerID, computerID, contentHash, metadata string
			objID                                                   int64
			body                                                    []byte
		}
		rows, err := s.reader().QueryContext(ctx, `
			SELECT h.canonical_id, h.owner_id, h.computer_id, h.content_hash, CAST(h.metadata AS TEXT), h.obj_id, b.body
			FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id
			WHERE h.object_kind = 'choir.texture_revision' AND h.canonical_id > ?
			ORDER BY h.canonical_id LIMIT 200`, cursor)
		if err != nil {
			return report, fmt.Errorf("content sharing: scan revisions: %w", err)
		}
		batch := make([]row, 0, 200)
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.canonicalID, &r.ownerID, &r.computerID, &r.contentHash, &r.metadata, &r.objID, &r.body); err != nil {
				rows.Close()
				return report, fmt.Errorf("content sharing: scan revision row: %w", err)
			}
			batch = append(batch, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return report, fmt.Errorf("content sharing: iterate revisions: %w", err)
		}
		rows.Close()
		if len(batch) == 0 {
			break
		}
		for _, r := range batch {
			cursor = r.canonicalID
			report.RevisionsScanned++
			report.OriginalBodyBytes += int64(len(r.body))
			if contentmanifest.IsReference(r.body) {
				report.RevisionsAlreadyShared++
				report.StoredReferenceBytes += int64(len(r.body))
				continue
			}
			obj := objectgraph.Object{
				CanonicalID: r.canonicalID,
				ObjectKind:  ogKindTexRev,
				OwnerID:     r.ownerID,
				ComputerID:  r.computerID,
				ContentHash: r.contentHash,
				Metadata:    json.RawMessage(r.metadata),
				Body:        r.body,
			}
			tx, err := s.db.BeginTx(ctx, nil)
			if err != nil {
				return report, fmt.Errorf("content sharing: begin revision tx: %w", err)
			}
			var currentBody []byte
			curErr := tx.QueryRowContext(ctx,
				`SELECT b.body FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id
				 WHERE h.canonical_id = ? AND h.object_kind = 'choir.texture_revision'`, r.canonicalID).Scan(&currentBody)
			if curErr != nil {
				_ = tx.Rollback()
				return report, fmt.Errorf("content sharing: reload revision %s: %w", r.canonicalID, curErr)
			}
			if contentmanifest.IsReference(currentBody) {
				if err := tx.Commit(); err != nil {
					return report, err
				}
				report.RevisionsAlreadyShared++
				report.StoredReferenceBytes += int64(len(currentBody))
				continue
			}
			stored, stats, err := encodeTextureRevisionBody(ctx, tx, obj, currentBody)
			if err != nil {
				_ = tx.Rollback()
				return report, fmt.Errorf("content sharing: encode revision %s: %w", r.canonicalID, err)
			}
			reconstructed, err := decodeStoredRevisionBody(ctx, tx, obj, stored)
			if err != nil {
				_ = tx.Rollback()
				return report, fmt.Errorf("content sharing: verify revision %s: %w", r.canonicalID, err)
			}
			if !bytes.Equal(reconstructed, currentBody) {
				_ = tx.Rollback()
				return report, fmt.Errorf("content sharing: revision %s reconstruction differs", r.canonicalID)
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE og_bodies SET body = ? WHERE obj_id = (SELECT obj_id FROM og_objects WHERE canonical_id = ?)`,
				stored, r.canonicalID); err != nil {
				_ = tx.Rollback()
				return report, fmt.Errorf("content sharing: rewrite revision %s: %w", r.canonicalID, err)
			}
			if err := tx.Commit(); err != nil {
				return report, fmt.Errorf("content sharing: commit revision %s: %w", r.canonicalID, err)
			}
			report.RevisionsMigrated++
			report.ManifestsWritten += boolInt(stats.ManifestWritten)
			report.BlocksWritten += stats.BlocksWritten
			report.BlocksShared += stats.BlocksShared
			report.StoredReferenceBytes += int64(len(stored))
		}
		if len(batch) < 200 {
			break
		}
	}
	return report, nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func (s *Store) textureRevisionStoredObject(ctx context.Context, ownerID, computerID, revisionID string) (objectgraph.Object, error) {
	ownerID, computerID, revisionID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(revisionID)
	if ownerID == "" || revisionID == "" {
		return objectgraph.Object{}, ErrNotFound
	}
	var canonicalID string
	var err error
	if computerID != "" {
		canonicalID, err = lifecycleCanonicalID(ogKindTexRev, ownerID, computerID, revisionID)
	} else {
		canonicalID, err = objectgraph.BuildCanonicalID(ogKindTexRev, ownerID, objectgraph.StableSuffixFromKey(revisionID))
	}
	if err != nil {
		return objectgraph.Object{}, err
	}
	var (
		kind, canonical, owner, computer, contentHash, metadata string
		body                                                    []byte
	)
	err = s.reader().QueryRowContext(ctx, `
		SELECT h.canonical_id, h.object_kind, h.owner_id, h.computer_id, h.content_hash, CAST(h.metadata AS TEXT), b.body
		FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id
		WHERE h.canonical_id = ? AND h.object_kind = 'choir.texture_revision'`, canonicalID).
		Scan(&canonical, &kind, &owner, &computer, &contentHash, &metadata, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return objectgraph.Object{}, ErrNotFound
	}
	if err != nil {
		return objectgraph.Object{}, err
	}
	if owner != ownerID || computer != computerID || canonical != canonicalID {
		return objectgraph.Object{}, ErrNotFound
	}
	return objectgraph.Object{
		CanonicalID: canonical,
		ObjectKind:  objectgraph.ObjectKind(kind),
		OwnerID:     owner,
		ComputerID:  computer,
		ContentHash: contentHash,
		Metadata:    json.RawMessage(metadata),
		Body:        body,
	}, nil
}

// ReconstructTextureRevisionBody returns the exact canonical revision body
// bytes for one owner/computer/revision, reconstructing from shared blocks
// when the derived row is a reference. It verifies the reference binding,
// every block digest/length, the body digest and the object content hash.
func (s *Store) ReconstructTextureRevisionBody(ctx context.Context, ownerID, computerID, revisionID string) ([]byte, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("content sharing: nil store")
	}
	obj, err := s.textureRevisionStoredObject(ctx, ownerID, computerID, revisionID)
	if err != nil {
		return nil, err
	}
	body, err := decodeStoredRevisionBody(ctx, s.reader(), obj, obj.Body)
	if err != nil {
		return nil, err
	}
	return body, nil
}

// TextureRevisionContentManifest returns the verified manifest for a revision
// stored as a shared-block reference; found is false for an inline legacy row.
func (s *Store) TextureRevisionContentManifest(ctx context.Context, ownerID, computerID, revisionID string) (contentmanifest.Manifest, bool, error) {
	obj, err := s.textureRevisionStoredObject(ctx, ownerID, computerID, revisionID)
	if err != nil {
		return contentmanifest.Manifest{}, false, err
	}
	ref, found, err := contentmanifest.DecodeReference(obj.Body)
	if err != nil || !found {
		return contentmanifest.Manifest{}, false, err
	}
	if ref.OwnerID != obj.OwnerID || ref.ComputerID != obj.ComputerID ||
		ref.ManifestKey != revisionManifestKey(obj.CanonicalID, ref.BodySHA256) {
		return contentmanifest.Manifest{}, false, fmt.Errorf("%w: reference scope disagrees with object %s", contentmanifest.ErrCorrupt, obj.CanonicalID)
	}
	m, err := contentmanifest.SQLReadManifest(ctx, s.reader(), ref.OwnerID, ref.ComputerID, ref.ManifestKey, ref.ManifestDigest)
	if err != nil {
		return contentmanifest.Manifest{}, false, err
	}
	return m, true, nil
}
