package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/worldmachine/laneci"
)

type mockGitHubSourceAPI struct {
	mu   sync.Mutex
	runs []laneci.WorkflowRun
	jobs map[int64][]laneci.Job
	logs map[int64]string
	calls int
}

func (m *mockGitHubSourceAPI) SourceAPI(_ context.Context, provider, endpoint string, params map[string]any) (json.RawMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	if provider != "github_actions" {
		return nil, fmt.Errorf("unexpected provider %q", provider)
	}
	switch endpoint {
	case "lane_runs":
		body, _ := json.Marshal(map[string]any{
			"total_count":   len(m.runs),
			"workflow_runs": m.runs,
		})
		return json.Marshal(gatewaySourceAPIEnvelope{
			Provider:       provider,
			Endpoint:       endpoint,
			UpstreamStatus: http.StatusOK,
			Body:           body,
		})
	case "run_jobs":
		runID := asInt64(params["run_id"])
		jobs := m.jobs[runID]
		body, _ := json.Marshal(map[string]any{
			"total_count": len(jobs),
			"jobs":        jobs,
		})
		return json.Marshal(gatewaySourceAPIEnvelope{
			Provider:       provider,
			Endpoint:       endpoint,
			UpstreamStatus: http.StatusOK,
			Body:           body,
		})
	case "job_log_tail":
		jobID := asInt64(params["job_id"])
		tail := m.logs[jobID]
		body, _ := json.Marshal(map[string]any{
			"tail":       tail,
			"truncated":  false,
			"bytes_read": len(tail),
		})
		return json.Marshal(gatewaySourceAPIEnvelope{
			Provider:       provider,
			Endpoint:       endpoint,
			UpstreamStatus: http.StatusOK,
			Body:           body,
		})
	default:
		return nil, fmt.Errorf("unknown endpoint %q", endpoint)
	}
}

func asInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n
	default:
		return 0
	}
}

type capturedWake struct {
	owner, computer, mailbox, kind, content string
	notBefore                               time.Time
}

func TestWMCIDueEndToEndReplayAndProveScriptCompatibility(t *testing.T) {
	registerFirstPartyWMDesks(t)
	f := newSubCallFixture(t, nil)
	rt := f.rt
	ctx := context.Background()
	owner := "owner-ci-e2e"
	comp := rt.TextureComputerID()

	var mu sync.Mutex
	var wakes []capturedWake
	rt.scheduleActor = func(_ context.Context, ownerID, computerID, mailbox, kind, content, _, _ string, notBefore time.Time) error {
		mu.Lock()
		defer mu.Unlock()
		wakes = append(wakes, capturedWake{owner: ownerID, computer: computerID, mailbox: mailbox, kind: kind, content: content, notBefore: notBefore})
		return nil
	}

	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	mockGH := &mockGitHubSourceAPI{
		jobs: map[int64][]laneci.Job{},
		logs: map[int64]string{},
	}
	rt.SetWMCITestHooks(clock, mockGH, 30*time.Minute, 2*time.Minute)

	// Start durable schedule -> arms first wm_ci_due wake.
	sched, err := rt.StartWMCISchedule(ctx, owner, comp, 5*time.Minute)
	if err != nil {
		t.Fatalf("StartWMCISchedule: %v", err)
	}
	if sched.State != store.WMCIScheduleActive || len(wakes) != 1 || wakes[0].kind != WMCIDueKind {
		t.Fatalf("unexpected initial schedule/wake: sched=%+v wakes=%+v", sched, wakes)
	}

	// Tick 1 (T+0m): observe 4 queued lane/* runs (2 will fail substantively on same gate, 1 will pass, 1 will cancel/void, plus 1 mechanical missing-trailer fail).
	mockGH.runs = []laneci.WorkflowRun{
		{ID: 1001, HeadBranch: "lane/feat-a", HeadSHA: "aaa111", Status: "queued", CreatedAt: now.Format(time.RFC3339)},
		{ID: 1002, HeadBranch: "lane/feat-b", HeadSHA: "bbb222", Status: "in_progress", CreatedAt: now.Format(time.RFC3339)},
		{ID: 1003, HeadBranch: "lane/feat-c", HeadSHA: "ccc333", Status: "queued", CreatedAt: now.Format(time.RFC3339)},
		{ID: 1004, HeadBranch: "lane/feat-void", HeadSHA: "ddd444", Status: "queued", CreatedAt: now.Format(time.RFC3339)},
		{ID: 1005, HeadBranch: "lane/feat-mech", HeadSHA: "eee555", Status: "queued", CreatedAt: now.Format(time.RFC3339)},
	}
	if err := rt.HandleWMCIDue(ctx, owner, comp, wakes[len(wakes)-1].content); err != nil {
		t.Fatalf("Tick 1 HandleWMCIDue: %v", err)
	}

	// Exercise R92 supersession before completion on run 1001.
	now = now.Add(2 * time.Minute)
	supEv, err := rt.SupersedeLaneCIForecast(ctx, owner, comp, 1001, 0.85, "lane-ci desk raised failure probability before completion")
	if err != nil {
		t.Fatalf("SupersedeLaneCIForecast: %v", err)
	}
	if supEv.Envelope.SupersedesEventID != laneci.ForecastEventID(1001) {
		t.Fatalf("unexpected supersedes_event_id: %q", supEv.Envelope.SupersedesEventID)
	}

	// Tick 2 (T+10m): all 5 runs complete with distinct outcomes.
	now = time.Date(2026, 12, 16, 10, 10, 0, 0, time.UTC)
	completedAt := now.Format(time.RFC3339)
	mockGH.runs = []laneci.WorkflowRun{
		{ID: 1001, HeadBranch: "lane/feat-a", HeadSHA: "aaa111", Status: "completed", Conclusion: "failure", CreatedAt: "2026-12-16T10:00:00Z", UpdatedAt: completedAt},
		{ID: 1002, HeadBranch: "lane/feat-b", HeadSHA: "bbb222", Status: "completed", Conclusion: "success", CreatedAt: "2026-12-16T10:00:00Z", UpdatedAt: completedAt},
		{ID: 1003, HeadBranch: "lane/feat-c", HeadSHA: "ccc333", Status: "completed", Conclusion: "failure", CreatedAt: "2026-12-16T10:00:00Z", UpdatedAt: completedAt},
		{ID: 1004, HeadBranch: "lane/feat-void", HeadSHA: "ddd444", Status: "completed", Conclusion: "cancelled", CreatedAt: "2026-12-16T10:00:00Z", UpdatedAt: completedAt},
		{ID: 1005, HeadBranch: "lane/feat-mech", HeadSHA: "eee555", Status: "completed", Conclusion: "failure", CreatedAt: "2026-12-16T10:00:00Z", UpdatedAt: completedAt},
	}
	mockGH.jobs[1001] = []laneci.Job{{ID: 2001, RunID: 1001, Name: "Landing Gates", Conclusion: "failure", Steps: []laneci.Step{{Name: "Run gates", Conclusion: "failure"}}}}
	mockGH.logs[2001] = "FAIL: check-store-handles\n"
	mockGH.jobs[1002] = []laneci.Job{{ID: 2002, RunID: 1002, Name: "Landing Gates", Conclusion: "success"}}
	mockGH.jobs[1003] = []laneci.Job{{ID: 2003, RunID: 1003, Name: "Landing Gates", Conclusion: "failure", Steps: []laneci.Step{{Name: "Run gates", Conclusion: "failure"}}}}
	mockGH.logs[2003] = "FAIL: check-store-handles\n"
	mockGH.jobs[1004] = []laneci.Job{{ID: 2004, RunID: 1004, Name: "Landing Gates", Conclusion: "cancelled"}}
	mockGH.jobs[1005] = []laneci.Job{{ID: 2005, RunID: 1005, Name: "Landing Gates", Conclusion: "failure", Steps: []laneci.Step{{Name: "Guest security epoch", Conclusion: "failure"}}}}
	mockGH.logs[2005] = "guest-security-epoch: FAIL abcdef123456 \"wip\" touches internal/agentcore/x.go\nmissing trailer: Security-Effect-Reviewed-By:\n"

	if err := rt.HandleWMCIDue(ctx, owner, comp, wakes[len(wakes)-1].content); err != nil {
		t.Fatalf("Tick 2 HandleWMCIDue: %v", err)
	}

	// Verify Law L3: before horizon + grace (10:32), nothing is settled yet!
	snapBefore, err := rt.store.WorldMachine(owner, comp).Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapBefore.Settlements) != 0 {
		t.Fatalf("Law L3 violated: %d settlements stamped before horizon+grace", len(snapBefore.Settlements))
	}

	// Tick 3 (T+40m, strictly after 10:32 horizon+grace): settles all 6 forecasts (including superseded), records host scores, and emits recurring lesson!
	now = time.Date(2026, 12, 16, 10, 40, 0, 0, time.UTC)
	if err := rt.HandleWMCIDue(ctx, owner, comp, wakes[len(wakes)-1].content); err != nil {
		t.Fatalf("Tick 3 HandleWMCIDue: %v", err)
	}

	// Tick 4 (T+45m): idempotency check — re-polling same completed runs creates zero duplicates!
	now = time.Date(2026, 12, 16, 10, 45, 0, 0, time.UTC)
	if err := rt.HandleWMCIDue(ctx, owner, comp, wakes[len(wakes)-1].content); err != nil {
		t.Fatalf("Tick 4 HandleWMCIDue: %v", err)
	}

	// Serve GET /api/worldmachine/replay through APIHandler and verify auth + isolation + exact prove script compatibility!
	api := &APIHandler{rt: rt}

	// Unauthenticated -> 401.
	unauthRec := httptest.NewRecorder()
	api.HandleWorldMachineReplay(unauthRec, httptest.NewRequest(http.MethodGet, "/api/worldmachine/replay", nil))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /api/worldmachine/replay = %d, want 401", unauthRec.Code)
	}

	// Non-GET -> 405.
	postReq := httptest.NewRequest(http.MethodPost, "/api/worldmachine/replay", nil)
	postReq.Header.Set("X-Authenticated-User", owner)
	postRec := httptest.NewRecorder()
	api.HandleWorldMachineReplay(postRec, postReq)
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/worldmachine/replay = %d, want 405", postRec.Code)
	}

	// Another owner gets an empty snapshot (zero cross-owner leakage).
	otherReq := httptest.NewRequest(http.MethodGet, "/api/worldmachine/replay", nil)
	otherReq.Header.Set("X-Authenticated-User", "owner-other")
	otherRec := httptest.NewRecorder()
	api.HandleWorldMachineReplay(otherRec, otherReq)
	if otherRec.Code != http.StatusOK {
		t.Fatalf("other owner GET = %d body=%s", otherRec.Code, otherRec.Body.String())
	}
	var otherSnap worldmachine.Snapshot
	if err := json.Unmarshal(otherRec.Body.Bytes(), &otherSnap); err != nil {
		t.Fatalf("decode other owner snapshot: %v", err)
	}
	if len(otherSnap.Events) != 0 || len(otherSnap.Sources) != 0 {
		t.Fatalf("cross-owner leakage in /api/worldmachine/replay: events=%d sources=%d", len(otherSnap.Events), len(otherSnap.Sources))
	}

	// Authenticated owner gets full snapshot matching prove-wm3-lane-ci!
	okReq := httptest.NewRequest(http.MethodGet, "/api/worldmachine/replay", nil)
	okReq.Header.Set("X-Authenticated-User", owner)
	okRec := httptest.NewRecorder()
	api.HandleWorldMachineReplay(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("authenticated GET /api/worldmachine/replay = %d body=%s", okRec.Code, okRec.Body.String())
	}

	var gotSnap worldmachine.Snapshot
	if err := json.Unmarshal(okRec.Body.Bytes(), &gotSnap); err != nil {
		t.Fatalf("decode replay snapshot: %v", err)
	}
	if len(gotSnap.Settlements) != 6 {
		t.Fatalf("settlements = %d, want 6 (5 initial + 1 superseding)", len(gotSnap.Settlements))
	}
	lessons := worldmachine.WorldModelLessons(&gotSnap, laneci.DeskChoirSoftwareID)
	if len(lessons) < 2 {
		t.Fatalf("expected >= 2 recurring-handle world-model lessons, got %d", len(lessons))
	}

	// Feed GET /api/worldmachine/replay JSON directly into the Python replay scorer!
	dumpPath := filepath.Join(t.TempDir(), "replay-snapshot.json")
	if err := os.WriteFile(dumpPath, okRec.Body.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	scorerPath := filepath.Join("..", "..", "scripts", "prove-wm3-lane-ci")
	cmd := exec.Command("python3", "-I", scorerPath, "--dump", dumpPath, "--min-n", "3", "--json")
	out, _ := cmd.CombinedOutput()
	var rep struct {
		Status string         `json:"status"`
		N      int            `json:"n"`
		Counts map[string]int `json:"counts"`
	}
	if err := json.Unmarshal(out, &rep); err != nil {
		t.Fatalf("prove-wm3-lane-ci --dump output was not valid JSON (%v): %s", err, string(out))
	}
	if rep.N != 3 {
		t.Fatalf("prove-wm3-lane-ci scored n=%d, want 3 (counts=%+v, raw=%s)", rep.N, rep.Counts, string(out))
	}
	if rep.Counts["excluded_void"] != 1 || rep.Counts["excluded_mechanical_missing_trailer"] != 1 || rep.Counts["excluded_superseded"] != 1 {
		t.Fatalf("prove-wm3-lane-ci unexpected exclusion counts: %+v", rep.Counts)
	}
}

func TestWMCIScheduleCrashAndPlannedRestartLawL6(t *testing.T) {
	f := newSubCallFixture(t, nil)
	rt := f.rt
	ctx := context.Background()
	owner := "owner-ci-l6"
	comp := rt.TextureComputerID()

	var wakes []capturedWake
	rt.scheduleActor = func(_ context.Context, ownerID, computerID, mailbox, kind, content, _, _ string, notBefore time.Time) error {
		wakes = append(wakes, capturedWake{owner: ownerID, computer: computerID, mailbox: mailbox, kind: kind, content: content, notBefore: notBefore})
		return nil
	}
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	rt.SetWMCITestHooks(func() time.Time { return now }, nil, 30*time.Minute, 2*time.Minute)

	// Verify WMCIDueKind is in RestartWorkKinds so crash boots never deliver pre-boot wakes.
	if !RestartWorkKind(WMCIDueKind) {
		t.Fatalf("WMCIDueKind (%q) must be registered in RestartWorkKinds", WMCIDueKind)
	}

	sched, err := rt.StartWMCISchedule(ctx, owner, comp, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	preBootWake := wakes[len(wakes)-1]

	// Simulate an in-flight tick interrupted by Crash #1.
	sched.PollInFlightSince = now
	if err := rt.putWMCIScheduleAsCustodian(ctx, sched); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	rt.recoverWMCISchedulesAtBoot(ctx) // markerless => crash boot

	afterCrash1, err := rt.store.GetWMCISchedule(wmCIScheduleCustodianRead(ctx), owner, store.DefaultWMCIScheduleID)
	if err != nil {
		t.Fatal(err)
	}
	if afterCrash1.State != store.WMCIScheduleActive || afterCrash1.CrashesWithPollInFlight != 1 || !afterCrash1.PollInFlightSince.IsZero() {
		t.Fatalf("after crash 1: unexpected state %+v", afterCrash1)
	}
	if afterCrash1.Generation <= sched.Generation {
		t.Fatalf("crash 1 must bump generation: %d <= %d", afterCrash1.Generation, sched.Generation)
	}
	if !afterCrash1.NextDue.Equal(now.Add(5 * time.Minute)) {
		t.Fatalf("crash 1 must arm next tick one interval after boot (%s), got %s", now.Add(5*time.Minute), afterCrash1.NextDue)
	}
	if len(afterCrash1.Recent) == 0 || afterCrash1.Recent[len(afterCrash1.Recent)-1].Status != store.WMCIPollInterruptedByRestart {
		t.Fatalf("crash 1 did not record interrupted_by_restart usage: %+v", afterCrash1.Recent)
	}
	// Pre-boot wake is now stale and rejected idempotently.
	wakesBeforeStale := len(wakes)
	if err := rt.HandleWMCIDue(ctx, owner, comp, preBootWake.content); err != nil {
		t.Fatalf("stale pre-boot wake returned error: %v", err)
	}
	if len(wakes) != wakesBeforeStale {
		t.Fatalf("stale pre-boot wake re-armed unexpectedly")
	}

	// Simulate Crash #2 with another tick in flight -> 2-crash circuit breaker closes schedule!
	afterCrash1.PollInFlightSince = now
	if err := rt.putWMCIScheduleAsCustodian(ctx, afterCrash1); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	rt.recoverWMCISchedulesAtBoot(ctx)

	afterCrash2, err := rt.store.GetWMCISchedule(wmCIScheduleCustodianRead(ctx), owner, store.DefaultWMCIScheduleID)
	if err != nil {
		t.Fatal(err)
	}
	if afterCrash2.State != store.WMCIScheduleInterruptedByRestart || afterCrash2.CrashesWithPollInFlight != 2 {
		t.Fatalf("after 2 consecutive crash boots with poll in flight: want closed schedule, got %+v", afterCrash2)
	}

	// Planned restart: start fresh schedule, simulate in-flight tick, set planned marker -> resumes once without crash count!
	fresh, err := rt.StartWMCISchedule(ctx, owner, comp, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	fresh.PollInFlightSince = now
	if err := rt.putWMCIScheduleAsCustodian(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	rt.bootRestart = PlannedRestart{Reason: "test planned restart", RequestedAt: now}
	rt.bootRestartPlanned = true
	t.Cleanup(func() {
		rt.bootRestart = PlannedRestart{}
		rt.bootRestartPlanned = false
	})
	wakesBeforePlanned := len(wakes)
	rt.recoverWMCISchedulesAtBoot(ctx)

	afterPlanned, err := rt.store.GetWMCISchedule(wmCIScheduleCustodianRead(ctx), owner, store.DefaultWMCIScheduleID)
	if err != nil {
		t.Fatal(err)
	}
	if afterPlanned.State != store.WMCIScheduleActive || afterPlanned.CrashesWithPollInFlight != 0 || !afterPlanned.PollInFlightSince.IsZero() {
		t.Fatalf("planned restart unexpected schedule state: %+v", afterPlanned)
	}
	if afterPlanned.Generation != fresh.Generation || len(wakes) != wakesBeforePlanned+1 {
		t.Fatalf("planned restart should re-arm saved generation once: gen %d vs %d, wakes %d -> %d", afterPlanned.Generation, fresh.Generation, wakesBeforePlanned, len(wakes))
	}
}

// B1 regression: real gateway github_actions.job_log_tail returns Body:
// {"tail": "...", "truncated": false, "bytes_read": N} with empty Text.
// Verify fetchCompletedRunJobs -> RecordCompletedRun -> SettleCompletedRuns /
// ScoreBaseline both excludes mechanical missing-trailer failures AND extracts
// real gate:/test: handles from the unwrapped JSON tail.
func TestWMCIJobLogTailJSONObjectUnwrap(t *testing.T) {
	f := newSubCallFixture(t, nil)
	rt := f.rt
	ctx := context.Background()
	owner := "owner-ci-b1"
	comp := rt.TextureComputerID()
	wm := rt.store.WorldMachine(owner, comp)
	t0 := time.Date(2026, 12, 16, 14, 0, 0, 0, time.UTC)

	mockGH := &mockGitHubSourceAPI{
		jobs: map[int64][]laneci.Job{
			3001: {{
				ID: 4001, RunID: 3001, Name: "Landing Gates", Conclusion: "failure",
				Steps: []laneci.Step{{Name: "Guest security epoch", Conclusion: "failure"}},
			}},
			3002: {{
				ID: 4002, RunID: 3002, Name: "Go Test", Conclusion: "failure",
				Steps: []laneci.Step{{Name: "Run tests", Conclusion: "failure"}},
			}},
			3003: {{
				ID: 4003, RunID: 3003, Name: "Empty Log Job", Conclusion: "failure",
			}},
		},
		logs: map[int64]string{
			4001: "2026-12-16T14:05:00Z guest-security-epoch: FAIL abcdef123456 \"wip\" touches internal/agentcore/x.go\n2026-12-16T14:05:00Z missing trailer: Security-Effect-Reviewed-By:\n",
			4002: "2026-12-16T14:05:00Z FAIL: check-store-handles\n{\"Action\":\"fail\",\"Package\":\"github.com/yusefmosiah/go-choir/internal/agentcore\",\"Test\":\"TestExampleFailure\"}\n",
			4003: "",
		},
	}

	// Ensure empty tail unwraps to "" rather than raw JSON.
	emptyJobs, _, err := rt.fetchCompletedRunJobs(ctx, mockGH, laneci.WorkflowRun{ID: 3003, HeadBranch: "lane/empty", HeadSHA: "ccc"})
	if err != nil {
		t.Fatalf("fetchCompletedRunJobs(3003): %v", err)
	}
	if len(emptyJobs) != 1 || emptyJobs[0].LogTail != "" {
		t.Fatalf("expected empty unwrapped LogTail, got %q", emptyJobs[0].LogTail)
	}

	// Seed pre-completion forecasts for 3001 (mechanical) and 3002 (substantive).
	if err := laneci.EnsureEntities(ctx, wm, []string{laneci.DeskChoirSoftwareID, laneci.HostRuleScorerID, laneci.CIFailID(3001), laneci.CIFailID(3002)}, t0); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id     int64
		branch string
		sha    string
	}{
		{3001, "lane/mech-json-tail", "aaa111"},
		{3002, "lane/real-json-tail", "bbb222"},
	} {
		fc := laneci.NewRunFailureForecast(laneci.ForecastEventID(tc.id), laneci.DeskChoirSoftwareID, tc.id, tc.branch, 0.7, t0, t0.Add(30*time.Minute), time.Minute, "pre-completion")
		if err := wm.Call(ctx, fc); err != nil {
			t.Fatal(err)
		}
		completedAt := t0.Add(10 * time.Minute)
		run := laneci.WorkflowRun{
			ID: tc.id, HeadBranch: tc.branch, HeadSHA: tc.sha,
			Status: "completed", Conclusion: "failure",
			CreatedAt: t0.Format(time.RFC3339), UpdatedAt: completedAt.Format(time.RFC3339),
		}
		jobs, _, err := rt.fetchCompletedRunJobs(ctx, mockGH, run)
		if err != nil {
			t.Fatalf("fetchCompletedRunJobs(%d): %v", tc.id, err)
		}
		rec, err := laneci.RecordCompletedRun(ctx, wm, run, jobs, laneci.DeskChoirSoftwareID, completedAt)
		if err != nil {
			t.Fatalf("RecordCompletedRun(%d): %v", tc.id, err)
		}
		if tc.id == 3001 && !rec.MechanicalMissingTrailerOnly {
			t.Fatalf("run 3001 mechanical missing-trailer failure inside Body.tail was not detected (LogTail=%q)", jobs[0].LogTail)
		}
		if tc.id == 3002 {
			if rec.MechanicalMissingTrailerOnly {
				t.Fatalf("run 3002 falsely flagged as mechanical")
			}
			haveGate, haveTest := false, false
			for _, h := range rec.Handles {
				if h == "gate:check-store-handles" {
					haveGate = true
				}
				if h == "test:internal/agentcore/TestExampleFailure" {
					haveTest = true
				}
			}
			if !haveGate || !haveTest {
				t.Fatalf("run 3002 missing expected gate:/test: handles from Body.tail: got %v (LogTail=%q)", rec.Handles, jobs[0].LogTail)
			}
		}
	}

	if _, err := laneci.SettleCompletedRuns(ctx, wm, laneci.DeskChoirSoftwareID, t0.Add(40*time.Minute)); err != nil {
		t.Fatalf("SettleCompletedRuns: %v", err)
	}
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stats := laneci.ScoreBaseline(snap, laneci.DeskChoirSoftwareID, true)
	if stats.N != 1 || stats.Counts.ExcludedMechanicalMissingTrailer != 1 {
		t.Fatalf("ScoreBaseline got N=%d excluded_mech=%d, want N=1 excluded_mech=1 (counts=%+v)", stats.N, stats.Counts.ExcludedMechanicalMissingTrailer, stats.Counts)
	}
}

// B2 regression: owner-authenticated GET/POST/DELETE /api/worldmachine/ci-schedule,
// polling without app:lane-ci separately installed, and overdue lost-wake sweep.
func TestWMCIScheduleHTTPAPIAndOverdueSweep(t *testing.T) {
	f := newSubCallFixture(t, nil)
	rt := f.rt
	ctx := context.Background()
	owner := "owner-ci-api"
	comp := rt.TextureComputerID()

	var mu sync.Mutex
	var wakes []capturedWake
	rt.SetScheduleActor(func(_ context.Context, ownerID, computerID, mailbox, kind, content, _, _ string, notBefore time.Time) error {
		mu.Lock()
		defer mu.Unlock()
		wakes = append(wakes, capturedWake{owner: ownerID, computer: computerID, mailbox: mailbox, kind: kind, content: content, notBefore: notBefore})
		return nil
	})

	now := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	mockGH := &mockGitHubSourceAPI{
		runs: []laneci.WorkflowRun{
			{ID: 5001, HeadBranch: "lane/no-app-installed", HeadSHA: "123456", Status: "queued", CreatedAt: now.Format(time.RFC3339)},
		},
		jobs: map[int64][]laneci.Job{},
		logs: map[int64]string{},
	}
	rt.SetWMCITestHooks(func() time.Time { return now }, mockGH, 30*time.Minute, 2*time.Minute)
	api := &APIHandler{rt: rt}

	// Unauthenticated requests -> 401.
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		rec := httptest.NewRecorder()
		api.HandleWorldMachineCISchedule(rec, httptest.NewRequest(method, "/api/worldmachine/ci-schedule", nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s = %d, want 401", method, rec.Code)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("missing Cache-Control: no-store on %s", method)
		}
	}

	// PUT -> 405.
	putReq := httptest.NewRequest(http.MethodPut, "/api/worldmachine/ci-schedule", nil)
	putReq.Header.Set("X-Authenticated-User", owner)
	putRec := httptest.NewRecorder()
	api.HandleWorldMachineCISchedule(putRec, putReq)
	if putRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT = %d, want 405", putRec.Code)
	}

	// Initial GET -> active: false.
	getReq := httptest.NewRequest(http.MethodGet, "/api/worldmachine/ci-schedule", nil)
	getReq.Header.Set("X-Authenticated-User", owner)
	getRec := httptest.NewRecorder()
	api.HandleWorldMachineCISchedule(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("initial GET = %d body=%s", getRec.Code, getRec.Body.String())
	}
	var initialBody struct {
		Active     bool   `json:"active"`
		ComputerID string `json:"computer_id"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &initialBody); err != nil {
		t.Fatal(err)
	}
	if initialBody.Active || initialBody.ComputerID != comp {
		t.Fatalf("unexpected initial GET body: %+v", initialBody)
	}

	// Bad POST inputs -> 400.
	for _, badBody := range []string{`{"unknown":1}`, `{"interval_seconds":-5}`, `{bad`} {
		req := httptest.NewRequest(http.MethodPost, "/api/worldmachine/ci-schedule", strings.NewReader(badBody))
		req.Header.Set("X-Authenticated-User", owner)
		rec := httptest.NewRecorder()
		api.HandleWorldMachineCISchedule(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST %s = %d, want 400", badBody, rec.Code)
		}
	}

	// POST with empty body -> starts with default 300s interval and arms wake.
	postReq := httptest.NewRequest(http.MethodPost, "/api/worldmachine/ci-schedule", nil)
	postReq.Header.Set("X-Authenticated-User", owner)
	postRec := httptest.NewRecorder()
	api.HandleWorldMachineCISchedule(postRec, postReq)
	if postRec.Code != http.StatusOK {
		t.Fatalf("POST start = %d body=%s", postRec.Code, postRec.Body.String())
	}
	var startBody struct {
		Active     bool               `json:"active"`
		ComputerID string             `json:"computer_id"`
		Schedule   store.WMCISchedule `json:"schedule"`
	}
	if err := json.Unmarshal(postRec.Body.Bytes(), &startBody); err != nil {
		t.Fatal(err)
	}
	if !startBody.Active || startBody.ComputerID != comp || startBody.Schedule.IntervalSeconds != 300 || startBody.Schedule.ComputerID != comp {
		t.Fatalf("unexpected start response: %+v", startBody)
	}

	// Another owner still sees active: false (owner isolation).
	otherReq := httptest.NewRequest(http.MethodGet, "/api/worldmachine/ci-schedule", nil)
	otherReq.Header.Set("X-Authenticated-User", "owner-other")
	otherRec := httptest.NewRecorder()
	api.HandleWorldMachineCISchedule(otherRec, otherReq)
	var otherBody struct {
		Active bool `json:"active"`
	}
	_ = json.Unmarshal(otherRec.Body.Bytes(), &otherBody)
	if otherBody.Active {
		t.Fatalf("cross-owner schedule visibility leak")
	}

	// Verify interval clamping on POST (min 60s, max 86400s).
	clampLow := httptest.NewRequest(http.MethodPost, "/api/worldmachine/ci-schedule", strings.NewReader(`{"interval_seconds":10}`))
	clampLow.Header.Set("X-Authenticated-User", owner)
	clampLowRec := httptest.NewRecorder()
	api.HandleWorldMachineCISchedule(clampLowRec, clampLow)
	_ = json.Unmarshal(clampLowRec.Body.Bytes(), &startBody)
	if startBody.Schedule.IntervalSeconds != 60 {
		t.Fatalf("interval floor = %d, want 60", startBody.Schedule.IntervalSeconds)
	}
	clampHigh := httptest.NewRequest(http.MethodPost, "/api/worldmachine/ci-schedule", strings.NewReader(`{"interval_seconds":999999}`))
	clampHigh.Header.Set("X-Authenticated-User", owner)
	clampHighRec := httptest.NewRecorder()
	api.HandleWorldMachineCISchedule(clampHighRec, clampHigh)
	_ = json.Unmarshal(clampHighRec.Body.Bytes(), &startBody)
	if startBody.Schedule.IntervalSeconds != 86400 {
		t.Fatalf("interval cap = %d, want 86400", startBody.Schedule.IntervalSeconds)
	}

	// Reset to 5m interval and execute the tick WITHOUT app:lane-ci installed in deskmanifest!
	postReset := httptest.NewRequest(http.MethodPost, "/api/worldmachine/ci-schedule", strings.NewReader(`{"interval_seconds":300}`))
	postReset.Header.Set("X-Authenticated-User", owner)
	postResetRec := httptest.NewRecorder()
	api.HandleWorldMachineCISchedule(postResetRec, postReset)
	if postResetRec.Code != http.StatusOK {
		t.Fatalf("POST reset = %d", postResetRec.Code)
	}
	mu.Lock()
	latestWake := wakes[len(wakes)-1]
	mu.Unlock()
	if err := rt.HandleWMCIDue(ctx, owner, comp, latestWake.content); err != nil {
		t.Fatalf("HandleWMCIDue without app:lane-ci installed: %v", err)
	}
	snap, err := rt.store.WorldMachine(owner, comp).Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Events[laneci.ForecastEventID(5001)]; !ok {
		t.Fatalf("expected wm_ci_due poll to issue forecast for run 5001 without app:lane-ci installed; events=%v", len(snap.Events))
	}

	// Overdue lost-wake sweep tests:
	// 1. Not overdue yet (NextDue is now+5m) -> 0 repaired.
	repaired, err := rt.sweepOverdueWMCISchedules(ctx, now.Add(10*time.Minute))
	if err != nil || repaired != 0 {
		t.Fatalf("sweep before grace: repaired=%d err=%v, want 0, nil", repaired, err)
	}
	// 2. Past overdue grace (> NextDue + 15m) with no in-flight poll -> repaired!
	schedBeforeSweep, err := rt.store.GetWMCISchedule(wmCIScheduleCustodianRead(ctx), owner, store.DefaultWMCIScheduleID)
	if err != nil {
		t.Fatal(err)
	}
	sweepTime := schedBeforeSweep.NextDue.Add(wmCIScheduleOverdueGrace + time.Minute)
	repaired, err = rt.sweepOverdueWMCISchedules(ctx, sweepTime)
	if err != nil || repaired != 1 {
		t.Fatalf("sweep past grace: repaired=%d err=%v, want 1, nil", repaired, err)
	}
	schedAfterSweep, err := rt.store.GetWMCISchedule(wmCIScheduleCustodianRead(ctx), owner, store.DefaultWMCIScheduleID)
	if err != nil {
		t.Fatal(err)
	}
	if schedAfterSweep.Generation != schedBeforeSweep.Generation+1 || !schedAfterSweep.NextDue.Equal(sweepTime) {
		t.Fatalf("sweep did not bump generation/next_due: before=%+v after=%+v", schedBeforeSweep, schedAfterSweep)
	}
	// 3. Overdue WITH active recent in-flight poll -> skipped.
	schedAfterSweep.PollInFlightSince = sweepTime
	if err := rt.putWMCIScheduleAsCustodian(ctx, schedAfterSweep); err != nil {
		t.Fatal(err)
	}
	repaired, err = rt.sweepOverdueWMCISchedules(ctx, sweepTime.Add(20*time.Minute))
	if err != nil || repaired != 0 {
		t.Fatalf("sweep with live in-flight poll: repaired=%d err=%v, want 0, nil", repaired, err)
	}
	// 4. Overdue WITH abandoned in-flight poll (> 1h) -> repaired and in-flight mark cleared!
	repaired, err = rt.sweepOverdueWMCISchedules(ctx, sweepTime.Add(wmCIPollInFlightAbandoned+time.Minute))
	if err != nil || repaired != 1 {
		t.Fatalf("sweep with abandoned in-flight poll: repaired=%d err=%v, want 1, nil", repaired, err)
	}
	schedAfterAbandoned, err := rt.store.GetWMCISchedule(wmCIScheduleCustodianRead(ctx), owner, store.DefaultWMCIScheduleID)
	if err != nil {
		t.Fatal(err)
	}
	if !schedAfterAbandoned.PollInFlightSince.IsZero() {
		t.Fatalf("abandoned in-flight mark not cleared: %v", schedAfterAbandoned.PollInFlightSince)
	}

	// DELETE stops the schedule cleanly.
	delReq := httptest.NewRequest(http.MethodDelete, "/api/worldmachine/ci-schedule?reason=maintenance", nil)
	delReq.Header.Set("X-Authenticated-User", owner)
	delRec := httptest.NewRecorder()
	api.HandleWorldMachineCISchedule(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE = %d body=%s", delRec.Code, delRec.Body.String())
	}
	var delBody struct {
		Active   bool               `json:"active"`
		Schedule store.WMCISchedule `json:"schedule"`
	}
	if err := json.Unmarshal(delRec.Body.Bytes(), &delBody); err != nil {
		t.Fatal(err)
	}
	if delBody.Active || delBody.Schedule.State != store.WMCIScheduleStopped || delBody.Schedule.StateReason != "maintenance" {
		t.Fatalf("unexpected DELETE response: %+v", delBody)
	}

	// DELETE for owner with no schedule -> 404.
	delMissing := httptest.NewRequest(http.MethodDelete, "/api/worldmachine/ci-schedule", nil)
	delMissing.Header.Set("X-Authenticated-User", "owner-other")
	delMissingRec := httptest.NewRecorder()
	api.HandleWorldMachineCISchedule(delMissingRec, delMissing)
	if delMissingRec.Code != http.StatusNotFound {
		t.Fatalf("DELETE missing = %d, want 404", delMissingRec.Code)
	}
}

// N4 regression: SupersedeLaneCIForecast MUST refuse once an outcome source or
// outcome event for runID has arrived (even before horizon+grace settlement).
func TestWMCISupersedeRefusedPostOutcome(t *testing.T) {
	f := newSubCallFixture(t, nil)
	rt := f.rt
	ctx := context.Background()
	owner := "owner-ci-n4"
	comp := rt.TextureComputerID()
	wm := rt.store.WorldMachine(owner, comp)
	now := time.Date(2026, 12, 16, 16, 0, 0, 0, time.UTC)
	rt.SetWMCITestHooks(func() time.Time { return now }, nil, 30*time.Minute, 2*time.Minute)

	const runID int64 = 7771
	if err := laneci.EnsureEntities(ctx, wm, []string{laneci.DeskChoirSoftwareID, laneci.CIFailID(runID)}, now); err != nil {
		t.Fatal(err)
	}
	fc := laneci.NewRunFailureForecast(laneci.ForecastEventID(runID), laneci.DeskChoirSoftwareID, runID, "lane/n4", 0.90, now, now.Add(30*time.Minute), 2*time.Minute, "initial bad call")
	if err := wm.Call(ctx, fc); err != nil {
		t.Fatal(err)
	}

	// Pre-outcome supersession succeeds.
	now = now.Add(2 * time.Minute)
	if _, err := rt.SupersedeLaneCIForecast(ctx, owner, comp, runID, 0.80, "pre-outcome update"); err != nil {
		t.Fatalf("pre-outcome SupersedeLaneCIForecast failed: %v", err)
	}

	// Outcome arrives (run passes) — still BEFORE horizon+grace!
	now = now.Add(5 * time.Minute)
	runDone := laneci.WorkflowRun{
		ID: runID, HeadBranch: "lane/n4", HeadSHA: "deadbeef",
		Status: "completed", Conclusion: "success",
		CreatedAt: "2026-12-16T16:00:00Z", UpdatedAt: now.Format(time.RFC3339),
	}
	if _, err := laneci.RecordCompletedRun(ctx, wm, runDone, nil, laneci.DeskChoirSoftwareID, now); err != nil {
		t.Fatal(err)
	}

	// Post-outcome supersession MUST be refused!
	now = now.Add(time.Minute)
	if _, err := rt.SupersedeLaneCIForecast(ctx, owner, comp, runID, 0.05, "attempted post-outcome cheat"); err == nil {
		t.Fatal("SupersedeLaneCIForecast succeeded after outcome arrived; expected refusal")
	}
}
