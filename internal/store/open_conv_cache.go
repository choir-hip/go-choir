package store

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Project only IDs which actually passed the retirement CAS. A stale
// candidate must not remove a newer head.
type conversationChanges []objectgraph.Object

func (changes *conversationChanges) retire(kind string, matched []string) {
	if changes == nil || kind != string(ogKindConversationHead) {
		return
	}
	for _, id := range matched {
		*changes = append(*changes, objectgraph.Object{CanonicalID: id, ObjectKind: ogKindConversationHead, Tombstone: true})
	}
}

type conversationScope struct{ owner, computer string }

// The cached projection has one entry per open head, keyed by canonical ID.
// During the first scan heads is instead an overlay of the last committed
// change per ID (including closures). It is folded in before waking readers.
type openConversationEntry struct {
	heads  map[string]types.ConversationHead
	done   chan struct{}
	cancel context.CancelFunc
	err    error
}

type openConversationsCache struct {
	mu        sync.Mutex
	entries   map[conversationScope]*openConversationEntry
	afterScan func() // test barrier between reading the rows and publishing
}

func (c *openConversationsCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.resetLocked()
}

// Vocabulary migration can rewrite both IDs and bodies outside the
// projector. Discard the derived view atomically with those rare commits.
func (c *openConversationsCache) commitRewrite(tx *sql.Tx) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := tx.Commit(); err != nil {
		return err
	}
	c.resetLocked()
	return nil
}

func (c *openConversationsCache) resetLocked() {
	for scope := range c.entries {
		c.invalidateLocked(scope)
	}
}

func (c *openConversationsCache) invalidateLocked(scope conversationScope) {
	if e := c.entries[scope]; e != nil {
		delete(c.entries, scope)
		if e.cancel != nil {
			e.cancel()
		}
	}
}

func (c *openConversationsCache) read(ctx context.Context, graph *objectgraph.SQLStore, scope conversationScope) ([]types.ConversationHead, error) {
	if err := objectgraph.CheckReadAs(ctx, ogKindConversationHead); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[conversationScope]*openConversationEntry)
	}
	e := c.entries[scope]
	if e == nil {
		loadCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		e = &openConversationEntry{heads: make(map[string]types.ConversationHead), done: make(chan struct{}), cancel: cancel}
		c.entries[scope] = e
		go c.load(loadCtx, graph, scope, e)
	}
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-e.done:
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e.err != nil {
		return nil, e.err
	}
	if c.entries[scope] != e {
		return nil, fmt.Errorf("open rounds: scope invalidated during read")
	}
	var heads []types.ConversationHead
	for _, head := range e.heads {
		head.PendingCasts = maps.Clone(head.PendingCasts)
		head.Hypotheses = maps.Clone(head.Hypotheses)
		head.RecentResearchReports = slices.Clone(head.RecentResearchReports)
		heads = append(heads, head)
	}
	return heads, nil
}

func (c *openConversationsCache) load(ctx context.Context, graph *objectgraph.SQLStore, scope conversationScope, e *openConversationEntry) {
	objs, err := graph.ListObjectsByKindOwnerWhere(ctx, string(ogKindConversationHead), scope.owner, -1, func(h objectgraph.HeaderRow) (bool, error) {
		return !h.Tombstone && h.ComputerID == scope.computer, nil
	})
	open := make(map[string]types.ConversationHead)
	if err == nil {
		for _, obj := range objs {
			head, decodeErr := decodeLifecycleObject[types.ConversationHead](obj)
			if decodeErr != nil {
				err = fmt.Errorf("conversation head decode %s: %w", obj.CanonicalID, decodeErr)
				break
			}
			if head.Open {
				open[obj.CanonicalID] = head
			}
		}
	}
	if c.afterScan != nil {
		c.afterScan()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	defer close(e.done)
	e.cancel()
	e.cancel = nil
	if c.entries[scope] != e {
		return
	}
	if err != nil {
		delete(c.entries, scope)
		e.err = err
		return
	}
	for id, head := range e.heads {
		if head.Open {
			open[id] = head
		} else {
			delete(open, id)
		}
	}
	e.heads = open
}

// Fence reads across SQLite commit and publication. The writer connection
// can pass to another transaction as soon as Commit returns, so taking the
// lock only afterwards could apply two updates in reverse order. No SQL
// reads or waits for a load take place while holding this lock.
func (c *openConversationsCache) beforeCommit(objs []objectgraph.Object, deletedID string) func(bool) {
	if deletedID == "" && !slices.ContainsFunc(objs, isConversationChange) {
		return nil
	}
	c.mu.Lock()
	return func(committed bool) {
		defer c.mu.Unlock()
		if !committed || len(c.entries) == 0 {
			return
		}
		for _, obj := range objs {
			if isConversationChange(obj) {
				c.applyLocked(obj)
			}
		}
		if deletedID != "" {
			c.applyLocked(objectgraph.Object{CanonicalID: deletedID, Tombstone: true})
		}
	}
}

func isConversationChange(obj objectgraph.Object) bool {
	return obj.ObjectKind == ogKindConversationHead || strings.HasPrefix(obj.CanonicalID, "obj:"+string(ogKindConversationHead)+":")
}

func (c *openConversationsCache) applyLocked(obj objectgraph.Object) {
	// A physical delete has only the ID. Also remove an old membership if
	// an upsert replaces the kind or moves the row to a different scope.
	for scope, e := range c.entries {
		var head types.ConversationHead
		if !obj.Tombstone && obj.ObjectKind == ogKindConversationHead && scope == (conversationScope{obj.OwnerID, obj.ComputerID}) {
			var err error
			head, err = decodeLifecycleObject[types.ConversationHead](obj)
			if err != nil {
				c.invalidateLocked(scope)
				continue
			}
		}
		if head.Open || e.cancel != nil {
			e.heads[obj.CanonicalID] = head
		} else {
			delete(e.heads, obj.CanonicalID)
		}
	}
}
