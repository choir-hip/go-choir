package agentcore

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/runtimeprompts"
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

type promptTry struct {
	failures int
	next     time.Time
	inflight bool
}

// systemPromptState is the process's memory of which prompts it has seen kept.
// Its zero value works (store-backed writes, real clock, goroutines). mu is
// held only across map reads and writes, never across a store call.
type systemPromptState struct {
	mu       sync.Mutex
	recorded map[string]bool
	tries    map[string]*promptTry
	// write, now and spawn are test seams; nil means the store, the clock and
	// a goroutine.
	write func(ctx context.Context, ownerID, computerID, sha256, text string) (bool, error)
	now   func() time.Time
	spawn func(func())
}

func (st *systemPromptState) clock() time.Time {
	if st.now != nil {
		return st.now()
	}
	return time.Now()
}

// recorder returns the loop's SystemPromptRecorder for one owner and computer.
func (st *systemPromptState) recorder(ownerID, computerID, runID string) toolregistry.SystemPromptRecorder {
	return func(ctx context.Context, sha256, text string) {
		key := ownerID + "\x00" + computerID + "\x00" + sha256
		st.mu.Lock()
		if st.recorded[key] {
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
		if try.inflight || st.clock().Before(try.next) {
			st.mu.Unlock()
			return
		}
		try.inflight = true
		st.mu.Unlock()

		attempt := func() {
			wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), promptRecordTimeout)
			defer cancel()
			_, err := st.write(wctx, ownerID, computerID, sha256, text)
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
