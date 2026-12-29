package newsroom

import (
	"context"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/editorial"
	"github.com/yusefmosiah/go-choir/internal/sectionlist"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func (e *Engine) runEdition(ctx context.Context, bs *batchState, req EditionRequest) error {
	clock := req.Clock
	if clock.IsZero() {
		clock = bs.at
	}
	clock = clock.UTC()

	pending := append([]string(nil), e.front.pending...)
	// Validate the complete prospective edition before draining the inbox.
	candidates, err := e.candidatesWithPending(clock, pending)
	if err != nil {
		return err
	}
	e.front.pending = nil
	e.front.pendingSet = map[string]bool{}

	// Reconcile pending nominations once and record the front wake.
	var changed []string
	for _, id := range pending {
		nom, ok := e.nominationByID[id]
		if !ok {
			continue
		}
		if !containsString(changed, nom.IncidentID) {
			changed = append(changed, nom.IncidentID)
		}
		e.reconcileNomination(nom, clock)
	}

	// Challenge/commission open single-outlet incidents still omitted.
	var editionChallenges, editionCommissions []string
	var omissions []EditionOmission
	openIncidents := e.openOmittedIncidents(clock)
	for _, inc := range openIncidents {
		if _, done := e.front.challengeByIncident[inc.id]; !done {
			ch := ChallengeRecord{
				ID:         walkID("challenge", inc.id),
				At:         clock,
				ToDeskID:   inc.beatID,
				IncidentID: inc.id,
				EditionID:  req.ID,
				Request:    "obtain independent confirmation from a second publisher",
				Reason:     "single-source open incident omitted from edition",
			}
			e.front.challenges = append(e.front.challenges, ch)
			e.front.challengeByIncident[inc.id] = len(e.front.challenges) - 1
			editionChallenges = append(editionChallenges, ch.ID)
			comm := CommissionRecord{
				ID:         walkID("commission", inc.id),
				At:         clock,
				ToDeskID:   inc.beatID,
				IncidentID: inc.id,
				EditionID:  req.ID,
				Missing:    "published coverage from two independent outlets",
				Reason:     "front commission: open beat incident lacks corroborated coverage",
			}
			e.front.commissions = append(e.front.commissions, comm)
			e.front.commissionByIncident[inc.id] = len(e.front.commissions) - 1
			editionCommissions = append(editionCommissions, comm.ID)
			e.front.decisions = append(e.front.decisions, DecisionRecord{
				At: clock, DeskID: e.front.deskID, IncidentID: inc.id,
				Action: "challenge_and_commission",
				Reason: "open single-outlet incident omitted; request independent confirmation",
				Refs:   []string{ch.ID, comm.ID},
			})
		}
		omissions = append(omissions, EditionOmission{
			Kind: "open_incident", ID: inc.id, IncidentID: inc.id,
			Reason: "single-outlet open incident has no publication yet",
			Detail: "front challenged the beat and commissioned missing coverage",
		})
	}

	// Append the precommit before witnessing, at the actual decision clock.
	predCreatedAt := clock
	horizon := clock.Add(30 * 24 * time.Hour)

	var editionPredictions []string
	type scoredPrediction struct {
		pred     *PredictionRecord
		kind     string
		targetID string // publication id or incident id
		inc      *incidentState
		omission bool
	}
	var pendingScores []scoredPrediction

	// 1. Lead prediction before observing the witness.
	predictedLeadID := ""
	if len(candidates) > 0 {
		predictedLeadID = candidates[0].pub.PublicationID
		leadInc := e.incidents[candidates[0].pub.IncidentID]
		p, err := e.recordFrontPrediction(ctx, req.ID, "front_lead_choice", predictedLeadID, leadInc, 0.65, predCreatedAt, horizon)
		if err != nil {
			return err
		}
		editionPredictions = append(editionPredictions, p.EventID)
		pendingScores = append(pendingScores, scoredPrediction{pred: p, kind: "lead", targetID: predictedLeadID, inc: leadInc})
	}
	// 2. Consequential omission prediction before observing the edition:
	// if an open incident exists predict its omission; otherwise predict that
	// the least-prominent current story stays outside omission (survives).
	var omissionTargetInc *incidentState
	omissionTargetPub := ""
	if len(openIncidents) > 0 {
		omissionTargetInc = openIncidents[0]
		p, err := e.recordFrontPrediction(ctx, req.ID, "front_omission_choice", omissionTargetInc.id, omissionTargetInc, 0.85, predCreatedAt, horizon)
		if err != nil {
			return err
		}
		editionPredictions = append(editionPredictions, p.EventID)
		pendingScores = append(pendingScores, scoredPrediction{pred: p, kind: "omission", targetID: omissionTargetInc.id, inc: omissionTargetInc, omission: true})
	} else if len(candidates) > 0 {
		// Least-prominent candidate; predict omission probability 0.15.
		least := candidates[len(candidates)-1]
		omissionTargetPub = least.pub.PublicationID
		omissionInc := e.incidents[least.pub.IncidentID]
		p, err := e.recordFrontPrediction(ctx, req.ID, "front_omission_choice", omissionTargetPub, omissionInc, 0.15, predCreatedAt, horizon)
		if err != nil {
			return err
		}
		editionPredictions = append(editionPredictions, p.EventID)
		pendingScores = append(pendingScores, scoredPrediction{pred: p, kind: "omission", targetID: omissionTargetPub, inc: omissionInc, omission: true})
	}

	// Build the front score overlay (prominence + section probabilities) from
	// the beat nominations/declared editorial forecasts, sealed as immutable
	// bytes for the witness.
	overlayRaw, overlaySHA := e.buildScoreOverlay(candidates)
	cur := e.projCursor
	opts := editorial.WitnessOptions{
		Head: cur.HeadSequence, HeadDigest: cur.HeadDigest, Epoch: e.projEpoch,
		Clock: clock, Calibration: "newsroom-offline:" + e.sc.Name, Eligibility: "public_news",
		AutopaperOwners: []string{e.sc.OwnerID},
		ScoreOverlay: &editorial.ScoreOverlay{
			Raw: append([]byte(nil), overlayRaw...), SHA256: overlaySHA,
			ModTime: clock, Source: "newsroom-front-editor/" + req.ID,
		},
	}
	witness, err := e.proj.Witness(ctx, opts)
	if err != nil {
		return fmt.Errorf("witness %s: %w", req.ID, err)
	}
	ws := editionWitnessState{
		head: cur.HeadSequence, headDigest: cur.HeadDigest, opts: opts,
		overlayRaw: append([]byte(nil), overlayRaw...), overlaySHA: overlaySHA, overlayMod: clock,
	}
	e.witnessStates = append(e.witnessStates, ws)

	leadID := ""
	storyIDs := make([]string, 0, len(witness.Stories))
	sectionOrder := []string{}
	for _, s := range witness.Stories {
		storyIDs = append(storyIDs, s.PublicationID)
		if s.Lead {
			leadID = s.PublicationID
		}
		if len(storyIDs) == 1 && leadID == "" {
			leadID = s.PublicationID
		}
		for _, sec := range append([]string{s.Section}, s.Sections...) {
			if sec != "" && !containsString(sectionOrder, sec) {
				sectionOrder = append(sectionOrder, sec)
			}
		}
	}
	if len(sectionOrder) == 0 {
		sectionOrder = []string{"front"}
	}
	for _, ex := range witness.Exclusions {
		omissions = append(omissions, EditionOmission{
			Kind: "publication_exclusion", ID: ex.PublicationID,
			PublicationID: ex.PublicationID, Reason: ex.Reason, Detail: ex.Detail,
		})
	}

	// Score the front's precommitted lead/omission choices with the production
	// host-rule teacher against the observed witness.
	for _, sp := range pendingScores {
		var observed float64
		rule := ""
		if sp.kind == "lead" {
			if leadID == sp.targetID {
				observed = 1
			}
			rule = "host_rule: front lead choice matched observed ranker lead=" + fmt.Sprintf("%t", observed == 1)
		} else {
			omitted := true
			if sp.targetID != "" && strings.HasPrefix(sp.targetID, "pub-") {
				omitted = !containsString(storyIDs, sp.targetID)
			} else if sp.inc != nil && sp.inc.publicationID != "" {
				// A published incident is represented if its publication is in the witness.
				omitted = !containsString(storyIDs, sp.inc.publicationID)
			}
			if omitted {
				observed = 1
			}
			rule = "host_rule: front omission choice matched observed edition membership=" + fmt.Sprintf("%t", omitted)
		}
		if err := e.scoreFrontPrediction(ctx, sp.pred, observed, req.ID, rule, clock, sp.inc); err != nil {
			return err
		}
		if sp.kind == "lead" && leadID != sp.targetID {
			text := fmt.Sprintf("The predicted lead %s differed from the observed witness lead %s; check revision recency and declared prominence before predicting lead.", sp.targetID, leadID)
			if err := e.writeLesson(ctx, LessonRecord{
				EventID:        walkID("wm:lesson:newsroom:front:lead-miss", req.ID),
				DeskID:         e.front.deskID,
				ScopeDeskID:    e.front.deskID,
				Text:           text,
				Rule:           "front_lead_prediction_vs_ranker",
				Probability:    0.6,
				Horizon:        clock.Add(7 * 24 * time.Hour),
				CreatedAt:      clock,
				TargetEntities: targetEntitiesFor(sp.inc),
				CitedEvents:    []string{sp.pred.EventID},
			}, sp.inc); err != nil {
				return err
			}
		}
		if sp.kind == "omission" && sp.inc != nil && sp.inc.publicationID == "" {
			if err := e.writeLesson(ctx, LessonRecord{
				EventID:        walkID("wm:lesson:newsroom:front:open-incident-omission", req.ID, sp.inc.id),
				DeskID:         e.front.deskID,
				ScopeDeskID:    e.front.deskID,
				Text:           "An open single-outlet beat incident is an omission, not a story: record an omission forecast, challenge the beat for independent confirmation, and commission missing coverage.",
				Rule:           "front_open_incident_omission",
				Probability:    0.7,
				Horizon:        clock.Add(7 * 24 * time.Hour),
				CreatedAt:      clock,
				TargetEntities: targetEntitiesFor(sp.inc),
				CitedEvents:    []string{sp.pred.EventID},
			}, sp.inc); err != nil {
				return err
			}
		}
	}

	// Front wake for this edition (batched nomination changes).
	frontWake := WakeRecord{
		ID: walkID("wake", bs.batch.ID, e.front.deskID), BatchID: bs.batch.ID,
		At: clock, DeskID: e.front.deskID, Material: true,
		Reason:           "edition_with_material_nominations_and_omissions",
		Evidence:         append([]string(nil), pending...),
		ChangedIncidents: append([]string(nil), changed...),
		Actions:          []string{"reconcile", "predict_lead_and_omission", "witness:" + witness.Digest},
	}
	if len(editionChallenges)+len(editionCommissions) > 0 {
		frontWake.Actions = append(frontWake.Actions, "challenge", "commission")
	}
	e.wakes = append(e.wakes, frontWake)

	ed := EditionRecord{
		BeatReports: beatReports(candidates),
		ID:          req.ID, Clock: clock, Head: cur.HeadSequence, HeadDigest: cur.HeadDigest, Epoch: e.projEpoch,
		Witness: witness, ScoreOverlaySHA256: overlaySHA,
		LeadPublicationID: leadID, Stories: storyIDs, Omissions: omissions,
		Predictions:     append([]string(nil), editionPredictions...),
		SectionEmphasis: sectionOrder,
		Challenges:      append([]string(nil), editionChallenges...),
		Commissions:     append([]string(nil), editionCommissions...),
	}
	e.editions = append(e.editions, ed)
	e.front.editions = append(e.front.editions, req.ID)
	e.front.predictions = append(e.front.predictions, editionPredictions...)
	e.front.decisions = append(e.front.decisions, DecisionRecord{
		At: clock, DeskID: e.front.deskID,
		Action: "edition_published",
		Reason: fmt.Sprintf("witnessed head %d at %s with lead %s and %d ranked stories", cur.HeadSequence, clock.Format(time.RFC3339), leadID, len(storyIDs)),
		Refs:   []string{req.ID, witness.Digest, leadID},
	})
	return nil
}

func targetEntitiesFor(inc *incidentState) []string {
	if inc == nil || len(inc.entities) == 0 {
		return []string{"entity:front-agenda"}
	}
	return append([]string(nil), inc.entities...)
}

func (e *Engine) openOmittedIncidents(clock time.Time) []*incidentState {
	var out []*incidentState
	for _, id := range e.incidentOrder {
		inc := e.incidents[id]
		if inc == nil || inc.publicationID != "" {
			continue
		}
		// Only incidents the front has heard of through a beat nomination.
		heard := false
		for _, nid := range inc.nominationIDs {
			if e.front.seenNomination[nid] {
				heard = true
				break
			}
		}
		if heard {
			out = append(out, inc)
		}
	}
	return out
}

type editionCandidate struct {
	category     string
	nominationID string
	pub          *PublicationRecord
	rev          RevisionRecord
	inc          *incidentState
}

func (e *Engine) acceptedSelections() map[string]ReconciliationRecord {
	// A publication may have a sibling on the same incident. Keep both
	// decisions by publication, not just the last nomination per incident.
	f := e.front
	if f.selectedByPublication == nil || f.indexedReconciliations > len(f.reconciliations) {
		f.indexedReconciliations = 0
		f.selectedByPublication = make(map[string]ReconciliationRecord)
	}
	for _, rec := range f.reconciliations[f.indexedReconciliations:] {
		switch rec.Action {
		case "nominate_publication", "update_revision", "sibling_publication":
			f.selectedByPublication[rec.PublicationID] = rec
		}
	}
	f.indexedReconciliations = len(f.reconciliations)
	return f.selectedByPublication
}

func (e *Engine) editionCandidates(clock time.Time) ([]editionCandidate, error) {
	return e.candidatesWithPending(clock, nil)
}

func selection(n NominationRecord, at time.Time) ReconciliationRecord {
	return ReconciliationRecord{At: at, IncidentID: n.IncidentID, PublicationID: n.PublicationID, RevisionID: n.RevisionID, RevisionNumber: n.RevisionNumber, NominationID: n.NominationID, Significance: n.Significance}
}

func (e *Engine) candidatesWithPending(clock time.Time, pending []string) ([]editionCandidate, error) {
	accepted := e.acceptedSelections()
	next := make(map[string]ReconciliationRecord)
	for _, id := range pending {
		n, ok := e.nominationByID[id]
		if !ok || n.NominationID != id || n.RecordedAt.IsZero() || n.RecordedAt.After(clock) {
			return nil, fmt.Errorf("invalid pending nomination %s", id)
		}
		path, err := e.reportPath(n.OriginDeskID)
		if err != nil || !slices.Equal(path, n.ReportPath) || n.FromDeskID != path[len(path)-2] {
			return nil, fmt.Errorf("invalid report path %s", id)
		}
		if n.Kind == "incident_open" && n.PublicationID == "" {
			continue
		}
		pub := e.publications[n.PublicationID]
		prev, ok := next[n.PublicationID]
		if !ok {
			prev = accepted[n.PublicationID]
		}
		if n.Kind != "publication_revision" || pub == nil || pub.BeatID != n.OriginDeskID || pub.IncidentID != n.IncidentID ||
			n.RevisionNumber <= prev.RevisionNumber || n.RevisionNumber > len(pub.Revisions) ||
			n.NominationID != publicationNominationID(pub.BeatSlug, pub.PublicationID, n.RevisionNumber) ||
			n.Significance < 0 || n.Significance > 1 || math.IsNaN(n.Significance) {
			return nil, fmt.Errorf("invalid beat selection %s", id)
		}
		rev := pub.Revisions[n.RevisionNumber-1]
		if rev.RevisionID != n.RevisionID || rev.PublishedAt.After(n.RecordedAt) {
			return nil, fmt.Errorf("invalid nomination revision %s", id)
		}
		next[n.PublicationID] = selection(n, clock)
	}
	var out []editionCandidate
	for _, id := range e.publicationOrder {
		pub := e.publications[id]
		if pub == nil || len(pub.Revisions) == 0 {
			continue
		}
		rev := pub.Revisions[len(pub.Revisions)-1]
		if rev.PublishedAt.After(clock) {
			return nil, fmt.Errorf("cannot witness future revision %s at edition clock", rev.RevisionID)
		}
		inc := e.incidents[pub.IncidentID]
		// The projection currently renders the newest revision only. Until
		// it can render an older pin, refuse the edition before forecasting
		// rather than promote a correction its beat has not selected.
		rec, ok := next[id]
		if !ok {
			rec, ok = accepted[id]
		}
		if !ok || rec.At.After(clock) || inc == nil || rec.IncidentID != pub.IncidentID || rec.RevisionID != rev.RevisionID {
			return nil, fmt.Errorf("missing beat selection for %s revision %s", id, rev.RevisionID)
		}
		if rec.NominationID != publicationNominationID(pub.BeatSlug, id, rev.RevisionNumber) || rec.RevisionNumber != rev.RevisionNumber || rec.Significance < 0 || rec.Significance > 1 || math.IsNaN(rec.Significance) {
			return nil, fmt.Errorf("invalid beat selection for %s", id)
		}
		rev.Prominence = rec.Significance
		path, err := e.reportPath(pub.BeatID)
		if err != nil {
			return nil, err
		}
		out = append(out, editionCandidate{category: path[len(path)-2], nominationID: rec.NominationID, pub: pub, rev: rev, inc: inc})
	}
	// Deterministic order: prominence desc, recency desc, publication id asc.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].rev.Prominence != out[j].rev.Prominence {
			return out[i].rev.Prominence > out[j].rev.Prominence
		}
		if !out[i].rev.PublishedAt.Equal(out[j].rev.PublishedAt) {
			return out[i].rev.PublishedAt.After(out[j].rev.PublishedAt)
		}
		return out[i].pub.PublicationID < out[j].pub.PublicationID
	})
	return out, nil
}

func (e *Engine) buildScoreOverlay(candidates []editionCandidate) ([]byte, string) {
	house := sectionlist.House()
	published := house.Published()
	hashes := make(map[string]string, len(house.Sections))
	for _, s := range house.Sections {
		hashes[s.ID] = sectionlist.Hash(s.Question)
	}
	scores := map[string]any{}
	for _, c := range candidates {
		probs := map[string]float64{}
		if worldmachine.NewsroomBeatSlug(c.category) == "sports" {
			probs[hashes["sports"]] = 0.90
			probs[hashes["culture"]] = 0.20
			probs[hashes["us"]] = 0.15
		} else if worldmachine.NewsroomBeatSlug(c.category) == "geography" {
			probs[hashes["world"]] = 0.85
			probs[hashes["climate"]] = 0.70
			probs[hashes["us"]] = 0.45
			probs[hashes["politics"]] = 0.20
			probs[hashes["science"]] = 0.20
		} else {
			probs[hashes["world"]] = 0.60
		}
		scores[c.pub.PublicationID] = map[string]any{
			"revision":   c.rev.RevisionNumber,
			"prominence": c.rev.Prominence,
			"promo":      false,
			"section_p":  probs,
		}
	}
	raw := mustJSON(map[string]any{
		"version":      1,
		"scores":       scores,
		"section_list": published,
	})
	return raw, shaHex(raw)
}

func (e *Engine) recordFrontPrediction(ctx context.Context, editionID, kind, choiceRef string, inc *incidentState, prob float64, createdAt, horizon time.Time) (*PredictionRecord, error) {
	eventID := walkID("wm:newsroom:front:pred", editionID, kind, shortHash(choiceRef))
	joined := targetEntitiesFor(inc)
	ev := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               eventID,
			AuthorEntityID:   worldmachine.NewsroomFrontEntityID,
			Stroke:           worldmachine.StrokeForecast,
			Tense:            worldmachine.TenseForecast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        createdAt,
			Horizon:          horizon,
			JoinedEntities:   joined,
			TopicTags:        []string{"newsroom:prediction", "front:choice", "edition:" + editionID, "choice_kind:" + kind, "candidate:" + choiceRef},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
			Probability: prob, Horizon: horizon, TargetKind: "front_" + kind,
			Summary: "front editor precommitment: " + kind + " " + choiceRef,
		}},
	}
	if err := e.wm.Call(ctx, ev); err != nil {
		return nil, err
	}
	rec := &PredictionRecord{
		EventID: eventID, AuthorDeskID: worldmachine.NewsroomFrontEntityID,
		EditionID: editionID, Kind: kind, Probability: prob, Horizon: horizon,
		CreatedAt: createdAt, Status: "open", ChoiceRef: choiceRef,
	}
	if inc != nil {
		rec.IncidentID = inc.id
	}
	e.predictions[eventID] = rec
	e.predictionOrder = append(e.predictionOrder, eventID)
	return rec, nil
}

func (e *Engine) scoreFrontPrediction(ctx context.Context, p *PredictionRecord, observed float64, editionID, rule string, at time.Time, inc *incidentState) error {
	score := 1.0 - (p.Probability-observed)*(p.Probability-observed)
	if score < 0 {
		score = 0
	}
	if score > 1 {
		score = 1
	}
	scoreID := worldmachine.NewsroomFrontScoreEventID(worldmachine.HostRuleScorerEntityID, p.EventID, worldmachine.ScoreHostRule)
	if err := e.requireNewEvent(ctx, scoreID); err != nil {
		return err
	}
	ev, err := worldmachine.RecordFrontTeachingScore(ctx, e.wm, worldmachine.FrontTeachingScoreInput{
		ScoreEventID:    scoreID,
		ScorerEntityID:  worldmachine.HostRuleScorerEntityID,
		Direction:       worldmachine.ScoreHostRule,
		ForecastEventID: p.EventID,
		Value:           score,
		Weight:          1.0,
		Notes:           rule,
		TopicTags:       []string{"front:choice", "host:rule"},
		CreatedAt:       at,
	})
	if err != nil {
		return fmt.Errorf("front host-rule score %s: %w", p.EventID, err)
	}
	obs := observed
	prob := p.Probability
	p.Status = "scored_host_rule"
	p.HostScore = floatPtr(score)
	p.HostRule = rule
	p.OutcomeRef = editionID
	p.OutcomeClass = fmt.Sprintf("observed=%.0f;brier=%.4f", observed, (p.Probability-observed)*(p.Probability-observed))
	rec := ScoreRecord{
		EventID: ev.Envelope.ID, ScorerID: ev.Envelope.AuthorEntityID,
		ForecastEventID: p.EventID, Direction: string(worldmachine.ScoreHostRule),
		SubjectID: worldmachine.NewsroomFrontEntityID, Value: score,
		Probability: &prob, Observed: &obs, Notes: rule, At: at,
	}
	e.scores = append(e.scores, rec)
	return nil
}

func (e *Engine) reconcileNomination(nom NominationRecord, at time.Time) {
	if nom.Kind == "publication_revision" {
		if idx, ok := e.front.challengeByIncident[nom.IncidentID]; ok && !e.front.challenges[idx].Resolved {
			e.front.challenges[idx].Resolved = true
			e.front.challenges[idx].ResolvedBy = nom.PublicationID
			e.front.decisions = append(e.front.decisions, DecisionRecord{
				At: at, DeskID: e.front.deskID, IncidentID: nom.IncidentID,
				Action: "challenge_resolved", Reason: "beat published corroborated coverage",
				Refs: []string{e.front.challenges[idx].ID, nom.PublicationID},
			})
		}
		if idx, ok := e.front.commissionByIncident[nom.IncidentID]; ok && !e.front.commissions[idx].Resolved {
			e.front.commissions[idx].Resolved = true
		}
		prev, updating := e.acceptedSelections()[nom.PublicationID]
		_, had := e.front.latestByIncident[nom.IncidentID]
		action, reason := "nominate_publication", "first published revision nominated by beat"
		if updating {
			action = "update_revision"
			reason = fmt.Sprintf("revision v%d supersedes v%d on the same publication", nom.RevisionNumber, prev.RevisionNumber)
		} else if had {
			action = "sibling_publication"
			reason = "distinct publication for the same incident; keep sibling identity"
		}
		e.front.latestByIncident[nom.IncidentID] = nom
		rec := selection(nom, at)
		rec.Action, rec.Reason = action, reason
		e.front.reconciliations = append(e.front.reconciliations, rec)
		// Reconcile overlapping nominations once per pair of incidents.
		for _, otherID := range slices.Sorted(maps.Keys(e.front.latestByIncident)) {
			other := e.front.latestByIncident[otherID]
			if other.IncidentID == nom.IncidentID {
				continue
			}
			pair := nom.IncidentID + "|" + other.IncidentID
			if other.IncidentID < nom.IncidentID {
				pair = other.IncidentID + "|" + nom.IncidentID
			}
			if e.front.reconciledPairs[pair] {
				continue
			}
			inc := e.incidents[nom.IncidentID]
			otherInc := e.incidents[other.IncidentID]
			if inc == nil || otherInc == nil || len(sharedStrings(inc.entities, otherInc.entities)) == 0 {
				continue
			}
			e.front.reconciledPairs[pair] = true
			reason := "overlapping nominations share a topic entity but are separate incidents"
			if inc.beatSlug != otherInc.beatSlug {
				reason = "distinct beats overlap on a shared topic entity; keep separate incidents and nominations"
			} else if inc.currentAngle == "watch_guide" || otherInc.currentAngle == "watch_guide" {
				reason = "distinct angle sibling under the same beat; shared teams do not merge accounts"
			}
			e.front.reconciliations = append(e.front.reconciliations, ReconciliationRecord{
				At: at, IncidentID: nom.IncidentID, Action: "overlap_separate",
				PublicationID: nom.PublicationID, RevisionID: nom.RevisionID,
				CompetesWith: []string{other.IncidentID}, Reason: reason,
			})
		}
		return
	}
	// incident_open nomination: record pending incident; current publication
	// nomination for the same incident supersedes it later.
	e.front.reconciliations = append(e.front.reconciliations, ReconciliationRecord{
		At: at, IncidentID: nom.IncidentID, Action: "pending_open_incident",
		Reason: "single-source open incident received; watch for corroboration or omit explicitly",
	})
}

// WitnessEdition reproduces an earlier edition at its recorded head and clock
// by rebuilding the projection prefix from the sealed projection event log.
func (e *Engine) WitnessEdition(ctx context.Context, idx int) (editorial.Witness, error) {
	if idx < 0 || idx >= len(e.witnessStates) || idx >= len(e.editions) {
		return editorial.Witness{}, fmt.Errorf("edition index %d out of range", idx)
	}
	st := e.witnessStates[idx]
	prefix := make([]editorial.Event, 0, len(e.projEvents))
	for _, ev := range e.projEvents {
		if ev.Sequence <= st.head {
			prefix = append(prefix, ev)
		}
	}
	dir, err := os.MkdirTemp("", "choir-newsroom-witness-*")
	if err != nil {
		return editorial.Witness{}, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "editorial.db")
	proj, err := editorial.RebuildWithEpoch(ctx, path, e.projEpoch, prefix)
	if err != nil {
		return editorial.Witness{}, err
	}
	defer proj.Close()
	return proj.Witness(ctx, cloneWitnessOpts(st))
}

// WitnessOn re-reads an edition witness from an arbitrary projection at the
// same recorded head and clock (for example one freshly rebuilt from the full
// projection event log).
func (e *Engine) WitnessOn(ctx context.Context, proj *editorial.Projection, idx int) (editorial.Witness, error) {
	if idx < 0 || idx >= len(e.witnessStates) {
		return editorial.Witness{}, fmt.Errorf("edition index %d out of range", idx)
	}
	return proj.Witness(ctx, cloneWitnessOpts(e.witnessStates[idx]))
}

func cloneWitnessOpts(st editionWitnessState) editorial.WitnessOptions {
	opts := st.opts
	opts.ScoreOverlay = &editorial.ScoreOverlay{
		Raw: append([]byte(nil), st.overlayRaw...), SHA256: st.overlaySHA,
		ModTime: st.overlayMod, Source: st.opts.ScoreOverlay.Source,
	}
	return opts
}
