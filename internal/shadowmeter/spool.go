package shadowmeter

import (
	"context"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"
)

// Store persists a batch of events. WriteBatch is idempotent on EventID.
type Store interface {
	WriteBatch(ctx context.Context, events []Event) error
}

// SpoolOptions tunes a Spool. Zero values take the defaults.
type SpoolOptions struct {
	// Buffer is the channel Emit pushes into (default 4096).
	Buffer int
	// MaxPending bounds the events held while the store is absent or failing
	// (default 16384); beyond it the oldest are dropped and counted.
	MaxPending int
	// FlushInterval is how often held events are written (default 2s).
	FlushInterval time.Duration
	// WriteTimeout bounds one WriteBatch (default 10s).
	WriteTimeout time.Duration
	// BatchSize is the most events in one WriteBatch (default 256).
	BatchSize int
	// Logf is where the spool reports trouble (default log.Printf). Reports
	// are rate limited to one a minute.
	Logf func(string, ...any)
}

func (o SpoolOptions) withDefaults() SpoolOptions {
	if o.Buffer <= 0 {
		o.Buffer = 4096
	}
	if o.MaxPending <= 0 {
		o.MaxPending = 16384
	}
	if o.FlushInterval <= 0 {
		o.FlushInterval = 2 * time.Second
	}
	if o.WriteTimeout <= 0 {
		o.WriteTimeout = 10 * time.Second
	}
	if o.BatchSize <= 0 {
		o.BatchSize = 256
	}
	if o.Logf == nil {
		o.Logf = log.Printf
	}
	return o
}

// Stats are a spool's counters since it started.
type Stats struct {
	Emitted int64 // events accepted into the buffer
	Written int64 // events the store accepted
	Dropped int64 // events lost: buffer full, or pending overflow
	Failed  int64 // WriteBatch calls that failed (their events are retried)
}

// Spool is the non-blocking buffer between a hook and its store. A hook calls
// Emit; one goroutine moves events to the store. Emit never blocks: when the
// buffer is full the event is dropped and counted.
type Spool struct {
	opts SpoolOptions
	ch   chan Event

	storeMu sync.RWMutex
	store   Store

	emitted, written, dropped, failed atomic.Int64

	lastLog atomic.Int64 // unix nanos of the last trouble report

	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
}

// NewSpool starts a spool. It holds events until SetStore gives it a store.
func NewSpool(opts SpoolOptions) *Spool {
	opts = opts.withDefaults()
	s := &Spool{opts: opts, ch: make(chan Event, opts.Buffer), stop: make(chan struct{}), done: make(chan struct{})}
	go s.run()
	return s
}

// SetStore gives the spool its store (it may be called once the database is
// open; events emitted before are held, to MaxPending).
func (s *Spool) SetStore(st Store) {
	if s == nil {
		return
	}
	s.storeMu.Lock()
	s.store = st
	s.storeMu.Unlock()
}

func (s *Spool) getStore() Store {
	s.storeMu.RLock()
	defer s.storeMu.RUnlock()
	return s.store
}

// Emit records one event. It never blocks, returns nothing and cannot panic
// its caller.
func (s *Spool) Emit(e Event) {
	if s == nil {
		return
	}
	defer func() { _ = recover() }()
	e = e.Sanitized()
	if !ValidKind(e.Kind) {
		return
	}
	select {
	case s.ch <- e:
		s.emitted.Add(1)
	default:
		s.dropped.Add(1)
		s.trouble("shadow meter: buffer full, dropping events (dropped so far %d)", s.dropped.Load())
	}
}

// Stats returns the counters.
func (s *Spool) Stats() Stats {
	if s == nil {
		return Stats{}
	}
	return Stats{Emitted: s.emitted.Load(), Written: s.written.Load(), Dropped: s.dropped.Load(), Failed: s.failed.Load()}
}

// Close stops the spool after a last best-effort flush, waiting no longer than
// ctx allows. It never blocks past ctx and drops what cannot be written.
func (s *Spool) Close(ctx context.Context) {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() { close(s.stop) })
	select {
	case <-s.done:
	case <-ctx.Done():
	}
}

func (s *Spool) trouble(format string, args ...any) {
	now := time.Now().UnixNano()
	last := s.lastLog.Load()
	if now-last < int64(time.Minute) || !s.lastLog.CompareAndSwap(last, now) {
		return
	}
	s.opts.Logf(format, args...)
}

func (s *Spool) run() {
	defer close(s.done)
	var pending []Event
	tick := time.NewTicker(s.opts.FlushInterval)
	defer tick.Stop()
	drain := func() {
		for {
			select {
			case e := <-s.ch:
				pending = append(pending, e)
			default:
				if over := len(pending) - s.opts.MaxPending; over > 0 {
					pending = append(pending[:0], pending[over:]...)
					s.dropped.Add(int64(over))
					s.trouble("shadow meter: %d pending events dropped (store absent or failing)", over)
				}
				return
			}
		}
	}
	flush := func(final bool) {
		drain()
		for len(pending) > 0 {
			st := s.getStore()
			if st == nil {
				return
			}
			n := min(len(pending), s.opts.BatchSize)
			if err := s.write(st, pending[:n], final); err != nil {
				s.failed.Add(1)
				s.trouble("shadow meter: write failed, will retry (%d held): %v", len(pending), err)
				return
			}
			s.written.Add(int64(n))
			pending = append(pending[:0], pending[n:]...)
		}
	}
	for {
		select {
		case <-tick.C:
			flush(false)
		case <-s.stop:
			flush(true)
			if n := len(pending); n > 0 {
				s.dropped.Add(int64(n))
			}
			return
		}
	}
}

// write calls the store under a timeout and turns a panic into an error.
func (s *Spool) write(st Store, batch []Event, final bool) (err error) {
	timeout := s.opts.WriteTimeout
	if final && timeout > 3*time.Second {
		timeout = 3 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("store panicked: %v", r)
		}
	}()
	return st.WriteBatch(ctx, batch)
}

// RunSummary logs the spool's counters every interval while they change, until
// ctx ends: visibility for a spike or a drop, like the gateway's call tally. It
// logs nothing when nothing moved.
func (s *Spool) RunSummary(ctx context.Context, every time.Duration) {
	if s == nil || every <= 0 {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	var last Stats
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			now := s.Stats()
			if now != last {
				s.opts.Logf("shadow meter: emitted=%d written=%d dropped=%d failed_writes=%d", now.Emitted, now.Written, now.Dropped, now.Failed)
				last = now
			}
		}
	}
}
