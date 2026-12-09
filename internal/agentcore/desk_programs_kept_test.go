package agentcore

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Desk programs kept (K7 lane k7-desk-programs): a desk's program (the cell
// the model wrote), its result, its verdict, the call that issued it and the
// words the model was given must be recoverable from the tape by id, at no
// new tape op per turn. Ways this could fail, written first:
//
//	P1  the system prompt differs between runs of one desk (a run id, a
//	    time, a document title in it): a content-addressed copy would then
//	    be written every call;                       TestSystemPromptIsByteStablePerDesk
//	P2  desk.cell has no call_id, so a cell joins its tool.result and its
//	    cell_fate only by time;                       TestDeskTurnJoinsByIdFromTheTape
//	P3  loop.progress names no ids, so the call that issued a cell is found
//	    only by time;                                  (same)
//	P4  the prompt text is not on the tape, or not under system_sha256;  (same)
//	P5  the serving provider and model of the call are not on its line;  (same)
//	P6  a second turn with the same prompt writes the prompt again, or a
//	    turn writes anything per call for this;       TestDeskTurnWritesThePromptOnce
//	P7  a prompt record that fails to write fails the run;  TestAFailedPromptRecordNeverFailsTheRun
func deskProgramsTapeRuntime(t *testing.T) (*Runtime, *store.Store, *derivableChainCAS) {
	t.Helper()
	deskTestWorkerBin(t)
	rt, s := testRuntime(t)
	computerID := rt.cfg.ComputerID
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key := computerevent.SigningKey{SignerRef: computerevent.SignerRef{SignerDomain: "platform-control", KeyID: "desk-programs"}, PrivateKey: privateKey}
	pinner := &derivableTestPinner{key: key}
	cas := &derivableChainCAS{key: key, projection: s}
	appender, err := computerevent.NewComputerEventAppender(computerID, pinner, s, cas, rollbackTestReceiptVerifier{})
	if err != nil {
		t.Fatal(err)
	}
	appender.SetPayloadResolver(pinnedPayloadReader{pinner: pinner}, nil)
	if err := s.BindProjectionTape(computerID, appender); err != nil {
		t.Fatal(err)
	}
	rt.eventAppender = appender
	rt.restoreTape = newRestoreTapeFake(cas.snapshot)
	eventID, _ := computerevent.NewEventID()
	commitment := strings.Repeat("a", 64)
	genesis := computerevent.Event{
		SchemaVersion: computerevent.SchemaVersionV1, EventID: eventID, ComputerID: computerID,
		EventKind: computerevent.EventGenesisImported, OccurredAt: time.Now().UTC().Format(time.RFC3339Nano),
		IdempotencyKey: "genesis", ActorProfile: "management", AuthorityRef: "owner", PrivacyClass: "owner",
		PayloadCommitment: commitment, ProposedEffectRef: strings.Repeat("b", 64),
		ResultingEffectiveCommitment: commitment, ReducerVersion: computerevent.ReducerVersionV1,
	}
	if _, err := appender.AppendNew(context.Background(), genesis, computerevent.TransitionInput{TargetStateCommitment: commitment}, nil); err != nil {
		t.Fatal(err)
	}
	return rt, s, cas
}

// programModel scripts management's model: the first call of a turn runs one
// cell, the call after its result ends the turn. It records what the provider
// was asked (provider, model, system prompt) so the join can be checked
// against what the provider saw and not against what the code believes.
type programModel struct {
	*provider.StubProvider
	mu      sync.Mutex
	system  []string
	seen    []string // provider/model of each call
	callIDs []string
	calls   int
}

func (m *programModel) CallWithTools(_ context.Context, req provideriface.ToolLoopRequest) (*provideriface.ToolLoopResponse, error) {
	m.mu.Lock()
	m.system = append(m.system, req.System)
	m.seen = append(m.seen, req.Provider+"/"+req.Model)
	m.calls++
	callID := fmt.Sprintf("call-program-%d", m.calls)
	m.mu.Unlock()
	last := ""
	if n := len(req.Messages); n > 0 {
		last = string(req.Messages[n-1])
	}
	if !strings.Contains(last, "tool_result") {
		m.mu.Lock()
		m.callIDs = append(m.callIDs, callID)
		m.mu.Unlock()
		args, _ := json.Marshal(map[string]any{"source": `rs := choir.Records()
fmt.Println("records", len(rs))`, "timeout_ms": 15000})
		return &provideriface.ToolLoopResponse{StopReason: "tool_use", Model: "served-test-model",
			ToolCalls: []types.ToolCall{{ID: callID, Name: "desk_go_eval", Arguments: args}}}, nil
	}
	return &provideriface.ToolLoopResponse{StopReason: "end_turn", Text: "done", Model: "served-test-model"}, nil
}

// managementTurn runs one management turn that reads records and ends, and
// returns its run id.
func managementTurn(t *testing.T, rt *Runtime, s *store.Store, owner string, arrival int) string {
	t.Helper()
	ctx := context.Background()
	if err := rt.appendCaptureArrival(ctx, owner, rt.cfg.ComputerID, "rss:test", []types.CaptureArrival{
		{CaptureID: fmt.Sprintf("obj:choir.web_capture:test:key-%d", arrival), Title: "a"},
	}); err != nil {
		t.Fatalf("arrival: %v", err)
	}
	rec, err := rt.WakeRecordsInbox(ctx, owner, rt.cfg.ComputerID, persistentManagementAgentID(owner))
	if err != nil || rec == nil {
		t.Fatalf("wake management: %v, %v", rec, err)
	}
	done := waitForStoredRunTerminalState(t, s, rec.RunID, 60*time.Second)
	if done.State != types.RunCompleted {
		t.Fatalf("turn %d ended %s (%s)", arrival, done.State, done.Error)
	}
	return rec.RunID
}

func newProgramRuntime(t *testing.T) (*Runtime, *store.Store, *programModel, *derivableChainCAS) {
	t.Helper()
	rt, s, cas := deskProgramsTapeRuntime(t)
	model := &programModel{StubProvider: provider.NewStubProvider(0)}
	rt.provider = model
	if err := rt.InstallDefaultAgentTools(); err != nil {
		t.Fatal(err)
	}
	rt.SetDispatchActor(func(dctx context.Context, ownerID, _, _, kind, content, _, _ string) error {
		if kind == "initial_dispatch" {
			go func() {
				if rec, err := s.GetRunByOwner(dctx, ownerID, strings.TrimSpace(content)); err == nil {
					rt.ExecuteActivationSync(dctx, &rec)
				}
			}()
		}
		return nil
	})
	rt.SetScheduleActor(func(context.Context, string, string, string, string, string, string, string, time.Time) error {
		return nil
	})
	return rt, s, model, cas
}

func eventPayloads(t *testing.T, s *store.Store, runID string, kind types.EventKind) []map[string]any {
	t.Helper()
	evs, err := s.ListEvents(context.Background(), runID, 1000)
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	var out []map[string]any
	for _, ev := range evs {
		if ev.Kind != kind {
			continue
		}
		var p map[string]any
		if err := json.Unmarshal(ev.Payload, &p); err != nil {
			t.Fatalf("%s payload: %v", kind, err)
		}
		out = append(out, p)
	}
	return out
}

// joined is what one cell's id reaches on a store.
func assertCellJoins(t *testing.T, where string, s *store.Store, owner, computer, runID, callID string, model *programModel) {
	t.Helper()
	ctx := context.Background()
	// The cell's program and result: tool.result by call_id.
	var result map[string]any
	for _, p := range eventPayloads(t, s, runID, types.EventToolResult) {
		if p["call_id"] == callID {
			result = p
		}
	}
	if result == nil {
		t.Fatalf("%s: no tool.result with call_id %s", where, callID)
	}
	if args := fmt.Sprint(result["arguments"]); !strings.Contains(args, "choir.Records()") {
		t.Fatalf("%s: tool.result of %s lost the program text: %v", where, callID, result["arguments"])
	}
	if !strings.Contains(fmt.Sprint(result["output"]), "records") {
		t.Fatalf("%s: tool.result of %s lost the output: %v", where, callID, result["output"])
	}
	// The desk.cell line, by call_id.
	var cell map[string]any
	for _, p := range eventPayloads(t, s, runID, types.EventDeskCell) {
		if p["call_id"] == callID {
			cell = p
		}
	}
	if cell == nil {
		t.Fatalf("%s: no desk.cell line with call_id %s (they join by time only)", where, callID)
	}
	// The verdict: the cell_fate entry named "cell:<run>:<call>".
	entries, err := s.ListRunMemoryEntries(ctx, owner, runID)
	if err != nil {
		t.Fatalf("%s: run memory: %v", where, err)
	}
	fate := ""
	for _, e := range entries {
		if e.Kind == types.RunMemoryEntryCellFate && e.Details["cell_id"] == "cell:"+runID+":"+callID {
			fate, _ = e.Details["fate"].(string)
		}
	}
	if fate == "" {
		t.Fatalf("%s: no cell_fate for cell:%s:%s", where, runID, callID)
	}
	// The call that issued the cell: the loop.progress naming the id.
	var issuing map[string]any
	for _, p := range eventPayloads(t, s, runID, types.EventRunProgress) {
		if p["phase"] != "tool_loop" {
			continue
		}
		if ids, _ := p["tool_call_ids"].([]any); len(ids) > 0 && fmt.Sprint(ids[0]) == callID {
			issuing = p
		}
	}
	if issuing == nil {
		t.Fatalf("%s: no loop.progress names %s in tool_call_ids", where, callID)
	}
	// The serving model: on the same line, and the one the provider was asked for.
	model.mu.Lock()
	asked := model.seen[0]
	model.mu.Unlock()
	if got := fmt.Sprint(issuing["llm_provider"]) + "/" + fmt.Sprint(issuing["llm_model"]); got != asked {
		t.Fatalf("%s: the call's line says %s, the provider was asked for %s", where, got, asked)
	}
	if issuing["model"] != "served-test-model" {
		t.Fatalf("%s: the serving model on the line is %v", where, issuing["model"])
	}
	// The words: by system_sha256, to the text the provider was sent.
	sha, _ := issuing["system_sha256"].(string)
	prompt, err := s.GetSystemPrompt(ctx, owner, computer, sha)
	if err != nil {
		t.Fatalf("%s: the prompt behind system_sha256 %s is not recoverable: %v", where, sha, err)
	}
	model.mu.Lock()
	sent := model.system[0]
	model.mu.Unlock()
	if prompt.Text != sent {
		t.Fatalf("%s: the recorded prompt is not the text the model was sent", where)
	}
	if issuing["prompt_version"] == "" {
		t.Fatalf("%s: the line carries no prompt_version", where)
	}
}

func TestDeskTurnJoinsByIdFromTheTape(t *testing.T) {
	rt, s, model, _ := newProgramRuntime(t)
	owner := "owner-programs"
	runID := managementTurn(t, rt, s, owner, 1)
	eventually(t, func() bool { return promptOpCount(s) == 1 }) // the record is written off the loop's path
	model.mu.Lock()
	callID := model.callIDs[0]
	model.mu.Unlock()
	assertCellJoins(t, "live store", s, owner, rt.cfg.ComputerID, runID, callID, model)

	// Rebuilt from the tape by the repository's own replay path, the same
	// joins hold, by id alone.
	probe, err := rt.openReplayProbe(context.Background(), rt.cfg.ComputerID)
	if err != nil {
		t.Fatalf("replay probe: %v", err)
	}
	defer probe.close()
	assertCellJoins(t, "store rebuilt from the tape", probe.replayStore, owner, rt.cfg.ComputerID, runID, callID, model)
}

func promptOpCount(s *store.Store) int64 {
	return s.TelemetryStats().TapeOpsByObjectKind["choir.system_prompt"]
}

func TestDeskTurnWritesThePromptOnce(t *testing.T) {
	rt, s, model, _ := newProgramRuntime(t)
	owner := "owner-programs-once"
	before := s.TelemetryStats().TapeOps
	managementTurn(t, rt, s, owner, 1)
	eventually(t, func() bool { return promptOpCount(s) == 1 }) // written off the loop's path
	afterFirst := s.TelemetryStats().TapeOps
	firstPrompt := promptOpCount(s)
	managementTurn(t, rt, s, owner, 2)
	afterSecond := s.TelemetryStats().TapeOps
	secondPrompt := promptOpCount(s) - firstPrompt
	managementTurn(t, rt, s, owner, 3)
	afterThird := s.TelemetryStats().TapeOps
	thirdPrompt := promptOpCount(s) - firstPrompt - secondPrompt
	if got := promptOpCount(s); got != 1 {
		t.Fatalf("three turns with one prompt wrote %d prompt ops, want 1", got)
	}
	model.mu.Lock()
	distinct := map[string]bool{}
	for _, sys := range model.system {
		distinct[sys] = true
	}
	calls := len(model.system)
	model.mu.Unlock()
	if len(distinct) != 1 || calls != 6 {
		t.Fatalf("premise: %d model calls sent %d distinct system prompts, want 6 and 1", calls, len(distinct))
	}
	// A turn's ops, before and after. The totals move by a handful between
	// runs of identical work (asynchronous bookkeeping: 27 to 34 seen), so
	// they are logged as the measure and the claim is the exact one: the
	// prompt's kind wrote one op in the first turn and none in the second or
	// third, whatever the totals did.
	t.Logf("tape ops (all kinds): first turn %d (including the one prompt op), second %d, third %d", afterFirst-before, afterSecond-afterFirst, afterThird-afterSecond)
	if firstPrompt != 1 || secondPrompt != 0 || thirdPrompt != 0 {
		t.Fatalf("prompt ops per turn: %d, %d, %d; want 1, 0, 0", firstPrompt, secondPrompt, thirdPrompt)
	}
}

// P7: the prompt record is a record of what happened, never a gate on it.
// The real loop runs with a recorder whose store refuses every write.
func TestAFailedPromptRecordNeverFailsTheRun(t *testing.T) {
	rt, s, model, _ := newProgramRuntime(t)
	var mu sync.Mutex
	attempts := 0
	rt.systemPrompts.spawn = func(f func()) { f() } // inline: the attempt is over when the loop moves on
	rt.systemPrompts.write = func(context.Context, string, string, string, string) (bool, error) {
		mu.Lock()
		attempts++
		mu.Unlock()
		return false, errors.New("store refuses")
	}
	managementTurn(t, rt, s, "owner-refused", 1)
	mu.Lock()
	got := attempts
	mu.Unlock()
	model.mu.Lock()
	calls := len(model.system)
	model.mu.Unlock()
	if got != 1 || calls != 2 {
		t.Fatalf("a turn of %d model calls made %d record attempts, want 1 (once per loop)", calls, got)
	}
	if n := promptOpCount(s); n != 0 {
		t.Fatalf("a refusing store was written %d prompt ops", n)
	}
}

// Review item 1: a prompt record never delays a run without bound.
//
//	R1 one stuck append makes every other loop start wait;
//	R2 a store that refuses for ever gets a write attempt at every loop start;
//	R3 a hash recorded is asked about again.
func TestPromptRecorderNeverBlocksALoopStart(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	st := &systemPromptState{}
	st.write = func(context.Context, string, string, string, string) (bool, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return true, nil
	}
	rec := st.recorder("o", "c", "run")
	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for i := 0; i < 50; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				rec(context.Background(), strings.Repeat("a", 64), "text")
				rec(context.Background(), strings.Repeat("b", 64), "other text")
			}()
		}
		wg.Wait()
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("no write started")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("loop starts waited on a stuck append")
	}
	close(release)
}

func TestPromptRecorderBacksOffAStoreThatKeepsRefusing(t *testing.T) {
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	attempts := 0
	st := &systemPromptState{now: func() time.Time { return now }, spawn: func(f func()) { f() }}
	st.write = func(context.Context, string, string, string, string) (bool, error) {
		attempts++
		return false, errors.New("refused")
	}
	rec := st.recorder("o", "c", "run")
	sha := strings.Repeat("c", 64)
	for sec := 0; sec < 3600; sec++ { // a loop start every second for an hour
		now = now.Add(time.Second)
		rec(context.Background(), sha, "text")
	}
	if attempts < 3 || attempts > 12 {
		t.Fatalf("an hour of loop starts made %d attempts for one hash; want a handful (30 s doubling to 10 min)", attempts)
	}
	// A hash that succeeded is never asked about again.
	st.write = func(context.Context, string, string, string, string) (bool, error) { attempts++; return true, nil }
	other := strings.Repeat("d", 64)
	before := attempts
	for i := 0; i < 100; i++ {
		rec(context.Background(), other, "t")
	}
	if attempts != before+1 {
		t.Fatalf("a recorded hash was written or read %d times", attempts-before)
	}
}

// Round 2, item 1: the background attempt cannot take the process down, cannot
// stay in flight for ever, and does not retry a refusal that cannot change.
func TestPromptRecorderSurvivesAPanickingStore(t *testing.T) {
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	calls := 0
	st := &systemPromptState{now: func() time.Time { return now }, spawn: func(f func()) { f() }}
	st.write = func(context.Context, string, string, string, string) (bool, error) {
		calls++
		if calls == 1 {
			panic("store blew up")
		}
		return true, nil
	}
	rec := st.recorder("o", "c", "run")
	sha := strings.Repeat("e", 64)
	rec(context.Background(), sha, "text") // the panic is contained
	rec(context.Background(), sha, "text") // inside the backoff: no attempt
	if calls != 1 {
		t.Fatalf("%d calls inside the backoff", calls)
	}
	now = now.Add(promptRetryBase + time.Second)
	rec(context.Background(), sha, "text")
	if calls != 2 {
		t.Fatalf("the hash was not retried after the panic: %d calls", calls)
	}
}

// promptLogSink is a log sink the test reads while goroutines write to it.
type promptLogSink struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *promptLogSink) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *promptLogSink) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

// Round 3: at most 3 abandoned writes OUTSTANDING per hash. A transient
// overload is never a permanent gap: when a hung write returns, attempts
// resume under the backoff and a healthy store records the hash.
func TestPromptRecorderAbandonsAtMostThreeOutstandingWritesAndResumes(t *testing.T) {
	logs := &promptLogSink{}
	prior := log.Writer()
	log.SetOutput(logs)
	defer log.SetOutput(prior)
	var cmu sync.Mutex
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	started := make(chan int, 16)
	var releases []chan struct{}
	n := 0
	st := &systemPromptState{now: func() time.Time { cmu.Lock(); defer cmu.Unlock(); return now }, timeout: 10 * time.Millisecond}
	st.write = func(context.Context, string, string, string, string) (bool, error) {
		cmu.Lock()
		ch := make(chan struct{})
		releases = append(releases, ch)
		n++
		id := n
		cmu.Unlock()
		started <- id
		<-ch // ignores its context
		return true, nil
	}
	rec := st.recorder("o", "c", "run")
	sha := strings.Repeat("a", 64)
	key := "o\x00c\x00" + sha
	advance := func() { cmu.Lock(); now = now.Add(11 * time.Minute); cmu.Unlock() }
	outstanding := func() int {
		st.mu.Lock()
		defer st.mu.Unlock()
		if try := st.tries[key]; try != nil && !try.inflight { // idle: its backoff is set
			return try.abandoned
		}
		return -1
	}
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(time.Millisecond)
		}
	}
	for i := 1; i <= maxAbandonedPromptWrites; i++ {
		rec(context.Background(), sha, "text")
		select {
		case <-started:
		case <-time.After(10 * time.Second):
			t.Fatalf("attempt %d did not start", i)
		}
		waitFor("the write to be abandoned", func() bool { return outstanding() == i })
		advance()
	}
	// (a) three outstanding: no fourth starts, however many loops begin.
	for i := 0; i < 20; i++ {
		rec(context.Background(), sha, "text")
		advance()
	}
	// A started attempt is in flight from the moment the recorder decides it
	// (before its goroutine runs), so this is checked without waiting.
	st.mu.Lock()
	if st.tries[key].inflight || len(started) != 0 {
		st.mu.Unlock()
		t.Fatalf("a fourth write started with %d outstanding", maxAbandonedPromptWrites)
	}
	st.mu.Unlock()
	if c := strings.Count(logs.String(), "no new attempt until one returns"); c != 1 {
		t.Fatalf("entering the capped state was logged %d times, want once: %s", c, logs.String())
	}
	// (b) one hung write returns: attempts resume, and a healthy store records.
	close(releases[0])
	waitFor("the released write to give back its slot", func() bool { return outstanding() == maxAbandonedPromptWrites-1 })
	if c := strings.Count(logs.String(), "a hung write returned"); c != 1 {
		t.Fatalf("leaving the capped state was logged %d times, want once: %s", c, logs.String())
	}
	// The abandoned write returned success, and that alone records nothing.
	st.mu.Lock()
	recordedByTheLateReturn := st.recorded[key]
	st.mu.Unlock()
	if recordedByTheLateReturn {
		t.Fatal("an abandoned write returning success marked the hash recorded by itself")
	}
	st.write = func(context.Context, string, string, string, string) (bool, error) { return true, nil }
	advance()
	rec(context.Background(), sha, "text")
	waitFor("the healthy store to record the hash", func() bool { st.mu.Lock(); defer st.mu.Unlock(); return st.recorded[key] })
	// A returning abandoned write never marks anything recorded by itself.
	for _, ch := range releases[1:] {
		close(ch)
	}
}

// Round 4: the write returns exactly as the deadline fires. Whatever the
// order, `abandoned` is back where it was (the slot is never leaked), a nil
// result is a normal completion, and ten repetitions never cap the hash.
func TestPromptRecorderAWriteReturningAsTheDeadlineFiresLeaksNoSlot(t *testing.T) {
	for _, result := range []error{nil, errors.New("store refused")} {
		for _, order := range []string{"timer first, then the write returns", "write returns, then the timer fires"} {
			t.Run(fmt.Sprintf("%s/%v", order, result), func(t *testing.T) {
				try := &promptTry{}
				for i := 0; i < 10; i++ {
					st := &systemPromptState{timeout: time.Second}
					st.write = func(context.Context, string, string, string, string) (bool, error) { return false, result }
					timerCh := make(chan time.Time, 1)
					st.newTimer = func(time.Duration) (<-chan time.Time, func()) { return timerCh, func() {} }
					var got error
					finished := make(chan struct{})
					call := func() {
						got = st.callWrite(context.Background(), try, "o", "c", strings.Repeat("a", 64), "text")
						close(finished)
					}
					if order == "timer first, then the write returns" {
						reached, gate := make(chan struct{}), make(chan struct{})
						st.beforePublish = func() { close(reached); <-gate }
						go call()
						<-reached
						timerCh <- time.Now()
						<-finished // the waiter gave up
						st.mu.Lock()
						if try.abandoned != 1 {
							st.mu.Unlock()
							t.Fatalf("round %d: abandoned = %d after giving up, want 1", i, try.abandoned)
						}
						st.mu.Unlock()
						close(gate) // the write now returns: it must give the slot back
						deadline := time.Now().Add(10 * time.Second)
						for {
							st.mu.Lock()
							n := try.abandoned
							st.mu.Unlock()
							if n == 0 {
								break
							}
							if time.Now().After(deadline) {
								t.Fatalf("round %d: the slot of a write that returned was never given back (abandoned = %d)", i, n)
							}
							time.Sleep(time.Millisecond)
						}
					} else {
						published := make(chan struct{})
						st.afterPublish = func() { close(published) }
						st.beforeSelect = func() { <-published; timerCh <- time.Now() } // both the result and the timer are ready
						go call()
						<-finished
						if !errors.Is(got, result) && got != result {
							t.Fatalf("round %d: the write's real result %v was reported as %v", i, result, got)
						}
						st.mu.Lock()
						n := try.abandoned
						st.mu.Unlock()
						if n != 0 {
							t.Fatalf("round %d: a write that returned counted as abandoned (%d)", i, n)
						}
					}
				}
				if try.abandoned >= maxAbandonedPromptWrites {
					t.Fatal("ten rounds capped the hash")
				}
			})
		}
	}
}

func TestPromptRecorderDoesNotRetryAPermanentRefusal(t *testing.T) {
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	attempts := 0
	st := &systemPromptState{now: func() time.Time { return now }, spawn: func(f func()) { f() }}
	st.write = func(context.Context, string, string, string, string) (bool, error) {
		attempts++
		return false, fmt.Errorf("%w: too big", store.ErrSystemPromptPermanent)
	}
	rec := st.recorder("o", "c", "run")
	for i := 0; i < 500; i++ {
		now = now.Add(time.Hour)
		rec(context.Background(), strings.Repeat("9", 64), "text")
	}
	if attempts != 1 {
		t.Fatalf("a permanent refusal was tried %d times", attempts)
	}
}

// P1: what could vary in the text the model is sent, measured. Two runs of
// one desk that differ in every per-run field (ids, times, prompt, metadata)
// send the same bytes, for every desk that has a prompt of its own, rendered
// as the tool loop renders it (with the tool catalog).
func TestSystemPromptIsByteStablePerDesk(t *testing.T) {
	rt, _ := testRuntime(t)
	registry, err := toolregistry.NewToolRegistryWithTools(newDeskGoEvalTool(rt, newDeskSessionWorkers(), agentprofile.Management))
	if err != nil {
		t.Fatal(err)
	}
	profiles := []string{deskmanifest.FrontDoorName(), deskmanifest.DocumentCustodianName(), deskmanifest.AdmitterName(),
		deskmanifest.ResearcherName(), deskmanifest.PerformerName(), agentprofile.Management}
	for _, profile := range profiles {
		t.Run(profile, func(t *testing.T) {
			mk := func(n int) *types.RunRecord {
				return &types.RunRecord{
					RunID: fmt.Sprintf("run-%d-%d", n, time.Now().UnixNano()), AgentID: fmt.Sprintf("%s:doc-%d", profile, n),
					OwnerID: fmt.Sprintf("owner-%d", n), ComputerID: "autoputer-test", AgentProfile: profile, AgentRole: profile,
					TrajectoryID: fmt.Sprintf("traj-%d", n), ChannelID: fmt.Sprintf("chan-%d", n),
					Prompt: fmt.Sprintf("a different request %d about Title %d", n, n), CreatedAt: time.Now().Add(time.Duration(n) * time.Hour),
					Metadata: map[string]any{"doc_id": fmt.Sprintf("doc-%d", n), "document_title": fmt.Sprintf("Title %d", n), "assignment_id": fmt.Sprintf("asg-%d", n)},
				}
			}
			a, err := rt.systemPromptForRun(mk(1))
			if err != nil {
				t.Fatal(err)
			}
			time.Sleep(5 * time.Millisecond)
			b, err := rt.systemPromptForRun(mk(2))
			if err != nil {
				t.Fatal(err)
			}
			if a != b {
				t.Fatalf("the system prompt of %s differs between two runs (%d and %d bytes): a content-addressed copy would be written every run", profile, len(a), len(b))
			}
			if toolregistry.BuildSystemPrompt(a, registry) != toolregistry.BuildSystemPrompt(b, registry) {
				t.Fatal("the rendered prompt (with the tool catalog) differs between runs")
			}
			for _, per := range []string{"run-1-", "owner-1", "doc-1", "Title 1", "traj-1", "chan-1", "asg-1", "different request"} {
				if strings.Contains(a, per) {
					t.Fatalf("the prompt of %s carries a per-run field %q", profile, per)
				}
			}
		})
	}
}

// Review item 6: every input of the prompt builder, varied one at a time. A
// hash changes exactly when its input changes, and a run's own fields change
// nothing. The inputs not varied here, with the reason: the overlays (embedded
// files: a change is a new prompt_version and a new commit) and the
// self-development operation flags (they need the operation store; read in
// systemPromptForRun: four fixed overlay variants).
func TestSystemPromptHashChangesOnlyWithItsInputs(t *testing.T) {
	rt, s := testRuntime(t)
	skills := t.TempDir()
	rt.cfg.SkillsRoot = skills
	owner := "owner-matrix"
	hash := func(profile string, md map[string]any) string {
		t.Helper()
		rec := &types.RunRecord{RunID: fmt.Sprintf("run-%d", time.Now().UnixNano()), OwnerID: owner, ComputerID: rt.cfg.ComputerID,
			AgentID: profile + ":x", AgentProfile: profile, AgentRole: profile, Metadata: md}
		text, err := rt.systemPromptForRun(rec)
		if err != nil {
			t.Fatal(err)
		}
		registry, err := toolregistry.NewToolRegistryWithTools(newDeskGoEvalTool(rt, newDeskSessionWorkers(), profile))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(toolregistry.BuildSystemPrompt(text, registry)))
		return hex.EncodeToString(sum[:])
	}
	mgmt, texture, eng := agentprofile.Management, deskmanifest.DocumentCustodianName(), deskmanifest.PerformerName()
	base := map[string]string{mgmt: hash(mgmt, nil), texture: hash(texture, nil), eng: hash(eng, nil)}
	// Run fields: nothing.
	if hash(mgmt, map[string]any{"doc_id": "d-1"}) != base[mgmt] {
		t.Fatal("a run's metadata changed the prompt")
	}
	// The owner's role prompt: its desk only.
	if _, err := rt.promptStore.Save(owner, mgmt, "A different management role prompt."); err != nil {
		t.Fatal(err)
	}
	if hash(mgmt, nil) == base[mgmt] {
		t.Fatal("an edited role prompt did not change the hash")
	}
	if hash(texture, nil) != base[texture] {
		t.Fatal("management's role prompt changed texture's hash")
	}
	// The intake.labels setting: management only.
	beforeIntake := hash(mgmt, nil)
	if err := s.PutComputerSetting(context.Background(), store.ComputerSetting{OwnerID: owner, ComputerID: rt.cfg.ComputerID, Key: store.SettingIntakeLabels, Value: true}); err != nil {
		t.Fatal(err)
	}
	if hash(mgmt, nil) == beforeIntake {
		t.Fatal("the intake.labels setting did not change management's hash")
	}
	if hash(texture, nil) != base[texture] {
		t.Fatal("the intake.labels setting changed texture's hash")
	}
	// The skills file: the desks that receive skill context.
	before := hash(texture, nil)
	if err := os.MkdirAll(filepath.Join(skills, "cognitive-transform-portfolio"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skills, "cognitive-transform-portfolio", "SKILL.md"), []byte("---\nname: cognitive-transform-portfolio\ndescription: use when stuck\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if hash(texture, nil) == before {
		t.Fatal("a skills file did not change the hash of a desk that receives it")
	}
	// The engineering slot and the capsule network mode.
	slotless := hash(eng, nil)
	if hash(eng, map[string]any{runMetadataEngineeringSlot: "verifier"}) == slotless {
		t.Fatal("the engineering slot did not change the hash")
	}
	if hash(eng, map[string]any{"capsule_network_mode": types.EngineeringCapsuleNetworkClaude}) == slotless {
		t.Fatal("the capsule network mode did not change the hash")
	}
	// The tool catalog.
	rec := &types.RunRecord{OwnerID: owner, AgentProfile: mgmt, AgentRole: mgmt}
	text, _ := rt.systemPromptForRun(rec)
	r1, _ := toolregistry.NewToolRegistryWithTools(newDeskGoEvalTool(rt, newDeskSessionWorkers(), mgmt))
	r2, _ := toolregistry.NewToolRegistryWithTools(toolregistry.Tool{Name: "other_tool", Description: "x", Func: func(context.Context, json.RawMessage) (string, error) { return "", nil }})
	if toolregistry.BuildSystemPrompt(text, r1) == toolregistry.BuildSystemPrompt(text, r2) {
		t.Fatal("the tool catalog did not change the prompt")
	}
}
