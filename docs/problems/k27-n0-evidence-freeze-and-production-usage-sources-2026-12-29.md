# K27 N0 evidence freeze lacks production availability and full usage sources

Problem: K27 N0 requires freezing a consecutive seven-day intake window with
ordered arrivals, availability timestamps, original edition cutoffs, hashed
manifests, blind labeling isolation, and full cost and failed-work accounting
before either editorial arm sees the holdout. On main (`7233599a9e`), two gaps
block that workflow: (1) there is no reproducible offline tool for seven-day
manifests, blind label isolation, model-driven beat/front decision audits, and
full usage accounting (`internal/newsroom` is a scripted fixture replay with
zero provider calls, nil token/spend fields, and no blind label isolation;
`bbdb07118` added development-only Python scripts that do not cover seven-day
manifests, blinding, or usage accounting); and (2) the production Paper
substrate does not yet persist several fields required to export a complete
seven-day production N0 freeze without fabricating or dropping evidence.

## Evidence from main (`7233599a9e`)

1. **No host-recorded capture `available_at` timestamp.**
   - `internal/platform/vector_store.go:88-98` (`vec_captures`) stores only
     `embedded_on DATE NOT NULL` (day granularity, not `TIMESTAMPTZ`).
   - `internal/platform/capture_resolution.go:34-41` (`proj_capture_resolution`)
     records `resolved_at TIMESTAMPTZ` only *after* the event layer resolves a
     capture, not when the capture body and vector/refusal first became ready.
   - `internal/platform/captures.go:53-83` (`CaptureReadResponse`) and
     `internal/sourcegraph/attribution.go:108` (`ValidAtGuestFetchedAt`) carry
     `published_at` and guest-claimed `fetched_at`, not host-observed ingestion
     and vector-readiness availability time.
   - Without host-recorded `available_at`, a retrospective seven-day cut cannot
     separate delayed availability from arrival without risking future leakage.

2. **No durable per-call gateway LLM ledger covering failures, retries, latency, and desk/incident linkage.**
   - `internal/gateway/paid_budget.go:115-130` persists only daily provider
     aggregates for `today` and `prev_day` (two days max; no per-call rows, no
     failed calls, no latency, no stage/desk/incident linkage).
   - `internal/gateway/call_tally.go:130-156` logs hourly text summaries
     (`calls`, `input_tokens`) and drops the open partial hour on restart; no
     output/cached/cache-write tokens, no spend, no latency, no failure status.
   - `internal/gateway/shadow_meter.go:20-37` emits `shadowmeter.Event` only on
     served calls into a non-blocking spool that drops on full, omitting failed
     calls, retries, cache-write tokens, latency, and stage/desk/incident IDs.
   - `internal/gateway/handlers.go:523-565, 622-652` writes `desk=` and `run=`
     on the request text line only, not on the success or failure line; failure
     lines omit latency and any upstream-billed tokens; text journals rotate.

3. **Jev transport receipts omit failed calls, latency, tokens, and spend.**
   - `internal/gateway/jev.go:130-149, 224-243, 275-296` writes
     `/var/lib/go-choir/gateway/jev-transport-receipts.jsonl` only on HTTP 200.
     Refusals, 429s, 402s, 5xx responses, timeouts, and limiter waits are
     text-logged by `logJevCall` only. Even HTTP 200 receipts omit `queued_ms`,
     `upstream_ms`, `desk`, `run`, `site`, stage, and normalized token/spend
     fields.

4. **No durable per-call embedding usage, latency, or failure ledger.**
   - `internal/platform/vector_worker.go:84-90` logs periodic
     `corpusd retrieval op=embed_gap` text lines; there is no durable per-call
     or per-batch embedding record capturing input counts, latency, retries,
     refusals/failures, or computer/incident linkage.

5. **Guest tape cost extraction excludes failed calls and host-side work.**
   - `internal/llmcost/aggregator.go:63-179` (`ExtractCostEntries`) extracts
     only `EventRunProgress` rows with `phase` in `{"tool_loop",
     "jev_judgment", "execution"}`, non-zero tokens, and (for `execution`)
     `status == "completed"`. Failed/timed-out/rate-limited/refused calls,
     zero-token retries, and host-side scoring (`internal/frontimportance`) or
     embedding (`vector_worker`) calls are omitted.

6. **Scheduled canonical edition cutoffs and backlog snapshots are not durably captured.**
   - `internal/platform/front_render_record.go:16-43, 164-205` writes
     `choir.page_render_record` only when an external request hits the
     canonical `limit=60` first page and misses caches, via a best-effort
     16-slot in-memory channel that drops on queue pressure or error. There is
     no scheduled edition-clock snapshot or durable backlog/queue-age series at
     each cutoff.

7. **No production exporter or blind-label store for a seven-day N0 window.**
   - No exporter joins Postgres `og_objects`, `proj_capture_resolution`,
     attribution rows, guest tape arrivals, and gateway/corpusd usage records
     into a privacy-verified seven-day intake stream, and no blind label store
     exists yet.

## Failure list (written before code)

The offline N0 freeze, blinding, decision-audit, and usage-accounting package
(`internal/newsroomfreeze` and `cmd/choir-k27-freeze`) must fail closed on:

- **Ordered arrivals and availability:** non-monotonic `arrived_at`; missing
  timezone/RFC3339 timestamps; empty or duplicate `delivery_id`; conflicting
  capture content or provenance on redelivery of the same `capture_id`;
  missing provenance (`capture_id`, `source_id`, `publisher_key`, `url`,
  `title`, explicit non-nil `labels`); owner-private or restricted labels;
  exposing any capture before `max(arrived_at, available_at) <= cutoff.clock`;
  future batches or later metadata altering an earlier edition cut.
- **Hashed seven-day manifests:** non-increasing or out-of-window edition
  cutoffs; `holdout_7d` windows that do not span exactly seven consecutive UTC
  days or leave any day uncovered; missing `baseline_sha`, `judge_versions`,
  `model_versions`, or `cost_schedule` on `holdout_7d`; tampered intake bytes
  or manifest digest; attempting to certify a development fixture as
  `holdout_7d`.
- **Model-driven beat and front decision audits:** unknown beat or out-of-order
  edition index; decision after edition close; broken per-desk `previous`
  chain or cross-desk memory borrowing; citing captures unavailable at the
  cutoff; forecast `p` outside `[0, 1]` or `due <= cutoff.clock`; settling
  another desk's forecast, settling twice, premature `"unknown"` before `due`,
  `"unknown"` with a witness, or `"met"`/`"miss"` without a new witness in
  `(prior_clock, due]`; front omitting a pending beat head or silently dropping
  any prior agenda or nominated item; private reader preference fields leaking
  into public front decisions; linking unknown `usage_record_ids`.
- **Blind labeling isolation:** arm ID, placement, rank, score, desk, or model
  identity leaking into a blind packet; blind packet order following arm or
  placement order; label referencing an unknown `blind_item_id` or carrying
  unblinded fields; unblinding while any inter-labeler dispute is unresolved or
  resolved after unblinding; dropping missing observations instead of reporting
  them; passing when informative incident count is below
  `min_informative_sample`.
- **Full usage and failed-work accounting:** out-of-window usage records;
  duplicate `record_id`; negative token counts or `cached + cache_write_5m +
  cache_write_1h > input_tokens`; unknown stage or status; non-succeeded record
  missing `error_class`; `(provider, model)` absent from the frozen authorized
  cost schedule (never silently priced at $0); double-counting shared work
  (`shared_work_id`); dropping zero-publication days or unattributed model
  overhead from daily or per-incident totals; certifying completeness when any
  required telemetry source is marked missing or partial.
- **No synthetic editorial scorer:** never compute importance scores,
  prominence weights, or synthetic editorial quality formulas.

## Belief and remaining error

Belief: Implementing the offline freeze, cut projection, decision audit, blind
labeling isolation, and usage accounting path now against real codebase schemas
(using `internal/newsroom/testdata/sports_geography.json` strictly to prove
development wiring) establishes the exact contract that production telemetry
exporters must populate before a real seven-day N0 holdout can be frozen.

Remaining error: Passing local tests on synthetic seven-day fixtures and the
development fixture proves the offline verification contract only; it does not
close the seven production telemetry gaps above, does not produce a real
seven-day holdout manifest, and makes no claim about live Paper quality or
cost.

## Clustering assessment after Helium BLOCK and DeepSeek SEND BACK reviews of `39704e2c3` (2026-12-29)

Independent reviews of `39704e2c38f8909562f37600544d6cd8a2126d31` returned
**BLOCK** (Gemini Helium: 10 blockers + 6 secondary findings) and **SEND BACK**
(DeepSeek: 8 blockers + 3 residual notes). Per AGENTS.md Rule 3, all findings
from both reviews were consolidated into four structural root causes before
writing fixes:

1. **Cluster A — Unverified consumer boundaries and self-attested rubric/audit artifacts (Helium #1, #2, #3, Sec #5; DeepSeek #1, #2, #4, #5).**
   Consumers (`CertifyHoldoutManifest`, `BuildBlindPacket`, `AuditBlindLabels`,
   `AccountUsage`, and CLI loaders) trusted self-hashed manifests, self-attested
   submission rubrics, or pre-computed `LabelAuditReport` files instead of
   reconstructing from verified inputs. Fix: freeze `LabelRubric` (including
   `min_informative_sample`, `min_labelers_per_item >= 2` for holdout,
   `allowed_sections`, `uncertainty_method`) in `IntakeStream` and `Manifest`
   (`rubric_sha256`) before labeling; require canonical intake bytes and call
   `VerifyManifest` at EVERY consumer (`CertifyHoldoutManifest`, `ProjectCut`,
   `AuditDecisions`, `BuildBlindPacket`, `AuditBlindLabels`, `AccountUsage`);
   reconstruct `LabelAuditReport` inside `AccountUsage` directly from verified
   `(BlindPacket, UnblindKey, BlindLabelSubmission)` inputs so no hand-edited
   denominator can bypass blinding or dispute checks; decode all CLI JSON
   inputs strictly (`DisallowUnknownFields`), verify `--intake` bytes directly
   against `InputSHA256`, and write `UnblindKey` with mode `0o600`.
2. **Cluster B — Blinding checks, dispute completeness, editorial denominators, and multi-edition lineage (Helium #4, #5, #6, #7, Sec #1; DeepSeek #3, #4, #5).**
   Raw JSON/ID substring scans caused false positives on legitimate prose and
   short IDs; `sameJudgment` omitted `secondary_sections`; single-labeler
   submissions made dispute detection vacuous; `DistinctCorrectlyCoveredIncidents`
   included false merges, unsupported citations, and wrong primary sections; and
   multi-edition metrics conflated continuing story revisions with redundant
   openings and duplicate top-10 publications with distinct lead-worthy recall.
   Fix: verify blinding structurally via strict JSON decoding and exact
   `"blind-<24hex>"` validation; compare `secondary_sections` in `sameJudgment`;
   require `>= manifest.Rubric.MinLabelersPerItem` distinct labelers per blind
   item (`>= 2` for `holdout_7d`); count an incident as correctly covered only
   when at least one item satisfies `!false_merge && citation_supported &&
   primary_section_matches`; track continuing story identity (`story_id`) so
   cross-edition revisions of one story are not counted as redundant openings
   while separate non-angle stories are; and measure cross-arm
   `TotalLeadWorthyIncidents` and distinct per-arm `LeadWorthyIncidentsInTop10`.
3. **Cluster C — Temporal coverage, quiet days vs missing monitoring, and upstream contracts (Helium #9, Sec #2, #3, #6).**
   Requiring `ArrivalCount >= 1` per day conflated quiet days with missing
   monitoring; raw arrival counts masked a 0-visible-capture stream; `AuditDecisions`
   allowed pending beat nominations to cross edition boundaries; and requiring
   non-empty `relay_kind` on all holdout arrivals conflicted with
   `internal/sourcegraph/attribution.go:78-80, 163-186`. Fix: introduce explicit
   per-day `DayMonitoring` (`observed` vs `missing`) on both `IntakeStream` and
   `UsageLedger`, fail closed on missing monitoring while admitting observed
   quiet/zero-usage days (`QuietDay: true` / `ZeroUsageObserved: true`), refuse
   succeeded calls with zero tokens (distinguishing missing token telemetry
   from failed 0-token calls), require `TotalVisibleCaptures > 0` across holdout
   editions, enforce edition closure before advancing edition index in
   `AuditDecisions`, and align `relay_kind` validation with
   `sourcegraph/attribution.go`.
4. **Cluster D — Usage attribution determinism, per-incident latency, strict decision linkage, and approved catalog pricing (Helium #8, #10, Sec #4; DeepSeek #6, #7, #8).**
   `AuditDecisions` allowed duplicate or cross-decision/cross-edition usage
   linking; `AccountUsage` dropped `ReferencedIncidents`-only records, made
   shared-work `Direct*` attribution depend on slice order, and omitted latency
   from `IncidentUsage` and `PerIncidentSummary`; and `DefaultAuthorizedCostSchedule`
   omitted active catalog models and Bedrock prefix/separator normalization
   while silently skipping `opencode-go/step-5-preview-free`. Fix: enforce 1-to-1
   unique, uniform-arm, in-window, matching `DecisionID`/`EditionID` linkage in
   `AuditDecisions`; separate unshared `PerIncident` (`Direct*` including
   latency) from order-independent `SharedWork` (preserving
   `ReferencedIncidents`-only records); include cumulative and call latency
   (plus backlog depth/queue-wait p95) on `PerCorrectlyCoveredIncident`; build
   `DefaultAuthorizedCostSchedule` exclusively from existing approved sources
   (`internal/llmcost.KnownModels()`, `internal/modelcatalog.SupportedModels()`,
   and `internal/embedder.ModelHash`) with gateway-compatible Bedrock prefix
   and separator normalization (still strict exact-provider matching) and check
   all five rate fields on `:free` overrides.

### Documented disagreements and design choices

- **Disagreement with Blocker #9's proposed fix ("bound `available_at` against `window_end`"):**
  Rejecting arrivals whose `available_at >= window_end` would exclude legitimate
  late-available evidence from the arrival log (for example, a capture delivered
  at `23:55Z` on day 7 whose vector finishes at `00:05Z` on day 8). Instead of
  dropping late evidence, `FreezeIntake` retains all arrivals with
  `arrived_at ∈ [window_start, window_end)` in the intake log, keeps them
  strictly invisible at every cutoff where `clock < available_at`, records
  `LateAvailableAfterWindowEnd` and per-day `VisibleArrivalCount` explicitly in
  `Manifest`, and refuses `CertifyHoldoutManifest` when `TotalVisibleCaptures == 0`.
- **Quiet days vs missing monitoring (Secondary #6):** Rather than imposing an
  invented per-day minimum arrival quota, `holdout_7d` requires explicit
  `DayMonitoring` (`status: "observed"`) for every consecutive UTC day plus at
  least one scheduled edition cutoff per day. Missing monitoring fails closed;
  an observed quiet day with `0` arrivals passes honestly and is flagged
  `quiet_day: true`.
- **Remaining gaps:** All seven production telemetry gaps (`GAP-N0-1` through
  `GAP-N0-7`) remain open; no production exporter, runtime telemetry writer, or
  real seven-day holdout artifact exists yet.

