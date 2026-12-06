package placement

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// Relayed guests (station R1). A guest on another site calls home through that
// site's relay; home knows it as the pair (site, address) that its ingress
// verified (internal/guestident). Two rules join that pair to a computer.

// ServesRelayed is THE predicate for "may a relayed call from site S be
// served for the computer this placement describes". It is the start rule
// (CheckStart) read for a call instead of a start: the computer is not
// removed, and
//   - placed: it is placed on S;
//   - moving: S is the move's TARGET, which is booting the computer under the
//     credentials minted for this admission. The source is refused from the
//     instant the row says moving: its epoch has been bumped, so its
//     credentials are fenced, and a stale copy there must not be served by
//     address alone either;
//   - recovering: nobody is served.
//
// The epoch is a separate check (CheckEpoch, the bearer's own); this is the
// site. A computer placed elsewhere, moved away from S, or claimed by a site
// that was never given it is refused with the typed site mismatch.
func ServesRelayed(p Placement, site string) error {
	if site == "" {
		return &SiteMismatchError{ComputerID: p.ComputerID}
	}
	if p.State == StateRemoved {
		return &StaleEpochError{ComputerID: p.ComputerID, Presented: p.Epoch, Current: p.Epoch, Removed: true}
	}
	switch p.State {
	case StatePlaced:
		if p.SiteID == site {
			return nil
		}
	case StateMoving:
		if p.TargetSiteID != "" && p.TargetSiteID == site {
			return nil
		}
	}
	return &SiteMismatchError{ComputerID: p.ComputerID}
}

// SQL dialect: PostgreSQL, through pgx (the control database; cmd/vmctl opens it
// with dbx.OpenPostgres). `?` is rebound to `$n` by dbx.Rebind (internal/dbx/
// rebind.go:19) in the wrapped connection, so FOR SHARE, FOR UPDATE,
// pg_advisory_xact_lock, ON CONFLICT ... WHERE and RETURNING are valid here and
// run against real PostgreSQL in this package's tests (dbxtest.Postgres).

// SiteGuest is a guest address on a site bound to a computer, at the placement
// epoch the computer was started under there.
type SiteGuest struct {
	SiteID     string `json:"site_id"`
	Address    string `json:"address"`
	ComputerID string `json:"computer_id"`
	Epoch      int64  `json:"epoch"`
	UserID     string `json:"user_id"`
	DesktopID  string `json:"desktop_id"`
	VMID       string `json:"vm_id"`
}

// BindSiteGuest records that the guest at (site, address) is computer
// ComputerID started at Epoch. It is the one interface the mover calls, from
// home's vmctl, with the guest address the target site reports for the
// computer it started (nothing else writes the table). It refuses (ErrInvalid)
// unless the computer's placement is at Epoch and serves the site
// (ServesRelayed), so a binding can only be made for a computer the site was
// given at the epoch it was started under; every placement write that bumps the
// epoch forgets the older bindings of the computer (cas), and Remove forgets
// them all. Binding an address already bound replaces it: the pool hands an
// address out again after the computer that held it stopped. The address must
// be an IP.
func (s *Store) BindSiteGuest(ctx context.Context, g SiteGuest) error {
	if err := s.check(); err != nil {
		return err
	}
	addr, ok := guestident.CanonicalAddress(g.Address)
	g.SiteID, g.ComputerID, g.Address = strings.TrimSpace(g.SiteID), strings.TrimSpace(g.ComputerID), addr
	if err := guardComputer(g.ComputerID); err != nil {
		return err
	}
	if g.SiteID == "" || g.ComputerID == "" || g.Epoch < LegacyEpoch || !ok {
		return fmt.Errorf("%w: a site guest needs a site, an IP address, a computer and an epoch", ErrInvalid)
	}
	// One transaction: the placement is read FOR SHARE (a placement write
	// waits for the bind, or the bind sees its result), the holder of the
	// address is read FOR UPDATE, and the row is written, so a bind cannot
	// land on a placement that has just moved.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("placement: bind site guest: %w", err)
	}
	defer tx.Rollback()
	// Serialise binds of one (site, address) by construction: FOR UPDATE on a
	// row that does not exist yet locks nothing, so the address itself is
	// locked, for this transaction, before anything is read.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext(?))`, g.SiteID+"/"+g.Address); err != nil {
		return fmt.Errorf("placement: bind site guest: %w", err)
	}
	p, err := scanPlacement(tx.QueryRowContext(ctx, `SELECT `+placementColumns+` FROM placements WHERE computer_id = ? FOR SHARE`, g.ComputerID))
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: no placement for %s", ErrInvalid, g.ComputerID)
	}
	if err != nil {
		return fmt.Errorf("placement: bind site guest: %w", err)
	}
	if p.Epoch != g.Epoch {
		return fmt.Errorf("%w: the placement of %s is at epoch %d, not %d", ErrInvalid, g.ComputerID, p.Epoch, g.Epoch)
	}
	if err := ServesRelayed(p, g.SiteID); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	var holder string
	var holderEpoch int64
	err = tx.QueryRowContext(ctx, `SELECT computer_id, epoch FROM site_guests WHERE site_id = ? AND address = ? FOR UPDATE`, g.SiteID, g.Address).Scan(&holder, &holderEpoch)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return fmt.Errorf("placement: bind site guest: %w", err)
	case holder != g.ComputerID:
		// A holder that still serves the site at the epoch it was bound at is
		// live: it keeps the address until it is released (a stop) or its
		// placement moves (the bump forgets it).
		hp, herr := scanPlacement(tx.QueryRowContext(ctx, `SELECT `+placementColumns+` FROM placements WHERE computer_id = ?`, holder))
		if herr == nil && hp.Epoch == holderEpoch && ServesRelayed(hp, g.SiteID) == nil {
			return fmt.Errorf("%w: %s holds %s/%s", ErrAddressHeld, holder, g.SiteID, g.Address)
		}
		if herr != nil && !errors.Is(herr, sql.ErrNoRows) {
			return fmt.Errorf("placement: bind site guest: %w", herr)
		}
	}
	// The upsert replaces a row only if it is this computer's or the stale
	// holder read above; zero rows affected is a holder that is live.
	res, err := tx.ExecContext(ctx, `INSERT INTO site_guests (site_id, address, computer_id, epoch, user_id, desktop_id, vm_id, bound_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (site_id, address) DO UPDATE SET computer_id = EXCLUDED.computer_id, epoch = EXCLUDED.epoch,
		  user_id = EXCLUDED.user_id, desktop_id = EXCLUDED.desktop_id, vm_id = EXCLUDED.vm_id, bound_at = EXCLUDED.bound_at
		WHERE site_guests.computer_id = EXCLUDED.computer_id OR site_guests.computer_id = ?`,
		g.SiteID, g.Address, g.ComputerID, g.Epoch, g.UserID, g.DesktopID, g.VMID, s.now().UTC(), holder)
	if err != nil {
		return wrapFK(fmt.Errorf("placement: bind site guest: %w", err))
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: %s/%s", ErrAddressHeld, g.SiteID, g.Address)
	}
	// One computer, one address: a reboot that came up elsewhere at the same epoch
	// replaces the old binding of this computer.
	if _, err := tx.ExecContext(ctx, `DELETE FROM site_guests WHERE computer_id = ? AND NOT (site_id = ? AND address = ?)`, g.ComputerID, g.SiteID, g.Address); err != nil {
		return fmt.Errorf("placement: bind site guest: %w", err)
	}
	return tx.Commit()
}

// SiteGuestAt is the computer bound to (site, address), or ErrNotFound. It
// does not look at the placement: ResolveRelayed does.
func (s *Store) SiteGuestAt(ctx context.Context, site, address string) (SiteGuest, error) {
	if err := s.check(); err != nil {
		return SiteGuest{}, err
	}
	var g SiteGuest
	addr, ok := guestident.CanonicalAddress(address)
	if !ok {
		return SiteGuest{}, ErrNotFound
	}
	address = addr
	err := s.db.QueryRowContext(ctx, `SELECT site_id, address, computer_id, epoch, user_id, desktop_id, vm_id FROM site_guests WHERE site_id = ? AND address = ?`,
		strings.TrimSpace(site), strings.TrimSpace(address)).Scan(&g.SiteID, &g.Address, &g.ComputerID, &g.Epoch, &g.UserID, &g.DesktopID, &g.VMID)
	if errors.Is(err, sql.ErrNoRows) {
		return SiteGuest{}, ErrNotFound
	}
	if err != nil {
		return SiteGuest{}, fmt.Errorf("placement: read site guest: %w", err)
	}
	return g, nil
}

// ResolveRelayed is the lookup of a relayed guest by (site, address): the bound
// computer, only if its placement is at the epoch it was bound at and serves
// that site (ServesRelayed). Anything else is ErrNotFound for the caller to
// answer "no such guest": an address left over from a computer that moved
// away, or bound on a site the computer is no longer placed on, never binds.
func (s *Store) ResolveRelayed(ctx context.Context, site, address string) (SiteGuest, error) {
	g, err := s.SiteGuestAt(ctx, site, address)
	if err != nil {
		return SiteGuest{}, err
	}
	p, err := s.Get(ctx, g.ComputerID)
	if err != nil {
		return SiteGuest{}, err
	}
	if p.Kind != sc.KindComputer {
		return SiteGuest{}, ErrNotFound // a service is relayed by nothing: it has no guest address to bind
	}
	if p.Epoch != g.Epoch || ServesRelayed(p, site) != nil {
		return SiteGuest{}, ErrNotFound
	}
	return g, nil
}

// dropSiteGuests forgets the addresses bound to a removed computer: the rows
// name an owner and a desktop, and a removed computer binds nothing anyway
// (ResolveRelayed asks the placement).
func (s *Store) dropSiteGuests(ctx context.Context, computerID string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM site_guests WHERE computer_id = ?`, computerID); err != nil {
		return fmt.Errorf("placement: forget the site guests of %s: %w", computerID, err)
	}
	return nil
}

// ErrAddressHeld is a bind that would replace the binding of another computer
// that still holds the (site, address).
var ErrAddressHeld = errors.New("placement: the guest address is held by another computer")

// ReleaseSiteGuests forgets every binding of a computer. The mover calls it
// when it stops the computer on a site or abandons a move, so the address can
// be handed to another computer: until then a bind for it is refused
// (ErrAddressHeld).
func (s *Store) ReleaseSiteGuests(ctx context.Context, computerID string) error {
	if err := s.check(); err != nil {
		return err
	}
	if err := guardComputer(computerID); err != nil {
		return err
	}
	return s.dropSiteGuests(ctx, strings.TrimSpace(computerID))
}
