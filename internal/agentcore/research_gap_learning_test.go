package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Research-gap posteriors and the desks' research track record. Failure
// modes, written before the code:
//   - F1 a Cast's forecast ignores every settled outcome (hardcoded 0.5);
//   - F2 the interim and final Reports of one Cast count as several casts;
//   - F3 a learning read error fails the Cast or loses its forecast;
//   - F4 a fresh computer's runs carry a note about nothing;
//   - F5 the note reaches Engineering, whose digest is an A/B experiment;
//   - F6 the note carries a title, gap, claim or source;
//   - F7 a resumed activation repeats an unchanged note;
//   - F8 the summary is lost on a restart (cold fold).
//
// What decides the posterior is Texture's use (research_use_learning_test.go).

const (
	gapOwner       = "owner-gap-posterior"
	gapTrackHeader = "Research track record:"
	gapSecret      = "ZEBRAQUARTZ"
)

const (
	gapWastedPacket    = `{"summary":"ZEBRAQUARTZ nothing","claims":[],"sources":[]}`
	gapSupportedPacket = `{"summary":"ZEBRAQUARTZ found","claims":[{"text":"ZEBRAQUARTZ claim","sources":["https://www.reuters.com/zebraquartz"]}],"sources":[{"source_id":"s1","target":{"kind":"web_url","uri":"https://www.reuters.com/zebraquartz","capture_id":"cap-zq"}}]}`
)

func gapCast(t *testing.T, rt *Runtime, doc, castID string) {
	t.Helper()
	rt.recordResearchGapForecast(context.Background(), gapOwner, rt.cfg.ComputerID, doc, "run-tex", types.InboxRecordReceipt{RecordID: castID, Inbox: deskmanifest.ResearchInbox(doc)})
}

func gapForecastOf(t *testing.T, rt *Runtime, doc, castID string) LearningForecast {
	t.Helper()
	recs, err := rt.LearningRecords(context.Background(), gapOwner, rt.cfg.ComputerID)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range recs {
		if rec.DecisionID == researchGapDecisionID(doc, castID) && rec.Forecast != nil {
			return *rec.Forecast
		}
	}
	t.Fatalf("no forecast for cast %s", castID)
	return LearningForecast{}
}

// gapHistory casts n times and settles each with one final report.
func gapHistory(t *testing.T, rt *Runtime, n int, packet string) {
	t.Helper()
	for i := 0; i < n; i++ {
		castID := fmt.Sprintf("cast-h%d", i)
		gapCast(t, rt, "doc-h", castID)
		rt.recordResearchOutcome(context.Background(), gapOwner, rt.cfg.ComputerID, "doc-h", "run-res", castID, packet, true, fmt.Sprintf("report-h%d", i))
		// Texture used the supported ones and left the empty ones.
		gapUse(rt, "doc-h", fmt.Sprintf("report-h%d", i), packet == gapSupportedPacket)
	}
}

// gapUse records what Texture did with a final Report.
func gapUse(rt *Runtime, doc, recordID string, used bool) {
	rt.RecordResearchUse(context.Background(), gapOwner, rt.cfg.ComputerID, doc, []types.ConsumedReport{{RecordID: recordID, Final: true, Used: used}})
}

type gapSummary struct {
	Total               int     `json:"total"`
	Supported           int     `json:"supported"`
	Wasted              int     `json:"wasted"`
	TotalNewClaims      int     `json:"total_new_claims"`
	TotalNewOrigins     int     `json:"total_new_origins"`
	Probability         float64 `json:"probability"`
	ExpectedQualityGain float64 `json:"expected_quality_gain"`
	BrierScore          float64 `json:"brier_score"`
}

func gapSummaryFromAPI(t *testing.T, rt *Runtime) gapSummary {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/calibration", nil)
	req.Header.Set("X-Authenticated-User", gapOwner)
	rec := httptest.NewRecorder()
	(&APIHandler{rt: rt}).HandleCalibration(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	var view struct {
		Digests     map[string]any `json:"digests"`
		ResearchGap *gapSummary    `json:"research_gap"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.ResearchGap == nil || len(view.Digests) == 0 {
		t.Fatalf("GET /api/calibration lacks research_gap or digests: %s", rec.Body)
	}
	if strings.Contains(rec.Body.String(), gapSecret) {
		t.Fatalf("GET /api/calibration carries private text: %s", rec.Body)
	}
	return *view.ResearchGap
}

func TestResearchGapForecastStartsAtThePriorWithNoHistory(t *testing.T) {
	rt, _ := testRuntime(t)
	gapCast(t, rt, "doc-1", "cast-1")
	f := gapForecastOf(t, rt, "doc-1", "cast-1")
	if f.Probability != 0.5 || f.ExpectedQualityGain != 0.5 {
		t.Fatalf("prior = %v %v, want 0.5 0.5", f.Probability, f.ExpectedQualityGain)
	}
	got := gapSummaryFromAPI(t, rt)
	if got.Total != 0 || got.Probability != 0.5 || got.ExpectedQualityGain != 0.5 || got.BrierScore != -1 {
		t.Fatalf("empty summary = %+v", got)
	}
}

func TestResearchGapForecastFallsAfterWastedOutcomes(t *testing.T) {
	rt, _ := testRuntime(t)
	gapHistory(t, rt, 6, gapWastedPacket)
	gapCast(t, rt, "doc-next", "cast-next")
	f := gapForecastOf(t, rt, "doc-next", "cast-next")
	if f.Probability >= 0.30 || f.ExpectedQualityGain >= 0.30 || f.Probability < 0 || f.ExpectedQualityGain < 0 {
		t.Fatalf("after 6 wasted: p=%v gain=%v, want both under 0.30", f.Probability, f.ExpectedQualityGain)
	}
	if !strings.Contains(f.Summary, "unresolved gap before research (prior hit=0.20, n=6): ") {
		t.Fatalf("summary = %q", f.Summary)
	}
	got := gapSummaryFromAPI(t, rt)
	if got.Total != 6 || got.Supported != 0 || got.Wasted != 6 || got.TotalNewClaims != 0 {
		t.Fatalf("summary = %+v", got)
	}
}

func TestResearchGapForecastRisesAfterSupportedOutcomes(t *testing.T) {
	rt, _ := testRuntime(t)
	gapHistory(t, rt, 6, gapSupportedPacket)
	gapCast(t, rt, "doc-next", "cast-next")
	f := gapForecastOf(t, rt, "doc-next", "cast-next")
	if f.Probability <= 0.70 || f.ExpectedQualityGain <= 0.65 || f.Probability > 1 || f.ExpectedQualityGain > 1 {
		t.Fatalf("after 6 supported: p=%v gain=%v, want over 0.70 and 0.65", f.Probability, f.ExpectedQualityGain)
	}
	got := gapSummaryFromAPI(t, rt)
	if got.Total != 6 || got.Supported != 6 || got.Wasted != 0 || got.TotalNewClaims != 6 || got.TotalNewOrigins != 6 {
		t.Fatalf("summary = %+v", got)
	}
	// F8: a fresh cache folds the same figures from the ledger.
	rt.resetRouterLearningCacheForTest()
	if cold := gapSummaryFromAPI(t, rt); cold != got {
		t.Fatalf("cold fold = %+v, warm %+v", cold, got)
	}
}

// F2: Research sends interim packets before its final Report; the Cast is one.
func TestResearchGapCountsOneCastAcrossItsReports(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	gapCast(t, rt, "doc-1", "cast-1")
	// Its own forecast was 0.5 and it is supported in the end: Brier 0.25.
	rt.recordResearchOutcome(ctx, gapOwner, rt.cfg.ComputerID, "doc-1", "run-res", "cast-1", gapWastedPacket, false, "report-a")
	got := gapSummaryFromAPI(t, rt)
	if got.Total != 1 || got.Wasted != 1 || got.Supported != 0 {
		t.Fatalf("after an empty interim: %+v", got)
	}
	rt.recordResearchOutcome(ctx, gapOwner, rt.cfg.ComputerID, "doc-1", "run-res", "cast-1", gapSupportedPacket, false, "report-b")
	rt.recordResearchOutcome(ctx, gapOwner, rt.cfg.ComputerID, "doc-1", "run-res", "cast-1", gapSupportedPacket, true, "report-c")
	gapUse(rt, "doc-1", "report-c", true)
	got = gapSummaryFromAPI(t, rt)
	if got.Total != 1 || got.Supported != 1 || got.Wasted != 0 || got.TotalNewClaims != 1 || got.TotalNewOrigins != 1 || got.BrierScore != 0.25 {
		t.Fatalf("one cast, three reports: %+v", got)
	}
}

// F3: a learning read that fails leaves the forecast at the prior.
func TestResearchGapForecastKeepsThePriorWhenTheLedgerCannotBeRead(t *testing.T) {
	rt, _ := testRuntime(t)
	gapHistory(t, rt, 6, gapWastedPacket)
	rt.resetRouterLearningCacheForTest()
	rt.routerLearningListFail = func(string) error { return errors.New("no read") }
	gapCast(t, rt, "doc-next", "cast-next")
	rt.routerLearningListFail = nil
	f := gapForecastOf(t, rt, "doc-next", "cast-next")
	if f.Probability != 0.5 || f.ExpectedQualityGain != 0.5 {
		t.Fatalf("on a read error = %v %v, want the prior", f.Probability, f.ExpectedQualityGain)
	}
}

// gapRunNotes runs one activation of a desk through the tool loop and
// returns the track-record turns its first model request carries.
func gapRunNotes(t *testing.T, rt *Runtime, model *endTurnProvider, profile, agentID string) []string {
	t.Helper()
	ctx := context.Background()
	doc := strings.TrimPrefix(agentID, profile+":")
	now := time.Now().UTC()
	run := types.RunRecord{RunID: "run-" + profile + "-" + doc, AgentID: agentID, ChannelID: doc, OwnerID: gapOwner, ComputerID: rt.cfg.ComputerID,
		AgentProfile: profile, AgentRole: profile, State: types.RunRunning, Prompt: "work", CreatedAt: now, UpdatedAt: now,
		Metadata: map[string]any{runMetadataAgentProfile: profile, runMetadataAgentRole: profile, runMetadataAgentID: agentID, runMetadataChannelID: doc}}
	if err := rt.store.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	model.mu.Lock()
	before := len(model.requests)
	model.mu.Unlock()
	rt.executeWithToolLoop(ctx, &run, nil, func(types.EventKind, string, json.RawMessage) {})
	model.mu.Lock()
	defer model.mu.Unlock()
	if len(model.requests) == before {
		t.Fatalf("%s run made no model call: %s %s", profile, run.State, run.Error)
	}
	req := model.requests[before]
	if strings.Contains(req.System, gapTrackHeader) {
		t.Fatalf("%s system prompt carries the note", profile)
	}
	var notes []string
	for _, raw := range req.Messages {
		var msg struct {
			Role    string `json:"role"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(raw, &msg) == nil && len(msg.Content) == 1 && strings.HasPrefix(msg.Content[0].Text, gapTrackHeader) {
			if msg.Role != "user" {
				t.Fatalf("note role = %q", msg.Role)
			}
			notes = append(notes, msg.Content[0].Text)
		}
	}
	return notes
}

func TestResearchGapTrackRecordReachesTextureAndResearchRunsOnly(t *testing.T) {
	model := &endTurnProvider{Provider: provider.NewStubProvider(0)}
	rt, _ := testRuntimeWithProviderAndRegistry(t, model, nil)
	// F4: nothing settled, nothing said.
	for _, d := range []struct{ profile, agent string }{{agentprofile.Research, "research:doc-empty"}, {agentprofile.Texture, "texture:doc-empty"}} {
		if notes := gapRunNotes(t, rt, model, d.profile, d.agent); len(notes) != 0 {
			t.Fatalf("%s with no outcomes got %q", d.profile, notes)
		}
	}
	gapHistory(t, rt, 4, gapSupportedPacket)
	for i := 0; i < 2; i++ {
		castID := fmt.Sprintf("cast-w%d", i)
		gapCast(t, rt, "doc-w", castID)
		rt.recordResearchOutcome(context.Background(), gapOwner, rt.cfg.ComputerID, "doc-w", "run-res", castID, gapWastedPacket, true, "report-"+castID)
		gapUse(rt, "doc-w", "report-"+castID, false)
	}
	texture := gapRunNotes(t, rt, model, agentprofile.Texture, "texture:doc-2")
	research := gapRunNotes(t, rt, model, agentprofile.Research, "research:doc-2")
	if len(texture) != 1 || len(research) != 1 {
		t.Fatalf("notes: texture %q research %q, want one each", texture, research)
	}
	for desk, note := range map[string]string{"texture": texture[0], "research": research[0]} {
		for _, want := range []string{"4/6", "0 it called supported went unused", "0.67 new claims", "0.67 new independent origins"} {
			if !strings.Contains(note, want) {
				t.Fatalf("%s note lacks %q: %q", desk, want, note)
			}
		}
		for _, private := range []string{gapSecret, "reuters", "doc-h", "doc-w", "cast-h", "cap-zq"} {
			if strings.Contains(note, private) {
				t.Fatalf("%s note carries %q: %q", desk, private, note)
			}
		}
	}
	if !strings.Contains(texture[0], "Cast Research only for a concrete unresolved gap") || !strings.Contains(research[0], "verify claims against independent sources") {
		t.Fatalf("guidance: texture %q research %q", texture[0], research[0])
	}
	// F5: Engineering, in either arm, reads none.
	digestRun, controlRun := calibrationRuns(rt)
	for _, run := range []*types.RunRecord{digestRun, controlRun} {
		if rt.researchTrackRecordInjector(run, nil) != nil {
			t.Fatal("engineering has a research track-record injector")
		}
	}
}

// F7: a resumed activation does not repeat an unchanged note, and appends a
// changed one. The system prompt never carries it.
func TestResearchGapTrackRecordIsALateTurnAppendedOncePerChange(t *testing.T) {
	rt, _ := testRuntime(t)
	run := &types.RunRecord{RunID: "run-r", OwnerID: gapOwner, ComputerID: rt.cfg.ComputerID, AgentProfile: agentprofile.Research, AgentID: "research:doc-1"}
	gapHistory(t, rt, 2, gapSupportedPacket)
	system, err := rt.systemPromptForRun(run)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(system, gapTrackHeader) {
		t.Fatal("system prompt carries the note")
	}
	first := rt.researchTrackRecordInjector(run, nil)
	if first == nil {
		t.Fatal("no injector")
	}
	turns, err := first(false)
	if err != nil || len(turns) != 1 {
		t.Fatalf("first = %d turns, %v", len(turns), err)
	}
	if again, _ := first(false); len(again) != 0 {
		t.Fatal("repeated within an activation")
	}
	history := []json.RawMessage{json.RawMessage(`{"role":"user","content":"hi"}`), turns[0]}
	if again, _ := rt.researchTrackRecordInjector(run, history)(false); len(again) != 0 {
		t.Fatal("repeated on resume")
	}
	gapCast(t, rt, "doc-n", "cast-n")
	rt.recordResearchOutcome(context.Background(), gapOwner, rt.cfg.ComputerID, "doc-n", "run-res", "cast-n", gapWastedPacket, true, "report-n")
	gapUse(rt, "doc-n", "report-n", false)
	if changed, _ := rt.researchTrackRecordInjector(run, history)(false); len(changed) != 1 {
		t.Fatal("a changed record was not appended on resume")
	}
}
