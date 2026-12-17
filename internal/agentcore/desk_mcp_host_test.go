package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/deskjudge"
	"github.com/yusefmosiah/go-choir/internal/deskmcp"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// A host-served desk MCP socket bound to one assignment accepts tool calls
// over the real wire and sends each one through rlmCallReduction, so records
// land in the real reducer/inbox rather than in a side table.
func TestAssignmentDeskMCPHostServesAndReducesThroughRealReducer(t *testing.T) {
	rt, s, _ := c1eRuntime(t)
	ctx := context.Background()
	seed, err := store.SeedEngineeringAssignmentAuthority(s, "owner-desk-mcp", rt.TextureComputerID(), 1)
	if err != nil {
		t.Fatal(err)
	}
	assignment, run := c1eOpenBound(t, s, seed, 0)
	backend := newDeskMCPBackend(rt, assignment, run, "opaque-desk-handle")
	backend.validate = nil // the focused fixture has no live capsule process
	host := deskmcp.NewHost(backend, nil)

	// Unix socket paths have a short platform limit; use a short temporary
	// directory rather than t.TempDir's long nix-shell path.
	dir, err := os.MkdirTemp("/tmp", "dm-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "desk.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	serveCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = deskmcp.ServeSocket(serveCtx, listener, host, deskmcp.Binding{AssignmentID: assignment.AssignmentID, RunID: run.RunID})
	}()
	defer func() {
		cancel()
		_ = listener.Close()
		<-done
	}()
	fwd := deskmcp.SocketForwarder{Path: socket}
	call := func(tool, body string) deskmcp.Result {
		t.Helper()
		res, err := fwd.Forward(ctx, tool, json.RawMessage(body))
		if err != nil {
			t.Fatalf("%s transport: %v", tool, err)
		}
		return res
	}

	contextOut := call("desk_context", `{}`)
	if contextOut.IsError || !strings.Contains(contextOut.Text, assignment.AssignmentID) {
		t.Fatalf("desk_context = %+v", contextOut)
	}

	// A forged binding argument is not accepted: identity comes from the
	// host-bound socket, never from a call.
	if res := host.Handle(ctx, deskmcp.Binding{AssignmentID: "other-assignment", RunID: run.RunID}, "desk_report", json.RawMessage(`{"claim":"forged"}`)); !res.IsError {
		t.Fatalf("forged binding accepted: %+v", res)
	}

	precommit := call("desk_precommit", `{"precommit":{"question":"tests pass","resolver":"rule","distribution":{"yes":0.8,"no":0.2},"rule":{"kind":"tests_pass"}}}`)
	if precommit.IsError {
		t.Fatalf("desk_precommit = %+v", precommit)
	}
	precommits, err := s.ListRulePrecommitRecords(ctx, seed.OwnerID, seed.ComputerID, assignment.AssignmentID)
	if err != nil || len(precommits) != 1 {
		t.Fatalf("rule precommit records = %d, err=%v", len(precommits), err)
	}

	report := call("desk_report", `{"claim":"first milestone is in place","evidence_refs":["tests"]}`)
	if report.IsError || !strings.Contains(report.Text, `"ok":true`) || !strings.Contains(report.Text, `"ref"`) {
		t.Fatalf("desk_report = %+v", report)
	}
	toManagement := c1eFromEngineering(t, s, assignment)
	if len(toManagement) != 1 || toManagement[0].Prediction.Hypothesis != "first milestone is in place" || toManagement[0].Final {
		t.Fatalf("management inbox after report = %+v", toManagement)
	}

	ask := call("desk_ask", `{"question":"which surface should this ship on?","req":"surface"}`)
	if ask.IsError || !strings.Contains(ask.Text, `"ok":true`) {
		t.Fatalf("desk_ask = %+v", ask)
	}
	records, err := s.ListInboxRecords(ctx, seed.OwnerID, seed.ComputerID, seed.ParentAgentID, 0, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	var asked bool
	for _, rec := range records {
		if rec.SenderInbox == assignment.Binding.AssignedAgentID && rec.Precommit != nil && rec.Precommit.Question == "which surface should this ship on?" {
			asked = true
		}
	}
	if !asked {
		t.Fatalf("management inbox lacks the Ask record: %+v", records)
	}
	var askRef string
	_ = json.Unmarshal([]byte(ask.Text), &struct {
		Ref *string `json:"ref"`
	}{Ref: &askRef})
	if askRef == "" {
		// The wire result text carries the ref JSON; decode it loosely.
		var body map[string]any
		if json.Unmarshal([]byte(ask.Text), &body) == nil {
			askRef, _ = body["ref"].(string)
		}
	}
	if askRef == "" {
		t.Fatalf("desk_ask returned no record ref: %s", ask.Text)
	}
	reply := call("desk_reply", fmt.Sprintf(`{"target_ref":%q,"answer":"ship it on web"}`, askRef))
	if reply.IsError {
		t.Fatalf("desk_reply = %+v", reply)
	}
	records, err = s.ListInboxRecords(ctx, seed.OwnerID, seed.ComputerID, seed.ParentAgentID, 0, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	var replied bool
	for _, rec := range records {
		if rec.SenderInbox == assignment.Binding.AssignedAgentID && rec.Prediction.Hypothesis == "ship it on web" {
			replied = true
		}
	}
	if !replied {
		t.Fatalf("management inbox lacks the Reply record: %+v", records)
	}

	read := call("desk_records", `{}`)
	if read.IsError || !strings.Contains(read.Text, "records") {
		t.Fatalf("desk_records = %+v", read)
	}

	// Completion with result=failed is admitted without the check gate and
	// reaches the reducer's Complete path; result=completed has no assignment
	// checks yet and escalates to management rather than passing on its own.
	escalated := call("desk_complete", `{"result":"completed","summary":"looks done"}`)
	if escalated.IsError || !strings.Contains(escalated.Text, "Management has been asked") {
		t.Fatalf("completed without checks = %+v", escalated)
	}
	if got := c1eGet(t, s, assignment); got.Disposition.Terminal() {
		t.Fatalf("escalated completion closed the assignment: %+v", got.Disposition)
	}
}

type deskSocketFakeCapsule struct {
	absentAssignmentCapsule
	listener net.Listener
	called   bool
}

func (f *deskSocketFakeCapsule) ListenAssignmentControlSocket(string, string) (net.Listener, error) {
	f.called = true
	return f.listener, nil
}

func TestStartAssignmentDeskMCPWiresTheHostSocketForClaudeAssignments(t *testing.T) {
	rt, s, _ := c1eRuntime(t)
	ctx := context.Background()
	seed, err := store.SeedEngineeringAssignmentAuthority(s, "owner-desk-mcp-hook", rt.TextureComputerID(), 1)
	if err != nil {
		t.Fatal(err)
	}
	assignment, run := c1eOpenBound(t, s, seed, 0)
	dir, err := os.MkdirTemp("/tmp", "dm-hook-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	listener, err := net.Listen("unix", filepath.Join(dir, "desk.sock"))
	if err != nil {
		t.Fatal(err)
	}
	fake := &deskSocketFakeCapsule{listener: listener}
	rt.assignmentRuntime = fake
	nonClaude := assignment
	nonClaude.Binding.NetworkMode = "forbidden"
	if err := rt.startAssignmentDeskMCP(ctx, nonClaude, run, "handle"); err != nil {
		t.Fatalf("non-claude start: %v", err)
	}
	if fake.called {
		t.Fatal("a non-claude assignment bound a desk socket")
	}
	claude := assignment
	claude.Binding.NetworkMode = "claude"
	if err := rt.startAssignmentDeskMCP(ctx, claude, run, "handle"); err != nil {
		t.Fatalf("claude start: %v", err)
	}
	if !fake.called {
		t.Fatal("claude assignment did not bind a host desk socket")
	}
	// The host loop owns the listener; dropping the capsule host closes it.
	rt.stopAssignmentDeskMCP(claude.Binding.CapsuleID)
	rt.deskMCPMu.Lock()
	_, still := rt.deskMCPHosts[claude.Binding.CapsuleID]
	rt.deskMCPMu.Unlock()
	if still {
		t.Fatal("desk host was not removed on stop")
	}
}

type scriptedDeskJudge struct {
	raw   string
	state json.RawMessage
}

func (j *scriptedDeskJudge) Judge(_ context.Context, state json.RawMessage, _ map[string]json.RawMessage) (json.RawMessage, error) {
	j.state = append(json.RawMessage(nil), state...)
	return json.RawMessage(j.raw), nil
}

func openBoundWithCastChecks(t *testing.T, s *store.Store, seed store.EngineeringAssignmentSeed, index int, capability string, checks []string) (types.EngineeringAssignment, types.RunRecord) {
	t.Helper()
	ctx := context.Background()
	open := store.SeedEngineeringOpenRequest(seed, index, capability)
	body, err := json.Marshal(map[string]any{"checks": checks})
	if err != nil {
		t.Fatal(err)
	}
	open.Records.Records[0].Directive.Body = string(body)
	open.Records.CommandDigest, err = store.ComputeCommitInboxRecordsDigest(open.Records)
	if err != nil {
		t.Fatal(err)
	}
	open.CommandDigest, err = store.ComputeOpenEngineeringAssignmentDigest(open)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenEngineeringAssignment(ctx, open); err != nil {
		t.Fatalf("open with checks: %v", err)
	}
	bound, err := s.BindEngineeringAssignment(ctx, store.SeedEngineeringBindRequest(open, seed.AssignedRunIDs[index], capability))
	if err != nil {
		t.Fatalf("bind with checks: %v", err)
	}
	run, err := s.GetLifecycleRun(ctx, seed.OwnerID, seed.ComputerID, seed.AssignedRunIDs[index])
	if err != nil {
		t.Fatal(err)
	}
	return bound.Assignment, run
}

func TestDeskMCPCompletionGateRunsChecksReadsChangeAndPinsDiff(t *testing.T) {
	rt, s, _ := c1eRuntime(t)
	ctx := context.Background()
	seed, err := store.SeedEngineeringAssignmentAuthority(s, "owner-desk-mcp-gate", rt.TextureComputerID(), 1)
	if err != nil {
		t.Fatal(err)
	}
	checks := []string{"go test ./...", "go vet ./..."}
	assignment, run := openBoundWithCastChecks(t, s, seed, 0, "opaque-gate", checks)
	backend := newDeskMCPBackend(rt, assignment, run, "opaque-gate")
	backend.validate = nil
	var ran []string
	backend.runCheck = func(_ context.Context, _ deskmcp.Binding, check string) (deskjudge.CheckRun, error) {
		ran = append(ran, check)
		return deskjudge.CheckRun{Command: check, Ran: true, ExitCode: 0, ExecutionRef: "capsule-exec:sha256:ref-" + fmt.Sprint(len(ran))}, nil
	}
	reads := 0
	changeText := "diff --git a/docs/note.md b/docs/note.md\n+hello from the change\n"
	backend.readChange = func(_ context.Context, _ deskmcp.Binding, _ int) (string, string, error) {
		reads++
		if reads == 1 {
			return changeText, "digest-one", nil
		}
		return changeText, "digest-two", nil
	}
	binding := deskmcp.Binding{AssignmentID: assignment.AssignmentID, RunID: run.RunID}
	completion, err := backend.PrepareCompletion(ctx, binding, "completed", []string{"agent-ref"})
	if err != nil {
		t.Fatalf("PrepareCompletion: %v", err)
	}
	if strings.Join(ran, ",") != strings.Join(checks, ",") {
		t.Fatalf("checks run = %v, want %v", ran, checks)
	}
	if len(completion.Runs) != 2 || completion.Runs[0].ExecutionRef == "" || completion.Change.Tokens == 0 || completion.Change.Truncated {
		t.Fatalf("completion = %+v", completion)
	}
	judge := &scriptedDeskJudge{raw: `{"model":"test-jev","answers":{"suffice":{"choice":"suffice","probabilities":{"suffice":0.95}}}}`}
	admission := deskjudge.Admit(ctx, judge, completion)
	if admission.Verdict != deskjudge.Admitted {
		t.Fatalf("admission = %+v", admission)
	}
	if len(admission.ExecutionRefs) != 3 || admission.ExecutionRefs[2] != "agent-ref" {
		t.Fatalf("execution refs = %v", admission.ExecutionRefs)
	}
	if !strings.Contains(string(judge.state), "hello from the change") {
		t.Fatalf("Jev did not see the change: %s", judge.state)
	}
	if !strings.Contains(strings.Join(admission.EvidenceRefs, ","), "completion-jev:suffice") {
		t.Fatalf("evidence refs = %v", admission.EvidenceRefs)
	}

	// The diff is pinned from PrepareCompletion to Complete: a changed diff
	// is refused before the Complete reaches the reducer.
	res, err := backend.Reduce(ctx, binding, deskmcp.Call{Tool: "desk_complete", Verb: "Complete", Args: deskmcp.Args{
		"result": "completed", "summary": "done", "evidence_refs": []any{}, "execution_refs": []any{},
	}})
	if err == nil || !strings.Contains(err.Error(), "changed after completion checks") {
		t.Fatalf("changed-diff Complete = (%+v, %v), want refusal", res, err)
	}
}

type deskMCPFakeJudge struct {
	state     json.RawMessage
	questions map[string]json.RawMessage
	raw       json.RawMessage
}

func (f *deskMCPFakeJudge) Judge(_ context.Context, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	f.state = append(json.RawMessage(nil), state...)
	f.questions = questions
	return f.raw, nil
}

func TestDeskMCPJudgeRoutesThroughOneJevJob(t *testing.T) {
	rawAnswer := json.RawMessage(`{"model":"jev-test","answers":{"suffice":{"choice":"suffice","probabilities":{"suffice":0.95,"escalate":0.05}}}}`)
	fake := &deskMCPFakeJudge{raw: rawAnswer}
	rt := &Runtime{}
	rt.SetCandidateJudge(fake)
	state := json.RawMessage(`{"task":"Decide whether the completion suffices.","context":{"evidence":{"kind":"data","ref":"evidence","text":"all checks pass"}}}`)
	question := json.RawMessage(`{"type":"choice","choices":["suffice","escalate"],"criteria":{"suffice":"The checks suffice.","escalate":"The checks do not suffice."},"instructions":"Answer from state.context.evidence."}`)
	got, err := (deskMCPJudge{rt: rt, runID: "run-desk-1"}).Judge(context.Background(), state, map[string]json.RawMessage{"suffice": question})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(rawAnswer) {
		t.Fatalf("judge answer = %s", got)
	}
	if len(fake.questions) != 1 || string(fake.questions["suffice"]) != string(question) {
		t.Fatalf("forwarded questions = %v", fake.questions)
	}
	var wantState, gotState map[string]any
	if err := json.Unmarshal(state, &wantState); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(fake.state, &gotState); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotState, wantState) {
		t.Fatalf("forwarded state = %s, want %s", fake.state, state)
	}
}
