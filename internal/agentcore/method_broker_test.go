package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskprogram"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	y "github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Only the external provider is scripted. Calls cross the worker socket,
// manifest, run label accumulator, durable store and actual boot sweep.
type methodProvider struct {
	provideriface.Provider
	calls     atomic.Int32
	helperRef string
	both      chan struct{}
	arrived   atomic.Int32
	deadline  time.Time
}

func (p *methodProvider) CallWithTools(ctx context.Context, req provideriface.ToolLoopRequest) (*provideriface.ToolLoopResponse, error) {
	p.calls.Add(1)
	d, ok := ctx.Deadline()
	if !ok || d.After(p.deadline) {
		return nil, fmt.Errorf("lost caller deadline")
	}
	raw := rawMessagesForTest(req.Messages)
	text := "leaf"
	if strings.Contains(raw, "test-cell") {
		text = raw[strings.Index(raw, "test-cell"):]
	} else {
		var source string
		switch {
		case strings.Contains(raw, "nested-pin-test"):
			source = fmt.Sprintf(`r,e:=choir.Call(map[string]any{"method_ref":%q,"objective":"infer"})
fmt.Println(r[0].Output,r[0].Error,e)`, p.helperRef)
		case strings.Contains(raw, "slot-one"):
			source = `r,e:=choir.Call(map[string]any{"objective":"slot-two"})
fmt.Println(r,e)`
		case strings.Contains(raw, "slot-two"):
			source = `r,e:=choir.Call(map[string]any{"objective":"slot-three"})
fmt.Println(r,e)`
		case strings.Contains(raw, "slot-three"):
			source = `fmt.Println("should not start")`
		case strings.Contains(raw, "legacy-cycle"):
			source = `r,e:=choir.Call(map[string]any{"objective":"legacy-cycle    test","role":"web"})
fmt.Println(r,e)`
		case strings.Contains(raw, "slow-test"):
			<-ctx.Done()
			return nil, ctx.Err()
		case strings.Contains(raw, "sync-test"):
			if p.arrived.Add(1) == 2 {
				close(p.both)
			}
			select {
			case <-p.both:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		case strings.Contains(raw, "first-test"):
			source = `r,e:=choir.Call(map[string]any{"objective":"second-test","role":"web"})
fmt.Println(r,e)`
		case strings.Contains(raw, "second-test"):
			source = `r,e:=choir.CallMethods([]map[string]any{{"objective":"third-test","role":"web"},{"objective":"first-test","role":"web"},{"objective":"private-test","role":"texture"}})
fmt.Println(r,e)`
		case strings.Contains(raw, "decompose-test") && !strings.Contains(raw, "Inputs (JSON)"):
			source = `a,e:=choir.Call(map[string]any{"objective":"decompose-test","inputs":1})
b,f:=choir.Call(map[string]any{"objective":"decompose-test","inputs":2})
fmt.Println(a[0].Output,b[0].Output,e,f)`
		case strings.Contains(raw, "direct-test"):
			source = `r,e:=choir.Call(map[string]any{"objective":"direct-test","inputs":map[string]int{"x":1,"y":2}})
fmt.Println(r,e)`
		case strings.Contains(raw, "compose-infer"):
			source = `r,e:=choir.Infer(map[string]any{"prompt":"infer-test","model_class":"cheap"})
fmt.Println(r.Output,r.Error,e)`
		case strings.Contains(raw, "attempt-"):
			verb := strings.Split(strings.Split(raw, "attempt-")[1], "\"")[0]
			source = "fmt.Println(choir." + verb + "(nil))"
		case strings.Contains(raw, "taint-test"):
			rt := ctx.Value(testTaintKey{}).(*Runtime)
			rt.taintRun(toolregistry.ExecutionContextFrom(ctx).RunID, researchTextureLabels)
			source = `r,e:=choir.Call(map[string]any{"role":"web","objective":"egress-test"})
fmt.Println(r,e)`
		case strings.Contains(raw, "infer-test"):
			text = `{"ok":true}`
		}
		if source != "" {
			b, _ := json.Marshal(map[string]string{"source": source})
			return &provideriface.ToolLoopResponse{StopReason: "tool_use", Model: req.Model, ToolCalls: []types.ToolCall{{ID: "test-cell", Name: "desk_go_eval", Arguments: b}}}, nil
		}
	}
	return &provideriface.ToolLoopResponse{StopReason: "end_turn", Text: text, Model: req.Model, Usage: provideriface.TokenUsage{InputTokens: 21, OutputTokens: 7, CachedInputTokens: 10}}, nil
}

type testTaintKey struct{}

func methodFixture(t *testing.T) (*subCallFixture, context.Context, *methodProvider) {
	t.Helper()
	deskTestWorkerBin(t)
	f := newSubCallFixture(t, nil)
	d := time.Now().Add(35 * time.Second)
	p := &methodProvider{deadline: d, both: make(chan struct{}, 2)}
	f.rt.provider = p
	t.Cleanup(f.rt.waitSubCallJudge)
	ctx, cancel := context.WithDeadline(t.Context(), d)
	t.Cleanup(cancel)
	ctx = toolregistry.WithExecutionContext(ctx, f.parent)
	ctx = context.WithValue(ctx, testTaintKey{}, f.rt)
	return f, context.WithValue(ctx, researchLineageKey{}, researchLineage{ownerID: f.owner, selection: provideriface.LLMSelection{Provider: "opencode-go", Model: "deepseek-v4.1-flash"}}), p
}
func callTest(t *testing.T, f *subCallFixture, ctx context.Context, specs string) []types.InvocationReceipt {
	t.Helper()
	raw, err := f.rt.deskEgress(ctx, "research", f.parent, y.ActionCall, json.RawMessage(`{"calls":`+specs+`}`))
	var out []types.InvocationReceipt
	if err != nil || json.Unmarshal(raw, &out) != nil || len(out) == 0 {
		t.Fatalf("call: %s %v", raw, err)
	}
	return out
}
func TestMethodCallComposition(t *testing.T) {
	f, ctx, p := methodFixture(t)
	out := callTest(t, f, ctx, `[{"objective":"first-test","role":"web","deadline_ms":999999},{"objective":"direct-test","inputs":{"y":2,"x":1}},{"objective":"slow-test","deadline_ms":150},{"objective":"fast-test"}]`)
	if len(out) != 4 || out[0].Error != "" || !strings.Contains(out[0].Output, "leaf") || !strings.Contains(out[1].Output, "cycle") || !strings.Contains(out[2].Error, "deadline") || !out[2].Partial || out[3].Output != "leaf" {
		t.Fatalf("%+v", out)
	}
	more := callTest(t, f, ctx, `[{"objective":"fast-test","inputs":2}]`)
	if more[0].Output != "leaf" || more[0].InvocationID == out[3].InvocationID {
		t.Fatal(more)
	}
	f.rt.waitSubCallJudge()
	reports, err := f.s.ListSubCallRecords(ctx, f.owner, f.computer, types.SubCallReport, 100)
	if err != nil || len(reports) != 10 {
		t.Fatalf("reports %d %v", len(reports), err)
	}
	byParent := map[string][]types.InvocationReceipt{}
	for _, r := range reports {
		a := r.SubCall.Invocation
		if a == nil || a.InvocationID == "" || a.ReportID != r.RecordID || a.MethodDigest == "" || a.OutputDigest == "" {
			t.Fatal(r.SubCall)
		}
		byParent[a.ParentInvocationID] = append(byParent[a.ParentInvocationID], *a)
	}
	second := byParent[out[0].InvocationID]
	if len(second) != 1 || len(byParent[second[0].InvocationID]) != 3 || !strings.Contains(second[0].Output, "cycle") || !strings.Contains(second[0].Output, "grant") {
		t.Fatalf("ancestry %+v", byParent)
	}
	n := p.calls.Load()
	f.rt.provider = nil
	batch, err := f.rt.ReplayInvocationBatch(ctx, f.owner, f.computer, out[2].ReportID)
	if err != nil || !reflect.DeepEqual(batch, out) {
		t.Fatal(batch, err)
	}
	for i, want := range out {
		if want.BatchID != out[0].BatchID || want.BatchIndex != i || want.BatchSize != len(out) || want.DeadlineUnixMs > p.deadline.UnixMilli() {
			t.Fatal(want)
		}
		got, err := f.rt.ReplayInvocation(ctx, f.owner, f.computer, want.ReportID)
		if err != nil || !reflect.DeepEqual(got, want) || p.calls.Load() != n {
			t.Fatalf("replay %+v / %+v %v", got, want, err)
		}
	}
}
func TestMethodCallDecomposition(t *testing.T) {
	f, ctx, p := methodFixture(t)
	r := callTest(t, f, ctx, `[{"objective":"decompose-test"}]`)[0]
	if !strings.Contains(r.Output, "leaf leaf") || p.calls.Load() != 4 {
		t.Fatalf("%+v calls=%d", r, p.calls.Load())
	}
}

func TestMethodCallTaintAndRefusals(t *testing.T) {
	f, ctx, p := methodFixture(t)
	out := callTest(t, f, ctx, `[{"objective":"attempt-Wake"},{"objective":"attempt-Cast"},{"objective":"attempt-WriteV2"},{"objective":"attempt-SaveMethod"},{"objective":"bad","requested_grants":["unknown"]},{"objective":"bad","role":"admin"}]`)
	for i, name := range []string{"Wake", "Cast", "WriteV2", "SaveMethod"} {
		if !strings.Contains(out[i].Output, "choir has no "+name) {
			t.Fatal(out[i])
		}
	}
	if out[4].Error == "" || out[5].Error == "" {
		t.Fatal(out)
	}
	nested := callTest(t, f, ctx, `[{"objective":"taint-test","role":"web"}]`)[0]
	if !strings.Contains(nested.Output, "owner_private") || !types.NewLabelSet(nested.Labels...).OwnerPrivate() {
		t.Fatal(nested)
	}
	n := p.calls.Load()
	blocked := callTest(t, f, ctx, `[{"objective":"private","requested_grants":["world.read"]}]`)[0]
	if !strings.Contains(blocked.Error, "owner_private") || p.calls.Load() != n || blocked.ReportID == "" {
		t.Fatal(blocked)
	}
}
func TestMethodInferInWorker(t *testing.T) {
	f, ctx, p := methodFixture(t)
	out := callTest(t, f, ctx, `[{"objective":"compose-infer","requested_grants":["method.infer"]},{"objective":"compose-infer","requested_grants":[]}]`)
	if !strings.Contains(out[0].Output, "true") || !strings.Contains(out[1].Output, "choir has no Infer") || p.calls.Load() != 5 {
		t.Fatal(out, p.calls.Load())
	}
}

func TestMethodInferReceipt(t *testing.T) {
	f, ctx, p := methodFixture(t)
	f.rt.taintRun(f.parent.RunID, researchTextureLabels)
	raw, err := f.rt.deskEgress(ctx, "research", f.parent, y.ActionInfer, json.RawMessage(`{"model_class":"cheap","prompt":"infer-test","schema":{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}}},"expect":{"p_success":0.7,"weight":0.5}}`))
	var r types.InvocationReceipt
	if err != nil || json.Unmarshal(raw, &r) != nil || r.Error != "" || r.Provider != "opencode-go" || r.ModelID != "iceman-contributor-free" || r.InputTokens != 21 || r.OutputTokens != 7 || r.CachedTokens != 10 || r.ShadowCostUnits <= 0 || !types.NewLabelSet(r.Labels...).OwnerPrivate() {
		t.Fatalf("%s %v", raw, err)
	}
	if c := f.record(t, r.CastID); c.PSuccess == nil || *c.PSuccess != .7 {
		t.Fatal(c)
	}
	if got := f.record(t, r.ReportID).SubCall.Invocation; !reflect.DeepEqual(*got, r) {
		t.Fatal(got)
	}
	n := p.calls.Load()
	for _, class := range []string{"garbage", "on_device"} {
		raw, err = f.rt.deskEgress(ctx, "research", f.parent, y.ActionInfer, json.RawMessage(fmt.Sprintf(`{"model_class":%q,"prompt":"infer-test"}`, class)))
		if err == nil && !strings.Contains(string(raw), `"error"`) || p.calls.Load() != n {
			t.Fatal(class, string(raw), err)
		}
	}
}
func TestMethodEvalPure(t *testing.T) {
	f, ctx, p := methodFixture(t)
	eval := func(ref string) types.InvocationReceipt {
		raw, err := f.rt.deskEgress(ctx, "research", f.parent, y.ActionEval, json.RawMessage(fmt.Sprintf(`{"method_ref":%q,"inputs":{"rows":[],"cutoff":1,"clock":1,"fingerprint":"abc"}}`, ref)))
		var r types.InvocationReceipt
		if err != nil || json.Unmarshal(raw, &r) != nil {
			t.Fatal(string(raw), err)
		}
		return r
	}
	for _, ref := range []string{"choir.Cast", "texture:doc@latest#read", "exact:bad#rank"} {
		if eval(ref).Error == "" {
			t.Fatal(ref)
		}
	}
	if os.Getenv("CHOIR_RANK_BINARY") == "" {
		t.Skip("requires the release Exact evaluator")
	}
	ref := "exact:" + deskprogram.Revision() + "#rank"
	a, b := eval(ref), eval(ref)
	if a.Error != "" || b.Error != "" || a.Output != "[]" || len(a.EvaluatorDigest) != 64 || a.CacheHit || !b.CacheHit || len(b.Grants) > 0 || a.Output != b.Output || p.calls.Load() != 0 {
		t.Fatal(a, b)
	}
}
func TestMethodWakeSelfOnly(t *testing.T) {
	f, ctx, p := methodFixture(t)
	req := json.RawMessage(`{"reason":"check again","basis":"page-3","after_seconds":60,"precommit":{"p_success":0.8,"weight":0.5}}`)
	raw, err := f.rt.deskEgress(ctx, "research", f.parent, y.ActionWake, req)
	var w y.WakeResult
	if err != nil || json.Unmarshal(raw, &w) != nil || w.RecordID == "" {
		t.Fatal(string(raw), err)
	}
	rec := f.record(t, w.RecordID)
	if rec.PSuccess == nil || *rec.PSuccess != 0.8 || rec.Weight == nil || *rec.Weight != 0.5 {
		t.Fatal(rec)
	}
	if f.rt.DeliverDeskWake(ctx, f.owner, f.computer, f.parent.AgentID, w.RecordID) == nil {
		t.Fatal("early delivery")
	}
	if _, err = f.rt.deskEgress(ctx, "research", f.parent, y.ActionWake, req); err == nil || !strings.Contains(err.Error(), "progress") {
		t.Fatal(err)
	}
	wakes, err := f.s.ListUnprojectedActorWakes(ctx)
	if err != nil || len(wakes) != 1 || wakes[0].TargetAgentID != f.parent.AgentID || time.Until(wakes[0].NotBefore) < 50*time.Second || p.calls.Load() != 0 {
		t.Fatal(wakes, err)
	}
}

func TestMethodCallCrashAndBatch(t *testing.T) {
	f, ctx, p := methodFixture(t)
	out := callTest(t, f, ctx, `[{"objective":"sync-test-a"},{"objective":"sync-test-b"}]`)
	if len(out) != 2 || out[0].Error != "" || out[1].Error != "" {
		t.Fatal(out)
	}
	f.rt.waitSubCallJudge()
	c := f.record(t, out[0].CastID)
	c.RecordID = types.SubCallCastRecordID("unfinished", 0)
	c.SubCall.Invocation.InvocationID = "lost"
	c.SubCall.Invocation.CastID = c.RecordID
	c.SubCall.FanOutID = "unfinished"
	if err := f.rt.appendSubCallRecord(ctx, f.owner, f.computer, c); err != nil {
		t.Fatal(err)
	}
	open, err := f.s.OpenInvocationCasts(ctx, f.owner, f.computer)
	if err != nil || len(open) != 1 || open[0].RecordID != c.RecordID {
		t.Fatal(open, err)
	}
	n := p.calls.Load()
	f.rt.sweepSubCalls(ctx, f.owner, f.computer, false)
	open, err = f.s.OpenInvocationCasts(ctx, f.owner, f.computer)
	if err != nil || len(open) != 0 {
		t.Fatal(open, err)
	}
	r, err := f.rt.ReplayInvocation(ctx, f.owner, f.computer, types.SubCallReportRecordID(c.RecordID))
	if err != nil || !r.Partial || r.InvocationID != "lost" || r.Error != types.ClosureReasonInterruptedByRestart || p.calls.Load() != n {
		t.Fatal(r, err)
	}
}

func TestMethodWakeDelivery(t *testing.T) {
	f, ctx, p := methodFixture(t)
	raw, err := f.rt.deskEgress(ctx, "research", f.parent, y.ActionWake, json.RawMessage(`{"reason":"continue","basis":{"page":1}}`))
	var w y.WakeResult
	if err != nil || json.Unmarshal(raw, &w) != nil {
		t.Fatal(string(raw), err)
	}
	head, err := f.s.InboxHead(ctx, f.owner, f.computer, f.parent.AgentID)
	if head != 0 || err != nil {
		t.Fatal(head, err)
	}
	if f.rt.DeliverDeskWake(ctx, f.owner, f.computer, "research:other", w.RecordID) == nil {
		t.Fatal("cross-inbox delivery")
	}
	for range 2 {
		if err := f.rt.DeliverDeskWake(ctx, f.owner, f.computer, f.parent.AgentID, w.RecordID); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := f.s.ListInboxRecords(ctx, f.owner, f.computer, f.parent.AgentID, 0, 1)
	if err != nil || len(rows) != 1 || rows[0].ParentID != w.RecordID || p.calls.Load() != 0 {
		t.Fatal(rows, err)
	}
}

func TestMethodInferSystem1Batch(t *testing.T) {
	f := newSystem1Fixture(t)
	defer f.rt.waitSubCallJudge()
	ctx := t.Context()
	e := f.exec("batch")
	p := y.InferRequest{ModelClass: "system1", Prompt: "compare", Questions: []y.System1Question{question("a", f.capture), question("b", f.capture)}}
	b, _ := json.Marshal(p)
	raw, err := f.rt.deskEgress(ctx, "research", e, y.ActionInfer, b)
	var r types.InvocationReceipt
	f.rt.waitSubCallJudge()
	if err != nil || json.Unmarshal(raw, &r) != nil || r.Error != "" || r.InputTokens != 500 || r.OutputTokens != 20 || !types.NewLabelSet(r.Labels...).OwnerPrivate() || f.judge.callCount() != 1 {
		t.Fatal(string(raw), err)
	}
}

func TestMethodEvalPinnedTexture(t *testing.T) {
	f, ctx, p := methodFixture(t)
	const doc = "method-source"
	trajectory := seedDurableTextureSubject(t, f.s, f.owner, doc)
	tr, err := f.s.GetLifecycleTrajectory(ctx, f.owner, f.computer, trajectory)
	if err != nil {
		t.Fatal(err)
	}
	rev := wm6StoryRevision("pinned", doc, "Methods")
	rev.AuthorKind, rev.AuthorLabel = types.AuthorUser, "method author"
	rev.Metadata = json.RawMessage(fmt.Sprintf(`{"choir_methods":{"rank":{"exact":"exact:%s#rank"},"effect":{"prompt":"choir.Cast()"},"fake":{"exact":"exact:%s#rank","grants":["world.read"]}}}`, deskprogram.Revision(), deskprogram.Revision()))
	req := types.CommitLifecycleArtifactHeadRequest{OwnerID: f.owner, ComputerID: f.computer, CommandID: "method-update", TrajectoryID: trajectory, ExpectedLifecycleVersion: tr.LifecycleVersion, ExpectedHeadRevisionID: "test-revision:" + f.owner + ":" + doc, Revision: rev}
	req.CommandDigest, err = store.ComputeCommitLifecycleArtifactHeadDigest(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.CommitLifecycleArtifactHead(ctx, req); err != nil {
		t.Fatal(err)
	}
	e := f.parent
	e.AgentID, e.Profile, e.Role = "texture:"+doc, "texture", "texture"
	for _, name := range []string{"effect", "fake", "rank"} {
		raw, err := f.rt.deskEgress(ctx, e.Role, e, y.ActionEval, json.RawMessage(fmt.Sprintf(`{"method_ref":"texture:method-source@pinned#%s","inputs":{"rows":[],"clock":1,"cutoff":1,"fingerprint":"x"}}`, name)))
		var r types.InvocationReceipt
		if err != nil || json.Unmarshal(raw, &r) != nil || r.Author != "method author" || p.calls.Load() != 0 {
			t.Fatal(name, string(raw), err)
		}
		if name == "rank" {
			if os.Getenv("CHOIR_RANK_BINARY") != "" && (r.Error != "" || r.Output != "[]") {
				t.Fatal(r)
			}
		} else if r.Error == "" {
			t.Fatal(r)
		}
	}
}

type inferCacheRecorder struct {
	provideriface.Provider
	request provideriface.ToolLoopRequest
}

func (p *inferCacheRecorder) CallWithTools(_ context.Context, req provideriface.ToolLoopRequest) (*provideriface.ToolLoopResponse, error) {
	p.request = req
	return &provideriface.ToolLoopResponse{Text: "true", StopReason: "end_turn"}, nil
}

func TestMethodInferPromptCacheKey(t *testing.T) {
	provider := &inferCacheRecorder{}
	rt := &Runtime{provider: provider}
	base := toolregistry.ExecutionContext{OwnerID: "private-owner", ComputerID: "private-computer", AgentID: "private-agent", RunRecord: &types.RunRecord{AgentID: "fallback-agent"}}
	key := func(e toolregistry.ExecutionContext, invocation, schema string) string {
		t.Helper()
		req := y.InferRequest{Prompt: "question " + invocation, Schema: json.RawMessage(schema)}
		if err := rt.inferMethod(context.Background(), e, provideriface.LLMSelection{}, req, &types.InvocationReceipt{InvocationID: invocation}); err != nil {
			t.Fatal(err)
		}
		got := provider.request.CacheKey
		agent := e.AgentID
		if agent == "" {
			agent = e.RunRecord.AgentID
		}
		want := toolregistry.PromptCacheKey("infer", strings.Join([]string{e.OwnerID, e.ComputerID, agent}, "\x00"), provider.request.System, nil)
		if got != want || strings.Contains(got, e.OwnerID) || strings.Contains(got, e.ComputerID) || strings.Contains(got, agent) {
			t.Fatalf("unexpected Infer cache key for %s", invocation)
		}
		return got
	}
	first := key(base, "one", "")
	if first != key(base, "two", "") {
		t.Error("invocation or user prompt changed the key")
	}
	for _, field := range []string{"owner", "computer", "agent", "fallback", "schema"} {
		e := base
		schema := ""
		switch field {
		case "owner":
			e.OwnerID += "-other"
		case "computer":
			e.ComputerID += "-other"
		case "agent":
			e.AgentID += "-other"
		case "fallback":
			e.AgentID = ""
		case "schema":
			schema = `{"type":"boolean"}`
		}
		if first == key(e, "one", schema) {
			t.Errorf("key failed to change with %s", field)
		}
	}
}
