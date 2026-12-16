package store

// Run telemetry in its own table (F-c), deploy 1:
// docs/archive/design/choir-event-table-f-c-2026-10-22.md.
//
// choir_events holds the choir.event objects whose projection op the writer
// stamped with Table "choir_events" (section 2.2). The stamp is on the tape,
// so the tape decides which table an event lands in, and replay is a
// function of the tape alone. Deploy 1 adds the table, the projector route
// and the union readers; nothing stamps an op until deploy 2's writer, behind
// the owner setting store.event_table. Existing og_objects rows are never
// touched (section 4.3): readers read the union.
//
// Rollback: deploy 1 is the floor once any op has been stamped. An older
// binary ignores the stamp and projects a stamped op into og_objects, its
// seeds read og_objects only, and its replay manifest calls this table
// unknown (section 4.5). Hence the store schema epoch 2 (storeschema).

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/storeschema"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// choirEventsStamp is the tape stamp (ProjectionOp.Table). It is part of the
// tape format and never changes. choirEventsTable is the SQL table's name; the
// header keeps the name, so the two are equal, but they are different things.
const choirEventsStamp = "choir_events"

// choirEventsTable is the header table's name in SQL.
const choirEventsTable = "choir_events"

// The choir_events table is created with the rest of the schema (schema.go).
// It is empty at boot; nothing at boot reads or fills it, and every column is
// a pure function of the op and its tape position, so no column is ignored by
// the content witness. The primary key is the tape position: (sequence of the
// projection_batch_recorded event, the op's index in its batch); stream_seq is
// not unique (event-table design section 2.4).

// projectChoirEvent writes one stamped object op into choir_events at tape
// position (pos, opIndex). It refuses only shapes the table cannot hold, and
// never refuses on vocabulary a later binary may extend, such as the event
// kind: a later binary may add a kind to the storage class, and an earlier
// binary that replays its tape must not refuse it (replay poison, section
// 2.2). A refusal is ErrProjectionBatchInvalid, which the dry run turns into
// a refused batch before the event is canonical.
//
// The write is an upsert on the tape position, so re-projecting the same
// event (finalize after RecoverPrepared) is idempotent.
func projectChoirEvent(ctx context.Context, tx *sql.Tx, body json.RawMessage, pos uint64, opIndex int) error {
	row, err := decodeChoirEventRow(body, pos, opIndex)
	if err != nil {
		return err
	}
	return insertChoirEventRow(ctx, tx, pos, opIndex, row, false)
}

// choirEventRow is the columns of one choir_events row (or a telemetry
// partition's, which has the same table), every one a function of the op.
type choirEventRow struct {
	canonicalID, objectKind, ownerID, computerID, versionID, contentHash string
	body                                                                 []byte
	metadata                                                             string
	createdAt, updatedAt                                                 time.Time
	runID                                                                string
	seq, streamSeq                                                       int64
	trajectoryID, eventKind                                              string
}

// decodeChoirEventRow refuses only shapes the table cannot hold (see
// projectChoirEvent).
func decodeChoirEventRow(body json.RawMessage, pos uint64, opIndex int) (choirEventRow, error) {
	refuse := func(format string, args ...any) (choirEventRow, error) {
		return choirEventRow{}, fmt.Errorf("%w: %s: %s", computerevent.ErrProjectionBatchInvalid, choirEventsTable, fmt.Sprintf(format, args...))
	}
	if pos == 0 || opIndex < 0 {
		return refuse("a stamped op needs a tape position")
	}
	var obj objectgraph.Object
	if err := json.Unmarshal(body, &obj); err != nil {
		return refuse("decode object: %v", err)
	}
	if obj.ObjectKind != ogKindEvent {
		return refuse("object kind %q is not %q", obj.ObjectKind, ogKindEvent)
	}
	if strings.TrimSpace(obj.CanonicalID) == "" {
		return refuse("object identity is required")
	}
	var rec types.EventRecord
	if err := json.Unmarshal(obj.Body, &rec); err != nil {
		return refuse("body is not an event record: %v", err)
	}
	if obj.Tombstone || obj.SupersededBy != "" {
		// A row here is an immutable fact keyed by tape position; a later op
		// cannot reach it by canonical id.
		return refuse("a tombstone or superseded event cannot be stored")
	}
	if obj.CreatedAt.IsZero() || obj.UpdatedAt.IsZero() {
		return refuse("created_at and updated_at are required")
	}
	metadata := string(obj.Metadata)
	if strings.TrimSpace(metadata) == "" {
		metadata = "{}"
	}
	var meta struct {
		RunID        string `json:"run_id"`
		Seq          int64  `json:"seq"`
		StreamSeq    int64  `json:"stream_seq"`
		TrajectoryID string `json:"trajectory_id"`
		Kind         string `json:"kind"`
	}
	if err := json.Unmarshal([]byte(metadata), &meta); err != nil {
		return refuse("metadata: %v", err)
	}
	for _, col := range []struct {
		name, value string
		max         int
	}{
		{"canonical_id", obj.CanonicalID, 255},
		{"object_kind", string(obj.ObjectKind), 128},
		{"owner_id", obj.OwnerID, 255},
		{"computer_id", obj.ComputerID, 255},
		{"version_id", obj.VersionID, 255},
		{"content_hash", obj.ContentHash, 128},
		{"run_id", meta.RunID, 255},
		{"trajectory_id", meta.TrajectoryID, 255},
		{"event_kind", meta.Kind, 128},
	} {
		if n := utf8.RuneCountInString(col.value); n > col.max {
			return refuse("%s is %d characters, the column holds %d", col.name, n, col.max)
		}
	}
	return choirEventRow{
		canonicalID: obj.CanonicalID, objectKind: string(obj.ObjectKind), ownerID: obj.OwnerID, computerID: obj.ComputerID,
		versionID: obj.VersionID, contentHash: obj.ContentHash, body: []byte(obj.Body), metadata: metadata,
		createdAt: obj.CreatedAt.UTC(), updatedAt: obj.UpdatedAt.UTC(),
		runID: meta.RunID, seq: meta.Seq, streamSeq: meta.StreamSeq, trajectoryID: meta.TrajectoryID, eventKind: meta.Kind,
	}, nil
}

// execer is a transaction of the main store or of a partition.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// insertChoirEventRow writes row at tape position (pos, opIndex). The write
// is an upsert on the position, so re-projecting the same event (finalize
// after RecoverPrepared) is idempotent; keepExisting leaves a row already at
// the position as it is (a cited row a retired partition hands over).
func insertChoirEventRow(ctx context.Context, tx choirEventWriter, pos uint64, opIndex int, row choirEventRow, keepExisting bool) error {
	conflict := `ON CONFLICT (tape_seq, op_index) DO UPDATE SET
			canonical_id = excluded.canonical_id,
			object_kind = excluded.object_kind,
			owner_id = excluded.owner_id,
			computer_id = excluded.computer_id,
			version_id = excluded.version_id,
			content_hash = excluded.content_hash,
			metadata = excluded.metadata,
			created_at = excluded.created_at,
			updated_at = excluded.updated_at,
			run_id = excluded.run_id,
			seq = excluded.seq,
			stream_seq = excluded.stream_seq,
			trajectory_id = excluded.trajectory_id,
			event_kind = excluded.event_kind,
			event_phase = excluded.event_phase`
	if keepExisting {
		conflict = `ON CONFLICT (tape_seq, op_index) DO NOTHING`
	}
	// ?9 is the body, bound for the phase expression only: it is stored in
	// choir_event_bodies, never in the header.
	var evID int64
	err := tx.QueryRowContext(ctx, `INSERT INTO choir_events
		(tape_seq, op_index, canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, metadata,
		 created_at, updated_at, tombstone, superseded_by, run_id, seq, stream_seq, trajectory_id, event_kind, event_phase)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?10, ?11, ?12, FALSE, '', ?13, ?14, ?15, ?16, ?17, `+objectgraph.ChoirEventPhaseSQLFor("?9", "?10")+`)
		`+conflict+` RETURNING ev_id`,
		pos, opIndex, row.canonicalID, row.objectKind, row.ownerID, row.computerID, row.versionID, row.contentHash,
		row.body, row.metadata, row.createdAt.UTC(), row.updatedAt.UTC(),
		row.runID, row.seq, row.streamSeq, row.trajectoryID, row.eventKind).Scan(&evID)
	if errors.Is(err, sql.ErrNoRows) && keepExisting {
		// DO NOTHING: the row is already there, with its body.
		return nil
	}
	if err != nil {
		return fmt.Errorf("project %s: %w", choirEventsTable, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO choir_event_bodies (ev_id, body) VALUES (?, ?)
		ON CONFLICT (ev_id) DO UPDATE SET body = excluded.body`, evID, row.body); err != nil {
		return fmt.Errorf("project %s body: %w", choirEventsTable, err)
	}
	return nil
}

// choirEventWriter is the statement surface of a header+body event write.
type choirEventWriter interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// rowQuerier is the one method the dry-run position read needs, so a
// transaction and a pool both serve.
type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// dryRunTapePosition is the position the next finalized event of computerID
// will have: the projection head's sequence plus one. The appender holds its
// mutex across the dry run, pin, prepare, CAS and finalize, so this is the
// event's real position, and the dry run writes the same rows in the same
// tree as finalize (the journal deduplicates them). A store with no head row
// was never projected: position 1, the rule finalize applies to a missing
// head (section 2.4). If the store's head lagged, the dry run would only
// lose its deduplication: it rolls back, and the upsert never fails on a key.
func dryRunTapePosition(ctx context.Context, q rowQuerier, computerID string) (uint64, error) {
	var sequence uint64
	err := q.QueryRowContext(ctx, `SELECT sequence FROM computer_event_projection_heads WHERE computer_id=?`, computerID).Scan(&sequence)
	if errors.Is(err, sql.ErrNoRows) {
		return 1, nil
	}
	if err != nil {
		return 0, fmt.Errorf("computer event projection: dry-run position: %w", err)
	}
	return sequence + 1, nil
}

// The choir_events half of each union read (section 4.4), one query per
// reader shape, each served by one index (F16 pins the plans). Each ORDER BY
// names the whole index prefix, the equality column included: Dolt reads the
// index in order, with no TopN, only then (measured on the plan test).

func eventTableRunAfterSQL(runID string, afterSeq int64, limit int) (string, []any) {
	return `SELECT h.canonical_id, h.updated_at, b.body FROM choir_events h LEFT JOIN choir_event_bodies b ON b.ev_id = h.ev_id WHERE h.run_id = ? AND h.seq > ? ORDER BY h.run_id ASC, h.seq ASC LIMIT ?`,
		[]any{runID, afterSeq, limit}
}

func eventTableOwnerAfterSQL(ownerID string, afterStreamSeq int64, limit int) (string, []any) {
	return `SELECT h.canonical_id, h.updated_at, b.body FROM choir_events h LEFT JOIN choir_event_bodies b ON b.ev_id = h.ev_id WHERE h.owner_id = ? AND h.stream_seq > ? ORDER BY h.owner_id ASC, h.stream_seq ASC LIMIT ?`,
		[]any{ownerID, afterStreamSeq, limit}
}

func eventTableOwnerNewestSQL(ownerID string, limit int) (string, []any) {
	return `SELECT h.canonical_id, h.updated_at, b.body FROM choir_events h LEFT JOIN choir_event_bodies b ON b.ev_id = h.ev_id WHERE h.owner_id = ? ORDER BY h.owner_id DESC, h.stream_seq DESC LIMIT ?`,
		[]any{ownerID, limit}
}

func eventTableTrajectoryNewestSQL(trajectoryID string, limit int) (string, []any) {
	return `SELECT h.canonical_id, h.updated_at, b.body FROM choir_events h LEFT JOIN choir_event_bodies b ON b.ev_id = h.ev_id WHERE h.trajectory_id = ? ORDER BY h.trajectory_id DESC, h.stream_seq DESC LIMIT ?`,
		[]any{trajectoryID, limit}
}

// eventTableRunMaxSeqSQL is the per-run seed's half: one reverse seek on
// (run_id, seq). It reads no row for a run with none, which the seed takes
// as 0 (round 2, Gemini: MAX over no rows is NULL). Not MAX(seq): Dolt plans
// that as a GroupBy over every row of the run.
func eventTableRunMaxSeqSQL(runID string) (string, []any) {
	return `SELECT seq FROM choir_events WHERE run_id = ? ORDER BY run_id DESC, seq DESC LIMIT 1`, []any{runID}
}

// eventTableNewestStreamSQL is the stream seed's half: the newest 500 rows
// by tape position, today's newest-500 heuristic over allocation order.
func eventTableNewestStreamSQL() (string, []any) {
	return `SELECT stream_seq FROM choir_events ORDER BY tape_seq DESC, op_index DESC LIMIT 500`, nil
}

// The exact stream_seq seed's table half: the maximum over every owner by
// per-owner reverse seeks on (owner_id, stream_seq), owners listed by
// skip-seeks on the same index. No index led by stream_seq exists (the DDL is
// frozen, section 2.3), and a MAX() over the column plans as a GroupBy over
// every row; the plan test pins that these two statements are served by
// idx_choir_events_owner_stream with no sort.

// eventTableNextOwnerSQL is the next owner after afterOwner, in owner order.
func eventTableNextOwnerSQL(afterOwner string) (string, []any) {
	return `SELECT owner_id FROM choir_events WHERE owner_id > ? ORDER BY owner_id ASC LIMIT 1`, []any{afterOwner}
}

// eventTableOwnerMaxStreamSQL is one owner's greatest stream_seq: one reverse
// seek. The ORDER BY names the whole index prefix, the equality column
// included, as the other readers do.
func eventTableOwnerMaxStreamSQL(ownerID string) (string, []any) {
	return `SELECT stream_seq FROM choir_events WHERE owner_id = ? ORDER BY owner_id DESC, stream_seq DESC LIMIT 1`, []any{ownerID}
}

// eventTableEntry is one event of a union read, from either table.
type eventTableEntry struct {
	canonicalID string
	updatedAt   time.Time
	rec         types.EventRecord
}

// eventTableDB runs fn on the read pool (op names the call path in errors).
func (s *Store) eventTableDB(op string, fn func(db *sql.DB) error) error {
	db := s.readDB
	if db == nil {
		db = s.db
	}
	if db == nil {
		return fmt.Errorf("store: database not initialized")
	}
	if err := fn(db); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	return nil
}

// eventTableReads runs fn on the read pool of choir_events, then on the
// read pool of every live telemetry partition (telemetry_partition.go): the
// partitions hold the same table, so each half's SQL runs on each file and
// the reader merges what they return, as it merges the two tables.
func (s *Store) eventTableReads(op string, fn func(db *sql.DB) error) error {
	if err := s.eventTableDB(op, fn); err != nil {
		return err
	}
	for _, p := range s.partitions.live() {
		if _, err := p.withRead(fn); err != nil {
			return fmt.Errorf("%s: telemetry partition %s: %w", op, p.name, err)
		}
	}
	return nil
}

// readEventTable runs one choir_events half, on the table and on every live
// telemetry partition. It scans the rows' bytes
// under the engine mutex and decodes them after releasing it: a 10,000-row
// read must not hold every object-graph query for its JSON decode (review
// findings B and F on deploy 1; Sonnet measured 228 of 281 ms of a 4,000-row
// hold as decode).
func (s *Store) readEventTable(ctx context.Context, op, query string, args []any) ([]eventTableEntry, error) {
	type rawRow struct {
		canonicalID string
		updatedAt   time.Time
		body        []byte
	}
	var raw []rawRow
	err := s.eventTableReads(op, func(db *sql.DB) error {
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r rawRow
			if err := rows.Scan(&r.canonicalID, &r.updatedAt, &r.body); err != nil {
				return err
			}
			raw = append(raw, r)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("query %s (%s): %w", choirEventsTable, op, err)
	}
	if s.eventTableDecodeHook != nil {
		s.eventTableDecodeHook(op)
	}
	out := make([]eventTableEntry, 0, len(raw))
	for _, r := range raw {
		e := eventTableEntry{canonicalID: r.canonicalID, updatedAt: r.updatedAt.UTC()}
		if err := json.Unmarshal(r.body, &e.rec); err != nil {
			return nil, fmt.Errorf("store: unmarshal %s body: %w", choirEventsTable, err)
		}
		out = append(out, e)
	}
	return out, nil
}

// cursorTableHalf closes the window between a cursor read's two statements
// (review finding G on deploy 1). The read runs the choir_events half
// (first), then the og_objects half, then the choir_events half again
// (again). An og_objects event committed after the og_objects read is not
// returned; a choir_events event committed after it, in the same window, is
// cut too: from the second read only rows whose cursor key is at most the
// highest key the first two reads saw are kept. So the caller's cursor never
// moves past an event committed before one it returns; the next read
// returns both. Rows are immutable and keyed by tape position, so the
// second read contains the first. What remains is the store's existing
// window: numbers are allocated under eventMu and committed after it, so an
// event can commit after one allocated later (a gap a single table has
// always had).
func cursorTableHalf(first, og, again []eventTableEntry, key func(types.EventRecord) int64, after int64) []eventTableEntry {
	bound := after
	for _, half := range [][]eventTableEntry{first, og} {
		for _, e := range half {
			bound = max(bound, key(e.rec))
		}
	}
	kept := make([]eventTableEntry, 0, len(first)+len(again))
	kept = append(kept, first...)
	for _, e := range again {
		if key(e.rec) <= bound {
			kept = append(kept, e)
		}
	}
	return unionEvents(nil, kept)
}

// objectEventEntries decodes the og_objects half.
func objectEventEntries(objs []objectgraph.Object) ([]eventTableEntry, error) {
	out := make([]eventTableEntry, 0, len(objs))
	for _, obj := range objs {
		var rec types.EventRecord
		if err := ogDecode(obj, &rec); err != nil {
			return nil, err
		}
		out = append(out, eventTableEntry{canonicalID: obj.CanonicalID, updatedAt: obj.UpdatedAt.UTC(), rec: rec})
	}
	return out, nil
}

// unionEvents merges the two halves, deduplicated by canonical id before any
// cut. One op lands in one table, so a duplicate is a bug or a store an old
// binary touched (section 4.5); the og_objects copy is kept.
func unionEvents(og, table []eventTableEntry) []eventTableEntry {
	seen := make(map[string]struct{}, len(og)+len(table))
	out := make([]eventTableEntry, 0, len(og)+len(table))
	for _, half := range [][]eventTableEntry{og, table} {
		for _, e := range half {
			if _, dup := seen[e.canonicalID]; dup {
				continue
			}
			seen[e.canonicalID] = struct{}{}
			out = append(out, e)
		}
	}
	return out
}

func eventRecords(entries []eventTableEntry, limit int) []types.EventRecord {
	if limit >= 0 && len(entries) > limit {
		entries = entries[:limit]
	}
	out := make([]types.EventRecord, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.rec)
	}
	return out
}

// eventTableRunMaxSeq is the per-run seed's choir_events half. The owner
// filter of the og_objects half is dropped: runless events share the empty
// run_id across owners, so this can only over-estimate, which is a gap.
func (s *Store) eventTableRunMaxSeq(ctx context.Context, runID string) (int64, error) {
	query, args := eventTableRunMaxSeqSQL(runID)
	var seq int64
	err := s.eventTableReads("store.event_table.seed_run_seq", func(db *sql.DB) error {
		var v int64
		err := db.QueryRowContext(ctx, query, args...).Scan(&v)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		seq = max(seq, v)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("append event: seed seq from %s: %w", choirEventsTable, err)
	}
	return seq, nil
}

// eventTableNewestStreamSeq is the stream seed's choir_events half.
func (s *Store) eventTableNewestStreamSeq(ctx context.Context) (int64, error) {
	query, args := eventTableNewestStreamSQL()
	var newest int64
	err := s.eventTableReads("store.event_table.seed_stream_seq", func(db *sql.DB) error {
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v int64
			if err := rows.Scan(&v); err != nil {
				return err
			}
			newest = max(newest, v)
		}
		return rows.Err()
	})
	if err != nil {
		return 0, fmt.Errorf("append event: seed stream_seq from %s: %w", choirEventsTable, err)
	}
	return newest, nil
}

// Deploy 2: the writer (event-table design 2.2, 4.2). The switch that armed
// it (the owner's setting store.event_table and the host's grant
// CHOIR_EVENT_TABLE_COMPUTERS) was deleted on the owner's ruling of
// 2026-11-03: it was never on for any computer. Nothing in production calls
// SetEventTableWrites now; the writer, its floor and its tests stay only
// because the choir_events readers, the projector, the retire path and the
// lease gate are tested through the stamped rows it makes, and moving that to
// a test helper is a separate change. The choir_events table, its readers and
// the stream_seq lease stay: telemetry partitions share the lease gate.
// Armed (by tests only), AppendEvent stamps the op of every event whose kind
// is EventTableEligible, on both paths: the acknowledged write (W1,
// appendStampedEvent) and the sealer (W2, newTelemetryRecord). The lifecycle
// fold (W3) never stamps.

// eventTableFloorEpoch is the store floor once an op may be stamped:
// deploy 1's epoch, the first that projects and reads choir_events
// (design 4.5).
const eventTableFloorEpoch uint64 = 2

const eventTableFloorReason = "events stamped for choir_events: deploy 1 (epoch 2) is the floor"

// SetEventTableWrites applies store.event_table to the writer. Switching it
// on writes the store floor first, durably, so no op is ever stamped on an
// unfloored store; if the floor cannot be written the writer stays off and
// the error is returned. Off keeps the floor (rows may exist). On a store
// with no tape bound it is refused (the switch stays off and no floor is
// written): the store itself keeps "writer on implies floored".
func (s *Store) SetEventTableWrites(on bool) error {
	if s == nil {
		return nil
	}
	if on {
		// A store with no tape cannot stamp, so it cannot be floored in any
		// useful way: refuse rather than set a switch that later binds a tape
		// with no floor under it (bunch 148, DeepSeek P3).
		if s.projectionTape == nil {
			s.eventTableWrites.Store(false)
			return fmt.Errorf("store: event-table writer stays off: the projection tape is not bound")
		}
		if err := s.writeEventTableFloor(); err != nil {
			s.eventTableWrites.Store(false)
			return fmt.Errorf("store: event-table writer stays off: %w", err)
		}
	}
	s.eventTableWrites.Store(on)
	return nil
}

func (s *Store) writeEventTableFloor() error {
	return writeEventTableFloorAt(s.texturePath)
}

// writeEventTableFloorAt floors a workspace. A floor above the build's own
// epoch would make the next boot refuse its own store, so it is refused here
// too (bunch 148, DeepSeek P4); the constant assertion below catches the same
// drift at compile time.
func writeEventTableFloorAt(workspace string) error {
	if storeschema.Version < eventTableFloorEpoch {
		return fmt.Errorf("store: the build's schema epoch %d is below the event-table floor %d", storeschema.Version, eventTableFloorEpoch)
	}
	return storeschema.WriteFloor(workspace, eventTableFloorEpoch, eventTableFloorReason)
}

// Compile-time guard: storeschema.Version must be at least the floor epoch
// (the constant expression underflows uint64 otherwise).
const _ = storeschema.Version - eventTableFloorEpoch

// ensureEventTableFloor floors a workspace whose choir_events holds a row.
// It reads one row by primary key, never the table.
func (s *Store) ensureEventTableFloor() error {
	var one int
	err := s.db.QueryRow(eventTableAnyRowSQL).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("runtime store: probe %s for the floor: %w", choirEventsTable, err)
	}
	return s.writeEventTableFloor()
}

// StoreFloor reports the store floor (0 for none), for observability.
func (s *Store) StoreFloor() (uint64, error) {
	if s == nil || s.texturePath == "" {
		return 0, nil
	}
	floor, found, err := storeschema.ReadFloor(filepath.Join(s.texturePath, storeschema.FloorFile))
	if err != nil || !found {
		return 0, err
	}
	return floor.Version, nil
}

// eventTableAnyRowSQL is Open's one-row probe for the floor.
const eventTableAnyRowSQL = `SELECT 1 FROM choir_events LIMIT 1`

// ErrEventTableLeaseNotReady is the refusal of the event-table writer and of
// store.event_table while the stream_seq lease is not ready on the tape.
var ErrEventTableLeaseNotReady = errors.New("the stream_seq lease is not ready")

// The stream_seq lease gate (docs/problems/stream-seq-high-water-mark-design-
// 2026-10-23.md, section 4 "When"): the writer stamps, and store.event_table
// may be turned on, only once the lease state is ready with its latest lease
// row written through the projection tape. Before the lease, a restart after
// deploy 2 would seed stream_seq by the exact read over both tables at every
// boot (104 s on the paper); with it, by one lease row. The gate reads the
// lease's own state (stream_seq_lease.go), never a copy of it.

// EventTableLeaseReady returns nil when the stream_seq lease admits the
// event-table writer, and otherwise an error wrapping
// ErrEventTableLeaseNotReady that names the lease state. It reads the
// lease's published snapshot and an atomic, so it never waits on the
// allocator.
func (s *Store) EventTableLeaseReady() error {
	if s == nil {
		return fmt.Errorf("%w: no store", ErrEventTableLeaseNotReady)
	}
	st := s.StreamSeqLeaseStats()
	if st.State != leaseReady.String() {
		return fmt.Errorf("%w: state %s (watch stream_seq_lease in /api/runtime/observability)", ErrEventTableLeaseNotReady, st.State)
	}
	if !st.OnTape || !s.lease.onTape.Load() {
		return fmt.Errorf("%w: state ready, but its lease row is not on the projection tape (seeded before a tape was bound; the next refill writes one)", ErrEventTableLeaseNotReady)
	}
	return nil
}

// EventTableWritesOn reports whether the writer stamps now: the switch on
// and the stream_seq lease ready on the tape. The switch alone is armed
// (SetEventTableWrites); a boot arms it before the lease has seeded, and the
// writer begins once the lease is ready.
func (s *Store) EventTableWritesOn() bool {
	return s != nil && s.eventTableWrites.Load() && s.EventTableLeaseReady() == nil
}

// stampsEventTable reports whether an event of this kind is stamped now: a
// bound tape, the switch on, the stream_seq lease ready with its lease on the
// tape, and the kind in the storage class. The caller holds eventMu (the
// lease state is read under it).
func (s *Store) stampsEventTable(kind types.EventKind) bool {
	return s.projectionTape != nil && s.eventTableWrites.Load() &&
		s.lease.state == leaseReady && s.lease.onTape.Load() &&
		kind.EventTableEligible()
}

// eventObjectOp is the object_recorded op of one choir.event object, stamped
// for choir_events when stamped is set. It is the only production code that
// sets ProjectionOp.Table (event_table_guard_test.go).
//
// table is the stamp: "" (og_objects), choirEventsStamp, or
// telemetryPartitionStamp.
func eventObjectOp(obj objectgraph.Object, table string) (computerevent.ProjectionOp, error) {
	body, err := json.Marshal(obj)
	if err != nil {
		return computerevent.ProjectionOp{}, fmt.Errorf("marshal event object: %w", err)
	}
	op := computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: body}
	switch table {
	case choirEventsStamp, telemetryPartitionStamp:
		op.Table = table
	}
	return op, nil
}

// eventStamp is the stamp of an event of kind: a partition when the
// partition writer stamps the kind, else choir_events when the event-table
// writer stamps it, else none. The caller holds eventMu.
func (s *Store) eventStamp(kind types.EventKind) string {
	switch {
	case s.stampsTelemetryPartition(kind):
		return telemetryPartitionStamp
	case s.stampsEventTable(kind):
		return choirEventsStamp
	}
	return ""
}

// appendStampedEvent is the acknowledged write (W1) of one storage-class
// event with the stamp. The object is the one AppendEventOG's ogPut builds,
// the refusals are the ones PutObject applies before its interceptor
// (PreflightWrite), and the op goes onto the tape as its own projection
// batch, as the interceptor would put it. Only the Table differs.
func (s *Store) appendStampedEvent(ctx context.Context, rec *types.EventRecord, table string) error {
	if s.projectionTape == nil || s.ogStore == nil {
		return fmt.Errorf("store: a stamped event needs the projection tape")
	}
	now := rec.Timestamp
	if now.IsZero() {
		now = time.Now().UTC()
	}
	obj, err := buildEventObject(rec, now)
	if err != nil {
		return fmt.Errorf("store: create object: %w", err)
	}
	if err := s.ogStore.PreflightWrite(ctx, []objectgraph.Object{obj}, nil); err != nil {
		return fmt.Errorf("store: create object: %w", err)
	}
	op, err := eventObjectOp(obj, table)
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return s.projectionTape.appendOps(ctx, []computerevent.ProjectionOp{op})
}
