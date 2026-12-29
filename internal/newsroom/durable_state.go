package newsroom

import (
	"fmt"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/editorial"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// Durable checkpoints use explicit JSON DTOs instead of serializing the
// unexported in-memory structs directly. Every slice order is preserved; map
// keys sort deterministically in encoding/json. These DTOs are private to
// internal/newsroom and never become a new object kind or custodian.

type durableDeskSnapshot struct {
	ID            string                    `json:"id"`
	Slug          string                    `json:"slug"`
	Label         string                    `json:"label"`
	Policy        BeatPolicy                `json:"policy"`
	TopicEntities map[string]bool           `json:"topic_entities,omitempty"`
	Incidents     []durableIncidentSnapshot `json:"incidents,omitempty"`
	IncidentOrder []string                  `json:"incident_order,omitempty"`
	Decisions     []DecisionRecord          `json:"decisions,omitempty"`
	OpenQuestions []OpenQuestion            `json:"open_questions,omitempty"`
	Lessons       []LessonRecord            `json:"lessons,omitempty"`
	ForecastIDs   []string                  `json:"forecast_ids,omitempty"`
}

type durableIncidentSnapshot struct {
	ID             string           `json:"id"`
	OutcomeEventID string           `json:"outcome_event_id"`
	BeatID         string           `json:"beat_id"`
	BeatSlug       string           `json:"beat_slug"`
	Title          string           `json:"title"`
	Entities       []string         `json:"entities,omitempty"`
	Tokens         map[string]bool  `json:"tokens,omitempty"`
	Captures       []string         `json:"captures,omitempty"`
	CaptureSet     map[string]bool  `json:"capture_set,omitempty"`
	Accounted      map[string]bool  `json:"accounted,omitempty"`
	Publishers     []string         `json:"publishers,omitempty"`
	PublisherSet   map[string]bool  `json:"publisher_set,omitempty"`
	Corrections    []string         `json:"corrections,omitempty"`
	Beliefs        []BeliefRecord   `json:"beliefs,omitempty"`
	Disputes       []DisputedFact   `json:"disputes,omitempty"`
	OpenQuestions  []OpenQuestion   `json:"open_questions,omitempty"`
	Decisions      []DecisionRecord `json:"decisions,omitempty"`
	PriorDecisions []DecisionRecord `json:"prior_decisions,omitempty"`
	RevisionIDs    []string         `json:"revision_ids,omitempty"`
	PublicationIDs []string         `json:"publication_ids,omitempty"`
	NominationIDs  []string         `json:"nomination_ids,omitempty"`
	ResearchIDs    []string         `json:"research_ids,omitempty"`
	PublicationID  string           `json:"publication_id,omitempty"`
	RevisionSeq    int              `json:"revision_seq,omitempty"`
	CurrentTitle   string           `json:"current_title,omitempty"`
	CurrentBody    string           `json:"current_body,omitempty"`
	CurrentAngle   string           `json:"current_angle,omitempty"`
	Citations      []string         `json:"citations,omitempty"`
	CitedSet       map[string]bool  `json:"cited_set,omitempty"`
	LastRevisionID string           `json:"last_revision_id,omitempty"`
	LastRevisionEv string           `json:"last_revision_ev,omitempty"`
	FirstAt        time.Time        `json:"first_at,omitempty"`
	LastAt         time.Time        `json:"last_at,omitempty"`
	LastCaptureID  string           `json:"last_capture_id,omitempty"`
	QuestionOpen   bool             `json:"question_open,omitempty"`
	ChallengeSent  bool             `json:"challenge_sent,omitempty"`
	NominationOpen bool             `json:"nomination_open,omitempty"`
}

type durableCaptureSnapshot struct {
	Delivery       Delivery  `json:"delivery"`
	CaptureID      string    `json:"capture_id"`
	Digest         string    `json:"digest"`
	SourceID       string    `json:"source_id"`
	OutcomeEventID string    `json:"outcome_event_id"`
	IncidentID     string    `json:"incident_id"`
	BeatID         string    `json:"beat_id"`
	BeatSlug       string    `json:"beat_slug"`
	SourceKey      string    `json:"source_key"`
	DeliveredAt    time.Time `json:"delivered_at"`
	AvailableAt    time.Time `json:"available_at"`
}

type durableFrontSnapshot struct {
	DeskID               string                      `json:"desk_id"`
	SeenNomination       map[string]bool             `json:"seen_nomination,omitempty"`
	Pending              []string                    `json:"pending,omitempty"`
	PendingSet           map[string]bool             `json:"pending_set,omitempty"`
	Inbox                []string                    `json:"inbox,omitempty"`
	LastNominationID     string                      `json:"last_nomination_id,omitempty"`
	NominationByID       map[string]NominationRecord `json:"nomination_by_id,omitempty"`
	Reconciliations      []ReconciliationRecord      `json:"reconciliations,omitempty"`
	Challenges           []ChallengeRecord           `json:"challenges,omitempty"`
	Commissions          []CommissionRecord          `json:"commissions,omitempty"`
	Editions             []string                    `json:"editions,omitempty"`
	Predictions          []string                    `json:"predictions,omitempty"`
	Lessons              []LessonRecord              `json:"lessons,omitempty"`
	Decisions            []DecisionRecord            `json:"decisions,omitempty"`
	NoOpNominations      int                         `json:"no_op_nominations,omitempty"`
	LatestByIncident     map[string]NominationRecord `json:"latest_by_incident,omitempty"`
	ChallengeByIncident  map[string]int              `json:"challenge_by_incident,omitempty"`
	CommissionByIncident map[string]int              `json:"commission_by_incident,omitempty"`
	ReconciledPairs      map[string]bool             `json:"reconciled_pairs,omitempty"`
}

type durableProminenceSnapshot struct {
	EventID       string    `json:"event_id"`
	DocID         string    `json:"doc_id"`
	PublicationID string    `json:"publication_id"`
	RevisionID    string    `json:"revision_id"`
	HorizonHours  int       `json:"horizon_hours"`
	CreatedAt     time.Time `json:"created_at"`
}

type durableWitnessSnapshot struct {
	Head            uint64    `json:"head"`
	HeadDigest      string    `json:"head_digest"`
	OptsHead        uint64    `json:"opts_head"`
	OptsHeadDigest  string    `json:"opts_head_digest"`
	Epoch           string    `json:"epoch"`
	Clock           time.Time `json:"clock"`
	Calibration     string    `json:"calibration"`
	Eligibility     string    `json:"eligibility"`
	AutopaperOwners []string  `json:"autopaper_owners,omitempty"`
	Section         string    `json:"section,omitempty"`
	OverlayRaw      []byte    `json:"overlay_raw,omitempty"`
	OverlaySHA      string    `json:"overlay_sha,omitempty"`
	OverlayMod      time.Time `json:"overlay_mod,omitempty"`
	OverlaySource   string    `json:"overlay_source,omitempty"`
}

type durableEngineSnapshot struct {
	Schema                string                               `json:"schema"`
	Version               int                                  `json:"version"`
	ScenarioCoreDigest    string                               `json:"scenario_core_digest"`
	PersistVersion        uint64                               `json:"persist_version"`
	ProcessedBatches      int                                  `json:"processed_batches"`
	LastBatchAt           time.Time                            `json:"last_batch_at,omitempty"`
	ProcessedBatchIDs     []string                             `json:"processed_batch_ids,omitempty"`
	ProcessedBatchDigests map[string]string                    `json:"processed_batch_digests,omitempty"`
	SourceKeys            map[string]string                    `json:"source_keys,omitempty"`
	Captures              map[string]*durableCaptureSnapshot   `json:"captures,omitempty"`
	Predictions           map[string]*PredictionRecord         `json:"predictions,omitempty"`
	PredictionOrder       []string                             `json:"prediction_order,omitempty"`
	Wakes                 []WakeRecord                         `json:"wakes,omitempty"`
	Research              map[string]*ResearchRun              `json:"research,omitempty"`
	ResearchOrder         []string                             `json:"research_order,omitempty"`
	Publications          map[string]*PublicationRecord        `json:"publications,omitempty"`
	PublicationOrder      []string                             `json:"publication_order,omitempty"`
	StoriesByDoc          map[string]string                    `json:"stories_by_doc,omitempty"`
	StoryByIncident       map[string]string                    `json:"story_by_incident,omitempty"`
	ProminenceByEvent     map[string]durableProminenceSnapshot `json:"prominence_by_event,omitempty"`
	Nominations           []NominationRecord                   `json:"nominations,omitempty"`
	NominationByID        map[string]NominationRecord          `json:"nomination_by_id,omitempty"`
	Editions              []EditionRecord                      `json:"editions,omitempty"`
	WitnessStates         []durableWitnessSnapshot             `json:"witness_states,omitempty"`
	Lessons               []LessonRecord                       `json:"lessons,omitempty"`
	LessonSeen            map[string]bool                      `json:"lesson_seen,omitempty"`
	Scores                []ScoreRecord                        `json:"scores,omitempty"`
	DeliveryOutcomes      []DeliveryOutcome                    `json:"delivery_outcomes,omitempty"`
	Conflicts             []ConflictRecord                     `json:"conflicts,omitempty"`
	NoOps                 []NoOpRecord                         `json:"noops,omitempty"`
	OpenObligations       map[string]Obligation                `json:"open_obligations,omitempty"`
	ObligationOrder       []string                             `json:"obligation_order,omitempty"`
	Restart               *RestartRecord                       `json:"restart,omitempty"`
	InterruptedBatches    map[string]InterruptedBatchRecord    `json:"interrupted_batches,omitempty"`
	Emitted               map[string]string                    `json:"emitted,omitempty"`
	ProjSeq               uint64                               `json:"proj_seq"`
	ProjectionCursor      editorial.Cursor                     `json:"projection_cursor"`
	IntentInbox           string                               `json:"intent_inbox,omitempty"`
	IntentInboxSeq        int64                                `json:"intent_inbox_seq,omitempty"`
	NoOpInbox             string                               `json:"noop_inbox,omitempty"`
	NoOpInboxSeq          int64                                `json:"noop_inbox_seq,omitempty"`
	NoOpAuditDigest       string                               `json:"noop_audit_digest,omitempty"`
	BatchIndexRoot        string                               `json:"batch_index_root,omitempty"`
	BatchIndexCount       uint64                               `json:"batch_index_count,omitempty"`
	CommitmentIDs         map[string]bool                      `json:"commitment_ids,omitempty"`
	IncidentOrder         []string                             `json:"incident_order,omitempty"`
}

func snapshotDesk(d *deskState) *durableDeskSnapshot {
	out := &durableDeskSnapshot{
		ID: d.id, Slug: d.slug, Label: d.label, Policy: d.policy,
		TopicEntities: map[string]bool{}, IncidentOrder: append([]string(nil), d.incidentOrder...),
		Decisions:     append([]DecisionRecord(nil), d.decisions...),
		OpenQuestions: append([]OpenQuestion(nil), d.openQuestions...),
		Lessons:       append([]LessonRecord(nil), d.lessons...),
		ForecastIDs:   append([]string(nil), d.forecastIDs...),
	}
	for k, v := range d.topicEntities {
		out.TopicEntities[k] = v
	}
	for _, id := range d.incidentOrder {
		inc := d.incidents[id]
		if inc == nil {
			continue
		}
		out.Incidents = append(out.Incidents, durableIncidentSnapshot{
			ID: inc.id, OutcomeEventID: inc.outcomeEventID, BeatID: inc.beatID, BeatSlug: inc.beatSlug,
			Title: inc.title, Entities: append([]string(nil), inc.entities...), Tokens: cloneSet(inc.tokens),
			Captures: append([]string(nil), inc.captures...), CaptureSet: cloneSet(inc.captureSet),
			Accounted: cloneSet(inc.accounted), Publishers: append([]string(nil), inc.publishers...),
			PublisherSet: cloneSet(inc.publisherSet), Corrections: append([]string(nil), inc.corrections...),
			Beliefs: append([]BeliefRecord(nil), inc.beliefs...), Disputes: append([]DisputedFact(nil), inc.disputes...),
			OpenQuestions:  append([]OpenQuestion(nil), inc.openQuestions...),
			Decisions:      append([]DecisionRecord(nil), inc.decisions...),
			PriorDecisions: append([]DecisionRecord(nil), inc.priorDecisions...),
			RevisionIDs:    append([]string(nil), inc.revisionIDs...),
			PublicationIDs: append([]string(nil), inc.publicationIDs...),
			NominationIDs:  append([]string(nil), inc.nominationIDs...),
			ResearchIDs:    append([]string(nil), inc.researchIDs...),
			PublicationID:  inc.publicationID, RevisionSeq: inc.revisionSeq,
			CurrentTitle: inc.currentTitle, CurrentBody: inc.currentBody, CurrentAngle: inc.currentAngle,
			Citations: append([]string(nil), inc.citations...), CitedSet: cloneSet(inc.citedSet),
			LastRevisionID: inc.lastRevisionID, LastRevisionEv: inc.lastRevisionEv,
			FirstAt: inc.firstAt, LastAt: inc.lastAt, LastCaptureID: inc.lastCaptureID,
			QuestionOpen: inc.questionOpen, ChallengeSent: inc.challengeSent, NominationOpen: inc.nominationOpen,
		})
	}
	return out
}

func restoreDesk(s *durableDeskSnapshot) *deskState {
	d := &deskState{
		id: s.ID, slug: s.Slug, label: s.Label, policy: s.Policy,
		topicEntities: cloneSet(s.TopicEntities), incidents: map[string]*incidentState{},
		incidentOrder: append([]string(nil), s.IncidentOrder...),
		decisions:     append([]DecisionRecord(nil), s.Decisions...),
		openQuestions: append([]OpenQuestion(nil), s.OpenQuestions...),
		lessons:       append([]LessonRecord(nil), s.Lessons...),
		forecastIDs:   append([]string(nil), s.ForecastIDs...),
	}
	byID := map[string]*incidentState{}
	for i := range s.Incidents {
		is := s.Incidents[i]
		inc := &incidentState{
			id: is.ID, outcomeEventID: is.OutcomeEventID, beatID: is.BeatID, beatSlug: is.BeatSlug,
			desk: d, title: is.Title, entities: append([]string(nil), is.Entities...),
			tokens: cloneSet(is.Tokens), captures: append([]string(nil), is.Captures...),
			captureSet: cloneSet(is.CaptureSet), accounted: cloneSet(is.Accounted),
			publishers: append([]string(nil), is.Publishers...), publisherSet: cloneSet(is.PublisherSet),
			corrections: append([]string(nil), is.Corrections...), beliefs: append([]BeliefRecord(nil), is.Beliefs...),
			disputes:       append([]DisputedFact(nil), is.Disputes...),
			openQuestions:  append([]OpenQuestion(nil), is.OpenQuestions...),
			decisions:      append([]DecisionRecord(nil), is.Decisions...),
			priorDecisions: append([]DecisionRecord(nil), is.PriorDecisions...),
			revisionIDs:    append([]string(nil), is.RevisionIDs...),
			publicationIDs: append([]string(nil), is.PublicationIDs...),
			nominationIDs:  append([]string(nil), is.NominationIDs...),
			researchIDs:    append([]string(nil), is.ResearchIDs...),
			publicationID:  is.PublicationID, revisionSeq: is.RevisionSeq,
			currentTitle: is.CurrentTitle, currentBody: is.CurrentBody, currentAngle: is.CurrentAngle,
			citations: append([]string(nil), is.Citations...), citedSet: cloneSet(is.CitedSet),
			lastRevisionID: is.LastRevisionID, lastRevisionEv: is.LastRevisionEv,
			firstAt: is.FirstAt, lastAt: is.LastAt, lastCaptureID: is.LastCaptureID,
			questionOpen: is.QuestionOpen, challengeSent: is.ChallengeSent, nominationOpen: is.NominationOpen,
		}
		byID[inc.id] = inc
		d.incidents[inc.id] = inc
	}
	if len(d.incidentOrder) == 0 && len(byID) > 0 {
		for _, is := range s.Incidents {
			d.incidentOrder = append(d.incidentOrder, is.ID)
		}
	}
	return d
}

func snapshotFront(f *frontState) *durableFrontSnapshot {
	out := &durableFrontSnapshot{
		DeskID: f.deskID, SeenNomination: cloneSet(f.seenNomination),
		Pending: append([]string(nil), f.pending...), PendingSet: cloneSet(f.pendingSet),
		Inbox: append([]string(nil), f.inbox...), LastNominationID: f.lastNominationID,
		NominationByID:  map[string]NominationRecord{},
		Reconciliations: append([]ReconciliationRecord(nil), f.reconciliations...),
		Challenges:      append([]ChallengeRecord(nil), f.challenges...),
		Commissions:     append([]CommissionRecord(nil), f.commissions...),
		Editions:        append([]string(nil), f.editions...), Predictions: append([]string(nil), f.predictions...),
		Lessons: append([]LessonRecord(nil), f.lessons...), Decisions: append([]DecisionRecord(nil), f.decisions...),
		NoOpNominations:     f.noOpNominations,
		LatestByIncident:    map[string]NominationRecord{},
		ChallengeByIncident: map[string]int{}, CommissionByIncident: map[string]int{},
		ReconciledPairs: map[string]bool{},
	}
	for k, v := range f.nominationByID {
		out.NominationByID[k] = v
	}
	for k, v := range f.latestByIncident {
		out.LatestByIncident[k] = v
	}
	for k, v := range f.challengeByIncident {
		out.ChallengeByIncident[k] = v
	}
	for k, v := range f.commissionByIncident {
		out.CommissionByIncident[k] = v
	}
	for k, v := range f.reconciledPairs {
		out.ReconciledPairs[k] = v
	}
	return out
}

func restoreFront(s *durableFrontSnapshot) *frontState {
	f := newFrontState()
	if s == nil {
		return f
	}
	f.deskID = s.DeskID
	f.seenNomination = cloneSet(s.SeenNomination)
	f.pending = append([]string(nil), s.Pending...)
	f.pendingSet = cloneSet(s.PendingSet)
	f.inbox = append([]string(nil), s.Inbox...)
	f.lastNominationID = s.LastNominationID
	f.nominationByID = map[string]NominationRecord{}
	for k, v := range s.NominationByID {
		f.nominationByID[k] = v
	}
	f.reconciliations = append([]ReconciliationRecord(nil), s.Reconciliations...)
	f.challenges = append([]ChallengeRecord(nil), s.Challenges...)
	f.commissions = append([]CommissionRecord(nil), s.Commissions...)
	f.editions = append([]string(nil), s.Editions...)
	f.predictions = append([]string(nil), s.Predictions...)
	f.lessons = append([]LessonRecord(nil), s.Lessons...)
	f.decisions = append([]DecisionRecord(nil), s.Decisions...)
	f.noOpNominations = s.NoOpNominations
	f.latestByIncident = map[string]NominationRecord{}
	for k, v := range s.LatestByIncident {
		f.latestByIncident[k] = v
	}
	f.challengeByIncident = map[string]int{}
	for k, v := range s.ChallengeByIncident {
		f.challengeByIncident[k] = v
	}
	f.commissionByIncident = map[string]int{}
	for k, v := range s.CommissionByIncident {
		f.commissionByIncident[k] = v
	}
	f.reconciledPairs = map[string]bool{}
	for k, v := range s.ReconciledPairs {
		f.reconciledPairs[k] = v
	}
	return f
}

func (e *Engine) captureEngineSnapshot(version uint64) durableEngineSnapshot {
	s := durableEngineSnapshot{
		Schema: DurableStateSchema, Version: 1,
		ScenarioCoreDigest: e.scenarioCoreDigest(),
		PersistVersion:     version, ProcessedBatches: e.processedBatches, LastBatchAt: e.lastBatchAt,
		SourceKeys:  map[string]string{}, Captures: map[string]*durableCaptureSnapshot{},
		Predictions: map[string]*PredictionRecord{}, PredictionOrder: append([]string(nil), e.predictionOrder...),
		Wakes: append([]WakeRecord(nil), e.wakes...), Research: map[string]*ResearchRun{},
		ResearchOrder: append([]string(nil), e.researchOrder...),
		Publications:  map[string]*PublicationRecord{}, PublicationOrder: append([]string(nil), e.publicationOrder...),
		StoriesByDoc: map[string]string{}, StoryByIncident: map[string]string{},
		ProminenceByEvent: map[string]durableProminenceSnapshot{},
		Nominations:       append([]NominationRecord(nil), e.nominations...), NominationByID: map[string]NominationRecord{},
		Editions: append([]EditionRecord(nil), e.editions...), WitnessStates: []durableWitnessSnapshot{},
		Lessons: append([]LessonRecord(nil), e.lessons...), LessonSeen: cloneSet(e.lessonSeen),
		Scores:           append([]ScoreRecord(nil), e.scores...),
		DeliveryOutcomes: append([]DeliveryOutcome(nil), e.deliveryOutcomes...),
		Conflicts:        append([]ConflictRecord(nil), e.conflicts...),
		OpenObligations:  map[string]Obligation{}, ObligationOrder: append([]string(nil), e.obligationOrder...),
		Restart: e.restart, InterruptedBatches: map[string]InterruptedBatchRecord{},
		Emitted: map[string]string{}, ProjSeq: e.projSeq,
		ProjectionCursor: e.projCursor,
		IntentInbox:      e.intentInbox, IntentInboxSeq: e.intentInboxSeq,
		NoOpInbox: e.noOpInbox, NoOpInboxSeq: e.noOpInboxSeq,
		NoOpAuditDigest: e.noOpAuditDigest,
		BatchIndexRoot:  e.batchIndexRoot, BatchIndexCount: e.batchIndexCount,
		CommitmentIDs: map[string]bool{},
		IncidentOrder: append([]string(nil), e.incidentOrder...),
	}
	// Processed batch IDs/digests and no-ops are stored outside the hot
	// snapshot once checkpoint-bound authenticated tracking is active. Keep
	// inline copies only for legacy pre-separation scopes.
	if e.durable == nil || (e.batchIndexRoot == "" && (len(e.processedIDs) > 0 || len(e.batchDigests) > 0)) {
		s.ProcessedBatchIDs = append([]string(nil), sortedKeysBool(e.processedIDs)...)
		if len(e.batchDigests) > 0 {
			s.ProcessedBatchDigests = map[string]string{}
			for k, v := range e.batchDigests {
				s.ProcessedBatchDigests[k] = v
			}
		}
	}
	if e.durable == nil || e.noOpInbox == "" {
		s.NoOps = append([]NoOpRecord(nil), e.noops...)
	}
	for k, v := range e.sourceKeys {
		s.SourceKeys[k] = v
	}
	for k, v := range e.captures {
		s.Captures[k] = &durableCaptureSnapshot{
			Delivery: v.delivery, CaptureID: v.captureID, Digest: v.digest, SourceID: v.sourceID,
			OutcomeEventID: v.outcomeEventID, IncidentID: v.incidentID, BeatID: v.beatID,
			BeatSlug: v.beatSlug, SourceKey: v.sourceKey, DeliveredAt: v.deliveredAt, AvailableAt: v.availableAt,
		}
	}
	for k, v := range e.predictions {
		cp := *v
		s.Predictions[k] = &cp
	}
	for k, v := range e.research {
		cp := *v
		s.Research[k] = &cp
	}
	for k, v := range e.publications {
		cp := *v
		cp.Revisions = append([]RevisionRecord(nil), v.Revisions...)
		s.Publications[k] = &cp
	}
	for k, v := range e.storiesByDoc {
		if v != nil {
			s.StoriesByDoc[k] = v.PublicationID
		}
	}
	for k, v := range e.storyByIncident {
		if v != nil {
			s.StoryByIncident[k] = v.PublicationID
		}
	}
	for k, v := range e.prominenceByEvent {
		s.ProminenceByEvent[k] = durableProminenceSnapshot{
			EventID: v.eventID, DocID: v.docID, PublicationID: v.publicationID,
			RevisionID: v.revisionID, HorizonHours: v.horizonHours, CreatedAt: v.createdAt,
		}
	}
	for k, v := range e.nominationByID {
		s.NominationByID[k] = v
	}
	for _, st := range e.witnessStates {
		ws := durableWitnessSnapshot{
			Head: st.head, HeadDigest: st.headDigest, OptsHead: st.opts.Head, OptsHeadDigest: st.opts.HeadDigest,
			Epoch: st.opts.Epoch, Clock: st.opts.Clock, Calibration: st.opts.Calibration,
			Eligibility: st.opts.Eligibility, AutopaperOwners: append([]string(nil), st.opts.AutopaperOwners...),
			Section: st.opts.Section, OverlayRaw: append([]byte(nil), st.overlayRaw...),
			OverlaySHA: st.overlaySHA, OverlayMod: st.overlayMod,
		}
		if st.opts.ScoreOverlay != nil {
			ws.OverlaySource = st.opts.ScoreOverlay.Source
		}
		s.WitnessStates = append(s.WitnessStates, ws)
	}
	for k, v := range e.openObligations {
		s.OpenObligations[k] = v
	}
	for k, v := range e.interruptedBatches {
		s.InterruptedBatches[k] = v
	}
	for k, v := range e.emitted {
		s.Emitted[k] = v
	}
	for k, v := range e.commitmentIDs {
		s.CommitmentIDs[k] = v
	}
	return s
}

func (e *Engine) restoreEngineSnapshot(s *durableEngineSnapshot) error {
	if s.Schema != DurableStateSchema || s.Version != 1 {
		return fmt.Errorf("durable newsroom state schema %q version %d is not %q version 1", s.Schema, s.Version, DurableStateSchema)
	}
	if s.ScenarioCoreDigest != e.scenarioCoreDigest() {
		return fmt.Errorf("durable newsroom scenario core digest %s does not match %s", s.ScenarioCoreDigest, e.scenarioCoreDigest())
	}
	e.persistVer = s.PersistVersion
	e.processedBatches = s.ProcessedBatches
	e.lastBatchAt = s.LastBatchAt
	e.processedIDs = map[string]bool{}
	e.batchDigests = map[string]string{}
	if s.BatchIndexRoot == "" {
		for _, id := range s.ProcessedBatchIDs {
			e.processedIDs[id] = true
		}
		for k, v := range s.ProcessedBatchDigests {
			e.batchDigests[k] = v
		}
	}
	e.sourceKeys = map[string]string{}
	for k, v := range s.SourceKeys {
		e.sourceKeys[k] = v
	}
	e.captures = map[string]*captureState{}
	for k, v := range s.Captures {
		if v == nil {
			continue
		}
		e.captures[k] = &captureState{
			delivery: v.Delivery, captureID: v.CaptureID, digest: v.Digest, sourceID: v.SourceID,
			outcomeEventID: v.OutcomeEventID, incidentID: v.IncidentID, beatID: v.BeatID,
			beatSlug: v.BeatSlug, sourceKey: v.SourceKey, deliveredAt: v.DeliveredAt, availableAt: v.AvailableAt,
		}
	}
	e.predictions = map[string]*PredictionRecord{}
	for k, v := range s.Predictions {
		if v == nil {
			continue
		}
		cp := *v
		e.predictions[k] = &cp
	}
	e.predictionOrder = append([]string(nil), s.PredictionOrder...)
	e.wakes = append([]WakeRecord(nil), s.Wakes...)
	e.latestByQuestion = nil
	e.research = map[string]*ResearchRun{}
	for k, v := range s.Research {
		if v == nil {
			continue
		}
		cp := *v
		e.research[k] = &cp
	}
	e.researchOrder = append([]string(nil), s.ResearchOrder...)
	// Each incident opens one publication. A sibling is an earlier
	// publication on the same beat belonging to a different incident.
	if len(s.PublicationOrder) != len(s.Publications) {
		return fmt.Errorf("durable newsroom: incomplete publication order")
	}
	e.publications = map[string]*PublicationRecord{}
	e.storiesByDoc = map[string]*PublicationRecord{}
	e.storyByIncident = map[string]*PublicationRecord{}
	for _, id := range s.PublicationOrder {
		v := s.Publications[id]
		if id == "" || v == nil || v.PublicationID != id || e.publications[id] != nil {
			return fmt.Errorf("durable newsroom: missing or duplicate publication %q", id)
		}
		if v.IncidentID == "" || e.storyByIncident[v.IncidentID] != nil {
			return fmt.Errorf("durable newsroom: missing or duplicate publication incident for %q", id)
		}
		if v.SiblingOf != "" {
			older := e.publications[v.SiblingOf]
			if older == nil || older.BeatID != v.BeatID {
				return fmt.Errorf("durable newsroom: invalid sibling for %q", id)
			}
		}
		if v.DocID == "" || e.storiesByDoc[v.DocID] != nil || s.StoriesByDoc[v.DocID] != id {
			return fmt.Errorf("durable newsroom: invalid document link for publication %q", id)
		}
		cp := *v
		cp.Revisions = append([]RevisionRecord(nil), v.Revisions...)
		e.publications[id] = &cp
		e.storiesByDoc[v.DocID] = &cp
		e.storyByIncident[v.IncidentID] = &cp
	}
	if len(e.storiesByDoc) != len(s.StoriesByDoc) || len(e.storyByIncident) != len(s.StoryByIncident) {
		return fmt.Errorf("durable newsroom: inconsistent publication index sizes")
	}
	for incident, pub := range e.storyByIncident {
		if s.StoryByIncident[incident] != pub.PublicationID {
			return fmt.Errorf("durable newsroom: invalid publication link for incident %q", incident)
		}
	}
	e.publicationOrder = append([]string(nil), s.PublicationOrder...)
	e.prominenceByEvent = map[string]prominenceEntry{}
	for k, v := range s.ProminenceByEvent {
		e.prominenceByEvent[k] = prominenceEntry{
			eventID: v.EventID, docID: v.DocID, publicationID: v.PublicationID,
			revisionID: v.RevisionID, horizonHours: v.HorizonHours, createdAt: v.CreatedAt,
		}
	}
	e.nominations = append([]NominationRecord(nil), s.Nominations...)
	e.nominationByID = map[string]NominationRecord{}
	for k, v := range s.NominationByID {
		e.nominationByID[k] = v
	}
	e.editions = append([]EditionRecord(nil), s.Editions...)
	e.witnessStates = nil
	for _, ws := range s.WitnessStates {
		st := editionWitnessState{
			head: ws.Head, headDigest: ws.HeadDigest,
			opts: editorial.WitnessOptions{
				Head: ws.OptsHead, HeadDigest: ws.OptsHeadDigest, Epoch: ws.Epoch, Clock: ws.Clock,
				Calibration: ws.Calibration, Eligibility: ws.Eligibility,
				AutopaperOwners: append([]string(nil), ws.AutopaperOwners...), Section: ws.Section,
				ScoreOverlay: &editorial.ScoreOverlay{
					Raw: append([]byte(nil), ws.OverlayRaw...), SHA256: ws.OverlaySHA,
					ModTime: ws.OverlayMod, Source: ws.OverlaySource,
				},
			},
			overlayRaw: append([]byte(nil), ws.OverlayRaw...), overlaySHA: ws.OverlaySHA, overlayMod: ws.OverlayMod,
		}
		e.witnessStates = append(e.witnessStates, st)
	}
	e.lessons = append([]LessonRecord(nil), s.Lessons...)
	e.lessonSeen = cloneSet(s.LessonSeen)
	e.scores = append([]ScoreRecord(nil), s.Scores...)
	e.deliveryOutcomes = append([]DeliveryOutcome(nil), s.DeliveryOutcomes...)
	e.conflicts = append([]ConflictRecord(nil), s.Conflicts...)
	if s.NoOpInbox == "" {
		e.noops = append([]NoOpRecord(nil), s.NoOps...)
	} else {
		e.noops = nil
	}
	e.openObligations = map[string]Obligation{}
	for k, v := range s.OpenObligations {
		e.openObligations[k] = v
	}
	e.obligationOrder = append([]string(nil), s.ObligationOrder...)
	e.restart = s.Restart
	e.interruptedBatches = map[string]InterruptedBatchRecord{}
	for k, v := range s.InterruptedBatches {
		e.interruptedBatches[k] = v
	}
	e.emitted = map[string]string{}
	for k, v := range s.Emitted {
		e.emitted[k] = v
	}
	e.projSeq = s.ProjSeq
	e.intentInbox = s.IntentInbox
	e.intentInboxSeq = s.IntentInboxSeq
	e.noOpInbox = s.NoOpInbox
	e.noOpInboxSeq = s.NoOpInboxSeq
	e.noOpAuditDigest = s.NoOpAuditDigest
	e.batchIndexRoot = s.BatchIndexRoot
	e.batchIndexCount = s.BatchIndexCount
	e.commitmentIDs = map[string]bool{}
	for k, v := range s.CommitmentIDs {
		if v {
			e.commitmentIDs[k] = true
		}
	}
	return nil
}

func sortedKeysBool(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		if v {
			out = append(out, k)
		}
	}
	// deterministic order (encoding/json sorts maps only when values are
	// already map values; the ID list is a slice).
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func (e *Engine) trajectoryDesks() map[string]string {
	out := map[string]string{
		worldmachine.NewsroomFrontEntityID: deskmanifest.Front,
	}
	for _, id := range e.deskOrder {
		if d := e.desks[id]; d != nil {
			out[id] = deskmanifest.Beat
		}
	}
	return out
}
