package retirementplan

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/retentiondeps"
	"github.com/yusefmosiah/go-choir/internal/storagelifecycle"
)

var auditedHotSymbols = map[string]bool{
	"ListEventsAfter":              true,
	"ListEventsByOwner":            true,
	"ListEventsByOwnerAfter":       true,
	"ListEventsByTrajectory":       true,
	"ListRunEventsOfKind":          true,
	"ListRunEvents":                true,
	"ListOwnerEventsNewest":        true,
	"ListOwnerEventsAfter":         true,
	"ListTrajectoryEvents":         true,
	"ListRunMemoryEntries":         true,
	"ListRunMemoryEntriesForAgent": true,
	"MaxInboxCursorForAgent":       true,
	"LatestActorRunMemoryEntries":  true,
	"carryCandidates":              true,
	"selectRunMemoryPlan":          true,
}

// TestAuditedConsumerInventoryMatchesRealCallSites binds the retirement
// planner's reader inventory to the real production call sites. A new direct
// hot-reader call must be assigned to an audited reader hold (fail closed)
// and a stale inventory entry fails too.
func TestAuditedConsumerInventoryMatchesRealCallSites(t *testing.T) {
	expected := map[string]string{}
	for _, r := range auditedReaders {
		for _, consumer := range r.Consumers {
			_, symbol, ok := splitConsumer(consumer)
			if !ok || !auditedHotSymbols[symbol] {
				continue
			}
			if prev, dup := expected[consumer]; dup && prev != r.Name {
				t.Fatalf("consumer %q bound to both %s and %s", consumer, prev, r.Name)
			}
			expected[consumer] = r.Name
		}
	}
	found := map[string]bool{}
	root := filepath.Join("..", "..")
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if name := d.Name(); name == "vendor" || name == "testdata" || name == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			fset := token.NewFileSet()
			file, perr := parser.ParseFile(fset, path, nil, 0)
			if perr != nil {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || !auditedHotSymbols[sel.Sel.Name] {
					return true
				}
				found[rel+" "+sel.Sel.Name] = true
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	var unclassified, stale []string
	for key := range found {
		if _, ok := expected[key]; !ok {
			unclassified = append(unclassified, key)
		}
	}
	for key := range expected {
		if !found[key] {
			stale = append(stale, key)
		}
	}
	sort.Strings(unclassified)
	sort.Strings(stale)
	if len(unclassified) > 0 {
		t.Fatalf("hot-reader call sites missing from audited consumer inventory: %v", unclassified)
	}
	if len(stale) > 0 {
		t.Fatalf("audited consumer inventory names call sites that no longer exist: %v", stale)
	}
}

func TestAuditedConsumersExistInSource(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, r := range auditedReaders {
		if len(r.Consumers) == 0 {
			if r.State != ReaderUnknown {
				t.Errorf("reader %s is %s with no bound consumer call sites", r.Name, r.State)
			}
			continue
		}
		seen := map[string]bool{}
		for _, consumer := range r.Consumers {
			path, symbol, ok := splitConsumer(consumer)
			if !ok {
				t.Errorf("reader %s has malformed consumer %q", r.Name, consumer)
				continue
			}
			if seen[consumer] {
				t.Errorf("reader %s repeats consumer %q", r.Name, consumer)
			}
			seen[consumer] = true
			raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
			if err != nil {
				t.Errorf("reader %s consumer path %s: %v", r.Name, path, err)
				continue
			}
			if !strings.Contains(string(raw), symbol) {
				t.Errorf("reader %s consumer %s does not name symbol %q", r.Name, path, symbol)
			}
		}
	}
}

func splitConsumer(consumer string) (path, symbol string, ok bool) {
	i := strings.LastIndex(consumer, " ")
	if i <= 0 || i == len(consumer)-1 {
		return "", "", false
	}
	return consumer[:i], consumer[i+1:], true
}

func TestAllowedPlanRequiresAuditedSupportedInventoryAndDeletesNothing(t *testing.T) {
	planner, err := NewPlanner([]retentiondeps.Node{{ID: "n1", Kind: "test.proven"}})
	if err != nil {
		t.Fatal(err)
	}
	life := storagelifecycle.Lifecycle{
		Basis: storagelifecycle.BasisDeclared, ScopeHome: storagelifecycle.PhysicalGuestSQLite,
		Custodian: "desk:texture", Restore: "rebuildable", Retention: storagelifecycle.RetentionWindow,
		ContentPlacement: "guest_table", Schema: "test.proven.v1", QueryKeys: []string{},
		Privacy: storagelifecycle.PrivacyOwnerScoped, HotLookback: storagelifecycle.LookbackWindow,
		HistoricalReaders: []string{}, Dependencies: []string{},
	}
	// The production inventory has no test kind: it fails closed.
	if plan, err := planner.Plan("test.proven", "n1", life, nil); err != nil || plan.Allowed {
		t.Fatalf("unaudited plan allowed=%v err=%v reasons=%v", plan.Allowed, err, plan.Reasons)
	}
	// An explicit audited supported inventory can allow only a logical ledger
	// receipt; the test proves the Execute branch without weakening production
	// inventory.
	inventory := []Reader{{Name: "proven.reader", Kind: "test.proven", State: ReaderSupported}}
	// A proof for another kind cannot authorize this reader here.
	for _, via := range []string{"caller", "lifecycle"} {
		t.Run(via, func(t *testing.T) {
			foreign := Reader{Name: "other.reader", Kind: "other.kind", State: ReaderSupported}
			inv := append([]Reader{foreign}, inventory...)
			current := life
			var readers []Reader
			if via == "caller" {
				readers = []Reader{{Name: foreign.Name, State: ReaderSupported}}
				inv[0].State = ReaderLive
			} else {
				current.HistoricalReaders = []string{foreign.Name}
			}
			got, err := planner.planWithInventory("test.proven", "n1", current, readers, inv)
			if err != nil || got.Allowed {
				t.Fatalf("cross-kind support allowed=%v err=%v", got.Allowed, err)
			}
			for _, hold := range got.ReaderHolds {
				if hold.Name == foreign.Name && hold.State == ReaderUnknown {
					return
				}
			}
			t.Fatalf("missing unknown reader hold: %+v", got.ReaderHolds)
		})
	}
	plan, err := planner.executeWithInventory("test.proven", "n1", life, nil, inventory)
	if err != nil || !plan.Allowed || plan.ReceiptDigest == "" {
		t.Fatalf("proven execute = %+v err=%v", plan, err)
	}
	if len(planner.Ledger().Retired()) != 1 {
		t.Fatalf("logical retirement receipt missing: %v", planner.Ledger().Retired())
	}
}

func TestPlanEvaluatedRefusesInvalidOrMissingKinds(t *testing.T) {
	planner, err := NewPlanner([]retentiondeps.Node{{ID: "rev:1", Kind: "choir.texture_revision"}})
	if err != nil {
		t.Fatal(err)
	}
	life := storagelifecycle.Lifecycle{Basis: storagelifecycle.BasisDeclared}
	ev := storagelifecycle.Evaluation{OK: false, Kinds: []storagelifecycle.Evaluated{{Kind: "choir.texture_revision", Lifecycle: life}}}
	if plan, err := planner.PlanEvaluated(ev, "choir.texture_revision", "rev:1", nil); err != nil || plan.Allowed || len(plan.Reasons) == 0 {
		t.Fatalf("invalid evaluation plan = %+v err=%v", plan, err)
	}
	ev = storagelifecycle.Evaluation{OK: true, Kinds: nil}
	if plan, err := planner.PlanEvaluated(ev, "choir.texture_revision", "rev:1", nil); err != nil || plan.Allowed || len(plan.Reasons) == 0 {
		t.Fatalf("missing evaluated kind plan = %+v err=%v", plan, err)
	}
}
