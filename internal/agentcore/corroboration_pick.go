package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/jevrecord"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
)

// A corroboration search returns some forty results, and the first from
// another outlet is usually about something else. Jev says which results
// report the event the search was for, so the page that is read is one that
// can corroborate it
// (docs/problems/paper-corroboration-reads-the-wrong-page-2026-12-24.md).

const (
	corroborationPickSite = "corroboration_pick"

	corroborationPickSame  = "same"
	corroborationPickCopy  = "copy"
	corroborationPickOther = "other"

	// corroborationPickTimeout is a deadline, inside the search's own: when
	// Jev does not answer in it the results are read in the search's order.
	corroborationPickTimeout = 8 * time.Second
	// corroborationPickMinRemaining reserves enough of the search deadline
	// for page fetches; with less remaining, Jev is skipped and the results
	// are read in search order.
	corroborationPickMinRemaining = 4 * time.Second
)

// corroborationSubject is the event a search is for, in public text only.
type corroborationSubject struct {
	Headline string
	Lead     string
	Outlets  []string
	LastSeen string
}

// corroborationSubjectOf describes view's event from the members the
// visibility check read as public. The caller has already passed that check.
func (rt *Runtime) corroborationSubjectOf(ctx context.Context, view eventShadowView, query string, metaCache map[string]routerCaptureMeta) corroborationSubject {
	s := corroborationSubject{Headline: query}
	seen := map[string]bool{}
	for _, m := range view.Members {
		if m.Tentative {
			continue
		}
		meta := rt.readRouterCaptureMeta(ctx, m.CaptureID, metaCache)
		if !meta.Verified || !meta.Public {
			continue
		}
		if s.Lead == "" {
			s.Lead = strings.TrimSpace(meta.Lead)
		}
		if o := wmCapturePublisherKey(meta.URL, ""); o != "" && !seen[o] {
			seen[o] = true
			s.Outlets = append(s.Outlets, o)
		}
	}
	if !view.LastSeen.IsZero() {
		s.LastSeen = view.LastSeen.UTC().Format(time.RFC3339)
	}
	return s
}

// pickCorroborationResults returns the results worth reading, best first:
// those Jev says report the event as another outlet's own report. One call
// carries every result. An empty list means no result reports the event, and
// then nothing is read. When Jev gives no usable answer the results come back
// as they were, so a search never fails for want of a judge.
func (rt *Runtime) pickCorroborationResults(ctx context.Context, subject corroborationSubject, decisionID string, results []researchtools.SearchLeadHit) []researchtools.SearchLeadHit {
	if len(results) == 0 || rt.candidateJudge == nil {
		return results
	}
	event := map[string]any{"headline": intakeClip(subject.Headline, 200)}
	if subject.Lead != "" {
		event["text"] = intakeClip(subject.Lead, 600)
	}
	if len(subject.Outlets) > 0 {
		event["outlets"] = subject.Outlets
	}
	if subject.LastSeen != "" {
		event["last_seen"] = subject.LastSeen
	}
	job := newJevJob(corroborationPickSite, map[string]any{
		"task":  "state.event is one news event, as the outlets in state.event.outlets reported it. Each entry of state.results is a web search result, in any language. For each, decide whether it is another outlet's report of that same event. " + eventDefinition,
		"event": event,
	})
	job.Map("results")
	for i, r := range results {
		name := fmt.Sprintf("r%d", i+1)
		entry := map[string]any{"title": intakeClip(r.Title, 200), "outlet": strictPublisherKey(r.URL, "")}
		if s := strings.TrimSpace(r.Snippet); s != "" {
			entry["snippet"] = intakeClip(s, 300)
		}
		if r.PublishedAt != "" {
			entry["published"] = r.PublishedAt
		}
		job.Entry("results", name, entry)
		q, _ := json.Marshal(map[string]any{
			"type":         "choice",
			"instructions": "What is state.results." + name + " to state.event?",
			"criteria": map[string]string{
				corroborationPickSame:  "Another outlet's own report of the same event.",
				corroborationPickCopy:  "A reprint, excerpt, link or automatic summary of the report in state.event.",
				corroborationPickOther: "Another event, an earlier or later one, a background or topic page, or not a report.",
			},
		})
		job.Ask(name, q, decisionID, jevRef{Group: "results", Key: name})
	}
	timeout := corroborationPickTimeout
	if dl, ok := ctx.Deadline(); ok {
		rem := time.Until(dl)
		if rem <= corroborationPickMinRemaining {
			log.Printf("capture router: corroboration pick %s: only %s left in search deadline, reading in search order", decisionID, rem.Round(time.Millisecond))
			return results
		}
		timeout = min(timeout, rem/2)
	}
	raw, err := rt.judgeJevJob(ctx, jevrecord.Meta{Site: corroborationPickSite, DecisionID: decisionID, Scope: judgmentScopeIntakeLabels}, timeout, job)
	if err != nil {
		log.Printf("capture router: corroboration pick %s: no answer, reading in search order: %v", decisionID, err)
		return results
	}
	var dist struct {
		Answers map[string]struct {
			Choice        string             `json:"choice"`
			Probabilities map[string]float64 `json:"probabilities"`
		} `json:"answers"`
	}
	if err := json.Unmarshal(raw, &dist); err != nil {
		log.Printf("capture router: corroboration pick %s: unreadable answer, reading in search order: %v", decisionID, err)
		return results
	}
	type pick struct {
		hit researchtools.SearchLeadHit
		p   float64
	}
	var picks []pick
	answered, copies := 0, 0
	for i, r := range results {
		a := dist.Answers[fmt.Sprintf("r%d", i+1)]
		switch strings.TrimSpace(a.Choice) {
		case corroborationPickSame:
			p, ok := a.Probabilities[corroborationPickSame]
			if !ok || math.IsNaN(p) || math.IsInf(p, 0) || p < 0 || p > 1 {
				continue
			}
			answered++
			if p >= eventTentativeP {
				picks = append(picks, pick{r, p})
			}
		case corroborationPickCopy:
			answered++
			copies++
		case corroborationPickOther:
			answered++
		}
	}
	if answered == 0 {
		log.Printf("capture router: corroboration pick %s: no result was answered, reading in search order", decisionID)
		return results
	}
	sort.SliceStable(picks, func(i, j int) bool { return picks[i].p > picks[j].p })
	best := 0.0
	out := make([]researchtools.SearchLeadHit, 0, len(picks))
	for _, p := range picks {
		best = max(best, p.p)
		out = append(out, p.hit)
	}
	log.Printf("capture router: corroboration pick %s results=%d answered=%d same=%d copies=%d best=%.2f", decisionID, len(results), answered, len(out), copies, best)
	return out
}
