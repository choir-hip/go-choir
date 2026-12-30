package store

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

type bodyCompactor struct {
	cursor   string
	done     bool
	draining bool
	stats    objectgraph.BodyCompactionStats
	freed    int64
}

// Local hint only, outside the SQLite witness. A lost cursor repeats
// guarded work. A stale cursor after a restore can only skip savings.
func (s *Store) loadBodyCompactor() (bodyCompactor, error) {
	b, err := os.ReadFile(s.statePath + ".zstd-cursor")
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return bodyCompactor{cursor: string(b)}, err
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
	if !c.draining {
		old := c.stats.Rows
		scanStart := time.Now()
		next, err := objectgraph.CompactBodyPage(ctx, s.readDB, s.db, c.cursor, &c.stats)
		if err != nil {
			return err
		}
		if next == "" {
			c.draining = true
		} else {
			if err := s.saveBodyCursor(next); err != nil {
				return err
			}
			c.cursor = next
			if c.stats.Rows == old {
				// Pace read-only scan pages too so skipping excluded or already-compressed
				// rows on a large database does not peg disk I/O.
				if pause := 9 * time.Since(scanStart); pause > 0 {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(pause):
					}
				}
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
					log.Printf("store: body compression rows=%d logical=%d physical=%d saved=%d reclaimed_pages=%d done=%t", c.stats.Rows, c.stats.Logical, c.stats.Physical, c.stats.Logical-c.stats.Physical, c.freed, c.done)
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
