package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/modelpolicy"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	y "github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

func TestMethodAdmissionRecursiveCall(t *testing.T) {
	f, ctx, _ := methodFixture(t)
	original := spawnDeskSessionWorker
	defer func() { spawnDeskSessionWorker = original }()
	// Two real cells hold their workers while asking for the third.
	// Simulate the exhausted slot with a busy session that cannot be freed.
	var starts atomic.Int32
	spawnDeskSessionWorker = func(cfg y.DeskSessionWorkerConfig) (*y.DeskSessionWorker, error) {
		if starts.Add(1) <= 2 {
			return original(cfg)
		}
		if !y.IsMethodAdmission(cfg.Context) {
			t.Error("lost nonblocking admission at spawn")
		}
		// Route the overflow back to a real busy ancestor. Every child has
		// the root run ID, so an ordinary reentrant lease would hang in Eval.
		parent := caller(cfg.Context).parent
		deskPools.mu.Lock()
		var occupied []*deskSessionWorkers
		for pool := range deskPools.pools {
			if pool.label == researchWebRole+":"+parent.id+"/" || pool.label == researchWebRole+":"+parent.parent.id+"/" {
				occupied = append(occupied, pool)
			}
		}
		deskPools.mu.Unlock()
		if len(occupied) != 2 {
			return nil, errors.New("missing ancestor workers")
		}
		wait, cancel := context.WithTimeout(cfg.Context, 2*time.Second)
		defer cancel()
		key := cfg.Session.ActivationID
		for _, pool := range occupied {
			pool.mu.Lock()
			s := pool.sessions[key]
			busy := s != nil && s.busyRun == key
			pool.mu.Unlock()
			if !busy {
				return nil, errors.New("ancestor worker was not busy")
			}
		}
		lease, err := occupied[0].acquire(wait, key, false, key, cfg)
		if err == nil {
			occupied[0].done(lease)
			return nil, errors.New("reentered busy ancestor")
		}
		return nil, err
	}
	r := callTest(t, f, ctx, `[{"objective":"slot-one"}]`)[0]
	if r.Error != "" || !strings.Contains(r.Output, "method admission") || starts.Load() != 3 {
		t.Fatal(r, starts.Load())
	}
	rows, err := f.s.ListSubCallRecords(ctx, f.owner, f.computer, types.SubCallReport, 10)
	if err != nil || len(rows) != 3 {
		t.Fatal(rows, err)
	}
	var refused int
	for _, rec := range rows {
		got := rec.SubCall.Invocation
		if got.Error != "" {
			refused++
			if !got.Partial || !strings.Contains(got.Error, "method admission") || got.ElapsedMs >= 500 {
				t.Fatal(got)
			}
		}
	}
	if refused != 1 {
		t.Fatal(refused)
	}
	if open, err := f.s.OpenInvocationCasts(ctx, f.owner, f.computer); err != nil || len(open) != 0 {
		t.Fatal(open, err)
	}
}

func TestMethodCorpusFirstAndPrivateDepths(t *testing.T) {
	f, ctx, _ := methodFixture(t)
	for _, label := range []string{"", "owner_private:texture", "owner_private:mail", "owner_private:files", "owner_private", "owner_private:capture-extra"} {
		e := f.parent
		e.RunID += ":" + label
		for _, a := range []y.BrokerAction{y.ActionReadCapture, y.ActionSearchWireCorpus} {
			labels, read := egressReadLabels(a, nil, json.RawMessage(`{"captures":[{"passage":"news"}]}`))
			if !read || !slices.Contains(labels, "owner_private:capture") {
				t.Fatal(a, labels)
			}
			f.rt.taintRun(e.RunID, labels)
		}
		f.rt.taintRun(e.RunID, types.NewLabelSet(label))
		nested := ctx
		for depth := 1; depth <= 2; depth++ {
			q := researchMethod(y.ResearchChild{Role: "web", Objective: "held"})
			r := types.InvocationReceipt{Kind: string(y.ActionCall), Role: researchWebRole, Labels: f.rt.runLabelSet(e.RunID).Strings()}
			err := f.rt.methodGrants(nested, e, "research", q, &r, nil)
			if (err != nil) != (label != "") || err == nil && !slices.Contains(r.Grants, "world.read") {
				t.Fatalf("%q depth %d grants %v %v", label, depth, r.Grants, err)
			}
			grants := inheritedGrants(nested, "research")
			nested = context.WithValue(nested, invocationKey{}, &invocation{parent: caller(nested), grants: grants})
			for _, a := range []y.BrokerAction{y.ActionRead, y.ActionSearchStart, y.ActionSearchWireCorpus} {
				if !y.MethodFrameAllowed(researchWebRole, 0, grants, a) {
					t.Fatal(a)
				}
				err := f.rt.checkInvocationRead(nested, e, a)
				if (err != nil) != (label != "" && a != y.ActionSearchWireCorpus) {
					t.Fatal(label, depth, a, err)
				}
			}
		}
		if label == "" {
			raw, err := f.rt.runResearchChildren(ctx, e, json.RawMessage(`{"children":[{"role":"web","objective":"legacy-cycle test"}]}`))
			if err != nil || !strings.Contains(string(raw), "cycle: identical") {
				t.Fatal(string(raw), err)
			}
		}
	}
}

func TestMethodModelPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.toml")
	if err := os.WriteFile(path, []byte(`# owner-edited
[defaults]
model = "pool:default"
[roles.research]
model = "pool:default"
[pools.cheap]
members = ["opencode-go/iceman-contributor-free"]
[pools.frontier]
members = ["opencode-go/deepseek-v4.1-flash"]
`), 0600); err != nil {
		t.Fatal(err)
	}
	rt := &Runtime{modelPolicy: modelpolicy.NewManager(modelpolicy.ManagerConfig{PolicyPath: path})}
	for class, want := range map[string]string{"cheap": "iceman-contributor-free", "frontier": "deepseek-v4.1-flash", "research": "", "chatgpt/gpt-6-luna": "", "pool:default": "", "on_device": "", "": ""} {
		sel, _, err := rt.methodSelection(t.Context(), researchLineage{selection: provideriface.LLMSelection{Provider: "invalid", Model: "unlisted"}}, methodRequest{MethodSpec: y.MethodSpec{ModelClass: class}}, "test")
		if want == "" && err == nil || want != "" && (err != nil || sel.Model != want) {
			t.Fatal(class, sel, err)
		}
	}
	f, ctx, p := methodFixture(t)
	if err := f.rt.inferMethod(ctx, f.parent, provideriface.LLMSelection{Provider: "on_device"}, y.InferRequest{ModelClass: "on_device"}, &types.InvocationReceipt{}); err == nil || p.calls.Load() != 0 {
		t.Fatal("on-device routed to generic provider", err)
	}
}

func TestMethodBoundsAndCycleIdentity(t *testing.T) {
	for _, bad := range []string{"{", "1 2", "NaN"} {
		if _, err := normalizedJSON([]byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
	for _, n := range []string{"1", "1.0", "1e0", "10e-1"} {
		got, err := normalizedJSON([]byte(`{"x":[` + n + `,9007199254740993]}`))
		if err != nil || got != `{"x":[1,9007199254740993]}` {
			t.Fatal(got, err)
		}
	}
	f, ctx, p := methodFixture(t)
	for _, spec := range []y.MethodSpec{{Objective: strings.Repeat("x", 32769)}, {Role: strings.Repeat("x", 33)}, {Model: strings.Repeat("x", 257)}, {ModelClass: strings.Repeat("x", 33)}, {RequestedGrants: []string{strings.Repeat("x", 257)}}} {
		if spec.Objective == "" {
			spec.Objective = "test"
		}
		raw, _ := json.Marshal(y.CallPayload{Calls: []y.MethodSpec{spec}})
		if _, err := f.rt.methodEgress(ctx, "research", f.parent, y.ActionCall, raw); err == nil || p.calls.Load() != 0 {
			t.Fatal("accepted oversized spec")
		}
	}
	if _, err := marshalMethodResults([]types.InvocationReceipt{{Output: strings.Repeat("<", y.MaxFramePayload/4)}}); err == nil {
		t.Fatal("unbounded serialized receipts")
	}
}

func TestMethodCloseStoredLabels(t *testing.T) {
	f, ctx, _ := methodFixture(t)
	original := runLabelsStrictRead
	defer func() { runLabelsStrictRead = original }()
	var reads atomic.Int32
	runLabelsStrictRead = func(context.Context, *store.Store, string, string, string) (types.LabelSet, error) {
		if reads.Add(1) == 1 {
			return nil, nil
		}
		return types.NewLabelSet("owner_private:files"), nil
	}
	r := callTest(t, f, ctx, `[{"objective":"leaf"}]`)[0]
	if r.Error != "" || !slices.Contains(r.Labels, "owner_private:files") {
		t.Fatal(r)
	}
	for _, action := range []y.BrokerAction{y.ActionCall, y.ActionInfer, y.ActionEval} {
		body, _ := json.Marshal(r)
		if action == y.ActionCall {
			body, _ = json.Marshal([]types.InvocationReceipt{r})
		}
		labels, ok := egressReadLabels(action, nil, body)
		if !ok || !slices.Contains(labels, "owner_private:files") {
			t.Fatal(action, labels)
		}
	}
	if _, ok := egressReadLabels(y.ActionWake, nil, nil); ok {
		t.Fatal("Wake read data")
	}
}

func TestMethodEvaluatorDigest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rank")
	for _, bad := range []string{"", "relative", path} {
		t.Setenv("CHOIR_RANK_BINARY", bad)
		if _, err := evaluatorDigest(); err == nil {
			t.Fatal(bad)
		}
	}
	for _, text := range []string{"version1", "replacement"} {
		if err := os.WriteFile(path, []byte(text), 0700); err != nil {
			t.Fatal(err)
		}
		if got, err := evaluatorDigest(); err != nil || got != digestText(text) {
			t.Fatal(got, err)
		}
	}
}

func TestDeskWakeInvalidDelivery(t *testing.T) {
	f, ctx, _ := methodFixture(t)
	id := DeskWakePrefix + digestText(f.parent.AgentID+"\x00"+`"test"`)
	if err := f.rt.DeliverDeskWake(ctx, f.owner, f.computer, f.parent.AgentID, id); !errors.Is(err, ErrInvalidDeskWake) {
		t.Fatal(err)
	}
	rec := types.CommitmentRecord{SchemaID: types.CommitmentRecordSchemaV1, RecordID: id, ComputerID: f.computer, Kind: types.CommitmentKindReport, Addressee: f.parent.AgentID, EmitterKind: types.CommitmentEmitterAgent, Discrepancy: types.DiscrepancyUnresolved, Provenance: types.CommitmentProvenance{AgentID: f.parent.AgentID, Desk: "research", CommittedAt: time.Now().UTC().Format(time.RFC3339Nano)}, Report: &types.CommitmentReport{StopReason: "self-continuation", Claims: []types.ReportClaim{{Text: `{"reason":"check","basis":"test","after_seconds":9223372036854775807}`}}}}
	if _, err := f.s.AppendCommitmentRecord(ctx, f.owner, f.computer, rec); err != nil {
		t.Fatal(err)
	}
	if err := f.rt.DeliverDeskWake(ctx, f.owner, f.computer, f.parent.AgentID, id); !errors.Is(err, ErrInvalidDeskWake) || !strings.Contains(err.Error(), "delay") {
		t.Fatal(err)
	}
}
