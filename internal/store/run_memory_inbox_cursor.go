package store

// The paper VM's inbox cursor read (LoadInboxCursorForDesk in agentcore) was
// the top store_stalled holder: every desk cell start scanned all of the
// agent's rlm_inbox_cursor rows (20,646 rows, median 3.5 s, on the single
// write connection). rlm_inbox_cursor rows are never retired, so the scan
// only grows. This file keeps the per-(owner, agent) channel watermarks in
// memory: one cold scan on first lookup, then O(1) answers, advanced
// write-through whenever a cursor entry is committed (direct SQL append,
// projection finalize, and tape replay) and cleared on Reopen.

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
)

const runMemoryInboxCursorKind = "rlm_inbox_cursor"

type inboxCursorKey struct {
	ownerID string
	agentID string
}

// inboxCursorEntry holds one (ownerID, agentID) key's channel maxima. A
// write-through update may land before the key's first scan finishes; the
// scan then merges monotonically into byChannel under the cache mutex, so a
// concurrent commit is never overwritten by an older snapshot.
type inboxCursorEntry struct {
	loaded    bool
	loading   bool
	wait      chan struct{}
	byChannel map[string]uint64
}

type inboxCursorCache struct {
	mu      sync.Mutex
	entries map[inboxCursorKey]*inboxCursorEntry
	// loads counts cold database scans; only tests read it.
	loads int64
}

func (c *inboxCursorCache) reset() {
	c.mu.Lock()
	c.entries = nil
	c.loads = 0
	c.mu.Unlock()
}

// inboxCursorDetailsValue decodes the channel and cursor of one cursor entry,
// matching agentcore's inboxCursorValue: the cursor is a JSON number decoded
// by encoding/json as float64 in stored rows, while tests and in-memory
// writers may pass int64 or uint64.
func inboxCursorDetailsValue(details map[string]any) (string, uint64, bool) {
	channel, _ := details["channel_id"].(string)
	switch v := details["cursor"].(type) {
	case float64:
		if v < 0 {
			return channel, 0, true
		}
		return channel, uint64(v), true
	case int64:
		if v > 0 {
			return channel, uint64(v), true
		}
	case uint64:
		return channel, v, true
	case json.Number:
		if n, err := v.Int64(); err == nil {
			if n > 0 {
				return channel, uint64(n), true
			}
		} else if f, err := v.Float64(); err == nil && f >= 0 {
			return channel, uint64(f), true
		}
	}
	return channel, 0, true
}

func inboxCursorFromDetailsJSON(detailsJSON string) (string, uint64, bool) {
	if strings.TrimSpace(detailsJSON) == "" || detailsJSON == "{}" {
		return "", 0, false
	}
	var details map[string]any
	if err := json.Unmarshal([]byte(detailsJSON), &details); err != nil {
		return "", 0, false
	}
	return inboxCursorDetailsValue(details)
}

// record advances a key's channel watermark monotonically. An owner-scoped
// write also advances the unscoped ("", agent) key when that key exists or is
// later loaded: an empty-owner query sees every owner's rows for the agent,
// while a named-owner query never sees another owner's rows.
func (c *inboxCursorCache) record(ownerID, agentID, channelID string, cursor uint64) {
	if cursor == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[inboxCursorKey]*inboxCursorEntry{}
	}
	merge := func(key inboxCursorKey) {
		entry := c.entries[key]
		if entry == nil {
			entry = &inboxCursorEntry{byChannel: map[string]uint64{}}
			c.entries[key] = entry
		}
		if entry.byChannel == nil {
			entry.byChannel = map[string]uint64{}
		}
		if cursor > entry.byChannel[channelID] {
			entry.byChannel[channelID] = cursor
		}
	}
	merge(inboxCursorKey{ownerID: ownerID, agentID: agentID})
	if ownerID != "" {
		merge(inboxCursorKey{ownerID: "", agentID: agentID})
	}
}

func (s *Store) observeRunMemoryCursorAppend(ownerID, agentID, kind, detailsJSON string) {
	if strings.TrimSpace(kind) != runMemoryInboxCursorKind {
		return
	}
	channel, cursor, ok := inboxCursorFromDetailsJSON(detailsJSON)
	if !ok || cursor == 0 {
		return
	}
	s.inboxCursors.record(ownerID, agentID, channel, cursor)
}

func (s *Store) observeRunMemoryCursorProjection(entry computerevent.RunMemoryEntryProjection) {
	if strings.TrimSpace(entry.Kind) != runMemoryInboxCursorKind {
		return
	}
	channel, cursor, ok := inboxCursorFromDetailsJSON(entry.DetailsJSON)
	if !ok || cursor == 0 {
		return
	}
	s.inboxCursors.record(entry.OwnerID, entry.AgentID, channel, cursor)
}

// observeRunMemoryBatchAfterCommit advances the cache for a projection batch
// that committed, covering live projection finalize and tape replay. It is
// called only after tx.Commit succeeds, so a dry run or rolled-back batch
// never moves a cached cursor. A retire op that could delete cursor rows
// (its keep kinds omit rlm_inbox_cursor) clears the cache instead.
func (s *Store) observeRunMemoryBatchAfterCommit(batch *computerevent.ProjectionBatch) {
	if s == nil || batch == nil {
		return
	}
	for _, op := range batch.Ops {
		switch strings.TrimSpace(op.Kind) {
		case computerevent.ProjectionOpRunMemoryEntry:
			var entry computerevent.RunMemoryEntryProjection
			if err := json.Unmarshal(op.Body, &entry); err != nil {
				continue
			}
			s.observeRunMemoryCursorProjection(entry)
		case computerevent.ProjectionOpRunMemoryEntries:
			p, err := computerevent.DecodeRunMemoryEntries(op.Body)
			if err != nil {
				continue
			}
			for _, entry := range p.Entries {
				s.observeRunMemoryCursorProjection(entry)
			}
		case computerevent.ProjectionOpRunMemoryRetire:
			p, err := computerevent.DecodeRunMemoryRetire(op.Body)
			keepCursors := false
			if err == nil {
				for _, kind := range p.KeepKinds {
					if strings.TrimSpace(kind) == runMemoryInboxCursorKind {
						keepCursors = true
						break
					}
				}
			}
			if !keepCursors {
				s.inboxCursors.reset()
			}
		}
	}
}

// MaxInboxCursorForAgent returns the greatest durable cursor for the channel
// among the desk agent's rlm_inbox_cursor entries, scoped to ownerID when
// non-empty (the same scoping as ListRunMemoryEntriesForAgent and
// LoadInboxCursorForDesk). Runtime reductions with an installed archive reader
// use runtimeCursorStore and the verified archive cursor path; this hot cache
// remains the complete-store fallback on incomplete archive coverage, for a
// runtime with no archive reader installed, and for direct store callers. The
// first lookup for an
// (ownerID, agentID) scans
// once on the read pool; every later lookup, and every cursor committed by
// this process before the query, is served from the write-through cache.
func (s *Store) MaxInboxCursorForAgent(ctx context.Context, ownerID, agentID, channelID string) (uint64, error) {
	if strings.TrimSpace(agentID) == "" {
		return 0, nil
	}
	key := inboxCursorKey{ownerID: ownerID, agentID: agentID}
	cache := &s.inboxCursors
	for {
		cache.mu.Lock()
		if cache.entries == nil {
			cache.entries = map[inboxCursorKey]*inboxCursorEntry{}
		}
		entry := cache.entries[key]
		if entry == nil {
			entry = &inboxCursorEntry{byChannel: map[string]uint64{}}
			cache.entries[key] = entry
		}
		if entry.loaded {
			cursor := entry.byChannel[channelID]
			cache.mu.Unlock()
			return cursor, nil
		}
		if entry.loading {
			wait := entry.wait
			cache.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return 0, ctx.Err()
			}
		}
		entry.loading = true
		entry.wait = make(chan struct{})
		cache.loads++
		cache.mu.Unlock()

		entries, err := s.ListRunMemoryEntriesForAgent(ctx, ownerID, agentID, []string{runMemoryInboxCursorKind})
		loaded := map[string]uint64{}
		if err == nil {
			for _, e := range entries {
				if string(e.Kind) != runMemoryInboxCursorKind {
					continue
				}
				channel, cursor, ok := inboxCursorDetailsValue(e.Details)
				if !ok || cursor == 0 {
					continue
				}
				if cursor > loaded[channel] {
					loaded[channel] = cursor
				}
			}
		}

		cache.mu.Lock()
		if err == nil {
			// Merge monotonically: a commit that landed after this query's
			// snapshot and before this lock was recorded in entry.byChannel
			// by the writer, and must win over the older scan value.
			for channel, cursor := range loaded {
				if cursor > entry.byChannel[channel] {
					entry.byChannel[channel] = cursor
				}
			}
			entry.loaded = true
		}
		entry.loading = false
		wait := entry.wait
		entry.wait = nil
		cursor := entry.byChannel[channelID]
		cache.mu.Unlock()
		if wait != nil {
			close(wait)
		}
		if err != nil {
			return 0, err
		}
		return cursor, nil
	}
}

// inboxCursorCacheLoads is the number of cold scans the cache has run; tests
// assert it does not grow on repeated lookups or write-through updates.
func (s *Store) inboxCursorCacheLoads() int64 {
	s.inboxCursors.mu.Lock()
	defer s.inboxCursors.mu.Unlock()
	return s.inboxCursors.loads
}
