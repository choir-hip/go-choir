package objectgraph

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

// commitmentRecordKind is the object kind of the addressed-record ledger
// (internal/store inbox.go). Its inbox, conversation and claim reads are the
// hot scans the record-scoped generated columns below serve
// (docs/archive/problems/guest-cpu-is-unindexed-store-scans-2026-10-14.md).
const commitmentRecordKind = ObjectKind("choir.commitment_record")

// metadataIndexColumn is one generated column over a metadata field that an
// equality lookup (ListObjectsByMetadata, ListObjectsByMetadataPage) answers
// by index seek instead of evaluating json_extract on every row of the kind.
type metadataIndexColumn struct {
	Field  string // JSON path leaf under metadata
	Column string // generated column name
	// Kind restricts the column to one object kind: the expression yields
	// NULL for every other kind, and lookups of other kinds use the JSON
	// path. Empty means every kind.
	Kind ObjectKind
	// Every column has the equality index (object_kind, column,
	// canonical_id): a canonical-ID keyset page is read in index order with
	// no sort. RecencyIndex adds (object_kind, column, updated_at) for the
	// newest-first lookups of the columns whose lists are read newest first.
	RecencyIndex bool
}

// metadataIndexColumns maps hot metadata fields to generated columns so
// lookups resolve as index seeks. The first three cover every kind. Column
// names are stable identifiers, not part of any wire protocol.
var metadataIndexColumns = []metadataIndexColumn{
	{Field: "run_id", Column: "og_meta_run_id", RecencyIndex: true},
	{Field: "trajectory_id", Column: "og_meta_trajectory_id", RecencyIndex: true},
	{Field: "channel_id", Column: "og_meta_channel_id", RecencyIndex: true},
	{Field: "inbox", Column: "og_rec_inbox", Kind: commitmentRecordKind},
	{Field: "sender_inbox", Column: "og_rec_sender_inbox", Kind: commitmentRecordKind},
	{Field: "conversation_id", Column: "og_rec_conversation_id", Kind: commitmentRecordKind},
}

// Record-scoped access paths that are not single-field equality lookups.
const (
	// recordInboxSeqIndex serves an inbox's records in a sequence range
	// (ListRecordsByInboxSeq): a cell reads only its unread range.
	recordInboxSeqColumn = "og_rec_inbox_seq"
	recordInboxSeqIndex  = "idx_og_objects_rec_inbox_seq"
	// recordClaimIndex serves the newest records that are not directives
	// (ListCommitmentClaimObjects) as a reverse index walk.
	recordClaimColumn = "og_rec_claim"
	recordClaimIndex  = "idx_og_objects_rec_claim"
)

// ChoirEventUpdatedIndex is the partial index retireOldest reads
// (store/object_retire.go): the select must carry the literal predicate
// object_kind = 'choir.event' for the planner to use it. It is in
// objectIndexes.
const ChoirEventUpdatedIndex = "idx_og_objects_choir_event_updated"

// ChoirEventRetireIndex is the partial index a telemetry retire slice reads:
// (event_kind, updated_at, event_phase) of the choir.event rows. The kind is
// the index key and the phase is tested on the index entry, so a slice reads
// only the headers of its own rows and never a body.
const ChoirEventRetireIndex = "idx_og_objects_choir_event_retire"

// ActorWakeOutboxRetireIndex is the partial index actor wake outbox retirement
// reads (store/actor_wake_retire.go): updated_at and canonical_id of the
// choir.actor_wake_outbox rows, so a bounded select ordered by
// (updated_at, canonical_id) reads its rows in order without a sort. The
// select must carry the literal predicate object_kind =
// 'choir.actor_wake_outbox' for the planner to use it. It is in objectIndexes.
const ActorWakeOutboxRetireIndex = "idx_og_objects_actor_wake_outbox_updated"

// ChoirEventKindSQL is a choir.event row's kind (metadata "kind"), or NULL
// when the metadata is not JSON: the expression of og_objects.event_kind.
const ChoirEventKindSQL = `CASE WHEN json_valid(metadata) THEN json_extract(metadata, '$.kind') END`

// ChoirEventPhaseSQLFor is the phase of the event whose body is body and
// whose metadata is meta: the payload's phase, else the metadata's, else empty.
// A body or metadata that is not JSON reads as phaseless rather than failing
// the whole statement (a projection that errors on one row would wedge
// replay). It is the only phase definition: every writer of event_phase (the
// object upsert, the event table, the vocabulary rewrite, the split
// migration) evaluates this text.
func ChoirEventPhaseSQLFor(body, meta string) string {
	return `COALESCE(
		CASE WHEN json_valid(CAST(` + body + ` AS TEXT)) THEN NULLIF(CAST(json_extract(CAST(` + body + ` AS TEXT), '$.payload.phase') AS TEXT), '') END,
		CASE WHEN json_valid(` + meta + `) THEN NULLIF(CAST(json_extract(` + meta + `, '$.phase') AS TEXT), '') END,
		'')`
}

// BodyDerivedSQL returns the SQL expressions of the two body-derived header
// columns of og_objects, over the given references to the row's kind, body
// and metadata (column references, or numbered parameters a writer binds):
//
//   - claim (og_rec_claim): for a commitment record whose body is NULL or
//     JSON, 1 when the body has no directive (missing or empty), else 0;
//     NULL for every other kind and for a non-JSON body.
//   - phase (event_phase): for a choir.event, ChoirEventPhaseSQLFor; NULL
//     for every other kind.
//
// They are the expressions the pre-split generated column og_rec_claim and
// the expression index idx_og_objects_choir_event_phase_updated evaluated,
// so a header written by any path (live, replay, vocabulary rewrite, split
// migration) holds the value the old layout computed.
func BodyDerivedSQL(kind, body, meta string) (claim, phase string) {
	bodyText := `CAST(` + body + ` AS TEXT)`
	claim = `CASE WHEN ` + kind + ` = '` + string(commitmentRecordKind) + `' THEN CASE WHEN ` + body + ` IS NULL OR json_valid(` + bodyText + `) THEN ` + recordClaimPredicateFor(bodyText) + ` END END`
	phase = `CASE WHEN ` + kind + ` = 'choir.event' THEN ` + ChoirEventPhaseSQLFor(body, meta) + ` END`
	return claim, phase
}

// bodyTextSQL is the body as text. The body column is a BLOB, and SQLite
// reads a BLOB argument of its JSON functions as JSONB, so a body is always
// cast before it meets one. In a query over og_objects joined with
// og_bodies, "body" is og_bodies.body. The text is part of the derived-key
// mark identity (derived_key_marks.go): changing it untrusts every mark.
const bodyTextSQL = `CAST(body AS TEXT)`

// jsonTextSQL is the text of the JSON scalar at path in src, as MySQL's
// JSON_UNQUOTE(JSON_EXTRACT(src, path)) gave it (the MySQL form this replaces): true and false as words,
// a missing path and a JSON null as NULL. path appears twice, so a bound
// path is bound twice (jsonTextArgs).
func jsonTextSQL(src, path string) string {
	return `CASE json_type(` + src + `, ` + path + `) WHEN 'true' THEN 'true' WHEN 'false' THEN 'false' ELSE CAST(json_extract(` + src + `, ` + path + `) AS TEXT) END`
}

// jsonTextArgs binds the path of a jsonTextSQL whose path is a placeholder.
func jsonTextArgs(path string) []any { return []any{path, path} }

// recordClaimPredicateFor is the body predicate the claim pack filters with,
// over the body text bodyText: ListObjectsByOwnerAndBody with "$.directive"
// missing or empty. og_rec_claim holds exactly it.
func recordClaimPredicateFor(bodyText string) string {
	return `(json_extract(` + bodyText + `, '$.directive') IS NULL OR CAST(json_extract(` + bodyText + `, '$.directive') AS TEXT) = '')`
}

// generatedColumn is one VIRTUAL generated column of og_objects. An empty
// Type declares no type, so the column has no affinity.
type generatedColumn struct {
	Name, Type, Expr string
}

func (g generatedColumn) ddl() string {
	if g.Type == "" {
		return g.Name + ` GENERATED ALWAYS AS (` + g.Expr + `) VIRTUAL`
	}
	return g.Name + ` ` + g.Type + ` GENERATED ALWAYS AS (` + g.Expr + `) VIRTUAL`
}

func (mc metadataIndexColumn) generatedColumn() generatedColumn {
	expr := jsonTextSQL(`metadata`, fmt.Sprintf(`'$.%s'`, mc.Field))
	if mc.Kind != "" {
		expr = fmt.Sprintf(`CASE WHEN object_kind = '%s' THEN %s END`, string(mc.Kind), expr)
	}
	return generatedColumn{Name: mc.Column, Type: "TEXT", Expr: expr}
}

func (mc metadataIndexColumn) indexName() string { return "idx_og_objects_" + mc.Column }

func (mc metadataIndexColumn) recencyIndexName() string { return mc.indexName() + "_recent" }

// recordColumns are the header-only record-scoped columns beyond the
// equality lookups. og_rec_claim reads the body, so it is a plain column the
// writers fill (BodyDerivedSQL), not a generated one.
var recordColumns = []generatedColumn{
	{Name: recordInboxSeqColumn, Type: "INTEGER", Expr: fmt.Sprintf(
		`CASE WHEN object_kind = '%s' THEN CAST(json_extract(metadata, '$.inbox_seq') AS INTEGER) END`,
		string(commitmentRecordKind))},
}

// eventKindColumn is a choir.event row's kind. It declares no type, so it
// has no affinity and `event_kind IN (?)` compares exactly as the pre-split
// expression index on ChoirEventKindSQL did.
var eventKindColumn = generatedColumn{Name: "event_kind", Expr: `CASE WHEN object_kind = 'choir.event' THEN ` + ChoirEventKindSQL + ` END`}

// derivedColumns are the generated columns of og_objects; every one reads
// only header columns.
func derivedColumns() []generatedColumn {
	columns := make([]generatedColumn, 0, len(metadataIndexColumns)+len(recordColumns)+1)
	for _, mc := range metadataIndexColumns {
		columns = append(columns, mc.generatedColumn())
	}
	columns = append(columns, recordColumns...)
	return append(columns, eventKindColumn)
}

// objectIndexes are the indexes of og_objects beyond its keys, as
// "name ON og_objects(columns)[ WHERE ...]". SQLite secondary indexes carry
// the rowid (obj_id), not canonical_id, so every index that serves a keyset
// page names canonical_id. The generated-column indexes are partial: most
// rows hold NULL there, and an equality lookup implies NOT NULL. The
// snapshot phase 1 filters on (owner_id, computer_id[, object_kind]);
// ListObjects filters on object_kind + owner_id + computer_id. Every index is
// over header columns, so an index build reads no body.
func objectIndexes() []string {
	indexes := []string{
		"idx_og_objects_updated ON og_objects(updated_at)",
		"idx_og_objects_kind_id ON og_objects(object_kind, canonical_id)",
		"idx_og_objects_owner_computer_kind ON og_objects(owner_id, computer_id, object_kind, canonical_id)",
		"idx_og_objects_kind_owner_computer ON og_objects(object_kind, owner_id, computer_id, canonical_id)",
		"idx_og_objects_kind_owner_updated ON og_objects(object_kind, owner_id, updated_at)",
	}
	for _, mc := range metadataIndexColumns {
		indexes = append(indexes, fmt.Sprintf("%s ON og_objects(object_kind, %s, canonical_id) WHERE %s IS NOT NULL", mc.indexName(), mc.Column, mc.Column))
		if mc.RecencyIndex {
			indexes = append(indexes, fmt.Sprintf("%s ON og_objects(object_kind, %s, updated_at) WHERE %s IS NOT NULL", mc.recencyIndexName(), mc.Column, mc.Column))
		}
	}
	return append(indexes,
		fmt.Sprintf("%s ON og_objects(object_kind, og_rec_inbox, %s) WHERE %s IS NOT NULL", recordInboxSeqIndex, recordInboxSeqColumn, recordInboxSeqColumn),
		fmt.Sprintf("%s ON og_objects(object_kind, owner_id, %s, updated_at, canonical_id) WHERE %s IS NOT NULL", recordClaimIndex, recordClaimColumn, recordClaimColumn),
		ChoirEventUpdatedIndex+" ON og_objects(updated_at) WHERE object_kind = 'choir.event'",
		ChoirEventRetireIndex+" ON og_objects(event_kind, updated_at, event_phase) WHERE object_kind = 'choir.event'",
		ActorWakeOutboxRetireIndex+" ON og_objects(updated_at, canonical_id) WHERE object_kind = 'choir.actor_wake_outbox'",
	)
}

// ObjectHeaderTableDDL is the og_objects header table without its secondary
// indexes (ObjectIndexDDL): the split migration creates the table, copies
// the rows, then builds the indexes one at a time.
//
// obj_id is the explicit rowid alias: a physical address inside one file,
// the key of og_bodies. An ON CONFLICT DO UPDATE and a rename of
// canonical_id keep it, and so does VACUUM INTO (an implicit rowid may be
// renumbered). It is never state: not in the witness, the fingerprints or
// the tape. og_rec_claim and event_phase are body-derived and written by the
// writer in the header statement (BodyDerivedSQL); every other derived
// column is VIRTUAL over header columns.
func ObjectHeaderTableDDL() string {
	var b strings.Builder
	b.WriteString(`
CREATE TABLE IF NOT EXISTS og_objects (
	obj_id        INTEGER PRIMARY KEY,
	canonical_id  TEXT NOT NULL UNIQUE,
	object_kind   TEXT NOT NULL,
	owner_id      TEXT NOT NULL,
	computer_id   TEXT NOT NULL DEFAULT '',
	version_id    TEXT NOT NULL DEFAULT '',
	content_hash  TEXT NOT NULL,
	metadata      TEXT NOT NULL,
	created_at    DATETIME NOT NULL,
	updated_at    DATETIME NOT NULL,
	tombstone     INTEGER NOT NULL DEFAULT 0,
	superseded_by TEXT NOT NULL DEFAULT '',
	og_rec_claim  INTEGER,
	event_phase   TEXT`)
	for _, column := range derivedColumns() {
		b.WriteString(",\n\t" + column.ddl())
	}
	b.WriteString("\n);\n")
	return b.String()
}

// ObjectBodyTableDDL is og_bodies (one row per og_objects row, keyed by its
// obj_id; a NULL body is a row whose body is NULL) and the trigger that
// drops a body with its header, on every delete path and independent of the
// connection's foreign_keys pragma.
const ObjectBodyTableDDL = `
CREATE TABLE IF NOT EXISTS og_bodies (
	obj_id INTEGER PRIMARY KEY,
	body   BLOB
);
CREATE TRIGGER IF NOT EXISTS og_objects_drop_body AFTER DELETE ON og_objects
BEGIN DELETE FROM og_bodies WHERE obj_id = OLD.obj_id; END;
`

// ObjectIndexDDL is one CREATE INDEX statement per og_objects secondary
// index, in build order.
func ObjectIndexDDL() []string {
	indexes := objectIndexes()
	out := make([]string, 0, len(indexes))
	for _, index := range indexes {
		out = append(out, "CREATE INDEX IF NOT EXISTS "+index)
	}
	return out
}

// buildSchemaDDL is the og_objects, og_bodies and og_edges DDL: the current
// schema, written once, with the generated columns in the CREATE TABLE
// (SQLite adds no STORED generated column afterwards, and a fresh database
// needs none).
func buildSchemaDDL() string {
	var b strings.Builder
	b.WriteString(ObjectHeaderTableDDL())
	b.WriteString(ObjectBodyTableDDL)
	for _, index := range ObjectIndexDDL() {
		b.WriteString(index + ";\n")
	}
	b.WriteString(`
CREATE TABLE IF NOT EXISTS og_edges (
	edge_id    TEXT NOT NULL PRIMARY KEY,
	from_id    TEXT NOT NULL,
	to_id      TEXT NOT NULL,
	kind       TEXT NOT NULL,
	metadata   TEXT NOT NULL,
	created_at DATETIME NOT NULL,
	tombstone  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_og_edges_from ON og_edges(from_id);
CREATE INDEX IF NOT EXISTS idx_og_edges_to ON og_edges(to_id);
`)
	return b.String()
}

// SchemaDDL creates the og_objects and og_edges tables if they do not
// already exist.
var SchemaDDL = buildSchemaDDL()

// SQLStore is a Store backed by a SQLite *sql.DB. It is the VM-local
// equivalent of the platform ObjectGraphStore: the same og_objects and
// og_edges tables, in the computer's own database file.
//
// A SQLStore over the write handle of a dbx.SQLiteDB writes (its one
// connection is the single writer); a SQLStore over the read pool serves
// reads and never writes. Write paths here run every statement of a
// transaction on the transaction, never on the database handle, because the
// write handle holds one connection.
type SQLStore struct {
	db *sql.DB
	// readDB, when set on a write store, is the WAL read pool of the same
	// database. The read-only checks that run before the interceptor use it,
	// so they do not queue behind the single writer.
	readDB    *sql.DB
	intercept MutationInterceptor
	validate  WriteValidator
	// derived is the state of the og_key_index side table (derived_keys.go),
	// shared by the write and read stores of one database.
	derived *DerivedKeys
	// snapshotSem serializes full-scope filtered snapshots through one slot
	// per SQLStore: four concurrent ReadObjectSnapshotFiltered calls
	// materialized four whole scopes at once (~7.7 GiB OOM on the paper VM,
	// docs/problems/paper-oom-and-premature-capture-desk-cutover-2026-12-21.md).
	// One at a time still leaves the rest of the read pool for /health and
	// point reads.
	snapshotSem    chan struct{}
	beforeSnapshot func(context.Context)
	// snapshotFailureSink is a per-store test seam for capturing failure-only
	// ReadObjectSnapshotFiltered aggregate timings without global hooks or
	// normal-path logging. Nil in production (logs via log.Print on failure).
	snapshotFailureSink atomic.Pointer[func(SnapshotFilteredFailureTiming)]
	// snapshotAfterIDsHook, snapshotBeforeSortHook, and snapshotAfterSortHook
	// are per-store test seams for deterministic isolation and cancellation-phase
	// tests on readSnapshotObjectsUnfiltered without package globals.
	snapshotAfterIDsHook   func()
	snapshotBeforeSortHook func()
	snapshotAfterSortHook  func()
	// storySourceGen and storyIndexGen count committed mutations of the
	// story-index inputs (document, revision, library head) and its rows
	// (choir.story_index). The store's story-index cache compares them to
	// invalidate on any committed write, including direct PutBatch writes and
	// the projection-tape intercept path.
	storySourceGen atomic.Uint64
	storyIndexGen  atomic.Uint64
}

// storySourceKinds is the set of object kinds whose writes change the story
// index's inputs, and storyIndexKind is the index kind itself.
var storySourceKinds = map[ObjectKind]bool{
	"choir.texture_document":   true,
	"choir.texture_revision":   true,
	"choir.story_library_head": true,
}

const storyIndexKind = ObjectKind("choir.story_index")

// noteStoryWrite bumps the story generations after a committed write of
// objs. It is conservative: any write to a source kind invalidates the
// published cache, and any write to the index kind invalidates the listed
// cache.
func (s *SQLStore) noteStoryWrite(objs []Object) {
	if s == nil {
		return
	}
	var source, index bool
	for _, obj := range objs {
		if storySourceKinds[obj.ObjectKind] {
			source = true
		}
		if obj.ObjectKind == storyIndexKind {
			index = true
		}
	}
	if source {
		s.storySourceGen.Add(1)
	}
	if index {
		s.storyIndexGen.Add(1)
	}
}

// NoteStoryKind bumps the story generation for one committed object kind (used
// by projection-batch commit and recovery paths that bypass PutObject/PutBatch).
func (s *SQLStore) NoteStoryKind(kind ObjectKind) {
	if s == nil {
		return
	}
	if storySourceKinds[kind] {
		s.storySourceGen.Add(1)
	}
	if kind == storyIndexKind {
		s.storyIndexGen.Add(1)
	}
}

// NoteStoryDelete bumps both story generations after a committed delete or
// retire whose affected kinds are not enumerated.
func (s *SQLStore) NoteStoryDelete() {
	s.noteStoryDelete()
}

// noteStoryDelete bumps both story generations after a committed delete: the
// id alone does not say which kind was removed, so both caches invalidate.
func (s *SQLStore) noteStoryDelete() {
	if s == nil {
		return
	}
	s.storySourceGen.Add(1)
	s.storyIndexGen.Add(1)
}

// StoryIndexGenerations returns the committed story source and index write
// generations. The store's story-index cache uses them to avoid full-kind
// reads when neither generation has moved since it cached a view.
func (s *SQLStore) StoryIndexGenerations() (sourceGen, indexGen uint64) {
	if s == nil {
		return 0, 0
	}
	return s.storySourceGen.Load(), s.storyIndexGen.Load()
}

// readObjectSnapshotFilteredCalls counts both filtered and projected SQL reads
// so tests can prove a read path stays off the full-scope snapshot slot.
var readObjectSnapshotFilteredCalls atomic.Uint64

// ReadObjectSnapshotFilteredCalls reports the combined count of filtered and
// projected calls, both of which contend for the same snapshot slot.
func ReadObjectSnapshotFilteredCalls() uint64 {
	return readObjectSnapshotFilteredCalls.Load()
}

type batchConditionsKey struct{}

func withBatchConditions(ctx context.Context, conditions []ObjectCondition) context.Context {
	return context.WithValue(ctx, batchConditionsKey{}, append([]ObjectCondition(nil), conditions...))
}

// BatchConditions returns the conditions of the guarded batch ctx belongs to
// (PutBatchConditional, PutBatchSegments with conditions, DeleteObject), or
// nil. The interceptor sees only plain object ops, so the context is how the
// conditions reach whatever commits them: the projection's dry run checks them
// again, serialized with every other append, before anything is pinned or sent
// (CheckConditions). They are an admission guard only, never part of the tape.
func BatchConditions(ctx context.Context) []ObjectCondition {
	v, _ := ctx.Value(batchConditionsKey{}).([]ObjectCondition)
	return v
}

// ConditionalBatch reports whether ctx belongs to a guarded batch, which must
// not share a tape event with other writers' ops.
func ConditionalBatch(ctx context.Context) bool { return len(BatchConditions(ctx)) > 0 }

// MutationInterceptor receives durable object/edge mutations before SQL.
// When set, PutObject/PutEdge/PutBatch/DeleteObject do not write SQL;
// the interceptor must append+project instead. Projector SQL bypasses this.
type MutationInterceptor func(ctx context.Context, objects []Object, edges []Edge) error

// WriteValidator inspects durable object/edge mutations before SQL and
// before any MutationInterceptor. A non-nil error refuses the write. The
// vocabulary cutover uses this to fail closed on stale-desk writes.
type WriteValidator func(ctx context.Context, objects []Object, edges []Edge) error

func (s *SQLStore) SetMutationInterceptor(fn MutationInterceptor) {
	if s == nil {
		return
	}
	s.intercept = fn
}

func (s *SQLStore) SetWriteValidator(fn WriteValidator) {
	if s == nil {
		return
	}
	s.validate = fn
}

// JSONFieldMatch is one JSON field predicate for an object lookup.
// JSONPath is passed as a query argument (for example, "$.run_id"), never
// interpolated into SQL. MissingMatchesEmpty lets legacy JSON bodies whose
// omitempty field is absent match the current empty-string representation.
//
// MissingOrNotIn, when set, makes the match "the field is missing, null or
// not one of these values" (Value is ignored). A missing field is kept:
// COALESCE turns it to ” before NOT IN, which would otherwise be NULL and
// drop the row.
type JSONFieldMatch struct {
	JSONPath            string
	Value               string
	MissingMatchesEmpty bool
	MissingOrNotIn      []string
}

// forecastKinds are the forecast kinds a precommit record may carry in
// $.precommit.forecast_kind. The claim reads exclude them: a forecast is a
// precommitment written for scoring, not a desk's claim.
var forecastKinds = [...]string{"read", "collision", "prominence", "child", "lesson_effect", "retire", "delegation_forecast"}

// ForecastKindList returns a copy of the forecast kinds the claim reads
// exclude, so no caller can change the exclusion set.
func ForecastKindList() []string { return append([]string(nil), forecastKinds[:]...) }

// forecastKindPath is the body path of a precommit's forecast kind.
const forecastKindPath = "$.precommit.forecast_kind"

// notForecastSQL is the predicate "the body carries no forecast kind", over
// a body text expression src, with its arguments. COALESCE keeps old rows
// that have no kind (or no body).
func notForecastSQL(src string) (string, []any) {
	return `COALESCE(json_extract(` + src + `, ?), '') NOT IN (` + strings.TrimSuffix(strings.Repeat("?,", len(forecastKinds)), ",") + `)`,
		append([]any{forecastKindPath}, stringsToAny(forecastKinds[:])...)
}

func stringsToAny(in []string) []any {
	out := make([]any, len(in))
	for i, v := range in {
		out[i] = v
	}
	return out
}

// NewSQLStore returns a SQLStore backed by the given *sql.DB. The caller
// must call EnsureSchema (on the write handle) before using the store.
func NewSQLStore(db *sql.DB) *SQLStore {
	return &SQLStore{db: db, derived: newDerivedKeys(), snapshotSem: make(chan struct{}, 1)}
}

// SetBeforeSnapshot installs a callback before sharing the store. It runs
// after acquiring the full-snapshot slot and before opening any transaction.
// The callback must respect ctx and must not reenter snapshot acquisition.
func (s *SQLStore) SetBeforeSnapshot(fn func(context.Context)) { s.beforeSnapshot = fn }

// SetReadDB routes the read-only checks that precede the mutation interceptor
// (batch conditions, the object DeleteObject tombstones) to db, a WAL read pool
// on the same database file. Those reads run outside any write transaction and
// see every committed write. Call it before the store is shared.
func (s *SQLStore) SetReadDB(db *sql.DB) {
	if s != nil {
		s.readDB = db
	}
}

func (s *SQLStore) readerDB() *sql.DB {
	if s.readDB != nil {
		return s.readDB
	}
	return s.db
}

// acquireSnapshotSlot waits for the store's single full-scope snapshot slot,
// respecting ctx while it waits. The returned release is idempotent.
func (s *SQLStore) acquireSnapshotSlot(ctx context.Context) (func(), error) {
	if s.snapshotSem == nil {
		s.snapshotSem = make(chan struct{}, 1)
	}
	select {
	case s.snapshotSem <- struct{}{}:
		return func() { <-s.snapshotSem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// EnsureSchema creates the og_objects, og_bodies and og_edges tables if they
// do not already exist. Safe to call multiple times. A store in the pre-split
// layout (og_objects with a body column) is migrated before this runs
// (store/header_body_split.go); the DDL here fails on one.
func (s *SQLStore) EnsureSchema(ctx context.Context) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("objectgraph sql: nil store")
	}
	doneDDL := BootPhase("store: open", "objectgraph-schema/schema-ddl")
	_, err := s.db.ExecContext(ctx, SchemaDDL)
	doneDDL(err)
	if err != nil {
		return fmt.Errorf("objectgraph sql: ensure schema: %w", err)
	}
	// The derived-key side table is created empty: nothing here scales with
	// og_objects. Its rows are written by the writers and checked online
	// after the listener is up (derived_keys.go).
	s.ensureDerivedKeysTable(ctx)
	return nil
}

// metadataColumnFor returns the generated column that answers
// metadata.<jsonPath> = value for kind, if any. The column name comes from
// the fixed metadataIndexColumns table, never from the caller.
func metadataColumnFor(kind, jsonPath string) (metadataIndexColumn, bool) {
	leaf, ok := strings.CutPrefix(jsonPath, "$.")
	if !ok {
		return metadataIndexColumn{}, false
	}
	for _, mc := range metadataIndexColumns {
		if mc.Field != leaf {
			continue
		}
		if mc.Kind != "" && string(mc.Kind) != kind {
			continue
		}
		return mc, true
	}
	return metadataIndexColumn{}, false
}

// PreflightWrite runs the refusals PutObject and PutBatch apply before they
// hand a mutation to the projection interceptor: the write gate (an
// unregistered kind) and the configured write validator. A caller that holds a
// mutation back and appends it later (the telemetry sealer) calls it at the
// moment the write would have been made, so a refusal still reaches the caller
// that issued the write.
func (s *SQLStore) PreflightWrite(ctx context.Context, objects []Object, edges []Edge) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("objectgraph sql: nil store")
	}
	if err := CheckWriteAs(ctx, objects, edges); err != nil {
		return err
	}
	if s.validate != nil {
		return s.validate(ctx, objects, edges)
	}
	return nil
}

func (s *SQLStore) PutObject(ctx context.Context, obj Object) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("objectgraph sql: nil store")
	}
	if err := CheckWriteAs(ctx, []Object{obj}, nil); err != nil {
		return err
	}
	// validate + intercept run before any database work: intercept is the
	// projection append path (network CAS + event write) and must not hold
	// the write connection across a host round-trip.
	if s.validate != nil {
		if err := s.validate(ctx, []Object{obj}, nil); err != nil {
			return err
		}
	}
	if s.intercept != nil {
		if err := s.intercept(ctx, []Object{obj}, nil); err != nil {
			return err
		}
		s.noteStoryWrite([]Object{obj})
		return nil
	}
	// The header and the body are two statements, so every write is a
	// transaction; a kind with derived keys is written with them in it.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("objectgraph sql: put object: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := WriteObjectTx(ctx, tx, obj); err != nil {
		return fmt.Errorf("objectgraph sql: put object: %w", err)
	}
	s.derived.Maintain(ctx, tx, obj.CanonicalID, obj.ObjectKind)
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("objectgraph sql: put object: commit: %w", err)
	}
	s.noteStoryWrite([]Object{obj})
	return nil
}

// ObjectHeaderUpsertSQL is the og_objects header upsert every writer shares
// (PutObject, putBatchTx, the store's projector): ObjectHeaderUpsertArgs
// binds ?1..?11 to the header columns and ?12 to the body, which is read only
// to compute og_rec_claim and event_phase (BodyDerivedSQL) and is never
// stored in the header. It returns the row's obj_id: an existing row keeps
// its obj_id (ON CONFLICT DO UPDATE never deletes the row; REPLACE would,
// and is forbidden on og_objects).
var ObjectHeaderUpsertSQL = func() string {
	claim, phase := BodyDerivedSQL(`?2`, `?12`, `?7`)
	return `INSERT INTO og_objects
		(canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, metadata, created_at, updated_at, tombstone, superseded_by, og_rec_claim, event_phase)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ` + claim + `, ` + phase + `)
		ON CONFLICT (canonical_id) DO UPDATE SET
			object_kind = excluded.object_kind,
			owner_id = excluded.owner_id,
			computer_id = excluded.computer_id,
			version_id = excluded.version_id,
			content_hash = excluded.content_hash,
			metadata = excluded.metadata,
			updated_at = excluded.updated_at,
			tombstone = excluded.tombstone,
			superseded_by = excluded.superseded_by,
			og_rec_claim = excluded.og_rec_claim,
			event_phase = excluded.event_phase
		RETURNING obj_id`
}()

// ObjectBodyUpsertSQL writes the body of the header whose obj_id is ?1:
// ObjectBodyUpsertArgs binds it.
const ObjectBodyUpsertSQL = `INSERT INTO og_bodies (obj_id, body) VALUES (?1, ?2)
		ON CONFLICT (obj_id) DO UPDATE SET body = excluded.body`

// ObjectHeaderUpsertArgs binds ObjectHeaderUpsertSQL for obj, as given (the
// projector normalizes metadata and timestamps before it calls this).
func ObjectHeaderUpsertArgs(obj Object) []any {
	return []any{obj.CanonicalID, string(obj.ObjectKind), obj.OwnerID, obj.ComputerID,
		obj.VersionID, obj.ContentHash, string(obj.Metadata),
		obj.CreatedAt.UTC(), obj.UpdatedAt.UTC(), obj.Tombstone,
		obj.SupersededBy, obj.Body}
}

// ObjectBodyUpsertArgs binds ObjectBodyUpsertSQL for obj's body under objID.
func ObjectBodyUpsertArgs(objID int64, obj Object) []any {
	return []any{objID, obj.Body}
}

// ObjectWriteTx is what WriteObjectTx writes through: a *sql.Tx (or the
// write handle's single connection inside a transaction).
type ObjectWriteTx interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// WriteObjectTx writes obj's header and body inside the caller's
// transaction and returns its obj_id. The caller runs derived-key upkeep
// (DerivedKeys.Maintain) after it, in the same transaction.
func WriteObjectTx(ctx context.Context, x ObjectWriteTx, obj Object) (int64, error) {
	var objID int64
	if err := x.QueryRowContext(ctx, ObjectHeaderUpsertSQL, ObjectHeaderUpsertArgs(obj)...).Scan(&objID); err != nil {
		return 0, fmt.Errorf("write object header %s: %w", obj.CanonicalID, err)
	}
	if _, err := x.ExecContext(ctx, ObjectBodyUpsertSQL, ObjectBodyUpsertArgs(objID, obj)...); err != nil {
		return 0, fmt.Errorf("write object body %s: %w", obj.CanonicalID, err)
	}
	return objID, nil
}

// WriteObjectStmts is WriteObjectTx through prepared statements of
// ObjectHeaderUpsertSQL and ObjectBodyUpsertSQL, already bound to the
// caller's transaction (tx.StmtContext): the replay projector's form.
func WriteObjectStmts(ctx context.Context, header, body *sql.Stmt, obj Object) (int64, error) {
	var objID int64
	if err := header.QueryRowContext(ctx, ObjectHeaderUpsertArgs(obj)...).Scan(&objID); err != nil {
		return 0, fmt.Errorf("write object header %s: %w", obj.CanonicalID, err)
	}
	if _, err := body.ExecContext(ctx, ObjectBodyUpsertArgs(objID, obj)...); err != nil {
		return 0, fmt.Errorf("write object body %s: %w", obj.CanonicalID, err)
	}
	return objID, nil
}

// objectColumnsSQL is the select list of every full-object read: the header
// h and the body b of `og_objects h LEFT JOIN og_bodies b ON b.obj_id =
// h.obj_id` (objectFromSQL), scanned by scanObject. The LEFT JOIN keeps the
// header the outer loop, so the planner never scans bodies first; b.obj_id
// is NULL for a header without a body row, which scanObject refuses.
const objectColumnsSQL = `h.canonical_id, h.object_kind, h.owner_id, h.computer_id, h.version_id, h.content_hash, b.obj_id, b.body, h.metadata, h.created_at, h.updated_at, h.tombstone, h.superseded_by`

// objectFromSQL is the FROM clause of every full-object read.
const objectFromSQL = ` FROM og_objects h LEFT JOIN og_bodies b ON b.obj_id = h.obj_id`

// objectSelectSQL is SELECT objectColumnsSQL objectFromSQL.
const objectSelectSQL = `SELECT ` + objectColumnsSQL + objectFromSQL

func (s *SQLStore) GetObject(ctx context.Context, id string) (Object, error) {
	if s == nil || s.db == nil {
		return Object{}, fmt.Errorf("objectgraph sql: nil store")
	}
	obj, err := scanObject(s.db.QueryRowContext(ctx, objectSelectSQL+` WHERE h.canonical_id = ?`, id))
	if err != nil {
		return obj, err
	}
	if err := checkReadKind(ctx, obj.ObjectKind); err != nil {
		return Object{}, err
	}
	return obj, nil
}

func (s *SQLStore) ListObjects(ctx context.Context, filter ListFilter) ([]Object, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("objectgraph sql: nil store")
	}
	if filter.Kind != "" {
		if err := checkReadKind(ctx, filter.Kind); err != nil {
			return nil, err
		}
	}
	query := objectSelectSQL + ` WHERE 1=1`
	var args []any
	if filter.Kind != "" {
		query += ` AND h.object_kind = ?`
		args = append(args, string(filter.Kind))
	}
	if filter.OwnerID != "" {
		query += ` AND h.owner_id = ?`
		args = append(args, filter.OwnerID)
	}
	if filter.ComputerID != "" {
		query += ` AND h.computer_id = ?`
		args = append(args, filter.ComputerID)
	}
	if filter.Tombstone != nil {
		query += ` AND h.tombstone = ?`
		args = append(args, *filter.Tombstone)
	}
	query += ` ORDER BY h.updated_at DESC LIMIT ?`
	args = append(args, NormalizedLimit(filter.Limit))
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: list objects: %w", err)
	}
	defer rows.Close()
	var out []Object
	for rows.Next() {
		obj, err := scanObject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, obj)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("objectgraph sql: iterate objects: %w", err)
	}
	if filter.Kind == "" {
		return readableObjects(ctx, out), nil
	}
	return out, nil
}

// ReadObjectSnapshot returns the complete owner/computer object scope from one
// serializable read transaction. Callers filter the immutable result in memory
// so state and its event watermark cannot come from different commits.
func (s *SQLStore) ReadObjectSnapshot(ctx context.Context, ownerID, computerID string) ([]Object, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("objectgraph sql: nil store")
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return nil, fmt.Errorf("objectgraph sql: snapshot owner_id and computer_id are required")
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: begin snapshot tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, objectSelectSQL+` WHERE h.owner_id = ? AND h.computer_id = ? ORDER BY h.canonical_id`, ownerID, computerID)
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: query snapshot: %w", err)
	}
	defer rows.Close()
	var objects []Object
	for rows.Next() {
		obj, scanErr := scanObject(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		objects = append(objects, obj)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("objectgraph sql: iterate snapshot: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("objectgraph sql: snapshot commit: %w", err)
	}
	return readableObjects(ctx, objects), nil
}

// snapshotFetchBatch bounds each phase-2 IN list (attachBodies,
// snapshotFetchByID).
const snapshotFetchBatch = 256

// snapshotHeadersSQL is ReadObjectSnapshotFiltered's phase 1 when kinds is
// empty or keep is non-nil: the headers of the scope's objects in canonical_id
// order, with no body.
func snapshotHeadersSQL(nKinds int) string {
	query := `SELECT ` + headerColumnsSQL + ` FROM og_objects WHERE owner_id = ? AND computer_id = ?`
	if nKinds > 0 {
		query += ` AND object_kind IN (` + strings.TrimSuffix(strings.Repeat("?,", nKinds), ",") + `)`
	}
	return query + ` ORDER BY canonical_id`
}

// snapshotKindObjIDsSQL scans only obj_id for one kind in (owner_id,
// computer_id) from covering index idx_og_objects_kind_owner_computer, with no
// temp B-tree sorter and no og_objects/og_bodies table lookups.
const snapshotKindObjIDsSQL = `SELECT obj_id FROM og_objects WHERE object_kind = ? AND owner_id = ? AND computer_id = ?`

// snapshotObjectsByIDSQL reads n full objects (headers + bodies) in ascending
// INTEGER PRIMARY KEY (obj_id) order in one pass, reusing objectColumnsSQL and
// objectFromSQL so the scan contract stays in one place. Selecting b.obj_id
// distinguishes SQL NULL body from a missing og_bodies row.
func snapshotObjectsByIDSQL(n int) string {
	return `SELECT h.obj_id, ` + objectColumnsSQL + objectFromSQL + ` WHERE h.obj_id IN (` + strings.TrimSuffix(strings.Repeat("?,", n), ",") + `) ORDER BY h.obj_id`
}

// snapshotProjectedByIDSQL reads only the columns required by typed scope cold
// loads (canonical_id, object_kind, content_hash, tombstone, b.obj_id, b.body)
// in ascending INTEGER PRIMARY KEY (obj_id) order, keeping b.obj_id so missing
// og_bodies rows still fail with ErrMissingBody even on tombstoned headers.
func snapshotProjectedByIDSQL(n int) string {
	return `SELECT h.obj_id, h.canonical_id, h.object_kind, h.content_hash, h.tombstone, b.obj_id, b.body` + objectFromSQL + ` WHERE h.obj_id IN (` + strings.TrimSuffix(strings.Repeat("?,", n), ",") + `) ORDER BY h.obj_id`
}

func dedupSnapshotKinds(kinds []ObjectKind) []ObjectKind {
	if len(kinds) <= 1 {
		return kinds
	}
	seen := make(map[ObjectKind]struct{}, len(kinds))
	out := make([]ObjectKind, 0, len(kinds))
	for _, k := range kinds {
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	return out
}

// readSnapshotObjectsUnfiltered executes kind-scoped unfiltered (keep == nil)
// snapshots inside one ReadOnly tx without SQLite's multi-kind temp B-tree
// sorter and without retaining separate []HeaderRow and []Object slices.
//
// Failure timing semantics on this joined path:
//   - header_query: pre-query ctx cancellation or covering-index QueryContext failure.
//   - header_iter: covering-index obj_id scan / sort failures; IDsSelected holds
//     the full scope obj_id count once Step 1 completes.
//   - body_fetch: joined (og_objects LEFT JOIN og_bodies) rowid-batch queries
//     and scans; HeadersScanned/HeadersKept/HeadersTombstone reflect partial
//     joined rows scanned so far (distinguished from full scope IDsSelected),
//     while BodiesFetched/BodyBytes count rows whose body row was present.
//   - canon_sort: final in-place canonical_id sort (CanonSort duration), checked
//     for context cancellation both before and after sorting.
func (s *SQLStore) readSnapshotObjectsUnfiltered(ctx context.Context, tx *sql.Tx, ownerID, computerID string, kinds []ObjectKind, timing *SnapshotFilteredFailureTiming) ([]Object, string, error) {
	dedupKinds := dedupSnapshotKinds(kinds)
	var objIDs []int64
	for _, k := range dedupKinds {
		if err := ctx.Err(); err != nil {
			return nil, "header_query", fmt.Errorf("objectgraph sql: snapshot headers: %w", err)
		}
		qStart := time.Now()
		rows, err := tx.QueryContext(ctx, snapshotKindObjIDsSQL, string(k), ownerID, computerID)
		timing.HeaderQuery += time.Since(qStart)
		if err != nil {
			return nil, "header_query", fmt.Errorf("objectgraph sql: snapshot headers: %w", err)
		}
		iStart := time.Now()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				timing.HeaderIter += time.Since(iStart)
				return nil, "header_iter", fmt.Errorf("objectgraph sql: scan snapshot header id: %w", err)
			}
			objIDs = append(objIDs, id)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			timing.HeaderIter += time.Since(iStart)
			return nil, "header_iter", fmt.Errorf("objectgraph sql: iterate snapshot header ids: %w", err)
		}
		rows.Close()
		timing.HeaderIter += time.Since(iStart)
	}
	timing.IDsSelected = len(objIDs)
	if len(objIDs) == 0 {
		return nil, "", nil
	}

	sortIDStart := time.Now()
	slices.Sort(objIDs)
	objects := make([]Object, 0, len(objIDs))
	argsBuf := make([]any, snapshotFetchBatch)
	timing.HeaderIter += time.Since(sortIDStart)

	if s.snapshotAfterIDsHook != nil {
		s.snapshotAfterIDsHook()
	}

	for start := 0; start < len(objIDs); start += snapshotFetchBatch {
		if err := ctx.Err(); err != nil {
			return nil, "body_fetch", fmt.Errorf("objectgraph sql: fetch bodies: %w", err)
		}
		batch := objIDs[start:min(start+snapshotFetchBatch, len(objIDs))]
		timing.BodyBatches++
		args := argsBuf[:len(batch)]
		for i, id := range batch {
			if j := start + i; j > 0 && objIDs[j-1] == id {
				return nil, "body_fetch", fmt.Errorf("%w: duplicate obj_id in snapshot", ErrMissingBody)
			}
			args[i] = id
		}
		batchStart := time.Now()
		rows, err := tx.QueryContext(ctx, snapshotObjectsByIDSQL(len(batch)), args...)
		if err != nil {
			timing.BodyFetch += time.Since(batchStart)
			return nil, "body_fetch", fmt.Errorf("objectgraph sql: fetch bodies: %w", err)
		}
		n := 0
		for rows.Next() {
			var objID int64
			obj, bodyObjID, err := scanObjectRow(rows, &objID)
			if err != nil {
				rows.Close()
				timing.BodyFetch += time.Since(batchStart)
				return nil, "body_fetch", err
			}
			if n >= len(batch) || objID != batch[n] {
				rows.Close()
				timing.BodyFetch += time.Since(batchStart)
				return nil, "body_fetch", fmt.Errorf("%w: unexpected obj_id in snapshot", ErrMissingBody)
			}
			timing.HeadersScanned++
			if obj.Tombstone {
				timing.HeadersTombstone++
			}
			timing.HeadersKept++
			if !bodyObjID.Valid || bodyObjID.Int64 != objID {
				rows.Close()
				timing.BodyFetch += time.Since(batchStart)
				return nil, "body_fetch", fmt.Errorf("%w: %s", ErrMissingBody, obj.CanonicalID)
			}
			objects = append(objects, obj)
			timing.BodiesFetched++
			timing.BodyBytes += int64(len(obj.Body))
			n++
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			timing.BodyFetch += time.Since(batchStart)
			return nil, "body_fetch", fmt.Errorf("objectgraph sql: iterate bodies: %w", err)
		}
		rows.Close()
		timing.BodyFetch += time.Since(batchStart)
		if n != len(batch) {
			return nil, "body_fetch", fmt.Errorf("%w: missing snapshot object in batch", ErrMissingBody)
		}
	}

	objIDs = nil
	clear(argsBuf)

	if s.snapshotBeforeSortHook != nil {
		s.snapshotBeforeSortHook()
	}
	if err := ctx.Err(); err != nil {
		return nil, "canon_sort", fmt.Errorf("objectgraph sql: sort snapshot objects: %w", err)
	}

	// Restore exact canonical_id ASC order matching SQLite BINARY collation.
	canonStart := time.Now()
	slices.SortFunc(objects, func(a, b Object) int { return cmp.Compare(a.CanonicalID, b.CanonicalID) })
	timing.CanonSort = time.Since(canonStart)

	if s.snapshotAfterSortHook != nil {
		s.snapshotAfterSortHook()
	}
	if err := ctx.Err(); err != nil {
		return nil, "canon_sort", fmt.Errorf("objectgraph sql: sort snapshot objects: %w", err)
	}
	return objects, "", nil
}

// ReadObjectSnapshotFiltered is the scoped variant of ReadObjectSnapshot for
// hot paths that need only a subset of the computer's objects. It runs both
// phases inside one serializable read-only transaction so the result is
// consistent: phase one reads the headers (no body) of the requested kinds
// and applies keep(kind, metadata) to decide membership, and phase two reads
// the survivors' bodies from og_bodies by obj_id.
// Returned objects are sorted by canonical_id, matching ReadObjectSnapshot.

func (s *SQLStore) ReadObjectSnapshotFiltered(ctx context.Context, ownerID, computerID string, kinds []ObjectKind, keep func(kind ObjectKind, metadata json.RawMessage) bool) ([]Object, error) {
	readObjectSnapshotFilteredCalls.Add(1)
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("objectgraph sql: nil store")
	}
	if err := checkReadKinds(ctx, kinds); err != nil {
		return nil, err
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return nil, fmt.Errorf("objectgraph sql: snapshot owner_id and computer_id are required")
	}
	// One full-scope snapshot materialized at a time per SQLStore, so
	// concurrent callers queue instead of each holding a whole decoded scope
	// in memory and starving the read pool.
	started := time.Now()
	timing := SnapshotFilteredFailureTiming{
		KindsCount: len(kinds),
		Filtered:   keep != nil,
	}
	fail := func(phase string, err error) ([]Object, error) {
		timing.Kinds = safeRegisteredKindSummary(kinds)
		timing.Phase = phase
		timing.ErrKind = classifySnapshotFailureErr(ctx, err)
		timing.Total = time.Since(started)
		s.emitSnapshotFailure(timing)
		return nil, err
	}

	slotStart := time.Now()
	release, err := s.acquireSnapshotSlot(ctx)
	timing.SlotWait = time.Since(slotStart)
	if err != nil {
		return fail("slot", err)
	}
	defer release()
	if s.beforeSnapshot != nil {
		gapStart := time.Now()
		s.beforeSnapshot(ctx)
		timing.SnapshotGap = time.Since(gapStart)
		if err := ctx.Err(); err != nil {
			return fail("snapshot_gap", fmt.Errorf("objectgraph sql: before snapshot tx: %w", err))
		}
	}
	beginStart := time.Now()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	timing.BeginTx = time.Since(beginStart)
	if err != nil {
		return fail("begin_tx", fmt.Errorf("objectgraph sql: begin snapshot tx: %w", err))
	}
	defer func() { _ = tx.Rollback() }()

	// Kind-scoped unfiltered reads (len(kinds) > 0 && keep == nil) avoid
	// SQLite's multi-kind temp B-tree sorter and two-array retention by
	// collecting obj_ids from the covering index and fetching headers+bodies
	// in one ascending rowid-batch pass.
	if len(kinds) > 0 && keep == nil {
		objects, failPhase, err := s.readSnapshotObjectsUnfiltered(ctx, tx, ownerID, computerID, kinds, &timing)
		if err != nil {
			return fail(failPhase, err)
		}
		commitStart := time.Now()
		if err := tx.Commit(); err != nil {
			timing.Commit = time.Since(commitStart)
			return fail("commit", fmt.Errorf("objectgraph sql: snapshot commit: %w", err))
		}
		return objects, nil
	}

	// Phase 1: headers only for the requested kinds.
	args := []any{ownerID, computerID}
	for _, k := range kinds {
		args = append(args, string(k))
	}
	hdrQueryStart := time.Now()
	rows, err := tx.QueryContext(ctx, snapshotHeadersSQL(len(kinds)), args...)
	timing.HeaderQuery = time.Since(hdrQueryStart)
	if err != nil {
		return fail("header_query", fmt.Errorf("objectgraph sql: snapshot headers: %w", err))
	}
	hdrIterStart := time.Now()
	var kept []HeaderRow
	for rows.Next() {
		h, err := scanHeader(rows)
		if err != nil {
			rows.Close()
			timing.HeaderIter = time.Since(hdrIterStart)
			return fail("header_iter", err)
		}
		timing.HeadersScanned++
		if h.Tombstone {
			timing.HeadersTombstone++
		}
		if keep == nil || keep(h.ObjectKind, h.Metadata) {
			kept = append(kept, h)
			timing.HeadersKept++
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		timing.HeaderIter = time.Since(hdrIterStart)
		return fail("header_iter", fmt.Errorf("objectgraph sql: iterate snapshot headers: %w", err))
	}
	rows.Close()
	timing.HeaderIter = time.Since(hdrIterStart)
	if len(kept) == 0 {
		commitStart := time.Now()
		if err := tx.Commit(); err != nil {
			timing.Commit = time.Since(commitStart)
			return fail("commit", fmt.Errorf("objectgraph sql: snapshot commit: %w", err))
		}
		return nil, nil
	}

	// Phase 2: the survivors' bodies by obj_id, in phase 1's order.
	bodyStart := time.Now()
	var bodyStats snapshotBodyStats
	objects, err := attachBodiesWithStats(ctx, tx, kept, &bodyStats)
	timing.BodyFetch = time.Since(bodyStart)
	timing.BodyBatches = bodyStats.batches
	timing.BodiesFetched = bodyStats.fetched
	timing.BodyBytes = bodyStats.bytes
	if err != nil {
		return fail("body_fetch", err)
	}
	commitStart := time.Now()
	if err := tx.Commit(); err != nil {
		timing.Commit = time.Since(commitStart)
		return fail("commit", fmt.Errorf("objectgraph sql: snapshot commit: %w", err))
	}
	if len(kinds) == 0 {
		return readableObjects(ctx, objects), nil
	}
	return objects, nil
}

// ReadObjectSnapshotProjected implements ProjectedSnapshotStore for narrow
// kind-scoped live cold loads (such as worldmachine.Store.loadSnapshot).
// It enforces the same custody checks, snapshot slot serialization,
// beforeSnapshot WAL handoff, single ReadOnly transaction, covering-index
// obj_id scan, ascending 256-rowid LEFT JOIN, ErrMissingBody check (including
// tombstoned rows), and failure-timing redaction as ReadObjectSnapshotFiltered,
// while projecting only the 5 needed columns, skipping tombstones after body
// verification, and closing the SQLite ReadOnly transaction BEFORE restoring
// canonical_id ASC order.
func (s *SQLStore) ReadObjectSnapshotProjected(ctx context.Context, ownerID, computerID string, kinds []ObjectKind) ([]ProjectedScopeObject, error) {
	readObjectSnapshotFilteredCalls.Add(1)
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("objectgraph sql: nil store")
	}
	if len(kinds) == 0 {
		return nil, fmt.Errorf("objectgraph sql: projected snapshot requires at least one object kind")
	}
	if err := checkReadKinds(ctx, kinds); err != nil {
		return nil, err
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return nil, fmt.Errorf("objectgraph sql: snapshot owner_id and computer_id are required")
	}
	started := time.Now()
	timing := SnapshotFilteredFailureTiming{
		Projected:  true,
		KindsCount: len(kinds),
		Filtered:   false,
	}
	fail := func(phase string, err error) ([]ProjectedScopeObject, error) {
		timing.Kinds = safeRegisteredKindSummary(kinds)
		timing.Phase = phase
		timing.ErrKind = classifySnapshotFailureErr(ctx, err)
		timing.Total = time.Since(started)
		s.emitSnapshotFailure(timing)
		return nil, err
	}

	slotStart := time.Now()
	release, err := s.acquireSnapshotSlot(ctx)
	timing.SlotWait = time.Since(slotStart)
	if err != nil {
		return fail("slot", err)
	}
	defer release()
	if s.beforeSnapshot != nil {
		gapStart := time.Now()
		s.beforeSnapshot(ctx)
		timing.SnapshotGap = time.Since(gapStart)
		if err := ctx.Err(); err != nil {
			return fail("snapshot_gap", fmt.Errorf("objectgraph sql: before snapshot tx: %w", err))
		}
	}
	beginStart := time.Now()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	timing.BeginTx = time.Since(beginStart)
	if err != nil {
		return fail("begin_tx", fmt.Errorf("objectgraph sql: begin snapshot tx: %w", err))
	}
	defer func() { _ = tx.Rollback() }()

	dedupKinds := dedupSnapshotKinds(kinds)
	var objIDs []int64
	for _, k := range dedupKinds {
		if err := ctx.Err(); err != nil {
			return fail("header_query", fmt.Errorf("objectgraph sql: snapshot headers: %w", err))
		}
		qStart := time.Now()
		rows, err := tx.QueryContext(ctx, snapshotKindObjIDsSQL, string(k), ownerID, computerID)
		timing.HeaderQuery += time.Since(qStart)
		if err != nil {
			return fail("header_query", fmt.Errorf("objectgraph sql: snapshot headers: %w", err))
		}
		iStart := time.Now()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				timing.HeaderIter += time.Since(iStart)
				return fail("header_iter", fmt.Errorf("objectgraph sql: scan snapshot header id: %w", err))
			}
			objIDs = append(objIDs, id)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			timing.HeaderIter += time.Since(iStart)
			return fail("header_iter", fmt.Errorf("objectgraph sql: iterate snapshot header ids: %w", err))
		}
		rows.Close()
		timing.HeaderIter += time.Since(iStart)
	}
	timing.IDsSelected = len(objIDs)
	if len(objIDs) == 0 {
		commitStart := time.Now()
		if err := tx.Commit(); err != nil {
			timing.Commit = time.Since(commitStart)
			return fail("commit", fmt.Errorf("objectgraph sql: snapshot commit: %w", err))
		}
		timing.Commit = time.Since(commitStart)
		return nil, nil
	}

	sortIDStart := time.Now()
	slices.Sort(objIDs)
	projected := make([]ProjectedScopeObject, 0, len(objIDs))
	argsBuf := make([]any, snapshotFetchBatch)
	timing.HeaderIter += time.Since(sortIDStart)

	if s.snapshotAfterIDsHook != nil {
		s.snapshotAfterIDsHook()
	}

	for start := 0; start < len(objIDs); start += snapshotFetchBatch {
		if err := ctx.Err(); err != nil {
			return fail("body_fetch", fmt.Errorf("objectgraph sql: fetch bodies: %w", err))
		}
		batch := objIDs[start:min(start+snapshotFetchBatch, len(objIDs))]
		timing.BodyBatches++
		args := argsBuf[:len(batch)]
		for i, id := range batch {
			if j := start + i; j > 0 && objIDs[j-1] == id {
				return fail("body_fetch", fmt.Errorf("%w: duplicate obj_id in snapshot", ErrMissingBody))
			}
			args[i] = id
		}
		batchStart := time.Now()
		rows, err := tx.QueryContext(ctx, snapshotProjectedByIDSQL(len(batch)), args...)
		if err != nil {
			timing.BodyFetch += time.Since(batchStart)
			return fail("body_fetch", fmt.Errorf("objectgraph sql: fetch bodies: %w", err))
		}
		n := 0
		for rows.Next() {
			var (
				objID       int64
				canonicalID string
				kindStr     string
				contentHash string
				tombstone   bool
				bodyObjID   sql.NullInt64
				body        []byte
			)
			if err := rows.Scan(&objID, &canonicalID, &kindStr, &contentHash, &tombstone, &bodyObjID, &body); err != nil {
				rows.Close()
				timing.BodyFetch += time.Since(batchStart)
				return fail("body_fetch", fmt.Errorf("objectgraph sql: scan projected object: %w", err))
			}
			if n >= len(batch) || objID != batch[n] {
				rows.Close()
				timing.BodyFetch += time.Since(batchStart)
				return fail("body_fetch", fmt.Errorf("%w: unexpected obj_id in snapshot", ErrMissingBody))
			}
			timing.HeadersScanned++
			if tombstone {
				timing.HeadersTombstone++
			}
			// Preserve exact ErrMissingBody parity even for tombstoned headers.
			if !bodyObjID.Valid || bodyObjID.Int64 != objID {
				rows.Close()
				timing.BodyFetch += time.Since(batchStart)
				return fail("body_fetch", fmt.Errorf("%w: %s", ErrMissingBody, canonicalID))
			}
			timing.BodiesFetched++
			timing.BodyBytes += int64(len(body))
			n++
			if tombstone {
				continue
			}
			timing.HeadersKept++
			projected = append(projected, ProjectedScopeObject{
				CanonicalID: canonicalID,
				ObjectKind:  ObjectKind(kindStr),
				ContentHash: contentHash,
				Body:        body,
			})
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			timing.BodyFetch += time.Since(batchStart)
			return fail("body_fetch", fmt.Errorf("objectgraph sql: iterate bodies: %w", err))
		}
		rows.Close()
		timing.BodyFetch += time.Since(batchStart)
		if n != len(batch) {
			return fail("body_fetch", fmt.Errorf("%w: missing snapshot object in batch", ErrMissingBody))
		}
	}

	objIDs = nil
	clear(argsBuf)

	// Close the SQLite ReadOnly transaction BEFORE canonical sorting so WAL
	// checkpointing is not pinned during CPU-bound sorting or caller decoding.
	commitStart := time.Now()
	if err := tx.Commit(); err != nil {
		timing.Commit = time.Since(commitStart)
		return fail("commit", fmt.Errorf("objectgraph sql: snapshot commit: %w", err))
	}
	timing.Commit = time.Since(commitStart)

	if s.snapshotBeforeSortHook != nil {
		s.snapshotBeforeSortHook()
	}
	if err := ctx.Err(); err != nil {
		return fail("canon_sort", fmt.Errorf("objectgraph sql: sort snapshot objects: %w", err))
	}

	canonStart := time.Now()
	slices.SortFunc(projected, func(a, b ProjectedScopeObject) int { return cmp.Compare(a.CanonicalID, b.CanonicalID) })
	timing.CanonSort = time.Since(canonStart)

	if s.snapshotAfterSortHook != nil {
		s.snapshotAfterSortHook()
	}
	if err := ctx.Err(); err != nil {
		return fail("canon_sort", fmt.Errorf("objectgraph sql: sort snapshot objects: %w", err))
	}
	return projected, nil
}

// trajectoryRefsSQL is one kind's refs for one trajectory, through the
// (object_kind, og_meta_trajectory_id, updated_at) index. Owner and computer
// are checked on the rows, not in the predicate: given them, the planner
// takes the (object_kind, owner_id, computer_id) index and reads every row
// of the kind, the scan this replaces.
func trajectoryRefsSQL(kind ObjectKind, trajectoryID string) (string, []any) {
	return `SELECT ` + headerColumnsSQL + ` FROM og_objects
WHERE object_kind = ? AND og_meta_trajectory_id = ?`,
		[]any{string(kind), trajectoryID}
}

// trajectoryFollowRounds bounds ReadTrajectorySnapshot's follow rounds.
const trajectoryFollowRounds = 4

// ReadTrajectorySnapshot reads one trajectory's objects in one read-only
// serializable transaction, the same isolation ReadObjectSnapshotFiltered
// gives. First the rows of kinds whose metadata trajectory_id is
// trajectoryID, through the og_meta_trajectory_id index, kept by keep (the
// exact check: the column is a superset under the engine's collation); then
// up to trajectoryFollowRounds rounds of the objects follow names by
// canonical id, given everything read so far, until it names nothing new.
// The result is in canonical_id order, as the scan's is.
//
// ok is false, with nothing read, when trajectoryID is empty; the caller then reads with ReadObjectSnapshotFiltered.
// The filtered scan reads the metadata of every object of its kinds in the
// computer: 416 ms per call on the paper (docs/problems/
// research-more-slow-and-hidden-2026-10-21.md, E6).
func (s *SQLStore) ReadTrajectorySnapshot(ctx context.Context, ownerID, computerID, trajectoryID string, kinds []ObjectKind, keep func(kind ObjectKind, metadata json.RawMessage) bool, follow func(have []Object) []string) ([]Object, bool, error) {
	if s == nil || s.db == nil {
		return nil, false, fmt.Errorf("objectgraph sql: nil store")
	}
	ownerID, computerID, trajectoryID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(trajectoryID)
	if ownerID == "" || computerID == "" {
		return nil, false, fmt.Errorf("objectgraph sql: snapshot owner_id and computer_id are required")
	}
	if trajectoryID == "" {
		return nil, false, nil
	}
	if err := checkReadKinds(ctx, kinds); err != nil {
		return nil, false, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, false, fmt.Errorf("objectgraph sql: begin trajectory snapshot tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var kept []HeaderRow
	for _, kind := range kinds {
		query, args := trajectoryRefsSQL(kind, trajectoryID)
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, false, fmt.Errorf("objectgraph sql: trajectory refs: %w", err)
		}
		for rows.Next() {
			h, err := scanHeader(rows)
			if err != nil {
				rows.Close()
				return nil, false, err
			}
			if h.OwnerID != ownerID || h.ComputerID != computerID {
				continue
			}
			if keep == nil || keep(h.ObjectKind, h.Metadata) {
				kept = append(kept, h)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, false, fmt.Errorf("objectgraph sql: iterate trajectory refs: %w", err)
		}
		rows.Close()
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].CanonicalID < kept[j].CanonicalID })
	objects, err := attachBodies(ctx, tx, kept)
	if err != nil {
		return nil, false, err
	}
	seen := make(map[string]bool, len(objects))
	for _, obj := range objects {
		seen[obj.CanonicalID] = true
	}
	for round := 0; follow != nil && round < trajectoryFollowRounds; round++ {
		var next []string
		for _, id := range follow(objects) {
			if id = strings.TrimSpace(id); id != "" && !seen[id] {
				seen[id] = true
				next = append(next, id)
			}
		}
		if len(next) == 0 {
			break
		}
		sort.Strings(next)
		more, err := snapshotFetchByID(ctx, tx, next)
		if err != nil {
			return nil, false, err
		}
		for _, obj := range more {
			if obj.OwnerID == ownerID && obj.ComputerID == computerID {
				objects = append(objects, obj)
			}
		}
	}
	sort.Slice(objects, func(i, j int) bool { return objects[i].CanonicalID < objects[j].CanonicalID })
	if err := tx.Commit(); err != nil {
		return nil, false, fmt.Errorf("objectgraph sql: trajectory snapshot commit: %w", err)
	}
	return objects, true, nil
}

// snapshotFetchByIDSQL is snapshotFetchByID's statement for n ids: a join by
// canonical_id, header outer.
func snapshotFetchByIDSQL(n int) string {
	return objectSelectSQL + ` WHERE h.canonical_id IN (` + strings.TrimSuffix(strings.Repeat("?,", n), ",") + `) ORDER BY h.canonical_id`
}

// snapshotFetchByID fetches objects by canonical id inside tx, in id order.
// Fixed-size IN batches: a short list keeps the statement cheap
// in the IN list, and one list of every survivor cost 42% of guest CPU on a
// long-lived computer (docs/archive/problems/texture-list-cold-latency-2026-10-09.md).
func snapshotFetchByID(ctx context.Context, tx *sql.Tx, ids []string) ([]Object, error) {
	objects := make([]Object, 0, len(ids))
	for start := 0; start < len(ids); start += snapshotFetchBatch {
		batch := ids[start:min(start+snapshotFetchBatch, len(ids))]
		objectsQuery := snapshotFetchByIDSQL(len(batch))
		objArgs := make([]any, len(batch))
		for i, id := range batch {
			objArgs[i] = id
		}
		objRows, err := tx.QueryContext(ctx, objectsQuery, objArgs...)
		if err != nil {
			return nil, fmt.Errorf("objectgraph sql: snapshot bodies: %w", err)
		}
		for objRows.Next() {
			obj, scanErr := scanObject(objRows)
			if scanErr != nil {
				objRows.Close()
				return nil, scanErr
			}
			objects = append(objects, obj)
		}
		if err := objRows.Err(); err != nil {
			objRows.Close()
			return nil, fmt.Errorf("objectgraph sql: iterate snapshot bodies: %w", err)
		}
		objRows.Close()
	}
	return objects, nil
}

func (s *SQLStore) PutEdge(ctx context.Context, edge Edge) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("objectgraph sql: nil store")
	}
	if err := CheckWrite(nil, []Edge{edge}); err != nil {
		return err
	}
	if s.intercept != nil {
		return s.intercept(ctx, nil, []Edge{edge})
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO og_edges
		(edge_id, from_id, to_id, kind, metadata, created_at, tombstone)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (edge_id) DO UPDATE SET
			from_id = excluded.from_id,
			to_id = excluded.to_id,
			kind = excluded.kind,
			metadata = excluded.metadata,
			tombstone = excluded.tombstone`,
		edge.EdgeID, edge.FromID, edge.ToID, string(edge.Kind), string(edge.Metadata),
		edge.CreatedAt.UTC(), edge.Tombstone)
	if err != nil {
		return fmt.Errorf("objectgraph sql: put edge: %w", err)
	}
	return nil
}

func (s *SQLStore) ListEdges(ctx context.Context, filter EdgeFilter) ([]Edge, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("objectgraph sql: nil store")
	}
	query := `SELECT edge_id, from_id, to_id, kind, metadata, created_at, tombstone FROM og_edges WHERE 1=1`
	var args []any
	if filter.FromID != "" {
		query += ` AND from_id = ?`
		args = append(args, filter.FromID)
	}
	if filter.ToID != "" {
		query += ` AND to_id = ?`
		args = append(args, filter.ToID)
	}
	if filter.Kind != "" {
		query += ` AND kind = ?`
		args = append(args, string(filter.Kind))
	}
	if filter.Tombstone != nil {
		query += ` AND tombstone = ?`
		args = append(args, *filter.Tombstone)
	}
	query += ` ORDER BY created_at LIMIT ?`
	args = append(args, NormalizedLimit(filter.Limit))
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: list edges: %w", err)
	}
	defer rows.Close()
	var out []Edge
	for rows.Next() {
		edge, err := scanEdge(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, edge)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("objectgraph sql: iterate edges: %w", err)
	}
	return out, nil
}

// PutBatch writes a batch of objects and edges atomically in a single
// transaction.
func (s *SQLStore) PutBatch(ctx context.Context, batch Batch) error {
	return s.putBatch(ctx, nil, batch)
}

// PutBatchConditional compares object versions and writes the batch in the
// same transaction. Conditions are locked in caller-supplied deterministic
// order; lifecycle reducers sort them by canonical ID before calling.
func (s *SQLStore) PutBatchConditional(ctx context.Context, conditions []ObjectCondition, batch Batch) error {
	return s.putBatch(ctx, conditions, batch)
}

// WriterBatch is a part of an atomic batch written by one declared writer.
type WriterBatch struct {
	Writer Writer
	Batch  Batch
}

// PutBatchSegments commits several writers' parts as ONE atomic batch. The
// write gate checks each part under its own declared writer, so one commit
// can hold management's rows and Texture's story without either crossing the
// other's custody (MA3.7a). The parts are merged in order.
func (s *SQLStore) PutBatchSegments(ctx context.Context, conditions []ObjectCondition, parts []WriterBatch) error {
	var merged Batch
	for _, part := range parts {
		if err := CheckWriteAs(WithWriter(ctx, part.Writer), part.Batch.Objects, part.Batch.Edges); err != nil {
			return err
		}
		merged.Objects = append(merged.Objects, part.Batch.Objects...)
		merged.Edges = append(merged.Edges, part.Batch.Edges...)
	}
	return s.putBatchChecked(ctx, conditions, merged)
}

func (s *SQLStore) putBatch(ctx context.Context, conditions []ObjectCondition, batch Batch) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("objectgraph sql: nil store")
	}
	if err := CheckWriteAs(ctx, batch.Objects, batch.Edges); err != nil {
		return err
	}
	return s.putBatchChecked(ctx, conditions, batch)
}

// putBatchChecked is putBatch after the write gate has passed.
func (s *SQLStore) putBatchChecked(ctx context.Context, conditions []ObjectCondition, batch Batch) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("objectgraph sql: nil store")
	}
	// validate + intercept run before any database work: intercept is the
	// projection append path (network CAS + event write), and holding the
	// write connection across a host round-trip stalls every write.
	if s.validate != nil {
		if err := s.validate(ctx, batch.Objects, batch.Edges); err != nil {
			return err
		}
	}
	if s.intercept != nil {
		// A fast refusal of a stale write. It is not the guarantee: the
		// interceptor's commit checks the same conditions again.
		observed, err := s.evaluateConditions(ctx, conditions)
		if err != nil {
			return err
		}
		if len(observed) > 0 {
			ctx = withBatchConditions(ctx, observed)
		}
		if err := s.intercept(ctx, batch.Objects, batch.Edges); err != nil {
			return err
		}
		s.noteStoryWrite(batch.Objects)
		return nil
	}
	// The write transaction takes the database's write lock at BEGIN, so the
	// condition check and the writes below are one atomic step.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("objectgraph sql: begin batch tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := CheckConditions(ctx, tx, conditions); err != nil {
		return err
	}

	if err := putBatchTx(ctx, tx, batch, s.derived); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("objectgraph sql: batch commit: %w", err)
	}
	s.noteStoryWrite(batch.Objects)
	return nil
}

func putBatchTx(ctx context.Context, tx *sql.Tx, batch Batch, derived *DerivedKeys) error {
	if len(batch.Objects) > 1 {
		headerStmt, err := tx.PrepareContext(ctx, ObjectHeaderUpsertSQL)
		if err != nil {
			return fmt.Errorf("objectgraph sql: prepare object header upsert: %w", err)
		}
		defer headerStmt.Close()
		bodyStmt, err := tx.PrepareContext(ctx, ObjectBodyUpsertSQL)
		if err != nil {
			return fmt.Errorf("objectgraph sql: prepare object body upsert: %w", err)
		}
		defer bodyStmt.Close()
		for _, obj := range batch.Objects {
			if _, err := WriteObjectStmts(ctx, headerStmt, bodyStmt, obj); err != nil {
				return fmt.Errorf("objectgraph sql: batch put object %s: %w", obj.CanonicalID, err)
			}
			derived.Maintain(ctx, tx, obj.CanonicalID, obj.ObjectKind)
		}
	} else {
		for _, obj := range batch.Objects {
			if _, err := WriteObjectTx(ctx, tx, obj); err != nil {
				return fmt.Errorf("objectgraph sql: batch put object %s: %w", obj.CanonicalID, err)
			}
			derived.Maintain(ctx, tx, obj.CanonicalID, obj.ObjectKind)
		}
	}

	const edgeUpsertSQL = `INSERT INTO og_edges
			(edge_id, from_id, to_id, kind, metadata, created_at, tombstone)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (edge_id) DO UPDATE SET
			from_id = excluded.from_id,
			to_id = excluded.to_id,
			kind = excluded.kind,
			metadata = excluded.metadata,
			tombstone = excluded.tombstone`
	if len(batch.Edges) > 1 {
		edgeStmt, err := tx.PrepareContext(ctx, edgeUpsertSQL)
		if err != nil {
			return fmt.Errorf("objectgraph sql: prepare edge upsert: %w", err)
		}
		defer edgeStmt.Close()
		for _, edge := range batch.Edges {
			if _, err := edgeStmt.ExecContext(ctx,
				edge.EdgeID, edge.FromID, edge.ToID, string(edge.Kind), string(edge.Metadata),
				edge.CreatedAt.UTC(), edge.Tombstone); err != nil {
				return fmt.Errorf("objectgraph sql: batch put edge %s: %w", edge.EdgeID, err)
			}
		}
	} else {
		for _, edge := range batch.Edges {
			if _, err := tx.ExecContext(ctx, edgeUpsertSQL,
				edge.EdgeID, edge.FromID, edge.ToID, string(edge.Kind), string(edge.Metadata),
				edge.CreatedAt.UTC(), edge.Tombstone); err != nil {
				return fmt.Errorf("objectgraph sql: batch put edge %s: %w", edge.EdgeID, err)
			}
		}
	}
	return nil
}

// GetObjectByMetadata finds a single object by kind + a metadata JSON
// path equality check using json_extract.
func (s *SQLStore) GetObjectByMetadata(ctx context.Context, kind, jsonPath, value string) (Object, error) {
	if s == nil || s.db == nil {
		return Object{}, fmt.Errorf("objectgraph sql: nil store")
	}
	if err := checkReadKind(ctx, ObjectKind(kind)); err != nil {
		return Object{}, err
	}
	return scanObject(s.db.QueryRowContext(ctx,
		objectSelectSQL+`
		 WHERE h.object_kind = ? AND `+jsonTextSQL(`h.metadata`, `?`)+` = ?
		 LIMIT 1`, append(append([]any{kind}, jsonTextArgs(jsonPath)...), value)...))
}

// metadataListSQL is ListObjectsByMetadata's query: the indexed generated
// column when one covers (kind, field), json_extract otherwise.
// The plan-shape tests EXPLAIN exactly this text.
func metadataListSQL(kind, jsonPath, value string, limit int) (string, []any) {
	if mc, ok := metadataColumnFor(kind, jsonPath); ok {
		return objectSelectSQL + `
		 WHERE h.object_kind = ? AND h.` + mc.Column + ` = ?
		 ORDER BY h.updated_at DESC LIMIT ?`, []any{kind, value, NormalizedLimit(limit)}
	}
	return metadataListJSONSQL(kind, jsonPath, value, limit)
}

// metadataListJSONSQL is the list read on the JSON path, which the generated
// columns answer identically.
func metadataListJSONSQL(kind, jsonPath, value string, limit int) (string, []any) {
	return objectSelectSQL + `
		 WHERE h.object_kind = ? AND ` + jsonTextSQL(`h.metadata`, `?`) + ` = ?
		 ORDER BY h.updated_at DESC LIMIT ?`, append(append([]any{kind}, jsonTextArgs(jsonPath)...), value, NormalizedLimit(limit))
}

// metadataPageSQL is ListObjectsByMetadataPage's query. With a keyset index
// (object_kind, column, canonical_id) the page orders by every index column:
// object_kind and the column are fixed by equality, so the order is
// canonical_id's, and the engine reads the page in index order with no sort
// (ordering by canonical_id alone makes it a TopN over the whole remaining
// range).
func metadataPageSQL(kind, jsonPath, value, afterCanonicalID string, limit int) (string, []any) {
	if mc, ok := metadataColumnFor(kind, jsonPath); ok {
		order := `h.object_kind ASC, h.` + mc.Column + ` ASC, h.canonical_id ASC`
		return objectSelectSQL + `
		 WHERE h.object_kind = ? AND h.` + mc.Column + ` = ? AND h.canonical_id > ?
		 ORDER BY ` + order + ` LIMIT ?`, []any{kind, value, afterCanonicalID, NormalizedLimit(limit)}
	}
	return metadataPageJSONSQL(kind, jsonPath, value, afterCanonicalID, limit)
}

// metadataPageJSONSQL is the page read on the JSON path.
func metadataPageJSONSQL(kind, jsonPath, value, afterCanonicalID string, limit int) (string, []any) {
	return objectSelectSQL + `
		 WHERE h.object_kind = ? AND ` + jsonTextSQL(`h.metadata`, `?`) + ` = ? AND h.canonical_id > ?
		 ORDER BY h.canonical_id ASC LIMIT ?`, append(append([]any{kind}, jsonTextArgs(jsonPath)...), value, afterCanonicalID, NormalizedLimit(limit))
}

// ListObjectsByMetadata finds objects by kind + a metadata JSON path
// equality check.
func (s *SQLStore) ListObjectsByMetadata(ctx context.Context, kind, jsonPath, value string, limit int) ([]Object, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("objectgraph sql: nil store")
	}
	if err := checkReadKind(ctx, ObjectKind(kind)); err != nil {
		return nil, err
	}
	query, args := metadataListSQL(kind, jsonPath, value, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: list by metadata: %w", err)
	}
	defer rows.Close()
	var out []Object
	for rows.Next() {
		obj, err := scanObject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, obj)
	}
	return out, rows.Err()
}

// objectsPageSQL is ListObjectsPage's query.
const objectsPageSQL = objectSelectSQL + `
		 WHERE h.object_kind = ? AND h.canonical_id > ?
		 ORDER BY h.canonical_id ASC LIMIT ?`

// ListObjectsPage scans one object kind in stable canonical-ID order. The
// exclusive cursor makes full-table maintenance and recovery scans bounded
// without imposing a correctness-limiting fixed window.
func (s *SQLStore) ListObjectsPage(ctx context.Context, kind, afterCanonicalID string, limit int) ([]Object, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("objectgraph sql: nil store")
	}
	if err := checkReadKind(ctx, ObjectKind(kind)); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, objectsPageSQL, kind, afterCanonicalID, NormalizedLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: list objects page: %w", err)
	}
	defer rows.Close()
	var out []Object
	for rows.Next() {
		obj, scanErr := scanObject(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, obj)
	}
	return out, rows.Err()
}

// ObjectsByKindOwnerComputerPageSQL is one keyset page of the objects of one
// kind, one owner and one computer_id (the empty string is a value: the
// legacy, computer-less rows). The (object_kind, owner_id, computer_id) index
// carries canonical_id as its suffix, so the engine seeks the scope and the
// cursor and reads `limit` index entries in order, with no sort; ListObjectsPage's
// plan for the same cursor reads every remaining row of the kind into a TopN.
// A store without that index (a populated store never migrated) answers the
// same rows through idx_og_objects_kind_owner, which every store has.
const ObjectsByKindOwnerComputerPageSQL = objectSelectSQL + `
	 WHERE h.object_kind = ? AND h.owner_id = ? AND h.computer_id = ? AND h.canonical_id > ?
	 ORDER BY h.canonical_id ASC LIMIT ?`

// ListObjectsByKindOwnerComputerPage pages the objects of one kind, owner and
// computer_id in canonical-ID order, strictly after afterCanonicalID. Use it
// instead of ListObjectsPage plus a filter when the caller keeps one owner's
// rows of one computer scope: work is bounded by the scope, not the kind.
func (s *SQLStore) ListObjectsByKindOwnerComputerPage(ctx context.Context, kind, ownerID, computerID, afterCanonicalID string, limit int) ([]Object, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("objectgraph sql: nil store")
	}
	if err := checkReadKind(ctx, ObjectKind(kind)); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, ObjectsByKindOwnerComputerPageSQL,
		kind, ownerID, computerID, afterCanonicalID, NormalizedLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: list objects by kind owner computer page: %w", err)
	}
	defer rows.Close()
	var out []Object
	for rows.Next() {
		obj, scanErr := scanObject(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, obj)
	}
	return out, rows.Err()
}

// ListObjectsByMetadataPage finds objects by kind + a metadata JSON path
// equality check, continuing strictly after afterCanonicalID in canonical ID
// order.
func (s *SQLStore) ListObjectsByMetadataPage(ctx context.Context, kind, jsonPath, value, afterCanonicalID string, limit int) ([]Object, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("objectgraph sql: nil store")
	}
	if err := checkReadKind(ctx, ObjectKind(kind)); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(jsonPath, "$.") {
		return nil, fmt.Errorf("objectgraph sql: invalid metadata JSON path %q", jsonPath)
	}
	if fam := s.derivedMetadataRead(kind, jsonPath, value); fam != nil {
		// Validated side table: ids from the key index, rows by primary key.
		// Any doubt (a stale row) withdraws the family and falls through to
		// the JSON read below.
		if objs, ok, err := s.listByDerivedKeyPage(ctx, fam, value, afterCanonicalID, limit); err != nil {
			return nil, err
		} else if ok {
			return objs, nil
		}
	}
	query, args := metadataPageSQL(kind, jsonPath, value, afterCanonicalID, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: list by metadata page: %w", err)
	}
	defer rows.Close()
	var out []Object
	for rows.Next() {
		obj, err := scanObject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, obj)
	}
	return out, rows.Err()
}

// objectsByEdgeToSQL is ListObjectsByEdgeTo's query: the edge lookup, the
// header by canonical_id, the body by obj_id. CROSS JOIN keeps the edges
// outer: canonical_id is no longer the primary key, and without it the
// planner reads the whole kind through idx_og_objects_kind_id and probes
// edges per row.
const objectsByEdgeToSQL = `SELECT ` + objectColumnsSQL + `
		 FROM og_edges e
		 CROSS JOIN og_objects h ON h.canonical_id = e.from_id
		 LEFT JOIN og_bodies b ON b.obj_id = h.obj_id
		 WHERE e.to_id = ? AND e.kind = ? AND h.object_kind = ? AND e.tombstone = 0
		 ORDER BY h.canonical_id ASC`

// ListObjectsByEdgeTo returns objects of one kind that hold a live edge of
// edgeKind pointing at toID. The join rides the indexed og_edges.to_id lookup
// plus the og_objects primary key — no metadata JSON scan.
func (s *SQLStore) ListObjectsByEdgeTo(ctx context.Context, toID string, edgeKind EdgeKind, objKind string) ([]Object, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("objectgraph sql: nil store")
	}
	if err := checkReadKind(ctx, ObjectKind(objKind)); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, objectsByEdgeToSQL, toID, string(edgeKind), objKind)
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: list objects by edge to: %w", err)
	}
	defer rows.Close()
	var out []Object
	for rows.Next() {
		obj, scanErr := scanObject(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, obj)
	}
	return out, rows.Err()
}

// countObjectsByEdgeToSQL is CountObjectsByEdgeTo's query: header-only.
const countObjectsByEdgeToSQL = `SELECT COUNT(*),
				COALESCE(MAX(CAST(json_extract(o.metadata, '$.version_number') AS INTEGER)), -1)
		 FROM og_objects o
		 JOIN og_edges e ON e.from_id = o.canonical_id
		 WHERE e.to_id = ? AND e.kind = ? AND o.object_kind = ? AND e.tombstone = 0 AND o.tombstone = 0`

// CountObjectsByEdgeTo returns the count of objects of one kind holding a live
// edge of edgeKind to toID, plus the maximum version_number lifted from object
// metadata — the indexed edge join without decoding a single body. Used by the
// Texture recent-documents list, which needs count + head version only.
func (s *SQLStore) CountObjectsByEdgeTo(ctx context.Context, toID string, edgeKind EdgeKind, objKind string) (count int, maxVersion int, err error) {
	if s == nil || s.db == nil {
		return 0, -1, fmt.Errorf("objectgraph sql: nil store")
	}
	if err := checkReadKind(ctx, ObjectKind(objKind)); err != nil {
		return 0, -1, err
	}
	maxVersion = -1
	err = s.db.QueryRowContext(ctx, countObjectsByEdgeToSQL,
		toID, string(edgeKind), objKind).Scan(&count, &maxVersion)
	if err != nil {
		return 0, -1, fmt.Errorf("objectgraph sql: count objects by edge to: %w", err)
	}
	return count, maxVersion, nil
}

// KindUsage is the live object count and stored body bytes of one kind for one
// owner (tombstones excluded): the figure a package desk's storage quota is
// held against (MA3.9).
func (s *SQLStore) KindUsage(ctx context.Context, kind ObjectKind, ownerID string) (objects int, bytes int64, err error) {
	if s == nil || s.db == nil {
		return 0, 0, fmt.Errorf("objectgraph sql: nil store")
	}
	if err := checkReadKind(ctx, kind); err != nil {
		return 0, 0, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(LENGTH(b.body)), 0)
		FROM og_objects h LEFT JOIN og_bodies b ON b.obj_id = h.obj_id
		WHERE h.object_kind = ? AND h.owner_id = ? AND h.tombstone = 0`, string(kind), ownerID).Scan(&objects, &bytes)
	if err != nil {
		return 0, 0, fmt.Errorf("objectgraph sql: kind usage: %w", err)
	}
	return objects, bytes, nil
}

// ListObjectsByOwnerAndBody finds objects by kind, owner, and an exact set of
// predicates evaluated against the persisted JSON body. The body is the
// canonical authority for record fields that must not be duplicated into
// independently drifting object metadata.
func (s *SQLStore) ListObjectsByOwnerAndBody(ctx context.Context, kind, ownerID string, matches []JSONFieldMatch, limit int) ([]Object, error) {
	return s.ListObjectsByOwnerAndBodySince(ctx, kind, ownerID, matches, time.Time{}, limit)
}

// ListObjectsByOwnerAndBodySince is ListObjectsByOwnerAndBody for the rows last
// written at or after since (a zero since: all). The bound is in the query
// and rides the (kind, owner, updated_at) index, so a sparse match walks only
// the window and not the owner's whole kind.
func (s *SQLStore) ListObjectsByOwnerAndBodySince(ctx context.Context, kind, ownerID string, matches []JSONFieldMatch, since time.Time, limit int) ([]Object, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("objectgraph sql: nil store")
	}
	if err := checkReadKind(ctx, ObjectKind(kind)); err != nil {
		return nil, err
	}
	if fam := s.derivedAddresseeRead(kind, matches); fam != nil && since.IsZero() {
		// The owner's newest rows of the key, from the validated side table;
		// a stale row withdraws the family and falls through to the scan.
		if objs, ok, err := s.listByDerivedKeyNewest(ctx, fam, matches[0].Value, ownerID, limit); err != nil {
			return nil, err
		} else if ok {
			return objs, nil
		}
	}
	query, args, err := ownerBodySinceSQL(kind, ownerID, matches, since, limit)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: list by owner and body: %w", err)
	}
	defer rows.Close()
	var out []Object
	for rows.Next() {
		obj, err := scanObject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, obj)
	}
	return out, rows.Err()
}

// ownerBodySQL is ListObjectsByOwnerAndBody's scan: the owner's headers of
// the kind newest first, each body by obj_id, the body predicates on b.body
// ("body" in bodyTextSQL: only og_bodies has a body column).
func ownerBodySQL(kind, ownerID string, matches []JSONFieldMatch, limit int) (string, []any, error) {
	return ownerBodySinceSQL(kind, ownerID, matches, time.Time{}, limit)
}

// ownerBodySinceSQL is ownerBodySQL with an optional lower bound on updated_at
// (bound as UTC, as the header writer stores it).
func ownerBodySinceSQL(kind, ownerID string, matches []JSONFieldMatch, since time.Time, limit int) (string, []any, error) {
	query := objectSelectSQL + `
		 WHERE h.object_kind = ? AND h.owner_id = ?`
	args := []any{kind, ownerID}
	if !since.IsZero() {
		query += ` AND h.updated_at >= ?`
		args = append(args, since.UTC())
	}
	for _, match := range matches {
		if match.JSONPath == "" {
			return "", nil, fmt.Errorf("objectgraph sql: body JSON path is required")
		}
		if len(match.MissingOrNotIn) > 0 {
			query += ` AND COALESCE(json_extract(` + bodyTextSQL + `, ?), '') NOT IN (` + strings.TrimSuffix(strings.Repeat("?,", len(match.MissingOrNotIn)), ",") + `)`
			args = append(args, match.JSONPath)
			args = append(args, stringsToAny(match.MissingOrNotIn)...)
			continue
		}
		if match.MissingMatchesEmpty {
			if match.Value != "" {
				return "", nil, fmt.Errorf("objectgraph sql: missing body field can only match an empty value")
			}
			query += ` AND (json_extract(` + bodyTextSQL + `, ?) IS NULL OR ` + jsonTextSQL(bodyTextSQL, `?`) + ` = ?)`
			args = append(args, match.JSONPath)
			args = append(args, jsonTextArgs(match.JSONPath)...)
			args = append(args, match.Value)
			continue
		}
		query += ` AND ` + jsonTextSQL(bodyTextSQL, `?`) + ` = ?`
		args = append(args, jsonTextArgs(match.JSONPath)...)
		args = append(args, match.Value)
	}
	query += ` ORDER BY h.updated_at DESC LIMIT ?`
	args = append(args, NormalizedLimit(limit))
	return query, args, nil
}

// recordsByInboxSeqSQL is ListRecordsByInboxSeq's query: an index range on
// (object_kind, inbox, inbox_seq), ordered by every index column so the
// engine reads it in index order. The plan-shape tests EXPLAIN this text.
func recordsByInboxSeqSQL(inbox string, afterSeq, throughSeq int64) (string, []any) {
	query := objectSelectSQL + `
		 WHERE h.object_kind = ? AND h.og_rec_inbox = ? AND h.` + recordInboxSeqColumn + ` > ?`
	args := []any{string(commitmentRecordKind), inbox, afterSeq}
	if throughSeq > 0 {
		query += ` AND h.` + recordInboxSeqColumn + ` <= ?`
		args = append(args, throughSeq)
	}
	query += ` ORDER BY h.object_kind ASC, h.og_rec_inbox ASC, h.` + recordInboxSeqColumn + ` ASC`
	return query, args
}

// ListRecordsByInboxSeq returns the commitment records whose metadata inbox
// is inbox and whose metadata inbox_seq lies in (afterSeq, throughSeq]
// (throughSeq <= 0: no upper bound), by sequence. It reads only that range
// of the index instead of every record of the inbox. ok is always true; it
// stays so callers that kept an unindexed fallback compile. Owner, computer and tombstone
// are the caller's filters, as on the metadata lookups.
func (s *SQLStore) ListRecordsByInboxSeq(ctx context.Context, inbox string, afterSeq, throughSeq int64) ([]Object, bool, error) {
	if s == nil || s.db == nil {
		return nil, false, fmt.Errorf("objectgraph sql: nil store")
	}
	query, args := recordsByInboxSeqSQL(inbox, afterSeq, throughSeq)
	objects, err := s.queryObjects(ctx, query, args...)
	if err != nil {
		return nil, true, fmt.Errorf("objectgraph sql: records by inbox seq: %w", err)
	}
	return objects, true, nil
}

// commitmentClaimSQL is ListCommitmentClaimObjects' query: a reverse walk of
// (object_kind, owner_id, og_rec_claim, updated_at, canonical_id), ordered
// by every index column descending so the engine stops after limit rows.
//
// Forecast precommits are excluded in the WHERE (notForecastSQL), before the
// LIMIT, so interleaved forecasts never shorten the window. The stored
// og_rec_claim expression is unchanged.
func commitmentClaimSQL(ownerID string, limit int) (string, []any) {
	notForecast, forecastArgs := notForecastSQL(bodyTextSQL)
	args := []any{string(commitmentRecordKind), ownerID}
	args = append(args, forecastArgs...)
	args = append(args, NormalizedLimit(limit))
	return objectSelectSQL + `
		 WHERE h.object_kind = ? AND h.owner_id = ? AND h.` + recordClaimColumn + ` = 1 AND ` + notForecast + `
		 ORDER BY h.object_kind DESC, h.owner_id DESC, h.` + recordClaimColumn + ` DESC, h.updated_at DESC, h.canonical_id DESC LIMIT ?`,
		args
}

// ListCommitmentClaimObjects returns the owner's newest commitment records
// whose body has no directive (missing or empty) and no forecast kind (see
// ForecastKindList), newest first: the rows ListObjectsByOwnerAndBody returns
// for those two predicates, read as a reverse
// index walk instead of a JSON evaluation of every record's body. Rows with
// equal updated_at (second precision) come by canonical_id descending; the
// unindexed read left their order to the engine. ok is always true.
func (s *SQLStore) ListCommitmentClaimObjects(ctx context.Context, ownerID string, limit int) ([]Object, bool, error) {
	if s == nil || s.db == nil {
		return nil, false, fmt.Errorf("objectgraph sql: nil store")
	}
	query, args := commitmentClaimSQL(ownerID, limit)
	objects, err := s.queryObjects(ctx, query, args...)
	if err != nil {
		return nil, true, fmt.Errorf("objectgraph sql: commitment claims: %w", err)
	}
	return objects, true, nil
}

// queryObjects runs a full-row object query.
func (s *SQLStore) queryObjects(ctx context.Context, query string, args ...any) ([]Object, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Object
	for rows.Next() {
		obj, err := scanObject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, obj)
	}
	return out, rows.Err()
}

// HeaderRow is one og_objects header: the object without its body (Body is
// nil) and the row's obj_id, the key of its og_bodies row inside the read
// transaction that read it. It is never marshalled and never leaves the
// transaction's caller as state.
type HeaderRow struct {
	ObjID int64
	Object
}

// headerColumnsSQL is the select list of a header read, scanned by
// scanHeader.
const headerColumnsSQL = `obj_id, canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, metadata, created_at, updated_at, tombstone, superseded_by`

// scanHeader scans one headerColumnsSQL row.
func scanHeader(row rowScanner) (HeaderRow, error) {
	var h HeaderRow
	var metadata string
	if err := row.Scan(&h.ObjID, &h.CanonicalID, &h.ObjectKind, &h.OwnerID, &h.ComputerID,
		&h.VersionID, &h.ContentHash, &metadata, &h.CreatedAt, &h.UpdatedAt, &h.Tombstone, &h.SupersededBy); err != nil {
		return HeaderRow{}, fmt.Errorf("objectgraph sql: scan header: %w", err)
	}
	h.Metadata = json.RawMessage(metadata)
	h.CreatedAt = h.CreatedAt.UTC()
	h.UpdatedAt = h.UpdatedAt.UTC()
	return h, nil
}

// headersByKindOwnerSQL is ListObjectsByKindOwnerWhere's phase 1: the newest
// headers of one kind for one owner, read in idx_og_objects_kind_owner_updated
// order, so a limited read stops after limit index entries. limit < 0 reads
// every header with no LIMIT (the engine sizes a LIMIT's top-N buffer up
// front, so a huge limit is not the same thing).
func headersByKindOwnerSQL(kind, ownerID string, limit int) (string, []any) {
	query := `SELECT ` + headerColumnsSQL + ` FROM og_objects
		 WHERE object_kind = ? AND owner_id = ?
		 ORDER BY updated_at DESC`
	args := []any{kind, ownerID}
	if limit >= 0 {
		query += ` LIMIT ?`
		args = append(args, NormalizedLimit(limit))
	}
	return query, args
}

// bodiesByIDSQL is a body-only fetch of n obj_ids: each one a rowid seek of
// og_bodies.
func bodiesByIDSQL(n int) string {
	return `SELECT obj_id, body FROM og_bodies WHERE obj_id IN (` + strings.TrimSuffix(strings.Repeat("?,", n), ",") + `) ORDER BY obj_id`
}

// attachBodies fills each header's body from og_bodies inside tx, in
// snapshotFetchBatch-sized batches. A header without a body row is
// ErrMissingBody. The obj_ids are only meaningful inside tx: a deleted row's
// obj_id can be reused by a later insert.
func attachBodies(ctx context.Context, tx *sql.Tx, headers []HeaderRow) ([]Object, error) {
	return attachBodiesWithStats(ctx, tx, headers, nil)
}

func attachBodiesWithStats(ctx context.Context, tx *sql.Tx, headers []HeaderRow, stats *snapshotBodyStats) ([]Object, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("objectgraph sql: fetch bodies: %w", err)
	}
	// Canonical IDs can scatter each IN batch across the entire body tree.
	// Order small (rowid, destination) pairs once, without moving headers
	// or changing the caller's order. The SQL order lets us verify each
	// returned key before using its destination, including for NULL bodies.
	type lookup struct {
		id  int64
		dst int
	}
	order := make([]lookup, len(headers))
	out := make([]Object, len(headers))
	for i := range headers {
		order[i] = lookup{headers[i].ObjID, i}
		out[i] = headers[i].Object
	}
	slices.SortFunc(order, func(a, b lookup) int { return cmp.Compare(a.id, b.id) })
	for start := 0; start < len(order); start += snapshotFetchBatch {
		batch := order[start:min(start+snapshotFetchBatch, len(order))]
		if stats != nil {
			stats.batches++
		}
		args := make([]any, len(batch))
		for i, key := range batch {
			if j := start + i; j > 0 && order[j-1].id == key.id {
				return nil, fmt.Errorf("%w: %s", ErrMissingBody, out[order[j-1].dst].CanonicalID)
			}
			args[i] = key.id
		}
		rows, err := tx.QueryContext(ctx, bodiesByIDSQL(len(batch)), args...)
		if err != nil {
			return nil, fmt.Errorf("objectgraph sql: fetch bodies: %w", err)
		}
		n := 0
		for rows.Next() {
			var id int64
			var body []byte
			if err := rows.Scan(&id, &body); err != nil {
				rows.Close()
				return nil, fmt.Errorf("objectgraph sql: scan body: %w", err)
			}
			if n >= len(batch) {
				rows.Close()
				return nil, fmt.Errorf("%w: unexpected body key in snapshot", ErrMissingBody)
			}
			if id != batch[n].id {
				rows.Close()
				return nil, fmt.Errorf("%w: %s", ErrMissingBody, out[batch[n].dst].CanonicalID)
			}
			out[batch[n].dst].Body = body
			if stats != nil {
				stats.fetched++
				stats.bytes += int64(len(body))
			}
			n++
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("objectgraph sql: iterate bodies: %w", err)
		}
		rows.Close()
		if n != len(batch) {
			return nil, fmt.Errorf("%w: %s", ErrMissingBody, out[batch[n].dst].CanonicalID)
		}
	}
	return out, nil
}

// ListObjectsByKindOwnerWhere returns the objects of one kind for one owner
// whose header keep accepts, newest first, in one read-only transaction:
// phase 1 reads the headers (headersByKindOwnerSQL: the newest limit, or all
// when limit < 0) and runs keep on each, which sees no body; phase 2 reads
// the bodies of the kept rows only, from og_bodies by obj_id. A keep error
// ends the read with that error. A nil keep keeps every row.
func (s *SQLStore) ListObjectsByKindOwnerWhere(ctx context.Context, kind, ownerID string, limit int, keep func(HeaderRow) (bool, error)) ([]Object, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("objectgraph sql: nil store")
	}
	if err := checkReadKind(ctx, ObjectKind(kind)); err != nil {
		return nil, err
	}
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return nil, fmt.Errorf("objectgraph sql: owner_id is required")
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: begin kind owner tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	query, args := headersByKindOwnerSQL(kind, ownerID, limit)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: list headers by kind owner: %w", err)
	}
	var kept []HeaderRow
	for rows.Next() {
		h, err := scanHeader(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		if keep != nil {
			ok, err := keep(h)
			if err != nil {
				rows.Close()
				return nil, err
			}
			if !ok {
				continue
			}
		}
		kept = append(kept, h)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("objectgraph sql: iterate headers by kind owner: %w", err)
	}
	rows.Close()
	objects, err := attachBodies(ctx, tx, kept)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("objectgraph sql: kind owner commit: %w", err)
	}
	return objects, nil
}

// JSONBodyFieldRow is extracted JSON body fields plus computer_id. Management
// rewarm indexes pending delivered worker-updates this way so it does not
// materialize blob bodies.
type JSONBodyFieldRow struct {
	CanonicalID string
	ComputerID  string
	Fields      []string
}

// jsonBodyFieldsFromSQL is ListJSONBodyFieldsByKindOwner's FROM clause: the
// headers in idx_og_objects_kind_owner_updated order (the first limit index
// entries), each body by obj_id.
const jsonBodyFieldsFromSQL = objectFromSQL + ` WHERE h.object_kind = ? AND h.owner_id = ? ORDER BY h.updated_at DESC LIMIT ?`

// ListJSONBodyFieldsByKindOwner extracts JSON body fields for one kind+owner
// using idx_og_objects_kind_owner. It does not SELECT body.
func (s *SQLStore) ListJSONBodyFieldsByKindOwner(ctx context.Context, kind, ownerID string, jsonPaths []string, limit int) ([]JSONBodyFieldRow, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("objectgraph sql: nil store")
	}
	if err := checkReadKind(ctx, ObjectKind(kind)); err != nil {
		return nil, err
	}
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return nil, fmt.Errorf("objectgraph sql: owner_id is required")
	}
	if len(jsonPaths) == 0 {
		return nil, fmt.Errorf("objectgraph sql: json path is required")
	}
	query := `SELECT h.canonical_id, h.computer_id`
	args := make([]any, 0, len(jsonPaths)+3)
	for _, path := range jsonPaths {
		if strings.TrimSpace(path) == "" {
			return nil, fmt.Errorf("objectgraph sql: json path is required")
		}
		query += `, ` + jsonTextSQL(bodyTextSQL, `?`)
		args = append(args, jsonTextArgs(path)...)
	}
	query += jsonBodyFieldsFromSQL
	args = append(args, kind, ownerID, NormalizedLimit(limit))
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: list json body fields: %w", err)
	}
	defer rows.Close()
	var out []JSONBodyFieldRow
	for rows.Next() {
		var canonicalID, computerID sql.NullString
		nulls := make([]sql.NullString, len(jsonPaths))
		dest := make([]any, 2+len(jsonPaths))
		dest[0] = &canonicalID
		dest[1] = &computerID
		for i := range nulls {
			dest[i+2] = &nulls[i]
		}
		if scanErr := rows.Scan(dest...); scanErr != nil {
			return nil, scanErr
		}
		fields := make([]string, len(jsonPaths))
		for i, ns := range nulls {
			if ns.Valid && ns.String != "null" {
				fields[i] = ns.String
			}
		}
		out = append(out, JSONBodyFieldRow{CanonicalID: canonicalID.String, ComputerID: computerID.String, Fields: fields})
	}
	return out, rows.Err()
}

// GetEdge finds a single non-tombstoned edge by from_id + kind.
func (s *SQLStore) GetEdge(ctx context.Context, fromID string, kind EdgeKind) (Edge, error) {
	if s == nil || s.db == nil {
		return Edge{}, fmt.Errorf("objectgraph sql: nil store")
	}
	return scanEdge(s.db.QueryRowContext(ctx,
		`SELECT edge_id, from_id, to_id, kind, metadata, created_at, tombstone
		 FROM og_edges WHERE from_id = ? AND kind = ? AND tombstone = 0
		 LIMIT 1`, fromID, string(kind)))
}

// ListEdgesFrom lists all non-tombstoned edges from a given object ID.
func (s *SQLStore) ListEdgesFrom(ctx context.Context, fromID string) ([]Edge, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("objectgraph sql: nil store")
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT edge_id, from_id, to_id, kind, metadata, created_at, tombstone
		 FROM og_edges WHERE from_id = ? AND tombstone = 0 ORDER BY created_at`, fromID)
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: list edges from: %w", err)
	}
	defer rows.Close()
	var out []Edge
	for rows.Next() {
		edge, err := scanEdge(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, edge)
	}
	return out, rows.Err()
}

// ListEdgesByKind lists all non-tombstoned edges of a given kind from
// a given object.
func (s *SQLStore) ListEdgesByKind(ctx context.Context, fromID string, kind EdgeKind) ([]Edge, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("objectgraph sql: nil store")
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT edge_id, from_id, to_id, kind, metadata, created_at, tombstone
		 FROM og_edges WHERE from_id = ? AND kind = ? AND tombstone = 0 ORDER BY created_at`,
		fromID, string(kind))
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: list edges by kind: %w", err)
	}
	defer rows.Close()
	var out []Edge
	for rows.Next() {
		edge, err := scanEdge(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, edge)
	}
	return out, rows.Err()
}

// evaluateConditions checks conditions in a read transaction, for a write the
// projection interceptor will make later.
func (s *SQLStore) evaluateConditions(ctx context.Context, conditions []ObjectCondition) ([]ObjectCondition, error) {
	if len(conditions) == 0 {
		return nil, nil
	}
	tx, err := s.readerDB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("objectgraph sql: begin condition tx: %w (%w)", err, ErrWriteNotStarted)
	}
	defer func() { _ = tx.Rollback() }()
	if err := CheckConditions(ctx, tx, conditions); err != nil {
		return nil, err
	}
	return append([]ObjectCondition(nil), conditions...), nil
}

// CheckConditions compares each condition with the stored object, in
// canonical-ID order, and returns ErrConflict on the first that fails.
func CheckConditions(ctx context.Context, tx *sql.Tx, conditions []ObjectCondition) error {
	orderedConditions := append([]ObjectCondition(nil), conditions...)
	sort.Slice(orderedConditions, func(i, j int) bool {
		return strings.TrimSpace(orderedConditions[i].CanonicalID) < strings.TrimSpace(orderedConditions[j].CanonicalID)
	})
	seen := make(map[string]struct{}, len(orderedConditions))
	const condSelectSQL = `SELECT version_id, content_hash, tombstone FROM og_objects WHERE canonical_id = ?`
	var condStmt *sql.Stmt
	if len(orderedConditions) > 1 {
		var prepErr error
		condStmt, prepErr = tx.PrepareContext(ctx, condSelectSQL)
		if prepErr != nil {
			return fmt.Errorf("objectgraph sql: prepare condition check: %w", prepErr)
		}
		defer condStmt.Close()
	}
	for _, condition := range orderedConditions {
		id := strings.TrimSpace(condition.CanonicalID)
		if id == "" {
			return fmt.Errorf("objectgraph sql: empty conditional canonical_id")
		}
		if _, duplicate := seen[id]; duplicate {
			return fmt.Errorf("objectgraph sql: duplicate condition %s", id)
		}
		seen[id] = struct{}{}
		var versionID, contentHash string
		var tombstone bool
		var err error
		if condStmt != nil {
			err = condStmt.QueryRowContext(ctx, id).Scan(&versionID, &contentHash, &tombstone)
		} else {
			err = tx.QueryRowContext(ctx, condSelectSQL, id).Scan(&versionID, &contentHash, &tombstone)
		}
		switch {
		case err == sql.ErrNoRows && !condition.Exists:
			continue
		case err == sql.ErrNoRows:
			return fmt.Errorf("%w: object %s does not exist", ErrConflict, id)
		case err != nil:
			return fmt.Errorf("objectgraph sql: compare object %s: %w", id, err)
		case !condition.Exists:
			return fmt.Errorf("%w: object %s already exists", ErrConflict, id)
		case condition.ExpectedVersionID != "" && versionID != condition.ExpectedVersionID:
			return fmt.Errorf("%w: object %s version is %q, expected %q", ErrConflict, id, versionID, condition.ExpectedVersionID)
		case condition.ExpectedContentHash != "" && contentHash != condition.ExpectedContentHash:
			return fmt.Errorf("%w: object %s content is %q, expected %q", ErrConflict, id, contentHash, condition.ExpectedContentHash)
		case tombstone && !condition.AllowTombstone:
			return fmt.Errorf("%w: object %s was deleted", ErrConflict, id)
		}
	}
	return nil
}

func (s *SQLStore) DeleteObject(ctx context.Context, id string) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("objectgraph sql: nil store")
	}
	if s.intercept != nil {
		// Read the object, then append the tombstone through the interceptor
		// (a host round-trip) with no connection held.
		obj, err := scanObject(s.readerDB().QueryRowContext(ctx, objectSelectSQL+` WHERE h.canonical_id = ?`, id))
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil
			}
			return err
		}
		// The tombstone carries the whole object, so it is admitted only
		// over the version that was read: a concurrent update makes this
		// ErrConflict instead of being overwritten with older content.
		ctx = withBatchConditions(ctx, []ObjectCondition{{CanonicalID: obj.CanonicalID, Exists: true,
			ExpectedVersionID: obj.VersionID, ExpectedContentHash: obj.ContentHash,
			// A repeated delete rewrites the tombstone and stays idempotent.
			AllowTombstone: true}})
		obj.Tombstone = true
		if err := s.intercept(ctx, []Object{obj}, nil); err != nil {
			return err
		}
		s.noteStoryDelete()
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("objectgraph sql: delete object: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM og_objects WHERE canonical_id = ?`, id); err != nil {
		return fmt.Errorf("objectgraph sql: delete object: %w", err)
	}
	s.derived.Drop(ctx, tx, id)
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("objectgraph sql: delete object: commit: %w", err)
	}
	s.noteStoryDelete()
	return nil
}

func (s *SQLStore) Close() error {
	// The caller owns the *sql.DB; do not close it here.
	return nil
}

// Compile-time assertions.
var (
	_ Store                  = (*SQLStore)(nil)
	_ BatchStore             = (*SQLStore)(nil)
	_ ProjectedSnapshotStore = (*SQLStore)(nil)
)

type rowScanner interface {
	Scan(dest ...any) error
}

// ErrMissingBody is a header whose og_bodies row is missing: a broken
// invariant (every header has exactly one body row), reported instead of
// reading as a NULL body.
var ErrMissingBody = errors.New("objectgraph sql: object header has no body row")

// scanObjectRow scans one objectColumnsSQL row, with an optional leading
// h.obj_id destination (when objID != nil). Callers decide how to handle a
// missing og_bodies row (!bodyID.Valid).
func scanObjectRow(row rowScanner, objID *int64) (Object, sql.NullInt64, error) {
	var obj Object
	var metadata string
	var bodyID sql.NullInt64
	var err error
	if objID != nil {
		err = row.Scan(
			objID, &obj.CanonicalID, &obj.ObjectKind, &obj.OwnerID, &obj.ComputerID,
			&obj.VersionID, &obj.ContentHash, &bodyID, &obj.Body, &metadata,
			&obj.CreatedAt, &obj.UpdatedAt, &obj.Tombstone, &obj.SupersededBy,
		)
	} else {
		err = row.Scan(
			&obj.CanonicalID, &obj.ObjectKind, &obj.OwnerID, &obj.ComputerID,
			&obj.VersionID, &obj.ContentHash, &bodyID, &obj.Body, &metadata,
			&obj.CreatedAt, &obj.UpdatedAt, &obj.Tombstone, &obj.SupersededBy,
		)
	}
	if err != nil {
		if err == sql.ErrNoRows {
			return Object{}, sql.NullInt64{}, ErrNotFound
		}
		return Object{}, sql.NullInt64{}, fmt.Errorf("objectgraph sql: scan object: %w", err)
	}
	obj.Metadata = json.RawMessage(metadata)
	obj.CreatedAt = obj.CreatedAt.UTC()
	obj.UpdatedAt = obj.UpdatedAt.UTC()
	return obj, bodyID, nil
}

// scanObject scans one objectColumnsSQL row.
func scanObject(row rowScanner) (Object, error) {
	obj, bodyID, err := scanObjectRow(row, nil)
	if err != nil {
		return Object{}, err
	}
	if !bodyID.Valid {
		return Object{}, fmt.Errorf("%w: %s", ErrMissingBody, obj.CanonicalID)
	}
	return obj, nil
}

func scanEdge(row rowScanner) (Edge, error) {
	var edge Edge
	var metadata string
	if err := row.Scan(
		&edge.EdgeID, &edge.FromID, &edge.ToID, &edge.Kind, &metadata,
		&edge.CreatedAt, &edge.Tombstone,
	); err != nil {
		if err == sql.ErrNoRows {
			return Edge{}, ErrNotFound
		}
		return Edge{}, fmt.Errorf("objectgraph sql: scan edge: %w", err)
	}
	edge.Metadata = json.RawMessage(metadata)
	edge.CreatedAt = edge.CreatedAt.UTC()
	return edge, nil
}
