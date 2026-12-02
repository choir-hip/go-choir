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
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx"
)

// HomeSiteID is the one site that exists before any second host: Node B,
// which is home, site and edge.
const HomeSiteID = "node-b"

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
CREATE INDEX IF NOT EXISTS placements_site ON placements (site_id);`

// Site is one row of `sites`.
type Site struct {
	ID            string     `json:"site_id"`
	HostKeyID     string     `json:"host_key_id"`
	Class         string     `json:"class"`
	Roles         []string   `json:"roles"`
	Arch          string     `json:"arch"`
	Backend       string     `json:"backend"`
	Capacity      string     `json:"capacity"`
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
	ComputerID   string    `json:"computer_id"`
	SiteID       string    `json:"site_id"`
	Epoch        int64     `json:"epoch"`
	State        string    `json:"state"`
	TargetSiteID string    `json:"target_site_id,omitempty"`
	Reason       string    `json:"reason,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Store reads and writes the two tables.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// NewStore returns a Store over the control database.
func NewStore(db *sql.DB) *Store { return &Store{db: db, now: time.Now} }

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
	if _, err := s.db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("placement: ensure schema: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO sites
		(site_id, host_key_id, class, roles, arch, backend, capacity, state, epoch, updated_at)
		VALUES (?, '', 'server', ?, 'x86_64', 'firecracker', '{}', ?, 1, ?)
		ON CONFLICT (site_id) DO NOTHING`,
		HomeSiteID, joinRoles([]string{RoleHome, RoleSite, RoleEdge}), SiteActive, s.now().UTC()); err != nil {
		return fmt.Errorf("placement: seed %s: %w", HomeSiteID, err)
	}
	return nil
}

func joinRoles(roles []string) string {
	out := append([]string(nil), roles...)
	sort.Strings(out)
	return strings.Join(out, ",")
}

func splitRoles(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

const siteColumns = `site_id, host_key_id, class, roles, arch, backend, capacity, last_heartbeat, state, epoch, updated_at`

func scanSite(row interface{ Scan(...any) error }) (Site, error) {
	var site Site
	var roles string
	var beat sql.NullTime
	if err := row.Scan(&site.ID, &site.HostKeyID, &site.Class, &roles, &site.Arch, &site.Backend,
		&site.Capacity, &beat, &site.State, &site.Epoch, &site.UpdatedAt); err != nil {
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
	if !siteStates[state] {
		return Site{}, fmt.Errorf("%w: site state %q", ErrInvalid, state)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE sites SET state = ?, epoch = epoch + 1, updated_at = ?
		WHERE site_id = ? AND epoch = ?`, state, s.now().UTC(), id, expectedEpoch)
	if err != nil {
		return Site{}, fmt.Errorf("placement: set site %s state: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Site{}, fmt.Errorf("placement: inspect site write: %w", err)
	}
	if n != 1 {
		if _, err := s.Site(ctx, id); errors.Is(err, ErrNotFound) {
			return Site{}, ErrNotFound
		}
		return Site{}, ErrStale
	}
	return s.Site(ctx, id)
}

const placementColumns = `computer_id, site_id, epoch, state, target_site_id, reason, updated_at`

func scanPlacement(row interface{ Scan(...any) error }) (Placement, error) {
	var p Placement
	err := row.Scan(&p.ComputerID, &p.SiteID, &p.Epoch, &p.State, &p.TargetSiteID, &p.Reason, &p.UpdatedAt)
	return p, err
}

// Get reads one placement.
func (s *Store) Get(ctx context.Context, computerID string) (Placement, error) {
	if err := s.check(); err != nil {
		return Placement{}, err
	}
	p, err := scanPlacement(s.db.QueryRowContext(ctx, `SELECT `+placementColumns+` FROM placements WHERE computer_id = ?`, computerID))
	if errors.Is(err, sql.ErrNoRows) {
		return Placement{}, ErrNotFound
	}
	if err != nil {
		return Placement{}, fmt.Errorf("placement: read %s: %w", computerID, err)
	}
	return p, nil
}

// List reads every placement, tombstones included.
func (s *Store) List(ctx context.Context) ([]Placement, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+placementColumns+` FROM placements ORDER BY computer_id`)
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
	computerID = strings.TrimSpace(computerID)
	if computerID == "" || strings.TrimSpace(siteID) == "" {
		return Placement{}, false, fmt.Errorf("%w: computer and site ids are required", ErrInvalid)
	}
	now := s.now().UTC()
	res, err := s.db.ExecContext(ctx, `INSERT INTO placements
		(computer_id, site_id, epoch, state, target_site_id, reason, updated_at)
		VALUES (?, ?, 1, ?, '', 'created', ?)
		ON CONFLICT (computer_id) DO NOTHING`, computerID, siteID, StatePlaced, now)
	if err != nil {
		return Placement{}, false, fmt.Errorf("placement: place %s: %w", computerID, err)
	}
	if n, _ := res.RowsAffected(); n == 1 {
		p, err := s.Get(ctx, computerID)
		return p, true, err
	}
	cur, err := s.Get(ctx, computerID)
	if err != nil {
		return Placement{}, false, err
	}
	if cur.State != StateRemoved {
		return cur, false, nil
	}
	revived, err := s.cas(ctx, computerID, cur.Epoch, siteID, StatePlaced, "", "recreated")
	if errors.Is(err, ErrStale) {
		// Another writer took it first; what it wrote is the answer.
		p, gerr := s.Get(ctx, computerID)
		return p, false, gerr
	}
	return revived, err == nil, err
}

// Move is the compare-and-swap of a placement: it sets site, state, target and
// reason and bumps the epoch, only if the row is still at expectedEpoch. Of
// two writers that read the same epoch exactly one succeeds; the other gets
// ErrStale.
func (s *Store) Move(ctx context.Context, computerID string, expectedEpoch int64, siteID, state, targetSiteID, reason string) (Placement, error) {
	if err := s.check(); err != nil {
		return Placement{}, err
	}
	if !placementStates[state] || state == StateRemoved {
		return Placement{}, fmt.Errorf("%w: placement state %q", ErrInvalid, state)
	}
	return s.cas(ctx, computerID, expectedEpoch, siteID, state, targetSiteID, reason)
}

// Remove tombstones a computer's placement (compare-and-swap on its current
// epoch, bumping it). It is idempotent: a missing or already removed row is
// success.
func (s *Store) Remove(ctx context.Context, computerID string) error {
	if err := s.check(); err != nil {
		return err
	}
	for attempt := 0; attempt < 5; attempt++ {
		cur, err := s.Get(ctx, computerID)
		if errors.Is(err, ErrNotFound) || (err == nil && cur.State == StateRemoved) {
			return nil
		}
		if err != nil {
			return err
		}
		_, err = s.cas(ctx, computerID, cur.Epoch, cur.SiteID, StateRemoved, "", "removed")
		if !errors.Is(err, ErrStale) {
			return err
		}
	}
	return ErrStale
}

func (s *Store) cas(ctx context.Context, computerID string, expectedEpoch int64, siteID, state, target, reason string) (Placement, error) {
	if strings.TrimSpace(siteID) == "" {
		return Placement{}, fmt.Errorf("%w: site id is required", ErrInvalid)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE placements
		SET site_id = ?, state = ?, target_site_id = ?, reason = ?, epoch = epoch + 1, updated_at = ?
		WHERE computer_id = ? AND epoch = ?`,
		siteID, state, target, reason, s.now().UTC(), computerID, expectedEpoch)
	if err != nil {
		if dbx.IsUniqueViolation(err) {
			return Placement{}, ErrStale
		}
		return Placement{}, fmt.Errorf("placement: write %s: %w", computerID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Placement{}, fmt.Errorf("placement: inspect write: %w", err)
	}
	if n != 1 {
		if _, err := s.Get(ctx, computerID); errors.Is(err, ErrNotFound) {
			return Placement{}, ErrNotFound
		}
		return Placement{}, ErrStale
	}
	return s.Get(ctx, computerID)
}

// EnsureAll is Ensure for many computers, for the start-up backfill. It
// reports how many rows it wrote.
func (s *Store) EnsureAll(ctx context.Context, siteID string, computerIDs []string) (int, error) {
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
