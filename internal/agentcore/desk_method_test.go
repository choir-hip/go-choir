package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/deskprogram"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	y "github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

func TestDeskMethodCompositionAndScope(t *testing.T) {
	f, ctx, p := methodFixture(t)
	d := deskmanifest.ResearchSubbeatInbox("sports")
	f.parent.AgentID = d
	ctx = toolregistry.WithExecutionContext(ctx, f.parent)
	save := func(ctx context.Context, payload string) (types.DeskMethod, error) {
		var m types.DeskMethod
		raw, err := f.rt.deskEgress(ctx, deskmanifest.ResearcherName(), f.parent, y.ActionSaveMethod, []byte(payload))
		if err == nil {
			err = json.Unmarshal(raw, &m)
		}
		return m, err
	}
	for _, bad := range []string{`{"name":"","prompt":"x"}`, `{"name":"bad@ref","prompt":"x"}`, `{"name":"x","prompt":" "}`, `{"name":"x","prompt":"x","author":"x"}`, `{"name":"x","prompt":"x","grants":["act.cast"]}`, `{"name":"x","exact":"unregistered"}`, fmt.Sprintf(`{"name":"x","exact":"exact:%s#rank","prompt":"x"}`, deskprogram.Revision()), fmt.Sprintf(`{"name":"x","prompt":%q}`, strings.Repeat("x", 65537))} {
		if _, err := save(ctx, bad); err == nil {
			t.Fatal("invalid save accepted")
		}
	}
	pure, err := save(ctx, fmt.Sprintf(`{"name":"rank","exact":"exact:%s#rank"}`, deskprogram.Revision()))
	if err != nil {
		t.Fatal(err)
	}
	var receipt types.InvocationReceipt
	if _, err := f.rt.resolveMethod(ctx, f.parent, deskmanifest.ResearcherName(), methodRequest{kind: y.ActionEval, MethodSpec: y.MethodSpec{MethodRef: pure.Ref()}}, &receipt); err != nil || receipt.MethodDigest != pure.Digest || receipt.Author != d {
		t.Fatal(receipt, err)
	}
	if _, err := f.rt.resolveMethod(ctx, f.parent, deskmanifest.ResearcherName(), methodRequest{kind: y.ActionCall, MethodSpec: y.MethodSpec{MethodRef: pure.Ref()}}, &receipt); err == nil {
		t.Fatal("pure method accepted by Call")
	}
	payload := `{"name":"helper","prompt":"compose-infer","grants":["method.infer"]}`
	nested := ctx
	for range 3 {
		nested = context.WithValue(nested, invocationKey{}, &invocation{parent: caller(nested), grants: []string{"method.call"}})
		if _, err := save(nested, payload); err == nil {
			t.Fatal("ephemeral save")
		}
	}
	helper, err := save(ctx, payload)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := save(ctx, payload); err == nil {
		t.Fatal("stale save")
	}
	pin := "method:" + d + "@" + helper.Digest + "#helper"
	p.helperRef = pin
	parent, err := save(ctx, `{"name":"compose","prompt":"nested-pin-test","grants":["method.call","method.infer"]}`)
	if err != nil {
		t.Fatal(err)
	}
	ref := "method:" + d + "@" + parent.Digest + "#compose"
	out := callTest(t, f, ctx, fmt.Sprintf(`[{"method_ref":%q,"objective":"outer"},{"method_ref":%q,"objective":"other"}]`, ref, pin))
	if out[0].MethodDigest != parent.Digest || out[0].Author != d || !strings.Contains(out[0].Output, "true") || !strings.Contains(out[1].Output, "true") {
		t.Fatal(out)
	}
	f.parent.AgentID = deskmanifest.ResearchSubbeatInbox("health")
	other := callTest(t, f, ctx, fmt.Sprintf(`[{"method_ref":%q,"objective":"other"},{"method_ref":%q,"objective":"bad","requested_grants":["world.read"]}]`, pin, pin))
	if other[0].Author != d || other[0].Error != "" || !strings.Contains(other[1].Error, "grant") {
		t.Fatal(other)
	}
	f.parent.AgentID = d
	web, err := save(ctx, `{"name":"web","prompt":"web task","grants":["world.read"]}`)
	if err != nil {
		t.Fatal(err)
	}
	webRef := "method:" + d + "@" + web.Digest + "#web"
	nested = ctx
	for range 2 {
		nested = context.WithValue(nested, invocationKey{}, &invocation{id: "ancestor", parent: caller(nested), grants: []string{"method.call", "world.read"}})
	}
	f.rt.taintRun(f.parent.RunID, captureReadLabels)
	webCall := fmt.Sprintf(`[{"method_ref":%q,"objective":"read","role":"web"}]`, webRef)
	if got := callTest(t, f, nested, webCall)[0]; got.Error != "" {
		t.Fatal(got)
	}
	f.rt.taintRun(f.parent.RunID, researchTextureLabels)
	if got := callTest(t, f, nested, webCall)[0]; !strings.Contains(got.Error, "owner_private") {
		t.Fatal(got)
	}
	f.rt.waitSubCallJudge()
	n := p.calls.Load()
	f.rt.provider = nil
	batch, err := f.rt.ReplayInvocationBatch(ctx, f.owner, f.computer, out[0].ReportID)
	if err != nil || !reflect.DeepEqual(batch, out) || n != p.calls.Load() {
		t.Fatal(batch, err)
	}
}

func TestSubbeatDeskMethodPinnedActivation(t *testing.T) {
	deskTestWorkerBin(t)
	rt, s := testRuntime(t)
	ctx := t.Context()
	o, c := "owner-method", rt.cfg.ComputerID
	rt.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
	a, err := rt.AssignSubbeatResearch(ctx, o, c, subbeatAssignmentForTest())
	if err != nil {
		t.Fatal(err)
	}
	first, err := rt.WakeRecordsInbox(ctx, o, c, a.Inbox)
	if err != nil || first == nil {
		t.Fatal(first, err)
	}
	seed, err := s.ReadDeskMethod(ctx, o, c, a.Inbox, "investigate", "")
	if err != nil || first.Metadata["method_digest"] != seed.Digest || !strings.Contains(first.Prompt, "choir.SaveMethod") {
		t.Fatal(seed, err, first.Metadata)
	}
	exec := toolregistry.ExecutionContext{RunID: first.RunID, OwnerID: o, ComputerID: c, Profile: first.AgentProfile, Role: first.AgentProfile, AgentID: a.Inbox, ChannelID: a.Inbox, RunRecord: first}
	workers := newDeskSessionWorkers()
	tool := newDeskGoEvalTool(rt, workers, first.AgentProfile)
	src := `import "choir"
m,e:=choir.ReadMethod("investigate")
v,err:=choir.SaveMethod("investigate",map[string]any{"previous":m.Digest,"prompt":"Investigate revision two","grants":[]string{"method.infer"}})
fmt.Println(v.Digest,e,err)`
	raw, _ := json.Marshal(map[string]any{"source": src})
	out, err := tool.Func(toolregistry.WithExecutionContext(ctx, exec), raw)
	workers.release(deskWorkerActivationID(exec))
	v2, readErr := s.ReadDeskMethod(ctx, o, c, a.Inbox, "investigate", "")
	if err != nil || readErr != nil || v2.Previous != seed.Digest || !strings.Contains(out, v2.Digest) {
		t.Fatal(out, err, readErr, v2)
	}
	first.State = types.RunCompleted
	first.UpdatedAt = time.Now().UTC()
	if err := s.UpdateRun(ctx, *first); err != nil {
		t.Fatal(err)
	}
	next, err := rt.WakeRecordsInbox(ctx, o, c, a.Inbox)
	if err != nil || next == nil || next.Metadata["method_digest"] != v2.Digest || !strings.Contains(next.Prompt, v2.Prompt) || strings.Contains(first.Prompt, v2.Prompt) {
		t.Fatal(next, err)
	}
	deadline := time.Now().Add(30 * time.Second)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	rt.provider = &methodProvider{deadline: deadline}
	exec.RunRecord = next
	exec.RunID = next.RunID
	raw, _ = json.Marshal(map[string]any{"source": `import "choir"
r,e:=choir.Infer(map[string]any{"prompt":"infer-test","model_class":"cheap"})
fmt.Println(r.ActivationMethodDigest,r.Output,r.Error,e)`})
	out, err = tool.Func(toolregistry.WithExecutionContext(ctx, exec), raw)
	workers.release(deskWorkerActivationID(exec))
	if err != nil || !strings.Contains(out, v2.Digest) || !strings.Contains(out, "true") {
		t.Fatal(out, err)
	}
}

func TestDeskMethodSystem1ActivationCeiling(t *testing.T) {
	f := newSystem1Fixture(t)
	defer f.rt.waitSubCallJudge()
	e := f.exec("activation")
	e.AgentID = deskmanifest.ResearchSubbeatInbox("courts")
	e.RunRecord = &types.RunRecord{RunID: e.RunID, AgentID: e.AgentID, Metadata: map[string]any{"method_digest": digestText("investigate"), "method_grants": "[]"}}
	p, _ := json.Marshal(y.System1Payload{Questions: []y.System1Question{question("a", f.capture), question("b", f.capture)}})
	ask := func() error {
		_, err := f.rt.deskEgress(t.Context(), deskmanifest.ResearcherName(), e, y.ActionSystem1, p)
		return err
	}
	if err := ask(); err == nil || !strings.Contains(err.Error(), "grant") || f.judge.callCount() != 0 {
		t.Fatal("activation ceiling ignored", err)
	}
	e.RunRecord.Metadata["method_grants"] = `["system1.call"]`
	if err := ask(); err != nil || f.judge.callCount() != 1 {
		t.Fatal("batched System1", err)
	}
}
