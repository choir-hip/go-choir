package worldmachine

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/te1"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Invariant 4, Law L9 half: whatever the emergent-beat detector proposes, the
// promoter accepts from the same snapshot, and worlds that are not two
// independent public outlets are proposed by neither.
//
// Failure list: the detector counts an outlet the promoter does not (the
// December 2026 friedrich-merz sweep stall: cited outlets), so every sweep
// fails on the same beat; a proxy, wire repeat, Choir host or desk source
// counts as a second outlet; an owner-private source (direct or cited) seeds a
// beat; a case "passes" because the detector saw nothing at all.

type te1Src struct {
	pub    string
	meta   map[string]string
	deskID string
}

// te1World is three offbeat outcome events about one entity, event i backed by
// direct[i]. cited[i], when set, backs a further event that event i cites.
func te1World(direct [3]te1Src, cited [3]*te1Src) *Snapshot {
	t0 := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	snap := &Snapshot{
		Entities: map[string]Entity{
			NewsroomFrontEntityID:    {ID: NewsroomFrontEntityID, Kind: EntityOther},
			NewsroomOffbeatsEntityID: {ID: NewsroomOffbeatsEntityID, Kind: EntityOther, ParentEntityID: NewsroomFrontEntityID},
		},
		Sources:  map[string]Source{},
		Events:   map[string]Event{},
		Backings: map[string]Backing{}, Citations: map[string]Citation{},
	}
	add := func(evID, srcID string, s te1Src, ents []string) {
		snap.Sources[srcID] = Source{ID: srcID, ArrivedAt: t0, OriginPublisher: s.pub, Metadata: s.meta, SourceDeskID: s.deskID, Mentions: ents}
		snap.Events[evID] = Event{Envelope: EventEnvelope{ID: evID, Stroke: StrokeOutcome, AuthorEntityID: CaptureDeskEntityID,
			BackingKind: BackingSources, JoinedEntities: ents, CreatedAt: t0}}
		snap.Backings[srcID] = Backing{EventID: evID, SourceID: srcID}
	}
	for i := range direct {
		evID := fmt.Sprintf("ev-%d", i)
		add(evID, fmt.Sprintf("src-%d", i), direct[i], []string{"entity:friedrich-merz"})
		if cited[i] != nil {
			// The cited event is about nothing that could cluster on its own.
			add(fmt.Sprintf("ev-cited-%d", i), fmt.Sprintf("src-cited-%d", i), *cited[i], nil)
			snap.Citations["cite-"+evID] = Citation{FromEventID: evID, ToEventID: fmt.Sprintf("ev-cited-%d", i), Kind: "cites", AuthorEntityID: CaptureDeskEntityID, CreatedAt: t0}
		}
	}
	return snap
}

func TestTE1_EmergentBeatDetectorAndPromoterAgree(t *testing.T) {
	pub := func(p ...string) (out [3]te1Src) {
		for i := range out {
			out[i] = te1Src{pub: p[i%len(p)]}
		}
		return out
	}
	private := func(base [3]te1Src, meta map[string]string) [3]te1Src {
		base[0].meta = meta
		return base
	}
	apnews := &te1Src{pub: "apnews.com"}
	cases := []struct {
		name    string
		direct  [3]te1Src
		cited   [3]*te1Src
		propose bool // the detector must propose (keeps the case non-vacuous)
		refuse  bool // the detector must propose nothing
	}{
		{name: "two outlets", direct: pub("reuters.com", "apnews.com"), propose: true},
		{name: "cited second outlet", direct: pub("reuters.com"), cited: [3]*te1Src{apnews, apnews, apnews}},
		{name: "wire repeat", direct: pub("reuters.com", "www.reuters.com"), refuse: true},
		{name: "reader proxy of the same outlet", direct: pub("reuters.com", "https://r.jina.ai/https://reuters.com/a"), refuse: true},
		{name: "choir host", direct: pub("reuters.com", "choir.news"), refuse: true},
		{name: "archived choir page", direct: pub("reuters.com", "https://web.archive.org/web/2026/https://choir.news/a"), refuse: true},
		{name: "desk source", direct: [3]te1Src{{pub: "reuters.com"}, {pub: "apnews.com", deskID: "desk:x"}, {pub: "reuters.com"}}, refuse: true},
		{name: "owner private flag", direct: private(pub("reuters.com", "apnews.com", "ft.com"), map[string]string{"owner_private": "TRUE"}), refuse: true},
		{name: "owner private label", direct: private(pub("reuters.com", "apnews.com", "ft.com"), map[string]string{"provenance_labels": "publisher:x,owner_private:mail"}), refuse: true},
		{name: "cited owner private source", direct: pub("reuters.com", "apnews.com", "ft.com"),
			cited: [3]*te1Src{{pub: "bbc.com", meta: map[string]string{"provenance_labels": "owner_private:notebook"}}, nil, nil}, refuse: true},
	}
	var violations []string
	for i, c := range cases {
		snap := te1World(c.direct, c.cited)
		proposals := DetectEmergentBeats(snap, 3, 2)
		if c.propose && len(proposals) != 1 {
			t.Errorf("%s: proposals = %d, want 1", c.name, len(proposals))
		}
		if c.refuse && len(proposals) != 0 {
			t.Errorf("%s: proposed %+v, want none", c.name, proposals)
		}
		for _, p := range proposals {
			wm, _, _ := newCacheTestStore(t)
			if _, _, err := PromoteEmergentBeatWithSnapshot(context.Background(), wm, snap, p, time.Date(2026, 12, 22, 0, 0, i, 0, time.UTC)); err != nil {
				violations = append(violations, fmt.Sprintf("%s: detected %q but the promoter refused it: %v", c.name, p.ProposedSlug, err))
			}
		}
	}
	te1.Verdict(t, "emergent-beat-promoter-l9", violations)
}

// Invariant 4, label half: every surface that decides "owner private" agrees,
// and none is looser than the publication lattice. A label the lattice drops as
// malformed may only ever be treated as more private.
func TestTE1_OwnerPrivatePredicatesAgree(t *testing.T) {
	t.Parallel()
	labels := []string{
		"owner_private:capture", "owner_private:document", "owner_private:evidence", "owner_private:story",
		"owner_private:mail", "owner_private:notebook", " owner_private:mail ", "owner_private:", "owner_private:bad label",
		"OWNER_PRIVATE:mail", "owner_privatemail", "publisher:x", "world_untrusted", "",
	}
	for _, label := range labels {
		want := IsOwnerPrivateLabel(label)
		for name, got := range map[string]bool{
			"labels":           HasOwnerPrivateLabel([]string{"publisher:x", label}),
			"source":           IsOwnerPrivateSource(Source{Metadata: map[string]string{"provenance_labels": "publisher:x," + label}}),
			"entity":           IsOwnerPrivateEntity(Entity{Metadata: map[string]string{"provenance_labels": label}}),
			"event tag":        IsOwnerPrivateEvent(Event{Envelope: EventEnvelope{TopicTags: []string{label}}}),
			"event provenance": IsOwnerPrivateEvent(Event{Envelope: EventEnvelope{ProvenanceLabels: []string{label}}}),
		} {
			if got != want {
				t.Errorf("%q: %s says private=%v, the label predicate says %v", label, name, got, want)
			}
		}
		lattice := types.NewLabelSet(label).OwnerPrivate()
		if lattice && !want {
			t.Errorf("%q: the lattice calls it owner private and the world machine does not", label)
		}
		if len(types.NewLabelSet(label)) == 1 && lattice != want {
			t.Errorf("%q is a valid label: lattice private=%v, world machine private=%v", label, lattice, want)
		}
	}
}
