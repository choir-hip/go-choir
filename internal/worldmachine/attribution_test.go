package worldmachine_test

// K20 station C1: Attribute, the pure source-attribution function. Failure list
// (written before the code):
//
//  1. A wire mirror is credited as an origin because it is cited most.
//  2. Earliest capture does not decide the origin of a near-duplicate set (the
//     later copy wins, or the choice depends on map order).
//  3. A cited Choir story pays Choir (self-citation) instead of the outlets
//     beneath it (L9), or a citation cycle loops or double-counts.
//  4. A story resting on one ownership group earns as much as a corroborated one.
//  5. Listening below the k floor leaks into the mass.
//  6. Output differs between runs (map order) or the digest ignores a parameter.
//  7. Attribute mutates the snapshot, or reads an owner-private event.
//  8. A story outside the window, or an own-host-only story, earns mass.
//  9. Shares do not sum to one; Gini and the top-k shares are wrong.

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

var updateGolden = flag.Bool("update-attribution-golden", false, "rewrite testdata/attribution_golden.json")

var (
	t0     = time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	author = "desk:texture"
)

// graph builds a Snapshot literal: the pure function reads only stored
// relations, so no store is needed.
type graph struct {
	snap *worldmachine.Snapshot
	n    int
}

func newGraph() *graph {
	return &graph{snap: &worldmachine.Snapshot{
		Entities: map[string]worldmachine.Entity{}, Sources: map[string]worldmachine.Source{},
		Events: map[string]worldmachine.Event{}, Backings: map[string]worldmachine.Backing{},
		Citations: map[string]worldmachine.Citation{}, Supersessions: map[string]string{},
		Settlements: map[string]worldmachine.HorizonSettlement{},
	}}
}

type src struct {
	pub     string
	at      time.Duration // after t0
	docHash string
	title   string
	vec     []float64
	desk    string
}

// capture adds a source and the outcome event it backs, and returns the event id.
func (g *graph) capture(id string, s src) string {
	meta := map[string]string{}
	if s.docHash != "" {
		meta["doc_hash"] = s.docHash
	}
	if s.title != "" {
		meta["title"] = s.title
	}
	sid := "capture:" + id
	g.snap.Sources[sid] = worldmachine.Source{ID: sid, ArrivedAt: t0.Add(s.at), OriginPublisher: s.pub, Vector: s.vec, Metadata: meta, SourceDeskID: s.desk}
	evID := "wm:capture:outcome:" + id
	g.snap.Events[evID] = worldmachine.Event{Envelope: worldmachine.EventEnvelope{ID: evID, AuthorEntityID: "desk:capture", Stroke: worldmachine.StrokeOutcome, CreatedAt: t0.Add(s.at)}}
	g.snap.Backings[sid] = worldmachine.Backing{SourceID: sid, EventID: evID}
	return evID
}

type cite struct {
	to   string
	kind string
}

// story adds a Texture revision event that cites targets.
func (g *graph) story(id string, createdAfter time.Duration, cites ...cite) string {
	evID := "wm:texture_rev:" + id
	g.snap.Events[evID] = worldmachine.Event{Envelope: worldmachine.EventEnvelope{ID: evID, AuthorEntityID: author, Stroke: worldmachine.StrokeOutcome, CreatedAt: t0.Add(createdAfter)}}
	for _, c := range cites {
		g.n++
		g.snap.Citations[fmt.Sprintf("c%d", g.n)] = worldmachine.Citation{FromEventID: evID, ToEventID: c.to, Kind: c.kind, AuthorEntityID: author, CreatedAt: t0.Add(createdAfter)}
	}
	return evID
}

func window() worldmachine.AttributionWindow {
	return worldmachine.AttributionWindow{Start: t0, End: t0.Add(7 * 24 * time.Hour)}
}

func attribute(t *testing.T, g *graph, agg worldmachine.AttributionInputs) worldmachine.Attribution {
	t.Helper()
	return worldmachine.Attribute(g.snap, window(), agg, worldmachine.DefaultAttributionParams())
}

func shareOf(a worldmachine.Attribution, provider string) float64 {
	for _, s := range a.Shares {
		if s.Provider == provider {
			return s.Share
		}
	}
	return 0
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

const (
	trans = worldmachine.CiteTranscludes
	supp  = worldmachine.CiteSupports
)

// Failures 1 and 2: a wire mirror is not an origin; the earliest capture is.
func TestMirrorCollapsesToTheEarliestCapture(t *testing.T) {
	g := newGraph()
	orig := g.capture("orig", src{pub: "reuters.com", at: time.Hour, docHash: "h1"})
	mirror := g.capture("mirror", src{pub: "mirror-news.net", at: 4 * time.Hour, docHash: "h1"})
	other := g.capture("ap", src{pub: "apnews.com", at: time.Hour})
	g.story("s1", 24*time.Hour, cite{orig, trans}, cite{mirror, supp}, cite{other, supp})
	a := attribute(t, g, worldmachine.AttributionInputs{})

	if shareOf(a, "mirror-news.net") != 0 {
		t.Fatalf("a mirror was credited: %+v", a.Shares)
	}
	// reuters: (1.0 pinned + 0.5 mirror re-credited) / (1.0+0.5+0.5) = 0.75; ap 0.25.
	if !near(shareOf(a, "reuters.com"), 0.75) || !near(shareOf(a, "apnews.com"), 0.25) {
		t.Fatalf("shares = %+v", a.Shares)
	}
	d := a.Diagnostics
	if d.CitationSetsWithNearDuplicates != 1 || d.CitationSetsWithMirrors != 1 || d.MirrorPublishersCollapsed != 1 || d.EarliestCaptureResolutions != 1 {
		t.Fatalf("diagnostics = %+v", d)
	}
}

func TestEarliestCaptureWinsWhenTheMirrorWasCapturedFirst(t *testing.T) {
	// The earlier capture is the origin, whatever its domain looks like: the rule
	// is time, not reputation. A tie breaks on the source id, never on map order.
	g := newGraph()
	a1 := g.capture("a", src{pub: "firstseen.org", at: time.Hour, docHash: "h"})
	a2 := g.capture("b", src{pub: "secondseen.org", at: 2 * time.Hour, docHash: "h"})
	a3 := g.capture("c", src{pub: "thirdseen.org", at: 2 * time.Hour, docHash: "h"})
	other := g.capture("o", src{pub: "bbc.com", at: time.Hour})
	g.story("s", 24*time.Hour, cite{a1, supp}, cite{a2, supp}, cite{a3, supp}, cite{other, supp})
	for i := 0; i < 25; i++ {
		a := attribute(t, g, worldmachine.AttributionInputs{})
		if shareOf(a, "firstseen.org") <= 0 || shareOf(a, "secondseen.org") != 0 || shareOf(a, "thirdseen.org") != 0 {
			t.Fatalf("run %d: %+v", i, a.Shares)
		}
	}
}

// The counterfactual the shadow report prints: with the origin rule off, the
// mirror is credited, so a reader sees what the rule is worth.
func TestKeepNearDuplicatesCreditsTheMirror(t *testing.T) {
	g := newGraph()
	orig := g.capture("orig", src{pub: "reuters.com", at: time.Hour, docHash: "h1"})
	mirror := g.capture("mirror", src{pub: "mirror-news.net", at: 4 * time.Hour, docHash: "h1"})
	g.story("s1", 24*time.Hour, cite{orig, supp}, cite{mirror, supp})
	p := worldmachine.DefaultAttributionParams()
	p.KeepNearDuplicates = true
	a := worldmachine.Attribute(g.snap, window(), worldmachine.AttributionInputs{}, p)
	if !near(shareOf(a, "mirror-news.net"), 0.5) {
		t.Fatalf("shares = %+v", a.Shares)
	}
	if def := attribute(t, g, worldmachine.AttributionInputs{}); a.Digest == def.Digest || shareOf(def, "mirror-news.net") != 0 {
		t.Fatalf("default must apply the rule and the digest must bind the setting: %+v", def.Shares)
	}
}

func TestNearDuplicateByVectorAndByTitle(t *testing.T) {
	g := newGraph()
	v := []float64{1, 0, 0.2}
	c1 := g.capture("c1", src{pub: "original-wire.com", at: time.Hour, vec: v})
	c2 := g.capture("c2", src{pub: "aggregator-daily.org", at: 3 * time.Hour, vec: []float64{1, 0.01, 0.2}}) // cosine ~ 1
	t1 := g.capture("t1", src{pub: "paper-one.com", at: time.Hour, title: "Council approves the new harbour bridge plan after a long debate"})
	t2 := g.capture("t2", src{pub: "paper-clone.com", at: 5 * time.Hour, title: "Council approves the NEW harbour bridge plan, after a long debate!"})
	far := g.capture("far", src{pub: "different.com", at: time.Hour, vec: []float64{0, 1, 0}, title: "Something else entirely about weather"})
	g.story("s", 24*time.Hour, cite{c1, supp}, cite{c2, supp}, cite{t1, supp}, cite{t2, supp}, cite{far, supp})
	a := attribute(t, g, worldmachine.AttributionInputs{})
	for _, mirror := range []string{"aggregator-daily.org", "paper-clone.com"} {
		if shareOf(a, mirror) != 0 {
			t.Errorf("%s credited: %+v", mirror, a.Shares)
		}
	}
	for _, orig := range []string{"original-wire.com", "paper-one.com", "different.com"} {
		if shareOf(a, orig) <= 0 {
			t.Errorf("%s not credited: %+v", orig, a.Shares)
		}
	}
	if a.Diagnostics.CitationSetsWithMirrors != 1 || a.Diagnostics.MirrorPublishersCollapsed != 2 {
		t.Fatalf("diagnostics = %+v", a.Diagnostics)
	}
}

// Failure 3: a cited Choir story pays the outlets beneath it (L9), cycle-safe.
func TestCitedChoirStoryExpandsToItsUnderlyingOutlets(t *testing.T) {
	g := newGraph()
	r := g.capture("r", src{pub: "reuters.com", at: time.Hour})
	ap := g.capture("ap", src{pub: "apnews.com", at: time.Hour})
	bbc := g.capture("bbc", src{pub: "bbc.com", at: time.Hour})
	self := g.capture("self", src{pub: "reuters.com", at: time.Hour, desk: "desk:choir-software"}) // internal desk: never an outlet
	s1 := g.story("s1", 12*time.Hour, cite{r, supp}, cite{ap, supp}, cite{self, supp})
	g.story("s3", 36*time.Hour, cite{s1, trans}, cite{bbc, supp})
	a := attribute(t, g, worldmachine.AttributionInputs{})
	// s1: reuters .5 ap .5 (c=1: two groups). s3: s1 ref g=1 over {reuters,ap} .5 each of 1.0;
	// bbc g=.5 → total g 1.5: reuters 1/3, ap 1/3, bbc 1/3 (c=1). Masses: reuters 1/2+1/3, ap same, bbc 1/3.
	total := 2.0 // c(s1)+c(s3)
	wantR := (0.5 + 1.0/3.0) / total
	wantB := (1.0 / 3.0) / total
	if !near(shareOf(a, "reuters.com"), wantR) || !near(shareOf(a, "apnews.com"), wantR) || !near(shareOf(a, "bbc.com"), wantB) {
		t.Fatalf("shares = %+v (want reuters/ap %.6f bbc %.6f)", a.Shares, wantR, wantB)
	}
	for _, s := range a.Shares {
		if strings.Contains(s.Provider, "choir") {
			t.Fatalf("Choir was credited: %+v", s)
		}
	}
}

func TestCitationCycleDoesNotLoopOrDoubleCount(t *testing.T) {
	g := newGraph()
	r := g.capture("r", src{pub: "reuters.com", at: time.Hour})
	ap := g.capture("ap", src{pub: "apnews.com", at: time.Hour})
	a1 := g.story("a", 12*time.Hour, cite{r, supp}, cite{"wm:texture_rev:b", trans})
	g.story("b", 13*time.Hour, cite{ap, supp}, cite{a1, trans})
	done := make(chan worldmachine.Attribution, 1)
	go func() { done <- attribute(t, g, worldmachine.AttributionInputs{}) }()
	select {
	case a := <-done:
		sum := 0.0
		for _, s := range a.Shares {
			sum += s.Share
		}
		if !near(sum, 1) {
			t.Fatalf("shares sum to %v: %+v", sum, a.Shares)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a citation cycle hung Attribute")
	}
}

// Failure 4: independent corroboration. One ownership group is discounted by kappa.
func TestSingleGroupStoryIsDiscountedByKappa(t *testing.T) {
	g := newGraph()
	l := g.capture("l", src{pub: "localgazette.com", at: time.Hour})
	x := g.capture("x", src{pub: "reuters.com", at: time.Hour})
	y := g.capture("y", src{pub: "apnews.com", at: time.Hour})
	g.story("lone", 24*time.Hour, cite{l, supp})
	g.story("two", 24*time.Hour, cite{x, supp}, cite{y, supp})
	p := worldmachine.DefaultAttributionParams()
	a := worldmachine.Attribute(g.snap, window(), worldmachine.AttributionInputs{}, p)
	// masses: lone 0.5 (kappa), reuters .5, ap .5 → each 1/3 of 1.5.
	want := p.Kappa / (p.Kappa + 1)
	if !near(shareOf(a, "localgazette.com"), want) {
		t.Fatalf("lone scoop share = %v, want %v: %+v", shareOf(a, "localgazette.com"), want, a.Shares)
	}
	if a.Diagnostics.StoriesSingleGroup != 1 || a.Diagnostics.StoriesAttributed != 2 {
		t.Fatalf("diagnostics = %+v", a.Diagnostics)
	}
}

func TestOwnershipGroupsCollapseIndependence(t *testing.T) {
	g := newGraph()
	a1 := g.capture("a1", src{pub: "chain-paper-a.com", at: time.Hour})
	a2 := g.capture("a2", src{pub: "chain-paper-b.com", at: time.Hour})
	g.story("s", 24*time.Hour, cite{a1, supp}, cite{a2, supp})
	agg := worldmachine.AttributionInputs{Groups: map[string]string{"chain-paper-a.com": "group:chain", "chain-paper-b.com": "group:chain"}}
	a := attribute(t, g, agg)
	if len(a.Shares) != 1 || a.Shares[0].Provider != "group:chain" || !near(a.Shares[0].Share, 1) {
		t.Fatalf("shares = %+v", a.Shares)
	}
	if a.Diagnostics.StoriesSingleGroup != 1 || a.Diagnostics.OwnershipGroupsCollapsed != 1 {
		t.Fatalf("diagnostics = %+v", a.Diagnostics)
	}
	// Unclaimed, the same two domains are two groups and the story is corroborated.
	b := attribute(t, g, worldmachine.AttributionInputs{})
	if len(b.Shares) != 2 || b.Diagnostics.StoriesSingleGroup != 0 {
		t.Fatalf("unclaimed: %+v", b)
	}
}

// Failure 5: k-anonymous attention.
func TestAttentionBelowTheKFloorContributesNothing(t *testing.T) {
	g := newGraph()
	x := g.capture("x", src{pub: "reuters.com", at: time.Hour})
	y := g.capture("y", src{pub: "apnews.com", at: time.Hour})
	z := g.capture("z", src{pub: "bbc.com", at: time.Hour})
	w := g.capture("w", src{pub: "nytimes.com", at: time.Hour})
	g.story("one", 24*time.Hour, cite{x, supp}, cite{y, supp})
	g.story("two", 24*time.Hour, cite{z, supp}, cite{w, supp})
	base := attribute(t, g, worldmachine.AttributionInputs{})

	below := attribute(t, g, worldmachine.AttributionInputs{Attention: map[string]worldmachine.AttentionAggregate{
		"wm:texture_rev:one": {Listeners: worldmachine.DefaultAttributionParams().MinListeners - 1, Seconds: 1e6},
	}})
	if !reflect.DeepEqual(base.Shares, below.Shares) {
		t.Fatalf("sub-floor attention moved the shares:\n%+v\n%+v", base.Shares, below.Shares)
	}
	if below.Diagnostics.SubFloorStories != 1 {
		t.Fatalf("diagnostics = %+v", below.Diagnostics)
	}

	above := attribute(t, g, worldmachine.AttributionInputs{Attention: map[string]worldmachine.AttentionAggregate{
		"wm:texture_rev:one": {Listeners: 20, Seconds: 7200},
	}})
	if shareOf(above, "reuters.com") <= shareOf(base, "reuters.com") || shareOf(above, "bbc.com") >= shareOf(base, "bbc.com") {
		t.Fatalf("heard story did not gain: base %+v above %+v", base.Shares, above.Shares)
	}
	// Sub-linear: 100x the listening is far less than 100x the mass.
	huge := attribute(t, g, worldmachine.AttributionInputs{Attention: map[string]worldmachine.AttentionAggregate{
		"wm:texture_rev:one": {Listeners: 20, Seconds: 7200 * 100},
	}})
	ratio := (shareOf(huge, "reuters.com") / shareOf(huge, "bbc.com")) / (shareOf(above, "reuters.com") / shareOf(above, "bbc.com"))
	if ratio >= 5 {
		t.Fatalf("attention is not damped: ratio %v", ratio)
	}
}

func TestReputationIsClampedAndNeutralByDefault(t *testing.T) {
	g := newGraph()
	x := g.capture("x", src{pub: "reuters.com", at: time.Hour})
	y := g.capture("y", src{pub: "apnews.com", at: time.Hour})
	g.story("s", 24*time.Hour, cite{x, supp}, cite{y, supp})
	neutral := attribute(t, g, worldmachine.AttributionInputs{})
	if !near(shareOf(neutral, "reuters.com"), 0.5) {
		t.Fatalf("neutral = %+v", neutral.Shares)
	}
	loud := attribute(t, g, worldmachine.AttributionInputs{Reputation: map[string]float64{"reuters.com": 40, "apnews.com": 0.001}})
	// clamp [0.5, 1.5]: 1.5 / (1.5 + 0.5) = 0.75
	if !near(shareOf(loud, "reuters.com"), 0.75) {
		t.Fatalf("clamped = %+v", loud.Shares)
	}
}

// Failures 6, 7 and 8.
func TestAttributeIsPureDeterministicAndScoped(t *testing.T) {
	g := newGraph()
	x := g.capture("x", src{pub: "reuters.com", at: time.Hour})
	y := g.capture("y", src{pub: "apnews.com", at: time.Hour})
	own := g.capture("own", src{pub: "choir.news", at: time.Hour}) // a Choir-owned host is never an outlet
	priv := g.capture("priv", src{pub: "secret-source.com", at: time.Hour})
	pe := g.snap.Events[priv]
	pe.Envelope.TopicTags = []string{"owner_private:abc"}
	g.snap.Events[priv] = pe
	g.story("in", 24*time.Hour, cite{x, supp}, cite{y, supp}, cite{own, supp}, cite{priv, supp})
	g.story("before", -48*time.Hour, cite{x, supp})                // outside the window
	g.story("ownonly", 24*time.Hour, cite{own, supp})              // no external origin
	privStory := g.story("privstory", 24*time.Hour, cite{x, supp}) // an owner-private story
	ev := g.snap.Events[privStory]
	ev.Envelope.ProvenanceLabels = []string{"owner_private:abc"}
	g.snap.Events[privStory] = ev

	before, _ := json.Marshal(g.snap)
	first := attribute(t, g, worldmachine.AttributionInputs{})
	after, _ := json.Marshal(g.snap)
	if string(before) != string(after) {
		t.Fatal("Attribute mutated the snapshot")
	}
	for i := 0; i < 30; i++ {
		again := attribute(t, g, worldmachine.AttributionInputs{})
		if again.Digest != first.Digest || !reflect.DeepEqual(again, first) {
			t.Fatalf("run %d differs:\n%+v\n%+v", i, first, again)
		}
	}
	if len(first.Shares) != 2 || first.Diagnostics.StoriesConsidered != 2 || first.Diagnostics.StoriesAttributed != 1 || first.Diagnostics.StoriesWithoutOrigin != 1 {
		t.Fatalf("scope: %+v", first)
	}
	for _, s := range first.Shares {
		if s.Provider == "secret-source.com" || s.Provider == "choir.news" {
			t.Fatalf("credited %s", s.Provider)
		}
	}
	// The digest binds the parameters.
	p := worldmachine.DefaultAttributionParams()
	p.Kappa = 0.4
	other := worldmachine.Attribute(g.snap, window(), worldmachine.AttributionInputs{}, p)
	if other.Digest == first.Digest {
		t.Fatal("the digest ignores kappa")
	}
}

func TestEmptyInputsAreEmptyNotAPanic(t *testing.T) {
	a := worldmachine.Attribute(nil, window(), worldmachine.AttributionInputs{}, worldmachine.DefaultAttributionParams())
	if len(a.Shares) != 0 || a.Digest == "" {
		t.Fatalf("nil snapshot: %+v", a)
	}
	b := attribute(t, newGraph(), worldmachine.AttributionInputs{})
	if len(b.Shares) != 0 || b.Concentration.Gini != 0 {
		t.Fatalf("empty graph: %+v", b)
	}
}

// Failure 9.
func TestConcentrationMetrics(t *testing.T) {
	eq := worldmachine.Concentration([]float64{0.25, 0.25, 0.25, 0.25})
	if !near(eq.Gini, 0) || !near(eq.Top1, 0.25) || !near(eq.Top5, 1) || !near(eq.Top20, 1) || eq.Providers != 4 {
		t.Fatalf("equal = %+v", eq)
	}
	mono := worldmachine.Concentration([]float64{1, 0, 0, 0})
	if !near(mono.Gini, 0.75) || !near(mono.Top1, 1) { // n=4: (n-1)/n
		t.Fatalf("monopoly = %+v", mono)
	}
	many := make([]float64, 30)
	for i := range many {
		many[i] = 1.0 / 30
	}
	m := worldmachine.Concentration(many)
	if !near(m.Top5, 5.0/30) || !near(m.Top20, 20.0/30) || !near(m.Top1, 1.0/30) {
		t.Fatalf("many = %+v", m)
	}
	if z := worldmachine.Concentration(nil); z.Providers != 0 || z.Gini != 0 {
		t.Fatalf("empty = %+v", z)
	}
}

// The golden file: one fixed snapshot with every rule in play, run over a
// window, pinned as a digest-bearing snapshot. Rewrite with
// go test ./internal/worldmachine -run Golden -update-attribution-golden and
// read the diff: a changed share is a changed rule.
func TestAttributeGolden(t *testing.T) {
	g := newGraph()
	vec := []float64{0.9, 0.1, 0.4}
	reuters := g.capture("reuters", src{pub: "reuters.com", at: time.Hour, docHash: "h-quake", title: "Earthquake strikes the coast"})
	mirror := g.capture("mirror", src{pub: "mirror-news.net", at: 4 * time.Hour, docHash: "h-quake"})
	ap := g.capture("ap", src{pub: "apnews.com", at: 2 * time.Hour, vec: vec})
	agg := g.capture("agg", src{pub: "aggregator-daily.org", at: 3 * time.Hour, vec: []float64{0.9, 0.11, 0.4}})
	bbc := g.capture("bbc", src{pub: "bbc.com", at: 5 * time.Hour})
	local := g.capture("local", src{pub: "localgazette.com", at: 6 * time.Hour})
	ga := g.capture("ga", src{pub: "chain-paper-a.com", at: 7 * time.Hour})
	gb := g.capture("gb", src{pub: "chain-paper-b.com", at: 7 * time.Hour})
	nyt := g.capture("nyt", src{pub: "nytimes.com", at: 8 * time.Hour})
	own := g.capture("own", src{pub: "choir.news", at: 9 * time.Hour})
	s1 := g.story("quake", 24*time.Hour, cite{reuters, trans}, cite{ap, supp}, cite{mirror, supp})
	g.story("scoop", 25*time.Hour, cite{local, supp})
	g.story("followup", 48*time.Hour, cite{s1, trans}, cite{bbc, supp})
	g.story("dup", 49*time.Hour, cite{ap, trans}, cite{agg, supp})
	g.story("chain", 50*time.Hour, cite{ga, supp}, cite{gb, supp}, cite{nyt, supp})
	g.story("selfonly", 51*time.Hour, cite{own, supp})
	g.story("old", -30*time.Hour, cite{bbc, trans})

	in := worldmachine.AttributionInputs{
		Groups: map[string]string{"chain-paper-a.com": "group:chain", "chain-paper-b.com": "group:chain"},
		Attention: map[string]worldmachine.AttentionAggregate{
			"wm:texture_rev:quake": {Listeners: 14, Seconds: 5400},
			"wm:texture_rev:scoop": {Listeners: 3, Seconds: 900}, // below k
			"wm:texture_rev:chain": {Listeners: 6, Seconds: 600},
		},
		Reputation: map[string]float64{"reuters.com": 1.2, "localgazette.com": 0.8},
	}
	got := worldmachine.Attribute(g.snap, window(), in, worldmachine.DefaultAttributionParams())
	raw, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, '\n')
	const path = "testdata/attribution_golden.json"
	if *updateGolden {
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update-attribution-golden once): %v", err)
	}
	if string(want) != string(raw) {
		t.Fatalf("attribution differs from %s; if the rule change is intended, rewrite it and read the diff.\ngot:\n%s", path, raw)
	}
	// The golden is also checked against hand arithmetic where it is simple.
	sum := 0.0
	for _, s := range got.Shares {
		sum += s.Share
	}
	if !near(sum, 1) {
		t.Fatalf("shares sum to %v", sum)
	}
	if shareOf(got, "mirror-news.net") != 0 || shareOf(got, "aggregator-daily.org") != 0 || shareOf(got, "choir.news") != 0 {
		t.Fatalf("a mirror, an aggregator or Choir was credited: %+v", got.Shares)
	}
}
