package newsroomfreeze

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/embedder"
)

func makeComplete7DayUsage(t *testing.T, m Manifest) UsageLedger {
	t.Helper()
	start, err := time.Parse(time.RFC3339, m.WindowStart)
	if err != nil {
		t.Fatalf("parse window start: %v", err)
	}
	var records []UsageRecord
	var backlog []BacklogSample
	var monitoring []DayMonitoringStatus
	for day := 0; day < 7; day++ {
		dayAt := start.Add(time.Duration(day)*24*time.Hour + 3*time.Hour)
		monitoring = append(monitoring, DayMonitoringStatus{
			Day:    dayAt.UTC().Format("2006-01-02"),
			Status: MonitoringObserved,
		})
		backlog = append(backlog, BacklogSample{
			At:          dayAt.Format(time.RFC3339),
			QueueDepth:  day + 1,
			QueueWaitMS: int64((day + 1) * 150),
		})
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
				RequestedModel: "embeddinggemma-2",
				ServedModel:    "embeddinggemma-2",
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
		DecisionID:     "d3-beat",
		EditionID:      "ed-day-3",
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
		DecisionID:     "d3-beat",
		EditionID:      "ed-day-3",
	}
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
		DecisionID:     "d1-front",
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
		DayMonitoring:  monitoring,
		BacklogSamples: backlog,
		Records:        records,
	}
}

func makeVerifiedBlindInputs(t *testing.T, m Manifest, canon []byte, armID string) BlindLabelInputs {
	t.Helper()
	arms := []ArmEditionOutput{
		{
			ArmID: armID, EditionID: "ed-day-1",
			Items: []ArmStoryItem{
				{ItemKey: "k1", StoryID: "s1", PlacementRank: 1, IsLead: true, PrimarySection: "world", Title: "T1", Body: "B1", CitedCaptures: []string{"cap-d1-a"}},
				{ItemKey: "k2", StoryID: "s2", PlacementRank: 2, PrimarySection: "world", Title: "T2", Body: "B2", CitedCaptures: []string{"cap-d1-a"}},
			},
		},
	}
	pkt, key, comm, err := BuildBlindPacket(m, canon, arms, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("BuildBlindPacket: %v", err)
	}
	byKey := map[string]string{}
	for _, e := range key.Entries {
		byKey[e.ItemKey] = e.BlindItemID
	}
	var lbls []BlindLabel
	for _, ann := range []string{"ann-1", "ann-2"} {
		lbls = append(lbls,
			BlindLabel{BlindItemID: byKey["k1"], LabelerID: ann, IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			BlindLabel{BlindItemID: byKey["k2"], LabelerID: ann, IncidentID: "inc-2", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(false), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		)
	}
	sub := BlindLabelSubmission{
		PacketSHA256: pkt.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       m.Rubric,
		Labels:       lbls,
	}
	rcpt, err := SealBlindLabels(m, canon, pkt, comm, sub, "2026-12-28T11:00:00Z")
	if err != nil {
		t.Fatalf("SealBlindLabels: %v", err)
	}
	return BlindLabelInputs{Packet: pkt, Key: key, Commitment: comm, Receipt: rcpt, Submission: sub}
}

func TestAccountUsageFullCoverageSharedWorkOrderIndependentAndZeroPubDays(t *testing.T) {
	stream := makeValid7DayIntake(t)
	m, canon, err := FreezeIntake(stream)
	if err != nil {
		t.Fatalf("FreezeIntake failed: %v", err)
	}
	ledger := makeComplete7DayUsage(t, m)
	// Also test Blocker #10: record with IncidentID == "" and single ReferencedIncidents -> Direct* on inc-2,
	// and record with ReferencedIncidents: [""] -> Unattributed*!
	ledger.Records = append(ledger.Records,
		UsageRecord{
			RecordID: "rec-refonly-inc2", ArmID: "candidate", OccurredAt: "2026-12-20T08:00:00Z",
			Stage: StageWriting, Provider: "bedrock", RequestedModel: "us.anthropic.claude-haiku-5-5",
			ServedModel: "us.anthropic.claude-haiku-5-5", Status: StatusSucceeded, Attempt: 1,
			InputTokens: 1000, OutputTokens: 100, LatencyMS: 300,
			ReferencedIncidents: []string{"inc-2"},
		},
		UsageRecord{
			RecordID: "rec-blank-ref", ArmID: "candidate", OccurredAt: "2026-12-20T08:05:00Z",
			Stage: StageOverhead, Provider: "bedrock", RequestedModel: "us.anthropic.claude-haiku-5-5",
			ServedModel: "us.anthropic.claude-haiku-5-5", Status: StatusSucceeded, Attempt: 1,
			InputTokens: 500, OutputTokens: 50, LatencyMS: 100,
			ReferencedIncidents: []string{"  "},
		},
	)

	blindIn := makeVerifiedBlindInputs(t, m, canon, "candidate")

	report, err := AccountUsage(m, canon, ledger, &blindIn)
	if err != nil {
		t.Fatalf("AccountUsage failed: %v", err)
	}
	// Single acceptance boundary rule: offline AccountUsage alone MUST NEVER assert AcceptanceEligible=true!
	if report.Schema != UsageReportSchema || report.AcceptanceEligible || report.NonAcceptanceReason == "" || report.CommitmentSHA256 == "" || report.LabelReceiptSHA256 == "" || report.LabelAuditSHA256 == "" {
		t.Fatalf("offline AccountUsage must withhold AcceptanceEligible (got eligible=%v reason=%q): %+v", report.AcceptanceEligible, report.NonAcceptanceReason, report)
	}
	// DeepSeek #5: AccountUsage MUST refuse nil blindInputs; AccountUsageDiagnostic explicitly marks non-acceptance!
	if _, err := AccountUsage(m, canon, ledger, nil); err == nil {
		t.Fatal("AccountUsage accepted nil blindInputs instead of refusing missing denominator")
	}
	diag, err := AccountUsageDiagnostic(m, canon, ledger)
	if err != nil {
		t.Fatalf("AccountUsageDiagnostic failed: %v", err)
	}
	if diag.Schema != UsageDiagnosticSchema || diag.AcceptanceEligible || diag.NonAcceptanceReason == "" || diag.PerCorrectlyCoveredIncident != nil {
		t.Fatalf("unexpected diagnostic usage report: %+v", diag)
	}
	// Nearest-rank p95 on 7 queue waits (150..1050) must return 1050 (index 6), not floor 900.
	if report.PerCorrectlyCoveredIncident.QueueWaitP95MS != 1050 {
		t.Fatalf("nearest-rank QueueWaitP95MS = %d, want 1050", report.PerCorrectlyCoveredIncident.QueueWaitP95MS)
	}
	// DeepSeek #7 regression: PerCorrectlyCoveredIncident and IncidentUsage MUST carry latency & backlog!
	if report.PerCorrectlyCoveredIncident == nil ||
		report.PerCorrectlyCoveredIncident.DistinctCorrectlyCoveredIncidents != 2 ||
		report.PerCorrectlyCoveredIncident.TotalLatencyMS <= 0 ||
		report.PerCorrectlyCoveredIncident.CallLatencyP95MS <= 0 ||
		report.PerCorrectlyCoveredIncident.MaxBacklogDepth != 7 {
		t.Fatalf("missing latency/backlog in PerCorrectlyCoveredIncident: %+v", report.PerCorrectlyCoveredIncident)
	}
	for _, inc := range report.PerIncident {
		if inc.DirectCalls > 0 && inc.DirectLatencyTotalMS <= 0 {
			t.Fatalf("missing per-incident latency for %s: %+v", inc.IncidentID, inc)
		}
	}
	if len(report.Days) != 7 {
		t.Fatalf("days = %d, want 7", len(report.Days))
	}
	day3 := report.Days[2]
	if day3.Day != "2026-12-22" || day3.FailedCalls != 1 || day3.RetryCalls != 1 || day3.Calls != 5 || day3.MaxBacklogDepth != 3 {
		t.Fatalf("unexpected day 3 zero-pub overhead: %+v", day3)
	}
	if report.Totals.Calls != 29 || report.Totals.SharedWorkDeduplicated != 1 {
		t.Fatalf("totals calls=%d dedup=%d, want 29/1", report.Totals.Calls, report.Totals.SharedWorkDeduplicated)
	}
	if len(report.SharedWork) != 1 || report.SharedWork[0].SharedWorkID != "inv-arena-timeline" {
		t.Fatalf("unexpected SharedWork: %+v", report.SharedWork)
	}

	// Conservation law: sum(Direct) + sum(SharedWork) + Unattributed == Totals!
	var sumCalls int
	var sumTokens int64
	var sumSpend float64
	for _, inc := range report.PerIncident {
		sumCalls += inc.DirectCalls
		sumTokens += inc.DirectTokens
		sumSpend += inc.DirectSpendUSD
	}
	for _, sw := range report.SharedWork {
		sumCalls += sw.Calls
		sumTokens += sw.TotalTokens
		sumSpend += sw.SpendUSD
	}
	sumCalls += report.Totals.UnattributedCalls
	sumTokens += report.Totals.UnattributedTokens
	sumSpend += report.Totals.UnattributedSpendUSD
	if sumCalls != report.Totals.Calls || sumTokens != report.Totals.TotalTokens || math.Abs(sumSpend-report.Totals.SpendUSD) > 1e-12 {
		t.Fatalf("accounting conservation failed: sum=(%d,%d,%.12f) vs totals=(%d,%d,%.12f)",
			sumCalls, sumTokens, sumSpend, report.Totals.Calls, report.Totals.TotalTokens, report.Totals.SpendUSD)
	}

	// Blocker #10 regression: swapping the order of the two shared_work records must yield
	// BYTE-IDENTICAL UsageReport!
	swapped := ledger
	swapped.Records = append([]UsageRecord(nil), ledger.Records...)
	var idxA, idxB int
	for i, r := range swapped.Records {
		if r.RecordID == "rec-shared-1" {
			idxA = i
		}
		if r.RecordID == "rec-shared-1-ref2" {
			idxB = i
		}
	}
	swapped.Records[idxA], swapped.Records[idxB] = swapped.Records[idxB], swapped.Records[idxA]
	repSwapped, err := AccountUsage(m, canon, swapped, &blindIn)
	if err != nil {
		t.Fatalf("AccountUsage(swapped) failed: %v", err)
	}
	b1, _ := json.Marshal(report)
	b2, _ := json.Marshal(repSwapped)
	if string(b1) != string(b2) {
		t.Fatalf("UsageReport changed when shared_work records were reordered:\n%s\nvs\n%s", b1, b2)
	}
}

func TestAccountUsageRefusesIncompleteTamperedOrForgedInputs(t *testing.T) {
	stream := makeValid7DayIntake(t)
	m, canon, err := FreezeIntake(stream)
	if err != nil {
		t.Fatalf("FreezeIntake failed: %v", err)
	}

	// Blocker #2 regression: tampering manifest cost schedule to $0 without updating digest MUST fail!
	tamperedM := m
	tamperedEntries := append([]PriceEntry(nil), m.CostSchedule.Entries...)
	for i := range tamperedEntries {
		tamperedEntries[i].InputPerMillion = 0
		tamperedEntries[i].OutputPerMillion = 0
	}
	tamperedM.CostSchedule.Entries = tamperedEntries
	validBlind := makeVerifiedBlindInputs(t, m, canon, "candidate")
	if _, err := AccountUsage(tamperedM, canon, makeComplete7DayUsage(t, m), &validBlind); err == nil {
		t.Fatal("AccountUsage accepted tampered $0 CostSchedule in manifest")
	}

	// DeepSeek #3 & exact-provider regression: active catalog models with approved
	// EXACT-PROVIDER llmcost rows price cleanly; local embedder uses actual
	// internal/embedder served name "embeddinggemma-2" & full ModelHash;
	// unresolved active catalog models (including cross-provider-only models
	// opencode-go/deepseek-v4.1-flash and chatgpt/gpt-6-luna plus unpriced models
	// like opencode-go/step-5-preview-free) are explicitly listed in
	// UnresolvedActiveModels with zero invented rates and fail closed on PriceRecord!
	sched := DefaultAuthorizedCostSchedule()
	for _, tc := range []struct {
		provider string
		model    string
		wantZero bool
	}{
		{"bedrock", "us.anthropic.claude-sonnet-4-6", false},
		{"bedrock", "us.anthropic.claude-opus-4-6-v1", false},
		{"bedrock", "us.anthropic.claude-haiku-4-5-20251001-v1:0", false},
		{"river", "deepseek-ai/DeepSeek-V4.1-Flash-1017", false},
		{"synthetic", "hf:deepseek-ai/DeepSeek-V4.1-Flash-1017", false},
		{"openrouter", "nvidia/nemotron-3.5-super-vl:free", true},
		{"local", "embeddinggemma-2", true},
		{"local", "embeddinggemma-2-Q8_0.gguf", true},
		{"local", embedder.ModelHash, true},
	} {
		usd, ok, err := PriceRecord(sched, UsageRecord{
			RecordID: "cat-" + tc.model, Provider: tc.provider,
			RequestedModel: tc.model, ServedModel: tc.model,
			InputTokens: 10000, OutputTokens: 1000,
		})
		if err != nil || !ok {
			t.Fatalf("DefaultAuthorizedCostSchedule failed to price exact-provider model %s/%s: ok=%v err=%v", tc.provider, tc.model, ok, err)
		}
		if tc.wantZero && usd != 0 {
			t.Fatalf("%s/%s spend = %v, want 0", tc.provider, tc.model, usd)
		}
		if !tc.wantZero && usd <= 0 {
			t.Fatalf("%s/%s spend = %v, want > 0", tc.provider, tc.model, usd)
		}
	}
	// Fabricated old name local/embeddinggemma-300m MUST NOT exist in DefaultAuthorizedCostSchedule!
	if _, ok, _ := PriceRecord(sched, UsageRecord{
		RecordID: "old-emb", Provider: "local",
		RequestedModel: "embeddinggemma-300m", ServedModel: "embeddinggemma-300m",
		InputTokens: 100,
	}); ok {
		t.Fatal("DefaultAuthorizedCostSchedule still contains wrong model name embeddinggemma-300m")
	}
	// Unresolved active catalog models (incl. step-5-preview-free and cross-provider-only
	// opencode-go/deepseek-v4.1-flash & chatgpt/gpt-6-luna) MUST be explicitly inventoried
	// and MUST fail closed (zero cross-provider borrowing, zero invented rates).
	wantUnresolved := map[string]bool{
		"opencode-go/step-5-preview-free": false,
		"opencode-go/deepseek-v4.1-flash": false,
		"chatgpt/gpt-6-luna":              false,
	}
	for _, u := range sched.UnresolvedActiveModels {
		key := u.Provider + "/" + u.ModelID
		if _, wanted := wantUnresolved[key]; wanted {
			wantUnresolved[key] = true
		}
		if _, ok, _ := PriceRecord(sched, UsageRecord{
			RecordID: "unres-" + u.ModelID, Provider: u.Provider,
			RequestedModel: u.ModelID, ServedModel: u.ModelID,
			InputTokens: 1000, OutputTokens: 100,
		}); ok {
			t.Fatalf("unresolved active catalog model %s unexpectedly priced", key)
		}
	}
	for key, found := range wantUnresolved {
		if !found {
			t.Fatalf("UnresolvedActiveModels missing %s: %+v", key, sched.UnresolvedActiveModels)
		}
	}

	// Blocker #3 / DeepSeek #5 regression: AccountUsage reconstructs directly from BlindLabelInputs
	// and refuses tampered packet/key/unresolved disputes or mismatched manifest!
	validLedger := makeComplete7DayUsage(t, m)
	badBlind := validBlind
	badBlind.Submission.Rubric.MinInformativeSample = 999
	if _, err := AccountUsage(m, canon, validLedger, &badBlind); err == nil {
		t.Fatal("AccountUsage accepted altered submission rubric in BlindLabelInputs")
	}
	// Also VerifyLabelAuditReport refuses forged/tampered reports!
	validAudit, err := AuditBlindLabels(m, canon, validBlind.Packet, validBlind.Key, validBlind.Commitment, validBlind.Receipt, validBlind.Submission)
	if err != nil {
		t.Fatalf("AuditBlindLabels: %v", err)
	}
	for _, bad := range []struct {
		name   string
		mutate func(*LabelAuditReport)
	}{
		{"empty_manifest_sha", func(r *LabelAuditReport) { r.ManifestSHA256 = "" }},
		{"wrong_schema", func(r *LabelAuditReport) { r.Schema = "wrong" }},
		{"wrong_scope", func(r *LabelAuditReport) { r.Scope.ComputerID = "other" }},
		{"unresolved_disputes_nonzero", func(r *LabelAuditReport) { r.UnresolvedDisputes = 1 }},
		{"tampered_denominator_digest_mismatch", func(r *LabelAuditReport) {
			am := r.Arms["candidate"]
			am.DistinctCorrectlyCoveredIncidents = 999
			r.Arms["candidate"] = am
		}},
	} {
		t.Run("labels_audit_"+bad.name, func(t *testing.T) {
			cp := validAudit
			cp.Arms = map[string]ArmLabelMetrics{"candidate": validAudit.Arms["candidate"]}
			bad.mutate(&cp)
			if err := VerifyLabelAuditReport(cp, m); err == nil {
				t.Fatalf("VerifyLabelAuditReport accepted forged report (%s)", bad.name)
			}
		})
	}

	// Secondary #4 regression: :free override must NOT price as free if cache_write rate > 0.
	badFreeSchedule := CostSchedule{
		ScheduleID: "bad-free",
		Entries: []PriceEntry{{
			Provider: "openrouter", Model: "tricky:free",
			InputPerMillion: 0, OutputPerMillion: 0, CachedInputPerMillion: 0, CacheWrite5mPerMillion: 1.5,
		}},
	}
	_, found, err := PriceRecord(badFreeSchedule, UsageRecord{
		RecordID: "r1", Provider: "openrouter", RequestedModel: "tricky:free", ServedModel: "tricky-paid-2026",
		InputTokens: 1000, OutputTokens: 100,
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if found {
		t.Fatal("PriceRecord treated :free entry with non-zero CacheWrite5mPerMillion as free override")
	}

	cases := []struct {
		name   string
		mutate func(*UsageLedger)
	}{
		{name: "missing_production_source_coverage", mutate: func(l *UsageLedger) { l.SourceCoverage.GatewayFailedCalls = CoverageMissing }},
		{name: "partial_embedding_coverage", mutate: func(l *UsageLedger) { l.SourceCoverage.EmbeddingLedger = CoveragePartial }},
		{name: "unpriced_model_refused", mutate: func(l *UsageLedger) {
			l.Records[0].Provider = "unknown-vendor"
			l.Records[0].RequestedModel = "mystery-model-99"
			l.Records[0].ServedModel = "mystery-model-99"
		}},
		{name: "failed_record_missing_error_class", mutate: func(l *UsageLedger) {
			for i := range l.Records {
				if l.Records[i].Status != StatusSucceeded {
					l.Records[i].ErrorClass = ""
				}
			}
		}},
		{name: "duplicate_record_id", mutate: func(l *UsageLedger) { l.Records = append(l.Records, l.Records[0]) }},
		{name: "cached_exceeds_input", mutate: func(l *UsageLedger) { l.Records[2].CachedInput = l.Records[2].InputTokens + 1 }},
		{name: "out_of_window_record", mutate: func(l *UsageLedger) { l.Records[0].OccurredAt = "2026-12-28T00:00:01Z" }},
		{name: "conflicting_shared_work_payload", mutate: func(l *UsageLedger) {
			for i := range l.Records {
				if l.Records[i].RecordID == "rec-shared-1-ref2" {
					l.Records[i].InputTokens = 99999
				}
			}
		}},
		{name: "conflicting_shared_work_edition_id", mutate: func(l *UsageLedger) {
			for i := range l.Records {
				if l.Records[i].RecordID == "rec-shared-1-ref2" {
					l.Records[i].EditionID = "ed-day-2"
				}
			}
		}},
		{name: "multi_incident_without_shared_work_id_refused", mutate: func(l *UsageLedger) {
			l.Records = append(l.Records, UsageRecord{
				RecordID: "rec-multi-no-sw", ArmID: "candidate", OccurredAt: "2026-12-20T09:00:00Z",
				Stage: StageResearchWork, Provider: "bedrock", RequestedModel: "us.anthropic.claude-haiku-5-5",
				ServedModel: "us.anthropic.claude-haiku-5-5", Status: StatusSucceeded, Attempt: 1,
				InputTokens: 100, OutputTokens: 10, LatencyMS: 50,
				ReferencedIncidents: []string{"inc-1", "inc-2"},
			})
		}},
		{name: "missing_day_backlog_sample", mutate: func(l *UsageLedger) { l.BacklogSamples = l.BacklogSamples[:6] }},
		{name: "missing_day_usage_monitoring", mutate: func(l *UsageLedger) { l.DayMonitoring[2].Status = MonitoringMissing }},
		{name: "succeeded_zero_tokens_refused", mutate: func(l *UsageLedger) {
			l.Records[0].InputTokens = 0
			l.Records[0].OutputTokens = 0
		}},
		{name: "cross_provider_free_model_refused", mutate: func(l *UsageLedger) {
			l.Records[2].Provider = "bedrock"
			l.Records[2].RequestedModel = "iceman-contributor-free"
			l.Records[2].ServedModel = "iceman-contributor-free"
		}},
		{name: "succeeded_record_with_error_class_refused", mutate: func(l *UsageLedger) { l.Records[0].ErrorClass = "spurious" }},
		{name: "manifest_sha_mismatch", mutate: func(l *UsageLedger) { l.ManifestSHA256 = "deadbeef" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := makeComplete7DayUsage(t, m)
			tc.mutate(&l)
			if _, err := AccountUsage(m, canon, l, &validBlind); err == nil {
				t.Fatalf("expected AccountUsage to refuse %s", tc.name)
			}
		})
	}
}

func TestKnownProductionSourceGapsNonEmptyAndCited(t *testing.T) {
	gaps := KnownProductionSourceGaps()
	if len(gaps) < 9 {
		t.Fatalf("expected at least 9 concrete production source gaps (incl. GAP-N0-8 and GAP-N0-9), got %d", len(gaps))
	}
	foundUnpricedGap := false
	foundCustodyGap := false
	for _, g := range gaps {
		if g.ID == "" || g.Title == "" || len(g.CodeRefs) == 0 || g.MissingFact == "" || g.ImpactOnN0 == "" {
			t.Fatalf("incomplete gap record: %+v", g)
		}
		if g.ID == "GAP-N0-8-UNPRICED-ACTIVE-CATALOG-MODELS" {
			foundUnpricedGap = true
		}
		if g.ID == "GAP-N0-9-EXTERNAL-CUSTODY-ANCHOR-AUTHORITY" {
			foundCustodyGap = true
		}
	}
	if !foundUnpricedGap || !foundCustodyGap {
		t.Fatalf("KnownProductionSourceGaps missing GAP-N0-8 (%v) or GAP-N0-9 (%v)", foundUnpricedGap, foundCustodyGap)
	}
}

func TestBlocker2And3UsageEditionAndBlindBinding(t *testing.T) {
	stream := makeValid7DayIntake(t)
	m, canon, err := FreezeIntake(stream)
	if err != nil {
		t.Fatalf("FreezeIntake: %v", err)
	}
	validBlind := makeVerifiedBlindInputs(t, m, canon, "candidate")

	// Unknown EditionID in UsageRecord MUST be refused by AccountUsage.
	lBadEd := makeComplete7DayUsage(t, m)
	lBadEd.Records[0].EditionID = "ed-unknown-99"
	if _, err := AccountUsage(m, canon, lBadEd, &validBlind); err == nil {
		t.Fatal("AccountUsage accepted unknown EditionID")
	}

	// Untagged beat_decision record (missing DecisionID or EditionID) MUST be refused by AccountUsage.
	lUntaggedBeat := makeComplete7DayUsage(t, m)
	for i := range lUntaggedBeat.Records {
		if lUntaggedBeat.Records[i].Stage == StageBeatDecision {
			lUntaggedBeat.Records[i].DecisionID = ""
			lUntaggedBeat.Records[i].EditionID = ""
		}
	}
	if _, err := AccountUsage(m, canon, lUntaggedBeat, &validBlind); err == nil {
		t.Fatal("AccountUsage accepted untagged beat_decision record missing DecisionID/EditionID")
	}

	// Blocker #2 via AccountUsage: forged BlindLabelInputs with future citation MUST fail AccountUsage.
	forgedBlind := validBlind
	forgedBlind.Packet.Items = append([]BlindItem(nil), validBlind.Packet.Items...)
	forgedBlind.Packet.Items[0].CitedCaptures = []string{"cap-d7-a"}
	forgedBlind.Packet.PacketSHA256 = ""
	pRaw, _ := json.Marshal(forgedBlind.Packet)
	forgedBlind.Packet.PacketSHA256 = sha256Hex(pRaw)
	forgedBlind.Key.PacketSHA256 = forgedBlind.Packet.PacketSHA256
	forgedBlind.Key.KeySHA256 = ""
	kRaw, _ := json.Marshal(forgedBlind.Key)
	forgedBlind.Key.KeySHA256 = sha256Hex(kRaw)
	forgedBlind.Commitment.PacketSHA256 = forgedBlind.Packet.PacketSHA256
	forgedBlind.Commitment.KeySHA256 = forgedBlind.Key.KeySHA256
	forgedBlind.Commitment.CommitmentSHA256 = ""
	cRaw, _ := json.Marshal(forgedBlind.Commitment)
	forgedBlind.Commitment.CommitmentSHA256 = sha256Hex(cRaw)
	forgedBlind.Submission.PacketSHA256 = forgedBlind.Packet.PacketSHA256
	subSHA, _ := ComputeBlindSubmissionSHA256(forgedBlind.Submission, true)
	forgedBlind.Receipt.PacketSHA256 = forgedBlind.Packet.PacketSHA256
	forgedBlind.Receipt.KeySHA256 = forgedBlind.Key.KeySHA256
	forgedBlind.Receipt.CommitmentSHA256 = forgedBlind.Commitment.CommitmentSHA256
	forgedBlind.Receipt.SubmissionSHA256 = subSHA
	forgedBlind.Receipt.ReceiptSHA256 = ""
	rRaw, _ := json.Marshal(forgedBlind.Receipt)
	forgedBlind.Receipt.ReceiptSHA256 = sha256Hex(rRaw)
	if _, err := AccountUsage(m, canon, makeComplete7DayUsage(t, m), &forgedBlind); err == nil {
		t.Fatal("AccountUsage accepted forged BlindLabelInputs with future citation")
	}
}
