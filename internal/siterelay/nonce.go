package siterelay

import (
	"errors"
	"sync"
	"time"
)

// Replay protection. A request is acceptable when its claimed time is within
// skew of home's clock, so the same request can be replayed until its claimed
// time plus skew, which is at most 2*skew after home first received it. The
// cache therefore keeps a nonce for 2*skew counted from LOCAL receipt, never
// from the claimed time (a request stamped at one edge of the window must
// not be able to expire one stamped at the other).
//
// The cache is hard-capped and does constant work per insert: nonces sit in a
// FIFO in receipt order, and only the head is ever examined for expiry. When
// the cap is reached with every entry still live, Add refuses
// (ErrNonceCacheFull) instead of evicting a live nonce: a flood costs the
// flooding site its own service for a window, never a replay and never home's
// memory.
var (
	ErrNonceReplay    = errors.New("siterelay: nonce already seen")
	ErrNonceCacheFull = errors.New("siterelay: nonce cache is full")
)

// DefaultNonceCap bounds one site's live nonces: about 270 requests a second
// held for the 2-minute window, 32 bytes of key plus the entry each.
const DefaultNonceCap = 1 << 15

// maxNonceSites bounds how many sites have a cache (a site gets one only
// after its row, key and state have passed).
const maxNonceSites = 16

// NonceCache is one site's replay memory.
type NonceCache struct {
	mu     sync.Mutex
	cap    int
	window time.Duration
	q      []nonceEntry // FIFO in receipt order; q[head:] are live
	head   int
	set    map[string]struct{}
	work   int
}

type nonceEntry struct {
	nonce string
	at    time.Time
}

// NewNonceCache returns a cache of at most cap nonces kept for window.
func NewNonceCache(cap int, window time.Duration) *NonceCache {
	return &NonceCache{cap: cap, window: window, set: map[string]struct{}{}}
}

// Add records nonce, received at local time now.
func (c *NonceCache) Add(nonce string, now time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	// A nonce is held through the instant receipt+window inclusive: a request
	// stamped at the late edge of the acceptance window is still verifiable
	// then, so it is only free strictly after.
	for c.head < len(c.q) && now.After(c.q[c.head].at.Add(c.window)) {
		delete(c.set, c.q[c.head].nonce)
		c.q[c.head] = nonceEntry{}
		c.head++
		c.work++
	}
	c.work++
	if _, ok := c.set[nonce]; ok {
		return ErrNonceReplay
	}
	if len(c.set) >= c.cap {
		return ErrNonceCacheFull
	}
	if c.head > 0 && c.head >= len(c.q)/2 {
		// Compact: each entry moves at most once per halving, so the cost is
		// amortised constant per insert.
		n := copy(c.q, c.q[c.head:])
		for i := n; i < len(c.q); i++ {
			c.q[i] = nonceEntry{}
		}
		c.work += n
		c.q, c.head = c.q[:n], 0
	}
	c.q = append(c.q, nonceEntry{nonce: nonce, at: now})
	c.set[nonce] = struct{}{}
	return nil
}

// Len is the number of live nonces.
func (c *NonceCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.set)
}

// Work is the number of steps taken so far (a test reads it).
func (c *NonceCache) Work() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.work
}

// siteNonces hands each verified site its own cache, so one site's flood
// cannot use up another's room.
type siteNonces struct {
	mu     sync.Mutex
	m      map[string]*NonceCache
	window time.Duration
}

func (s *siteNonces) forSite(site string) (*NonceCache, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.m[site]; ok {
		return c, true
	}
	if s.m == nil {
		s.m = map[string]*NonceCache{}
	}
	if len(s.m) >= maxNonceSites {
		return nil, false
	}
	c := NewNonceCache(DefaultNonceCap, s.window)
	s.m[site] = c
	return c, true
}
