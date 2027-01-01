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
		Kind:              "choir.wm_event",
		Family:            FamilyObject,
		ScopeHome:         "guest_sqlite",
		Custodian:         "system:kernel",
		Restore:           "included",
		Retention:         RetentionRetain,
		ContentPlacement:  "guest_table",
		Schema:            "worldmachine.Event",
		QueryKeys:         []string{"wm_event.beat_routing.v1", "wm_event.texture_revision.v1"},
		Privacy:           PrivacyMixed,
		HotLookback:       LookbackPermanent,
		HistoricalReaders: []string{"reader:worldmachine_snapshot", "reader:beat_routing", "reader:wm_provenance"},
		Dependencies:      []string{"choir.wm_entity"},
	},
	{
		Kind:              "choir.wm_backing",
		Family:            FamilyObject,
		ScopeHome:         "guest_sqlite",
		Custodian:         "system:kernel",
		Restore:           "included",
		Retention:         RetentionRetain,
		ContentPlacement:  "guest_table",
		Schema:            "worldmachine.Backing",
		QueryKeys:         []string{"wm_backing.event_id.v1"},
		Privacy:           PrivacyMixed,
		HotLookback:       LookbackPermanent,
		HistoricalReaders: []string{"reader:worldmachine_snapshot", "reader:wm_provenance"},
		Dependencies:      []string{"choir.wm_event"},
	},
	{
		Kind:              "choir.wm_citation",
		Family:            FamilyObject,
		ScopeHome:         "guest_sqlite",
		Custodian:         "system:kernel",
		Restore:           "included",
		Retention:         RetentionRetain,
		ContentPlacement:  "guest_table",
		Schema:            "worldmachine.Citation",
		QueryKeys:         []string{"wm_citation.from_event_id.v1"},
		Privacy:           PrivacyMixed,
		HotLookback:       LookbackPermanent,
		HistoricalReaders: []string{"reader:worldmachine_snapshot", "reader:wm_provenance"},
		Dependencies:      []string{"choir.wm_event"},
	},
	{
		Kind:              "choir.wm_entity",
		Family:            FamilyObject,
		ScopeHome:         "guest_sqlite",
		Custodian:         "system:kernel",
		Restore:           "included",
		Retention:         RetentionRetain,
		ContentPlacement:  "guest_table",
		Schema:            "worldmachine.Entity",
		QueryKeys:         []string{"wm_entity.beat_routing.v1"},
		Privacy:           PrivacyMixed,
		HotLookback:       LookbackPermanent,
		HistoricalReaders: []string{"reader:worldmachine_snapshot", "reader:beat_routing"},
		Dependencies:      []string{"choir.wm_entity"},
	},
	{
		Kind:              "choir.front_edition",
		Family:            FamilyObject,
		ScopeHome:         "host_postgres_graph",
		Custodian:         "system:corpusd",
		Restore:           "included",
		Retention:         RetentionRetain,
		ContentPlacement:  "inline",
		Schema:            "choir.front_edition.v1",
		QueryKeys:         []string{},
		Privacy:           PrivacyMixed,
		HotLookback:       LookbackPermanent,
		HistoricalReaders: []string{"reader:front_edition_cursor"},
		Dependencies:      []string{"choir.publication", "choir.publication_version", "choir.public_route", "choir.artifact_manifest"},
	},
	{
		Kind:              "choir.texture_revision",
		Family:            FamilyObject,
		ScopeHome:         "guest_sqlite",
		Custodian:         "desk:texture",
		Restore:           "included",
		Retention:         RetentionRetain,
		ContentPlacement:  "guest_table",
		Schema:            "choir.texture_revision@1",
		QueryKeys:         []string{"texture_revision.dependency.v1"},
		Privacy:           PrivacyMixed,
		HotLookback:       LookbackCurrent,
		HistoricalReaders: []string{"reader:texture_source_graph", "reader:texture_source_entity_retire"},
		Dependencies:      []string{"choir.texture_document"},
	},
	{
		Kind:              "choir.source_ref",
		Family:            FamilyObject,
		ScopeHome:         "guest_sqlite",
		Custodian:         "desk:texture",
		Restore:           "included",
		Retention:         RetentionRetain,
		ContentPlacement:  "guest_table",
		Schema:            "choir.source_ref@1",
		QueryKeys:         []string{"source_ref.doc_id", "source_ref.texture_revision_id", "source_ref.entity_pin.v1"},
		Privacy:           PrivacyMixed,
		HotLookback:       LookbackCurrent,
		HistoricalReaders: []string{"reader:texture_source_graph", "reader:texture_source_set_retire", "reader:texture_source_entity_retire"},
		Dependencies:      []string{"choir.texture_revision", "choir.source_entity"},
	},
	{
		Kind:              "choir.invocation_head",
		Family:            FamilyObject,
		ScopeHome:         "guest_sqlite",
		Custodian:         "system:kernel",
		Restore:           "included",
		Retention:         RetentionRetain,
		ContentPlacement:  "guest_table",
		Schema:            "store.invocationHead",
		QueryKeys:         []string{},
		Privacy:           PrivacySystem,
		HotLookback:       LookbackCurrent,
		HistoricalReaders: []string{},
		Dependencies:      []string{"choir.commitment_record"},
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
