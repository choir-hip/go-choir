package newsroom

import (
	"context"
	"sort"
	"strconv"
	"time"

	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// SourceTrust uses math.Exp, whose last bits vary across architectures.
// Limit only the printed estimate before sealing the offline receipt.
func receiptTrustValue(v float64) float64 {
	n, err := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 14, 64), 64)
	if err != nil {
		panic(err)
	}
	return n
}

// BuildReceipt assembles the deterministic receipt from the engine state.
// A failed active batch invalidates the engine and yields a zero receipt.
func (e *Engine) BuildReceipt() Receipt {
	if e.reopenErr != nil {
		return Receipt{}
	}
	snap, _ := e.wm.Snapshot(context.Background())
	head := HeadState{
		ProjectionHead:       e.projCursor.HeadSequence,
		ProjectionHeadDigest: e.projCursor.HeadDigest,
		ProjectionDigest:     e.projCursor.Digest,
	}
	if snap != nil {
		head.WorldMachineEvents = len(snap.Events)
		head.WorldMachineSources = len(snap.Sources)
		head.WorldMachineEntities = len(snap.Entities)
		head.WorldMachineDigest = shaHex(mustJSON(worldSnapshotDigest(snap)))
	}
	var noops []NoOpRecord
	if e.durable != nil && e.noOpInbox != "" {
		loaded, err := e.loadDurableNoOps(context.Background())
		if err != nil {
			return Receipt{}
		}
		noops = loaded
	} else {
		noops = append([]NoOpRecord(nil), e.noops...)
	}
	r := Receipt{
		Schema:           ReceiptSchema,
		Version:          ReceiptVersion,
		Name:             e.sc.Name,
		ScenarioDigest:   shaHex(mustJSON(e.sc)),
		Head:             head,
		Trajectories:     e.buildTrajectories(snap),
		Front:            e.buildFrontTrajectory(),
		Wakes:            append([]WakeRecord(nil), e.wakes...),
		ResearchRuns:     e.buildResearchRuns(),
		Publications:     e.buildPublications(),
		Predictions:      e.predictionRecords(),
		Lessons:          append([]LessonRecord(nil), e.lessons...),
		Scores:           append([]ScoreRecord(nil), e.scores...),
		DeliveryOutcomes: append([]DeliveryOutcome(nil), e.deliveryOutcomes...),
		Conflicts:        append([]ConflictRecord(nil), e.conflicts...),
		NoOps:            noops,
		Editions:         append([]EditionRecord(nil), e.editions...),
		Restart:          e.restart,
		InterruptedBatches: func() []InterruptedBatchRecord {
			if len(e.interruptedBatches) == 0 {
				return nil
			}
			ids := make([]string, 0, len(e.interruptedBatches))
			for id := range e.interruptedBatches {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			out := make([]InterruptedBatchRecord, 0, len(ids))
			for _, id := range ids {
				out = append(out, e.interruptedBatches[id])
			}
			return out
		}(),
	}
	r.Costs = e.buildCostLedger()
	r.Digest = ""
	r.Digest = shaHex(mustJSON(r))
	return r
}

type snapshotDigest struct {
	Entities    map[string]worldmachine.Entity            `json:"entities"`
	Sources     map[string]worldmachine.Source            `json:"sources"`
	Events      map[string]worldmachine.Event             `json:"events"`
	Backings    map[string]worldmachine.Backing           `json:"backings"`
	Citations   map[string]worldmachine.Citation          `json:"citations"`
	Settlements map[string]worldmachine.HorizonSettlement `json:"settlements"`
}

func worldSnapshotDigest(snap *worldmachine.Snapshot) snapshotDigest {
	return snapshotDigest{
		Entities: snap.Entities, Sources: snap.Sources, Events: snap.Events,
		Backings: snap.Backings, Citations: snap.Citations, Settlements: snap.Settlements,
	}
}

func (e *Engine) buildTrajectories(snap *worldmachine.Snapshot) []DeskTrajectory {
	out := make([]DeskTrajectory, 0, len(e.deskOrder))
	for _, deskID := range e.deskOrder {
		desk := e.desks[deskID]
		tr := DeskTrajectory{
			DeskID:        desk.id,
			BeatSlug:      desk.slug,
			OpenQuestions: append([]OpenQuestion(nil), desk.openQuestions...),
			Lessons:       append([]LessonRecord(nil), desk.lessons...),
			Decisions:     append([]DecisionRecord(nil), desk.decisions...),
			ForecastIDs:   append([]string(nil), desk.forecastIDs...),
		}
		for _, incID := range desk.incidentOrder {
			inc := desk.incidents[incID]
			if inc == nil {
				continue
			}
			tr.Incidents = append(tr.Incidents, IncidentTrajectory{
				IncidentID: inc.id, OutcomeEventID: inc.outcomeEventID, BeatID: inc.beatID,
				Title: inc.title, Entities: append([]string(nil), inc.entities...),
				CaptureIDs:     append([]string(nil), inc.captures...),
				Publishers:     append([]string(nil), inc.publishers...),
				Corrections:    append([]string(nil), inc.corrections...),
				Beliefs:        append([]BeliefRecord(nil), inc.beliefs...),
				DisputedFacts:  append([]DisputedFact(nil), inc.disputes...),
				OpenQuestions:  append([]OpenQuestion(nil), inc.openQuestions...),
				PriorDecisions: append([]DecisionRecord(nil), inc.priorDecisions...),
				RevisionIDs:    append([]string(nil), inc.revisionIDs...),
				PublicationIDs: append([]string(nil), inc.publicationIDs...),
				NominationIDs:  append([]string(nil), inc.nominationIDs...),
				ResearchRunIDs: append([]string(nil), inc.researchIDs...),
			})
		}
		if snap != nil {
			tr.Calibration = worldmachine.DeskCalibrationSummary(snap, desk.id)
			tr.Trust = worldmachine.SourceTrust(snap, worldmachine.CorpusEntityID, desk.id)
			tr.Trust.Score = receiptTrustValue(tr.Trust.Score)
			tr.Trust.Low = receiptTrustValue(tr.Trust.Low)
			tr.Trust.High = receiptTrustValue(tr.Trust.High)
		}
		out = append(out, tr)
	}
	return out
}

func (e *Engine) buildFrontTrajectory() FrontTrajectory {
	return FrontTrajectory{
		DeskID:          e.front.deskID,
		Nominations:     append([]NominationRecord(nil), e.nominations...),
		Reconciliations: append([]ReconciliationRecord(nil), e.front.reconciliations...),
		Challenges:      append([]ChallengeRecord(nil), e.front.challenges...),
		Commissions:     append([]CommissionRecord(nil), e.front.commissions...),
		Editions:        append([]string(nil), e.front.editions...),
		Predictions:     append([]string(nil), e.front.predictions...),
		Lessons:         append([]LessonRecord(nil), e.front.lessons...),
		Decisions:       append([]DecisionRecord(nil), e.front.decisions...),
		NoOpNominations: e.front.noOpNominations,
	}
}

func (e *Engine) buildResearchRuns() []ResearchRun {
	out := make([]ResearchRun, 0, len(e.researchOrder))
	for _, key := range e.researchOrder {
		if run := e.research[key]; run != nil {
			out = append(out, *run)
		}
	}
	return out
}

func (e *Engine) buildPublications() []PublicationRecord {
	out := make([]PublicationRecord, 0, len(e.publicationOrder))
	for _, id := range e.publicationOrder {
		if pub := e.publications[id]; pub != nil {
			out = append(out, *pub)
		}
	}
	return out
}

func costUnknowns() []string {
	return []string{
		"model_tokens:unknown (offline replay makes zero provider calls and has no provider usage ledger)",
		"provider_spend_usd:unknown (no provider usage ledger or price schedule exists for this replay)",
		"live_editorial_quality:not_measured (deterministic offline policy is not a claim of model quality)",
	}
}

func (e *Engine) buildCostLedger() CostLedger {
	unknowns := costUnknowns()
	totals := OutcomeCost{
		OutcomeID: "total", Unit: "total",
		Captures:           len(e.captures),
		Wakes:              len(e.wakes),
		ResearchRuns:       len(e.researchOrder),
		PublicationsOpened: len(e.publicationOrder),
		Editions:           len(e.editions),
		ProviderCalls:      0, ModelTokens: nil, ProviderSpendUSD: nil,
		Unknowns: append([]string(nil), unknowns...),
	}
	for _, o := range e.deliveryOutcomes {
		switch o.Status {
		case "duplicate_capture", "duplicate_source":
			totals.DuplicateDeliveries++
		}
	}
	for _, p := range e.predictions {
		totals.PredictionMatches += len(p.Matches)
	}
	for _, run := range e.research {
		totals.ResearchReuses += len(run.Reuses)
	}
	for _, pub := range e.publications {
		totals.Revisions += len(pub.Revisions)
		if pub.SiblingOf != "" {
			totals.Siblings++
		}
	}
	for _, ed := range e.editions {
		totals.EditionStories += len(ed.Witness.Stories)
	}
	// Assign each research run's cost once to the first requesting incident.
	runOwnerIncident := map[string]string{}
	for _, key := range e.researchOrder {
		run := e.research[key]
		if run == nil || len(run.Requests) == 0 {
			continue
		}
		runOwnerIncident[run.ID] = run.Requests[0].IncidentID
	}
	perOutcome := make([]OutcomeCost, 0, len(e.incidentOrder)+len(e.editions))
	for _, incID := range e.incidentOrder {
		inc := e.incidents[incID]
		if inc == nil {
			continue
		}
		c := OutcomeCost{
			OutcomeID: inc.id, Unit: "incident", DeskID: inc.beatID,
			Captures:      len(inc.captures),
			ProviderCalls: 0, ModelTokens: nil, ProviderSpendUSD: nil,
			Unknowns: append([]string(nil), unknowns...),
		}
		for _, o := range e.deliveryOutcomes {
			if o.IncidentID == inc.id && (o.Status == "duplicate_capture" || o.Status == "duplicate_source") {
				c.DuplicateDeliveries++
			}
		}
		for _, w := range e.wakes {
			if w.DeskID == inc.beatID && containsString(w.ChangedIncidents, inc.id) {
				c.Wakes++
			}
		}
		for _, p := range e.predictions {
			if p.IncidentID == inc.id {
				c.PredictionMatches += len(p.Matches)
			}
		}
		for _, key := range e.researchOrder {
			run := e.research[key]
			if run == nil {
				continue
			}
			if runOwnerIncident[run.ID] == inc.id {
				c.ResearchRuns++
			}
			for _, req := range run.Requests {
				if req.IncidentID == inc.id && runOwnerIncident[run.ID] != inc.id {
					c.SharedResearchIDs = appendUnique(c.SharedResearchIDs, run.ID)
				}
			}
			for _, reuse := range run.Reuses {
				if reuse.IncidentID == inc.id {
					c.ResearchReuses++
				}
			}
		}
		for _, pubID := range e.publicationOrder {
			pub := e.publications[pubID]
			if pub == nil || pub.IncidentID != inc.id {
				continue
			}
			c.PublicationsOpened++
			c.Revisions += len(pub.Revisions)
			if pub.SiblingOf != "" {
				c.Siblings++
			}
		}
		perOutcome = append(perOutcome, c)
	}
	prevClock := time.Time{}
	for _, ed := range e.editions {
		c := OutcomeCost{
			OutcomeID: ed.ID, Unit: "edition", DeskID: e.front.deskID,
			Editions: 1, EditionStories: len(ed.Witness.Stories),
			Wakes:         0,
			ProviderCalls: 0, ModelTokens: nil, ProviderSpendUSD: nil,
			Unknowns: append([]string(nil), unknowns...),
		}
		for _, w := range e.wakes {
			if w.DeskID == e.front.deskID && w.At.Equal(ed.Clock) {
				c.Wakes++
			}
		}
		for _, pub := range e.publications {
			for _, rev := range pub.Revisions {
				if rev.PublishedAt.After(prevClock) && !rev.PublishedAt.After(ed.Clock) {
					c.Revisions++
				}
			}
		}
		prevClock = ed.Clock
		perOutcome = append(perOutcome, c)
	}
	return CostLedger{
		PerOutcome: perOutcome,
		Totals:     totals,
		Unknowns:   append([]string(nil), unknowns...),
	}
}
