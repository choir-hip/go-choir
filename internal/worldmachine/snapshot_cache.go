package worldmachine

import (
	"context"
	"errors"
	"sync"
)

var errSnapshotLoadPanicked = errors.New("worldmachine: snapshot load panicked")

// SnapshotCache is a per-scope cache of decoded world-machine snapshots with
// singleflight loading. Concurrent Snapshot calls for the same scope share
// one load, and a completed snapshot is served from memory until a write
// invalidates the scope. Every call receives a clone with fresh top-level
// maps, because callers (IngestCapturesBatch, Texture score staging) mutate
// the maps of the snapshot they hold; the cached snapshot itself is never
// mutated.
type SnapshotCache struct {
	mu      sync.Mutex
	entries map[Scope]*snapshotCacheEntry
	gens    map[Scope]uint64
}

type snapshotCacheEntry struct {
	gen  uint64
	done chan struct{}
	snap *Snapshot
	err  error
}

// NewSnapshotCache returns an empty snapshot cache.
func NewSnapshotCache() *SnapshotCache {
	return &SnapshotCache{entries: map[Scope]*snapshotCacheEntry{}, gens: map[Scope]uint64{}}
}

// Reset drops every cached snapshot and invalidates in-flight loads. It is
// called when a store is reopened onto a different database.
func (c *SnapshotCache) Reset() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.gens == nil {
		c.gens = map[Scope]uint64{}
	}
	// Bump every scope that has a load or entry so an in-flight load started
	// before Reset cannot publish into the fresh cache.
	for scope := range c.entries {
		c.gens[scope]++
	}
	c.entries = map[Scope]*snapshotCacheEntry{}
	c.mu.Unlock()
}

// Invalidate drops the scope's cached snapshot and marks any in-flight load
// for the scope as stale so it will not be published to the cache.
func (c *SnapshotCache) Invalidate(scope Scope) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.gens == nil {
		c.gens = map[Scope]uint64{}
	}
	if c.entries == nil {
		c.entries = map[Scope]*snapshotCacheEntry{}
	}
	c.gens[scope]++
	delete(c.entries, scope)
	c.mu.Unlock()
}

// GetOrLoad returns the cached snapshot for scope or runs load once for all
// concurrent callers of the same scope. The returned snapshot is always a
// clone safe for the caller to mutate.
func (c *SnapshotCache) GetOrLoad(ctx context.Context, scope Scope, load func(context.Context) (*Snapshot, error)) (*Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c == nil {
		fn := load
		if fn == nil {
			return nil, nil
		}
		snap, err := fn(ctx)
		if err != nil {
			return nil, err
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
		if e, ok := c.entries[scope]; ok {
			select {
			case <-e.done:
				snap, err := e.snap, e.err
				c.mu.Unlock()
				if err != nil {
					if (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) && ctx.Err() == nil {
						continue
					}
					return nil, err
				}
				return snap.clone(), nil
			default:
				c.mu.Unlock()
				select {
				case <-e.done:
					if e.err != nil {
						if (errors.Is(e.err, context.Canceled) || errors.Is(e.err, context.DeadlineExceeded)) && ctx.Err() == nil {
							continue
						}
						return nil, e.err
					}
					return e.snap.clone(), nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
		}
		e := &snapshotCacheEntry{gen: c.gens[scope], done: make(chan struct{})}
		c.entries[scope] = e
		c.mu.Unlock()

		var (
			snap *Snapshot
			err  error
		)
		func() {
			completed := false
			defer func() {
				c.mu.Lock()
				if completed {
					e.snap, e.err = snap, err
				} else {
					e.err = errSnapshotLoadPanicked
				}
				close(e.done)
				if !completed || err != nil || c.gens[scope] != e.gen {
					if c.entries[scope] == e {
						delete(c.entries, scope)
					}
				}
				c.mu.Unlock()
			}()
			snap, err = load(ctx)
			completed = true
		}()
		if err != nil {
			return nil, err
		}
		return snap.clone(), nil
	}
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
