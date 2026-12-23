package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/gatewayruntime"
	"github.com/yusefmosiah/go-choir/internal/jevrecord"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
)

// The runtime's direct Jev call path: the gateway scopes, the recorded call
// and its deadline. New jobs go through jevJob (jev_job.go).

// judgmentScopeIntakeLabels is the gateway rate scope of the capture-side
// bulk judgments (the event layer): its own bucket, so a busy poll never
// starves the support judge. The name is the gateway's and predates the
// retirement of intake labels.
const judgmentScopeIntakeLabels = "intake_labels"

// judgmentScopeOpedGate is the gateway scope of the paper's op-ed gate.
const judgmentScopeOpedGate = "oped_gate"

// judgmentScopeInteractive is the gateway scope of the latency-critical
// judgments (a desk's question, the prompt router, the disclosure gate): the
// share a bulk burst cannot take.
const judgmentScopeInteractive = "interactive"

// ScopedCandidateJudge is a CandidateJudge that can draw on a named gateway
// rate bucket. A judge without it is called through Judge.
type ScopedCandidateJudge interface {
	JudgeScoped(ctx context.Context, scope string, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error)
}

// intakeRetryBackoff is the wait before a call that timed out or met a 429 or
// a 5xx is asked once more (the event layer's flush). A var so a test can
// shorten it.
var intakeRetryBackoff = 2 * time.Second

// judgeCall is the one way a call site asks Jev: the call, timed and bounded
// by callJudgeWithin, and its record, success or failure, through
// jevrecord.Observe. meta names the site and the decision the answer feeds;
// meta.Scope is the gateway scope.
// It is used by the older listed entry points; new jobs go through
// judgeJevJob/callJevRecorded.
func (rt *Runtime) judgeCall(ctx context.Context, meta jevrecord.Meta, timeout time.Duration, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	return rt.callJevRecorded(ctx, meta, timeout, state, questions)
}

func (rt *Runtime) callJevRecorded(ctx context.Context, meta jevrecord.Meta, timeout time.Duration, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	switch meta.Site {
	case "system1_verb", "subcall_judge", "desk_cast_judge", "inert_judge", "desk_mcp":
		// Their question text is an agent's, so the record keeps its digest
		// only.
		meta.NoText = true
	}
	// The site rides the request as X-Choir-Jev-Site, so the gateway's log
	// line names it (it said site=unknown for every guest call).
	ctx = gatewayruntime.WithJevSite(ctx, meta.Site)
	// The desk rides the request as X-Choir-Desk (first design, F0). A call
	// outside any desk's run is host code's and says host, with the record's
	// run id when it has one; so is every site that is a host pipeline, even
	// when a stray execution context is in ctx. A call in a desk's run takes
	// that run's own desk and run id.
	exec := toolregistry.ExecutionContextFrom(ctx)
	switch {
	case meta.Site == "event_layer" || meta.Site == "front_importance" || meta.Site == "oped_gate",
		exec.Role == "" && exec.Profile == "":
		ctx = provideriface.WithCaller(ctx, provideriface.Caller{Desk: provideriface.DeskHost, RunID: meta.RunID})
	}
	return jevrecord.Observe(rt.jevRecorder(), meta, state, questions, func() (json.RawMessage, error) {
		return callJudgeWithin(ctx, rt.candidateJudge, meta.Scope, timeout, state, questions)
	})
}

// jevRecorder is the runtime's record of Jev calls: a rotated log beside the
// store, not the tape (a judgment is observation, and at thousands an hour
// it would outweigh the tape). Nil, and a no-op, when the store has no path.
func (rt *Runtime) jevRecorder() *jevrecord.Recorder {
	rt.jevRecOnce.Do(func() {
		if rt.store == nil || strings.TrimSpace(rt.store.StatePath()) == "" {
			return
		}
		rt.jevRec = jevrecord.NewRecorder(filepath.Join(filepath.Dir(rt.store.StatePath()), "jev-calls", "calls.jsonl"))
	})
	return rt.jevRec
}

// callJudgeWithin calls Jev on a rate scope ("" for the judge's default
// bucket) within timeout. It returns at the deadline even when the judge
// ignores it.
func callJudgeWithin(ctx context.Context, judge CandidateJudge, scope string, timeout time.Duration, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	type result struct {
		raw json.RawMessage
		err error
	}
	done := make(chan result, 1)
	go func() {
		var r result
		defer func() {
			// A judge that panics fails its call, never the process.
			if p := recover(); p != nil {
				r = result{err: fmt.Errorf("judge panicked: %v", p)}
				done <- r
			}
		}()
		if scoped, ok := judge.(ScopedCandidateJudge); ok && scope != "" {
			r.raw, r.err = scoped.JudgeScoped(callCtx, scope, state, questions)
		} else {
			r.raw, r.err = judge.Judge(callCtx, state, questions)
		}
		done <- r
	}()
	select {
	case r := <-done:
		return r.raw, r.err
	case <-callCtx.Done():
		return nil, fmt.Errorf("Jev: %w", callCtx.Err())
	}
}
