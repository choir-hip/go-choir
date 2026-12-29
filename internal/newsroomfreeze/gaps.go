package newsroomfreeze

import "strings"

// KnownProductionSourceGaps enumerates the concrete missing production
// telemetry, catalog-pricing, and export seams audited on main (7233599a9e)
// that currently block freezing a real seven-day K27 N0 holdout window without
// fabricating data or inventing prices.
func KnownProductionSourceGaps() []ProductionSourceGap {
	unresolved := UnresolvedActiveCatalogModels()
	unresolvedNames := make([]string, 0, len(unresolved))
	for _, u := range unresolved {
		unresolvedNames = append(unresolvedNames, u.Provider+"/"+u.ModelID)
	}
	unresolvedList := "none"
	if len(unresolvedNames) > 0 {
		unresolvedList = strings.Join(unresolvedNames, ", ")
	}
	return []ProductionSourceGap{
		{
			ID:    "GAP-N0-1-CAPTURE-AVAILABILITY-TIMESTAMP",
			Title: "No host-recorded capture available_at timestamp",
			CodeRefs: []string{
				"internal/platform/vector_store.go:88-98",
				"internal/platform/capture_resolution.go:34-41",
				"internal/platform/captures.go:53-83",
				"internal/sourcegraph/attribution.go:108",
			},
			MissingFact:   "vec_captures stores embedded_on DATE (day granularity, not TIMESTAMPTZ); proj_capture_resolution stores resolved_at only after event-layer resolution; web_capture carries guest-claimed fetched_at, not host-observed ingestion and vector-readiness time.",
			ImpactOnN0:    "Cannot reconstruct exact capture availability at original edition cutoffs without risking future leakage or misordering delayed vector readiness.",
			RequiredSeam:  "Persist host-recorded ingested_at and ready_at (vector stored, refused, or owner-excluded) TIMESTAMPTZ timestamps on capture readiness in corpusd.",
			CoverageField: "capture_availability",
		},
		{
			ID:    "GAP-N0-2-GATEWAY-PER-CALL-LEDGER",
			Title: "No durable per-call gateway inference ledger covering failures, retries, latency, and desk/run linkage",
			CodeRefs: []string{
				"internal/gateway/handlers.go:523-565",
				"internal/gateway/handlers.go:622-652",
				"internal/gateway/paid_budget.go:115-130",
				"internal/gateway/call_tally.go:130-156",
				"internal/gateway/shadow_meter.go:20-37",
			},
			MissingFact:   "paid_budget keeps only 2-day provider aggregates (today/prev_day); call_tally logs hourly text counts and drops partial hours on restart; shadow_meter records served calls only into a lossy spool without failures, retries, cache writes, latency, or desk/run; gateway text logs put desk/run on request lines only and omit latency/tokens on failures.",
			ImpactOnN0:    "Cannot account for failed model calls, retries, latency percentiles, or exact desk/stage/incident attribution over a seven-day window.",
			RequiredSeam:  "Append one durable structured JSONL/DB gateway call receipt per admitted request (succeeded or failed) carrying call_id, computer_id, desk, run, stage, provider, requested/served model, status, attempt, error_class, token breakdown (incl. cache writes), and latency_ms.",
			CoverageField: "gateway_failed_calls",
		},
		{
			ID:    "GAP-N0-3-JEV-FAILURE-AND-COST-RECEIPTS",
			Title: "Jev transport receipts omit failed calls, latency, tokens, and spend",
			CodeRefs: []string{
				"internal/gateway/jev.go:130-149",
				"internal/gateway/jev.go:224-243",
				"internal/gateway/jev.go:275-296",
			},
			MissingFact:   "jev-transport-receipts.jsonl is written only on HTTP 200; 429, 402, 5xx, timeouts, and limiter refusals are text-logged only; even 200 receipts omit queued_ms, upstream_ms, site, desk, run, and normalized token/cost fields.",
			ImpactOnN0:    "Capture-matching and host-scoring Jev retries, failures, wait latency, and spend are missing from durable receipts.",
			RequiredSeam:  "Write a durable Jev receipt for every admitted or refused call with status, site, desk, run, queued_ms, upstream_ms, error_class, and parsed usage tokens. Exporter must emit provider=\"typesafe\" (not \"openrouter\") so records match internal/llmcost pricing even though gateway transports ~typesafe/jev-latest over OpenRouter.",
			CoverageField: "jev_receipts_and_fails",
		},
		{
			ID:    "GAP-N0-4-EMBEDDING-USAGE-LEDGER",
			Title: "No durable per-call embedding usage, latency, or failure ledger",
			CodeRefs: []string{
				"internal/platform/vector_worker.go:84-90",
				"internal/embedder/embedder.go:162-190",
			},
			MissingFact:   "vector_worker logs periodic embed_gap text lines only; there is no durable record of embedding batch calls, input sizes, latency_ms, retries, or embedder refusals/failures.",
			ImpactOnN0:    "K27 Decision Protocol requires accounting for embeddings alongside model and scoring calls, including failed work and latency.",
			RequiredSeam:  "Emit durable per-batch embedding usage records from corpusd with occurred_at, model_hash, item/token counts, status, latency_ms, and error_class.",
			CoverageField: "embedding_ledger",
		},
		{
			ID:    "GAP-N0-5-GUEST-TAPE-FAILED-CALL-COVERAGE",
			Title: "Guest tape cost extraction excludes failed provider calls and host-side work",
			CodeRefs: []string{
				"internal/llmcost/aggregator.go:63-179",
				"internal/frontimportance/scorer.go:1-60",
			},
			MissingFact:   "llmcost.ExtractCostEntries skips events with zero tokens or non-completed status, and guest tapes do not contain host-side front-importance scoring or corpusd embedding calls.",
			ImpactOnN0:    "Relying on guest tape extraction alone undercounts failed calls, retries, and host-side overhead on zero-publication days.",
			RequiredSeam:  "Join guest decision/incident correlation IDs with host-authoritative gateway, Jev, and embedding ledgers rather than deriving totals from successful tape progress lines alone.",
			CoverageField: "guest_tape_usage",
		},
		{
			ID:    "GAP-N0-6-SCHEDULED-EDITION-CUTOFFS-AND-BACKLOG",
			Title: "Scheduled canonical edition cutoffs and backlog snapshots are not durably captured",
			CodeRefs: []string{
				"internal/platform/front_render_record.go:16-43",
				"internal/platform/front_render_record.go:164-205",
			},
			MissingFact:   "RecordFrontRender fires only on uncached HTTP requests for limit=60 via a best-effort 16-slot channel that drops under pressure; no scheduled edition-clock snapshot or durable backlog/queue-age time series exists.",
			ImpactOnN0:    "Original edition cutoffs, baseline front placements, and per-day backlog depth / p95 queue age cannot be reconstructed reliably over seven consecutive days.",
			RequiredSeam:  "Record scheduled canonical edition snapshots and periodic dispatcher/router backlog samples (queue_depth, oldest_pending_wait_ms) durably per UTC day.",
			CoverageField: "edition_backlog",
		},
		{
			ID:    "GAP-N0-7-PRODUCTION-EXPORTER-AND-BLIND-LABEL-STORE",
			Title: "No production seven-day sanitized intake exporter or blind-label archive exists yet",
			CodeRefs: []string{
				"internal/platform/captures.go:53-83",
				"internal/agentcore/capture_arrival.go:42-80",
			},
			MissingFact:   "No read-only exporter joins Postgres public captures, attribution rows, readiness timestamps, guest arrivals, and gateway/corpusd usage ledgers into choir.k27-n0-intake.v1 / choir.k27-n0-usage-ledger.v1, and no blind labeling archive has been populated.",
			ImpactOnN0:    "Development fixtures can verify offline wiring only; a real seven-day N0 holdout cannot be certified until gaps N0-1 through N0-7 are populated from production.",
			RequiredSeam:  "Add a read-only production exporter after N0-1..N0-6 land, enforce privacy filtering (zero owner_private rows), freeze a prospective seven-day window, and collect independent blind labels with pre-unblinding dispute resolution and external custody logging.",
			CoverageField: "capture_availability",
		},
		{
			ID:    "GAP-N0-8-UNPRICED-ACTIVE-CATALOG-MODELS",
			Title: "Active modelcatalog models without approved exact-provider internal/llmcost pricing rows",
			CodeRefs: []string{
				"internal/modelcatalog/catalog.go:120-260",
				"internal/llmcost/pricing.go:73-204",
			},
			MissingFact:   "The following active catalog models have no approved exact-provider rate in internal/llmcost (no cross-provider fallback, no invented rates) and are listed in CostSchedule.UnresolvedActiveModels: " + unresolvedList + ".",
			ImpactOnN0:    "Any holdout_7d pinning (ModelVersions or JudgeVersions) or usage ledger calling an unresolved catalog model intentionally fails closed until internal/llmcost adds an approved exact-provider rate row.",
			RequiredSeam:  "Add verified exact-provider pricing rows (with primary-source evidence in docs/evidence) to internal/llmcost/pricing.go before evaluating any arm that routes to these models.",
			CoverageField: "gateway_served_calls",
		},
		{
			ID:    "GAP-N0-9-EXTERNAL-CUSTODY-ANCHOR-AUTHORITY",
			Title: "No independent external append-only custody anchor authority is wired for blind precommitments and label seals",
			CodeRefs: []string{
				"internal/newsroomfreeze/acceptance.go:1-250",
				"cmd/choir-k27-freeze/main.go:530-610",
			},
			MissingFact:   "Offline JSON commitment and label-receipt digests can be rewritten together on one host unless anchored in an independent append-only authority (signed transparency log, RFC 3161 TSA, or isolated evaluator custody store).",
			ImpactOnN0:    "EvaluateAcceptance withholds acceptance_eligible=true whenever external CustodyAnchorVerifier authority is unavailable; offline CLI evaluate-acceptance always withholds eligibility rather than inventing local trust.",
			RequiredSeam:  "Wire an independent append-only custody anchor service with verifiable signatures and monotonic log sequence for both BlindCustodyCommitment (before labeling) and BlindLabelCustodyReceipt (before unblinding).",
			CoverageField: "capture_availability",
		},
	}
}
