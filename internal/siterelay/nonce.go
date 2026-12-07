package siterelay

import (
	"crypto/sha256"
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
	// ErrNonceGuestFull: this guest holds its whole share; others are served.
	ErrNonceGuestFull = errors.New("siterelay: this guest has filled its share of the nonce cache")
	// ErrNonceGuestsFull: maxNonceGuests guests already hold memory.
	ErrNonceGuestsFull = errors.New("siterelay: more guests hold nonces than a site's address pool allows")
)

// What the replay memory costs, and the caps that follow from it.
//
// A live nonce is held as a fixed-size digest, not the string: the first 16
// bytes of its SHA-256 (a 128-bit digest: two different nonces collide with
// probability about n^2/2^129, below 2^-90 for a million live entries, and a
// collision only refuses a request as a replay). An entry is a 32-byte queue
// slot (16 digest, 8 receipt time, 8 pointer to its guest's count) and a
// slot in the set (17 bytes of key and control before load-factor slack),
// both with slice and map growth slack. NonceEntryBytes is the budget one live
// entry may cost; TestMemoryPerEntryIsWithinTheBudgetAndTheCapsFollowFromIt
// measures it with runtime.MemStats at a whole site's total and fails above
// it. (Measured about 72 on darwin at 262,144 entries; the string form cost
// about 110 to 130 bytes.)
//
// The caps are set from memory, not from a rate. No sender-side bound exists
// to derive them from: the relay allows 32 calls in flight per guest over a
// tunnel of well under a millisecond, so a guest's rate is bounded by the
// service behind it, not by the relay. The rule for such a cap is that it be
// no lower than before for any one guest, so:
//
//   - DefaultGuestNonceCap = 65,536, twice the 32,768 one guest could take
//     when the whole site had that: 546 requests a second held through the
//     two-minute window. Worst case 65,536 x NonceEntryBytes = 6 MiB.
//   - DefaultNonceCap = 262,144 live nonces for the whole site and port,
//     eight times the 32,768 before (2,184 a second): four guests at their
//     full share. Worst case 262,144 x NonceEntryBytes = 24 MiB.
//   - All sites: maxNonceSites (16) x 5 ports x 24 MiB = 1.9 GiB if sixteen
//     sites each filled the total on every port at once; home has about 20
//     GiB free. The realistic worst case is one or two sites on one or two
//     ports.
//
// Three things the numbers are not. (1) They are what a burst LEAVES, per
// site and port: Go maps and the queue's backing array do not shrink, so the
// memory is retained after a burst until the process restarts. (2) 96 bytes
// is the budget; about 72 were measured (darwin). The guest key adds at most
// 39 bytes of text per guest (canonicalGuest, a full IPv6 form) plus a
// 24-byte struct and map slot, at most 4,096 guests: under 0.5 MiB a site and
// port, inside the budget's slack of 24 bytes x 262,144 entries. (3) The caps
// are "no lower than before, within a memory budget", not derived from a
// sender bound: none exists. Four guests at their full share can still fill a
// site's total and starve a fifth: the one-guest failure now needs four, a
// named residual.
//
// A guest below the total but at its share is refused alone
// (ErrNonceGuestFull); the site total still binds when guests together reach
// it (ErrNonceCacheFull), as it did before.
const (
	NonceEntryBytes      = 96
	DefaultNonceCap      = 1 << 18
	DefaultGuestNonceCap = 1 << 16
)

// maxNonceGuests bounds how many guests of one site hold replay memory at
// once (a guest holds a place from its first live nonce until its last
// expires). A site's guests are addresses of the host's VM pool, and that pool
// is vmSubnetSecondOctetCount x 256 = 4,096 addresses
// (internal/vmmanager/manager.go; a test reads the source and fails if they
// differ), so a site cannot have more distinct guests than that. Past it a
// request is refused (ErrNonceGuestsFull) and the log names this bound.
const maxNonceGuests = 16 * 256

// maxNonceSites bounds how many sites have a cache (a site gets one only
// after its row, key and state have passed).
const maxNonceSites = 16

// NonceCache is one site's replay memory.
//
// The replay lookup is site-wide and only the QUOTA is per guest. The
// signed text includes the guest (canonical, proto.go), so a captured request
// cannot be replayed under another guest: its signature would fail. A
// per-guest lookup would therefore be sound against a captured request. It
// would not be sound against the signer: a site holds its own key and picks
// the nonce, so it could present one nonce under two guests and have both
// accepted. A single set of digests for the site refuses that too, costs
// nothing more, and keeps the property exactly as it was: a nonce seen
// within the window is refused whichever guest presents it. Only the count
// of live entries is kept per guest, and only that is limited per guest.
type NonceCache struct {
	mu        sync.Mutex
	cap       int // live nonces for the whole site
	guestCap  int // live nonces one guest may hold
	maxGuests int // guests holding live nonces at once
	window    time.Duration
	q         []nonceEntry // FIFO in receipt order; q[head:] are live
	head      int
	set       map[nonceKey]struct{}
	guests    map[string]*guestShare
	work      int
}

type nonceKey [16]byte

type guestShare struct {
	name string
	n    int
}

type nonceEntry struct {
	key nonceKey
	at  int64 // local receipt, unix nanoseconds
	g   *guestShare
}

// NewNonceCache returns a cache of at most cap nonces kept for window, with
// no smaller share for one guest.
func NewNonceCache(cap int, window time.Duration) *NonceCache {
	return NewGuestNonceCache(cap, cap, maxNonceGuests, window)
}

// NewGuestNonceCache returns a cache of at most cap live nonces, of which one
// guest may hold at most guestCap, held by at most maxGuests guests.
func NewGuestNonceCache(cap, guestCap, maxGuests int, window time.Duration) *NonceCache {
	return &NonceCache{cap: cap, guestCap: guestCap, maxGuests: maxGuests, window: window,
		set: map[nonceKey]struct{}{}, guests: map[string]*guestShare{}}
}

// Add records nonce, received at local time now, for no particular guest.
func (c *NonceCache) Add(nonce string, now time.Time) error { return c.AddFor("", nonce, now) }

// AddFor records nonce, presented by guest, received at local time now.
func (c *NonceCache) AddFor(guest, nonce string, now time.Time) error {
	_, err := c.AddForLive(guest, nonce, now)
	return err
}

// AddForLive is AddFor, and also returns the number of live nonces after the
// call, read under the lock the call holds (the ingress logs it and counts it
// without taking the lock a second time).
func (c *NonceCache) AddForLive(guest, nonce string, now time.Time) (int, error) {
	sum := sha256.Sum256([]byte(nonce))
	var key nonceKey
	copy(key[:], sum[:])
	at := now.UnixNano()
	win := int64(c.window)
	c.mu.Lock()
	defer c.mu.Unlock()
	// A nonce is held through the instant receipt+window inclusive: a request
	// stamped at the late edge of the acceptance window is still verifiable
	// then, so it is only free strictly after.
	for c.head < len(c.q) && at > c.q[c.head].at+win {
		e := c.q[c.head]
		delete(c.set, e.key)
		if e.g.n--; e.g.n == 0 {
			delete(c.guests, e.g.name)
		}
		c.q[c.head] = nonceEntry{}
		c.head++
		c.work++
	}
	c.work++
	// A replay is a replay before it is anything else: refused as such at a
	// full share and a full site, and never charged to a guest.
	if _, ok := c.set[key]; ok {
		return len(c.set), ErrNonceReplay
	}
	g := c.guests[guest]
	switch {
	case g == nil && len(c.guests) >= c.maxGuests:
		return len(c.set), ErrNonceGuestsFull
	case len(c.set) >= c.cap:
		return len(c.set), ErrNonceCacheFull
	case g != nil && g.n >= c.guestCap:
		return len(c.set), ErrNonceGuestFull
	}
	if g == nil {
		g = &guestShare{name: guest}
		c.guests[guest] = g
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
	c.q = append(c.q, nonceEntry{key: key, at: at, g: g})
	c.set[key] = struct{}{}
	g.n++
	return len(c.set), nil
}

// GuestLen is the number of live nonces a guest holds.
func (c *NonceCache) GuestLen(guest string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if g := c.guests[guest]; g != nil {
		return g.n
	}
	return 0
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
	c := NewGuestNonceCache(DefaultNonceCap, DefaultGuestNonceCap, maxNonceGuests, s.window)
	s.m[site] = c
	return c, true
}
