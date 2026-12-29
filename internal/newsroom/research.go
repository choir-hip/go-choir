package newsroom

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// The sealed scenario has one synthetic actor. Its local record namespace
// is independent of the actor ID and grants no access to a registered desk.
const fixtureResearchActor = "fixture:newsroom:investigator"

const inquiryKind = "inquiry"

func (e *Engine) fixtureFor(key string) (ResearchFixture, bool) {
	for _, f := range e.sc.Research {
		if f.QuestionKey == key {
			return f, true
		}
	}
	return ResearchFixture{}, false
}

// processResearchRequests coalesces equivalent questions asked by any desks in
// one batch into the fewest research runs allowed by the fixture, reuses a
// sufficient completed result, attributes one result to all interested desks,
// and leaves a request without a fixture as a durable open obligation.
func (e *Engine) processResearchRequests(ctx context.Context, bs *batchState) error {
	if len(bs.questions) == 0 {
		return nil
	}
	byKey := map[string][]pendingQuestion{}
	var keyOrder []string
	for _, pq := range bs.questions {
		if e.captures[pq.captureID] == nil || e.incidents[pq.incidentID] == nil {
			return fmt.Errorf("question lacks capture or incident")
		}
		for _, key := range pq.questionKeys {
			key = strings.ToLower(strings.TrimSpace(key))
			if key == "" {
				continue
			}
			if _, ok := byKey[key]; !ok {
				keyOrder = append(keyOrder, key)
			}
			byKey[key] = append(byKey[key], pq)
		}
	}
	sort.Strings(keyOrder)
	for _, key := range keyOrder {
		pqs := byKey[key]
		fixture, hasFixture := e.fixtureFor(key)
		run := e.research[key]
		// Resolve the complete fan-in before building any individual cast.
		// A first requester can already need the other subscriber's history.
		participants := map[string]bool{}
		for _, pq := range pqs {
			participants[pq.incidentID] = true
		}
		if run != nil {
			for _, req := range run.Requests {
				participants[req.IncidentID] = true
			}
		}
		if run != nil && run.Status == "completed" && run.Sufficient {
			for _, pq := range pqs {
				req := e.newResearchRequest(key, fixture, pq, bs.at, participants)
				run.Requests = append(run.Requests, req)
				run.RequestedBy = appendUnique(run.RequestedBy, req.DeskEntityID)
				run.Justification = joinJustifications(run.Justification, req.Justification)
				cast := newResearchCastRecord(req, run.BeatSlug, len(run.Casts)+1)
				// Address the lookup separately. The result was already
				// known and earns no additional investigative credit.
				cast.Precommit.ForecastKind = "research_reuse"
				cast.RelatedIDs = []string{run.ResultID}
				run.Casts = append(run.Casts, cast)
				run.reply(req, cast, fixture, bs.at)
				run.Reuses = append(run.Reuses, ResearchReuse{
					At: bs.at, DeskID: req.DeskEntityID, IncidentID: req.IncidentID,
					CaptureID: req.CaptureID, RequestID: req.ID,
					Reason:   "sufficient existing result covers the same canonical question; no new investigation",
					ResultID: run.ResultID,
				})
				e.noteOpenQuestion(req, run, "reused")
				e.attachResearchRunToIncident(req.IncidentID, req.DeskEntityID, req.QuestionKey, run.ID)
				if ch := bs.changes[req.DeskEntityID]; ch != nil {
					ch.actions = append(ch.actions, "research_reused:"+key)
				}
			}
			continue
		}
		if run != nil {
			if run.Status != "pending" {
				return fmt.Errorf("research %s needs a new attempt after %s", key, run.Status)
			}
			// Pending run (no fixture yet): coalesce more desk requests into it.
			for _, pq := range pqs {
				req := e.newResearchRequest(key, fixture, pq, bs.at, participants)
				run.Requests = append(run.Requests, req)
				run.Casts = append(run.Casts, newResearchCastRecord(req, run.BeatSlug, len(run.Casts)+1))
				run.RequestedBy = appendUnique(run.RequestedBy, req.DeskEntityID)
				run.Justification = joinJustifications(run.Justification, req.Justification)
				e.noteOpenQuestion(req, run, run.Status)
				e.attachResearchRunToIncident(req.IncidentID, req.DeskEntityID, req.QuestionKey, run.ID)
			}
			if run.Status == "pending" && hasFixture {
				if err := e.completeResearchRun(run, fixture, bs.at); err != nil {
					return err
				}
			}
			continue
		}
		runID := walkID(inquiryKind, key)
		question := fixture.Question
		if question == "" {
			question = key
		}
		// First accepted request owns the work. Other verticals subscribe
		// through their own casts without moving the investigation.
		run = &ResearchRun{
			DeskID: fixtureResearchActor, BeatSlug: pqs[0].deskSlug,
			ID:          runID,
			QuestionKey: key,
			Question:    question,
			Status:      "pending",
			StartedAt:   bs.at,
		}
		for _, pq := range pqs {
			req := e.newResearchRequest(key, fixture, pq, bs.at, participants)
			run.Requests = append(run.Requests, req)
			run.RequestedBy = appendUnique(run.RequestedBy, req.DeskEntityID)
			run.Casts = append(run.Casts, newResearchCastRecord(req, run.BeatSlug, len(run.Casts)+1))
			run.Justification = joinJustifications(run.Justification, req.Justification)
		}
		e.research[key] = run
		e.researchOrder = append(e.researchOrder, key)
		if hasFixture {
			if err := e.completeResearchRun(run, fixture, bs.at); err != nil {
				return err
			}
		} else {
			obID := walkID("obligation", inquiryKind, key)
			ob := Obligation{
				ID:            obID,
				Kind:          inquiryKind,
				DeskID:        run.RequestedBy[0],
				QuestionKey:   key,
				ResearchRunID: run.ID,
				OpenedAt:      bs.at,
			}
			e.openObligations[obID] = ob
			e.obligationOrder = append(e.obligationOrder, obID)
		}
		for _, req := range run.Requests {
			e.noteOpenQuestion(req, run, run.Status)
			e.attachResearchRunToIncident(req.IncidentID, req.DeskEntityID, req.QuestionKey, run.ID)
			if ch := bs.changes[req.DeskEntityID]; ch != nil {
				if run.Status == "completed" {
					ch.actions = append(ch.actions, "research_completed:"+key)
				} else {
					ch.actions = append(ch.actions, "research_pending:"+key)
				}
			}
		}
	}
	return nil
}

// priorReporting selects exact revisions visible at the decision. A shared
// investigation can link verticals. Shared entities alone only supply
// context within the same top-level vertical. Neither establishes independent corroboration.
func (e *Engine) priorReporting(inc *incidentState, participants map[string]bool, at time.Time) []RevisionRecord {
	var prior []RevisionRecord
	for _, id := range e.publicationOrder {
		pub := e.publications[id]
		if pub == nil {
			continue
		}
		other := e.incidents[pub.IncidentID]
		if other == nil {
			continue
		}
		vertical, _, _ := strings.Cut(inc.beatSlug, "/")
		otherVertical, _, _ := strings.Cut(other.beatSlug, "/")
		related := other == inc || participants[other.id] ||
			(vertical == otherVertical && len(sharedStrings(inc.entities, other.entities)) > 0) ||
			len(sharedStrings(inc.researchIDs, other.researchIDs)) > 0
		if !related {
			continue
		}
		for i := len(pub.Revisions) - 1; i >= 0; i-- {
			rev := pub.Revisions[i]
			if !rev.PublishedAt.After(at) {
				prior = append(prior, rev)
				break
			}
		}
	}
	return prior
}

func (e *Engine) newResearchRequest(key string, fixture ResearchFixture, pq pendingQuestion, at time.Time, participants map[string]bool) ResearchRequest {
	question := fixture.Question
	if question == "" {
		question = key
	}
	reqID := walkID("research_request", pq.deskSlug, key, pq.captureID, pq.deliveryID)
	reason := pq.reason
	if strings.TrimSpace(reason) == "" {
		reason = "material evidence opened a question"
	}
	justification := fmt.Sprintf("material question %q on %s incident %s (capture %s): answer can change the beat trajectory or publication decision; shared equivalent questions run once",
		key, pq.deskSlug, pq.incidentID, pq.captureID)
	source := e.captures[pq.captureID].delivery
	sourceID := pq.sourceID
	if sourceID == "" {
		sourceID = "publisher:" + source.Publisher
	}
	var prior []string
	for _, rev := range e.priorReporting(e.incidents[pq.incidentID], participants, at) {
		prior = append(prior, rev.RevisionID)
	}
	return ResearchRequest{
		DeliveryID:       pq.deliveryID,
		PriorRevisionIDs: prior,
		SourceID:         sourceID,
		ID:               reqID,
		DeskID:           pq.deskID,
		DeskEntityID:     pq.deskID,
		IncidentID:       pq.incidentID,
		CaptureID:        pq.captureID,
		QuestionKey:      key,
		Question:         question,
		At:               at,
		Reason:           reason,
		Justification:    justification,
	}
}

func (e *Engine) completeResearchRun(run *ResearchRun, fixture ResearchFixture, at time.Time) error {
	if len(run.Casts) != len(run.Requests) {
		return fmt.Errorf("research %s has unmatched requests", run.ID)
	}
	for i, req := range run.Requests {
		if run.Casts[i].RecordID != fmt.Sprintf(inquiryKind+":cast:%s:%d", req.ID, i+1) {
			return fmt.Errorf("research %s has mismatched cast", run.ID)
		}
	}
	run.Status = "completed"
	run.CompletedAt = timePtr(at)
	run.Answer = fixture.Answer
	run.Sufficient = fixture.Sufficient
	run.EvidenceCaptureIDs = append([]string(nil), fixture.EvidenceCaptureIDs...)
	run.EvidenceSource = fixture.EvidenceSource
	run.ResultID = run.ID + ":result"
	run.Reports = nil
	run.Attributions = nil
	for i, req := range run.Requests {
		run.reply(req, run.Casts[i], fixture, at)
	}
	if obID := walkID("obligation", inquiryKind, run.QuestionKey); e.openObligations[obID].ID != "" {
		delete(e.openObligations, obID)
	}
	return nil
}

func (run *ResearchRun) reply(req ResearchRequest, cast types.CommitmentRecord, fixture ResearchFixture, at time.Time) {
	use := "investigation"
	if cast.Precommit.ForecastKind == "research_reuse" {
		use = "reuse"
	}
	run.Attributions = append(run.Attributions, ResearchAttribution{
		ResultUse: use,
		DeskID:    req.DeskEntityID, DeskEntityID: req.DeskEntityID,
		IncidentID: req.IncidentID, CaptureID: req.CaptureID,
		RequestID: req.ID, ResultID: run.ResultID,
	})
	reply := newResearchReportRecord(req, cast, run, fixture, at)
	reply.SubjectRefs["result_use"] = use
	run.Reports = append(run.Reports, reply)
}

func (e *Engine) noteOpenQuestion(req ResearchRequest, run *ResearchRun, status string) {
	desk := e.deskByID(req.DeskEntityID)
	if desk == nil {
		return
	}
	oq := OpenQuestion{
		QuestionKey: req.QuestionKey, Question: req.Question,
		DeskID: req.DeskEntityID, IncidentID: req.IncidentID, CaptureID: req.CaptureID,
		OpenedAt: req.At, ResearchRunID: run.ID, Status: status,
	}
	found := false
	for i := range desk.openQuestions {
		if desk.openQuestions[i].QuestionKey == req.QuestionKey && desk.openQuestions[i].IncidentID == req.IncidentID {
			desk.openQuestions[i] = oq
			found = true
			break
		}
	}
	if !found {
		desk.openQuestions = append(desk.openQuestions, oq)
	}
	if inc := e.incidents[req.IncidentID]; inc != nil {
		found = false
		for _, existing := range inc.openQuestions {
			if existing.QuestionKey == req.QuestionKey {
				found = true
				break
			}
		}
		if !found {
			inc.openQuestions = append(inc.openQuestions, oq)
		}
	}
}

func (e *Engine) attachResearchRunToIncident(incidentID, deskEntityID, questionKey, runID string) {
	inc := e.incidents[incidentID]
	if inc == nil {
		return
	}
	if !containsString(inc.researchIDs, runID) {
		inc.researchIDs = append(inc.researchIDs, runID)
	}
	_ = deskEntityID
	_ = questionKey
}

func newResearchCastRecord(req ResearchRequest, topic string, seq int) types.CommitmentRecord {
	at := req.At.UTC().Format(time.RFC3339Nano)
	p := 0.7
	return types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1,
		RecordID: fmt.Sprintf(inquiryKind+":cast:%s:%d", req.ID, seq),
		Kind:     types.CommitmentKindPrecommit,
		Prediction: types.CommitmentPrediction{
			Hypothesis: req.Question, CommittedAt: at,
		},
		Observation: types.CommitmentObservation{
			Excerpt: req.Reason, SourceRef: req.CaptureID, ObservedAt: at,
		},
		Scores:      []types.CommitmentScore{},
		Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{
			AgentID: req.DeskEntityID, ModelID: "offline-newsroom-policy",
			ContextRef: req.IncidentID, CommittedAt: at, Desk: req.DeskID,
		},
		Precommit: &types.CommitmentPrecommit{
			Question: req.Question,
			Distribution: map[string]float64{
				"answer": 0.7, "unknown": 0.3,
			},
			Resolver:     fixtureResearchActor,
			ForecastKind: "research_question",
		},
		EmitterKind: types.CommitmentEmitterAgent,
		Addressee:   fixtureResearchActor,
		// The actor is shared. Separate topic inboxes carry independent work.
		Inbox: fixtureResearchActor + ":" + topic, SenderInbox: req.DeskEntityID,
		EvidenceRefs: append([]string{req.CaptureID}, req.PriorRevisionIDs...),
		SubjectRefs: map[string]string{
			"delivery_id": req.DeliveryID, "source_id": req.SourceID, "question_key": req.QuestionKey, "incident_id": req.IncidentID,
		},
		PSuccess: &p,
	}
}

func newResearchReportRecord(req ResearchRequest, cast types.CommitmentRecord, run *ResearchRun, fixture ResearchFixture, at time.Time) types.CommitmentRecord {
	atStr := at.UTC().Format(time.RFC3339Nano)
	sourceRef := fixture.EvidenceSource
	if strings.TrimSpace(sourceRef) == "" && len(fixture.EvidenceCaptureIDs) > 0 {
		sourceRef = fixture.EvidenceCaptureIDs[0]
	}
	notes := []string{
		"adds: attributed result for canonical question " + run.QuestionKey,
		"missing: offline fixture provides no live web/model evidence",
	}
	if !fixture.Sufficient {
		notes = append(notes, "missing: fixture marked insufficient")
	}
	return types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1,
		RecordID: inquiryKind + ":report:" + req.ID,
		Kind:     types.CommitmentKindReport,
		Prediction: types.CommitmentPrediction{
			Hypothesis: fixture.Answer, CommittedAt: atStr,
		},
		Observation: types.CommitmentObservation{
			Excerpt: fixture.Answer, SourceRef: sourceRef, ObservedAt: atStr,
		},
		Scores:      []types.CommitmentScore{},
		Discrepancy: types.DiscrepancyAnswered,
		Provenance: types.CommitmentProvenance{
			AgentID: fixtureResearchActor, ModelID: "offline-fixture-research",
			ContextRef: run.ID, CommittedAt: atStr, ResolvedAt: atStr,
		},
		Report: &types.CommitmentReport{
			Summary: fixture.Answer,
			Notes:   notes,
			Claims: []types.ReportClaim{{
				Text:    fixture.Answer,
				Sources: append([]string(nil), fixture.EvidenceCaptureIDs...),
			}},
			StopReason: "completed",
		},
		EmitterKind: types.CommitmentEmitterAgent,
		Addressee:   req.DeskEntityID,
		ParentID:    cast.RecordID,
		Inbox:       cast.SenderInbox, SenderInbox: cast.Inbox,
		RelatedIDs:   []string{run.ID, run.ResultID},
		EvidenceRefs: append([]string(nil), fixture.EvidenceCaptureIDs...),
		SubjectRefs: map[string]string{
			"delivery_id": req.DeliveryID, "source_id": req.SourceID, "question_key": run.QuestionKey, "incident_id": req.IncidentID,
		},
		Final: true,
	}
}

func appendUnique(in []string, v string) []string {
	if v == "" || containsString(in, v) {
		return in
	}
	return append(in, v)
}

func joinJustifications(existing, add string) string {
	if existing == "" {
		return add
	}
	if add == "" || strings.Contains(existing, add) {
		return existing
	}
	return existing + " | " + add
}
