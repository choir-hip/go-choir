package agentcore

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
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
func TestAFailedPromptRecordNeverFailsTheRun(t *testing.T) {
	rt, s, _, _ := newProgramRuntime(t)
	// A recorder that cannot write: the owner is empty, which the store
	// refuses.
	rec := rt.systemPromptRecorder(&types.RunRecord{RunID: "r", OwnerID: ""})
	rec(context.Background(), strings.Repeat("0", 64), "text")
	if n := promptOpCount(s); n != 0 {
		t.Fatalf("a refused record wrote %d ops", n)
	}
	// And the turn itself is unaffected by a refusing store path: a nil
	// recorder is simply not installed.
	var nilRT *Runtime
	if r := nilRT.systemPromptRecorder(&types.RunRecord{}); r != nil {
		t.Fatal("a nil runtime returned a recorder")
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
