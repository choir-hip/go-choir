package retirementplan_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/retentiondeps"
	"github.com/yusefmosiah/go-choir/internal/retirementplan"
	"github.com/yusefmosiah/go-choir/internal/storagelifecycle"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list, written before the implementation:
//   - an unknown, live or unsupported reader is ignored and retirement is
//     allowed;
//   - a shared block is retired while a live manifest still depends on it;
//   - an unknown baseline lifecycle is treated as declared;
//   - retirement planning mutates data or deletes rows/blocks;
//   - only a synthetic ledger is tested, never actual production-schema
//     content tables or the real lifecycle gate.

func declaredLifecycle(kind string) storagelifecycle.Lifecycle {
	return storagelifecycle.Lifecycle{
		Basis:             storagelifecycle.BasisDeclared,
		ScopeHome:         storagelifecycle.PhysicalGuestSQLite,
		Custodian:         "desk:texture",
		Restore:           "rebuildable",
		Retention:         storagelifecycle.RetentionWindow,
		ContentPlacement:  "guest_table",
		Schema:            kind + ".v1",
		QueryKeys:         []string{},
		Privacy:           storagelifecycle.PrivacyOwnerScoped,
		HotLookback:       storagelifecycle.LookbackWindow,
		HistoricalReaders: []string{},
		Dependencies:      []string{},
	}
}

func TestUnknownLiveUnsupportedReadersBlockRetirement(t *testing.T) {
	nodes := []retentiondeps.Node{{ID: "block:shared", Kind: "content_block"}}
	life := declaredLifecycle("test.kind")
	for _, state := range []retirementplan.ReaderState{
		retirementplan.ReaderUnknown, retirementplan.ReaderLive, retirementplan.ReaderUnsupported,
	} {
		t.Run(string(state), func(t *testing.T) {
			planner, err := retirementplan.NewPlanner(nodes)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := planner.Plan("test.kind", "block:shared", life, []retirementplan.Reader{
				{Name: "real.reader", Kind: "test.kind", State: state},
			})
			if err != nil {
				t.Fatal(err)
			}
			if plan.Allowed || len(plan.Reasons) == 0 {
				t.Fatalf("plan with %s reader = %+v", state, plan)
			}
			if planner.Ledger().Len() != 1 || len(planner.Ledger().Retired()) != 0 {
				t.Fatal("refused plan mutated the ledger")
			}
			if _, err := planner.Execute("test.kind", "block:shared", life, []retirementplan.Reader{
				{Name: "real.reader", Kind: "test.kind", State: state},
			}); err == nil {
				t.Fatalf("execute with %s reader succeeded", state)
			}
		})
	}
	// Unknown lifecycle inventory also blocks, even with a supported reader.
	unknownLife := life
	unknownLife.HistoricalReaders = []string{storagelifecycle.InventoryUnknown}
	unknownLife.Dependencies = []string{storagelifecycle.InventoryUnknown}
	planner, _ := retirementplan.NewPlanner(nodes)
	plan, err := planner.Plan("test.kind", "block:shared", unknownLife, []retirementplan.Reader{
		{Name: "real.reader", Kind: "test.kind", State: retirementplan.ReaderSupported},
	})
	if err != nil || plan.Allowed {
		t.Fatalf("unknown lifecycle plan allowed=%v err=%v reasons=%v", plan.Allowed, err, plan.Reasons)
	}
	// A caller-supplied supported state for an unaudited kind or reader is not
	// proof: the audited inventory fails closed and no ledger mark is made.
	plan, err = planner.Plan("test.kind", "block:shared", life, []retirementplan.Reader{
		{Name: "real.reader", Kind: "test.kind", State: retirementplan.ReaderSupported},
	})
	if err != nil || plan.Allowed {
		t.Fatalf("unproved supported plan allowed=%v err=%v reasons=%v", plan.Allowed, err, plan.Reasons)
	}
	plan, err = planner.Execute("test.kind", "block:shared", life, []retirementplan.Reader{
		{Name: "real.reader", Kind: "test.kind", State: retirementplan.ReaderSupported},
	})
	if err == nil || plan.Allowed || plan.ReceiptDigest != "" {
		t.Fatalf("unproved supported execute = %+v err=%v", plan, err)
	}
	if len(planner.Ledger().Retired()) != 0 {
		t.Fatal("unproved supported plan mutated the ledger")
	}
}

func loadRealLifecycle(t *testing.T, kind string) storagelifecycle.Lifecycle {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "evidence", "storage-lifecycle-baseline-2026-12-27.json"))
	if err != nil {
		t.Fatal(err)
	}
	var baseline storagelifecycle.Baseline
	if err := json.Unmarshal(raw, &baseline); err != nil {
		t.Fatal(err)
	}
	current, err := storagelifecycle.Derive()
	if err != nil {
		t.Fatal(err)
	}
	ev := storagelifecycle.Evaluate(current, baseline, storagelifecycle.Declarations())
	if !ev.OK {
		t.Fatalf("lifecycle gate failed: %+v", ev.Findings)
	}
	for _, k := range ev.Kinds {
		if k.Kind == kind {
			return k.Lifecycle
		}
	}
	t.Fatalf("kind %s not in evaluated lifecycle", kind)
	return storagelifecycle.Lifecycle{}
}

func planningDoc(texts []string) json.RawMessage {
	paras := make([]string, 0, len(texts))
	for i, text := range texts {
		paras = append(paras, fmt.Sprintf(`{"type":"paragraph","attrs":{"id":"p-%d"},"content":[{"type":"text","text":%q}]}`, i, text))
	}
	raw := `{"schema":"choir.texture_doc.v1","doc":{"type":"doc","attrs":{"id":"doc-root"},"content":[` + strings.Join(paras, ",") + `]}}`
	return json.RawMessage(raw)
}

func TestActualContentTablesAndLifecycleGateBlockRetirement(t *testing.T) {
	_ = objectgraph.SetModeForTest(objectgraph.WriterGateObserve)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := store.OpenFresh(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.EnableTextureContentSharing(ctx); err != nil {
		t.Fatal(err)
	}
	owner, docID := "owner-plan", "plan-doc"
	if err := s.CreateDocument(ctx, types.Document{DocID: docID, OwnerID: owner, Title: "Plan fixture"}); err != nil {
		t.Fatal(err)
	}
	shared := []string{
		strings.Repeat("Shared planning paragraph one. ", 40),
		strings.Repeat("Shared planning paragraph two. ", 40),
	}
	prev := ""
	for i, revID := range []string{"plan-rev-0", "plan-rev-1"} {
		texts := append(append([]string{}, shared...), fmt.Sprintf("Unique planning tail %d.", i))
		rev := types.Revision{
			RevisionID: revID, DocID: docID, OwnerID: owner,
			AuthorKind: types.AuthorAppAgent, AuthorLabel: "appagent",
			BodyDoc: planningDoc(texts), ParentRevisionID: prev,
		}
		if err := s.CreateRevision(ctx, rev); err != nil {
			t.Fatalf("create %s: %v", revID, err)
		}
		prev = revID
	}
	nodes, err := retirementplan.NodesFromContentStore(ctx, s.ReadDB(), owner, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) == 0 {
		t.Fatal("no content dependency nodes derived from actual content tables")
	}
	var manifests, blockWithTwo int
	for _, n := range nodes {
		switch n.Kind {
		case "content_manifest":
			manifests++
		case "content_block":
			if len(n.Deps) == 0 {
				// A block's dependents are computed by the ledger; count after.
			}
		}
	}
	planner, err := retirementplan.NewPlanner(nodes)
	if err != nil {
		t.Fatal(err)
	}
	var sharedBlock string
	for _, n := range nodes {
		if n.Kind != "content_block" {
			continue
		}
		if deps := planner.Ledger().Dependents(n.ID); len(deps) >= 2 {
			sharedBlock = n.ID
			blockWithTwo = len(deps)
			break
		}
	}
	if blockWithTwo < 2 {
		t.Fatalf("no shared block has two live manifest dependents: manifests=%d nodes=%d", manifests, len(nodes))
	}
	var manifestNode string
	for _, n := range nodes {
		if n.Kind == "content_manifest" {
			manifestNode = n.ID
			break
		}
	}
	if manifestNode == "" {
		t.Fatal("no manifest node derived")
	}
	blockLife := declaredLifecycle("choir.content_block")
	supported := []retirementplan.Reader{{Name: "content_block.reconstruct", State: retirementplan.ReaderSupported}}
	// A shared block with live manifests is refused even when its own reader is
	// marked supported in the plan input.
	plan, err := planner.Plan("choir.content_block", sharedBlock, blockLife, supported)
	if err != nil || plan.Allowed || len(plan.Decision.Dependents) < 2 {
		t.Fatalf("shared block plan = %+v err=%v", plan, err)
	}
	// Releasing the two live manifests still leaves the real audited
	// content_block readers (live + unknown) blocking retirement.
	for _, n := range nodes {
		if n.Kind == "content_manifest" {
			planner.Ledger().Release(n.ID)
		}
	}
	plan, err = planner.Plan("choir.content_block", sharedBlock, blockLife, nil)
	if err != nil || plan.Allowed {
		t.Fatalf("block with live audited readers allowed=%v err=%v", plan.Allowed, err)
	}
	// A caller cannot downgrade the audited live content-block reader to
	// supported; the unproved override is refused and the actual content rows
	// remain untouched.
	plan, err = planner.Plan("choir.content_block", sharedBlock, blockLife, []retirementplan.Reader{
		{Name: "content_block.reconstruct", Kind: "choir.content_block", State: retirementplan.ReaderSupported},
	})
	if err != nil || plan.Allowed {
		t.Fatalf("unproved content block plan allowed=%v err=%v reasons=%v", plan.Allowed, err, plan.Reasons)
	}
	plan, err = planner.Execute("choir.content_block", sharedBlock, blockLife, []retirementplan.Reader{
		{Name: "content_block.reconstruct", Kind: "choir.content_block", State: retirementplan.ReaderSupported},
	})
	if err == nil || plan.Allowed || plan.ReceiptDigest != "" {
		t.Fatalf("unproved logical content block retire = %+v err=%v", plan, err)
	}
	var blocks, manifestsRows int
	if err := s.ReadDB().QueryRow(`SELECT COUNT(*) FROM content_blocks`).Scan(&blocks); err != nil {
		t.Fatal(err)
	}
	if err := s.ReadDB().QueryRow(`SELECT COUNT(*) FROM content_manifests`).Scan(&manifestsRows); err != nil {
		t.Fatal(err)
	}
	if blocks == 0 || manifestsRows == 0 {
		t.Fatal("retirement planning deleted actual content rows")
	}

	// The real lifecycle gate for choir.texture_revision remains unclassified
	// with unknown readers and retain, so planning a manifest retirement is
	// refused by both lifecycle and readers.
	textureLife := loadRealLifecycle(t, "choir.texture_revision")
	texturePlanner, err := retirementplan.NewPlanner(nodes)
	if err != nil {
		t.Fatal(err)
	}
	plan, err = texturePlanner.Plan("choir.texture_revision", manifestNode, textureLife, nil)
	if err != nil || plan.Allowed {
		t.Fatalf("texture manifest retirement allowed=%v err=%v reasons=%v", plan.Allowed, err, plan.Reasons)
	}
	foundRetain, foundReader := false, false
	for _, reason := range plan.Reasons {
		if reason == "lifecycle_retention_retain" {
			foundRetain = true
		}
		if strings.HasPrefix(reason, "reader_live:") || strings.HasPrefix(reason, "reader_unknown:") || strings.HasPrefix(reason, "reader_unsupported:") {
			foundReader = true
		}
	}
	if !foundRetain || !foundReader {
		t.Fatalf("reasons missing retain or real reader hold: %v", plan.Reasons)
	}
	if len(texturePlanner.Ledger().Retired()) != 0 {
		t.Fatal("refused texture retirement mutated ledger")
	}
}

// No raw SQL reader may remain unsupported after the shared Texture body
// reader fixes; all three still read the hot store and block retirement.
func TestRawSQLSharedBodyReadersAreLiveAndStillBlockRetirement(t *testing.T) {
	want := []string{
		"storage.object_graph_witness",
		"storage.vocab_migration_and_residue_import",
		"storage.offline_measurement",
	}
	seen := map[string]retirementplan.Reader{}
	for _, r := range retirementplan.KnownReaders {
		seen[r.Name] = r
	}
	for _, name := range want {
		r, ok := seen[name]
		if !ok {
			t.Fatalf("audited reader %s missing", name)
		}
		if r.State != retirementplan.ReaderLive {
			t.Fatalf("reader %s state = %s, want live (it still reads the hot store and must block retirement): %s", name, r.State, r.Reason)
		}
	}
	life := declaredLifecycle("choir.texture_revision")
	planner, err := retirementplan.NewPlanner([]retentiondeps.Node{{ID: "rev:1", Kind: "choir.texture_revision"}})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := planner.Plan("choir.texture_revision", "rev:1", life, nil)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Allowed {
		t.Fatalf("plan allowed while live shared-body readers exist: %+v", plan)
	}
}

// Failure list, written before the consumer inventory binding:
//   - an unaudited kind or a caller-supplied "supported" override allows a
//     retirement plan without any audited proof;
//   - the real lifecycle source-run memory and run-memory retirement selection
//     consumers are absent from the audited reader inventory;
//   - the audited inventory is a mutable list a caller can replace or a list
//     that does not match actual hot-reader call sites;
//   - a logical allowed plan deletes content rows.
func TestRunMemoryConsumerInventoryBlocksRetirement(t *testing.T) {
	names := map[string]retirementplan.Reader{}
	for _, r := range retirementplan.KnownReaders {
		names[r.Name] = r
	}
	for _, want := range []struct {
		name  string
		state retirementplan.ReaderState
	}{
		{"run_memory.lifecycle_source", retirementplan.ReaderLive},
		{"run_memory.retirement_selection", retirementplan.ReaderLive},
		{"run_memory.carry", retirementplan.ReaderLive},
		{"run_memory.agent_cursor", retirementplan.ReaderLive},
		{"run_memory.inbox_cursor_cache", retirementplan.ReaderLive},
	} {
		r, ok := names[want.name]
		if !ok {
			t.Fatalf("missing audited run-memory reader %s", want.name)
		}
		if r.State != want.state {
			t.Fatalf("%s state = %s, want %s", want.name, r.State, want.state)
		}
		if len(r.Consumers) == 0 {
			t.Fatalf("%s has no real consumer call sites bound", want.name)
		}
	}
	life := declaredLifecycle("run_memory_entries")
	planner, err := retirementplan.NewPlanner([]retentiondeps.Node{{ID: "run:1", Kind: "run_memory_entries"}})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := planner.Plan("run_memory_entries", "run:1", life, nil)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Allowed {
		t.Fatalf("run-memory retirement allowed with live hot consumers: %+v", plan)
	}
	foundLifecycle, foundSelection := false, false
	for _, reason := range plan.Reasons {
		if reason == "reader_live:run_memory.lifecycle_source" {
			foundLifecycle = true
		}
		if reason == "reader_live:run_memory.retirement_selection" {
			foundSelection = true
		}
	}
	if !foundLifecycle || !foundSelection {
		t.Fatalf("plan reasons do not name lifecycle/selection holds: %v", plan.Reasons)
	}
	// A caller cannot downgrade an audited live reader to supported.
	overrides := []retirementplan.Reader{
		{Name: "run_memory.lifecycle_source", Kind: "run_memory_entries", State: retirementplan.ReaderSupported},
		{Name: "run_memory.retirement_selection", Kind: "run_memory_entries", State: retirementplan.ReaderSupported},
		{Name: "run_memory.carry", Kind: "run_memory_entries", State: retirementplan.ReaderSupported},
	}
	plan, err = planner.Plan("run_memory_entries", "run:1", life, overrides)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Allowed {
		t.Fatalf("unproved reader override allowed run-memory retirement: %+v", plan)
	}
}

func TestUnauditedKindAndUnprovedSupportOverrideBlock(t *testing.T) {
	planner, err := retirementplan.NewPlanner([]retentiondeps.Node{{ID: "n1", Kind: "test.unaudited"}})
	if err != nil {
		t.Fatal(err)
	}
	unaudited := declaredLifecycle("test.unaudited")
	plan, err := planner.Plan("test.unaudited", "n1", unaudited, []retirementplan.Reader{
		{Name: "made.up.reader", Kind: "test.unaudited", State: retirementplan.ReaderSupported},
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Allowed {
		t.Fatalf("unaudited kind with unproved supplied reader allowed: %+v", plan)
	}
	// On a real audited kind, a supported override of a live reader and a new
	// unproved supported reader both fail closed.
	planner, err = retirementplan.NewPlanner([]retentiondeps.Node{{ID: "rev:1", Kind: "choir.texture_revision"}})
	if err != nil {
		t.Fatal(err)
	}
	life := declaredLifecycle("choir.texture_revision")
	plan, err = planner.Plan("choir.texture_revision", "rev:1", life, []retirementplan.Reader{
		{Name: "texture.revision_read", Kind: "choir.texture_revision", State: retirementplan.ReaderSupported},
		{Name: "unproved.new.reader", Kind: "choir.texture_revision", State: retirementplan.ReaderSupported},
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Allowed {
		t.Fatalf("unproved supported override allowed texture revision retirement: %+v", plan)
	}
	if _, err := planner.Execute("choir.texture_revision", "rev:1", life, []retirementplan.Reader{
		{Name: "texture.revision_read", Kind: "choir.texture_revision", State: retirementplan.ReaderSupported},
	}); err == nil {
		t.Fatal("unproved supported override executed retirement")
	}
	if len(planner.Ledger().Retired()) != 0 {
		t.Fatal("refused plan mutated ledger")
	}
}

// TestPlanEvaluatedFromRealLifecycleAuthority checks that the planner can use
// the existing storagelifecycle evaluation directly: the real checked-in
// baseline and inventory pass the gate, and the actual texture revision
// lifecycle remains unclassified/retained with live audited readers, blocking
// retirement without any caller-fabricated lifecycle.
func TestPlanEvaluatedFromRealLifecycleAuthority(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "evidence", "storage-lifecycle-baseline-2026-12-27.json"))
	if err != nil {
		t.Fatal(err)
	}
	var baseline storagelifecycle.Baseline
	if err := json.Unmarshal(raw, &baseline); err != nil {
		t.Fatal(err)
	}
	current, err := storagelifecycle.Derive()
	if err != nil {
		t.Fatal(err)
	}
	ev := storagelifecycle.Evaluate(current, baseline, storagelifecycle.Declarations())
	if !ev.OK {
		t.Fatalf("real lifecycle gate failed: %+v", ev.Findings)
	}
	planner, err := retirementplan.NewPlanner([]retentiondeps.Node{{ID: "rev:1", Kind: "choir.texture_revision"}})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := planner.PlanEvaluated(ev, "choir.texture_revision", "rev:1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Allowed {
		t.Fatalf("real authority allowed texture revision retirement: %+v", plan)
	}
	foundRetain := false
	for _, reason := range plan.Reasons {
		if reason == "lifecycle_retention_retain" {
			foundRetain = true
		}
	}
	if !foundRetain {
		t.Fatalf("real authority reasons lack retain: %v", plan.Reasons)
	}
}
