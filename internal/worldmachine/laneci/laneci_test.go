package laneci_test

// Failure modes the worldmachine/laneci package must hold against (written
// before the code):
//
//  1. Canonical entity ID normalization (gate:, job:, test:, host:, lane:,
//     ci_fail:, ci_pass:, ci_void:) is deterministic, shard-stripped for jobs,
//     idempotent on already-prefixed IDs, and returns "" for empty/invalid input.
//  2. Non-lane branches (main, land-verify/*, lane/land-*) are rejected as
//     unscoreable; cancelled/skipped/non-binary conclusions map to OutcomeVoid
//     (ci_void:<run_id>) rather than pass or fail.
//  3. Log and job handle extraction strips ANSI escapes and timestamps, ignores
//     aggregate "Go Vet + Test + Build" as a root failure, extracts gate:/job:/
//     test:/host: handles from landing gates, go test text/JSON, and infra steps.
//  4. IsMechanicalMissingTrailerOnly uses a strict allowlist and returns true
//     ONLY when every failed root job (Vocabulary Gates / Landing Gates) has
//     non-empty LogTail proving exclusively a pre-review missing-trailer
//     check-guest-security-epoch refusal (^guest-security-epoch: FAIL <sha12>
//     ".*" touches  + missing trailer: Security-Effect, zero unaccounted
//     failures), and fails closed (false) on empty logs, mixed failures, infra
//     failures, selftest failures, or real policy/CI-wiring violations.
//  5. RecordQueuedRun and RecordCompletedRun encode runs onto *worldmachine.Store
//     idempotently and enforce strict per-source Law L4 (no backdated forecast
//     matches; passing runs never falsely match ci_fail forecasts via shared lane)
//     and Law L3 (ErrBeforeGrace before horizon+grace; immutable verdict after).

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/worldmachine/laneci"
)

func TestCanonicalEntityIDNormalization(t *testing.T) {
	t.Run("GateID", func(t *testing.T) {
		cases := map[string]string{
			"scripts/check-guest-security-epoch --base origin/main":   "gate:check-guest-security-epoch",
			"python3 -I scripts/check-entries --base origin/main":     "gate:check-entries",
			"bash scripts/check-store-handles":                        "gate:check-store-handles",
			"FAIL: scripts/check-store-handles":                       "gate:check-store-handles",
			"Check the guest security epoch":                          "gate:check-guest-security-epoch",
			"guest-security-epoch":                                    "gate:check-guest-security-epoch",
			"gate:check-entries":                                      "gate:check-entries",
			"   ":                                                     "",
		}
		for in, want := range cases {
			if got := laneci.GateID(in); got != want {
				t.Errorf("GateID(%q) = %q, want %q", in, got, want)
			}
		}
	})

	t.Run("JobID shard stripping", func(t *testing.T) {
		cases := map[string]string{
			"Go Test (race, non-runtime shard 4)":            "job:go-test-race-non-runtime",
			"Go Test (race, agentcore/textureowner shard 2)": "job:go-test-race-agentcore-textureowner",
			"Go Test (race, non-runtime shard *)":            "job:go-test-race-non-runtime",
			"Landing Gates":                                  "job:landing-gates",
			"Go Vet + Build":                                 "job:go-vet-build",
			"Autoradio Shared-Code Tests":                    "job:autoradio-shared-code-tests",
			"job:landing-gates":                              "job:landing-gates",
			"":                                               "",
		}
		for in, want := range cases {
			if got := laneci.JobID(in); got != want {
				t.Errorf("JobID(%q) = %q, want %q", in, got, want)
			}
		}
	})

	t.Run("TestID", func(t *testing.T) {
		if got := laneci.TestID("github.com/yusefmosiah/go-choir/internal/gateway", "TestSourceAPI"); got != "test:internal/gateway/TestSourceAPI" {
			t.Fatalf("TestID full pkg = %q", got)
		}
		if got := laneci.TestID("./internal/worldmachine/", "TestL4/subcase"); got != "test:internal/worldmachine/TestL4/subcase" {
			t.Fatalf("TestID rel pkg = %q", got)
		}
		if got := laneci.TestID("", "test:internal/gateway/TestSourceAPI"); got != "test:internal/gateway/TestSourceAPI" {
			t.Fatalf("TestID idempotent = %q", got)
		}
		if got := laneci.TestID("", ""); got != "" {
			t.Fatalf("TestID empty = %q", got)
		}
	})

	t.Run("HostID", func(t *testing.T) {
		cases := map[string]string{
			"Node B":       "host:node-b",
			"ubuntu-24.04": "host:ubuntu-24.04",
			"host:node-a":  "host:node-a",
			"":             "",
		}
		for in, want := range cases {
			if got := laneci.HostID(in); got != want {
				t.Errorf("HostID(%q) = %q, want %q", in, got, want)
			}
		}
	})

	t.Run("LaneID", func(t *testing.T) {
		cases := map[string]string{
			"lane/k9-wm3":            "lane:k9-wm3",
			"refs/heads/lane/k9-wm3": "lane:k9-wm3",
			"k9-wm3":                 "lane:k9-wm3",
			"lane:k9-wm3":            "lane:k9-wm3",
			"lane/K9/WM3":            "lane:k9/wm3",
			"":                       "",
		}
		for in, want := range cases {
			if got := laneci.LaneID(in); got != want {
				t.Errorf("LaneID(%q) = %q, want %q", in, got, want)
			}
		}
	})

	t.Run("Outcome markers", func(t *testing.T) {
		if laneci.CIFailID(42) != "ci_fail:42" || laneci.CIPassID(42) != "ci_pass:42" || laneci.CIVoidID(42) != "ci_void:42" {
			t.Fatalf("unexpected markers for 42")
		}
		if laneci.CIFailID(0) != "" || laneci.CIPassID(-1) != "" || laneci.CIVoidID(0) != "" {
			t.Fatalf("non-positive run IDs must produce empty marker")
		}
	})
}

func TestBranchAndConclusionClassification(t *testing.T) {
	if !laneci.IsScoreableLaneBranch("lane/k9-wm3") || !laneci.IsScoreableLaneBranch("lane/a/b") {
		t.Fatalf("expected valid lane branches to be scoreable")
	}
	for _, b := range []string{"", "main", "land-verify/abc", "lane/land-123", "feature/x"} {
		if laneci.IsScoreableLaneBranch(b) {
			t.Fatalf("expected %q to be non-scoreable", b)
		}
	}
	if laneci.ClassifyConclusion("success") != laneci.OutcomePass {
		t.Fatalf("success -> want pass")
	}
	if laneci.ClassifyConclusion("failure") != laneci.OutcomeFail {
		t.Fatalf("failure -> want fail")
	}
	for _, c := range []string{"cancelled", "skipped", "neutral", "stale", "timed_out", ""} {
		if got := laneci.ClassifyConclusion(c); got != laneci.OutcomeVoid {
			t.Fatalf("conclusion %q -> %q, want void", c, got)
		}
	}
}

func TestExtractLogAndRunHandles(t *testing.T) {
	logText := "" +
		"2026-12-16T01:02:03.1234567Z \x1b[31mFAIL: scripts/check-store-handles\x1b[0m\n" +
		"2026-12-16T01:02:04Z --- FAIL: TestSourceAPI (0.12s)\n" +
		"2026-12-16T01:02:04Z FAIL\tgithub.com/yusefmosiah/go-choir/internal/gateway\t0.500s\n" +
		`2026-12-16T01:02:05Z {"Time":"2026-12-16T01:02:05Z","Action":"fail","Package":"github.com/yusefmosiah/go-choir/internal/proxy","Test":"TestRoute"}` + "\n"

	lh := laneci.ExtractLogHandles(logText)
	if !reflect.DeepEqual(lh.Gates, []string{"gate:check-store-handles"}) {
		t.Fatalf("Gates = %v", lh.Gates)
	}
	wantTests := []string{
		"test:internal/gateway/TestSourceAPI",
		"test:internal/proxy/TestRoute",
	}
	if !reflect.DeepEqual(lh.Tests, wantTests) {
		t.Fatalf("Tests = %v, want %v", lh.Tests, wantTests)
	}

	run := laneci.WorkflowRun{
		ID:         1001,
		HeadBranch: "lane/k9-wm3",
		HeadSHA:    "deadbeef",
		Conclusion: "failure",
	}
	jobs := []laneci.Job{
		{
			ID:         1,
			Name:       "Go Vet + Test + Build",
			Conclusion: "failure", // aggregate — ignored as root
		},
		{
			ID:         2,
			Name:       "Go Test (race, non-runtime shard 4)",
			Conclusion: "failure",
			Labels:     []string{"ubuntu-24.04"},
			Steps:      []laneci.Step{{Name: "Run shard", Conclusion: "failure"}},
			LogTail:    logText,
		},
		{
			ID:         3,
			Name:       "Landing Gates",
			Conclusion: "failure",
			Labels:     []string{"ubuntu-24.04"},
			Steps:      []laneci.Step{{Name: "Put PostgreSQL on runner", Conclusion: "failure"}},
		},
	}

	handles := laneci.ExtractRunHandles(run, jobs)
	want := []string{
		"gate:check-store-handles",
		"host:ubuntu-24.04",
		"job:go-test-race-non-runtime",
		"job:landing-gates",
		"lane:k9-wm3",
		"test:internal/gateway/TestSourceAPI",
		"test:internal/proxy/TestRoute",
	}
	if !reflect.DeepEqual(handles, want) {
		t.Fatalf("ExtractRunHandles = %v\nwant %v", handles, want)
	}

	// guest-security-epoch: FAIL <sha12> "..." touches ... (no colon) must extract gate:check-guest-security-epoch.
	epochNoColonLog := "2026-12-16T01:02:03Z guest-security-epoch: FAIL abcdef123456 \"worldmachine(k9): wm3a\" touches internal/gateway/source_api.go\n" +
		"2026-12-16T01:02:03Z     missing trailer: Security-Effect-Reviewed-By: <reviewing agent|owner>; <review N | owner YYYY-MM-DD>\n"
	lhEpoch := laneci.ExtractLogHandles(epochNoColonLog)
	if !reflect.DeepEqual(lhEpoch.Gates, []string{"gate:check-guest-security-epoch"}) {
		t.Fatalf("ExtractLogHandles(no-colon epoch fail).Gates = %v, want [gate:check-guest-security-epoch]", lhEpoch.Gates)
	}
}

func TestIsMechanicalMissingTrailerOnly(t *testing.T) {
	vocabMissingTrailerLog := "" +
		"2026-12-16T01:02:01Z selftest-guest-security-epoch: PASS (64 cases)\n" +
		"2026-12-16T01:02:03Z guest-security-epoch: FAIL abcdef123456 \"worldmachine(k9/wm3a): host gateway\" touches internal/gateway/source_api.go\n" +
		"2026-12-16T01:02:03Z     missing trailer: Security-Effect-Reviewed-By: <reviewing agent|owner>; <review N | owner YYYY-MM-DD>\n" +
		"2026-12-16T01:02:03Z guest-security-epoch: 1 problem(s) in cfd49615e..abcdef123456.\n"

	landingMissingTrailerLog := "" +
		"2026-12-16T01:02:03Z FAIL: scripts/check-guest-security-epoch --base origin/main --head HEAD\n" +
		vocabMissingTrailerLog

	cases := []struct {
		name string
		jobs []laneci.Job
		want bool
	}{
		{
			name: "passing run",
			jobs: []laneci.Job{{Name: "Landing Gates", Conclusion: "success"}},
			want: false,
		},
		{
			name: "empty LogTail on Vocabulary Gates fails closed",
			jobs: []laneci.Job{
				{Name: "Go Vet + Test + Build", Conclusion: "failure"},
				{
					Name:       "Vocabulary Gates",
					Conclusion: "failure",
					Steps: []laneci.Step{
						{Name: "Checkout", Conclusion: "success"},
						{Name: "Check the guest security epoch", Conclusion: "failure"},
					},
				},
			},
			want: false,
		},
		{
			name: "Vocabulary Gates with valid missing-trailer log plus aggregate",
			jobs: []laneci.Job{
				{Name: "Go Vet + Test + Build", Conclusion: "failure"},
				{
					Name:       "Vocabulary Gates",
					Conclusion: "failure",
					Steps: []laneci.Step{
						{Name: "Checkout", Conclusion: "success"},
						{Name: "Check the guest security epoch", Conclusion: "failure"},
					},
					LogTail: vocabMissingTrailerLog,
				},
			},
			want: true,
		},
		{
			name: "Vocabulary Gates AND Landing Gates both with valid missing-trailer logs",
			jobs: []laneci.Job{
				{Name: "Go Vet + Test + Build", Conclusion: "failure"},
				{
					Name:       "Vocabulary Gates",
					Conclusion: "failure",
					Steps:      []laneci.Step{{Name: "Check the guest security epoch", Conclusion: "failure"}},
					LogTail:    vocabMissingTrailerLog,
				},
				{
					Name:       "Landing Gates",
					Conclusion: "failure",
					Steps:      []laneci.Step{{Name: "Run landing gates", Conclusion: "failure"}},
					LogTail:    landingMissingTrailerLog,
				},
			},
			want: true,
		},
		{
			name: "Landing Gates missing log fails closed",
			jobs: []laneci.Job{
				{
					Name:       "Vocabulary Gates",
					Conclusion: "failure",
					Steps:      []laneci.Step{{Name: "Check the guest security epoch", Conclusion: "failure"}},
					LogTail:    vocabMissingTrailerLog,
				},
				{
					Name:       "Landing Gates",
					Conclusion: "failure",
					Steps:      []laneci.Step{{Name: "Run landing gates", Conclusion: "failure"}},
				},
			},
			want: false,
		},
		{
			name: "Landing Gates fails epoch AND check-entries",
			jobs: []laneci.Job{
				{
					Name:       "Landing Gates",
					Conclusion: "failure",
					Steps:      []laneci.Step{{Name: "Run landing gates", Conclusion: "failure"}},
					LogTail:    landingMissingTrailerLog + "FAIL: python3 -I scripts/check-entries\n",
				},
			},
			want: false,
		},
		{
			name: "Vocabulary Gates epoch plus Go Test failure",
			jobs: []laneci.Job{
				{
					Name:       "Vocabulary Gates",
					Conclusion: "failure",
					Steps:      []laneci.Step{{Name: "Check the guest security epoch", Conclusion: "failure"}},
					LogTail:    vocabMissingTrailerLog,
				},
				{
					Name:       "Go Test (race, non-runtime shard 4)",
					Conclusion: "failure",
					Steps:      []laneci.Step{{Name: "Run tests", Conclusion: "failure"}},
					LogTail:    "--- FAIL: TestFoo (0.01s)\n",
				},
			},
			want: false,
		},
		{
			name: "real policy failure (epoch lowered) is NOT mechanical missing trailer",
			jobs: []laneci.Job{
				{
					Name:       "Vocabulary Gates",
					Conclusion: "failure",
					Steps:      []laneci.Step{{Name: "Check the guest security epoch", Conclusion: "failure"}},
					LogTail:    "guest-security-epoch: FAIL: commit abcdef123456 lowers security_epoch 128 -> 127; the epoch never falls\n",
				},
			},
			want: false,
		},
		{
			name: "CI if: condition failure is NOT mechanical missing trailer",
			jobs: []laneci.Job{
				{
					Name:       "Vocabulary Gates",
					Conclusion: "failure",
					Steps:      []laneci.Step{{Name: "Check the guest security epoch", Conclusion: "failure"}},
					LogTail:    "guest-security-epoch: FAIL: a step of the v1-inventory job at head has an if: condition; the epoch check must run on every non-docs change\n",
				},
			},
			want: false,
		},
		{
			name: "CI no longer invokes check-guest-security-epoch is NOT mechanical missing trailer",
			jobs: []laneci.Job{
				{
					Name:       "Vocabulary Gates",
					Conclusion: "failure",
					Steps:      []laneci.Step{{Name: "Check the guest security epoch", Conclusion: "failure"}},
					LogTail:    "guest-security-epoch: FAIL: .github/workflows/ci.yml at head no longer invokes scripts/check-guest-security-epoch in the v1-inventory job\n",
				},
			},
			want: false,
		},
		{
			name: "CI continue-on-error failure is NOT mechanical missing trailer",
			jobs: []laneci.Job{
				{
					Name:       "Vocabulary Gates",
					Conclusion: "failure",
					Steps:      []laneci.Step{{Name: "Check the guest security epoch", Conclusion: "failure"}},
					LogTail:    "guest-security-epoch: FAIL: the v1-inventory job at head sets continue-on-error\n",
				},
			},
			want: false,
		},
		{
			name: "base cannot be read failure is NOT mechanical missing trailer",
			jobs: []laneci.Job{
				{
					Name:       "Vocabulary Gates",
					Conclusion: "failure",
					Steps:      []laneci.Step{{Name: "Check the guest security epoch", Conclusion: "failure"}},
					LogTail:    "guest-security-epoch: FAIL: base deadbeef cannot be read here after a fetch retry\n",
				},
			},
			want: false,
		},
		{
			name: "selftest failure inside Check the guest security epoch is NOT mechanical missing trailer",
			jobs: []laneci.Job{
				{
					Name:       "Vocabulary Gates",
					Conclusion: "failure",
					Steps:      []laneci.Step{{Name: "Check the guest security epoch", Conclusion: "failure"}},
					LogTail:    "FAIL: a surface change with no raise and no trailer fails: exit 0, want 1\nselftest-guest-security-epoch: 1 of 64 FAILED\n",
				},
			},
			want: false,
		},
		{
			name: "Landing Gates selftest-guest-security-epoch failure is NOT mechanical missing trailer",
			jobs: []laneci.Job{
				{
					Name:       "Landing Gates",
					Conclusion: "failure",
					Steps:      []laneci.Step{{Name: "Run landing gates", Conclusion: "failure"}},
					// Split literal so ci-impact-classify-test does not treat this log fixture as a Go runtime dependency.
					LogTail: "FAIL: " + "scripts/" + "selftest-guest-security-epoch\n" + vocabMissingTrailerLog,
				},
			},
			want: false,
		},
		{
			name: "epoch FAIL header without missing trailer line fails closed",
			jobs: []laneci.Job{
				{
					Name:       "Vocabulary Gates",
					Conclusion: "failure",
					Steps:      []laneci.Step{{Name: "Check the guest security epoch", Conclusion: "failure"}},
					LogTail:    "guest-security-epoch: FAIL abcdef123456 \"subject\" touches internal/gateway/source_api.go\n",
				},
			},
			want: false,
		},
		{
			name: "mixed missing trailer AND colon FAIL line fails closed",
			jobs: []laneci.Job{
				{
					Name:       "Vocabulary Gates",
					Conclusion: "failure",
					Steps:      []laneci.Step{{Name: "Check the guest security epoch", Conclusion: "failure"}},
					LogTail:    vocabMissingTrailerLog + "guest-security-epoch: FAIL: a step of the v1-inventory job at head has an if: condition\n",
				},
			},
			want: false,
		},
		{
			name: "infra failure in Vocabulary Gates is NOT mechanical missing trailer",
			jobs: []laneci.Job{
				{
					Name:       "Vocabulary Gates",
					Conclusion: "failure",
					Steps:      []laneci.Step{{Name: "Checkout", Conclusion: "failure"}},
					LogTail:    "fatal: could not fetch origin\n",
				},
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := laneci.IsMechanicalMissingTrailerOnly(tc.jobs); got != tc.want {
				t.Fatalf("IsMechanicalMissingTrailerOnly = %v, want %v", got, tc.want)
			}
		})
	}
}

func newTestStore() *worldmachine.Store {
	return worldmachine.NewStore(objectgraph.NewMemoryStore(), worldmachine.Scope{
		OwnerID:    "owner-test",
		ComputerID: "computer-wm3",
	})
}

func TestStoreEncodingStrictL4AndL3(t *testing.T) {
	ctx := context.Background()
	st := newTestStore()
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	// Reject non-lane branch.
	if _, err := laneci.RecordQueuedRun(ctx, st, laneci.WorkflowRun{
		ID: 1, HeadBranch: "main", HeadSHA: "aaa",
	}, nil, t0); !errors.Is(err, worldmachine.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for main branch, got %v", err)
	}

	// 1. Failing run: queued at t0, forecast at t0+10s, completed(failure) at t0+5m.
	runFail := laneci.WorkflowRun{
		ID:         501,
		HeadBranch: "lane/k9-wm3",
		HeadSHA:    "1111111111111111111111111111111111111111",
		Status:     "queued",
		CreatedAt:  t0.Format(time.RFC3339),
		HTMLURL:    "https://github.com/choir-hip/go-choir/actions/runs/501",
	}
	if _, err := laneci.RecordQueuedRun(ctx, st, runFail, nil, t0); err != nil {
		t.Fatalf("RecordQueuedRun(501): %v", err)
	}
	// Idempotent replay of queued run.
	if _, err := laneci.RecordQueuedRun(ctx, st, runFail, nil, t0); err != nil {
		t.Fatalf("RecordQueuedRun(501) replay: %v", err)
	}

	horizon := t0.Add(2 * time.Hour)
	grace := 15 * time.Minute
	fcFail := laneci.NewRunFailureForecast("fc:501", laneci.DeskChoirSoftwareID, 501, "lane/k9-wm3", 0.72, t0.Add(10*time.Second), horizon, grace, "likely test shard failure")
	if err := st.Call(ctx, fcFail); err != nil {
		t.Fatalf("Call(fc:501): %v", err)
	}

	runFailDone := runFail
	runFailDone.Status = "completed"
	runFailDone.Conclusion = "failure"
	runFailDone.UpdatedAt = t0.Add(5 * time.Minute).Format(time.RFC3339)
	failJobs := []laneci.Job{
		{
			ID:         7001,
			Name:       "Go Test (race, non-runtime shard 4)",
			Conclusion: "failure",
			Steps:      []laneci.Step{{Name: "Run shard", Conclusion: "failure"}},
		},
	}
	recFail, err := laneci.RecordCompletedRun(ctx, st, runFailDone, failJobs, laneci.DeskChoirSoftwareID, t0.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("RecordCompletedRun(501): %v", err)
	}
	if recFail.Outcome != laneci.OutcomeFail || recFail.OutcomeMarker != "ci_fail:501" || recFail.MechanicalMissingTrailerOnly {
		t.Fatalf("unexpected recFail: %+v", recFail)
	}
	// Idempotent replay of completed run.
	if _, err := laneci.RecordCompletedRun(ctx, st, runFailDone, failJobs, laneci.DeskChoirSoftwareID, t0.Add(5*time.Minute)); err != nil {
		t.Fatalf("RecordCompletedRun(501) replay: %v", err)
	}

	// Strict L4 anti-backdating: a forecast written AT or AFTER t0+5m MUST NOT match gh_run_outcome:501.
	fcBackdated := laneci.NewRunFailureForecast("fc:501-late", laneci.DeskChoirSoftwareID, 501, "lane/k9-wm3", 0.99, t0.Add(5*time.Minute), horizon, grace, "backdated")
	if err := st.Call(ctx, fcBackdated); err != nil {
		t.Fatalf("Call(fc:501-late): %v", err)
	}

	snap, err := st.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	chkGood, err := worldmachine.CheckForecast(snap, "fc:501")
	if err != nil {
		t.Fatalf("CheckForecast(fc:501): %v", err)
	}
	if !chkGood.LiveMet || chkGood.WitnessSourceID != "gh_run_outcome:501" {
		t.Fatalf("expected fc:501 LiveMet with witness gh_run_outcome:501, got %+v", chkGood)
	}
	chkLate, err := worldmachine.CheckForecast(snap, "fc:501-late")
	if err != nil {
		t.Fatalf("CheckForecast(fc:501-late): %v", err)
	}
	if chkLate.LiveMet {
		t.Fatalf("Law L4 violated: backdated forecast matched earlier outcome source! %+v", chkLate)
	}

	// Law L3 grace buffer enforcement: settling before horizon+grace MUST fail with ErrBeforeGrace.
	if _, err := st.SettleAtHorizon(ctx, "fc:501", horizon.Add(grace)); !errors.Is(err, worldmachine.ErrBeforeGrace) {
		t.Fatalf("expected ErrBeforeGrace at exact horizon+grace, got %v", err)
	}
	settledFail, err := st.SettleAtHorizon(ctx, "fc:501", horizon.Add(grace+time.Second))
	if err != nil {
		t.Fatalf("SettleAtHorizon(fc:501): %v", err)
	}
	if settledFail.Verdict != worldmachine.VerdictMet {
		t.Fatalf("fc:501 verdict = %q, want met", settledFail.Verdict)
	}
	settledLate, err := st.SettleAtHorizon(ctx, "fc:501-late", horizon.Add(grace+time.Second))
	if err != nil {
		t.Fatalf("SettleAtHorizon(fc:501-late): %v", err)
	}
	if settledLate.Verdict != worldmachine.VerdictLapsed {
		t.Fatalf("fc:501-late verdict = %q, want lapsed", settledLate.Verdict)
	}

	// 2. Passing run on the SAME lane: must NOT match fc:502 (predicting ci_fail:502) despite sharing lane:k9-wm3.
	runPass := laneci.WorkflowRun{
		ID:         502,
		HeadBranch: "lane/k9-wm3",
		HeadSHA:    "2222222222222222222222222222222222222222",
		Status:     "completed",
		Conclusion: "success",
		CreatedAt:  t0.Format(time.RFC3339),
		UpdatedAt:  t0.Add(6 * time.Minute).Format(time.RFC3339),
	}
	fcPass := laneci.NewRunFailureForecast("fc:502", laneci.DeskChoirSoftwareID, 502, "lane/k9-wm3", 0.30, t0.Add(10*time.Second), horizon, grace, "low failure chance")
	if err := st.Call(ctx, fcPass); err != nil {
		t.Fatalf("Call(fc:502): %v", err)
	}
	recPass, err := laneci.RecordCompletedRun(ctx, st, runPass, nil, laneci.DeskChoirSoftwareID, t0.Add(6*time.Minute))
	if err != nil {
		t.Fatalf("RecordCompletedRun(502): %v", err)
	}
	if recPass.Outcome != laneci.OutcomePass || recPass.OutcomeMarker != "ci_pass:502" {
		t.Fatalf("unexpected recPass: %+v", recPass)
	}
	settledPass, err := st.SettleAtHorizon(ctx, "fc:502", horizon.Add(grace+time.Second))
	if err != nil {
		t.Fatalf("SettleAtHorizon(fc:502): %v", err)
	}
	if settledPass.Verdict != worldmachine.VerdictLapsed {
		t.Fatalf("fc:502 verdict = %q, want lapsed (run passed)", settledPass.Verdict)
	}

	// 3. Cancelled run: emits ci_void:503 and is detected as voided so scoring never treats it as pass.
	runVoid := laneci.WorkflowRun{
		ID:         503,
		HeadBranch: "lane/k9-wm3",
		HeadSHA:    "3333333333333333333333333333333333333333",
		Status:     "completed",
		Conclusion: "cancelled",
		CreatedAt:  t0.Format(time.RFC3339),
		UpdatedAt:  t0.Add(3 * time.Minute).Format(time.RFC3339),
	}
	recVoid, err := laneci.RecordCompletedRun(ctx, st, runVoid, nil, laneci.DeskChoirSoftwareID, t0.Add(3*time.Minute))
	if err != nil {
		t.Fatalf("RecordCompletedRun(503): %v", err)
	}
	if recVoid.Outcome != laneci.OutcomeVoid || recVoid.OutcomeMarker != "ci_void:503" {
		t.Fatalf("unexpected recVoid: %+v", recVoid)
	}
	snap2, err := st.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot 2: %v", err)
	}
	if !laneci.IsRunVoided(snap2, 503) {
		t.Fatalf("expected IsRunVoided(snap2, 503) == true")
	}
	if laneci.IsRunVoided(snap2, 502) || laneci.IsRunVoided(snap2, 501) {
		t.Fatalf("expected runs 501 and 502 not voided")
	}

	// 4. Mechanical missing-trailer run sets metadata flag on outcome source.
	runMech := laneci.WorkflowRun{
		ID:         504,
		HeadBranch: "lane/k9-wm3",
		HeadSHA:    "4444444444444444444444444444444444444444",
		Status:     "completed",
		Conclusion: "failure",
		CreatedAt:  t0.Format(time.RFC3339),
		UpdatedAt:  t0.Add(4 * time.Minute).Format(time.RFC3339),
	}
	mechJobs := []laneci.Job{
		{
			Name:       "Vocabulary Gates",
			Conclusion: "failure",
			Steps:      []laneci.Step{{Name: "Check the guest security epoch", Conclusion: "failure"}},
			LogTail: "" +
				"guest-security-epoch: FAIL abcdef123456 \"worldmachine(k9): wm3a\" touches internal/gateway/source_api.go\n" +
				"    missing trailer: Security-Effect-Reviewed-By: <reviewing agent|owner>; <review N | owner YYYY-MM-DD>\n",
		},
	}
	recMech, err := laneci.RecordCompletedRun(ctx, st, runMech, mechJobs, laneci.DeskChoirSoftwareID, t0.Add(4*time.Minute))
	if err != nil {
		t.Fatalf("RecordCompletedRun(504): %v", err)
	}
	if !recMech.MechanicalMissingTrailerOnly || recMech.Source.Metadata["mechanical_missing_trailer_only"] != "true" {
		t.Fatalf("expected mechanical_missing_trailer_only=true, got %+v", recMech)
	}
	snap3, err := st.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot 3: %v", err)
	}
	if !laneci.IsRunMechanicalMissingTrailer(snap3, 504) || laneci.IsRunMechanicalMissingTrailer(snap3, 501) {
		t.Fatalf("unexpected IsRunMechanicalMissingTrailer results")
	}

	// 5. Law L3 immutability: once settled as VerdictLapsed after horizon+grace,
	// a late-arriving failure outcome source cannot flip EffectiveMet.
	fcLateOutcome := laneci.NewRunFailureForecast("fc:505", laneci.DeskChoirSoftwareID, 505, "lane/k9-wm3", 0.80, t0.Add(10*time.Second), horizon, grace, "late outcome test")
	if err := st.Call(ctx, fcLateOutcome); err != nil {
		t.Fatalf("Call(fc:505): %v", err)
	}
	settled505, err := st.SettleAtHorizon(ctx, "fc:505", horizon.Add(grace+time.Second))
	if err != nil {
		t.Fatalf("SettleAtHorizon(fc:505): %v", err)
	}
	if settled505.Verdict != worldmachine.VerdictLapsed {
		t.Fatalf("fc:505 verdict = %q, want lapsed", settled505.Verdict)
	}
	// Late outcome arrives within horizon window (delayed webhook) AFTER settlement was stamped.
	if _, err := laneci.RecordCompletedRun(ctx, st, laneci.WorkflowRun{
		ID:         505,
		HeadBranch: "lane/k9-wm3",
		HeadSHA:    "5555555555555555555555555555555555555555",
		Status:     "completed",
		Conclusion: "failure",
	}, failJobs, laneci.DeskChoirSoftwareID, horizon.Add(-time.Minute)); err != nil {
		t.Fatalf("RecordCompletedRun(505): %v", err)
	}
	// Re-settling returns the exact immutable VerdictLapsed, and EffectiveMet remains false.
	settled505Again, err := st.SettleAtHorizon(ctx, "fc:505", horizon.Add(grace+time.Hour))
	if err != nil {
		t.Fatalf("SettleAtHorizon(fc:505) again: %v", err)
	}
	if settled505Again.Verdict != worldmachine.VerdictLapsed {
		t.Fatalf("Law L3 violated: verdict flipped to %q", settled505Again.Verdict)
	}
	snap4, err := st.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot 4: %v", err)
	}
	chk505, err := worldmachine.CheckForecast(snap4, "fc:505")
	if err != nil {
		t.Fatalf("CheckForecast(fc:505): %v", err)
	}
	if !chk505.Settled || chk505.EffectiveMet {
		t.Fatalf("Law L3 violated: EffectiveMet flipped after late source: %+v", chk505)
	}
}

