package store

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

type bodyCompactor struct {
	cursor    string
	kinds     []objectgraph.ObjectKind
	idlePages int
	done      bool
	draining  bool
	stats     objectgraph.BodyCompactionStats
	freed     int64
}

// Local hint only, outside the SQLite witness. A lost cursor repeats
// guarded work. A stale cursor after a restore can only skip savings.
func (s *Store) loadBodyCompactor() (bodyCompactor, error) {
	b, err := os.ReadFile(s.statePath + ".zstd-cursor")
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	cursor := string(b)
	// Z2 stored only a global ID. It cannot locate a kind in this pass.
	if !strings.Contains(cursor, "\x00") {
		cursor = ""
	}
	return bodyCompactor{cursor: cursor}, err
}

func (s *Store) saveBodyCursor(cursor string) error {
	f, err := os.CreateTemp(filepath.Dir(s.statePath), ".zstd-cursor-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(cursor)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), s.statePath+".zstd-cursor")
}

func (c *bodyCompactor) step(ctx context.Context, s *Store) error {
	if !c.draining && c.kinds == nil {
		kinds, err := objectgraph.BodyCompactionKinds(ctx, s.readDB)
		if err != nil {
			return err
		}
		kind, _, _ := strings.Cut(c.cursor, "\x00")
		if i := slices.Index(kinds, objectgraph.ObjectKind(kind)); i >= 0 {
			kinds = kinds[i:]
		} else {
			// A restored database may no longer contain the saved kind.
			c.cursor = ""
		}
		c.kinds = kinds
		c.draining = len(kinds) == 0
	}
	if !c.draining {
		_, key, _ := strings.Cut(c.cursor, "\x00")
		old := c.stats.Rows
		start := time.Now()
		next, err := objectgraph.CompactBodyPage(ctx, s.readDB, s.db, c.kinds[0], key, &c.stats)
		if err != nil {
			return err
		}
		changed := c.stats.Rows != old
		boundary := next == ""
		nextKinds := c.kinds
		nextDraining := c.draining
		if boundary && len(nextKinds) > 1 {
			nextKinds = nextKinds[1:]
		} else if boundary {
			// Keep the final high-water mark for subsequent boots.
			nextDraining = true
			next = key
		}
		nextCursor := string(nextKinds[0]) + "\x00" + next
		nextIdle := c.idlePages + 1
		if changed || boundary || nextIdle >= 20 {
			if err := s.saveBodyCursor(nextCursor); err != nil {
				return err
			}
			nextIdle = 0
		}
		c.kinds = nextKinds
		c.draining = nextDraining
		c.cursor = nextCursor
		c.idlePages = nextIdle
		if !changed && !c.draining {
			// Yield on read-only pages without multiplying slow disk stalls.
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(min(time.Since(start), 10*time.Millisecond)):
				return nil
			}
		}
	}
	// One vacuum per changed page, then one per step at the head until
	// the freelist empties or SQLite stops making progress.
	start := time.Now()
	freed, err := s.reclaimFreePagesBounded(ctx, 256)
	if err != nil {
		return err
	}
	c.freed += freed
	c.done = c.draining && freed == 0
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(9 * time.Since(start)):
		return nil
	}
}

func (s *Store) startBodyCompaction(parent context.Context) {
	s.closeMu.Lock()
	defer s.closeMu.Unlock()
	if s.closedOK || s.readDB == nil || s.statePath == "" {
		return
	}
	s.bodyMu.Lock()
	if s.bodyCancel != nil {
		s.bodyMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	s.bodyCancel = cancel
	s.bodyDone = done
	s.bodyMu.Unlock()
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			c, err := s.loadBodyCompactor()
			last := time.Now()
			for err == nil && !c.done && ctx.Err() == nil {
				err = c.step(ctx, s)
				if c.done || time.Since(last) >= time.Minute {
					kind, _, _ := strings.Cut(c.cursor, "\x00")
					log.Printf("store: body compression kind=%s rows=%d logical=%d physical=%d saved=%d reclaimed_pages=%d done=%t", kind, c.stats.Rows, c.stats.Logical, c.stats.Physical, c.stats.Logical-c.stats.Physical, c.freed, c.done)
					last = time.Now()
				}
			}
			if err == nil || ctx.Err() != nil {
				return
			}
			log.Printf("store: body compression will retry: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Minute):
			}
		}
	}()
}

// stopBodyCompaction cancels any running body compactor and waits until it
// exits or deadline expires. Called under closeMu (matching stopWALMaintenance).
func (s *Store) stopBodyCompaction(deadline time.Time) error {
	s.bodyMu.Lock()
	cancel, done := s.bodyCancel, s.bodyDone
	s.bodyMu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	wait := closeDeadline
	if !deadline.IsZero() {
		wait = time.Until(deadline)
	}
	if wait <= 0 {
		select {
		case <-done:
		default:
			return fmt.Errorf("%w: body compactor did not exit before close deadline", ErrCloseLeftOpen)
		}
	} else {
		select {
		case <-done:
		case <-time.After(wait):
			return fmt.Errorf("%w: body compactor did not exit before close deadline", ErrCloseLeftOpen)
		}
	}
	s.bodyMu.Lock()
	if s.bodyDone == done {
		s.bodyCancel = nil
		s.bodyDone = nil
	}
	s.bodyMu.Unlock()
	return nil
}
