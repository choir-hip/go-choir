package newsroomfreeze

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// ParseDecisionsJSON strictly decodes a recorded model-driven decision
// transcript. Unknown fields (including private reader preferences) fail closed.
func ParseDecisionsJSON(raw []byte) ([]ModelDecision, error) {
	var rows []ModelDecision
	if err := decodeStrictJSON(raw, &rows); err != nil {
		return nil, fmt.Errorf("decode decisions: %w", err)
	}
	return rows, nil
}

// AuditDecisions verifies model-driven continuing beat and front decisions
// against the frozen manifest and intake stream. It checks per-desk history,
// cutoff evidence availability, same-edition closure, forecast validity,
// settlement witness timing, accountable omissions, and strict 1-to-1
// usage-record linkage. It never scores importance or evaluates claim truth.
func AuditDecisions(manifest Manifest, canonicalIntake []byte, rows []ModelDecision, usage *UsageLedger) (DecisionAudit, error) {
	if err := VerifyManifest(manifest, canonicalIntake); err != nil {
		return DecisionAudit{}, err
	}
	if len(rows) == 0 {
		return DecisionAudit{}, fmt.Errorf("decision transcript is empty")
	}

	stream, err := ParseIntakeJSON(canonicalIntake)
	if err != nil {
		return DecisionAudit{}, err
	}
	norm, arrivedTimes, availTimes, editionTimes, _, winStart, winEnd, err := validateAndNormalizeIntake(stream)
	if err != nil {
		return DecisionAudit{}, err
	}

	beats := map[string]bool{}
	for _, b := range norm.Beats {
		beats[b.Slug] = true
	}
	editionIndexByID := make(map[string]int, len(norm.Editions))
	for i, ed := range norm.Editions {
		editionIndexByID[ed.EditionID] = i
	}

	// Precompute first visibility timestamp for each capture_id across the stream
	// (minimum across deliveries of max(arrived_at, available_at)).
	firstVisibleAt := map[string]time.Time{}
	for i, a := range norm.Arrivals {
		eff := maxTime(arrivedTimes[i], availTimes[i])
		if prev, ok := firstVisibleAt[a.CaptureID]; !ok || eff.Before(prev) {
			firstVisibleAt[a.CaptureID] = eff
		}
	}

	var usageByID map[string]UsageRecord
	var usageTimeByID map[string]time.Time
	if usage != nil {
		if usage.Schema != UsageLedgerSchema {
			return DecisionAudit{}, fmt.Errorf("usage ledger schema = %q, want %q", usage.Schema, UsageLedgerSchema)
		}
		if usage.ManifestSHA256 != manifest.ManifestSHA256 {
			return DecisionAudit{}, fmt.Errorf("usage ledger manifest_sha256 %q does not match manifest %q", usage.ManifestSHA256, manifest.ManifestSHA256)
		}
		armID := strings.TrimSpace(usage.ArmID)
		if armID == "" || armID != usage.ArmID {
			return DecisionAudit{}, fmt.Errorf("usage ledger arm_id must be non-empty without whitespace padding")
		}
		usageByID = make(map[string]UsageRecord, len(usage.Records))
		usageTimeByID = make(map[string]time.Time, len(usage.Records))
		for _, rec := range usage.Records {
			recID := strings.TrimSpace(rec.RecordID)
			if recID == "" || recID != rec.RecordID {
				return DecisionAudit{}, fmt.Errorf("usage ledger record_id %q must be non-empty without whitespace padding", rec.RecordID)
			}
			if _, dup := usageByID[recID]; dup {
				return DecisionAudit{}, fmt.Errorf("duplicate usage record_id %q", recID)
			}
			if rec.ArmID != armID {
				return DecisionAudit{}, fmt.Errorf("usage record %q arm_id %q != ledger arm_id %q", recID, rec.ArmID, armID)
			}
			if strings.TrimSpace(rec.DecisionID) != rec.DecisionID {
				return DecisionAudit{}, fmt.Errorf("usage record %q decision_id %q has whitespace padding", recID, rec.DecisionID)
			}
			if strings.TrimSpace(rec.EditionID) != rec.EditionID {
				return DecisionAudit{}, fmt.Errorf("usage record %q edition_id %q has whitespace padding", recID, rec.EditionID)
			}
			if !validStages[rec.Stage] {
				return DecisionAudit{}, fmt.Errorf("usage record %q: unknown stage %q", rec.RecordID, rec.Stage)
			}
			if !validStatuses[rec.Status] {
				return DecisionAudit{}, fmt.Errorf("usage record %q: unknown status %q", rec.RecordID, rec.Status)
			}
			recAt, err := parseStrictTime(rec.OccurredAt)
			if err != nil {
				return DecisionAudit{}, fmt.Errorf("usage record %q occurred_at: %w", rec.RecordID, err)
			}
			if recAt.Before(winStart) || recAt.After(winEnd) || (norm.WindowClass == WindowHoldout7D && !recAt.Before(winEnd)) {
				return DecisionAudit{}, fmt.Errorf("usage record %q occurred_at %s outside window", rec.RecordID, rec.OccurredAt)
			}
			eid := strings.TrimSpace(rec.EditionID)
			if eid != "" {
				if _, ok := editionIndexByID[eid]; !ok {
					return DecisionAudit{}, fmt.Errorf("usage record %q references unknown edition_id %q", rec.RecordID, eid)
				}
			}
			if rec.Stage == StageBeatDecision || rec.Stage == StageFrontDecision {
				if strings.TrimSpace(rec.DecisionID) == "" {
					return DecisionAudit{}, fmt.Errorf("usage record %q (%s) missing required decision_id", rec.RecordID, rec.Stage)
				}
				if eid == "" {
					return DecisionAudit{}, fmt.Errorf("usage record %q (%s) missing required edition_id", rec.RecordID, rec.Stage)
				}
			}
			if eid != "" && rec.DecisionID != "" {
				edIdx := editionIndexByID[eid]
				if recAt.After(editionTimes[edIdx]) {
					return DecisionAudit{}, fmt.Errorf("usage record %q (%s) occurred after edition %q clock %s", rec.RecordID, rec.Stage, eid, canonicalTime(editionTimes[edIdx]))
				}
				if edIdx > 0 && !recAt.After(editionTimes[edIdx-1]) {
					return DecisionAudit{}, fmt.Errorf("usage record %q (%s) occurred at %s on or before prior edition clock %s", rec.RecordID, rec.Stage, canonicalTime(recAt), canonicalTime(editionTimes[edIdx-1]))
				}
			}
			usageByID[rec.RecordID] = rec
			usageTimeByID[rec.RecordID] = recAt
		}
	}

	cutCache := map[int]map[string]bool{}
	visibleAtEdition := func(idx int) (map[string]bool, time.Time, error) {
		if idx < 0 || idx >= len(norm.Editions) {
			return nil, time.Time{}, fmt.Errorf("unknown edition index %d", idx)
		}
		if vis, ok := cutCache[idx]; ok {
			return vis, editionTimes[idx], nil
		}
		cut, _, err := buildCutFromNormalized(norm, arrivedTimes, availTimes, editionTimes, idx)
		if err != nil {
			return nil, time.Time{}, err
		}
		vis := make(map[string]bool, len(cut.Captures))
		for _, c := range cut.Captures {
			vis[c.CaptureID] = true
		}
		cutCache[idx] = vis
		return vis, editionTimes[idx], nil
	}

	heads := map[string]string{}
	decisions := map[string]ModelDecision{}
	decisionDue := map[string]time.Time{}
	pending := map[string]string{}
	settled := map[string]string{}
	seenAt := map[string]map[string]bool{}
	var agenda []string
	lastEdition := -1
	frontClosedEdition := -1
	linkedUsageOwner := map[string]string{}

	for i, row := range rows {
		id := strings.TrimSpace(row.ID)
		desk := strings.TrimSpace(row.Desk)
		if id == "" || desk == "" {
			return DecisionAudit{}, fmt.Errorf("decision %d: id and desk are required", i)
		}
		if row.Edition < lastEdition || row.Edition <= frontClosedEdition {
			return DecisionAudit{}, fmt.Errorf("decision %q: edition %d is out of order or after edition close", id, row.Edition)
		}
		// Edition closure: beat nominations from an earlier edition MUST be reconciled
		// by front at that edition before advancing to a later edition.
		if lastEdition >= 0 && row.Edition > lastEdition && len(pending) > 0 {
			return DecisionAudit{}, fmt.Errorf("decision %q: edition %d advanced with unreconciled pending beat nominations from edition %d", id, row.Edition, lastEdition)
		}

		isFront := desk == "front"
		if !isFront {
			if !beats[desk] {
				return DecisionAudit{}, fmt.Errorf("decision %q: unknown beat %q", id, desk)
			}
			if _, exists := pending[desk]; exists {
				return DecisionAudit{}, fmt.Errorf("decision %q: beat %q already has an uncombined nomination in this edition", id, desk)
			}
		}
		if strings.TrimSpace(row.Change) == "" ||
			strings.TrimSpace(row.Significance) == "" ||
			strings.TrimSpace(row.Prediction) == "" ||
			strings.TrimSpace(row.Response) == "" {
			return DecisionAudit{}, fmt.Errorf("decision %q: change, significance, prediction, and response are required", id)
		}
		if _, exists := decisions[id]; exists {
			return DecisionAudit{}, fmt.Errorf("duplicate decision id %q", id)
		}
		if row.Previous != heads[desk] {
			return DecisionAudit{}, fmt.Errorf("decision %q: previous %q does not match desk %q head %q", id, row.Previous, desk, heads[desk])
		}

		vis, now, err := visibleAtEdition(row.Edition)
		if err != nil {
			return DecisionAudit{}, fmt.Errorf("decision %q: %w", id, err)
		}
		if len(row.Basis) == 0 {
			return DecisionAudit{}, fmt.Errorf("decision %q: basis must cite at least one visible capture", id)
		}
		basisSet := make(map[string]bool, len(row.Basis))
		for _, cid := range row.Basis {
			if basisSet[cid] {
				return DecisionAudit{}, fmt.Errorf("decision %q: duplicate basis capture %q", id, cid)
			}
			if !vis[cid] {
				return DecisionAudit{}, fmt.Errorf("decision %q: basis capture %q is not available at edition %d", id, cid, row.Edition)
			}
			basisSet[cid] = true
		}

		if math.IsNaN(row.P) || math.IsInf(row.P, 0) || row.P < 0 || row.P > 1 {
			return DecisionAudit{}, fmt.Errorf("decision %q: probability %v out of [0, 1]", id, row.P)
		}
		due, err := parseStrictTime(row.Due)
		if err != nil {
			return DecisionAudit{}, fmt.Errorf("decision %q due: %w", id, err)
		}
		if !due.After(now) {
			return DecisionAudit{}, fmt.Errorf("decision %q: due %s must be strictly after edition clock %s", id, canonicalTime(due), canonicalTime(now))
		}

		for oldID, st := range row.Settle {
			prior, ok := decisions[oldID]
			if !ok || prior.Desk != desk {
				return DecisionAudit{}, fmt.Errorf("decision %q: cannot settle unknown or foreign forecast %q", id, oldID)
			}
			if _, already := settled[oldID]; already {
				return DecisionAudit{}, fmt.Errorf("decision %q: forecast %q already settled", id, oldID)
			}
			priorDue := decisionDue[oldID]
			switch st.Outcome {
			case "unknown":
				if strings.TrimSpace(st.Witness) != "" || now.Before(priorDue) {
					return DecisionAudit{}, fmt.Errorf("decision %q: unknown settlement for %q requires empty witness and clock >= due", id, oldID)
				}
			case "met", "miss":
				w := strings.TrimSpace(st.Witness)
				if w == "" || !basisSet[w] {
					return DecisionAudit{}, fmt.Errorf("decision %q: %s settlement for %q requires witness in basis", id, st.Outcome, oldID)
				}
				if seenAt[oldID][w] {
					return DecisionAudit{}, fmt.Errorf("decision %q: witness %q was already visible when %q was issued", id, w, oldID)
				}
				wTime := firstVisibleAt[w]
				priorClock := editionTimes[prior.Edition]
				if !wTime.After(priorClock) || wTime.After(priorDue) {
					return DecisionAudit{}, fmt.Errorf("decision %q: witness %q visible at %s outside forecast horizon (%s, %s]", id, w, canonicalTime(wTime), canonicalTime(priorClock), canonicalTime(priorDue))
				}
			default:
				return DecisionAudit{}, fmt.Errorf("decision %q: invalid settlement outcome %q", id, st.Outcome)
			}
			settled[oldID] = st.Outcome
		}

		if isFront {
			if len(row.Nominate) > 0 {
				return DecisionAudit{}, fmt.Errorf("decision %q: front decision must not set beat nominate field", id)
			}
			if len(pending) == 0 {
				return DecisionAudit{}, fmt.Errorf("decision %q: front decision has no pending beat nominations", id)
			}
			wantPending := make([]string, 0, len(pending))
			for _, pid := range pending {
				wantPending = append(wantPending, pid)
			}
			gotNoms := append([]string{}, row.Nominations...)
			sort.Strings(wantPending)
			sort.Strings(gotNoms)
			if !equalStringSlices(wantPending, gotNoms) {
				return DecisionAudit{}, fmt.Errorf("decision %q: front must reconcile all pending beat heads %v, got %v", id, wantPending, gotNoms)
			}
			candidates := map[string]bool{}
			for _, item := range agenda {
				candidates[item] = true
			}
			for _, nomDecID := range row.Nominations {
				for _, item := range decisions[nomDecID].Nominate {
					candidates[item] = true
				}
			}
			orderSet := map[string]bool{}
			for _, item := range row.Order {
				if strings.TrimSpace(item) == "" || orderSet[item] {
					return DecisionAudit{}, fmt.Errorf("decision %q: empty or duplicate item %q in front order", id, item)
				}
				orderSet[item] = true
			}
			for item, reason := range row.Omitted {
				if strings.TrimSpace(reason) == "" {
					return DecisionAudit{}, fmt.Errorf("decision %q: omission of %q requires a non-empty reason", id, item)
				}
				if orderSet[item] {
					return DecisionAudit{}, fmt.Errorf("decision %q: item %q cannot be both ordered and omitted", id, item)
				}
			}
			accounted := map[string]bool{}
			for item := range orderSet {
				accounted[item] = true
			}
			for item := range row.Omitted {
				accounted[item] = true
			}
			if len(accounted) != len(candidates) {
				return DecisionAudit{}, fmt.Errorf("decision %q: front order+omitted does not match all nominated and prior agenda items", id)
			}
			for item := range candidates {
				if !accounted[item] {
					return DecisionAudit{}, fmt.Errorf("decision %q: item %q was silently dropped from agenda", id, item)
				}
			}
			agenda = append([]string{}, row.Order...)
			pending = map[string]string{}
			frontClosedEdition = row.Edition
		} else {
			if len(row.Nominations) > 0 || len(row.Order) > 0 || len(row.Omitted) > 0 {
				return DecisionAudit{}, fmt.Errorf("decision %q: beat decision must not set front fields", id)
			}
			if len(row.Nominate) == 0 {
				return DecisionAudit{}, fmt.Errorf("decision %q: beat decision must nominate at least one item", id)
			}
			nomSet := map[string]bool{}
			for _, n := range row.Nominate {
				if strings.TrimSpace(n) == "" || nomSet[n] {
					return DecisionAudit{}, fmt.Errorf("decision %q: invalid or duplicate nomination %q", id, n)
				}
				nomSet[n] = true
			}
			pending[desk] = id
		}

		if usageByID != nil {
			if len(row.UsageIDs) == 0 {
				return DecisionAudit{}, fmt.Errorf("decision %q: usage_record_ids required when usage ledger is supplied", id)
			}
			wantStage := StageBeatDecision
			if isFront {
				wantStage = StageFrontDecision
			}
			wantEditionID := norm.Editions[row.Edition].EditionID
			seenRowUID := map[string]bool{}
			for _, uid := range row.UsageIDs {
				if seenRowUID[uid] {
					return DecisionAudit{}, fmt.Errorf("decision %q: duplicate usage_record_id %q", id, uid)
				}
				seenRowUID[uid] = true
				if prevOwner, already := linkedUsageOwner[uid]; already {
					return DecisionAudit{}, fmt.Errorf("decision %q: usage_record_id %q already claimed by decision %q", id, uid, prevOwner)
				}
				rec, ok := usageByID[uid]
				if !ok {
					return DecisionAudit{}, fmt.Errorf("decision %q: unknown usage_record_id %q", id, uid)
				}
				if rec.Stage != wantStage {
					return DecisionAudit{}, fmt.Errorf("decision %q: usage record %q has stage %q, want %q", id, uid, rec.Stage, wantStage)
				}
				if did := strings.TrimSpace(rec.DecisionID); did != id {
					return DecisionAudit{}, fmt.Errorf("decision %q: usage record %q decision_id %q must match %q", id, uid, did, id)
				}
				if eid := strings.TrimSpace(rec.EditionID); eid != wantEditionID {
					return DecisionAudit{}, fmt.Errorf("decision %q: usage record %q edition_id %q must match %q", id, uid, eid, wantEditionID)
				}
				recAt := usageTimeByID[uid]
				if recAt.After(now) {
					return DecisionAudit{}, fmt.Errorf("decision %q: usage record %q occurred after edition clock %s", id, uid, canonicalTime(now))
				}
				if row.Edition > 0 && !recAt.After(editionTimes[row.Edition-1]) {
					return DecisionAudit{}, fmt.Errorf("decision %q: usage record %q occurred at %s on or before prior edition clock %s", id, uid, canonicalTime(recAt), canonicalTime(editionTimes[row.Edition-1]))
				}
				linkedUsageOwner[uid] = id
			}
		}

		lastEdition = row.Edition
		decisions[id] = row
		decisionDue[id] = due
		heads[desk] = id
		seenAt[id] = vis
	}

	if len(pending) > 0 || frontClosedEdition < 0 {
		return DecisionAudit{}, fmt.Errorf("unfinished edition: pending beat nominations remain without front reconciliation")
	}
	if usage != nil {
		for _, rec := range usage.Records {
			did := strings.TrimSpace(rec.DecisionID)
			if rec.Stage == StageBeatDecision || rec.Stage == StageFrontDecision {
				if _, ok := decisions[did]; !ok {
					return DecisionAudit{}, fmt.Errorf("decision-stage usage record %q references unknown decision_id %q", rec.RecordID, did)
				}
				if owner := linkedUsageOwner[rec.RecordID]; owner != did {
					return DecisionAudit{}, fmt.Errorf("decision-stage usage record %q for decision %q was not linked by that decision (linked by %q)", rec.RecordID, did, owner)
				}
				continue
			}
			// Downstream non-decision stages (research_work, writing, scoring, etc.)
			// may optionally reference a decision_id for lineage without being placed
			// in beat/front UsageIDs; verify the referenced decision exists and the
			// record does not precede that decision's edition window.
			if did != "" {
				dec, ok := decisions[did]
				if !ok {
					return DecisionAudit{}, fmt.Errorf("downstream usage record %q references unknown decision_id %q", rec.RecordID, did)
				}
				if eid := strings.TrimSpace(rec.EditionID); eid != "" {
					if editionIndexByID[eid] < dec.Edition {
						return DecisionAudit{}, fmt.Errorf("downstream usage record %q edition %q precedes referenced decision %q edition %d", rec.RecordID, eid, did, dec.Edition)
					}
				}
				if dec.Edition > 0 {
					recAt := usageTimeByID[rec.RecordID]
					if !recAt.After(editionTimes[dec.Edition-1]) {
						return DecisionAudit{}, fmt.Errorf("downstream usage record %q occurred at %s on or before referenced decision %q prior edition clock %s", rec.RecordID, canonicalTime(recAt), did, canonicalTime(editionTimes[dec.Edition-1]))
					}
				}
			}
		}
	}

	open := make([]string, 0)
	for id := range decisions {
		if _, ok := settled[id]; !ok {
			open = append(open, id)
		}
	}
	sort.Strings(open)

	audit := DecisionAudit{
		Schema:             DecisionAuditSchema,
		Scope:              manifest.Scope,
		ManifestSHA256:     manifest.ManifestSHA256,
		DecisionCount:      len(rows),
		Heads:              heads,
		Agenda:             agenda,
		Settled:            settled,
		Open:               open,
		LinkedUsageRecords: len(linkedUsageOwner),
	}
	rawAudit, err := json.Marshal(audit)
	if err != nil {
		return DecisionAudit{}, fmt.Errorf("marshal decision audit: %w", err)
	}
	audit.AuditSHA256 = sha256Hex(rawAudit)
	return audit, nil
}
