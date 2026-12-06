package placement

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/guestident"
)

// ErrSiteInUse is an enrolment that would change a site that holds, or is the
// target of, a computer or a service: its fields change only while nothing is placed on it.
var ErrSiteInUse = errors.New("placement: the site holds a computer or a service; its enrolment cannot change")

// SiteEnrollment is what an operator tells home about a site: who it is, the key
// id its relay signs as (siterelay key-id), where home's vmctl reaches its vmctl,
// and what it offers. Blank Class, Arch, Backend and Capacity take the defaults.
type SiteEnrollment struct {
	ID        string
	HostKeyID string
	Endpoint  string
	Class     string
	Arch      string
	Backend   string
	Capacity  string
}

var siteIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// ValidSiteID is the one rule a site id obeys: for an enrolled site, for
// home's seed and for an adoption.
func ValidSiteID(id string) bool { return siteIDPattern.MatchString(id) }

// ErrNoTunnel is an endpoint check on a vmctl that was told no tunnel: with no seam
// configured on this host no site endpoint is valid and no site can be enrolled.
var ErrNoTunnel = errors.New("placement: this host has no tunnel configured (VMCTL_TUNNEL_NET and CHOIR_RELAY_INGRESS_IP come from the seam module); no site endpoint is valid")

// Tunnel is home's private network to its sites: the network the seam module
// declares and home's own address in it. A site's endpoint is an address inside it.
type Tunnel struct {
	Net  netip.Prefix
	Home netip.Addr
}

// Configured says whether the tunnel is known (both parts, home inside the net).
func (t Tunnel) Configured() bool {
	return t.Net.IsValid() && t.Home.IsValid() && t.Net.Addr().Is4() && t.Net.Contains(t.Home)
}

// TunnelFromEnv reads the tunnel from VMCTL_TUNNEL_NET (the seam module, home
// only) and CHOIR_RELAY_INGRESS_IP (home's address in it, set by the same module).
// Anything missing or malformed is no tunnel.
func TunnelFromEnv(getenv func(string) string) Tunnel {
	var t Tunnel
	if n, err := netip.ParsePrefix(strings.TrimSpace(getenv("VMCTL_TUNNEL_NET"))); err == nil {
		t.Net = n.Masked()
	}
	if h, err := netip.ParseAddr(strings.TrimSpace(getenv("CHOIR_RELAY_INGRESS_IP"))); err == nil {
		t.Home = h
	}
	if !t.Configured() {
		return Tunnel{}
	}
	return t
}

// CheckEndpoint says whether e is an endpoint home may send signed instructions,
// image bytes and minted credentials to: exactly http://<IPv4 address>:<port>, the
// address inside the tunnel network, not home's own, not the network or broadcast
// address, not loopback and not in any guest pool; no host name, no https, no
// credentials, path or query; the port numeric and required.
func (t Tunnel) CheckEndpoint(e string) error {
	if !t.Configured() {
		return ErrNoTunnel
	}
	u, err := url.Parse(e)
	if err != nil || u.Scheme != "http" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return fmt.Errorf("endpoint %q must be http://<tunnel address>:<port>", e)
	}
	addr, err := netip.ParseAddr(u.Hostname())
	if err != nil || !addr.Is4() {
		return fmt.Errorf("endpoint %q: the host must be a literal IPv4 address in the tunnel, no name", e)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 || strings.TrimSpace(u.Port()) != u.Port() {
		return fmt.Errorf("endpoint %q: the port is required, numeric, 1 to 65535", e)
	}
	switch {
	case !t.Net.Contains(addr):
		return fmt.Errorf("endpoint %q: %s is outside the tunnel network %s", e, addr, t.Net)
	case addr == t.Home:
		return fmt.Errorf("endpoint %q: %s is home's own tunnel address", e, addr)
	case addr == t.Net.Addr() || addr == lastAddr(t.Net):
		return fmt.Errorf("endpoint %q: %s is the tunnel's network or broadcast address", e, addr)
	case addr.IsLoopback():
		return fmt.Errorf("endpoint %q: loopback", e)
	}
	for _, pool := range guestident.GuestPools {
		if p, err := netip.ParsePrefix(pool); err == nil && p.Contains(addr) {
			return fmt.Errorf("endpoint %q: %s is in a guest pool", e, addr)
		}
	}
	return nil
}

func lastAddr(p netip.Prefix) netip.Addr {
	a := p.Masked().Addr().As4()
	host := uint32(1)<<(32-p.Bits()) - 1
	v := uint32(a[0])<<24 | uint32(a[1])<<16 | uint32(a[2])<<8 | uint32(a[3])
	v |= host
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

// SetTunnel tells the store the tunnel (once, at start); the zero Tunnel is none.
func (s *Store) SetTunnel(t Tunnel) {
	s.tunnelMu.Lock()
	s.tunnel = t
	s.tunnelMu.Unlock()
}

// CheckEndpoint is Tunnel.CheckEndpoint against the store's tunnel. It is applied
// at enrolment and again wherever a stored endpoint is used, so a row written by
// hand is refused too.
func (s *Store) CheckEndpoint(e string) error {
	s.tunnelMu.RLock()
	t := s.tunnel
	s.tunnelMu.RUnlock()
	return t.CheckEndpoint(e)
}

func (e SiteEnrollment) normalized() (SiteEnrollment, error) {
	e.ID, e.HostKeyID = strings.TrimSpace(e.ID), strings.TrimSpace(e.HostKeyID)
	e.Endpoint = strings.TrimRight(strings.TrimSpace(e.Endpoint), "/")
	if !ValidSiteID(e.ID) {
		return e, fmt.Errorf("%w: site id %q (lower case letters, digits, . _ -)", ErrInvalid, e.ID)
	}
	if e.HostKeyID == "" || len(e.HostKeyID) > 128 || strings.ContainsAny(e.HostKeyID, " \t\r\n") {
		return e, fmt.Errorf("%w: host_key_id is required (the id `siterelay key-id` prints, no spaces, at most 128 characters)", ErrInvalid)
	}
	for name, v := range map[string]*string{"class": &e.Class, "arch": &e.Arch, "backend": &e.Backend} {
		*v = strings.TrimSpace(*v)
		if len(*v) > 32 || strings.ContainsAny(*v, " \t\r\n,") {
			return e, fmt.Errorf("%w: %s %q", ErrInvalid, name, *v)
		}
	}
	if e.Class == "" {
		e.Class = "server"
	}
	if e.Arch == "" {
		e.Arch = "x86_64"
	}
	if e.Backend == "" {
		e.Backend = "firecracker"
	}
	if strings.TrimSpace(e.Capacity) == "" {
		e.Capacity = "{}"
	}
	if len(e.Capacity) > 4096 || !json.Valid([]byte(e.Capacity)) {
		return e, fmt.Errorf("%w: capacity must be JSON of at most 4096 bytes", ErrInvalid)
	}
	return e, nil
}

// EnrollSite upserts a site's row: a new site starts `joining` with the role
// `site` (home makes it active with the state route when it is ready). The home
// row is never changed. An existing site's fields change only while no computer is
// placed on it or moving to it (ErrSiteInUse); an enrolment with the fields it
// already has changes nothing. A change bumps the site's epoch. The row is locked
// for the check and the write, so a placement that names the site waits.
func (s *Store) EnrollSite(ctx context.Context, e SiteEnrollment) (site Site, created bool, err error) {
	if err := s.check(); err != nil {
		return Site{}, false, err
	}
	if e, err = e.normalized(); err != nil {
		return Site{}, false, err
	}
	if err := s.CheckEndpoint(e.Endpoint); err != nil {
		if errors.Is(err, ErrNoTunnel) {
			return Site{}, false, err
		}
		return Site{}, false, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Site{}, false, fmt.Errorf("placement: enrol site: %w", err)
	}
	defer tx.Rollback()
	cur, err := scanSite(tx.QueryRowContext(ctx, `SELECT `+siteColumns+` FROM sites WHERE site_id = ? FOR UPDATE`, e.ID))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		now := s.now().UTC()
		if _, err := tx.ExecContext(ctx, `INSERT INTO sites
			(site_id, host_key_id, class, roles, arch, backend, capacity, endpoint, state, epoch, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?)`,
			e.ID, e.HostKeyID, e.Class, joinRoles([]string{RoleSite}), e.Arch, e.Backend, e.Capacity, e.Endpoint, SiteJoining, now); err != nil {
			return Site{}, false, fmt.Errorf("placement: enrol site %s: %w", e.ID, err)
		}
		site, err = scanSite(tx.QueryRowContext(ctx, `SELECT `+siteColumns+` FROM sites WHERE site_id = ?`, e.ID))
		if err != nil {
			return Site{}, false, fmt.Errorf("placement: read site %s: %w", e.ID, err)
		}
		if err := tx.Commit(); err != nil {
			return Site{}, false, fmt.Errorf("placement: enrol site %s: %w", e.ID, err)
		}
		return site, true, nil
	case err != nil:
		return Site{}, false, fmt.Errorf("placement: read site %s: %w", e.ID, err)
	}
	if cur.HasRole(RoleHome) {
		return Site{}, false, fmt.Errorf("%w: %s is a home; its row is not enrolled over", ErrInvalid, cur.ID)
	}
	if cur.HostKeyID == e.HostKeyID && cur.Endpoint == e.Endpoint && cur.Class == e.Class && cur.Arch == e.Arch && cur.Backend == e.Backend && cur.Capacity == e.Capacity {
		return cur, false, nil
	}
	// EVERY kind counts, on purpose (station S1, R6): a site that has a service
	// placed on it is in use, and the refusal names it.
	var held int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM placements WHERE state <> ? AND (site_id = ? OR target_site_id = ?)`, StateRemoved, e.ID, e.ID).Scan(&held); err != nil {
		return Site{}, false, fmt.Errorf("placement: count the placements on %s: %w", e.ID, err)
	}
	if held > 0 {
		ids, err := readIDs(ctx, tx, `SELECT computer_id FROM placements WHERE state <> ? AND (site_id = ? OR target_site_id = ?) ORDER BY computer_id LIMIT 5`, StateRemoved, e.ID, e.ID)
		if err != nil {
			return Site{}, false, err
		}
		return Site{}, false, fmt.Errorf("%w: %d computer(s) or service(s) are placed on or moving to %s: %s", ErrSiteInUse, held, e.ID, strings.Join(ids, ", "))
	}
	site, err = scanSite(tx.QueryRowContext(ctx, `UPDATE sites SET host_key_id = ?, class = ?, arch = ?, backend = ?, capacity = ?, endpoint = ?, epoch = epoch + 1, updated_at = ?
		WHERE site_id = ? RETURNING `+siteColumns,
		e.HostKeyID, e.Class, e.Arch, e.Backend, e.Capacity, e.Endpoint, s.now().UTC(), e.ID))
	if err != nil {
		return Site{}, false, fmt.Errorf("placement: enrol site %s: %w", e.ID, err)
	}
	if err := tx.Commit(); err != nil {
		return Site{}, false, fmt.Errorf("placement: enrol site %s: %w", e.ID, err)
	}
	return site, false, nil
}
