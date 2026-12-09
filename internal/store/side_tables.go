package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The derived side tables of the paper redesign (ST5; SPINE.v3 7, 13.10 V1,
// V6, V7, 13.11 X4, 13.12 Y2, Y3, Y6). They hold what the commitment records
// say, folded for reads that must not scan the tape:
//
//	og_node_index        one row per (forecast record, node key)
//	og_desk_tree         one row per desk address (opening, reparent, retire)
//	og_trust_sums        trust rows, the raw_share slice, the difference slice
//	og_commitment_links  one row per (target, resolve record): ST21
//	og_capture_graphed   one row per graphed capture: V1
//
// None of it is state. Every table is created empty at open, folded in the
// transaction that writes the commitment record (the objectgraph hook in
// Maintain, reached by the live write, the projector and its replay alike),
// and rebuilt by RebuildSideTables from og_objects in global commit order
// (obj_id, V7): never inbox seq order. A fold failure, a dropped record, or a
// writer that cannot read withdraws the tables: the readers fall back to the
// scan they replace (the correctness guard, not a switch) and the next
// rebuild restores them. The tables are trusted at open only through a mark
// bound to the projection head (og_side_marks), as og_key_index's families
// are; an older binary's writes move the head without stamping, so a revert
// and a roll forward end in a rebuild, never in a stale read.
//
// The fold of one record is a function of the record and the rows already
// written, applied in ascending commit order. Re-applying a record is a no-op:
// every fold is guarded by what its own first application wrote (a new link
// row, a new node row, a newer commit sequence on the row it would replace).
//
// Dormancy: today's records carry none of the typed forecast fields or the
// notice kinds that fill the tables, so they produce rows only in
// og_commitment_links (a resolve links its targets), which the resolve
// lookup (mechanicalResolveForReport) reads.

const (
	sideMarkName       = "fold"
	sideMarkGeneration = 1
	// sideFoldRules names the fold rules below. Change it when a rule
	// changes, so a mark written under the old rules is never trusted.
	sideFoldRules = "st5.v1"
)

const sideTablesDDL = `
CREATE TABLE IF NOT EXISTS og_node_index (
	owner_id      TEXT    NOT NULL,
	computer_id   TEXT    NOT NULL,
	canonical_id  TEXT    NOT NULL,
	node_key      TEXT    NOT NULL,
	node_set      TEXT    NOT NULL,
	author_desk   TEXT    NOT NULL,
	forecast_kind TEXT    NOT NULL,
	horizon       TEXT    NOT NULL DEFAULT '',
	horizon_end   INTEGER NOT NULL DEFAULT 0,
	open          INTEGER NOT NULL DEFAULT 1,
	superseded_by TEXT    NOT NULL DEFAULT '',
	matched       INTEGER NOT NULL DEFAULT 0,
	committed     INTEGER NOT NULL,
	commit_seq    INTEGER NOT NULL,
	PRIMARY KEY (owner_id, computer_id, canonical_id, node_key)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS og_node_index_match ON og_node_index (owner_id, computer_id, node_key, canonical_id)
	WHERE open = 1 AND forecast_kind IN ('prominence', 'child', 'commitment', 'delegation_forecast', 'read');
CREATE INDEX IF NOT EXISTS og_node_index_head ON og_node_index (owner_id, computer_id, author_desk, node_set, forecast_kind, horizon)
	WHERE open = 1 AND superseded_by = '';
CREATE INDEX IF NOT EXISTS og_node_index_due ON og_node_index (owner_id, computer_id, horizon_end)
	WHERE open = 1;
CREATE INDEX IF NOT EXISTS og_node_index_author ON og_node_index (owner_id, computer_id, author_desk)
	WHERE open = 1;
CREATE INDEX IF NOT EXISTS og_node_index_unmatched ON og_node_index (owner_id, computer_id, committed)
	WHERE forecast_kind = 'collision' AND matched = 0;
CREATE INDEX IF NOT EXISTS og_node_index_record ON og_node_index (canonical_id);

CREATE TABLE IF NOT EXISTS og_desk_tree (
	owner_id    TEXT    NOT NULL,
	computer_id TEXT    NOT NULL,
	address     TEXT    NOT NULL,
	parent      TEXT    NOT NULL DEFAULT '',
	kind        TEXT    NOT NULL DEFAULT '',
	topic_keys  TEXT    NOT NULL DEFAULT '',
	open        INTEGER NOT NULL DEFAULT 1,
	last_seq    INTEGER NOT NULL DEFAULT 0,
	commit_seq  INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (owner_id, computer_id, address)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS og_trust_sums (
	owner_id    TEXT NOT NULL,
	computer_id TEXT NOT NULL,
	slice       TEXT NOT NULL,
	k1          TEXT NOT NULL DEFAULT '',
	k2          TEXT NOT NULL DEFAULT '',
	k3          TEXT NOT NULL DEFAULT '',
	k4          TEXT NOT NULL DEFAULT '',
	sum         REAL    NOT NULL DEFAULT 0,
	n           INTEGER NOT NULL DEFAULT 0,
	used_total  INTEGER NOT NULL DEFAULT 0,
	raw_total   INTEGER NOT NULL DEFAULT 0,
	newest_seq        INTEGER NOT NULL DEFAULT 0,
	newest_record     TEXT    NOT NULL DEFAULT '',
	newest_accuracy   REAL,
	newest_accuracy_n INTEGER NOT NULL DEFAULT 0,
	newest_difference REAL,
	newest_difference_n INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (owner_id, computer_id, slice, k1, k2, k3, k4)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS og_commitment_links (
	owner_id     TEXT NOT NULL,
	computer_id  TEXT NOT NULL,
	target_id    TEXT NOT NULL,
	canonical_id TEXT NOT NULL,
	PRIMARY KEY (owner_id, computer_id, target_id, canonical_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS og_commitment_links_record ON og_commitment_links (canonical_id);

CREATE TABLE IF NOT EXISTS og_capture_graphed (
	owner_id          TEXT    NOT NULL,
	computer_id       TEXT    NOT NULL,
	capture_id        TEXT    NOT NULL,
	graphed_record_id TEXT    NOT NULL,
	unreadable        INTEGER NOT NULL DEFAULT 0,
	commit_seq        INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (owner_id, computer_id, capture_id)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS og_side_marks (
	name       TEXT     NOT NULL PRIMARY KEY,
	identity   TEXT     NOT NULL,
	head       TEXT     NOT NULL,
	updated_at DATETIME NOT NULL
) WITHOUT ROWID;
`

// The og_trust_sums slices. Each has its own key (Y6): the trust slice is
// keyed (truster, trustee, claim kind, source key); raw_share by (author
// desk); difference by (author desk, forecast kind).
const (
	trustSliceTrust      = "trust"
	trustSliceRawShare   = "raw_share"
	trustSliceDifference = "difference"
)

// sideFoldTables are the tables the fold fills and the rebuild clears.
// og_trust_sums is cleared for the trust and difference slices only: the
// raw_share slice is the planner's running count and has no record to fold
// from yet (named in the ST5 change entry).
var sideFoldTables = []string{"og_node_index", "og_desk_tree", "og_commitment_links", "og_capture_graphed"}

// standingForecastKinds are the kinds one open forecast per (author, node
// set, kind, horizon) holds for: a renewal supersedes the head. A collision
// is one per capture and a commitment one per claim, so neither supersedes.
var standingForecastKinds = map[string]bool{"prominence": true, "child": true, "lesson_effect": true}

type sideTables struct {
	d  *objectgraph.DerivedKeys
	db *sql.DB
	// ready is true while the tables are complete and current; gen counts
	// the withdrawals, so a rebuild that finished across one does not
	// publish.
	ready atomic.Bool
	gen   atomic.Uint64
	mu    sync.Mutex
	// rebuildMu keeps one rebuild at a time.
	rebuildMu sync.Mutex
}

func sideMarkIdentity() string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s\x00%s", sideMarkGeneration, sideFoldRules, sideTablesDDL)))
	return "og_side_tables mark g" + strconv.Itoa(sideMarkGeneration) + " " + hex.EncodeToString(sum[:8])
}

// openSideTables creates the tables, installs the hook on the shared derived
// state, and trusts the mark if it names this binary's rules and the store's
// current head. Called at open, before any writer. A failure leaves the hook
// uninstalled and the readers on their scans; it does not stop the boot.
func (s *Store) openSideTables(ctx context.Context) {
	d := s.derivedKeys()
	if d == nil || s.db == nil {
		return
	}
	st := &sideTables{d: d, db: s.db}
	if _, err := s.db.ExecContext(ctx, sideTablesDDL); err != nil {
		log.Printf("store: side tables unavailable, resolves keep the scan: %v", err)
		return
	}
	s.side = st
	d.SetSideTables(st)
	st.trustMark(ctx)
}

// trustMark reads the mark once at open: it is trusted only when it names
// this binary's identity and the store's current head.
func (st *sideTables) trustMark(ctx context.Context) {
	head, err := st.d.HeadFingerprint(ctx, st.db)
	if err != nil || head == "" {
		return
	}
	var identity, markHead string
	err = st.db.QueryRowContext(ctx, `SELECT identity, head FROM og_side_marks WHERE name = ?`, sideMarkName).Scan(&identity, &markHead)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("store: side tables: read the mark: %v", err)
		}
		return
	}
	if identity == sideMarkIdentity() && markHead == head {
		st.ready.Store(true)
		return
	}
	if _, err := st.db.ExecContext(ctx, `DELETE FROM og_side_marks WHERE name = ?`, sideMarkName); err != nil {
		log.Printf("store: side tables: delete a stale mark: %v", err)
	}
}

// SideTablesReady reports whether the side tables are complete and current,
// so a reader may use them in place of its scan.
func (s *Store) SideTablesReady() bool { return s != nil && s.side != nil && s.side.ready.Load() }

func (st *sideTables) withdraw(ctx context.Context, x interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, reason string) {
	st.mu.Lock()
	st.gen.Add(1)
	st.ready.Store(false)
	st.mu.Unlock()
	if x != nil {
		if _, err := x.ExecContext(ctx, `DELETE FROM og_side_marks WHERE name = ?`, sideMarkName); err != nil {
			log.Printf("store: side tables: delete the mark: %v", err)
		}
	}
	log.Printf("store: side tables withdrawn (%s); readers keep their scans until the rebuild", reason)
}

func (st *sideTables) Withdraw(ctx context.Context, x objectgraph.DerivedKeyExecer, reason string) {
	st.withdraw(ctx, x, reason)
}

func (st *sideTables) StampMarks(ctx context.Context, tx objectgraph.DerivedKeyTx, head string) {
	if head != "" && st.ready.Load() {
		if _, err := tx.ExecContext(ctx, `INSERT INTO og_side_marks (name, identity, head, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT (name) DO UPDATE SET identity = excluded.identity, head = excluded.head, updated_at = excluded.updated_at`,
			sideMarkName, sideMarkIdentity(), head, time.Now().UTC()); err == nil {
			return
		} else {
			log.Printf("store: side tables: stamp the mark: %v", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM og_side_marks WHERE name = ?`, sideMarkName); err != nil {
		log.Printf("store: side tables: delete the mark: %v", err)
	}
}

const commitmentRecordIDPrefix = "obj:choir.commitment_record:"

// Drop removes one record's rows. The rows other records' folds wrote (a
// settled forecast, a superseded head, a trust sum) cannot be unwritten from
// the id alone, so a drop that removed any row withdraws the tables; the next
// rebuild restores them from the records that remain.
func (st *sideTables) Drop(ctx context.Context, tx objectgraph.SideTableTx, canonicalID string) {
	if !strings.HasPrefix(canonicalID, commitmentRecordIDPrefix) {
		return
	}
	removed := int64(0)
	for _, q := range []string{
		`DELETE FROM og_commitment_links WHERE canonical_id = ?`,
		`DELETE FROM og_node_index WHERE canonical_id = ?`,
	} {
		res, err := tx.ExecContext(ctx, q, canonicalID)
		if err != nil {
			st.withdraw(ctx, tx, "drop "+canonicalID+": "+err.Error())
			return
		}
		n, _ := res.RowsAffected()
		removed += n
	}
	if removed > 0 {
		st.withdraw(ctx, tx, "a record with side rows was dropped: "+canonicalID)
	}
}

// sideHeader is the og_objects header of the record being folded.
type sideHeader struct {
	canonicalID string
	ownerID     string
	computerID  string
	seq         int64
	committed   time.Time
}

func (st *sideTables) Maintain(ctx context.Context, tx objectgraph.SideTableTx, canonicalID string, kind objectgraph.ObjectKind) {
	if kind != ogKindCommitmentRecord {
		return
	}
	var h sideHeader
	var body []byte
	var tombstone int
	err := tx.QueryRowContext(ctx, `SELECT h.obj_id, h.owner_id, h.computer_id, h.created_at, h.tombstone, b.body
		FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id WHERE h.canonical_id = ?`, canonicalID).
		Scan(&h.seq, &h.ownerID, &h.computerID, &h.committed, &tombstone, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return // a header with no body row: the write path refuses it elsewhere
	}
	if err != nil {
		st.withdraw(ctx, tx, "read "+canonicalID+": "+err.Error())
		return
	}
	h.canonicalID = canonicalID
	if tombstone != 0 {
		st.Drop(ctx, tx, canonicalID)
		return
	}
	var rec types.CommitmentRecord
	if err := json.Unmarshal(body, &rec); err != nil {
		st.withdraw(ctx, tx, "decode "+canonicalID+": "+err.Error())
		return
	}
	if err := foldCommitmentRecord(ctx, tx, h, rec); err != nil {
		st.withdraw(ctx, tx, "fold "+canonicalID+": "+err.Error())
	}
}

// foldCommitmentRecord applies one record's effect to every table.
func foldCommitmentRecord(ctx context.Context, tx objectgraph.SideTableTx, h sideHeader, rec types.CommitmentRecord) error {
	// Links first: a resolve links through parent_id and each related id, and
	// its settling effect is applied once per newly written link.
	if commitmentRecordIsResolve(rec) {
		for _, targetID := range commitmentRecordLinks(rec) {
			res, err := tx.ExecContext(ctx, `INSERT INTO og_commitment_links (owner_id, computer_id, target_id, canonical_id) VALUES (?, ?, ?, ?)
				ON CONFLICT DO NOTHING`, h.ownerID, h.computerID, targetID, h.canonicalID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				continue
			}
			if err := foldResolveOntoTarget(ctx, tx, h, rec, targetID); err != nil {
				return err
			}
		}
	}
	if rec.Precommit != nil && rec.Precommit.ForecastKind != "" {
		if err := foldForecast(ctx, tx, h, rec); err != nil {
			return err
		}
	}
	if rec.Directive != nil && rec.Directive.Subtype.IsNotice() {
		return foldNotice(ctx, tx, h, rec)
	}
	return nil
}

// forecastAuthor is the desk that wrote a forecast: its sender inbox.
func forecastAuthor(rec types.CommitmentRecord) string {
	if a := strings.TrimSpace(rec.SenderInbox); a != "" {
		return a
	}
	return strings.TrimSpace(rec.Provenance.Desk)
}

// horizonDuration reads a forecast horizon: "<n>d" or a Go duration. An
// unreadable or empty horizon has no end (0).
func horizonDuration(h string) time.Duration {
	h = strings.TrimSpace(h)
	if h == "" {
		return 0
	}
	if n, ok := strings.CutSuffix(h, "d"); ok {
		if days, err := strconv.Atoi(n); err == nil && days > 0 {
			return time.Duration(days) * 24 * time.Hour
		}
		return 0
	}
	if d, err := time.ParseDuration(h); err == nil && d > 0 {
		return d
	}
	return 0
}

func nodeKeys(nodes []types.NodeRef) []string {
	seen := map[string]bool{}
	var keys []string
	for _, n := range nodes {
		kind, id := strings.TrimSpace(n.Kind), strings.TrimSpace(n.ID)
		if kind == "" || id == "" {
			continue
		}
		key := kind + ":" + id
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

func foldForecast(ctx context.Context, tx objectgraph.SideTableTx, h sideHeader, rec types.CommitmentRecord) error {
	p := rec.Precommit
	keys := nodeKeys(p.Nodes)
	if len(keys) == 0 {
		return nil
	}
	author := forecastAuthor(rec)
	sum := sha256.Sum256([]byte(strings.Join(keys, "\x00")))
	nodeSet := hex.EncodeToString(sum[:16])
	var horizonEnd int64
	if d := horizonDuration(p.Horizon); d > 0 {
		horizonEnd = h.committed.Add(d).UnixNano()
	}
	inserted := false
	for _, key := range keys {
		res, err := tx.ExecContext(ctx, `INSERT INTO og_node_index
			(owner_id, computer_id, canonical_id, node_key, node_set, author_desk, forecast_kind, horizon, horizon_end, open, superseded_by, matched, committed, commit_seq)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, '', 0, ?, ?) ON CONFLICT DO NOTHING`,
			h.ownerID, h.computerID, h.canonicalID, key, nodeSet, author, p.ForecastKind, strings.TrimSpace(p.Horizon), horizonEnd,
			h.committed.UnixNano(), h.seq)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			inserted = true
		}
	}
	// A new standing forecast supersedes the open head with the same key. The
	// superseded forecast still settles (open is left alone).
	if inserted && standingForecastKinds[p.ForecastKind] {
		if _, err := tx.ExecContext(ctx, `UPDATE og_node_index SET superseded_by = ?
			WHERE owner_id = ? AND computer_id = ? AND author_desk = ? AND node_set = ? AND forecast_kind = ? AND horizon = ?
			AND open = 1 AND superseded_by = '' AND canonical_id <> ?`,
			h.canonicalID, h.ownerID, h.computerID, author, nodeSet, p.ForecastKind, strings.TrimSpace(p.Horizon), h.canonicalID); err != nil {
			return err
		}
	}
	return nil
}

// loadSideRecord reads one commitment record of the same owner and computer
// by its record id, inside the fold's transaction.
func loadSideRecord(ctx context.Context, tx objectgraph.SideTableTx, ownerID, computerID, recordID string) (*types.CommitmentRecord, string, error) {
	id, err := lifecycleCanonicalID(ogKindCommitmentRecord, ownerID, computerID, recordID)
	if err != nil {
		return nil, "", nil // an id that cannot name a record names none
	}
	var body []byte
	err = tx.QueryRowContext(ctx, `SELECT b.body FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id WHERE h.canonical_id = ? AND h.tombstone = 0`, id).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, id, nil
	}
	if err != nil {
		return nil, id, err
	}
	var rec types.CommitmentRecord
	if err := json.Unmarshal(body, &rec); err != nil {
		return nil, id, err
	}
	return &rec, id, nil
}

// resolveGoverns says whether a resolve settles its forecast (T4, K3, N13). A
// host settle (no score) governs; so does the first external score. A self
// score never governs, except a delegation's consuming score, written by the
// delegator.
func resolveGoverns(resolve, forecast types.CommitmentRecord) bool {
	if len(resolve.Scores) == 0 {
		return true
	}
	for _, sc := range resolve.Scores {
		if !sc.Self {
			return true
		}
	}
	return forecast.Precommit.ForecastKind == "delegation_forecast" &&
		strings.TrimSpace(resolve.SenderInbox) != "" && resolve.SenderInbox == forecastAuthor(forecast)
}

func foldResolveOntoTarget(ctx context.Context, tx objectgraph.SideTableTx, h sideHeader, rec types.CommitmentRecord, targetID string) error {
	target, targetCanon, err := loadSideRecord(ctx, tx, h.ownerID, h.computerID, targetID)
	if err != nil {
		return err
	}
	if target == nil || target.Precommit == nil || target.Precommit.ForecastKind == "" {
		return nil
	}
	if resolveGoverns(rec, *target) {
		if _, err := tx.ExecContext(ctx, `UPDATE og_node_index SET open = 0 WHERE owner_id = ? AND computer_id = ? AND canonical_id = ? AND open = 1`,
			h.ownerID, h.computerID, targetCanon); err != nil {
			return err
		}
	}
	if rec.Resolve == nil || rec.Resolve.Outcome == "" {
		return nil
	}
	outcome := rec.Resolve.Outcome
	var ext *types.CommitmentScore
	for i := range rec.Scores {
		if !rec.Scores[i].Self {
			ext = &rec.Scores[i]
			break
		}
	}
	if ext == nil {
		return nil
	}
	pSelf, okSelf := target.Precommit.Distribution[outcome]
	pExt, okExt := ext.Probabilities[outcome]
	author := forecastAuthor(*target)
	truster := strings.TrimSpace(rec.SenderInbox)
	if truster == "" {
		truster = strings.TrimSpace(ext.ScorerAgentID)
	}
	if okSelf && truster != "" && author != "" {
		if err := addTrustSum(ctx, tx, h.ownerID, h.computerID, trustSliceTrust, truster, author, target.Precommit.ForecastKind, target.Precommit.SourceID, pSelf); err != nil {
			return err
		}
	}
	if okSelf && okExt && pSelf > 0 && pExt > 0 && author != "" {
		if err := addTrustSum(ctx, tx, h.ownerID, h.computerID, trustSliceDifference, author, target.Precommit.ForecastKind, "", "", math.Log(pSelf)-math.Log(pExt)); err != nil {
			return err
		}
	}
	return nil
}

func addTrustSum(ctx context.Context, tx objectgraph.SideTableTx, ownerID, computerID, slice, k1, k2, k3, k4 string, v float64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO og_trust_sums (owner_id, computer_id, slice, k1, k2, k3, k4, sum, n) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1)
		ON CONFLICT (owner_id, computer_id, slice, k1, k2, k3, k4) DO UPDATE SET sum = sum + excluded.sum, n = n + 1`,
		ownerID, computerID, slice, k1, k2, k3, k4, v)
	return err
}

// AddRawShare adds to a desk's cumulative raw-read counts (V6). The planner
// that admits a command with a Used set calls it in the command's
// transaction; no record carries these counts yet, so the rebuild leaves the
// slice alone.
func AddRawShare(ctx context.Context, tx objectgraph.SideTableTx, ownerID, computerID, authorDesk string, used, raw int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO og_trust_sums (owner_id, computer_id, slice, k1, used_total, raw_total) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (owner_id, computer_id, slice, k1, k2, k3, k4) DO UPDATE SET used_total = used_total + excluded.used_total, raw_total = raw_total + excluded.raw_total`,
		ownerID, computerID, trustSliceRawShare, authorDesk, used, raw)
	return err
}

// deskKind names a desk row's kind from its address.
func sideDeskKind(address string) string {
	prefix, _, _ := strings.Cut(address, ":")
	switch prefix {
	case "texture":
		return "story"
	case "front", "beat", "offbeat":
		return prefix
	}
	return prefix
}

func foldNotice(ctx context.Context, tx objectgraph.SideTableTx, h sideHeader, rec types.CommitmentRecord) error {
	kind, ok := types.NoticeBodyKind(rec.Directive.Body)
	if !ok {
		return nil
	}
	body := rec.Directive.Body
	switch kind {
	case types.NoticeKindReparent:
		var b types.NoticeReparent
		if err := json.Unmarshal([]byte(body), &b); err != nil {
			return nil // validated at admission; a body that does not read folds nothing
		}
		// The record sits in the moved desk's inbox; the row is an upsert,
		// since an adopted pre-cut story has none (V10).
		_, err := tx.ExecContext(ctx, `INSERT INTO og_desk_tree (owner_id, computer_id, address, parent, kind, open, last_seq, commit_seq)
			VALUES (?, ?, ?, ?, ?, 1, ?, ?)
			ON CONFLICT (owner_id, computer_id, address) DO UPDATE SET parent = excluded.parent, last_seq = excluded.last_seq, commit_seq = excluded.commit_seq
			WHERE excluded.commit_seq > og_desk_tree.commit_seq`,
			h.ownerID, h.computerID, rec.Inbox, b.To, sideDeskKind(rec.Inbox), rec.InboxSeq, h.seq)
		return err
	case types.NoticeKindRetire:
		_, err := tx.ExecContext(ctx, `INSERT INTO og_desk_tree (owner_id, computer_id, address, kind, open, last_seq, commit_seq)
			VALUES (?, ?, ?, ?, 0, ?, ?)
			ON CONFLICT (owner_id, computer_id, address) DO UPDATE SET open = 0, last_seq = excluded.last_seq, commit_seq = excluded.commit_seq
			WHERE excluded.commit_seq > og_desk_tree.commit_seq`,
			h.ownerID, h.computerID, rec.Inbox, sideDeskKind(rec.Inbox), rec.InboxSeq, h.seq)
		return err
	case types.NoticeKindTrust:
		var b types.NoticeTrust
		if err := json.Unmarshal([]byte(body), &b); err != nil {
			return nil
		}
		// The newest trust notice of a key, by commit sequence (not
		// ComputedAt): its host-stamped statistics are the Trust read.
		_, err := tx.ExecContext(ctx, `INSERT INTO og_trust_sums (owner_id, computer_id, slice, k1, k2, k3, k4,
				newest_seq, newest_record, newest_accuracy, newest_accuracy_n, newest_difference, newest_difference_n)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (owner_id, computer_id, slice, k1, k2, k3, k4) DO UPDATE SET
				newest_seq = excluded.newest_seq, newest_record = excluded.newest_record,
				newest_accuracy = excluded.newest_accuracy, newest_accuracy_n = excluded.newest_accuracy_n,
				newest_difference = excluded.newest_difference, newest_difference_n = excluded.newest_difference_n
			WHERE excluded.newest_seq > og_trust_sums.newest_seq`,
			h.ownerID, h.computerID, trustSliceTrust, b.Truster, b.Trustee, b.ClaimKind, b.SourceKey,
			h.seq, rec.RecordID, b.Accuracy, b.AccuracyN, b.Difference, b.DifferenceN)
		return err
	case types.NoticeKindGraphed:
		var b types.NoticeGraphed
		if err := json.Unmarshal([]byte(body), &b); err != nil {
			return nil
		}
		for _, capture := range b.Captures {
			// The first graphed record of a capture holds; unreadable is not
			// carried by the body yet (named in the ST5 change entry).
			if _, err := tx.ExecContext(ctx, `INSERT INTO og_capture_graphed (owner_id, computer_id, capture_id, graphed_record_id, unreadable, commit_seq)
				VALUES (?, ?, ?, ?, 0, ?) ON CONFLICT DO NOTHING`,
				h.ownerID, h.computerID, capture, rec.RecordID, h.seq); err != nil {
				return err
			}
		}
	}
	return nil
}

// SideTablesRebuild is what one rebuild did.
type SideTablesRebuild struct {
	Records  int
	Duration time.Duration
}

// RebuildSideTables rebuilds the fold tables from og_objects in global commit
// order (obj_id, V7; never an inbox's seq), in one write transaction, then
// publishes them with a mark. It is what the replay of the tape would write:
// the projector reaches the same fold record by record. Writers wait behind
// it; it runs off the boot path (StartDerivedKeyValidation) and once per
// store whose marks are not trusted.
func (s *Store) RebuildSideTables(ctx context.Context) (SideTablesRebuild, error) {
	var out SideTablesRebuild
	if s == nil || s.side == nil {
		return out, fmt.Errorf("side tables: not open")
	}
	st := s.side
	st.rebuildMu.Lock()
	defer st.rebuildMu.Unlock()
	start := time.Now()
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	// The write lock is held from here: no writer withdraws until commit.
	gen := st.gen.Load()
	for _, table := range sideFoldTables {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table); err != nil {
			return out, err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM og_trust_sums WHERE slice IN (?, ?)`, trustSliceTrust, trustSliceDifference); err != nil {
		return out, err
	}
	var after int64
	for {
		type row struct {
			h    sideHeader
			body []byte
		}
		rows, err := tx.QueryContext(ctx, `SELECT h.obj_id, h.canonical_id, h.owner_id, h.computer_id, h.created_at, b.body
			FROM og_objects h JOIN og_bodies b ON b.obj_id = h.obj_id
			WHERE h.object_kind = ? AND h.tombstone = 0 AND h.obj_id > ? ORDER BY h.obj_id LIMIT 500`, string(ogKindCommitmentRecord), after)
		if err != nil {
			return out, err
		}
		var page []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.h.seq, &r.h.canonicalID, &r.h.ownerID, &r.h.computerID, &r.h.committed, &r.body); err != nil {
				rows.Close()
				return out, err
			}
			page = append(page, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return out, err
		}
		rows.Close()
		if len(page) == 0 {
			break
		}
		for _, r := range page {
			var rec types.CommitmentRecord
			if err := json.Unmarshal(r.body, &rec); err != nil {
				return out, fmt.Errorf("side tables: decode %s: %w", r.h.canonicalID, err)
			}
			if err := foldCommitmentRecord(ctx, tx, r.h, rec); err != nil {
				return out, fmt.Errorf("side tables: fold %s: %w", r.h.canonicalID, err)
			}
			after = r.h.seq
			out.Records++
		}
	}
	if head, err := st.d.HeadFingerprint(ctx, tx); err == nil && head != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO og_side_marks (name, identity, head, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT (name) DO UPDATE SET identity = excluded.identity, head = excluded.head, updated_at = excluded.updated_at`,
			sideMarkName, sideMarkIdentity(), head, time.Now().UTC()); err != nil {
			return out, err
		}
	}
	if err := tx.Commit(); err != nil {
		return out, err
	}
	st.mu.Lock()
	if st.gen.Load() == gen {
		st.ready.Store(true)
	}
	st.mu.Unlock()
	out.Duration = time.Since(start)
	return out, nil
}

// --- readers ---------------------------------------------------------------

// commitmentResolved reports whether a resolve of the target exists. From the
// link table while the side tables are ready (uncapped: it finds a resolve
// older than the scan's 10,000-record window); otherwise by the scan it
// replaces. indexed says which answered.
func (s *Store) commitmentResolved(ctx context.Context, ownerID, computerID, targetID string) (resolved, indexed bool, err error) {
	if s.SideTablesReady() {
		db := s.readDB
		if db == nil {
			db = s.db
		}
		var one int
		err := db.QueryRowContext(ctx, `SELECT 1 FROM og_commitment_links WHERE owner_id = ? AND computer_id = ? AND target_id = ? LIMIT 1`,
			ownerID, computerID, targetID).Scan(&one)
		switch {
		case err == nil:
			return true, true, nil
		case errors.Is(err, sql.ErrNoRows):
			// The ready flag was true when read; a withdrawal since means
			// this read raced it. Re-check before trusting an absence.
			if s.SideTablesReady() {
				return false, true, nil
			}
		default:
			return false, false, err
		}
	}
	records, err := s.ListCommitmentRecords(ctx, ownerID, computerID, "", 10000)
	if err != nil {
		return false, false, err
	}
	for _, rec := range records {
		if commitmentRecordResolvesTarget(rec, targetID) {
			return true, false, nil
		}
	}
	return false, false, nil
}

// TrustSumRow is one og_trust_sums row.
type TrustSumRow struct {
	Sum, NewestAccuracy, NewestDifference *float64
	N, UsedTotal, RawTotal                int64
	NewestRecord                          string
	NewestAccuracyN, NewestDifferenceN    int64
}

// NewestTrust is the Trust read (S11): the newest trust notice's statistics
// for (truster, trustee, claim kind, source key), one primary-key read of
// og_trust_sums on the read pool. It is exact only while the side tables are
// ready; found is false otherwise, and the caller reads the notices.
func (s *Store) NewestTrust(ctx context.Context, ownerID, computerID, truster, trustee, claimKind, sourceKey string) (row TrustSumRow, found bool, err error) {
	if !s.SideTablesReady() {
		return row, false, nil
	}
	db := s.readDB
	if db == nil {
		db = s.db
	}
	var sum float64
	var acc, diff sql.NullFloat64
	err = db.QueryRowContext(ctx, `SELECT sum, n, newest_record, newest_accuracy, newest_accuracy_n, newest_difference, newest_difference_n
		FROM og_trust_sums WHERE owner_id = ? AND computer_id = ? AND slice = ? AND k1 = ? AND k2 = ? AND k3 = ? AND k4 = ? AND newest_seq > 0`,
		ownerID, computerID, trustSliceTrust, truster, trustee, claimKind, sourceKey).
		Scan(&sum, &row.N, &row.NewestRecord, &acc, &row.NewestAccuracyN, &diff, &row.NewestDifferenceN)
	if errors.Is(err, sql.ErrNoRows) {
		return row, false, nil
	}
	if err != nil {
		return row, false, err
	}
	row.Sum = &sum
	if acc.Valid {
		row.NewestAccuracy = &acc.Float64
	}
	if diff.Valid {
		row.NewestDifference = &diff.Float64
	}
	return row, true, nil
}
