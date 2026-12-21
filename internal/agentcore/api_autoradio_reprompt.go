package agentcore

// The learned reprompt policy's tape-backed endpoints (design
// docs/design/autoradio-gzhel-swipe-chat-and-scripta-unification-2026-12-20.md
// section 4.5):
//
//	GET  /api/autoradio/reprompt            read the listener's notebook policy
//	POST /api/autoradio/reprompt/exposure   precommit one shown candidate
//	POST /api/autoradio/reprompt/outcome    settle it from the listener's act
//
// GET is read-only: it reads the `## How I ask` section of the listener's My
// notebook Texture document, computes each line's posterior from settled
// outcomes on the ledger, and answers with no model call and no write.
//
// Exposure writes one owner-private calibration forecast record of kind
// autoradio.reprompt_forecast, id rpf:<exposure_id>, before answering. It is
// idempotent for the same exposure body and 409 for a conflicting body.
//
// Outcome settles that forecast once through internal/calibration and writes
// one linked outcome record of kind autoradio.reprompt_outcome, id
// rpo:<exposure_id>. Its acceptance truth is the listener's own act, never a
// model score.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/calibration"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	kindRepromptForecast = "autoradio.reprompt_forecast"
	kindRepromptOutcome  = "autoradio.reprompt_outcome"

	repromptForecastPrefix = "rpf:"
	repromptOutcomePrefix  = "rpo:"
	repromptSourceProfile  = "profile"
	repromptScorerName     = "autoradio_reprompt"
	repromptCausedByEmpty  = "reprompt:empty"
	repromptSettleDelay    = 60 * time.Second
	repromptMaxBodyBytes   = 8 << 10
	repromptLedgerLimit    = 5000
	repromptRecentLimit    = 50
	repromptModelLabel     = "autoradio-reprompt-policy"
)

var (
	repromptSHA256Re = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	repromptOutcomes = map[string]bool{"sent_same": true, "sent_edited": true, "sent_other": true, "started_voice": true, "opened_menu": true, "dismissed": true, "lapsed": true}
)

type repromptExposureRequest struct {
	ExposureID string `json:"exposure_id"`
	LineID     string `json:"line_id"`
	Revision   string `json:"revision"`
	ContextKey string `json:"context_key"`
	Text       string `json:"text"`
	ShownAt    string `json:"shown_at"`
}

type repromptOutcomeRequest struct {
	ExposureID string   `json:"exposure_id"`
	Outcome    string   `json:"outcome"`
	SentSHA256 string   `json:"sent_sha256,omitempty"`
	Overlap    *float64 `json:"overlap,omitempty"`
}

// HandleAutoradioReprompt is GET /api/autoradio/reprompt.
// Query: mode, target, page_kind, daypart, title.
func (h *APIHandler) HandleAutoradioReprompt(w http.ResponseWriter, r *http.Request) {
	ownerID, ok := h.sheetOwner(w, r, http.MethodGet)
	if !ok {
		return
	}
	q := r.URL.Query()
	query := repromptQuery{
		Mode: q.Get("mode"), Target: q.Get("target"), PageKind: q.Get("page_kind"),
		Daypart: q.Get("daypart"), Title: q.Get("title"),
	}
	if query.PageKind == "" {
		query.PageKind = q.Get("page")
	}
	for name, v := range map[string]string{"mode": query.Mode, "target": query.Target, "page_kind": query.PageKind, "daypart": query.Daypart} {
		if len(v) > repromptMaxQueryFieldBytes || hasControl(v) {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: name + " is not a bounded plain-text value"})
			return
		}
	}
	if len(query.Title) > 4096 || !utf8.ValidString(query.Title) {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "title is not a bounded plain-text value"})
		return
	}
	if key := query.contextKey(); len(key) > repromptMaxContextKeyBytes || !utf8.ValidString(key) {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "the context key is longer than 200 bytes"})
		return
	}
	if h.notebook == nil {
		writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: "the notebook is not available on this computer"})
		return
	}
	ctx := r.Context()
	profile, err := h.readRepromptProfile(ctx, ownerID)
	if err != nil {
		writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: "cannot read the notebook"})
		return
	}
	counts, err := loadRepromptCounts(ctx, h.programmeLedger(), ownerID, h.rt.cfg.ComputerID)
	if err != nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "cannot read the reprompt ledger"})
		return
	}
	res := resolveReprompt(profile, query, counts)
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"revision": res.Revision, "line_id": res.LineID, "text": res.Text,
		"context_key": res.ContextKey, "p_accept": res.PAccept, "source": repromptSourceProfile,
	})
}

func (h *APIHandler) readRepromptProfile(ctx context.Context, ownerID string) (repromptProfile, error) {
	if h.notebook == nil {
		return repromptProfile{}, errors.New("no notebook service")
	}
	st, err := h.notebook.NotebookRead(ctx, ownerID, notebookCaller)
	if err != nil {
		return repromptProfile{}, err
	}
	if st.Archived || !st.Found {
		return parseRepromptProfile(""), nil
	}
	return parseRepromptProfile(st.Head.Text), nil
}

// loadRepromptCounts reads the settled reprompt outcomes for this computer
// and groups accepted/seen counts by line id.
func loadRepromptCounts(ctx context.Context, led autoradioLedger, ownerID, computer string) (repromptAcceptedCounts, error) {
	recs, _, _, err := led.ListCommitmentRecordsBySubjectRefOfComputer(ctx, ownerID, computer, "record_kind", kindRepromptOutcome, repromptLedgerLimit)
	if err != nil {
		return nil, err
	}
	counts := repromptAcceptedCounts{}
	for _, rec := range recs {
		if rec.SubjectRefs["record_kind"] != kindRepromptOutcome {
			continue
		}
		lineID := rec.SubjectRefs["line_id"]
		c := counts[lineID]
		c[1]++
		if repromptRecordAccepted(rec) {
			c[0]++
		}
		counts[lineID] = c
	}
	return counts, nil
}

func repromptRecordAccepted(rec types.CommitmentRecord) bool {
	if rec.Calibration != nil && rec.Calibration.Settlement != nil {
		return rec.Calibration.Settlement.Outcome == types.CalibrationOutcomeTrue
	}
	return rec.SubjectRefs["accepted"] == "true"
}

func repromptRecordBrier(rec types.CommitmentRecord) float64 {
	if rec.Calibration != nil && rec.Calibration.Settlement != nil && rec.Calibration.Settlement.Brier != nil {
		return *rec.Calibration.Settlement.Brier
	}
	v, _ := strconv.ParseFloat(rec.SubjectRefs["brier"], 64)
	return v
}

func decodeRepromptBody(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, repromptMaxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("trailing data after the JSON object")
	}
	return nil
}

func validRepromptContextKey(s string) bool {
	return s != "" && len(s) <= repromptMaxContextKeyBytes && utf8.ValidString(s) && !hasControl(s)
}

// HandleAutoradioRepromptExposure is POST /api/autoradio/reprompt/exposure.
func (h *APIHandler) HandleAutoradioRepromptExposure(w http.ResponseWriter, r *http.Request) {
	ownerID, ok := h.sheetOwner(w, r, http.MethodPost)
	if !ok {
		return
	}
	var req repromptExposureRequest
	if err := decodeRepromptBody(w, r, &req); err != nil {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "decode the request: " + err.Error()})
		return
	}
	if !autoradioTurnID.MatchString(req.ExposureID) {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "exposure_id is 1 to 64 characters of letters, digits and _ . -"})
		return
	}
	if !validRepromptContextKey(req.ContextKey) {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "context_key is a non-empty line of at most 200 bytes"})
		return
	}
	if !repromptRevisionRe.MatchString(req.Revision) {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "revision is not a sha256 hex digest"})
		return
	}
	if req.LineID != "" && !repromptLineIDRe.MatchString(req.LineID) {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "line_id is R1..Rn or empty"})
		return
	}
	if !validRepromptRenderedText(req.Text) {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "text is one line of at most 80 UTF-8 bytes with no control or fence token"})
		return
	}
	shownAt, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(req.ShownAt))
	if err != nil {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "shown_at is not an RFC 3339 time"})
		return
	}
	ctx := r.Context()
	led := h.programmeLedger()
	computer := h.rt.cfg.ComputerID
	claimID := repromptForecastPrefix + req.ExposureID
	if prior, err := led.GetCommitmentRecord(ctx, ownerID, computer, claimID); err != nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "cannot read the reprompt forecast"})
		return
	} else if prior != nil {
		p, same := repromptForecastMatches(*prior, req, shownAt)
		if !same {
			writeAPIJSON(w, http.StatusConflict, apiError{Error: "exposure_id already exists with a different body"})
			return
		}
		writeAPIJSON(w, http.StatusOK, map[string]any{"claim_id": claimID, "p_accept": p})
		return
	}
	if h.notebook == nil {
		writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: "the notebook is not available on this computer"})
		return
	}
	profile, err := h.readRepromptProfile(ctx, ownerID)
	if err != nil {
		writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: "cannot read the notebook"})
		return
	}
	if req.Revision != profile.Revision {
		writeAPIJSON(w, http.StatusConflict, apiError{Error: "revision is not the current reprompt policy revision; fetch the reprompt again"})
		return
	}
	counts, err := loadRepromptCounts(ctx, led, ownerID, computer)
	if err != nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "cannot read the reprompt ledger"})
		return
	}
	pAccept := 0.0
	causedBy := repromptCausedByEmpty
	if req.LineID == "" {
		if req.Text != "" {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "text does not match the empty reprompt"})
			return
		}
	} else {
		var line *repromptLine
		for i := range profile.Lines {
			if profile.Lines[i].ID == req.LineID {
				line = &profile.Lines[i]
				break
			}
		}
		if line == nil {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "line_id is not in this policy revision"})
			return
		}
		if !repromptTextMatchesTemplate(line.Template, req.Text) {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "text does not match the line for this revision"})
			return
		}
		pAccept = counts.posterior(line.ID)
		causedBy = "reprompt:" + line.ID
	}
	now := time.Now()
	rec, err := repromptForecastRecord(req, shownAt, pAccept, causedBy, ownerID, computer, now)
	if err != nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "cannot build the reprompt forecast"})
		return
	}
	if _, err := led.AppendCommitmentRecord(ctx, ownerID, computer, rec); err != nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "cannot record the reprompt forecast"})
		return
	}
	// Re-read to resolve a race between two bodies for one exposure id: the
	// first append wins, and a different body answers 409.
	stored, err := led.GetCommitmentRecord(ctx, ownerID, computer, claimID)
	if err != nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "cannot read the recorded reprompt forecast"})
		return
	}
	if stored == nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "the reprompt forecast is not readable"})
		return
	}
	pStored, same := repromptForecastMatches(*stored, req, shownAt)
	if !same {
		writeAPIJSON(w, http.StatusConflict, apiError{Error: "exposure_id already exists with a different body"})
		return
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{"claim_id": claimID, "p_accept": pStored})
}

func repromptForecastRecord(req repromptExposureRequest, shownAt time.Time, pAccept float64, causedBy, ownerID, computer string, now time.Time) (types.CommitmentRecord, error) {
	p := pAccept
	label := req.LineID
	if label == "" {
		label = "empty"
	}
	tags := []string{"autoradio", "reprompt"}
	if req.LineID != "" {
		tags = append(tags, "line:"+req.LineID)
	}
	rec, err := calibration.NewClaimRecord(calibration.ClaimRequest{
		Agent:     calibration.AgentIdentity{Name: calibration.AutoradioAgent, Model: repromptModelLabel},
		Claim:     "The listener accepts reprompt candidate " + label + " in context " + req.ContextKey,
		Type:      types.CalibrationClaimForecast,
		P:         &p,
		Criterion: "caused_by=" + causedBy,
		Deadline:  shownAt.Add(repromptSettleDelay).UTC().Format(time.RFC3339),
		Project:   "reprompt",
		Tags:      tags,
		SourceRef: "reprompt:" + req.ExposureID,
	}, now, "")
	if err != nil {
		return rec, err
	}
	rec.RecordID = repromptForecastPrefix + req.ExposureID
	rec.ComputerID = computer
	rec.SubjectRefs = map[string]string{
		"desk": autoradioDesk, "record_kind": kindRepromptForecast,
		"exposure_id": req.ExposureID, "line_id": req.LineID,
		"context_key": req.ContextKey, "policy_revision": req.Revision,
		"text_sha256": sha256Hex(req.Text), "p_accept": formatRepromptFloat(pAccept),
		"caused_by": causedBy, "shown_at": shownAt.UTC().Format(time.RFC3339Nano),
		"settle_by": shownAt.Add(repromptSettleDelay).UTC().Format(time.RFC3339Nano),
	}
	kindLabel, _ := types.AutoradioKindLabel(kindRepromptForecast)
	rec.Provenance.Labels = types.NewLabelSet(kindLabel).Strings()
	return rec, nil
}

// repromptForecastMatches compares a stored forecast with the exposure body
// for idempotency. It returns the stored forecast's p_accept.
func repromptForecastMatches(rec types.CommitmentRecord, req repromptExposureRequest, shownAt time.Time) (float64, bool) {
	p, _ := strconv.ParseFloat(rec.SubjectRefs["p_accept"], 64)
	if rec.Calibration != nil && rec.Calibration.Claim != nil {
		p = rec.Calibration.Claim.Probability
	}
	if rec.SubjectRefs["record_kind"] != kindRepromptForecast || rec.SubjectRefs["exposure_id"] != req.ExposureID ||
		rec.SubjectRefs["line_id"] != req.LineID || rec.SubjectRefs["policy_revision"] != req.Revision ||
		rec.SubjectRefs["context_key"] != req.ContextKey || rec.SubjectRefs["text_sha256"] != sha256Hex(req.Text) {
		return p, false
	}
	storedAt, err := time.Parse(time.RFC3339Nano, rec.SubjectRefs["shown_at"])
	if err != nil || !storedAt.Equal(shownAt) {
		return p, false
	}
	return p, true
}

// HandleAutoradioRepromptOutcome is POST /api/autoradio/reprompt/outcome.
func (h *APIHandler) HandleAutoradioRepromptOutcome(w http.ResponseWriter, r *http.Request) {
	ownerID, ok := h.sheetOwner(w, r, http.MethodPost)
	if !ok {
		return
	}
	var req repromptOutcomeRequest
	if err := decodeRepromptBody(w, r, &req); err != nil {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "decode the request: " + err.Error()})
		return
	}
	if !autoradioTurnID.MatchString(req.ExposureID) {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "exposure_id is 1 to 64 characters of letters, digits and _ . -"})
		return
	}
	if !repromptOutcomes[req.Outcome] {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "outcome is sent_same, sent_edited, sent_other, started_voice, opened_menu, dismissed or lapsed"})
		return
	}
	if req.SentSHA256 != "" && !repromptSHA256Re.MatchString(req.SentSHA256) {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "sent_sha256 is 64 hex digits"})
		return
	}
	if req.Overlap != nil {
		o := *req.Overlap
		if math.IsNaN(o) || math.IsInf(o, 0) || o < 0 || o > 1 {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "overlap is a number from 0 to 1"})
			return
		}
	}
	ctx := r.Context()
	led := h.programmeLedger()
	computer := h.rt.cfg.ComputerID
	forecastID := repromptForecastPrefix + req.ExposureID
	outcomeID := repromptOutcomePrefix + req.ExposureID
	if prior, err := led.GetCommitmentRecord(ctx, ownerID, computer, outcomeID); err != nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "cannot read the reprompt outcome"})
		return
	} else if prior != nil {
		writeAPIJSON(w, http.StatusOK, map[string]any{
			"status": "duplicate", "accepted": repromptRecordAccepted(*prior), "brier": repromptRecordBrier(*prior),
		})
		return
	}
	forecast, err := led.GetCommitmentRecord(ctx, ownerID, computer, forecastID)
	if err != nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "cannot read the reprompt forecast"})
		return
	}
	if forecast == nil || forecast.SubjectRefs["record_kind"] != kindRepromptForecast || forecast.Calibration == nil || forecast.Calibration.Claim == nil {
		writeAPIJSON(w, http.StatusConflict, apiError{Error: "unknown exposure_id"})
		return
	}
	pAccept := forecast.Calibration.Claim.Probability
	empty := forecast.SubjectRefs["text_sha256"] == sha256Hex("")
	accepted := repromptOutcomeAccepted(req.Outcome, req.Overlap, empty)
	y := 0.0
	settlementOutcome := types.CalibrationOutcomeFalse
	if accepted {
		y = 1.0
		settlementOutcome = types.CalibrationOutcomeTrue
	}
	now := time.Now()
	rec, err := calibration.NewSettlementRecord(*forecast, calibration.SettlementRequest{
		Outcome:  settlementOutcome,
		Evidence: []string{"reprompt:" + req.ExposureID},
		Scorer:   calibration.ScorerIdentity{Method: types.CalibrationScorerRule, Name: repromptScorerName},
		Note:     "reprompt outcome " + req.Outcome,
	}, now)
	if err != nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "cannot build the reprompt outcome"})
		return
	}
	rec.RecordID = outcomeID
	rec.ComputerID = computer
	brier := calibration.BrierScore(pAccept, y)
	refs := map[string]string{
		"desk": autoradioDesk, "record_kind": kindRepromptOutcome,
		"claim_id": forecastID, "exposure_id": req.ExposureID,
		"line_id": forecast.SubjectRefs["line_id"], "context_key": forecast.SubjectRefs["context_key"],
		"policy_revision": forecast.SubjectRefs["policy_revision"],
		"outcome":         req.Outcome, "accepted": strconv.FormatBool(accepted),
		"p_accept": formatRepromptFloat(pAccept), "brier": formatRepromptFloat(brier),
		"settled_at": now.UTC().Format(time.RFC3339Nano),
	}
	if req.SentSHA256 != "" {
		refs["sent_sha256"] = strings.ToLower(req.SentSHA256)
	}
	if req.Overlap != nil {
		refs["overlap"] = formatRepromptFloat(*req.Overlap)
	}
	rec.SubjectRefs = refs
	kindLabel, _ := types.AutoradioKindLabel(kindRepromptOutcome)
	rec.Provenance.Labels = types.NewLabelSet(kindLabel).Strings()
	if _, err := led.AppendCommitmentRecord(ctx, ownerID, computer, rec); err != nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "cannot record the reprompt outcome"})
		return
	}
	stored, err := led.GetCommitmentRecord(ctx, ownerID, computer, outcomeID)
	if err != nil || stored == nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "the reprompt outcome is not readable"})
		return
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"status": "settled", "accepted": repromptRecordAccepted(*stored), "brier": repromptRecordBrier(*stored),
	})
}

func repromptOutcomeAccepted(outcome string, overlap *float64, empty bool) bool {
	if empty {
		switch outcome {
		case "sent_same", "sent_edited", "sent_other", "started_voice":
			return true
		}
		return false
	}
	switch outcome {
	case "sent_same":
		return true
	case "sent_edited":
		return overlap != nil && *overlap >= 0.5
	}
	return false
}

// learningRepromptSummary is the additive `reprompt` object of
// GET /api/autoradio/learning: the current policy lines with their settled
// ledger counts and the latest exposure -> outcome pairs, so nothing the
// reprompt loop learned is hidden from the listener.
func (h *APIHandler) learningRepromptSummary(ctx context.Context, ownerID string) map[string]any {
	computer := h.rt.cfg.ComputerID
	led := h.programmeLedger()
	out := map[string]any{
		"source": repromptSourceProfile, "revision": "", "lines": []map[string]any{},
		"forecasts": 0, "outcomes": 0, "settled": 0, "accepted": 0, "brier": 0.0, "recent": []map[string]any{},
	}
	profile := parseRepromptProfile("")
	if h.notebook != nil {
		st, err := h.notebook.NotebookRead(ctx, ownerID, notebookCaller)
		if err != nil {
			out["notebook_unavailable"] = true
		} else if st.Found && !st.Archived {
			profile = parseRepromptProfile(st.Head.Text)
		}
	} else {
		out["notebook_unavailable"] = true
	}
	out["revision"] = profile.Revision
	outcomes, _, _, err := led.ListCommitmentRecordsBySubjectRefOfComputer(ctx, ownerID, computer, "record_kind", kindRepromptOutcome, repromptLedgerLimit)
	if err != nil {
		out["ledger_unavailable"] = true
		log.Printf("autoradio reprompt: learning read outcomes failed: %v", err)
		return out
	}
	counts := repromptAcceptedCounts{}
	outcomeByClaim := map[string]types.CommitmentRecord{}
	acceptedTotal, settledCount := 0, 0
	brierSum := 0.0
	for _, rec := range outcomes {
		if rec.SubjectRefs["record_kind"] != kindRepromptOutcome {
			continue
		}
		lineID := rec.SubjectRefs["line_id"]
		c := counts[lineID]
		c[1]++
		accepted := repromptRecordAccepted(rec)
		if accepted {
			c[0]++
			acceptedTotal++
		}
		counts[lineID] = c
		settledCount++
		brierSum += repromptRecordBrier(rec)
		if claimID := rec.SubjectRefs["claim_id"]; claimID != "" {
			outcomeByClaim[claimID] = rec
		}
	}
	forecasts, _, _, err := led.ListCommitmentRecordsBySubjectRefOfComputer(ctx, ownerID, computer, "record_kind", kindRepromptForecast, repromptLedgerLimit)
	if err != nil {
		out["ledger_unavailable"] = true
		log.Printf("autoradio reprompt: learning read forecasts failed: %v", err)
		return out
	}
	var fc []types.CommitmentRecord
	for _, rec := range forecasts {
		if rec.SubjectRefs["record_kind"] == kindRepromptForecast {
			fc = append(fc, rec)
		}
	}
	sort.SliceStable(fc, func(i, j int) bool {
		if fc[i].Provenance.CommittedAt != fc[j].Provenance.CommittedAt {
			return fc[i].Provenance.CommittedAt > fc[j].Provenance.CommittedAt
		}
		return fc[i].RecordID > fc[j].RecordID
	})
	lines := make([]map[string]any, 0, len(profile.Lines))
	for _, l := range profile.Lines {
		c := counts[l.ID]
		row := map[string]any{
			"line_id": l.ID, "selector": l.Selector.canonical(), "text": l.Template,
			"mode": l.Selector.Mode, "target": l.Selector.Target, "page": l.Selector.Page, "daypart": l.Selector.Daypart,
			"accepted": c[0], "of": c[1], "settled": c[1], "p_accept": repromptPosterior(c[0], c[1]),
		}
		lines = append(lines, row)
	}
	recent := make([]map[string]any, 0, len(fc))
	for _, rec := range fc {
		if len(recent) >= repromptRecentLimit {
			break
		}
		p, _ := strconv.ParseFloat(rec.SubjectRefs["p_accept"], 64)
		if rec.Calibration != nil && rec.Calibration.Claim != nil {
			p = rec.Calibration.Claim.Probability
		}
		row := map[string]any{
			"claim_id": rec.RecordID, "exposure_id": rec.SubjectRefs["exposure_id"],
			"line_id": rec.SubjectRefs["line_id"], "context_key": rec.SubjectRefs["context_key"],
			"policy_revision": rec.SubjectRefs["policy_revision"], "text_sha256": rec.SubjectRefs["text_sha256"],
			"p_accept": p, "caused_by": rec.SubjectRefs["caused_by"],
			"shown_at": rec.SubjectRefs["shown_at"], "settle_by": rec.SubjectRefs["settle_by"],
			"forecast_at": rec.Provenance.CommittedAt, "status": "open",
		}
		if o, ok := outcomeByClaim[rec.RecordID]; ok {
			row["status"] = "settled"
			row["outcome"] = o.SubjectRefs["outcome"]
			row["accepted"] = repromptRecordAccepted(o)
			row["brier"] = repromptRecordBrier(o)
			row["settled_at"] = o.SubjectRefs["settled_at"]
			if row["settled_at"] == "" {
				row["settled_at"] = o.Provenance.CommittedAt
			}
			row["outcome_record_id"] = o.RecordID
		}
		recent = append(recent, row)
	}
	out["lines"] = lines
	out["forecasts"] = len(fc)
	out["outcomes"] = settledCount
	out["settled"] = settledCount
	out["accepted"] = acceptedTotal
	if settledCount > 0 {
		out["brier"] = brierSum / float64(settledCount)
	}
	out["recent"] = recent
	return out
}
