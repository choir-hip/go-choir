package placement

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// The service half of the store (station S1, build plan I0.9): the rows of
// `placements` whose kind is 'service' and the `service_state` table. It is
// the vmctl.ServiceStore. Nothing here reads or writes a computer's row, and
// no computer method reaches these (guardComputer, and kind = 'computer' in
// their SQL).

const serviceHeldReason = "restarted too often: the supervisor leaves it down until fewer than the maximum restarts are inside the window"

// EnsureService places the service on the site, in one transaction with the row
// locked (I0.9): no row creates it at epoch 1; a placed row at the same site is
// returned unchanged and NEVER bumped; a placed or removed row at another site is
// ErrSiteChangeRefused; a removed row at the same site is revived at the next
// epoch. created reports whether this call wrote.
func (s *Store) EnsureService(ctx context.Context, name, siteID string) (p Placement, created bool, err error) {
	if err := s.check(); err != nil {
		return Placement{}, false, err
	}
	if err := sc.CheckStoreName(name); err != nil {
		return Placement{}, false, err
	}
	id, err := sc.ServiceID(name)
	if err != nil {
		return Placement{}, false, err
	}
	siteID = strings.TrimSpace(siteID)
	if siteID == "" {
		return Placement{}, false, sc.Refuse(sc.CodeInvalidLaunch, "a service is placed on a site")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Placement{}, false, fmt.Errorf("placement: place %s: %w", id, err)
	}
	defer func() { _ = tx.Rollback() }()
	inserted, err := scanPlacement(tx.QueryRowContext(ctx, `INSERT INTO placements
		(computer_id, site_id, epoch, state, target_site_id, reason, kind, updated_at)
		VALUES (?, ?, 1, ?, '', 'created', 'service', ?)
		ON CONFLICT (computer_id) DO NOTHING RETURNING `+placementColumns, id, siteID, StatePlaced, s.now().UTC()))
	if err == nil {
		if err := tx.Commit(); err != nil {
			return Placement{}, false, fmt.Errorf("placement: place %s: %w", id, err)
		}
		return inserted, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Placement{}, false, wrapFK(fmt.Errorf("placement: place %s: %w", id, err))
	}
	cur, err := scanPlacement(tx.QueryRowContext(ctx, `SELECT `+placementColumns+` FROM placements WHERE computer_id = ? AND kind = 'service' FOR UPDATE`, id))
	if err != nil {
		return Placement{}, false, fmt.Errorf("placement: read %s: %w", id, err)
	}
	if cur.SiteID != siteID {
		return Placement{}, false, fmt.Errorf("%w: %s is at %s, not %s", ErrSiteChangeRefused, id, cur.SiteID, siteID)
	}
	if cur.State != StateRemoved {
		return cur, false, nil
	}
	revived, err := scanPlacement(tx.QueryRowContext(ctx, `UPDATE placements
		SET state = ?, target_site_id = '', reason = 'recreated', stuck = '', epoch = epoch + 1, updated_at = ?
		WHERE computer_id = ? AND kind = 'service' RETURNING `+placementColumns, StatePlaced, s.now().UTC(), id))
	if err != nil {
		return Placement{}, false, fmt.Errorf("placement: revive %s: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return Placement{}, false, fmt.Errorf("placement: revive %s: %w", id, err)
	}
	return revived, true, nil
}

// RemoveService tombstones a service (state removed, epoch kept) only if its row
// is still PLACED AT observedEpoch: one conditional statement, a compare and swap
// on the epoch the caller read. A removed, absent or differently-epoched row (a
// stale read of a row that was since revived) is (false, nil) and is left alone,
// so a stale pass can never tombstone a newer epoch. A row count of one is the
// only "changed"; every other outcome is the same answer, so no further read can
// change it. It can name only a service: the id it builds is always in the
// service form.
func (s *Store) RemoveService(ctx context.Context, name string, observedEpoch int64) (changed bool, err error) {
	if err := s.check(); err != nil {
		return false, err
	}
	if err := sc.CheckStoreName(name); err != nil {
		return false, err
	}
	if observedEpoch <= 0 {
		return false, sc.Refuse(sc.CodeInvalidLaunch, "RemoveService needs the epoch the caller observed (at least 1), got %d", observedEpoch)
	}
	id, err := sc.ServiceID(name)
	if err != nil {
		return false, err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE placements SET state = ?, reason = 'removed', updated_at = ?
		WHERE computer_id = ? AND kind = 'service' AND state = ? AND epoch = ?`, StateRemoved, s.now().UTC(), id, StatePlaced, observedEpoch)
	if err != nil {
		return false, fmt.Errorf("placement: remove %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("placement: remove %s: %w", id, err)
	}
	return n > 0, nil
}

// ListServices reads the service rows: placed ones only, unless includeRemoved.
// The supervisor passes false. Never a computer.
func (s *Store) ListServices(ctx context.Context, includeRemoved bool) ([]Placement, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	q := `SELECT ` + placementColumns + ` FROM placements WHERE kind = 'service'`
	if !includeRemoved {
		q += ` AND state = 'placed'`
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY computer_id`)
	if err != nil {
		return nil, fmt.Errorf("placement: list services: %w", err)
	}
	defer rows.Close()
	var out []Placement
	for rows.Next() {
		p, err := scanPlacement(rows)
		if err != nil {
			return nil, fmt.Errorf("placement: scan service: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ServiceState reads one service's supervisor state; a missing row is the zero
// state with Name set.
func (s *Store) ServiceState(ctx context.Context, name string) (sc.ServiceState, error) {
	if err := s.check(); err != nil {
		return sc.ServiceState{}, err
	}
	if err := sc.CheckStoreName(name); err != nil {
		return sc.ServiceState{}, err
	}
	var restarts string
	var heldAt sql.NullTime
	st := sc.ServiceState{Name: name}
	err := s.db.QueryRowContext(ctx, `SELECT restarts, held_at, held_reason, updated_at FROM service_state WHERE name = ?`, name).Scan(&restarts, &heldAt, &st.HeldReason, &st.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return sc.ServiceState{Name: name}, nil
	}
	if err != nil {
		return sc.ServiceState{}, fmt.Errorf("placement: read the state of %s: %w", name, err)
	}
	if st.Restarts, err = parseRestarts(restarts); err != nil {
		return sc.ServiceState{}, fmt.Errorf("placement: the restarts of %s: %w", name, err)
	}
	if heldAt.Valid {
		t := heldAt.Time.UTC()
		st.HeldAt = &t
	}
	st.UpdatedAt = st.UpdatedAt.UTC()
	return st, nil
}

func parseRestarts(raw string) ([]time.Time, error) {
	var ts []time.Time
	if err := json.Unmarshal([]byte(raw), &ts); err != nil {
		return nil, err
	}
	return ts, nil
}

// RecordServiceRestart is sc.ApplyRestart persisted (service_state is keyed by
// NAME on purpose, independent of the placement row: it survives a tombstone and
// a re-add, I0.9; the caller supplies a name it supervises) in ONE transaction: the row
// is created if absent, then read FOR UPDATE, so concurrent callers are
// serialised and the bound holds. A refused restart (held=true) writes the pruned
// list and the alarm fields and does NOT append; an accepted one appends at and
// clears the alarm.
func (s *Store) RecordServiceRestart(ctx context.Context, name string, at time.Time, window time.Duration, max int) (held bool, err error) {
	if err := s.check(); err != nil {
		return false, err
	}
	if err := sc.CheckStoreName(name); err != nil {
		return false, err
	}
	if window <= 0 || max <= 0 {
		return false, sc.Refuse(sc.CodeInvalidLaunch, "a restart bound needs a positive window and a positive maximum, got %s and %d", window, max)
	}
	at = at.UTC()
	now := s.now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("placement: record a restart of %s: %w", name, err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO service_state (name, restarts, updated_at) VALUES (?, '[]', ?) ON CONFLICT (name) DO NOTHING`, name, now); err != nil {
		return false, fmt.Errorf("placement: record a restart of %s: %w", name, err)
	}
	var raw string
	if err := tx.QueryRowContext(ctx, `SELECT restarts FROM service_state WHERE name = ? FOR UPDATE`, name).Scan(&raw); err != nil {
		return false, fmt.Errorf("placement: record a restart of %s: %w", name, err)
	}
	prev, err := parseRestarts(raw)
	if err != nil {
		return false, fmt.Errorf("placement: the restarts of %s: %w", name, err)
	}
	next, held := sc.ApplyRestart(prev, at, window, max)
	out := make([]time.Time, 0, len(next))
	for _, t := range next {
		out = append(out, t.UTC())
	}
	enc, err := json.Marshal(out)
	if err != nil {
		return false, err
	}
	if held {
		_, err = tx.ExecContext(ctx, `UPDATE service_state SET restarts = ?, held_at = ?, held_reason = ?, updated_at = ? WHERE name = ?`, string(enc), at, serviceHeldReason, now, name)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE service_state SET restarts = ?, held_at = NULL, held_reason = '', updated_at = ? WHERE name = ?`, string(enc), now, name)
	}
	if err != nil {
		return false, fmt.Errorf("placement: record a restart of %s: %w", name, err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("placement: record a restart of %s: %w", name, err)
	}
	return held, nil
}

// ClearServiceRestarts forgets the restart times and the alarm fields of a
// service: the supervisor calls it when a removed service is re-added at a new
// epoch (an explicit start). A service with no state row is left with none.
func (s *Store) ClearServiceRestarts(ctx context.Context, name string) error {
	if err := s.check(); err != nil {
		return err
	}
	if err := sc.CheckStoreName(name); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE service_state SET restarts = '[]', held_at = NULL, held_reason = '', updated_at = ? WHERE name = ?`, s.now().UTC(), name); err != nil {
		return fmt.Errorf("placement: clear the restarts of %s: %w", name, err)
	}
	return nil
}
