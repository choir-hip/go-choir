package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/yusefmosiah/go-choir/internal/contentmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// ObjectGraphFingerprint is one og_objects row reduced to comparable digests
// for the replay-completeness diagnostic. Bodies and metadata are never
// returned, only their digests.
type ObjectGraphFingerprint struct {
	CanonicalID    string `json:"canonical_id"`
	ObjectKind     string `json:"object_kind"`
	VersionID      string `json:"version_id,omitempty"`
	ContentHash    string `json:"content_hash"`
	MetadataDigest string `json:"metadata_digest"`
	BodyDigest     string `json:"body_digest"`
	UpdatedAt      string `json:"updated_at"`
	Tombstone      bool   `json:"tombstone,omitempty"`
	SupersededBy   string `json:"superseded_by,omitempty"`
	// Table is "choir_events" for a row of that table, whose CanonicalID is
	// then its tape position, "choir_events/<tape_seq>/<op_index>": the
	// event's canonical id is not unique there. Empty for og_objects.
	Table string `json:"table,omitempty"`
}

// ListObjectGraphFingerprints returns every og_objects row as a fingerprint,
// ordered by canonical id, then every choir_events row, ordered by tape
// position (event-table design 3.3 item 3), so a replay inequivalence names
// the rows of either table.
func (s *Store) ListObjectGraphFingerprints(ctx context.Context) ([]ObjectGraphFingerprint, error) {
	return s.listObjectGraphFingerprints(ctx, s.db)
}

// ListObjectGraphFingerprintsTx is ListObjectGraphFingerprints for the
// og_objects and choir_events rows inside a caller's read snapshot
// (ReadSnapshotTx), so a replay diagnostic names the rows of the state it
// pinned and not the writes made since. The rows of the telemetry
// partitions are separate files outside any one snapshot: they are read at
// the time of the call, so a sample of table "telemetry" may postdate the
// snapshot.
func (s *Store) ListObjectGraphFingerprintsTx(ctx context.Context, tx *sql.Tx) ([]ObjectGraphFingerprint, error) {
	if tx == nil {
		return nil, fmt.Errorf("object graph fingerprints: transaction is required")
	}
	return s.listObjectGraphFingerprints(ctx, tx)
}

func (s *Store) listObjectGraphFingerprints(ctx context.Context, q readQuerier) ([]ObjectGraphFingerprint, error) {
	if err := diagnosticRowsWithinLimit(ctx, q, "object graph", ObjectGraphDiagnosticRowLimit, "og_objects", "choir_events"); err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `
		SELECT h.canonical_id, h.object_kind, h.owner_id, h.computer_id, h.version_id, h.content_hash, COALESCE(b.body, ''), h.metadata,
		       h.updated_at, h.tombstone, h.superseded_by
		  FROM og_objects h LEFT JOIN og_bodies b ON b.obj_id = h.obj_id
		 ORDER BY h.canonical_id ASC`)
	if err != nil {
		return nil, fmt.Errorf("query object graph fingerprints: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []ObjectGraphFingerprint
	for rows.Next() {
		var (
			fp                  ObjectGraphFingerprint
			ownerID, computerID string
			body                []byte
			metadata            string
			updatedAt           any
		)
		if err := rows.Scan(&fp.CanonicalID, &fp.ObjectKind, &ownerID, &computerID, &fp.VersionID, &fp.ContentHash, &body, &metadata,
			&updatedAt, &fp.Tombstone, &fp.SupersededBy); err != nil {
			return nil, fmt.Errorf("scan object graph fingerprint: %w", err)
		}
		if fp.ObjectKind == string(ogKindTexRev) && contentmanifest.IsReference(body) {
			obj := objectgraph.Object{
				CanonicalID: fp.CanonicalID, ObjectKind: ogKindTexRev, OwnerID: ownerID, ComputerID: computerID,
				ContentHash: fp.ContentHash, Metadata: json.RawMessage(metadata), Body: body,
			}
			decoded, decodeErr := decodeStoredRevisionObjectBody(ctx, q, obj)
			if decodeErr != nil {
				return nil, fmt.Errorf("decode revision fingerprint %s: %w", fp.CanonicalID, decodeErr)
			}
			body = decoded.Body
		}
		bodySum := sha256.Sum256(body)
		metaSum := sha256.Sum256([]byte(metadata))
		fp.BodyDigest = hex.EncodeToString(bodySum[:])
		fp.MetadataDigest = hex.EncodeToString(metaSum[:])
		fp.UpdatedAt = fmt.Sprint(updatedAt)
		out = append(out, fp)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate object graph fingerprints: %w", err)
	}
	events, err := s.eventTableFingerprints(ctx, q)
	if err != nil {
		return nil, err
	}
	out = append(out, events...)
	parts, err := s.telemetryPartitionFingerprints(ctx)
	if err != nil {
		return nil, err
	}
	return append(out, parts...), nil
}

// telemetryPartitionFingerprints are the rows of the live telemetry
// partitions, keyed by tape position like choir_events' (a position is in
// one table only).
func (s *Store) telemetryPartitionFingerprints(ctx context.Context) ([]ObjectGraphFingerprint, error) {
	var out []ObjectGraphFingerprint
	for _, p := range s.partitions.live() {
		if _, err := p.withRead(func(db *sql.DB) error {
			rows, err := readStoredRows(ctx, db, "")
			if err != nil {
				return err
			}
			for _, r := range rows {
				bodySum := sha256.Sum256(r.row.body)
				metaSum := sha256.Sum256([]byte(r.row.metadata))
				out = append(out, ObjectGraphFingerprint{
					Table:          telemetryPartitionStamp,
					CanonicalID:    fmt.Sprintf("%s/%d/%d", telemetryPartitionStamp, r.pos, r.index),
					ObjectKind:     r.row.objectKind,
					VersionID:      r.row.versionID,
					ContentHash:    r.row.contentHash,
					BodyDigest:     hex.EncodeToString(bodySum[:]),
					MetadataDigest: hex.EncodeToString(metaSum[:]),
					UpdatedAt:      fmt.Sprint(r.row.updatedAt),
				})
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("fingerprints of telemetry partition %s: %w", p.name, err)
		}
	}
	return out, nil
}

func (s *Store) eventTableFingerprints(ctx context.Context, q readQuerier) ([]ObjectGraphFingerprint, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT h.tape_seq, h.op_index, h.object_kind, h.version_id, h.content_hash, b.body, h.metadata,
		       h.updated_at, h.tombstone, h.superseded_by
		  FROM choir_events h LEFT JOIN choir_event_bodies b ON b.ev_id = h.ev_id
		 ORDER BY h.tape_seq ASC, h.op_index ASC`)
	if err != nil {
		return nil, fmt.Errorf("query %s fingerprints: %w", choirEventsTable, err)
	}
	defer func() { _ = rows.Close() }()
	var out []ObjectGraphFingerprint
	for rows.Next() {
		fp := ObjectGraphFingerprint{Table: choirEventsTable}
		var (
			tapeSeq, opIndex uint64
			body             []byte
			metadata         string
			updatedAt        any
		)
		if err := rows.Scan(&tapeSeq, &opIndex, &fp.ObjectKind, &fp.VersionID, &fp.ContentHash, &body, &metadata,
			&updatedAt, &fp.Tombstone, &fp.SupersededBy); err != nil {
			return nil, fmt.Errorf("scan %s fingerprint: %w", choirEventsTable, err)
		}
		bodySum := sha256.Sum256(body)
		metaSum := sha256.Sum256([]byte(metadata))
		fp.CanonicalID = fmt.Sprintf("%s/%d/%d", choirEventsTable, tapeSeq, opIndex)
		fp.BodyDigest = hex.EncodeToString(bodySum[:])
		fp.MetadataDigest = hex.EncodeToString(metaSum[:])
		fp.UpdatedAt = fmt.Sprint(updatedAt)
		out = append(out, fp)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate %s fingerprints: %w", choirEventsTable, err)
	}
	return out, nil
}

// ObjectGraphDiagnosticRowLimit and EventIndexDiagnosticRowLimit bound the
// replay-completeness row diagnostics. The live lists are read inside the
// probe's snapshot, before the replay exists (the snapshot cannot be held
// open across a replay of minutes: it would pin the write-ahead log of a
// computer that keeps appending, on a volume that may be short), so whether
// they are needed is known only afterwards. They are therefore bounded. A
// fingerprint is about 0.7 KB (object graph) or 1.5 KB (event index). The
// peak, when the result is not equivalent, holds the live list, the replay
// list and the comparison's maps for each diagnostic in turn: about
// (2 x 0.7 KB + 0.25 KB) x 100,000 = 165 MB for the object graph and
// (2 x 1.5 KB + 0.5 KB) x 30,000 = 105 MB for the index, about 270 MB in the
// worst case, on a guest whose ceiling is 1,024 MiB. Past the bound a list is
// skipped and the report says so (DiagnosticTooLargeError, and
// diagnostics_skipped); the verdict rests on the table digests and does not
// depend on it. (The telemetry partitions' rows are not counted: they are
// read outside the snapshot, as before.)
const (
	ObjectGraphDiagnosticRowLimit = 100000
	EventIndexDiagnosticRowLimit  = 30000
)

// DiagnosticTooLargeError says a row diagnostic was skipped for its size.
type DiagnosticTooLargeError struct {
	What  string
	Rows  int
	Limit int
}

func (e *DiagnosticTooLargeError) Error() string {
	return fmt.Sprintf("%s row diagnostic skipped: %d rows exceed the limit of %d", e.What, e.Rows, e.Limit)
}

// diagnosticRowsWithinLimit counts the rows of the tables and returns a
// DiagnosticTooLargeError when they exceed limit.
func diagnosticRowsWithinLimit(ctx context.Context, q readQuerier, what string, limit int, tables ...string) error {
	total := 0
	for _, table := range tables {
		rows, err := q.QueryContext(ctx, `SELECT COUNT(*) FROM `+table)
		if err != nil {
			return fmt.Errorf("count %s rows: %w", table, err)
		}
		var n int
		if rows.Next() {
			if err := rows.Scan(&n); err != nil {
				_ = rows.Close()
				return err
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()
		total += n
	}
	if total > limit {
		return &DiagnosticTooLargeError{What: what, Rows: total, Limit: limit}
	}
	return nil
}
