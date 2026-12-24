# SDLC pathway for the current wave (2026-12-24)

Standing: undecided | kind: wanted | settled-by: owner review of this proposal, then the first measured Paper-throughput and docs landings that follow it

Draft for owner review before the 2026-12-24 system-definition updates are
landed on `main`. It records how the many open threads (Exact Web parity,
Exact Textures/RLM, resource efficiency/performance, and the two-model design
system) should converge without continuing to degrade Paper throughput or
produce drifting docs. It is a process proposal, not a behavior change.

## 1. What is happening now (observed)

- Several Claude Opus threads and design agents work concurrently across
  `frontend/`, `mobile/AutoradioLab/`, `internal/agentcore/`, texture and
  storage areas. Each lands through `scripts/land` or direct docs pushes.
- Every staging deploy that restarts the Paper costs boot passivation and
  index loading before routing and publishing resume; repeated landings during
  a measurement or feature window eat into Paper throughput.
- Measured at 2026-12-24 22:15Z on `main` `c334b1aff`:
  - health gate OK: staging == paper, HTTP 200 ready, 0 OOMs, RSS 3.79 GiB,
    disk 82.4%, newest story 9.8 min, 0 open alerts;
  - current-boot funnel at 22:14:38Z: `captures=266 events_routed=230
    corroboration_started=27 corroboration_found=27 two_outlet_ready=15
    texture_started=15 distinct_published=10 first_published=9`;
  - 30-minute delta 21:44:38Z → 22:14:38Z: `+48 captures, +41 events_routed,
    +5 two_outlet_ready, +5 texture_started, +4 distinct_published,
    +3 first_published` (about 4 published stories per 30 min; the owner
    reports Paper is still low-throughput and asks to resolve it before
    advancing);
  - dispatcher at 21:10 showed source agents `slots=4/4 due_agents=7..12`
    with waiters skipped up to 31 min.
- The docs tree has many overlapping new ideas and continuations; the
  2026-12-24 system definition is the current single frame, with pointer notes
  in the older designs. Docs are still Markdown in git, not yet Exact
  Textures tracking GitHub.
- A docs-only landing in `scripts/land` ran the full local `scripts/gates`
  suite (~16 min) despite AGENTS.md saying docs-like changes run only
  `check-entries`, `check-doc-standing` and `check-goal-files`; it was landed
  by direct push after those three checks passed.

## 2. Top priority and evaluator: Paper throughput (owner clarification, 2026-12-24)

Owner ruling: **prioritize Paper throughput, but do not block other work or
landings on it.** Throughput is the **evaluator** of the other work — for
example, own-story transclusion may itself affect throughput. Feature lanes
proceed and report their throughput impact instead of waiting for a clearance.

Owner throughput target: **3x–10x** current throughput. Find the absolute
ceiling of the existing token/inference budget and solve the architecture so
tokens become the bottleneck; the owner will provide more inference then.

Measured live baseline (2026-12-24 22:15Z–22:22Z, `main` `c334b1aff`):
- health gate OK; newest story 9.8 min; 0 alerts;
- current-boot funnel: `captures=266 events_routed=230 corroboration_started=27
  corroboration_found=27 two_outlet_ready=15 texture_started=15
  distinct_published=10 first_published=9`; 30-min delta about **4 distinct
  published stories per 30 min**;
- usage today 6,862 calls, $0 paid: luna 4,469 (107.1M in / 1.37M out / 94M
  cached), iceman-free 1,426 (32.2M / 1.49M / 24.2M cached), flint-free 967
  (33.8M / 0.84M / 16.9M cached), river 1; ~25.2k input (19.7k cached) and
  ~0.54k output per call, ~177M tokens/day;
- paid gateway defaults (platform-wide, UTC midnight reset): Bedrock $40/day,
  River $10/day, OpenRouter $5/day; `gpt-6-luna` (ChatGPT) and Synthetic are
  flat-rate subscriptions bounded by vendor rate limits; OpenRouter free is
  1,000 requests/day; last hour only 34 calls all iceman.

Implications:
1. **Owner for throughput:** the Resource Utilization Efficiency, Performance &
   Throughput orchestrator, coordinated with the lead. It records a
   problem/trace note, splits funnel losses (source activation slots/wait,
   capture → event routing, event → corroboration eligibility, two-outlet
   readiness, Texture slots/activation waits, model latencies/refusals, Paper
   restart/passivation windows, calls and tokens per story), precommits a
   baseline and 3x–10x target, lands the highest-yield fixes, and proves them
   live. Low throughput is a priority signal even when the health script says
   OK.
2. **Evaluator for every landing:** each landing names its expected throughput
   effect (calls/tokens/stories or restart time) and its measurement; the
   efficiency orchestrator/lead tracks the funnel so regressions or gains from
   other work (e.g., transclusion, citations, richer stories) are attributed,
   not hidden.
3. **Restarts:** batching related landings with `scripts/land-queue` or one
   train is still preferred to reduce Paper restart/passivation cost; note each
   planned restart in the measurement record so restart dips are not mistaken
   for regression or improvement. Restarts are a cost to minimize, not a ban.
4. **Feature work proceeds:** no feature landing waits on a throughput
   clearance. Throughput fixes and feature work both require live proof on
   staging/Paper where they touch runtime behavior, not unit tests alone.

Token ceiling estimate at today's cache profile (estimate, not measured cap):
Bedrock $40/day ≈ ~39k calls/day (~1.0B tokens) with cache (~14k calls without);
River $10/day ≈ ~10k calls/day (~270M tokens) with cache (~3k without);
OpenRouter paid $5/day varies by model; subscriptions add rate-limited headroom.
Paid caps alone give roughly ~50k calls/day (~1.3B tokens/day) vs 6.8k used
today: 3x (~21k calls/day) fits current spend; 10x (~69k calls/day, ~1.8B
tokens) sits near or beyond the current paid ceiling unless subscriptions carry
most threads or the architecture cuts calls/tokens per story. Free OpenRouter
(1k/day) is <2% of a 10x target.

## 3. Program structure and ownership

- **System frame:** `docs/design/choir-system-definition-2026-12-24.md` is the
  single product/system definition for this direction (levels, Autoradio chat
  and stream, Exact Textures, Choir Desk/repo desks, trust/Autocapital, paint
  tiers, open decisions). New designs point to it and keep their own scope;
  avoid adding overlapping orientation pages.
- **Lane ownership matrix:** each orchestrator declares the paths it owns and
  any collisions before starting; cross-cutting files (Exact Web contracts,
  `internal/agentcore`, prompts, texture, deploy/CI files) need explicit
  coordination. The lead keeps one open-lane and collision map.
- **Review seats:** unchanged from AGENTS: green/yellow no model review;
  orange one non-author seat; red two seats where a defect would be silent or
  irreversible; re-review after blocking findings; guest-security trailers
  only with a backing review.
- **Orchestrator roles:**
  - Exact Web / parity: Exact Web, AutoradioLab shared UI, Rothko fields,
    native glass/veil removal, paged icon grid and repo-desk entries.
  - Exact Textures / RLM: texture payloads, docs-as-textures, Choir Desk RLM,
    notes, Exact v2/write path.
  - Resource efficiency / performance: Paper throughput, Node/Paper resource
    use, storage/cold tier, CI/build time; owns the current throughput gate.
  - Two-model design system: Gemini 4 Neon + Opus 5.6 converge on the Rothko
    design system, paint tiers, veil and agent skill; implementation still
    goes through a normal lane and review.
  - Lead: owner liaison, program priority, collisions, deploy/throughput
    coordination, lane/checkout hygiene, and final reports.
- **Model cap (owner, 2026-12-24):** at most **two Opus orchestrators at a time**
  from now on; the existing Opus orchestrators were moved to Gemini 4 Neon
  after Claude rate limits. Prefer Gemini 4 Neon for orchestration; do not
  spawn a third Opus orchestrator.

## 4. Documentation workflow (and eventual Exact Textures)

For every idea/continuation:

1. **Record owner direction** in a dated design/definition doc under
   `docs/design/` with `Standing: undecided | kind: wanted | settled-by: ...`
   (or `governing | kind: decided` only once settled), retaining the original
   decisions and naming what it supersedes/continues.
2. **Update the affected existing docs with pointers** instead of duplicating
   them; promote settled governing changes into the authoritative doc.
3. **Design before build** where behavior/architecture changes; keep docs and
   code in separate commits/landings so docs review is cheap and code review
   has a spec.
4. **On implementation landing:** update `docs/current-architecture.md` and
   `docs/system-map.md` in the same change where facts change; add/update the
   `docs/changes/` entry (what/why/proof/replaced/undo); update or delete the
   design doc's standing.
5. **Before docs reach `main`:** owner/lead review of the SDLC pathway and the
   staged doc updates; fix the `scripts/land` docs-only path so docs-only
   landings run only the three local checks and skip CI/deploy as designed.
6. **Future state:** each doc becomes an Exact Texture, readable and
   listenable, automatically revised tracking GitHub; the Choir Desk RLM
   synthesises doc/code-change report textures and any added GitHub repo gets
   a repo desk. Until built, Markdown in git remains the source of truth and
   the system definition is the index.

## 5. Delivery checklist per change (existing rules tightened)

- Problem/evidence first (problem doc or traced measurement) for bugs/throughput.
- Precommit claim with probability, test and settle-by for experiments.
- Lane from `origin/main`; failure list/tests first; full uncached suite of
  touched and importing packages (or green lane CI on exact head).
- Change entry and class/rollback in commit subject; owner direction and
  expedite trailers where they apply.
- Land through CI/train, deploy, verify staging SHA, run
  `scripts/check-live-paper-health`, run deployed proof, settle the claim,
  sync primary, remove the lane.
- Measure/announce Paper restarts; do not land a stream of restarts during a
  throughput measurement window.
- Keep ignored detritus out of the primary checkout (no stale `vendor/`,
  stale binaries, or build caches copied into lanes); remove landed lanes.

## 6. Sequencing from here

1. Owner agrees/adjusts this SDLC pathway and the staged doc updates.
2. Efficiency orchestrator pursues the 3x–10x throughput target and maintains
   the funnel/token baseline as the evaluator; feature lanes proceed in parallel
   and report their throughput effect.
3. Land the updated system-definition doc(s) (trust/Autocapital primitive,
   paint tiers/veil) and this SDLC doc once agreed.
4. Other work proceeds on its own review/readiness: the batched Rothko
   field/design-system/veil/brushed-interior landing, own-story transclusion
   Stage 1 (then BlockTransclusion), the paged icon-grid/repo desks, then the
   24/7 stream / chat / Exact-Texture unification phases in the system
   definition's open-decisions order — each evaluated against Paper throughput.

## 7. Open questions for the owner

- What exact throughput target/measurement window should count as success
  (owner gave 3x–10x overall; pick the reporting metric and window)?
- Does the SDLC doc itself belong in `docs/design/` as proposed, or folded into
  `docs/design/choir-system-definition-2026-12-24.md` as a section?
- Should the staged docs land as one docs-only commit now that the no-block /
  evaluator ruling is recorded?
