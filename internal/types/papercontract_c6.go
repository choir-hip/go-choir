//go:build papercontract

package types

import (
	"encoding/json"
	"math"
	"sort"
	"strings"
)

// Paper contract cluster C6 (MatchCapture): the proposed records of SPINE 1,
// 8.2, 8.3 and 10 as Go values, and the pure rules the planner would run. Every
// name carries the C6 prefix so no other cluster's file collides. Nothing here
// is wired: the store never calls it.

// C6Bind names an open forecast a collision binds to, and a mass.
type C6Bind struct {
	ForecastID string  `json:"forecast_id"`
	Mass       float64 `json:"mass"`
}

// C6CollisionBody is what a collision precommit carries beyond the fields
// CommitmentPrecommit has today. Today only Question, Distribution and
// Resolver exist, so this travels as JSON in Question (C6CollisionQuestion).
type C6CollisionBody struct {
	ForecastKind string   `json:"forecast_kind"`
	CaptureID    string   `json:"capture_id"`
	SourceID     string   `json:"source_id,omitempty"`
	Nodes        []string `json:"nodes"`
	Binds        []C6Bind `json:"binds,omitempty"`
	Uncertainty  float64  `json:"uncertainty,omitempty"`
}

// C6CollisionQuestion serialises the body into the one free-text field the
// existing precommit has.
func C6CollisionQuestion(b C6CollisionBody) string {
	raw, _ := json.Marshal(b)
	return string(raw)
}

// C6CollisionRecord is the SPINE 8.2(b) collision as a record: Inbox
// ledger:capture:<owner> from capture:<owner>, Distribution adds/repeats/
// conflicts, Resolver consumer.
func C6CollisionRecord(id, owner string, b C6CollisionBody, dist map[string]float64) CommitmentRecord {
	return CommitmentRecord{
		SchemaID: CommitmentRecordSchemaV1, RecordID: id, Discrepancy: DiscrepancyUnresolved,
		Kind:        CommitmentKindPrecommit,
		Provenance:  CommitmentProvenance{AgentID: "capture-task:" + id, ActingTask: "ct-" + id},
		EmitterKind: CommitmentEmitterAgent,
		Inbox:       "ledger:capture:" + owner, SenderInbox: "capture:" + owner,
		Precommit: &CommitmentPrecommit{Question: C6CollisionQuestion(b), Distribution: dist, Resolver: "consumer"},
	}
}

// C6CaptureChange is the graph change a graphed record carries (SPINE 8.2a).
type C6CaptureChange struct {
	EventID    string   `json:"event_id,omitempty"`
	EntityKeys []string `json:"entity_keys,omitempty"`
	LabelKeys  []string `json:"label_keys,omitempty"`
}

// C6Graphed is the body of the NEW directive subtype `graphed`.
type C6Graphed struct {
	Captures []string        `json:"captures"`
	Change   C6CaptureChange `json:"change"`
}

// C6GraphedRecord carries a graphed record in an existing subtype: a notice
// from capture:<owner> to source:<src> whose Body is the JSON body. The
// subtype `graphed` itself is refused today.
func C6GraphedRecord(id, owner, source, task string, g C6Graphed) CommitmentRecord {
	raw, _ := json.Marshal(g)
	return CommitmentRecord{
		SchemaID: CommitmentRecordSchemaV1, RecordID: id, Discrepancy: DiscrepancyUnresolved,
		Kind:        CommitmentKindDirective,
		Provenance:  CommitmentProvenance{AgentID: "capture-task:" + task, ActingTask: task},
		EmitterKind: CommitmentEmitterAgent,
		Inbox:       "source:" + source, SenderInbox: "capture:" + owner,
		Directive: &CommitmentDirective{Subtype: CommitmentDirectiveNotice, Body: string(raw)},
	}
}

// C6DeliveryItem and C6Delivery are SPINE 1's delivery body.
type C6DeliveryItem struct {
	CollisionID  string   `json:"collision_id,omitempty"`
	CaptureID    string   `json:"capture_id,omitempty"`
	Nodes        []string `json:"nodes,omitempty"`
	ConflictMass float64  `json:"conflict_mass,omitempty"`
	ForecastID   string   `json:"forecast_id,omitempty"`
	Doc          string   `json:"doc,omitempty"`
	Expected1D   float64  `json:"expected_1d,omitempty"`
}

type C6Delivery struct {
	Reason string           `json:"reason"` // match|lapse|child_change|tree
	Wake   bool             `json:"wake"`
	Items  []C6DeliveryItem `json:"items"`
}

// C6DeliveryRecord is a delivery as a system notice (the one subtype that
// takes a body today). The id is SPINE 6's delivery:<task>:<desk>.
func C6DeliveryRecord(taskID, desk string, d C6Delivery) CommitmentRecord {
	raw, _ := json.Marshal(d)
	return CommitmentRecord{
		SchemaID: CommitmentRecordSchemaV1, RecordID: "delivery:" + taskID + ":" + desk, Discrepancy: DiscrepancyUnresolved,
		Kind:        CommitmentKindDirective,
		Provenance:  CommitmentProvenance{AgentID: "host:delivery"},
		EmitterKind: CommitmentEmitterSystem,
		Inbox:       desk, SenderInbox: "host:delivery",
		Directive: &CommitmentDirective{Subtype: CommitmentDirectiveNotice, Body: string(raw)},
	}
}

// C6RollupStory and C6Rollup are SPINE 10.4's rollup body.
type C6RollupStory struct {
	Doc        string  `json:"doc"`
	Expected1D float64 `json:"expected_1d"`
}

type C6Rollup struct {
	Stories    []C6RollupStory `json:"stories"`
	Surprise   bool            `json:"surprise,omitempty"`
	Supersedes string          `json:"supersedes,omitempty"`
}

// C6RollupRecord is a rollup as an agent notice from a beat to its parent.
func C6RollupRecord(id, beat, parent string, r C6Rollup) CommitmentRecord {
	raw, _ := json.Marshal(r)
	return CommitmentRecord{
		SchemaID: CommitmentRecordSchemaV1, RecordID: id, Discrepancy: DiscrepancyUnresolved,
		Kind:        CommitmentKindDirective,
		Provenance:  CommitmentProvenance{AgentID: beat},
		EmitterKind: CommitmentEmitterAgent,
		Inbox:       parent, SenderInbox: beat,
		Directive: &CommitmentDirective{Subtype: CommitmentDirectiveNotice, Body: string(raw)},
	}
}

// C6StampRollup is the host-derived Expected1D (closing note item 2): the
// cell names the stories, the planner overwrites each figure from the stored
// 1d prominence forecast and keeps the top ten. A story with no derived figure
// is dropped (it has no open 1d forecast, so it is not ranked).
func C6StampRollup(r C6Rollup, derived map[string]float64) C6Rollup {
	var out []C6RollupStory
	for _, s := range r.Stories {
		if v, ok := derived[s.Doc]; ok {
			out = append(out, C6RollupStory{Doc: s.Doc, Expected1D: v})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Expected1D > out[j].Expected1D })
	if len(out) > 10 {
		out = out[:10]
	}
	r.Stories = out
	return r
}

// C6Desk is one og_desk_tree row as the match reads it.
type C6Desk struct {
	Address   string
	Parent    string
	Kind      string // front|beat|offbeat|story
	TopicKeys []string
	Open      bool
}

// C6Tree maps address to row.
type C6Tree map[string]C6Desk

func (t C6Tree) depth(addr string) int {
	n := 0
	for d, ok := t[addr]; ok && d.Parent != "" && n < 64; d, ok = t[d.Parent] {
		n++
	}
	return n
}

func (t C6Tree) isAncestor(anc, of string) bool {
	for d, ok := t[of]; ok && d.Parent != ""; d, ok = t[d.Parent] {
		if d.Parent == anc {
			return true
		}
	}
	return false
}

// C6ParentRow maps a forecast author to its matched desk (SPINE 10.1: a story
// author to its parent row, a beat or offbeat author to itself).
func (t C6Tree) C6ParentRow(author string) string {
	if d, ok := t[author]; ok && d.Kind == "story" {
		return d.Parent
	}
	return author
}

// C6Matched is the matched set of one collision: the parent rows of the
// authors of open forecasts on its nodes, plus the open beats whose topic_keys
// intersect them. Retired (not Open) rows never match (SPINE 11 R2).
func (t C6Tree) C6Matched(authors []string, nodes []string) []string {
	set := map[string]bool{}
	for _, a := range authors {
		p := t.C6ParentRow(a)
		if d, ok := t[p]; ok && d.Open {
			set[p] = true
		}
	}
	want := map[string]bool{}
	for _, n := range nodes {
		want[n] = true
	}
	for addr, d := range t {
		if d.Kind != "beat" || !d.Open {
			continue
		}
		for _, k := range d.TopicKeys {
			if want[k] {
				set[addr] = true
			}
		}
	}
	var out []string
	for a := range set {
		out = append(out, a)
	}
	sort.Strings(out)
	return out
}

// C6DeepestOnly drops every matched desk that is an ancestor of another
// matched desk (SPINE 10.1: the recipients are the deepest matched desks).
func (t C6Tree) C6DeepestOnly(matched []string) []string {
	var out []string
	for _, a := range matched {
		dropped := false
		for _, b := range matched {
			if a != b && t.isAncestor(a, b) {
				dropped = true
			}
		}
		if !dropped {
			out = append(out, a)
		}
	}
	sort.Strings(out)
	return out
}

// Readings of "partially match" (SPINE 10.1), each a candidate for the rule.
type C6Partial func(nodeKey, topicKey string) bool

// C6PartialDotPrefix: topic:a.b.c partially matches a beat key topic:a.b or
// topic:a (the node extends the key at a dot). Entity and event keys never.
func C6PartialDotPrefix(node, key string) bool {
	return strings.HasPrefix(node, "topic:") && strings.HasPrefix(key, "topic:") && strings.HasPrefix(node, key+".")
}

// C6PartialSameKind: any two keys of the same kind. It matches every beat that
// has a topic key at all, so depth ties are common.
func C6PartialSameKind(node, key string) bool {
	a, _, _ := strings.Cut(node, ":")
	b, _, _ := strings.Cut(key, ":")
	return a != "" && a == b
}

// C6PartialNever drops "partial": no match goes to the root offbeat.
func C6PartialNever(node, key string) bool { return false }

// C6NoMatchRecipient is SPINE 10.1's fallback: the offbeat of the deepest beat
// whose topic_keys partially match, else offbeat:front:<owner>. Ties at one
// depth are broken by the smaller address (a choice the SPINE does not state).
func (t C6Tree) C6NoMatchRecipient(owner string, nodes []string, partial C6Partial) string {
	best, bestDepth := "", -1
	var addrs []string
	for a := range t {
		addrs = append(addrs, a)
	}
	sort.Strings(addrs)
	for _, a := range addrs {
		d := t[a]
		if d.Kind != "beat" || !d.Open {
			continue
		}
		hit := false
		for _, n := range nodes {
			for _, k := range d.TopicKeys {
				if partial(n, k) {
					hit = true
				}
			}
		}
		if hit && t.depth(a) > bestDepth {
			best, bestDepth = a, t.depth(a)
		}
	}
	if best == "" {
		return "offbeat:front:" + owner
	}
	return "offbeat:" + best
}

// C6Wake is SPINE 10.2. restartClose forces false: a delivery written by a
// crash-boot closure (or an expiry) must not wake, the rule RecordWakesReader
// already applies to the closing Report (management_tasks.go:143-146).
func C6Wake(items []C6DeliveryItem, recipientIsOffbeat bool, unreadItems int, conflictWake float64, densityD int, restartClose bool) bool {
	if restartClose {
		return false
	}
	if recipientIsOffbeat {
		return true
	}
	for _, it := range items {
		if it.ConflictMass >= conflictWake {
			return true
		}
	}
	return unreadItems+len(items) >= densityD
}

// C6ChildChange is SPINE 10.3: a story's first prominence forecast, or a 1d
// expected count that changed by a factor of at least ratio. The SPINE does not
// say "either direction" or what a previous count of zero means; this reads
// both directions and treats zero to positive as a change.
func C6ChildChange(prev *float64, next, ratio float64) bool {
	if prev == nil {
		return true
	}
	lo, hi := math.Min(*prev, next), math.Max(*prev, next)
	if hi == 0 {
		return false
	}
	if lo == 0 {
		return true
	}
	return hi/lo >= ratio
}
