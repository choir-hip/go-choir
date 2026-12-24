package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Explicit-gap Research forecasts and outcomes. When a Texture casts Research
// it records an unresolved-gap forecast (the gap it is asking Research to
// close and the expected publishability/quality gain) BEFORE Research runs;
// when Research returns a Report the outcome stroke records new supported
// claims and independent sources added versus wasted turns. Both are ordinary
// append-only LearningRecords joined by ParentID. A forecast's probability and
// gain are the computer's posteriors over the settled outcomes before it
// (below).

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
	// A read error leaves the prior: a learning read never fails a Cast.
	prior, err := rt.researchGapPosteriors(ctx, ownerID, computerID)
	if err != nil {
		log.Printf("research gap prior story=%s run=%s: %v", doc, runID, err)
	}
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
			Probability:         prior.Probability,
			ExpectedQualityGain: prior.ExpectedQualityGain,
			Gap:                 intakeClip(gap, 400),
			Summary:             fmt.Sprintf("unresolved gap before research (prior hit=%.2f, n=%d): %s", prior.Probability, prior.Total, intakeClip(gap, 240)),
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
	} else {
		rt.recordResearchExternalPending(ctx, ownerID, computerID, doc, castID, parentID)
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

// Research-gap posteriors: what this computer's Casts delivered, folded with
// the router's learning records (learning_record.go), so a new forecast and
// the two desks in the exchange start from evidence. The posterior and the
// track record use the EXTERNAL outcome (Texture's committed revision cited a
// source the Report brought and the story did not already cite); the self
// score Research records when its Report commits stays visible beside it as
// counts and the self-versus-external difference. The unit is the Cast, not
// the Report: Research sends interim packets before its final one, and those
// are one Cast's one outcome.

// researchGapFold keeps rolling all-time totals and the most recent
// routerLearningRecentLimit casts, so a later Report or Texture revision of
// one of them revises its contribution instead of adding another.
type researchGapFold struct {
	totals researchGapTotals
	casts  map[string]researchGapCast // by gap forecast record id
	order  []string
}

type researchGapTotals struct {
	// External (Texture's committed citation) settled outcomes.
	total, used, unused int
	// Open Casts: a Report recorded, no external settlement yet.
	pending int
	// The key signal: where Research's self score and Texture's external
	// outcome disagree on an externally settled Cast.
	selfSupportedUnused int
	selfUnsupportedUsed int
	// Self-reported claims and origins beside the external outcome, summed
	// only over externally settled Casts so old self-only history is not
	// counted.
	selfClaims, selfOrigins int
	brierSum                float64
	brierN                  int
}

type researchGapCast struct {
	forecast      bool
	p             float64
	doc, castID   string
	selfSettled   bool
	selfSupported bool
	selfClaims    int
	selfOrigins   int
	reportIDs     []string
	extPending    bool
	extSettled    bool
	extUsed       bool
}

type researchExternalCandidate struct {
	forecastRecordID string
	doc, castID      string
	reportIDs        []string
	extSettled       bool // true: settled unused, may upgrade; false: pending
}

// apply adds (sign 1) or removes (sign -1) one cast's contribution.
func (t *researchGapTotals) apply(c researchGapCast, sign int) {
	if c.extSettled {
		t.total += sign
		y := 0.0
		if c.extUsed {
			t.used += sign
			y = 1
		} else {
			t.unused += sign
		}
		if c.forecast {
			t.brierSum += float64(sign) * (c.p - y) * (c.p - y)
			t.brierN += sign
		}
		if c.selfSettled {
			t.selfClaims += sign * c.selfClaims
			t.selfOrigins += sign * c.selfOrigins
			if c.selfSupported && !c.extUsed {
				t.selfSupportedUnused += sign
			}
			if !c.selfSupported && c.extUsed {
				t.selfUnsupportedUsed += sign
			}
		}
	}
	if c.extPending && !c.extSettled {
		t.pending += sign
	}
}

func storyDocOfResearchRecord(rec LearningRecord) string {
	if rec.Outcome != nil {
		if doc := strings.TrimSpace(rec.Outcome.StoryDoc); doc != "" {
			return doc
		}
	}
	return strings.TrimPrefix(strings.TrimSpace(rec.SubjectRef), "story:")
}

func castIDFromResearchGapDecision(decisionID, doc string) string {
	prefix := "research-gap:" + strings.TrimSpace(doc) + ":"
	decisionID = strings.TrimSpace(decisionID)
	if strings.HasPrefix(decisionID, prefix) {
		return strings.TrimSpace(strings.TrimPrefix(decisionID, prefix))
	}
	return ""
}

func castIDFromExternalDecision(decisionID, doc, verdict string) string {
	prefix := "research-external-" + strings.TrimSpace(verdict) + ":" + strings.TrimSpace(doc) + ":"
	decisionID = strings.TrimSpace(decisionID)
	if strings.HasPrefix(decisionID, prefix) {
		return strings.TrimSpace(strings.TrimPrefix(decisionID, prefix))
	}
	return ""
}

func reportRecordIDFromOutcomeDecision(decisionID, doc string) string {
	prefix := "research-outcome:" + strings.TrimSpace(doc) + ":"
	decisionID = strings.TrimSpace(decisionID)
	if strings.HasPrefix(decisionID, prefix) {
		return strings.TrimSpace(strings.TrimPrefix(decisionID, prefix))
	}
	return ""
}

func (f *researchGapFold) note(recordID string, rec LearningRecord) {
	if rec.Action != "cast_research" {
		return
	}
	external := isResearchExternalRecord(rec)
	key := recordID
	switch {
	case rec.Stroke == types.LearningStrokeForecast && rec.Forecast != nil:
	case rec.Stroke == types.LearningStrokeOutcome && rec.Outcome != nil:
		// A Report no Cast was matched to counts on its own.
		if rec.ParentID != "" {
			key = rec.ParentID
		}
	default:
		return
	}
	if f.casts == nil {
		f.casts = map[string]researchGapCast{}
	}
	c, seen := f.casts[key]
	if !seen {
		if len(f.order) >= routerLearningRecentLimit {
			delete(f.casts, f.order[0])
			f.order = f.order[1:]
		}
		f.order = append(f.order, key)
	}
	f.totals.apply(c, -1)
	if rec.Forecast != nil {
		c.forecast, c.p = true, rec.Forecast.Probability
		if c.doc == "" {
			c.doc = storyDocOfResearchRecord(rec)
		}
		if c.castID == "" {
			c.castID = castIDFromResearchGapDecision(rec.DecisionID, c.doc)
		}
	}
	switch {
	case external:
		switch rec.Outcome.Verdict {
		case researchExternalPending:
			c.extPending = true
		case researchExternalUsed:
			c.extSettled, c.extUsed = true, true
		case researchExternalUnused:
			c.extSettled, c.extUsed = true, false
		}
		if c.doc == "" {
			c.doc = storyDocOfResearchRecord(rec)
		}
		if c.castID == "" {
			c.castID = castIDFromExternalDecision(rec.DecisionID, c.doc, rec.Outcome.Verdict)
		}
	case rec.Outcome != nil:
		c.selfSettled = true
		c.selfSupported = rec.Outcome.Success
		// A final packet may repeat its interims: the largest, never the sum.
		c.selfClaims = max(c.selfClaims, rec.Outcome.NewClaims)
		c.selfOrigins = max(c.selfOrigins, rec.Outcome.NewOrigins)
		if c.doc == "" {
			c.doc = storyDocOfResearchRecord(rec)
		}
		if rid := reportRecordIDFromOutcomeDecision(rec.DecisionID, c.doc); rid != "" {
			duplicate := false
			for _, existing := range c.reportIDs {
				if existing == rid {
					duplicate = true
					break
				}
			}
			if !duplicate {
				c.reportIDs = append(c.reportIDs, rid)
			}
		}
	}
	f.casts[key] = c
	f.totals.apply(c, 1)
}

func (f *researchGapFold) externalCandidates(doc string) []researchExternalCandidate {
	doc = strings.TrimSpace(doc)
	var out []researchExternalCandidate
	for key, c := range f.casts {
		if c.doc != doc || c.castID == "" || len(c.reportIDs) == 0 {
			continue
		}
		if !c.extPending && !c.extSettled {
			continue
		}
		if c.extSettled && c.extUsed {
			continue
		}
		out = append(out, researchExternalCandidate{
			forecastRecordID: key,
			doc:              c.doc,
			castID:           c.castID,
			reportIDs:        append([]string(nil), c.reportIDs...),
			extSettled:       c.extSettled,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].forecastRecordID < out[j].forecastRecordID })
	return out
}

// ResearchGapPosteriorSummary is the computer's Research record: counts and
// rates only, no text of any gap, claim or source. The posterior is over the
// EXTERNAL outcomes (Texture's committed revision cited a source the Report
// brought and the story did not already cite). Total, Supported and Wasted
// count externally settled Casts (Supported means used, Wasted means unused;
// old self-score-only records are counted in neither). TotalNewClaims and
// TotalNewOrigins are Research's self-reported totals beside the external
// score, over the externally settled Casts only. Used, Unused and Pending are
// the external counts, and SelfSupportedUnused / SelfUnsupportedUsed are the
// difference between Research's self score and Texture's external outcome.
type ResearchGapPosteriorSummary struct {
	Total           int `json:"total"`
	Supported       int `json:"supported"`
	Wasted          int `json:"wasted"`
	TotalNewClaims  int `json:"total_new_claims"`
	TotalNewOrigins int `json:"total_new_origins"`
	// Probability is the Beta(2,2) posterior that a Cast brings a source a
	// Texture revision then cites (used / externally settled).
	Probability float64 `json:"probability"`
	// ExpectedQualityGain is the same posterior over how much a Cast
	// delivered: a used Cast is worth 0.75 (half for a delivered source plus
	// a quarter for the independent origin it added); an unused Cast is zero.
	ExpectedQualityGain float64 `json:"expected_quality_gain"`
	// BrierScore is the mean squared error of the forecasts against the
	// external outcomes that have settled; -1 when none has.
	BrierScore          float64 `json:"brier_score"`
	Used                int     `json:"used"`
	Unused              int     `json:"unused"`
	Pending             int     `json:"pending"`
	SelfSupportedUnused int     `json:"self_supported_unused"`
	SelfUnsupportedUsed int     `json:"self_unsupported_used"`
}

func (t researchGapTotals) summary() ResearchGapPosteriorSummary {
	used := float64(t.used)
	out := ResearchGapPosteriorSummary{
		Total: t.total, Supported: t.used, Wasted: t.unused,
		TotalNewClaims: t.selfClaims, TotalNewOrigins: t.selfOrigins,
		Probability:         (2 + used) / float64(4+t.total),
		ExpectedQualityGain: (2 + 0.75*used) / float64(4+t.total),
		BrierScore:          -1,
		Used:                t.used, Unused: t.unused, Pending: t.pending,
		SelfSupportedUnused: t.selfSupportedUnused, SelfUnsupportedUsed: t.selfUnsupportedUsed,
	}
	if t.brierN > 0 {
		out.BrierScore = t.brierSum / float64(t.brierN)
	}
	return out
}

// researchGapPosteriors reads the computer's summary from the learning fold.
// On a read error it returns the prior with the error.
func (rt *Runtime) researchGapPosteriors(ctx context.Context, ownerID, computerID string) (ResearchGapPosteriorSummary, error) {
	snap, err := rt.routerLearningSnapshot(ctx, ownerID, computerID)
	if err != nil {
		return researchGapTotals{}.summary(), err
	}
	return snap.research.summary(), nil
}

// researchTrackRecordHeader starts the track record's user turn.
const researchTrackRecordHeader = "Research track record:"

// researchTrackRecordText is the note a desk reads; "" for a desk outside the
// Texture and Research exchange and on a computer with no settled or pending
// cast. It speaks in external counts (a settled Cast whose Report source the
// story then cited, an unused one, or one pending Texture's revision) and
// shows Research's self-versus-external difference, with no gap, claim or
// source text.
func researchTrackRecordText(desk string, s ResearchGapPosteriorSummary) string {
	if s.Total == 0 && s.Pending == 0 {
		return ""
	}
	hit := fmt.Sprintf("settled casts brought a source the story then cited in %d/%d (used=%d, unused=%d; %d pending)",
		s.Used, s.Total, s.Used, s.Unused, s.Pending)
	difference := fmt.Sprintf("Research's self score called %d supported casts that the story did not use, and called %d casts unsupported that the story did use",
		s.SelfSupportedUnused, s.SelfUnsupportedUsed)
	var guidance string
	switch desk {
	case deskmanifest.DocumentCustodianName():
		guidance = "On this computer, " + hit + ". Cast Research only for a concrete unresolved gap. " + difference + "."
	case deskmanifest.ResearcherName():
		guidance = "On this computer, " + hit + " for the whole exchange. " + difference + "; verify claims against independent sources before returning."
	default:
		return ""
	}
	return guidance
}

// researchTrackRecordInjector appends the note as a user turn after the
// history (never the system prompt or tools, so the cached prefix holds),
// once per activation and only when it differs from the last one this run
// read. Nil for desks that never read it.
func (rt *Runtime) researchTrackRecordInjector(rec *types.RunRecord, history []json.RawMessage) toolregistry.InjectUserTurnsFunc {
	if rt == nil || rt.store == nil || rec == nil {
		return nil
	}
	desk := calibrationDeskOfRun(rec)
	if desk != deskmanifest.DocumentCustodianName() && desk != deskmanifest.ResearcherName() {
		return nil
	}
	last := lastHeadedTurnText(history, researchTrackRecordHeader)
	read := false
	return func(bool) ([]json.RawMessage, error) {
		if read {
			return nil, nil
		}
		read = true
		summary, err := rt.researchGapPosteriors(context.Background(), rec.OwnerID, rec.ComputerID)
		if err != nil {
			log.Printf("research track record: %s: %v", rec.RunID, err)
			return nil, nil
		}
		text := researchTrackRecordText(desk, summary)
		if text == "" || text == last {
			return nil, nil
		}
		return []json.RawMessage{headedTurnMessage(researchTrackRecordHeader, text)}, nil
	}
}
