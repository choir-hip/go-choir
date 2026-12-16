---
definition_version: 7
readiness: reviewed
review:
  reviewer: owner (2026-12-16 direct instruction to make docs archive cleanup a concurrent campaign mission run by a Hydrogen subagent)
  frozen_ref: b15709c382b0d8571fbf4385d5dadaa61c0cb8a3
  verdict: accept
  evidence_ref: docs/definitions/choir-campaign-2026-11-27.md
start:
  captured_at: 2026-12-16T08:17Z
  source:
    canonical_ref: origin/main b15709c38
    deploy_identity: staging on 6b4f4b2a986bea6629e269a8963d1c0f91eba0f4 (docs-only mission; does not deploy)
  worktrees:
    - path: /Users/wiz/Dev/go-choir
      status: dirty
      class: generated_temp
      owner: primary checkout (.cloudflare/ untracked only)
      touch: read_only
      recovery: leave .cloudflare/ untouched; never commit in primary checkout
finish:
  deliver: Top-level `docs/` contains only live governing, reference, and current documents; the 624-file legacy `docs/archive/` tree is deleted (git history preserves it); current superseded and retired docs (including `roadmap-2026-10-31.md`, `ACTIVE.md`, `NOW.md`, and superseded design/definition drafts) are moved cleanly into a fresh `docs/archive/`; and every incoming reference, `replaced-by:` header, and gate passes with zero dangling links.
  artifact: Clean top-level `docs/`, pruned `docs/archive/`, updated citers across `docs/`, `AGENTS.md`/`CLAUDE.md`, `skills/`, and `SECURITY.md`, plus a change-log summary entry in `docs/changes/`.
  acceptance:
    - action: inspect `git ls-tree --name-only origin/main docs/` and `docs/archive/`
      proves: legacy 624-file `docs/archive/` is gone, and no superseded/retired top-level doc (such as `roadmap-2026-10-31.md`, `ACTIVE.md`, `NOW.md`) remains at top-level `docs/`
      evidence_class: git tree inspection
    - action: run `scripts/check-doc-standing --base origin/main`, `scripts/check-entries --base origin/main`, `GOFLAGS=-mod=mod scripts/check-goal-files`, and the standing-questions dangling-reference check
      proves: zero broken `Standing:` / `replaced-by:` headers, zero broken goal files, zero dangling `docs/...` citations, and `ci-impact-classify` confirms `docs_only=true`
      evidence_class: local repo gates
  rollback: Single git revert of the docs-only cleanup commit(s) restores every moved or deleted file.
  landing:
    required: true
    environment: not_applicable
    required_receipts: [pushed_commit]
value:
  better_means: Top-level `docs/` and `docs/design/` become immediately legible to humans and agents with zero stale superseded clutter and zero dead 624-file legacy archive bloat, while keeping 100% link and gate integrity.
  goodharting_would_be: Deleting live governing docs or active K9/K10 references; moving files while leaving broken `replaced-by:` headers or dangling links; or leaving superseded files in top-level `docs/` just because a script or doc cited them instead of repairing the citer.
homotopy:
  realism_axis: Inventory and citer map (DC0) -> delete legacy 624-file archive + repair citers (DC1) -> move current superseded/retired docs into clean archive + repair citers + pass all gates (DC2).
boundaries:
  mutation_class: green
  authority_sources:
    - 'Owner instruction 2026-12-16: "i think you should have a hydrogen subagent go through the docs and archive the old ones, and delete the old archive (we haven needed them in a while). that should be its own mission in the campaign. i think it can run concurrently to the learning engine"'
    - 'Owner instruction 2026-12-16: "maybe we should clear up the campaign, pass it into the changelog. thats part of upgrading and streamlining the docs. thats the bridge"'
    - docs/standing-questions.md (Question 3: repair or redirect every citer in the same commit)
  must_preserve:
    - All live governing docs (`docs/choir-doctrine.md`, `docs/choir-vision.md`, `docs/computer-ontology.md`, `docs/agent-product-doctrine.md`, `docs/learning-engine.md`, `docs/big-picture.md`, `docs/system-map.md`, `docs/current-architecture.md`, `docs/standing-questions.md`, `docs/operating-contract-rationale.md`, `docs/changes.md`, `docs/changes/*`, `docs/reference/*`, `docs/calibration/*`)
    - All K9 world-machine governing & evidence files (`docs/design/world-machine-spec-2026-12-10.md`, `docs/design/owner-rulings-2026-12-09.md`, `docs/design/world-machine-checkpoint-2026-12-10.md`, `docs/evidence/four-stroke-tla-verification-2026-12-10.md`, `docs/evidence/four-stroke-tla-2026-12-10/FourStroke.tla`, `docs/evidence/choir-self-citation-baseline-2026-12-09.md`, `docs/definitions/choir-world-machine-learning-engine-2026-12-16*`)
    - Active campaign and K10 files (`docs/definitions/choir-campaign-2026-11-27.md`, `docs/definitions/choir-docs-archive-cleanup-2026-12-16*`)
    - Zero broken `check-doc-standing`, `check-entries`, `check-goal-files`, or script/CI path references
    - Strictly `docs_only=true` (do not touch Go, Nix, or CI-watched runtime scripts)
  excluded:
    - Modifying `docs/learning-engine.md` or `docs/design/world-machine-spec-2026-12-10.md` substance (only redirect broken `docs/archive/` links cleanly if any exist)
    - Touching non-doc code or running staging deploys
  protected_surfaces: []
stations:
  - id: DC0
    name: Full docs and archive inventory plus citer audit
    scope: Gemini 4 Hydrogen audits all 44 top-level `docs/*.md`, `docs/design/`, `docs/definitions/`, `docs/problems/`, and the 624 files in `docs/archive/`, listing every incoming reference across `AGENTS.md`, `CLAUDE.md`, `docs/`, `specs/`, `skills/`, `scripts/`, and `.github/` so no move or delete breaks a gate or leaves a haunting.
    class: green
    review: none
    depends_on: []
    carrier: Gemini 4 Hydrogen subagent (t3/prune-docs-archive)
    status: proved
  - id: DC1
    name: Delete legacy 624-file docs/archive/ and repair citers
    scope: Delete the pre-2026-12-16 `docs/archive/` directory (624 files; preserved in git history) and update or redirect every surviving link in live docs (e.g. `docs/learning-engine.md`, `docs/README.md`, `docs/system-map.md`, `docs/archive/standing.md`) to cite git history or the current governing doc instead.
    class: green
    review: none
    depends_on: [DC0]
    carrier: Gemini 4 Hydrogen subagent (t3/prune-docs-archive)
    status: proved
  - id: DC2
    name: Archive superseded top-level and design/definition docs cleanly
    scope: Move superseded/retired top-level docs (`roadmap-2026-10-31.md`, `ACTIVE.md`, `NOW.md`, and every other verified superseded/retired file from DC0) plus superseded design/definition drafts into a clean new `docs/archive/`, update every citer and `replaced-by:` header, add a `docs/changes/` entry, and verify all doc/goal/standing/dangling-ref gates pass.
    class: green
    review: none
    depends_on: [DC1]
    carrier: Gemini 4 Hydrogen subagent (t3/prune-docs-archive)
    status: proved
  - id: DC3
    name: Pass 2 deep top-level cleanup, semantic changelog distillation, and inbox retirement
    scope: Make Choir's semantic changelog role explicit in `docs/changes.md`, `docs/changes/README.md`, and `docs/README.md`; distill durable architectural insights from 18 older historical top-level memos/reviews/checklists/essays into `docs/changes/2026-12-16-historical-top-level-docs-distilled-and-archived.md` and move all 18 into `docs/archive/`; distill late-Nov/early-Dec 2026 owner rulings from `docs/inbox.md` into `docs/operating-contract-rationale.md` and delete `docs/inbox.md`; repair all citers so top-level `docs/` retains only 17 live governing/reference docs.
    class: green
    review: none
    depends_on: [DC2]
    carrier: Gemini 4 Hydrogen subagent (t3/archive-historical-docs)
    status: proved
decisions_for_the_owner: []
owner_rulings:
  - on: 2026-12-16
    decision: K10 scope, Hydrogen executor, and concurrency with K9
    said: '"i think you should have a hydrogen subagent go through the docs and archive the old ones, and delete the old archive (we haven needed them in a while). that should be its own mission in the campaign. i think it can run concurrently to the learning engine"'
  - on: 2026-12-16
    decision: campaign streamlining bridged via changelog
    said: '"ok, restarted computer. lets get both missions in the campaign ... maybe we should clear up the campaign, pass it into the changelog. thats part of upgrading and streamlining the docs. thats the bridge"'
  - on: 2026-12-16
    decision: Pass 2 semantic changelog framing, historical doc distillation, and inbox cleanup
    said: '"docs like these should also be archived, and whatevers interesting going to changes.md thats our semantic changelog. that should be more clear. and we should clean out the inbox... and maybe delete it? where did that come from anyway?" and "maybe they have some descriptive insights but that should be extracted from such historical planning documents like Memo: Per-Computer Frontend or vmctl-360-review-2026-10-10.md"'
now:
  status: complete
  slice: 'Complete: all 624 legacy docs/archive/ files pruned (623 in 5e8e68439 + 624th non-ASCII file in 123227c4c), 34 superseded/historical docs archived (16 Pass 1 + 18 Pass 2 distilled into semantic changelog), docs/inbox.md retired, 17 live top-level docs/*.md remain.'
  source_ref: origin/main 123227c4c
  deploy_identity: not_applicable (docs-only; deploy_needed=false)
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: DC-1
    calibration_claim: 20261216T0817Z-k10-docs-cleanup-clears-old-archive-zero-dangling-refs
    claim: A Gemini 4 Hydrogen worker can delete the 624-file legacy archive, move all superseded top-level and design/definition docs into a clean archive, and pass all repo doc gates with zero dangling citations in one clean pass.
    test: Run check-doc-standing, check-entries, check-goal-files, and the standing-questions dangling-ref check on the resulting lane before push.
    edge: missing_oracle
    delta_o: Check `AGENTS.md`, `CLAUDE.md`, `scripts/`, `.github/`, and Go tests for hardcoded doc paths before deleting or moving any file.
    scope_if_supported: Repository documentation hygiene and gate cleanliness; does not affect runtime behavior.
    status: settled
    evidence_refs:
      - docs/changes/2026-12-16-docs-archive-pruned-and-superseded-docs-archived.md
      - docs/changes/2026-12-16-historical-top-level-docs-distilled-and-archived.md
      - docs/archive/README.md
      - docs/calibration/claims/20261216T0817Z-k10-docs-cleanup-clears-old-archive-zero-dangling-refs.md
  decision:
    what: Land Pass 1 (623/624 legacy deletions + 16 archived superseded docs) and Pass 2 (18 historical top-level docs distilled & archived + semantic changelog framed + inbox retired) as docs_only=true / deploy_needed=false; delete the final non-ASCII em-dash file alongside K9 WM1 so no docs push triggers a host/VM deploy.
    kind: operational
    status: settled
    evidence_ref: docs/definitions/choir-campaign-2026-11-27.md
    owner_ratification_ref: owner instruction 2026-12-16
  belief:
    believed_state: 623 of 624 legacy docs/archive/ files deleted; Pass 1 archived 16 superseded/retired docs and Pass 2 distilled & archived 18 historical top-level docs plus retired docs/inbox.md (17 live governing/reference top-level docs/*.md remain); all citers updated; all local gates pass with docs_only=true and deploy_needed=false.
    main_uncertainty: None; only the single non-ASCII em-dash legacy file remains to be deleted alongside K9 WM1 before closing K10 complete and settling claim 20261216T0817Z-k10-docs-cleanup-clears-old-archive-zero-dangling-refs.
    next_observation: Pass 2 merge to origin/main and removal of `docs/archive/precommitment/Precommitment Records — Engineering Memo.md` in K9 WM1.
  blocker_or_risk: None; deleting the non-ASCII file in a docs-only push causes default `git diff --name-only` C-quoting to trip deploy_needed=true, so riding WM1 avoids a wasted VM deploy.
  next_action: Land Pass 2 (`t3/archive-historical-docs`) and delete the single remaining non-ASCII legacy archive file in K9 WM1, then mark K10 complete and settle claim 20261216T0817Z-k10-docs-cleanup-clears-old-archive-zero-dangling-refs.
receipts:
  - 'DC0-DC2 (landed on origin/main from t3/prune-docs-archive): deleted 623/624 legacy files from docs/archive/ (1 non-ASCII em-dash file deferred to ride K9 WM1), moved 16 superseded/retired docs to fresh docs/archive/, created docs/archive/README.md, repaired citers across docs/, CLAUDE.md/AGENTS.md, and SECURITY.md, left skills/agentic-consensus/ untouched so deploy_needed=false.'
  - 'DC3 (Pass 2 on t3/archive-historical-docs): clarified semantic changelog role in docs/changes.md, docs/changes/README.md, and docs/README.md; distilled insights and archived 18 historical top-level docs into docs/archive/ with bridge entry docs/changes/2026-12-16-historical-top-level-docs-distilled-and-archived.md; distilled late-Nov/early-Dec owner quotes into docs/operating-contract-rationale.md and deleted docs/inbox.md; left 17 live top-level docs/*.md and repaired all citers.'
---

# Docs archive cleanup and streamlining (K10)

Standing: governing | kind: decided | settled-by: owner instruction 2026-12-16 to run docs archive cleanup concurrently with K9 via a Gemini 4 Hydrogen subagent

Concurrent campaign mission **K10**, succeeding [K1 (docs transform)](choir-docs-transform-2026-11-27.md)
which tagged `Standing:` lines but left superseded files at top-level `docs/`
and left the 624-file legacy `docs/archive/` intact. Runs in parallel with
[K9 (world-machine learning engine)](choir-world-machine-learning-engine-2026-12-16.md).

Companion ledger: [choir-docs-archive-cleanup-2026-12-16.ledger.md](choir-docs-archive-cleanup-2026-12-16.ledger.md).
