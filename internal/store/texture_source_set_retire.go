package store

// Tape-backed retirement of verified historical Texture source sets (K23-B2).
//
// K23-B1's readers give a revision carrying a version 2 source_set marker
// authority over any surviving choir.source_ref / choir.source_entity rows.
// This file adds the retirement op that proves per revision that the stored
// rows equal the revision's frozen version 1 projection, stamps the version 2
// marker, removes the verified source_ref rows and their source_ref.doc_id
// derived keys, and interleaves bounded incremental vacuum so the freed pages
// return to the file system without one long transaction. On a validated
// source_ref.doc_id store the planner walks that key index with a persisted
// (key_value, canonical_id) cursor and apply/planner read refs only for the
// targets' documents and entities only by primary key. The planner returns
// nothing until the family is validated, so a live pass never runs a kind scan
// inside the writer lock. Apply keeps an exact legacy fallback for tape replay
// on an unvalidated store: it matches the derived-key extractor and fails
// closed on any NULL doc_id key just like the indexed path.
//
// A ProjectionOpTextureSourceSetRetire op names up to
// TextureSourceSetRetireMaxRevisions computer-scoped choir.texture_revision
// canonical ids in strictly ascending order with the run id their version 2
// projection uses (empty when the historical rows carried no created_run_id).
// Only computer-scoped revisions are eligible. An owner-level revision (empty
// computer_id), a revision with a malformed or unknown marker, a revision
// whose projection fails or is not replay-safe, and a revision whose surviving
// rows disagree in any field with the projection is spared completely (a row's
// created_at may be earlier than its revision's when the op says so): no
// marker is stamped and no row is deleted. Apply re-runs the same checks from
// the transaction, so live apply and replay agree even for a hand-written op.
//
// Entity sharing (Case B): a choir.source_entity canonical id is scoped by
// owner, computer, source kind and target identity -- the document id is not
// part of the identity -- so a source_ref row of ANY document of the same
// owner/computer scope can pin an entity version another document wrote (a
// ref's record carries the entity canonical/version ids, and its writer only
// checks the entity exists, not which document wrote it). Proving an entity
// row is unreferenced would therefore need a scan of every surviving
// choir.source_ref row in the store, which is the O(N) global scan this slice
// exists to remove. K23-B2 leaves choir.source_entity rows untouched and
// retires only the verified choir.source_ref rows and their source_ref.doc_id
// derived keys; version 2 readers derive entities from the revision body and
// ignore leftover rows. The planner and apply verify that every source_entity
// row the projection pins exists field-for-field by primary-key point read,
// so a missing or mismatched entity still spares the revision, but no entity
// is deleted and no cross-document reference scan runs.
//
// Never touched: the tape, the CAS, choir_events, telemetry partitions,
// payload stores, owner-level revisions, choir.source_entity rows and
// revisions that fail parity.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

var (
	// textureSourceSetRetireRevisionsPerOp is how many verified revisions one
	// appended op names (at most computerevent.TextureSourceSetRetireMaxRevisions).
	textureSourceSetRetireRevisionsPerOp = 50
	// textureSourceSetRetireMaxOps sizes the per-pass revision window
	// (revisionsPerOp * maxOps). textureSourceSetRetireDocumentsPerPass sizes
	// the distinct raw document-id scan window (see retireTextureSourceSetsPass).
	textureSourceSetRetireMaxOps = 10
	// textureSourceSetRetireReclaimEveryOps is how many committed retire ops
	// between bounded interim incremental_vacuum calls.
	textureSourceSetRetireReclaimEveryOps = 1
	// textureSourceSetRetireInterimVacuumMaxPages bounds one interim reclaim,
	// about 256 MiB at 4 KiB pages (same bound as actor wake retirement).
	textureSourceSetRetireInterimVacuumMaxPages = 65536
	// textureSourceSetRetireSkippedMax bounds the in-process spare set so a
	// revision that cannot be retired is not re-verified every pass forever.
	textureSourceSetRetireSkippedMax = 4096
	// textureSourceSetRetireCandidateBatch bounds the scope document/revision
	// placeholders of one batched row query (below SQLite's bind limit).
	textureSourceSetRetireCandidateBatch = 400
	// textureSourceSetRetireDocumentsPerOp bounds how many distinct documents
	// one retire op names so its writer-lock hold stays small. Set to 1 after
	// Paper seq 18788873 (2026-12-25) timed out reading refs across 5 documents.
	textureSourceSetRetireDocumentsPerOp = 1
	// textureSourceSetRetireDocumentsPerPass bounds how many distinct documents
	// one planner pass scans across its candidate window (50 documents -> 1,000
	// across textureSourceSetRetireBarrenPasses = 20). Kept separate from
	// textureSourceSetRetireDocumentsPerOp = 1 so shrinking each op to one
	// document does not shrink the pass scan window or barren-pass threshold.
	// When <= 0, falls back to docsPerOp*maxOps.
	textureSourceSetRetireDocumentsPerPass = 50
	// textureSourceSetRetireMaxDocRefs bounds the surviving source_ref rows of
	// a single document that the live planner will schedule when only
	// source_ref.doc_id is available (source_ref.texture_revision_id unvalidated
	// or unsafe); larger documents are skipped with spare reason doc_too_large.
	// When source_ref.texture_revision_id is validated and clean, large
	// documents are instead retired in bounded revision batches governed by
	// textureSourceSetRetireMaxRevRefs and textureSourceSetRetireMaxRefsPerPass.
	// <= 0 disables the cap. Never gates apply/replay.
	textureSourceSetRetireMaxDocRefs = 50000
	// textureSourceSetRetireMaxRevRefs bounds the surviving source_ref rows of
	// a single revision that the live planner will admit into a retire op;
	// larger single revisions are spared individually as rev_too_large without
	// blocking sibling revisions of the same document. Matches
	// textureSourceSetRetireMaxRefsPerOp (2,500) so no live-emitted retire op
	// can stall Paper's single writer on one giant revision. <= 0 disables the
	// cap. Never gates apply/replay.
	textureSourceSetRetireMaxRevRefs = 2500
	// textureSourceSetRetireMaxRefsPerPass bounds the cumulative surviving
	// source_ref rows across documents/revisions admitted to one planner pass.
	// Always admits at least one non-oversized document/revision so progress
	// never stalls.
	textureSourceSetRetireMaxRefsPerPass = 50000
	// textureSourceSetRetireMaxRefsPerOp bounds the verified source_ref rows
	// packed into one emitted op. Always packs at least one revision.
	textureSourceSetRetireMaxRefsPerOp = 2500
	// textureSourceSetRetireRevUnsafeProbeLimit bounds how many NULL or
	// derive_ok=0 source_ref.texture_revision_id rows the probe inspects by
	// document before falling back store-wide to source_ref.doc_id. Keeping
	// this small keeps the common case (0 rows) O(1) while preventing a few
	// unrelated legacy rows from disabling large-doc retirement store-wide.
	textureSourceSetRetireRevUnsafeProbeLimit = 50
	// textureSourceSetRetireCandidatePage bounds the source_ref.doc_id key
	// rows one candidate scan page reads via idx_og_key_index_lookup.
	textureSourceSetRetireCandidatePage = 256
	// textureSourceSetRetireMaxCandidateScanRows bounds total source_ref.doc_id
	// candidate key rows scanned in one planner pass so an all-spared large
	// document cannot loop unboundedly before yielding to the next pass.
	textureSourceSetRetireMaxCandidateScanRows = 50000
	// textureSourceSetRetireCatchUpGap is the rest between back-to-back passes
	// of the backlog drain loop; each pass already rests between its ops.
	textureSourceSetRetireCatchUpGap = 5 * time.Second
	// textureSourceSetRetireWakeMaxPasses bounds the passes of one wake so a
	// bad state cannot spin forever. 10,000 passes of 500 revisions is well
	// past a 3.83M-row backlog; what is left continues on the next wake.
	textureSourceSetRetireWakeMaxPasses = 10000
	// textureSourceSetRetireBarrenPasses is how many passes in a row may retire
	// nothing before a wake stops. A pass sees at most 500 revisions of 50
	// documents, so this is up to 10,000 revisions but may be only 1,000
	// documents, or one large one: enough to name what refuses them, not proof
	// that nothing later qualifies. The next wake of the same process goes on
	// from there; a restart begins again at the front.
	textureSourceSetRetireBarrenPasses = 20
)

// textureRetireScanHook, set only by tests, observes how many rows each
// retirement read query returned (phase is candidates, refs or entities).
// Production leaves it nil.
var textureRetireScanHook func(phase string, rows int)

// textureRetireAfterPrepareHook, set only by tests, runs after each revision
// is prepared during planning or apply. Production leaves it nil.
var textureRetireAfterPrepareHook func(phase string)

// textureRetireAfterVerifyHook, set only by tests, runs after each revision's
// entities are loaded and verified during planning or apply. Production leaves
// it nil.
var textureRetireAfterVerifyHook func(phase string)

// textureSourceSetRetireState is the bounded in-process spare set (planner
// only; never state, never on the tape).
type textureSourceSetRetireState struct {
	mu     sync.Mutex
	spared map[string]struct{}
	order  []string
	// cursor is the planner's position in the source_ref.doc_id key index:
	// the next candidate scan resumes after (cursorDoc, cursorID), or after
	// all rows of cursorDoc when cursorSkipDoc is true, so spared revisions or
	// oversized documents are not re-scanned from the front every pass.
	cursorSet     bool
	cursorDoc     string
	cursorID      string
	cursorSkipDoc bool
}

func (st *textureSourceSetRetireState) snapshot() map[string]struct{} {
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.spared) == 0 {
		return nil
	}
	out := make(map[string]struct{}, len(st.spared))
	for k := range st.spared {
		out[k] = struct{}{}
	}
	return out
}

func (st *textureSourceSetRetireState) add(key string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.spared == nil {
		st.spared = map[string]struct{}{}
	}
	if _, ok := st.spared[key]; ok {
		return
	}
	if len(st.order) >= textureSourceSetRetireSkippedMax {
		drop := len(st.order) / 2
		for _, old := range st.order[:drop] {
			delete(st.spared, old)
		}
		st.order = append(st.order[:0], st.order[drop:]...)
	}
	st.spared[key] = struct{}{}
	st.order = append(st.order, key)
}

func (st *textureSourceSetRetireState) clear() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.spared = nil
	st.order = nil
	st.cursorSet = false
	st.cursorDoc = ""
	st.cursorID = ""
	st.cursorSkipDoc = false
}

func (st *textureSourceSetRetireState) cursor() (doc, id string, skipDoc, ok bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.cursorDoc, st.cursorID, st.cursorSkipDoc, st.cursorSet
}

func (st *textureSourceSetRetireState) setCursor(doc, id string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.cursorSet = true
	st.cursorDoc = doc
	st.cursorID = id
	st.cursorSkipDoc = false
}

func (st *textureSourceSetRetireState) setCursorSkipDoc(doc string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.cursorSet = true
	st.cursorDoc = doc
	st.cursorID = ""
	st.cursorSkipDoc = true
}

func (st *textureSourceSetRetireState) clearCursor() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.cursorSet = false
	st.cursorDoc = ""
	st.cursorID = ""
	st.cursorSkipDoc = false
}

// replayDerivedKeyPageSize is larger than the live derivedKeyPageSize: nothing
// else waits for the write connection of a store being rebuilt.
const replayDerivedKeyPageSize = 2000

// validateSourceRefKeysForReplay validates the derived keys of a store being
// rebuilt from its tape before the first source-set retirement op is applied to
// it. Nothing else validates such a store, and without the source_ref.doc_id
// keys each op scans every source_ref row twice; a drain writes thousands of
// ops. Both reads answer the same, so a pass that fails or finds the family
// malformed costs time only, and it is tried once per store.
func (s *Store) validateSourceRefKeysForReplay(ctx context.Context, batch *computerevent.ProjectionBatch) {
	if s == nil || batch == nil || (s.textureSourceSetRetireDerivedKeysValidated() && s.textureSourceSetRetireRevKeysValidated()) {
		return
	}
	retires := false
	for _, op := range batch.Ops {
		retires = retires || strings.TrimSpace(op.Kind) == computerevent.ProjectionOpTextureSourceSetRetire
	}
	if !retires || !s.replayKeysTried.CompareAndSwap(false, true) {
		return
	}
	start := time.Now()
	err := s.ValidateDerivedKeys(ctx, objectgraph.DerivedKeyValidation{TextureOnly: true, PageSize: replayDerivedKeyPageSize, OnlyNeeded: true})
	log.Printf("store: replay: derived keys checked before the first source set retirement in %s (doc_validated=%v rev_validated=%v err=%v)",
		time.Since(start).Round(time.Millisecond), s.textureSourceSetRetireDerivedKeysValidated(), s.textureSourceSetRetireRevKeysValidated(), err)
}

// textureRetireQuerier is the read surface shared by *sql.DB and *sql.Tx.
type textureRetireQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// textureRetireScope is one owner/computer scope.
type textureRetireScope struct {
	OwnerID    string
	ComputerID string
}

func (sc textureRetireScope) key() string { return sc.OwnerID + "\x00" + sc.ComputerID }

// textureRetireTarget is one revision the pass may verify.
type textureRetireTarget struct {
	Scope       textureRetireScope
	RevisionID  string
	DocID       string
	CanonicalID string
}

func (t textureRetireTarget) key() string {
	return t.Scope.OwnerID + "\x00" + t.Scope.ComputerID + "\x00" + t.RevisionID
}

const (
	textureRetireRefFlagCreatedAtZero uint8 = 1 << iota
	textureRetireRefFlagOuterOK
	textureRetireRefFlagRunIDOK
	textureRetireRefFlagEntityIDErr
	textureRetireRefFlagDecodeErr
)

// textureRetireRefRow is a zero-pointer (GC noscan) summary of one surviving
// source_ref row. Its ObjectID bytes live in textureRetireRows.idArena and
// run/entity strings are interned per load so holding hundreds of thousands of
// rows avoids retaining full JSON metadata slices and decoded struct pointers.
type textureRetireRefRow struct {
	idOff         uint64
	createdAtUnix int64
	runIDIdx      uint32
	entityIDIdx   uint32
	createdAtNsec int32
	idLen         uint16
	flags         uint8
	canHash       [32]byte
	fieldsDigest  [32]byte
}

func (r textureRetireRefRow) createdAt() time.Time {
	if r.flags&textureRetireRefFlagCreatedAtZero != 0 {
		return time.Time{}
	}
	return time.Unix(r.createdAtUnix, int64(r.createdAtNsec)).UTC()
}

type textureRetireEntityRow struct {
	ObjectID string
	Metadata json.RawMessage
	Record   TextureSourceEntityGraphRecord
	Err      error
}

type textureRetireRows struct {
	refs      map[string][]textureRetireRefRow
	badDocs   map[string]error // scopeKey+"\x00"+docID
	idArena   []byte
	runIDs    []string
	entityIDs []string
}

func (r *textureRetireRows) objectID(row textureRetireRefRow) string {
	return string(r.idArena[row.idOff : row.idOff+uint64(row.idLen)])
}

func (r *textureRetireRows) runID(row textureRetireRefRow) string {
	if int(row.runIDIdx) >= len(r.runIDs) {
		return ""
	}
	return r.runIDs[row.runIDIdx]
}

func (r *textureRetireRows) entityID(row textureRetireRefRow) string {
	if int(row.entityIDIdx) >= len(r.entityIDs) {
		return ""
	}
	return r.entityIDs[row.entityIDIdx]
}

func (r *textureRetireRows) appendID(id string) (uint64, uint16, error) {
	if len(id) > math.MaxUint16 {
		return 0, 0, fmt.Errorf("texture source set retire: source_ref id exceeds uint16 length (%d)", len(id))
	}
	off := uint64(len(r.idArena))
	r.idArena = append(r.idArena, id...)
	return off, uint16(len(id)), nil
}

func textureRetireWriteDigestBytes(h hash.Hash, b []byte) {
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(b)))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write(b)
}

func textureRetireWriteDigestString(h hash.Hash, s string, buf *[]byte) {
	*buf = append((*buf)[:0], s...)
	textureRetireWriteDigestBytes(h, *buf)
}

// textureRetireRefFieldsDigest hashes every TextureSourceRefGraphRecord field
// except CreatedAt (stored directly as Unix seconds + nanoseconds so
// earlier-row-time and year-range checks stay exact). Parity rests on this
// covering every field; TestTextureRetireRefSummaryCoversEveryField guards it.
func textureRetireRefFieldsDigest(h hash.Hash, buf *[]byte, rec TextureSourceRefGraphRecord) [32]byte {
	h.Reset()
	textureRetireWriteDigestString(h, rec.CanonicalID, buf)
	textureRetireWriteDigestString(h, rec.OwnerID, buf)
	textureRetireWriteDigestString(h, rec.ComputerID, buf)
	textureRetireWriteDigestString(h, rec.VersionID, buf)
	textureRetireWriteDigestString(h, rec.ContentHash, buf)
	textureRetireWriteDigestString(h, rec.DocID, buf)
	textureRetireWriteDigestString(h, rec.TextureRevisionID, buf)
	textureRetireWriteDigestString(h, rec.BodyNodeID, buf)
	textureRetireWriteDigestString(h, rec.BodyNodePathHash, buf)
	textureRetireWriteDigestString(h, rec.LegacySourceEntityID, buf)
	textureRetireWriteDigestString(h, rec.SourceEntityCanonicalID, buf)
	textureRetireWriteDigestString(h, rec.SourceEntityVersionID, buf)
	textureRetireWriteDigestString(h, rec.DisplayMode, buf)
	textureRetireWriteDigestString(h, rec.CitationState, buf)
	textureRetireWriteDigestBytes(h, rec.Metadata)
	var out [32]byte
	h.Sum(out[:0])
	return out
}

func textureRetireCanonicalHash(canonicalID string, buf *[]byte) [32]byte {
	*buf = append((*buf)[:0], canonicalID...)
	return sha256.Sum256(*buf)
}

func (r *textureRetireRows) internString(table *[]string, idxMap map[string]uint32, s string) (uint32, error) {
	if s == "" {
		return 0, nil
	}
	if idx, ok := idxMap[s]; ok {
		return idx, nil
	}
	if len(*table) == 0 {
		*table = append(*table, "") // index 0 is reserved for ""
	}
	if len(*table) >= math.MaxUint32 {
		return 0, fmt.Errorf("texture source set retire: intern table exceeded uint32 capacity")
	}
	idx := uint32(len(*table))
	*table = append(*table, s)
	idxMap[s] = idx
	return idx, nil
}

func (r *textureRetireRows) summarizeRef(
	id string,
	metadata json.RawMessage,
	rec TextureSourceRefGraphRecord,
	decodeErr error,
	h hash.Hash,
	buf *[]byte,
	runIdx map[string]uint32,
	entIdx map[string]uint32,
) (textureRetireRefRow, error) {
	idOff, idLen, err := r.appendID(id)
	if err != nil {
		return textureRetireRefRow{}, err
	}
	if decodeErr != nil {
		return textureRetireRefRow{
			idOff: idOff,
			idLen: idLen,
			flags: textureRetireRefFlagDecodeErr,
		}, nil
	}
	var flags uint8
	var sec int64
	var nsec int32
	if rec.CreatedAt.IsZero() {
		flags |= textureRetireRefFlagCreatedAtZero
	} else {
		sec = rec.CreatedAt.Unix()
		nsec = int32(rec.CreatedAt.Nanosecond())
	}
	if textureSourceSetRetireRefOuterOK(metadata, rec) {
		flags |= textureRetireRefFlagOuterOK
	}
	runID, runOK := textureSourceSetRetireRowRunID(rec.Metadata)
	var ri uint32
	if runOK {
		flags |= textureRetireRefFlagRunIDOK
		ri, err = r.internString(&r.runIDs, runIdx, runID)
		if err != nil {
			return textureRetireRefRow{}, err
		}
	}
	entID, entErr := lifecycleSourceGraphCanonicalID(TextureSourceEntityObjectKind, rec.OwnerID, rec.ComputerID, rec.SourceEntityCanonicalID+"\x00"+rec.SourceEntityVersionID)
	var ei uint32
	if entErr != nil {
		flags |= textureRetireRefFlagEntityIDErr
	} else {
		ei, err = r.internString(&r.entityIDs, entIdx, entID)
		if err != nil {
			return textureRetireRefRow{}, err
		}
	}
	return textureRetireRefRow{
		idOff:         idOff,
		idLen:         idLen,
		runIDIdx:      ri,
		entityIDIdx:   ei,
		createdAtUnix: sec,
		createdAtNsec: nsec,
		flags:         flags,
		canHash:       textureRetireCanonicalHash(rec.CanonicalID, buf),
		fieldsDigest:  textureRetireRefFieldsDigest(h, buf, rec),
	}, nil
}

const textureSourceSetRetireRefByIDSQL = `SELECT b.body
	FROM og_objects h
	JOIN og_bodies b ON b.obj_id = h.obj_id
	WHERE h.canonical_id = ? AND h.object_kind = 'choir.source_ref'`

// loadTextureSourceSetRetireRefByID reloads one source_ref body by primary key
// only when a compact summary reports a field mismatch, preserving exact
// ref_field_* spare diagnostics without retaining full records during scans.
func loadTextureSourceSetRetireRefByID(ctx context.Context, q textureRetireQuerier, canonicalID string) (TextureSourceRefGraphRecord, bool, error) {
	var body []byte
	err := q.QueryRowContext(ctx, textureSourceSetRetireRefByIDSQL, canonicalID).Scan(objectgraph.ScanBody(&body))
	if errors.Is(err, sql.ErrNoRows) {
		return TextureSourceRefGraphRecord{}, false, nil
	}
	if err != nil {
		return TextureSourceRefGraphRecord{}, false, fmt.Errorf("texture source set retire: reload ref %s: %w", canonicalID, err)
	}
	var rec TextureSourceRefGraphRecord
	if err := json.Unmarshal(body, &rec); err != nil {
		return TextureSourceRefGraphRecord{}, false, fmt.Errorf("texture source set retire: decode ref %s: %w", canonicalID, err)
	}
	return rec, true, nil
}

// textureRetireEntityRequest asks for the exact source_entity rows one target
// pins, by primary-key object id, so entity verification never scans a scope.
type textureRetireEntityRequest struct {
	targetKey string
	scope     textureRetireScope
	ids       []string
}

const textureRetireObjectCols = `h.canonical_id, h.object_kind, h.owner_id, h.computer_id, h.version_id, h.content_hash, h.tombstone, b.body, CAST(h.metadata AS TEXT), h.created_at, h.updated_at, h.superseded_by`

const textureSourceSetRetireHeaderTargetSQL = `SELECT h.canonical_id, h.object_kind, h.owner_id, h.computer_id, h.tombstone, CAST(h.metadata AS TEXT)
		FROM og_objects h
		WHERE h.canonical_id = ? AND h.object_kind = 'choir.texture_revision'`

// loadTextureSourceSetRetireHeaderTarget reads only a revision's object header
// (no og_bodies join) to resolve its target document and revision identity
// before loading source_ref rows. When the header is missing, tombstoned,
// non-computer-scoped, or lacks valid doc_id/revision_id metadata matching
// canonicalID, it returns hasHeaderTarget=false so the caller falls back to a
// single-revision body read that is immediately discarded.
func loadTextureSourceSetRetireHeaderTarget(ctx context.Context, q textureRetireQuerier, canonicalID string) (textureRetireTarget, bool, bool, error) {
	row := q.QueryRowContext(ctx, textureSourceSetRetireHeaderTargetSQL, canonicalID)
	var (
		canonical, kind, owner, computer string
		tombstone                        bool
		metadata                         string
	)
	err := row.Scan(&canonical, &kind, &owner, &computer, &tombstone, &metadata)
	if errors.Is(err, sql.ErrNoRows) {
		return textureRetireTarget{}, false, false, nil
	}
	if err != nil {
		return textureRetireTarget{}, false, false, fmt.Errorf("texture source set retire: read revision header %s: %w", canonicalID, err)
	}
	if objectgraph.ObjectKind(kind) != ogKindTexRev || tombstone {
		return textureRetireTarget{}, true, false, nil
	}
	ownerTrim, computerTrim := strings.TrimSpace(owner), strings.TrimSpace(computer)
	if ownerTrim == "" || computerTrim == "" || ownerTrim != owner || computerTrim != computer {
		return textureRetireTarget{}, true, false, nil
	}
	fields, ok := textureSourceSetRetireMetadataStrings(json.RawMessage(metadata))
	if !ok {
		return textureRetireTarget{}, true, false, nil
	}
	revID, hasRev := fields["revision_id"]
	docID, hasDoc := fields["doc_id"]
	if !hasRev || !hasDoc {
		return textureRetireTarget{}, true, false, nil
	}
	revTrim, docTrim := strings.TrimSpace(revID), strings.TrimSpace(docID)
	if revTrim == "" || docTrim == "" || revTrim != revID || docTrim != docID {
		return textureRetireTarget{}, true, false, nil
	}
	expectedID, err := lifecycleCanonicalID(ogKindTexRev, ownerTrim, computerTrim, revTrim)
	if err != nil || expectedID != canonical {
		return textureRetireTarget{}, true, false, nil
	}
	return textureRetireTarget{
		Scope:       textureRetireScope{OwnerID: ownerTrim, ComputerID: computerTrim},
		RevisionID:  revTrim,
		DocID:       docTrim,
		CanonicalID: canonical,
	}, true, true, nil
}

// resolveTextureSourceSetRetireTargets resolves provisional targets for
// canonicalIDs without retaining any revision bodies or decoded revisions.
// Revisions whose headers lack a usable doc_id/revision_id fall back to a
// one-at-a-time body read that is discarded before the next iteration.
func resolveTextureSourceSetRetireTargets(ctx context.Context, q textureRetireQuerier, canonicalIDs []string) ([]textureRetireTarget, map[string]textureRetireTarget, error) {
	var targets []textureRetireTarget
	provisional := make(map[string]textureRetireTarget, len(canonicalIDs))
	for _, cid := range canonicalIDs {
		target, found, hasHeader, err := loadTextureSourceSetRetireHeaderTarget(ctx, q, cid)
		if err != nil {
			return nil, nil, err
		}
		if !found {
			continue
		}
		if !hasHeader {
			obj, bodyFound, err := loadTextureSourceSetRetireRevision(ctx, q, cid)
			if err != nil {
				return nil, nil, err
			}
			if !bodyFound {
				continue
			}
			var valid bool
			target, _, valid = textureSourceSetRetireTargetOf(obj)
			if !valid {
				continue
			}
		}
		targets = append(targets, target)
		provisional[cid] = target
	}
	return targets, provisional, nil
}

// loadTextureSourceSetRetireRevision reads one revision object by primary key.
func loadTextureSourceSetRetireRevision(ctx context.Context, q textureRetireQuerier, canonicalID string) (objectgraph.Object, bool, error) {
	row := q.QueryRowContext(ctx, `SELECT `+textureRetireObjectCols+`
		FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id
		WHERE h.canonical_id = ? AND h.object_kind = 'choir.texture_revision'`, canonicalID)
	var (
		canonical, kind, owner, computer, versionID, contentHash string
		tombstone                                                bool
		body                                                     []byte
		metadata                                                 string
		createdAt, updatedAt                                     time.Time
		supersededBy                                             string
	)
	err := row.Scan(&canonical, &kind, &owner, &computer, &versionID, &contentHash, &tombstone, objectgraph.ScanBody(&body), &metadata, &createdAt, &updatedAt, &supersededBy)
	if errors.Is(err, sql.ErrNoRows) {
		return objectgraph.Object{}, false, nil
	}
	if err != nil {
		return objectgraph.Object{}, false, fmt.Errorf("texture source set retire: read revision %s: %w", canonicalID, err)
	}
	obj := objectgraph.Object{
		CanonicalID: canonical, ObjectKind: objectgraph.ObjectKind(kind), OwnerID: owner, ComputerID: computer,
		VersionID: versionID, ContentHash: contentHash, Tombstone: tombstone, Body: body,
		Metadata: json.RawMessage(metadata), CreatedAt: createdAt.UTC(), UpdatedAt: updatedAt.UTC(), SupersededBy: supersededBy,
	}
	return obj, true, nil
}

// textureSourceSetRetireTargetOf validates the stored revision object/body
// identity and returns the target to verify. Any inconsistency (wrong kind,
// tombstone, non-computer scope, malformed body or inconsistent identity) is
// ineligible.
func textureSourceSetRetireTargetOf(obj objectgraph.Object) (textureRetireTarget, types.Revision, bool) {
	if obj.ObjectKind != ogKindTexRev || obj.Tombstone {
		return textureRetireTarget{}, types.Revision{}, false
	}
	owner, computer := strings.TrimSpace(obj.OwnerID), strings.TrimSpace(obj.ComputerID)
	if owner == "" || computer == "" || owner != obj.OwnerID || computer != obj.ComputerID {
		return textureRetireTarget{}, types.Revision{}, false
	}
	var rev types.Revision
	if err := json.Unmarshal(obj.Body, &rev); err != nil {
		return textureRetireTarget{}, types.Revision{}, false
	}
	revID, docID := strings.TrimSpace(rev.RevisionID), strings.TrimSpace(rev.DocID)
	if revID == "" || docID == "" || revID != rev.RevisionID || docID != rev.DocID {
		return textureRetireTarget{}, types.Revision{}, false
	}
	if strings.TrimSpace(rev.OwnerID) != owner || strings.TrimSpace(rev.ComputerID) != computer ||
		rev.OwnerID != obj.OwnerID || rev.ComputerID != obj.ComputerID {
		return textureRetireTarget{}, types.Revision{}, false
	}
	expectedID, err := lifecycleCanonicalID(ogKindTexRev, owner, computer, revID)
	if err != nil || expectedID != obj.CanonicalID {
		return textureRetireTarget{}, types.Revision{}, false
	}
	return textureRetireTarget{
		Scope: textureRetireScope{OwnerID: owner, ComputerID: computer}, RevisionID: revID, DocID: docID, CanonicalID: obj.CanonicalID,
	}, rev, true
}

// textureSourceSetRetireDocIndexable reports whether the derived-key family
// can answer one document exactly: objectgraph's derived metadata reads keep
// the JSON path for values of 255 runes or more (the key is substr(...,1,255)).
// Both planner and apply treat such a revision as ineligible rather than
// mixing an inexact key read with an exact one.
func textureSourceSetRetireDocIndexable(docID string) bool {
	return utf8.RuneCountInString(docID) < 255
}

// textureSourceSetRetireRevIndexable reports whether source_ref.texture_revision_id
// can answer one revision exactly (substr(...,1,255) = v iff x = v below 255 runes).
func textureSourceSetRetireRevIndexable(revID string) bool {
	return utf8.RuneCountInString(revID) < 255
}

// textureSourceSetRetireMetadataDocExpr is the exact objectgraph derived-key
// expression for source_ref.doc_id (jsonTextSQL over metadata): true/false
// stay words, missing and JSON null are NULL, other JSON scalars are their
// text form, and malformed metadata yields NULL here (derived_keys stores
// derive_ok = 0, key_value NULL). Both the indexed and the legacy fallback
// reads use it so live apply and replay select the same rows.
const textureSourceSetRetireMetadataDocExpr = `CASE WHEN json_valid(h.metadata) THEN CASE json_type(h.metadata, '$.doc_id') WHEN 'true' THEN 'true' WHEN 'false' THEN 'false' ELSE CAST(json_extract(h.metadata, '$.doc_id') AS TEXT) END END`

// textureSourceSetRetireTrimmedRevExpr is $.texture_revision_id with ASCII
// whitespace (tab, LF, VT, FF, CR, space) stripped; bare trim() strips only
// spaces.
const textureSourceSetRetireTrimmedRevExpr = `trim(CAST(json_extract(h.metadata, '$.texture_revision_id') AS TEXT), char(9, 10, 11, 12, 13, 32))`

// textureSourceSetRetireRevFilterSQL restricts source_ref reads to the target
// revisions before joining og_bodies. Rows with invalid JSON metadata or a
// missing/non-text texture_revision_id always pass so malformed rows still join
// og_bodies and fail closed. Both indexed and legacy paths apply this exact
// filter so live apply and replay select identical rows.
func textureSourceSetRetireRevFilterSQL(revIDs []string) (string, []any) {
	if len(revIDs) == 0 {
		return "", nil
	}
	var conds []string
	var args []any
	for start := 0; start < len(revIDs); start += textureSourceSetRetireCandidateBatch {
		chunk := revIDs[start:min(start+textureSourceSetRetireCandidateBatch, len(revIDs))]
		marks := make([]string, len(chunk))
		for i, r := range chunk {
			marks[i] = "?"
			args = append(args, r)
		}
		conds = append(conds, textureSourceSetRetireTrimmedRevExpr+` IN (`+strings.Join(marks, ",")+`)`)
	}
	return ` AND (COALESCE(json_valid(h.metadata), 0) = 0 OR COALESCE(json_type(h.metadata, '$.texture_revision_id'), '') <> 'text' OR ` + textureSourceSetRetireTrimmedRevExpr + ` = '' OR ` + strings.Join(conds, " OR ") + `)`, args
}

// textureSourceSetRetireDocRefCountSQL counts surviving source_ref key-index
// entries for one document up to limit via COVERING INDEX
// idx_og_key_index_lookup.
func textureSourceSetRetireDocRefCountSQL() (string, []any) {
	return `SELECT COUNT(*) FROM (
		SELECT 1 FROM og_key_index k INDEXED BY idx_og_key_index_lookup
		WHERE k.key_name = ? AND k.key_value = ?
		LIMIT ?
	)`, []any{objectgraph.KeySourceRefDocID, "", 0}
}

// textureSourceSetRetireRevRefCountSQL counts surviving source_ref key-index
// entries for one revision up to limit via COVERING INDEX
// idx_og_key_index_lookup on source_ref.texture_revision_id.
func textureSourceSetRetireRevRefCountSQL() (string, []any) {
	return `SELECT COUNT(*) FROM (
		SELECT 1 FROM og_key_index k INDEXED BY idx_og_key_index_lookup
		WHERE k.key_name = ? AND k.key_value = ?
		LIMIT ?
	)`, []any{objectgraph.KeySourceRefRevisionID, "", 0}
}

// textureSourceSetRetireRefsByRevSQL is the single-revision source_ref read
// over the validated source_ref.texture_revision_id covering index in
// k.canonical_id order (no TEMP B-TREE FOR ORDER BY). Callers must have run
// both O(1) doc-key probes and both O(1) rev-key probes (NULL key and
// derive_ok=0) first and verified every target revision is < 255 runes; when
// any rev-key probe hits, callers fall back to textureSourceSetRetireRefsByDocSQL
// so unrelated documents with a malformed/NULL rev row never cause replay
// divergence. Filtering metadataDocExpr IN (docKeys) selects the mathematically
// identical row set to RefsByDocSQL and LegacyRefsSQL in O(refs_in_rev) work.
func textureSourceSetRetireRefsByRevSQL(revID string, docKeys map[string]bool) (string, []any) {
	names := make([]string, 0, len(docKeys))
	for v := range docKeys {
		names = append(names, v)
	}
	if len(names) == 0 {
		return "", nil
	}
	sort.Strings(names)
	args := make([]any, 0, 2+len(names))
	args = append(args, objectgraph.KeySourceRefRevisionID, revID)
	var conds []string
	for len(names) > 0 {
		n := min(len(names), textureSourceSetRetireCandidateBatch)
		chunk := names[:n]
		names = names[n:]
		marks := make([]string, len(chunk))
		for i, v := range chunk {
			marks[i] = "?"
			args = append(args, v)
		}
		conds = append(conds, textureSourceSetRetireMetadataDocExpr+" IN ("+strings.Join(marks, ",")+")")
	}
	q := `SELECT h.canonical_id,
		       CAST(h.metadata AS TEXT),
		       CASE WHEN json_valid(h.metadata) THEN CAST(json_extract(h.metadata, '$.texture_revision_id') AS TEXT) END,
		       ` + textureSourceSetRetireMetadataDocExpr + `,
		       b.body
		FROM og_key_index k INDEXED BY idx_og_key_index_lookup
		CROSS JOIN og_objects h ON h.canonical_id = k.canonical_id
		CROSS JOIN og_bodies b ON b.obj_id = h.obj_id
		WHERE k.key_name = ? AND k.key_value = ?
		  AND h.object_kind = 'choir.source_ref'
		  AND (` + strings.Join(conds, " OR ") + `)
		ORDER BY k.canonical_id`
	return q, args
}

// textureSourceSetRetireRevBadKeyProbeSQL is the bounded derive_ok=0 probe
// over idx_og_key_index_bad for source_ref.texture_revision_id. Inspecting up
// to textureSourceSetRetireRevUnsafeProbeLimit+1 rows lets clean documents keep
// using RefsByRevSQL even if a small number of unrelated legacy rows have a
// malformed rev key, while staying O(1) on clean stores.
func textureSourceSetRetireRevBadKeyProbeSQL() (string, []any) {
	return `SELECT COALESCE(json_valid(h.metadata), 0), ` + textureSourceSetRetireMetadataDocExpr + `
		FROM og_key_index k INDEXED BY idx_og_key_index_bad
		CROSS JOIN og_objects h ON h.canonical_id = k.canonical_id
		WHERE k.key_name = ? AND k.derive_ok = 0
		  AND k.canonical_id NOT IN ('', 'og_key_index/cursor')
		  AND h.object_kind = 'choir.source_ref'
		LIMIT ?`, []any{objectgraph.KeySourceRefRevisionID, textureSourceSetRetireRevUnsafeProbeLimit + 1}
}

// textureSourceSetRetireRevUnindexedProbeSQL is the bounded NULL-key probe
// over idx_og_key_index_lookup for source_ref.texture_revision_id (catches
// malformed JSON, missing/NULL, non-text, and empty/whitespace-only
// $.texture_revision_id rows). Inspecting up to
// textureSourceSetRetireRevUnsafeProbeLimit+1 rows lets clean documents keep
// using RefsByRevSQL when only unrelated legacy documents hold NULL rev rows,
// while falling back cleanly to RefsByDocSQL whenever the target document is
// affected, any row has invalid JSON, or more than the limit exist store-wide.
func textureSourceSetRetireRevUnindexedProbeSQL() (string, []any) {
	return `SELECT COALESCE(json_valid(h.metadata), 0), ` + textureSourceSetRetireMetadataDocExpr + `
		FROM og_key_index k INDEXED BY idx_og_key_index_lookup
		CROSS JOIN og_objects h ON h.canonical_id = k.canonical_id
		WHERE k.key_name = ? AND k.key_value IS NULL
		  AND k.canonical_id NOT IN ('', 'og_key_index/cursor')
		  AND h.object_kind = 'choir.source_ref'
		LIMIT ?`, []any{objectgraph.KeySourceRefRevisionID, textureSourceSetRetireRevUnsafeProbeLimit + 1}
}

// textureSourceSetRetireRefsByDocSQL is the single-document source_ref read
// over the validated source_ref.doc_id covering index in k.canonical_id order
// (no TEMP B-TREE FOR ORDER BY). Callers must have run both the NULL-key probe
// and the derive_ok=0 probe first so omitting k.derive_ok = 1 stays exact and
// lets idx_og_key_index_lookup cover the index scan. revIDs filters out
// non-target revisions before joining og_bodies. The plan-shape test EXPLAINs
// exactly this text.
func textureSourceSetRetireRefsByDocSQL(docID string, revIDs []string) (string, []any) {
	revFilter, revArgs := textureSourceSetRetireRevFilterSQL(revIDs)
	args := make([]any, 0, 2+len(revArgs))
	args = append(args, objectgraph.KeySourceRefDocID, docID)
	args = append(args, revArgs...)
	q := `SELECT h.canonical_id,
		       CAST(h.metadata AS TEXT),
		       CASE WHEN json_valid(h.metadata) THEN CAST(json_extract(h.metadata, '$.texture_revision_id') AS TEXT) END,
		       ` + textureSourceSetRetireMetadataDocExpr + `,
		       b.body
		FROM og_key_index k INDEXED BY idx_og_key_index_lookup
		CROSS JOIN og_objects h ON h.canonical_id = k.canonical_id
		CROSS JOIN og_bodies b ON b.obj_id = h.obj_id
		WHERE k.key_name = ? AND k.key_value = ?
		  AND h.object_kind = 'choir.source_ref'` + revFilter + `
		ORDER BY k.canonical_id`
	return q, args
}

// textureSourceSetRetireBadKeyProbeSQL is the strict O(1) derive_ok=0
// existence probe over idx_og_key_index_bad. Paired with the NULL-key probe it
// lets textureSourceSetRetireRefsByDocSQL omit k.derive_ok = 1 so
// idx_og_key_index_lookup remains a covering index without changing fail-closed
// behavior for non-NULL derive_ok=0 rows.
func textureSourceSetRetireBadKeyProbeSQL() (string, []any) {
	return `SELECT 1 FROM og_key_index k INDEXED BY idx_og_key_index_bad
		CROSS JOIN og_objects h ON h.canonical_id = k.canonical_id
		WHERE k.key_name = ? AND k.derive_ok = 0
		  AND k.canonical_id NOT IN ('', 'og_key_index/cursor')
		  AND h.object_kind = 'choir.source_ref'
		LIMIT 1`, []any{objectgraph.KeySourceRefDocID}
}

// textureSourceSetRetireRefsUnindexedProbeSQL is the strict O(1) NULL-key
// existence probe over the validated source_ref.doc_id index: one index entry
// at most, no object or body read. A NULL key on a choir.source_ref object row
// (canonical_id <> ” excluding the family mark and progress cursor sentinels,
// joined to og_objects so orphan key rows are ignored) means a malformed or
// missing-doc_id choir.source_ref exists (derive_ok = 0 also stores NULL), so
// the caller fails closed and spares every target of the op.
func textureSourceSetRetireRefsUnindexedProbeSQL() (string, []any) {
	// The family mark (canonical_id = '') and resumable-validation progress
	// cursor (canonical_id = 'og_key_index/cursor') share key_name and store
	// key_value NULL; both are sentinels, not source_ref rows. Joining
	// og_objects also ignores orphan key rows and any future sentinel without
	// an object row, and object_kind restricts the match to real source_refs.
	return `SELECT 1 FROM og_key_index k INDEXED BY idx_og_key_index_lookup
		CROSS JOIN og_objects h ON h.canonical_id = k.canonical_id
		WHERE k.key_name = ? AND k.key_value IS NULL
		  AND k.canonical_id NOT IN ('', 'og_key_index/cursor')
		  AND h.object_kind = 'choir.source_ref'
		LIMIT 1`, []any{objectgraph.KeySourceRefDocID}
}

// textureSourceSetRetireLegacyNullDocProbeSQL is the unvalidated-store
// equivalent of the NULL-key probe: the exact same condition that leaves
// key_value NULL in derived_keys (malformed metadata or a missing/null
// doc_id), LIMIT 1. Apply spares every target when it finds one, matching the
// indexed path's fail-closed decision. It runs only on replay of an
// unvalidated store, never from the live planner.
func textureSourceSetRetireLegacyNullDocProbeSQL() (string, []any) {
	return `SELECT 1 FROM og_objects h INDEXED BY idx_og_objects_kind_id
		WHERE h.object_kind = 'choir.source_ref' AND (` + textureSourceSetRetireMetadataDocExpr + `) IS NULL
		LIMIT 1`, nil
}

// textureSourceSetRetireLegacyRefsSQL is the fallback read for a store whose
// source_ref.doc_id family is not validated: the same doc_id selection and
// revision filter as the indexed path, using the exact derived-key expression,
// streamed through idx_og_objects_kind_id. It never runs when the family is
// validated, and the caller has already failed closed on any NULL doc_id key.
func textureSourceSetRetireLegacyRefsSQL(docKeys map[string]bool, revIDs []string) (string, []any) {
	names := make([]string, 0, len(docKeys))
	for v := range docKeys {
		names = append(names, v)
	}
	if len(names) == 0 {
		return "", nil
	}
	sort.Strings(names)
	var args []any
	var conds []string
	for len(names) > 0 {
		n := min(len(names), textureSourceSetRetireCandidateBatch)
		chunk := names[:n]
		names = names[n:]
		marks := make([]string, len(chunk))
		for i, v := range chunk {
			marks[i] = "?"
			args = append(args, v)
		}
		conds = append(conds, textureSourceSetRetireMetadataDocExpr+" IN ("+strings.Join(marks, ",")+")")
	}
	revFilter, revArgs := textureSourceSetRetireRevFilterSQL(revIDs)
	args = append(args, revArgs...)
	return `SELECT h.canonical_id,
		       CAST(h.metadata AS TEXT),
		       CASE WHEN json_valid(h.metadata) THEN CAST(json_extract(h.metadata, '$.texture_revision_id') AS TEXT) END,
		       ` + textureSourceSetRetireMetadataDocExpr + `,
		       b.body
		FROM og_objects h INDEXED BY idx_og_objects_kind_id
		JOIN og_bodies b ON b.obj_id = h.obj_id
		WHERE h.object_kind = 'choir.source_ref' AND (` + strings.Join(conds, " OR ") + `)` + revFilter + `
		ORDER BY h.canonical_id`, args
}

// textureSourceSetRetireEntitiesByIDSQL reads source_entity rows by their
// primary key only; the header columns let the caller check the scope.
func textureSourceSetRetireEntitiesByIDSQL(idCount int) string {
	marks := make([]string, idCount)
	for i := range marks {
		marks[i] = "?"
	}
	return `SELECT h.canonical_id, h.object_kind, h.owner_id, h.computer_id, CAST(h.metadata AS TEXT), b.body
		FROM og_objects h
		JOIN og_bodies b ON b.obj_id = h.obj_id
		WHERE h.canonical_id IN (` + strings.Join(marks, ",") + `)
		ORDER BY h.canonical_id`
}

// textureSourceSetRetireLoadRows loads compact zero-pointer summaries for
// every surviving source_ref row readable for the target revisions' documents.
// With the source_ref.doc_id derived-key family validated it runs the O(1)
// indexed NULL-key and derive_ok=0 probes (skipped when skipKeyProbes is true:
// the planner already ran them once before streaming connected components);
// either match anywhere in the store fails closed and spares every target with
// zero ref body reads. Otherwise it reads one document at a time through the
// covering idx_og_key_index_lookup index in k.canonical_id order. Rows whose h.metadata is valid JSON with a non-empty text
// $.texture_revision_id outside the batch's target revisions skip joining
// og_bodies on both indexed and legacy paths (live and replay agree
// identically). Trust boundary: og_objects.metadata $.texture_revision_id is
// written atomically with og_bodies from the same TextureSourceRefGraphRecord
// by lifecycleSourceGraphBatch; malformed metadata, missing/NULL, non-text, or
// empty/whitespace-only $.texture_revision_id rows still join og_bodies and
// fail closed. Only on an unvalidated store does it fall back to the kind
// scan, under the same fail-closed NULL-key rule. It never reads
// source_entity rows here.
func textureSourceSetRetireLoadRows(ctx context.Context, q textureRetireQuerier, targets []textureRetireTarget, useDerived, useRevDerived, skipKeyProbes, skipRevProbes bool) (textureRetireRows, error) {
	out := textureRetireRows{
		refs:      map[string][]textureRetireRefRow{},
		badDocs:   map[string]error{},
		runIDs:    []string{""},
		entityIDs: []string{""},
	}
	if len(targets) == 0 {
		return out, nil
	}
	runIdx := map[string]uint32{}
	entIdx := map[string]uint32{}
	digestHash := sha256.New()
	var scratch []byte

	byKey := make(map[string]textureRetireTarget, len(targets))
	byRev := map[string][]string{}
	revKeys := map[string]bool{}
	scopeRevs := map[string]map[string]bool{}
	docKeys := map[string]bool{}
	docBadKeys := map[string][]string{}
	badKeys := []string{}
	seenBad := map[string]bool{}
	for _, t := range targets {
		byKey[t.key()] = t
		revKeys[t.RevisionID] = true
		byRev[t.RevisionID] = append(byRev[t.RevisionID], t.key())
		sk := t.Scope.key()
		if scopeRevs[sk] == nil {
			scopeRevs[sk] = map[string]bool{}
		}
		scopeRevs[sk][t.RevisionID] = true
		if textureSourceSetRetireDocIndexable(t.DocID) {
			docKeys[t.DocID] = true
		}
		badKey := sk + "\x00" + t.DocID
		if !seenBad[badKey] {
			seenBad[badKey] = true
			badKeys = append(badKeys, badKey)
			docBadKeys[t.DocID] = append(docBadKeys[t.DocID], badKey)
		}
	}
	for rev := range byRev {
		sort.Strings(byRev[rev])
	}
	spareAll := func(reason error) textureRetireRows {
		for _, badKey := range badKeys {
			out.badDocs[badKey] = reason
		}
		return out
	}
	consume := func(rows *sql.Rows) (int, error) {
		count := 0
		for rows.Next() {
			count++
			var id, metadata string
			var metaRev, metaDoc sql.NullString
			var body []byte
			if err := rows.Scan(&id, &metadata, &metaRev, &metaDoc, objectgraph.ScanBody(&body)); err != nil {
				return count, err
			}
			var rec TextureSourceRefGraphRecord
			decodeErr := json.Unmarshal(body, &rec)
			if decodeErr != nil {
				if metaDoc.Valid && metaDoc.String != "" {
					for _, badKey := range docBadKeys[metaDoc.String] {
						out.badDocs[badKey] = fmt.Errorf("source_ref %s does not decode: %w", id, decodeErr)
					}
				}
				if metaRev.Valid && revKeys[metaRev.String] {
					summary, err := out.summarizeRef(id, nil, TextureSourceRefGraphRecord{}, decodeErr, digestHash, &scratch, runIdx, entIdx)
					if err != nil {
						return count, err
					}
					for _, key := range byRev[metaRev.String] {
						out.refs[key] = append(out.refs[key], summary)
					}
				}
				continue
			}
			matchedKey := ""
			revID := strings.TrimSpace(rec.TextureRevisionID)
			if t, ok := byKey[recOwnerComputerKey(rec.OwnerID, rec.ComputerID)+"\x00"+revID]; ok {
				if rec.OwnerID == t.Scope.OwnerID && rec.ComputerID == t.Scope.ComputerID && revKeys[revID] && scopeRevs[t.Scope.key()][revID] {
					matchedKey = t.key()
				}
			}
			ambiguous := matchedKey == "" && metaRev.Valid && revKeys[metaRev.String]
			if matchedKey == "" && !ambiguous {
				continue
			}
			summary, err := out.summarizeRef(id, json.RawMessage(metadata), rec, nil, digestHash, &scratch, runIdx, entIdx)
			if err != nil {
				return count, err
			}
			if matchedKey != "" {
				out.refs[matchedKey] = append(out.refs[matchedKey], summary)
				continue
			}
			// An unmatched row whose outer revision id names several targets
			// (the same revision id across computers/owners) is attached to
			// EVERY matching target, so all ambiguous targets are spared
			// deterministically instead of a random map entry winning.
			for _, key := range byRev[metaRev.String] {
				out.refs[key] = append(out.refs[key], summary)
			}
		}
		if err := rows.Err(); err != nil {
			return count, err
		}
		return count, nil
	}
	runQuery := func(query string, args []any, phase string) error {
		rows, err := q.QueryContext(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("texture source set retire: query refs: %w", err)
		}
		n, consumeErr := consume(rows)
		closeErr := rows.Close()
		if textureRetireScanHook != nil {
			textureRetireScanHook(phase, n)
		}
		if consumeErr != nil {
			return consumeErr
		}
		if closeErr != nil {
			return closeErr
		}
		return nil
	}

	targetRevs := make([]string, 0, len(revKeys))
	for rev := range revKeys {
		targetRevs = append(targetRevs, rev)
	}
	sort.Strings(targetRevs)
	if useDerived {
		if !skipKeyProbes {
			found, err := textureSourceSetRetireProbeUnsafeDocKeys(ctx, q)
			if err != nil {
				return out, err
			}
			if found {
				return spareAll(errTextureRetireNullDocKey), nil
			}
		}
		canUseRev := useRevDerived && len(docKeys) > 0 && len(targetRevs) > 0
		if canUseRev {
			for _, rev := range targetRevs {
				if !textureSourceSetRetireRevIndexable(rev) {
					canUseRev = false
					break
				}
			}
		}
		if canUseRev && !skipRevProbes {
			allUnsafe, unsafeDocs, err := textureSourceSetRetireLoadUnsafeRevDocs(ctx, q)
			if err != nil {
				return out, err
			}
			if textureSourceSetRetireRevUnsafeForDocs(allUnsafe, unsafeDocs, docKeys) {
				canUseRev = false
			}
		}
		if canUseRev {
			for _, rev := range targetRevs {
				query, args := textureSourceSetRetireRefsByRevSQL(rev, docKeys)
				if query == "" {
					continue
				}
				if err := runQuery(query, args, "refs"); err != nil {
					return out, err
				}
			}
			return out, nil
		}
		docs := make([]string, 0, len(docKeys))
		for d := range docKeys {
			docs = append(docs, d)
		}
		sort.Strings(docs)
		for _, d := range docs {
			query, args := textureSourceSetRetireRefsByDocSQL(d, targetRevs)
			if err := runQuery(query, args, "refs"); err != nil {
				return out, err
			}
		}
		return out, nil
	}
	// Unvalidated store only: same fail-closed NULL doc_id probe, then the
	// exact doc_id selection and revision filter through the kind scan.
	probeQuery, probeArgs := textureSourceSetRetireLegacyNullDocProbeSQL()
	found, err := textureSourceSetRetireProbe(ctx, q, probeQuery, probeArgs, "refs_legacy_unindexed")
	if err != nil {
		return out, err
	}
	if found {
		return spareAll(errTextureRetireNullDocKey), nil
	}
	query, args := textureSourceSetRetireLegacyRefsSQL(docKeys, targetRevs)
	if query != "" {
		if err := runQuery(query, args, "refs_legacy"); err != nil {
			return out, err
		}
	}
	return out, nil
}

func textureSourceSetRetireProbe(ctx context.Context, q textureRetireQuerier, query string, args []any, phase string) (bool, error) {
	var one int
	err := q.QueryRowContext(ctx, query, args...).Scan(&one)
	found := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("texture source set retire: %s: %w", phase, err)
	}
	if textureRetireScanHook != nil {
		if found {
			textureRetireScanHook(phase, 1)
		} else {
			textureRetireScanHook(phase, 0)
		}
	}
	return found, nil
}

// textureSourceSetRetireProbeUnsafeDocKeys runs the two O(1) global
// fail-closed probes of a validated source_ref.doc_id family: NULL key, then
// derive_ok=0. Either one means no target may be retired.
func textureSourceSetRetireProbeUnsafeDocKeys(ctx context.Context, q textureRetireQuerier) (bool, error) {
	query, args := textureSourceSetRetireRefsUnindexedProbeSQL()
	found, err := textureSourceSetRetireProbe(ctx, q, query, args, "refs_unindexed")
	if err != nil || found {
		return found, err
	}
	query, args = textureSourceSetRetireBadKeyProbeSQL()
	return textureSourceSetRetireProbe(ctx, q, query, args, "refs_bad_key")
}

// textureSourceSetRetireLoadUnsafeRevDocs runs the two bounded probes of a
// validated source_ref.texture_revision_id family: NULL key, then derive_ok=0.
// On a clean store both queries return 0 rows in O(1). If 1..RevUnsafeProbeLimit
// rows exist and all carry valid JSON with a non-empty doc_id, only those
// documents are marked unsafe so unrelated documents can still retire via
// RefsByRevSQL while preserving bit-for-bit live/replay equivalence. If any
// row has invalid JSON or empty doc_id, or more than RevUnsafeProbeLimit rows
// exist, allUnsafe is true and every document falls back to RefsByDocSQL.
func textureSourceSetRetireLoadUnsafeRevDocs(ctx context.Context, q textureRetireQuerier) (allUnsafe bool, unsafeDocs map[string]bool, err error) {
	scanProbe := func(query string, args []any, phase string) (bool, error) {
		rows, err := q.QueryContext(ctx, query, args...)
		if err != nil {
			return false, fmt.Errorf("texture source set retire: %s: %w", phase, err)
		}
		defer rows.Close()
		count := 0
		for rows.Next() {
			count++
			var valid int
			var docID sql.NullString
			if err := rows.Scan(&valid, &docID); err != nil {
				return false, fmt.Errorf("texture source set retire: %s: %w", phase, err)
			}
			if count > textureSourceSetRetireRevUnsafeProbeLimit || valid == 0 || !docID.Valid || docID.String == "" {
				if textureRetireScanHook != nil {
					textureRetireScanHook(phase, count)
				}
				return true, nil
			}
			if unsafeDocs == nil {
				unsafeDocs = map[string]bool{}
			}
			unsafeDocs[docID.String] = true
		}
		if err := rows.Err(); err != nil {
			return false, fmt.Errorf("texture source set retire: %s: %w", phase, err)
		}
		if textureRetireScanHook != nil {
			textureRetireScanHook(phase, count)
		}
		return false, nil
	}
	query, args := textureSourceSetRetireRevUnindexedProbeSQL()
	allUnsafe, err = scanProbe(query, args, "refs_rev_unindexed")
	if err != nil || allUnsafe {
		return allUnsafe, nil, err
	}
	query, args = textureSourceSetRetireRevBadKeyProbeSQL()
	allUnsafe, err = scanProbe(query, args, "refs_rev_bad_key")
	if err != nil || allUnsafe {
		return allUnsafe, nil, err
	}
	return false, unsafeDocs, nil
}

func textureSourceSetRetireRevUnsafeForDocs(allUnsafe bool, unsafeDocs, docKeys map[string]bool) bool {
	if allUnsafe {
		return true
	}
	if len(unsafeDocs) == 0 {
		return false
	}
	for d := range docKeys {
		if unsafeDocs[d] {
			return true
		}
	}
	return false
}

// textureSourceSetRetireLoadEntities reads only the exact source_entity rows
// the targets' projections and surviving refs pin, by primary key. No scope
// scan and no JSON metadata scan over choir.source_entity runs.
func textureSourceSetRetireLoadEntities(ctx context.Context, q textureRetireQuerier, requests []textureRetireEntityRequest) (map[string][]textureRetireEntityRow, error) {
	out := map[string][]textureRetireEntityRow{}
	if len(requests) == 0 {
		return out, nil
	}
	idReqs := map[string][]int{}
	for ri, req := range requests {
		for _, id := range req.ids {
			if id == "" {
				continue
			}
			idReqs[id] = append(idReqs[id], ri)
		}
	}
	if len(idReqs) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(idReqs))
	for id := range idReqs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	matchedScope := func(req textureRetireEntityRequest, owner, computer string) bool {
		return owner == req.scope.OwnerID && computer == req.scope.ComputerID
	}
	for start := 0; start < len(ids); start += textureSourceSetRetireCandidateBatch {
		chunk := ids[start:min(start+textureSourceSetRetireCandidateBatch, len(ids))]
		query := textureSourceSetRetireEntitiesByIDSQL(len(chunk))
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := q.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, fmt.Errorf("texture source set retire: query entities: %w", err)
		}
		count := 0
		for rows.Next() {
			count++
			var id, kind, owner, computer, metadata string
			var bodyBlob []byte
			if err := rows.Scan(&id, &kind, &owner, &computer, &metadata, objectgraph.ScanBody(&bodyBlob)); err != nil {
				rows.Close()
				return nil, err
			}
			if kind != string(TextureSourceEntityObjectKind) {
				continue
			}
			var rec TextureSourceEntityGraphRecord
			decodeErr := json.Unmarshal(bodyBlob, &rec)
			row := textureRetireEntityRow{ObjectID: id, Metadata: json.RawMessage(metadata)}
			if decodeErr != nil {
				row.Err = decodeErr
			} else {
				row.Record = rec
			}
			for _, ri := range idReqs[id] {
				req := requests[ri]
				if !matchedScope(req, owner, computer) {
					continue
				}
				out[req.targetKey] = append(out[req.targetKey], row)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if textureRetireScanHook != nil {
			textureRetireScanHook("entities", count)
		}
	}
	return out, nil
}

func recOwnerComputerKey(ownerID, computerID string) string {
	return strings.TrimSpace(ownerID) + "\x00" + strings.TrimSpace(computerID)
}

func textureSourceSetRetireRowRunID(metadata json.RawMessage) (string, bool) {
	var meta map[string]json.RawMessage
	if len(bytes.TrimSpace(metadata)) == 0 {
		return "", true
	}
	if err := json.Unmarshal(metadata, &meta); err != nil || meta == nil {
		return "", false
	}
	raw, present := meta["created_run_id"]
	if !present {
		return "", true
	}
	if len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	var runID string
	if err := json.Unmarshal(raw, &runID); err != nil {
		return "", false
	}
	return runID, true
}

func textureSourceSetRetireDeriveRunID(loaded *textureRetireRows, refs []textureRetireRefRow) (string, bool) {
	if len(refs) == 0 {
		return "", false
	}
	runID := ""
	for i, row := range refs {
		if row.flags&textureRetireRefFlagDecodeErr != 0 {
			return "", false
		}
		if row.flags&textureRetireRefFlagRunIDOK == 0 {
			return "", false
		}
		got := loaded.runID(row)
		if i == 0 {
			runID = got
		} else if got != runID {
			return "", false
		}
	}
	if runID != strings.TrimSpace(runID) {
		return "", false
	}
	return runID, true
}

func textureSourceSetRetireEntityRecordEqual(a, b TextureSourceEntityGraphRecord) bool {
	return a.CanonicalID == b.CanonicalID && a.OwnerID == b.OwnerID && a.ComputerID == b.ComputerID &&
		a.VersionID == b.VersionID && a.ContentHash == b.ContentHash && bytes.Equal(a.Body, b.Body) &&
		bytes.Equal(a.Metadata, b.Metadata) && a.LegacySourceEntityID == b.LegacySourceEntityID &&
		a.CreatedAt.Equal(b.CreatedAt)
}

func textureSourceSetRetireMetadataStrings(raw json.RawMessage) (map[string]string, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil, false
	}
	out := make(map[string]string, len(fields))
	for k, v := range fields {
		if len(v) == 0 || v[0] != '"' {
			continue
		}
		var s string
		if err := json.Unmarshal(v, &s); err == nil {
			out[k] = s
		}
	}
	return out, true
}

func textureSourceSetRetireRefOuterOK(meta json.RawMessage, rec TextureSourceRefGraphRecord) bool {
	fields, ok := textureSourceSetRetireMetadataStrings(meta)
	if !ok {
		return false
	}
	want := map[string]string{
		"canonical_id":        rec.CanonicalID,
		"version_id":          rec.VersionID,
		"doc_id":              rec.DocID,
		"texture_revision_id": rec.TextureRevisionID,
		"computer_id":         rec.ComputerID,
		"ref_version_key":     rec.CanonicalID + "\x00" + rec.VersionID,
		"created_at":          rec.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
	for k, v := range want {
		got, present := fields[k]
		if !present || got != v {
			return false
		}
	}
	return true
}

func textureSourceSetRetireEntityOuterOK(meta json.RawMessage, rec TextureSourceEntityGraphRecord) bool {
	fields, ok := textureSourceSetRetireMetadataStrings(meta)
	if !ok {
		return false
	}
	want := map[string]string{
		"canonical_id":       rec.CanonicalID,
		"version_id":         rec.VersionID,
		"entity_version_key": rec.CanonicalID + "\x00" + rec.VersionID,
		"computer_id":        rec.ComputerID,
		"created_at":         rec.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
	for k, v := range want {
		got, present := fields[k]
		if !present || got != v {
			return false
		}
	}
	return true
}

// textureRetirePrepared is a revision that passed every row-free check and
// whose surviving source_ref rows match its frozen projection. Its expected
// source_entity rows still have to be read by primary key and compared.
type textureRetirePrepared struct {
	runID            string
	refIDs           []string
	entityIDs        []string
	expectedEntities map[string]TextureSourceEntityGraphRecord
	earlierRowTimes  bool
}

// textureRetireWantTime is the created_at a row must carry. The projection uses
// the revision's time. A turn's rows were stamped by its caller, before the store
// gave the revision its own time; with earlier set, such a row is held to its own
// time. A row later than its revision, or without a time, is never excused.
func textureRetireWantTime(projected, row time.Time, earlier bool) time.Time {
	if earlier && !row.IsZero() && row.Before(projected) {
		return row
	}
	return projected
}

// textureSourceSetRetirePrepare checks one revision against its compact
// surviving ref summaries and returns the run id to record plus the exact
// entity object ids to verify by primary key. entryRunID nil means the caller
// (planner) derives it from rows/marker; non-nil (apply) requires the op's
// value to agree with what the state itself requires. loadRef reloads a single
// source_ref body by primary key only on field mismatch so ref_field_* spare
// reasons match the pre-compaction behavior exactly.
// earlierRowTimes is the op's AcceptEarlierRowTimes.
// An empty reason means the revision may be retired.
func textureSourceSetRetirePrepare(obj objectgraph.Object, rev types.Revision, loaded *textureRetireRows, refs []textureRetireRefRow,
	badDoc error, entryRunID *string, earlierRowTimes bool,
	loadRef func(id string) (TextureSourceRefGraphRecord, bool, error),
) (textureRetirePrepared, textureRetireSpareReason) {
	if errors.Is(badDoc, errTextureRetireNullDocKey) {
		return textureRetirePrepared{}, textureRetireSpareNullDocKey
	}
	if badDoc != nil {
		return textureRetirePrepared{}, textureRetireSpareRefsUnreadable
	}
	if len(refs) == 0 {
		return textureRetirePrepared{}, textureRetireSpareNoRefs
	}
	var metaObj map[string]json.RawMessage
	if err := json.Unmarshal(obj.Metadata, &metaObj); err != nil || metaObj == nil {
		return textureRetirePrepared{}, textureRetireSpareRevisionMetadata
	}
	marker, err := parseTextureSourceSetMarker(obj.Metadata)
	if err != nil {
		return textureRetirePrepared{}, textureRetireSpareMarker
	}
	runID := ""
	if marker.Present {
		if marker.Form != textureSourceSetForm || (marker.Version != textureSourceSetVersion1 && marker.Version != textureSourceSetVersion2) {
			return textureRetirePrepared{}, textureRetireSpareMarker
		}
		if marker.Version == textureSourceSetVersion1 && strings.TrimSpace(marker.RunID) == "" {
			return textureRetirePrepared{}, textureRetireSpareMarker
		}
		if marker.RunID != strings.TrimSpace(marker.RunID) {
			return textureRetirePrepared{}, textureRetireSpareMarker
		}
		runID = marker.RunID
	} else {
		derived, ok := textureSourceSetRetireDeriveRunID(loaded, refs)
		if !ok {
			return textureRetirePrepared{}, textureRetireSpareRunIDs
		}
		runID = derived
	}
	if entryRunID != nil && *entryRunID != runID {
		return textureRetirePrepared{}, textureRetireSpareRunIDs
	}
	if !textureSourceSetRetireReplaySafe(rev, runID) {
		return textureRetirePrepared{}, textureRetireReplayReason(rev, runID)
	}
	set, err := textureTurnProjectSourceSet(rev, runID)
	if err != nil {
		return textureRetirePrepared{}, textureRetireSpareProjection
	}
	type expectedRefEntry struct {
		rec    TextureSourceRefGraphRecord
		digest [32]byte
	}
	digestHash := sha256.New()
	var scratch []byte
	expectedRefs := make(map[string]expectedRefEntry, len(set.SourceRefs))
	expectedByCanonical := make(map[[32]byte]expectedRefEntry, len(set.SourceRefs))
	for _, rec := range set.SourceRefs {
		id, err := lifecycleSourceGraphCanonicalID(TextureSourceRefObjectKind, rec.OwnerID, rec.ComputerID, rec.CanonicalID+"\x00"+rec.VersionID)
		if err != nil {
			return textureRetirePrepared{}, textureRetireSpareProjection
		}
		if _, dup := expectedRefs[id]; dup {
			return textureRetirePrepared{}, textureRetireSpareProjection
		}
		entry := expectedRefEntry{
			rec:    rec,
			digest: textureRetireRefFieldsDigest(digestHash, &scratch, rec),
		}
		expectedRefs[id] = entry
		expectedByCanonical[textureRetireCanonicalHash(rec.CanonicalID, &scratch)] = entry
	}
	if len(refs) != len(expectedRefs) {
		return textureRetirePrepared{}, textureRetireSpareRefCount
	}
	reloadMismatchReason := func(id string, want TextureSourceRefGraphRecord) textureRetireSpareReason {
		if loadRef == nil {
			return textureRetireSpareRefsUnreadable
		}
		stored, found, err := loadRef(id)
		if err != nil || !found {
			return textureRetireSpareRefsUnreadable
		}
		want.CreatedAt = textureRetireWantTime(want.CreatedAt, stored.CreatedAt, earlierRowTimes)
		return textureRetireRefFieldReason(stored, want)
	}
	prep := textureRetirePrepared{runID: runID, earlierRowTimes: earlierRowTimes}
	for _, row := range refs {
		if row.flags&textureRetireRefFlagDecodeErr != 0 {
			return textureRetirePrepared{}, textureRetireSpareRefsUnreadable
		}
		rowID := loaded.objectID(row)
		exp, ok := expectedRefs[rowID]
		if !ok {
			// The object id hashes the ref's metadata, so a row that differs
			// there misses the lookup. The ref of the same occurrence says how.
			if same, ok := expectedByCanonical[row.canHash]; ok {
				return textureRetirePrepared{}, reloadMismatchReason(rowID, same.rec)
			}
			return textureRetirePrepared{}, textureRetireSpareRefIdentity
		}
		rowTime := row.createdAt()
		wantTime := textureRetireWantTime(exp.rec.CreatedAt, rowTime, earlierRowTimes)
		if row.fieldsDigest != exp.digest || !rowTime.Equal(wantTime) {
			return textureRetirePrepared{}, reloadMismatchReason(rowID, exp.rec)
		}
		if row.flags&textureRetireRefFlagOuterOK == 0 {
			return textureRetirePrepared{}, textureRetireSpareRefOuter
		}
		delete(expectedRefs, rowID)
		prep.refIDs = append(prep.refIDs, rowID)
	}
	if len(expectedRefs) != 0 {
		return textureRetirePrepared{}, textureRetireSpareRefCount
	}
	prep.expectedEntities = make(map[string]TextureSourceEntityGraphRecord, len(set.SourceEntities))
	seenIDs := map[string]bool{}
	for _, rec := range set.SourceEntities {
		id, err := lifecycleSourceGraphCanonicalID(TextureSourceEntityObjectKind, rec.OwnerID, rec.ComputerID, rec.CanonicalID+"\x00"+rec.VersionID)
		if err != nil {
			return textureRetirePrepared{}, textureRetireSpareProjection
		}
		if _, dup := prep.expectedEntities[id]; dup {
			return textureRetirePrepared{}, textureRetireSpareProjection
		}
		prep.expectedEntities[id] = rec
		if !seenIDs[id] {
			seenIDs[id] = true
			prep.entityIDs = append(prep.entityIDs, id)
		}
	}
	// Also read any entity version the verified refs pin, even if it were not
	// in the projected entity map; the parity check still requires equality.
	for _, row := range refs {
		if row.flags&textureRetireRefFlagEntityIDErr != 0 {
			return textureRetirePrepared{}, textureRetireSpareProjection
		}
		id := loaded.entityID(row)
		if !seenIDs[id] {
			seenIDs[id] = true
			prep.entityIDs = append(prep.entityIDs, id)
		}
	}
	sort.Strings(prep.refIDs)
	sort.Strings(prep.entityIDs)
	return prep, ""
}

// textureSourceSetRetirePrepareRecords summarizes full in-memory ref records
// through the same compact path used by LoadRows and runs prepare (for direct
// unit tests).
func textureSourceSetRetirePrepareRecords(obj objectgraph.Object, rev types.Revision,
	refs []struct {
		ObjectID string
		Metadata json.RawMessage
		Record   TextureSourceRefGraphRecord
		Err      error
	},
	badDoc error, entryRunID *string, earlierRowTimes bool,
) (textureRetirePrepared, textureRetireSpareReason) {
	loaded := textureRetireRows{
		refs:      map[string][]textureRetireRefRow{},
		badDocs:   map[string]error{},
		runIDs:    []string{""},
		entityIDs: []string{""},
	}
	runIdx := map[string]uint32{}
	entIdx := map[string]uint32{}
	h := sha256.New()
	var scratch []byte
	byID := make(map[string]TextureSourceRefGraphRecord, len(refs))
	summaries := make([]textureRetireRefRow, 0, len(refs))
	for _, r := range refs {
		summary, err := loaded.summarizeRef(r.ObjectID, r.Metadata, r.Record, r.Err, h, &scratch, runIdx, entIdx)
		if err != nil {
			return textureRetirePrepared{}, textureRetireSpareRefsUnreadable
		}
		summaries = append(summaries, summary)
		if r.Err == nil {
			byID[r.ObjectID] = r.Record
		}
	}
	loadRef := func(id string) (TextureSourceRefGraphRecord, bool, error) {
		rec, ok := byID[id]
		return rec, ok, nil
	}
	return textureSourceSetRetirePrepare(obj, rev, &loaded, summaries, badDoc, entryRunID, earlierRowTimes, loadRef)
}

// verifyEntities compares the primary-key-read entity rows with the
// projection field for field. An empty reason means they agree.
func (p textureRetirePrepared) verifyEntities(entities []textureRetireEntityRow) textureRetireSpareReason {
	if len(entities) != len(p.expectedEntities) {
		return textureRetireSpareEntityCount
	}
	expected := make(map[string]TextureSourceEntityGraphRecord, len(p.expectedEntities))
	for id, rec := range p.expectedEntities {
		expected[id] = rec
	}
	for _, row := range entities {
		if row.Err != nil {
			return textureRetireSpareEntityUnreadable
		}
		rec, ok := expected[row.ObjectID]
		if !ok {
			return textureRetireSpareEntityCount
		}
		rec.CreatedAt = textureRetireWantTime(rec.CreatedAt, row.Record.CreatedAt, p.earlierRowTimes)
		if !textureSourceSetRetireEntityRecordEqual(row.Record, rec) {
			return textureRetireEntityFieldReason(row.Record, rec)
		}
		if !textureSourceSetRetireEntityOuterOK(row.Metadata, rec) {
			return textureRetireSpareEntityOuter
		}
		delete(expected, row.ObjectID)
	}
	if len(expected) != 0 {
		return textureRetireSpareEntityCount
	}
	return ""
}

// textureSourceSetRetireStampMetadata returns metadata with the authoritative
// version 2 source_set marker set, preserving every other field.
func textureSourceSetRetireStampMetadata(raw json.RawMessage, runID string) (json.RawMessage, error) {
	var meta map[string]json.RawMessage
	if err := json.Unmarshal(raw, &meta); err != nil || meta == nil {
		return nil, fmt.Errorf("metadata is not a JSON object")
	}
	marker, err := json.Marshal(map[string]any{
		"form": textureSourceSetForm, "version": textureSourceSetVersion2, "run_id": runID,
	})
	if err != nil {
		return nil, err
	}
	meta[textureSourceSetMarkerKey] = marker
	out, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	if !json.Valid(out) {
		return nil, fmt.Errorf("stamped metadata is not valid JSON")
	}
	return json.RawMessage(out), nil
}

// projectTextureSourceSetRetire applies a source-set retirement op in the
// batch transaction and returns the number of rows removed. derived keeps the
// og_key_index side table in step, live and on replay. No wall clock is read.
func projectTextureSourceSetRetire(ctx context.Context, tx *sql.Tx, body []byte, derived *objectgraph.DerivedKeys) (int64, error) {
	p, err := computerevent.DecodeTextureSourceSetRetire(body)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", computerevent.ErrProjectionBatchInvalid, err)
	}

	canonicalIDs := make([]string, len(p.Revisions))
	for i, entry := range p.Revisions {
		canonicalIDs[i] = entry.RevisionCanonicalID
	}
	targets, provisional, err := resolveTextureSourceSetRetireTargets(ctx, tx, canonicalIDs)
	if err != nil {
		return 0, err
	}
	useDerived := derived != nil && derived.Validated(objectgraph.KeySourceRefDocID)
	useRevDerived := useDerived && derived.Validated(objectgraph.KeySourceRefRevisionID)
	loaded, err := textureSourceSetRetireLoadRows(ctx, tx, targets, useDerived, useRevDerived, false, false)
	if err != nil {
		return 0, err
	}
	loadRef := func(id string) (TextureSourceRefGraphRecord, bool, error) {
		return loadTextureSourceSetRetireRefByID(ctx, tx, id)
	}

	type verifiedEntry struct {
		canonicalID string
		runID       string
		refIDs      []string
	}
	var verified []verifiedEntry
	loadedTargets := targets
	for attempt := 0; attempt < 2; attempt++ {
		keyUses := make(map[string]int, len(loadedTargets))
		for _, t := range loadedTargets {
			keyUses[t.key()]++
		}
		verified = nil
		var actualTargets []textureRetireTarget
		mismatch := false
		for _, entry := range p.Revisions {
			obj, found, err := loadTextureSourceSetRetireRevision(ctx, tx, entry.RevisionCanonicalID)
			if err != nil {
				return 0, err
			}
			if !found {
				continue
			}
			target, rev, ok := textureSourceSetRetireTargetOf(obj)
			if !ok {
				continue
			}
			actualTargets = append(actualTargets, target)
			if attempt == 0 {
				if prev, had := provisional[entry.RevisionCanonicalID]; !had || prev != target {
					mismatch = true
				}
				if mismatch {
					continue
				}
			}
			key := target.key()
			badDoc := loaded.badDocs[target.Scope.key()+"\x00"+target.DocID]
			runID := entry.RunID
			prep, reason := textureSourceSetRetirePrepare(obj, rev, &loaded, loaded.refs[key], badDoc, &runID, p.AcceptEarlierRowTimes, loadRef)
			obj, rev = objectgraph.Object{}, types.Revision{}
			if textureRetireAfterPrepareHook != nil {
				textureRetireAfterPrepareHook("apply")
			}
			if reason == "" {
				revEntities, err := textureSourceSetRetireLoadEntities(ctx, tx, []textureRetireEntityRequest{{
					targetKey: key, scope: target.Scope, ids: prep.entityIDs,
				}})
				if err != nil {
					return 0, err
				}
				reason = prep.verifyEntities(revEntities[key])
				prep.expectedEntities = nil
				prep.entityIDs = nil
				revEntities = nil
				if textureRetireAfterVerifyHook != nil {
					textureRetireAfterVerifyHook("apply_verify")
				}
			}
			// Release this target's source_ref rows once no later revision in
			// the same attempt still needs them.
			if n, ok := keyUses[key]; ok {
				n--
				if n <= 0 {
					delete(keyUses, key)
					delete(loaded.refs, key)
					if len(loaded.refs) == 0 {
						loaded.idArena = nil
						loaded.runIDs = nil
						loaded.entityIDs = nil
					}
				} else {
					keyUses[key] = n
				}
			}
			if reason != "" {
				continue
			}
			verified = append(verified, verifiedEntry{canonicalID: entry.RevisionCanonicalID, runID: prep.runID, refIDs: prep.refIDs})
		}
		if attempt == 0 && (mismatch || len(actualTargets) != len(provisional)) {
			// A header omitted or disagreed with its body, or a header-valid
			// revision turned out unusable; reload refs once for the exact
			// body-validated target set so cross-target matching and NULL-key
			// probing match the pre-streaming behavior identically.
			loadedTargets = actualTargets
			loaded, err = textureSourceSetRetireLoadRows(ctx, tx, actualTargets, useDerived, useRevDerived, false, false)
			if err != nil {
				return 0, err
			}
			continue
		}
		break
	}
	var removed int64
	if len(verified) == 0 {
		return 0, nil
	}

	// Stamp each verified revision object one at a time and recompute its
	// content hash (hot in the transaction's page cache from the prepare loop).
	for _, v := range verified {
		obj, found, err := loadTextureSourceSetRetireRevision(ctx, tx, v.canonicalID)
		if err != nil {
			return 0, err
		}
		if !found {
			return 0, fmt.Errorf("texture source set retire: reload verified revision %s: not found", v.canonicalID)
		}
		updated := obj
		updated.Metadata, err = textureSourceSetRetireStampMetadata(obj.Metadata, v.runID)
		if err != nil {
			return 0, fmt.Errorf("texture source set retire: stamp %s: %w", obj.CanonicalID, err)
		}
		updated.ContentHash = objectgraph.ContentHash(updated.ObjectKind, updated.Body, updated.Metadata)
		if _, err := objectgraph.WriteObjectTx(ctx, tx, updated); err != nil {
			return 0, fmt.Errorf("texture source set retire: write revision %s: %w", obj.CanonicalID, err)
		}
		if derived != nil {
			derived.Maintain(ctx, tx, updated.CanonicalID, updated.ObjectKind)
		}
	}

	// Delete every verified surviving source_ref row in bounded chunks,
	// dropping derived keys first in the same transaction. choir.source_entity
	// rows are left untouched (Case B: entity sharing crosses documents, so
	// proving one unreferenced would need a global scan; version 2 readers
	// ignore rows).
	seenDelete := map[string]struct{}{}
	var deleteIDs []string
	for _, v := range verified {
		for _, id := range v.refIDs {
			if _, dup := seenDelete[id]; dup {
				continue
			}
			seenDelete[id] = struct{}{}
			deleteIDs = append(deleteIDs, id)
		}
	}
	sort.Strings(deleteIDs)
	for start := 0; start < len(deleteIDs); start += textureSourceSetRetireCandidateBatch {
		chunk := deleteIDs[start:min(start+textureSourceSetRetireCandidateBatch, len(deleteIDs))]
		if derived != nil {
			derived.DropBatch(ctx, tx, chunk)
		}
		marks := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM og_objects WHERE canonical_id IN (`+marks+`)`, args...)
		if err != nil {
			return 0, fmt.Errorf("texture source set retire: delete refs batch (%d rows): %w", len(chunk), err)
		}
		n, _ := res.RowsAffected()
		removed += n
	}
	if removed > 0 {
		log.Printf("store: texture source set retire: removed %d ref rows (%d revisions, reason=%q)", removed, len(verified), p.Reason)
	}
	return removed, nil
}

// reclaimTextureSourceSetRetireInterim runs one bounded incremental vacuum
// and logs what it returned. It never starts when ctx is already done.
func (s *Store) reclaimTextureSourceSetRetireInterim(ctx context.Context) {
	if s == nil || ctx.Err() != nil {
		return
	}
	freed, err := s.reclaimFreePagesBounded(ctx, textureSourceSetRetireInterimVacuumMaxPages)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("store: incremental vacuum (texture source set retirement): after %d pages: %v", freed, err)
		}
		return
	}
	if freed > 0 {
		log.Printf("store: incremental vacuum (texture source set retirement): %d pages returned", freed)
	}
}

// textureSourceSetRetireCandidate is one distinct revision seen through a
// surviving source_ref row header.
type textureSourceSetRetireCandidate struct {
	target textureRetireTarget
}

// textureSourceSetRetireCandidateSQL is the exact planner candidate page over
// the validated source_ref.doc_id key family: keyset order (key_value,
// canonical_id) through idx_og_key_index_lookup, then a primary-key header
// read of each source_ref row. The plan-shape test EXPLAINs exactly this text.
func textureSourceSetRetireCandidateSQL(afterDoc, afterID string, hasCursor, skipDoc bool, limit int) (string, []any) {
	q := `SELECT k.key_value, h.canonical_id, h.owner_id, h.computer_id,
		       CASE WHEN json_valid(h.metadata) THEN CAST(json_extract(h.metadata, '$.texture_revision_id') AS TEXT) END
		FROM og_key_index k INDEXED BY idx_og_key_index_lookup
		CROSS JOIN og_objects h ON h.canonical_id = k.canonical_id
		WHERE k.key_name = ? AND k.derive_ok = 1 AND k.key_value IS NOT NULL
		  AND h.object_kind = 'choir.source_ref'`
	args := []any{objectgraph.KeySourceRefDocID}
	if hasCursor && skipDoc {
		q += ` AND k.key_value > ?`
		args = append(args, afterDoc)
	} else if hasCursor {
		q += ` AND (k.key_value, k.canonical_id) > (?, ?)`
		args = append(args, afterDoc, afterID)
	}
	q += ` ORDER BY k.key_value ASC, k.canonical_id ASC LIMIT ?`
	args = append(args, limit)
	return q, args
}

func (s *Store) textureSourceSetRetireDerivedKeysValidated() bool {
	d := s.derivedKeys()
	return d != nil && d.Validated(objectgraph.KeySourceRefDocID)
}

func (s *Store) textureSourceSetRetireRevKeysValidated() bool {
	d := s.derivedKeys()
	return d != nil && d.Validated(objectgraph.KeySourceRefRevisionID)
}

// textureSourceSetRetireFindCandidatesDerived walks the source_ref.doc_id key
// index with a persisted (key_value, canonical_id) cursor (or skip-doc cursor
// after an oversized document when source_ref.texture_revision_id is not
// available), grouping by document and collecting up to limit distinct
// non-spared revision targets from at most maxDocs distinct documents.
//
// When source_ref.texture_revision_id is validated and clean (no NULL/bad rev
// keys), documents exceeding textureSourceSetRetireMaxDocRefs are NOT skipped;
// instead, their revisions are admitted in bounded revision batches budgeted
// per revision against textureSourceSetRetireMaxRevRefs (single revisions above
// the cap are spared individually as rev_too_large) and cumulatively against
// textureSourceSetRetireMaxRefsPerPass. Total candidate key rows scanned in
// one pass are bounded by textureSourceSetRetireMaxCandidateScanRows so an
// all-spared large document never stalls a pass.
func (s *Store) textureSourceSetRetireFindCandidatesDerived(ctx context.Context, limit, maxDocs int, spared map[string]struct{}) (found []textureSourceSetRetireCandidate, oversizedDocs, oversizedRevs int, atEnd bool, err error) {
	if limit <= 0 {
		return nil, 0, 0, false, nil
	}
	if spared == nil {
		spared = map[string]struct{}{}
	}
	db := s.retireReader()
	revIndexValidated := s.textureSourceSetRetireRevKeysValidated()
	revAllUnsafe := !revIndexValidated
	var revUnsafeDocs map[string]bool
	if revIndexValidated {
		var probeErr error
		revAllUnsafe, revUnsafeDocs, probeErr = textureSourceSetRetireLoadUnsafeRevDocs(ctx, db)
		if probeErr != nil {
			return nil, 0, 0, false, probeErr
		}
	}
	seen := map[string]bool{}
	docsTouched := map[string]bool{}
	docChecked := map[string]bool{}
	docLarge := map[string]bool{}
	passRefs := 0
	scannedRows := 0
	maxScanRows := textureSourceSetRetireMaxCandidateScanRows
	var out []textureSourceSetRetireCandidate
	cursorDoc, cursorID, cursorSkipDoc, cursorOK := s.textureSourceSetRetire.cursor()
	prevDoc, prevID, prevSkip, prevOK := cursorDoc, cursorID, cursorSkipDoc, cursorOK
	countQuery, countBaseArgs := textureSourceSetRetireDocRefCountSQL()
	revCountQuery, revCountBaseArgs := textureSourceSetRetireRevRefCountSQL()
	restorePrevCursor := func() {
		if prevOK {
			if prevSkip {
				s.textureSourceSetRetire.setCursorSkipDoc(prevDoc)
			} else {
				s.textureSourceSetRetire.setCursor(prevDoc, prevID)
			}
		} else {
			s.textureSourceSetRetire.clearCursor()
		}
	}
	for len(out) < limit && (maxDocs <= 0 || len(docsTouched) < maxDocs) {
		if err := ctx.Err(); err != nil {
			return nil, oversizedDocs, oversizedRevs, false, err
		}
		want := limit - len(out)
		if want < 32 {
			want = 32
		}
		if want > textureSourceSetRetireCandidatePage {
			want = textureSourceSetRetireCandidatePage
		}
		if maxScanRows > 0 {
			remainingScan := maxScanRows - scannedRows
			if remainingScan <= 0 {
				break
			}
			if want > remainingScan {
				want = remainingScan
			}
		}
		query, args := textureSourceSetRetireCandidateSQL(cursorDoc, cursorID, cursorOK, cursorSkipDoc, want)
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, oversizedDocs, oversizedRevs, false, fmt.Errorf("texture source set retire: scan candidates: %w", err)
		}
		type rawCandidate struct {
			keyDoc, id, owner, computer, revID sql.NullString
		}
		var page []rawCandidate
		for rows.Next() {
			var r rawCandidate
			if err := rows.Scan(&r.keyDoc, &r.id, &r.owner, &r.computer, &r.revID); err != nil {
				rows.Close()
				return nil, oversizedDocs, oversizedRevs, false, err
			}
			page = append(page, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, oversizedDocs, oversizedRevs, false, err
		}
		if err := rows.Close(); err != nil {
			return nil, oversizedDocs, oversizedRevs, false, err
		}
		if textureRetireScanHook != nil {
			textureRetireScanHook("candidates", len(page))
		}
		if len(page) == 0 {
			s.textureSourceSetRetire.clearCursor()
			atEnd = true
			break
		}
		scannedRows += len(page)
		stop := false
		jumped := false
		lastDoc, lastID := "", ""
		for _, r := range page {
			if !r.id.Valid {
				continue
			}
			doc := ""
			if r.keyDoc.Valid {
				doc = r.keyDoc.String
				if !docChecked[doc] {
					docChecked[doc] = true
					if textureSourceSetRetireMaxDocRefs > 0 || textureSourceSetRetireMaxRefsPerPass > 0 {
						countLimit := max(textureSourceSetRetireMaxDocRefs, textureSourceSetRetireMaxRefsPerPass) + 1
						var count int
						if err := db.QueryRowContext(ctx, countQuery, countBaseArgs[0], doc, countLimit).Scan(&count); err != nil {
							return nil, oversizedDocs, oversizedRevs, false, fmt.Errorf("texture source set retire: count doc refs: %w", err)
						}
						if textureSourceSetRetireMaxDocRefs > 0 && count > textureSourceSetRetireMaxDocRefs {
							if revAllUnsafe || revUnsafeDocs[doc] {
								docsTouched[doc] = true
								oversizedDocs++
								s.textureSourceSetRetire.setCursorSkipDoc(doc)
								cursorDoc, cursorID, cursorSkipDoc, cursorOK = doc, "", true, true
								prevDoc, prevID, prevSkip, prevOK = doc, "", true, true
								jumped = true
								if maxDocs > 0 && len(docsTouched) >= maxDocs {
									stop = true
								}
								break
							}
							docLarge[doc] = true
						} else if textureSourceSetRetireMaxRefsPerPass > 0 && len(out) > 0 && passRefs+count > textureSourceSetRetireMaxRefsPerPass {
							restorePrevCursor()
							return out, oversizedDocs, oversizedRevs, false, nil
						} else {
							passRefs += count
						}
					}
				}
				lastDoc = doc
				docsTouched[doc] = true
			}
			lastID = r.id.String
			if r.owner.Valid && r.computer.Valid && r.revID.Valid {
				ownerID := strings.TrimSpace(r.owner.String)
				computerID := strings.TrimSpace(r.computer.String)
				revisionID := strings.TrimSpace(r.revID.String)
				if ownerID != "" && computerID != "" && revisionID != "" && revisionID == r.revID.String {
					if canonicalID, err := lifecycleCanonicalID(ogKindTexRev, ownerID, computerID, revisionID); err == nil {
						key := ownerID + "\x00" + computerID + "\x00" + revisionID
						if !seen[key] {
							if _, skip := spared[canonicalID]; !skip {
								admit := true
								if docLarge[doc] {
									if !textureSourceSetRetireRevIndexable(revisionID) {
										// Cannot index >=255-rune revision_id via
										// source_ref.texture_revision_id without
										// falling back to a full doc scan.
										oversizedRevs++
										s.textureSourceSetRetire.add(canonicalID)
										spared[canonicalID] = struct{}{}
										admit = false
									} else if textureSourceSetRetireMaxRevRefs > 0 || textureSourceSetRetireMaxRefsPerPass > 0 {
										revCountLimit := max(textureSourceSetRetireMaxRevRefs, textureSourceSetRetireMaxRefsPerPass) + 1
										var revCount int
										if err := db.QueryRowContext(ctx, revCountQuery, revCountBaseArgs[0], revisionID, revCountLimit).Scan(&revCount); err != nil {
											return nil, oversizedDocs, oversizedRevs, false, fmt.Errorf("texture source set retire: count rev refs: %w", err)
										}
										if textureSourceSetRetireMaxRevRefs > 0 && revCount > textureSourceSetRetireMaxRevRefs {
											oversizedRevs++
											s.textureSourceSetRetire.add(canonicalID)
											spared[canonicalID] = struct{}{}
											admit = false
										} else if textureSourceSetRetireMaxRefsPerPass > 0 && len(out) > 0 && passRefs+revCount > textureSourceSetRetireMaxRefsPerPass {
											restorePrevCursor()
											return out, oversizedDocs, oversizedRevs, false, nil
										} else {
											passRefs += revCount
										}
									}
								}
								if admit {
									seen[key] = true
									out = append(out, textureSourceSetRetireCandidate{target: textureRetireTarget{
										Scope:      textureRetireScope{OwnerID: ownerID, ComputerID: computerID},
										RevisionID: revisionID, CanonicalID: canonicalID,
									}})
								}
							}
						}
					}
				}
			}
			prevDoc, prevID, prevSkip, prevOK = lastDoc, lastID, false, true
			if len(out) >= limit || (maxDocs > 0 && len(docsTouched) >= maxDocs) {
				stop = true
				break
			}
		}
		if jumped {
			if stop {
				break
			}
			continue
		}
		exhausted := len(page) < want
		if !stop && !exhausted && maxScanRows > 0 && scannedRows >= maxScanRows {
			stop = true
		}
		if stop {
			s.textureSourceSetRetire.setCursor(lastDoc, lastID)
			break
		}
		if exhausted {
			s.textureSourceSetRetire.clearCursor()
			atEnd = true
			break
		}
		s.textureSourceSetRetire.setCursor(lastDoc, lastID)
		cursorDoc, cursorID, cursorSkipDoc, cursorOK = lastDoc, lastID, false, true
	}
	return out, oversizedDocs, oversizedRevs, atEnd, nil
}

// textureSourceSetRetireFindCandidates walks the validated source_ref.doc_id
// key index. The live planner never runs the legacy kind scan: an unvalidated
// family leaves retirement idle until validation finishes.
func (s *Store) textureSourceSetRetireFindCandidates(ctx context.Context, limit, maxDocs int, spared map[string]struct{}) (found []textureSourceSetRetireCandidate, oversizedDocs, oversizedRevs int, atEnd bool, err error) {
	if !s.textureSourceSetRetireDerivedKeysValidated() {
		return nil, 0, 0, false, nil
	}
	return s.textureSourceSetRetireFindCandidatesDerived(ctx, limit, maxDocs, spared)
}

type textureSourceSetRetirePlanned struct {
	entry    computerevent.TextureSourceSetRetireEntry
	docKey   string
	refCount int
}

type textureRetireComponent struct {
	targets []textureRetireTarget
	cands   []textureSourceSetRetireCandidate
}

// partitionTextureRetireTargets partitions targets into connected components
// across shared DocID or RevisionID values. Disjoint documents stream one at a
// time and drop their ref arenas between components, while targets in
// different documents that share a RevisionID stay together so cross-target
// byRev ambiguity spares all of them deterministically.
func partitionTextureRetireTargets(targets []textureRetireTarget, candidates []textureSourceSetRetireCandidate) ([]textureRetireComponent, []textureSourceSetRetireCandidate) {
	n := len(targets)
	if n == 0 {
		return nil, append([]textureSourceSetRetireCandidate(nil), candidates...)
	}
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra != rb {
			if ra < rb {
				parent[rb] = ra
			} else {
				parent[ra] = rb
			}
		}
	}
	firstByDoc := make(map[string]int, n)
	firstByRev := make(map[string]int, n)
	cidToIdx := make(map[string]int, n)
	for i, t := range targets {
		if t.DocID != "" {
			if j, ok := firstByDoc[t.DocID]; ok {
				union(i, j)
			} else {
				firstByDoc[t.DocID] = i
			}
		}
		if t.RevisionID != "" {
			if j, ok := firstByRev[t.RevisionID]; ok {
				union(i, j)
			} else {
				firstByRev[t.RevisionID] = i
			}
		}
		if _, exists := cidToIdx[t.CanonicalID]; !exists {
			cidToIdx[t.CanonicalID] = i
		}
	}
	rootToComp := map[int]int{}
	var comps []textureRetireComponent
	for i, t := range targets {
		root := find(i)
		ci, ok := rootToComp[root]
		if !ok {
			ci = len(comps)
			rootToComp[root] = ci
			comps = append(comps, textureRetireComponent{})
		}
		comps[ci].targets = append(comps[ci].targets, t)
	}
	var untargeted []textureSourceSetRetireCandidate
	for _, c := range candidates {
		if ti, ok := cidToIdx[c.target.CanonicalID]; ok {
			ci := rootToComp[find(ti)]
			comps[ci].cands = append(comps[ci].cands, c)
		} else {
			untargeted = append(untargeted, c)
		}
	}
	for i := range comps {
		sort.Slice(comps[i].targets, func(a, b int) bool {
			if comps[i].targets[a].DocID != comps[i].targets[b].DocID {
				return comps[i].targets[a].DocID < comps[i].targets[b].DocID
			}
			return comps[i].targets[a].CanonicalID < comps[i].targets[b].CanonicalID
		})
	}
	sort.Slice(comps, func(i, j int) bool {
		ti, tj := comps[i].targets[0], comps[j].targets[0]
		if ti.DocID != tj.DocID {
			return ti.DocID < tj.DocID
		}
		return ti.CanonicalID < tj.CanonicalID
	})
	return comps, untargeted
}

// textureSourceSetRetirePlan verifies candidate targets on the read pool and
// returns the eligible entries in ascending canonical-id order, plus the
// candidates to record as spared. The eligible list may be empty.
func (s *Store) textureSourceSetRetirePlan(ctx context.Context, candidates []textureSourceSetRetireCandidate) ([]textureSourceSetRetirePlanned, []textureRetireSpared, error) {
	if len(candidates) == 0 {
		return nil, nil, nil
	}
	db := s.retireReader()
	useDerived := s.textureSourceSetRetireDerivedKeysValidated()
	useRevDerived := useDerived && s.textureSourceSetRetireRevKeysValidated()
	revAllUnsafe := !useRevDerived
	var revUnsafeDocs map[string]bool
	loadRef := func(id string) (TextureSourceRefGraphRecord, bool, error) {
		return loadTextureSourceSetRetireRefByID(ctx, db, id)
	}
	if useDerived {
		found, err := textureSourceSetRetireProbeUnsafeDocKeys(ctx, db)
		if err != nil {
			return nil, nil, err
		}
		if found {
			var spared []textureRetireSpared
			for _, c := range candidates {
				cid := c.target.CanonicalID
				obj, okFound, err := loadTextureSourceSetRetireRevision(ctx, db, cid)
				if err != nil {
					return nil, nil, err
				}
				if !okFound {
					spared = append(spared, textureRetireSpared{cid, textureRetireSpareRevisionUnusable})
					continue
				}
				_, rev, ok := textureSourceSetRetireTargetOf(obj)
				if !ok {
					spared = append(spared, textureRetireSpared{cid, textureRetireSpareRevisionUnusable})
					continue
				}
				_, reason := textureSourceSetRetirePrepare(obj, rev, nil, nil, errTextureRetireNullDocKey, nil, true, loadRef)
				spared = append(spared, textureRetireSpared{cid, reason})
			}
			return nil, spared, nil
		}
		if useRevDerived {
			var revErr error
			revAllUnsafe, revUnsafeDocs, revErr = textureSourceSetRetireLoadUnsafeRevDocs(ctx, db)
			if revErr != nil {
				return nil, nil, revErr
			}
			if revAllUnsafe {
				useRevDerived = false
			}
		}
	}

	canonicalIDs := make([]string, len(candidates))
	for i, c := range candidates {
		canonicalIDs[i] = c.target.CanonicalID
	}
	targets, provisional, err := resolveTextureSourceSetRetireTargets(ctx, db, canonicalIDs)
	if err != nil {
		return nil, nil, err
	}

	var eligible []textureSourceSetRetirePlanned
	var spared []textureRetireSpared
	runAttempt := func(attemptTargets []textureRetireTarget, attempt int) ([]textureRetireTarget, bool, error) {
		eligible = nil
		spared = nil
		var entitySpared []textureRetireSpared
		var actualTargets []textureRetireTarget
		mismatch := false
		var comps []textureRetireComponent
		var untargeted []textureSourceSetRetireCandidate
		if useDerived {
			comps, untargeted = partitionTextureRetireTargets(attemptTargets, candidates)
		} else {
			comps = []textureRetireComponent{{targets: attemptTargets, cands: candidates}}
		}
		processCandidate := func(c textureSourceSetRetireCandidate, loaded *textureRetireRows, keyUses map[string]int, haveLoaded bool) error {
			cid := c.target.CanonicalID
			obj, found, err := loadTextureSourceSetRetireRevision(ctx, db, cid)
			if err != nil {
				return err
			}
			if !found {
				spared = append(spared, textureRetireSpared{cid, textureRetireSpareRevisionUnusable})
				return nil
			}
			target, rev, ok := textureSourceSetRetireTargetOf(obj)
			if !ok {
				spared = append(spared, textureRetireSpared{cid, textureRetireSpareRevisionUnusable})
				return nil
			}
			actualTargets = append(actualTargets, target)
			if attempt == 0 {
				if prev, had := provisional[cid]; !had || prev != target {
					mismatch = true
				}
				if mismatch {
					return nil
				}
			}
			if !haveLoaded {
				return nil
			}
			key := target.key()
			badDoc := loaded.badDocs[target.Scope.key()+"\x00"+target.DocID]
			prep, reason := textureSourceSetRetirePrepare(obj, rev, loaded, loaded.refs[key], badDoc, nil, true, loadRef)
			obj, rev = objectgraph.Object{}, types.Revision{}
			if textureRetireAfterPrepareHook != nil {
				textureRetireAfterPrepareHook("plan")
			}
			prepared := reason == ""
			if prepared {
				revEntities, err := textureSourceSetRetireLoadEntities(ctx, db, []textureRetireEntityRequest{{
					targetKey: key, scope: target.Scope, ids: prep.entityIDs,
				}})
				if err != nil {
					return err
				}
				reason = prep.verifyEntities(revEntities[key])
				prep.expectedEntities = nil
				prep.entityIDs = nil
				revEntities = nil
				if textureRetireAfterVerifyHook != nil {
					textureRetireAfterVerifyHook("plan_verify")
				}
			}
			// Release this target's source_ref rows once no later revision in
			// the same component still needs them.
			if n, ok := keyUses[key]; ok {
				n--
				if n <= 0 {
					delete(keyUses, key)
					delete(loaded.refs, key)
				} else {
					keyUses[key] = n
				}
			}
			if !prepared {
				spared = append(spared, textureRetireSpared{cid, reason})
				return nil
			}
			if reason != "" {
				entitySpared = append(entitySpared, textureRetireSpared{cid, reason})
				return nil
			}
			if textureSourceSetRetireMaxRevRefs > 0 && len(prep.refIDs) > textureSourceSetRetireMaxRevRefs {
				spared = append(spared, textureRetireSpared{cid, textureRetireSpareRevTooLarge})
				return nil
			}
			eligible = append(eligible, textureSourceSetRetirePlanned{
				entry: computerevent.TextureSourceSetRetireEntry{
					RevisionCanonicalID: target.CanonicalID, RunID: prep.runID,
				},
				docKey:   target.Scope.key() + "\x00" + target.DocID,
				refCount: len(prep.refIDs),
			})
			return nil
		}

		for _, c := range untargeted {
			if err := processCandidate(c, nil, nil, false); err != nil {
				return nil, false, err
			}
		}
		for _, comp := range comps {
			if attempt == 0 && mismatch {
				for _, c := range comp.cands {
					if err := processCandidate(c, nil, nil, false); err != nil {
						return nil, false, err
					}
				}
				continue
			}
			compUseRev := useRevDerived
			if compUseRev && len(revUnsafeDocs) > 0 {
				for _, t := range comp.targets {
					if revUnsafeDocs[t.DocID] {
						compUseRev = false
						break
					}
				}
			}
			loaded, err := textureSourceSetRetireLoadRows(ctx, db, comp.targets, useDerived, compUseRev, useDerived, compUseRev)
			if err != nil {
				return nil, false, err
			}
			keyUses := make(map[string]int, len(comp.targets))
			for _, t := range comp.targets {
				keyUses[t.key()]++
			}
			for _, c := range comp.cands {
				if err := processCandidate(c, &loaded, keyUses, true); err != nil {
					return nil, false, err
				}
			}
			loaded = textureRetireRows{}
		}
		spared = append(spared, entitySpared...)
		return actualTargets, mismatch, nil
	}

	actualTargets, mismatch, err := runAttempt(targets, 0)
	if err != nil {
		return nil, nil, err
	}
	if mismatch || len(actualTargets) != len(provisional) {
		// A header omitted or disagreed with its body, or a header-valid
		// revision turned out unusable; reload refs once per body-validated
		// connected component so cross-target matching matches identically.
		if _, _, err := runAttempt(actualTargets, 1); err != nil {
			return nil, nil, err
		}
	}
	sort.Slice(eligible, func(i, j int) bool {
		return eligible[i].entry.RevisionCanonicalID < eligible[j].entry.RevisionCanonicalID
	})
	return eligible, spared, nil
}

// RetireTextureSourceSets runs one pass that scans up to
// textureSourceSetRetireRevisionsPerOp * textureSourceSetRetireMaxOps revisions
// across up to textureSourceSetRetireDocumentsPerPass distinct raw document
// IDs and appends ProjectionOpTextureSourceSetRetire ops of at most
// textureSourceSetRetireRevisionsPerOp verified revisions from at most
// textureSourceSetRetireDocumentsPerOp documents each. It returns the ops
// appended. A store with no bound projection tape retires nothing (a delete
// outside the tape would break replay). Spared revisions are remembered in a
// bounded in-process set and the candidate cursor advances across passes so a
// spared revision or document is not re-scanned from the front every time.
func (s *Store) RetireTextureSourceSets(ctx context.Context, now time.Time) (int, error) {
	pass, err := s.retireTextureSourceSetsPass(ctx)
	return pass.ops, err
}

// textureSourceSetRetirePass is what one pass did. stop, when set, is the fixed
// word for why another pass now has nothing to look at: the scan reached the
// end of the index, or no revision can be judged in the store's present state.
type textureSourceSetRetirePass struct {
	ops, revisions, scanned int
	slowestOp               time.Duration
	spared                  map[textureRetireSpareReason]int
	stop                    string
}

func (s *Store) retireTextureSourceSetsPass(ctx context.Context) (pass textureSourceSetRetirePass, err error) {
	if s == nil || s.projectionTape == nil {
		pass.stop = "no_tape"
		return pass, nil
	}
	pass.spared = map[textureRetireSpareReason]int{}
	if !s.textureSourceSetRetireDerivedKeysValidated() {
		pass.stop = string(textureRetireSpareKeysNotValidated)
		pass.spared[textureRetireSpareKeysNotValidated]++
		return pass, nil
	}
	perOp := textureSourceSetRetireRevisionsPerOp
	if perOp <= 0 {
		perOp = 1
	}
	if perOp > computerevent.TextureSourceSetRetireMaxRevisions {
		perOp = computerevent.TextureSourceSetRetireMaxRevisions
	}
	maxOps := textureSourceSetRetireMaxOps
	if maxOps <= 0 {
		maxOps = 1
	}
	docsPerOp := textureSourceSetRetireDocumentsPerOp
	if docsPerOp <= 0 {
		docsPerOp = 1
	}
	docsPerPass := textureSourceSetRetireDocumentsPerPass
	if docsPerPass <= 0 {
		docsPerPass = docsPerOp * maxOps
	}
	if docsPerPass < docsPerOp {
		docsPerPass = docsPerOp
	}
	spared := s.textureSourceSetRetire.snapshot()
	candidates, oversizedDocs, oversizedRevs, atEnd, err := s.textureSourceSetRetireFindCandidates(ctx, perOp*maxOps, docsPerPass, spared)
	if err != nil {
		return pass, err
	}
	if oversizedDocs > 0 {
		pass.spared[textureRetireSpareDocTooLarge] += oversizedDocs
	}
	if oversizedRevs > 0 {
		pass.spared[textureRetireSpareRevTooLarge] += oversizedRevs
	}
	planned, newlySpared, err := s.textureSourceSetRetirePlan(ctx, candidates)
	if err != nil {
		return pass, err
	}
	if atEnd {
		pass.stop = "end"
	}
	pass.scanned = len(candidates)
	for _, sp := range newlySpared {
		s.textureSourceSetRetire.add(sp.canonicalID)
		pass.spared[sp.reason]++
	}
	if pass.spared[textureRetireSpareNullDocKey] > 0 {
		// One ref without a document key spares every revision until it is
		// repaired, so more passes would only repeat the refusal.
		pass.stop = string(textureRetireSpareNullDocKey)
	}

	defer func() {
		if pass.ops > 0 {
			s.reclaimTextureSourceSetRetireInterim(ctx)
		}
	}()
	// Group verified entries by document BEFORE packing ops, so interleaved
	// canonical ids do not cut each op down to a handful of revisions; pack
	// up to perOp revisions (and textureSourceSetRetireMaxRefsPerOp refs,
	// always at least one revision) from at most docsPerOp documents, then
	// sort each op's revisions into the strictly ascending order Validate
	// requires.
	byDoc := map[string][]textureSourceSetRetirePlanned{}
	var docOrder []string
	for _, p := range planned {
		if _, ok := byDoc[p.docKey]; !ok {
			docOrder = append(docOrder, p.docKey)
		}
		byDoc[p.docKey] = append(byDoc[p.docKey], p)
	}
	sort.Strings(docOrder)
	for _, dk := range docOrder {
		entries := byDoc[dk]
		sort.Slice(entries, func(i, j int) bool {
			return entries[i].entry.RevisionCanonicalID < entries[j].entry.RevisionCanonicalID
		})
		byDoc[dk] = entries
	}
	docIdx := 0
	maxRefsOp := textureSourceSetRetireMaxRefsPerOp
	// Every verified revision is appended here, because the scan has already
	// moved past it. Candidate discovery bounds distinct raw document IDs at
	// docsPerPass and total revisions at perOp*maxOps, while packing groups by
	// scoped (owner, computer, doc_id) key (so multi-scope stores can emit more
	// than docsPerPass single-doc ops, bounded above by perOp*maxOps). Each op
	// holds at most docsPerOp documents, perOp revisions and maxRefsOp refs
	// (always at least one revision) and is its own transaction with a rest
	// after it.
	for docIdx < len(docOrder) {
		if err := ctx.Err(); err != nil {
			return pass, err
		}
		chunk := make([]computerevent.TextureSourceSetRetireEntry, 0, perOp)
		chunkRefs := 0
		docsInOp := 0
		for docIdx < len(docOrder) && len(chunk) < perOp && docsInOp < docsPerOp {
			dk := docOrder[docIdx]
			entries := byDoc[dk]
			if len(entries) == 0 {
				docIdx++
				continue
			}
			taken := 0
			for taken < len(entries) && len(chunk) < perOp {
				if maxRefsOp > 0 && len(chunk) > 0 && chunkRefs+entries[taken].refCount > maxRefsOp {
					break
				}
				chunk = append(chunk, entries[taken].entry)
				chunkRefs += entries[taken].refCount
				taken++
			}
			if taken == 0 {
				break
			}
			if taken == len(entries) {
				docIdx++
			} else {
				byDoc[dk] = entries[taken:]
			}
			docsInOp++
		}
		if len(chunk) == 0 {
			break
		}
		sort.Slice(chunk, func(i, j int) bool {
			return chunk[i].RevisionCanonicalID < chunk[j].RevisionCanonicalID
		})
		p := computerevent.TextureSourceSetRetireProjection{
			Revisions: chunk,
			Reason:    "texture source set retirement: verified derivable historical rows",

			AcceptEarlierRowTimes: true,
		}
		if err := p.Validate(); err != nil {
			return pass, err
		}
		body, err := json.Marshal(p)
		if err != nil {
			return pass, err
		}
		opStart := time.Now()
		if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
			Kind: computerevent.ProjectionOpTextureSourceSetRetire, Body: body,
		}}); err != nil {
			return pass, err
		}
		pass.ops++
		pass.revisions += len(chunk)
		pass.slowestOp = max(pass.slowestOp, time.Since(opStart))
		if ctx.Err() == nil && textureSourceSetRetireReclaimEveryOps > 0 && pass.ops%textureSourceSetRetireReclaimEveryOps == 0 {
			s.reclaimTextureSourceSetRetireInterim(ctx)
		}
		rest := max(telemetryRetireChunkPause, time.Duration(telemetryRetireRest*float64(time.Since(opStart))))
		select {
		case <-ctx.Done():
			return pass, ctx.Err()
		case <-time.After(rest):
		}
	}
	if pass.ops > 0 {
		log.Printf("store: texture source set retirement: %d ops appended (%d revisions), slowest op %s", pass.ops, pass.revisions, pass.slowestOp.Round(time.Millisecond))
	}
	return pass, nil
}

// RetireTextureSourceSetsBacklog drains the source-set backlog in bounded
// passes until the candidate scan reaches the end of its index, ready says no,
// a cap is reached or ctx ends. A pass that retires nothing is not the end: it
// saw 500 revisions of the backlog, and the ones after them may qualify. Only
// textureSourceSetRetireBarrenPasses of them in a row end the wake, so a store
// whose revisions are all spared is not read whole every day. Each pass keeps
// its ops small, and the rest between passes is at least as long as the pass,
// so the scan never takes more than half of the reader's time. What stopped the
// drain and why revisions were spared are logged, as fixed words.
func (s *Store) RetireTextureSourceSetsBacklog(ctx context.Context, now time.Time, gap time.Duration, ready func() bool) (ops, passes int, err error) {
	if s == nil {
		return 0, 0, nil
	}
	_ = now
	scanned, revisions, barren := 0, 0, 0
	spared := map[textureRetireSpareReason]int{}
	stopped := "error"
	defer func() {
		log.Printf("store: texture source set retirement: drain stopped=%s passes=%d scanned=%d retired=%d spared=%s",
			stopped, passes, scanned, revisions, formatTextureRetireSpared(spared))
	}()
	for {
		start := time.Now()
		pass, err := s.retireTextureSourceSetsPass(ctx)
		passes++
		ops += pass.ops
		scanned += pass.scanned
		revisions += pass.revisions
		for reason, n := range pass.spared {
			spared[reason] += n
		}
		if ctx.Err() == nil && pass.ops > 0 {
			s.reclaimTextureSourceSetRetireInterim(ctx)
		}
		if ctx.Err() != nil {
			stopped = "canceled"
		}
		if err != nil {
			return ops, passes, err
		}
		if ctx.Err() != nil {
			return ops, passes, ctx.Err()
		}
		if pass.ops > 0 {
			barren = 0
		} else {
			barren++
		}
		switch {
		case pass.stop != "":
			stopped = pass.stop
			return ops, passes, nil
		case barren >= textureSourceSetRetireBarrenPasses:
			stopped = "barren"
			return ops, passes, nil
		case passes >= textureSourceSetRetireWakeMaxPasses:
			stopped = "cap"
			return ops, passes, nil
		case ready != nil && !ready():
			stopped = "not_ready"
			return ops, passes, nil
		}
		select {
		case <-ctx.Done():
			stopped = "canceled"
			return ops, passes, ctx.Err()
		case <-time.After(max(gap, time.Since(start))):
		}
		// Re-check after the yield: a deferred wake, outage or shutdown
		// during the gap must not start another pass.
		if err := ctx.Err(); err != nil {
			stopped = "canceled"
			return ops, passes, err
		}
		if ready != nil && !ready() {
			stopped = "not_ready"
			return ops, passes, nil
		}
	}
}
