package placement

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// The operator's stop of a service (station S7a): ONE boolean of the placement
// row, `operator_stopped`, and nothing else. It is keyed by the row, which is
// never deleted, so it holds for a tombstone and across a re-add (EnsureService
// names its columns, so a revive keeps it). It is not "desired": the catalog stays
// the only authority for that. Every operation here is one statement on one row;
// none holds two rows, so there is no lock order. Only the service reads see the
// column (placementColumns and every computer statement are unchanged).

// ServiceRow is a service's placement row with the operator's stop.
type ServiceRow struct {
	Placement
	OperatorStopped bool
}

const serviceRowColumns = placementColumns + `, operator_stopped`

func scanServiceRow(row interface{ Scan(...any) error }) (ServiceRow, error) {
	var r ServiceRow
	err := row.Scan(&r.ComputerID, &r.SiteID, &r.Epoch, &r.State, &r.TargetSiteID, &r.Reason, &r.Stuck, &r.Kind, &r.UpdatedAt, &r.OperatorStopped)
	return r, err
}

// ListServiceRows is ListServices with the operator's stop, read in the same
// statement as the epoch: a caller never pairs an old epoch with a new stop.
func (s *Store) ListServiceRows(ctx context.Context, includeRemoved bool) ([]ServiceRow, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	q := `SELECT ` + serviceRowColumns + ` FROM placements WHERE kind = 'service'`
	if !includeRemoved {
		q += ` AND state = 'placed'`
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY computer_id`)
	if err != nil {
		return nil, fmt.Errorf("placement: list service rows: %w", err)
	}
	defer rows.Close()
	var out []ServiceRow
	for rows.Next() {
		r, err := scanServiceRow(rows)
		if err != nil {
			return nil, fmt.Errorf("placement: scan service row: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetOperatorStop sets the stop on the service's row, placed or removed, with no
// comparand: a stop is monotone and always wins. Setting it again changes
// nothing but the reason and the time; the epoch is never touched. found is
// false (and nothing is written) for a name with no service row.
func (s *Store) SetOperatorStop(ctx context.Context, name string) (ServiceRow, bool, error) {
	if err := s.check(); err != nil {
		return ServiceRow{}, false, err
	}
	if err := sc.CheckStoreName(name); err != nil {
		return ServiceRow{}, false, err
	}
	id, err := sc.ServiceID(name)
	if err != nil {
		return ServiceRow{}, false, err
	}
	r, err := scanServiceRow(s.db.QueryRowContext(ctx, `UPDATE placements SET operator_stopped = true, reason = 'operator_stop', updated_at = ?
		WHERE computer_id = ? AND kind = 'service' RETURNING `+serviceRowColumns, s.now().UTC(), id))
	if errors.Is(err, sql.ErrNoRows) {
		return ServiceRow{}, false, nil
	}
	if err != nil {
		return ServiceRow{}, false, fmt.Errorf("placement: operator stop of %s: %w", id, err)
	}
	return r, true, nil
}

// LiftOperatorStop is the operator's start: for a row that is PLACED AT
// observedEpoch and has the stop, one statement clears it and raises the epoch
// by one (so the next start is above the floor and above every instruction
// issued before). Anything else is (zero, false, nil) and nothing is written.
func (s *Store) LiftOperatorStop(ctx context.Context, name string, observedEpoch int64) (ServiceRow, bool, error) {
	if err := s.check(); err != nil {
		return ServiceRow{}, false, err
	}
	if err := sc.CheckStoreName(name); err != nil {
		return ServiceRow{}, false, err
	}
	if observedEpoch <= 0 {
		return ServiceRow{}, false, sc.Refuse(sc.CodeInvalidLaunch, "LiftOperatorStop needs the epoch the caller observed (at least 1), got %d", observedEpoch)
	}
	id, err := sc.ServiceID(name)
	if err != nil {
		return ServiceRow{}, false, err
	}
	r, err := scanServiceRow(s.db.QueryRowContext(ctx, `UPDATE placements SET operator_stopped = false, epoch = epoch + 1, reason = 'operator_start', updated_at = ?
		WHERE computer_id = ? AND kind = 'service' AND state = ? AND epoch = ? AND operator_stopped RETURNING `+serviceRowColumns, s.now().UTC(), id, StatePlaced, observedEpoch))
	if errors.Is(err, sql.ErrNoRows) {
		return ServiceRow{}, false, nil
	}
	if err != nil {
		return ServiceRow{}, false, fmt.Errorf("placement: operator start of %s: %w", id, err)
	}
	return r, true, nil
}

// GetServiceRow is one keyed read of a service's row with the operator's stop (a
// tombstone included): found is false for a name with no service row. The
// supervisor reads it immediately before a mutating call, so a stop that
// committed after its list is seen.
func (s *Store) GetServiceRow(ctx context.Context, name string) (ServiceRow, bool, error) {
	if err := s.check(); err != nil {
		return ServiceRow{}, false, err
	}
	if err := sc.CheckStoreName(name); err != nil {
		return ServiceRow{}, false, err
	}
	id, err := sc.ServiceID(name)
	if err != nil {
		return ServiceRow{}, false, err
	}
	r, err := scanServiceRow(s.db.QueryRowContext(ctx, `SELECT `+serviceRowColumns+` FROM placements WHERE computer_id = ? AND kind = 'service'`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return ServiceRow{}, false, nil
	}
	if err != nil {
		return ServiceRow{}, false, fmt.Errorf("placement: read %s: %w", id, err)
	}
	return r, true, nil
}
