package agentcore

import (
	"context"
	"encoding/json"
	"log"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Explicit-gap Research forecasts and outcomes. When a Texture casts Research
// it records an unresolved-gap forecast (the gap it is asking Research to
// close and the expected publishability/quality gain) BEFORE Research runs;
// when Research returns a Report the outcome stroke records new supported
// claims and independent sources added versus wasted turns. Both are ordinary
// append-only LearningRecords joined by ParentID.

func researchGapDecisionID(doc, castID string) string {
	return "research-gap:" + strings.TrimSpace(doc) + ":" + strings.TrimSpace(castID)
}

func (rt *Runtime) recordResearchGapForecast(ctx context.Context, ownerID, computerID, doc, runID string, receipt types.InboxRecordReceipt) {
	if rt == nil || rt.store == nil || strings.TrimSpace(doc) == "" || strings.TrimSpace(receipt.RecordID) == "" {
		return
	}
	gap := ""
	var evidence []string
	if rec, err := rt.store.GetCommitmentRecord(ctx, ownerID, computerID, receipt.RecordID); err == nil && rec != nil {
		if rec.Directive != nil {
			gap = strings.TrimSpace(rec.Directive.Objective)
			if b := strings.TrimSpace(rec.Directive.Body); b != "" {
				if gap != "" {
					gap += ": "
				}
				gap += b
			}
		}
		evidence = append(evidence, rec.EvidenceRefs...)
		if rec.Cast != nil {
			evidence = append(evidence, rec.Cast.Captures...)
		}
	}
	if gap == "" {
		gap = "unresolved gap on story " + doc
	}
	decisionID := researchGapDecisionID(doc, receipt.RecordID)
	if strings.TrimSpace(receipt.RecordID) != "" {
		evidence = append(evidence, strings.TrimSpace(receipt.RecordID))
	}
	provider, model, inputTokens, cachedTokens, callMs := rt.learningRunCallTelemetry(ctx, ownerID, runID)
	rec := LearningRecord{
		Version:      types.LearningVersion,
		DecisionID:   decisionID,
		Stroke:       types.LearningStrokeForecast,
		Desk:         deskmanifest.DocumentCustodianName(),
		SubjectRef:   "story:" + doc,
		Action:       "cast_research",
		PolicyRev:    captureRouterPolicyRev,
		EvidenceRefs: evidence,
		Provider:     provider,
		Model:        model,
		InputTokens:  inputTokens,
		CachedTokens: cachedTokens,
		CallMs:       callMs,
		Forecast: &LearningForecast{
			Action:              "cast_research",
			Probability:         0.5,
			ExpectedQualityGain: 0.5,
			Gap:                 intakeClip(gap, 400),
			Summary:             "unresolved gap before research: " + intakeClip(gap, 240),
		},
	}
	if err := rt.appendLearningRecord(ctx, ownerID, computerID, rec); err != nil {
		log.Printf("research gap forecast story=%s run=%s: %v", doc, runID, err)
	}
}

// runMetadataResearchCastID is the exact Texture Cast record id a research
// run was started for, carried in the run's metadata so a Report's outcome
// parents only to that exact Cast (never the first Cast in the round).
const runMetadataResearchCastID = "cast_id"

// researchTriggerCastID selects the exact unread Texture Cast that triggered
// a research run: the newest unread Cast in its research inbox conversation
// that carries an objective (the same record researchBriefThreads chooses).
func (rt *Runtime) researchTriggerCastID(ctx context.Context, ownerID, computerID, deskAgentID string) string {
	if rt == nil || rt.store == nil || !deskmanifest.IsResearchInbox(deskAgentID) {
		return ""
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return ""
	}
	after, err := rt.store.ReaderCursor(ctx, ownerID, computerID, deskAgentID, deskAgentID)
	if err != nil {
		return ""
	}
	head, err := rt.store.InboxHead(ctx, ownerID, computerID, deskAgentID)
	if err != nil || head <= after {
		return ""
	}
	if head > after+cellRecordsWindowSeqs {
		head = after + cellRecordsWindowSeqs
	}
	recs, err := rt.store.ListInboxRecords(ctx, ownerID, computerID, deskAgentID, after, head)
	if err != nil {
		return ""
	}
	doc := strings.TrimPrefix(strings.TrimSpace(deskAgentID), deskmanifest.ResearcherName()+":")
	textureInbox := deskmanifest.DocumentInbox(doc)
	conv := types.InboxConversationID(textureInbox, deskAgentID)
	chosen := ""
	for _, rec := range recs {
		if !rec.IsCast() || rec.Inbox != deskAgentID || rec.SenderInbox != textureInbox || rec.ConversationID != conv {
			continue
		}
		if len(recordBriefThreads(rec)) == 0 {
			continue
		}
		chosen = strings.TrimSpace(rec.RecordID)
	}
	return chosen
}

// researchCastIDForReport validates that the explicit castID carried by the
// research run is an exact Texture Cast record in this story's research inbox
// for this conversation and round. It never searches for a Cast by round, so
// multiple Casts in one round cannot pair ambiguously; missing or mismatched
// ids fail closed (empty parent).
func (rt *Runtime) researchCastIDForReport(ctx context.Context, ownerID, computerID, doc, castID, conversationID string, round int) string {
	castID = strings.TrimSpace(castID)
	doc = strings.TrimSpace(doc)
	conversationID = strings.TrimSpace(conversationID)
	if rt == nil || rt.store == nil || doc == "" || castID == "" || conversationID == "" || round <= 0 {
		return ""
	}
	rec, err := rt.store.GetCommitmentRecord(ctx, ownerID, computerID, castID)
	if err != nil || rec == nil || !rec.IsCast() {
		return ""
	}
	if rec.Inbox != deskmanifest.ResearchInbox(doc) || rec.SenderInbox != deskmanifest.DocumentInbox(doc) {
		return ""
	}
	if rec.ConversationID != conversationID || rec.Round != round {
		return ""
	}
	return strings.TrimSpace(rec.RecordID)
}

func (rt *Runtime) researchSourcePublisher(ctx context.Context, ownerID, computerID, uri, captureID string) string {
	if pub := strictPublisherKey(uri, ""); pub != "" {
		return pub
	}
	// A missing URI never invents a capture:<id> pseudo-publisher or reads a
	// URL-shaped capture title as one; only the capture's own URL resolves a
	// publisher, else none is contributed.
	if strings.TrimSpace(uri) != "" || strings.TrimSpace(captureID) == "" || rt == nil || rt.researchDeps == nil || rt.researchDeps.Captures == nil {
		return ""
	}
	callCtx, cancel := context.WithTimeout(ctx, eventPeerMetaTimeout)
	defer cancel()
	raw, err := rt.researchDeps.Captures.ReadCapture(callCtx, strings.TrimSpace(captureID), 0, eventPeerLeadReadChars)
	if err != nil || len(raw) == 0 {
		return ""
	}
	var got struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(raw, &got) != nil {
		return ""
	}
	return strictPublisherKey(strings.TrimSpace(got.URL), "")
}

func (rt *Runtime) recordResearchOutcome(ctx context.Context, ownerID, computerID, doc, runID, castID, rawPacket string, final bool, recordID string) {
	if rt == nil || strings.TrimSpace(doc) == "" || strings.TrimSpace(recordID) == "" {
		return
	}
	var packet types.SourcePacket
	_ = json.Unmarshal([]byte(strings.TrimSpace(rawPacket)), &packet)
	claims := len(packet.Claims)
	publishers := map[string]bool{}
	var evidence []string
	for _, src := range packet.Sources {
		uri := strings.TrimSpace(src.Target.URI)
		captureID := strings.TrimSpace(src.Target.CaptureID)
		if captureID != "" {
			evidence = append(evidence, captureID)
		} else if uri != "" {
			evidence = append(evidence, uri)
		}
		if pub := rt.researchSourcePublisher(ctx, ownerID, computerID, uri, captureID); pub != "" {
			publishers[pub] = true
		}
	}
	verdict, success := "wasted", false
	if claims > 0 || len(packet.Sources) > 0 {
		verdict, success = "supported", claims > 0
	}
	decisionID := "research-outcome:" + doc + ":" + recordID
	parentID := ""
	if strings.TrimSpace(castID) != "" {
		parentID = learningRecordID(researchGapDecisionID(doc, castID), types.LearningStrokeForecast)
	}
	provider, model, inputTokens, cachedTokens, callMs := rt.learningRunCallTelemetry(ctx, ownerID, runID)
	rec := LearningRecord{
		Version:      types.LearningVersion,
		DecisionID:   decisionID,
		ParentID:     parentID,
		Stroke:       types.LearningStrokeOutcome,
		Desk:         deskmanifest.ResearcherName(),
		SubjectRef:   "story:" + doc,
		Action:       "cast_research",
		PolicyRev:    captureRouterPolicyRev,
		EvidenceRefs: evidence,
		Provider:     provider,
		Model:        model,
		InputTokens:  inputTokens,
		CachedTokens: cachedTokens,
		CallMs:       callMs,
		Outcome: &LearningOutcome{
			Verdict:    verdict,
			Success:    success,
			NewClaims:  claims,
			NewOrigins: len(publishers),
			StoryDoc:   doc,
			Summary:    "research report final=" + boolWord(final) + " claims=" + intWord(claims) + " sources=" + intWord(len(packet.Sources)),
		},
	}
	if err := rt.appendLearningRecord(ctx, ownerID, computerID, rec); err != nil {
		log.Printf("research outcome story=%s run=%s: %v", doc, runID, err)
	}
}

func boolWord(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func intWord(v int) string {
	return strings.TrimSpace(jsonNumber(v))
}

func jsonNumber(v int) string {
	b, _ := json.Marshal(v)
	return string(b)
}
