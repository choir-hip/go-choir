package worldmachine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	claimTarget      = "choir.attributed_claim.v1"
	settlementTarget = "choir.claim_settlement.v1"
	claimPrefix      = "wm:attributed:"
)

type AttributedClaimInput struct {
	SpeakerEntityID  string    `json:"stated_by"`
	SubjectEntityIDs []string  `json:"about"`
	SourceCaptureIDs []string  `json:"sourced_from"`
	Statement        string    `json:"statement"`
	DomainTag        string    `json:"domain_tag"`
	StatedAt         time.Time `json:"stated_at"`
	Horizon          time.Time `json:"horizon,omitzero"`
	ProvenanceLabels []string  `json:"provenance_labels,omitempty"`
}

type ClaimSettlementInput struct {
	ClaimID            string    `json:"claim_id"`
	Outcome            string    `json:"outcome"`
	ObservedAt         time.Time `json:"observed_at"`
	EvidenceCaptureIDs []string  `json:"evidence_capture_ids"`
	Rationale          string    `json:"rationale"`
}

// Structural outcomes use the same ClaimSpec carrier as BeatLifecycle.
// The versioned summary retains typed roles on replay even without OG edges.
// These are records of statements, never forecasts for mechanical settlement.
func graphOutcome(id, author, target string, at time.Time, body []byte) Event {
	return Event{Envelope: EventEnvelope{ID: id,
		AuthorEntityID: author,
		Stroke:         StrokeOutcome,
		Tense:          TensePast,
		BackingKind:    BackingClaim,
		CreatedAt:      at},
		Payload: &EventPayload{Claim: &ClaimSpec{TargetKind: target,
			Summary:     string(body),
			Probability: 1}}}
}

func readGraphOutcome(ev Event, target string, dst any) bool {
	return ev.Envelope.Stroke == StrokeOutcome &&
		ev.Envelope.BackingKind == BackingClaim &&
		ev.Payload != nil &&
		ev.Payload.Claim != nil &&
		ev.Payload.Claim.TargetKind == target &&
		!IsOwnerPrivateEvent(ev) &&
		json.Unmarshal([]byte(ev.Payload.Claim.Summary), dst) == nil
}

type attributionLink struct {
	relation string
	kind     objectgraph.ObjectKind
	id       string
}

// Preserve L2 ownership. sourced_from is a reference, never an Attach.
// The absent event slot and all role edges commit in the same batch.
func appendAttribution(ctx context.Context, s *Store, ev Event, links []attributionLink, absent ...string) (Event, error) {
	ev, obj, _, err := s.prepareEvent(ev)
	// Each joined entity below has a role, so emit just the role-bearing joins.
	edges := make([]objectgraph.Edge, 0, len(links))
	if err != nil {
		return Event{}, err
	}
	for _, l := range links {
		to, err := s.canonicalID(l.kind, l.id)
		if err != nil {
			return Event{}, err
		}
		from := obj.CanonicalID
		kind := EdgeCites
		if l.kind == KindEntity {
			kind = EdgeJoins
		}
		if l.relation == "settled_by" {
			from, to = to, from
		}
		meta := map[string]any{"relation": l.relation, "event_id": ev.Envelope.ID}
		if l.kind == KindEntity {
			meta["entity_id"] = l.id
		}
		edge, err := makeEdge(from, to, kind, meta, ev.Envelope.CreatedAt, false)
		if err != nil {
			return Event{}, err
		}
		edges = append(edges, edge)
	}
	conditions := []objectgraph.ObjectCondition{{CanonicalID: obj.CanonicalID, Exists: false}}
	for _, id := range absent {
		cid, err := s.canonicalID(KindEvent, id)
		if err != nil {
			return Event{}, err
		}
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: cid, Exists: false})
	}
	err = s.commitConditional(ctx, conditions, objectgraph.Batch{Objects: []objectgraph.Object{obj}, Edges: edges})
	if errors.Is(err, ErrConflict) {
		prev, readErr := s.backend.LoadObject(ctx, obj.CanonicalID)
		if readErr != nil && !errors.Is(readErr, objectgraph.ErrNotFound) {
			return Event{}, readErr
		}
		if readErr == nil && !prev.Tombstone && bytes.Equal(prev.Body, obj.Body) {
			return ev, nil
		}
	}
	if err != nil {
		return Event{}, err
	}
	return ev, nil
}

func publicClaimText(v string, max int) bool {
	return v != "" &&
		utf8.ValidString(v) &&
		utf8.RuneCountInString(v) <= max &&
		strings.IndexFunc(v, unicode.IsControl) < 0 &&
		!HasOwnerPrivateLabel(strings.Split(v, ","))
}

// Accept the intake capture ID or the canonical WM source ID, recording
// the resolved ID so the two forms cannot produce duplicate claims.
func resolveCaptureIDs(snap *Snapshot, ids []string) []string {
	for i, id := range ids {
		if _, ok := snap.Sources[id]; !ok && !strings.HasPrefix(id, "capture:") && !IsOwnerPrivateLabel(id) {
			ids[i] = CaptureSourceID(id)
		}
	}
	return normalizeIDs(ids)
}

// Reuse the same lazy Law L9 index across a complete public read.
type attributionReader struct {
	snap *Snapshot
	idx  *lawL9Index
}

func (r *attributionReader) outlets(id string) OutletCorroboration {
	if r.idx == nil {
		r.idx = newLawL9Index(r.snap)
	}
	return r.idx.underlyingOutlets(r.snap, id)
}

func (r *attributionReader) captureLinks(ids []string) ([]attributionLink, error) {
	if len(ids) == 0 {
		return nil, ErrInvalidInput
	}
	var links []attributionLink
	snap := r.snap
	for _, id := range ids {
		src, ok := snap.Sources[id]
		if !ok {
			return nil, ErrNotFound
		}
		if IsOwnerPrivateLabel(id) || IsOwnerPrivateSource(src) {
			return nil, ErrInvalidInput
		}
		if b, ok := snap.Backings[id]; ok {
			if _, ok := snap.Events[b.EventID]; !ok || r.outlets(b.EventID).OwnerPrivateTouched {
				return nil, ErrInvalidInput
			}
		}
		links = append(links, attributionLink{"sourced_from", KindSource, id})
	}
	return links, nil
}

func (r *attributionReader) claimLinks(in AttributedClaimInput) ([]attributionLink, []string, error) {
	snap := r.snap
	links, err := r.captureLinks(in.SourceCaptureIDs)
	if err != nil {
		return nil, nil, err
	}
	var joined []string
	for i, id := range append([]string{in.SpeakerEntityID}, in.SubjectEntityIDs...) {
		if IsOwnerPrivateLabel(id) {
			return nil, nil, ErrInvalidInput
		}
		role := "about"
		if i == 0 {
			role = "stated_by"
		}
		if ent, ok := snap.Entities[id]; ok {
			if IsOwnerPrivateEntity(ent) {
				return nil, nil, ErrInvalidInput
			}
			joined = append(joined, id)
			links = append(links, attributionLink{role, KindEntity, id})
		} else if _, ok := snap.Events[id]; ok && i > 0 {
			if r.outlets(id).OwnerPrivateTouched {
				return nil, nil, ErrInvalidInput
			}
			links = append(links, attributionLink{role, KindEvent, id})
		} else {
			return nil, nil, ErrNotFound
		}
	}
	return links, joined, nil
}

// RecordAttributedClaim commits a public statement and its resolved graph roles.
func RecordAttributedClaim(ctx context.Context, s *Store, in AttributedClaimInput) (Event, error) {
	in.SpeakerEntityID = strings.TrimSpace(in.SpeakerEntityID)
	in.Statement = strings.Join(strings.Fields(in.Statement), " ")
	in.DomainTag = strings.TrimSpace(in.DomainTag)
	in.StatedAt = in.StatedAt.UTC()
	in.Horizon = in.Horizon.UTC()
	in.SubjectEntityIDs = normalizeIDs(in.SubjectEntityIDs)
	in.SourceCaptureIDs = normalizeIDs(in.SourceCaptureIDs)
	in.ProvenanceLabels = normalizeIDs(in.ProvenanceLabels)
	if !publicClaimText(in.Statement, 2048) ||
		!publicClaimText(in.DomainTag, 128) ||
		in.SpeakerEntityID == "" ||
		len(in.SubjectEntityIDs) == 0 ||
		in.StatedAt.IsZero() ||
		!in.Horizon.IsZero() && !in.Horizon.After(in.StatedAt) {
		return Event{}, ErrInvalidInput
	}
	for _, l := range in.ProvenanceLabels {
		if !publicClaimText(l, 256) {
			return Event{}, ErrInvalidInput
		}
	}
	if err := s.checkReady(); err != nil {
		return Event{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, release, err := s.AcquireSharedSnapshot(ctx)
	if err != nil {
		return Event{}, err
	}
	in.SourceCaptureIDs = resolveCaptureIDs(snap, in.SourceCaptureIDs)
	reader := attributionReader{snap: snap}
	links, joined, err := reader.claimLinks(in)
	release()
	if err != nil {
		return Event{}, err
	}
	body, err := json.Marshal(in)
	if err != nil {
		return Event{}, err
	}
	ev := graphOutcome(fmt.Sprintf("%s%x", claimPrefix, sha256.Sum256(body)), in.SpeakerEntityID, claimTarget, in.StatedAt, body)
	ev.Envelope.JoinedEntities = joined
	ev.Envelope.ProvenanceLabels = in.ProvenanceLabels
	ev.Envelope.TopicTags = []string{in.DomainTag}
	ev.Envelope.Horizon = in.Horizon
	return appendAttribution(ctx, s, ev, links)
}

func settlementID(id string) string { return "wm:verdict:" + strings.TrimPrefix(id, claimPrefix) }
func readAttribution(ev Event, in *AttributedClaimInput) bool {
	return strings.HasPrefix(ev.Envelope.ID, claimPrefix) &&
		readGraphOutcome(ev, claimTarget, in) &&
		ev.Envelope.AuthorEntityID == in.SpeakerEntityID &&
		ev.Envelope.CreatedAt.Equal(in.StatedAt) &&
		ev.Envelope.ID == fmt.Sprintf("%s%x", claimPrefix, sha256.Sum256([]byte(ev.Payload.Claim.Summary)))
}

// SettleAttributedClaim reserves a single immutable verdict per statement.
func SettleAttributedClaim(ctx context.Context, s *Store, in ClaimSettlementInput) (Event, error) {
	in.ClaimID = strings.TrimSpace(in.ClaimID)
	in.ObservedAt = in.ObservedAt.UTC()
	in.EvidenceCaptureIDs = normalizeIDs(in.EvidenceCaptureIDs)
	in.Rationale = strings.Join(strings.Fields(in.Rationale), " ")
	switch in.Outcome {
	case "confirmed", "refuted", "ambiguous":
	default:
		return Event{}, ErrInvalidInput
	}
	if in.ObservedAt.IsZero() || !publicClaimText(in.Rationale, 2048) {
		return Event{}, ErrInvalidInput
	}
	if err := s.checkReady(); err != nil {
		return Event{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, release, err := s.AcquireSharedSnapshot(ctx)
	if err != nil {
		return Event{}, err
	}
	defer release()
	var claim AttributedClaimInput
	if !readAttribution(snap.Events[in.ClaimID], &claim) {
		return Event{}, ErrNotFound
	}
	if in.ObservedAt.Before(claim.StatedAt) || !capturesAvailable(snap, claim.SourceCaptureIDs, in.ObservedAt) {
		return Event{}, ErrInvalidInput
	}
	reader := attributionReader{snap: snap}
	if _, _, err := reader.claimLinks(claim); err != nil {
		return Event{}, err
	}
	in.EvidenceCaptureIDs = resolveCaptureIDs(snap, in.EvidenceCaptureIDs)
	links, err := reader.captureLinks(in.EvidenceCaptureIDs)
	if err != nil {
		return Event{}, err
	}
	if !capturesAvailable(snap, in.EvidenceCaptureIDs, in.ObservedAt) {
		return Event{}, ErrInvalidInput
	}
	release()
	links = append(links, attributionLink{"settled_by", KindEvent, in.ClaimID})
	body, err := json.Marshal(in)
	if err != nil {
		return Event{}, err
	}
	return appendAttribution(ctx, s, graphOutcome(settlementID(in.ClaimID), CorpusEntityID, settlementTarget, in.ObservedAt, body), links)
}

type SpeakerDependability struct {
	TotalClaims        int
	SettledClaims      int
	ConfirmedCount     int
	RefutedCount       int
	AmbiguousCount     int
	DependabilityScore float64
	EffectiveN         int
	RecentRefutations  []string
}

// A report can arrive after the statement. Replay cannot see the statement
// until all reporting captures are present at the requested cutoff.
func capturesAvailable(snap *Snapshot, ids []string, at time.Time) bool {
	for _, id := range ids {
		src, ok := snap.Sources[id]
		if !ok || IsOwnerPrivateSource(src) || src.ArrivedAt.IsZero() || !at.IsZero() && src.ArrivedAt.After(at) {
			return false
		}
	}
	return len(ids) > 0
}

func claimVerdict(snap *Snapshot, id string, asOf time.Time) (ClaimSettlementInput, bool) {
	var st ClaimSettlementInput
	ev := snap.Events[settlementID(id)]
	ok := ev.Envelope.AuthorEntityID == CorpusEntityID &&
		readGraphOutcome(ev, settlementTarget, &st) && st.ClaimID == id &&
		st.ObservedAt.Equal(ev.Envelope.CreatedAt) &&
		!st.ObservedAt.Before(snap.Events[id].Envelope.CreatedAt) &&
		(asOf.IsZero() || !st.ObservedAt.After(asOf)) &&
		capturesAvailable(snap, st.EvidenceCaptureIDs, st.ObservedAt)
	return st, ok
}

// ComputeSpeakerDependability uses a Beta(1,1) prior. EffectiveN counts only
// decisive observations. Zero asOf reads the complete snapshot.
func ComputeSpeakerDependability(snap *Snapshot, speakerEntityID string, asOf time.Time) SpeakerDependability {
	out := SpeakerDependability{DependabilityScore: .5}
	if snap == nil {
		return out
	}
	const recentLimit = 5
	var recent []ClaimSettlementInput
	newestFirst := func(a, b ClaimSettlementInput) int {
		if n := b.ObservedAt.Compare(a.ObservedAt); n != 0 {
			return n
		}
		return strings.Compare(a.ClaimID, b.ClaimID)
	}
	for id, ev := range snap.Events {
		var claim AttributedClaimInput
		if ev.Envelope.AuthorEntityID != speakerEntityID || !readAttribution(ev, &claim) ||
			!asOf.IsZero() && claim.StatedAt.After(asOf) || !capturesAvailable(snap, claim.SourceCaptureIDs, asOf) {
			continue
		}
		out.TotalClaims++
		st, ok := claimVerdict(snap, id, asOf)
		if !ok {
			continue
		}
		switch st.Outcome {
		case "confirmed":
			out.ConfirmedCount++
		case "refuted":
			out.RefutedCount++
			i, _ := slices.BinarySearchFunc(recent, st, newestFirst)
			if i < recentLimit {
				recent = slices.Insert(recent, i, st)
				recent = recent[:min(len(recent), recentLimit)]
			}
		case "ambiguous":
			out.AmbiguousCount++
		}
	}
	out.EffectiveN = out.ConfirmedCount + out.RefutedCount
	out.SettledClaims = out.EffectiveN + out.AmbiguousCount
	out.DependabilityScore = float64(out.ConfirmedCount+1) / float64(out.EffectiveN+2)
	for _, st := range recent {
		out.RecentRefutations = append(out.RecentRefutations, st.ClaimID)
	}
	return out
}

// One observation per claim, even if several cited captures share an outlet.
// Only explicitly identified external outlet entities inherit source history.
func attributedTrust(snap *Snapshot, ev Event, target string) (float64, bool) {
	var c AttributedClaimInput
	if !readAttribution(ev, &c) {
		return 0, false
	}
	if target != c.SpeakerEntityID {
		ent := snap.Entities[target]
		publisher := sanitizeExternalPublisher(ent.OriginPublisher)
		if ent.Kind != EntityOutlet || publisher == "" || IsOwnerPrivateEntity(ent) {
			return 0, false
		}
		if !slices.ContainsFunc(c.SourceCaptureIDs, func(id string) bool {
			src := snap.Sources[id]
			return src.SourceDeskID == "" && sanitizeExternalPublisher(src.OriginPublisher) == publisher && !IsOwnerPrivateSource(src)
		}) {
			return 0, false
		}
	}
	st, ok := claimVerdict(snap, ev.Envelope.ID, time.Time{})
	if !ok {
		return 0, false
	}
	if IsOwnerPrivateEntity(snap.Entities[c.SpeakerEntityID]) || !capturesAvailable(snap, c.SourceCaptureIDs, st.ObservedAt) {
		return 0, false
	}
	if st.Outcome == "confirmed" {
		return 1, true
	}
	return 0, st.Outcome == "refuted"
}

type OntologyConceptEventInput struct {
	Concept types.OntologyConcept
}

// A fixed slot per state prevents two writers from appending incompatible
// definitions. The ordinal also orders transitions at the same instant.
func conceptSlot(id, state string) string {
	rank := map[string]int{"candidate": 1, "active": 2, "retired": 3}
	return fmt.Sprintf("wm:ontology:%x:%d", sha256.Sum256([]byte(id)), rank[state])
}

func conceptFromEvent(ev Event) (types.OntologyConcept, bool) {
	var c types.OntologyConcept
	ok := readGraphOutcome(ev, types.OntologyConceptSchemaV1, &c) &&
		types.ValidateOntologyConcept(c) == nil &&
		ev.Envelope.AuthorEntityID == c.ProposedByDesk &&
		ev.Envelope.CreatedAt.Equal(c.UpdatedAt) &&
		ev.Envelope.ID == conceptSlot(c.ConceptID, c.State)
	return c, ok
}

// RecordOntologyConcept appends a lifecycle transition for one definition.
// A changed definition requires a new concept ID.
func RecordOntologyConcept(ctx context.Context, s *Store, in OntologyConceptEventInput) (Event, error) {
	events, err := RecordOntologyConcepts(ctx, s, []types.OntologyConcept{in.Concept})
	if err != nil {
		return Event{}, err
	}
	return events[0], nil
}

// RecordOntologyConcepts checks a whole proposal against one snapshot and
// writes its independent lifecycle slots in one conditional batch. A retry
// after a host cursor failure may already have committed these exact events.
func RecordOntologyConcepts(ctx context.Context, s *Store, concepts []types.OntologyConcept) ([]Event, error) {
	if len(concepts) == 0 {
		return nil, nil
	}
	if err := s.checkReady(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, release, err := s.AcquireSharedSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	var events []Event
	var conditions []objectgraph.ObjectCondition
	var batch objectgraph.Batch
	seen := map[string]bool{}
	for _, input := range concepts {
		id := strings.TrimSpace(input.ConceptID)
		if seen[id] {
			return nil, ErrInvalidInput
		}
		seen[id] = true
		ev, absent, err := ontologyTransition(snap, input)
		// A conflict with the observed definition is permanent. A failed
		// conditional write below may be a concurrent retry and must re-read.
		if errors.Is(err, ErrConflict) {
			return nil, errors.Join(ErrInvalidInput, err)
		}
		if err != nil {
			return nil, err
		}
		ev, obj, _, err := s.prepareEvent(ev)
		if err != nil {
			return nil, err
		}
		events = append(events, ev)
		if old, ok := snap.Events[ev.Envelope.ID]; ok {
			_, prev, _, err := s.prepareEvent(old)
			if err != nil {
				return nil, err
			}
			if !bytes.Equal(prev.Body, obj.Body) {
				return nil, errors.Join(ErrInvalidInput, ErrConflict)
			}
			continue
		}
		batch.Objects = append(batch.Objects, obj)
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: obj.CanonicalID, Exists: false})
		for _, slot := range absent {
			cid, err := s.canonicalID(KindEvent, slot)
			if err != nil {
				return nil, err
			}
			conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: cid, Exists: false})
		}
	}
	release()
	if len(batch.Objects) > 0 {
		if err := s.commitConditional(ctx, conditions, batch); err != nil {
			return nil, err
		}
	}
	return events, nil
}

func ontologyTransition(snap *Snapshot, input types.OntologyConcept) (Event, []string, error) {
	c := types.NormalizeOntologyConcept(input)
	if err := types.ValidateOntologyConcept(c); err != nil {
		return Event{}, nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if IsOwnerPrivateLabel(c.ProposedByDesk) || HasOwnerPrivateLabel(c.EvidenceRefs) {
		return Event{}, nil, ErrInvalidInput
	}
	if ent, ok := snap.Entities[c.ProposedByDesk]; ok && IsOwnerPrivateEntity(ent) {
		return Event{}, nil, ErrInvalidInput
	}
	var prev types.OntologyConcept
	var absent []string
	for _, state := range []string{"candidate", "active", "retired"} {
		id := conceptSlot(c.ConceptID, state)
		if ev, ok := snap.Events[id]; ok {
			p, valid := conceptFromEvent(ev)
			if !valid {
				return Event{}, nil, ErrConflict
			}
			prev = p
		} else if state != c.State {
			absent = append(absent, id)
		}
	}
	if prev.State == "" {
		if c.State != "candidate" {
			return Event{}, nil, ErrInvalidInput
		}
	} else {
		if c.State != prev.State && !types.ValidOntologyConceptStateTransition(prev.State, c.State) || c.UpdatedAt.Before(prev.UpdatedAt) {
			return Event{}, nil, ErrConflict
		}
		if c.Kind != prev.Kind ||
			c.Slug != prev.Slug ||
			c.Label != prev.Label ||
			c.ParentSlug != prev.ParentSlug ||
			c.Definition != prev.Definition ||
			c.ProposedByDesk != prev.ProposedByDesk ||
			c.SupersedesConceptID != prev.SupersedesConceptID ||
			!c.CreatedAt.Equal(prev.CreatedAt) {
			return Event{}, nil, ErrConflict
		}
		if c.ShadowStats == nil {
			c.ShadowStats = prev.ShadowStats
		}
	}
	body, err := json.Marshal(c)
	if err != nil {
		return Event{}, nil, err
	}
	ev := graphOutcome(conceptSlot(c.ConceptID, c.State), c.ProposedByDesk, types.OntologyConceptSchemaV1, c.UpdatedAt, body)
	return ev, absent, nil
}

// ActiveOntologyConcepts folds the latest (CreatedAt, ID) per version.
// An empty kind selects all kinds. Decoding allocates independent results.
func ActiveOntologyConcepts(snap *Snapshot, kind string) []types.OntologyConcept {
	return ontologyConcepts(snap, kind, false)
}

// LearningOntologyConcepts includes shadow candidates and excludes retired versions.
func LearningOntologyConcepts(snap *Snapshot) []types.OntologyConcept {
	return ontologyConcepts(snap, "", true)
}
func ontologyConcepts(snap *Snapshot, kind string, candidates bool) []types.OntologyConcept {
	if snap == nil {
		return nil
	}
	latest := map[string]types.OntologyConcept{}
	for _, ev := range snap.Events {
		if !strings.HasPrefix(ev.Envelope.ID, "wm:ontology:") {
			continue
		}
		c, ok := conceptFromEvent(ev)
		if !ok || kind != "" && c.Kind != kind {
			continue
		}
		old, found := latest[c.ConceptID]
		if !found || c.UpdatedAt.After(old.UpdatedAt) || c.UpdatedAt.Equal(old.UpdatedAt) && ev.Envelope.ID > conceptSlot(old.ConceptID, old.State) {
			latest[c.ConceptID] = c
		}
	}
	var out []types.OntologyConcept
	for _, c := range latest {
		if c.State == "active" || candidates && c.State == "candidate" {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b types.OntologyConcept) int {
		if n := strings.Compare(a.Kind, b.Kind); n != 0 {
			return n
		}
		if n := strings.Compare(a.Slug, b.Slug); n != 0 {
			return n
		}
		return strings.Compare(a.ConceptID, b.ConceptID)
	})
	return out
}
