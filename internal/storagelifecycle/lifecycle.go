// Package storagelifecycle holds the nonruntime storage-lifecycle baseline and
// the declaration gate for new or changed kinds. It is not a runtime registry
// and holds no competing authority:
//
//   - object kinds and their custodians are derived from
//     internal/objectgraph.DefaultRegistry (whose custody comes from the desk
//     and kernel-service manifests);
//   - package object kinds are derived from the first-party app desk
//     manifests in internal/appdesk;
//   - event kinds and their retention classes are derived from
//     internal/types/event_retention.go;
//   - query keys are derived from internal/objectgraph.DerivedKeyFamilies.
//
// Existing kinds need no new declaration: they stay unclassified and their
// effective retention defaults to retain. New or changed kinds must carry a
// complete declaration (scope/home, custodian, restore, retention, content
// placement, schema and query keys), validated here. Declarations never replace
// the authorities above: a custodian, schema or event retention that disagrees
// with the derived authority is refused.
package storagelifecycle

import (
	"regexp"
	"sort"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// Baseline schema version and lifecycle vocabulary.
const (
	BaselineVersion = 1

	FamilyObject = "object"
	FamilyEvent  = "event"

	Unclassified = "unclassified"

	// PhysicalStore is where the kind's current data physically lives. The
	// objectgraph registration's Store field is kept separately as a legacy
	// registration label ("dolt" for kinds migrated to SQLite): it is not a
	// physical claim and must not be read as one.
	PhysicalGuestSQLite       = "guest_sqlite"
	PhysicalHostPostgresGraph = "host_postgres_graph"
	PhysicalUnknown           = "unknown"

	PrivacyPublic      = "public"
	PrivacyPrivate     = "private"
	PrivacyMixed       = "mixed"
	PrivacyOwnerScoped = "owner_scoped"
	PrivacySystem      = "system"
	PrivacyUnknown     = "unknown"

	LookbackNone      = "none"
	LookbackCurrent   = "current"
	LookbackLatestK   = "latest_k"
	LookbackWindow    = "window"
	LookbackPermanent = "permanent"
	LookbackUnknown   = "unknown"

	InventoryUnknown = "unknown"

	RetentionRetain         = "retain"
	RetentionOnTerminal     = "on_terminal"
	RetentionWindow         = "window"
	RetentionLatestK        = "latest_k"
	RetentionPermanentSmall = "permanent_small"

	BasisBaseline         = "baseline_unclassified"
	BasisDeclared         = "declared"
	StatusBaseline        = "baseline_unclassified"
	StatusDeclared        = "declared"
	StatusNewDeclared     = "new_declared"
	StatusChangedDeclared = "changed_declared"
	StatusMissing         = "missing_declaration"
	StatusInvalid         = "invalid_declaration"
)

var (
	validScopeHome = map[string]bool{
		"guest_sqlite":          true,
		"host_postgres_graph":   true,
		"host_postgres_control": true,
		"host_content_cas":      true,
		"host_tape":             true,
	}
	validRestore = map[string]bool{
		"included":    true,
		"rebuildable": true,
		"excluded":    true,
	}
	validContentPlacement = map[string]bool{
		"inline":              true,
		"guest_table":         true,
		"host_content_cas":    true,
		"host_postgres_graph": true,
		"tape":                true,
		"none":                true,
	}
	validObjectRetention = map[string]bool{
		RetentionRetain:         true,
		RetentionOnTerminal:     true,
		RetentionWindow:         true,
		RetentionLatestK:        true,
		RetentionPermanentSmall: true,
	}
	validEventRetention = map[string]bool{
		string(types.RetentionRetired):  true,
		string(types.RetentionLearning): true,
		string(types.RetentionProduct):  true,
		string(types.RetentionDeferred): true,
	}
	validPhysicalStore = map[string]bool{
		PhysicalGuestSQLite:       true,
		PhysicalHostPostgresGraph: true,
		PhysicalUnknown:           true,
	}
	validPrivacy = map[string]bool{
		PrivacyPublic:      true,
		PrivacyPrivate:     true,
		PrivacyMixed:       true,
		PrivacyOwnerScoped: true,
		PrivacySystem:      true,
		PrivacyUnknown:     true,
	}
	validLookback = map[string]bool{
		LookbackNone:      true,
		LookbackCurrent:   true,
		LookbackLatestK:   true,
		LookbackWindow:    true,
		LookbackPermanent: true,
		LookbackUnknown:   true,
	}
	placeholders = map[string]bool{
		"unclassified": true,
		"unknown":      true,
		"unspecified":  true,
		"todo":         true,
		"tbd":          true,
		"n/a":          true,
	}
	schemaRE    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,199}$`)
	queryKeyRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	inventoryRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._:-]{0,127}$`)
)

// Lifecycle is the effective lifecycle of one kind. For baseline kinds with
// no declaration, the unclassified fields are explicit and retention is
// retain (or the existing event-retention class for an event kind).
// Privacy, HotLookback, HistoricalReaders and Dependencies are the S0 reader,
// privacy and dependency inventory; unknown defaults to retain for declarations.
type Lifecycle struct {
	Basis             string   `json:"basis"`
	ScopeHome         string   `json:"scope_home"`
	Custodian         string   `json:"custodian"`
	Restore           string   `json:"restore"`
	Retention         string   `json:"retention"`
	ContentPlacement  string   `json:"content_placement"`
	Schema            string   `json:"schema"`
	QueryKeys         []string `json:"query_keys"`
	Privacy           string   `json:"privacy"`
	HotLookback       string   `json:"hot_lookback"`
	HistoricalReaders []string `json:"historical_readers"`
	Dependencies      []string `json:"dependencies"`
}

// BaselineEntry is one kind's derived registration facts and its effective
// lifecycle. Facts are derived; they are never hand-maintained.
// LegacyStoreLabel is the legacy objectgraph registration label (for example
// "dolt"); PhysicalStore is where the data actually lives today. They are
// separate fields on purpose and must not be conflated.
type BaselineEntry struct {
	Kind             string    `json:"kind"`
	Family           string    `json:"family"`
	Source           string    `json:"source"`
	Custodian        string    `json:"custodian,omitempty"`
	Owner            string    `json:"owner,omitempty"`
	LegacyStoreLabel string    `json:"legacy_store_label,omitempty"`
	PhysicalStore    string    `json:"physical_store"`
	IdentityMode     string    `json:"identity_mode,omitempty"`
	Versioned        bool      `json:"versioned,omitempty"`
	OwnerEdits       bool      `json:"owner_edits,omitempty"`
	Reserved         bool      `json:"reserved,omitempty"`
	Schema           string    `json:"schema,omitempty"`
	QueryKeys        []string  `json:"query_keys"`
	EventRetention   string    `json:"event_retention,omitempty"`
	Lifecycle        Lifecycle `json:"lifecycle"`
}

// Baseline is the checked-in derived snapshot of existing kinds.
type Baseline struct {
	Version int             `json:"version"`
	Entries []BaselineEntry `json:"entries"`
}

// Declaration is a lifecycle declaration for a new or changed kind.
type Declaration struct {
	Kind              string   `json:"kind"`
	Family            string   `json:"family"`
	ScopeHome         string   `json:"scope_home"`
	Custodian         string   `json:"custodian"`
	Restore           string   `json:"restore"`
	Retention         string   `json:"retention"`
	ContentPlacement  string   `json:"content_placement"`
	Schema            string   `json:"schema"`
	QueryKeys         []string `json:"query_keys"`
	Privacy           string   `json:"privacy"`
	HotLookback       string   `json:"hot_lookback"`
	HistoricalReaders []string `json:"historical_readers"`
	Dependencies      []string `json:"dependencies"`
}

// Finding is one refusal or stale-baseline issue.
type Finding struct {
	Code   string `json:"code"`
	Family string `json:"family,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Detail string `json:"detail"`
}

// Evaluated is one current kind with its effective lifecycle.
type Evaluated struct {
	Kind      string    `json:"kind"`
	Family    string    `json:"family"`
	Status    string    `json:"status"`
	Lifecycle Lifecycle `json:"lifecycle"`
}

// Evaluation is the gate result: OK only with no findings.
type Evaluation struct {
	OK       bool        `json:"ok"`
	Kinds    []Evaluated `json:"kinds"`
	Findings []Finding   `json:"findings"`
}

// Key is the stable identity of a kind in the baseline.
func key(family, kind string) string { return family + "\x00" + kind }

// Evaluate checks current against the checked-in baseline and declarations.
// Existing unchanged kinds without a declaration are unclassified and retain.
// New kinds and kinds whose derived facts changed require a valid declaration.
func Evaluate(current Baseline, baseline Baseline, decls []Declaration) Evaluation {
	ev := Evaluation{OK: true}
	baseMap := make(map[string]BaselineEntry, len(baseline.Entries))
	for _, b := range baseline.Entries {
		k := key(b.Family, b.Kind)
		if _, dup := baseMap[k]; dup {
			ev.Findings = append(ev.Findings, Finding{Code: "duplicate_baseline_kind", Family: b.Family, Kind: b.Kind, Detail: "the checked-in baseline names this kind more than once"})
			continue
		}
		baseMap[k] = b
	}
	declMap := make(map[string]Declaration, len(decls))
	dupDecl := map[string]bool{}
	for _, d := range decls {
		k := key(d.Family, d.Kind)
		if _, dup := declMap[k]; dup {
			ev.Findings = append(ev.Findings, Finding{Code: "duplicate_declaration", Family: d.Family, Kind: d.Kind, Detail: "more than one declaration names this kind"})
			dupDecl[k] = true
			continue
		}
		declMap[k] = d
	}
	currentMap := map[string]BaselineEntry{}
	for _, e := range current.Entries {
		k := key(e.Family, e.Kind)
		if _, dup := currentMap[k]; dup {
			ev.Findings = append(ev.Findings, Finding{Code: "duplicate_current_kind", Family: e.Family, Kind: e.Kind, Detail: "derived registrations name this kind more than once"})
			continue
		}
		currentMap[k] = e
	}
	keys := make([]string, 0, len(currentMap))
	for k := range currentMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		cur := currentMap[k]
		baseEntry, inBase := baseMap[k]
		changed := !inBase || !sameFacts(cur, baseEntry)
		decl, hasDecl := declMap[k]
		evaluated := Evaluated{Kind: cur.Kind, Family: cur.Family}
		if hasDecl {
			findings := validateDeclaration(decl, cur)
			for _, f := range findings {
				ev.Findings = append(ev.Findings, f)
			}
			if len(findings) > 0 {
				evaluated.Status = StatusInvalid
				evaluated.Lifecycle = unclassifiedLifecycle(cur)
			} else {
				evaluated.Lifecycle = declaredLifecycle(decl)
				switch {
				case !inBase:
					evaluated.Status = StatusNewDeclared
				case changed:
					evaluated.Status = StatusChangedDeclared
				default:
					evaluated.Status = StatusDeclared
				}
			}
		} else if changed {
			code := "changed_kind_missing_declaration"
			detail := "the kind's derived facts changed from the baseline and no lifecycle declaration is present"
			if !inBase {
				code = "new_kind_missing_declaration"
				detail = "a new kind has no lifecycle declaration"
			}
			ev.Findings = append(ev.Findings, Finding{Code: code, Family: cur.Family, Kind: cur.Kind, Detail: detail})
			evaluated.Status = StatusMissing
			evaluated.Lifecycle = unclassifiedLifecycle(cur)
		} else {
			evaluated.Status = StatusBaseline
			evaluated.Lifecycle = unclassifiedLifecycle(cur)
		}
		ev.Kinds = append(ev.Kinds, evaluated)
	}
	for k, b := range baseMap {
		if _, ok := currentMap[k]; !ok {
			ev.Findings = append(ev.Findings, Finding{Code: "stale_baseline_kind", Family: b.Family, Kind: b.Kind, Detail: "the baseline names a kind no current registration or manifest derives"})
		}
	}
	for k, d := range declMap {
		if _, ok := currentMap[k]; !ok {
			ev.Findings = append(ev.Findings, Finding{Code: "declaration_for_unknown_kind", Family: d.Family, Kind: d.Kind, Detail: "a declaration names a kind no current registration or manifest derives"})
		}
	}
	sort.Slice(ev.Kinds, func(i, j int) bool {
		if ev.Kinds[i].Family != ev.Kinds[j].Family {
			return ev.Kinds[i].Family < ev.Kinds[j].Family
		}
		return ev.Kinds[i].Kind < ev.Kinds[j].Kind
	})
	sort.Slice(ev.Findings, func(i, j int) bool {
		a, b := ev.Findings[i], ev.Findings[j]
		if a.Family != b.Family {
			return a.Family < b.Family
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Code != b.Code {
			return a.Code < b.Code
		}
		return a.Detail < b.Detail
	})
	ev.OK = len(ev.Findings) == 0
	return ev
}

func sameFacts(a, b BaselineEntry) bool {
	return a.Kind == b.Kind &&
		a.Family == b.Family &&
		a.Custodian == b.Custodian &&
		a.Owner == b.Owner &&
		a.LegacyStoreLabel == b.LegacyStoreLabel &&
		a.PhysicalStore == b.PhysicalStore &&
		a.IdentityMode == b.IdentityMode &&
		a.Versioned == b.Versioned &&
		a.OwnerEdits == b.OwnerEdits &&
		a.Reserved == b.Reserved &&
		a.Schema == b.Schema &&
		equalStrings(a.QueryKeys, b.QueryKeys) &&
		a.EventRetention == b.EventRetention
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func copySorted(in []string) []string {
	out := make([]string, len(in))
	copy(out, in)
	sort.Strings(out)
	return out
}

func unclassifiedLifecycle(e BaselineEntry) Lifecycle {
	custodian := e.Custodian
	if custodian == "" {
		custodian = Unclassified
	}
	schema := e.Schema
	if schema == "" {
		schema = Unclassified
	}
	retention := RetentionRetain
	if e.Family == FamilyEvent && e.EventRetention != "" {
		retention = e.EventRetention
	}
	return Lifecycle{
		Basis:             BasisBaseline,
		ScopeHome:         Unclassified,
		Custodian:         custodian,
		Restore:           Unclassified,
		Retention:         retention,
		ContentPlacement:  Unclassified,
		Schema:            schema,
		QueryKeys:         copySorted(e.QueryKeys),
		Privacy:           InventoryUnknown,
		HotLookback:       InventoryUnknown,
		HistoricalReaders: []string{InventoryUnknown},
		Dependencies:      []string{InventoryUnknown},
	}
}

func declaredLifecycle(d Declaration) Lifecycle {
	return Lifecycle{
		Basis:             BasisDeclared,
		ScopeHome:         strings.TrimSpace(d.ScopeHome),
		Custodian:         strings.TrimSpace(d.Custodian),
		Restore:           strings.TrimSpace(d.Restore),
		Retention:         strings.TrimSpace(d.Retention),
		ContentPlacement:  strings.TrimSpace(d.ContentPlacement),
		Schema:            strings.TrimSpace(d.Schema),
		QueryKeys:         copySorted(d.QueryKeys),
		Privacy:           strings.TrimSpace(d.Privacy),
		HotLookback:       strings.TrimSpace(d.HotLookback),
		HistoricalReaders: copySorted(d.HistoricalReaders),
		Dependencies:      copySorted(d.Dependencies),
	}
}

func validateDeclaration(d Declaration, current BaselineEntry) []Finding {
	find := func(code, detail string) Finding {
		return Finding{Code: code, Family: current.Family, Kind: current.Kind, Detail: detail}
	}
	var out []Finding
	if d.Kind != current.Kind || d.Family != current.Family {
		out = append(out, find("declaration_identity_mismatch", "the declaration's kind or family does not match the derived kind"))
	}
	check := func(field, value string, valid map[string]bool, allowPlaceholderCheck bool) {
		v := strings.TrimSpace(value)
		if v == "" {
			out = append(out, find("missing_"+field, field+" is required"))
			return
		}
		if allowPlaceholderCheck && placeholders[strings.ToLower(v)] {
			out = append(out, find("placeholder_"+field, field+" is a placeholder, not a meaningful declaration"))
			return
		}
		if valid != nil && !valid[v] {
			out = append(out, find("invalid_"+field, field+" value "+v+" is not in the allowed vocabulary"))
		}
	}
	check("scope_home", d.ScopeHome, validScopeHome, true)
	check("custodian", d.Custodian, nil, true)
	if c := strings.TrimSpace(d.Custodian); c != "" && !placeholders[strings.ToLower(c)] {
		if current.Custodian != "" && c != current.Custodian {
			out = append(out, find("custodian_conflict", "the declaration's custodian disagrees with the derived custodian "+current.Custodian))
		}
	}
	check("restore", d.Restore, validRestore, true)
	check("content_placement", d.ContentPlacement, validContentPlacement, true)
	if current.Family == FamilyEvent {
		decision := types.RetentionOf(types.EventKind(current.Kind))
		if decision.Reason == "" || decision.Reason == "no decision recorded" || !validEventRetention[string(decision.Class)] {
			out = append(out, find("missing_event_retention_decision", "the event kind has no decision in types/event_retention.go"))
		} else {
			check("retention", d.Retention, validEventRetention, false)
			if v := strings.TrimSpace(d.Retention); v != "" && v != string(decision.Class) {
				out = append(out, find("event_retention_conflict", "the declaration's retention disagrees with types/event_retention.go ("+string(decision.Class)+")"))
			}
		}
	} else {
		check("retention", d.Retention, validObjectRetention, false)
	}
	v := strings.TrimSpace(d.Schema)
	if v == "" {
		out = append(out, find("missing_schema", "schema is required"))
	} else if placeholders[strings.ToLower(v)] || !schemaRE.MatchString(v) {
		out = append(out, find("invalid_schema", "schema must be a non-placeholder identifier"))
	} else if current.Schema != "" && v != current.Schema {
		out = append(out, find("schema_conflict", "the declaration's schema disagrees with the derived registration schema "+current.Schema))
	}
	if d.QueryKeys == nil {
		out = append(out, find("missing_query_keys", "query_keys must be declared as a list (an empty list is an explicit declaration)"))
	} else {
		seen := map[string]bool{}
		for _, raw := range d.QueryKeys {
			q := strings.TrimSpace(raw)
			if q == "" {
				out = append(out, find("empty_query_key", "a query key is empty"))
				continue
			}
			if placeholders[strings.ToLower(q)] || !queryKeyRE.MatchString(q) {
				out = append(out, find("invalid_query_key", "query key "+q+" is not a meaningful key"))
				continue
			}
			if seen[q] {
				out = append(out, find("duplicate_query_key", "query key "+q+" is repeated"))
			}
			seen[q] = true
		}
		for _, required := range current.QueryKeys {
			if !seen[required] {
				out = append(out, find("missing_derived_query_key", "declaration omits derived query key "+required))
			}
		}
	}
	// Reader, privacy and dependency inventory. Unknown keeps retention at
	// retain (unknown means retain), so a declaration may not combine unknown
	// inventory with a bounded retention rule.
	retentionRetain := strings.TrimSpace(d.Retention) == RetentionRetain
	inventory := func(field, value string, valid map[string]bool) {
		v := strings.TrimSpace(value)
		if v == "" {
			out = append(out, find("missing_"+field, field+" is required"))
			return
		}
		if !valid[v] {
			out = append(out, find("invalid_"+field, field+" value "+v+" is not in the allowed vocabulary"))
			return
		}
		if v == InventoryUnknown && !retentionRetain {
			out = append(out, find("unknown_requires_retain_"+field, field+" unknown requires retention retain"))
		}
	}
	inventory("privacy", d.Privacy, validPrivacy)
	inventory("hot_lookback", d.HotLookback, validLookback)
	list := func(field string, raw []string) {
		if raw == nil {
			out = append(out, find("missing_"+field, field+" must be declared as a list (an empty list is explicit none)"))
			return
		}
		seen := map[string]bool{}
		for _, item := range raw {
			v := strings.TrimSpace(item)
			if v == "" {
				out = append(out, find("empty_"+field, field+" contains an empty entry"))
				continue
			}
			if v == InventoryUnknown {
				if !retentionRetain {
					out = append(out, find("unknown_requires_retain_"+field, field+" unknown requires retention retain"))
				}
			} else if placeholders[strings.ToLower(v)] || !inventoryRE.MatchString(v) {
				out = append(out, find("invalid_"+field, field+" entry "+v+" is not a meaningful identifier"))
			}
			if seen[v] {
				out = append(out, find("duplicate_"+field, field+" entry "+v+" is repeated"))
			}
			seen[v] = true
		}
	}
	list("historical_readers", d.HistoricalReaders)
	list("dependencies", d.Dependencies)
	return out
}
