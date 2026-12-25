package worldmachine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

var errSnapshotLoadPanicked = errors.New("worldmachine: snapshot load panicked")

const (
	// snapshotLoadTimeout bounds a shared load, which no single caller's
	// deadline cancels. A full-scope load took about 27 s on the Paper VM
	// (2026-12-22), longer than the 15 s capture-ingest deadline.
	snapshotLoadTimeout = 90 * time.Second
	// maxPendingWrites bounds the writes held for replay onto an in-flight
	// load; past it the load is dropped from the cache.
	maxPendingWrites = 4096
)

// SnapshotCache is a per-scope cache of decoded world-machine snapshots with
// singleflight loading. Concurrent Snapshot calls for the same scope share
// one load, which runs detached from any caller's cancellation, and a
// completed snapshot is served from memory with committed writes applied to
// it (ApplyObjects). GetOrLoad returns a clone with fresh top-level maps,
// taken under mu, because callers (IngestCapturesBatch, Texture score
// staging) mutate the maps of the snapshot they hold and ApplyObjects mutates
// the cached one. GetShared hands read-only callers the cached snapshot
// itself; ApplyObjects then writes into a clone of it, so a handed-out
// snapshot never changes.
type SnapshotCache struct {
	mu      sync.Mutex
	entries map[Scope]*snapshotCacheEntry
	gens    map[Scope]uint64
	writers map[Scope]*sync.Mutex
}

type snapshotCacheEntry struct {
	gen    uint64
	done   chan struct{}
	cancel context.CancelFunc
	snap   *Snapshot
	err    error
	// pending holds writes committed while the load was in flight.
	pending []func(*Snapshot)
	// shared marks snap as handed out by GetShared: it is immutable from
	// then on, and the next write replaces it.
	shared bool
	// reset marks an entry dropped by Reset or an invalidation: nothing it
	// loaded may be served, and its waiters load again.
	reset bool
}

// NewSnapshotCache returns an empty snapshot cache.
func NewSnapshotCache() *SnapshotCache {
	return &SnapshotCache{entries: map[Scope]*snapshotCacheEntry{}, gens: map[Scope]uint64{}}
}

// Reset drops every cached snapshot and cancels in-flight loads; their
// waiters load again. It is called when a store is reopened onto a different
// database.
func (c *SnapshotCache) Reset() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for scope, e := range c.entries {
		c.gens[scope]++
		e.reset = true
		if e.cancel != nil {
			e.cancel()
		}
	}
	c.entries = map[Scope]*snapshotCacheEntry{}
}

// Invalidate drops the scope's cached snapshot and cancels any in-flight load
// for the scope; its waiters load again.
func (c *SnapshotCache) Invalidate(scope Scope) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.invalidateLocked(scope)
}

func (c *SnapshotCache) invalidateLocked(scope Scope) {
	if c.gens == nil {
		c.gens = map[Scope]uint64{}
	}
	c.gens[scope]++
	e, ok := c.entries[scope]
	if !ok {
		return
	}
	e.reset = true
	if e.cancel != nil {
		e.cancel()
	}
	delete(c.entries, scope)
}

// ApplyObjects writes committed objects through to the scope's snapshot: a
// completed one is updated in place, an in-flight load replays them before it
// publishes. Pass them in commit order. A tombstoned or undecodable object
// invalidates the scope instead; kinds a snapshot does not hold are ignored.
func (c *SnapshotCache) ApplyObjects(scope Scope, objs []objectgraph.Object) {
	if c == nil {
		return
	}
	c.mu.Lock()
	_, cached := c.entries[scope]
	gen := c.gens[scope]
	c.mu.Unlock()
	// An entry created after this check loads after the commit, so it already
	// holds these objects.
	if !cached {
		return
	}
	// Decode everything first: a snapshot is never left half applied.
	applies := make([]func(*Snapshot), 0, len(objs))
	for _, obj := range objs {
		if obj.OwnerID != scope.OwnerID || obj.ComputerID != scope.ComputerID || !isSnapshotKind(obj.ObjectKind) {
			continue
		}
		apply, err := decodeSnapshotObject(obj)
		if obj.Tombstone || err != nil {
			c.Invalidate(scope)
			return
		}
		applies = append(applies, apply)
	}
	if len(applies) == 0 {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	// A Reset or invalidation while decoding means these objects may belong
	// to a replaced database; any entry created since loads for itself.
	e, ok := c.entries[scope]
	if !ok || c.gens[scope] != gen {
		return
	}
	select {
	case <-e.done:
		if e.snap == nil {
			c.invalidateLocked(scope)
			return
		}
		if e.shared {
			e.snap, e.shared = e.snap.clone(), false
		}
		for _, apply := range applies {
			apply(e.snap)
		}
	default:
		if len(e.pending)+len(applies) > maxPendingWrites {
			c.invalidateLocked(scope)
			return
		}
		e.pending = append(e.pending, applies...)
	}
}

// writeLock returns the lock that keeps commits of one scope and their
// ApplyObjects in the same order, across Store handles.
func (c *SnapshotCache) writeLock(scope Scope) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.writers == nil {
		c.writers = map[Scope]*sync.Mutex{}
	}
	m, ok := c.writers[scope]
	if !ok {
		m = &sync.Mutex{}
		c.writers[scope] = m
	}
	return m
}

// view runs fn on the completed cached snapshot without cloning it, reporting
// false when there is none. fn must not retain or mutate the snapshot.
func (c *SnapshotCache) view(scope Scope, fn func(*Snapshot)) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[scope]
	if !ok {
		return false
	}
	select {
	case <-e.done:
		if e.snap == nil {
			return false
		}
		fn(e.snap)
		return true
	default:
		return false
	}
}

// GetOrLoad returns the cached snapshot for scope or runs load once for all
// concurrent callers of the same scope. load keeps ctx's values but not its
// cancellation; each caller, the first included, stops waiting when its own
// ctx ends. The returned snapshot is a clone safe for the caller to mutate.
func (c *SnapshotCache) GetOrLoad(ctx context.Context, scope Scope, load func(context.Context) (*Snapshot, error)) (*Snapshot, error) {
	return c.get(ctx, scope, load, false)
}

// GetShared is GetOrLoad without the copy: every caller between two writes
// gets the same snapshot, which it must not mutate.
func (c *SnapshotCache) GetShared(ctx context.Context, scope Scope, load func(context.Context) (*Snapshot, error)) (*Snapshot, error) {
	return c.get(ctx, scope, load, true)
}

func (c *SnapshotCache) get(ctx context.Context, scope Scope, load func(context.Context) (*Snapshot, error), shared bool) (*Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c == nil {
		if load == nil {
			return nil, nil
		}
		snap, err := load(ctx)
		if err != nil {
			return nil, err
		}
		if shared {
			return snap, nil
		}
		return snap.clone(), nil
	}
	for {
		c.mu.Lock()
		if c.entries == nil {
			c.entries = map[Scope]*snapshotCacheEntry{}
		}
		if c.gens == nil {
			c.gens = map[Scope]uint64{}
		}
		e, ok := c.entries[scope]
		if !ok {
			loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), snapshotLoadTimeout)
			e = &snapshotCacheEntry{gen: c.gens[scope], done: make(chan struct{}), cancel: cancel}
			c.entries[scope] = e
			go c.runLoad(loadCtx, scope, e, load)
		}
		c.mu.Unlock()

		select {
		case <-e.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}

		c.mu.Lock()
		if e.reset {
			c.mu.Unlock()
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			continue
		}
		if e.err != nil {
			c.mu.Unlock()
			return nil, e.err
		}
		out := e.snap
		if shared {
			e.shared = true
		} else {
			out = out.clone()
		}
		c.mu.Unlock()
		return out, nil
	}
}

func (c *SnapshotCache) runLoad(ctx context.Context, scope Scope, e *snapshotCacheEntry, load func(context.Context) (*Snapshot, error)) {
	var (
		snap *Snapshot
		err  error
	)
	defer func() {
		// The load has its own goroutine: an unrecovered panic here would
		// take the process down.
		if r := recover(); r != nil {
			snap, err = nil, fmt.Errorf("%w: %v", errSnapshotLoadPanicked, r)
		}
		e.cancel()
		c.mu.Lock()
		defer c.mu.Unlock()
		current := c.entries[scope] == e && c.gens[scope] == e.gen
		if err == nil && current && snap != nil {
			for _, apply := range e.pending {
				apply(snap)
			}
		}
		e.pending = nil
		if !current {
			// The load missed writes or read a replaced database.
			e.reset = true
		}
		e.snap, e.err = snap, err
		if (err != nil || !current) && c.entries[scope] == e {
			delete(c.entries, scope)
		}
		close(e.done)
	}()
	snap, err = load(ctx)
}

// clone returns a snapshot with fresh top-level maps. Struct values are
// copied by value; callers only replace whole map entries (never mutate maps
// or slices nested inside a snapshot value), so the top-level copies keep
// the cached snapshot immutable.
func (s *Snapshot) clone() *Snapshot {
	if s == nil {
		return nil
	}
	out := &Snapshot{
		Entities:      make(map[string]Entity, len(s.Entities)),
		Sources:       make(map[string]Source, len(s.Sources)),
		Events:        make(map[string]Event, len(s.Events)),
		Backings:      make(map[string]Backing, len(s.Backings)),
		Citations:     make(map[string]Citation, len(s.Citations)),
		Supersessions: make(map[string]string, len(s.Supersessions)),
		Settlements:   make(map[string]HorizonSettlement, len(s.Settlements)),
		backingHashes: make(map[string]string, len(s.backingHashes)),
	}
	for k, v := range s.Entities {
		out.Entities[k] = v
	}
	for k, v := range s.Sources {
		out.Sources[k] = v
	}
	for k, v := range s.Events {
		out.Events[k] = v
	}
	for k, v := range s.Backings {
		out.Backings[k] = v
	}
	for k, v := range s.Citations {
		out.Citations[k] = v
	}
	for k, v := range s.Supersessions {
		out.Supersessions[k] = v
	}
	for k, v := range s.Settlements {
		out.Settlements[k] = v
	}
	for k, v := range s.backingHashes {
		out.backingHashes[k] = v
	}
	return out
}
