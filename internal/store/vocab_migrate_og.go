package store

// Object-graph vocabulary migration for mission-2 repair (acceptance item 10).
//
// The object graph is the live carrier: agents, runs, events, assignments,
// and channel state all serve from og_objects/og_edges. This file extends the
// cutover to that carrier in place — tombstoned copies would still serve
// through GetObject and metadata lookups, so migration rewrites rows:
//
//   1. Every string leaf in metadata and body is classified: exact V1 desk
//      tokens map through the frozen ForwardV1ToV2; desk-bearing IDs
//      (super:/co-super:/cosuper:/researcher: prefixes; -super-/-co-super-/
//      -cosuper-/-researcher- infixes in V1 constructed-id shapes only,
//      isV1InfixIDShape) rewrite through migrateIDForward;
//      frozen protocol values (owner, trusted-core) never move; everything
//      else is untouched. Prose and URLs are safe: a leaf with any
//      whitespace or a "://" is never rewritten, so a headline or slug
//      holding "-super-" keeps its text.
//   2. content_hash is recomputed over migrated body+metadata.
//   3. canonical_id is re-derived: content-suffixed objects take the new
//      hash; key-suffixed objects re-derive through the kind's identity-key
//      formula, verified against the old suffix before use.
//   4. og_edges endpoints rewrite through the old→new ID map and edge_id is
//      recomputed via BuildEdgeID.
//   5. Body/metadata leaves embedding obj:/edge: references rewrite to the
//      new IDs. Because a referencing object's own content-derived ID can
//      change when its embedded refs rewrite, steps 3-5 iterate to a bounded
//      fixpoint; a reference cycle that cannot converge fails loudly.
//
// Provenance: every changed leaf's original value is recorded per object so
// revert restores exact bytes, then recomputes hashes and IDs symmetrically.
// The report is persisted before any row mutates (crash-atomicity), and a
// re-run seeds its ID map from the persisted report so a crash mid-apply
// still converges dangling references.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/vocabmigrate"
)

// ogObjectRow is one og_objects row under migration.
type ogObjectRow struct {
	canonicalID  string
	kind         string
	ownerID      string
	computerID   string
	versionID    string
	contentHash  string
	body         []byte
	metadata     []byte
	createdAt    string
	updatedAt    string
	tombstone    bool
	supersededBy string

	bodyJSON any // decoded body (nil when not JSON)
	metaJSON map[string]any
	fields   map[string]string // json path -> original leaf value (changed only)
	newID    string
	newHash  string
	dirty    bool
	// dropped marks a row that converges onto a surviving row's canonical
	// ID: V1 identity spellings that collapse to the same V2 identity. The
	// apply path deletes it instead of updating it (the update would set a
	// canonical_id that already exists, failing on the primary key).
	dropped bool
}

// ogEdgeRow is one og_edges row under migration.
type ogEdgeRow struct {
	edgeID    string
	fromID    string
	toID      string
	kind      string
	metadata  []byte
	tombstone bool
	newEdgeID string
	newFrom   string
	newTo     string
	dirty     bool
}

// ogIdentityFormula re-derives a key-suffixed object's identity key from its
// migrated fields. Each candidate is verified against the row's existing
// canonical suffix before use, so a wrong guess can never rename an object.
type ogIdentityFormula struct {
	kind string
	// fields are metadata keys (preferred) or body top-level keys consulted
	// in order; join is the separator between them.
	fields []string
	// scoped wraps the joined key with computerID\x00 when true.
	scoped bool
}

// decodeSharedOGObjectBody returns the canonical object body when stored holds
// a shared content-manifest reference. Inline bodies pass through unchanged;
// an unavailable or corrupt shared manifest/block fails closed. Every raw SQL
// reader of og_bodies.body in the vocabulary path uses this helper.
func decodeSharedOGObjectBody(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, canonicalID, kind, ownerID, computerID, contentHash string, metadata, body []byte) ([]byte, error) {
	if len(body) == 0 {
		return body, nil
	}
	obj := objectgraph.Object{
		CanonicalID: canonicalID,
		ObjectKind:  objectgraph.ObjectKind(kind),
		OwnerID:     ownerID,
		ComputerID:  computerID,
		ContentHash: contentHash,
		Metadata:    json.RawMessage(metadata),
		Body:        body,
	}
	decoded, err := objectgraph.DecodeContentBodyReference(ctx, q, obj, body)
	if err != nil {
		return nil, fmt.Errorf("decode shared body %s: %w", canonicalID, err)
	}
	return decoded, nil
}

// ogIdentityFormulas enumerates the identity-key formulas per kind from the
// write census. Kinds absent here fall back to generic candidates: bare
// <kind>_id / *_id metadata fields, then their computer-scoped forms.
var ogIdentityFormulas = []ogIdentityFormula{
	{kind: "choir.agent", fields: []string{"agent_id"}, scoped: true},
	{kind: "choir.agent", fields: []string{"agent_id"}},
	// Capture labels and their overrides are keyed by capture, version and
	// record (captureLabelKey); their free text (titles, headlines,
	// reasons) can hold "-super-" and must not read as an identity change
	// (problems/paper-boot-refused-vocabulary-migration-capture-label-override-2026-10-16.md).
	{kind: "choir.capture_label", fields: []string{"capture_id", "version"}, scoped: true},
	{kind: "choir.capture_label_override", fields: []string{"capture_id", "label_version", "record_id"}, scoped: true},
	{kind: "choir.run", fields: []string{"run_id"}, scoped: true},
	{kind: "choir.run", fields: []string{"run_id"}},
	{kind: "choir.trajectory", fields: []string{"trajectory_id"}, scoped: true},
	{kind: "choir.trajectory", fields: []string{"trajectory_id"}},
	{kind: "choir.work_item", fields: []string{"work_item_id"}, scoped: true},
	{kind: "choir.work_item", fields: []string{"work_item_id"}},
	{kind: "choir.worker_update", fields: []string{"trajectory_id", "target_agent_id", "agent_id", "producer_update_id"}, scoped: true},
	{kind: "choir.worker_update", fields: []string{"update_id"}, scoped: true},
	{kind: "choir.worker_update", fields: []string{"update_id"}},
	{kind: "choir.lifecycle_event", fields: []string{"event_id"}, scoped: true},
	{kind: "choir.lifecycle_command", fields: []string{"command_id"}, scoped: true},
	{kind: "choir.lifecycle_cancel_intent", fields: []string{"trajectory_id"}, scoped: true},
	{kind: "choir.lifecycle_sequence", fields: []string{"trajectory_id"}, scoped: true},
	{kind: "choir.inbox_delivery", fields: []string{"delivery_id"}},
	{kind: "choir.run_memory_entry", fields: []string{"entry_id"}},
	{kind: "choir.run_acceptance", fields: []string{"acceptance_id"}},
	{kind: "choir.run_continuation", fields: []string{"continuation_id"}},
	{kind: "choir.texture_document", fields: []string{"doc_id"}, scoped: true},
	{kind: "choir.texture_document", fields: []string{"doc_id"}},
	{kind: "choir.texture_revision", fields: []string{"revision_id"}, scoped: true},
	{kind: "choir.texture_revision", fields: []string{"revision_id"}},
	{kind: "choir.texture_decision", fields: []string{"decision_id"}},
	{kind: "choir.agent_evidence", fields: []string{"evidence_id"}},
	{kind: "choir.content_item", fields: []string{"content_id"}},
	{kind: "choir.podcast_subscription", fields: []string{"subscription_id"}},
	{kind: "choir.browser_session", fields: []string{"session_id"}},
	{kind: "choir.coagent_mailbox", fields: []string{"agent_id"}},
	{kind: "choir.desktop_session", fields: []string{"desktop_id"}},
	{kind: "choir.co_super_assignment", fields: []string{"assignment_id", "attempt"}, scoped: true},
	{kind: "choir.co_super_assignment_report", fields: []string{"report_id"}, scoped: true},
	{kind: "choir.co_super_run_claim", fields: []string{"run_id"}, scoped: true},
	{kind: "choir.co_super_capability_claim", fields: []string{"capability_digest"}, scoped: true},
	{kind: "choir.co_super_capsule_claim", fields: []string{"capsule_id"}, scoped: true},
	{kind: "choir.source_entity", fields: []string{"canonical_id", "version_id"}, scoped: true},
	{kind: "choir.source_entity", fields: []string{"canonical_id", "version_id"}},
	{kind: "choir.source_ref", fields: []string{"canonical_id", "version_id"}, scoped: true},
	{kind: "choir.source_ref", fields: []string{"canonical_id", "version_id"}},
}

// IsServingVocabularyLeaf reports whether v is a fixed point of the frozen
// vocabulary rule. A live writer that mints anything else diverges from a
// from-genesis replay, which upcasts the leaf the live store kept
// (problems/selfdev-apply-checkpoint-starved-by-resumed-work-2026-10-10.md).
func IsServingVocabularyLeaf(v string) bool {
	_, changed := ogLeafMigrate(v)
	return !changed
}

// ogLeafMigrate applies the frozen vocabulary rules to one string leaf.
// Returns the migrated value and whether it changed. Frozen protocol values
// and unknown tokens pass through unchanged (the fence owns refusal).
func ogLeafMigrate(v string) (string, bool) {
	if strings.TrimSpace(v) == "" || strings.IndexFunc(v, unicode.IsSpace) >= 0 || strings.Contains(v, "://") {
		// Whitespace-bearing leaves are prose and "://" leaves are URLs,
		// never IDs or tokens: a headline or slug holding "-super-" is not
		// a desk identity
		// (problems/live-writes-refused-by-deposit-upcast-prose-leaves-2026-10-16.md).
		return v, false
	}
	if vocabmigrate.IsFrozenProtocol(v) {
		return v, false
	}
	if v2, ok := vocabmigrate.ForwardV1ToV2(v); ok {
		return v2, v2 != v
	}
	if migrated, changed := migrateIDForward(v); changed {
		return migrated, true
	}
	return v, false
}

// ogWalkStrings visits every string leaf in a decoded JSON value, applying fn
// in place. path is the dotted key path for provenance.
func ogWalkStrings(node any, path string, fn func(path string, v string) string) {
	switch t := node.(type) {
	case map[string]any:
		for k, child := range t {
			childPath := k
			if path != "" {
				childPath = path + "." + k
			}
			if s, ok := child.(string); ok {
				t[k] = fn(childPath, s)
				continue
			}
			ogWalkStrings(child, childPath, fn)
		}
	case []any:
		for i, child := range t {
			childPath := fmt.Sprintf("%s[%d]", path, i)
			if s, ok := child.(string); ok {
				t[i] = fn(childPath, s)
				continue
			}
			ogWalkStrings(child, childPath, fn)
		}
	}
}

// ogLookupField resolves a metadata key first, then a body top-level key.
// Numeric values stringify (identity keys embed decimal attempts).
func (o *ogObjectRow) field(name string) (string, bool) {
	stringify := func(v any) (string, bool) {
		switch t := v.(type) {
		case string:
			return t, t != ""
		case float64:
			return fmt.Sprintf("%v", t), true
		}
		return "", false
	}
	if o.metaJSON != nil {
		if v, ok := stringify(o.metaJSON[name]); ok {
			return v, true
		}
	}
	if m, ok := o.bodyJSON.(map[string]any); ok {
		if v, ok := stringify(m[name]); ok {
			return v, true
		}
	}
	return "", false
}

// ogRekey recomputes the row's canonical_id from migrated content.
// sha256-suffixed objects take the new content hash; key-suffixed objects
// re-derive through the kind's identity formulas, each verified against the
// existing suffix. A key-suffixed object whose identity-bearing fields
// migrated but whose formula cannot be verified fails loudly rather than
// leaving a stale lookup key.
func (o *ogObjectRow) ogRekey() error {
	kind, owner, suffix, err := objectgraph.ParseCanonicalID(o.canonicalID)
	if err != nil {
		return fmt.Errorf("og migrate: parse canonical_id %q: %w", o.canonicalID, err)
	}
	if strings.HasPrefix(suffix, "sha256-") {
		id, err := objectgraph.BuildCanonicalID(kind, owner, objectgraph.StableSuffixFromContent(o.newHash))
		if err != nil {
			return err
		}
		o.newID = id
		return nil
	}
	if !strings.HasPrefix(suffix, "key-") {
		return fmt.Errorf("og migrate: unrecognized canonical suffix %q in %s", suffix, o.canonicalID)
	}
	// originalField resolves a field's pre-migration value: provenance holds
	// every changed leaf, so a recorded entry is the original; anything else
	// is unchanged and reads from the migrated copy.
	originalField := func(name string) (string, bool) {
		if v, ok := o.fields["metadata."+name]; ok {
			return v, true
		}
		if v, ok := o.fields["body."+name]; ok {
			return v, true
		}
		return o.field(name)
	}
	// R5a frozen-vocabulary boundary: a persisted kind absent from the
	// frozen OG-kind table is not interpretable vocabulary — its identity
	// fields cannot be V1 desk tokens, so rekeying is a no-op and identity
	// stays stable rather than silently binding to a non-frozen kind.
	if _, frozen := vocabmigrate.DecodeOGObjectKind(o.kind); !frozen {
		o.newID = o.canonicalID
		return nil
	}
	for _, f := range ogIdentityFormulas {
		if f.kind != o.kind {
			continue
		}
		// Verify: the formula over ORIGINAL values must reproduce the old
		// suffix. Only then is it this object's identity formula.
		origParts := make([]string, 0, len(f.fields))
		newParts := make([]string, 0, len(f.fields))
		missing := false
		for _, name := range f.fields {
			ov, ok := originalField(name)
			if !ok {
				missing = true
				break
			}
			nv, _ := o.field(name)
			origParts = append(origParts, ov)
			newParts = append(newParts, nv)
		}
		if missing {
			continue
		}
		origKey := strings.Join(origParts, "\x00")
		newKey := strings.Join(newParts, "\x00")
		if f.scoped {
			origKey = o.computerID + "\x00" + origKey
			newKey = o.computerID + "\x00" + newKey
		}
		if objectgraph.StableSuffixFromKey(origKey) != suffix {
			continue // formula does not describe this object
		}
		id, err := objectgraph.BuildCanonicalID(kind, owner, objectgraph.StableSuffixFromKey(newKey))
		if err != nil {
			return err
		}
		o.newID = id
		return nil
	}
	// No formula verified. If no ID-shaped field changed, the key is stable.
	if !o.identityFieldMigrated() {
		o.newID = o.canonicalID
		return nil
	}
	return fmt.Errorf("og migrate: %s %s has migrated identity fields but no verified identity formula", o.kind, o.canonicalID)
}

// identityFieldMigrated reports whether any changed leaf looks like an ID
// (desk-prefixed or desk-infixed), meaning it could feed the identity key.
func (o *ogObjectRow) identityFieldMigrated() bool {
	for _, orig := range o.fields {
		if strings.Contains(orig, ":") || strings.Contains(orig, "-") {
			if _, changed := migrateIDForward(orig); changed {
				return true
			}
		}
	}
	return false
}

// planOGMigration computes the migrated state of every og_objects/og_edges
// row without mutating the store. seed maps historical canonical/edge IDs to
// their current forms (from a persisted prior report) so a re-run after a
// mid-apply crash still resolves references.
func (s *Store) planOGMigration(ctx context.Context, rep *MigrationReport, seed map[string]string, progress func()) (objs []*ogObjectRow, edges []*ogEdgeRow, err error) {
	// Stream rows: only rows that migrate or embed obj:/edge: references are
	// retained. Loading every row's body+metadata at once OOMs the guest on
	// real computers (observed: autoputer OOM-killed at ~3.7GB on staging).
	rows, err := s.db.QueryContext(ctx,
		`SELECT h.canonical_id, h.object_kind, h.owner_id, h.computer_id, h.version_id, h.content_hash, b.body, h.metadata, h.created_at, h.updated_at, h.tombstone, h.superseded_by FROM og_objects h LEFT JOIN og_bodies b ON b.obj_id = h.obj_id`)
	if err != nil {
		return nil, nil, fmt.Errorf("og migrate scan: %w", err)
	}
	objs = []*ogObjectRow{}
	allIDs := map[string]bool{} // every og_objects canonical_id (incl. untouched rows)
	for rows.Next() {
		if progress != nil {
			progress()
		}
		o := &ogObjectRow{fields: map[string]string{}}
		var tomb int
		if err := rows.Scan(&o.canonicalID, &o.kind, &o.ownerID, &o.computerID, &o.versionID, &o.contentHash, &o.body, &o.metadata, &o.createdAt, &o.updatedAt, &tomb, &o.supersededBy); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("og migrate scan: %w", err)
		}
		decodedBody, derr := decodeSharedOGObjectBody(ctx, s.reader(), o.canonicalID, o.kind, o.ownerID, o.computerID, o.contentHash, o.metadata, o.body)
		if derr != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("og migrate scan: %w", derr)
		}
		o.body = decodedBody
		o.tombstone = tomb != 0
		allIDs[o.canonicalID] = true
		hasRefs := bytes.Contains(o.body, []byte("obj:")) || bytes.Contains(o.body, []byte("edge:")) ||
			bytes.Contains(o.metadata, []byte("obj:")) || bytes.Contains(o.metadata, []byte("edge:"))
		if err := json.Unmarshal(o.metadata, &o.metaJSON); err != nil {
			o.metaJSON = nil
		}
		var body any
		if err := json.Unmarshal(o.body, &body); err == nil {
			o.bodyJSON = body
		}
		record := func(prefix string) func(string, string) string {
			return func(path, v string) string {
				migrated, changed := ogLeafMigrate(v)
				if !changed {
					return v
				}
				o.fields[prefix+path] = v
				o.dirty = true
				return migrated
			}
		}
		if o.metaJSON != nil {
			ogWalkStrings(o.metaJSON, "", record("metadata."))
		}
		if o.bodyJSON != nil {
			ogWalkStrings(o.bodyJSON, "", record("body."))
		}
		if !o.dirty && !hasRefs {
			continue // untouched row: never retained
		}
		if o.dirty {
			if o.bodyJSON != nil {
				newBody, err := json.Marshal(o.bodyJSON)
				if err != nil {
					rows.Close()
					return nil, nil, fmt.Errorf("og migrate %s body encode: %w", o.canonicalID, err)
				}
				o.body = newBody
			}
			newMeta, err := objectgraph.NormalizeMetadata(o.metaJSON)
			if err != nil {
				rows.Close()
				return nil, nil, fmt.Errorf("og migrate %s metadata encode: %w", o.canonicalID, err)
			}
			o.metadata = newMeta
			o.newHash = objectgraph.ContentHash(objectgraph.ObjectKind(o.kind), o.body, o.metadata)
			if err := o.ogRekey(); err != nil {
				rows.Close()
				return nil, nil, err
			}
		} else {
			o.newID = o.canonicalID
		}
		objs = append(objs, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	edgeRows, err := s.db.QueryContext(ctx,
		`SELECT edge_id, from_id, to_id, kind, metadata, tombstone FROM og_edges`)
	if err != nil {
		return nil, nil, fmt.Errorf("og migrate edge scan: %w", err)
	}
	edges = []*ogEdgeRow{}
	for edgeRows.Next() {
		if progress != nil {
			progress()
		}
		e := &ogEdgeRow{}
		var tomb int
		if err := edgeRows.Scan(&e.edgeID, &e.fromID, &e.toID, &e.kind, &e.metadata, &tomb); err != nil {
			edgeRows.Close()
			return nil, nil, fmt.Errorf("og migrate edge scan: %w", err)
		}
		e.tombstone = tomb != 0
		edges = append(edges, e)
	}
	edgeRows.Close()
	if err := edgeRows.Err(); err != nil {
		return nil, nil, err
	}

	// ID map: every historical ID resolves to the current one. Seed first so
	// a crash-recovery re-run still resolves references to already-migrated
	// objects.
	idMap := map[string]string{}
	for old, cur := range seed {
		idMap[old] = cur
	}
	for _, o := range objs {
		if o.newID != o.canonicalID {
			idMap[o.canonicalID] = o.newID
		}
	}

	// Fixpoint: rewrite embedded obj:/edge: references, re-derive IDs for
	// content-suffixed objects whose content changed, repeat until stable.
	for pass := range 8 {
		changed := false
		rewriteRefs := func(o *ogObjectRow) {
			apply := func(prefix string) func(string, string) string {
				return func(path, v string) string {
					if !strings.Contains(v, "obj:") && !strings.Contains(v, "edge:") {
						return v
					}
					out := v
					for old, cur := range idMap {
						if strings.Contains(out, old) {
							out = strings.ReplaceAll(out, old, cur)
						}
					}
					if out != v {
						// Record the pre-rewrite value only when pass 1 did
						// not already record this leaf's original.
						if _, seen := o.fields[prefix+path]; !seen {
							o.fields[prefix+path] = v
						}
						o.dirty = true
					}
					return out
				}
			}
			if o.metaJSON != nil {
				ogWalkStrings(o.metaJSON, "", apply("metadata."))
			}
			if o.bodyJSON != nil {
				ogWalkStrings(o.bodyJSON, "", apply("body."))
			}
		}
		for _, o := range objs {
			if progress != nil {
				progress()
			}
			before := o.newID
			rewriteRefs(o)
			if o.dirty {
				if o.bodyJSON != nil {
					newBody, err := json.Marshal(o.bodyJSON)
					if err != nil {
						return nil, nil, fmt.Errorf("og migrate %s body re-encode: %w", o.canonicalID, err)
					}
					o.body = newBody
				}
				newMeta, err := objectgraph.NormalizeMetadata(o.metaJSON)
				if err != nil {
					return nil, nil, fmt.Errorf("og migrate %s metadata re-encode: %w", o.canonicalID, err)
				}
				o.metadata = newMeta
				o.newHash = objectgraph.ContentHash(objectgraph.ObjectKind(o.kind), o.body, o.metadata)
				if _, _, suffix, perr := objectgraph.ParseCanonicalID(o.canonicalID); perr == nil && strings.HasPrefix(suffix, "sha256-") {
					id, berr := objectgraph.BuildCanonicalID(objectgraph.ObjectKind(o.kind), o.ownerID, objectgraph.StableSuffixFromContent(o.newHash))
					if berr != nil {
						return nil, nil, fmt.Errorf("og migrate %s rekey: %w", o.canonicalID, berr)
					}
					o.newID = id
				}
			}
			if o.newID != before {
				idMap[before] = o.newID
				idMap[o.canonicalID] = o.newID
				changed = true
			}
		}
		// Edges: rewrite endpoints, recompute edge_id.
		for _, e := range edges {
			if progress != nil {
				progress()
			}
			from, to := e.newFrom, e.newTo
			if from == "" {
				from = e.fromID
			}
			if to == "" {
				to = e.toID
			}
			if cur, ok := idMap[from]; ok {
				from = cur
			}
			if cur, ok := idMap[to]; ok {
				to = cur
			}
			if from != e.fromID || to != e.toID || e.newFrom != "" {
				newID, err := objectgraph.BuildEdgeID(from, to, objectgraph.EdgeKind(e.kind), e.metadata)
				if err != nil {
					return nil, nil, fmt.Errorf("og migrate edge %s rebuild: %w", e.edgeID, err)
				}
				if newID != e.edgeID && newID != e.newEdgeID {
					if e.newEdgeID != "" {
						idMap[e.newEdgeID] = newID
					}
					idMap[e.edgeID] = newID
					e.newEdgeID = newID
					changed = true
				}
				e.newFrom, e.newTo = from, to
				e.dirty = true
			}
		}
		if !changed {
			break
		}
		if pass == 7 {
			return nil, nil, fmt.Errorf("og migrate: canonical ID fixpoint did not converge in 8 passes (reference cycle)")
		}
	}

	// version_id / superseded_by columns carry canonical IDs; rewrite through
	// the map. Recorded as column provenance so revert restores exactly.
	for _, o := range objs {
		if progress != nil {
			progress()
		}
		if cur, ok := idMap[o.versionID]; ok && cur != o.versionID {
			o.fields["col.version_id"] = o.versionID
			o.versionID = cur
			o.dirty = true
		}
		if cur, ok := idMap[o.supersededBy]; ok && cur != o.supersededBy {
			o.fields["col.superseded_by"] = o.supersededBy
			o.supersededBy = cur
			o.dirty = true
		}
	}

	// Convergence check: two V1 objects whose migrated identity keys collide
	// (e.g. agent_id "co-super:x" and "cosuper:x" both → "engineering:x")
	// produce the same newID. Rows identical after migration are deduplicated
	// (the survivor keeps the canonical ID; the duplicate is deleted at
	// apply). Rows that diverge — different body, metadata, tombstone, or
	// superseded_by — are a structural conflict the migration cannot resolve;
	// fail loudly with both IDs so the collision is inspectable.
	byNewID := map[string][]*ogObjectRow{}
	for _, o := range objs {
		if o.newID != "" {
			byNewID[o.newID] = append(byNewID[o.newID], o)
		}
	}
	for newID, group := range byNewID {
		if len(group) < 2 {
			continue
		}
		// A member already at newID is the live row holding the target
		// canonical ID; every other member collides with it.
		var live *ogObjectRow
		for _, o := range group {
			if o.canonicalID == newID {
				live = o
			}
		}
		if live != nil {
			for _, o := range group {
				if o == live {
					continue
				}
				if err := s.ogResolveLiveCollision(ctx, rep, o, live.body, live.metadata, live.tombstone, live.versionID, live.supersededBy); err != nil {
					return nil, nil, err
				}
			}
			continue
		}
		sort.Slice(group, func(i, j int) bool {
			if group[i].createdAt != group[j].createdAt {
				return group[i].createdAt < group[j].createdAt
			}
			return group[i].canonicalID < group[j].canonicalID
		})
		survivor := group[0]
		for _, dup := range group[1:] {
			if !bytes.Equal(dup.body, survivor.body) ||
				!bytes.Equal(dup.metadata, survivor.metadata) ||
				dup.tombstone != survivor.tombstone ||
				dup.supersededBy != survivor.supersededBy ||
				dup.versionID != survivor.versionID {
				return nil, nil, fmt.Errorf(
					"og migrate: canonical ID convergence conflict on %s: "+
						"%s (kind=%s owner=%s created=%s) and %s (kind=%s owner=%s created=%s) "+
						"migrate to the same ID with divergent content; cannot auto-resolve",
					newID,
					survivor.canonicalID, survivor.kind, survivor.ownerID, survivor.createdAt,
					dup.canonicalID, dup.kind, dup.ownerID, dup.createdAt)
			}
			dup.dropped = true
			rep.OGDropped = append(rep.OGDropped, dup.canonicalID)
		}
	}

	// External convergence: a migrated object's newID lands on a canonical_id
	// that exists but was never retained in objs (an untouched row).
	for _, o := range objs {
		if o.dropped || o.newID == o.canonicalID || !allIDs[o.newID] {
			continue
		}
		var liveBody, liveMeta []byte
		var liveKind, liveOwner, liveComputer, liveHash string
		var liveTomb int
		var liveVer, liveSup string
		err := s.db.QueryRowContext(ctx,
			`SELECT h.object_kind, h.owner_id, h.computer_id, h.content_hash, b.body, h.metadata, h.tombstone, h.version_id, h.superseded_by FROM og_objects h LEFT JOIN og_bodies b ON b.obj_id = h.obj_id WHERE h.canonical_id = ?`,
			o.newID).Scan(&liveKind, &liveOwner, &liveComputer, &liveHash, &liveBody, &liveMeta, &liveTomb, &liveVer, &liveSup)
		if err != nil {
			return nil, nil, fmt.Errorf("og migrate: external convergence check %s → %s: %w", o.canonicalID, o.newID, err)
		}
		liveBody, err = decodeSharedOGObjectBody(ctx, s.reader(), o.newID, liveKind, liveOwner, liveComputer, liveHash, liveMeta, liveBody)
		if err != nil {
			return nil, nil, fmt.Errorf("og migrate: external convergence check %s → %s: %w", o.canonicalID, o.newID, err)
		}
		if err := s.ogResolveLiveCollision(ctx, rep, o, liveBody, liveMeta, liveTomb != 0, liveVer, liveSup); err != nil {
			return nil, nil, err
		}
	}

	// Record provenance.
	for _, o := range objs {
		if !o.dirty || o.dropped {
			continue
		}
		rep.OGObjects = append(rep.OGObjects, OGProvEntry{
			OldCanonicalID: o.canonicalID,
			NewCanonicalID: o.newID,
			Fields:         o.fields,
		})
		rep.Counts["og_objects."+o.kind]++
	}
	for _, e := range edges {
		if !e.dirty {
			continue
		}
		rep.OGEdges = append(rep.OGEdges, OGEdgeProvEntry{
			OldEdgeID: e.edgeID, NewEdgeID: e.newEdgeID,
			OldFrom: e.fromID, OldTo: e.toID,
		})
		rep.Counts["og_edges."+e.kind]++
	}

	return objs, edges, nil
}

// ogResolveLiveCollision settles a migrating row o whose newID is already
// held by a live row (given by its current content). Identical content is
// a plain duplicate: drop o. Divergent content is accepted only when the
// live row was updated no earlier than o. That is the replay artifact of
// a vocabulary cutover: replay deposits the pre-cutover V1 row next to the
// post-cutover V2 row for the same object, while the live computer renamed
// the V1 row at cutover and kept updating the V2 row. The live row wins;
// o is dropped and its original pre-migration content is recorded in
// rep.OGSuperseded. A migrating row strictly newer than the live row is a
// V1 write after the cutover, which no replay should produce: refuse.
//
// Versioned projection-deposit upcasting removes this artifact for fresh
// reconstructions and cut-over stores (the V1 row is upcast at deposit time,
// so no stale sibling forms). This resolution remains the retained-store
// path: a store whose V1 rows were never replayed under the new deposit
// contract still has to cut over in place.
//
// Planning has not mutated any row, so o still sits at o.canonicalID with
// its original content, and the timestamp comparison runs on the DATETIME
// columns themselves.
func (s *Store) ogResolveLiveCollision(ctx context.Context, rep *MigrationReport, o *ogObjectRow,
	liveBody, liveMeta []byte, liveTomb bool, liveVer, liveSup string) error {
	if bytes.Equal(o.body, liveBody) && bytes.Equal(o.metadata, liveMeta) &&
		o.tombstone == liveTomb && o.versionID == liveVer && o.supersededBy == liveSup {
		o.dropped = true
		rep.OGDropped = append(rep.OGDropped, o.canonicalID)
		return nil
	}
	var liveNotOlder bool
	var origBody, origMeta []byte
	var oldKind, oldOwner, oldComputer, oldHash, liveUpdated string
	err := s.db.QueryRowContext(ctx, `SELECT live.updated_at >= old.updated_at, live.updated_at, old.object_kind, old.owner_id, old.computer_id, old.content_hash, ob.body, old.metadata
		FROM og_objects live, og_objects old LEFT JOIN og_bodies ob ON ob.obj_id = old.obj_id WHERE live.canonical_id = ? AND old.canonical_id = ?`,
		o.newID, o.canonicalID).Scan(&liveNotOlder, &liveUpdated, &oldKind, &oldOwner, &oldComputer, &oldHash, &origBody, &origMeta)
	if err != nil {
		return fmt.Errorf("og migrate: live collision check %s → %s: %w", o.canonicalID, o.newID, err)
	}
	origBody, err = decodeSharedOGObjectBody(ctx, s.reader(), o.canonicalID, oldKind, oldOwner, oldComputer, oldHash, origMeta, origBody)
	if err != nil {
		return fmt.Errorf("og migrate: live collision check %s → %s: %w", o.canonicalID, o.newID, err)
	}
	if !liveNotOlder {
		return fmt.Errorf(
			"og migrate: canonical ID convergence conflict on %s: "+
				"migrated %s (kind=%s created=%s updated=%s) is newer than the live row "+
				"(updated=%s) with divergent content; cannot auto-resolve",
			o.newID, o.canonicalID, o.kind, o.createdAt, o.updatedAt, liveUpdated)
	}
	o.dropped = true
	rep.OGSuperseded = append(rep.OGSuperseded, OGSupersededEntry{
		OldCanonicalID:      o.canonicalID,
		SurvivorCanonicalID: o.newID,
		UpdatedAt:           o.updatedAt,
		Body:                origBody,
		Metadata:            origMeta,
	})
	return nil
}

// applyOGMigration writes the planned object/edge state in one transaction.
// The report is already durable at this point (crash-atomicity ordering).
func (s *Store) applyOGMigration(ctx context.Context, objs []*ogObjectRow, edges []*ogEdgeRow) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("og migrate tx: %w", err)
	}
	changed := false
	for _, o := range objs {
		if !o.dirty && !o.dropped {
			continue
		}
		changed = true
		if o.dropped {
			// Convergence duplicate: the survivor holds the target canonical
			// ID. Delete this row rather than updating it into a PK conflict.
			if _, err := tx.ExecContext(ctx,
				`DELETE FROM og_objects WHERE canonical_id = ?`, o.canonicalID); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("og migrate drop %s: %w", o.canonicalID, err)
			}
			s.derivedKeys().Drop(ctx, tx, o.canonicalID)
			continue
		}
		storedBody := o.body
		if codec := s.objectBodyCodec(); codec != nil {
			encoded, err := codec.EncodeBody(ctx, tx, objectgraph.Object{
				CanonicalID: o.newID, ObjectKind: objectgraph.ObjectKind(o.kind),
				OwnerID: o.ownerID, ComputerID: o.computerID, VersionID: o.versionID,
				ContentHash: o.newHash, Metadata: json.RawMessage(o.metadata), Body: o.body,
			})
			if err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("og migrate encode %s: %w", o.canonicalID, err)
			}
			storedBody = encoded
		}
		if err := updateObjectRow(ctx, tx, o.canonicalID, o.newID, o.newHash, storedBody, string(o.metadata), o.versionID, o.supersededBy); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("og migrate write %s: %w", o.canonicalID, err)
		}
		// The row moved to a new id with new content: its key rows follow.
		s.derivedKeys().Drop(ctx, tx, o.canonicalID)
		s.derivedKeys().Maintain(ctx, tx, o.newID, objectgraph.ObjectKind(o.kind))
	}
	for _, e := range edges {
		if !e.dirty {
			continue
		}
		changed = true
		if _, err := tx.ExecContext(ctx,
			`UPDATE og_edges SET edge_id = ?, from_id = ?, to_id = ? WHERE edge_id = ?`,
			e.newEdgeID, e.newFrom, e.newTo, e.edgeID); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("og migrate edge write %s: %w", e.edgeID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("og migrate commit: %w", err)
	}
	if changed {
		// The working set changed outside the event paths, so the next
		// checkpoint must commit it (a migration-only store otherwise leaves
		// its cutover in the uncommitted working set of a published base).
	}
	return nil
}

// ogSeedFromReport builds the historical→current ID map from a persisted
// report so a re-run resolves references to already-migrated rows.
func ogSeedFromReport(rep *MigrationReport) map[string]string {
	seed := map[string]string{}
	if rep == nil {
		return seed
	}
	for _, e := range rep.OGObjects {
		seed[e.OldCanonicalID] = e.NewCanonicalID
	}
	for _, e := range rep.OGEdges {
		seed[e.OldEdgeID] = e.NewEdgeID
	}
	return seed
}

var ogRoleLeafKeys = map[string]bool{
	"role": true, "profile": true, "agent_profile": true, "agent_role": true,
	"authority_profile": true, "requested_by_profile": true, "actor_profile": true,
	"target_profile": true,
}

// ogRoleSkipKinds lists kinds whose same-named fields are not desk
// vocabulary (message roles, UI labels).
var ogRoleSkipKinds = map[string]map[string]bool{
	"choir.run_memory_entry": {"role": true},
	"choir.event":            {"kind": true, "phase": true},
}

// isModelServedBody reports whether a choir.event body carries a model.served
// or search.served payload, by the payload's schema. Its payload.role is a
// provenance role (types.ModelServedRoleSystem1, or a research child's role
// such as research_web), not desk vocabulary.
func isModelServedBody(decoded any) bool {
	m, _ := decoded.(map[string]any)
	payload, _ := m["payload"].(map[string]any)
	schema, _ := payload["schema"].(string)
	return schema == types.ModelServedSchema || schema == types.SearchServedSchema
}

// ogRoleFieldsFromJSON collects declared role-bearing leaves from one JSON
// document for kind, excluding non-desk same-named fields.
func ogRoleFieldsFromJSON(kind string, raw []byte, prefix string, out *[]vocabmigrate.Field) {
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return
	}
	skip := ogRoleSkipKinds[kind]
	servedLine := kind == "choir.event" && isModelServedBody(decoded)
	ogWalkStrings(decoded, "", func(path, v string) string {
		if servedLine && path == "payload.role" {
			// A model.served line's role names what the call served
			// (system1), not a desk.
			return v
		}
		key := path
		if i := strings.LastIndex(key, "."); i >= 0 {
			key = key[i+1:]
		}
		if i := strings.Index(key, "["); i >= 0 {
			key = key[:i]
		}
		if kind == "choir.run_acceptance" && key == "authority_profile" {
			// A run acceptance's authority_profile is the trajectory's desk
			// path, checked part by part; elsewhere it is one role.
			*out = append(*out, vocabmigrate.AuthorityPathFields("og:"+kind+":"+prefix+path, v)...)
		} else if ogRoleLeafKeys[key] && !skip[key] {
			*out = append(*out, vocabmigrate.Field{
				Key:   "og:" + kind + ":" + prefix + path,
				Value: v,
			})
		}
		return v
	})
}

// objectRowTables are the tables that hold object-graph rows: og_objects and
// choir_events, where stamped choir.event ops land
// (docs/archive/design/choir-event-table-f-c-2026-10-22.md section 3.6). Both fences
// read every table here. A later vocabulary migration must cover every table
// here too: its plan, its row rewrite and both fences. The V1->V2 plan reads
// og_objects alone, the one named exception, because no choir_events row can
// be V1 (stamped ops exist only on V2 binaries with the write guard, and
// replayed deposits are upcast before they are projected); the full fence
// fails closed if that is ever false.
var objectRowTables = []objectRowTable{
	{Header: "og_objects", Body: "og_bodies", Key: "obj_id"},
	{Header: choirEventsTable, Body: "choir_event_bodies", Key: "ev_id"},
}

// objectRowTable is one header/body pair of the split layout and the shared
// key (the header's rowid alias) that joins them.
type objectRowTable struct{ Header, Body, Key string }

// updateObjectRow rewrites one og_objects row under a vocabulary migration or
// its revert: the header UPDATE recomputes og_rec_claim and event_phase from
// the new body (BodyDerivedSQL; in an UPDATE, object_kind is the row's own),
// then the body table follows by obj_id. REPLACE is forbidden here: the row
// keeps its obj_id.
func updateObjectRow(ctx context.Context, tx *sql.Tx, oldID, newID, hash string, body []byte, meta, versionID, supersededBy string) error {
	claim, phase := objectgraph.BodyDerivedSQL("object_kind", "?6", "?3")
	var objID int64
	err := tx.QueryRowContext(ctx,
		`UPDATE og_objects SET canonical_id = ?1, content_hash = ?2, metadata = ?3, version_id = ?4, superseded_by = ?5, og_rec_claim = `+claim+`, event_phase = `+phase+` WHERE canonical_id = ?7 RETURNING obj_id`,
		newID, hash, meta, versionID, supersededBy, body, oldID).Scan(&objID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE og_bodies SET body = ? WHERE obj_id = ?`, body, objID)
	return err
}

// servingOGRoleFields collects every role-bearing leaf in the object-row
// tables for the serving fence: declared role keys in metadata and body
// (recursive, so nested attestation roles are covered), excluding non-desk
// same-named fields.
func (s *Store) servingOGRoleFields(ctx context.Context, progress func()) ([]vocabmigrate.Field, error) {
	var fields []vocabmigrate.Field
	for _, table := range objectRowTables {
		if err := s.servingRoleFieldsOf(ctx, table, progress, &fields); err != nil {
			return nil, err
		}
	}
	return fields, nil
}

func (s *Store) servingRoleFieldsOf(ctx context.Context, t objectRowTable, progress func(), fields *[]vocabmigrate.Field) error {
	table := t.Header
	rows, err := s.db.QueryContext(ctx,
		`SELECT h.canonical_id, h.object_kind, h.owner_id, h.computer_id, h.content_hash, b.body, h.metadata FROM `+t.Header+` h LEFT JOIN `+t.Body+` b ON b.`+t.Key+` = h.`+t.Key)
	if err != nil {
		return fmt.Errorf("vocab fence %s scan: %w", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		if progress != nil {
			progress()
		}
		var id, kind, ownerID, computerID, contentHash string
		var body, meta []byte
		if err := rows.Scan(&id, &kind, &ownerID, &computerID, &contentHash, &body, &meta); err != nil {
			return fmt.Errorf("vocab fence %s scan: %w", table, err)
		}
		decoded, err := decodeSharedOGObjectBody(ctx, s.reader(), id, kind, ownerID, computerID, contentHash, meta, body)
		if err != nil {
			return fmt.Errorf("vocab fence %s scan: %w", table, err)
		}
		ogRoleFieldsFromJSON(kind, meta, "metadata.", fields)
		ogRoleFieldsFromJSON(kind, decoded, "body.", fields)
	}
	return rows.Err()
}

// vocabWriteGuard refuses durable OG writes carrying declared role fields
// outside the active V2 vocabulary. Installed on ogStore at open; activates
// only after the cutover report exists (vocabCutover), so pre-cutover V1
// writers and replay's direct-SQL path are unaffected.
func (s *Store) vocabWriteGuard(ctx context.Context, objects []objectgraph.Object, edges []objectgraph.Edge) error {
	if !s.vocabCutover.Load() {
		return nil
	}
	var fields []vocabmigrate.Field
	for _, obj := range objects {
		kind := string(obj.ObjectKind)
		ogRoleFieldsFromJSON(kind, obj.Metadata, "metadata.", &fields)
		ogRoleFieldsFromJSON(kind, obj.Body, "body.", &fields)
	}
	for _, e := range edges {
		ogRoleFieldsFromJSON("edge:"+string(e.Kind), e.Metadata, "metadata.", &fields)
	}
	if err := vocabmigrate.VerifyServingVocabulary(vocabmigrate.VocabularyV2, fields...); err != nil {
		return fmt.Errorf("vocab write guard: %w", err)
	}
	return nil
}

// ogSetPath sets a dotted-path leaf inside a decoded JSON value, creating
// intermediate maps as needed. Array indices in the path ([N]) are supported.
func ogSetPath(node any, path, value string) {
	parts := strings.Split(path, ".")
	cur := node
	for i, p := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			return
		}
		key := p
		var idx int = -1
		if j := strings.Index(p, "["); j >= 0 && strings.HasSuffix(p, "]") {
			key = p[:j]
			if n, err := fmt.Sscanf(p[j:], "[%d]", &idx); n != 1 || err != nil {
				idx = -1
			}
		}
		if i == len(parts)-1 {
			if idx >= 0 {
				if arr, ok := m[key].([]any); ok && idx < len(arr) {
					arr[idx] = value
				}
			} else {
				m[key] = value
			}
			return
		}
		next := m[key]
		if idx >= 0 {
			arr, ok := next.([]any)
			if !ok || idx >= len(arr) {
				return
			}
			cur = arr[idx]
			continue
		}
		cur = next
	}
}

// revertOGMigration restores every recorded og_objects/og_edges row to its
// pre-migration bytes, then recomputes hashes and IDs symmetrically. Because
// provenance records every changed leaf's original value, restore is exact;
// the recomputed canonical_id must equal OldCanonicalID (the drill asserts
// byte-identity, so a mismatch fails loudly rather than silently corrupting).
func (s *Store) revertOGMigration(ctx context.Context, rep *MigrationReport) error {
	if rep == nil {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("og revert tx: %w", err)
	}
	for _, entry := range rep.OGObjects {
		var kind, ownerID, computerID, versionID, supersededBy, contentHash string
		var body, meta []byte
		var tomb int
		err := tx.QueryRowContext(ctx,
			`SELECT h.object_kind, h.owner_id, h.computer_id, h.version_id, h.superseded_by, h.content_hash, b.body, h.metadata, h.tombstone FROM og_objects h LEFT JOIN og_bodies b ON b.obj_id = h.obj_id WHERE h.canonical_id = ?`,
			entry.NewCanonicalID).Scan(&kind, &ownerID, &computerID, &versionID, &supersededBy, &contentHash, &body, &meta, &tomb)
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("og revert load %s: %w", entry.NewCanonicalID, err)
		}
		body, err = decodeSharedOGObjectBody(ctx, tx, entry.NewCanonicalID, kind, ownerID, computerID, contentHash, meta, body)
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("og revert load %s: %w", entry.NewCanonicalID, err)
		}
		var bodyJSON any
		if err := json.Unmarshal(body, &bodyJSON); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("og revert %s body decode: %w", entry.NewCanonicalID, err)
		}
		var metaJSON any
		if err := json.Unmarshal(meta, &metaJSON); err != nil {
			metaJSON = map[string]any{}
		}
		for path, orig := range entry.Fields {
			switch {
			case strings.HasPrefix(path, "body."):
				ogSetPath(bodyJSON, strings.TrimPrefix(path, "body."), orig)
			case strings.HasPrefix(path, "metadata."):
				ogSetPath(metaJSON, strings.TrimPrefix(path, "metadata."), orig)
			case path == "col.version_id":
				versionID = orig
			case path == "col.superseded_by":
				supersededBy = orig
			}
		}
		newBody, err := json.Marshal(bodyJSON)
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("og revert %s body encode: %w", entry.NewCanonicalID, err)
		}
		newMeta, err := objectgraph.NormalizeMetadata(metaJSON)
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("og revert %s metadata encode: %w", entry.NewCanonicalID, err)
		}
		hash := objectgraph.ContentHash(objectgraph.ObjectKind(kind), newBody, newMeta)
		// Content-suffixed objects must re-derive exactly the recorded old
		// ID; a mismatch means provenance was incomplete — fail loudly.
		if _, _, suffix, perr := objectgraph.ParseCanonicalID(entry.OldCanonicalID); perr == nil && strings.HasPrefix(suffix, "sha256-") {
			if objectgraph.StableSuffixFromContent(hash) != suffix {
				_ = tx.Rollback()
				return fmt.Errorf("og revert %s: restored content does not re-derive recorded ID", entry.NewCanonicalID)
			}
		}
		storedBody := newBody
		if codec := s.objectBodyCodec(); codec != nil {
			encoded, err := codec.EncodeBody(ctx, tx, objectgraph.Object{
				CanonicalID: entry.OldCanonicalID, ObjectKind: objectgraph.ObjectKind(kind),
				OwnerID: ownerID, ComputerID: computerID, VersionID: versionID,
				ContentHash: hash, Metadata: json.RawMessage(newMeta), Body: newBody,
			})
			if err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("og revert encode %s: %w", entry.NewCanonicalID, err)
			}
			storedBody = encoded
		}
		if err := updateObjectRow(ctx, tx, entry.NewCanonicalID, entry.OldCanonicalID, hash, storedBody, string(newMeta), versionID, supersededBy); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("og revert write %s: %w", entry.NewCanonicalID, err)
		}
		s.derivedKeys().Drop(ctx, tx, entry.NewCanonicalID)
		s.derivedKeys().Maintain(ctx, tx, entry.OldCanonicalID, objectgraph.ObjectKind(kind))
	}
	for _, entry := range rep.OGEdges {
		if _, err := tx.ExecContext(ctx,
			`UPDATE og_edges SET edge_id = ?, from_id = ?, to_id = ? WHERE edge_id = ?`,
			entry.OldEdgeID, entry.OldFrom, entry.OldTo, entry.NewEdgeID); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("og revert edge %s: %w", entry.NewEdgeID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("og revert commit: %w", err)
	}
	if len(rep.OGObjects) > 0 || len(rep.OGEdges) > 0 {
	}
	return nil
}
