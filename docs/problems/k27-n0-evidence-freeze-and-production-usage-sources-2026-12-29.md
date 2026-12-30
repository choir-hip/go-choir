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

## Structural assessment after Gemini Helium SEND BACK and DeepSeek BLOCK/SEND BACK re-reviews of `98b2c5af64` (2026-12-29)

Independent re-reviews of `98b2c5af649c013881b617eb2ab96065f5ee0e96` returned
**SEND BACK** (Gemini Helium: 3 blockers + 1 dissent + CLI/version notes) and
**BLOCK / SEND BACK** (DeepSeek: 5 blockers + dissent + remaining custody
notes). Prior claim `20261229T1432Z-k27-n0-freeze-post-helium-review`
(`p: 0.72`) is settled `false` (`brier: 0.5184`). Rather than applying local
point patches, this assessment consolidates all eight blockers from both
reviews into five structural invariant gaps across module boundaries:

1. **Invariant Gap 1 — Self-attested blind key/label custody and missing packet-to-key/manifest binding (Helium #2, DeepSeek #1).**
   `VerifyBlindPacketIsolation` verified self-hashes and `BlindItemID`
   bijection, but never checked `packet.Items[i].EditionID == key.Entries[i].EditionID`,
   nor did `AuditBlindLabels` (or `AccountUsage` via it) re-verify every
   `BlindItem`'s `EditionID`, `EditionClock`, and `CitedCaptures` against the
   reconstructed `Manifest`, nor was `UnblindKey`'s `KeySHA256` or the
   pre-unblinding label submission committed outside the editable artifacts
   themselves.
   - **Structural fix:** Introduce external custody precommit records:
     (a) `BlindCustodyCommitment` (`choir.k27-n0-blind-commitment.v1`), emitted
     by `BuildBlindPacket` / `blind-pack --commitment-out` with ZERO secret
     mappings and pinning `ManifestSHA256`, `RubricSHA256`, `PacketSHA256`, and
     `KeySHA256` before labeling starts; and (b) `BlindLabelCustodyReceipt`
     (`choir.k27-n0-label-custody.v1`), emitted by `SealBlindLabels` /
     `seal-labels --receipt-out` (which NEVER takes `UnblindKey`) pinning
     `SubmissionSHA256` (labels, resolutions, rubric, packet) and `SealedAt`
     strictly before unblinding. Introduce `VerifyBlindPacketAgainstManifest`
     and enforce the full chain (`canonicalIntake -> Manifest -> BlindPacket <->
     UnblindKey -> BlindCustodyCommitment -> BlindLabelCustodyReceipt ->
     BlindLabelSubmission`) in `BuildBlindPacket`, `AuditBlindLabels`, and
     `AccountUsage`, with `itemEditionTime < resolvedAt < sealedAt < unblindedAt`,
     case-folded `LabelerID` uniqueness, and independent adjudicator checks.
   - **Custody boundary limitation (explicit):** Offline JSON files on one host
     still depend on an external append-only custody log (e.g., git commit or
     separate evaluator store) to bind `BlindCustodyCommitment` and
     `BlindLabelCustodyReceipt` against a simultaneous all-file rewrite; this
     package separates and enforces those exact commitment artifacts by
     construction.

2. **Invariant Gap 2 — Opening lineage, valid side angles, and incident cleanliness lacked exact algebraic invariants (Helium #1, Dissent #1).**
   - Counting `invalidAngles` whenever `validAngles > 0` falsely penalized a
     legitimate `(main story [separate_angle_valid=false], valid side angle
     [separate_angle_valid=true])` pair as 1 redundant opening. Under K27,
     every `separate_angle_valid == true` story is a justified separate angle
     (0 redundancy), and among `separate_angle_valid == false` stories on the
     same incident, at most 1 is the primary base opening; redundancy is
     strictly `max(0, nonAngleCount - 1)`.
   - Allowing duplicate `(arm_id, edition_id, story_id)` and using
     `anyValidSeparateAngle` let an arm evade `RedundantOpenings` by repeating
     one `story_id` in the same edition, reusing a `story_id` across unrelated
     incidents, or poisoning a `story_id` history with one `true` appearance.
     Fix: enforce unique `(arm_id, edition_id, story_id)` in both
     `BuildBlindPacket` and `VerifyBlindPacketIsolation`; compute continuing
     lineage runs per `(arm, story_id)` in canonical manifest edition order so
     switching incidents breaks the lineage run; and require **all** observed
     appearances in a lineage run to have `separate_angle_valid == true` to
     exempt it from the non-angle opening count.
   - Adopting Helium's Dissent #1 (Tel Aviv citation-drop / false-merge failure
     mode): tighten `DistinctCorrectlyCoveredIncidents` to strict clean-only
     (an incident is correctly covered only when the arm has >= 1 observed item
     on it AND every observed item by that arm on that incident satisfies
     `!false_merge && citation_supported && primary_section_matches`), while
     also reporting `DistinctEverCleanIncidents` and factual `LeadChoicesCount`
     / `LeadChoicesWorthyCount` / `LeadChoicesUnworthyCount` from
     `UnblindKeyEntry.IsLead` (still zero synthetic importance scoring).

3. **Invariant Gap 3 — Decision-stage usage records had optional identity fields and unbounded edition clocks (Helium #3, DeepSeek #4).**
   Allowing empty `DecisionID` or `EditionID` on `beat_decision` /
   `front_decision` records let untagged decision calls bypass reverse checking
   and cross edition boundaries, while checking non-empty `DecisionID` on all
   stages blocked downstream `research_work`/`writing`/`scoring` records from
   recording decision lineage.
   - **Structural fix:** Make `DecisionID` and `EditionID` mandatory (non-empty
     and verified against `manifest.Editions` and edition window
     `(prevEditionClock, editionClock]` for `editionIndex > 0` or
     `[winStart, editionClock]` for `editionIndex == 0`) on EVERY
     `beat_decision` and `front_decision` record in BOTH `AuditDecisions` and
     `AccountUsage`. In `AuditDecisions`, require a strict 1-to-1 bijection
     between decision `UsageIDs` and ALL `beat_decision`/`front_decision`
     records in the ledger (including failed/retried attempts for that
     decision), while permitting downstream stages (`research_work`, `writing`,
     `scoring`, `capture_matching`, `embedding`, `overhead`) to carry optional
     `DecisionID` (verified to exist in the decision transcript) and optional
     `EditionID` (verified to exist in `manifest.Editions`, and not preceding
     the referenced decision's edition).

4. **Invariant Gap 4 — Silent catalog price omissions, wrong local embedder identity, and optional acceptance denominator (DeepSeek #3, #5).**
   - `DefaultAuthorizedCostSchedule` silently skipped active catalog models
     absent from `internal/llmcost` (including `opencode-go/step-5-preview-free`,
     `opencode-go/glm-5.3-flash`, `opencode-go/muse-spark-1.3-contributor`,
     `opencode-go/hy3`, `opencode-go/qwen3.7-max`,
     `opencode-zen/muse-spark-1.3-contributor-free`) with no explicit
     unresolved inventory, allowed a holdout to pin an unpriced model in
     `model_versions`, and scheduled `local/embeddinggemma-300m` instead of the
     actual `internal/embedder/embedder.go:28-30,166` served model
     `"embeddinggemma-2"` (`embeddinggemma-2-Q8_0.gguf`, full
     `embedder.ModelHash`).
     - **Structural fix:** Record `UnresolvedActiveModels` explicitly on
       `CostSchedule` (and expose `UnresolvedActiveCatalogModels()` plus
       `GAP-N0-8-UNPRICED-ACTIVE-CATALOG-MODELS` in `KnownProductionSourceGaps()`)
       with ZERO invented rates; require every `holdout_7d` `model_versions`
       entry to name a `<provider>/<model>` present in `CostSchedule`; and
       replace `embeddinggemma-300m` with actual `local/embeddinggemma-2`,
       `local/embeddinggemma-2-q8_0.gguf`, and `local/<embedder.ModelHash>`
       citing full `embedder.ModelHash`.
   - `AccountUsage` and CLI `account-usage` previously succeeded with
     `blindInputs == nil`, emitting a `UsageReportSchema` document with no
     `per_correctly_covered_incident` denominator.
     - **Structural fix:** Make `AccountUsage` **refuse** `blindInputs == nil`
       and mark acceptance reports `acceptance_eligible: true` with chained
       `label_audit_sha256`, `commitment_sha256`, and `label_receipt_sha256`.
       Separate denominator-free diagnostics into `AccountUsageDiagnostic`
       using distinct schema `choir.k27-n0-usage-diagnostic.v1`,
       `acceptance_eligible: false`, and `non_acceptance_reason`, accessible
       on the CLI ONLY via explicit `--diagnostic-without-labels`.

5. **Invariant Gap 5 — CLI key custody/refusal on existing paths, version values, and explicit evidence limitations (Helium notes, DeepSeek #2).**
   - **Reject existing `--key-out` outputs:** `blind-pack` checks `os.Lstat`
     and opens `--key-out` strictly with `os.O_WRONLY|os.O_CREATE|os.O_EXCL` at
     `0o600` (+ `f.Chmod(0o600)`), failing closed on any pre-existing file
     (including `0644`), symlink (even dangling), or directory, and never
     leaving `--packet-out` or `--commitment-out` behind if `--key-out` fails.
     Added `--salt-file` to avoid CLI argv salt exposure, and made `cut
     --edition` match exact `EditionID` before integer index fallback.
   - **Version values:** Validate both keys AND values of `JudgeVersions` and
     `ModelVersions` (plus all `FreezeScope` fields and `UncertaintyMethod`) in
     `holdout_7d` to refuse `development_fixture`, `none`, `unknown`,
     `unpinned`, `tbd`, `todo`, `placeholder`, and `development-wiring-only`.
   - **Exhaustive arrival partitioning and evidence limitations:** Partition
     every arrival delivery exhaustively into `VisibleArrivalCount`
     (`eff <= lastEditionClock`), `AvailableAfterLastEdition`
     (`lastEditionClock < eff < winEnd`), and `LateAvailableAfterWindowEnd`
     (`eff >= winEnd`) so zero deliveries fall between counters. Switch
     `percentileInt64` to nearest-rank `ceil(n*pct)-1` so tail p95 latency
     never under-reports small samples. Document in `gaps.go` and docs that:
     (a) `GAP-N0-3` future exporter must emit `provider: "typesafe"` for Jev
     even though gateway transports Jev via OpenRouter; (b) unresolved active
     catalog models (`GAP-N0-8`) intentionally fail closed until
     `internal/llmcost` has approved list rates; (c) matured-horizon forecast
     calibration vs neutral predictions and bootstrap uncertainty intervals are
     downstream of N0 once real holdout runs and blind labels exist; and (d)
     production telemetry gaps `GAP-N0-1`..`GAP-N0-8` remain open, so no real
     seven-day holdout artifact exists yet.

## Rule 7 Structural Assessment & Architectural Shift after Round-3 Non-Convergence on `aebff2364e` (2026-12-29)

Independent reviews of `aebff2364e7332db54cb492ed721597b8a3e349f` returned
**BLOCK / SEND BACK** from DeepSeek (4 blockers) and **ACCEPT WITH OBJECTIONS**
from Gemini Helium (4 objections including `blind-pack` partial failure
cleanup). Prior claim `20261229T1455Z-k27-n0-freeze-round2-re-review`
(`p: 0.62`) is settled `false` (`brier: 0.3844`).

Per **AGENTS.md Rule 7** ("Three rounds without convergence: stop patching.
Write a structural assessment and change the approach"), we stop adding point
guards to piecemeal helpers and diagnose the root cause of three rounds of
non-convergence:

### Why three rounds of incremental patching did not converge

Every prior round tried to make `AccountUsage` emit `acceptance_eligible: true`
while keeping holdout certification (`CertifyHoldoutManifest`), decision
auditing (`AuditDecisions`), catalog authorization (`DefaultAuthorizedCostSchedule`),
and external custody anchoring (`BlindCustodyCommitment` /
`BlindLabelCustodyReceipt`) as separate optional steps or offline self-hashed
files. That split architecture guaranteed recurring acceptance bypasses:

1. **Offline bundles asserted acceptance eligibility.** `AccountUsage` emitted
   `acceptance_eligible: true` on `WindowDevelopment` fixtures and on purely
   offline JSON bundles whose hashes could all be rewritten together in a
   coordinated full-bundle rewrite (`UnblindKey` + `BlindCustodyCommitment` +
   `BlindLabelCustodyReceipt` + `BlindLabelSubmission`) with no external
   append-only anchor or authority-attested chronology.
2. **Pricing and pin authority was caller-supplied and cross-provider.**
   `holdout_7d` validated `ModelVersions` against the intake-supplied
   `CostSchedule` rather than the exact repository-authorized schedule, did not
   validate `JudgeVersions` against `CostSchedule` at all, allowed callers to
   omit `UnresolvedActiveModels`, and built `DefaultAuthorizedCostSchedule` /
   `UnresolvedActiveCatalogModels` via `llmcost.LookupProviderPricing` which
   silently falls back cross-provider (`opencode-go/deepseek-v4.1-flash`
   borrowing `deepseek/deepseek-v4.1-flash`, `chatgpt/gpt-6-luna` borrowing
   `openai/gpt-6-luna`).
3. **Decision-transcript linkage was disconnected from usage acceptance.**
   `AccountUsage` never received or verified `[]ModelDecision`, allowing
   arbitrary non-empty `DecisionID` strings on `beat_decision` /
   `front_decision` records to pass acceptance without an audited decision
   transcript over the same ledger.
4. **CLI multi-output commit lacked full rollback.** `blind-pack` created
   `--key-out` and renamed `--commitment-out` before renaming `--packet-out`;
   if the final `--packet-out` rename failed, `--key-out` and `--commitment-out`
   were left orphaned on disk and blocked retry.

### Architectural Change: One Single Acceptance Boundary

Replace piecemeal acceptance claims with **one single acceptance boundary**:

1. **Offline bundles NEVER assert eligibility.** `AccountUsage` and
   `AccountUsageDiagnostic` are strictly offline accounting helpers and ALWAYS
   emit `acceptance_eligible: false` with an explicit `non_acceptance_reason`.
   No offline file bundle alone can ever produce `acceptance_eligible: true`.
2. **Single acceptance entry point (`EvaluateAcceptance`).**
   `EvaluateAcceptance(in AcceptanceInputs, authority CustodyAnchorVerifier) (AcceptanceReport, error)`
   is the sole gate that can emit `AcceptanceReportSchema`
   (`choir.k27-n0-acceptance-report.v1`) with `acceptance_eligible: true`. It
   enforces ALL FIVE prerequisites atomically in one call:
   - **Certified holdout:** Calls `CertifyHoldoutManifest(in.Manifest, in.CanonicalIntake)` (refusing `WindowDevelopment` fixtures and any uncertified manifest).
   - **Exact-provider authorized catalog (including judges & unresolved inventory):**
     `DefaultAuthorizedCostSchedule` and `UnresolvedActiveCatalogModels` use
     strict exact-provider matching against `internal/llmcost.KnownModels()`
     with zero cross-provider fallback (explicitly listing
     `opencode-go/deepseek-v4.1-flash` and `chatgpt/gpt-6-luna` alongside the 6
     unpriced catalog models — zero invented rates). On `holdout_7d`,
     `Manifest.CostSchedule` must match `DefaultAuthorizedCostSchedule()`
     byte-for-byte (`CostScheduleSHA256`, including the full
     `UnresolvedActiveModels` inventory), and BOTH `ModelVersions` AND
     `JudgeVersions` must resolve on exact provider in that authorized schedule.
   - **Decision transcript audited against the same ledger:** Requires non-empty
     `in.Decisions` and runs `AuditDecisions(in.Manifest, in.CanonicalIntake,
     in.Decisions, &in.UsageLedger)` on the identical manifest, canonical intake,
     and usage ledger (also rejecting whitespace-padded IDs and checking
     downstream `DecisionID` records even when `EditionID` is omitted).
   - **Blind labeling isolation & clean-only denominator:** Reconstructs
     `LabelAuditReport` and `UsageReport` directly from verified
     `in.BlindInputs` over the identical manifest and canonical intake.
   - **Independent external custody anchors & verified chronology:** Requires a
     non-nil `CustodyAnchorVerifier` authority plus two external anchors
     (`CommitmentAnchor` pinning `BlindCustodyCommitment.CommitmentSHA256`, and
     `LabelReceiptAnchor` pinning `BlindLabelCustodyReceipt.ReceiptSHA256`)
     verified by the same independent authority with strict append-only log
     ordering (`0 < comm.LogIndex < rcpt.LogIndex`) and authority-attested
     chronology:
     `maxItemEditionClock < comm.AnchoredAt < resAt (if any) < receipt.SealedAt <= rcpt.AnchoredAt < sub.UnblindedAt`.
     If `authority == nil`, `EvaluateAcceptance` **withholds eligibility
     entirely** (`acceptance_eligible: false`, non-nil error) and NEVER invents
     local trust.
3. **Honest offline CLI & transactional `blind-pack` cleanup.**
   - Add `choir-k27-freeze evaluate-acceptance` which runs every offline check
     through `EvaluateAcceptance(..., nil)` and explicitly withholds
     eligibility (`acceptance_eligible: false`, exit non-zero) until an
     independent external custody authority (`GAP-N0-9-EXTERNAL-CUSTODY-ANCHOR-AUTHORITY`)
     is wired.
   - Make `blind-pack` roll back ALL newly created outputs (`--key-out`,
     `--commitment-out`, `--packet-out`, and all staged temp files) if ANY
     commit step fails, leaving zero orphans and permitting clean retry.


### Output ownership and downstream time

The acceptance review at 7b5db0f206 found two independent gaps. A preflight
path check cannot reserve a filename. Test aliased paths and competing
creators, and publish all three files with exclusive filesystem operations.
Separately, downstream activity must respect the prior decision cutoff even
when the caller names an edition. Exercise both forms of the same early row.

The next review found that summaries can coincide across distinct decisions
or ledger IDs. Bind both typed inputs in full. Pricing prefix matching also
admitted unpinned holdout models. Require exact entries and exclude latest
aliases. Check downstream times against claimed editions, including records
referencing earlier decisions. Remove unused offline anchor options until a
real verifier exists. These checks cannot establish production custody.

## Capture clock reconciliation, December 30

The intake verifier binds supplied clocks but cannot tell whether a guest
fetch timestamp was substituted for host readiness. The host stores first
ingestion and readiness per capture. Its redelivery count and mutable last
seen clock cannot reconstruct ordered deliveries. The capture writer records a redelivery
when lookup finds an existing capture or another insert wins the race. Keep the delivery tape independent.

Before using any freeze, check a single public owner and computer against
an exact, ordered copy of readiness responses for the requested IDs. Refuse
a missing, extra, duplicate, private, moved, stale, waiting or clockless
record, cursor damage, a write error, inconsistent counts, substituted
availability, or an intake/manifest mismatch. Exercise both stored vectors
and refusals, repeated deliveries and availability after the holdout.
These checks cannot establish the completeness of the supplied delivery
population, authenticity of the copy or continuity across process restarts.

Review found that a page and selector could agree while the frozen owner
scope disagreed. Matching opaque IDs on both sides could also hide the wrong
capture kind or owner. Refreeze each bad case with matching pages. Require a
single owner binding, canonical web capture IDs, producer clock precision
and the recorded model and refusal vocabulary. These checks cannot prove
that the supplied key came from the original source.

## Local scope custody, December 30

Canonical web capture IDs carry a reversible owner component. Freeze
canonical intake and desk cut files contain those IDs. The manifest also
identifies the computer. stageAtomicFile explicitly changed the private
temporary file to mode 0644 before writing, even under a restrictive
umask. Require mode 0600 on all three file outputs. This cannot change
permissions on older copies, redirected stdout or independently supplied
inputs. Keep those in a private working directory.

## Shared scope contract

Three checks depend on one identity invariant. The intake producer must
declare a single owner, all capture IDs must bind that same owner and
the operator's expected owner must match. A CLI-only digest leaves
ordinary freeze unaware of its meaning. Put the versioned scope and
canonical capture validation in newsroomfreeze. Keep general descriptive
scopes available for other workflows. Verify that an opaque ID, another
owner, an invalid kind or suffix and a malformed scope fail before a
readiness manifest exists. Separately refuse a claimed vector import
refusal, since the import writer only emits stored vectors.

Follow-up review found the same exposure in blind packet cited capture
IDs, and scope fields on commitments, decision audits, label receipts,
label audits, usage and acceptance reports. Selecting permissions at each
caller left these siblings inconsistent. Require private staging for
every file in this evidence tool and remove the caller's mode argument.
Test fresh and replaced reports as well as exclusive blind outputs.
