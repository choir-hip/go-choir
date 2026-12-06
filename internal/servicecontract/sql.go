package servicecontract

import "time"

// NOT YET APPLIED. This file is TEXT. No code path executes any statement
// below: nothing imports this package outside its tests and the fakes of
// internal/vmctl, and placement.Store.EnsureSchema does not reference it.
// Station S1 applies it, as one idempotent schema step inside EnsureSchema's
// advisory-locked transaction (store.go, the 2026-12-05 site_guests lesson:
// name every table in the catalog read), in the order below:
//
//  1. PlacementsKindColumnSQL, tolerating SQLSTATE 42701 as `ddl` does.
//  2. read PlacementsKindConstraintExistsSQL; only if no row: read
//     PlacementsKindPrecheckSQL (a row refuses the step with a clear message),
//     then run PlacementsKindConstraintSQL, tolerating 42710.
//  3. ServiceStateTableSQL.
//
// THE READER RULE (revision 4). `placements` holds both kinds, so EVERY
// computer-facing read and write in internal/placement and in its callers
// filters kind = 'computer', and every service-facing one kind = 'service';
// the CHECK ties kind to the lowercase "service:" prefix only, so a filter on
// `kind` is exact for service rows and for every computer row the guards
// admitted (the other lookalikes are kept out by guardComputer and found by the
// precheck). Concretely: List, StuckRows, StuckRowsNeedingOperator, the
// recovering rewrite (PlacementsRecoveringScopeSQL) and the site-retirement
// and adopt-home counts that choose to count only computers say
// `kind = 'computer'`; ListServices says `kind = 'service'` (placed only unless
// includeRemoved); Get reads both. Every computer mutator begins with
// guardComputer(id), which returns ErrWrongKind for IsServiceID(id); every
// service method begins with servicecontract.CheckStoreName(name). ErrWrongKind
// and ErrSiteChangeRefused MUST be the typed refusals themselves:
//
//	var ErrWrongKind error = servicecontract.Refuse(servicecontract.CodeWrongKind, "...")
//
// so errors.Is(err, ErrWrongKind) and servicecontract.CodeOf(err) agree on the
// real store and on FakeServiceStore. A reader the inventory misses is a bug in
// the inventory: a DB-level guard (a view per kind) is S1's to choose if the
// list is long.
const (
	// PlacementsKindConstraintName is the constraint's name in pg_constraint.
	PlacementsKindConstraintName = "placements_kind_form"

	// PlacementsKindColumnSQL: every existing row is a computer.
	PlacementsKindColumnSQL = `ALTER TABLE placements ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'computer'`

	// PlacementsKindConstraintExistsSQL is the catalog read that guards step 2.
	PlacementsKindConstraintExistsSQL = `SELECT 1 FROM pg_constraint WHERE conname = 'placements_kind_form' AND conrelid = 'placements'::regclass`

	// PlacementsKindPrecheckSQL is run BEFORE the constraint, and it states
	// EXACTLY what IsComputerID refuses (every clause is ASCII-only on both
	// sides): a pre-existing computer row that the route fence would refuse
	// (a "service:" prefix in any ASCII case, empty, over 96 bytes, a control
	// character, a leading or trailing space) would otherwise pass the
	// migration and become unaddressable. If it returns a row, S1 refuses to
	// start the schema step with a message naming that id and the resolution
	// (rename or delete the row by hand); it never rewrites a computer row.
	// The column holds UTF-8 only, so IsComputerID's UTF-8 clause cannot
	// fire. computer_id is the primary key, so it is NOT NULL and the
	// constraint's left() test cannot be NULL. TestPrecheckAgainstPostgres runs
	// this against hostile ids and compares with IsComputerID.
	PlacementsKindPrecheckSQL = `SELECT computer_id FROM placements WHERE kind = 'computer' AND (
  computer_id ~ '^[sS][eE][rR][vV][iI][cC][eE]:'
  OR computer_id = ''
  OR octet_length(computer_id) > 96
  OR computer_id ~ '[\u0001-\u001f\u007f]'
  OR computer_id ~ '^ | $'
) ORDER BY computer_id LIMIT 5`

	// PlacementsKindConstraintSQL ties the kind to the id's form in the
	// database. Existing rows are all computers and satisfy it. left() and
	// not LIKE, so no escape rules apply. The name pattern is ServiceNameRE. It
	// says NOTHING about a service's state, stuck mark or target site: the S8
	// mover will define its own states (revision 3). Slice-1 code writes only
	// 'placed' and 'removed' for a service.
	PlacementsKindConstraintSQL = `ALTER TABLE placements ADD CONSTRAINT placements_kind_form CHECK (
  kind IN ('computer', 'service')
  AND ((kind = 'service') = (left(computer_id, 8) = 'service:'))
  AND (kind <> 'service' OR computer_id ~ '^service:[a-z][a-z0-9-]{1,30}$')
)`

	// PlacementsRecoveringScopeSQL is the existing statement at store.go:376
	// with the scope revision 3 adds (S1 edits that line to this text): a
	// service row in 'recovering' inserted by hand is untouched.
	PlacementsRecoveringScopeSQL = `UPDATE placements SET stuck = 'abandoning@unknown' WHERE state = 'recovering' AND stuck = '' AND kind = 'computer'`

	// ServiceStateTableSQL is home's durable supervisor state (I0.7 rule 5):
	// the restart times and the alarm fields survive a vmctl restart, which
	// every services deploy causes. The catalog is the only authority for
	// desired; there is no operator epoch in slice 1.
	ServiceStateTableSQL = `CREATE TABLE IF NOT EXISTS service_state (
  name        VARCHAR(31) NOT NULL PRIMARY KEY CHECK (name ~ '^[a-z][a-z0-9-]{1,30}$'),
  restarts    TEXT        NOT NULL DEFAULT '[]',
  held_at     TIMESTAMPTZ NULL,
  held_reason TEXT        NOT NULL DEFAULT '',
  updated_at  TIMESTAMPTZ NOT NULL
)`
)

// Supervisor bounds (I0.7 rule 5).
const (
	ServiceRestartWindow = time.Hour
	ServiceMaxRestarts   = 3
)

// ServiceState is one row of service_state. Restarts is stored as a JSON array
// of RFC3339Nano UTC times in the `restarts` column, newest last. HeldAt and
// HeldReason are for the alarm only: the hold itself is DERIVED from Restarts
// (HeldNow). S1's placement.Store returns this type (placement imports this
// package; this package imports nothing of the repository).
type ServiceState struct {
	Name       string
	Restarts   []time.Time
	HeldAt     *time.Time // set when a restart was refused, cleared by the next append
	HeldReason string
	UpdatedAt  time.Time
}

// HeldNow reports whether the supervisor must leave the service down at now:
// at least max restarts are inside the window. It lifts by itself when fewer
// remain (the computer watcher's rule), and survives a vmctl restart because
// the times are stored.
//
// RESIDUAL (named, not fixed): the times are home's wall clock. A step back
// extends a hold (safe); a step forward and back can lift one early while real
// restarts are still inside the window. The contract has no monotonic source.
// max <= 0 fails closed: always held.
func HeldNow(restarts []time.Time, now time.Time, window time.Duration, max int) bool {
	if max <= 0 {
		return true
	}
	n := 0
	for _, t := range restarts {
		if t.After(now.Add(-window)) {
			n++
		}
	}
	return n >= max
}

// ApplyRestart is the supervisor's bound, one rule for the real store and the
// fake (I0.9 RecordServiceRestart): prev are the restarts on record. Times at
// or before at-window are dropped; if max remain inside the window the restart
// is REFUSED (held=true, next is the pruned list, the new time is not
// appended; the caller writes held_at and held_reason); otherwise it is
// appended (held=false; the caller clears held_at and held_reason).
func ApplyRestart(prev []time.Time, at time.Time, window time.Duration, max int) (next []time.Time, held bool) {
	if max <= 0 {
		return prev, true
	}
	for _, t := range prev {
		if t.After(at.Add(-window)) {
			next = append(next, t)
		}
	}
	if len(next) >= max {
		return next, true
	}
	return append(next, at), false
}
