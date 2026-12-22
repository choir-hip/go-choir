package agentcore

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/selfdev"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/te1"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// te1ReadBudget is how long a read may take while the writer is held. A read
// that queues on the write connection never returns, so the budget is only the
// failure's patience; a healthy read takes microseconds.
const te1ReadBudget = time.Second

// Invariant 2: while a write transaction holds the single write connection,
// /health and the critical reads answer from the read pool.
//
// Failure list: /health or a poll read queues on the writer (the December 2026
// store_stalled loop); a Texture list or read does; the pending count or the
// self-development list does; the check is vacuous because the writer was not
// really held.
func TestTE1_HealthAndCriticalReadsIgnoreAHeldWriter(t *testing.T) {
	handler, store := newBoundedHealthFixture(t)
	ctx := context.Background()
	const owner, computer = "owner-health", "computer-health"
	now := time.Now().UTC()
	// A real story: a lifecycle document with its opening revision, the shape
	// the Texture list and read routes serve.
	docID := openTestStory(t, store, owner, computer, "Harbor reopens")
	if err := store.CreateAgentMutation(ctx, choirstore.AgentMutation{DocID: docID, RunID: "run-te1", OwnerID: owner, ComputerID: computer, State: "pending", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	operations, err := selfdev.NewStore(store, store)
	if err != nil {
		t.Fatal(err)
	}

	release := te1.HoldWriter(t, store.DB())

	// The holder is effective: a write-handle read cannot get the connection.
	blocked, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	var one int
	if err := store.DB().QueryRowContext(blocked, "SELECT 1").Scan(&one); err == nil {
		t.Fatal("the write connection was not held: the invariant would be vacuous")
	}
	waits := store.DB().Stats().WaitCount

	var violations []string
	read := func(name string, fn func(context.Context) error) {
		bounded, cancel := context.WithTimeout(ctx, te1ReadBudget)
		defer cancel()
		if err := fn(bounded); err != nil {
			violations = append(violations, name+" behind a held writer: "+err.Error())
		}
	}
	read("Head", func(c context.Context) error { _, err := store.Head(c, computer); return err })
	read("CountPendingAgentMutations", func(c context.Context) error {
		n, err := store.CountPendingAgentMutations(c, owner, computer)
		if err == nil && n != 1 {
			t.Errorf("pending = %d, want 1", n)
		}
		return err
	})
	read("selfdev ListByStates", func(c context.Context) error {
		_, err := operations.ListByStates(c, computer, selfdev.StateExecuting, selfdev.StateAccepted)
		return err
	})
	var head string
	read("GetLifecycleDocument", func(c context.Context) error {
		doc, err := store.GetLifecycleDocument(c, owner, computer, docID)
		head = doc.CurrentRevisionID
		return err
	})
	read("ListDocumentsByScope", func(c context.Context) error {
		docs, err := store.ListDocumentsByScope(c, owner, computer, 10)
		if err == nil && len(docs) != 1 {
			t.Errorf("documents = %d, want 1", len(docs))
		}
		return err
	})
	read("GetLifecycleRevision", func(c context.Context) error {
		if head == "" {
			return nil
		}
		_, err := store.GetLifecycleRevision(c, owner, computer, head)
		return err
	})
	read("ListRevisionsByScope", func(c context.Context) error {
		revs, err := store.ListRevisionsByScope(c, docID, owner, computer, 10)
		if err == nil && len(revs) == 0 {
			t.Error("no revision listed for a story with an opening revision")
		}
		return err
	})

	rec, took := serveHealth(t, handler)
	if rec.Code != http.StatusOK {
		violations = append(violations, "/health answered "+rec.Body.String())
	}
	if took > te1ReadBudget {
		violations = append(violations, "/health took "+took.String())
	}
	if now := store.DB().Stats().WaitCount; now != waits {
		violations = append(violations, "a read queued on the write connection")
	}
	release()
	te1.Verdict(t, "held-writer-read-pool", violations)
}

// A lifecycle transition (CancelRun) that is stuck behind a slow write must not
// hang /health: the health probe may not wait on a lock that is held across a
// SQLite commit (the December 2026 runningMu rollback).
func TestTE1_HealthAnswersWhileALifecycleTransitionIsStuckOnTheWriter(t *testing.T) {
	handler, store := newBoundedHealthFixture(t)
	ctx := context.Background()
	const owner = "owner-health"
	now := time.Now().UTC()
	if err := store.CreateRun(ctx, types.RunRecord{RunID: "run-stuck", AgentID: "research:te1", AgentProfile: "research", AgentRole: "research",
		OwnerID: owner, ComputerID: "computer-health", State: types.RunRunning, Prompt: "p", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	release := te1.HoldWriter(t, store.DB())
	before := store.DB().Stats().WaitCount

	cancelled := make(chan struct{})
	cancelCtx, cancelTransition := context.WithCancel(ctx)
	go func() {
		defer close(cancelled)
		_ = handler.rt.CancelRun(cancelCtx, "run-stuck", owner)
	}()
	// Wait until the transition is blocked on the write connection.
	deadline := time.Now().Add(te1ReadBudget)
	for store.DB().Stats().WaitCount == before {
		select {
		case <-cancelled:
			t.Fatal("CancelRun finished while the writer was held")
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("CancelRun never waited on the write connection")
		}
		runtime.Gosched()
	}

	recorder := httptest.NewRecorder()
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		handler.HandleHealth(recorder, httptest.NewRequest(http.MethodGet, "/health", nil))
	}()
	var violations []string
	select {
	case <-answered:
		if recorder.Code != http.StatusOK {
			violations = append(violations, "/health answered "+recorder.Body.String())
		}
	case <-time.After(te1ReadBudget):
		violations = append(violations, "/health hung behind a lifecycle transition that waits on the writer")
	}
	cancelTransition()
	release()
	<-cancelled
	<-answered
	te1.Verdict(t, "running-mu-lifecycle-lock", violations)
}
