package objectgraph

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// The og_key_index side table: a rollback-safe replacement for scanning JSON
// in og_objects for four hot equality reads (a run by agent_id, a
// commitment record by addressee, a source ref by doc_id, an actor wake
// outbox row by projected). The design, its
// failure modes and its rollback are in
// docs/archive/problems/store-hot-reads-need-a-rollback-safe-side-table-2026-10-21.md.
//
// In short. The table is created empty at open (nothing scales with
// og_objects). Every writer of og_objects, the replay included, derives the
// object's keys into the table in the same transaction (Maintain, Drop). A
// family of keys is read from the table only while the process knows it is
// complete and current: it becomes validated when an online pass
// (ValidateDerivedKeys, started after the listener is up) has compared the
// table with og_objects page by page, or at open when the family's mark says
// so (below). A read checks what it fetched against what the table promised
// and, on any difference, answers from the JSON path and withdraws the
// family. Anything this code cannot answer exactly keeps the JSON path.
//
// The marks (docs/design/derived-key-marks-2026-11-01.md). Each family has one
// sentinel row in the table (canonical_id '', key_value NULL) bound to the
// store's projection head. Every transaction that moves the head stamps the
// marks of the families readable in memory with the new head and deletes the
// others (StampMarks). Open trusts a mark only when it names this binary's
// mark generation and family definition and the store's current head
// (TrustDerivedKeyMarks). Every binary that can open the SQLite store
// maintains the table on its live writes; the writer that did not (an older
// binary's replay) moves the head without stamping, so its writes distrust
// the marks. A valid flag held only in memory, as before, would make every
// boot pay a pass that reads every keyed row.

// DerivedKeysTable is the name of the side table. The replay and witness
// extractors skip it: a derived index is not state.
const DerivedKeysTable = "og_key_index"

// The derived key families.
const (
	KeyWMTextureRevision   = "wm_event.texture_revision.v1"
	KeyWMBackingEvent      = "wm_backing.event_id.v1"
	KeyWMCitationFrom      = "wm_citation.from_event_id.v1"
	KeyBeatRoutingDesk     = "wm_entity.beat_routing.v1"
	KeyBeatRoutingEvent    = "wm_event.beat_routing.v1"
	KeyRunAgentID          = "run.agent_id"
	KeyCommitmentAddressee = "commitment_record.addressee"
	KeySourceRefDocID      = "source_ref.doc_id"
	// KeySourceRefRevisionID indexes choir.source_ref rows by their trimmed
	// text $.texture_revision_id so K23-B2 retirement can verify and delete
	// large documents in bounded revision batches without doc-wide scans.
	KeySourceRefRevisionID = "source_ref.texture_revision_id"
	// KeyActorWakeOutboxProjected answers the open-wakes list (projected =
	// "false") without reading every outbox row ever written
	// (docs/problems/actor-wake-outbox-list-full-scan-2026-10-23.md).
	KeyActorWakeOutboxProjected = "actor_wake_outbox.projected"

	KeyOpenConversationHead = "conversation_head.open.v1"
	// Keep malformed bodies visible so the inbox decoder reports the error.
	openConversationHeadPredicate = `tombstone=0 AND (CASE WHEN json_valid(` + bodyTextSQL + `) THEN json_extract(` + bodyTextSQL + `, '$.open')=1 ELSE 1 END)`
)

// sourceRefRevisionIDKeyExpr extracts a trimmed non-empty text
// $.texture_revision_id from og_objects.metadata and yields NULL for missing,
// non-text, or empty/whitespace-only values (malformed JSON errors and stores
// derive_ok = 0, key_value = NULL), matching textureSourceSetRetireRevFilterSQL.
const sourceRefRevisionIDKeyExpr = `CASE json_type(metadata, '$.texture_revision_id') WHEN 'text' THEN NULLIF(trim(CAST(json_extract(metadata, '$.texture_revision_id') AS TEXT), char(9, 10, 11, 12, 13, 32)), '') ELSE NULL END`

// ActorWakeOutboxKind is the object kind of the durable actor wake outbox.
const ActorWakeOutboxKind = ObjectKind("choir.actor_wake_outbox")

const (
	derivedKeyValueMaxChars  = 255
	derivedKeyDefaultPageLen = 200
	// derivedKeyFetchBatch bounds each primary-key IN list; see
	// snapshotFetchBatch.
	derivedKeyProgressEvery = 5 * time.Second
)

var (
	// derivedKeyCheckpointPages and derivedKeyCheckpointEvery bound how often
	// a validation pass persists its progress cursor: at most one small write
	// per this many pages or this much time, never one per page. Tests may set
	// them lower.
	derivedKeyCheckpointPages = 64
	derivedKeyCheckpointEvery = 30 * time.Second
)

const derivedKeysDDL = `CREATE TABLE IF NOT EXISTS ` + DerivedKeysTable + ` (
	canonical_id TEXT     NOT NULL,
	key_name     TEXT     NOT NULL,
	key_value    TEXT     NULL,
	owner_id     TEXT     NOT NULL,
	updated_at   DATETIME NOT NULL,
	content_hash TEXT     NOT NULL,
	derive_ok    INTEGER  NOT NULL DEFAULT 1,
	PRIMARY KEY (canonical_id, key_name)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_og_key_index_lookup ON ` + DerivedKeysTable + `(key_name, key_value, canonical_id);
CREATE INDEX IF NOT EXISTS idx_og_key_index_recent ON ` + DerivedKeysTable + `(key_name, key_value, owner_id, updated_at, canonical_id);
CREATE INDEX IF NOT EXISTS ` + derivedKeyBadIndex + ` ON ` + DerivedKeysTable + `(key_name) WHERE derive_ok = 0;
`

// derivedKeyBadIndex holds only the malformed key rows (derive_ok = 0), so
// the open's check that a trusted family has none is a point probe
// (derivedKeyBadProbeSQL). Its build on an existing store reads og_key_index
// once, never og_objects.
const derivedKeyBadIndex = "idx_og_key_index_bad"

// derivedFamily is one family of keys: the kind it covers and the SQL
// expression over an og_objects row that the JSON read evaluated.
type derivedFamily struct {
	Name string
	Kind ObjectKind
	// expr yields the untruncated value; the table holds substr(expr, 1, 255).
	expr string
	// ordered is true for a family read newest first through updated_at (the
	// addressee read): its key rows' updated_at is part of an answer, so the
	// validator and the tripwire compare it. The other families page by
	// canonical_id and compare only header columns.
	ordered bool
	// needsBody is true for a family whose expr reads the body: its derive
	// joins og_bodies (deriveSQL). Not part of markIdentity: the split moved
	// the body, not the expression.
	needsBody bool
	// sparse families store only qualifying rows. The expression is the
	// membership predicate and participates in the durable mark identity.
	sparse bool
	// For sparse relations expr yields the exact ID or NULL for a nonmember.
	// Unlike metadata prefix searches, relation lookups require the whole ID.
	sparseValue bool
}

func (fam *derivedFamily) membershipSQL() string {
	if fam.sparseValue {
		return "(" + fam.expr + ") IS NOT NULL"
	}
	return fam.expr
}

// The outbox family is first: a pass validates the families in this order,
// and the outbox is read by a loop every minute, while the others wait on a
// larger kind.
var derivedFamilies = []derivedFamily{
	{Name: KeyActorWakeOutboxProjected, Kind: ActorWakeOutboxKind, expr: jsonTextSQL(`metadata`, `'$.projected'`)},
	{Name: KeyOpenConversationHead, Kind: "choir.conversation_head", expr: openConversationHeadPredicate, sparse: true, needsBody: true},
	{Name: KeyBeatRoutingDesk, Kind: "choir.wm_entity", expr: beatDeskPredicate, sparse: true},
	{Name: KeyBeatRoutingEvent, Kind: "choir.wm_event", expr: beatEventPredicate, sparse: true},
	{Name: KeyWMTextureRevision, Kind: "choir.wm_event", expr: wmRevisionPredicate, sparse: true},
	{Name: KeyWMBackingEvent, Kind: "choir.wm_backing", expr: wmBackingValue, sparse: true, sparseValue: true},
	{Name: KeyWMCitationFrom, Kind: "choir.wm_citation", expr: wmCitationValue, sparse: true, sparseValue: true},
	{Name: KeyRunAgentID, Kind: "choir.run", expr: jsonTextSQL(`metadata`, `'$.agent_id'`)},
	{Name: KeyCommitmentAddressee, Kind: commitmentRecordKind, expr: jsonTextSQL(bodyTextSQL, `'$.addressee'`), ordered: true, needsBody: true},
	{Name: KeySourceRefDocID, Kind: "choir.source_ref", expr: jsonTextSQL(`metadata`, `'$.doc_id'`)},
	{Name: KeySourceRefRevisionID, Kind: "choir.source_ref", expr: sourceRefRevisionIDKeyExpr},
}

func derivedFamilyByName(name string) *derivedFamily {
	for i := range derivedFamilies {
		if derivedFamilies[i].Name == name {
			return &derivedFamilies[i]
		}
	}
	return nil
}

// keyed reports whether objects of the kind have derived keys.
func (d *DerivedKeys) keyed(kind ObjectKind) bool {
	return d != nil && d.tableReady.Load() && derivedFamilyForKind(kind) != nil
}

// Keyed reports whether objects of the kind have derived keys a delete of
// the object must drop. A nil DerivedKeys (replay) keys nothing.
func (d *DerivedKeys) Keyed(kind ObjectKind) bool { return d.keyed(kind) }

func derivedFamilyForKind(kind ObjectKind) *derivedFamily {
	for i := range derivedFamilies {
		if derivedFamilies[i].Kind == kind {
			return &derivedFamilies[i]
		}
	}
	return nil
}

// derivedFamilyForRead maps a metadata lookup to its family.
func derivedFamilyForMetadataRead(kind, jsonPath string) *derivedFamily {
	switch {
	case kind == "choir.run" && jsonPath == "$.agent_id":
		return derivedFamilyByName(KeyRunAgentID)
	case kind == "choir.source_ref" && jsonPath == "$.doc_id":
		return derivedFamilyByName(KeySourceRefDocID)
	case kind == string(ActorWakeOutboxKind) && jsonPath == "$.projected":
		return derivedFamilyByName(KeyActorWakeOutboxProjected)
	}
	return nil
}

// DerivedKeyExecer is the part of *sql.Tx that maintenance needs.
type DerivedKeyExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// DerivedKeys is the process-wide state of the side table, shared by the
// write and read stores of one database. Its maps are built once and never
// changed; the values are atomics.
//
// Withdrawal and publication are ordered by pubMu: Invalidate, a write that
// marks a family bad, and a pass's final check-and-set take it, so a
// withdrawal either lands before the pass compares its counters (and the pass
// does not publish) or after it publishes (and withdraws it again). A writer
// withdraws inside its transaction, before its commit, so a read that checks
// readability after its snapshot is taken sees every withdrawal of a row the
// snapshot holds (readDerived).
type DerivedKeys struct {
	tableReady     atomic.Bool
	validated      map[string]*atomic.Bool
	bad            map[string]*atomic.Bool
	poisoned       map[string]*atomic.Bool
	cursorVerified map[string]*atomic.Bool
	badWrites      map[string]*atomic.Uint64
	invalidations  map[string]*atomic.Uint64
	mismatches     map[string]*atomic.Uint64
	// writes counts the family's maintained writes and drops; passWrites is
	// its value when the last published pass started. A bad family written
	// since may have had its malformed row repaired (RepairPending).
	writes     map[string]*atomic.Uint64
	passWrites map[string]*atomic.Uint64
	pubMu      sync.Mutex
	passMu     sync.Mutex
	wake       chan struct{}
	// sideReads counts reads answered from the side table; passPages and
	// maxPageHoldNanos count the validator's pages and its longest one.
	sideReads        atomic.Uint64
	passPages        atomic.Uint64
	maxPageHoldNanos atomic.Int64
	// markHead reads the head fingerprint the marks are bound to
	// (derived_key_marks.go); nil keeps every mark untrusted and unstamped.
	markHead atomic.Pointer[DerivedKeyMarkHead]
	// markDB is the write handle (set by the store that created the table),
	// for the tripwire's durable mark delete from a read store.
	markDB atomic.Pointer[sql.DB]
	// Test seams, nil in production: beforeRead runs as a side-table read
	// starts, beforePublish as a pass is about to check and publish,
	// afterCheckpoint after a progress cursor was persisted. The interleaving
	// tests put a writer at each.
	beforeRead, beforePublish func(name string)
	afterCheckpoint           func(name, last string, checked int64)
}

func newDerivedKeys() *DerivedKeys {
	d := &DerivedKeys{
		validated:      map[string]*atomic.Bool{},
		bad:            map[string]*atomic.Bool{},
		poisoned:       map[string]*atomic.Bool{},
		cursorVerified: map[string]*atomic.Bool{},
		badWrites:      map[string]*atomic.Uint64{},
		invalidations:  map[string]*atomic.Uint64{},
		mismatches:     map[string]*atomic.Uint64{},
		writes:         map[string]*atomic.Uint64{},
		passWrites:     map[string]*atomic.Uint64{},
		wake:           make(chan struct{}, 1),
	}
	for _, fam := range derivedFamilies {
		d.validated[fam.Name] = new(atomic.Bool)
		d.bad[fam.Name] = new(atomic.Bool)
		d.poisoned[fam.Name] = new(atomic.Bool)
		d.cursorVerified[fam.Name] = new(atomic.Bool)
		d.badWrites[fam.Name] = new(atomic.Uint64)
		d.invalidations[fam.Name] = new(atomic.Uint64)
		d.mismatches[fam.Name] = new(atomic.Uint64)
		d.writes[fam.Name] = new(atomic.Uint64)
		d.passWrites[fam.Name] = new(atomic.Uint64)
	}
	return d
}

// DerivedKeyFamily names one derived-key family and the object kind it covers.
type DerivedKeyFamily struct {
	Name string
	Kind ObjectKind
}

// DerivedKeyFamilies lists the derived-key families in a stable order. It is
// a copy: callers cannot change the families or their expressions.
func DerivedKeyFamilies() []DerivedKeyFamily {
	out := make([]DerivedKeyFamily, 0, len(derivedFamilies))
	for _, f := range derivedFamilies {
		out = append(out, DerivedKeyFamily{Name: f.Name, Kind: f.Kind})
	}
	// Offline lifecycle tooling does not link the store's SQLite functions.
	// Its catalogue must still describe all guest families.
	if derivedFamilyByName(KeySourceRefPin) == nil {
		for _, f := range textureRetirementFamilies {
			out = append(out, DerivedKeyFamily{Name: f.Name, Kind: f.Kind})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// VerifyObjectFamilyTx checks inside tx that one derived-key family matches
// canonicalID's stored state in og_key_index. Dense (or unregistered) families
// require a derive_ok=1 row; sparse families require derive_ok=1 when the
// object satisfies the family's membership predicate and no row otherwise.
func (d *DerivedKeys) VerifyObjectFamilyTx(ctx context.Context, tx *sql.Tx, canonicalID, keyName string) error {
	want := true
	if fam := derivedFamilyByName(keyName); fam != nil && fam.sparse {
		q := `SELECT CASE WHEN (` + fam.membershipSQL() + `) THEN 1 ELSE 0 END FROM og_objects WHERE canonical_id=?`
		if fam.needsBody {
			q = `SELECT CASE WHEN (` + fam.membershipSQL() + `) THEN 1 ELSE 0 END FROM og_objects LEFT JOIN og_bodies ON og_bodies.obj_id=og_objects.obj_id WHERE og_objects.canonical_id=?`
		}
		var member int
		if err := tx.QueryRowContext(ctx, q, canonicalID).Scan(&member); err != nil {
			return fmt.Errorf("derived key %s unavailable", keyName)
		}
		want = member != 0
	}
	var ok bool
	err := tx.QueryRowContext(ctx, "SELECT derive_ok FROM "+DerivedKeysTable+" WHERE canonical_id=? AND key_name=?", canonicalID, keyName).Scan(&ok)
	if !want {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("derived key %s unexpected for non-member", keyName)
	}
	if err != nil || !ok {
		return fmt.Errorf("derived key %s unavailable", keyName)
	}
	return nil
}

// DerivedKeys returns the store's side-table state.
func (s *SQLStore) DerivedKeys() *DerivedKeys {
	if s == nil {
		return nil
	}
	return s.derived
}

// ShareDerivedKeys points this store at another store's side-table state:
// the read store must see what the write store validated.
func (s *SQLStore) ShareDerivedKeys(other *SQLStore) {
	if other != nil && other.derived != nil {
		s.derived = other.derived
	}
}

// Validated reports whether the family has been compared with og_objects in
// this process and is still current.
func (d *DerivedKeys) Validated(keyName string) bool {
	v := d.validated[keyName]
	return v != nil && v.Load()
}

// readable reports whether a read of the family may use the table.
func (d *DerivedKeys) readable(keyName string) bool {
	if d == nil || !d.tableReady.Load() {
		return false
	}
	v, b := d.validated[keyName], d.bad[keyName]
	return v != nil && v.Load() && !b.Load()
}

func (d *DerivedKeys) setValidated(name string, v bool) { d.validated[name].Store(v) }

// RepairPending reports whether a validated family is on the JSON path for a
// malformed row and has been written since its last pass started: the row may
// have been repaired, and only another pass can tell.
func (d *DerivedKeys) RepairPending(name string) bool {
	if d == nil || d.validated[name] == nil {
		return false
	}
	return d.validated[name].Load() && d.bad[name].Load() && d.writes[name].Load() != d.passWrites[name].Load()
}

// noteWrite counts a maintained write or drop of the family and, if the
// family is bad, asks for a pass.
func (d *DerivedKeys) noteWrite(name string) {
	d.writes[name].Add(1)
	if d.bad[name].Load() {
		d.signal()
	}
}

func (d *DerivedKeys) signal() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Mismatches counts the read tripwire's catches for a family.
func (d *DerivedKeys) Mismatches(name string) uint64 {
	if c := d.mismatches[name]; c != nil {
		return c.Load()
	}
	return 0
}

// Wake returns a channel that receives when a family was withdrawn and wants
// another validation pass.
func (d *DerivedKeys) Wake() <-chan struct{} { return d.wake }

// Invalidate withdraws one family: its reads return to the JSON path until
// the next pass validates it.
func (d *DerivedKeys) Invalidate(name, reason string) {
	v := d.validated[name]
	if v == nil {
		return
	}
	d.pubMu.Lock()
	d.invalidations[name].Add(1)
	if p := d.poisoned[name]; p != nil {
		p.Store(true)
	}
	if cv := d.cursorVerified[name]; cv != nil {
		cv.Store(false)
	}
	was := v.Swap(false)
	d.pubMu.Unlock()
	if was {
		log.Printf("objectgraph sql: derived keys %s withdrawn: %s", name, reason)
	}
	d.signal()
}

// InvalidateAll withdraws every family.
func (d *DerivedKeys) InvalidateAll(reason string) {
	if d == nil {
		return
	}
	for _, fam := range derivedFamilies {
		d.Invalidate(fam.Name, reason)
	}
}

// deriveSQL derives one object's row for a family from the stored og_objects
// row, with the same expression the JSON read evaluates,
// it. ok selects the success form; the failure form stores no key and
// derive_ok = false, for a row whose expression errors (a body that is not
// JSON). A family over the body reads og_objects joined with og_bodies by
// obj_id, so fam.expr's "body" is og_bodies.body and its text (part of the
// mark identity) is the pre-split text; the other families read the header
// only. The success form of a body family that fails to derive is the
// failure form, so the join is in both.
func deriveSQL(fam *derivedFamily, where string, ok bool) string {
	value, flag := `substr(`+fam.expr+`, 1, 255)`, `1`
	if fam.sparse && ok {
		value = "'1'"
		if fam.sparseValue {
			value = fam.expr
		}
		where += " AND (" + fam.membershipSQL() + ")"
	}
	if !ok {
		value, flag = `NULL`, `0`
	}
	from := `og_objects`
	if fam.Name == KeySourceRefPin || fam.Name == KeyTextureRevisionDependency || (fam.sparse && fam.needsBody) {
		// Keep missing bodies visible to the predicate, as in validation and restore.
		from = `og_objects LEFT JOIN og_bodies USING (obj_id)`
	} else if fam.needsBody {
		from = `og_objects JOIN og_bodies USING (obj_id)`
	}
	return `INSERT INTO ` + DerivedKeysTable + ` (canonical_id, key_name, key_value, owner_id, updated_at, content_hash, derive_ok)
		SELECT canonical_id, ?, ` + value + `, owner_id, updated_at, ` + fam.validationHashSQL() + `, ` + flag + `
		FROM ` + from + ` WHERE object_kind = ? AND ` + where + `
		ON CONFLICT (canonical_id, key_name) DO UPDATE SET
			key_value = excluded.key_value,
			owner_id = excluded.owner_id,
			updated_at = excluded.updated_at,
			content_hash = excluded.content_hash,
			derive_ok = excluded.derive_ok`
}

// Maintain brings the derived keys of one object up to date with its
// og_objects row. Call it after the upsert, inside the same transaction, so
// the two commit or roll back together. It does nothing for a kind with no
// family, and it never fails the write: an expression error stores a
// derive_ok = false row and takes the family to the JSON path (the old read
// fails on such a row too); any other error withdraws the family. Both
// outcomes only cost speed.
func (d *DerivedKeys) Maintain(ctx context.Context, x DerivedKeyExecer, canonicalID string, kind ObjectKind) {
	if d == nil || !d.tableReady.Load() {
		return
	}
	for i := range derivedFamilies {
		fam := &derivedFamilies[i]
		if fam.Kind == kind {
			d.deriveOne(ctx, x, fam, canonicalID)
		}
	}
}

// deriveOne derives one row, tolerating an expression error.
func (d *DerivedKeys) deriveOne(ctx context.Context, x DerivedKeyExecer, fam *derivedFamily, canonicalID string) {
	result, err := x.ExecContext(ctx, deriveSQL(fam, `canonical_id = ?`, true), fam.Name, string(fam.Kind), canonicalID)
	if err == nil && fam.sparse {
		// An update may leave the predicate, including by tombstoning.
		var n int64
		n, err = result.RowsAffected()
		if err == nil && n == 0 {
			_, err = x.ExecContext(ctx, `DELETE FROM `+DerivedKeysTable+` WHERE canonical_id=? AND key_name=?`, canonicalID, fam.Name)
		}
	}
	if err == nil {
		d.noteWrite(fam.Name)
		return
	}
	if _, err := x.ExecContext(ctx, deriveSQL(fam, `canonical_id = ?`, false), fam.Name, string(fam.Kind), canonicalID); err != nil {
		d.Invalidate(fam.Name, fmt.Sprintf("maintain %s: %v", canonicalID, err))
		// The mark goes with the write: a head-neutral writer (no StampMarks
		// after it) must not leave the family vouched for.
		d.dropMark(ctx, x, fam.Name)
		return
	}
	d.dropMark(ctx, x, fam.Name)
	d.pubMu.Lock()
	d.badWrites[fam.Name].Add(1)
	if p := d.poisoned[fam.Name]; p != nil {
		p.Store(true)
	}
	marked := d.bad[fam.Name].CompareAndSwap(false, true)
	d.pubMu.Unlock()
	if marked {
		log.Printf("objectgraph sql: derived keys %s: %s has a body or metadata the expression cannot read; the family keeps the JSON path", fam.Name, canonicalID)
	}
}

// Drop removes the derived keys of one object. Call it with a delete or a
// rename of the og_objects row, in its transaction. A failure leaves an
// orphan row, which the reads ignore (they fetch the object by key) and the
// next pass removes.
func (d *DerivedKeys) Drop(ctx context.Context, x DerivedKeyExecer, canonicalID string) {
	if d == nil || !d.tableReady.Load() {
		return
	}
	if _, err := x.ExecContext(ctx, `DELETE FROM `+DerivedKeysTable+` WHERE canonical_id = ?`, canonicalID); err != nil {
		d.InvalidateAll(fmt.Sprintf("drop %s: %v", canonicalID, err))
		for _, fam := range derivedFamilies {
			d.dropMark(ctx, x, fam.Name)
		}
		return
	}
	// The dropped row may have been a family's malformed one.
	for _, fam := range derivedFamilies {
		d.noteWrite(fam.Name)
	}
}

const derivedKeyDropBatch = 400

// DropBatch removes the derived keys of many objects in bounded chunks inside
// the caller's transaction. Failure handling matches Drop: invalidate every
// family and drop every mark.
func (d *DerivedKeys) DropBatch(ctx context.Context, x DerivedKeyExecer, canonicalIDs []string) {
	if d == nil || !d.tableReady.Load() || len(canonicalIDs) == 0 {
		return
	}
	for start := 0; start < len(canonicalIDs); start += derivedKeyDropBatch {
		chunk := canonicalIDs[start:min(start+derivedKeyDropBatch, len(canonicalIDs))]
		marks := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		if _, err := x.ExecContext(ctx, `DELETE FROM `+DerivedKeysTable+` WHERE canonical_id IN (`+marks+`)`, args...); err != nil {
			d.InvalidateAll(fmt.Sprintf("drop batch (%d ids): %v", len(chunk), err))
			for _, fam := range derivedFamilies {
				d.dropMark(ctx, x, fam.Name)
			}
			return
		}
	}
	// One of the dropped rows may have been a family's malformed one.
	for _, fam := range derivedFamilies {
		d.noteWrite(fam.Name)
	}
}

// ensureDerivedKeysTable creates the side table, empty, if it is absent. It
// is cheap on any store: nothing scales with og_objects. A failure leaves the
// table unready, which keeps every read on the JSON path and every writer's
// maintenance off; it does not stop the boot.
func (s *SQLStore) ensureDerivedKeysTable(ctx context.Context) {
	done := BootPhase("store: open", "objectgraph-schema/derived-keys-table")
	_, err := s.db.ExecContext(ctx, derivedKeysDDL)
	done(err)
	if err != nil {
		s.derived.tableReady.Store(false)
		log.Printf("objectgraph sql: %s unavailable, reads keep the JSON path: %v", DerivedKeysTable, err)
		return
	}
	s.derived.tableReady.Store(true)
	// The write handle: a read store's tripwire deletes a mark through it.
	s.derived.markDB.Store(s.db)
}

// --- reads ----------------------------------------------------------------

// derivedMetadataRead reports the family a metadata page read can use, or
// nil when it must keep the JSON path: another kind or field, a family not
// validated, or a value of 255 characters or more (below that length
// substr(x, 1, 255) = v exactly when x = v).
func (s *SQLStore) derivedMetadataRead(kind, jsonPath, value string) *derivedFamily {
	fam := derivedFamilyForMetadataRead(kind, jsonPath)
	if fam == nil || !s.derived.readable(fam.Name) || utf8.RuneCountInString(value) >= derivedKeyValueMaxChars {
		return nil
	}
	return fam
}

// derivedAddresseeRead reports the family a body lookup can use: the
// addressee of a commitment record, one plain equality, a value that fits.
func (s *SQLStore) derivedAddresseeRead(kind string, matches []JSONFieldMatch) *derivedFamily {
	if kind != string(commitmentRecordKind) || len(matches) != 1 {
		return nil
	}
	m := matches[0]
	if m.JSONPath != "$.addressee" || m.MissingMatchesEmpty || len(m.MissingOrNotIn) > 0 || utf8.RuneCountInString(m.Value) >= derivedKeyValueMaxChars {
		return nil
	}
	fam := derivedFamilyByName(KeyCommitmentAddressee)
	if !s.derived.readable(fam.Name) {
		return nil
	}
	return fam
}

// derivedPageIDsSQL is the keyset page of one key's ids, in canonical_id
// order, through (key_name, key_value, canonical_id). The plan-shape test
// EXPLAINs exactly this text.
func derivedPageIDsSQL(key, value, after string, limit int) (string, []any) {
	return `SELECT canonical_id, owner_id, updated_at, content_hash FROM ` + DerivedKeysTable + `
		WHERE key_name = ? AND key_value = ? AND canonical_id > ?
		ORDER BY key_name ASC, key_value ASC, canonical_id ASC LIMIT ?`,
		[]any{key, value, after, NormalizedLimit(limit)}
}

// derivedIDsByKeySQL is one owner's newest ids for a key, a reverse walk of
// (key_name, key_value, owner_id, updated_at, canonical_id) that stops after
// limit rows, as commitmentClaimSQL does. Equal updated_at come by
// canonical_id descending.
func derivedIDsByKeySQL(key, value, owner, _ string, limit int) (string, []any) {
	return `SELECT canonical_id, owner_id, updated_at, content_hash FROM ` + DerivedKeysTable + `
		WHERE key_name = ? AND key_value = ? AND owner_id = ?
		ORDER BY key_name DESC, key_value DESC, owner_id DESC, updated_at DESC, canonical_id DESC LIMIT ?`,
		[]any{key, value, owner, NormalizedLimit(limit)}
}

type derivedIDRow struct {
	id, owner, hash string
	updatedAt       time.Time
}

// readDerived runs an ids query and fetches the objects by primary key in
// one read-only transaction, so both see one commit. Every fetched row is
// checked against the row the table promised (kind, owner, content_hash, and
// updated_at for an ordered family); a difference, or a promised row that is gone, is a stale
// table: the family is withdrawn and ok is false, and the caller answers
// from the JSON path. The family's readability is checked again once the
// transaction's snapshot is taken: a writer withdraws before it commits,
// so any row in the snapshot that withdrew the family is seen here, and the
// caller's earlier check is only a shortcut.
func (s *SQLStore) readDerived(ctx context.Context, fam *derivedFamily, query string, args []any) (objs []Object, ok bool, err error) {
	s.derived.sideReads.Add(1)
	if hook := s.derived.beforeRead; hook != nil {
		hook(fam.Name)
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable, ReadOnly: true})
	if err != nil {
		return nil, false, fmt.Errorf("objectgraph sql: begin key index tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	return s.readDerivedTx(ctx, tx, fam, query, args)
}

// readDerivedTx also lets a compound read check several families against
// one WAL snapshot. A tripwire can end tx, so stop at the first !ok.
func (s *SQLStore) readDerivedTx(ctx context.Context, tx *sql.Tx, fam *derivedFamily, query string, args []any) ([]Object, bool, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, fmt.Errorf("objectgraph sql: read key index: %w", err)
	}
	var promised []derivedIDRow
	for rows.Next() {
		var r derivedIDRow
		if err := rows.Scan(&r.id, &r.owner, &r.updatedAt, &r.hash); err != nil {
			rows.Close()
			return nil, false, fmt.Errorf("objectgraph sql: scan key index: %w", err)
		}
		promised = append(promised, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, false, fmt.Errorf("objectgraph sql: iterate key index: %w", err)
	}
	rows.Close()
	if !s.derived.readable(fam.Name) {
		return nil, false, nil
	}
	if len(promised) == 0 {
		return nil, true, nil
	}
	ids := make([]string, len(promised))
	for i, r := range promised {
		ids[i] = r.id
	}
	fetched, err := snapshotFetchByID(ctx, tx, ids)
	if err != nil {
		return nil, false, err
	}
	byID := make(map[string]Object, len(fetched))
	for _, o := range fetched {
		byID[o.CanonicalID] = o
	}
	out := make([]Object, 0, len(promised))
	for _, r := range promised {
		o, present := byID[r.id]
		// updated_at is compared only where it orders the answer (the
		// validator compares the same columns, so a row it accepts never
		// trips here).
		if !present || o.ObjectKind != fam.Kind || o.OwnerID != r.owner || o.ContentHash != r.hash || (fam.sparse && o.Tombstone) || (fam.ordered && !o.UpdatedAt.Equal(r.updatedAt.UTC())) {
			s.derived.mismatches[fam.Name].Add(1)
			s.derived.Invalidate(fam.Name, fmt.Sprintf("read found %s different from its key row", r.id))
			// Durable too: a crash before the next finalize or pass must not
			// re-trust a family known stale. The read transaction is ended
			// first, so a read on the write store does not hold the one
			// connection the delete needs.
			_ = tx.Rollback()
			s.derived.dropMarkDurably(ctx, fam.Name)
			return nil, false, nil
		}
		out = append(out, o)
	}
	return out, true, nil
}

// listByDerivedKeyPage is ListObjectsByMetadataPage on the side table.
func (s *SQLStore) listByDerivedKeyPage(ctx context.Context, fam *derivedFamily, value, after string, limit int) ([]Object, bool, error) {
	query, args := derivedPageIDsSQL(fam.Name, value, after, limit)
	return s.readDerived(ctx, fam, query, args)
}

// listByDerivedKeyNewest is ListObjectsByOwnerAndBody's addressee read on the
// side table: the owner's newest limit rows of the key.
func (s *SQLStore) listByDerivedKeyNewest(ctx context.Context, fam *derivedFamily, value, owner string, limit int) ([]Object, bool, error) {
	query, args := derivedIDsByKeySQL(fam.Name, value, owner, "", limit)
	return s.readDerived(ctx, fam, query, args)
}

// --- validation -------------------------------------------------------------

// DerivedKeyValidation tunes ValidateDerivedKeys.
type DerivedKeyValidation struct {
	// TextureOnly keeps synchronous retirement replay from starting a
	// background-sized validation of unrelated kinds during recovery.
	TextureOnly bool
	// PageSize is the number of og_objects rows compared per transaction;
	// the write connection is held for one page at a time. Zero means 200.
	PageSize int
	// DutyCycle is the share of time the pass may hold the write connection, in
	// (0, 1]: after a page that held it h, the pass sleeps h*(1-d)/d. Zero
	// means no pause (tests).
	DutyCycle float64
	// Logf receives progress lines. Nil means log.Printf.
	Logf func(format string, args ...any)
	// ReadDB, when set, is a read pool on the same database. Pages are
	// compared there, in one read snapshot each, and the write connection is
	// taken only to repair the ids that differ: a busy writer then delays a
	// repair, not the whole pass. Nil compares on the write connection.
	ReadDB *sql.DB
	// OnlyNeeded skips a family that is validated and has no repair pending
	// (a family trusted from its mark at open, or one an earlier pass
	// validated): the background loop's pass for one withdrawn family does
	// not re-read the others.
	OnlyNeeded bool
	// WriteBatchSize, when > 0 and ReadDB is set, bounds how many differing
	// rows one repair write transaction on the write connection updates at
	// once. Defaults to PageSize when <= 0.
	WriteBatchSize int
	// WriteDutyCycle, when in (0, 1) and ReadDB is set, paces repair write
	// transactions separately from read-pool comparison pages so an online
	// first-time backfill of a new family leaves the single SQLite writer
	// mostly free for live traffic and WAL checkpoints.
	WriteDutyCycle float64
}

// derivedKeyRange bounds the canonical ids of a kind: every id built by
// BuildCanonicalID is "obj:<kind>:<owner>:<suffix>", so the kind's rows are
// the primary-key range (lo, hi). A row of the kind whose id is outside it
// (none is built by the code; a test or an old import may) is handled
// separately, so the pass stays exact.
func derivedKeyRange(kind ObjectKind) (lo, hi string) {
	return "obj:" + string(kind) + ":", "obj:" + string(kind) + ";"
}

// ogHeadPageSQL is the validator's page of og_objects headers inside the
// id range (after, before), in canonical_id order. A range walk of the unique
// index stops after limit rows. Only sparse body predicates join bodies.
// The kind is not in the predicate on
// purpose: with it the planner takes a secondary index on object_kind and
// sorts the whole kind for every page (the plan-shape test EXPLAINs this
// text). The caller drops a row of another kind.
//
// An ordered family adds updated_at; only a family whose reads are ordered by
// updated_at needs it (derivedFamily.ordered).
func ogHeadPageSQL(after, before string, limit int, fam *derivedFamily) (string, []any) {
	return `SELECT ` + headColumns(fam) + validationFromSQL(fam) + `
		WHERE canonical_id > ? AND canonical_id < ?
		ORDER BY canonical_id ASC LIMIT ?`, []any{after, before, limit}
}

// Only sparse body predicates need bodies to decide membership. Dense
// families still compare header hashes without loading the body.
func validationFromSQL(fam *derivedFamily) string {
	if fam.sparse && fam.needsBody {
		return ` FROM og_objects LEFT JOIN og_bodies USING (obj_id)`
	}
	return ` FROM og_objects`
}

// headColumns are the og_objects columns a validation reads for a family.
func headColumns(fam *derivedFamily) string {
	kind := "object_kind"
	if fam.sparse {
		// Preserve every raw id for pagination, but compare only members.
		kind = "CASE WHEN (" + fam.membershipSQL() + ") THEN object_kind ELSE '' END"
	}
	columns := `canonical_id, owner_id, ` + fam.validationHashSQL() + ", " + kind
	if fam.ordered {
		columns += `, updated_at`
	}
	return columns
}

// TextureDependencyHashSQL binds the header fields that can change without
// changing the body hash. Use the same tuple for maintenance, both validation
// reads and the transaction's origin check. Other families keep the raw hash.
const TextureDependencyHashSQL = `json_array(og_objects.content_hash,og_objects.computer_id,og_objects.tombstone)`

func (fam *derivedFamily) validationHashSQL() string {
	if fam.Name == KeySourceRefPin || fam.Name == KeyTextureRevisionDependency {
		return TextureDependencyHashSQL
	}
	return "content_hash"
}

type derivedSideRow struct {
	id, owner, hash string
	updatedAt       time.Time
	ok              bool
	kind            string
}

// ValidateDerivedKeys compares every family's rows with og_objects page by
// page, re-derives what differs (a missing row, a changed content_hash,
// owner or updated_at), drops orphans, and then marks the family validated.
// It holds the write connection for one page at a time and logs its progress. It is
// safe to call again, and safe against concurrent writers: a page is one
// transaction on the store's one connection, so no writer's transaction is
// split by it, and a writer that maintains the table behind the cursor or
// ahead of it leaves a row the pass finds right or repairs.
func (s *SQLStore) ValidateDerivedKeys(ctx context.Context, opt DerivedKeyValidation) error {
	if s == nil || s.db == nil || s.derived == nil {
		return fmt.Errorf("objectgraph sql: nil store")
	}
	d := s.derived
	if !d.tableReady.Load() {
		return fmt.Errorf("objectgraph sql: %s is not available", DerivedKeysTable)
	}
	d.passMu.Lock()
	defer d.passMu.Unlock()
	full := true
	for i := range derivedFamilies {
		fam := &derivedFamilies[i]
		if opt.TextureOnly && fam.Kind != "choir.source_ref" && fam.Kind != "choir.texture_revision" {
			full = false
			continue
		}
		if opt.OnlyNeeded && d.Validated(fam.Name) && !d.RepairPending(fam.Name) {
			full = false
			continue
		}
		if err := s.validateFamily(ctx, fam, opt); err != nil {
			return err
		}
		if !d.Validated(fam.Name) {
			full = false // withdrawn during its pass
		}
	}
	if full {
		// Every family compared and published in this call: the full-pass
		// clock restarts (derived_key_marks.go).
		if err := s.recordFullPass(ctx); err != nil {
			log.Printf("objectgraph sql: derived keys: record the full pass: %v", err)
		}
	}
	return nil
}

// passState carries one family's pass.
type passState struct {
	d                          *DerivedKeys
	fam                        *derivedFamily
	opt                        DerivedKeyValidation
	pageSize                   int
	logf                       func(format string, args ...any)
	total                      int64
	priorChecked               int64
	checked, rederived, orphan int64
	pagesSinceCheckpoint       int
	lastCheckpoint             time.Time
	startInvalidations         uint64
	startBadWrites             uint64
	sawBad                     bool
	started, lastLog           time.Time
}

// page runs one unit of work, then paces and reports.
func (p *passState) page(ctx context.Context, work func() (n, fixed, dropped int, bad bool, err error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	start := time.Now()
	n, fixed, dropped, bad, err := work()
	if err != nil {
		return fmt.Errorf("objectgraph sql: validate %s: %w", p.fam.Name, err)
	}
	hold := time.Since(start)
	p.d.passPages.Add(1)
	for old := p.d.maxPageHoldNanos.Load(); int64(hold) > old && !p.d.maxPageHoldNanos.CompareAndSwap(old, int64(hold)); old = p.d.maxPageHoldNanos.Load() {
	}
	p.checked += int64(n)
	p.rederived += int64(fixed)
	p.orphan += int64(dropped)
	p.sawBad = p.sawBad || bad
	if now := time.Now(); now.Sub(p.lastLog) >= derivedKeyProgressEvery {
		p.lastLog = now
		done := p.priorChecked + p.checked
		rate := float64(p.checked) / now.Sub(p.started).Seconds()
		p.logf("derived keys %s: %d of %d rows checked (%d left), %d re-derived, %d orphans dropped, %.0f rows/s", p.fam.Name, done, p.total, max(p.total-done, 0), p.rederived, p.orphan, rate)
	}
	if p.opt.DutyCycle > 0 && p.opt.DutyCycle < 1 {
		pause := time.Duration(float64(hold) * (1 - p.opt.DutyCycle) / p.opt.DutyCycle)
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// checkpointDue reports whether a pass should persist its progress cursor now.
func (p *passState) checkpointDue() bool {
	if derivedKeyCheckpointPages > 0 && p.pagesSinceCheckpoint >= derivedKeyCheckpointPages {
		return true
	}
	return derivedKeyCheckpointEvery > 0 && time.Since(p.lastCheckpoint) >= derivedKeyCheckpointEvery
}

func (s *SQLStore) validateFamily(ctx context.Context, fam *derivedFamily, opt DerivedKeyValidation) error {
	d := s.derived
	p := &passState{d: d, fam: fam, opt: opt, pageSize: opt.PageSize, logf: opt.Logf}
	if p.logf == nil {
		p.logf = func(format string, args ...any) { log.Printf("objectgraph sql: "+format, args...) }
	}
	if p.pageSize <= 0 {
		p.pageSize = derivedKeyDefaultPageLen
	}
	d.pubMu.Lock()
	p.startInvalidations = d.invalidations[fam.Name].Load()
	p.startBadWrites = d.badWrites[fam.Name].Load()
	startWrites := d.writes[fam.Name].Load()
	withdrawnAtStart := d.poisoned[fam.Name].Load()
	d.pubMu.Unlock()
	readDB := s.db
	if opt.ReadDB != nil {
		readDB = opt.ReadDB
	}
	cur, cursorValid, cursorFound, err := s.loadValidCursor(ctx, readDB, fam, withdrawnAtStart)
	if err != nil {
		return fmt.Errorf("objectgraph sql: validate %s: load progress cursor: %w", fam.Name, err)
	}
	if cursorFound && !cursorValid {
		if err := s.deleteCursor(ctx, fam); err != nil {
			return fmt.Errorf("objectgraph sql: validate %s: delete stale progress cursor: %w", fam.Name, err)
		}
		p.logf("derived keys %s: progress cursor discarded; validating from the start", fam.Name)
	}
	// The pass owns the family's cursor state now; an earlier withdrawal was
	// dealt with above, and any new one sets the flag again.
	d.pubMu.Lock()
	if d.invalidations[fam.Name].Load() == p.startInvalidations {
		d.poisoned[fam.Name].Store(false)
	}
	d.pubMu.Unlock()
	// The family is not vouched for while it is checked: a crash in the pass
	// leaves no mark, and the next open validates again.
	if err := s.deleteFamilyMark(ctx, readDB, fam); err != nil {
		return fmt.Errorf("objectgraph sql: validate %s: delete mark: %w", fam.Name, err)
	}
	err = readDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_objects WHERE object_kind = ?`, string(fam.Kind)).Scan(&p.total)
	if err != nil {
		return fmt.Errorf("objectgraph sql: count %s rows: %w", fam.Kind, err)
	}

	// The kind's primary-key range, a page at a time.
	lo, hi := derivedKeyRange(fam.Kind)
	cursor := lo
	if cursorValid {
		cursor = cur.Last
		p.priorChecked = cur.Checked
		p.logf("derived keys %s: validation pass resumes at %s over %d rows (%d already checked, page %d)", fam.Name, cursor, p.total, p.priorChecked, p.pageSize)
	} else {
		p.logf("derived keys %s: validation pass starts over %d rows (page %d)", fam.Name, p.total, p.pageSize)
	}
	p.started, p.lastLog = time.Now(), time.Now()
	p.lastCheckpoint = p.started
	for done := false; !done; {
		var last string
		if err := p.page(ctx, func() (n, fixed, dropped int, bad bool, err error) {
			if opt.ReadDB != nil {
				n, last, done, fixed, dropped, bad, err = s.validatePageOnReadPool(ctx, opt.ReadDB, fam, cursor, hi, p.pageSize, opt.WriteBatchSize, opt.WriteDutyCycle)
			} else {
				n, last, done, fixed, dropped, bad, err = s.validatePage(ctx, fam, cursor, hi, p.pageSize)
			}
			return
		}); err != nil {
			return err
		}
		cursor = last
		p.pagesSinceCheckpoint++
		if !done && cursor != lo && d.headBound() && p.checkpointDue() {
			p.pagesSinceCheckpoint = 0
			p.lastCheckpoint = time.Now()
			if err := s.checkpointCursor(ctx, p, cursor); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				p.logf("derived keys %s: save progress cursor: %v", fam.Name, err)
			}
		}
	}

	// Rows and side rows whose ids are outside the range.
	var strays []string
	if err := p.page(ctx, func() (n, fixed, dropped int, bad bool, err error) {
		strays, err = derivedStrayIDs(ctx, readDB, fam, lo, hi)
		return 0, 0, 0, false, err
	}); err != nil {
		return err
	}
	if len(strays) > 0 {
		p.logf("derived keys %s: %d rows or key rows have ids outside %q; checking them by id", fam.Name, len(strays), lo)
	}
	for start := 0; start < len(strays); start += p.pageSize {
		chunk := strays[start:min(start+p.pageSize, len(strays))]
		if err := p.page(ctx, func() (n, fixed, dropped int, bad bool, err error) {
			if opt.ReadDB != nil {
				return s.validateIDsOnReadPool(ctx, opt.ReadDB, fam, chunk, opt.WriteBatchSize, opt.WriteDutyCycle)
			}
			return s.validateIDs(ctx, fam, chunk)
		}); err != nil {
			return err
		}
	}

	elapsed := time.Since(p.started).Round(time.Millisecond)
	if hook := d.beforePublish; hook != nil {
		hook(fam.Name)
	}
	// Check and publish under pubMu: a withdrawal or a bad write is either
	// counted here or comes after and undoes the publication.
	d.pubMu.Lock()
	withdrawn := d.invalidations[fam.Name].Load() != p.startInvalidations
	bad := p.sawBad || d.badWrites[fam.Name].Load() != p.startBadWrites
	if !withdrawn {
		d.bad[fam.Name].Store(bad)
		d.poisoned[fam.Name].Store(bad)
		d.passWrites[fam.Name].Store(startWrites)
		d.validated[fam.Name].Store(true)
	}
	d.pubMu.Unlock()
	if withdrawn {
		p.logf("derived keys %s: pass over %d rows ended in %s but the family was withdrawn during it; it will be run again", fam.Name, p.checked, elapsed)
		if err := s.deleteCursor(ctx, fam); err != nil {
			p.logf("derived keys %s: delete progress cursor after withdrawal: %v", fam.Name, err)
		}
		return nil
	}
	p.logf("derived keys %s: validated %d rows in %s (%d re-derived, %d orphans dropped, malformed rows %t)", fam.Name, p.checked, elapsed, p.rederived, p.orphan, bad)
	// Durable: the next open trusts the family while nothing has moved the
	// head since without stamping it. The mark and the cursor's deletion
	// commit in the same transaction.
	if err := s.stampFamilyMark(ctx, fam); err != nil {
		p.logf("derived keys %s: stamp mark: %v (the next open validates again)", fam.Name, err)
	}
	return nil
}

func scanHeads(rows *sql.Rows, ordered bool) ([]derivedSideRow, error) {
	defer rows.Close()
	var out []derivedSideRow
	for rows.Next() {
		var h derivedSideRow
		dest := []any{&h.id, &h.owner, &h.hash, &h.kind}
		if ordered {
			dest = append(dest, &h.updatedAt)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func scanSideRows(rows *sql.Rows) (map[string]derivedSideRow, []string, error) {
	defer rows.Close()
	out := map[string]derivedSideRow{}
	var order []string
	for rows.Next() {
		var r derivedSideRow
		if err := rows.Scan(&r.id, &r.owner, &r.updatedAt, &r.hash, &r.ok); err != nil {
			return nil, nil, err
		}
		out[r.id] = r
		order = append(order, r.id)
	}
	return out, order, rows.Err()
}

const sideRowColumns = `canonical_id, owner_id, updated_at, content_hash, derive_ok`

// derivedKeySidePageSQL is the key rows of one family over a validation page's
// id range (after, before). When the og_objects page is full, pageLast is the
// page's last canonical_id and is the range's upper bound (pageLast <= before
// always holds because every head row is < before); otherwise the query runs
// to before so key rows past the last head are found as orphans.
//
// Exactly ONE upper bound is emitted on purpose. With two (canonical_id <
// before AND canonical_id <= pageLast) SQLite's IdxGE loop-end check uses only
// the first upper bound and evaluates the second as a row-by-row filter, so
// every full page still walks to the end of the kind (O(N^2) over a pass).
//
// The unary plus on key_name keeps the equality exact but stops SQLite from
// choosing a secondary key_name index and sorting the whole family for every
// page: the planner walks the (canonical_id, key_name) primary key over the
// id range instead. The plan-shape test EXPLAINs exactly this text.
func derivedKeySidePageSQL(keyName, after, before, pageLast string) (string, []any) {
	if pageLast != "" && pageLast < before {
		return `SELECT ` + sideRowColumns + ` FROM ` + DerivedKeysTable + `
			WHERE +key_name = ? AND canonical_id > ? AND canonical_id <= ?
			ORDER BY canonical_id ASC`, []any{keyName, after, pageLast}
	}
	return `SELECT ` + sideRowColumns + ` FROM ` + DerivedKeysTable + `
		WHERE +key_name = ? AND canonical_id > ? AND canonical_id < ?
		ORDER BY canonical_id ASC`, []any{keyName, after, before}
}

// validatePage compares one page of the kind's primary-key range (cursor,
// before). last is the page's last canonical_id; done is true when it was the
// range's last page (it then also dropped every key row past the cursor
// inside the range)..
func (s *SQLStore) validatePage(ctx context.Context, fam *derivedFamily, cursor, before string, pageSize int) (n int, last string, done bool, fixed, dropped int, bad bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, cursor, false, 0, 0, false, err
	}
	defer func() { _ = tx.Rollback() }()

	raw, heads, side, sideOrder, err := readValidationPage(ctx, tx, fam, cursor, before, pageSize)
	if err != nil {
		return 0, cursor, false, 0, 0, false, err
	}
	fixed, dropped, bad, err = s.reconcile(ctx, tx, fam, heads, side, sideOrder)
	if err != nil {
		return 0, cursor, false, 0, 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return 0, cursor, false, 0, 0, false, err
	}
	last = cursor
	if len(raw) > 0 {
		last = raw[len(raw)-1].id
	}
	return len(heads), last, len(raw) < pageSize, fixed, dropped, bad, nil
}

// validatePageOnReadPool compares one page in a read snapshot on readDB and
// sends the ids that differ to validateIDs, which re-reads both sides on the
// write connection and repairs them. A writer that maintains the table never
// leaves a difference inside one snapshot, so a page with nothing to repair
// never takes the write connection. When writeBatch > 0, repair writes are
// chunked to at most writeBatch rows per write transaction, and when
// writeDutyCycle is in (0, 1), each repair chunk yields after committing so a
// first-time backfill cannot starve live writers or WAL checkpoints.
func (s *SQLStore) validatePageOnReadPool(ctx context.Context, readDB *sql.DB, fam *derivedFamily, cursor, before string, pageSize, writeBatch int, writeDutyCycle float64) (n int, last string, done bool, fixed, dropped int, bad bool, err error) {
	tx, err := readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, cursor, false, 0, 0, false, err
	}
	raw, heads, side, sideOrder, err := readValidationPage(ctx, tx, fam, cursor, before, pageSize)
	_ = tx.Rollback()
	if err != nil {
		return 0, cursor, false, 0, 0, false, err
	}
	redo, orphans, bad := diffSide(fam, heads, side, sideOrder)
	ids := append(redo, orphans...)
	sort.Strings(ids)
	chunkSize := pageSize
	if writeBatch > 0 && writeBatch < chunkSize {
		chunkSize = writeBatch
	}
	for start := 0; start < len(ids); start += chunkSize {
		if err := ctx.Err(); err != nil {
			return 0, cursor, false, 0, 0, false, err
		}
		writeStart := time.Now()
		_, f, d, b, err := s.validateIDs(ctx, fam, ids[start:min(start+chunkSize, len(ids))])
		if err != nil {
			return 0, cursor, false, 0, 0, false, err
		}
		fixed, dropped, bad = fixed+f, dropped+d, bad || b
		if writeDutyCycle > 0 && writeDutyCycle < 1 {
			pause := time.Duration(float64(time.Since(writeStart)) * (1 - writeDutyCycle) / writeDutyCycle)
			if pause > 0 {
				select {
				case <-time.After(pause):
				case <-ctx.Done():
					return 0, cursor, false, 0, 0, false, ctx.Err()
				}
			}
		}
	}
	last = cursor
	if len(raw) > 0 {
		last = raw[len(raw)-1].id
	}
	return len(heads), last, len(raw) < pageSize, fixed, dropped, bad, nil
}

// readValidationPage reads a page of og_objects headers in (cursor, before)
// and the family's key rows over the same ids, inside tx: raw is every header
// read, heads only the family's kind.
func readValidationPage(ctx context.Context, tx *sql.Tx, fam *derivedFamily, cursor, before string, pageSize int) (raw, heads []derivedSideRow, side map[string]derivedSideRow, sideOrder []string, err error) {
	headQuery, headArgs := ogHeadPageSQL(cursor, before, pageSize, fam)
	rows, err := tx.QueryContext(ctx, headQuery, headArgs...)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	raw, err = scanHeads(rows, fam.ordered)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	heads = make([]derivedSideRow, 0, len(raw))
	for _, h := range raw {
		if h.kind == string(fam.Kind) {
			heads = append(heads, h)
		}
	}
	// The key rows over the same id range; past the last head, to the end.
	pageLast := ""
	if len(raw) == pageSize {
		pageLast = raw[len(raw)-1].id
	}
	sideQuery, sideArgs := derivedKeySidePageSQL(fam.Name, cursor, before, pageLast)
	srows, err := tx.QueryContext(ctx, sideQuery, sideArgs...)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	side, sideOrder, err = scanSideRows(srows)
	return raw, heads, side, sideOrder, err
}

// reconcile makes the key rows of a set of ids match og_objects: heads are the
// og_objects rows, side the key rows (in sideOrder) over the same ids. The
// caller holds the transaction.
func (s *SQLStore) reconcile(ctx context.Context, tx *sql.Tx, fam *derivedFamily, heads []derivedSideRow, side map[string]derivedSideRow, sideOrder []string) (fixed, dropped int, bad bool, err error) {
	redo, orphans, bad := diffSide(fam, heads, side, sideOrder)
	for _, id := range orphans {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+DerivedKeysTable+` WHERE canonical_id = ? AND key_name = ?`, id, fam.Name); err != nil {
			return 0, 0, false, err
		}
		dropped++
	}
	if len(redo) > 0 {
		derivedBad, err := s.rederive(ctx, tx, fam, redo)
		if err != nil {
			return 0, 0, false, err
		}
		bad = bad || derivedBad
		fixed = len(redo)
	}
	return fixed, dropped, bad, nil
}

// diffSide compares heads (og_objects rows) with the key rows over the same
// ids: redo are heads with a missing or stale key row, orphans key rows with
// no head, and bad reports a key row marked malformed. updated_at is compared
// only for an ordered family (the heads of the others do not carry it).
func diffSide(fam *derivedFamily, heads []derivedSideRow, side map[string]derivedSideRow, sideOrder []string) (redo, orphans []string, bad bool) {
	present := make(map[string]bool, len(heads))
	for _, h := range heads {
		// ID repairs include nonmembers so old keys can be removed.
		if fam.sparse && h.kind == "" {
			continue
		}
		present[h.id] = true
		r, have := side[h.id]
		if have && !r.ok {
			bad = true
		}
		if !have || r.owner != h.owner || r.hash != h.hash || (fam.ordered && !r.updatedAt.Equal(h.updatedAt)) {
			redo = append(redo, h.id)
		}
	}
	for _, id := range sideOrder {
		if !present[id] {
			orphans = append(orphans, id)
		}
	}
	return redo, orphans, bad
}

// derivedStrayIDs lists the ids outside the kind's primary-key range: rows of
// the kind, and key rows of the family..
func derivedStrayIDs(ctx context.Context, db *sql.DB, fam *derivedFamily, lo, hi string) ([]string, error) {
	seen := map[string]bool{}
	for _, q := range []struct {
		query string
		args  []any
	}{
		{`SELECT canonical_id FROM og_objects WHERE object_kind = ? AND (canonical_id <= ? OR canonical_id >= ?)`, []any{string(fam.Kind), lo, hi}},
		{`SELECT canonical_id FROM ` + DerivedKeysTable + ` WHERE key_name = ? AND canonical_id <> '' AND canonical_id <> ? AND (canonical_id <= ? OR canonical_id >= ?)`, []any{fam.Name, derivedKeyCursorID, lo, hi}},
	} {
		rows, err := db.QueryContext(ctx, q.query, q.args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			seen[id] = true
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	ids := make([]string, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids, nil
}

// validateIDs reconciles a chunk of ids by key, in one transaction that
// re-reads both sides..
func (s *SQLStore) validateIDs(ctx context.Context, fam *derivedFamily, ids []string) (n, fixed, dropped int, bad bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, 0, false, err
	}
	defer func() { _ = tx.Rollback() }()
	heads, side, sideOrder, err := readValidationIDs(ctx, tx, fam, ids)
	if err != nil {
		return 0, 0, 0, false, err
	}
	fixed, dropped, bad, err = s.reconcile(ctx, tx, fam, heads, side, sideOrder)
	if err != nil {
		return 0, 0, 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, 0, false, err
	}
	return len(heads), fixed, dropped, bad, nil
}

// validateIDsOnReadPool compares a chunk of ids in a read snapshot on readDB
// and repairs only the ids that differ, through validateIDs.
func (s *SQLStore) validateIDsOnReadPool(ctx context.Context, readDB *sql.DB, fam *derivedFamily, ids []string, writeBatch int, writeDutyCycle float64) (n, fixed, dropped int, bad bool, err error) {
	tx, err := readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, 0, 0, false, err
	}
	heads, side, sideOrder, err := readValidationIDs(ctx, tx, fam, ids)
	_ = tx.Rollback()
	if err != nil {
		return 0, 0, 0, false, err
	}
	redo, orphans, bad := diffSide(fam, heads, side, sideOrder)
	if diff := append(redo, orphans...); len(diff) > 0 {
		sort.Strings(diff)
		chunkSize := len(diff)
		if writeBatch > 0 && writeBatch < chunkSize {
			chunkSize = writeBatch
		}
		for start := 0; start < len(diff); start += chunkSize {
			if err := ctx.Err(); err != nil {
				return 0, 0, 0, false, err
			}
			writeStart := time.Now()
			_, f, d, b, err := s.validateIDs(ctx, fam, diff[start:min(start+chunkSize, len(diff))])
			if err != nil {
				return 0, 0, 0, false, err
			}
			fixed, dropped, bad = fixed+f, dropped+d, bad || b
			if writeDutyCycle > 0 && writeDutyCycle < 1 {
				pause := time.Duration(float64(time.Since(writeStart)) * (1 - writeDutyCycle) / writeDutyCycle)
				if pause > 0 {
					select {
					case <-time.After(pause):
					case <-ctx.Done():
						return 0, 0, 0, false, ctx.Err()
					}
				}
			}
		}
	}
	return len(heads), fixed, dropped, bad, nil
}

// readValidationIDs reads the og_objects headers of the family's kind and the
// family's key rows for ids, inside tx.
func readValidationIDs(ctx context.Context, tx *sql.Tx, fam *derivedFamily, ids []string) (heads []derivedSideRow, side map[string]derivedSideRow, sideOrder []string, err error) {
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids)+2)
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+headColumns(fam)+validationFromSQL(fam)+`
		WHERE object_kind = '`+string(fam.Kind)+`' AND canonical_id IN (`+marks+`) ORDER BY canonical_id ASC`, args...)
	if err != nil {
		return nil, nil, nil, err
	}
	heads, err = scanHeads(rows, fam.ordered)
	if err != nil {
		return nil, nil, nil, err
	}
	srows, err := tx.QueryContext(ctx, `SELECT `+sideRowColumns+` FROM `+DerivedKeysTable+`
		WHERE key_name = ? AND canonical_id IN (`+marks+`) ORDER BY canonical_id ASC`, append([]any{fam.Name}, args...)...)
	if err != nil {
		return nil, nil, nil, err
	}
	side, sideOrder, err = scanSideRows(srows)
	return heads, side, sideOrder, err
}

// rederive derives the given rows in one statement per batch, falling back to
// one statement per row when the batch holds a row whose expression errors.
// It reports whether any row could not be derived.
func (s *SQLStore) rederive(ctx context.Context, tx *sql.Tx, fam *derivedFamily, ids []string) (bad bool, err error) {
	for start := 0; start < len(ids); start += snapshotFetchBatch {
		batch := ids[start:min(start+snapshotFetchBatch, len(ids))]
		marks := strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")
		args := make([]any, 0, len(batch)+2)
		args = append(args, fam.Name, string(fam.Kind))
		for _, id := range batch {
			args = append(args, id)
		}
		if _, err := tx.ExecContext(ctx, deriveSQL(fam, `canonical_id IN (`+marks+`)`, true), args...); err == nil {
			continue
		}
		for _, id := range batch {
			if _, err := tx.ExecContext(ctx, deriveSQL(fam, `canonical_id = ?`, true), fam.Name, string(fam.Kind), id); err == nil {
				continue
			}
			if _, err := tx.ExecContext(ctx, deriveSQL(fam, `canonical_id = ?`, false), fam.Name, string(fam.Kind), id); err != nil {
				return false, fmt.Errorf("derive %s: %w", id, err)
			}
			bad = true
		}
	}
	return bad, nil
}

// RegisterTextureRetirementKeys is called once at store package initialization,
// alongside the SQLite function that knows the frozen Texture record formats.
// A plain graph without the store has neither the function nor these readers.
// Version the SQL function name whenever its interpretation changes: the
// expression participates in the durable validation mark.
func RegisterTextureRetirementKeys() {
	if derivedFamilyByName(KeySourceRefPin) == nil {
		derivedFamilies = append(derivedFamilies, textureRetirementFamilies...)
	}
}

const textureDependencyExpr = "choir_texture_dependency_v2(object_kind, canonical_id, owner_id, computer_id, tombstone, metadata, body)"

var textureRetirementFamilies = []derivedFamily{
	{Name: KeySourceRefPin, Kind: "choir.source_ref", expr: textureDependencyExpr, needsBody: true},
	{Name: KeyTextureRevisionDependency, Kind: "choir.texture_revision", expr: textureDependencyExpr, needsBody: true},
}

const (
	KeySourceRefPin              = "source_ref.entity_pin.v1"
	KeyTextureRevisionDependency = "texture_revision.dependency.v1"
)

const openConversationHeadIDsSQL = `SELECT og_key_index.canonical_id, og_key_index.owner_id, og_key_index.updated_at, og_key_index.content_hash
 FROM og_key_index INDEXED BY idx_og_key_index_recent
 LEFT JOIN og_objects h ON h.canonical_id=og_key_index.canonical_id
 WHERE key_name=? AND key_value='1' AND og_key_index.owner_id=?
 AND (h.computer_id=? OR h.obj_id IS NULL)`

// ListOpenConversationHeads returns indexed=false when the caller must
// scan headers. Keep dangling keys in the result for readDerived's tripwire.
func (s *SQLStore) ListOpenConversationHeads(ctx context.Context, ownerID, computerID string) ([]Object, bool, error) {
	if s == nil || s.db == nil || !s.derived.readable(KeyOpenConversationHead) {
		return nil, false, nil
	}
	ctx = ensureReader(ctx)
	fam := derivedFamilyByName(KeyOpenConversationHead)
	if err := checkReadKind(ctx, fam.Kind); err != nil {
		return nil, false, err
	}
	return s.readDerived(ctx, fam, openConversationHeadIDsSQL, []any{fam.Name, ownerID, computerID})
}
