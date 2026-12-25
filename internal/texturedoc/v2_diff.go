package texturedoc

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// What a revision may do to the revision before it (design 2.5 rules 2 and 5; failure list #7 and #8). These are pure functions of two documents. The cell's
// builder (T2) and the reducer call them; no production producer writes v2 in this station.

// withoutChanged is the document as an author wrote it: the host's `changed` block is not content, so it is neither words nor a block added.
func withoutChanged(doc DocV2) DocV2 {
	out := doc
	out.Doc.Content = nil
	for _, b := range doc.Doc.Content {
		if b.Changed == nil {
			out.Doc.Content = append(out.Doc.Content, b)
		}
	}
	return out
}

// wordsOf is the length of a document as a text client reads it.
func wordsOf(doc DocV2, entities []SourceEntity) (int, error) {
	p, err := ProjectTyped(doc, entities, ProjectOptions{})
	if err != nil {
		return 0, err
	}
	return countWords(p.Text), nil
}

// claimRows lists every claims row of a document by normalized claim text.
func claimRows(doc DocV2) map[string]ClaimRow {
	out := map[string]ClaimRow{}
	for _, b := range doc.Doc.Content {
		if b.Claims == nil {
			continue
		}
		for _, r := range b.Claims.Rows {
			out[normalizeClaim(r.Claim)] = r
		}
	}
	return out
}

// CheckNetAdd is the net-add rule: a revision may grow, in words or in blocks, only by adding distinct verified claims. A claim is distinct when no claim of the
// base has the same normalized text (a restatement adds a ref to the existing row, so it is never distinct), and verified when its verdict is `supported` or
// `partial` (every row has at least one ref). The host's `changed` block is neither words nor a block. A revision that adds no words and no block, or that
// shrinks or reorders, is always allowed.
func CheckNetAdd(base, next DocV2, entities []SourceEntity) error {
	base, next = withoutChanged(base), withoutChanged(next)
	before, err := wordsOf(base, entities)
	if err != nil {
		return fmt.Errorf("the base: %w", err)
	}
	after, err := wordsOf(next, entities)
	if err != nil {
		return fmt.Errorf("the revision: %w", err)
	}
	blocksBefore, blocksAfter := len(base.Doc.Content), len(next.Doc.Content)
	if after <= before && blocksAfter <= blocksBefore {
		return nil
	}
	have := claimRows(base)
	for key, row := range claimRows(next) {
		if _, existing := have[key]; existing {
			continue
		}
		if row.Verdict == VerdictSupported || row.Verdict == VerdictPartial {
			return nil
		}
	}
	return fmt.Errorf("the revision adds %d words and %d blocks and no distinct verified claim: it may shrink or reorder, or add a supported claim with its source", after-before, blocksAfter-blocksBefore)
}

// CheckRefsKept refuses an edit that drops a citation from a claim or a paragraph it did not touch. A claims row (by id) whose claim reads the same (case,
// punctuation and spacing do not make a new claim) keeps every source it had, selector and all; a para (by id) whose words are unchanged (emphasis and
// splitting into spans do not change words) keeps at least as many anchors for every source and selector it had, and its derived_from; a ledger whose rows all
// read the same keeps its derived_from. Rewording a claim may change its refs.
func CheckRefsKept(base, next DocV2) error {
	nextRows := map[string]ClaimRow{}
	nextByText := map[string]ClaimRow{}
	nextParas := map[string]*Para{}
	nextLedgers := map[string]*Claims{}
	nextTransclusions := map[string]*Transclusion{}
	nextCharts := map[string]*Chart{}
	nextGraphs := map[string]*Graph{}
	nextScenes := map[string]*Scene{}
	for _, b := range next.Doc.Content {
		if b.Claims != nil {
			nextLedgers[b.Claims.ID] = b.Claims
			for _, r := range b.Claims.Rows {
				nextRows[r.ID] = r
				nextByText[normalizeClaim(r.Claim)] = r
			}
		}
		if b.Para != nil {
			nextParas[b.Para.ID] = b.Para
		}
		if b.Transclusion != nil {
			nextTransclusions[b.Transclusion.ID] = b.Transclusion
		}
		if b.Chart != nil {
			nextCharts[b.Chart.ID] = b.Chart
		}
		if b.Graph != nil {
			nextGraphs[b.Graph.ID] = b.Graph
		}
		if b.Scene != nil {
			nextScenes[b.Scene.ID] = b.Scene
		}
	}
	for _, b := range base.Doc.Content {
		if b.Claims != nil {
			same := true
			for _, old := range b.Claims.Rows {
				// the same claim is found by its id, and by its words when its id was renamed
				cur, ok := nextRows[old.ID]
				if !ok || normalizeClaim(cur.Claim) != normalizeClaim(old.Claim) {
					cur, ok = nextByText[normalizeClaim(old.Claim)]
				}
				if !ok {
					same = false
					continue
				}
				if lost := lostRefs(refKeys(old.Refs), refKeys(cur.Refs)); lost != "" {
					return fmt.Errorf("claims row %s keeps its words but lost its source %s", old.ID, lost)
				}
			}
			if cur, ok := nextLedgers[b.Claims.ID]; ok && same {
				if lost := lostRefs(refKeys(b.Claims.DerivedFrom), refKeys(cur.DerivedFrom)); lost != "" {
					return fmt.Errorf("claims %s keeps its rows but its derived_from lost %s", b.Claims.ID, lost)
				}
			}
		}
		if b.Para != nil {
			cur, ok := nextParas[b.Para.ID]
			if !ok || paraWords(cur) != paraWords(b.Para) {
				continue
			}
			if lost := lostRefCount(paraRefCounts(b.Para), paraRefCounts(cur)); lost != "" {
				return fmt.Errorf("para %s keeps its words but lost its source %s", b.Para.ID, lost)
			}
			if lost := lostRefs(refKeys(b.Para.DerivedFrom), refKeys(cur.DerivedFrom)); lost != "" {
				return fmt.Errorf("para %s keeps its words but its derived_from lost %s", b.Para.ID, lost)
			}
		}
		if b.Transclusion != nil {
			cur, ok := nextTransclusions[b.Transclusion.ID]
			if !ok || normalizeClaim(cur.Quote) != normalizeClaim(b.Transclusion.Quote) {
				continue
			}
			if lost := lostRefs(refKeys([]Ref{b.Transclusion.Ref}), refKeys([]Ref{cur.Ref})); lost != "" {
				return fmt.Errorf("transclusion %s keeps its quote but lost its source %s", b.Transclusion.ID, lost)
			}
			if lost := lostRefs(refKeys(b.Transclusion.DerivedFrom), refKeys(cur.DerivedFrom)); lost != "" {
				return fmt.Errorf("transclusion %s keeps its quote but its derived_from lost %s", b.Transclusion.ID, lost)
			}
		}
		if b.Chart != nil {
			cur, ok := nextCharts[b.Chart.ID]
			if !ok || jsonWithoutDerived(b.Chart) != jsonWithoutDerived(cur) {
				continue
			}
			if lost := lostRefs(refKeys(b.Chart.DerivedFrom), refKeys(cur.DerivedFrom)); lost != "" {
				return fmt.Errorf("chart %s is unchanged but its derived_from lost %s", b.Chart.ID, lost)
			}
		}
		if b.Graph != nil {
			cur, ok := nextGraphs[b.Graph.ID]
			if !ok || jsonWithoutDerived(b.Graph) != jsonWithoutDerived(cur) {
				continue
			}
			if lost := lostRefs(refKeys(b.Graph.DerivedFrom), refKeys(cur.DerivedFrom)); lost != "" {
				return fmt.Errorf("graph %s is unchanged but its derived_from lost %s", b.Graph.ID, lost)
			}
		}
		if b.Scene != nil {
			cur, ok := nextScenes[b.Scene.ID]
			if !ok || jsonWithoutDerived(b.Scene) != jsonWithoutDerived(cur) {
				continue
			}
			if lost := lostRefs(refKeys(b.Scene.DerivedFrom), refKeys(cur.DerivedFrom)); lost != "" {
				return fmt.Errorf("scene %s is unchanged but its derived_from lost %s", b.Scene.ID, lost)
			}
		}
	}
	return nil
}

func jsonWithoutDerived(v any) string {
	switch x := v.(type) {
	case *Chart:
		cp := *x
		cp.DerivedFrom = nil
		raw, _ := json.Marshal(cp)
		return string(raw)
	case *Graph:
		cp := *x
		cp.DerivedFrom = nil
		raw, _ := json.Marshal(cp)
		return string(raw)
	case *Scene:
		cp := *x
		cp.DerivedFrom = nil
		raw, _ := json.Marshal(cp)
		return string(raw)
	}
	return ""
}

// refKeys is the set of refs, each by source and selector.
func refKeys(refs []Ref) map[string]int {
	out := map[string]int{}
	for _, r := range refs {
		out[refKey(r)] = 1
	}
	return out
}

// paraRefCounts counts the citations each source and selector has in a para: a para that keeps its words may not keep fewer anchors for one, even when
// another span still cites the source.
func paraRefCounts(p *Para) map[string]int {
	out := map[string]int{}
	for _, s := range p.Spans {
		if s.Ref != nil {
			out[refKey(*s.Ref)]++
		}
	}
	return out
}

// lostRefCount names a ref that has fewer anchors in cur than in old (counts of 1 per ref for a set, the span count for a para).
func lostRefCount(old, cur map[string]int) string {
	var lost []string
	for id, n := range old {
		if cur[id] < n {
			lost = append(lost, id)
		}
	}
	sort.Strings(lost)
	if len(lost) == 0 {
		return ""
	}
	return lost[0]
}

func lostRefs(old, cur map[string]int) string { return lostRefCount(old, cur) }

// paraWords is the text of a para without its citations and its emphasis: what "the words did not change" compares.
func paraWords(p *Para) string {
	var b strings.Builder
	for _, s := range p.Spans {
		b.WriteString(spanText(s))
	}
	return b.String()
}

// ComputeChanged is the host's `changed` block for next against base: the ids of the blocks, claims rows and timeline events it added, retired and reworded,
// computed from the diff, never narrated by the author. `since` names the base revision.
func ComputeChanged(base, next DocV2, since string) Changed {
	b, n := idContents(base), idContents(next)
	out := Changed{Type: BlockChanged, ID: "changed", Since: since, Added: []string{}, Retired: []string{}, Reworded: []string{}}
	for id, content := range n {
		old, ok := b[id]
		switch {
		case !ok:
			out.Added = append(out.Added, id)
		case old != content:
			out.Reworded = append(out.Reworded, id)
		}
	}
	for id := range b {
		if _, ok := n[id]; !ok {
			out.Retired = append(out.Retired, id)
		}
	}
	sort.Strings(out.Added)
	sort.Strings(out.Retired)
	sort.Strings(out.Reworded)
	return out
}

// idContents maps every id of a document (blocks, claims rows, timeline events; not `changed`) to its canonical JSON.
func idContents(doc DocV2) map[string]string {
	out := map[string]string{}
	put := func(id string, v any) {
		if id == "" {
			return
		}
		raw, _ := json.Marshal(v)
		out[id] = string(raw)
	}
	for _, b := range doc.Doc.Content {
		if b.Changed != nil {
			continue
		}
		put(b.ID(), b)
		if b.Claims != nil {
			for _, r := range b.Claims.Rows {
				put(r.ID, r)
			}
		}
		if b.Timeline != nil {
			for _, e := range b.Timeline.Events {
				put(e.ID, e)
			}
		}
		if b.Chart != nil {
			for _, s := range b.Chart.Series {
				put(b.Chart.ID+"."+s.ID, s)
			}
			for _, a := range b.Chart.Annotations {
				put(b.Chart.ID+"."+a.ID, a)
			}
		}
		if b.Graph != nil {
			for _, n := range b.Graph.Nodes {
				put(b.Graph.ID+"."+n.ID, n)
			}
		}
		if b.Scene != nil {
			for _, c := range b.Scene.Cues {
				put(b.Scene.ID+"."+c.ID, c)
			}
		}
	}
	return out
}
