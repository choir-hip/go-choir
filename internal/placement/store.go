// Package placement is the control plane's record of which site may run which
// computer (docs/design/multi-host-2026-12-02.md, section 2): the `sites` and
// `placements` tables of the PostgreSQL `control` database.
//
// The home's vmctl is the only writer. Every change to an existing row is a
// compare-and-swap on `epoch`: the writer names the epoch it read, and a row
// that has moved on refuses the write with ErrStale. A computer's epoch is
// never reset: removing a computer leaves a tombstone, so a computer created
// again under the same stable id takes the next epoch and a realization from
// before the removal cannot pass for the new one.
package placement

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// DefaultHomeSiteID is "node-b", the id the home host has always had. Which
// site is home is the sites table's to say (Store.HomeSite); this name is the
// default of VMCTL_SITE_ID, the seed of the test constructor NewStore, and
// nothing else (TestDefaultHomeSiteIDIsUsedOnlyWhereItIsAllowed).
const DefaultHomeSiteID = "node-b"

// Site roles (design, section 1).
const (
	RoleHome = "home"
	RoleSite = "site"
	RoleEdge = "edge"
)

// Site states (design, section 2.1).
const (
	SiteJoining     = "joining"
	SiteActive      = "active"
	SiteDraining    = "draining"
	SiteUnreachable = "unreachable"
	SiteLost        = "lost"
	SiteRetired     = "retired"
)

// Placement states. Removed is a tombstone: the computer is gone, its epoch
// is kept.
const (
	StatePlaced     = "placed"
	StateMoving     = "moving"
	StateRecovering = "recovering"
	StateRemoved    = "removed"
)

var (
	// ErrStale is a compare-and-swap that lost: the row's epoch is not the
	// one the writer named.
	ErrStale = errors.New("placement: stale epoch")
	// ErrNotFound is a read or write of a row that does not exist.
	ErrNotFound = errors.New("placement: not found")
	// ErrInvalid is a value the tables do not admit.
	ErrInvalid = errors.New("placement: invalid value")
	// ErrHomeMismatch: the database says a different site is home than the
	// one this vmctl is. Permanent: the process must not start.
	ErrHomeMismatch = errors.New("placement: this site is not the database's home")
	// ErrNoHome: no site holds the home role (a fresh database), or the only
	// holder is retired (a retired site is never home). Nothing guesses.
	ErrNoHome = errors.New("placement: no site holds the home role")
	// ErrManyHomes: more than one row holds the home role (the unique index
	// makes this impossible on a current database).
	ErrManyHomes = errors.New("placement: more than one site holds the home role")
)

var siteStates = map[string]bool{
	SiteJoining: true, SiteActive: true, SiteDraining: true,
	SiteUnreachable: true, SiteLost: true, SiteRetired: true,
}

var placementStates = map[string]bool{
	StatePlaced: true, StateMoving: true, StateRecovering: true, StateRemoved: true,
}

// ValidSiteState reports whether s is a site state.
func ValidSiteState(s string) bool { return siteStates[s] }

const schema = `
CREATE TABLE IF NOT EXISTS sites (
  site_id VARCHAR(64) NOT NULL PRIMARY KEY,
  host_key_id VARCHAR(128) NOT NULL DEFAULT '',
  class VARCHAR(32) NOT NULL,
  roles VARCHAR(64) NOT NULL,
  arch VARCHAR(32) NOT NULL DEFAULT '',
  backend VARCHAR(32) NOT NULL DEFAULT '',
  capacity TEXT NOT NULL DEFAULT '{}',
  endpoint TEXT NOT NULL DEFAULT '',
  last_heartbeat TIMESTAMPTZ NULL,
  state VARCHAR(16) NOT NULL,
  epoch BIGINT NOT NULL CHECK (epoch >= 1),
  updated_at TIMESTAMPTZ NOT NULL,
  CONSTRAINT sites_state_check CHECK (state IN ('joining','active','draining','unreachable','lost','retired'))
);
CREATE TABLE IF NOT EXISTS placements (
  computer_id VARCHAR(96) NOT NULL PRIMARY KEY,
  site_id VARCHAR(64) NOT NULL REFERENCES sites(site_id),
  epoch BIGINT NOT NULL CHECK (epoch >= 1),
  state VARCHAR(16) NOT NULL,
  target_site_id VARCHAR(64) NOT NULL DEFAULT '',
  reason TEXT NOT NULL DEFAULT '',
  updated_at TIMESTAMPTZ NOT NULL,
  CONSTRAINT placements_state_check CHECK (state IN ('placed','moving','recovering','removed'))
);
CREATE INDEX IF NOT EXISTS placements_site ON placements (site_id);
CREATE TABLE IF NOT EXISTS site_guests (
  site_id VARCHAR(64) NOT NULL REFERENCES sites(site_id),
  address VARCHAR(64) NOT NULL,
  computer_id VARCHAR(96) NOT NULL,
  epoch BIGINT NOT NULL CHECK (epoch >= 1),
  user_id VARCHAR(128) NOT NULL DEFAULT '',
  desktop_id VARCHAR(128) NOT NULL DEFAULT '',
  vm_id VARCHAR(128) NOT NULL DEFAULT '',
  bound_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (site_id, address)
);
CREATE INDEX IF NOT EXISTS site_guests_computer ON site_guests (computer_id);
` + sc.ServiceStateTableSQL + `;`

// Site is one row of `sites`.
type Site struct {
	ID        string   `json:"site_id"`
	HostKeyID string   `json:"host_key_id"`
	Class     string   `json:"class"`
	Roles     []string `json:"roles"`
	Arch      string   `json:"arch"`
	Backend   string   `json:"backend"`
	Capacity  string   `json:"capacity"`
	// Endpoint is where home's vmctl reaches this site's vmctl (over the tunnel):
	// read at the time of every move. Empty for home itself and for a site not yet
	// enrolled with one.
	Endpoint      string     `json:"endpoint"`
	LastHeartbeat *time.Time `json:"last_heartbeat,omitempty"`
	State         string     `json:"state"`
	Epoch         int64      `json:"epoch"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// HasRole reports whether the site holds role.
func (s Site) HasRole(role string) bool {
	for _, r := range s.Roles {
		if r == role {
			return true
		}
	}
	return false
}

// Placement is one row of `placements`.
type Placement struct {
	ComputerID   string `json:"computer_id"`
	SiteID       string `json:"site_id"`
	Epoch        int64  `json:"epoch"`
	State        string `json:"state"`
	TargetSiteID string `json:"target_site_id,omitempty"`
	Reason       string `json:"reason,omitempty"`
	// Stuck is a fact of the row (station M5): a cold move that cannot finish
	// or undo itself says so here, in the same write where it can, and the
	// resolver, vmctl's health count and the logs read this column and nothing
	// else. A receipt file is a report. "" means not stuck. Every write that
	// changes the epoch or completes a move clears it.
	Stuck string `json:"stuck,omitempty"`
	// Kind is "computer" or "service" (servicecontract.KindComputer and
	// KindService): the id's form, held by a CHECK in the database. Every
	// computer path reads, writes and fences kind = 'computer' rows only.
	Kind      string    `json:"kind"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Stuck kinds (station M5). A stuck mark is "<kind>@<step>": the kind says what
// the operator may do, the step says where the move stopped. Nothing is undone
// by the move itself; the operator resumes or abandons (docs/reference/COLD-MOVE.md).
const (
	StuckHolding = "holding" // a placed row: the intent to hold the image is written; no move has written its row
	StuckFailed  = "failed"  // a step failed or was in doubt; nothing was undone
	// StuckAddressHeld: the mover's bind of the target's guest address was refused
	// (another computer holds it). One exit: resume, once the holder is gone.
	StuckAddressHeld = "address_held"
	// StuckAddressRefused: the site reported an address that is not a guest address
	// (not canonical, loopback, unspecified, multicast, or outside the site's declared
	// pools). One exit: resume, once the site reports a proper one.
	StuckAddressRefused = "address_refused"
	StuckAbandoning     = "abandoning" // the operator's abandon is under way (claimed): re-run abandon to finish it
	StuckTapeAhead      = "tape_ahead" // an abandon was refused: the tape moved, or no head was recorded
)

// ErrMoveInProgress: a generic writer met a moving, recovering or stuck row. Not a
// stale epoch: the caller must not retry it.
var ErrMoveInProgress = errors.New("placement: a move is in progress or stuck on this row")

// StuckDiverged: the target appended after it was fenced, after the abandon's
// claim. It exists only on a `recovering` row and no act of the mover accepts it:
// stop and fetch the lead and the owner (COLD-MOVE.md).
const StuckDiverged = "diverged"

// ErrMarkRefused: a stuck write the row's CURRENT mark forbids (an abandon under
// way is not downgraded to another kind). Not a stale epoch.
var ErrMarkRefused = errors.New("placement: stuck mark refused by the current mark")

// ErrWrongKind is a call for one kind of principal made with the other: a
// computer path given a service id ("service:<name>"), or the reverse. It is a
// typed servicecontract refusal (wrong_kind), so errors.Is and CodeOf both see it.
var ErrWrongKind error = sc.Refuse(sc.CodeWrongKind, "placement: wrong kind of principal for this call")

// ErrSiteChangeRefused: the catalog does not move a service. Typed
// (site_change_refused) as well as a sentinel.
var ErrSiteChangeRefused error = sc.Refuse(sc.CodeSiteChangeRefused, "placement: a service is not moved by the catalog: remove it, and an operator deletes its disk, first")

// guardComputer is the first line of every computer writer: servicecontract's
// CheckComputerID, wrong_kind for any id the route fence would refuse (a service
// form in any ASCII case, empty, control characters, edge spaces, over 96
// bytes), so no lookalike row is written that no route could then address.
//
// Ids are trimmed everywhere in this package (a padded id names the trimmed
// row, as before), so the rule is applied to the trimmed id; an id that is
// empty after trimming is left to each method's own required-value check (it
// can write nothing: Ensure and BindSiteGuest refuse it as invalid, and a
// writer that matches on it finds no row).
func guardComputer(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	if err := sc.CheckComputerID(id); err != nil {
		return fmt.Errorf("%w: %v", ErrWrongKind, err)
	}
	return nil
}

// GuardComputer is guardComputer for callers outside the package (the mover
// refuses a service id before it takes any lock): ErrWrongKind for any id that
// is not a computer id.
func GuardComputer(id string) error { return guardComputer(id) }

// StuckMark builds "<kind>@<step>".
func StuckMark(kind, step string) string { return kind + "@" + step }

// SplitStuck is the kind and step of a stuck mark ("" and "" for none).
func SplitStuck(mark string) (kind, step string) {
	kind, step, _ = strings.Cut(mark, "@")
	return kind, step
}

// ClaimsSite reports whether the row says where the computer is. A removed row
// (a tombstone, kept for its epoch) does not: it is routed, and answered by
// vmctl, as a computer with no placement. vmctl's resolve, the proxy's decision
// and the proxy's reading of a vmctl answer all use this one predicate.
func (p Placement) ClaimsSite() bool { return p.State != StateRemoved }

// Store reads and writes the two tables.
type Store struct {
	db  *sql.DB
	now func() time.Time
	// seedDefault: EnsureSchema seeds node-b as home when no row holds the role,
	// as it always did. Only NewStore (tests) sets it; a production store
	// (NewControlStore) never creates a home row: only a home vmctl does, with
	// its own id (SeedHome).
	seedDefault bool

	homeMu sync.Mutex
	homeID string // the home read once, kept for the life of the process

	tunnelMu sync.RWMutex
	tunnel   Tunnel
}

// NewStore returns a Store over the control database for TESTS: its
// EnsureSchema seeds node-b as home on a database with no home row. A process
// uses NewControlStore.
func NewStore(db *sql.DB) *Store { return &Store{db: db, now: time.Now, seedDefault: true} }

// NewControlStore returns the Store a process runs on. Its EnsureSchema makes
// the tables and never a home row.
func NewControlStore(db *sql.DB) *Store { return &Store{db: db, now: time.Now} }

// HomeSite is the id of the one site that holds the home role, whatever its
// state: read from the table once, then kept for the life of the process (home
// changes only with every service stopped, AdoptHome). No row is ErrNoHome; two
// rows is ErrManyHomes. Nothing guesses.
func (s *Store) HomeSite(ctx context.Context) (string, error) {
	if err := s.check(); err != nil {
		return "", err
	}
	s.homeMu.Lock()
	defer s.homeMu.Unlock()
	if s.homeID != "" {
		return s.homeID, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT site_id FROM sites WHERE `+holdsHomeSQL+` ORDER BY site_id`)
	if err != nil {
		return "", fmt.Errorf("placement: read the home site: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return "", fmt.Errorf("placement: read the home site: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("placement: read the home site: %w", err)
	}
	switch {
	case len(ids) == 0:
		return "", fmt.Errorf("%w: the sites table has no home row (a home vmctl seeds its own on a fresh database)", ErrNoHome)
	case len(ids) > 1:
		return "", fmt.Errorf("%w: %s", ErrManyHomes, strings.Join(ids, ", "))
	}
	// Home is the role, not admission: a draining home is still home (the
	// placements endpoint, the mover that moves computers off it and the
	// watcher all need it to be).
	s.homeID = ids[0]
	return s.homeID, nil
}

// holdsHomeSQL is the ONE rule for who is home: the row that holds the home role
// in the comma-separated roles column, whatever its state (a draining home is
// still home) EXCEPT retired (a retired site is never home). The unique index
// sites_one_home is over the same predicate, so at most one row can; HomeSite,
// SeedHome and AdoptHome apply the same rule in code (isHomeRow).
const holdsHomeSQL = `position(',home,' in ',' || roles || ',') > 0 AND state <> 'retired'`

// isHomeRow is holdsHomeSQL for a row read into memory.
func isHomeRow(roles []string, state string) bool {
	if state == SiteRetired {
		return false
	}
	for _, r := range roles {
		if r == RoleHome {
			return true
		}
	}
	return false
}

// kindLockTimeout bounds every wait of the kind step's transaction (the schema
// advisory lock and the table lock), and kindStatementTimeout the precheck and the
// ADD: a conflicting long transaction makes the start FAIL visibly (and the
// restart retry) instead of hanging the boot.
var (
	kindLockTimeout      = 10 * time.Second
	kindStatementTimeout = 30 * time.Second
)

// adoptLockTimeout is how long AdoptHome waits for a lock before it refuses:
// with every service stopped nothing holds one.
var adoptLockTimeout = 10 * time.Second

// homeLockSQL serialises every act that settles who is home: a seed and an
// adoption.
const homeLockSQL = `SELECT pg_advisory_xact_lock(hashtextextended('go-choir placement home', 0))`

func (s *Store) check() error {
	if s == nil || s.db == nil {
		return fmt.Errorf("placement: SQL database is required")
	}
	return nil
}

// EnsureSchema creates the tables and the one site row of today's cloud
// (node-b: home, site and edge). Both steps are idempotent, and an existing
// site row is never rewritten: an operator's state change survives a restart.
func (s *Store) EnsureSchema(ctx context.Context) error {
	if err := s.check(); err != nil {
		return err
	}
	// At steady state this step executes no DDL: every statement is guarded by a
	// read of the catalog, and nothing is ever dropped and added again.
	// EVERY object the schema text creates is named in this read. One left out is
	// never created on a database that already has the others: site_guests was,
	// and Node B's control database went without it (2026-12-05).
	var tablesReady bool
	if err := s.db.QueryRowContext(ctx, `SELECT to_regclass('sites') IS NOT NULL AND to_regclass('placements') IS NOT NULL AND to_regclass('placements_site') IS NOT NULL
		AND to_regclass('site_guests') IS NOT NULL AND to_regclass('site_guests_computer') IS NOT NULL
		AND to_regclass('service_state') IS NOT NULL`).Scan(&tablesReady); err != nil {
		return fmt.Errorf("placement: read the catalog: %w", err)
	}
	if !tablesReady {
		if err := s.createSchema(ctx); err != nil {
			return err
		}
	}
	// A sites table from before enrolment has no endpoint column: add it (one
	// catalog read at steady state, no DDL).
	var hasEndpoint bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = 'sites'::regclass AND attname = 'endpoint' AND NOT attisdropped)`).Scan(&hasEndpoint); err != nil {
		return fmt.Errorf("placement: read the sites endpoint column: %w", err)
	}
	if !hasEndpoint {
		if err := s.ddl(ctx, `ALTER TABLE sites ADD COLUMN IF NOT EXISTS endpoint TEXT NOT NULL DEFAULT ''`, "42701"); err != nil {
			return err
		}
	}
	// The table is resolved by one rule, the search path, exactly as the CREATE does.
	var colType sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT format_type(atttypid, atttypmod) FROM pg_attribute WHERE attrelid = 'placements'::regclass AND attname = 'stuck' AND NOT attisdropped`).Scan(&colType)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("placement: read the stuck column: %w", err)
	}
	if !colType.Valid {
		if err := s.ddl(ctx, `ALTER TABLE placements ADD COLUMN IF NOT EXISTS stuck TEXT NOT NULL DEFAULT ''`, "42701"); err != nil {
			return err
		}
	} else if colType.String != "text" {
		if err := s.ddl(ctx, `ALTER TABLE placements ALTER COLUMN stuck TYPE TEXT`); err != nil {
			return err
		}
	}
	// The kind of a row (service VMs, station S1): the column, then the CHECK that
	// ties it to the id's form. Before the backfill below, which is scoped by it.
	if err := s.ensureKind(ctx); err != nil {
		return err
	}
	// A recovering row always carries a mark. Backfill first (expected to touch no
	// row: nothing wrote `recovering` before the mover), then the constraint, then
	// validate it. Only computers: a service row's states are not this rule's.
	res, err := s.db.ExecContext(ctx, sc.PlacementsRecoveringScopeSQL)
	if err != nil {
		return fmt.Errorf("placement: backfill recovering marks: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		log.Printf("<3>placement: %d recovering row(s) had no mark and now say abandoning@unknown: stop and fetch the lead", n)
	}
	var validated bool
	err = s.db.QueryRowContext(ctx, `SELECT convalidated FROM pg_constraint WHERE conname = 'placements_recovering_marked' AND conrelid = 'placements'::regclass`).Scan(&validated)
	if errors.Is(err, sql.ErrNoRows) {
		if err := s.ddl(ctx, `ALTER TABLE placements ADD CONSTRAINT placements_recovering_marked CHECK (state <> 'recovering' OR stuck <> '') NOT VALID`, "42710"); err != nil {
			return err
		}
		validated = false
	} else if err != nil {
		return fmt.Errorf("placement: read the recovering constraint: %w", err)
	}
	if !validated {
		if err := s.ddl(ctx, `ALTER TABLE placements VALIDATE CONSTRAINT placements_recovering_marked`); err != nil {
			return err
		}
	}
	// The mark AdoptHome leaves on the old home, in a column of its own that no
	// enrolment rewrites (one catalog read at steady state).
	var hasFormer bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = 'sites'::regclass AND attname = 'former_home' AND NOT attisdropped)`).Scan(&hasFormer); err != nil {
		return fmt.Errorf("placement: read the sites former_home column: %w", err)
	}
	if !hasFormer {
		if err := s.ddl(ctx, `ALTER TABLE sites ADD COLUMN IF NOT EXISTS former_home BOOLEAN NOT NULL DEFAULT false`, "42701"); err != nil {
			return err
		}
	}
	// The operator stop of a service (S7a): one boolean of the placement row, read only
	// by the service reads (one catalog read at steady state, no DDL).
	var hasOpStop bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = 'placements'::regclass AND attname = 'operator_stopped' AND NOT attisdropped)`).Scan(&hasOpStop); err != nil {
		return fmt.Errorf("placement: read the placements operator_stopped column: %w", err)
	}
	if !hasOpStop {
		if err := s.ddl(ctx, `ALTER TABLE placements ADD COLUMN IF NOT EXISTS operator_stopped BOOLEAN NOT NULL DEFAULT false`, "42701"); err != nil {
			return err
		}
	}
	if err := s.ensureHomeIndex(ctx); err != nil {
		return err
	}
	if s.seedDefault {
		// The test constructor's old behaviour: node-b is home on a database that
		// has no home. A database whose home is another site is left alone.
		if err := s.SeedHome(ctx, DefaultHomeSiteID); err != nil && !errors.Is(err, ErrHomeMismatch) {
			return err
		}
	}
	return nil
}

// ensureKind adds placements.kind and the CHECK that ties it to the id's form
// (servicecontract's SQL, I0.9). Every existing row is a computer and satisfies
// the CHECK. At steady state it is two catalog reads and no DDL. A row whose id
// begins "service:" in a database that has none (it cannot be a computer id) makes
// the CHECK fail loudly here, and vmctl does not start: nothing guesses.
func (s *Store) ensureKind(ctx context.Context) error {
	var hasKind bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = 'placements'::regclass AND attname = 'kind' AND NOT attisdropped)`).Scan(&hasKind); err != nil {
		return fmt.Errorf("placement: read the kind column: %w", err)
	}
	if !hasKind {
		if err := s.ddl(ctx, sc.PlacementsKindColumnSQL, "42701"); err != nil {
			return err
		}
	}
	have, err := kindConstraintExists(ctx, s.db)
	if err != nil {
		return err
	}
	if have {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("placement: kind constraint: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`SET LOCAL lock_timeout = %d`, kindLockTimeout.Milliseconds())); err != nil {
		return fmt.Errorf("placement: kind constraint: %w", err)
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`SET LOCAL statement_timeout = %d`, kindStatementTimeout.Milliseconds())); err != nil {
		return fmt.Errorf("placement: kind constraint: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('go-choir placement schema', 0))`); err != nil {
		return fmt.Errorf("placement: kind constraint: take the schema lock (another start, or a long transaction on placements, holds it; this start fails and is retried): %w", err)
	}
	// Read again inside the lock: a concurrent start may have added it.
	if have, err := kindConstraintExists(ctx, tx); err != nil {
		return err
	} else if have {
		return tx.Commit()
	}
	// The precheck and the ADD see one table: no insert (an older binary's, or a
	// hand's) can land between them and make the ADD fail on a row the precheck
	// did not see. Readers are not blocked.
	if _, err := tx.ExecContext(ctx, `LOCK TABLE placements IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return fmt.Errorf("placement: kind constraint: lock the placements (a long transaction on placements holds a conflicting lock; this start fails and is retried, nothing was changed): %w", err)
	}
	// The ASCII-case rule ("Service:x" is not a computer id) is held by Go
	// (guardComputer, CheckComputerID) and by this precheck, NOT by the CHECK,
	// which ties the lowercase prefix only (the frozen SQL; a text-pinned test
	// of the contract holds it). A row of that form written by anything but this
	// store would be listed but refused by every guard: no slice-1 writer exists.
	// A computer row the route fence would refuse (a legacy id beginning
	// "service:" in any case, empty, control characters, edge spaces, over 96
	// bytes) would pass the CHECK, or abort it, and become unaddressable: the
	// step refuses and names them. It never rewrites a computer row.
	bad, err := readIDs(ctx, tx, sc.PlacementsKindPrecheckSQL)
	if err != nil {
		return fmt.Errorf("placement: precheck the kind constraint (read of the precheck): %w", err)
	}
	if len(bad) > 0 {
		quoted := make([]string, len(bad))
		for i, id := range bad {
			quoted[i] = fmt.Sprintf("%q", id)
		}
		return fmt.Errorf("placement: the kind constraint was not added: placements has computer row(s) whose id is not a computer id (first five: %s); rename each row (update computer_id) by hand in the control database, then start again. Do NOT delete the placement of a live computer: with no row nothing admits its start and the running VM is stranded", strings.Join(quoted, ", "))
	}
	if _, err := tx.ExecContext(ctx, sc.PlacementsKindConstraintSQL); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "42710" {
			return nil // the deferred rollback ends the transaction; the constraint is there
		}
		return fmt.Errorf("placement: add the kind constraint (a row whose id and kind disagree?): %w", err)
	}
	return tx.Commit()
}

// kindConstraintExists reads sc.PlacementsKindConstraintExistsSQL, which is
// `SELECT 1 FROM pg_constraint WHERE ...`: it returns NO ROW when the constraint
// is absent (an `EXISTS (...)` form would always return a row and the constraint
// would never be added; TestTheKindConstraintExistsAfterSchemaOnALegacyTable
// fails if the ADD is ever skipped).
func kindConstraintExists(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (bool, error) {
	var one int
	switch err := q.QueryRowContext(ctx, sc.PlacementsKindConstraintExistsSQL).Scan(&one); {
	case err == nil:
		return true, nil
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	default:
		return false, fmt.Errorf("placement: read the kind constraint: %w", err)
	}
}

// ensureHomeIndex makes the database itself refuse a second home: a unique
// index over the rows that hold the home role. On today's database, which has
// exactly one such row, it is created in place; with two it fails loudly. One
// catalog read at steady state.
func (s *Store) ensureHomeIndex(ctx context.Context) error {
	var have bool
	if err := s.db.QueryRowContext(ctx, `SELECT to_regclass('sites_one_home') IS NOT NULL`).Scan(&have); err != nil {
		return fmt.Errorf("placement: read the catalog: %w", err)
	}
	if have {
		// Whatever is named sites_one_home must be a unique index: a plain one
		// of the same name would let a second home in and pass for the guard.
		var unique bool
		if err := s.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT indisunique FROM pg_index WHERE indexrelid = to_regclass('sites_one_home')), false)`).Scan(&unique); err != nil {
			return fmt.Errorf("placement: read the home index: %w", err)
		}
		if !unique {
			return errors.New("placement: sites_one_home exists but is not a unique index: drop it and start again, so that the database can refuse a second home")
		}
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("placement: home index: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('go-choir placement schema', 0))`); err != nil {
		return fmt.Errorf("placement: home index: take the schema lock: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS sites_one_home ON sites ((true)) WHERE `+holdsHomeSQL); err != nil {
		return fmt.Errorf("placement: home index (two rows hold the home role?): %w", err)
	}
	return tx.Commit()
}

type rowQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// readSites reads every site's roles: the ids that hold the home role, and
// each site's roles.
func readSites(ctx context.Context, q rowQuerier) (holders []string, roles map[string][]string, states map[string]string, err error) {
	rows, err := q.QueryContext(ctx, `SELECT site_id, roles, state FROM sites ORDER BY site_id`)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("placement: read the sites: %w", err)
	}
	defer rows.Close()
	roles, states = map[string][]string{}, map[string]string{}
	for rows.Next() {
		var id, r, st string
		if err := rows.Scan(&id, &r, &st); err != nil {
			return nil, nil, nil, fmt.Errorf("placement: read the sites: %w", err)
		}
		roles[id], states[id] = splitRoles(r), st
		if isHomeRow(roles[id], st) {
			holders = append(holders, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, fmt.Errorf("placement: read the sites: %w", err)
	}
	return holders, roles, states, nil
}

// SeedHome is the one way a home row comes to exist, and only a vmctl in the
// home role calls it, with its own site id. In one transaction under the home
// lock: if no row holds the home role (a fresh database) the row for id is
// inserted with the home roles; then the table is read again inside the lock,
// and the answer must be exactly id. A different holder is ErrHomeMismatch
// naming both ids: the database is the authority, a start never changes it
// (`vmctl adopt-home` does). Two vmctls seeding at once with different ids
// leave one home row and refuse the loser.
func (s *Store) SeedHome(ctx context.Context, id string) error {
	if err := s.check(); err != nil {
		return err
	}
	id = strings.TrimSpace(id)
	if !ValidSiteID(id) {
		return fmt.Errorf("%w: %q is not a site id", ErrInvalid, id)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("placement: seed home: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, homeLockSQL); err != nil {
		return fmt.Errorf("placement: seed home: take the home lock: %w", err)
	}
	holders, _, _, err := readSites(ctx, tx)
	if err != nil {
		return err
	}
	if len(holders) == 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO sites
		(site_id, host_key_id, class, roles, arch, backend, capacity, state, epoch, updated_at)
		VALUES (?, '', 'server', ?, 'x86_64', 'firecracker', '{}', ?, 1, ?)
		ON CONFLICT (site_id) DO NOTHING`,
			id, joinRoles([]string{RoleHome, RoleSite, RoleEdge}), SiteActive, s.now().UTC()); err != nil {
			return fmt.Errorf("placement: seed %s: %w", id, err)
		}
		if holders, _, _, err = readSites(ctx, tx); err != nil {
			return err
		}
	}
	switch {
	case len(holders) == 1 && holders[0] == id:
		return tx.Commit()
	case len(holders) == 0:
		return fmt.Errorf("%w: this vmctl's site is %s, whose row exists without the home role, and no site holds the home role (only manual edits make this state). Nothing was promoted: remove that row, or grant the role to the right site by hand, in the control database; `vmctl adopt-home` cannot help when no site is home", ErrHomeMismatch, id)
	}
	return fmt.Errorf("%w: this vmctl's site is %s but the sites table's home is %s. A home vmctl starts only on the site the database names; change home with `vmctl adopt-home <old-home> <new-home>` (services stopped)", ErrHomeMismatch, id, strings.Join(holders, ", "))
}

// AdoptResult says what AdoptHome did and what the old home still lacks.
type AdoptResult struct {
	Changed     bool // the roles moved
	AlreadyDone bool // the exact pair was adopted before: nothing written
	// FromHostKeyID and FromEndpoint are the old home's site row's: a home is
	// seeded with neither, and a site needs both to be placed on or moved to.
	FromHostKeyID string
	FromEndpoint  string
}

// AdoptHome makes `to` home in place of `from` in one transaction: the home
// and edge roles move from `from` (which keeps `site` and is marked as a former
// home, in a column of its own) to `to`. It is the operator's act (`vmctl
// adopt-home`), and is called from nowhere else.
//
// The contract is that EVERY SERVICE IS STOPPED. The checks are a snapshot, not
// a guard against writers: under the home lock, with both site rows locked and
// the placements table share-locked for the transaction, it refuses unless
// `from` alone holds the home role (a retired site never does) and `to` exists
// and is active; and it refuses while any placement that is not `removed` names
// `from` as its site or target (a home is adopted away only when it holds no
// computers), or while any placement is moving or recovering or carries a stuck
// mark. A lock it cannot get within adoptLockTimeout is a refusal that says to
// stop the services. It is quiet only for the exact pair already adopted: `to`
// holds home and `from` is the former home; reversed arguments, or a site that
// never was home, are an error that says nothing changed.
//
// It does not refuse a `from` that has no host key or endpoint (a home row is
// seeded with neither): enrolling the old home as a site, so that computers can
// be placed on it again, is a separate, later act; with no computers on it,
// nothing needs it before then.
func (s *Store) AdoptHome(ctx context.Context, from, to string) (AdoptResult, error) {
	var res AdoptResult
	if err := s.check(); err != nil {
		return res, err
	}
	from, to = strings.TrimSpace(from), strings.TrimSpace(to)
	if !ValidSiteID(from) || !ValidSiteID(to) {
		return res, fmt.Errorf("%w: adopt home needs two site ids, got %q and %q", ErrInvalid, from, to)
	}
	if from == to {
		return res, fmt.Errorf("%w: adopt home from and to are both %s", ErrInvalid, from)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return res, fmt.Errorf("placement: adopt home: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// A lock that cannot be had is a refusal, not a wait: with every service
	// stopped nothing holds one.
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`SET LOCAL lock_timeout = %d`, adoptLockTimeout.Milliseconds())); err != nil {
		return res, fmt.Errorf("placement: adopt home: %w", err)
	}
	if _, err := tx.ExecContext(ctx, homeLockSQL); err != nil {
		return res, adoptLockErr("take the home lock", err)
	}
	lock, err := tx.QueryContext(ctx, `SELECT site_id FROM sites WHERE site_id IN (?, ?) ORDER BY site_id FOR UPDATE`, from, to)
	if err != nil {
		return res, adoptLockErr("lock the sites", err)
	}
	for lock.Next() {
	}
	lockErr := lock.Err()
	lock.Close()
	if lockErr != nil {
		return res, adoptLockErr("lock the sites", lockErr)
	}
	// The placement checks below read the table as it is now; the share lock
	// holds writers off until the transaction ends, so what they saw is what
	// stands. The contract is still "every service stopped": the checks are a
	// snapshot, and a service that starts after this transaction is not held.
	if _, err := tx.ExecContext(ctx, `LOCK TABLE placements IN SHARE MODE`); err != nil {
		return res, adoptLockErr("lock the placements", err)
	}
	holders, roles, states, err := readSites(ctx, tx)
	if err != nil {
		return res, err
	}
	fromRoles, haveFrom := roles[from]
	_, haveTo := roles[to]
	if states[from] == SiteRetired || states[to] == SiteRetired {
		return res, fmt.Errorf("%w: adopt home: a retired site is never home (from %s is %q, to %s is %q)", ErrInvalid, from, states[from], to, states[to])
	}
	var fromFormerHome bool
	if haveFrom {
		if err := tx.QueryRowContext(ctx, `SELECT host_key_id, endpoint, former_home FROM sites WHERE site_id = ?`, from).Scan(&res.FromHostKeyID, &res.FromEndpoint, &fromFormerHome); err != nil {
			return res, fmt.Errorf("placement: adopt home: %w", err)
		}
	}
	has := func(rs []string, r string) bool {
		for _, x := range rs {
			if x == r {
				return true
			}
		}
		return false
	}
	if len(holders) == 1 && holders[0] == to {
		// Quiet only when the caller cannot be mistaken: `from` is the site an
		// earlier adoption took the role from (it carries the mark written
		// below). Reversed arguments, or a plain site that never was home, are
		// errors that say nothing changed.
		if haveFrom && !has(fromRoles, RoleHome) && !has(fromRoles, RoleEdge) && has(fromRoles, RoleSite) && fromFormerHome {
			res.AlreadyDone = true
			return res, nil
		}
		return res, fmt.Errorf("%w: adopt home: %s is already home and %s never was; nothing changed", ErrInvalid, to, from)
	}
	if len(holders) != 1 || holders[0] != from {
		return res, fmt.Errorf("%w: adopt home from %s: the home role is held by %v, not by %s alone", ErrInvalid, from, holders, from)
	}
	if !haveTo {
		return res, fmt.Errorf("%w: adopt home to %s: no such site (enrol it first)", ErrNotFound, to)
	}
	var toState string
	if err := tx.QueryRowContext(ctx, `SELECT state FROM sites WHERE site_id = ?`, to).Scan(&toState); err != nil {
		return res, fmt.Errorf("placement: adopt home: %w", err)
	}
	if toState != SiteActive {
		return res, fmt.Errorf("%w: adopt home to %s: the site is %s, not active", ErrInvalid, to, toState)
	}
	for _, c := range []struct {
		what, query string
		args        []any
	}{
		{"computers or services still placed on or moving to " + from + " (move them off first; a service is removed from the catalog first)", `SELECT computer_id FROM placements WHERE state <> 'removed' AND (site_id = ? OR target_site_id = ?) ORDER BY computer_id LIMIT 5`, []any{from, from}},
		{"placements that are moving or recovering, or carry a stuck mark (finish or abandon them first)", `SELECT computer_id FROM placements WHERE state IN ('moving', 'recovering') OR stuck <> '' ORDER BY computer_id LIMIT 5`, nil},
	} {
		ids, err := readIDs(ctx, tx, c.query, c.args...)
		if err != nil {
			return res, err
		}
		if len(ids) > 0 {
			return res, fmt.Errorf("%w: adopt home: %s: %s", ErrInvalid, c.what, strings.Join(ids, ", "))
		}
	}
	without := func(rs []string, drop ...string) []string {
		var out []string
		for _, r := range rs {
			keep := true
			for _, d := range drop {
				keep = keep && r != d
			}
			if keep {
				out = append(out, r)
			}
		}
		return out
	}
	with := func(rs []string, add ...string) []string { return append(without(rs, add...), add...) }
	now := s.now().UTC()
	if _, err := tx.ExecContext(ctx, `UPDATE sites SET roles = ?, former_home = true, updated_at = ? WHERE site_id = ?`,
		joinRoles(with(without(fromRoles, RoleHome, RoleEdge), RoleSite)), now, from); err != nil {
		return res, fmt.Errorf("placement: adopt home: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sites SET roles = ?, updated_at = ? WHERE site_id = ?`,
		joinRoles(with(roles[to], RoleHome, RoleEdge, RoleSite)), now, to); err != nil {
		return res, fmt.Errorf("placement: adopt home: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("placement: adopt home: %w", err)
	}
	s.homeMu.Lock()
	s.homeID = ""
	s.homeMu.Unlock()
	res.Changed = true
	return res, nil
}

// adoptLockErr turns a lock that could not be had in time into the refusal it is.
func adoptLockErr(what string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "55P03" {
		return fmt.Errorf("%w: adopt home: could not %s in time: something is writing placements or sites; stop every service on both hosts and run it again", ErrInvalid, what)
	}
	return fmt.Errorf("placement: adopt home: %s: %w", what, err)
}

// readIDs reads one column of ids and the error of the cursor.
func readIDs(ctx context.Context, q rowQuerier, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("placement: adopt home: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("placement: adopt home: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("placement: adopt home: %w", err)
	}
	return ids, nil
}

// createSchema runs the schema text with one creator at a time. CREATE ... IF NOT
// EXISTS is not safe between sessions (two that both miss the object both try to
// create it, and the loser fails on the catalog's unique index, or the two
// deadlock on the lock of sites), and several services run this step at their
// start. A transaction-level advisory lock serialises them: the second waits,
// then finds every object and creates nothing. The lock is taken before any DDL
// and freed by the commit or the rollback.
func (s *Store) createSchema(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("placement: ensure schema: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('go-choir placement schema', 0))`); err != nil {
		return fmt.Errorf("placement: ensure schema: take the schema lock: %w", err)
	}
	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("placement: ensure schema: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("placement: ensure schema: %w", err)
	}
	return nil
}

func joinRoles(roles []string) string {
	out := append([]string(nil), roles...)
	sort.Strings(out)
	uniq := out[:0]
	for i, r := range out {
		if i == 0 || r != out[i-1] {
			uniq = append(uniq, r)
		}
	}
	return strings.Join(uniq, ",")
}

func splitRoles(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

const siteColumns = `site_id, host_key_id, class, roles, arch, backend, capacity, endpoint, last_heartbeat, state, epoch, updated_at`

func scanSite(row interface{ Scan(...any) error }) (Site, error) {
	var site Site
	var roles string
	var beat sql.NullTime
	if err := row.Scan(&site.ID, &site.HostKeyID, &site.Class, &roles, &site.Arch, &site.Backend,
		&site.Capacity, &site.Endpoint, &beat, &site.State, &site.Epoch, &site.UpdatedAt); err != nil {
		return Site{}, err
	}
	site.Roles = splitRoles(roles)
	if beat.Valid {
		t := beat.Time
		site.LastHeartbeat = &t
	}
	return site, nil
}

// Site reads one site row.
func (s *Store) Site(ctx context.Context, id string) (Site, error) {
	if err := s.check(); err != nil {
		return Site{}, err
	}
	id = strings.TrimSpace(id)
	site, err := scanSite(s.db.QueryRowContext(ctx, `SELECT `+siteColumns+` FROM sites WHERE site_id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Site{}, ErrNotFound
	}
	if err != nil {
		return Site{}, fmt.Errorf("placement: read site %s: %w", id, err)
	}
	return site, nil
}

// Sites lists every site.
func (s *Store) Sites(ctx context.Context) ([]Site, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+siteColumns+` FROM sites ORDER BY site_id`)
	if err != nil {
		return nil, fmt.Errorf("placement: list sites: %w", err)
	}
	defer rows.Close()
	var out []Site
	for rows.Next() {
		site, err := scanSite(rows)
		if err != nil {
			return nil, fmt.Errorf("placement: scan site: %w", err)
		}
		out = append(out, site)
	}
	return out, rows.Err()
}

// SetSiteState is a compare-and-swap on the site's epoch: it sets the state
// and bumps the epoch only if the row is still at expectedEpoch.
func (s *Store) SetSiteState(ctx context.Context, id string, expectedEpoch int64, state string) (Site, error) {
	if err := s.check(); err != nil {
		return Site{}, err
	}
	id = strings.TrimSpace(id)
	if !siteStates[state] {
		return Site{}, fmt.Errorf("%w: site state %q", ErrInvalid, state)
	}
	site, err := scanSite(s.db.QueryRowContext(ctx, `UPDATE sites SET state = ?, epoch = epoch + 1, updated_at = ?
		WHERE site_id = ? AND epoch = ? RETURNING `+siteColumns, state, s.now().UTC(), id, expectedEpoch))
	if errors.Is(err, sql.ErrNoRows) {
		// Not written: say why from a read, and report a failed read as itself.
		if _, rerr := s.Site(ctx, id); rerr != nil {
			return Site{}, rerr
		}
		return Site{}, ErrStale
	}
	if err != nil {
		return Site{}, fmt.Errorf("placement: set site %s state: %w", id, err)
	}
	return site, nil
}

const placementColumns = `computer_id, site_id, epoch, state, target_site_id, reason, stuck, kind, updated_at`

func scanPlacement(row interface{ Scan(...any) error }) (Placement, error) {
	var p Placement
	err := row.Scan(&p.ComputerID, &p.SiteID, &p.Epoch, &p.State, &p.TargetSiteID, &p.Reason, &p.Stuck, &p.Kind, &p.UpdatedAt)
	return p, err
}

// Get reads one placement.
func (s *Store) Get(ctx context.Context, computerID string) (Placement, error) {
	if err := s.check(); err != nil {
		return Placement{}, err
	}
	computerID = strings.TrimSpace(computerID)
	p, err := scanPlacement(s.db.QueryRowContext(ctx, `SELECT `+placementColumns+` FROM placements WHERE computer_id = ?`, computerID))
	if errors.Is(err, sql.ErrNoRows) {
		return Placement{}, ErrNotFound
	}
	if err != nil {
		return Placement{}, fmt.Errorf("placement: read %s: %w", computerID, err)
	}
	return p, nil
}

// GetComputer is Get for a caller that means a computer: a service id is
// ErrWrongKind and never read. Every computer path reads through it, so a caller
// added later cannot take a service row for a computer's.
func (s *Store) GetComputer(ctx context.Context, computerID string) (Placement, error) {
	if err := guardComputer(computerID); err != nil {
		return Placement{}, err
	}
	return s.Get(ctx, computerID)
}

// List reads every COMPUTER placement, tombstones included. A service row is
// not a computer's: ListServices reads those.
func (s *Store) List(ctx context.Context) ([]Placement, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+placementColumns+` FROM placements WHERE kind = 'computer' ORDER BY computer_id`)
	if err != nil {
		return nil, fmt.Errorf("placement: list: %w", err)
	}
	defer rows.Close()
	var out []Placement
	for rows.Next() {
		p, err := scanPlacement(rows)
		if err != nil {
			return nil, fmt.Errorf("placement: scan: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Ensure places computerID on siteID at epoch 1 if it has no row. A row that
// exists is returned untouched: the epoch is never bumped here, so a vmctl
// restart or a second backfill changes nothing. Only a tombstone is taken
// over, by compare-and-swap, at the next epoch (the computer is new again).
// created reports whether this call wrote.
func (s *Store) Ensure(ctx context.Context, computerID, siteID string) (p Placement, created bool, err error) {
	if err := s.check(); err != nil {
		return Placement{}, false, err
	}
	computerID, siteID = strings.TrimSpace(computerID), strings.TrimSpace(siteID)
	if computerID == "" || siteID == "" {
		return Placement{}, false, fmt.Errorf("%w: computer and site ids are required", ErrInvalid)
	}
	if err := guardComputer(computerID); err != nil {
		return Placement{}, false, err
	}
	// A tombstone taken over by another writer between our read and our write
	// is read again; a removed row is never answered as if it were placed.
	for attempt := 0; attempt < 5; attempt++ {
		inserted, err := scanPlacement(s.db.QueryRowContext(ctx, `INSERT INTO placements
			(computer_id, site_id, epoch, state, target_site_id, reason, kind, updated_at)
			VALUES (?, ?, 1, ?, '', 'created', 'computer', ?)
			ON CONFLICT (computer_id) DO NOTHING RETURNING `+placementColumns, computerID, siteID, StatePlaced, s.now().UTC()))
		if err == nil {
			return inserted, true, nil // the row this call wrote, not a later read
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Placement{}, false, wrapFK(fmt.Errorf("placement: place %s: %w", computerID, err))
		}
		cur, err := s.Get(ctx, computerID)
		if errors.Is(err, ErrNotFound) {
			continue // removed from under us: insert again
		}
		if err != nil {
			return Placement{}, false, err
		}
		if cur.State != StateRemoved {
			return cur, false, nil
		}
		revived, err := s.cas(ctx, computerID, cur.Epoch, siteID, StatePlaced, "", "recreated")
		if errors.Is(err, ErrStale) || errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return Placement{}, false, err
		}
		return revived, true, nil
	}
	return Placement{}, false, ErrStale
}

// Move is the compare-and-swap of a placement for every writer except the cold
// move: it sets site, state, target and reason and bumps the epoch, only if the row
// is still at expectedEpoch (of two writers that read the same epoch exactly one
// succeeds; the other gets ErrStale). It refuses a row that is moving, recovering
// or stuck, so no generic writer overwrites a move or erases a mark, and it
// refuses to WRITE `recovering`, which only the mover's Rollback and Reclaim do,
// always with an abandoning mark. The callers are Ensure's revival of a tombstone,
// Remove, and vmctl's BumpEpochFenced.
func (s *Store) Move(ctx context.Context, computerID string, expectedEpoch int64, siteID, state, targetSiteID, reason string) (Placement, error) {
	if err := s.check(); err != nil {
		return Placement{}, err
	}
	if err := guardComputer(computerID); err != nil {
		return Placement{}, err
	}
	if !placementStates[state] || state == StateRemoved || state == StateRecovering {
		return Placement{}, fmt.Errorf("%w: placement state %q", ErrInvalid, state)
	}
	return s.cas(ctx, computerID, expectedEpoch, siteID, state, targetSiteID, reason)
}

// CompleteMove is the last step of a cold move (station M5): the row that says
// `moving` from a source to a target becomes `placed` on the target, by
// compare-and-swap on the epoch, WITHOUT bumping it. The epoch of the move is
// the one `Move` wrote when it marked `moving`; it fenced the source then, and
// the target was started under it, so a bump here would fence the target's own
// credentials. It is idempotent: a row already placed on the target at that
// epoch is returned as it is. A row that is anything else (another epoch,
// another target, not moving) is ErrStale.
func (s *Store) CompleteMove(ctx context.Context, computerID string, epoch int64, targetSiteID, reason, stuck string) (Placement, error) {
	if err := s.check(); err != nil {
		return Placement{}, err
	}
	computerID, targetSiteID = strings.TrimSpace(computerID), strings.TrimSpace(targetSiteID)
	if err := guardComputer(computerID); err != nil {
		return Placement{}, err
	}
	if targetSiteID == "" {
		return Placement{}, fmt.Errorf("%w: target site id is required", ErrInvalid)
	}
	p, err := scanPlacement(s.db.QueryRowContext(ctx, `UPDATE placements
		SET site_id = target_site_id, state = ?, target_site_id = '', reason = ?, stuck = ?, updated_at = ?
		WHERE kind = 'computer' AND computer_id = ? AND epoch = ? AND state = ? AND target_site_id = ? RETURNING `+placementColumns,
		StatePlaced, reason, stuck, s.now().UTC(), computerID, epoch, StateMoving, targetSiteID))
	if errors.Is(err, sql.ErrNoRows) {
		cur, rerr := s.Get(ctx, computerID)
		if rerr != nil {
			return Placement{}, rerr
		}
		if cur.Epoch == epoch && cur.State == StatePlaced && cur.SiteID == targetSiteID {
			return cur, nil
		}
		return Placement{}, ErrStale
	}
	if err != nil {
		return Placement{}, fmt.Errorf("placement: complete move of %s: %w", computerID, err)
	}
	return p, nil
}

// SetStuck records (or, with kind "", clears) that a move on the row at exactly
// `epoch` and `state` cannot finish or undo itself. It changes nothing else: not
// the epoch, not the site, not the state. A row that has moved on is ErrStale.
func (s *Store) SetStuck(ctx context.Context, computerID string, epoch int64, state, mark string) error {
	if err := s.check(); err != nil {
		return err
	}
	computerID = strings.TrimSpace(computerID)
	if err := guardComputer(computerID); err != nil {
		return err
	}
	// An abandon under way is never downgraded to another kind: it may be kept,
	// cleared, or turned into a refusal (tape_ahead on a moving row, diverged on a
	// recovering one). Those two exist only on the row states where an act accepts
	// them: tape_ahead is left by resume on a moving row; diverged is for the lead.
	res, err := s.db.ExecContext(ctx, `UPDATE placements SET stuck = ?, updated_at = ?
		WHERE kind = 'computer' AND computer_id = ? AND epoch = ? AND state = ?
		AND (stuck NOT LIKE 'abandoning@%' OR ? = '' OR ? LIKE 'abandoning@%' OR ? LIKE 'tape_ahead@%' OR ? LIKE 'diverged@%')
		AND (? NOT LIKE 'tape_ahead@%' OR state = 'moving')
		AND (? NOT LIKE 'diverged@%' OR state = 'recovering')`,
		mark, s.now().UTC(), computerID, epoch, state, mark, mark, mark, mark, mark, mark)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23514" {
			return fmt.Errorf("%w: %v", ErrMarkRefused, err)
		}
		return fmt.Errorf("placement: set stuck %s: %w", computerID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		cur, rerr := s.Get(ctx, computerID)
		if rerr != nil {
			return rerr
		}
		if cur.Epoch == epoch && cur.State == state {
			return ErrMarkRefused // the row is the one named; its state or current mark forbids this one
		}
		return ErrStale
	}
	return nil
}

// BeginMove is the mover's write of `moving`: placed on source at exactly
// `epoch`, with no stuck mark or only the mover's own `holding` intent, becomes
// moving to target at epoch+1 (which fences the source), with the stuck mark
// cleared. Nothing else writes a moving row into being.
func (s *Store) BeginMove(ctx context.Context, computerID string, epoch int64, sourceSiteID, targetSiteID, reason string) (Placement, error) {
	if err := s.check(); err != nil {
		return Placement{}, err
	}
	computerID, sourceSiteID, targetSiteID = strings.TrimSpace(computerID), strings.TrimSpace(sourceSiteID), strings.TrimSpace(targetSiteID)
	if err := guardComputer(computerID); err != nil {
		return Placement{}, err
	}
	if sourceSiteID == "" || targetSiteID == "" {
		return Placement{}, fmt.Errorf("%w: source and target site ids are required", ErrInvalid)
	}
	p, err := s.bumpWrite(ctx, `UPDATE placements
		SET state = ?, target_site_id = ?, reason = ?, stuck = '', epoch = epoch + 1, updated_at = ?
		WHERE kind = 'computer' AND computer_id = ? AND epoch = ? AND state = ? AND site_id = ? AND (stuck = '' OR stuck LIKE ?) RETURNING `+placementColumns,
		StateMoving, targetSiteID, reason, s.now().UTC(), computerID, epoch, StatePlaced, sourceSiteID, StuckHolding+"@%")
	if errors.Is(err, sql.ErrNoRows) {
		if _, rerr := s.Get(ctx, computerID); rerr != nil {
			return Placement{}, rerr
		}
		return Placement{}, ErrStale
	}
	if err != nil {
		return Placement{}, wrapFK(fmt.Errorf("placement: begin move %s: %w", computerID, err))
	}
	return p, nil
}

// Reclaim is the operator's abandon of a move that never wrote its row: the row
// placed on the site at exactly `epoch` and stuck (holding or failed) goes to the
// next epoch, which is above the floor the hold left, and says abandoning. The
// image is then put back and the computer started under the new epoch. The row
// is `recovering` (no start is admitted) until FinishAbandon.
func (s *Store) Reclaim(ctx context.Context, computerID string, epoch int64, siteID, reason string) (Placement, error) {
	if err := s.check(); err != nil {
		return Placement{}, err
	}
	computerID, siteID = strings.TrimSpace(computerID), strings.TrimSpace(siteID)
	if err := guardComputer(computerID); err != nil {
		return Placement{}, err
	}
	p, err := s.bumpWrite(ctx, `UPDATE placements
		SET state = ?, reason = ?, stuck = ?, epoch = epoch + 1, updated_at = ?
		WHERE kind = 'computer' AND computer_id = ? AND epoch = ? AND state = ? AND site_id = ? AND (stuck LIKE ? OR stuck LIKE ?) RETURNING `+placementColumns,
		StateRecovering, reason, StuckMark(StuckAbandoning, "restore"), s.now().UTC(), computerID, epoch, StatePlaced, siteID, StuckHolding+"@%", StuckFailed+"@%")
	if errors.Is(err, sql.ErrNoRows) {
		if _, rerr := s.Get(ctx, computerID); rerr != nil {
			return Placement{}, rerr
		}
		return Placement{}, ErrStale
	}
	if err != nil {
		return Placement{}, fmt.Errorf("placement: reclaim %s: %w", computerID, err)
	}
	return p, nil
}

// StuckRows lists the rows that need an operator: those that say they are stuck
// and every row still moving (a move whose process is gone).
func (s *Store) StuckRows(ctx context.Context) ([]Placement, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+placementColumns+` FROM placements WHERE kind = 'computer' AND (stuck <> '' OR state IN ('moving', 'recovering')) ORDER BY computer_id`)
	if err != nil {
		return nil, fmt.Errorf("placement: list stuck: %w", err)
	}
	defer rows.Close()
	var out []Placement
	for rows.Next() {
		p, err := scanPlacement(rows)
		if err != nil {
			return nil, fmt.Errorf("placement: scan stuck: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Rollback is the abandonment of a move (station M5): the row that says
// `moving` from sourceSiteID to targetSiteID at exactly `epoch` becomes
// `recovering` on the source at the NEXT epoch, which fences whatever the target
// started. `recovering` admits no start (CheckStart): the row becomes `placed`
// again only through FinishAbandon, after the target is proven down, the gateway
// has acknowledged, the tape is read and the image is back. Like CompleteMove it carries the state, the target and the epoch in
// its guard, so of a rollback and a completion racing on one row exactly one
// commits, in either order: a rollback after a completion finds `placed` and
// writes nothing; a completion after a rollback finds a bumped epoch and
// writes nothing. It is idempotent for the same reason (a row already placed
// on the source at epoch+1 by this reason is returned).
func (s *Store) Rollback(ctx context.Context, computerID string, epoch int64, sourceSiteID, targetSiteID, reason, stuck string) (Placement, error) {
	if err := s.check(); err != nil {
		return Placement{}, err
	}
	computerID, sourceSiteID, targetSiteID = strings.TrimSpace(computerID), strings.TrimSpace(sourceSiteID), strings.TrimSpace(targetSiteID)
	if err := guardComputer(computerID); err != nil {
		return Placement{}, err
	}
	if sourceSiteID == "" || targetSiteID == "" {
		return Placement{}, fmt.Errorf("%w: source and target site ids are required", ErrInvalid)
	}
	if !strings.HasPrefix(stuck, StuckAbandoning+"@") {
		return Placement{}, fmt.Errorf("%w: a rollback always writes its abandoning mark", ErrInvalid)
	}
	p, err := s.bumpWrite(ctx, `UPDATE placements
		SET site_id = ?, state = ?, target_site_id = '', reason = ?, stuck = ?, epoch = epoch + 1, updated_at = ?
		WHERE kind = 'computer' AND computer_id = ? AND epoch = ? AND state = ? AND target_site_id = ? AND site_id = ? RETURNING `+placementColumns,
		sourceSiteID, StateRecovering, reason, stuck, s.now().UTC(), computerID, epoch, StateMoving, targetSiteID, sourceSiteID)
	if errors.Is(err, sql.ErrNoRows) {
		cur, rerr := s.Get(ctx, computerID)
		if rerr != nil {
			return Placement{}, rerr
		}
		if cur.Epoch == epoch+1 && (cur.State == StateRecovering || cur.State == StatePlaced) && cur.SiteID == sourceSiteID && cur.Reason == reason {
			return cur, nil
		}
		return Placement{}, ErrStale
	}
	if err != nil {
		return Placement{}, wrapFK(fmt.Errorf("placement: roll back %s: %w", computerID, err))
	}
	return p, nil
}

// wrapFK reports a write that names a site that is not in `sites` as invalid.
func wrapFK(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return err
}

// Remove tombstones a computer's placement (compare-and-swap on its current
// epoch, bumping it). It is idempotent: a missing or already removed row is
// success.
func (s *Store) Remove(ctx context.Context, computerID string) error {
	if err := s.check(); err != nil {
		return err
	}
	computerID = strings.TrimSpace(computerID)
	if err := guardComputer(computerID); err != nil {
		return err
	}
	for attempt := 0; attempt < 5; attempt++ {
		cur, err := s.Get(ctx, computerID)
		if errors.Is(err, ErrNotFound) || (err == nil && cur.State == StateRemoved) {
			return s.dropSiteGuests(ctx, computerID)
		}
		if err != nil {
			return err
		}
		_, err = s.cas(ctx, computerID, cur.Epoch, cur.SiteID, StateRemoved, "", "removed")
		if err == nil {
			return s.dropSiteGuests(ctx, computerID)
		}
		if !errors.Is(err, ErrStale) {
			return err
		}
	}
	return ErrStale
}

func (s *Store) cas(ctx context.Context, computerID string, expectedEpoch int64, siteID, state, target, reason string) (Placement, error) {
	computerID, siteID = strings.TrimSpace(computerID), strings.TrimSpace(siteID)
	if err := guardComputer(computerID); err != nil {
		return Placement{}, err
	}
	if siteID == "" {
		return Placement{}, fmt.Errorf("%w: site id is required", ErrInvalid)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Placement{}, fmt.Errorf("placement: write %s: %w", computerID, err)
	}
	defer tx.Rollback()
	p, err := scanPlacement(tx.QueryRowContext(ctx, `UPDATE placements
		SET site_id = ?, state = ?, target_site_id = ?, reason = ?, stuck = ?, epoch = epoch + 1, updated_at = ?
		WHERE kind = 'computer' AND computer_id = ? AND epoch = ? AND stuck = '' AND state NOT IN ('moving', 'recovering') RETURNING `+placementColumns,
		siteID, state, strings.TrimSpace(target), reason, "", s.now().UTC(), computerID, expectedEpoch))
	if errors.Is(err, sql.ErrNoRows) {
		// Not written: say why from a read, and report a failed read as itself.
		_ = tx.Rollback()
		cur, rerr := s.Get(ctx, computerID)
		if rerr != nil {
			return Placement{}, rerr
		}
		if cur.Epoch == expectedEpoch && (cur.State == StateMoving || cur.State == StateRecovering || cur.Stuck != "") {
			return Placement{}, ErrMoveInProgress
		}
		return Placement{}, ErrStale
	}
	if err != nil {
		return Placement{}, wrapFK(fmt.Errorf("placement: write %s: %w", computerID, err))
	}
	// Every write bumps the epoch, and a guest address bound under an older one
	// is of a boot that has been fenced: forget it, in the same transaction, so
	// no reader sees the new epoch with the old bindings (station R1). A write
	// that does not bump the epoch (the mover's completion) keeps the bindings
	// of its epoch.
	if _, err := tx.ExecContext(ctx, `DELETE FROM site_guests WHERE computer_id = ? AND epoch <> ?`, computerID, p.Epoch); err != nil {
		return Placement{}, fmt.Errorf("placement: forget the stale site guests of %s: %w", computerID, err)
	}
	if err := tx.Commit(); err != nil {
		return Placement{}, fmt.Errorf("placement: write %s: %w", computerID, err)
	}
	return p, nil
}

// EnsureAll is Ensure for many computers, for the start-up backfill. It
// reports how many rows it wrote.
func (s *Store) EnsureAll(ctx context.Context, siteID string, computerIDs []string) (int, error) {
	// Every id is checked before the first is written: a service form among them
	// refuses the whole backfill, and nothing is half done.
	for _, id := range computerIDs {
		if err := guardComputer(id); err != nil {
			return 0, err
		}
	}
	wrote := 0
	for _, id := range computerIDs {
		_, created, err := s.Ensure(ctx, id, siteID)
		if err != nil {
			return wrote, err
		}
		if created {
			wrote++
		}
	}
	return wrote, nil
}

// BeginHold is the grant of the hold: the row placed on the site at exactly
// `epoch` with NO stuck mark records the intent to hold the image
// (holding@hold) in one compare-and-swap. Of two requests that read the same row
// exactly one is granted; the other gets ErrStale and touches nothing.
func (s *Store) BeginHold(ctx context.Context, computerID string, epoch int64, siteID, targetSiteID, reason string) error {
	return s.hold(ctx, computerID, epoch, siteID, targetSiteID, reason, false)
}

// ResumeHold is BeginHold for an operator's resume of a move that never wrote its
// row: the row may already say holding or failed.
func (s *Store) ResumeHold(ctx context.Context, computerID string, epoch int64, siteID, targetSiteID, reason string) error {
	return s.hold(ctx, computerID, epoch, siteID, targetSiteID, reason, true)
}

func (s *Store) hold(ctx context.Context, computerID string, epoch int64, siteID, targetSiteID, reason string, resume bool) error {
	if err := s.check(); err != nil {
		return err
	}
	computerID, siteID = strings.TrimSpace(computerID), strings.TrimSpace(siteID)
	if err := guardComputer(computerID); err != nil {
		return err
	}
	cond := "stuck = ''"
	args := []any{StuckMark(StuckHolding, "hold"), reason, s.now().UTC(), computerID, epoch, StatePlaced, siteID}
	if resume {
		cond = "(stuck = '' OR stuck LIKE ? OR stuck LIKE ?)"
		args = append(args, StuckHolding+"@%", StuckFailed+"@%")
	}
	res, err := s.db.ExecContext(ctx, `UPDATE placements SET stuck = ?, reason = ?, updated_at = ?
		WHERE kind = 'computer' AND computer_id = ? AND epoch = ? AND state = ? AND site_id = ? AND `+cond, args...)
	if err != nil {
		return fmt.Errorf("placement: hold %s: %w", computerID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, rerr := s.Get(ctx, computerID); rerr != nil {
			return rerr
		}
		return ErrStale
	}
	return nil
}

// FinishAbandon is the LAST step of an abandon before the source starts: the row
// `recovering` on the site at exactly `epoch` becomes `placed` on it at the SAME
// epoch (the claim already bumped it), marked abandoning@restart until the source
// runs. Nothing before it admits a start. Idempotent.
func (s *Store) FinishAbandon(ctx context.Context, computerID string, epoch int64, siteID string) (Placement, error) {
	if err := s.check(); err != nil {
		return Placement{}, err
	}
	computerID, siteID = strings.TrimSpace(computerID), strings.TrimSpace(siteID)
	if err := guardComputer(computerID); err != nil {
		return Placement{}, err
	}
	p, err := scanPlacement(s.db.QueryRowContext(ctx, `UPDATE placements
		SET state = ?, stuck = ?, updated_at = ?
		WHERE kind = 'computer' AND computer_id = ? AND epoch = ? AND state = ? AND site_id = ? AND stuck LIKE ? RETURNING `+placementColumns,
		StatePlaced, StuckMark(StuckAbandoning, "restart"), s.now().UTC(), computerID, epoch, StateRecovering, siteID, StuckAbandoning+"@%"))
	if errors.Is(err, sql.ErrNoRows) {
		cur, rerr := s.Get(ctx, computerID)
		if rerr != nil {
			return Placement{}, rerr
		}
		if cur.Epoch == epoch && cur.State == StatePlaced && cur.SiteID == siteID {
			return cur, nil
		}
		return Placement{}, ErrStale
	}
	if err != nil {
		return Placement{}, fmt.Errorf("placement: finish abandon %s: %w", computerID, err)
	}
	return p, nil
}

// ErrComputerLocked: another session holds the computer's move lock.
var ErrComputerLocked = errors.New("placement: the computer's move lock is held by another session")

// ComputerLock is a PostgreSQL SESSION advisory lock on one computer, held on a
// dedicated connection for as long as an act runs. It dies with the process or the
// connection: a crash frees it and nothing is left to clean. Alive says whether the
// connection is still there; an act checks it before every step.
type ComputerLock struct {
	conn *sql.Conn
	pid  int
	id   string
}

// LockComputer takes the lock without waiting; ErrComputerLocked if another
// session holds it.
func (s *Store) LockComputer(ctx context.Context, computerID string) (*ComputerLock, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	if err := guardComputer(computerID); err != nil {
		return nil, err
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("placement: lock connection: %w", err)
	}
	key := "cold-move:" + strings.TrimSpace(computerID)
	var got bool
	var pid int
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(hashtextextended(?, 0)), pg_backend_pid()`, key).Scan(&got, &pid); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("placement: lock %s: %w", computerID, err)
	}
	if !got {
		_ = conn.Close()
		return nil, ErrComputerLocked
	}
	return &ComputerLock{conn: conn, pid: pid, id: key}, nil
}

// PID is the backend process of the lock's connection (for tests and logs).
func (l *ComputerLock) PID() int {
	if l == nil {
		return 0
	}
	return l.pid
}

// Alive is nil while the lock's connection answers.
func (l *ComputerLock) Alive(ctx context.Context) error {
	if l == nil || l.conn == nil {
		return errors.New("no lock")
	}
	var one int
	return l.conn.QueryRowContext(ctx, `SELECT 1`).Scan(&one)
}

// Unlock releases the lock. A connection that cannot be unlocked is discarded,
// never returned to the pool still holding it.
func (l *ComputerLock) Unlock() {
	if l == nil || l.conn == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var ok bool
	err := l.conn.QueryRowContext(ctx, `SELECT pg_advisory_unlock(hashtextextended(?, 0))`, l.id).Scan(&ok)
	if err != nil || !ok {
		_ = l.conn.Raw(func(any) error { return driver.ErrBadConn })
	}
	_ = l.conn.Close()
	l.conn = nil
}

// ddl runs one schema statement, tolerating the listed SQLSTATEs (a concurrent
// start that got there first).
func (s *Store) ddl(ctx context.Context, stmt string, tolerate ...string) error {
	if _, err := s.db.ExecContext(ctx, stmt); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			for _, code := range tolerate {
				if pgErr.Code == code {
					return nil
				}
			}
		}
		return fmt.Errorf("placement: %s: %w", stmt, err)
	}
	return nil
}

// StuckRowsNeedingOperator is StuckRows without the moves that are alive: a moving
// row with no mark whose advisory lock some session holds. It reads pg_locks in the
// same query and takes no lock itself, so a probe never makes an operator's act
// busy.
func (s *Store) StuckRowsNeedingOperator(ctx context.Context) ([]Placement, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+placementColumns+` FROM placements p
		WHERE kind = 'computer' AND (stuck <> '' OR state = 'recovering'
		OR (state = 'moving' AND NOT EXISTS (
			SELECT 1 FROM pg_locks l, (SELECT hashtextextended('cold-move:' || p.computer_id, 0) AS k) h
			WHERE l.locktype = 'advisory' AND l.granted AND l.objsubid = 1
			AND l.database = (SELECT oid FROM pg_database WHERE datname = current_database())
			AND l.classid::bigint = ((h.k >> 32) & 4294967295)
			AND l.objid::bigint = (h.k & 4294967295))))
		ORDER BY computer_id`)
	if err != nil {
		return nil, fmt.Errorf("placement: list stuck: %w", err)
	}
	defer rows.Close()
	var out []Placement
	for rows.Next() {
		p, err := scanPlacement(rows)
		if err != nil {
			return nil, fmt.Errorf("placement: scan stuck: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// bumpWrite runs an UPDATE ... RETURNING that bumps a placement's epoch and, in
// the same transaction, forgets the computer's bindings of older epochs (station
// R1): no reader sees the new epoch with the old guest addresses. It returns
// sql.ErrNoRows when the guard matched nothing.
func (s *Store) bumpWrite(ctx context.Context, query string, args ...any) (Placement, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Placement{}, err
	}
	defer tx.Rollback()
	p, err := scanPlacement(tx.QueryRowContext(ctx, query, args...))
	if err != nil {
		return Placement{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM site_guests WHERE computer_id = ? AND epoch <> ?`, p.ComputerID, p.Epoch); err != nil {
		return Placement{}, fmt.Errorf("placement: forget the stale site guests of %s: %w", p.ComputerID, err)
	}
	if err := tx.Commit(); err != nil {
		return Placement{}, err
	}
	return p, nil
}
