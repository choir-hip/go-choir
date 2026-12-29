package newsroomfreeze

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/llmcost"
	"github.com/yusefmosiah/go-choir/internal/modelcatalog"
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

func normalizeModelForLookup(provider, model string) string {
	mod := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(mod, "/"); i >= 0 {
		mod = mod[i+1:]
	}
	if strings.ToLower(strings.TrimSpace(provider)) == "bedrock" {
		for _, prefix := range []string{"global.anthropic.", "us.anthropic.", "eu.anthropic.", "anthropic."} {
			mod = strings.TrimPrefix(mod, prefix)
		}
	}
	return mod
}

func stripModelSeparators(s string) string {
	s = strings.ReplaceAll(s, "-", "")
	s = strings.ReplaceAll(s, ".", "")
	s = strings.ReplaceAll(s, "_", "")
	return s
}

// lookupExactProviderInLLMCost resolves (provider, model) strictly against
// internal/llmcost.KnownModels() rows for that EXACT provider. Unlike
// llmcost.LookupProviderPricing, it NEVER falls back cross-provider to another
// vendor's pricing row (e.g. opencode-go/deepseek-v4.1-flash will NOT silently
// borrow deepseek/deepseek-v4.1-flash, and chatgpt/gpt-6-luna will NOT borrow
// openai/gpt-6-luna).
func lookupExactProviderInLLMCost(provider, model string) (llmcost.ModelPricing, bool) {
	prov := strings.ToLower(strings.TrimSpace(provider))
	mod := normalizeModelForLookup(prov, model)
	if prov == "" || mod == "" {
		return llmcost.ModelPricing{}, false
	}
	var own []llmcost.ModelPricing
	for _, p := range llmcost.KnownModels() {
		if strings.ToLower(strings.TrimSpace(p.Provider)) == prov {
			own = append(own, p)
		}
	}
	if len(own) == 0 {
		return llmcost.ModelPricing{}, false
	}
	for _, p := range own {
		if normalizeModelForLookup(prov, p.Model) == mod {
			return p, true
		}
	}
	var best llmcost.ModelPricing
	bestLen := -1
	for _, p := range own {
		key := normalizeModelForLookup(prov, p.Model)
		if strings.HasPrefix(mod, key) && len(key) > bestLen {
			best = p
			bestLen = len(key)
		}
	}
	if bestLen >= 0 {
		return best, true
	}
	normMod := stripModelSeparators(mod)
	bestLen = -1
	for _, p := range own {
		key := stripModelSeparators(normalizeModelForLookup(prov, p.Model))
		if key != "" && strings.HasPrefix(normMod, key) && len(key) > bestLen {
			best = p
			bestLen = len(key)
		}
	}
	if bestLen >= 0 {
		return best, true
	}
	return llmcost.ModelPricing{}, false
}

// UnresolvedActiveCatalogModels returns every active model in
// internal/modelcatalog.SupportedModels() that has no approved EXACT-PROVIDER
// rate in internal/llmcost. No cross-provider fallback and no invented rate is
// used; calls to these models fail closed until internal/llmcost adds an
// approved row for that exact provider.
func UnresolvedActiveCatalogModels() []UnresolvedCatalogModel {
	seen := map[string]bool{}
	var out []UnresolvedCatalogModel
	for _, m := range modelcatalog.SupportedModels() {
		if _, ok := lookupExactProviderInLLMCost(m.Provider, m.ID); ok {
			continue
		}
		prov := strings.ToLower(strings.TrimSpace(m.Provider))
		mod := strings.ToLower(strings.TrimSpace(m.ID))
		key := prov + "\x00" + mod
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, UnresolvedCatalogModel{
			Provider:    prov,
			ModelID:     mod,
			DisplayName: strings.TrimSpace(m.DisplayName),
			Reason:      "absent_from_internal_llmcost_for_exact_provider_no_invented_rate",
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Provider != out[j].Provider {
			return out[i].Provider < out[j].Provider
		}
		return out[i].ModelID < out[j].ModelID
	})
	return out
}

// DefaultAuthorizedCostSchedule builds the comparable authorized price schedule
// exclusively from existing approved repository sources with EXACT-PROVIDER
// matching (zero cross-provider fallback, zero invented rates):
//  1. Every pricing row in internal/llmcost.KnownModels().
//  2. Every active model in internal/modelcatalog.SupportedModels() whose
//     (provider, id) resolves to an exact-provider row in internal/llmcost
//     using gateway Bedrock prefix/separator normalization. Any active model
//     lacking an exact-provider row is explicitly listed in
//     UnresolvedActiveModels (never silently dropped and never invented).
//  3. Local host EmbeddingGemma 2 served as "embeddinggemma-2"
//     (internal/embedder/embedder.go:28-30,166; nix/embedder.nix:60) pinned to
//     the full internal/embedder.ModelHash at $0.00 API USD.
func DefaultAuthorizedCostSchedule() CostSchedule {
	seen := map[string]bool{}
	var entries []PriceEntry
	addEntry := func(provider, model string, p llmcost.ModelPricing, basis string) {
		prov := strings.ToLower(strings.TrimSpace(provider))
		mod := strings.ToLower(strings.TrimSpace(model))
		key := prov + "\x00" + mod
		if seen[key] {
			return
		}
		seen[key] = true
		entries = append(entries, PriceEntry{
			Provider:               prov,
			Model:                  mod,
			InputPerMillion:        p.InputPerMillion,
			CachedInputPerMillion:  p.CachedInputPerMillion,
			CacheWrite5mPerMillion: p.CacheWrite5mPerMillion,
			CacheWrite1hPerMillion: p.CacheWrite1hPerMillion,
			OutputPerMillion:       p.OutputPerMillion,
			BillingBasis:           basis,
		})
	}

	for _, p := range llmcost.KnownModels() {
		basis := "llmcost_authorized_list_rate"
		if p.InputPerMillion == 0 && p.OutputPerMillion == 0 && p.CachedInputPerMillion == 0 && p.CacheWrite5mPerMillion == 0 && p.CacheWrite1hPerMillion == 0 {
			basis = "llmcost_authorized_free_tier"
		}
		addEntry(p.Provider, p.Model, p, basis)
	}

	// Add explicit rows for active modelcatalog models that resolve on their
	// EXACT provider in internal/llmcost (no cross-provider fallback).
	for _, m := range modelcatalog.SupportedModels() {
		p, ok := lookupExactProviderInLLMCost(m.Provider, m.ID)
		if !ok {
			continue
		}
		lookupMod := normalizeModelForLookup(m.Provider, m.ID)
		basis := "modelcatalog_via_llmcost_exact_provider_list_rate"
		if p.InputPerMillion == 0 && p.OutputPerMillion == 0 && p.CachedInputPerMillion == 0 && p.CacheWrite5mPerMillion == 0 && p.CacheWrite1hPerMillion == 0 {
			basis = "modelcatalog_via_llmcost_exact_provider_free_tier"
		}
		addEntry(m.Provider, lookupMod, p, basis)
	}

	// Local host EmbeddingGemma 2 identity from internal/embedder/embedder.go:28-30,166
	// and nix/embedder.nix:60 (embeddinggemma-2-Q8_0.gguf).
	localBasis := "local_host_compute_zero_api_usd:" + embedder.ModelHash
	for _, localID := range []string{"embeddinggemma-2", "embeddinggemma-2-q8_0.gguf", embedder.ModelHash} {
		entries = append(entries, PriceEntry{
			Provider:     "local",
			Model:        localID,
			BillingBasis: localBasis,
		})
	}

	norm, err := normalizeCostSchedule(CostSchedule{
		ScheduleID:             "choir-authorized-llmcost-exact-provider-v4",
		Entries:                entries,
		UnresolvedActiveModels: UnresolvedActiveCatalogModels(),
	})
	if err != nil {
		panic(err)
	}
	return norm
}

// DefaultAuthorizedCostScheduleSHA256 returns the canonical SHA-256 of
// DefaultAuthorizedCostSchedule() (including Entries and UnresolvedActiveModels).
func DefaultAuthorizedCostScheduleSHA256() string {
	raw, err := json.Marshal(DefaultAuthorizedCostSchedule())
	if err != nil {
		panic(err)
	}
	return sha256Hex(raw)
}

func lookupScheduleEntry(cs CostSchedule, provider, model string) (PriceEntry, bool) {
	prov := strings.ToLower(strings.TrimSpace(provider))
	mod := normalizeModelForLookup(prov, model)
	if prov == "" || mod == "" {
		return PriceEntry{}, false
	}

	var own []PriceEntry
	for _, e := range cs.Entries {
		if e.Provider == prov {
			own = append(own, e)
		}
	}
	if len(own) == 0 {
		return PriceEntry{}, false
	}

	// 1. Exact match (with Bedrock prefix normalization on both sides).
	for _, e := range own {
		if normalizeModelForLookup(prov, e.Model) == mod {
			return e, true
		}
	}

	// 2. Longest prefix match.
	var best PriceEntry
	bestLen := -1
	for _, e := range own {
		key := normalizeModelForLookup(prov, e.Model)
		if strings.HasPrefix(mod, key) && len(key) > bestLen {
			best = e
			bestLen = len(key)
		}
	}
	if bestLen >= 0 {
		return best, true
	}

	// 3. Separator-normalized longest prefix match (mirrors llmcost/pricing.go
	//    so claude-sonnet-4-6 matches claude-sonnet-4.6 and claude-haiku-4-5-20251001-v1:0 matches claude-haiku-4.5).
	normMod := stripModelSeparators(mod)
	bestLen = -1
	for _, e := range own {
		key := stripModelSeparators(normalizeModelForLookup(prov, e.Model))
		if key != "" && strings.HasPrefix(normMod, key) && len(key) > bestLen {
			best = e
			bestLen = len(key)
		}
	}
	if bestLen >= 0 {
		return best, true
	}
	return PriceEntry{}, false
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
		if e, ok := lookupScheduleEntry(cs, rec.Provider, req); ok &&
			e.InputPerMillion == 0 &&
			e.OutputPerMillion == 0 &&
			e.CachedInputPerMillion == 0 &&
			e.CacheWrite5mPerMillion == 0 &&
			e.CacheWrite1hPerMillion == 0 {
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
	// Nearest-rank percentile: ceil(pct * n) - 1 so tail p95 never under-reports small samples.
	idx := int(math.Ceil(pct*float64(len(cp)))) - 1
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
		a.OccurredAt == b.OccurredAt &&
		a.DecisionID == b.DecisionID &&
		a.EditionID == b.EditionID
}

func cleanIncidentRefs(incidentID string, refs []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	add(incidentID)
	for _, r := range refs {
		add(r)
	}
	sort.Strings(out)
	return out
}

// AccountUsage verifies manifest+intake, full cost, retry, failure, latency,
// backlog, decision-stage linkage, and per-day monitoring coverage for one arm,
// deduplicates shared work once in order-independent fashion, preserves
// zero-publication day overhead, and reconstructs the blind-verified
// denominator directly from blindInputs. It refuses nil blindInputs.
//
// IMPORTANT: Offline AccountUsage alone NEVER asserts AcceptanceEligible=true.
// Only the single acceptance boundary (EvaluateAcceptance) with certified
// holdout, audited decisions on the same ledger, and independent external
// custody anchors can attest acceptance eligibility.
func AccountUsage(manifest Manifest, canonicalIntake []byte, ledger UsageLedger, blindInputs *BlindLabelInputs) (UsageReport, error) {
	if blindInputs == nil {
		return UsageReport{}, fmt.Errorf("usage report with denominator requires verified blind label inputs and custody precommitments (use AccountUsageDiagnostic for denominator-free diagnostic totals)")
	}
	return accountUsageInternal(manifest, canonicalIntake, ledger, blindInputs)
}

// AccountUsageDiagnostic computes raw multi-stage usage, failure, latency, and
// backlog totals WITHOUT a blind-verified denominator. It emits distinct
// UsageDiagnosticSchema with AcceptanceEligible=false and NonAcceptanceReason
// so it can never be mistaken for an acceptance-eligible K27 N0 UsageReport.
func AccountUsageDiagnostic(manifest Manifest, canonicalIntake []byte, ledger UsageLedger) (UsageReport, error) {
	return accountUsageInternal(manifest, canonicalIntake, ledger, nil)
}

func accountUsageInternal(manifest Manifest, canonicalIntake []byte, ledger UsageLedger, blindInputs *BlindLabelInputs) (UsageReport, error) {
	if err := VerifyManifest(manifest, canonicalIntake); err != nil {
		return UsageReport{}, fmt.Errorf("verify manifest for usage accounting: %w", err)
	}
	if ledger.Schema != UsageLedgerSchema {
		return UsageReport{}, fmt.Errorf("usage ledger schema = %q, want %q", ledger.Schema, UsageLedgerSchema)
	}
	if ledger.ManifestSHA256 != manifest.ManifestSHA256 {
		return UsageReport{}, fmt.Errorf("usage ledger manifest_sha256 %q does not match manifest %q", ledger.ManifestSHA256, manifest.ManifestSHA256)
	}
	armID := strings.TrimSpace(ledger.ArmID)
	if armID == "" || armID != ledger.ArmID {
		return UsageReport{}, fmt.Errorf("usage ledger arm_id must be non-empty without whitespace padding")
	}
	if err := ValidateSourceCoverage(ledger.SourceCoverage); err != nil {
		return UsageReport{}, err
	}

	var labelsAudit *LabelAuditReport
	if blindInputs != nil {
		rep, err := AuditBlindLabels(manifest, canonicalIntake, blindInputs.Packet, blindInputs.Key, blindInputs.Commitment, blindInputs.Receipt, blindInputs.Submission)
		if err != nil {
			return UsageReport{}, fmt.Errorf("reconstruct blind label audit: %w", err)
		}
		labelsAudit = &rep
	}

	winStart, err := parseStrictTime(manifest.WindowStart)
	if err != nil {
		return UsageReport{}, fmt.Errorf("manifest window_start: %w", err)
	}
	winEnd, err := parseStrictTime(manifest.WindowEnd)
	if err != nil {
		return UsageReport{}, fmt.Errorf("manifest window_end: %w", err)
	}
	editionIndexByID := make(map[string]int, len(manifest.Editions))
	editionTimes := make([]time.Time, len(manifest.Editions))
	for i, ed := range manifest.Editions {
		t, err := parseStrictTime(ed.Clock)
		if err != nil {
			return UsageReport{}, fmt.Errorf("manifest edition %q clock: %w", ed.EditionID, err)
		}
		editionIndexByID[ed.EditionID] = i
		editionTimes[i] = t
	}
	days, err := windowUTCDays(winStart, winEnd, manifest.WindowClass == WindowHoldout7D)
	if err != nil {
		return UsageReport{}, err
	}
	if _, _, err := normalizeDayMonitoring(ledger.DayMonitoring, days); err != nil {
		return UsageReport{}, fmt.Errorf("usage ledger %w", err)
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
			usage: DayUsage{
				Day:              d,
				MonitoringStatus: MonitoringObserved,
				ByStage:          make(map[string]StageUsage, len(allStages)),
			},
			stageAccums:  stages,
			stageLatency: sLat,
		}
	}

	var allQueueWaits []int64
	globalMaxBacklog := 0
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
		if bs.QueueDepth > globalMaxBacklog {
			globalMaxBacklog = bs.QueueDepth
		}
		da.queueWaits = append(da.queueWaits, bs.QueueWaitMS)
		allQueueWaits = append(allQueueWaits, bs.QueueWaitMS)
	}
	for _, d := range days {
		if dayMap[d].usage.BacklogSampleCount == 0 {
			return UsageReport{}, fmt.Errorf("incomplete backlog coverage: day %s has zero backlog samples", d)
		}
	}

	seenRecordID := map[string]bool{}
	seenShared := map[string]UsageRecord{}
	sharedUsageMap := map[string]*SharedWorkUsage{}
	sharedRefSet := map[string]map[string]bool{}

	type incidentAccum struct {
		usage      IncidentUsage
		latencies  []int64
		sharedSeen map[string]bool
	}
	incidentAccums := map[string]*incidentAccum{}
	ensureIncident := func(incID string) *incidentAccum {
		if incID == "" {
			return nil
		}
		ia := incidentAccums[incID]
		if ia == nil {
			ia = &incidentAccum{
				usage:      IncidentUsage{IncidentID: incID},
				sharedSeen: map[string]bool{},
			}
			incidentAccums[incID] = ia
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
		recID := strings.TrimSpace(rec.RecordID)
		if recID == "" || recID != rec.RecordID {
			return UsageReport{}, fmt.Errorf("usage record %d: record_id %q must be non-empty without whitespace padding", i, rec.RecordID)
		}
		if seenRecordID[recID] {
			return UsageReport{}, fmt.Errorf("duplicate usage record_id %q", recID)
		}
		seenRecordID[recID] = true

		if rec.ArmID != armID {
			return UsageReport{}, fmt.Errorf("usage record %q arm_id %q != ledger arm_id %q", recID, rec.ArmID, armID)
		}
		if strings.TrimSpace(rec.DecisionID) != rec.DecisionID {
			return UsageReport{}, fmt.Errorf("usage record %q decision_id %q has whitespace padding", recID, rec.DecisionID)
		}
		if strings.TrimSpace(rec.EditionID) != rec.EditionID {
			return UsageReport{}, fmt.Errorf("usage record %q edition_id %q has whitespace padding", recID, rec.EditionID)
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
		// Distinguish missing token telemetry from zero-token failures: every
		// succeeded model/Jev/embedding call must report > 0 tokens.
		if rec.Status == StatusSucceeded && rec.InputTokens == 0 && rec.OutputTokens == 0 {
			return UsageReport{}, fmt.Errorf("usage record %q: succeeded call has zero input and output tokens (missing usage telemetry refused)", rec.RecordID)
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
		eid := strings.TrimSpace(rec.EditionID)
		if eid != "" {
			if _, ok := editionIndexByID[eid]; !ok {
				return UsageReport{}, fmt.Errorf("usage record %q references unknown edition_id %q", rec.RecordID, eid)
			}
		}
		if rec.Stage == StageBeatDecision || rec.Stage == StageFrontDecision {
			if strings.TrimSpace(rec.DecisionID) == "" {
				return UsageReport{}, fmt.Errorf("usage record %q (%s) missing required decision_id", rec.RecordID, rec.Stage)
			}
			if eid == "" {
				return UsageReport{}, fmt.Errorf("usage record %q (%s) missing required edition_id", rec.RecordID, rec.Stage)
			}
			edIdx := editionIndexByID[eid]
			if at.After(editionTimes[edIdx]) {
				return UsageReport{}, fmt.Errorf("usage record %q (%s) occurred after edition %q clock %s", rec.RecordID, rec.Stage, eid, canonicalTime(editionTimes[edIdx]))
			}
			if edIdx > 0 && !at.After(editionTimes[edIdx-1]) {
				return UsageReport{}, fmt.Errorf("usage record %q (%s) occurred at %s on or before prior edition clock %s", rec.RecordID, rec.Stage, canonicalTime(at), canonicalTime(editionTimes[edIdx-1]))
			}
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

		refs := cleanIncidentRefs(rec.IncidentID, rec.ReferencedIncidents)
		sharedID := strings.TrimSpace(rec.SharedWorkID)
		if sharedID == "" && len(refs) > 1 {
			return UsageReport{}, fmt.Errorf("usage record %q references %d incidents (%v) without shared_work_id", rec.RecordID, len(refs), refs)
		}

		linkSharedRefs := func(sid string, incRefs []string) {
			if sharedRefSet[sid] == nil {
				sharedRefSet[sid] = map[string]bool{}
			}
			for _, incID := range incRefs {
				sharedRefSet[sid][incID] = true
				ia := ensureIncident(incID)
				if !ia.sharedSeen[sid] {
					ia.sharedSeen[sid] = true
					ia.usage.SharedWorkIDs = append(ia.usage.SharedWorkIDs, sid)
				}
			}
		}

		if sharedID != "" {
			if first, dup := seenShared[sharedID]; dup {
				if !sharedWorkEquivalent(first, rec) {
					return UsageReport{}, fmt.Errorf("usage record %q: conflicting payload for shared_work_id %q", rec.RecordID, sharedID)
				}
				totals.SharedWorkDeduplicated++
				linkSharedRefs(sharedID, refs)
				continue
			}
			seenShared[sharedID] = rec
			linkSharedRefs(sharedID, refs)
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
		totals.TotalLatencyMS += rec.LatencyMS
		if rec.LatencyMS > totals.LatencyMaxMS {
			totals.LatencyMaxMS = rec.LatencyMS
		}
		allLatencies = append(allLatencies, rec.LatencyMS)

		// Order-independent attribution:
		//  - shared_work_id != "" -> recorded once in SharedWork (never arbitrarily pushed to first incident's Direct*)
		//  - shared_work_id == "" && len(refs) == 1 -> Direct* on that single incident
		//  - shared_work_id == "" && len(refs) == 0 -> Unattributed*
		if sharedID != "" {
			sw := &SharedWorkUsage{
				SharedWorkID:   sharedID,
				Stage:          rec.Stage,
				Calls:          1,
				TotalTokens:    totTok,
				SpendUSD:       usd,
				TotalLatencyMS: rec.LatencyMS,
			}
			if isFailed {
				sw.FailedCalls = 1
			}
			if isRetry {
				sw.RetryCalls = 1
			}
			sharedUsageMap[sharedID] = sw
		} else if len(refs) == 1 {
			ia := ensureIncident(refs[0])
			ia.usage.DirectCalls++
			ia.usage.DirectTokens += totTok
			ia.usage.DirectSpendUSD += usd
			ia.usage.DirectLatencyTotalMS += rec.LatencyMS
			if rec.LatencyMS > ia.usage.DirectLatencyMaxMS {
				ia.usage.DirectLatencyMaxMS = rec.LatencyMS
			}
			ia.latencies = append(ia.latencies, rec.LatencyMS)
		} else {
			totals.UnattributedCalls++
			totals.UnattributedTokens += totTok
			totals.UnattributedSpendUSD += usd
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
		da.usage.TotalLatencyMS += rec.LatencyMS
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
			stAccum.TotalLatencyMS += rec.LatencyMS
		}
		da.stageLatency[rec.Stage] = append(da.stageLatency[rec.Stage], rec.LatencyMS)
		totalStageLats[rec.Stage] = append(totalStageLats[rec.Stage], rec.LatencyMS)
	}

	totals.LatencyP50MS = percentileInt64(allLatencies, 0.50)
	totals.LatencyP95MS = percentileInt64(allLatencies, 0.95)

	daysOut := make([]DayUsage, 0, len(days))
	for _, d := range days {
		da := dayMap[d]
		da.usage.ZeroUsageObserved = da.usage.Calls == 0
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

	sharedIDs := make([]string, 0, len(sharedUsageMap))
	for sid := range sharedUsageMap {
		sharedIDs = append(sharedIDs, sid)
	}
	sort.Strings(sharedIDs)
	sharedOut := make([]SharedWorkUsage, 0, len(sharedIDs))
	for _, sid := range sharedIDs {
		sw := *sharedUsageMap[sid]
		refs := make([]string, 0, len(sharedRefSet[sid]))
		for r := range sharedRefSet[sid] {
			refs = append(refs, r)
		}
		sort.Strings(refs)
		sw.ReferencedIncidents = refs
		sharedOut = append(sharedOut, sw)
	}

	incIDs := make([]string, 0, len(incidentAccums))
	for id := range incidentAccums {
		incIDs = append(incIDs, id)
	}
	sort.Strings(incIDs)
	perIncident := make([]IncidentUsage, 0, len(incIDs))
	for _, id := range incIDs {
		ia := incidentAccums[id]
		u := ia.usage
		u.DirectLatencyP50MS = percentileInt64(ia.latencies, 0.50)
		u.DirectLatencyP95MS = percentileInt64(ia.latencies, 0.95)
		sort.Strings(u.SharedWorkIDs)
		perIncident = append(perIncident, u)
	}

	var perCovered *PerIncidentSummary
	if labelsAudit != nil {
		if err := VerifyLabelAuditReport(*labelsAudit, manifest); err != nil {
			return UsageReport{}, fmt.Errorf("invalid label audit report: %w", err)
		}
		am, ok := labelsAudit.Arms[armID]
		if !ok {
			return UsageReport{}, fmt.Errorf("blind label audit has no metrics for arm %q", armID)
		}
		if am.DistinctCorrectlyCoveredIncidents <= 0 {
			return UsageReport{}, fmt.Errorf("arm %q has zero distinct correctly covered incidents", armID)
		}
		denom := float64(am.DistinctCorrectlyCoveredIncidents)
		perCovered = &PerIncidentSummary{
			DistinctCorrectlyCoveredIncidents: am.DistinctCorrectlyCoveredIncidents,
			Calls:                             float64(totals.Calls) / denom,
			FailedCalls:                       float64(totals.FailedCalls) / denom,
			RetryCalls:                        float64(totals.RetryCalls) / denom,
			InputTokens:                       float64(totals.InputTokens) / denom,
			OutputTokens:                      float64(totals.OutputTokens) / denom,
			TotalTokens:                       float64(totals.TotalTokens) / denom,
			SpendUSD:                          totals.SpendUSD / denom,
			TotalLatencyMS:                    float64(totals.TotalLatencyMS) / denom,
			CallLatencyP50MS:                  totals.LatencyP50MS,
			CallLatencyP95MS:                  totals.LatencyP95MS,
			CallLatencyMaxMS:                  totals.LatencyMaxMS,
			MaxBacklogDepth:                   globalMaxBacklog,
			QueueWaitP95MS:                    percentileInt64(allQueueWaits, 0.95),
		}
	}

	if labelsAudit == nil {
		return UsageReport{
			Schema:                      UsageDiagnosticSchema,
			AcceptanceEligible:          false,
			NonAcceptanceReason:         "missing_blind_label_denominator_diagnostic_only",
			Scope:                       manifest.Scope,
			ManifestSHA256:              manifest.ManifestSHA256,
			CostScheduleSHA256:          manifest.CostScheduleSHA256,
			ArmID:                       armID,
			Days:                        daysOut,
			ByStage:                     stagesOut,
			Totals:                      totals,
			SharedWork:                  sharedOut,
			PerIncident:                 perIncident,
			PerCorrectlyCoveredIncident: nil,
		}, nil
	}
	return UsageReport{
		Schema:                      UsageReportSchema,
		AcceptanceEligible:          false,
		NonAcceptanceReason:         "offline_bundle_not_externally_anchored_use_evaluate_acceptance",
		Scope:                       manifest.Scope,
		ManifestSHA256:              manifest.ManifestSHA256,
		CostScheduleSHA256:          manifest.CostScheduleSHA256,
		LabelAuditSHA256:            labelsAudit.ReportSHA256,
		CommitmentSHA256:            labelsAudit.CommitmentSHA256,
		LabelReceiptSHA256:          labelsAudit.LabelReceiptSHA256,
		ArmID:                       armID,
		Days:                        daysOut,
		ByStage:                     stagesOut,
		Totals:                      totals,
		SharedWork:                  sharedOut,
		PerIncident:                 perIncident,
		PerCorrectlyCoveredIncident: perCovered,
	}, nil
}
