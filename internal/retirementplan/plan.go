// Package retirementplan connects the retained dependency ledger
// (internal/retentiondeps) to the derived lifecycle declarations and the real
// reader inventory so a retirement plan refuses every unknown, live or
// unsupported reader and every live or unresolved dependency. It deletes no
// bytes, rows or tape: an allowed plan returns only a logical ledger receipt.
package retirementplan

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/contentmanifest"
	"github.com/yusefmosiah/go-choir/internal/retentiondeps"
	"github.com/yusefmosiah/go-choir/internal/storagelifecycle"
)

// ReaderState is the retirement support state of one real reader of a kind.
type ReaderState string

const (
	// ReaderSupported is an archive/verified reader that no longer needs the
	// hot row for the historical read this plan covers.
	ReaderSupported ReaderState = "supported"
	// ReaderLive still reads the hot store.
	ReaderLive ReaderState = "live"
	// ReaderUnsupported cannot bound or read the history safely.
	ReaderUnsupported ReaderState = "unsupported"
	// ReaderUnknown has not been audited. Unknown means retain.
	ReaderUnknown ReaderState = "unknown"
)

// Reader is one real reader hold. Kind may be empty for a lifecycle-wide
// unknown hold; otherwise it applies to one object/event kind.
type Reader struct {
	Name   string      `json:"name"`
	Kind   string      `json:"kind,omitempty"`
	State  ReaderState `json:"state"`
	Reason string      `json:"reason,omitempty"`
}

// KnownReaders is the code-audited reader inventory from
// docs/design/storage-redesign-first-slice-2026-12-27.md section 3 plus the
// derived content and storage readers. The hot-store fallbacks that still
// exist (archive incomplete fallback, live run writes, Texture revision
// readers, raw SQL storage tools) are live or unsupported and therefore block
// retirement. Only a future verified cutover may mark a reader supported.
var KnownReaders = []Reader{
	{Name: "run.events_api", Kind: "choir.event", State: ReaderLive, Reason: "incomplete archive coverage falls back to the hot store"},
	{Name: "run.acceptance_synthesis", Kind: "choir.event", State: ReaderLive, Reason: "trajectory events and acceptance reads still use hot fallback"},
	{Name: "texture.workflow_verifier", Kind: "choir.event", State: ReaderLive, Reason: "trajectory event verification still uses hot fallback"},
	{Name: "run_memory.carry", Kind: "run_memory_entries", State: ReaderLive, Reason: "passivated carry reads live run records and holder order"},
	{Name: "run_memory.live_runs", Kind: "run_memory_entries", State: ReaderLive, Reason: "live and resumed runs read hot entries"},
	{Name: "run_memory.agent_cursor", Kind: "run_memory_entries", State: ReaderLive, Reason: "agent cursor reads and hot cache fallback"},
	{Name: "run_memory.inbox_cursor_cache", Kind: "run_memory_entries", State: ReaderLive, Reason: "hot inbox-cursor cache for direct store callers"},
	{Name: "model_provenance", Kind: "choir.event", State: ReaderLive, Reason: "run-kind provenance reads hot fallback"},
	{Name: "search_run_summary", Kind: "choir.event", State: ReaderLive, Reason: "loop.started summary reads hot fallback"},
	{Name: "live_ws_catchup", Kind: "choir.event", State: ReaderLive, Reason: "owner stream catch-up reads hot fallback"},
	{Name: "costs_texture_owner_events", Kind: "choir.event", State: ReaderLive, Reason: "newest owner event readers use hot store"},
	{Name: "compaction_summary", Kind: "choir.event", State: ReaderLive, Reason: "compaction summary reads hot fallback"},
	{Name: "texture.revision_read", Kind: "choir.texture_revision", State: ReaderLive, Reason: "GetRevision/GetLifecycleRevision and publish/oped/calibration readers"},
	{Name: "texture.revision_history", Kind: "choir.texture_revision", State: ReaderLive, Reason: "history list, diff/blame, editor and next-turn base"},
	{Name: "texture.source_set_retire", Kind: "choir.texture_revision", State: ReaderLive, Reason: "source-set retirement loads revision bodies"},
	{Name: "texture.story_search", Kind: "choir.texture_revision", State: ReaderLive, Reason: "head revision search reads full documents"},
	{Name: "storage.object_graph_witness", Kind: "choir.texture_revision", State: ReaderLive, Reason: "logical witness reconstructs shared revision bodies before hashing; it still reads the hot store"},
	{Name: "storage.object_graph_fingerprint", Kind: "choir.texture_revision", State: ReaderLive, Reason: "replay diagnostics reconstruct revision bodies"},
	{Name: "storage.vocab_migration_and_residue_import", Kind: "choir.texture_revision", State: ReaderLive, Reason: "migration, fence, revert and residue import decode shared revision bodies; they still read the hot store"},
	{Name: "storage.offline_measurement", Kind: "choir.texture_revision", State: ReaderLive, Reason: "offline logical measurement reconstructs shared revision bodies and requires content tables; still reads the store copy"},
	{Name: "content_manifest.reconstruct", Kind: "choir.content_manifest", State: ReaderLive, Reason: "revision reconstruction reads named blocks and manifests"},
	{Name: "content_block.reconstruct", Kind: "choir.content_block", State: ReaderLive, Reason: "manifest reconstruction reads shared blocks by owner"},
	{Name: "content_manifest.no_reader_audit", Kind: "choir.content_manifest", State: ReaderUnknown, Reason: "future direct content readers are not yet inventoried"},
}

// KnownReadersForKind returns a copy of the audited reader holds for one kind.
func KnownReadersForKind(kind string) []Reader {
	var out []Reader
	for _, r := range KnownReaders {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Plan is the pure retirement decision for one target. Allowed is true only
// when the lifecycle is declared with bounded retention and no unknown
// inventory, every real reader hold is supported, and the dependency ledger
// allows the target (known, no live dependent, no unresolved dependency, no
// explicit hold). ReceiptDigest is set only when Execute actually marks it
// logically retired in the ledger.
type Plan struct {
	Allowed       bool                   `json:"allowed"`
	Kind          string                 `json:"kind"`
	Target        string                 `json:"target"`
	Reasons       []string               `json:"reasons,omitempty"`
	ReaderHolds   []Reader               `json:"reader_holds,omitempty"`
	Decision      retentiondeps.Decision `json:"decision"`
	ReceiptDigest string                 `json:"receipt_digest,omitempty"`
}

// Planner owns one dependency ledger. It never deletes data.
type Planner struct {
	ledger *retentiondeps.Ledger
}

func NewPlanner(nodes []retentiondeps.Node) (*Planner, error) {
	l := retentiondeps.New()
	for _, n := range nodes {
		if err := l.Retain(n); err != nil {
			return nil, err
		}
	}
	return &Planner{ledger: l}, nil
}

func (p *Planner) Ledger() *retentiondeps.Ledger {
	if p == nil {
		return nil
	}
	return p.ledger
}

// LifecycleHolds converts the lifecycle inventory's unknown reader and
// dependency declarations into explicit blocking holds.
func LifecycleHolds(life storagelifecycle.Lifecycle, kind string) []Reader {
	var out []Reader
	for _, r := range life.HistoricalReaders {
		if strings.TrimSpace(r) == storagelifecycle.InventoryUnknown || strings.TrimSpace(r) == "" {
			out = append(out, Reader{Name: "lifecycle.historical_readers.unknown", Kind: kind, State: ReaderUnknown, Reason: "historical readers unknown means retain"})
		}
	}
	for _, d := range life.Dependencies {
		if strings.TrimSpace(d) == storagelifecycle.InventoryUnknown || strings.TrimSpace(d) == "" {
			out = append(out, Reader{Name: "lifecycle.dependencies.unknown", Kind: kind, State: ReaderUnknown, Reason: "unresolved dependencies unknown means retain"})
		}
	}
	return out
}

// Plan computes the retirement decision without mutating the ledger or any
// stored data. inputReaders add or override reader holds supplied by a
// caller; KnownReadersForKind and LifecycleHolds are always included.
func (p *Planner) Plan(kind, target string, life storagelifecycle.Lifecycle, inputReaders []Reader) (Plan, error) {
	plan := Plan{Kind: kind, Target: target}
	if p == nil || p.ledger == nil {
		return plan, errors.New("retirementplan: nil planner")
	}
	block := func(reason string) { plan.Reasons = append(plan.Reasons, reason) }

	if life.Basis != storagelifecycle.BasisDeclared {
		block("lifecycle_unclassified_or_undeclared")
	}
	if strings.TrimSpace(life.Retention) == "" || life.Retention == storagelifecycle.RetentionRetain {
		block("lifecycle_retention_retain")
	}
	if life.ScopeHome == "" || life.ScopeHome == storagelifecycle.Unclassified || life.ScopeHome == storagelifecycle.InventoryUnknown {
		block("lifecycle_scope_home_unknown")
	}
	if life.Restore == "" || life.Restore == storagelifecycle.Unclassified || life.Restore == storagelifecycle.InventoryUnknown {
		block("lifecycle_restore_unknown")
	}
	if life.ContentPlacement == "" || life.ContentPlacement == storagelifecycle.Unclassified || life.ContentPlacement == storagelifecycle.InventoryUnknown {
		block("lifecycle_content_placement_unknown")
	}
	if life.Privacy == "" || life.Privacy == storagelifecycle.InventoryUnknown {
		block("lifecycle_privacy_unknown")
	}
	if life.HotLookback == "" || life.HotLookback == storagelifecycle.InventoryUnknown {
		block("lifecycle_hot_lookback_unknown")
	}
	for _, r := range life.HistoricalReaders {
		if strings.TrimSpace(r) == storagelifecycle.InventoryUnknown || strings.TrimSpace(r) == "" {
			block("lifecycle_historical_readers_unknown")
			break
		}
	}
	for _, d := range life.Dependencies {
		if strings.TrimSpace(d) == storagelifecycle.InventoryUnknown || strings.TrimSpace(d) == "" {
			block("lifecycle_dependencies_unknown")
			break
		}
	}

	// Effective readers: known code-audited readers, lifecycle unknown holds,
	// lifecycle named readers, then caller additions/overrides by name.
	effective := map[string]Reader{}
	add := func(r Reader) {
		if r.Name == "" {
			return
		}
		if r.Kind != "" && kind != "" && r.Kind != kind {
			return
		}
		if r.State == "" {
			r.State = ReaderUnknown
		}
		effective[r.Name] = r
	}
	for _, r := range KnownReadersForKind(kind) {
		add(r)
	}
	for _, r := range LifecycleHolds(life, kind) {
		add(r)
	}
	for _, name := range life.HistoricalReaders {
		name = strings.TrimSpace(name)
		if name == "" || name == storagelifecycle.InventoryUnknown {
			continue
		}
		if _, known := effective[name]; !known {
			if r, ok := lookupKnownReader(name); ok {
				add(r)
			} else {
				add(Reader{Name: name, Kind: kind, State: ReaderUnknown, Reason: "named lifecycle reader has no audited retirement support"})
			}
		}
	}
	for _, r := range inputReaders {
		add(r)
	}
	names := make([]string, 0, len(effective))
	for name := range effective {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		r := effective[name]
		plan.ReaderHolds = append(plan.ReaderHolds, r)
		if r.State != ReaderSupported {
			block("reader_" + string(r.State) + ":" + r.Name)
		}
	}

	dec := p.ledger.Check(target)
	plan.Decision = dec
	if !dec.Allowed {
		for _, reason := range dec.Reasons {
			block("ledger:" + reason)
		}
	}
	plan.Allowed = len(plan.Reasons) == 0
	return plan, nil
}

func lookupKnownReader(name string) (Reader, bool) {
	for _, r := range KnownReaders {
		if r.Name == name {
			return r, true
		}
	}
	return Reader{}, false
}

// Execute plans and, only when allowed, marks the node logically retired in
// the ledger with a receipt. It never deletes blocks, rows, tape or files.
func (p *Planner) Execute(kind, target string, life storagelifecycle.Lifecycle, inputReaders []Reader) (Plan, error) {
	plan, err := p.Plan(kind, target, life, inputReaders)
	if err != nil {
		return plan, err
	}
	if !plan.Allowed {
		return plan, fmt.Errorf("retirementplan: %s refused: %s", target, strings.Join(plan.Reasons, "; "))
	}
	dec, err := p.ledger.Retire(target)
	plan.Decision = dec
	if err != nil {
		return plan, err
	}
	plan.ReceiptDigest = dec.ReceiptDigest
	return plan, nil
}

// ContentQueryer is the SQL read surface used to derive real dependency nodes
// from the guest content tables.
type ContentQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// NodesFromContentStore returns retentiondeps nodes for every manifest and
// shared block in one owner/computer scope. Manifest nodes depend on the
// blocks named by their frozen manifest; blocks never depend on manifests.
// No block or manifest is changed or deleted.
func NodesFromContentStore(ctx context.Context, q ContentQueryer, ownerID, computerID string) ([]retentiondeps.Node, error) {
	if q == nil {
		return nil, errors.New("retirementplan: nil content queryer")
	}
	rows, err := q.QueryContext(ctx,
		`SELECT manifest_key, digest, manifest_json FROM content_manifests WHERE owner_id = ? AND computer_id = ? ORDER BY manifest_key, digest`,
		ownerID, computerID)
	if err != nil {
		return nil, fmt.Errorf("retirementplan: read content manifests: %w", err)
	}
	nodes := map[string]retentiondeps.Node{}
	blockSeen := map[string]bool{}
	for rows.Next() {
		var key, digest, raw string
		if err := rows.Scan(&key, &digest, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		var m contentmanifest.Manifest
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			rows.Close()
			return nil, fmt.Errorf("%w: manifest %s: %v", contentmanifest.ErrCorrupt, key, err)
		}
		if err := m.Validate(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("%w: manifest %s: %v", contentmanifest.ErrCorrupt, key, err)
		}
		manifestID := contentManifestNodeID(ownerID, computerID, key, digest)
		var deps []string
		for _, b := range m.Blocks {
			blockID := contentBlockNodeID(ownerID, computerID, b.SHA256)
			deps = append(deps, blockID)
			if !blockSeen[blockID] {
				blockSeen[blockID] = true
				nodes[blockID] = retentiondeps.Node{ID: blockID, Kind: "content_block"}
			}
		}
		nodes[manifestID] = retentiondeps.Node{ID: manifestID, Kind: "content_manifest", Deps: deps}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	blockRows, err := q.QueryContext(ctx,
		`SELECT sha256 FROM content_blocks WHERE owner_id = ? AND computer_id = ? ORDER BY sha256`, ownerID, computerID)
	if err != nil {
		return nil, fmt.Errorf("retirementplan: read content blocks: %w", err)
	}
	for blockRows.Next() {
		var sha string
		if err := blockRows.Scan(&sha); err != nil {
			blockRows.Close()
			return nil, err
		}
		blockID := contentBlockNodeID(ownerID, computerID, sha)
		if _, ok := nodes[blockID]; !ok {
			nodes[blockID] = retentiondeps.Node{ID: blockID, Kind: "content_block"}
		}
	}
	if err := blockRows.Err(); err != nil {
		blockRows.Close()
		return nil, err
	}
	blockRows.Close()
	out := make([]retentiondeps.Node, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func contentManifestNodeID(ownerID, computerID, key, digest string) string {
	return "manifest:" + ownerID + ":" + computerID + ":" + key + ":" + digest
}

func contentBlockNodeID(ownerID, computerID, digest string) string {
	return "block:" + ownerID + ":" + computerID + ":" + digest
}
