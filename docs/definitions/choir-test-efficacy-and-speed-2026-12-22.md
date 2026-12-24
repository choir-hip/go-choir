---
definition_version: 7
readiness: executable
authority: 'owner rulings of 2026-12-22 ("ahhh, we should look into all of our tests. they take so much time. are they protecting us from bad code? not well enough. we can 10-100x our test efficacy, impact per line of code"; "tests 3 slice redesign need be its own mission; keep docs updated").'
review:
  reviewer: none (owner rulings of 2026-12-22 authorize this mission; each station carries its own yellow/orange review tier)
  frozen_ref: none
  verdict: none
  evidence_ref: docs/design/test-efficacy-and-speed-redesign-2026-12-22.md
start:
  captured_at: 2026-12-22T07:32Z
  source:
    canonical_ref: origin/main 3430aa4a7
    deploy_identity: 'staging serving a8a9dd8f1; P0 SQLite /health substrate fix bd1c196da running in Lane CI 50999356154.'
  what_is_true_now:
    - 'Surveyed test suite stands at 759,316 LOC across 3,018 files (668,612 Go test LOC vs 686,359 Go prod LOC; 14,897 Go tests), yet only 120 Go tests (0.81%) call `t.Parallel()` and tests hold 535 `time.Sleep` + 453 `time.After` waits.'
    - 'Fixture amplification re-runs full DB migrations hundreds of times per package (`testRuntime` 535 call sites, `radioRuntime` 267, `openTestStore` 368, `openTestPlatformStore` 155 = 310 Postgres DB creations), pushing GitHub Actions Go CI to 143m28s runner time and 18m26s wall clock.'
    - 'Six high-impact live production defects escaped to staging/Paper VM in December 2026 (`/health` on `s.db` + `RedriveFamilyStatus` full scan, 0/4,118 prominence `owner_private` label leak, `cb4a68cc4` live intake stop, 7.7 GiB OOM, `?section=opinion` PG planner trap, and `friedrich-merz` beat sweep mismatch) because existing tests check isolated components on toy fixtures instead of cross-component production invariants.'
  worktrees:
    - path: /Users/wiz/Dev/go-choir
      status: clean
      class: user_wip
      owner: primary checkout
      touch: forbidden
      recovery: never edit in the primary checkout; always work in lanes
    - path: /Users/wiz/Dev/go-choir/.lane/trees/docs-k22-test-efficacy-mission
      status: clean
      class: goal_candidate
      owner: mission authoring lane
      touch: goal_owned
      recovery: lane rm after landing
finish:
  deliver: 'The Choir test suite achieves 10-100x higher defect-catch efficacy per line in replaced clusters and 30-50% lower CI Go wall-clock time (`18m26s -> 9-13 min`) while removing 70-140k lines of redundant, slow, or brittle tests — grounded in six executable production-invariant harnesses that provably catch all six December 2026 production escapes.'
  artifact: 'Historical counterexample & six executable production-invariant harnesses (`TE1`); checkpointed SQLite & PostgreSQL template-DB fixture cloning, virtual-clock/signal discipline, global-state removal, `t.Parallel()` enablement, and refreshed CI shard weights (`TE2`); matrix consolidation and source-string test cleanup under a strict kill-preservation deletion rule (`TE3`).'
  acceptance:
    - action: run the TE1 historical counterexample & production-invariant harness against the six December 2026 broken revisions and their fixed revisions
      proves: every one of the six production defect families (SQLite write-conn/scan stall, IFC prominence leak, intake dead-letter cutover, dense-graph OOM scaling, Postgres planner trap, detector/promoter parity) fails reliably on its broken revision and passes on its fix
      evidence_class: CI + reproducible counterexample replay report
    - action: run the full GitHub Actions Go race CI workflow under `-shuffle=on` after TE2 and compare against baseline run 50983925134 (18m26s wall, 143m28s runner-time)
      proves: template-DB cloning, fake-clock waits, and `t.Parallel()` cut Go CI wall time by >= 30% with zero flakes or shared-state races
      evidence_class: GitHub Actions CI timing comparison + `-race -shuffle=on` run
    - action: audit TE3 deletions against the TE1/seeded-fault matrix
      proves: 70-140k redundant/brittle test lines removed with zero loss of fault detection on any historical defect, security negative, crash invariant, or migration path
      evidence_class: CI + before/after fault-catch & LOC report
  rollback: 'Each station lands independently behind review and CI and reverts cleanly by commit revert; no production runtime behavior is weakened.'
  landing:
    required: true
    environment: ci
    required_receipts: [pushed_commit, ci]
value:
  better_means: 'Distinct historical regressions and representative seeded faults caught per 1,000 maintained test lines rises sharply (10-100x in consolidated clusters), CI Go wall-clock and local builder test turnaround drop 30-50%+, and production escapes of cross-component invariants stop.'
  goodharting_would_be: 'Deleting tests to shrink LOC or speed up CI without proving equal-or-better fault detection; weakening `-race` or skipping real SQLite/Postgres planner checks; mocking away the exact SQL/IFC/replay boundaries where bugs actually live; or counting wall-clock variance from GitHub runner queues as code speedup.'
homotopy:
  realism_axis: 'six executable production invariants + counterexample proof (TE1) -> template-DB cloning + virtual clocks + t.Parallel() speed overhaul (TE2) -> kill-preserving consolidation & brittle source-text deletion (TE3)'
boundaries:
  mutation_class: 'yellow for test harnesses, fixtures, and scripts; orange if any runtime testability seam (clock injection, SQL boundary hook) touches production code; this goal-file commit is green'
  authority_sources:
    - 'owner ruling 2026-12-22: "we can 10-100x our test efficacy, impact per line of code"; "tests 3 slice redesign need be its own mission; keep docs updated"'
    - 'docs/design/test-efficacy-and-speed-redesign-2026-12-22.md (GPT-6.3 Astra Low baseline audit at 3430aa4a7)'
    - 'AGENTS.md: write failure list first, prefer end-to-end tests leaving rerunnable artifacts, never report a test passing without seeing it pass'
  must_preserve:
    - 'Every security negative, IFC exclusion test, Law L1-L9 invariant, crash-boot/planned-restart test, migration-history test, and real SQLite/Postgres EXPLAIN planner test'
    - 'Real cold-open and full-migration test coverage alongside template-DB cloning'
    - 'Zero weakened CI gates (`.github/ci-required-jobs`, `-race`, `check-guest-security-epoch`, `check-autoradio-native-boundary`)'
  excluded:
    - 'Replacing real SQLite/Postgres planner tests with in-memory mocks'
    - 'Deleting any test before its replacement proves equal fault-catch on the same historical or seeded defect'
    - 'Modifying Nix evaluation in this mission (tracked separately; Nix eval is 512s of CI)'
  protected_surfaces:
    - 'CI workflow and required job gates (`.github/workflows/ci.yml`, `.github/ci-required-jobs`, `scripts/go-test-runtime-shards`)'
stations:
  - id: TE0
    name: Baseline audit, mission K22 registration, and calibration claim
    scope: Read-only footprint/CI/escape audit at `3430aa4a7` (`docs/design/test-efficacy-and-speed-redesign-2026-12-22.md`), this K22 goal file, campaign registration, and claim `20261222T0732Z`.
    class: green
    review: none
    depends_on: []
    carrier: origin/main 4bb3d9ca5
    status: landed
  - id: TE1
    name: Six executable production invariants and historical counterexample harness
    scope: Build reusable harnesses (+1.5-3k LOC) for (1) SQL boundary inventory & skewed SQLite/Postgres EXPLAIN gates, (2) held-writer read-pool attribution, (3) generated arrival->consumer/duplicate/crash/replay equivalence, (4) IFC label-combination & Law L9 detector/promoter parity matrices, (5) dense-graph memory/allocation scaling bounds, and (6) replay verification against all six December 2026 production escapes.
    class: yellow
    review: one-seat
    depends_on: [TE0]
    carrier: origin/main bd0c32193
    status: landed
  - id: TE2
    name: Template-DB cloning, fake-clock waits, global-state removal, and t.Parallel()
    scope: Clone checkpointed SQLite and PostgreSQL template DBs instead of re-migrating hundreds of times per package; split pure decision tests off `testRuntime`/`radioRuntime`; replace `time.Sleep` scheduling waits with signals/virtual clocks; eliminate process-global fixture state so `t.Parallel()` runs cleanly under `-race -shuffle=on`; refresh `scripts/go-test-runtime-weights` from observed CI timings.
    class: orange
    review: one-seat
    depends_on: [TE1]
    carrier: 'TE2a e67d355b4, TE2b 4d98d0f51 and template-DB cloning 16d66a5b9 on origin/main (about 5% less Go CI runner time, so migrations are not the main cost); waits and t.Parallel() planned'
    status: working
  - id: TE3
    name: Kill-preserving test consolidation and brittle source-text deletion
    scope: Consolidate duplicated auth/routing/pagination/malformed-input examples into contract matrices and replace brittle source-string assertions (`69` AutoradioLab `readFileSync` files, `373` Go `ReadFile`/`ParseFile` files where behavioral/AST checks dominate), removing 70-140k redundant LOC strictly under the kill-preservation rule.
    class: yellow
    review: one-seat
    depends_on: [TE1, TE2]
    carrier: planned
    status: pending
decisions_for_the_owner: []
owner_rulings:
  - on: 2026-12-22
    decision: Make the 3-slice test efficacy & speed redesign its own campaign mission (K22)
    said: '"ahhh, we should look into all of our tests. they take so much time. are they protecting us from bad code? not well enough. we can 10-100x our test efficacy, impact per line of code" and "tests 3 slice redesign need be its own mission; keep docs updated"'
    read_as: 'Create dedicated mission K22 (`TE0`-`TE3`) executing Slice 1 (six executable production invariants + historical escape counterexample harness), Slice 2 (template-DB cloning, fake clocks, global-state removal, `t.Parallel()`), and Slice 3 (kill-preserving consolidation & deletion of 70-140k redundant/brittle test lines).'
now:
  status: working
  slice: 'TE1 (bd0c32193), TE2a (e67d355b4) and TE2b (4d98d0f51) are on origin/main. After TE2b, scripts/land took 56s for bcca62ac9 and 48s for d0ae2c171 (gates 13s) against 1,568s (gates 1,511s) before. Template-DB cloning landed as 16d66a5b9. Virtual clocks, t.Parallel() and TE3 are not started.'
  source_ref: origin/main d0ae2c171
  deploy_identity: 'staging d0ae2c171aad'
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: K22-C1
    calibration_claim: 20261222T0732Z-k22-test-efficacy-3slice-catches-6-escapes-and-cuts-ci-wall-time
    claim: Executing TE1-TE3 catches all six December 2026 production escape families in automated CI invariants while cutting Go race CI wall-clock time by >= 30% (18m26s -> <= 13m) and net maintained test LOC by >= 70,000 lines with zero regression in seeded/historical fault detection.
    test: Reproducible counterexample replay across the six broken SHAs, GitHub Actions Go race CI timing under `-shuffle=on`, and before/after fault-catch & LOC report.
    edge: independence
    delta_o: Measure startup/execution time separately from runner queue wait; delete a test only when its replacement kills the same historical or seeded fault.
    scope_if_supported: Go and Exact test suites and CI verification loop across go-choir.
    status: active
    evidence_refs:
      - docs/design/test-efficacy-and-speed-redesign-2026-12-22.md
      - docs/changes/2026-12-22-k22-te1-six-production-invariants.md
  decision:
    what: Build the six executable production invariants (TE1) first as an accountable safety net before accelerating fixtures/parallelism (TE2) and consolidating/deleting redundant test clusters (TE3).
    kind: architecture
    status: settled
    evidence_ref: docs/design/test-efficacy-and-speed-redesign-2026-12-22.md
    owner_ratification_ref: owner rulings 2026-12-22 ("tests 3 slice redesign need be its own mission")
  belief:
    believed_state: 'Baseline measured at 3430aa4a7. TE1 and the two small TE2 slices are on origin/main; landing is about 28 to 33 times faster on a green lane. The fixture, clock and parallelism work and TE3 are not started.'
    main_uncertainty: 'How much hidden global state exists across `agentcore` and `platform` tests when `t.Parallel()` and `-shuffle=on` are enabled in TE2, and how much runner-queue variance masks test-execution speedup on GitHub Actions.'
    next_observation: 'CI wall-clock time after template-DB cloning and t.Parallel().'
  blocker_or_risk: 'The CI wall-clock target (claim 20261222T0732Z) is untouched by the landing speedup and still unmeasured.'
  next_action: '1) Measure where Go CI time goes per test (waits, compile, fsync) before the next TE2 slice; 2) t.Parallel() where that shows waiting; 3) TE3 kill-preserving consolidation.'
receipts:
  - id: TE0-audit-2026-12-22
    boundary: define
    identity: origin/main 3430aa4a7
    proof_refs:
      - docs/design/test-efficacy-and-speed-redesign-2026-12-22.md
    rollback_ref: revert this docs commit
    disposition: baseline measured (759,316 test LOC; 0.81% t.Parallel(); 535/453/1 waits; 18m26s Go CI / 143m28s runner-time on run 50983925134; 6 production escapes mapped to executable invariants)
  - id: TE1-local-2026-12-22
    boundary: build
    identity: lane k22-te1-production-invariants on 0253e6a3d
    proof_refs:
      - scripts/verify-te1-counterexamples
      - docs/changes/2026-12-22-k22-te1-six-production-invariants.md
    rollback_ref: revert the TE1 commit
    disposition: 'built and proved locally (nine broken/fixed counterexample cases); not reviewed, not pushed, CI not run. The three defects that were open (two fixed by 0253e6a3d, one by e5b97601c) are fixed on origin/main; every TE1 invariant runs and passes with 0 skips.'
  - id: TE1-landed-2026-12-22
    boundary: implement
    identity: origin/main bd0c32193
    proof_refs:
      - scripts/verify-te1-counterexamples
      - docs/changes/2026-12-22-k22-te1-six-production-invariants.md
    rollback_ref: revert bd0c32193
    disposition: '17/17 invariants enforced with 0 skips; 9/9 historical counterexamples verified fail then pass; live on origin/main'
    landing:
      source_commit: bd0c32193
      ci_ref: 'lane CI 51031002109 (30/30, on the lane commit 41a7f4dfe)'
      deploy_ref: not_applicable
      environment_identity: e1d4d29e8f6b
      deployed_acceptance: not_applicable
---

# K22: Test suite 10–100× efficacy and speed redesign

Standing: governing | kind: decided | settled-by: owner rulings 2026-12-22

Active mission **K22** of [the campaign](choir-campaign.md), governed by the
baseline audit and 3-slice redesign in
[docs/design/test-efficacy-and-speed-redesign-2026-12-22.md](../design/test-efficacy-and-speed-redesign-2026-12-22.md).

Run with `/goal docs/definitions/choir-test-efficacy-and-speed-2026-12-22.md`.

## Summary of the three slices

1. **`TE1` (Safety first, +1.5–3k LOC):** Build six reusable production-invariant harnesses (SQL boundary & skewed `EXPLAIN` gates, held-writer read-pool attribution, arrival→consumer/duplicate/crash/replay equivalence, IFC label-flow & Law L9 detector/promoter parity matrices, dense-graph memory bounds) and prove every one catches its corresponding December 2026 production escape on the broken revision.
2. **`TE2` (Speed, −10–25k LOC):** Clone checkpointed SQLite and PostgreSQL template DBs instead of re-migrating hundreds of times; split pure decision tests off `testRuntime`/`radioRuntime`; replace `time.Sleep` waits with explicit signals/virtual clocks; eliminate process-global fixture state to enable `t.Parallel()` under `-race -shuffle=on`; refresh `scripts/go-test-runtime-weights`.
3. **`TE3` (Maintenance, −60–120k LOC):** Consolidate duplicated examples and brittle source-text assertions into contract matrices — strictly under the **kill-preservation deletion rule** (delete only after the replacement proves equal fault-catch on the same historical or seeded defect).
