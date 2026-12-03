package placement

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
)

// ErrSiteInUse is an enrolment that would change a site that holds, or is the
// target of, a computer: its fields change only while no computer is placed on it.
var ErrSiteInUse = errors.New("placement: the site holds a computer; its enrolment cannot change")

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

// ValidSiteEndpoint says whether e is an endpoint home may send a signed
// instruction to: http or https, a host and optional port, no credentials, no
// path, query or fragment. Plain http only to localhost or a literal loopback or
// private address (the tunnel's), because the instruction would cross it unencrypted.
func ValidSiteEndpoint(e string) error {
	u, err := url.Parse(e)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return fmt.Errorf("endpoint %q is not a URL", e)
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("endpoint %q must be scheme://host:port with no credentials, path or query", e)
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		h := u.Hostname()
		if h == "localhost" {
			return nil
		}
		if ip, err := netip.ParseAddr(h); err == nil && (ip.IsLoopback() || ip.IsPrivate()) {
			return nil
		}
		return fmt.Errorf("endpoint %q is plain http to a name or a public address; use https, or a private tunnel address", e)
	}
	return fmt.Errorf("endpoint %q is not http or https", e)
}

func (e SiteEnrollment) normalized() (SiteEnrollment, error) {
	e.ID, e.HostKeyID = strings.TrimSpace(e.ID), strings.TrimSpace(e.HostKeyID)
	e.Endpoint = strings.TrimRight(strings.TrimSpace(e.Endpoint), "/")
	if !siteIDPattern.MatchString(e.ID) {
		return e, fmt.Errorf("%w: site id %q (lower case letters, digits, . _ -)", ErrInvalid, e.ID)
	}
	if e.HostKeyID == "" || len(e.HostKeyID) > 128 || strings.ContainsAny(e.HostKeyID, " \t\r\n") {
		return e, fmt.Errorf("%w: host_key_id is required (the id `siterelay key-id` prints, no spaces, at most 128 characters)", ErrInvalid)
	}
	if err := ValidSiteEndpoint(e.Endpoint); err != nil {
		return e, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if _, _, err := net.SplitHostPort(strings.TrimPrefix(strings.TrimPrefix(e.Endpoint, "https://"), "http://")); err != nil && !strings.HasPrefix(e.Endpoint, "https://") {
		return e, fmt.Errorf("%w: endpoint %q has no port", ErrInvalid, e.Endpoint)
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
	var held int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM placements WHERE state <> ? AND (site_id = ? OR target_site_id = ?)`, StateRemoved, e.ID, e.ID).Scan(&held); err != nil {
		return Site{}, false, fmt.Errorf("placement: count computers on %s: %w", e.ID, err)
	}
	if held > 0 {
		return Site{}, false, fmt.Errorf("%w: %d computer(s) are placed on or moving to %s", ErrSiteInUse, held, e.ID)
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
