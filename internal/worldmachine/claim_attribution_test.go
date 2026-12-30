package worldmachine_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
	wm "github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// Failures: duplicated claims or verdicts, dangling or private links, moving
// capture ownership, future leakage, unshrunk ratings, lost lifecycle history.
func attributionFixture(t *testing.T) (*wm.Store, *objectgraph.MemoryStore, wm.AttributedClaimInput) {
	og := objectgraph.NewMemoryStore()
	s := wm.NewStoreReadWrite(og, og, wm.Scope{OwnerID: "test", ComputerID: "wm"}, wm.NewSnapshotCache())
	return s, og, seedAttribution(t, s)
}

func seedAttribution(t *testing.T, s *wm.Store) wm.AttributedClaimInput {
	at := baseTime()
	for _, id := range []string{"speaker", "subject", "private", "reliable", "poor"} {
		mustPutEntity(t, s, wm.Entity{ID: id,
			Kind:      wm.EntityOrg,
			CreatedAt: at,
			Metadata:  map[string]string{"owner_private": fmt.Sprint(id == "private")}})
	}
	mustPutEntity(t, s, wm.Entity{ID: "outlet", Kind: wm.EntityOutlet, OriginPublisher: "news.example", CreatedAt: at})
	for _, id := range []string{"a", "b", "secret", "proof", "capture:raw"} {
		if err := s.Arrive(t.Context(), wm.Source{ID: id,
			BodyRef:         "ref:" + id,
			ArrivedAt:       at,
			OriginPublisher: "news.example",
			Metadata:        map[string]string{"owner_private": fmt.Sprint(id == "secret")}}); err != nil {
			t.Fatal(err)
		}
	}
	return wm.AttributedClaimInput{SpeakerEntityID: "speaker",
		SubjectEntityIDs: []string{"subject"},
		SourceCaptureIDs: []string{"b", "a", "a"},
		StatedAt:         at,
		Statement:        " Tax   falls ",
		DomainTag:        "policy"}
}

func TestAttributedClaim(t *testing.T) {
	ctx := t.Context()
	s, og, in := attributionFixture(t)
	ev, err := wm.RecordAttributedClaim(ctx, s, in)
	if err != nil {
		t.Fatal(err)
	}
	in.Statement = "Tax falls"
	in.SourceCaptureIDs = []string{"a", "b"}
	again, err := wm.RecordAttributedClaim(ctx, s, in)
	if err != nil || !reflect.DeepEqual(ev, again) {
		t.Fatal(again, err)
	}
	st := wm.ClaimSettlementInput{ClaimID: "missing",
		Outcome:            "confirmed",
		ObservedAt:         baseTime().Add(time.Hour),
		EvidenceCaptureIDs: []string{"proof"},
		Rationale:          "Rate was cut"}
	if _, err = wm.SettleAttributedClaim(ctx, s, st); !errors.Is(err, wm.ErrNotFound) {
		t.Fatal(err)
	}
	st.ClaimID = ev.Envelope.ID
	for _, bad := range []string{"secret", "missing"} {
		x := st
		x.EvidenceCaptureIDs = []string{bad}
		if _, err = wm.SettleAttributedClaim(ctx, s, x); err == nil {
			t.Fatal(bad)
		}
	}
	one, err := wm.SettleAttributedClaim(ctx, s, st)
	if err != nil {
		t.Fatal(err)
	}
	two, err := wm.SettleAttributedClaim(ctx, s, st)
	if err != nil || !reflect.DeepEqual(one, two) {
		t.Fatal(err)
	}
	st.Outcome = "refuted"
	if _, err = wm.SettleAttributedClaim(ctx, s, st); !errors.Is(err, wm.ErrConflict) {
		t.Fatal(err)
	}
	snap, err := s.Snapshot(ctx)
	if err != nil || len(snap.Events) != 2 || len(snap.Backings) != 0 {
		t.Fatal(snap, err)
	}
	edges, err := og.ListEdges(ctx, objectgraph.EdgeFilter{})
	if err != nil {
		t.Fatal(err)
	}
	roles := map[string]int{}
	for _, e := range edges {
		var m map[string]any
		if err := json.Unmarshal(e.Metadata, &m); err != nil {
			t.Fatal(err)
		}
		if r, ok := m["relation"].(string); ok {
			roles[r]++
		}
	}
	if !reflect.DeepEqual(roles, map[string]int{"stated_by": 1, "about": 1, "sourced_from": 3, "settled_by": 1}) {
		t.Fatal(roles)
	}
	if wm.CorpusReputation(snap, "speaker").Samples != 1 || wm.CorpusReputation(snap, "outlet").Samples != 1 {
		t.Fatal("missing trust observation")
	}
}

func TestAttributedClaimPrivacy(t *testing.T) {
	s, _, in := attributionFixture(t)
	for _, mutate := range []func(*wm.AttributedClaimInput){
		func(x *wm.AttributedClaimInput) { x.SpeakerEntityID = "private" },
		func(x *wm.AttributedClaimInput) { x.SubjectEntityIDs = []string{"private"} },
		func(x *wm.AttributedClaimInput) { x.SourceCaptureIDs = []string{"missing"} },
		func(x *wm.AttributedClaimInput) { x.SourceCaptureIDs = []string{"secret"} },
		func(x *wm.AttributedClaimInput) { x.ProvenanceLabels = []string{"owner_private:mail"} },
		func(x *wm.AttributedClaimInput) { x.Statement = strings.Repeat("x", 4097) },
		func(x *wm.AttributedClaimInput) { x.Horizon = baseTime().Add(-time.Hour) },
	} {
		x := in
		mutate(&x)
		if _, err := wm.RecordAttributedClaim(t.Context(), s, x); err == nil {
			t.Fatal(x)
		}
	}
	ctx := t.Context()
	if err := s.OpenOutcomeEvent(ctx, wm.Event{Envelope: wm.EventEnvelope{ID: "mix",
		AuthorEntityID: "speaker",
		Stroke:         wm.StrokeOutcome,
		Tense:          wm.TensePast,
		BackingKind:    wm.BackingSources,
		CreatedAt:      baseTime()}}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "secret"} {
		if err := s.Attach(ctx, id, "mix", "speaker", baseTime()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := wm.RecordAttributedClaim(ctx, s, in); err == nil {
		t.Fatal("private sibling")
	}
}

func TestSpeakerDependability(t *testing.T) {
	s, _, in := attributionFixture(t)
	ctx := t.Context()
	for _, speaker := range []string{"speaker", "poor", "reliable"} {
		in.SpeakerEntityID = speaker
		n := 100
		if speaker == "speaker" {
			n = 1
		}
		for i := 0; i < n; i++ {
			in.Statement = fmt.Sprint("claim ", i)
			ev, err := wm.RecordAttributedClaim(ctx, s, in)
			if err != nil {
				t.Fatal(err)
			}
			out := "confirmed"
			if i >= 95 || speaker == "poor" {
				out = "refuted"
			}
			if speaker == "poor" && i == 0 {
				out = "ambiguous"
			}
			if _, err = wm.SettleAttributedClaim(ctx, s, wm.ClaimSettlementInput{ClaimID: ev.Envelope.ID,
				Outcome:            out,
				ObservedAt:         baseTime().Add(time.Duration(i+1) * time.Minute),
				EvidenceCaptureIDs: []string{"proof"},
				Rationale:          "audit"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(snap.Events)
	at := baseTime().Add(2 * time.Hour)
	a, b, c := wm.ComputeSpeakerDependability(snap, "speaker", at), wm.ComputeSpeakerDependability(snap, "reliable", at), wm.ComputeSpeakerDependability(snap, "poor", at)
	if a.DependabilityScore != 2.0/3 ||
		b.DependabilityScore != 96.0/102 ||
		b.EffectiveN != 100 ||
		b.ConfirmedCount != 95 ||
		c.AmbiguousCount != 1 ||
		c.RefutedCount != 99 ||
		c.SettledClaims != 100 ||
		c.DependabilityScore != 1.0/101 ||
		len(c.RecentRefutations) != 5 {
		t.Fatal(a, b, c)
	}
	if d := wm.ComputeSpeakerDependability(snap, "poor", baseTime()); d.TotalClaims != 100 || d.SettledClaims != 0 || d.DependabilityScore != .5 {
		t.Fatal(d)
	}
	if !reflect.DeepEqual(c, wm.ComputeSpeakerDependability(snap, "poor", at)) {
		t.Fatal("unstable")
	}
	after, _ := json.Marshal(snap.Events)
	if string(before) != string(after) {
		t.Fatal("mutation")
	}
}

func TestOntologyLifecycle(t *testing.T) {
	s := newMemoryWM(t)
	ctx := t.Context()
	at := baseTime()
	c := types.OntologyConcept{Kind: "subbeat",
		Label:          "Energy",
		ProposedByDesk: "capture",
		Definition: types.OntologyDefinition{Description: "Energy markets",
			Question:  "Energy?",
			Threshold: .8},
		EvidenceRefs: []string{"metric:1"},
		CreatedAt:    at,
		UpdatedAt:    at}
	record := func(want bool) {
		t.Helper()
		_, err := wm.RecordOntologyConcept(ctx, s, wm.OntologyConceptEventInput{Concept: c})
		if (err == nil) != want {
			t.Fatal(c, err)
		}
	}
	for _, id := range []string{"z", "a"} {
		c.Slug = id
		c.ConceptID = id
		c.State = "active"
		c.ShadowStats = nil
		record(false)
		c.State = "candidate"
		c.ShadowStats = &types.OntologyShadowStats{ShadowSamples: 20, LastEvaluatedAt: at}
		record(true)
		record(true)
		c.State = "active"
		c.ShadowStats = nil
		record(true)
		record(true)
	}
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := wm.ActiveOntologyConcepts(snap, "subbeat")
	if len(got) != 2 || got[0].Slug != "a" || got[0].ShadowStats.ShadowSamples != 20 || len(wm.ActiveOntologyConcepts(snap, "entity_type")) != 0 {
		t.Fatal(got)
	}
	c.State = "retired"
	record(true)
	c.State = "active"
	c.UpdatedAt = at.Add(time.Hour)
	record(false)
	snap, err = s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got = wm.ActiveOntologyConcepts(snap, "subbeat"); len(got) != 1 || got[0].Slug != "z" {
		t.Fatal(got)
	}
}

func TestClaimConcurrentVerdicts(t *testing.T) {
	s, og := newSQLWM(t)
	other := wm.NewStore(og, wm.Scope{OwnerID: "owner-sql", ComputerID: "comp-sql"})
	in := seedAttribution(t, s)
	ctx := t.Context()
	in.SourceCaptureIDs = []string{"raw"}
	ev, err := wm.RecordAttributedClaim(ctx, s, in)
	if err != nil {
		t.Fatal(err)
	}
	in.SourceCaptureIDs = []string{wm.CaptureSourceID("raw")}
	again, err := wm.RecordAttributedClaim(ctx, s, in)
	if err != nil || again.Envelope.ID != ev.Envelope.ID {
		t.Fatal(again, err)
	}
	results := make(chan error, 2)
	for i, outcome := range []string{"confirmed", "refuted"} {
		handle := []*wm.Store{s, other}[i]
		go func() {
			_, err := wm.SettleAttributedClaim(ctx, handle, wm.ClaimSettlementInput{ClaimID: ev.Envelope.ID,
				Outcome:            outcome,
				ObservedAt:         baseTime().Add(time.Hour),
				EvidenceCaptureIDs: []string{"proof"},
				Rationale:          "audit"})
			results <- err
		}()
	}
	a, b := <-results, <-results
	if !(a == nil && errors.Is(b, wm.ErrConflict) || b == nil && errors.Is(a, wm.ErrConflict)) {
		t.Fatal(a, b)
	}
}

func TestClaimEvidenceCutoffAndOutlet(t *testing.T) {
	s, _, in := attributionFixture(t)
	ctx := t.Context()
	at := baseTime()
	mustPutEntity(t, s, wm.Entity{ID: "internal", Kind: wm.EntityOutlet, OriginPublisher: "choir.news", CreatedAt: at})
	if err := s.Arrive(ctx, wm.Source{ID: "late", BodyRef: "ref:late", ArrivedAt: at.Add(time.Hour), OriginPublisher: "choir.news"}); err != nil {
		t.Fatal(err)
	}
	in.SourceCaptureIDs = []string{"late"}
	ev, err := wm.RecordAttributedClaim(ctx, s, in)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if wm.ComputeSpeakerDependability(snap, "speaker", at).TotalClaims != 0 {
		t.Fatal("future capture")
	}
	st := wm.ClaimSettlementInput{ClaimID: ev.Envelope.ID, Outcome: "confirmed", ObservedAt: at, EvidenceCaptureIDs: []string{"late"}, Rationale: "audit"}
	if _, err = wm.SettleAttributedClaim(ctx, s, st); err == nil {
		t.Fatal("future evidence")
	}
	st.ObservedAt = at.Add(2 * time.Hour)
	st.EvidenceCaptureIDs = []string{"proof"}
	if _, err = wm.SettleAttributedClaim(ctx, s, st); err != nil {
		t.Fatal(err)
	}
	snap, err = s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if wm.CorpusReputation(snap, "internal").Samples != 0 {
		t.Fatal("Choir inherited external outlet trust")
	}
}

func TestSourceTrustAttributedDeterminism(t *testing.T) {
	s, _, base := attributionFixture(t)
	ctx := t.Context()
	at := baseTime()
	for i := range 9 {
		in := base
		in.Statement = fmt.Sprintf("Statement %d", i)
		in.StatedAt = at.Add(time.Duration(i) * time.Minute)
		ev, err := wm.RecordAttributedClaim(ctx, s, in)
		if err != nil {
			t.Fatal(err)
		}
		outcome := "refuted"
		if i == 0 {
			outcome = "confirmed"
		}
		if _, err := wm.SettleAttributedClaim(ctx, s, wm.ClaimSettlementInput{
			ClaimID:            ev.Envelope.ID,
			Outcome:            outcome,
			ObservedAt:         at.Add(time.Hour + time.Duration(i)*time.Minute),
			EvidenceCaptureIDs: []string{"proof"},
			Rationale:          "audit",
		}); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	first := wm.CorpusReputation(snap, "speaker")
	if first.Samples != 9 {
		t.Fatalf("samples = %d, want 9", first.Samples)
	}
	for i := range 25 {
		got := wm.CorpusReputation(snap, "speaker")
		if got != first {
			t.Fatalf("iteration %d: SourceTrust non-deterministic: got %+v, want %+v", i, got, first)
		}
	}
}

func TestAttributedTrustRespectsPrivacyAndCaptureAvailability(t *testing.T) {
	s, _, in := attributionFixture(t)
	ctx := t.Context()
	at := baseTime()
	ev, err := wm.RecordAttributedClaim(ctx, s, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wm.SettleAttributedClaim(ctx, s, wm.ClaimSettlementInput{
		ClaimID:            ev.Envelope.ID,
		Outcome:            "confirmed",
		ObservedAt:         at.Add(time.Hour),
		EvidenceCaptureIDs: []string{"proof"},
		Rationale:          "audit",
	}); err != nil {
		t.Fatal(err)
	}
	// Mutating a cloned snapshot verifies read-side fail-closed symmetry even if
	// a speaker becomes owner-private or a cited capture is missing/late.
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if wm.CorpusReputation(snap, "speaker").Samples != 1 || wm.CorpusReputation(snap, "outlet").Samples != 1 {
		t.Fatal("baseline trust should count settled public claim")
	}
	// Private speaker entity on snapshot must be excluded by SourceTrust.
	sp := snap.Entities["speaker"]
	sp.Metadata = map[string]string{"owner_private": "true"}
	snap.Entities["speaker"] = sp
	if wm.CorpusReputation(snap, "speaker").Samples != 0 || wm.CorpusReputation(snap, "outlet").Samples != 0 {
		t.Fatal("owner-private speaker must not contribute to SourceTrust")
	}
	sp.Metadata = nil
	snap.Entities["speaker"] = sp
	// Late/missing reporting capture must be excluded by SourceTrust for both speaker and outlet.
	src := snap.Sources["a"]
	src.ArrivedAt = at.Add(2 * time.Hour)
	snap.Sources["a"] = src
	if wm.CorpusReputation(snap, "speaker").Samples != 0 || wm.CorpusReputation(snap, "outlet").Samples != 0 {
		t.Fatal("capture arriving after verdict ObservedAt must not contribute to SourceTrust")
	}
}

// An invalid later delta must not leak the earlier candidate into the brief.
func TestCaptureOntologyBatch(t *testing.T) {
	s := newMemoryWM(t)
	ctx := t.Context()
	a := types.NormalizeOntologyConcept(types.OntologyConcept{Kind: "subbeat", ConceptID: "a", Slug: "a", Label: "A", State: "candidate", ProposedByDesk: "capture:capture", EvidenceRefs: []string{"aggregate:1"}, CreatedAt: baseTime(), UpdatedAt: baseTime(), Definition: types.OntologyDefinition{Description: "A", Question: "A?", Threshold: .6}})
	b := a
	b.ConceptID, b.Slug, b.State = "b", "b", "active"
	if _, err := wm.RecordOntologyConcepts(ctx, s, []types.OntologyConcept{a, b}); err == nil {
		t.Fatal("activated unseen concept")
	}
	snap, err := s.Snapshot(ctx)
	if err != nil || len(wm.LearningOntologyConcepts(snap)) != 0 {
		t.Fatal(err, "partial proposal")
	}
	b.State = "candidate"
	for range 2 {
		if _, err := wm.RecordOntologyConcepts(ctx, s, []types.OntologyConcept{a, b}); err != nil {
			t.Fatal(err)
		}
	}
	snap, err = s.Snapshot(ctx)
	if err != nil || len(wm.LearningOntologyConcepts(snap)) != 2 {
		t.Fatal(err, "missing candidates")
	}
}
