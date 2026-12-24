package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Retrieval schema for Store B (rungs 1-3 of
// docs/archive/reports/object-graph-retrieval-research-2026-10-14.md; problem record
// docs/archive/problems/corpus-retrieval-windowed-unindexed-untimed-2026-10-14.md).
//
// Every step is idempotent (IF NOT EXISTS, or an index-exists check),
// none runs inside Bootstrap: index builds over millions of rows take
// minutes, so corpusd starts serving on the old query shapes and each new
// shape switches on only once its index or table reports live. A step that
// fails leaves the old shape in use and is retried.

// Index and table names. Plan tests assert on them.
const (
	idxObjectsKindOwnerComputerUpdated = "idx_og_objects_kind_owner_computer_updated"
	idxEdgesToKind                     = "idx_og_edges_to_kind"
	// ogLookupKeysTable holds the one metadata value each registered kind
	// is looked up by, one row per object, written in the same transaction
	// as the object. It is a side table rather than an expression index
	// because the registered kinds are small (publications, routes, checks,
	// proposals) and the seek is a primary-key range.
	ogLookupKeysTable = "og_lookup_keys"
	// ogLookupFieldKeysTable holds the extra metadata fields of a kind whose
	// key is not its single primary field (choir.publication's source_doc_id
	// and merged_into). It is separate so adding fields never rewrites the
	// 1.4M rows already in og_lookup_keys.
	ogLookupFieldKeysTable = "og_lookup_field_keys"
	// ogLookupKeyChars bounds the key. A longer value is truncated in the
	// key; the lookup still compares the full JSON value, so truncation
	// narrows the seek and never changes an answer.
	ogLookupKeyChars = 255
)

const ogLookupKeysDDL = `
CREATE TABLE IF NOT EXISTS og_lookup_keys (
	object_kind  TEXT NOT NULL,
	lookup_key   TEXT COLLATE "C" NOT NULL,
	canonical_id TEXT COLLATE "C" NOT NULL,
	PRIMARY KEY (object_kind, lookup_key, canonical_id)
);
CREATE INDEX IF NOT EXISTS idx_og_lookup_keys_object ON og_lookup_keys(canonical_id);
`

const ogLookupFieldKeysDDL = `
CREATE TABLE IF NOT EXISTS og_lookup_field_keys (
	object_kind  TEXT NOT NULL,
	lookup_field TEXT COLLATE "C" NOT NULL,
	lookup_key   TEXT COLLATE "C" NOT NULL,
	canonical_id TEXT COLLATE "C" NOT NULL,
	PRIMARY KEY (object_kind, lookup_field, lookup_key, canonical_id)
);
CREATE INDEX IF NOT EXISTS idx_og_lookup_field_keys_object ON og_lookup_field_keys(canonical_id);
`

// metadataLookupKey is one (kind, JSON path) pair served by the lookup key.
type metadataLookupKey struct {
	Kind string
	// Field is the top-level metadata field; the path is "$."+Field.
	Field string
}

// metadataLookupKeys are the Store B lookups by metadata value (B6, B7, B9
// of the research note's inventory, the two publish lookups, and the
// publication object's source_doc_id and merged_into lookups). A kind's first
// registered field is its primary field in og_lookup_keys (one row per
// object); any further fields of the same kind live in og_lookup_field_keys,
// one row per field and object.
var metadataLookupKeys = []metadataLookupKey{
	{Kind: "choir.public_route", Field: "route_path"},
	{Kind: "choir.publication_check", Field: "publication_version_id"},
	{Kind: "choir.publication_proposal", Field: "proposal_id"},
	{Kind: "choir.publication", Field: "publication_id"},
	{Kind: "choir.publication_version", Field: "publication_version_id"},
	// image_editorial.go finds another owner's publication by source_doc_id;
	// publication_merge.go checks merge chains by merged_into. Neither is the
	// publication's primary key.
	{Kind: "choir.publication", Field: "source_doc_id"},
	{Kind: "choir.publication", Field: "merged_into"},
	// The Library (S3, review 291 F1 and F2): a package release is found
	// by its id on another owner's read, and every listing version (keyed
	// by record_kind; a published release is public, owner 2026-11-03) is
	// what another owner's catalog pages through. The key was "widened"
	// before; the boot backfill re-keys those rows as stale.
	{Kind: "choir.package_release", Field: "release_id"},
	{Kind: "choir.release_listing", Field: "record_kind"},
	// The entity layer's duplicate check (R1, review 298 F2): a new
	// entity's normalised name against the owner's entity rows.
	{Kind: "choir.entity", Field: "normalized"},
}

// lookupKeyFields returns the registered fields of kind in registration order;
// the first is the legacy single-field key.
func lookupKeyFields(kind string) []string {
	var out []string
	for _, k := range metadataLookupKeys {
		if k.Kind == kind {
			out = append(out, k.Field)
		}
	}
	return out
}

// lookupKeyField returns the primary keyed field of kind, if any.
func lookupKeyField(kind string) (string, bool) {
	fields := lookupKeyFields(kind)
	if len(fields) == 0 {
		return "", false
	}
	return fields[0], true
}

// lookupKeyTarget reports whether (kind, field) is registered, and whether it
// lives in the legacy single-field table (the kind's primary field).
func lookupKeyTarget(kind, field string) (legacy, ok bool) {
	for i, f := range lookupKeyFields(kind) {
		if f == field {
			return i == 0, true
		}
	}
	return false, false
}

func lookupKeyPathField(jsonPath string) string {
	return strings.TrimPrefix(strings.TrimSpace(jsonPath), "$.")
}

// lookupKeyFor reports whether (kind, jsonPath) is served by a lookup key.
func lookupKeyFor(kind, jsonPath string) bool {
	_, ok := lookupKeyTarget(kind, lookupKeyPathField(jsonPath))
	return ok
}

// lookupKeyValue is value as the lookup key holds it.
func lookupKeyValue(value string) string {
	if utf8.RuneCountInString(value) <= ogLookupKeyChars {
		return value
	}
	return string([]rune(value)[:ogLookupKeyChars])
}

// objectLookupKeys returns each registered field's key as metadataJSONEq
// reads the field: a string's text, any other value's JSON text. A missing,
// null or unreadable field has no key.
func objectLookupKeys(kind string, metadata []byte) map[string]string {
	fields := lookupKeyFields(kind)
	if len(fields) == 0 {
		return nil
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(metadata, &all); err != nil {
		return nil
	}
	out := make(map[string]string)
	for _, field := range fields {
		raw, ok := all[field]
		if !ok || len(raw) == 0 || string(raw) == "null" {
			continue
		}
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			text = string(raw)
		}
		out[field] = lookupKeyValue(text)
	}
	return out
}

// objectLookupKey is the primary field's key.
func objectLookupKey(kind string, metadata []byte) (string, bool) {
	field, ok := lookupKeyField(kind)
	if !ok {
		return "", false
	}
	key, ok := objectLookupKeys(kind, metadata)[field]
	return key, ok
}

// sqlExecer is a *sql.DB or a *sql.Tx.
type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// deleteLookupKeys removes every key row of an object from both key tables,
// in the object's own transaction.
func (s *Store) deleteLookupKeys(ctx context.Context, x sqlExecer, canonicalID string) error {
	for _, table := range []string{ogLookupKeysTable, ogLookupFieldKeysTable} {
		if _, err := x.ExecContext(ctx, `DELETE FROM `+table+` WHERE canonical_id = ?`, canonicalID); err != nil {
			return fmt.Errorf("clear lookup key %s: %w", table, err)
		}
	}
	return nil
}

// writeLookupKey replaces an object's key rows, in the object's own
// transaction. It is a no-op for an unregistered kind and until the tables
// exist.
func (s *Store) writeLookupKey(ctx context.Context, x sqlExecer, obj objectgraph.Object) error {
	if s == nil || !s.retrievalState.lookupKeysReady.Load() {
		return nil
	}
	kind := string(obj.ObjectKind)
	if _, registered := lookupKeyField(kind); !registered {
		return nil
	}
	if err := s.deleteLookupKeys(ctx, x, obj.CanonicalID); err != nil {
		return err
	}
	keys := objectLookupKeys(kind, obj.Metadata)
	if len(keys) == 0 {
		return nil
	}
	primary, _ := lookupKeyField(kind)
	if key, ok := keys[primary]; ok {
		if _, err := x.ExecContext(ctx, `INSERT INTO og_lookup_keys (object_kind, lookup_key, canonical_id) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`,
			kind, key, obj.CanonicalID); err != nil {
			return fmt.Errorf("write lookup key: %w", err)
		}
	}
	for _, field := range lookupKeyFields(kind)[1:] {
		key, ok := keys[field]
		if !ok {
			continue
		}
		if _, err := x.ExecContext(ctx, `INSERT INTO og_lookup_field_keys (object_kind, lookup_field, lookup_key, canonical_id) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`,
			kind, field, key, obj.CanonicalID); err != nil {
			return fmt.Errorf("write field lookup key: %w", err)
		}
	}
	return nil
}

// retrievalSchemaState records which retrieval shapes are live. Reads are
// lock-free; the migration goroutine sets each flag once its step lands.
type retrievalSchemaState struct {
	// lookupKeysReady: the key tables exist (object writes maintain them).
	lookupKeysReady atomic.Bool
	// lookupKeyLive: every object of every legacy (primary) field has its
	// row in og_lookup_keys (lookups seek it).
	lookupKeyLive atomic.Bool
	// fieldLookupLive holds the extra fields whose backfill has completed,
	// keyed by kind+"\x00"+field; a field absent here is read by the JSON
	// comparison. A field is set only after its whole backfill finished, so
	// a half-filled key is never read as no match.
	lookupLiveMu    sync.Mutex
	fieldLookupLive map[string]bool
	// captureIndexReady: the capture projection tables exist (capture
	// writes maintain them).
	captureIndexReady atomic.Bool
	// captureResolutionReady: proj_capture_resolution exists (capture_resolution.go).
	captureResolutionReady atomic.Bool
	// edgesIndexBuilding: a build of idx_og_edges_to_kind_created is running.
	edgesIndexBuilding atomic.Bool
	// captureIndexComplete: every capture in og_objects is projected (the
	// search and URL routes answer).
	captureIndexComplete atomic.Bool
	// reads counts what the title-and-label search reads (capture_index.go),
	// so a test can assert the bound on rows and statements, not on time.
	reads captureReads
	// captureIndexDirty: an inline projection write failed; the next
	// reconcile pass repairs it.
	captureIndexDirty atomic.Bool
	// captureIndexGap is captures minus projection rows after the last
	// full pass: captures that cannot be projected.
	captureIndexGap atomic.Int64
	// reconcileKick wakes the periodic reconciler after a failed inline
	// projection write.
	reconcileKick chan struct{}

	migrateOnce sync.Once
	reconcileMu sync.Mutex
}

// MigrateRetrieval runs every retrieval schema step once, in order, and
// returns the first error after trying them all. It is safe to call
// repeatedly and concurrently with reads and writes.
func (s *Store) MigrateRetrieval(ctx context.Context) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("platform store: nil database")
	}
	var firstErr error
	note := func(step string, err error) {
		if err != nil {
			log.Printf("corpusd retrieval migrate step=%s err=%v", step, err)
			if firstErr == nil {
				firstErr = fmt.Errorf("retrieval migrate %s: %w", step, err)
			}
		}
	}
	note("objects_kind_owner_computer_updated", s.ensureCorpusIndex(ctx, "og_objects", idxObjectsKindOwnerComputerUpdated, "object_kind, owner_id, computer_id, updated_at"))
	note("edges_to_kind", s.ensureCorpusIndex(ctx, "og_edges", idxEdgesToKind, "to_id, kind"))
	note("lookup_keys", s.ensureLookupKeys(ctx))
	note("capture_index_tables", s.ensureCaptureIndexTables(ctx))
	if s.retrievalState.captureIndexReady.Load() {
		note("capture_index_reconcile", s.ReconcileCaptureIndex(ctx))
		note("capture_terms_cover_index", s.ensureCaptureTermsCoverIndex(ctx))
	}
	return firstErr
}

// StartRetrievalMigrations runs MigrateRetrieval in the background beside
// the listener, retrying failed steps with backoff, then reconciles the
// capture projection every interval. It returns at once.
func (s *Store) StartRetrievalMigrations(ctx context.Context, interval time.Duration) {
	if s == nil {
		return
	}
	if interval <= 0 {
		interval = 10 * time.Minute
	}
	s.retrievalState.migrateOnce.Do(func() {
		// The entity read's index builds on its own, whether or not the steps
		// below finish; a failed or timed out build is retried by every tick of
		// the periodic step.
		s.kickEdgesToKindCreatedIndex(ctx)
		go func() {
			backoff := 30 * time.Second
			for {
				start := time.Now()
				err := s.MigrateRetrieval(ctx)
				log.Printf("corpusd retrieval migrate done ms=%d err=%v live=%v",
					time.Since(start).Milliseconds(), err, s.RetrievalLive())
				if err == nil {
					break
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(backoff):
				}
				if backoff < 10*time.Minute {
					backoff *= 2
				}
			}
			s.retrievalPeriodic(ctx, interval)
		}()
	})
}

// retrievalPeriodic reconciles the capture projection every interval until
// ctx ends: a projection write that failed, or a projection table lost,
// is repaired without an operator.
func (s *Store) retrievalPeriodic(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.retrievalState.reconcileKick:
		}
		s.retrievalStep(ctx)
	}
}

// retrievalStep is one tick of retrievalPeriodic: tables if lost, reconcile of
// the projection, and the covering index of the term table if it is missing or
// was left invalid.
func (s *Store) retrievalStep(ctx context.Context) {
	if !s.retrievalState.captureIndexReady.Load() {
		if err := s.ensureCaptureIndexTables(ctx); err != nil {
			log.Printf("corpusd retrieval capture tables err=%v", err)
			return
		}
	}
	if err := s.ReconcileCaptureIndex(ctx); err != nil {
		log.Printf("corpusd retrieval reconcile err=%v", err)
	}
	if err := s.ensureCaptureTermsCoverIndex(ctx); err != nil {
		log.Printf("corpusd retrieval cover index err=%v", err)
	}
	s.kickEdgesToKindCreatedIndex(ctx)
}

// RetrievalLive reports which retrieval shapes are live (for /health and
// tests).
func (s *Store) RetrievalLive() map[string]bool {
	if s == nil {
		return map[string]bool{}
	}
	return map[string]bool{
		"lookup_keys":               s.allLookupKeysLive(),
		"capture_index":             s.retrievalState.captureIndexReady.Load(),
		"capture_index_complete":    s.retrievalState.captureIndexComplete.Load(),
		"capture_fulltext":          s.fullText.Load() != nil,
		"capture_fulltext_complete": s.fullText.Load() != nil && s.fullText.Load().complete.Load(),
	}
}

func validSchemaIdentifier(value string) bool {
	return value != "" && strings.IndexFunc(value, func(r rune) bool {
		return r != '_' && (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}) < 0
}

// corpusIndexExists reports whether a Store B table has the named index.
func (s *Store) corpusIndexExists(ctx context.Context, _, index string) (bool, error) {
	return dbx.IndexExists(ctx, s.corpus(), dbx.Postgres, index)
}

// ensureCorpusIndex creates a Store B index when it is absent.
func (s *Store) ensureCorpusIndex(ctx context.Context, table, index, columns string) error {
	if !validSchemaIdentifier(table) || !validSchemaIdentifier(index) {
		return fmt.Errorf("unsupported schema identifier %q/%q", table, index)
	}
	ok, err := s.corpusIndexExists(ctx, table, index)
	if err != nil || ok {
		return err
	}
	start := time.Now()
	if _, err := s.corpus().ExecContext(ctx, fmt.Sprintf("CREATE INDEX %s ON %s(%s)", index, table, columns)); err != nil {
		// A concurrent boot may have created it first.
		if ok, cerr := s.corpusIndexExists(ctx, table, index); cerr == nil && ok {
			return nil
		}
		return err
	}
	log.Printf("corpusd retrieval migrate index=%s table=%s ms=%d", index, table, time.Since(start).Milliseconds())
	return nil
}

// ensureLookupKeys creates the key tables, turns on key writes, backfills
// every registered key in bounded batches, and switches each key on only
// after its backfill finished. An interrupted backfill is simply run again:
// existing rows make completed batches no-ops, and while a key is off its
// lookups use the JSON comparison rather than read a half-filled table as no
// match.
func (s *Store) ensureLookupKeys(ctx context.Context) error {
	if _, err := s.corpus().ExecContext(ctx, ogLookupKeysDDL); err != nil {
		return err
	}
	if _, err := s.corpus().ExecContext(ctx, ogLookupFieldKeysDDL); err != nil {
		return err
	}
	s.retrievalState.lookupKeysReady.Store(true)
	s.retrievalState.lookupKeyLive.Store(false)
	s.clearExtraLookupKeysLive()
	start := time.Now()
	written := 0
	// The primary fields keep the old all-or-nothing legacy switch.
	for _, kind := range lookupKeyKinds() {
		field, _ := lookupKeyField(kind)
		n, err := s.backfillLookupKey(ctx, kind, field)
		written += n
		if err != nil {
			return err
		}
	}
	s.retrievalState.lookupKeyLive.Store(true)
	// Each extra field switches on alone when its backfill is complete.
	for _, k := range metadataLookupKeys {
		if primary, _ := lookupKeyField(k.Kind); k.Field == primary {
			continue
		}
		n, err := s.backfillLookupKey(ctx, k.Kind, k.Field)
		written += n
		if err != nil {
			return err
		}
		s.setFieldLookupLive(k.Kind, k.Field)
	}
	if written > 0 {
		log.Printf("corpusd retrieval migrate lookup_keys backfilled=%d ms=%d", written, time.Since(start).Milliseconds())
	}
	return nil
}

// lookupKeyKinds returns the registered kinds in registration order, once.
func lookupKeyKinds() []string {
	var out []string
	seen := map[string]bool{}
	for _, k := range metadataLookupKeys {
		if seen[k.Kind] {
			continue
		}
		seen[k.Kind] = true
		out = append(out, k.Kind)
	}
	return out
}

func lookupKeyLiveKey(kind, field string) string { return kind + "\x00" + field }

// lookupKeyLiveFor reports whether this key's backfill completed and lookups
// may seek its table; until then they use the JSON comparison.
func (s *Store) lookupKeyLiveFor(kind, field string) bool {
	primary, ok := lookupKeyField(kind)
	if !ok {
		return false
	}
	if field == primary {
		return s.retrievalState.lookupKeyLive.Load()
	}
	s.retrievalState.lookupLiveMu.Lock()
	defer s.retrievalState.lookupLiveMu.Unlock()
	return s.retrievalState.fieldLookupLive[lookupKeyLiveKey(kind, field)]
}

func (s *Store) setFieldLookupLive(kind, field string) {
	s.retrievalState.lookupLiveMu.Lock()
	defer s.retrievalState.lookupLiveMu.Unlock()
	if s.retrievalState.fieldLookupLive == nil {
		s.retrievalState.fieldLookupLive = map[string]bool{}
	}
	s.retrievalState.fieldLookupLive[lookupKeyLiveKey(kind, field)] = true
}

func (s *Store) clearExtraLookupKeysLive() {
	s.retrievalState.lookupLiveMu.Lock()
	s.retrievalState.fieldLookupLive = nil
	s.retrievalState.lookupLiveMu.Unlock()
}

// allLookupKeysLive reports whether every registered key is live.
func (s *Store) allLookupKeysLive() bool {
	if s == nil {
		return false
	}
	for _, k := range metadataLookupKeys {
		if !s.lookupKeyLiveFor(k.Kind, k.Field) {
			return false
		}
	}
	return true
}

// lookupKeyBackfillBatch is how many objects one backfill statement reads.
var lookupKeyBackfillBatch = 1000

// lookupKeyBackfillAfterBatch is a test seam: it runs after each batch
// commits, while no lock or transaction is held.
var lookupKeyBackfillAfterBatch func(kind, field string)

// lookupKeysPerInsert bounds one backfill statement.
const lookupKeysPerInsert = 500

// backfillLookupKey writes the key row of every object of kind in bounded
// batches, restoring missing or stale rows. It is restartable: a second run
// leaves matching rows alone.
func (s *Store) backfillLookupKey(ctx context.Context, kind, field string) (int, error) {
	legacy, registered := lookupKeyTarget(kind, field)
	if !registered {
		return 0, fmt.Errorf("lookup key (%s, %s) is not registered", kind, field)
	}
	prefix := "obj:" + kind + ":"
	end := "obj:" + kind + ";"
	after := prefix
	written := 0
	for {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		n, last, more, err := s.backfillLookupKeyBatchRetry(ctx, kind, field, legacy, prefix, end, after)
		written += n
		if err != nil {
			return written, err
		}
		if lookupKeyBackfillAfterBatch != nil {
			lookupKeyBackfillAfterBatch(kind, field)
		}
		if !more {
			return written, nil
		}
		after = last
	}
}

func (s *Store) backfillLookupKeyBatchRetry(ctx context.Context, kind, field string, legacy bool, prefix, end, after string) (int, string, bool, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		n, last, more, err := s.backfillLookupKeyBatch(ctx, kind, field, legacy, prefix, end, after)
		if err == nil {
			return n, last, more, nil
		}
		lastErr = err
		if !isRetryableLookupBackfillErr(err) || ctx.Err() != nil {
			return n, last, more, err
		}
	}
	return 0, "", false, lastErr
}

func isRetryableLookupBackfillErr(err error) bool {
	var pgErr interface{ SQLState() string }
	return errors.As(err, &pgErr) && (pgErr.SQLState() == "40001" || pgErr.SQLState() == "40P01")
}

// backfillLookupKeyBatch processes one bounded page under row locks held for
// that page only, so a write either completes before the page reads it or
// waits for the commit and then writes its own key rows.
func (s *Store) backfillLookupKeyBatch(ctx context.Context, kind, field string, legacy bool, prefix, end, after string) (written int, last string, more bool, err error) {
	tx, err := s.corpus().BeginTx(ctx, nil)
	if err != nil {
		return 0, "", false, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `SELECT canonical_id, metadata FROM og_objects
		WHERE canonical_id >= ? AND canonical_id < ? AND canonical_id > ? AND object_kind = ?
		ORDER BY canonical_id LIMIT ? FOR SHARE`, prefix, end, after, kind, lookupKeyBackfillBatch)
	if err != nil {
		return 0, "", false, err
	}
	type objRow struct{ id, metadata string }
	var objs []objRow
	for rows.Next() {
		var o objRow
		if err := rows.Scan(&o.id, &o.metadata); err != nil {
			_ = rows.Close()
			return 0, "", false, err
		}
		objs = append(objs, o)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil || len(objs) == 0 {
		return 0, "", false, err
	}
	last = objs[len(objs)-1].id
	more = len(objs) == lookupKeyBackfillBatch
	ids := make([]any, 0, len(objs))
	ph := make([]byte, 0, 2*len(objs))
	for i, o := range objs {
		ids = append(ids, o.id)
		if i > 0 {
			ph = append(ph, ',')
		}
		ph = append(ph, '?')
	}
	existing := map[string][]string{}
	var keyRows *sql.Rows
	if legacy {
		keyRows, err = tx.QueryContext(ctx, `SELECT canonical_id, lookup_key FROM og_lookup_keys WHERE canonical_id IN (`+string(ph)+`) AND object_kind = ?`, append(ids, kind)...)
	} else {
		keyRows, err = tx.QueryContext(ctx, `SELECT canonical_id, lookup_key FROM og_lookup_field_keys WHERE canonical_id IN (`+string(ph)+`) AND object_kind = ? AND lookup_field = ?`, append(ids, kind, field)...)
	}
	if err != nil {
		return 0, "", false, err
	}
	for keyRows.Next() {
		var id, key string
		if err := keyRows.Scan(&id, &key); err != nil {
			_ = keyRows.Close()
			return 0, "", false, err
		}
		existing[id] = append(existing[id], key)
	}
	err = keyRows.Err()
	_ = keyRows.Close()
	if err != nil {
		return 0, "", false, err
	}
	deleteRow := func(id string) error {
		var derr error
		if legacy {
			_, derr = tx.ExecContext(ctx, `DELETE FROM og_lookup_keys WHERE canonical_id = ? AND object_kind = ?`, id, kind)
		} else {
			_, derr = tx.ExecContext(ctx, `DELETE FROM og_lookup_field_keys WHERE canonical_id = ? AND object_kind = ? AND lookup_field = ?`, id, kind, field)
		}
		return derr
	}
	type addRow struct{ kind, field, key, id string }
	var adds []addRow
	for _, o := range objs {
		keys := objectLookupKeys(kind, []byte(o.metadata))
		key, hasKey := keys[field]
		cur := existing[o.id]
		if hasKey && len(cur) == 1 && cur[0] == key {
			continue
		}
		if len(cur) > 0 {
			if err := deleteRow(o.id); err != nil {
				return 0, "", false, err
			}
		}
		if hasKey {
			adds = append(adds, addRow{kind: kind, field: field, key: key, id: o.id})
		}
		written++
	}
	for start := 0; start < len(adds); start += lookupKeysPerInsert {
		chunk := adds[start:min(start+lookupKeysPerInsert, len(adds))]
		if legacy {
			values := strings.TrimSuffix(strings.Repeat("(?, ?, ?), ", len(chunk)), ", ")
			args := make([]any, 0, 3*len(chunk))
			for _, a := range chunk {
				args = append(args, a.kind, a.key, a.id)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO og_lookup_keys (object_kind, lookup_key, canonical_id) VALUES `+values+` ON CONFLICT DO NOTHING`, args...); err != nil {
				return 0, "", false, err
			}
		} else {
			values := strings.TrimSuffix(strings.Repeat("(?, ?, ?, ?), ", len(chunk)), ", ")
			args := make([]any, 0, 4*len(chunk))
			for _, a := range chunk {
				args = append(args, a.kind, a.field, a.key, a.id)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO og_lookup_field_keys (object_kind, lookup_field, lookup_key, canonical_id) VALUES `+values+` ON CONFLICT DO NOTHING`, args...); err != nil {
				return 0, "", false, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, "", false, err
	}
	return written, last, more, nil
}

// captureReads counts the rows and statements of a corpus search's term half.
type captureReads struct {
	termRows         atomic.Int64 // rows the term query returned to Go
	objectRows       atomic.Int64 // og_objects rows read for the candidates
	objectStatements atomic.Int64 // statements that read them
}

type captureReadsSnapshot struct{ termRows, objectRows, objectStatements int64 }

func (r *captureReads) snapshot() captureReadsSnapshot {
	return captureReadsSnapshot{r.termRows.Load(), r.objectRows.Load(), r.objectStatements.Load()}
}

func (a captureReadsSnapshot) minus(b captureReadsSnapshot) captureReadsSnapshot {
	return captureReadsSnapshot{a.termRows - b.termRows, a.objectRows - b.objectRows, a.objectStatements - b.objectStatements}
}
