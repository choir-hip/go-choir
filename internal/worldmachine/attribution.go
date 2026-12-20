package worldmachine

// K20 station C1: shadow source attribution.
//
// Attribute is a pure function of stored relations in the style of the K9 views
// (L1, L5): it reads a Snapshot, mutates nothing, writes nothing and gives the
// same answer to anyone holding the same inputs. It says which source
// providers' reporting a window's published stories stood on, and in what
// proportion. It is a measurement, not a payment: no account, no balance, no
// ledger and no money exists in it (docs/design/autocapital-compute-credits-and-source-matching-2026-12-20.md
// section 5; docs/definitions/choir-autocapital-compute-source-credits-2026-12-20.md
// station C1).
//
// It reads the same hypergraph K9 keeps (wm_source, wm_event, wm_backing,
// wm_citation) and reuses Law L9's UnderlyingOutlets for the traversal, so a
// cited Choir story is credited to the external outlets beneath it and Choir
// itself is never credited. It adds no view to K9 and changes none.
//
// The rules, each measured by slice 1 against the real graph:
//
//	story v      a Texture revision event (textureRevEventPrefix) created in the
//	             window, not owner-private
//	refs R(v)    the targets v cites by a corroborating citation (L9's rule: the
//	             citing event's own author), weight g: a pinned transclusion 1.0,
//	             any other corroborating citation 0.5
//	origin(r)    UnderlyingOutlets(r), then each source beneath it resolved to
//	             the origin of its near-duplicate set: among sources of one
//	             story that are near-duplicates of one another (same doc_hash, or
//	             vectors at or above NearDuplicateCosine, or the same title of
//	             at least MinTitleTokens words) the EARLIEST capture is the
//	             origin and every later copy is re-credited to its publisher
//	             (ties break on the source id, never on map order)
//	provider     the origin publisher, or its ownership group when the inputs
//	             claim one (an unclaimed domain is its own group)
//	c(v)         1 when two or more providers stand under v, else Kappa
//	w(v,p)       c(v) * sum over r with p in origin(r) of g(r)/|origin(r)|
//	             / sum over refs with an origin of g(r)
//	mass(v,p)    (Lambda + (1-Lambda)*damp(A)) * w(v,p) * rep(p)
//	A(v)         k-anonymous listening seconds, counted only when at least
//	             MinListeners listeners contributed; damp(A) = ln(1+A/scale)
//	rep(p)       the supplied reputation, clamped to [RepMin, RepMax], else 1
//
// Starting values are guesses that the shadow report replaces with
// measurements (CLAUDE.md: a limit we learned is not a limit we invented).

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"
)

// AttributionWindow is the half-open interval [Start, End) of story creation
// times attributed together (an epoch).
type AttributionWindow struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// AttentionAggregate is the k-anonymous listening of one story: how many
// distinct listeners and their summed seconds, each capped at the story's
// length and quantised by the caller (the WM8 aggregate seam). It carries no
// listener identity.
type AttentionAggregate struct {
	Listeners int     `json:"listeners"`
	Seconds   float64 `json:"seconds"`
}

// AttributionInputs are the aggregates Attribute is given besides the graph.
// Every field is optional; empty means no listening, neutral reputation and no
// claimed ownership.
type AttributionInputs struct {
	// Attention is keyed by story event id.
	Attention map[string]AttentionAggregate
	// Reputation is keyed by provider (K9 CorpusReputation score; 1.0 neutral).
	Reputation map[string]float64
	// Groups maps a publisher domain to the ownership group that claimed it.
	Groups map[string]string
}

// AttributionParams are the tunable starting values of the rules above.
type AttributionParams struct {
	Kappa                 float64 `json:"kappa"`
	Lambda                float64 `json:"lambda"`
	AttentionScaleSeconds float64 `json:"attention_scale_seconds"`
	RepMin                float64 `json:"rep_min"`
	RepMax                float64 `json:"rep_max"`
	NearDuplicateCosine   float64 `json:"near_duplicate_cosine"`
	// KeepNearDuplicates turns the origin rule off: every copy keeps its own
	// publisher. It exists for the shadow report's counterfactual (what the
	// shares would be if mirrors were credited); the default, false, applies
	// the rule.
	KeepNearDuplicates bool    `json:"keep_near_duplicates,omitempty"`
	MinTitleTokens     int     `json:"min_title_tokens"`
	MinListeners       int     `json:"min_listeners"`
	PinnedWeight       float64 `json:"pinned_weight"`
	CitedWeight        float64 `json:"cited_weight"`
}

// DefaultAttributionParams returns the design's starting values (section 5).
func DefaultAttributionParams() AttributionParams {
	return AttributionParams{
		Kappa: 0.5, Lambda: 0.3, AttentionScaleSeconds: 3600, RepMin: 0.5, RepMax: 1.5,
		NearDuplicateCosine: 0.95, MinTitleTokens: 5, MinListeners: MinAnonAggregateK,
		PinnedWeight: 1.0, CitedWeight: 0.5,
	}
}

// ProviderShare is one provider's share of the window's attributed mass.
type ProviderShare struct {
	Provider string  `json:"provider"`
	Share    float64 `json:"share"`
	Mass     float64 `json:"mass"`
	// Stories is how many stories gave this provider mass.
	Stories int `json:"stories"`
}

// ConcentrationMetrics describes how the shares are spread.
type ConcentrationMetrics struct {
	Providers int     `json:"providers"`
	Gini      float64 `json:"gini"`
	Top1      float64 `json:"top1"`
	Top5      float64 `json:"top5"`
	Top20     float64 `json:"top20"`
}

// AttributionDiagnostics counts what the rules did, so a reader sees a
// diagnosis and not only a list (station C1's delta: how many citation sets
// hold near-duplicate or mirrored sources and how earliest capture resolved
// them).
type AttributionDiagnostics struct {
	StoriesConsidered    int `json:"stories_considered"`
	StoriesAttributed    int `json:"stories_attributed"`
	StoriesWithoutOrigin int `json:"stories_without_origin"`
	// StoriesSingleGroup rested on one provider and were discounted by kappa.
	StoriesSingleGroup int `json:"stories_single_group"`
	// RefsWithoutOrigin are cited targets with no external outlet beneath them
	// (an own-host story with none, a link-only or desk-made source).
	RefsWithoutOrigin int `json:"refs_without_origin"`

	CitationSetsWithNearDuplicates int `json:"citation_sets_with_near_duplicates"`
	CitationSetsWithMirrors        int `json:"citation_sets_with_mirrors"`
	// MirrorPublishersCollapsed counts publishers re-credited to the publisher
	// of the earliest capture of their near-duplicate set.
	MirrorPublishersCollapsed  int `json:"mirror_publishers_collapsed"`
	EarliestCaptureResolutions int `json:"earliest_capture_resolutions"`
	OwnershipGroupsCollapsed   int `json:"ownership_groups_collapsed"`

	// StoriesClearingK had listening from at least MinListeners listeners;
	// SubFloorStories had a listening aggregate below that floor.
	StoriesClearingK int `json:"stories_clearing_k"`
	SubFloorStories  int `json:"sub_floor_stories"`
	// ProvidersSubFloorOnly are providers none of whose stories cleared k.
	ProvidersSubFloorOnly int `json:"providers_sub_floor_only"`
}

// Attribution is the result of Attribute: deterministic for its inputs, and
// carrying the digest of them.
type Attribution struct {
	Window        AttributionWindow      `json:"window"`
	Params        AttributionParams      `json:"params"`
	Shares        []ProviderShare        `json:"shares"`
	Concentration ConcentrationMetrics   `json:"concentration"`
	Diagnostics   AttributionDiagnostics `json:"diagnostics"`
	Digest        string                 `json:"digest"`
}

type attrRef struct {
	target string
	g      float64
}

// Attribute computes the shadow attribution of the stories created in window.
// It is pure: snap is read, never written, and a nil snap gives an empty result.
func Attribute(snap *Snapshot, window AttributionWindow, in AttributionInputs, p AttributionParams) Attribution {
	out := Attribution{Window: AttributionWindow{Start: window.Start.UTC(), End: window.End.UTC()}, Params: p, Shares: []ProviderShare{}}
	if snap != nil {
		attributeInto(&out, snap, in, p)
	}
	out.Concentration = concentrationOf(out.Shares)
	out.Digest = attributionDigest(out)
	return out
}

func attributeInto(out *Attribution, snap *Snapshot, in AttributionInputs, p AttributionParams) {
	d := &out.Diagnostics

	backingsByEvent := make(map[string][]string, len(snap.Backings))
	for srcID, b := range snap.Backings {
		backingsByEvent[b.EventID] = append(backingsByEvent[b.EventID], srcID)
	}
	for _, ids := range backingsByEvent {
		sort.Strings(ids)
	}

	// Corroborating citations by citing event, by L9's own rule: only content
	// and transclusion citations authored by the citing event's own author.
	refsByStory := map[string]map[string]float64{}
	for _, c := range snap.Citations {
		if !isCorroboratingCitation(c.Kind) {
			continue
		}
		fromEv, ok := snap.Events[c.FromEventID]
		if !ok || IsOwnerPrivateEvent(fromEv) {
			continue
		}
		if a := strings.TrimSpace(c.AuthorEntityID); a == "" || a != fromEv.Envelope.AuthorEntityID {
			continue
		}
		g := p.CitedWeight
		if strings.TrimSpace(c.Kind) == CiteTranscludes {
			g = p.PinnedWeight
		}
		m := refsByStory[c.FromEventID]
		if m == nil {
			m = map[string]float64{}
			refsByStory[c.FromEventID] = m
		}
		if g > m[c.ToEventID] {
			m[c.ToEventID] = g
		}
	}

	var stories []string
	for id, ev := range snap.Events {
		if !strings.HasPrefix(id, textureRevEventPrefix) || IsOwnerPrivateEvent(ev) {
			continue
		}
		at := ev.Envelope.CreatedAt
		if at.Before(out.Window.Start) || !at.Before(out.Window.End) {
			continue
		}
		stories = append(stories, id)
	}
	sort.Strings(stories)
	d.StoriesConsidered = len(stories)

	type acc struct {
		mass    float64
		stories int
		heard   bool
	}
	mass := map[string]*acc{}

	for _, storyID := range stories {
		refMap := refsByStory[storyID]
		refs := make([]attrRef, 0, len(refMap))
		for target, g := range refMap {
			if target == storyID {
				continue
			}
			if tev, ok := snap.Events[target]; !ok || IsOwnerPrivateEvent(tev) {
				continue
			}
			refs = append(refs, attrRef{target: target, g: g})
		}
		sort.Slice(refs, func(i, j int) bool { return refs[i].target < refs[j].target })

		res := attributeStory(snap, backingsByEvent, refs, in, p)
		d.RefsWithoutOrigin += res.refsWithoutOrigin
		if res.dupClusters > 0 {
			d.CitationSetsWithNearDuplicates++
		}
		if res.mirrorClusters > 0 {
			d.CitationSetsWithMirrors++
		}
		d.MirrorPublishersCollapsed += res.mirrorsCollapsed
		d.EarliestCaptureResolutions += res.mirrorClusters
		if len(res.weights) == 0 {
			d.StoriesWithoutOrigin++
			continue
		}
		d.StoriesAttributed++
		if res.groupsCollapsed {
			d.OwnershipGroupsCollapsed++
		}
		c := 1.0
		if len(res.weights) < 2 {
			c = p.Kappa
			d.StoriesSingleGroup++
		}
		damp := 0.0
		heard := false
		if att, ok := in.Attention[storyID]; ok {
			if att.Listeners >= p.MinListeners && p.MinListeners > 0 {
				heard = true
				d.StoriesClearingK++
				if att.Seconds > 0 && !math.IsNaN(att.Seconds) && !math.IsInf(att.Seconds, 0) && p.AttentionScaleSeconds > 0 {
					damp = math.Log1p(att.Seconds / p.AttentionScaleSeconds)
				}
			} else {
				d.SubFloorStories++
			}
		}
		mult := p.Lambda + (1-p.Lambda)*damp

		providers := make([]string, 0, len(res.weights))
		for prov := range res.weights {
			providers = append(providers, prov)
		}
		sort.Strings(providers)
		for _, prov := range providers {
			rep := 1.0
			if r, ok := in.Reputation[prov]; ok && !math.IsNaN(r) {
				rep = math.Min(math.Max(r, p.RepMin), p.RepMax)
			}
			m := mult * c * res.weights[prov] * rep
			if m <= 0 {
				continue
			}
			a := mass[prov]
			if a == nil {
				a = &acc{}
				mass[prov] = a
			}
			a.mass += m
			a.stories++
			a.heard = a.heard || heard
		}
	}

	var total float64
	names := make([]string, 0, len(mass))
	for prov, a := range mass {
		names = append(names, prov)
		_ = a
	}
	sort.Strings(names)
	for _, prov := range names {
		total += mass[prov].mass
	}
	if total <= 0 {
		return
	}
	for _, prov := range names {
		a := mass[prov]
		if !a.heard {
			d.ProvidersSubFloorOnly++
		}
		out.Shares = append(out.Shares, ProviderShare{Provider: prov, Share: round12(a.mass / total), Mass: round12(a.mass), Stories: a.stories})
	}
	sort.SliceStable(out.Shares, func(i, j int) bool {
		if out.Shares[i].Share != out.Shares[j].Share {
			return out.Shares[i].Share > out.Shares[j].Share
		}
		return out.Shares[i].Provider < out.Shares[j].Provider
	})
}

type storyResult struct {
	// weights is w(v,p) before c(v): sums to 1 over providers.
	weights           map[string]float64
	refsWithoutOrigin int
	dupClusters       int
	mirrorClusters    int
	mirrorsCollapsed  int
	groupsCollapsed   bool
}

type attrSource struct {
	id  string
	pub string
	src Source
}

// attributeStory resolves one story's references to providers.
func attributeStory(snap *Snapshot, backingsByEvent map[string][]string, refs []attrRef, in AttributionInputs, p AttributionParams) storyResult {
	res := storyResult{}
	type refSources struct {
		ref     attrRef
		sources []string // source ids
	}
	var withOrigin []refSources
	all := map[string]attrSource{}
	for _, r := range refs {
		oc := UnderlyingOutlets(snap, r.target)
		if len(oc.Outlets) == 0 {
			res.refsWithoutOrigin++
			continue
		}
		outlets := make(map[string]bool, len(oc.Outlets))
		for _, o := range oc.Outlets {
			outlets[o] = true
		}
		rs := refSources{ref: r}
		seen := map[string]bool{}
		for _, evID := range oc.VisitedEvents {
			for _, sid := range backingsByEvent[evID] {
				if seen[sid] {
					continue
				}
				src, ok := snap.Sources[sid]
				if !ok || IsOwnerPrivateSource(src) || strings.TrimSpace(src.SourceDeskID) != "" {
					continue
				}
				pub := sanitizeExternalPublisher(src.OriginPublisher)
				if pub == "" || !outlets[pub] {
					continue
				}
				seen[sid] = true
				rs.sources = append(rs.sources, sid)
				all[sid] = attrSource{id: sid, pub: pub, src: src}
			}
		}
		sort.Strings(rs.sources)
		if len(rs.sources) == 0 {
			res.refsWithoutOrigin++
			continue
		}
		withOrigin = append(withOrigin, rs)
	}
	if len(withOrigin) == 0 {
		return res
	}

	// Near-duplicate sets over every source beneath the story's references.
	ids := make([]string, 0, len(all))
	for id := range all {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	parent := make(map[string]string, len(ids))
	for _, id := range ids {
		parent[id] = id
	}
	var find func(string) string
	find = func(x string) string {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	titles := make(map[string]string, len(ids))
	for _, id := range ids {
		titles[id] = normalizedTitle(all[id].src.Metadata["title"], p.MinTitleTokens)
	}
	for i := 0; i < len(ids) && !p.KeepNearDuplicates; i++ {
		for j := i + 1; j < len(ids); j++ {
			if nearDuplicate(all[ids[i]].src, all[ids[j]].src, titles[ids[i]], titles[ids[j]], p.NearDuplicateCosine) {
				if ri, rj := find(ids[i]), find(ids[j]); ri != rj {
					if ri < rj {
						parent[rj] = ri
					} else {
						parent[ri] = rj
					}
				}
			}
		}
	}
	members := map[string][]string{}
	for _, id := range ids {
		r := find(id)
		members[r] = append(members[r], id)
	}
	// The origin of a set is its earliest capture; ties break on the source id.
	originOf := map[string]string{}
	roots := make([]string, 0, len(members))
	for r := range members {
		roots = append(roots, r)
	}
	sort.Strings(roots)
	for _, r := range roots {
		set := members[r]
		best := set[0]
		for _, id := range set[1:] {
			a, b := all[id].src.ArrivedAt, all[best].src.ArrivedAt
			if a.Before(b) || (a.Equal(b) && id < best) {
				best = id
			}
		}
		for _, id := range set {
			originOf[id] = best
		}
		if len(set) > 1 {
			res.dupClusters++
			pubs := map[string]bool{}
			for _, id := range set {
				pubs[all[id].pub] = true
			}
			if len(pubs) > 1 {
				res.mirrorClusters++
				res.mirrorsCollapsed += len(pubs) - 1
			}
		}
	}

	provider := func(sid string) string {
		pub := all[originOf[sid]].pub
		if g := strings.TrimSpace(in.Groups[pub]); g != "" {
			return g
		}
		return pub
	}

	var sumG float64
	perProvider := map[string]float64{}
	rawPubs, groups := map[string]bool{}, map[string]bool{}
	for _, rs := range withOrigin {
		origin := map[string]bool{}
		for _, sid := range rs.sources {
			origin[provider(sid)] = true
			rawPubs[all[originOf[sid]].pub] = true
		}
		sumG += rs.ref.g
		share := rs.ref.g / float64(len(origin))
		for prov := range origin {
			perProvider[prov] += share
			groups[prov] = true
		}
	}
	if sumG <= 0 {
		return res
	}
	res.groupsCollapsed = len(rawPubs) > len(groups)
	res.weights = make(map[string]float64, len(perProvider))
	for prov, v := range perProvider {
		res.weights[prov] = v / sumG
	}
	return res
}

// nearDuplicate reports whether two sources are copies of one report: the same
// document hash, vectors at or above cosine, or the same title of enough words.
func nearDuplicate(a, b Source, titleA, titleB string, cosine float64) bool {
	if h := strings.TrimSpace(a.Metadata["doc_hash"]); h != "" && h == strings.TrimSpace(b.Metadata["doc_hash"]) {
		return true
	}
	if titleA != "" && titleA == titleB {
		return true
	}
	if cosine > 0 && cosineSimilarity(a.Vector, b.Vector) >= cosine {
		return true
	}
	return false
}

func cosineSimilarity(a, b []float64) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// normalizedTitle lowercases a title and keeps its letters and digits as words;
// a title shorter than minTokens words is too weak to identify a copy and
// returns "".
func normalizedTitle(title string, minTokens int) string {
	fields := strings.FieldsFunc(strings.ToLower(title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if minTokens <= 0 || len(fields) < minTokens {
		return ""
	}
	return strings.Join(fields, " ")
}

func round12(x float64) float64 { return math.Round(x*1e12) / 1e12 }

// Concentration describes the spread of shares: how many providers, their Gini
// coefficient (0 equal, near 1 one provider takes all) and the share held by
// the top 1, 5 and 20.
func Concentration(shares []float64) ConcentrationMetrics {
	m := ConcentrationMetrics{Providers: len(shares)}
	if len(shares) == 0 {
		return m
	}
	desc := append([]float64(nil), shares...)
	sort.Sort(sort.Reverse(sort.Float64Slice(desc)))
	top := func(k int) float64 {
		var s float64
		for i := 0; i < k && i < len(desc); i++ {
			s += desc[i]
		}
		return round12(s)
	}
	m.Top1, m.Top5, m.Top20 = top(1), top(5), top(20)
	var sum, weighted float64
	n := float64(len(desc))
	for i := len(desc) - 1; i >= 0; i-- { // ascending order, rank 1..n
		rank := float64(len(desc) - i)
		sum += desc[i]
		weighted += rank * desc[i]
	}
	if sum > 0 {
		m.Gini = round12(2*weighted/(n*sum) - (n+1)/n)
		if m.Gini < 0 {
			m.Gini = 0
		}
	}
	return m
}

func concentrationOf(shares []ProviderShare) ConcentrationMetrics {
	v := make([]float64, len(shares))
	for i, s := range shares {
		v[i] = s.Share
	}
	return Concentration(v)
}

func attributionDigest(a Attribution) string {
	h := sha256.New()
	fmt.Fprintf(h, "window %s %s\n", a.Window.Start.Format(time.RFC3339Nano), a.Window.End.Format(time.RFC3339Nano))
	fmt.Fprintf(h, "params %.12g %.12g %.12g %.12g %.12g %.12g %d %d %.12g %.12g %t\n", a.Params.Kappa, a.Params.Lambda, a.Params.AttentionScaleSeconds,
		a.Params.RepMin, a.Params.RepMax, a.Params.NearDuplicateCosine, a.Params.MinTitleTokens, a.Params.MinListeners, a.Params.PinnedWeight, a.Params.CitedWeight, a.Params.KeepNearDuplicates)
	for _, s := range a.Shares {
		fmt.Fprintf(h, "share %s %.12f %.12f %d\n", s.Provider, s.Share, s.Mass, s.Stories)
	}
	d := a.Diagnostics
	fmt.Fprintf(h, "diag %d %d %d %d %d %d %d %d %d %d %d %d %d\n", d.StoriesConsidered, d.StoriesAttributed, d.StoriesWithoutOrigin, d.StoriesSingleGroup,
		d.RefsWithoutOrigin, d.CitationSetsWithNearDuplicates, d.CitationSetsWithMirrors, d.MirrorPublishersCollapsed, d.EarliestCaptureResolutions,
		d.OwnershipGroupsCollapsed, d.StoriesClearingK, d.SubFloorStories, d.ProvidersSubFloorOnly)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}
