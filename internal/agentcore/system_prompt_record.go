package agentcore

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/runtimeprompts"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The system prompt's text is kept once per distinct hash (store.
// RecordSystemPrompt), and a loop start never waits for it. The recorder
// asks an in-memory set of hashes this process has seen kept; a miss starts
// one write in the background, bounded by promptRecordTimeout, and returns at
// once. A hash whose write failed is not tried again before a backoff that
// doubles from promptRetryBase to promptRetryMax, so a store that keeps
// refusing sees one attempt per hash per ten minutes at most, however many
// loops start. That is backing off after a real refusal, not a limit on
// model calls: no model call is gated, delayed or counted by it.
const (
	promptRecordTimeout = 20 * time.Second
	promptRetryBase     = 30 * time.Second
	promptRetryMax      = 10 * time.Minute
)

// maxAbandonedPromptWrites bounds the goroutines OUTSTANDING per hash: store
// calls that ignored their deadline and have not returned. While that many are
// outstanding no new attempt starts for the hash; one returning (it decrements
// the count and does nothing else, it never marks the hash recorded) lets
// attempts resume under the backoff. A transient overload therefore never
// leaves a permanent gap.
const maxAbandonedPromptWrites = 3

type promptTry struct {
	failures  int
	next      time.Time
	inflight  bool
	abandoned int
}

// systemPromptState is the process's memory of which prompts it has seen kept.
// Its zero value works (store-backed writes, real clock, goroutines). mu is
// held only across map reads and writes, never across a store call.
type systemPromptState struct {
	mu       sync.Mutex
	recorded map[string]bool
	refused  map[string]bool
	tries    map[string]*promptTry
	// write, now, spawn and timeout are test seams; nil or zero means the
	// store, the clock, a goroutine and promptRecordTimeout.
	write   func(ctx context.Context, ownerID, computerID, sha256, text string) (bool, error)
	now     func() time.Time
	spawn   func(func())
	timeout time.Duration
	// Seams for the race between a write's return and the deadline: the
	// goroutine's publication point, the end of its publication, the wait, and
	// the deadline timer.
	beforePublish func()
	afterPublish  func()
	beforeSelect  func()
	newTimer      func(d time.Duration) (<-chan time.Time, func())
}

func (st *systemPromptState) clock() time.Time {
	if st.now != nil {
		return st.now()
	}
	return time.Now()
}

// callWrite runs the store write with a panic turned into a logged error, and
// gives up waiting for it after the deadline: a call that ignores its context
// is abandoned (it keeps its goroutine until it returns, and its return
// releases its slot in try.abandoned) and reported as an error. With an inline
// spawn (tests) the write runs on the caller's goroutine.
//
// Invariant, at every instant under st.mu: try.abandoned is the number of
// goroutines given up on that have not yet returned. The goroutine's
// publication and the waiter's decision to give up are each one critical
// section on st.mu, so a result is either seen by the waiter or finds gaveUp
// set by the goroutine: there is no third state.
func (st *systemPromptState) callWrite(ctx context.Context, try *promptTry, ownerID, computerID, sha256, text string) error {
	timeout := st.timeout
	if timeout <= 0 {
		timeout = promptRecordTimeout
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	run := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("the store panicked: %v", r)
				log.Printf("system prompt record: %.8s: the store write panicked: %v", sha256, r)
			}
		}()
		_, err = st.write(wctx, ownerID, computerID, sha256, text)
		return err
	}
	if st.spawn != nil {
		return run()
	}
	var gaveUp bool // guarded by st.mu
	done := make(chan error, 1)
	go func() {
		err := run()
		if st.beforePublish != nil {
			st.beforePublish()
		}
		st.mu.Lock()
		if gaveUp {
			try.abandoned--
			if try.abandoned == maxAbandonedPromptWrites-1 {
				log.Printf("system prompt record: %.8s: a hung write returned (%d outstanding); attempts resume under the backoff", sha256, try.abandoned)
			}
		} else {
			done <- err // buffered and empty: cannot block
		}
		st.mu.Unlock()
		if st.afterPublish != nil {
			st.afterPublish()
		}
	}()
	var expired <-chan time.Time
	if st.newTimer != nil {
		var stop func()
		expired, stop = st.newTimer(timeout + timeout/4)
		defer stop()
	} else {
		timer := time.NewTimer(timeout + timeout/4)
		defer timer.Stop()
		expired = timer.C
	}
	if st.beforeSelect != nil {
		st.beforeSelect()
	}
	select {
	case err := <-done:
		return err
	case <-expired:
		st.mu.Lock()
		defer st.mu.Unlock()
		select {
		case err := <-done: // it returned as the timer fired: a normal completion
			return err
		default:
		}
		gaveUp = true
		try.abandoned++
		if try.abandoned == maxAbandonedPromptWrites {
			log.Printf("system prompt record: %.8s: %d writes outstanding past their deadline; no new attempt until one returns", sha256, try.abandoned)
		}
		return fmt.Errorf("the write ignored its %s deadline", timeout)
	}
}

// recorder returns the loop's SystemPromptRecorder for one owner and computer.
func (st *systemPromptState) recorder(ownerID, computerID, runID string) toolregistry.SystemPromptRecorder {
	return func(ctx context.Context, sha256, text string) {
		key := ownerID + "\x00" + computerID + "\x00" + sha256
		st.mu.Lock()
		if st.recorded[key] || st.refused[key] {
			st.mu.Unlock()
			return
		}
		try := st.tries[key]
		if try == nil {
			if st.tries == nil {
				st.tries = map[string]*promptTry{}
			}
			try = &promptTry{}
			st.tries[key] = try
		}
		if try.inflight || try.abandoned >= maxAbandonedPromptWrites || st.clock().Before(try.next) {
			st.mu.Unlock()
			return
		}
		try.inflight = true
		st.mu.Unlock()

		attempt := func() {
			err := st.callWrite(ctx, try, ownerID, computerID, sha256, text)
			st.mu.Lock()
			defer st.mu.Unlock()
			try.inflight = false
			if err == nil {
				if st.recorded == nil {
					st.recorded = map[string]bool{}
				}
				st.recorded[key] = true
				delete(st.tries, key)
				return
			}
			if errors.Is(err, store.ErrSystemPromptPermanent) {
				if st.refused == nil {
					st.refused = map[string]bool{}
				}
				st.refused[key] = true
				delete(st.tries, key)
				log.Printf("system prompt record: run %s: %v (refused for good; not retried)", runID, err)
				return
			}
			try.failures++
			delay := promptRetryBase << min(try.failures-1, 10)
			if delay > promptRetryMax {
				delay = promptRetryMax
			}
			try.next = st.clock().Add(delay)
			log.Printf("system prompt record: run %s: %v (next attempt for this prompt after %s)", runID, err, delay)
		}
		if st.spawn != nil {
			st.spawn(attempt)
		} else {
			go attempt()
		}
	}
}

// systemPromptRecorder keeps the text of the system prompt a run's tool loop
// sends, under the system_sha256 every loop.progress line of the run carries.
// The loop calls it once per loop; it returns at once (see systemPromptState).
// A failure is logged and never fails the run: the record is evidence of the
// call, not a condition of making it.
func (rt *Runtime) systemPromptRecorder(rec *types.RunRecord) toolregistry.SystemPromptRecorder {
	if rt == nil || rt.store == nil || rec == nil {
		return nil
	}
	computerID := strings.TrimSpace(rec.ComputerID)
	if computerID == "" {
		computerID = rt.cfg.ComputerID
	}
	st := &rt.systemPrompts
	st.mu.Lock()
	if st.write == nil {
		st.write = rt.store.RecordSystemPrompt
	}
	st.mu.Unlock()
	return st.recorder(rec.OwnerID, computerID, rec.RunID)
}

// deskPromptVersion is the edition of the desk's prompt overlays in force,
// the version the commitment records already stamp (inertPromptVersion). It is
// not the text: the stored role prompt an owner may edit is not part of it,
// which is why the text itself is recorded under system_sha256.
func deskPromptVersion(rec *types.RunRecord) string {
	return runtimeprompts.Version(agentProfileForRun(rec))
}
