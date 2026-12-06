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
	// RemoveService tombstones a placed row (state removed, epoch kept) and
	// reports whether it changed a row; removing a removed or absent row is
	// (false, nil).
	RemoveService(ctx context.Context, name string) (changed bool, err error)
	// ServiceState: a missing row is the zero state (with Name set).
	ServiceState(ctx context.Context, name string) (sc.ServiceState, error)
	// RecordServiceRestart is sc.ApplyRestart persisted in one transaction. It
	// prunes times older than at-window; if at least max remain it sets
	// held_at and held_reason and returns held=true WITHOUT appending; else it
	// appends at, clears held_at and held_reason, and returns false.
	RecordServiceRestart(ctx context.Context, name string, at time.Time, window time.Duration, max int) (held bool, err error)
}
