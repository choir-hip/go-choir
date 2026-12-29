// Package retentiondeps is the retained dependency control for content and
// history records. It records which live objects retain dependencies and
// refuses a retirement while any dependent remains, while an unknown node or
// unresolved dependency exists, or while an explicit hold is set. It never
// deletes data: a successful retirement only marks the ledger node retired
// and returns a receipt; an operator/change with separate authority decides
// what, if anything, is removed.
package retentiondeps

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

var (
	ErrDependencyRetained = errors.New("retention deps: a live dependent retains this node")
	ErrUnknownNode        = errors.New("retention deps: unknown node is retained")
	ErrUnresolved         = errors.New("retention deps: unresolved dependency is retained")
	ErrHeld               = errors.New("retention deps: node has an explicit retain hold")
	ErrConflict           = errors.New("retention deps: node already registered with different facts")
)

// Node is one live object with its dependencies. Kind is a descriptive label
// (manifest, content_block, catalog_entry, tape_receipt, ...). Deps are node
// IDs this node requires; an unknown dependency is unresolved until retained
// as its own node. Hold is an explicit retain flag.
type Node struct {
	ID   string   `json:"id"`
	Kind string   `json:"kind"`
	Deps []string `json:"deps"`
	Hold bool     `json:"hold,omitempty"`
}

// Decision is the result of a retirement check. Allowed is false if Reasons
// is non-empty; Dependents names live nodes that still reference the target.
type Decision struct {
	Allowed       bool     `json:"allowed"`
	Node          string   `json:"node"`
	Reasons       []string `json:"reasons,omitempty"`
	Dependents    []string `json:"dependents,omitempty"`
	Unresolved    []string `json:"unresolved_dependencies,omitempty"`
	ReceiptDigest string   `json:"receipt_digest,omitempty"`
}

// Ledger is an in-memory dependency ledger. It has no delete method.
type Ledger struct {
	nodes   map[string]Node
	retired map[string]Decision
}

func New() *Ledger {
	return &Ledger{nodes: map[string]Node{}, retired: map[string]Decision{}}
}

// Retain registers or refreshes a live node. Re-registering the same facts is
// idempotent; changing a live node's kind, deps or hold is refused (use
// Release first) so a dependency cannot be silently dropped.
func (l *Ledger) Retain(node Node) error {
	if l == nil {
		return errors.New("retention deps: nil ledger")
	}
	node.ID = strings.TrimSpace(node.ID)
	node.Kind = strings.TrimSpace(node.Kind)
	if node.ID == "" || node.Kind == "" {
		return errors.New("retention deps: node id and kind are required")
	}
	deps := uniqueSorted(node.Deps)
	for _, d := range deps {
		if strings.TrimSpace(d) == "" || strings.ContainsRune(d, '\x00') {
			return errors.New("retention deps: dependency id is invalid")
		}
	}
	node.Deps = deps
	if _, wasRetired := l.retired[node.ID]; wasRetired {
		return fmt.Errorf("%w: %s was retired; retain a new node id", ErrConflict, node.ID)
	}
	if existing, ok := l.nodes[node.ID]; ok {
		if existing.Kind != node.Kind || existing.Hold != node.Hold || !equalStrings(existing.Deps, node.Deps) {
			return fmt.Errorf("%w: %s", ErrConflict, node.ID)
		}
		return nil
	}
	l.nodes[node.ID] = node
	return nil
}

// SetHold sets an explicit retain hold on a live node.
func (l *Ledger) SetHold(id string, hold bool) error {
	id = strings.TrimSpace(id)
	if l == nil {
		return errors.New("retention deps: nil ledger")
	}
	node, ok := l.nodes[id]
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownNode, id)
	}
	node.Hold = hold
	l.nodes[id] = node
	return nil
}

// Release removes a live node from the ledger without deleting any of its
// data or its dependencies. Dependencies that were only reachable through it
// now have one fewer dependent.
func (l *Ledger) Release(id string) bool {
	id = strings.TrimSpace(id)
	if l == nil {
		return false
	}
	if _, ok := l.nodes[id]; !ok {
		return false
	}
	delete(l.nodes, id)
	return true
}

// Dependents returns the sorted live nodes that directly depend on id.
func (l *Ledger) Dependents(id string) []string {
	if l == nil {
		return nil
	}
	var out []string
	for _, n := range l.nodes {
		for _, d := range n.Deps {
			if d == id {
				out = append(out, n.ID)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// Check reports whether id may be logically retired now. It refuses an
// unknown node, an explicit hold, any live dependent, and any dependency of
// the node that is not itself a known live node (an unresolved dependency).
// Unknown means retain.
func (l *Ledger) Check(id string) Decision {
	id = strings.TrimSpace(id)
	dec := Decision{Node: id}
	if l == nil {
		dec.Reasons = append(dec.Reasons, "nil ledger")
		return dec
	}
	if _, done := l.retired[id]; done {
		dec.Reasons = append(dec.Reasons, "node already retired")
		return dec
	}
	node, ok := l.nodes[id]
	if !ok {
		dec.Reasons = append(dec.Reasons, "unknown node retained")
		dec.Dependents = l.Dependents(id)
		if len(dec.Dependents) > 0 {
			dec.Reasons = append(dec.Reasons, "live dependents retain this node")
		}
		return dec
	}
	if node.Hold {
		dec.Reasons = append(dec.Reasons, "explicit retain hold")
	}
	if deps := l.Dependents(id); len(deps) > 0 {
		dec.Dependents = deps
		dec.Reasons = append(dec.Reasons, "live dependents retain this node")
	}
	for _, dep := range node.Deps {
		if _, live := l.nodes[dep]; !live {
			if _, done := l.retired[dep]; !done {
				dec.Unresolved = append(dec.Unresolved, dep)
			}
		}
	}
	if len(dec.Unresolved) > 0 {
		dec.Reasons = append(dec.Reasons, "unresolved dependency retained")
	}
	dec.Allowed = len(dec.Reasons) == 0
	return dec
}

// Retire marks a node logically retired only when Check allows it. It returns
// a decision receipt digest and mutates nothing on refusal. It never deletes
// bytes, blocks, tape or rows.
func (l *Ledger) Retire(id string) (Decision, error) {
	dec := l.Check(id)
	if !dec.Allowed {
		return dec, decisionError(dec)
	}
	id = strings.TrimSpace(id)
	delete(l.nodes, id)
	dec.ReceiptDigest = receiptDigest(id, dec)
	l.retired[id] = dec
	return dec, nil
}

// Retired returns a copy of the logical retirement receipts recorded.
func (l *Ledger) Retired() map[string]Decision {
	out := map[string]Decision{}
	if l == nil {
		return out
	}
	for k, v := range l.retired {
		out[k] = v
	}
	return out
}

// Len returns the number of live nodes.
func (l *Ledger) Len() int {
	if l == nil {
		return 0
	}
	return len(l.nodes)
}

func decisionError(dec Decision) error {
	for _, r := range dec.Reasons {
		switch r {
		case "live dependents retain this node":
			return fmt.Errorf("%w: %s dependents=%v", ErrDependencyRetained, dec.Node, dec.Dependents)
		case "unknown node retained":
			return fmt.Errorf("%w: %s", ErrUnknownNode, dec.Node)
		case "unresolved dependency retained":
			return fmt.Errorf("%w: %s deps=%v", ErrUnresolved, dec.Node, dec.Unresolved)
		case "explicit retain hold":
			return fmt.Errorf("%w: %s", ErrHeld, dec.Node)
		}
	}
	return fmt.Errorf("retention deps: %s refused: %v", dec.Node, dec.Reasons)
}

func uniqueSorted(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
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

func receiptDigest(id string, dec Decision) string {
	// Deterministic short receipt digest; no crypto authority claimed.
	h := fnv1a("retire-logical\x00" + id + "\x00" + strings.Join(dec.Dependents, ","))
	return fmt.Sprintf("%016x", h)
}

func fnv1a(s string) uint64 {
	var h uint64 = 14695981039346656037
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return h
}
