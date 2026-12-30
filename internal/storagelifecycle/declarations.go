package storagelifecycle

import "slices"

// declarations holds explicit lifecycle declarations for new or changed kinds.
// Existing baseline kinds need none: unclassified means retain. A new or
// changed kind without an entry here fails Evaluate/TestCurrentBaselinePassesGate.
// Declarations never replace the registry, manifest, schema or event-retention
// authority: conflicting custodian, schema, derived query keys or event
// retention are refused by validateDeclaration.
var declarations = []Declaration{
	{
		Kind:              "choir.source_ref",
		Family:            FamilyObject,
		ScopeHome:         "guest_sqlite",
		Custodian:         "desk:texture",
		Restore:           "included",
		Retention:         RetentionRetain,
		ContentPlacement:  "guest_table",
		Schema:            "choir.source_ref@1",
		QueryKeys:         []string{"source_ref.doc_id", "source_ref.texture_revision_id"},
		Privacy:           PrivacyMixed,
		HotLookback:       LookbackCurrent,
		HistoricalReaders: []string{"reader:texture_source_graph", "reader:texture_source_set_retire"},
		Dependencies:      []string{"choir.texture_revision", "choir.source_entity"},
	},
}

// Declarations returns a copy of the package's lifecycle declarations.
func Declarations() []Declaration {
	out := make([]Declaration, len(declarations))
	for i, d := range declarations {
		d.QueryKeys = slices.Clone(d.QueryKeys)
		out[i] = d
	}
	return out
}
