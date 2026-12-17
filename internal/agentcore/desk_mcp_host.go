package agentcore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/capsulejob"
	"github.com/yusefmosiah/go-choir/internal/deskjudge"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/deskmcp"
	"github.com/yusefmosiah/go-choir/internal/jevrecord"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Coding-agent desk over MCP, host side
// (docs/design/coding-agent-desk-over-mcp-2026-11-09.md and
// docs/design/coding-agent-desk-station-2026-11-10.md step 2).
//
// A coding agent inside an engineering capsule reaches the host through a
// per-run Unix socket in the capsule's merged tree. Every call carries only a
// tool name and typed arguments; the binding is fixed by the host when it
// binds the socket to one assignment and run. The backend turns a call into a
// one-intent tray and sends it through the same rlmCallReduction a cell uses,
// so the reducer's sender rules, verb checks and record writes apply here
// unchanged.

type deskMCPBackend struct {
	rt           *Runtime
	ownerID      string
	computerID   string
	assignmentID string
	attempt      uint64
	runID        string
	capsuleID    string
	inbox        string
	handle       string
	// validate is the assignment execution gate; nil in focused unit tests
	// that exercise the reducer/record path without a live capsule.
	validate func(context.Context, *types.RunRecord) error
	// runCheck and readChange are the completion gate's capsule seams; nil
	// uses the real executor. Focused tests substitute them.
	runCheck   func(context.Context, deskmcp.Binding, string) (deskjudge.CheckRun, error)
	readChange func(context.Context, deskmcp.Binding, int) (string, string, error)

	mu           sync.Mutex
	shownSeq     int64
	callCount    uint64
	pinnedChange map[string]string
}

func (b *deskMCPBackend) changeKey(binding deskmcp.Binding) string {
	return b.assignmentID + "|" + binding.RunID
}

func (b *deskMCPBackend) pinChange(binding deskmcp.Binding, digest string) {
	b.mu.Lock()
	if b.pinnedChange == nil {
		b.pinnedChange = map[string]string{}
	}
	b.pinnedChange[b.changeKey(binding)] = digest
	b.mu.Unlock()
}

func (b *deskMCPBackend) pinnedChangeDigest(binding deskmcp.Binding) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	digest, ok := b.pinnedChange[b.changeKey(binding)]
	return digest, ok
}

func newDeskMCPBackend(rt *Runtime, assignment types.EngineeringAssignment, run types.RunRecord, handle string) *deskMCPBackend {
	inbox, _ := deskmanifest.AssignmentInbox(assignment.AssignmentID)
	return &deskMCPBackend{
		rt: rt, ownerID: assignment.Binding.OwnerID, computerID: assignment.Binding.ComputerID,
		assignmentID: assignment.AssignmentID, attempt: assignment.Binding.Attempt,
		runID: run.RunID, capsuleID: assignment.Binding.CapsuleID, inbox: inbox, handle: handle,
		validate: func(ctx context.Context, rec *types.RunRecord) error {
			if rt == nil || rt.capsuleExecutor == nil {
				return fmt.Errorf("assignment capsule authority unavailable")
			}
			return rt.validateAssignedEngineeringExecution(ctx, rec)
		},
	}
}

func (b *deskMCPBackend) checkBinding(binding deskmcp.Binding) error {
	if binding.AssignmentID != b.assignmentID {
		return fmt.Errorf("this desk socket is bound to assignment %s", b.assignmentID)
	}
	if binding.RunID != "" && binding.RunID != b.runID {
		return fmt.Errorf("this desk socket is bound to run %s", b.runID)
	}
	return nil
}

func (b *deskMCPBackend) baseContext(ctx context.Context, rec *types.RunRecord) context.Context {
	ctx = toolregistry.WithExecutionContext(ctx, toolExecutionContextForRun(rec))
	ctx = withDeskReader(ctx, rec.AgentProfile)
	if b.rt != nil && b.rt.leaseAuthority() != nil {
		ctx = objectgraph.WithLeases(ctx, b.rt.leaseAuthority(), rec.RunID)
	}
	return ctx
}

// loadState verifies the durable assignment/run binding and returns the run
// record and a context carrying the capsule tool authority.
func (b *deskMCPBackend) loadState(ctx context.Context, binding deskmcp.Binding) (context.Context, *types.RunRecord, *CapsuleToolCtx, error) {
	if err := b.checkBinding(binding); err != nil {
		return nil, nil, nil, err
	}
	if b.rt == nil || b.rt.store == nil {
		return nil, nil, nil, fmt.Errorf("desk host authority unavailable")
	}
	assignment, err := b.rt.store.GetEngineeringAssignment(ctx, b.ownerID, b.computerID, b.assignmentID, b.attempt)
	if err != nil {
		return nil, nil, nil, err
	}
	if assignment.Disposition != types.EngineeringAssignmentBound || assignment.CapsuleDisposition != types.EngineeringCapsuleActive ||
		assignment.BoundRunID != b.runID || assignment.Binding.CapsuleID != b.capsuleID {
		return nil, nil, nil, fmt.Errorf("assignment is no longer bound to this run")
	}
	rec, err := b.rt.store.GetLifecycleRun(ctx, b.ownerID, b.computerID, b.runID)
	if err != nil {
		return nil, nil, nil, err
	}
	if b.validate != nil {
		if err := b.validate(ctx, &rec); err != nil {
			return nil, nil, nil, err
		}
	}
	handle := b.handle
	if strings.TrimSpace(handle) == "" && b.rt.capsuleExecutor != nil {
		handle, err = b.rt.capsuleExecutor.AssignmentHandle(b.runID, b.capsuleID)
		if err != nil || strings.TrimSpace(handle) == "" {
			return nil, nil, nil, fmt.Errorf("assignment capability unavailable: %w", err)
		}
	}
	toolCtx := b.rt.assignedEngineeringCapsuleToolCtx(&rec, handle)
	ctx = b.baseContext(ctx, &rec)
	ctx = WithCapsuleCtx(ctx, toolCtx)
	return ctx, &rec, toolCtx, nil
}

func (b *deskMCPBackend) nextCallID(tool string) string {
	b.mu.Lock()
	b.callCount++
	n := b.callCount
	b.mu.Unlock()
	var raw [4]byte
	_, _ = rand.Read(raw[:])
	return fmt.Sprintf("%s-%s-%d", tool, hex.EncodeToString(raw[:]), n)
}

func (b *deskMCPBackend) reduction(ctx context.Context, binding deskmcp.Binding) (context.Context, *rlmCallReduction, error) {
	rctx, _, toolCtx, err := b.loadState(ctx, binding)
	if err != nil {
		return nil, nil, err
	}
	// Each MCP call is its own reducer cell: a unique execution call id keeps
	// the cell id (and therefore the records command id) distinct across calls
	// in one assignment run.
	exec := toolregistry.ExecutionContextFrom(rctx)
	exec.ToolCallID = b.nextCallID("cell")
	rctx = toolregistry.WithExecutionContext(rctx, exec)
	reduction := rlmReductionForCall(rctx, b.rt, toolCtx)
	if reduction == nil || !reduction.active {
		return nil, nil, fmt.Errorf("desk reduction is unavailable for this run")
	}
	return rctx, reduction, nil
}

func (b *deskMCPBackend) nextRecordLines(ctx context.Context) ([]deskmcp.RecordLine, error) {
	b.mu.Lock()
	after := b.shownSeq
	b.mu.Unlock()
	head, err := b.rt.store.InboxHead(ctx, b.ownerID, b.computerID, b.inbox)
	if err != nil {
		return nil, err
	}
	if head <= after {
		return nil, nil
	}
	recs, err := b.rt.store.ListInboxRecords(ctx, b.ownerID, b.computerID, b.inbox, after, head)
	if err != nil {
		return nil, err
	}
	var out []deskmcp.RecordLine
	for _, rec := range recs {
		view := inboxRecordView(rec)
		line := strings.TrimSpace(view.Body)
		if line == "" {
			line = strings.TrimSpace(view.Objective)
		}
		if line == "" {
			line = view.RecordID
		}
		line = strings.Join(strings.Fields(line), " ")
		out = append(out, deskmcp.RecordLine{Seq: int(view.Seq), Kind: view.Kind, Line: line})
	}
	b.mu.Lock()
	if head > b.shownSeq {
		b.shownSeq = head
	}
	b.mu.Unlock()
	return out, nil
}

func (b *deskMCPBackend) markShown(seq int64) {
	b.mu.Lock()
	if seq > b.shownSeq {
		b.shownSeq = seq
	}
	b.mu.Unlock()
}

func (b *deskMCPBackend) NewRecords(ctx context.Context, binding deskmcp.Binding) ([]deskmcp.RecordLine, error) {
	if err := b.checkBinding(binding); err != nil {
		return nil, err
	}
	return b.nextRecordLines(ctx)
}

func (b *deskMCPBackend) contextText(ctx context.Context, binding deskmcp.Binding) (string, error) {
	_, rec, _, err := b.loadState(ctx, binding)
	if err != nil {
		return "", err
	}
	out := map[string]any{
		"assignment_id": b.assignmentID,
		"run_id":        b.runID,
		"capsule_id":    b.capsuleID,
		"objective":     rec.Prompt,
		"kind":          metadataStringValue(rec.Metadata, "assignment_kind"),
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func (b *deskMCPBackend) readRecords(ctx context.Context, binding deskmcp.Binding) (string, error) {
	rctx, _, _, err := b.loadState(ctx, binding)
	if err != nil {
		return "", err
	}
	records, err := b.rt.loadCellRecords(rctx, b.ownerID, b.computerID, b.inbox, b.runID)
	if err != nil {
		return "", err
	}
	if n := len(records.view); n > 0 {
		b.markShown(records.view[n-1].Seq)
	}
	encoded, err := json.Marshal(map[string]any{
		"records":   records.view,
		"remaining": records.remaining,
	})
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func (b *deskMCPBackend) waitRecords(ctx context.Context, binding deskmcp.Binding, timeout time.Duration) (string, error) {
	if timeout <= 0 {
		timeout = time.Second
	}
	deadline := time.Now().Add(timeout)
	for {
		lines, err := b.NewRecords(ctx, binding)
		if err != nil {
			return "", err
		}
		if len(lines) > 0 {
			encoded, _ := json.Marshal(map[string]any{"records": lines})
			return string(encoded), nil
		}
		if time.Now().After(deadline) {
			return `{"records":[],"note":"no new records"}`, nil
		}
		wait := 500 * time.Millisecond
		if left := time.Until(deadline); left < wait {
			wait = left
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
		}
	}
}

func deskAskRequestFields(req string) *types.RequestFields {
	// The MCP catalogue carries an optional short "req" string ("the kind of
	// answer you need"), while the reducer's request record requires
	// p_success, weight and settlement. If the agent supplies a full request
	// object in req, honor it; otherwise state conservative defaults so the
	// Ask still reaches the reducer as a real staked request.
	trimmed := strings.TrimSpace(req)
	if strings.HasPrefix(trimmed, "{") {
		if parsed, err := types.ParseRequestFields(trimmed); err == nil {
			if err := types.ValidateRequestFields(types.RequestAsk, parsed); err == nil {
				return parsed
			}
		}
	}
	p, w := 0.5, 0.2
	return &types.RequestFields{PSuccess: &p, Weight: &w, Settlement: types.SettlementRecipient}
}

func (b *deskMCPBackend) intentForCall(call deskmcp.Call) (yaegikernel.StagedIntent, error) {
	local := b.nextCallID(call.Tool)
	switch call.Tool {
	case "desk_precommit":
		raw, ok := call.Args["precommit"]
		if !ok {
			return yaegikernel.StagedIntent{}, fmt.Errorf("desk_precommit needs a precommit object")
		}
		body, err := json.Marshal(raw)
		if err != nil {
			return yaegikernel.StagedIntent{}, fmt.Errorf("desk_precommit: %w", err)
		}
		return yaegikernel.StagedIntent{LocalID: local, Kind: yaegikernel.IntentPrecommit, Precommit: string(body)}, nil
	case "desk_restate":
		return yaegikernel.StagedIntent{LocalID: local, Kind: yaegikernel.IntentRestate, TargetRef: call.Args.String("target"), Body: call.Args.String("statement")}, nil
	case "desk_report":
		return yaegikernel.StagedIntent{LocalID: local, Kind: yaegikernel.IntentReport, ToDesk: deskmanifest.AdmitterName(),
			Claim: call.Args.String("claim"), EvidenceRefs: call.Args.Strings("evidence_refs")}, nil
	case "desk_ask":
		return yaegikernel.StagedIntent{LocalID: local, Kind: yaegikernel.IntentAsk, ToDesk: deskmanifest.AdmitterName(),
			Question: call.Args.String("question"), Req: deskAskRequestFields(call.Args.String("req"))}, nil
	case "desk_reply":
		return yaegikernel.StagedIntent{LocalID: local, Kind: yaegikernel.IntentReply, ToDesk: deskmanifest.AdmitterName(),
			TargetRef: call.Args.String("target_ref"), Answer: call.Args.String("answer")}, nil
	case "desk_run_checked":
		argv := call.Args.Strings("argv")
		if len(argv) == 0 {
			return yaegikernel.StagedIntent{}, fmt.Errorf("desk_run_checked needs argv")
		}
		jobID, err := deskJobID()
		if err != nil {
			return yaegikernel.StagedIntent{}, err
		}
		if !capsulejob.ValidID(jobID) {
			return yaegikernel.StagedIntent{}, fmt.Errorf("desk_run_checked could not mint a job id")
		}
		return yaegikernel.StagedIntent{LocalID: local, Kind: yaegikernel.IntentJob, JobOp: yaegikernel.JobOpStart,
			JobID: jobID, Argv: argv, Cwd: "/workspace/platform", WallClockMS: int64(call.Args.Int("timeout_s")) * 1000}, nil
	case "desk_freeze":
		return yaegikernel.StagedIntent{LocalID: local, Kind: yaegikernel.IntentFreeze,
			BuildRecipeRef: call.Args.String("build_recipe_ref"), TestReceipts: call.Args.Strings("test_receipts"),
			DependencyToolchainRefs: call.Args.Strings("dependency_toolchain_refs")}, nil
	case "desk_complete":
		return yaegikernel.StagedIntent{LocalID: local, Kind: yaegikernel.IntentComplete,
			Result: call.Args.String("result"), Verdict: "none", Summary: call.Args.String("summary"),
			EvidenceRefs: call.Args.Strings("evidence_refs"), ExecutionRefs: call.Args.Strings("execution_refs")}, nil
	default:
		return yaegikernel.StagedIntent{}, fmt.Errorf("tool %q has no reducer mapping", call.Tool)
	}
}

func deskJobID() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "mcpjob-" + hex.EncodeToString(raw[:]), nil
}

func (b *deskMCPBackend) commitIntent(ctx context.Context, binding deskmcp.Binding, intent yaegikernel.StagedIntent) (deskmcp.Result, error) {
	rctx, reduction, err := b.reduction(ctx, binding)
	if err != nil {
		return deskmcp.Result{}, err
	}
	if err := reduction.commit(rctx, []yaegikernel.StagedIntent{intent}); err != nil {
		return deskmcp.Result{}, err
	}
	out := map[string]any{"ok": true, "kind": intent.Kind}
	if intents := reduction.receipt.Intents; len(intents) > 0 {
		out["seq"] = intents[0].Seq
		out["local_id"] = intents[0].LocalID
	}
	ref := ""
	switch intent.Kind {
	case yaegikernel.IntentPrecommit, yaegikernel.IntentReport, yaegikernel.IntentAsk, yaegikernel.IntentReply, yaegikernel.IntentRestate:
		ref = fmt.Sprintf("%s:%s:%s", reduction.scope.CellID, intent.Kind, intent.LocalID)
		out["ref"] = ref
	case yaegikernel.IntentFreeze:
		if len(reduction.freezeResult) > 0 {
			out["freeze"] = reduction.freezeResult
		}
	case yaegikernel.IntentJob:
		if len(reduction.jobResults) > 0 {
			out["job"] = reduction.jobResults[0]
		}
	case yaegikernel.IntentComplete:
		out["terminal"] = reduction.fateTerminal
	}
	encoded, _ := json.Marshal(out)
	return deskmcp.Result{Text: string(encoded), Ref: ref, Claim: callClaim(intent)}, nil
}

func callClaim(in yaegikernel.StagedIntent) string {
	if in.Kind == yaegikernel.IntentReport {
		return in.Claim
	}
	return ""
}

func (b *deskMCPBackend) Reduce(ctx context.Context, binding deskmcp.Binding, call deskmcp.Call) (deskmcp.Result, error) {
	if call.Verb == "" {
		switch call.Tool {
		case "desk_records":
			text, err := b.readRecords(ctx, binding)
			if err != nil {
				return deskmcp.Result{}, err
			}
			return deskmcp.Result{Text: text}, nil
		case "desk_context":
			text, err := b.contextText(ctx, binding)
			if err != nil {
				return deskmcp.Result{}, err
			}
			return deskmcp.Result{Text: text}, nil
		case "desk_wait":
			text, err := b.waitRecords(ctx, binding, time.Duration(call.Args.Int("timeout_s"))*time.Second)
			if err != nil {
				return deskmcp.Result{}, err
			}
			return deskmcp.Result{Text: text}, nil
		default:
			return deskmcp.Result{}, fmt.Errorf("unknown observation tool %q", call.Tool)
		}
	}
	intent, err := b.intentForCall(call)
	if err != nil {
		return deskmcp.Result{}, err
	}
	if intent.Kind == yaegikernel.IntentComplete && intent.Result == yaegikernel.CompleteCompleted {
		pinned, ok := b.pinnedChangeDigest(binding)
		if !ok {
			return deskmcp.Result{}, fmt.Errorf("completion checks and Jev's change read have not run for this Complete")
		}
		readChange := b.readChange
		if readChange == nil {
			readChange = b.defaultReadCompletionChange
		}
		_, digest, err := readChange(ctx, binding, 2<<20)
		if err != nil {
			return deskmcp.Result{}, fmt.Errorf("re-read the capsule change at Complete: %w", err)
		}
		if digest != pinned {
			return deskmcp.Result{}, fmt.Errorf("the capsule changed after completion checks and Jev's read; call desk_complete again after the change is settled")
		}
	}
	result, err := b.commitIntent(ctx, binding, intent)
	if err != nil {
		return deskmcp.Result{}, err
	}
	if intent.Kind == yaegikernel.IntentJob {
		// desk_run_checked waits for the capsule job it just started. The job's
		// end record and receipt are minted by the executor's watcher.
		if view, ok := b.waitForDeskJob(ctx, intent.JobID, call.Args.Int("timeout_s")); ok {
			out := map[string]any{"ok": true, "job": view}
			encoded, _ := json.Marshal(out)
			result.Text = string(encoded)
			if view.ReceiptRef != "" {
				result.Ref = view.ReceiptRef
			}
		}
	}
	return result, nil
}

func (b *deskMCPBackend) waitForDeskJob(ctx context.Context, jobID string, timeoutS int) (yaegikernel.JobView, bool) {
	if b.rt == nil || b.rt.capsuleExecutor == nil {
		return yaegikernel.JobView{}, false
	}
	deadline := time.Now().Add(time.Duration(timeoutS) * time.Second)
	if timeoutS <= 0 {
		deadline = time.Now().Add(time.Hour)
	}
	for {
		for _, view := range b.rt.capsuleExecutor.JobViews(b.runID) {
			if view.ID == jobID && capsuleTerminal(view.State) {
				return view, true
			}
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return yaegikernel.JobView{}, false
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return yaegikernel.JobView{}, false
		case <-timer.C:
		}
	}
}

func capsuleTerminal(state string) bool {
	switch state {
	case capsulejob.StateDone, capsulejob.StateFailed, capsulejob.StateTimeout, capsulejob.StateStopped:
		return true
	}
	return false
}

func (b *deskMCPBackend) assignmentCompletionChecks(ctx context.Context) ([]string, error) {
	assignment, err := b.rt.store.GetEngineeringAssignment(ctx, b.ownerID, b.computerID, b.assignmentID, b.attempt)
	if err != nil {
		return nil, err
	}
	cast, err := b.rt.store.GetCommitmentRecord(ctx, b.ownerID, b.computerID, assignment.Binding.ParentControlID)
	if err != nil {
		return nil, err
	}
	if cast == nil || cast.Directive == nil || strings.TrimSpace(cast.Directive.Body) == "" {
		return nil, nil
	}
	var spec struct {
		Checks           []string `json:"checks"`
		AcceptanceChecks []string `json:"acceptance_checks"`
	}
	if err := json.Unmarshal([]byte(cast.Directive.Body), &spec); err != nil {
		return nil, fmt.Errorf("the assignment Cast's spec is not JSON: %w", err)
	}
	raw := append(append([]string(nil), spec.Checks...), spec.AcceptanceChecks...)
	seen := map[string]bool{}
	var checks []string
	for _, check := range raw {
		check = strings.TrimSpace(check)
		if check == "" || seen[check] {
			continue
		}
		if len(check) > 2000 {
			return nil, fmt.Errorf("an assignment check is over 2000 bytes")
		}
		seen[check] = true
		checks = append(checks, check)
		if len(checks) > 16 {
			return nil, fmt.Errorf("the assignment names more than 16 checks")
		}
	}
	return checks, nil
}

func (b *deskMCPBackend) defaultRunCompletionCheck(ctx context.Context, binding deskmcp.Binding, check string) (deskjudge.CheckRun, error) {
	out := deskjudge.CheckRun{Command: check}
	if b.rt == nil || b.rt.capsuleExecutor == nil {
		return out, fmt.Errorf("capsule job authority unavailable")
	}
	jobID, err := deskJobID()
	if err != nil {
		return out, err
	}
	intent := yaegikernel.StagedIntent{
		LocalID: b.nextCallID("completion-check"), Kind: yaegikernel.IntentJob, JobOp: yaegikernel.JobOpStart,
		JobID: jobID, Argv: []string{"bash", "-lc", check}, Cwd: "/workspace/platform", WallClockMS: int64(10 * 60 * 1000),
	}
	if _, err := b.commitIntent(ctx, binding, intent); err != nil {
		return out, err
	}
	view, ok := b.waitForDeskJob(ctx, jobID, 600)
	if !ok {
		return out, fmt.Errorf("assignment check did not finish")
	}
	exit := 0
	if view.ExitCode != nil {
		exit = *view.ExitCode
	} else if view.State != capsulejob.StateDone {
		exit = 1
	}
	out.Ran = true
	out.ExitCode = exit
	out.ExecutionRef = view.ReceiptRef
	return out, nil
}

func (b *deskMCPBackend) defaultReadCompletionChange(ctx context.Context, binding deskmcp.Binding, maxBytes int) (string, string, error) {
	rctx, _, toolCtx, err := b.loadState(ctx, binding)
	if err != nil {
		return "", "", err
	}
	if b.rt == nil || b.rt.capsuleExecutor == nil {
		return "", "", fmt.Errorf("capsule change authority unavailable")
	}
	patch, digest, err := b.rt.capsuleExecutor.GrantedSourcePatch(rctx, b.runID, toolCtx.CapsuleHandle, maxBytes)
	if err != nil {
		return "", "", err
	}
	return string(patch), digest, nil
}

func truncateChangeText(text string, maxBytes int) (string, bool) {
	if len(text) <= maxBytes {
		return text, false
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut], true
}

func (b *deskMCPBackend) PrepareCompletion(ctx context.Context, binding deskmcp.Binding, result string, agentRefs []string) (deskjudge.Completion, error) {
	if err := b.checkBinding(binding); err != nil {
		return deskjudge.Completion{}, err
	}
	if strings.TrimSpace(result) != "completed" {
		return deskjudge.Completion{Result: result, AgentRefs: agentRefs}, nil
	}
	if _, _, _, err := b.loadState(ctx, binding); err != nil {
		return deskjudge.Completion{}, err
	}
	checks, err := b.assignmentCompletionChecks(ctx)
	if err != nil {
		return deskjudge.Completion{}, err
	}
	if len(checks) == 0 {
		// No checks named by the assignment: deskjudge escalates rather than
		// admitting a self-reported pass.
		return deskjudge.Completion{Result: result, AgentRefs: agentRefs}, nil
	}
	runCheck := b.runCheck
	if runCheck == nil {
		runCheck = b.defaultRunCompletionCheck
	}
	runs := make([]deskjudge.CheckRun, 0, len(checks))
	for _, check := range checks {
		run, err := runCheck(ctx, binding, check)
		if err != nil {
			return deskjudge.Completion{}, fmt.Errorf("assignment check %q could not run: %w", check, err)
		}
		runs = append(runs, run)
	}
	readChange := b.readChange
	if readChange == nil {
		readChange = b.defaultReadCompletionChange
	}
	limit := deskjudge.ReadBoundTokens * 4
	changeText, digest, err := readChange(ctx, binding, 2<<20)
	if err != nil {
		return deskjudge.Completion{}, fmt.Errorf("read the capsule change for completion: %w", err)
	}
	text, cut := truncateChangeText(changeText, limit)
	b.pinChange(binding, digest)
	return deskjudge.Completion{
		Result: result, Checks: checks, Runs: runs, AgentRefs: agentRefs,
		Change: deskjudge.Change{Text: text, Tokens: (len(text) + 3) / 4, Truncated: cut},
	}, nil
}

func (b *deskMCPBackend) Escalate(ctx context.Context, binding deskmcp.Binding, admission deskjudge.Admission) error {
	claim := "Completion needs management review: " + strings.TrimSpace(admission.Reason)
	if claim == "" {
		claim = "Completion needs management review"
	}
	ev := []any{}
	for _, ref := range admission.EvidenceRefs {
		ev = append(ev, ref)
	}
	_, err := b.Reduce(ctx, binding, deskmcp.Call{Tool: "desk_report", Verb: "Report", Args: deskmcp.Args{"claim": claim, "evidence_refs": ev}})
	return err
}

func (b *deskMCPBackend) RecordRoute(ctx context.Context, binding deskmcp.Binding, decision deskjudge.Decision) error {
	if err := b.checkBinding(binding); err != nil {
		return err
	}
	log.Printf("desk mcp: route decision assignment=%s report=%s route=%s judged=%v", b.assignmentID, decision.ReportID, decision.Route, decision.Judged)
	return nil
}

type deskMCPJudge struct {
	rt    *Runtime
	runID string
}

func (j deskMCPJudge) Judge(ctx context.Context, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	if j.rt == nil || j.rt.candidateJudge == nil {
		return nil, fmt.Errorf("no judge")
	}
	var base map[string]any
	if err := json.Unmarshal(state, &base); err != nil {
		return nil, fmt.Errorf("desk judge state: %w", err)
	}
	job := newJevJob("desk_mcp", base)
	names := make([]string, 0, len(questions))
	for name := range questions {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		job.Ask(name, questions[name], name)
	}
	return j.rt.judgeJevJob(ctx, jevrecord.Meta{Site: "desk_mcp", RunID: j.runID}, 2*time.Minute, job)
}

type assignmentDeskSocketRuntime interface {
	ListenAssignmentControlSocket(capsuleID, name string) (net.Listener, error)
}

// startAssignmentDeskMCP binds one host-served MCP socket to an assigned
// engineering run. Called only for claude-mode assignments after the durable
// bind, before the run is activated.
func (rt *Runtime) startAssignmentDeskMCP(ctx context.Context, assignment types.EngineeringAssignment, run types.RunRecord, handle string) error {
	if rt == nil || assignment.Binding.NetworkMode != types.EngineeringCapsuleNetworkClaude {
		return nil
	}
	socketRuntime, ok := rt.assignedCapsule().(assignmentDeskSocketRuntime)
	if !ok {
		return nil // non-Linux/test capsule runtimes do not expose control sockets
	}
	listener, err := socketRuntime.ListenAssignmentControlSocket(assignment.Binding.CapsuleID, "desk.sock")
	if err != nil {
		return err
	}
	backend := newDeskMCPBackend(rt, assignment, run, handle)
	host := deskmcp.NewHost(backend, deskMCPJudge{rt: rt, runID: run.RunID})
	serveCtx, cancel := context.WithCancel(context.Background())
	binding := deskmcp.Binding{AssignmentID: assignment.AssignmentID, RunID: run.RunID}
	go func() {
		if err := deskmcp.ServeSocket(serveCtx, listener, host, binding); err != nil && serveCtx.Err() == nil {
			log.Printf("runtime: assignment desk mcp socket %s: %v", assignment.Binding.CapsuleID, err)
		}
	}()
	stop := func() {
		cancel()
		_ = listener.Close()
	}
	rt.storeAssignmentDeskMCP(assignment.Binding.CapsuleID, stop)
	return nil
}

func (rt *Runtime) storeAssignmentDeskMCP(capsuleID string, stop func()) {
	rt.deskMCPMu.Lock()
	if rt.deskMCPHosts == nil {
		rt.deskMCPHosts = map[string]func(){}
	}
	old := rt.deskMCPHosts[capsuleID]
	rt.deskMCPHosts[capsuleID] = stop
	rt.deskMCPMu.Unlock()
	if old != nil {
		old()
	}
}

func (rt *Runtime) stopAllAssignmentDeskMCP() {
	rt.deskMCPMu.Lock()
	hosts := rt.deskMCPHosts
	rt.deskMCPHosts = nil
	rt.deskMCPMu.Unlock()
	for _, stop := range hosts {
		stop()
	}
}

func (rt *Runtime) stopAssignmentDeskMCP(capsuleID string) {
	rt.deskMCPMu.Lock()
	stop := rt.deskMCPHosts[capsuleID]
	delete(rt.deskMCPHosts, capsuleID)
	rt.deskMCPMu.Unlock()
	if stop != nil {
		stop()
	}
}
