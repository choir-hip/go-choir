package vmctl

import (
	"context"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// ServiceStore is the placement store as the service stations see it (build
// plan I0.9): the placement-row methods S1 adds to placement.Store and the
// service_state methods. S5a1 and S5a2 are written against FakeServiceStore;
// S1's *placement.Store is made to satisfy this interface, with ServiceState
// being servicecontract.ServiceState (placement imports servicecontract).
// KIND SCOPING (revision 4): `placements` holds both kinds. ListServices is
// kind = 'service' BY DEFINITION (placed only unless includeRemoved) and never
// returns a computer row; every computer-facing reader in the repository
// filters kind = 'computer' (the rule and the guards S1 adds are in
// servicecontract/sql.go, "THE READER RULE"). Every method here takes a bare
// NAME and begins with servicecontract.CheckStoreName: a string of the
// "service:" form is wrong_kind, anything else malformed is invalid_launch.
// The errors are typed *servicecontract.Refusal values (or wrap one), so
// servicecontract.CodeOf gives the same answer on the real store and the fake.
//
// Every method refuses a computer id or a malformed name with a typed
// servicecontract refusal; S1's ErrWrongKind and ErrSiteChangeRefused are the
// real store's forms of wrong_kind and site_change_refused. Revision 3 removed
// OperatorStart, ClearServiceHold and SetServiceDesired from slice 1 (S7a).
//
// OPEN POINT (lead): the plan names the result type "placement.ServiceState";
// it is servicecontract.ServiceState here so the store's package can import
// it without a cycle. placement can alias it.
type ServiceStore interface {
	// ListServices is placed rows only unless includeRemoved. The supervisor
	// passes false: a tombstone is never started or restarted.
	ListServices(ctx context.Context, includeRemoved bool) ([]placement.Placement, error)
	// EnsureService, one transaction: no row -> insert at epoch 1 (created);
	// placed at the same site -> unchanged, NEVER bumps (created=false); placed
	// at another site -> site_change_refused; removed at the same site -> revive
	// at epoch+1 (created); removed at another site -> site_change_refused.
	EnsureService(ctx context.Context, name, siteID string) (p placement.Placement, created bool, err error)
	// RemoveService tombstones a placed row (state removed, epoch kept) only if
	// it is still PLACED AT observedEpoch (compare and swap: `UPDATE ... WHERE
	// state = 'placed' AND epoch = ?`), and reports whether it changed a row.
	// A row that is removed, absent, or placed at another epoch (a stale read of
	// a row that was since revived) is (false, nil) and is left alone, so a stale
	// pass cannot tombstone a newer epoch and the stop the caller then sends is
	// at the epoch that was tombstoned. (Changed by S5a1 after review: the
	// first revision of the contract took the name only.)
	RemoveService(ctx context.Context, name string, observedEpoch int64) (changed bool, err error)
	// ListServiceRows is ListServices with the operator's stop, read together with
	// the epoch (S7a). The supervisor lists with includeRemoved.
	ListServiceRows(ctx context.Context, includeRemoved bool) ([]placement.ServiceRow, error)
	// GetServiceRow is one keyed read of the same row (found false: no such service).
	GetServiceRow(ctx context.Context, name string) (placement.ServiceRow, bool, error)
	// SetOperatorStop sets the operator's stop on a service's row, placed or
	// removed, with no comparand; found is false for a name with no row.
	// LiftOperatorStop clears it and raises the epoch by one, in one step, only for a
	// row placed at observedEpoch that has it; anything else is (zero, false, nil).
	SetOperatorStop(ctx context.Context, name string) (row placement.ServiceRow, found bool, err error)
	LiftOperatorStop(ctx context.Context, name string, observedEpoch int64) (row placement.ServiceRow, changed bool, err error)
	// ServiceState: a missing row is the zero state (with Name set).
	ServiceState(ctx context.Context, name string) (sc.ServiceState, error)
	// RecordServiceRestart is sc.ApplyRestart persisted in one transaction. It
	// prunes times older than at-window; if at least max remain it sets
	// held_at and held_reason and returns held=true WITHOUT appending; else it
	// appends at, clears held_at and held_reason, and returns false.
	RecordServiceRestart(ctx context.Context, name string, at time.Time, window time.Duration, max int) (held bool, err error)
	// ClearServiceRestarts forgets the restart times and the alarm fields of a
	// service (S5a2 review 2): a re-add of a removed service at a new epoch is
	// an explicit start, so it does not inherit the crash count of the copy the
	// operator removed. No row is not an error.
	ClearServiceRestarts(ctx context.Context, name string) error
}
