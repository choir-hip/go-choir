package objectgraph

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"time"
)

// The resumable validation cursor
// (docs/changes/2026-12-23-k23-resumable-derived-key-validation-cursor.md):
// one sentinel row per family in og_key_index records how far a validation
// pass over that family has walked. Like a mark, it is bound to the store's
// projection head and the family's mark identity; a head moved without
// maintaining the table (an older binary, a raw edit) or a changed family
// definition leaves a cursor that no longer matches, and the next pass fails
// closed (deletes it and starts over).
//
// The row: canonical_id derivedKeyCursorID (outside every kind's id range,
// distinct from derivedKeyMarkID), key_name the family, key_value NULL (no
// equality read can match it), owner_id the mark identity, content_hash the
// JSON cursor (head, last checked canonical_id, rows checked). An older
// binary's pass finds it outside the family's range and drops it as an orphan
// key row; this binary's stray scan skips it.

// derivedKeyCursorID is the canonical_id of a family's progress cursor row.
// Every BuildCanonicalID is "obj:<kind>:...", which sorts before "og_...", so
// this id is outside every kind's id range and is found by an older binary's
// stray query (canonical_id <= lo OR canonical_id >= hi) and dropped as an
// orphan there.
const derivedKeyCursorID = "og_key_index/cursor"

// derivedKeyCursorVersion is the cursor row format. Raise it when the
// content_hash encoding changes incompatibly.
const derivedKeyCursorVersion = 1

// derivedKeyCursor is the content_hash JSON of a progress cursor row.
type derivedKeyCursor struct {
	Version int    `json:"v"`
	Head    string `json:"head"`
	Last    string `json:"last"`
	Checked int64  `json:"checked"`
}

const cursorUpsertSQL = `INSERT INTO ` + DerivedKeysTable + ` (canonical_id, key_name, key_value, owner_id, updated_at, content_hash, derive_ok)
	VALUES (?, ?, NULL, ?, ?, ?, 1)
	ON CONFLICT (canonical_id, key_name) DO UPDATE SET
		key_value = NULL, owner_id = excluded.owner_id, updated_at = excluded.updated_at,
		content_hash = excluded.content_hash, derive_ok = 1`

const cursorDeleteSQL = `DELETE FROM ` + DerivedKeysTable + ` WHERE canonical_id = '` + derivedKeyCursorID + `' AND key_name = ?`

// dropFamilySentinelsSQL deletes a family's mark and its progress cursor in
// one statement: a withdrawal must leave neither a trusted mark nor a cursor
// that could resume past the row that withdrew the family.
const dropFamilySentinelsSQL = `DELETE FROM ` + DerivedKeysTable + ` WHERE canonical_id IN ('` + derivedKeyMarkID + `', '` + derivedKeyCursorID + `') AND key_name = ?`

// parseDerivedKeyCursor checks a cursor row against this binary's family
// definition, the store's current head and the kind's id range. Any mismatch
// makes it invalid (the caller fails closed and deletes it).
func parseDerivedKeyCursor(fam *derivedFamily, head, identity, content string) (derivedKeyCursor, bool) {
	if head == "" || identity != fam.markIdentity() {
		return derivedKeyCursor{}, false
	}
	var cur derivedKeyCursor
	if err := json.Unmarshal([]byte(content), &cur); err != nil {
		return derivedKeyCursor{}, false
	}
	if cur.Version != derivedKeyCursorVersion || cur.Head != head || cur.Checked < 0 {
		return derivedKeyCursor{}, false
	}
	lo, hi := derivedKeyRange(fam.Kind)
	if cur.Last <= lo || cur.Last >= hi {
		return derivedKeyCursor{}, false
	}
	return cur, true
}

// headBound reports whether the store has a head fingerprint to bind marks
// and cursors to.
func (d *DerivedKeys) headBound() bool {
	fn := d.markHead.Load()
	return fn != nil && *fn != nil
}

func (d *DerivedKeys) setCursorVerified(name string, verified bool) {
	if d == nil {
		return
	}
	if cv := d.cursorVerified[name]; cv != nil {
		cv.Store(verified)
	}
}

// cursorAdvanceable reports whether a family's cursor may follow a head-moving
// transaction. Only a cursor verified in this process against the current head
// (at open in TrustDerivedKeyMarks, on loadValidCursor, or written by this
// process in saveCursor) for a healthy family may advance; an unverified
// persisted cursor is deleted instead so a failed open-time trust read can
// never launder a stale head onto a new head.
func (d *DerivedKeys) cursorAdvanceable(name string) bool {
	b, p, cv := d.bad[name], d.poisoned[name], d.cursorVerified[name]
	return b != nil && p != nil && cv != nil && !b.Load() && !p.Load() && cv.Load()
}

// loadValidCursor reads a family's progress cursor and the store head in one
// read snapshot and returns it only when it is valid for this binary's
// definition and the current head.
func (s *SQLStore) loadValidCursor(ctx context.Context, readDB *sql.DB, fam *derivedFamily, withdrawn bool) (cur derivedKeyCursor, valid, found bool, err error) {
	tx, err := readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return derivedKeyCursor{}, false, false, err
	}
	defer func() { _ = tx.Rollback() }()
	head, err := s.derived.headFingerprint(ctx, tx)
	if err != nil {
		return derivedKeyCursor{}, false, false, err
	}
	var identity, content string
	err = tx.QueryRowContext(ctx, `SELECT owner_id, content_hash FROM `+DerivedKeysTable+` WHERE canonical_id = ? AND key_name = ?`, derivedKeyCursorID, fam.Name).Scan(&identity, &content)
	if errors.Is(err, sql.ErrNoRows) {
		return derivedKeyCursor{}, false, false, nil
	}
	if err != nil {
		return derivedKeyCursor{}, false, false, err
	}
	found = true
	if withdrawn || head == "" || s.derived.poisoned[fam.Name].Load() || s.derived.bad[fam.Name].Load() {
		return derivedKeyCursor{}, false, true, nil
	}
	// A malformed row anywhere in the family (a point probe through the
	// partial index) means the family is on the JSON path; a resumed pass
	// could skip the malformed row and stamp a mark over it, so fail closed.
	var one int
	switch err := tx.QueryRowContext(ctx, derivedKeyBadProbeSQL, fam.Name).Scan(&one); {
	case err == nil:
		return derivedKeyCursor{}, false, true, nil
	case !errors.Is(err, sql.ErrNoRows):
		return derivedKeyCursor{}, false, true, err
	}
	cur, ok := parseDerivedKeyCursor(fam, head, identity, content)
	s.derived.setCursorVerified(fam.Name, ok)
	return cur, ok, true, nil
}

func (s *SQLStore) deleteCursor(ctx context.Context, fam *derivedFamily) error {
	s.derived.setCursorVerified(fam.Name, false)
	_, err := s.db.ExecContext(ctx, cursorDeleteSQL, fam.Name)
	return err
}

// saveCursor writes a family's progress cursor bound to the current head, in
// its own transaction on the write connection. It reports whether the cursor
// was saved; a family withdrawn or without a head deletes the cursor in the
// same transaction and reports false.
func (s *SQLStore) saveCursor(ctx context.Context, fam *derivedFamily, last string, checked int64, withdrawn func() bool) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if withdrawn() {
		s.derived.setCursorVerified(fam.Name, false)
		if _, err := tx.ExecContext(ctx, cursorDeleteSQL, fam.Name); err != nil {
			return false, err
		}
		return false, tx.Commit()
	}
	head, err := s.derived.headFingerprint(ctx, tx)
	if err != nil {
		return false, err
	}
	if head == "" {
		s.derived.setCursorVerified(fam.Name, false)
		if _, err := tx.ExecContext(ctx, cursorDeleteSQL, fam.Name); err != nil {
			return false, err
		}
		return false, tx.Commit()
	}
	content, err := json.Marshal(derivedKeyCursor{Version: derivedKeyCursorVersion, Head: head, Last: last, Checked: checked})
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, cursorUpsertSQL, derivedKeyCursorID, fam.Name, fam.markIdentity(), time.Now().UTC(), string(content)); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	s.derived.setCursorVerified(fam.Name, true)
	return true, nil
}

// checkpointCursor persists a pass's progress unless the family was withdrawn
// or poisoned during it. The write transaction serializes against head-moving
// writers, and the post-commit re-check closes the race with a read-store
// tripwire that withdrew the family outside a write transaction.
func (s *SQLStore) checkpointCursor(ctx context.Context, p *passState, last string) error {
	d := p.d
	name := p.fam.Name
	withdrawn := func() bool {
		return p.sawBad || d.bad[name].Load() || d.poisoned[name].Load() ||
			d.invalidations[name].Load() != p.startInvalidations ||
			d.badWrites[name].Load() != p.startBadWrites
	}
	if withdrawn() {
		return s.deleteCursor(ctx, p.fam)
	}
	saved, err := s.saveCursor(ctx, p.fam, last, p.priorChecked+p.checked, withdrawn)
	if err != nil {
		return err
	}
	if !saved {
		return nil
	}
	if withdrawn() {
		return s.deleteCursor(ctx, p.fam)
	}
	if hook := d.afterCheckpoint; hook != nil {
		hook(name, last, p.priorChecked+p.checked)
	}
	return nil
}

// readCursorRows reads every family's progress cursor row.
func (s *SQLStore) readCursorRows(ctx context.Context) (map[string]struct{ identity, content string }, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key_name, owner_id, content_hash FROM `+DerivedKeysTable+` WHERE canonical_id = ?`, derivedKeyCursorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]struct{ identity, content string }{}
	for rows.Next() {
		var name, identity, content string
		if err := rows.Scan(&name, &identity, &content); err != nil {
			return nil, err
		}
		out[name] = struct{ identity, content string }{identity, content}
	}
	return out, rows.Err()
}

// advanceCursors moves every healthy family's progress cursor to the head a
// head-moving transaction has just written, alongside its full marks. A
// withdrawn/poisoned family or a malformed cursor is deleted instead.
func (d *DerivedKeys) advanceCursors(ctx context.Context, tx DerivedKeyTx, head string) {
	rows, err := tx.QueryContext(ctx, `SELECT key_name, owner_id, content_hash FROM `+DerivedKeysTable+` WHERE canonical_id = ?`, derivedKeyCursorID)
	if err != nil {
		log.Printf("objectgraph sql: derived keys: read progress cursors: %v", err)
		return
	}
	type cursorSentinel struct{ name, identity, content string }
	var found []cursorSentinel
	for rows.Next() {
		var r cursorSentinel
		if err := rows.Scan(&r.name, &r.identity, &r.content); err != nil {
			rows.Close()
			log.Printf("objectgraph sql: derived keys: scan progress cursor: %v", err)
			return
		}
		found = append(found, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		log.Printf("objectgraph sql: derived keys: iterate progress cursors: %v", err)
		return
	}
	rows.Close()
	for _, r := range found {
		fam := derivedFamilyByName(r.name)
		if head == "" || fam == nil || !d.cursorAdvanceable(r.name) {
			d.setCursorVerified(r.name, false)
			if _, err := tx.ExecContext(ctx, cursorDeleteSQL, r.name); err != nil {
				log.Printf("objectgraph sql: derived keys %s: delete progress cursor: %v", r.name, err)
			}
			continue
		}
		var cur derivedKeyCursor
		if err := json.Unmarshal([]byte(r.content), &cur); err != nil || r.identity != fam.markIdentity() || cur.Version != derivedKeyCursorVersion {
			d.setCursorVerified(r.name, false)
			if _, err := tx.ExecContext(ctx, cursorDeleteSQL, r.name); err != nil {
				log.Printf("objectgraph sql: derived keys %s: delete malformed progress cursor: %v", r.name, err)
			}
			continue
		}
		cur.Head = head
		content, err := json.Marshal(cur)
		if err != nil {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE `+DerivedKeysTable+` SET content_hash = ?, updated_at = ? WHERE canonical_id = ? AND key_name = ?`,
			string(content), time.Now().UTC(), derivedKeyCursorID, r.name); err != nil {
			log.Printf("objectgraph sql: derived keys %s: advance progress cursor: %v", r.name, err)
		}
	}
}
