package newsroomfreeze

import (
	"math"
	"testing"
	"time"
)

func makeComplete7DayUsage(t *testing.T, m Manifest) UsageLedger {
	t.Helper()
	start, err := time.Parse(time.RFC3339, m.WindowStart)
	if err != nil {
		t.Fatalf("parse window start: %v", err)
	}
	var records []UsageRecord
	var backlog []BacklogSample
	// Cover all 7 days, including day 3 (index 2) as a ZERO-PUBLICATION day that still has overhead & failed calls!
	for day := 0; day < 7; day++ {
		dayAt := start.Add(time.Duration(day)*24*time.Hour + 3*time.Hour)
		backlog = append(backlog, BacklogSample{
			At:          dayAt.Format(time.RFC3339),
			QueueDepth:  day + 1,
			QueueWaitMS: int64((day + 1) * 150),
		})
		// Every day has capture matching + overhead + embedding.
		records = append(records,
			UsageRecord{
				RecordID:       "rec-match-d" + string(rune('1'+day)),
				ArmID:          "candidate",
				OccurredAt:     dayAt.Format(time.RFC3339),
				Stage:          StageCaptureMatching,
				Provider:       "typesafe",
				RequestedModel: "jev-1.14",
				ServedModel:    "jev-1.14",
				Status:         StatusSucceeded,
				Attempt:        1,
				InputTokens:    10000,
				OutputTokens:   0,
				LatencyMS:      220,
			},
			UsageRecord{
				RecordID:       "rec-embed-d" + string(rune('1'+day)),
				ArmID:          "candidate",
				OccurredAt:     dayAt.Add(time.Minute).Format(time.RFC3339),
				Stage:          StageEmbedding,
				Provider:       "local",
				RequestedModel: "embeddinggemma-300m",
				ServedModel:    "embeddinggemma-300m",
				Status:         StatusSucceeded,
				Attempt:        1,
				InputTokens:    500,
				OutputTokens:   0,
				LatencyMS:      45,
			},
			UsageRecord{
				RecordID:       "rec-overhead-d" + string(rune('1'+day)),
				ArmID:          "candidate",
				OccurredAt:     dayAt.Add(2 * time.Minute).Format(time.RFC3339),
				Stage:          StageOverhead,
				Provider:       "bedrock",
				RequestedModel: "us.anthropic.claude-haiku-5-5",
				ServedModel:    "us.anthropic.claude-haiku-5-5",
				Status:         StatusSucceeded,
				Attempt:        1,
				InputTokens:    2000,
				CachedInput:    1000,
				OutputTokens:   200,
				LatencyMS:      400,
			},
		)
	}
	// Day 1: shared investigation referenced by two incidents — must be counted ONCE in totals!
	shared1 := UsageRecord{
		RecordID:            "rec-shared-1",
		SharedWorkID:        "inv-arena-timeline",
		ArmID:               "candidate",
		OccurredAt:          start.Add(4 * time.Hour).Format(time.RFC3339),
		Stage:               StageResearchWork,
		Provider:            "bedrock",
		RequestedModel:      "us.anthropic.claude-haiku-5-5",
		ServedModel:         "us.anthropic.claude-haiku-5-5",
		Status:              StatusSucceeded,
		Attempt:             1,
		InputTokens:         5000,
		CachedInput:         2000,
		CacheWrite5mTokens:  1000,
		OutputTokens:        800,
		LatencyMS:           950,
		IncidentID:          "inc-1",
		ReferencedIncidents: []string{"inc-1", "inc-2"},
	}
	shared1DupRef := shared1
	shared1DupRef.RecordID = "rec-shared-1-ref2"
	shared1DupRef.IncidentID = "inc-2"

	// Day 3 (zero-publication day): include a failed call + retry to prove full failed-work coverage.
	failedCall := UsageRecord{
		RecordID:       "rec-fail-d3",
		ArmID:          "candidate",
		OccurredAt:     start.Add(2*24*time.Hour + 5*time.Hour).Format(time.RFC3339),
		Stage:          StageBeatDecision,
		Provider:       "bedrock",
		RequestedModel: "us.anthropic.claude-haiku-5-5",
		ServedModel:    "us.anthropic.claude-haiku-5-5",
		Status:         StatusTimedOut,
		Attempt:        1,
		ErrorClass:     "upstream_timeout",
		InputTokens:    3000,
		OutputTokens:   0,
		LatencyMS:      15000,
	}
	retryCall := UsageRecord{
		RecordID:       "rec-retry-d3",
		ArmID:          "candidate",
		OccurredAt:     start.Add(2*24*time.Hour + 5*time.Hour + time.Minute).Format(time.RFC3339),
		Stage:          StageBeatDecision,
		Provider:       "bedrock",
		RequestedModel: "us.anthropic.claude-haiku-5-5",
		ServedModel:    "us.anthropic.claude-haiku-5-5",
		Status:         StatusSucceeded,
		Attempt:        2,
		InputTokens:    3000,
		CachedInput:    2000,
		OutputTokens:   400,
		LatencyMS:      800,
	}
	// Day 1: writing, front decision, scoring on inc-1.
	writing := UsageRecord{
		RecordID:       "rec-write-d1",
		ArmID:          "candidate",
		OccurredAt:     start.Add(5 * time.Hour).Format(time.RFC3339),
		Stage:          StageWriting,
		Provider:       "bedrock",
		RequestedModel: "us.anthropic.claude-haiku-5-5",
		ServedModel:    "us.anthropic.claude-haiku-5-5",
		Status:         StatusSucceeded,
		Attempt:        1,
		InputTokens:    4000,
		OutputTokens:   1000,
		LatencyMS:      1200,
		IncidentID:     "inc-1",
		EditionID:      "ed-day-1",
	}
	frontDec := UsageRecord{
		RecordID:       "rec-front-d1",
		ArmID:          "candidate",
		OccurredAt:     start.Add(6 * time.Hour).Format(time.RFC3339),
		Stage:          StageFrontDecision,
		Provider:       "openrouter",
		RequestedModel: "prime-intellect/intellect-4:free",
		ServedModel:    "prime-intellect/intellect-4-20261218",
		Status:         StatusSucceeded,
		Attempt:        1,
		InputTokens:    2500,
		OutputTokens:   500,
		LatencyMS:      600,
		IncidentID:     "inc-1",
		EditionID:      "ed-day-1",
	}
	scoring := UsageRecord{
		RecordID:       "rec-score-d1",
		ArmID:          "candidate",
		OccurredAt:     start.Add(7 * time.Hour).Format(time.RFC3339),
		Stage:          StageScoring,
		Provider:       "typesafe",
		RequestedModel: "jev-1.14",
		ServedModel:    "jev-1.14",
		Status:         StatusSucceeded,
		Attempt:        1,
		InputTokens:    8000,
		OutputTokens:   0,
		LatencyMS:      180,
		IncidentID:     "inc-1",
	}

	records = append(records, shared1, shared1DupRef, failedCall, retryCall, writing, frontDec, scoring)
	return UsageLedger{
		Schema:         UsageLedgerSchema,
		ManifestSHA256: m.ManifestSHA256,
		ArmID:          "candidate",
		SourceCoverage: AllCompleteSourceCoverage(),
		BacklogSamples: backlog,
		Records:        records,
	}
}

func TestAccountUsageFullCoverageSharedWorkOnceAndZeroPubDays(t *testing.T) {
	stream := makeValid7DayIntake(t)
	m, _, err := FreezeIntake(stream)
	if err != nil {
		t.Fatalf("FreezeIntake failed: %v", err)
	}
	ledger := makeComplete7DayUsage(t, m)
	labelsAudit := &LabelAuditReport{
		Schema:         LabelAuditSchema,
		SampleAdequate: true,
		Arms: map[string]ArmLabelMetrics{
			"candidate": {
				ArmID:                    "candidate",
				DistinctIncidentsCovered: 2,
				PublicationsCount:        2,
			},
		},
	}

	report, err := AccountUsage(m, ledger, labelsAudit)
	if err != nil {
		t.Fatalf("AccountUsage failed: %v", err)
	}
	if len(report.Days) != 7 {
		t.Fatalf("days = %d, want 7", len(report.Days))
	}
	// Day 3 (2026-12-22) has 0 publications, yet MUST report overhead + failed call + retry!
	day3 := report.Days[2]
	if day3.Day != "2026-12-22" {
		t.Fatalf("day 3 = %q, want 2026-12-22", day3.Day)
	}
	if day3.FailedCalls != 1 || day3.RetryCalls != 1 {
		t.Fatalf("day 3 failed=%d retries=%d, want 1/1", day3.FailedCalls, day3.RetryCalls)
	}
	if day3.Calls != 5 || day3.TotalTokens == 0 || day3.SpendUSD <= 0 {
		t.Fatalf("day 3 zero-pub overhead missing: %+v", day3)
	}
	if day3.MaxBacklogDepth != 3 {
		t.Fatalf("day 3 max backlog = %d, want 3", day3.MaxBacklogDepth)
	}

	// Shared work must be counted ONCE (27 total unique calls, NOT 28).
	if report.Totals.Calls != 27 {
		t.Fatalf("total calls = %d, want 27 (shared work counted once)", report.Totals.Calls)
	}
	if report.Totals.SharedWorkDeduplicated != 1 {
		t.Fatalf("shared work deduplicated = %d, want 1", report.Totals.SharedWorkDeduplicated)
	}
	if report.Totals.FailedCalls != 1 || report.Totals.RetryCalls != 1 {
		t.Fatalf("total failed=%d retries=%d, want 1/1", report.Totals.FailedCalls, report.Totals.RetryCalls)
	}
	// Free model requested with :free and served as dated slug must price at $0.00 (not fail as unpriced!).
	if report.ByStage[StageFrontDecision].SpendUSD != 0 {
		t.Fatalf("front free-tier call spend = %v, want 0", report.ByStage[StageFrontDecision].SpendUSD)
	}
	// Per correctly covered incident must divide FULL totals (incl. overhead & failed work) by 2.
	wantTokPerInc := float64(report.Totals.TotalTokens) / 2.0
	if math.Abs(report.PerCorrectlyCoveredIncident.TotalTokens-wantTokPerInc) > 1e-9 {
		t.Fatalf("tokens/incident = %v, want %v", report.PerCorrectlyCoveredIncident.TotalTokens, wantTokPerInc)
	}
	wantSpendPerInc := report.Totals.SpendUSD / 2.0
	if math.Abs(report.PerCorrectlyCoveredIncident.SpendUSD-wantSpendPerInc) > 1e-12 {
		t.Fatalf("spend/incident = %v, want %v", report.PerCorrectlyCoveredIncident.SpendUSD, wantSpendPerInc)
	}
}

func TestAccountUsageRefusesIncompleteOrUnpricedEvidence(t *testing.T) {
	stream := makeValid7DayIntake(t)
	m, _, err := FreezeIntake(stream)
	if err != nil {
		t.Fatalf("FreezeIntake failed: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*UsageLedger)
	}{
		{
			name: "missing_production_source_coverage",
			mutate: func(l *UsageLedger) {
				l.SourceCoverage.GatewayFailedCalls = CoverageMissing
			},
		},
		{
			name: "partial_embedding_coverage",
			mutate: func(l *UsageLedger) {
				l.SourceCoverage.EmbeddingLedger = CoveragePartial
			},
		},
		{
			name: "unpriced_model_refused",
			mutate: func(l *UsageLedger) {
				l.Records[0].Provider = "unknown-vendor"
				l.Records[0].RequestedModel = "mystery-model-99"
				l.Records[0].ServedModel = "mystery-model-99"
			},
		},
		{
			name: "failed_record_missing_error_class",
			mutate: func(l *UsageLedger) {
				for i := range l.Records {
					if l.Records[i].Status != StatusSucceeded {
						l.Records[i].ErrorClass = ""
					}
				}
			},
		},
		{
			name: "duplicate_record_id",
			mutate: func(l *UsageLedger) {
				l.Records = append(l.Records, l.Records[0])
			},
		},
		{
			name: "cached_exceeds_input",
			mutate: func(l *UsageLedger) {
				l.Records[2].CachedInput = l.Records[2].InputTokens + 1
			},
		},
		{
			name: "out_of_window_record",
			mutate: func(l *UsageLedger) {
				l.Records[0].OccurredAt = "2026-12-28T00:00:01Z"
			},
		},
		{
			name: "conflicting_shared_work_payload",
			mutate: func(l *UsageLedger) {
				for i := range l.Records {
					if l.Records[i].RecordID == "rec-shared-1-ref2" {
						l.Records[i].InputTokens = 99999
					}
				}
			},
		},
		{
			name: "missing_day_backlog_sample",
			mutate: func(l *UsageLedger) {
				l.BacklogSamples = l.BacklogSamples[:6]
			},
		},
		{
			name: "cross_provider_free_model_refused",
			mutate: func(l *UsageLedger) {
				l.Records[2].Provider = "bedrock"
				l.Records[2].RequestedModel = "iceman-contributor-free"
				l.Records[2].ServedModel = "iceman-contributor-free"
			},
		},
		{
			name: "succeeded_record_with_error_class_refused",
			mutate: func(l *UsageLedger) {
				l.Records[0].ErrorClass = "spurious"
			},
		},
		{
			name: "manifest_sha_mismatch",
			mutate: func(l *UsageLedger) {
				l.ManifestSHA256 = "deadbeef"
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := makeComplete7DayUsage(t, m)
			tc.mutate(&l)
			if _, err := AccountUsage(m, l, nil); err == nil {
				t.Fatalf("expected AccountUsage to refuse %s", tc.name)
			}
		})
	}

	// Mismatched labelsAudit manifest SHA must be refused.
	l := makeComplete7DayUsage(t, m)
	badAudit := &LabelAuditReport{
		Schema:         LabelAuditSchema,
		ManifestSHA256: "0000000000000000000000000000000000000000000000000000000000000000",
		SampleAdequate: true,
		Arms:           map[string]ArmLabelMetrics{"candidate": {ArmID: "candidate", DistinctIncidentsCovered: 1}},
	}
	if _, err := AccountUsage(m, l, badAudit); err == nil {
		t.Fatal("AccountUsage accepted labelsAudit from a different manifest")
	}
}

func TestKnownProductionSourceGapsNonEmptyAndCited(t *testing.T) {
	gaps := KnownProductionSourceGaps()
	if len(gaps) < 6 {
		t.Fatalf("expected at least 6 concrete production source gaps, got %d", len(gaps))
	}
	for _, g := range gaps {
		if g.ID == "" || g.Title == "" || len(g.CodeRefs) == 0 || g.MissingFact == "" || g.ImpactOnN0 == "" {
			t.Fatalf("incomplete gap record: %+v", g)
		}
	}
}
