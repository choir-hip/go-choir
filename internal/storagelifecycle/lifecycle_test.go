package storagelifecycle

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"

	"reflect"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/types"
)

const baselineFile = "../../docs/evidence/storage-lifecycle-baseline-2026-12-27.json"

func loadBaseline(t *testing.T) Baseline {
	t.Helper()
	raw, err := os.ReadFile(baselineFile)
	if err != nil {
		t.Fatalf("read %s: %v", baselineFile, err)
	}
	var b Baseline
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func fixtureEntry(family, kind string) BaselineEntry {
	e := BaselineEntry{
		Kind:      kind,
		Family:    family,
		Source:    "fixture",
		QueryKeys: []string{},
	}
	if family == FamilyObject {
		e.Custodian = "system:kernel"
	}
	return e
}

func fixtureBaseline(entries ...BaselineEntry) Baseline {
	out := Baseline{Version: BaselineVersion}
	for _, e := range entries {
		e.QueryKeys = copySorted(e.QueryKeys)
		e.Lifecycle = unclassifiedLifecycle(e)
		out.Entries = append(out.Entries, e)
	}
	return out
}

func validDeclaration(e BaselineEntry) Declaration {
	d := Declaration{
		Kind:              e.Kind,
		Family:            e.Family,
		ScopeHome:         "guest_sqlite",
		Custodian:         e.Custodian,
		Restore:           "included",
		Retention:         RetentionRetain,
		ContentPlacement:  "guest_table",
		Schema:            e.Schema,
		QueryKeys:         append([]string{}, e.QueryKeys...),
		Privacy:           PrivacyOwnerScoped,
		HotLookback:       LookbackWindow,
		HistoricalReaders: []string{"reader:run_events_api"},
		Dependencies:      []string{},
	}
	if d.Custodian == "" {
		d.Custodian = "system:kernel"
	}
	if d.Schema == "" {
		d.Schema = "choir.fixture@1"
	}
	if e.Family == FamilyEvent {
		d.Retention = e.EventRetention
		if d.Retention == "" {
			d.Retention = string(types.RetentionDeferred)
		}
	}
	return d
}

func hasFinding(ev Evaluation, code string) bool {
	for _, f := range ev.Findings {
		if f.Code == code {
			return true
		}
	}
	return false
}

func TestDeriveBaselineFromRegistrationsAndManifests(t *testing.T) {
	current, err := Derive()
	if err != nil {
		t.Fatal(err)
	}
	if current.Version != BaselineVersion {
		t.Fatalf("version = %d", current.Version)
	}
	objects, events := 0, 0
	seen := map[string]bool{}
	var sawAutoradio, sawDistribution, sawDerivedKey bool
	for _, e := range current.Entries {
		k := key(e.Family, e.Kind)
		if seen[k] {
			t.Fatalf("duplicate derived kind %s", k)
		}
		seen[k] = true
		switch e.Family {
		case FamilyObject:
			objects++
			if e.Custodian == "" {
				t.Errorf("object kind %s has no derived custodian", e.Kind)
			}
		case FamilyEvent:
			events++
			d := types.RetentionOf(types.EventKind(e.Kind))
			if e.EventRetention != string(d.Class) || d.Reason == "" || d.Reason == "no decision recorded" {
				t.Errorf("event kind %s retention %q, decision %+v", e.Kind, e.EventRetention, d)
			}
		default:
			t.Errorf("unknown family %q", e.Family)
		}
		if e.Kind == "choir.app.autoradio.run_sheet" && e.Custodian == "desk:autoradio" {
			sawAutoradio = true
		}
		if e.Kind == "choir.app.distribution.draft" && e.Custodian == "desk:distribution" {
			sawDistribution = true
		}
		if e.Kind == "choir.run" && reflect.DeepEqual(e.QueryKeys, []string{"run.agent_id"}) {
			sawDerivedKey = true
		}
	}
	if objects < 90 || events < 40 {
		t.Fatalf("derived only %d object and %d event kinds; parser/derivation is incomplete", objects, events)
	}
	if !sawAutoradio || !sawDistribution || !sawDerivedKey {
		t.Fatalf("package manifests or derived keys missing: autoradio=%v distribution=%v derivedKey=%v", sawAutoradio, sawDistribution, sawDerivedKey)
	}
}

// This is the historic exemption set. Regenerating it from the candidate
// would silently classify every addition as a pre-existing kind.
func TestFrozenBaseline(t *testing.T) {
	raw, err := os.ReadFile(baselineFile)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != "b840f2e43c0baae636e55022afe79491efeef271139f0b820ee0f0254696dbed" {
		t.Fatal("the December 27 inventory is frozen; declare changes in declarations.go")
	}
}

func TestCurrentBaselinePassesGateWithUnclassifiedRetain(t *testing.T) {
	current, err := Derive()
	if err != nil {
		t.Fatal(err)
	}
	base := loadBaseline(t)
	ev := Evaluate(current, base, Declarations())
	if !ev.OK {
		t.Fatalf("current baseline failed its gate: %+v", ev.Findings)
	}
	for _, k := range ev.Kinds {
		switch k.Status {
		case StatusDeclared, StatusNewDeclared, StatusChangedDeclared:
			continue
		case StatusBaseline:
		default:
			t.Fatalf("%s/%s status %s, want baseline_unclassified", k.Family, k.Kind, k.Status)
		}
		if k.Lifecycle.Basis != BasisBaseline || k.Lifecycle.ScopeHome != Unclassified || k.Lifecycle.Restore != Unclassified || k.Lifecycle.ContentPlacement != Unclassified {
			t.Fatalf("%s/%s unclassified lifecycle = %+v", k.Family, k.Kind, k.Lifecycle)
		}
		if k.Lifecycle.Privacy != InventoryUnknown || k.Lifecycle.HotLookback != InventoryUnknown ||
			!reflect.DeepEqual(k.Lifecycle.HistoricalReaders, []string{InventoryUnknown}) ||
			!reflect.DeepEqual(k.Lifecycle.Dependencies, []string{InventoryUnknown}) {
			t.Fatalf("%s/%s inventory defaults = %+v", k.Family, k.Kind, k.Lifecycle)
		}
		if k.Family == FamilyObject && k.Lifecycle.Retention != RetentionRetain {
			t.Fatalf("unclassified object kind %s retention %q, want retain", k.Kind, k.Lifecycle.Retention)
		}
		if k.Family == FamilyEvent && k.Lifecycle.Retention != string(types.RetentionOf(types.EventKind(k.Kind)).Class) {
			t.Fatalf("event kind %s retention %q does not reuse event_retention", k.Kind, k.Lifecycle.Retention)
		}
	}
}

func TestNoOpEvaluationIsStable(t *testing.T) {
	cur := fixtureBaseline(fixtureEntry(FamilyObject, "choir.existing"))
	ev1 := Evaluate(cur, cur, nil)
	ev2 := Evaluate(cur, cur, nil)
	if !ev1.OK || len(ev1.Findings) != 0 {
		t.Fatalf("unchanged baseline was not a no-op: %+v", ev1.Findings)
	}
	if !reflect.DeepEqual(ev1, ev2) {
		t.Fatalf("evaluation is not deterministic")
	}
	if len(ev1.Kinds) != 1 || ev1.Kinds[0].Status != StatusBaseline || ev1.Kinds[0].Lifecycle.Retention != RetentionRetain {
		t.Fatalf("unclassified kind = %+v", ev1.Kinds)
	}
	// An explicit declaration on an existing kind is accepted and idempotent.
	d := validDeclaration(cur.Entries[0])
	ev3 := Evaluate(cur, cur, []Declaration{d})
	ev4 := Evaluate(cur, cur, []Declaration{d})
	if !ev3.OK || ev3.Kinds[0].Status != StatusDeclared || ev3.Kinds[0].Lifecycle.Basis != BasisDeclared {
		t.Fatalf("declared existing kind = %+v findings=%+v", ev3.Kinds, ev3.Findings)
	}
	if !reflect.DeepEqual(ev3, ev4) {
		t.Fatalf("declared evaluation is not deterministic")
	}
}

func TestNewKindRequiresMeaningfulDeclaration(t *testing.T) {
	old := fixtureEntry(FamilyObject, "choir.existing")
	cur := fixtureBaseline(old, fixtureEntry(FamilyObject, "choir.new_kind"))
	base := fixtureBaseline(old)
	ev := Evaluate(cur, base, nil)
	if ev.OK || !hasFinding(ev, "new_kind_missing_declaration") {
		t.Fatalf("new kind without declaration passed: %+v", ev)
	}
	newEntry := cur.Entries[1]
	d := validDeclaration(newEntry)
	ev = Evaluate(cur, base, []Declaration{d})
	if !ev.OK {
		t.Fatalf("valid new kind declaration failed: %+v", ev.Findings)
	}
	var found bool
	for _, k := range ev.Kinds {
		if k.Kind == "choir.new_kind" {
			found = true
			if k.Status != StatusNewDeclared || k.Lifecycle.Basis != BasisDeclared || k.Lifecycle.ScopeHome != "guest_sqlite" || k.Lifecycle.Retention != RetentionRetain {
				t.Fatalf("new declared kind = %+v", k)
			}
		}
	}
	if !found {
		t.Fatal("new kind missing from evaluation")
	}
}

func TestBadDeclarationsAreRefused(t *testing.T) {
	entry := fixtureEntry(FamilyObject, "choir.new_kind")
	entry.Schema = "choir.fixture@1"
	entry.QueryKeys = []string{"derived.key"}
	current := fixtureBaseline(entry)
	base := Baseline{Version: BaselineVersion}
	good := validDeclaration(entry)
	bad := []struct {
		name string
		mut  func(*Declaration)
		code string
	}{
		{"missing scope", func(d *Declaration) { d.ScopeHome = "" }, "missing_scope_home"},
		{"placeholder scope", func(d *Declaration) { d.ScopeHome = "unclassified" }, "placeholder_scope_home"},
		{"bad scope", func(d *Declaration) { d.ScopeHome = "somewhere" }, "invalid_scope_home"},
		{"missing custodian", func(d *Declaration) { d.Custodian = "" }, "missing_custodian"},
		{"placeholder custodian", func(d *Declaration) { d.Custodian = "unknown" }, "placeholder_custodian"},
		{"custodian conflict", func(d *Declaration) { d.Custodian = "desk:other" }, "custodian_conflict"},
		{"missing restore", func(d *Declaration) { d.Restore = "" }, "missing_restore"},
		{"bad restore", func(d *Declaration) { d.Restore = "maybe" }, "invalid_restore"},
		{"missing retention", func(d *Declaration) { d.Retention = "" }, "missing_retention"},
		{"bad retention", func(d *Declaration) { d.Retention = "forever" }, "invalid_retention"},
		{"missing placement", func(d *Declaration) { d.ContentPlacement = "" }, "missing_content_placement"},
		{"bad placement", func(d *Declaration) { d.ContentPlacement = "cloud" }, "invalid_content_placement"},
		{"placeholder placement", func(d *Declaration) { d.ContentPlacement = "unclassified" }, "placeholder_content_placement"},
		{"missing schema", func(d *Declaration) { d.Schema = "" }, "missing_schema"},
		{"placeholder schema", func(d *Declaration) { d.Schema = "unclassified" }, "invalid_schema"},
		{"schema conflict", func(d *Declaration) { d.Schema = "other.schema" }, "schema_conflict"},
		{"nil query keys", func(d *Declaration) { d.QueryKeys = nil }, "missing_query_keys"},
		{"empty query key", func(d *Declaration) { d.QueryKeys = []string{""} }, "empty_query_key"},
		{"duplicate query key", func(d *Declaration) { d.QueryKeys = []string{"derived.key", "derived.key"} }, "duplicate_query_key"},
		{"invalid query key", func(d *Declaration) { d.QueryKeys = []string{"bad key"} }, "invalid_query_key"},
		{"placeholder query key", func(d *Declaration) { d.QueryKeys = []string{"unknown"} }, "invalid_query_key"},
		{"missing derived key", func(d *Declaration) { d.QueryKeys = []string{} }, "missing_derived_query_key"},
		{"missing privacy", func(d *Declaration) { d.Privacy = "" }, "missing_privacy"},
		{"invalid privacy", func(d *Declaration) { d.Privacy = "secret-ish" }, "invalid_privacy"},
		{"missing hot lookback", func(d *Declaration) { d.HotLookback = "" }, "missing_hot_lookback"},
		{"invalid hot lookback", func(d *Declaration) { d.HotLookback = "forever" }, "invalid_hot_lookback"},
		{"missing readers", func(d *Declaration) { d.HistoricalReaders = nil }, "missing_historical_readers"},
		{"empty reader", func(d *Declaration) { d.HistoricalReaders = []string{""} }, "empty_historical_readers"},
		{"duplicate reader", func(d *Declaration) { d.HistoricalReaders = []string{"reader:a", "reader:a"} }, "duplicate_historical_readers"},
		{"missing dependencies", func(d *Declaration) { d.Dependencies = nil }, "missing_dependencies"},
		{"invalid dependency", func(d *Declaration) { d.Dependencies = []string{"Bad Dependency"} }, "invalid_dependencies"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			d := good
			d.QueryKeys = append([]string{}, good.QueryKeys...)
			d.HistoricalReaders = append([]string{}, good.HistoricalReaders...)
			d.Dependencies = append([]string{}, good.Dependencies...)
			tc.mut(&d)
			ev := Evaluate(current, base, []Declaration{d})
			if ev.OK || !hasFinding(ev, tc.code) {
				t.Fatalf("want finding %s, got ok=%v findings=%+v", tc.code, ev.OK, ev.Findings)
			}
		})
	}
	// Unknown inventory is allowed only when retention stays retain.
	for name, tc := range map[string]struct {
		mut  func(*Declaration)
		code string
	}{
		"privacy":      {func(d *Declaration) { d.Privacy = PrivacyUnknown }, "unknown_requires_retain_privacy"},
		"hot_lookback": {func(d *Declaration) { d.HotLookback = LookbackUnknown }, "unknown_requires_retain_hot_lookback"},
		"readers":      {func(d *Declaration) { d.HistoricalReaders = []string{InventoryUnknown} }, "unknown_requires_retain_historical_readers"},
		"dependencies": {func(d *Declaration) { d.Dependencies = []string{InventoryUnknown} }, "unknown_requires_retain_dependencies"},
	} {
		t.Run("unknown retained "+name, func(t *testing.T) {
			d := good
			d.QueryKeys = append([]string{}, good.QueryKeys...)
			d.HistoricalReaders = append([]string{}, good.HistoricalReaders...)
			d.Dependencies = append([]string{}, good.Dependencies...)
			d.Retention = RetentionWindow
			tc.mut(&d)
			ev := Evaluate(current, base, []Declaration{d})
			if ev.OK || !hasFinding(ev, tc.code) {
				t.Fatalf("non-retain unknown %s accepted: %+v", name, ev.Findings)
			}
			d.Retention = RetentionRetain
			if ev := Evaluate(current, base, []Declaration{d}); !ev.OK {
				t.Fatalf("retain unknown %s refused: %+v", name, ev.Findings)
			}
		})
	}
	// Unknown declaration and duplicate declaration are refused too.
	ev := Evaluate(current, base, []Declaration{good, {Kind: "choir.unknown", Family: FamilyObject, ScopeHome: "guest_sqlite", Custodian: "system:kernel", Restore: "included", Retention: RetentionRetain, ContentPlacement: "inline", Schema: "s@1", QueryKeys: []string{}, Privacy: PrivacySystem, HotLookback: LookbackNone, HistoricalReaders: []string{}, Dependencies: []string{}}})
	if ev.OK || !hasFinding(ev, "declaration_for_unknown_kind") {
		t.Fatalf("unknown declaration accepted: %+v", ev.Findings)
	}
	ev = Evaluate(current, base, []Declaration{good, good})
	if ev.OK || !hasFinding(ev, "duplicate_declaration") {
		t.Fatalf("duplicate declaration accepted: %+v", ev.Findings)
	}
}

func TestEventRetentionDeclarationReusesTheAuthority(t *testing.T) {
	entry := fixtureEntry(FamilyEvent, string(types.EventRunProgress))
	entry.EventRetention = string(types.RetentionRetired)
	current := fixtureBaseline(entry)
	base := fixtureBaseline(entry)
	// Unchanged event kind needs no declaration and keeps its existing retention.
	ev := Evaluate(current, base, nil)
	if !ev.OK || ev.Kinds[0].Lifecycle.Retention != string(types.RetentionRetired) {
		t.Fatalf("baseline event kind = %+v findings=%+v", ev.Kinds, ev.Findings)
	}
	// A declared event kind may not choose a different retention class.
	d := validDeclaration(entry)
	d.Retention = string(types.RetentionProduct)
	ev = Evaluate(current, base, []Declaration{d})
	if ev.OK || !hasFinding(ev, "event_retention_conflict") {
		t.Fatalf("conflicting event retention accepted: %+v", ev.Findings)
	}
	// A changed event kind still uses the types table as its retention authority.
	changed := current
	changed.Entries = append([]BaselineEntry(nil), current.Entries...)
	changed.Entries[0].Owner = "changed-fact"
	changed.Entries[0].Lifecycle = unclassifiedLifecycle(changed.Entries[0])
	ev = Evaluate(changed, base, nil)
	if ev.OK || !hasFinding(ev, "changed_kind_missing_declaration") {
		t.Fatalf("changed event kind without declaration passed: %+v", ev)
	}
	d = validDeclaration(changed.Entries[0])
	ev = Evaluate(changed, base, []Declaration{d})
	if !ev.OK || ev.Kinds[0].Status != StatusChangedDeclared {
		t.Fatalf("changed event kind declaration failed: %+v", ev)
	}
	// An unknown event kind with no decision in event_retention.go is refused even with a declaration.
	unknown := fixtureEntry(FamilyEvent, "loop.future")
	unknown.EventRetention = string(types.RetentionDeferred)
	cur2 := fixtureBaseline(unknown)
	ev = Evaluate(cur2, Baseline{Version: BaselineVersion}, []Declaration{validDeclaration(unknown)})
	if ev.OK || !hasFinding(ev, "missing_event_retention_decision") {
		t.Fatalf("unknown event kind accepted: %+v", ev.Findings)
	}
}

func TestChangedKindRequiresDeclaration(t *testing.T) {
	old := fixtureEntry(FamilyObject, "choir.changed")
	old.Custodian = "desk:a"
	old.Schema = "old.schema"
	old.QueryKeys = []string{"old.key"}
	base := fixtureBaseline(old)
	cur := base
	cur.Entries = append([]BaselineEntry(nil), base.Entries...)
	cur.Entries[0].Schema = "new.schema"
	cur.Entries[0].Custodian = "desk:b"
	cur.Entries[0].QueryKeys = []string{"old.key", "new.key"}
	cur.Entries[0].Lifecycle = unclassifiedLifecycle(cur.Entries[0])
	ev := Evaluate(cur, base, nil)
	if ev.OK || !hasFinding(ev, "changed_kind_missing_declaration") {
		t.Fatalf("changed kind without declaration passed: %+v", ev)
	}
	d := validDeclaration(cur.Entries[0])
	ev = Evaluate(cur, base, []Declaration{d})
	if !ev.OK || ev.Kinds[0].Status != StatusChangedDeclared {
		t.Fatalf("changed kind with declaration failed: %+v", ev.Findings)
	}
	// A declaration disagreeing with the changed derived authority is refused.
	bad := d
	bad.Custodian = "desk:a"
	ev = Evaluate(cur, base, []Declaration{bad})
	if ev.OK || !hasFinding(ev, "custodian_conflict") {
		t.Fatalf("old custodian accepted: %+v", ev.Findings)
	}
	bad = d
	bad.Schema = "old.schema"
	ev = Evaluate(cur, base, []Declaration{bad})
	if ev.OK || !hasFinding(ev, "schema_conflict") {
		t.Fatalf("old schema accepted: %+v", ev.Findings)
	}
	bad = d
	bad.QueryKeys = []string{"old.key"}
	ev = Evaluate(cur, base, []Declaration{bad})
	if ev.OK || !hasFinding(ev, "missing_derived_query_key") {
		t.Fatalf("dropped derived key accepted: %+v", ev.Findings)
	}
}

func TestLegacyStoreLabelsAreNotPhysicalStores(t *testing.T) {
	current, err := Derive()
	if err != nil {
		t.Fatal(err)
	}
	var sawGuest, sawGraph, sawUnknown, sawLegacyLabel bool
	for _, e := range current.Entries {
		switch e.Family {
		case FamilyObject:
			if e.PhysicalStore == "" {
				t.Fatalf("object kind %s has no physical store distinction", e.Kind)
			}
			if e.PhysicalStore != PhysicalGuestSQLite && e.PhysicalStore != PhysicalHostPostgresGraph && e.PhysicalStore != PhysicalUnknown {
				t.Fatalf("object kind %s physical store %q", e.Kind, e.PhysicalStore)
			}
			switch e.PhysicalStore {
			case PhysicalGuestSQLite:
				sawGuest = true
			case PhysicalHostPostgresGraph:
				sawGraph = true
			case PhysicalUnknown:
				sawUnknown = true
			}
			if e.LegacyStoreLabel == string("dolt") {
				sawLegacyLabel = true
				if e.PhysicalStore == string("dolt") {
					t.Fatalf("kind %s conflates legacy store label with physical store", e.Kind)
				}
			}
		case FamilyEvent:
			if e.PhysicalStore != PhysicalGuestSQLite {
				t.Fatalf("event kind %s physical store %q", e.Kind, e.PhysicalStore)
			}
			if e.LegacyStoreLabel != "" {
				t.Fatalf("event kind %s has legacy store label %q", e.Kind, e.LegacyStoreLabel)
			}
		}
	}
	if !sawGuest || !sawGraph || !sawUnknown || !sawLegacyLabel {
		t.Fatalf("physical classification incomplete: guest=%v graph=%v unknown=%v legacyLabel=%v", sawGuest, sawGraph, sawUnknown, sawLegacyLabel)
	}
}

func TestStaleBaselineKindIsReported(t *testing.T) {
	stale := fixtureEntry(FamilyObject, "choir.gone")
	cur := fixtureBaseline()
	base := fixtureBaseline(stale)
	ev := Evaluate(cur, base, nil)
	if ev.OK || !hasFinding(ev, "stale_baseline_kind") {
		t.Fatalf("stale baseline not reported: %+v", ev.Findings)
	}
	if !strings.Contains(ev.Findings[0].Kind, "choir.gone") {
		t.Fatalf("finding does not name stale kind: %+v", ev.Findings[0])
	}
}

func TestDeclaredAdditionAgainstFrozenInventory(t *testing.T) {
	base := loadBaseline(t)
	e := fixtureEntry(FamilyObject, "choir.future")
	current := Baseline{Version: base.Version, Entries: append(append([]BaselineEntry{}, base.Entries...), e)}
	old := declarations
	defer func() { declarations = old }()
	declarations = []Declaration{validDeclaration(e)}
	if ev := Evaluate(current, base, Declarations()); !ev.OK {
		t.Fatalf("declared addition: %+v", ev.Findings)
	}
	declarations[0].QueryKeys = nil
	if Evaluate(current, base, Declarations()).OK {
		t.Fatal("missing query keys accepted")
	}
}
