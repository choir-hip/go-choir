package objectgraph

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// ScopedBackend exposes typed, reader-declared, conditional-batch persistence
// over an objectgraph.Store for kernel commons substrates (such as
// internal/worldmachine) without exposing raw graph read primitives outside
// the graph's owner packages (MA3.3 / check-store-handles).
//
// Reads (LoadObject, LoadScope) may run on a separate read store (the SQLite
// read pool) while CommitConditional stays on the single write store, so a
// snapshot scan never holds the one writer connection.
type ScopedBackend struct {
	readStore  Store
	writeStore Store
}

// NewScopedBackend wraps store in a ScopedBackend that reads and writes
// through the same store.
func NewScopedBackend(store Store) *ScopedBackend {
	return NewScopedBackendReadWrite(store, store)
}

// NewScopedBackendReadWrite wraps readStore for LoadObject and LoadScope and
// writeStore for CommitConditional. A nil readStore falls back to writeStore;
// a nil writeStore falls back to readStore.
func NewScopedBackendReadWrite(readStore, writeStore Store) *ScopedBackend {
	if readStore == nil {
		readStore = writeStore
	}
	if writeStore == nil {
		writeStore = readStore
	}
	return &ScopedBackend{readStore: readStore, writeStore: writeStore}
}

func ensureReader(ctx context.Context) context.Context {
	if _, ok := ReaderFrom(ctx); ok {
		return ctx
	}
	return WithReader(ctx, WriterKernel)
}

// LoadObject reads a single object by canonical ID with a declared reader.
func (b *ScopedBackend) LoadObject(ctx context.Context, canonicalID string) (Object, error) {
	if b == nil || b.readStore == nil {
		return Object{}, fmt.Errorf("objectgraph: nil scoped backend")
	}
	return b.readStore.GetObject(ensureReader(ctx), canonicalID)
}

// LoadScope reads all live objects matching (ownerID, computerID) and kinds.
// When the underlying store implements FilteredSnapshotStore (e.g. SQLStore),
// only the requested kinds are read from one serializable read transaction via
// ReadObjectSnapshotFiltered, avoiding a full-computer graph scan. Otherwise
// it falls back to SnapshotStore or per-kind ListObjects.
func (b *ScopedBackend) LoadScope(ctx context.Context, ownerID, computerID string, kinds []ObjectKind) ([]Object, error) {
	if b == nil || b.readStore == nil {
		return nil, fmt.Errorf("objectgraph: nil scoped backend")
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return nil, fmt.Errorf("objectgraph: LoadScope requires non-empty owner_id and computer_id")
	}
	ctx = ensureReader(ctx)

	kindSet := make(map[ObjectKind]bool, len(kinds))
	for _, k := range kinds {
		kindSet[k] = true
	}

	if fs, ok := b.readStore.(FilteredSnapshotStore); ok {
		all, err := fs.ReadObjectSnapshotFiltered(ctx, ownerID, computerID, kinds, nil)
		if err != nil {
			return nil, err
		}
		out := make([]Object, 0, len(all))
		for _, obj := range all {
			if obj.Tombstone {
				continue
			}
			if len(kindSet) == 0 || kindSet[obj.ObjectKind] {
				out = append(out, obj)
			}
		}
		return out, nil
	}

	if ss, ok := b.readStore.(SnapshotStore); ok {
		all, err := ss.ReadObjectSnapshot(ctx, ownerID, computerID)
		if err != nil {
			return nil, err
		}
		out := make([]Object, 0, len(all))
		for _, obj := range all {
			if obj.Tombstone {
				continue
			}
			if len(kindSet) == 0 || kindSet[obj.ObjectKind] {
				out = append(out, obj)
			}
		}
		return out, nil
	}

	live := false
	var out []Object
	for _, kind := range kinds {
		rows, err := b.readStore.ListObjects(ctx, ListFilter{
			Kind:       kind,
			OwnerID:    ownerID,
			ComputerID: computerID,
			Limit:      1 << 30,
			Tombstone:  &live,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}

// CommitConditional applies conditions and batch atomically. On a
// ConditionalBatchStore (such as SQLStore), every condition check and mutation
// runs inside one database transaction. On a non-batch store (such as
// MemoryStore), CheckWriteAs and every condition are verified before puts.
func (b *ScopedBackend) CommitConditional(ctx context.Context, conditions []ObjectCondition, batch Batch) error {
	if b == nil || b.writeStore == nil {
		return fmt.Errorf("objectgraph: nil scoped backend")
	}
	if len(conditions) > 1 {
		sorted := make([]ObjectCondition, len(conditions))
		copy(sorted, conditions)
		sort.Slice(sorted, func(i, j int) bool {
			return sorted[i].CanonicalID < sorted[j].CanonicalID
		})
		conditions = sorted
	}
	if cbs, ok := b.writeStore.(ConditionalBatchStore); ok {
		return cbs.PutBatchConditional(ctx, conditions, batch)
	}
	if err := CheckWriteAs(ctx, batch.Objects, batch.Edges); err != nil {
		return err
	}
	readStore := b.readStore
	if readStore == nil {
		readStore = b.writeStore
	}
	readCtx := ensureReader(ctx)
	for _, cond := range conditions {
		existing, err := readStore.GetObject(readCtx, cond.CanonicalID)
		if !cond.Exists {
			if err == nil && !existing.Tombstone {
				return fmt.Errorf("%w: object %s already exists", ErrConflict, cond.CanonicalID)
			}
			if err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
			continue
		}
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return fmt.Errorf("%w: object %s missing", ErrConflict, cond.CanonicalID)
			}
			return err
		}
		if existing.Tombstone && !cond.AllowTombstone {
			return fmt.Errorf("%w: object %s tombstoned", ErrConflict, cond.CanonicalID)
		}
		if cond.ExpectedContentHash != "" && existing.ContentHash != cond.ExpectedContentHash {
			return fmt.Errorf("%w: object %s content hash mismatch", ErrConflict, cond.CanonicalID)
		}
		if cond.ExpectedVersionID != "" && existing.VersionID != cond.ExpectedVersionID {
			return fmt.Errorf("%w: object %s version mismatch", ErrConflict, cond.CanonicalID)
		}
	}
	for _, obj := range batch.Objects {
		if err := b.writeStore.PutObject(ctx, obj); err != nil {
			return err
		}
	}
	for _, edge := range batch.Edges {
		if err := b.writeStore.PutEdge(ctx, edge); err != nil {
			return err
		}
	}
	return nil
}

// Keep the fallback, incremental SQL maintenance and online comparison
// on identical SQLite predicates, including first-key and malformed JSON.
const beatDeskPredicate = `tombstone=0 AND CASE WHEN json_valid(metadata) THEN json_extract(metadata,'$.entity_kind')='desk' ELSE 1 END`
const beatEventPredicate = `tombstone=0 AND CASE WHEN json_valid(metadata) THEN
 (json_extract(metadata,'$.stroke')='outcome' AND json_extract(metadata,'$.author_entity_id')='desk:newsroom:front')
 OR (json_extract(metadata,'$.stroke') IN ('outcome','forecast') AND json_extract(metadata,'$.author_entity_id') GLOB 'desk:newsroom:beat:*')
 ELSE 1 END`

// beatRoutingSQL loads only desk entities and newsroom beat/front routing events
// in one consistent WAL read snapshot. Using UNION ALL binds object_kind in
// idx_og_objects_owner_computer_kind on both branches even after ANALYZE on a
// skewed single-tenant Paper store (an OR or IN branch degrades to SCAN h).
const beatRoutingSQL = scopedObjectSelectSQL + ` WHERE h.object_kind='choir.wm_entity' AND h.owner_id=? AND h.computer_id=? AND ` + beatDeskPredicate + `
UNION ALL
` + scopedObjectSelectSQL + ` WHERE h.object_kind='choir.wm_event' AND h.owner_id=? AND h.computer_id=? AND ` + beatEventPredicate

// Scope headers before fetching bodies. Keep missing headers visible to
// readDerivedTx so its stale-row tripwire still withdraws the family.
const beatRoutingIDsSQL = `SELECT og_key_index.canonical_id,og_key_index.owner_id,og_key_index.updated_at,og_key_index.content_hash
 FROM og_key_index INDEXED BY idx_og_key_index_recent
 LEFT JOIN og_objects h ON h.canonical_id=og_key_index.canonical_id
 WHERE key_name=? AND key_value='1' AND og_key_index.owner_id=? AND (h.computer_id=? OR h.obj_id IS NULL)`

func (s *SQLStore) readBeatRouting(ctx context.Context, owner, computer string) ([]Object, bool, error) {
	d := s.derived
	if !d.readable(KeyBeatRoutingDesk) || !d.readable(KeyBeatRoutingEvent) {
		return nil, false, nil
	}
	d.sideReads.Add(1)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable, ReadOnly: true})
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	var out []Object
	for _, name := range []string{KeyBeatRoutingDesk, KeyBeatRoutingEvent} {
		rows, ok, err := s.readDerivedTx(ctx, tx, derivedFamilyByName(name), beatRoutingIDsSQL, []any{name, owner, computer})
		if !ok || err != nil {
			return nil, false, err
		}
		out = append(out, rows...)
	}
	return out, true, nil
}

// LoadBeatRouting reads one consistent view without entering the full-snapshot
// queue. Lifecycle claims can only be authored by Front or a parent Beat.
// Filter headers before joining bodies, including on a cold guest read pool.
func (b *ScopedBackend) LoadBeatRouting(ctx context.Context, owner, computer string) ([]Object, error) {
	owner = strings.TrimSpace(owner)
	computer = strings.TrimSpace(computer)
	if b == nil || b.readStore == nil || owner == "" || computer == "" {
		return nil, fmt.Errorf("objectgraph: beat routing requires a scoped store")
	}
	ctx = ensureReader(ctx)
	kinds := []ObjectKind{"choir.wm_entity", "choir.wm_event"}
	if s, ok := b.readStore.(*SQLStore); ok && s.db != nil {
		if err := checkReadKinds(ctx, kinds); err != nil {
			return nil, err
		}
		if objs, ok, err := s.readBeatRouting(ctx, owner, computer); ok || err != nil {
			return objs, err
		}
		return s.queryObjects(ctx, beatRoutingSQL, owner, computer, owner, computer)
	}
	if fs, ok := b.readStore.(FilteredSnapshotStore); ok {
		return fs.ReadObjectSnapshotFiltered(ctx, owner, computer, kinds, func(k ObjectKind, raw json.RawMessage) bool {
			var m struct {
				Entity string `json:"entity_kind"`
				Author string `json:"author_entity_id"`
				Stroke string `json:"stroke"`
			}
			if json.Unmarshal(raw, &m) != nil {
				return true
			}
			if k == kinds[0] {
				return m.Entity == "desk"
			}
			return m.Stroke == "outcome" && m.Author == "desk:newsroom:front" ||
				(m.Stroke == "outcome" || m.Stroke == "forecast") && strings.HasPrefix(m.Author, "desk:newsroom:beat:")
		})
	}
	return b.LoadScope(ctx, owner, computer, kinds)
}

const authorForecastSQL = scopedObjectSelectSQL + ` WHERE h.owner_id=? AND h.computer_id=? AND h.object_kind=? AND h.tombstone=0
 AND CASE WHEN json_valid(h.metadata) THEN json_extract(h.metadata,'$.author_entity_id')=? AND json_extract(h.metadata,'$.stroke')='forecast' ELSE 1 END`

// LoadWMForecastsByAuthor reads candidate forecasts for cold supersession
// checks. Filter scoped headers before fetching bodies, outside the snapshot
// queue. Rows with malformed metadata are conservatively returned for body-
// based verification by the caller.
func (b *ScopedBackend) LoadWMForecastsByAuthor(ctx context.Context, owner, computer, author string) ([]Object, error) {
	const kind ObjectKind = "choir.wm_event"
	if b == nil || b.readStore == nil || owner == "" || computer == "" || author == "" {
		return nil, fmt.Errorf("objectgraph: invalid forecast scope or author")
	}
	ctx = ensureReader(ctx)
	if err := checkReadKind(ctx, kind); err != nil {
		return nil, err
	}
	if s, ok := b.readStore.(*SQLStore); ok && s.db != nil {
		return s.queryObjects(ctx, authorForecastSQL, owner, computer, string(kind), author)
	}
	return b.LoadScope(ctx, owner, computer, []ObjectKind{kind})
}
