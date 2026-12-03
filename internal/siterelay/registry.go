package siterelay

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"
)

// Site is what home must know of a site to admit its relay.
type Site struct {
	ID    string
	KeyID string // the enrolled host key id (KeyID of its public key); "" admits nobody
	State string // sites.state; only "active" is admitted
}

// ErrUnknownSite: no sites row of that id.
var ErrUnknownSite = errors.New("siterelay: unknown site")

// Registry answers from home's `sites` table.
type Registry interface {
	Lookup(ctx context.Context, siteID string) (Site, error)
}

// SQLRegistry reads home's `sites` table (created by vmctl, internal/placement)
// directly: the columns host_key_id and state, nothing else. It does not use
// internal/placement's Store because that package rebinds its SQL through
// internal/dbx, which links the SQLite and MySQL drivers into the binary;
// a test checks that the columns named here are the table's.
type SQLRegistry struct{ DB *sql.DB }

// SitesQuery is the one statement the ingress runs.
const SitesQuery = `SELECT host_key_id, state FROM sites WHERE site_id = $1`

// Lookup implements Registry.
func (r SQLRegistry) Lookup(ctx context.Context, siteID string) (Site, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s := Site{ID: siteID}
	err := r.DB.QueryRowContext(ctx, SitesQuery, siteID).Scan(&s.KeyID, &s.State)
	if errors.Is(err, sql.ErrNoRows) {
		return Site{}, ErrUnknownSite
	}
	if err != nil {
		return Site{}, err
	}
	return s, nil
}

// CachedRegistry remembers an answer for TTL, so a door does not read the
// database for every request. A state change reaches the door within TTL.
// A failed read is never cached and never served from an earlier answer.
// Known sites and unknown names have separate, bounded rooms: a sender that
// varies the site name cannot push a real site's row out of the cache, and
// when a room is full the answer is simply not remembered.
type CachedRegistry struct {
	Inner Registry
	TTL   time.Duration
	Now   func() time.Time

	mu      sync.Mutex
	known   map[string]cached
	unknown map[string]time.Time
}

type cached struct {
	site Site
	at   time.Time
}

const (
	maxKnownCached   = 64
	maxUnknownCached = 256
)

// Lookup implements Registry.
func (c *CachedRegistry) Lookup(ctx context.Context, id string) (Site, error) {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	c.mu.Lock()
	if e, ok := c.known[id]; ok && now().Sub(e.at) < c.TTL {
		c.mu.Unlock()
		return e.site, nil
	}
	if at, ok := c.unknown[id]; ok && now().Sub(at) < c.TTL {
		c.mu.Unlock()
		return Site{}, ErrUnknownSite
	}
	c.mu.Unlock()
	s, err := c.Inner.Lookup(ctx, id)
	if err != nil && !errors.Is(err, ErrUnknownSite) {
		return Site{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	t := now()
	if err == nil {
		delete(c.unknown, id)
		if c.known == nil {
			c.known = map[string]cached{}
		}
		if _, ok := c.known[id]; ok || len(c.known) < maxKnownCached {
			c.known[id] = cached{site: s, at: t}
		}
		return s, nil
	}
	delete(c.known, id)
	if c.unknown == nil {
		c.unknown = map[string]time.Time{}
	}
	if _, ok := c.unknown[id]; ok || len(c.unknown) < maxUnknownCached {
		c.unknown[id] = t
	}
	return Site{}, err
}
