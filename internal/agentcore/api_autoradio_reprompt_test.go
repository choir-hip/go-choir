package agentcore

// The learned reprompt policy server (K18 G2b, design slice 2b, section 4.5).
// The failure list, written before the code:
//
//	RP1  GET does not read the notebook's ## How I ask section, calls a model,
//	     writes a record, or returns a hard-coded sentence when no line matches;
//	RP2  the resolver picks a less specific line, ignores the settled posterior,
//	     orders ties by document order, or fails to let an explicit "" win;
//	RP3  exposure does not write the autoradio.reprompt_forecast claim record
//	     with its calibration forecast (p_success, caused_by, settle_by +60s)
//	     before answering, or replays with changed fields instead of 409;
//	RP4  outcome settles twice, miscomputes Brier, unlinks the record, or
//	     fails to distinguish non-empty and empty candidate acceptance;
//	RP5  bounds (80-byte text, 8 KB / 40-line section, context key 200 bytes,
//	     exposure_id grammar, outcome enum, overlap [0,1], sent_sha256 hex)
//	     or authentication are not enforced, or one malformed line empties all
//	     the profile;
//	RP6  interpolation is not single-pass/plain-text/clamped to 80 UTF-8 bytes
//	     on one line, or leaks control characters or <<< fence tokens;
//	RP7  GET /api/autoradio/learning loses its existing fields or hides the
//	     reprompt lines/forecasts/outcomes and their accepted/Brier counts.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/calibration"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const rpNotebookHead = "# My notebook\n\n## How I ask\n"

func rpNotebook(lines string) string {
	return rpNotebookHead + lines + "\n## What you asked for\n"
}

func rpSetup(t *testing.T, nb string) (*Runtime, *APIHandler, *fakeRadio) {
	t.Helper()
	rt, fake := radioRuntime(t, oneStory())
	h := NewAPIHandler(rt)
	f := &fakeNotebook{}
	if nb != "" {
		f.userEdit(nb)
	}
	h.SetNotebook(f)
	return rt, h, fake
}

func rpGet(t *testing.T, h *APIHandler, owner string, query url.Values) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/autoradio/reprompt?"+query.Encode(), nil)
	if owner != "" {
		req.Header.Set("X-Authenticated-User", owner)
	}
	rec := httptest.NewRecorder()
	h.HandleAutoradioReprompt(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func rpQuery(mode, target, pageKind, daypart, title string) url.Values {
	q := url.Values{}
	if mode != "" {
		q.Set("mode", mode)
	}
	if target != "" {
		q.Set("target", target)
	}
	if pageKind != "" {
		q.Set("page_kind", pageKind)
	}
	if daypart != "" {
		q.Set("daypart", daypart)
	}
	if title != "" {
		q.Set("title", title)
	}
	return q
}

func rpPost(t *testing.T, h *APIHandler, handler func(http.ResponseWriter, *http.Request), path, owner string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var raw string
	switch b := body.(type) {
	case string:
		raw = b
	default:
		by, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		raw = string(by)
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(raw))
	if owner != "" {
		req.Header.Set("X-Authenticated-User", owner)
	}
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func rpExpose(t *testing.T, h *APIHandler, exposure string, res map[string]any, shownAt time.Time) map[string]any {
	t.Helper()
	body := map[string]any{
		"exposure_id": exposure, "line_id": res["line_id"], "revision": res["revision"],
		"context_key": res["context_key"], "text": res["text"], "shown_at": shownAt.UTC().Format(time.RFC3339Nano),
	}
	rec := rpPost(t, h, h.HandleAutoradioRepromptExposure, "/api/autoradio/reprompt/exposure", progOwner, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("exposure %s: %d %s", exposure, rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func rpOutcome(t *testing.T, h *APIHandler, exposure, outcome string, extra map[string]any) (int, map[string]any) {
	t.Helper()
	body := map[string]any{"exposure_id": exposure, "outcome": outcome}
	for k, v := range extra {
		body[k] = v
	}
	rec := rpPost(t, h, h.HandleAutoradioRepromptOutcome, "/api/autoradio/reprompt/outcome", progOwner, body)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestRepromptRP1GetReadsProfileReadOnlyNoModel(t *testing.T) {
	nb := rpNotebook("- [mode=manual target=desk:autoradio page=story] \"Ask about {{title}}\" [R1 · accepted 6 of 9]\n" +
		"- [mode=manual] \"Ask in manual\" [R2 · accepted 7 of 10]\n")
	rt, h, fake := rpSetup(t, nb)
	before := allRecordCount(t, rt)
	code, out := rpGet(t, h, progOwner, rpQuery("manual", "desk:autoradio", "story", "morning", "Harbor"))
	if code != http.StatusOK {
		t.Fatalf("GET reprompt: %d %v", code, out)
	}
	if out["line_id"] != "R1" || out["text"] != "Ask about Harbor" {
		t.Errorf("(RP1/RP2) resolved %v", out)
	}
	if out["context_key"] != "manual|desk:autoradio|story|morning" || out["source"] != "profile" {
		t.Errorf("(RP1) wire fields: %v", out)
	}
	rev, _ := out["revision"].(string)
	if !repromptRevisionRe.MatchString(rev) {
		t.Errorf("(RP1) revision %q", rev)
	}
	if p, _ := out["p_accept"].(float64); p != 0.5 {
		t.Errorf("(RP2) p_accept without settled outcomes = %v, want 0.5 (tag counts ignored)", p)
	}
	if after := allRecordCount(t, rt); after != before {
		t.Errorf("(RP1) GET wrote %d records", after-before)
	}
	if fake.callCount() != 0 {
		t.Errorf("(RP7) GET called the model %d times", fake.callCount())
	}
	// No matching line: empty, 200, never a hard-coded sentence.
	code, out = rpGet(t, h, progOwner, rpQuery("voice", "desk:unknown", "paper", "night", "X"))
	if code != http.StatusOK || out["text"] != "" || out["line_id"] != "" || out["p_accept"].(float64) != 0 {
		t.Errorf("(RP1) no match: %d %v", code, out)
	}
	if strings.Contains(fmt.Sprint(out["text"]), "Ask") {
		t.Errorf("(RP1) hard-coded fallback: %v", out["text"])
	}
}

func TestRepromptRP2ResolverPrecedencePosteriorAndExplicitEmpty(t *testing.T) {
	nb := rpNotebook("- [mode=manual target=desk:autoradio page=story] \"Ask about {{title}}\" [R1 · accepted 6 of 9]\n" +
		"- [mode=manual] \"Ask in manual\" [R2 · accepted 7 of 10]\n" +
		"- [mode=manual target=desk:autoradio page=story daypart=morning] \"\" [R3 · accepted 0 of 0]\n")
	rt, h, _ := rpSetup(t, nb)
	// R3 is more specific (4 fields) than R1 (3) and wins with explicit empty.
	code, out := rpGet(t, h, progOwner, rpQuery("manual", "desk:autoradio", "story", "morning", "Harbor"))
	if code != 200 || out["line_id"] != "R3" || out["text"] != "" {
		t.Fatalf("(RP2) explicit empty: %d %v", code, out)
	}
	// Without the daypart selector match R1 (3 fields) outranks R2 (1).
	_, out = rpGet(t, h, progOwner, rpQuery("manual", "desk:autoradio", "story", "night", "Harbor"))
	if out["line_id"] != "R1" {
		t.Fatalf("(RP2) specificity: %v", out)
	}
	// Same specificity: settled ledger outcomes decide the posterior.
	nb2 := rpNotebook("- [mode=voice] \"Voice A\" [R4 · accepted 0 of 0]\n" +
		"- [mode=voice] \"Voice B\" [R5 · accepted 0 of 0]\n")
	fakeNb := &fakeNotebook{}
	fakeNb.userEdit(nb2)
	h2 := NewAPIHandler(rt)
	h2.SetNotebook(fakeNb)
	_, out = rpGet(t, h2, progOwner, rpQuery("voice", "room", "paper", "evening", ""))
	if out["line_id"] != "R4" {
		t.Fatalf("(RP2) tie should be deterministic line_id order: %v", out)
	}
	shown := time.Now()
	res := out
	// R5 is not the resolver's winner yet (tie goes to R4); the client may
	// still expose any profile line for the current revision and context.
	body := map[string]any{
		"exposure_id": "exp-r5", "line_id": "R5", "revision": res["revision"],
		"context_key": res["context_key"], "text": "Voice B", "shown_at": shown.UTC().Format(time.RFC3339Nano),
	}
	if rec := rpPost(t, h2, h2.HandleAutoradioRepromptExposure, "/api/autoradio/reprompt/exposure", progOwner, body); rec.Code != http.StatusOK {
		t.Fatalf("(RP2) expose R5: %d %s", rec.Code, rec.Body.String())
	}
	code, oc := rpOutcome(t, h2, "exp-r5", "sent_same", nil)
	if code != 200 || oc["accepted"] != true {
		t.Fatalf("(RP2) settle R5: %d %v", code, oc)
	}
	_, out = rpGet(t, h2, progOwner, rpQuery("voice", "room", "paper", "evening", ""))
	if out["line_id"] != "R5" {
		t.Errorf("(RP2) posterior did not outrank tie: %v", out)
	}
	if p, _ := out["p_accept"].(float64); p < 0.666 || p > 0.667 {
		t.Errorf("(RP2) posterior p_accept = %v, want (1+1)/(1+2)=0.667", p)
	}
}

func TestRepromptRP3ExposureForecastIdempotencyAndBounds(t *testing.T) {
	nb := rpNotebook("- [mode=manual target=desk:autoradio page=story] \"Ask about {{title}}\" [R1 · accepted 0 of 0]\n")
	rt, h, fake := rpSetup(t, nb)
	_, res := rpGet(t, h, progOwner, rpQuery("manual", "desk:autoradio", "story", "morning", "Harbor"))
	shownAt := time.Now().UTC().Truncate(time.Second)
	body := map[string]any{
		"exposure_id": "exp-1", "line_id": "R1", "revision": res["revision"],
		"context_key": res["context_key"], "text": "Ask about Harbor",
		"shown_at": shownAt.Format(time.RFC3339Nano),
	}
	rec := rpPost(t, h, h.HandleAutoradioRepromptExposure, "/api/autoradio/reprompt/exposure", progOwner, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("(RP3) exposure: %d %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out["claim_id"] != "rpf:exp-1" || out["p_accept"].(float64) != 0.5 {
		t.Fatalf("(RP3) exposure answer: %v", out)
	}
	recs := tape(t, rt, kindRepromptForecast)
	if len(recs) != 1 {
		t.Fatalf("(RP3) forecast records = %d", len(recs))
	}
	r := recs[0]
	if r.RecordID != "rpf:exp-1" || r.SubjectRefs["record_kind"] != kindRepromptForecast ||
		r.SubjectRefs["line_id"] != "R1" || r.SubjectRefs["context_key"] != "manual|desk:autoradio|story|morning" ||
		r.SubjectRefs["policy_revision"] != res["revision"] ||
		r.SubjectRefs["text_sha256"] != sha256Hex("Ask about Harbor") ||
		r.SubjectRefs["p_accept"] != "0.5" {
		t.Errorf("(RP3) forecast subject refs: %+v", r.SubjectRefs)
	}
	if r.Calibration == nil || r.Calibration.Claim == nil {
		t.Fatal("(RP3) forecast is not a calibration claim")
	}
	cl := r.Calibration.Claim
	if r.Calibration.Agent != calibration.AutoradioAgent || cl.Type != types.CalibrationClaimForecast ||
		cl.Probability != 0.5 || cl.Criterion != "caused_by=reprompt:R1" {
		t.Errorf("(RP3) calibration claim: agent=%s claim=%+v", r.Calibration.Agent, cl)
	}
	dl, err := time.Parse(time.RFC3339, cl.Deadline)
	if err != nil || !dl.Equal(shownAt.Add(60*time.Second)) {
		t.Errorf("(RP3) deadline %q, want shown_at+60s %v", cl.Deadline, shownAt.Add(60*time.Second))
	}
	label, _ := types.AutoradioKindLabel(kindRepromptForecast)
	if !types.NewLabelSet(r.Provenance.Labels...).Has(label) {
		t.Errorf("(RP3) missing owner-private label %s", label)
	}
	// Idempotent replay of the same body.
	rec2 := rpPost(t, h, h.HandleAutoradioRepromptExposure, "/api/autoradio/reprompt/exposure", progOwner, body)
	if rec2.Code != http.StatusOK || len(tape(t, rt, kindRepromptForecast)) != 1 {
		t.Errorf("(RP3) replay: %d %s", rec2.Code, rec2.Body.String())
	}
	// Same id, different body -> 409.
	changed := map[string]any{}
	for k, v := range body {
		changed[k] = v
	}
	changed["text"] = "Ask about elsewhere"
	rec3 := rpPost(t, h, h.HandleAutoradioRepromptExposure, "/api/autoradio/reprompt/exposure", progOwner, changed)
	if rec3.Code != http.StatusConflict || len(tape(t, rt, kindRepromptForecast)) != 1 {
		t.Errorf("(RP3) conflicting replay: %d %s", rec3.Code, rec3.Body.String())
	}
	if fake.callCount() != 0 {
		t.Errorf("(RP7) exposure called the model %d times", fake.callCount())
	}
	// Missing line: exposure of the empty no-match answer is allowed, p=0,
	// caused_by=reprompt:empty.
	_, emptyRes := rpGet(t, h, progOwner, rpQuery("voice", "desk:other", "paper", "night", ""))
	emptyBody := map[string]any{
		"exposure_id": "exp-empty", "line_id": "", "revision": emptyRes["revision"],
		"context_key": emptyRes["context_key"], "text": "",
		"shown_at": shownAt.Format(time.RFC3339Nano),
	}
	erc := rpPost(t, h, h.HandleAutoradioRepromptExposure, "/api/autoradio/reprompt/exposure", progOwner, emptyBody)
	if erc.Code != http.StatusOK {
		t.Fatalf("(RP3) empty exposure: %d %s", erc.Code, erc.Body.String())
	}
	erec := getRecord(t, rt, "rpf:exp-empty")
	if erec == nil || erec.Calibration == nil || erec.Calibration.Claim == nil ||
		erec.Calibration.Claim.Criterion != "caused_by=reprompt:empty" || erec.Calibration.Claim.Probability != 0 {
		t.Errorf("(RP3) empty forecast: %+v", erec)
	}
}

func TestRepromptRP4OutcomeSettlesOnceAndAcceptanceRules(t *testing.T) {
	nb := rpNotebook("- [mode=manual target=desk:autoradio page=story] \"Ask about {{title}}\" [R1 · accepted 0 of 0]\n" +
		"- [mode=voice] \"\" [R2 · accepted 0 of 0]\n")
	rt, h, fake := rpSetup(t, nb)
	_, res := rpGet(t, h, progOwner, rpQuery("manual", "desk:autoradio", "story", "morning", "Harbor"))
	shown := time.Now()
	exp := rpExpose(t, h, "exp-settle", res, shown)
	if exp["claim_id"] != "rpf:exp-settle" {
		t.Fatalf("(RP4) exposure: %v", exp)
	}
	code, out := rpOutcome(t, h, "exp-settle", "sent_same", map[string]any{"sent_sha256": strings.Repeat("a", 64)})
	if code != 200 || out["status"] != "settled" || out["accepted"] != true {
		t.Fatalf("(RP4) settle: %d %v", code, out)
	}
	if b, _ := out["brier"].(float64); b != 0.25 {
		t.Errorf("(RP4) brier = %v, want (0.5-1)^2=0.25", b)
	}
	orecs := tape(t, rt, kindRepromptOutcome)
	if len(orecs) != 1 {
		t.Fatalf("(RP4) outcome records = %d", len(orecs))
	}
	o := orecs[0]
	if o.RecordID != "rpo:exp-settle" || o.ParentID != "rpf:exp-settle" ||
		len(o.RelatedIDs) != 1 || o.RelatedIDs[0] != "rpf:exp-settle" ||
		o.SubjectRefs["record_kind"] != kindRepromptOutcome || o.SubjectRefs["claim_id"] != "rpf:exp-settle" ||
		o.SubjectRefs["accepted"] != "true" || o.SubjectRefs["outcome"] != "sent_same" ||
		o.SubjectRefs["sent_sha256"] != strings.Repeat("a", 64) {
		t.Errorf("(RP4) outcome record: %+v", o)
	}
	if o.Calibration == nil || o.Calibration.Settlement == nil ||
		o.Calibration.Settlement.ClaimID != "rpf:exp-settle" || o.Calibration.Settlement.Outcome != "true" ||
		o.Calibration.Settlement.Brier == nil || *o.Calibration.Settlement.Brier != 0.25 {
		t.Errorf("(RP4) settlement: %+v", o.Calibration)
	}
	label, _ := types.AutoradioKindLabel(kindRepromptOutcome)
	if !types.NewLabelSet(o.Provenance.Labels...).Has(label) {
		t.Errorf("(RP4) missing owner-private label %s", label)
	}
	// Duplicate outcome is idempotent and writes nothing.
	code, out = rpOutcome(t, h, "exp-settle", "dismissed", nil)
	if code != 200 || out["status"] != "duplicate" || out["accepted"] != true {
		t.Errorf("(RP4) duplicate: %d %v", code, out)
	}
	if len(tape(t, rt, kindRepromptOutcome)) != 1 {
		t.Errorf("(RP4) duplicate wrote a second outcome record")
	}
	// Unknown exposure is 409.
	if code, _ := rpOutcome(t, h, "exp-missing", "sent_same", nil); code != http.StatusConflict {
		t.Errorf("(RP4) unknown exposure: %d, want 409", code)
	}
	// Second exposure of R1 now has posterior (1+1)/(1+2)=2/3.
	_, res2 := rpGet(t, h, progOwner, rpQuery("manual", "desk:autoradio", "story", "morning", "Harbor"))
	res2["text"] = "Ask about Harbor"
	rpExpose(t, h, "exp-two", res2, shown)
	code, out = rpOutcome(t, h, "exp-two", "sent_other", nil)
	if code != 200 || out["accepted"] != false {
		t.Fatalf("(RP4) second: %d %v", code, out)
	}
	wantBrier := (2.0 / 3.0) * (2.0 / 3.0)
	if b, _ := out["brier"].(float64); b < wantBrier-1e-9 || b > wantBrier+1e-9 {
		t.Errorf("(RP4) second brier = %v, want %v", b, wantBrier)
	}
	// Non-empty sent_edited needs overlap >= 0.5.
	for i, tc := range []struct {
		outcome string
		extra   map[string]any
		want    bool
	}{
		{"sent_edited", map[string]any{"overlap": 0.49}, false},
		{"sent_edited", map[string]any{"overlap": 0.5}, true},
		{"sent_other", nil, false},
		{"started_voice", nil, false},
		{"opened_menu", nil, false},
		{"dismissed", nil, false},
		{"lapsed", nil, false},
	} {
		id := fmt.Sprintf("exp-rule-%d", i)
		_, r := rpGet(t, h, progOwner, rpQuery("manual", "desk:autoradio", "story", "morning", "Harbor"))
		r["text"] = "Ask about Harbor"
		rpExpose(t, h, id, r, shown)
		code, oc := rpOutcome(t, h, id, tc.outcome, tc.extra)
		if code != 200 || oc["accepted"] != tc.want {
			t.Errorf("(RP4) non-empty %s %v: %d %v, want accepted=%v", tc.outcome, tc.extra, code, oc, tc.want)
		}
	}
	// Empty candidate: any send or started_voice accepted; menu/dismiss/lapse false.
	_, emptyLine := rpGet(t, h, progOwner, rpQuery("voice", "room", "radio", "evening", ""))
	for i, tc := range []struct {
		outcome string
		want    bool
	}{
		{"sent_same", true}, {"sent_edited", true}, {"sent_other", true}, {"started_voice", true},
		{"opened_menu", false}, {"dismissed", false}, {"lapsed", false},
	} {
		id := fmt.Sprintf("exp-empty-rule-%d", i)
		rpExpose(t, h, id, emptyLine, shown)
		code, oc := rpOutcome(t, h, id, tc.outcome, nil)
		if code != 200 || oc["accepted"] != tc.want {
			t.Errorf("(RP4) empty %s: %d %v, want accepted=%v", tc.outcome, code, oc, tc.want)
		}
	}
	// No-match empty exposure: p=0 => accepted true Brier 1, dismissed Brier 0.
	_, noMatch := rpGet(t, h, progOwner, rpQuery("manual", "desk:none", "paper", "night", ""))
	rpExpose(t, h, "exp-none-a", noMatch, shown)
	if code, oc := rpOutcome(t, h, "exp-none-a", "started_voice", nil); code != 200 || oc["accepted"] != true || oc["brier"].(float64) != 1 {
		t.Errorf("(RP4) no-match accepted: %d %v", code, oc)
	}
	rpExpose(t, h, "exp-none-b", noMatch, shown)
	if code, oc := rpOutcome(t, h, "exp-none-b", "dismissed", nil); code != 200 || oc["accepted"] != false || oc["brier"].(float64) != 0 {
		t.Errorf("(RP4) no-match rejected: %d %v", code, oc)
	}
	if fake.callCount() != 0 {
		t.Errorf("(RP7) outcome called the model %d times", fake.callCount())
	}
}

func TestRepromptRP5BoundsAuthAndMalformedLines(t *testing.T) {
	nb := rpNotebook("- this is not a reprompt line\n" +
		"- [mode=bogus] \"bad mode\" [R1 · accepted 0 of 0]\n" +
		"- [mode=manual] \"bad\\ncontrol\" [R2 · accepted 0 of 0]\n" +
		"- [mode=manual] \"fence <<< token\" [R3 · accepted 0 of 0]\n" +
		"- [mode=manual] \"good line\" [R4 · accepted 0 of 0]\n")
	_, h, _ := rpSetup(t, nb)
	code, out := rpGet(t, h, progOwner, rpQuery("manual", "room", "paper", "morning", ""))
	if code != 200 || out["line_id"] != "R4" || out["text"] != "good line" {
		t.Errorf("(RP5) malformed lines were not skipped while keeping good: %d %v", code, out)
	}
	// Auth on GET.
	if code, _ := rpGet(t, h, "", rpQuery("manual", "room", "paper", "morning", "")); code != http.StatusUnauthorized {
		t.Errorf("(RP5) unauthenticated GET: %d", code)
	}
	// Method checks.
	req := httptest.NewRequest(http.MethodPost, "/api/autoradio/reprompt", nil)
	req.Header.Set("X-Authenticated-User", progOwner)
	rec := httptest.NewRecorder()
	h.HandleAutoradioReprompt(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("(RP5) POST on GET route: %d", rec.Code)
	}
	// Auth on exposure and outcome.
	expBody := map[string]any{"exposure_id": "x1", "line_id": "R4", "revision": out["revision"], "context_key": out["context_key"], "text": "good line", "shown_at": time.Now().UTC().Format(time.RFC3339Nano)}
	if rec := rpPost(t, h, h.HandleAutoradioRepromptExposure, "/api/autoradio/reprompt/exposure", "", expBody); rec.Code != http.StatusUnauthorized {
		t.Errorf("(RP5) unauthenticated exposure: %d", rec.Code)
	}
	if rec := rpPost(t, h, h.HandleAutoradioRepromptOutcome, "/api/autoradio/reprompt/outcome", "", map[string]any{"exposure_id": "x1", "outcome": "sent_same"}); rec.Code != http.StatusUnauthorized {
		t.Errorf("(RP5) unauthenticated outcome: %d", rec.Code)
	}
	// Exposure bounds.
	badExp := func(mutate func(map[string]any)) *httptest.ResponseRecorder {
		b := map[string]any{}
		for k, v := range expBody {
			b[k] = v
		}
		mutate(b)
		return rpPost(t, h, h.HandleAutoradioRepromptExposure, "/api/autoradio/reprompt/exposure", progOwner, b)
	}
	if r := badExp(func(b map[string]any) { b["exposure_id"] = "bad id" }); r.Code != 400 {
		t.Errorf("(RP5) bad exposure_id: %d", r.Code)
	}
	if r := badExp(func(b map[string]any) { b["context_key"] = strings.Repeat("k", 201) }); r.Code != 400 {
		t.Errorf("(RP5) long context_key: %d", r.Code)
	}
	if r := badExp(func(b map[string]any) { b["text"] = strings.Repeat("x", 81) }); r.Code != 400 {
		t.Errorf("(RP5) long text: %d", r.Code)
	}
	if r := badExp(func(b map[string]any) { b["text"] = "not the line" }); r.Code != 400 {
		t.Errorf("(RP5) mismatched text: %d", r.Code)
	}
	if r := badExp(func(b map[string]any) { b["shown_at"] = "not-a-time" }); r.Code != 400 {
		t.Errorf("(RP5) bad shown_at: %d", r.Code)
	}
	if r := badExp(func(b map[string]any) { b["revision"] = "zz" }); r.Code != 400 {
		t.Errorf("(RP5) bad revision: %d", r.Code)
	}
	if r := badExp(func(b map[string]any) { b["revision"] = strings.Repeat("0", 64) }); r.Code != http.StatusConflict {
		t.Errorf("(RP5) stale revision: %d", r.Code)
	}
	if r := badExp(func(b map[string]any) { b["unknown"] = true }); r.Code != 400 {
		t.Errorf("(RP5) unknown exposure field: %d", r.Code)
	}
	// Outcome bounds.
	badOut := func(mutate func(map[string]any)) *httptest.ResponseRecorder {
		b := map[string]any{"exposure_id": "x1", "outcome": "sent_same"}
		mutate(b)
		return rpPost(t, h, h.HandleAutoradioRepromptOutcome, "/api/autoradio/reprompt/outcome", progOwner, b)
	}
	if r := badOut(func(b map[string]any) { b["outcome"] = "exploded" }); r.Code != 400 {
		t.Errorf("(RP5) bad outcome: %d", r.Code)
	}
	if r := badOut(func(b map[string]any) { b["overlap"] = 1.1 }); r.Code != 400 {
		t.Errorf("(RP5) overlap > 1: %d", r.Code)
	}
	if r := badOut(func(b map[string]any) { b["overlap"] = -0.1 }); r.Code != 400 {
		t.Errorf("(RP5) overlap < 0: %d", r.Code)
	}
	if r := badOut(func(b map[string]any) { b["sent_sha256"] = "not-hex" }); r.Code != 400 {
		t.Errorf("(RP5) bad sent_sha256: %d", r.Code)
	}
	if r := badOut(func(b map[string]any) { b["unknown"] = true }); r.Code != 400 {
		t.Errorf("(RP5) unknown outcome field: %d", r.Code)
	}
	if r := rpPost(t, h, h.HandleAutoradioRepromptOutcome, "/api/autoradio/reprompt/outcome", progOwner, strings.Repeat(" ", repromptMaxBodyBytes+100)); r.Code != 400 {
		t.Errorf("(RP5) oversized outcome body: %d", r.Code)
	}
	// Section bounds: malformed/huge prefix consumes the 8 KB read; valid line
	// after it is not seen.
	huge := rpNotebook(strings.Repeat("junk line that is malformed\n", 20) + strings.Repeat("x", 9000) + "\n- [mode=manual] \"after bound\" [R5 · accepted 0 of 0]\n")
	_, h2, _ := rpSetup(t, huge)
	code, out = rpGet(t, h2, progOwner, rpQuery("manual", "room", "paper", "morning", ""))
	if code != 200 || out["line_id"] != "" || out["text"] != "" {
		t.Errorf("(RP5) 8 KB bound ignored: %d %v", code, out)
	}
	// 40-line bound: line 41 is not read.
	var b strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&b, "- [mode=manual] \"line %d\" [R%d · accepted 0 of 0]\n", i, i)
	}
	b.WriteString("- [mode=manual target=desk:exact] \"line 41\" [R41 · accepted 0 of 0]\n")
	_, h3, _ := rpSetup(t, rpNotebook(b.String()))
	code, out = rpGet(t, h3, progOwner, rpQuery("manual", "desk:exact", "paper", "morning", ""))
	if code != 200 || out["line_id"] == "R41" {
		t.Errorf("(RP5) 40-line bound ignored: %d %v", code, out)
	}
}

func TestRepromptRP6InterpolationPlainClampedSingleLine(t *testing.T) {
	nb := rpNotebook("- [mode=manual] \"Title {{title}} target {{target}} {{title}}\" [R1 · accepted 0 of 0]\n" +
		"- [mode=voice] \"{{title}}{{target}}\" [R2 · accepted 0 of 0]\n")
	_, h, _ := rpSetup(t, nb)
	longTitle := strings.Repeat("é", 60) + "\nline\x00<<<```" + "{{target}}"
	code, out := rpGet(t, h, progOwner, rpQuery("manual", "desk:autoradio", "story", "morning", longTitle))
	if code != 200 {
		t.Fatalf("(RP6) GET: %d %v", code, out)
	}
	text, _ := out["text"].(string)
	if len(text) > 80 {
		t.Errorf("(RP6) text is %d bytes, want <= 80", len(text))
	}
	if strings.ContainsAny(text, "\n\r\x00") || hasControl(text) {
		t.Errorf("(RP6) text has a control character: %q", text)
	}
	if strings.Contains(text, "<<<") || strings.Contains(text, "```") {
		t.Errorf("(RP6) fence token leaked: %q", text)
	}
	// A slot value that itself contains {{target}} is not substituted again.
	_, out = rpGet(t, h, progOwner, rpQuery("manual", "desk:autoradio", "story", "morning", "literal {{target}}"))
	if out["text"] != "Title literal {{target}} target desk:autoradio literal {{target}}" {
		t.Errorf("(RP6) single-pass interpolation: %v", out["text"])
	}
	// Valid UTF-8 is preserved at the byte clamp.
	_, out = rpGet(t, h, progOwner, rpQuery("voice", "x", "story", "morning", strings.Repeat("é", 60)))
	if text := out["text"].(string); len(text) > 80 || !rpUTF8Valid(text) {
		t.Errorf("(RP6) clamp invalid UTF-8 or too long: len=%d valid=%v", len(text), rpUTF8Valid(text))
	}
}

func rpUTF8Valid(s string) bool {
	for _, r := range s {
		if r == '\uFFFD' {
			return false
		}
	}
	return true
}

func TestRepromptRP7LearningDefersNothingAndKeepsExistingFields(t *testing.T) {
	nb := rpNotebook("- [mode=manual target=desk:autoradio page=story] \"Ask about {{title}}\" [R1 · accepted 0 of 0]\n")
	_, h, _ := rpSetup(t, nb)
	_, res := rpGet(t, h, progOwner, rpQuery("manual", "desk:autoradio", "story", "morning", "Harbor"))
	rpExpose(t, h, "exp-learn", res, time.Now())
	if code, out := rpOutcome(t, h, "exp-learn", "sent_same", nil); code != 200 || out["accepted"] != true {
		t.Fatalf("(RP7) settle: %d %v", code, out)
	}
	code, out := learningGet(t, h, "")
	if code != 200 {
		t.Fatalf("(RP7) learning: %d", code)
	}
	for _, key := range []string{"scorecard", "rows", "truncated", "notebook", "listen_summary", "reprompt"} {
		if _, ok := out[key]; !ok {
			t.Errorf("(RP7) learning lost field %q", key)
		}
	}
	rp, _ := out["reprompt"].(map[string]any)
	if rp == nil {
		t.Fatal("(RP7) no reprompt summary")
	}
	if rp["accepted"].(float64) != 1 || rp["settled"].(float64) != 1 || rp["forecasts"].(float64) != 1 {
		t.Errorf("(RP7) summary totals: %v", rp)
	}
	if b, _ := rp["brier"].(float64); b != 0.25 {
		t.Errorf("(RP7) summary brier = %v, want 0.25", b)
	}
	lines, _ := rp["lines"].([]any)
	if len(lines) != 1 {
		t.Fatalf("(RP7) summary lines: %v", lines)
	}
	line, _ := lines[0].(map[string]any)
	if line["line_id"] != "R1" || line["accepted"].(float64) != 1 || line["of"].(float64) != 1 {
		t.Errorf("(RP7) line counts: %v", line)
	}
	if p, _ := line["p_accept"].(float64); p != (2.0 / 3.0) {
		t.Errorf("(RP7) line posterior: %v", p)
	}
	recent, _ := rp["recent"].([]any)
	if len(recent) != 1 {
		t.Fatalf("(RP7) recent pairs: %v", recent)
	}
	row, _ := recent[0].(map[string]any)
	if row["claim_id"] != "rpf:exp-learn" || row["status"] != "settled" || row["accepted"] != true ||
		row["outcome"] != "sent_same" || row["brier"].(float64) != 0.25 {
		t.Errorf("(RP7) recent row: %v", row)
	}
}
