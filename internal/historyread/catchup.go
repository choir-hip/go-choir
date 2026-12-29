package historyread

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/store"
)

// CatchUpOptions configures the single guest catch-up worker. The worker owns
// the only path that advances the catalog after canonical commits: it is
// woken by coalesced notifications, resumes from the catalog's durable
// verified cursor, and catches up through the current projection head.
type CatchUpOptions struct {
	Catalog    *historycatalog.Catalog
	Recorder   *ProjectionRecorder
	ComputerID string
	Source     BackfillSource
	Head       func(context.Context) (*computerevent.Head, error)
	Logf       func(format string, args ...any)
}

// CatchUpWorker is the one lifecycle-managed history catch-up worker. Start
// returns immediately without network I/O; Close cancels and joins it.
type CatchUpWorker struct {
	catalog    *historycatalog.Catalog
	recorder   *ProjectionRecorder
	computerID string
	source     BackfillSource
	head       func(context.Context) (*computerevent.Head, error)
	logf       func(format string, args ...any)

	wake chan struct{}
	mu   sync.Mutex

	refusal  error // protected by mu, cleared only by a successful drain
	running  bool
	stopping bool
	cancel   context.CancelFunc
	done     chan struct{}
}

const (
	catchUpInitialBackoff = 100 * time.Millisecond
	catchUpMaxBackoff     = 5 * time.Second
)

// NewCatchUpWorker builds an idle worker. One worker belongs to one runtime
// and one guest catalog.
func NewCatchUpWorker(opts CatchUpOptions) (*CatchUpWorker, error) {
	if opts.Catalog == nil || opts.Recorder == nil || opts.Source == nil || opts.Head == nil || strings.TrimSpace(opts.ComputerID) == "" {
		return nil, errors.New("history read: catch-up worker needs catalog, recorder, source, head and computer id")
	}
	logf := opts.Logf
	if logf == nil {
		logf = log.Printf
	}
	return &CatchUpWorker{
		catalog: opts.Catalog, recorder: opts.Recorder,
		computerID: strings.TrimSpace(opts.ComputerID),
		source:     opts.Source, head: opts.Head, logf: logf,
		wake: make(chan struct{}, 1),
	}, nil
}

// NotifyProjectionHistory implements store.ProjectionHistoryNotifier. It only
// coalesces a wake signal and never blocks the canonical writer; the durable
// cursor and projection head decide what work remains.
func (w *CatchUpWorker) NotifyProjectionHistory(store.ProjectionHistoryRecord) {
	if w == nil {
		return
	}
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Start launches the one worker goroutine and returns immediately. Calling
// Start while already running is idempotent. A worker stopped by Close may be
// started again (a restart resumes from the durable verified cursor); if Close
// is currently draining a prior goroutine, Start waits for it to exit without
// holding mu (respecting ctx.Done) before launching the replacement.
func (w *CatchUpWorker) Start(ctx context.Context) error {
	if w == nil {
		return errors.New("history read: nil catch-up worker")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		w.mu.Lock()
		if w.running {
			if !w.stopping {
				w.mu.Unlock()
				return nil
			}
			done := w.done
			w.mu.Unlock()
			select {
			case <-done:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if err := ctx.Err(); err != nil {
			w.mu.Unlock()
			return err
		}
		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		w.running = true
		w.stopping = false
		w.cancel = cancel
		w.done = done
		w.mu.Unlock()
		go w.run(runCtx, done)
		return nil
	}
}

// Close cancels the worker and joins its goroutine without holding mu across
// the wait. It is safe when never started and idempotent.
func (w *CatchUpWorker) Close() error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	if !w.running || w.done == nil {
		w.mu.Unlock()
		return nil
	}
	w.stopping = true
	cancel, done := w.cancel, w.done
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	<-done
	return nil
}

func (w *CatchUpWorker) run(ctx context.Context, done chan struct{}) {
	defer func() {
		w.mu.Lock()
		if w.done == done {
			w.running = false
			w.stopping = false
			w.cancel = nil
			w.done = nil
		}
		close(done)
		w.mu.Unlock()
	}()
	backoff := catchUpInitialBackoff
	for {
		if ctx.Err() != nil {
			return
		}
		if err := w.drain(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			for _, class := range []error{historycatalog.ErrCorrupt, historycatalog.ErrConflict, historycatalog.ErrForbidden} {
				if errors.Is(err, class) {
					w.mu.Lock()
					w.refusal = class
					w.mu.Unlock()
					break
				}
			}
			w.logf("history catch-up worker: %v", err)
			if catchUpPermanent(err) {
				// Corruption, conflict or authorization refusal must not spin
				// or rewrite the catalog; wait for a new wake or shutdown.
				select {
				case <-ctx.Done():
					return
				case <-w.wake:
				}
				backoff = catchUpInitialBackoff
				continue
			}
			// Leave wakes coalesced. New writes cannot repair an outage,
			// and the next drain reads the latest head anyway.
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				backoff *= 2
				if backoff > catchUpMaxBackoff {
					backoff = catchUpMaxBackoff
				}
			}
			continue
		}
		w.mu.Lock()
		w.refusal = nil
		w.mu.Unlock()
		backoff = catchUpInitialBackoff
		// A notification that arrived while draining left a token here, so a
		// commit during a paused fetch is never lost; the initial drain at
		// Start also recovers any wake missed before the worker ran.
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		}
	}
}

// drain catches up from the durable verified cursor through the current
// projection head, repeating if the head advanced while a page or opaque
// lookup was in flight. It returns nil only when the catalog reaches the
// exact current head sequence and digest.
func (w *CatchUpWorker) drain(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		head, err := w.head(ctx)
		if err != nil {
			return fmt.Errorf("read projection head: %w", err)
		}
		if head == nil || head.Sequence == 0 {
			return nil
		}
		if !computerevent.IsSHA256(head.CanonicalEventHead) {
			return fmt.Errorf("%w: projection head digest is invalid at sequence %d", historycatalog.ErrConflict, head.Sequence)
		}
		last, found, err := w.catalog.LastTapeStep(ctx, w.computerID)
		if err != nil {
			return err
		}
		if found {
			if last.Sequence > head.Sequence {
				return fmt.Errorf("%w: catalog head %d is beyond projection head %d", historycatalog.ErrConflict, last.Sequence, head.Sequence)
			}
			if last.Sequence == head.Sequence {
				if last.EventDigest != head.CanonicalEventHead {
					return fmt.Errorf("%w: catalog head digest differs from projection head at %d", historycatalog.ErrConflict, head.Sequence)
				}
				return nil
			}
		}
		if err := BackfillProjectionHistory(ctx, w.catalog, w.recorder, w.computerID, w.source, head.Sequence, head.CanonicalEventHead); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
}

func catchUpPermanent(err error) bool {
	return errors.Is(err, historycatalog.ErrCorrupt) ||
		errors.Is(err, historycatalog.ErrConflict) ||
		errors.Is(err, historycatalog.ErrForbidden)
}
