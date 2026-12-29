package newsroomfreeze

import (
	"fmt"
	"sort"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/llmcost"
)

var allStages = []string{
	StageCaptureMatching,
	StageBeatDecision,
	StageFrontDecision,
	StageResearchWork,
	StageWriting,
	StageScoring,
	StageEmbedding,
	StageOverhead,
}

var validStages = map[string]bool{
	StageCaptureMatching: true,
	StageBeatDecision:    true,
	StageFrontDecision:   true,
	StageResearchWork:    true,
	StageWriting:         true,
	StageScoring:         true,
	StageEmbedding:       true,
	StageOverhead:        true,
}

var validStatuses = map[string]bool{
	StatusSucceeded:   true,
	StatusFailed:      true,
	StatusTimedOut:    true,
	StatusRateLimited: true,
	StatusCancelled:   true,
	StatusRefused:     true,
}

// AllCompleteSourceCoverage returns a SourceCoverage marking every required
// telemetry source as complete (for complete fixtures or once production
// exporters populate all seven sources).
func AllCompleteSourceCoverage() SourceCoverage {
	return SourceCoverage{
		CaptureAvailability: CoverageComplete,
		GatewayServedCalls:  CoverageComplete,
		GatewayFailedCalls:  CoverageComplete,
		JevReceiptsAndFails: CoverageComplete,
		EmbeddingLedger:     CoverageComplete,
		GuestTapeUsage:      CoverageComplete,
		EditionBacklog:      CoverageComplete,
	}
}

// DefaultAuthorizedCostSchedule snapshots comparable authorized rates from
// internal/llmcost plus explicit $0.00 local host embedding compute so every
// authorized Choir model is priced consistently and unpriced models fail closed.
func DefaultAuthorizedCostSchedule() CostSchedule {
	specs := []struct {
		provider string
		model    string
		basis    string
	}{
		{"bedrock", "us.anthropic.claude-haiku-5-5", "llmcost_authorized_list_rate"},
		{"bedrock", "global.anthropic.claude-haiku-5-5", "llmcost_authorized_list_rate"},
		{"bedrock", "claude-haiku-4.5", "llmcost_authorized_list_rate"},
		{"bedrock", "claude-sonnet-4.6", "llmcost_authorized_list_rate"},
		{"bedrock", "claude-opus-4.6", "llmcost_authorized_list_rate"},
		{"deepseek", "deepseek-v4.1-flash", "llmcost_authorized_list_rate"},
		{"river", "deepseek-v4.1-flash", "llmcost_authorized_list_rate"},
		{"synthetic", "deepseek-v4.1-flash-1017", "llmcost_authorized_list_rate"},
		{"synthetic", "inkling-2-mini", "llmcost_authorized_list_rate"},
		{"typesafe", "jev-1.13", "llmcost_authorized_list_rate"},
		{"typesafe", "jev-1.14", "llmcost_authorized_list_rate"},
		{"typesafe", "jev-latest", "llmcost_authorized_list_rate"},
		{"opencode-go", "iceman-contributor-free", "llmcost_authorized_free_tier"},
		{"opencode-go", "cat-jam-free", "llmcost_authorized_free_tier"},
		{"opencode-go", "longcat-2.5-preview-free", "llmcost_authorized_free_tier"},
		{"opencode-go", "step-5-preview-free", "llmcost_authorized_free_tier"},
		{"openrouter", "intellect-4:free", "llmcost_authorized_free_tier"},
		{"openrouter", "flint-latest:free", "llmcost_authorized_free_tier"},
		{"openrouter", "flint-v1.1", "llmcost_authorized_free_tier"},
	}

	entries := make([]PriceEntry, 0, len(specs)+1)
	for _, s := range specs {
		p, ok := llmcost.LookupProviderPricing(s.provider, s.model)
		if !ok {
			continue
		}
		entries = append(entries, PriceEntry{
			Provider:               s.provider,
			Model:                  s.model,
			InputPerMillion:        p.InputPerMillion,
			CachedInputPerMillion:  p.CachedInputPerMillion,
			CacheWrite5mPerMillion: p.CacheWrite5mPerMillion,
			CacheWrite1hPerMillion: p.CacheWrite1hPerMillion,
			OutputPerMillion:       p.OutputPerMillion,
			BillingBasis:           s.basis,
		})
	}
	entries = append(entries, PriceEntry{
		Provider:     "local",
		Model:        "embeddinggemma-300m",
		BillingBasis: "local_host_compute_zero_api_usd",
	})
	norm, err := normalizeCostSchedule(CostSchedule{
		ScheduleID: "choir-authorized-llmcost-v1",
		Entries:    entries,
	})
	if err != nil {
		panic(err)
	}
	return norm
}

func lookupScheduleEntry(cs CostSchedule, provider, model string) (PriceEntry, bool) {
	prov := strings.ToLower(strings.TrimSpace(provider))
	mod := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(mod, "/"); i >= 0 {
		mod = mod[i+1:]
	}
	if mod == "" {
		return PriceEntry{}, false
	}

	matchIn := func(entries []PriceEntry) (PriceEntry, bool) {
		for _, e := range entries {
			if e.Model == mod {
				return e, true
			}
		}
		var best PriceEntry
		bestLen := -1
		for _, e := range entries {
			if strings.HasPrefix(mod, e.Model) && len(e.Model) > bestLen {
				best = e
				bestLen = len(e.Model)
			}
		}
		if bestLen >= 0 {
			return best, true
		}
		return PriceEntry{}, false
	}

	var own []PriceEntry
	for _, e := range cs.Entries {
		if e.Provider == prov {
			own = append(own, e)
		}
	}
	return matchIn(own)
}

// PriceRecord computes the comparable authorized USD cost of one UsageRecord
// using the frozen CostSchedule and llmcost.ServedPricingModel free-suffix
// semantics. Returns found=false if the model is absent from the schedule.
func PriceRecord(cs CostSchedule, rec UsageRecord) (float64, bool, error) {
	if rec.InputTokens < 0 || rec.CachedInput < 0 || rec.CacheWrite5mTokens < 0 || rec.CacheWrite1hTokens < 0 || rec.OutputTokens < 0 {
		return 0, false, fmt.Errorf("usage record %q has negative token counts", rec.RecordID)
	}
	if rec.CachedInput+rec.CacheWrite5mTokens+rec.CacheWrite1hTokens > rec.InputTokens {
		return 0, false, fmt.Errorf("usage record %q cached+cache_write tokens exceed input_tokens", rec.RecordID)
	}

	req := strings.TrimSpace(rec.RequestedModel)
	served := strings.TrimSpace(rec.ServedModel)
	modelToPrice := served
	reqLow := strings.ToLower(req)
	if strings.HasSuffix(reqLow, ":free") || strings.HasSuffix(reqLow, "-free") {
		if e, ok := lookupScheduleEntry(cs, rec.Provider, req); ok && e.InputPerMillion == 0 && e.OutputPerMillion == 0 && e.CachedInputPerMillion == 0 {
			modelToPrice = req
		}
	}
	if modelToPrice == "" {
		modelToPrice = req
	}
	entry, ok := lookupScheduleEntry(cs, rec.Provider, modelToPrice)
	if !ok {
		return 0, false, nil
	}

	cachedRate := entry.CachedInputPerMillion
	if cachedRate == 0 {
		cachedRate = entry.InputPerMillion
	}
	w5mRate := entry.CacheWrite5mPerMillion
	if w5mRate == 0 {
		w5mRate = entry.InputPerMillion
	}
	w1hRate := entry.CacheWrite1hPerMillion
	if w1hRate == 0 {
		w1hRate = entry.InputPerMillion
	}
	uncached := rec.InputTokens - rec.CachedInput - rec.CacheWrite5mTokens - rec.CacheWrite1hTokens
	usd := float64(uncached)*entry.InputPerMillion/1_000_000 +
		float64(rec.CachedInput)*cachedRate/1_000_000 +
		float64(rec.CacheWrite5mTokens)*w5mRate/1_000_000 +
		float64(rec.CacheWrite1hTokens)*w1hRate/1_000_000 +
		float64(rec.OutputTokens)*entry.OutputPerMillion/1_000_000
	return usd, true, nil
}

// ValidateSourceCoverage refuses any ledger whose declared telemetry coverage
// is incomplete, naming every missing or partial production source.
func ValidateSourceCoverage(cov SourceCoverage) error {
	checks := []struct {
		name  string
		state string
	}{
		{"capture_availability", cov.CaptureAvailability},
		{"gateway_served_calls", cov.GatewayServedCalls},
		{"gateway_failed_calls", cov.GatewayFailedCalls},
		{"jev_receipts_and_fails", cov.JevReceiptsAndFails},
		{"embedding_ledger", cov.EmbeddingLedger},
		{"guest_tape_usage", cov.GuestTapeUsage},
		{"edition_backlog", cov.EditionBacklog},
	}
	var bad []string
	for _, c := range checks {
		if c.state != CoverageComplete {
			st := c.state
			if st == "" {
				st = "unspecified"
			}
			bad = append(bad, fmt.Sprintf("%s=%s", c.name, st))
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("incomplete usage telemetry coverage: %s", strings.Join(bad, ", "))
	}
	return nil
}

func percentileInt64(vals []int64, pct float64) int64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]int64(nil), vals...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	idx := int(float64(len(cp)-1) * pct)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return cp[idx]
}

func sharedWorkEquivalent(a, b UsageRecord) bool {
	return a.Stage == b.Stage &&
		a.Provider == b.Provider &&
		a.RequestedModel == b.RequestedModel &&
		a.ServedModel == b.ServedModel &&
		a.Status == b.Status &&
		a.Attempt == b.Attempt &&
		a.ErrorClass == b.ErrorClass &&
		a.InputTokens == b.InputTokens &&
		a.CachedInput == b.CachedInput &&
		a.CacheWrite5mTokens == b.CacheWrite5mTokens &&
		a.CacheWrite1hTokens == b.CacheWrite1hTokens &&
		a.OutputTokens == b.OutputTokens &&
		a.LatencyMS == b.LatencyMS &&
		a.OccurredAt == b.OccurredAt
}

// AccountUsage validates full cost, retry, failure, latency, and backlog
// coverage for one arm against a frozen Manifest, deduplicating shared work
// once, preserving zero-publication day overhead, and refusing incomplete or
// unpriced evidence.
func AccountUsage(manifest Manifest, ledger UsageLedger, labelsAudit *LabelAuditReport) (UsageReport, error) {
	if manifest.Schema != ManifestSchema || !isValidHexSHA(manifest.ManifestSHA256, 64) {
		return UsageReport{}, fmt.Errorf("invalid manifest for usage accounting")
	}
	if ledger.Schema != UsageLedgerSchema {
		return UsageReport{}, fmt.Errorf("usage ledger schema = %q, want %q", ledger.Schema, UsageLedgerSchema)
	}
	if ledger.ManifestSHA256 != manifest.ManifestSHA256 {
		return UsageReport{}, fmt.Errorf("usage ledger manifest_sha256 %q does not match manifest %q", ledger.ManifestSHA256, manifest.ManifestSHA256)
	}
	armID := strings.TrimSpace(ledger.ArmID)
	if armID == "" {
		return UsageReport{}, fmt.Errorf("usage ledger arm_id is required")
	}
	if err := ValidateSourceCoverage(ledger.SourceCoverage); err != nil {
		return UsageReport{}, err
	}

	winStart, err := parseStrictTime(manifest.WindowStart)
	if err != nil {
		return UsageReport{}, fmt.Errorf("manifest window_start: %w", err)
	}
	winEnd, err := parseStrictTime(manifest.WindowEnd)
	if err != nil {
		return UsageReport{}, fmt.Errorf("manifest window_end: %w", err)
	}
	days, err := windowUTCDays(winStart, winEnd, manifest.WindowClass == WindowHoldout7D)
	if err != nil {
		return UsageReport{}, err
	}

	type dayAccum struct {
		usage        DayUsage
		latencies    []int64
		queueWaits   []int64
		stageAccums  map[string]*StageUsage
		stageLatency map[string][]int64
	}
	dayMap := make(map[string]*dayAccum, len(days))
	for _, d := range days {
		stages := make(map[string]*StageUsage, len(allStages))
		sLat := make(map[string][]int64, len(allStages))
		for _, st := range allStages {
			stages[st] = &StageUsage{Stage: st}
		}
		dayMap[d] = &dayAccum{
			usage:        DayUsage{Day: d, ByStage: make(map[string]StageUsage, len(allStages))},
			stageAccums:  stages,
			stageLatency: sLat,
		}
	}

	for i, bs := range ledger.BacklogSamples {
		at, err := parseStrictTime(bs.At)
		if err != nil {
			return UsageReport{}, fmt.Errorf("backlog sample %d at: %w", i, err)
		}
		if at.Before(winStart) || at.After(winEnd) || (manifest.WindowClass == WindowHoldout7D && !at.Before(winEnd)) {
			return UsageReport{}, fmt.Errorf("backlog sample %d timestamp %s outside window", i, canonicalTime(at))
		}
		if bs.QueueDepth < 0 || bs.QueueWaitMS < 0 {
			return UsageReport{}, fmt.Errorf("backlog sample %d has negative depth or wait", i)
		}
		dayKey := at.UTC().Format("2006-01-02")
		da := dayMap[dayKey]
		if da == nil {
			return UsageReport{}, fmt.Errorf("backlog sample %d day %s not in window", i, dayKey)
		}
		da.usage.BacklogSampleCount++
		if bs.QueueDepth > da.usage.MaxBacklogDepth {
			da.usage.MaxBacklogDepth = bs.QueueDepth
		}
		da.queueWaits = append(da.queueWaits, bs.QueueWaitMS)
	}
	for _, d := range days {
		if dayMap[d].usage.BacklogSampleCount == 0 {
			return UsageReport{}, fmt.Errorf("incomplete backlog coverage: day %s has zero backlog samples", d)
		}
	}

	seenRecordID := map[string]bool{}
	seenShared := map[string]UsageRecord{}
	sharedPrimaryIncident := map[string]string{}
	incidentAccums := map[string]*IncidentUsage{}
	incidentSharedSeen := map[string]map[string]bool{}

	ensureIncident := func(incID string) *IncidentUsage {
		if incID == "" {
			return nil
		}
		ia := incidentAccums[incID]
		if ia == nil {
			ia = &IncidentUsage{IncidentID: incID}
			incidentAccums[incID] = ia
			incidentSharedSeen[incID] = map[string]bool{}
		}
		return ia
	}

	totalStages := make(map[string]*StageUsage, len(allStages))
	totalStageLats := make(map[string][]int64, len(allStages))
	for _, st := range allStages {
		totalStages[st] = &StageUsage{Stage: st}
	}
	var allLatencies []int64
	var totals UsageTotals

	for i, rec := range ledger.Records {
		if strings.TrimSpace(rec.RecordID) == "" {
			return UsageReport{}, fmt.Errorf("usage record %d: missing record_id", i)
		}
		if seenRecordID[rec.RecordID] {
			return UsageReport{}, fmt.Errorf("duplicate usage record_id %q", rec.RecordID)
		}
		seenRecordID[rec.RecordID] = true

		if strings.TrimSpace(rec.ArmID) != armID {
			return UsageReport{}, fmt.Errorf("usage record %q arm_id %q != ledger arm_id %q", rec.RecordID, rec.ArmID, armID)
		}
		if !validStages[rec.Stage] {
			return UsageReport{}, fmt.Errorf("usage record %q: unknown stage %q", rec.RecordID, rec.Stage)
		}
		if !validStatuses[rec.Status] {
			return UsageReport{}, fmt.Errorf("usage record %q: unknown status %q", rec.RecordID, rec.Status)
		}
		if rec.Attempt < 1 {
			return UsageReport{}, fmt.Errorf("usage record %q: attempt must be >= 1", rec.RecordID)
		}
		if rec.Status != StatusSucceeded && strings.TrimSpace(rec.ErrorClass) == "" {
			return UsageReport{}, fmt.Errorf("usage record %q: non-succeeded status %q requires error_class", rec.RecordID, rec.Status)
		}
		if rec.Status == StatusSucceeded && strings.TrimSpace(rec.ErrorClass) != "" {
			return UsageReport{}, fmt.Errorf("usage record %q: succeeded status must not set error_class %q", rec.RecordID, rec.ErrorClass)
		}
		if rec.LatencyMS < 0 {
			return UsageReport{}, fmt.Errorf("usage record %q: negative latency_ms", rec.RecordID)
		}
		at, err := parseStrictTime(rec.OccurredAt)
		if err != nil {
			return UsageReport{}, fmt.Errorf("usage record %q occurred_at: %w", rec.RecordID, err)
		}
		if at.Before(winStart) || at.After(winEnd) || (manifest.WindowClass == WindowHoldout7D && !at.Before(winEnd)) {
			return UsageReport{}, fmt.Errorf("usage record %q occurred_at %s outside window [%s, %s]", rec.RecordID, canonicalTime(at), manifest.WindowStart, manifest.WindowEnd)
		}
		dayKey := at.UTC().Format("2006-01-02")
		da := dayMap[dayKey]
		if da == nil {
			return UsageReport{}, fmt.Errorf("usage record %q day %s not in window", rec.RecordID, dayKey)
		}

		usd, found, err := PriceRecord(manifest.CostSchedule, rec)
		if err != nil {
			return UsageReport{}, err
		}
		if !found {
			return UsageReport{}, fmt.Errorf("usage record %q: model %s/%s (requested %s) is absent from frozen authorized cost schedule", rec.RecordID, rec.Provider, rec.ServedModel, rec.RequestedModel)
		}

		// Record incident linkage for shared work even on duplicate references.
		linkSharedToIncidents := func(sharedID string, r UsageRecord) {
			refs := make([]string, 0, len(r.ReferencedIncidents)+1)
			if strings.TrimSpace(r.IncidentID) != "" {
				refs = append(refs, strings.TrimSpace(r.IncidentID))
			}
			for _, ri := range r.ReferencedIncidents {
				if s := strings.TrimSpace(ri); s != "" {
					refs = append(refs, s)
				}
			}
			for _, incID := range refs {
				ia := ensureIncident(incID)
				if !incidentSharedSeen[incID][sharedID] {
					incidentSharedSeen[incID][sharedID] = true
					ia.SharedWorkIDs = append(ia.SharedWorkIDs, sharedID)
				}
			}
		}

		if rec.SharedWorkID != "" {
			if first, dup := seenShared[rec.SharedWorkID]; dup {
				if !sharedWorkEquivalent(first, rec) {
					return UsageReport{}, fmt.Errorf("usage record %q: conflicting payload for shared_work_id %q", rec.RecordID, rec.SharedWorkID)
				}
				totals.SharedWorkDeduplicated++
				linkSharedToIncidents(rec.SharedWorkID, rec)
				continue
			}
			seenShared[rec.SharedWorkID] = rec
			linkSharedToIncidents(rec.SharedWorkID, rec)
			if prim := strings.TrimSpace(rec.IncidentID); prim != "" {
				sharedPrimaryIncident[rec.SharedWorkID] = prim
				ia := ensureIncident(prim)
				ia.SharedWorkPrimary = append(ia.SharedWorkPrimary, rec.SharedWorkID)
			}
		}

		totTok := rec.InputTokens + rec.OutputTokens
		isFailed := rec.Status != StatusSucceeded
		isRetry := rec.Attempt > 1

		totals.Calls++
		if isFailed {
			totals.FailedCalls++
			totals.FailedTokens += totTok
			totals.FailedSpendUSD += usd
		} else {
			totals.SucceededCalls++
		}
		if isRetry {
			totals.RetryCalls++
		}
		totals.InputTokens += rec.InputTokens
		totals.CachedInputTokens += rec.CachedInput
		totals.CacheWrite5mTokens += rec.CacheWrite5mTokens
		totals.CacheWrite1hTokens += rec.CacheWrite1hTokens
		totals.OutputTokens += rec.OutputTokens
		totals.TotalTokens += totTok
		totals.SpendUSD += usd
		if rec.LatencyMS > totals.LatencyMaxMS {
			totals.LatencyMaxMS = rec.LatencyMS
		}
		allLatencies = append(allLatencies, rec.LatencyMS)

		if strings.TrimSpace(rec.IncidentID) == "" && len(rec.ReferencedIncidents) == 0 {
			totals.UnattributedCalls++
			totals.UnattributedTokens += totTok
			totals.UnattributedSpendUSD += usd
		} else if prim := strings.TrimSpace(rec.IncidentID); prim != "" {
			ia := ensureIncident(prim)
			ia.DirectCalls++
			ia.DirectTokens += totTok
			ia.DirectSpendUSD += usd
		}

		// Accumulate into day and stage buckets.
		da.usage.Calls++
		if isFailed {
			da.usage.FailedCalls++
		} else {
			da.usage.SucceededCalls++
		}
		if isRetry {
			da.usage.RetryCalls++
		}
		da.usage.InputTokens += rec.InputTokens
		da.usage.CachedInputTokens += rec.CachedInput
		da.usage.OutputTokens += rec.OutputTokens
		da.usage.TotalTokens += totTok
		da.usage.SpendUSD += usd
		if rec.LatencyMS > da.usage.LatencyMaxMS {
			da.usage.LatencyMaxMS = rec.LatencyMS
		}
		da.latencies = append(da.latencies, rec.LatencyMS)

		for _, stAccum := range []*StageUsage{da.stageAccums[rec.Stage], totalStages[rec.Stage]} {
			stAccum.Calls++
			if isFailed {
				stAccum.FailedCalls++
			} else {
				stAccum.SucceededCalls++
			}
			if isRetry {
				stAccum.RetryCalls++
			}
			stAccum.InputTokens += rec.InputTokens
			stAccum.OutputTokens += rec.OutputTokens
			stAccum.TotalTokens += totTok
			stAccum.SpendUSD += usd
		}
		da.stageLatency[rec.Stage] = append(da.stageLatency[rec.Stage], rec.LatencyMS)
		totalStageLats[rec.Stage] = append(totalStageLats[rec.Stage], rec.LatencyMS)
	}

	totals.LatencyP50MS = percentileInt64(allLatencies, 0.50)
	totals.LatencyP95MS = percentileInt64(allLatencies, 0.95)

	daysOut := make([]DayUsage, 0, len(days))
	for _, d := range days {
		da := dayMap[d]
		da.usage.LatencyP50MS = percentileInt64(da.latencies, 0.50)
		da.usage.LatencyP95MS = percentileInt64(da.latencies, 0.95)
		da.usage.QueueWaitP95MS = percentileInt64(da.queueWaits, 0.95)
		for _, st := range allStages {
			su := *da.stageAccums[st]
			su.LatencyP50MS = percentileInt64(da.stageLatency[st], 0.50)
			su.LatencyP95MS = percentileInt64(da.stageLatency[st], 0.95)
			da.usage.ByStage[st] = su
		}
		daysOut = append(daysOut, da.usage)
	}

	stagesOut := make(map[string]StageUsage, len(allStages))
	for _, st := range allStages {
		su := *totalStages[st]
		su.LatencyP50MS = percentileInt64(totalStageLats[st], 0.50)
		su.LatencyP95MS = percentileInt64(totalStageLats[st], 0.95)
		stagesOut[st] = su
	}

	incIDs := make([]string, 0, len(incidentAccums))
	for id := range incidentAccums {
		incIDs = append(incIDs, id)
	}
	sort.Strings(incIDs)
	perIncident := make([]IncidentUsage, 0, len(incIDs))
	for _, id := range incIDs {
		ia := *incidentAccums[id]
		sort.Strings(ia.SharedWorkIDs)
		sort.Strings(ia.SharedWorkPrimary)
		perIncident = append(perIncident, ia)
	}

	var perCovered *PerIncidentSummary
	if labelsAudit != nil {
		if labelsAudit.ManifestSHA256 != "" && labelsAudit.ManifestSHA256 != manifest.ManifestSHA256 {
			return UsageReport{}, fmt.Errorf("blind label audit manifest_sha256 %q does not match manifest %q", labelsAudit.ManifestSHA256, manifest.ManifestSHA256)
		}
		if !labelsAudit.SampleAdequate {
			return UsageReport{}, fmt.Errorf("cannot compute per-incident usage: blind label sample is inadequate")
		}
		am, ok := labelsAudit.Arms[armID]
		if !ok {
			return UsageReport{}, fmt.Errorf("blind label audit has no metrics for arm %q", armID)
		}
		if am.DistinctIncidentsCovered <= 0 {
			return UsageReport{}, fmt.Errorf("arm %q has zero distinct correctly covered incidents", armID)
		}
		denom := float64(am.DistinctIncidentsCovered)
		perCovered = &PerIncidentSummary{
			DistinctCorrectlyCoveredIncidents: am.DistinctIncidentsCovered,
			Calls:                             float64(totals.Calls) / denom,
			FailedCalls:                       float64(totals.FailedCalls) / denom,
			RetryCalls:                        float64(totals.RetryCalls) / denom,
			InputTokens:                       float64(totals.InputTokens) / denom,
			OutputTokens:                      float64(totals.OutputTokens) / denom,
			TotalTokens:                       float64(totals.TotalTokens) / denom,
			SpendUSD:                          totals.SpendUSD / denom,
		}
	}

	return UsageReport{
		Schema:                      UsageReportSchema,
		Scope:                       manifest.Scope,
		ManifestSHA256:              manifest.ManifestSHA256,
		CostScheduleSHA256:          manifest.CostScheduleSHA256,
		ArmID:                       armID,
		Days:                        daysOut,
		ByStage:                     stagesOut,
		Totals:                      totals,
		PerIncident:                 perIncident,
		PerCorrectlyCoveredIncident: perCovered,
	}, nil
}
