package placement

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// BumpServiceEpoch is the operator's start (station S7a, worker-slice design
// section 11): a service row that is PLACED AT observedEpoch goes to
// observedEpoch+1, in one conditional statement (a compare and swap on the epoch
// the caller read). Anything else (absent, removed, or at another epoch) is
// (zero, false, nil) and changes nothing, so a repeat of the same request, a stale
// read and a tombstone are all the same refusal and a request made twice bumps
// once. It touches the row only: service_state (the restart times and the hold)
// is left exactly as it is. It can name only a service: the id it builds is
// always in the service form and the SQL says kind = 'service'.
func (s *Store) BumpServiceEpoch(ctx context.Context, name string, observedEpoch int64) (Placement, bool, error) {
	if err := s.check(); err != nil {
		return Placement{}, false, err
	}
	if err := sc.CheckStoreName(name); err != nil {
		return Placement{}, false, err
	}
	if observedEpoch <= 0 {
		return Placement{}, false, sc.Refuse(sc.CodeInvalidLaunch, "BumpServiceEpoch needs the epoch the caller observed (at least 1), got %d", observedEpoch)
	}
	id, err := sc.ServiceID(name)
	if err != nil {
		return Placement{}, false, err
	}
	p, err := scanPlacement(s.db.QueryRowContext(ctx, `UPDATE placements
		SET epoch = epoch + 1, reason = 'operator_start', updated_at = ?
		WHERE computer_id = ? AND kind = 'service' AND state = ? AND epoch = ?
		RETURNING `+placementColumns, s.now().UTC(), id, StatePlaced, observedEpoch))
	if errors.Is(err, sql.ErrNoRows) {
		return Placement{}, false, nil
	}
	if err != nil {
		return Placement{}, false, fmt.Errorf("placement: operator start of %s: %w", id, err)
	}
	return p, true, nil
}
