package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/apppackage"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// MA3.8 and MA3.9, end to end through the reducer and the host's egress.
//
// Failure modes the tests hold (written before the code):
//   - a cell supplies a writer: the intent has no field for one, and the
//     writer is the run record's desk, so a desk naming another package's kind,
//     a built-in kind or an unregistered kind is refused;
//   - a built-in desk puts a package object;
//   - a body breaks the kind's schema or the size bound, or an id is malformed;
//   - a Put replaces nothing it should not, a Retract leaves the object readable;
//   - a desk reads another package's objects through Get or List;
//   - a desk past its object quota, its storage quota or its write rate is
//     committed anyway (the whole cell must stay uncommitted);
//   - a desk wakes past its wake rate;
//   - a manifest whose schedules wake the desk past the bound installs.

const (
	objNote   = "choir.app.p2btest.note"
	objLedger = "choir.app.p2btest.ledger"
)

func registerObjectsPackage(t *testing.T) {
	t.Helper()
	raw, err := os.ReadFile("../apppackage/testdata/p2btest.choir-package.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := apppackage.ParseManifest(raw, apppackage.OriginFirstParty)
	if err != nil {
		t.Fatal(err)
	}
	if err := apppackage.RegisterManifest(m); err != nil {
		t.Fatal(err)
	}
	for slug, uid := range map[string]uint32{"p2btest": 62961, "otherpkg": 62962} {
		if _, ok := deskmanifest.Lookup("app:" + slug); ok {
			continue
		}
		d, err := deskmanifest.NewAppDesk(deskmanifest.AppDeskSpec{
			Name: "app:" + slug, Verbs: []string{"Get", "List", "Done"},
			Taint: deskmanifest.TaintUntrustedInput, UID: uid, WorkerMaxBytes: 64 << 20,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := deskmanifest.RegisterApp(d); err != nil {
			t.Fatal(err)
		}
		slug := slug
		t.Cleanup(func() { _ = deskmanifest.RetireApp("app:" + slug) })
	}
}

func objectReduction(rt *Runtime, role, owner string) (*rlmCallReduction, context.Context) {
	run := types.RunRecord{RunID: "run-obj-" + role, AgentID: "agent-" + role, AgentProfile: role, OwnerID: owner, ComputerID: "autoputer-test"}
	scope := ReductionScope{
		FromAgentID: run.AgentID, DeskAgentID: run.AgentID, FromRole: role, ChannelID: run.AgentID,
		RunID: run.RunID, OwnerID: owner, ComputerID: run.ComputerID, CellID: "cell-1",
	}
	ctx := toolregistry.WithExecutionContext(context.Background(), toolregistry.ExecutionContext{
		RunID: run.RunID, AgentID: run.AgentID, OwnerID: owner, ComputerID: run.ComputerID, RunRecord: &run, Profile: role, Role: role,
	})
	return &rlmCallReduction{active: true, mb: rt, st: rt.store, ledger: rt.store, scope: scope, rec: &run}, ctx
}

func seedPackageObject(t *testing.T, rt *Runtime, role, owner, kind, id, body string, labels []string) {
	t.Helper()
	writer, ok := objectgraph.DeskWriter(role)
	if !ok {
		t.Fatalf("no writer for %s", role)
	}
	ctx := objectgraph.WithWriter(objectgraph.WithReader(context.Background(), writer), writer)
	if _, err := rt.store.PutDeskObject(ctx, writer, objectgraph.ObjectKind(kind), owner, id, json.RawMessage(body), 1, "seed-run", labels); err != nil {
		t.Fatalf("seedPackageObject(%s, %s): %v", kind, id, err)
	}
}

func deskCall(t *testing.T, rt *Runtime, role, owner string, action yaegikernel.BrokerAction, payload any) (json.RawMessage, error) {
	t.Helper()
	raw, _ := json.Marshal(payload)
	exec := toolregistry.ExecutionContext{RunID: "run-call", OwnerID: owner, ComputerID: "autoputer-test", AgentID: "agent-call"}
	return rt.deskEgress(context.Background(), role, exec, action, raw)
}

func TestPackageDeskGetsAndListsItsOwnObjectsAndRefusesRetiredWrites(t *testing.T) {
	registerObjectsPackage(t)
	rt, _ := testRuntime(t)
	seedPackageObject(t, rt, "app:p2btest", "owner-objs", objNote, "n1", `{"title":"first","priority":2}`, []string{types.OwnerPrivateLabel("capture")})
	seedPackageObject(t, rt, "app:p2btest", "owner-objs", objNote, "n2", `{"title":"second","priority":3,"tags":["x"]}`, nil)

	raw, err := deskCall(t, rt, "app:p2btest", "owner-objs", yaegikernel.ActionObjectGet, yaegikernel.ObjectGetPayload{Kind: objNote, ID: "n1"})
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	var got struct {
		ID            string          `json:"id"`
		Body          json.RawMessage `json:"body"`
		SchemaVersion int             `json:"schema_version"`
		Labels        []string        `json:"labels"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != "n1" || got.SchemaVersion != 1 || !strings.Contains(string(got.Body), `"first"`) {
		t.Fatalf("Get = %s", raw)
	}
	if len(got.Labels) != 1 || got.Labels[0] != types.OwnerPrivateLabel("capture") {
		t.Fatalf("the object lost the writing run's labels: %v", got.Labels)
	}

	// The object was written as the package's desk.
	obj, err := rt.store.GetPackageObject(objectgraph.WithReader(context.Background(), objectgraph.WriterOwner), objNote, "owner-objs", "n1")
	if err != nil || obj.SchemaVersion != 1 {
		t.Fatalf("stored object = %+v, %v", obj, err)
	}

	list, err := deskCall(t, rt, "app:p2btest", "owner-objs", yaegikernel.ActionObjectList, yaegikernel.ObjectListPayload{Kind: objNote})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var page struct {
		Objects []struct{ ID string } `json:"objects"`
	}
	_ = json.Unmarshal(list, &page)
	if len(page.Objects) != 2 {
		t.Fatalf("List = %s", list)
	}

	// WM2: generic Put and Retract cell intents are retired and refused.
	r, ctx := objectReduction(rt, "app:p2btest", "owner-objs")
	for _, retired := range []yaegikernel.StagedIntent{
		{LocalID: "t3", Kind: "object_put", Body: `{"title":"retired","priority":1}`},
		{LocalID: "t4", Kind: "object_retract"},
	} {
		if err := r.commit(ctx, []yaegikernel.StagedIntent{retired}); err == nil {
			t.Fatalf("retired intent %q committed unexpectedly", retired.Kind)
		}
	}
	if _, err := rt.store.GetPackageObject(objectgraph.WithReader(context.Background(), objectgraph.WriterOwner), objNote, "owner-objs", "n3"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("retired object_put left an object: %v", err)
	}
}

// A cell cannot supply a writer: the intent decodes with no such field, retired
// object_put intents are refused, and the store refuses a writer that is not
// the kind's even when the reducer is bypassed.
func TestACellCannotSupplyTheWriter(t *testing.T) {
	registerObjectsPackage(t)
	rt, _ := testRuntime(t)
	var in yaegikernel.StagedIntent
	raw := `{"local_id":"x","kind":"object_put","object_kind":"` + objNote + `","object_id":"n9","body":"{\"title\":\"a\",\"priority\":1}","writer":"desk:management","desk":"management"}`
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatal(err)
	}
	r, ctx := objectReduction(rt, "app:otherpkg", "owner-writer")
	if err := r.commit(ctx, []yaegikernel.StagedIntent{in}); err == nil {
		t.Fatal("another package's desk wrote a kind it does not own")
	}
	_, err := rt.store.PutDeskObject(ctx, objectgraph.WriterManagement, objNote, "owner-writer", "n9", json.RawMessage(`{"title":"a","priority":1}`), 1, "", nil)
	if !errors.Is(err, objectgraph.ErrWrongWriter) {
		t.Fatalf("store accepted a wrong writer: %v", err)
	}
}

func TestADeskReadsOnlyItsOwnPackagesObjects(t *testing.T) {
	registerObjectsPackage(t)
	rt, _ := testRuntime(t)
	seedPackageObject(t, rt, "app:p2btest", "owner-read", objNote, "n1", `{"title":"a","priority":1}`, []string{types.OwnerPrivateLabel("capture")})
	if _, err := deskCall(t, rt, "app:otherpkg", "owner-read", yaegikernel.ActionObjectGet, yaegikernel.ObjectGetPayload{Kind: objNote, ID: "n1"}); err == nil {
		t.Fatal("another package's desk read the object")
	}
	if _, err := deskCall(t, rt, "app:otherpkg", "owner-read", yaegikernel.ActionObjectList, yaegikernel.ObjectListPayload{Kind: objNote}); err == nil {
		t.Fatal("another package's desk listed the kind")
	}
	if _, err := deskCall(t, rt, agentprofile.Management, "owner-read", yaegikernel.ActionObjectGet, yaegikernel.ObjectGetPayload{Kind: objNote, ID: "n1"}); err == nil {
		t.Fatal("a built-in desk read a package object")
	}
	if _, err := deskCall(t, rt, "app:p2btest", "owner-read", yaegikernel.ActionObjectGet, yaegikernel.ObjectGetPayload{Kind: "choir.texture_document", ID: "n1"}); err == nil {
		t.Fatal("a package desk read a built-in kind through Get")
	}
	// The object is the owner's: another owner's desk finds nothing.
	if _, err := deskCall(t, rt, "app:p2btest", "owner-other", yaegikernel.ActionObjectGet, yaegikernel.ObjectGetPayload{Kind: objNote, ID: "n1"}); err == nil {
		t.Fatal("a desk read another owner's object")
	}
	// The read taints the run with the owner's package data.
	raw, _ := deskCall(t, rt, "app:p2btest", "owner-read", yaegikernel.ActionObjectGet, yaegikernel.ObjectGetPayload{Kind: objNote, ID: "n1"})
	labels, ok := egressReadLabels(yaegikernel.ActionObjectGet, nil, raw)
	if !ok || !labels.Has(types.OwnerPrivateLabel("app_object")) || !labels.Has(types.OwnerPrivateLabel("capture")) {
		t.Fatalf("read labels = %v, %v", labels, ok)
	}
}

func TestADeskPastItsWakeRateIsRefused(t *testing.T) {
	registerObjectsPackage(t)
	rt, _ := testRuntime(t)
	rt.deskLimits = deskLimits{WakesPerHour: 3}
	now := time.Now()
	for i := 0; i < 3; i++ {
		if err := rt.admitDeskWake("app:p2btest", now); err != nil {
			t.Fatalf("wake %d: %v", i, err)
		}
	}
	if err := rt.admitDeskWake("app:p2btest", now); !errors.Is(err, ErrDeskWakeRate) {
		t.Fatalf("a fourth wake: %v", err)
	}
	// Another desk and a built-in desk are not counted against it.
	if err := rt.admitDeskWake("app:otherpkg", now); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		if err := rt.admitDeskWake(agentprofile.Management, now); err != nil {
			t.Fatalf("a built-in desk was bounded: %v", err)
		}
	}
	// The window rolls.
	if err := rt.admitDeskWake("app:p2btest", now.Add(deskRateWindowSpan+time.Minute)); err != nil {
		t.Fatalf("after the hour: %v", err)
	}
}
