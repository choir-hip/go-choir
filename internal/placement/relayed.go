package placement

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strings"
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
// ComputerID started at Epoch. Home's vmctl writes it from the site's own
// status of the computer it started (a site can say what runs on it, and only
// for a computer it was given: a lookup also checks the placement). Binding an
// address already bound replaces it: the pool hands an address out again after
// the computer that held it stopped. The address must be an IP.
func (s *Store) BindSiteGuest(ctx context.Context, g SiteGuest) error {
	if err := s.check(); err != nil {
		return err
	}
	g.SiteID, g.Address, g.ComputerID = strings.TrimSpace(g.SiteID), strings.TrimSpace(g.Address), strings.TrimSpace(g.ComputerID)
	if g.SiteID == "" || g.ComputerID == "" || g.Epoch < LegacyEpoch || net.ParseIP(g.Address) == nil {
		return fmt.Errorf("%w: a site guest needs a site, an IP address, a computer and an epoch", ErrInvalid)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO site_guests (site_id, address, computer_id, epoch, user_id, desktop_id, vm_id, bound_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (site_id, address) DO UPDATE SET computer_id = EXCLUDED.computer_id, epoch = EXCLUDED.epoch,
		  user_id = EXCLUDED.user_id, desktop_id = EXCLUDED.desktop_id, vm_id = EXCLUDED.vm_id, bound_at = EXCLUDED.bound_at`,
		g.SiteID, g.Address, g.ComputerID, g.Epoch, g.UserID, g.DesktopID, g.VMID, s.now().UTC())
	if err != nil {
		return wrapFK(fmt.Errorf("placement: bind site guest: %w", err))
	}
	return nil
}

// SiteGuestAt is the computer bound to (site, address), or ErrNotFound. It
// does not look at the placement: ResolveRelayed does.
func (s *Store) SiteGuestAt(ctx context.Context, site, address string) (SiteGuest, error) {
	if err := s.check(); err != nil {
		return SiteGuest{}, err
	}
	var g SiteGuest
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
