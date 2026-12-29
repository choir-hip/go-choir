---
definition_version: 7
readiness: executable
authority: Owner assigned K23 and K27 together on December 29. Preserve existing delivery obligations. Each protected change needs separate review and proof.
review:
  reviewer: none (not reviewed as a file; each red station carries its own review)
  frozen_ref: none
  verdict: none
  evidence_ref: none
start:
  captured_at: 2026-12-22T14:15Z
  source:
    canonical_ref: origin/main e1d4d29e8
    deploy_identity: 'staging e1d4d29e8f6b; Paper VM e1d4d29e8f6b (scripts/check-live-paper-health, 2026-12-22 about 14:22Z)'
  what_is_true_now:
    - 'Until 2026-12-22 the ring walk skipped site-placed d@e, the only member of R0, so no walk finished and the cluster rollback baseline stayed at 8bc99ebd7491 (2026-12-07), 620 commits behind e1d4d29e8 (`git rev-list --count`).'
    - 'Walk walk-9m9xf2g1dfm0-1797945770 completed on e1d4d29e8 and /var/lib/go-choir/vm-state/ring-walk.json on Node B now holds e1d4d29e8f6b as the baseline.'
    - 'The Paper VM persistent disk read 87.9% used (warn at 85%, fail at 90%) at about 14:22Z.'
    - 'd@e had been wedged by a site route-projection 403 that left a self-development operation open; the lead cleared the spent apply before the walk, and the code repair is not on origin/main.'
  worktrees:
    - path: /Users/wiz/Dev/go-choir
      status: unknown
      class: user_wip
      owner: primary checkout
      touch: forbidden
      recovery: never edit in the primary checkout; work in lanes
finish:
  deliver: A feature wave can ship to the Paper and to d@e knowing that a bad release rolls back to a recent good one, that d@e does not wedge itself, that CI accepts what it built, and that the Paper has disk room.
  artifact: a ring-walk.json baseline that advances with each completed walk; d@e refreshing across deploys without a hand clear; a Paper VM below the disk warning line with a measured store composition
  acceptance:
    - action: read /var/lib/go-choir/vm-state/ring-walk.json on Node B after each deploy whose walk completes
      proves: the rollback target is the last completed release, with a site-placed computer in R0
      evidence_class: deployed proof
    - action: watch d@e across 3 consecutive deploys with no hand intervention
      proves: d@e does not auto-wedge on a site route-projection refusal
      evidence_class: deployed proof
    - action: read the SBOM baseline artifact upload and the accept job on the first main run after Slice B
      proves: CI acceptance compares against the run's own baseline, not an evictable cache
      evidence_class: CI
    - action: check completed flushes and waiting news after deploy and the minute-seven sweep with scripts/check-live-paper-health
      proves: corroborated events progress while single-source searches are pending
      evidence_class: deployed proof
    - action: run scripts/check-live-paper-health and inspect dbstat on an isolated restore of a sealed Paper snapshot
      proves: persistent disk is below 85% or the dominant table or blob store has a bound with evidence
      evidence_class: deployed proof
    - action: Compare authorized full, incremental and cold reads at the same sealed head and clock, then interrupt and restore on d@e
      proves: Identical evidence, outstanding subscriptions, revisions and edition decisions survive within measured resource budgets
      evidence_class: sealed manifests, reader inventory, resource profiles and d@e recovery receipts
  rollback: Restore compatible readers before reverting writers, preserve the validated tail and prevent duplicate effects. Each station lands independently and reverts by commit revert. Slice A keeps security_epoch 129 on revert; run memory already retired and actor content already blanked are not restored.
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: Feature landings stop waiting on a stale rollback target, a wedged drill computer, false-red CI or a full Paper disk.
  goodharting_would_be: A baseline that advances because unseen computers are counted healthy; d@e unwedged by hand and called fixed; disk percentage lowered once without knowing what grows; the health gate passing only because the warning was ignored.
homotopy:
  realism_axis: observe the site computer, then let it settle its own refusals, then measure and bound what fills the disk
boundaries:
  mutation_class: red
  authority_sources:
    - 'AGENTS.md: P0 Live Paper Health Gate, landing loop, review seats'
    - docs/definitions/choir-campaign.md
  must_preserve:
    - A computer that cannot be seen is never counted healthy and the walk never wakes, enrolls or refreshes a site computer
    - The site relay's ComputerVersion route-projection boundary stays closed
    - Append-only evidence and actor update_id deduplication
  excluded:
    - Widening vmctl route authority to make d@e pass
    - Deleting actor_updates rows
    - Returning a site computer to an earlier release on rollback (recorded as remaining error, not built here)
    - Production deletion, live migration or transfer of private authority by implication
  protected_surfaces:
    - Guest transaction, history, checkpoint, restore, retention and newsroom cursor
    - vmctl ring walk and deploy routing
    - self-development materialization and route projection
    - objectgraph append conditions and the world-machine capture path
    - CI workflow contract and SBOM verification
stations:
  - id: SC
    name: Ring walk observes site-placed computers
    scope: Home reads a site computer's guest health over the signed status instruction; R0 and R5 close only while it is seen healthy.
    class: red
    review: two seats
    depends_on: []
    carrier: origin/main 54937272d (deployed in e1d4d29e8)
    status: proved
  - id: PH
    name: Paper health recovery
    scope: Split runningMu from the lifecycle lock and bound the /health statfs.
    class: orange
    review: one seat
    depends_on: []
    carrier: origin/main e5b97601c
    status: proved
  - id: PD
    name: Paper disk relief
    scope: Run-memory carry 30 days to 7 and bounded 500-row blanking of processed actor_updates content.
    class: red
    review: two seats
    depends_on: []
    carrier: origin/main ae6e46e72 (deployed; its predicted disk effect scored false, claim 20261222T0756Z)
    status: landed
  - id: SA
    name: Objectgraph write conditions and capture retry
    scope: Re-check write conditions inside the append under the appender lock, pre-check on the WAL read pool, explicit AllowTombstone CAS, bounded 60s world-machine capture batch retry, security_epoch 128 to 129.
    class: red
    review: two seats
    depends_on: []
    carrier: origin/main 63ff976ce (landed with Train 1, main tip e67d355b4)
    status: proved
  - id: SB
    name: Site route-projection refusal self-heal and run-scoped SBOM baseline
    scope: Settle a refused site route projection instead of retrying the 403, and upload the accepted SBOM baseline as a run artifact before build-sboms-differential.
    class: red
    review: two seats
    depends_on: [SA]
    carrier: origin/main 526415f21
    status: landed
  - id: SD
    name: Disk composition and three-deploy d@e check
    scope: Measure the Paper store composition; if the 7-day carry relief does not bring the disk under 85% by 2026-12-22T20:00Z, bound the dominant table or blob store. Confirm d@e refreshes across 3 consecutive deploys unaided.
    class: red
    review: two seats
    depends_on: [PD, SB]
    carrier: 'd@e half met: unaided on six consecutive deploys, aaca5015e through 6d7410ff0, and earlier on bcca62ac9 and d0ae2c171. Disk 86.2% at 2026-12-23T09:49Z, still above 85%, with 0e13f3b08, 8f43d45c0, 1eca905b4, 09668398b and 14d829f50 landed; store composition not yet measured by table'
    status: working
  - {id: SR, name: Recover the storage implementation, scope: Reconcile divergent branches against main and inventory mechanisms and missing proofs, class: red, review: two seats, depends_on: [], carrier: storage-journal-validation e39b6f81a8 as input only, status: working}
  - {id: S0, name: Sealed baseline, scope: Attribute physical and logical storage and freeze the K27 reader inventory and resource budgets, class: yellow, review: none, depends_on: [], carrier: cmd/choir-store-measure, status: working}
  - {id: SH, name: Bounded world model, scope: Measure and replace ordinary full scope reads with indexed incremental reads, class: red, review: two seats, depends_on: [SR, S0], carrier: none, status: pending}
  - {id: SAH, name: Historical reads, scope: Verify archive catalog and content reconstruction under guest authority and inventory retention holds, class: red, review: two seats, depends_on: [SR, S0], carrier: none, status: pending}
  - {id: SJ, name: Atomic desk state, scope: Commit desk changes with evidence and cursors and verify restart and duplicate delivery, class: red, review: two seats, depends_on: [SH, SAH], carrier: none, status: pending}
  - {id: S1, name: Recovery and rollback, scope: Prove equivalent historical reads and newsroom decisions after faults at a pinned head and clock, class: red, review: two seats, depends_on: [SJ], carrier: none, status: pending}
decisions_for_the_owner: []
now:
  status: working
  slice: 'SD, SR and S0'
  source_ref: 'origin/main 7233599a9e'
  deploy_identity: '2026-12-29 staging 7233599a9e3b, Paper 66ce65251ff8, health OK, disk 82.5%, no open alerts'
  candidate:
    id: 'K23-C2'
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: K23-C1
    calibration_claim: '20261227T1520Z-paper-offline-sealed-measurement-attribution'
    claim: 'The first sealed report reconciles every page and byte and the four kinds named in the claim exceed half the logical payload.'
    test: 'Run choir-store-measure on an isolated sealed Paper copy and apply the recorded reconciliation and share test.'
    edge: missing_oracle
    delta_o: 'Separate physical pages from per-kind payload and compare two comparable heads before claiming growth.'
    scope_if_supported: 'Composition at the measured head only.'
    status: testing
    evidence_refs:
      - docs/problems/paper-capture-router-flush-stall-and-unbounded-load-2026-12-22.md
      - docs/problems/paper-disk-growth-and-broken-wm-feedback-loops-2026-12-22.md
  decision:
    what: 'Keep the health gate ahead of feature work; measure the store before moving or bounding data.'
    kind: operational
    status: proposal
    evidence_ref: docs/reports/2026-12-23-overnight-campaign-closing-report.md
    owner_ratification_ref: none
  belief:
    believed_state: 'The December 23 disk claim settled true at 83.7%. Measurement tooling landed. Durable recovery remains on a divergent branch.'
    main_uncertainty: 'Which reads grow with history and which retained kinds dominate the hot store?'
    next_observation: 'Sealed report, reader inventory and conflict resolution evidence.'
  blocker_or_risk: 'Current health does not prove bounded world-model reads or restore parity.'
  next_action: 'Reconcile e39b6f81a8 in isolation while measuring a sealed copy. Share S0 with K27.'
receipts:
  - id: SA-SB-landed
    boundary: implement
    identity: origin/main e67d355b4 (Train 1, includes 63ff976ce) and 526415f21
    proof_refs:
      - docs/changes/2026-12-22-k23-og-conditions-read-pool-and-wm-batch-requeue.md
      - docs/changes/2026-12-22-k23-site-clean-rebase-and-sbom-verify.md
      - 'GitHub Actions 51074747056 (lane, attempt 2), 51086414212 (main), 51087604302 (lane), 51097842140 (main): all success'
    rollback_ref: revert 526415f21; revert 63ff976ce keeping security_epoch 129
    disposition: 'landed and deployed; Slice A proved by the disappearance of capture-batch context-deadline lines (every 15-30s at 14:54-14:56Z, 0 on e67d355b4, 526415f21, bcca62ac9 and d0ae2c171; lead console readings); Slice B SBOM acceptance passed on main run 51097842140'
    landing:
      source_commit: 526415f21
      ci_ref: '51097842140'
      deploy_ref: walk-3w5skjbka3cx (closed complete, lead reading)
      environment_identity: 526415f21781, later bcca62ac9b85 and d0ae2c171aad
      deployed_acceptance: 'after one manual clear of an operation opened before Slice B, d@e refreshed with no intervention on bcca62ac9 and d0ae2c171'
  - id: SC
    boundary: implement
    identity: origin/main 54937272d, deployed as e1d4d29e8
    proof_refs:
      - docs/changes/2026-12-22-k23-ring-walk-observe-site-placed-computers.md
      - /var/lib/go-choir/vm-state/ring-walk.json (walk-9m9xf2g1dfm0-1797945770)
    rollback_ref: revert 54937272d
    disposition: 'proved: after e1d4d29e8 deployed to Node B and Node A and d@e cleared its spent apply, the walk closed R0 (d@e), R2, R3 (3/3) and R5 (Paper VM, 11/11) clean (R0 at 2026-12-22T13:33:58Z) and the baseline moved from 8bc99ebd7491 to e1d4d29e8f6b'
    landing:
      source_commit: e1d4d29e8
      ci_ref: not_applicable
      deploy_ref: walk-9m9xf2g1dfm0-1797945770
      environment_identity: e1d4d29e8f6b
      deployed_acceptance: ring-walk.json baseline e1d4d29e8f6b read on Node B
  - id: K23-derived-key-cursor
    boundary: implement
    identity: origin/main 0e13f3b08
    proof_refs:
      - docs/changes/2026-12-23-k23-resumable-derived-key-validation-cursor.md
      - 'deploy 51257606949'
    rollback_ref: revert 0e13f3b08
    disposition: 'proved live: all 4 derived-key families trusted from head marks at boot, ending the restart-from-zero passes'
  - id: K23-source-ref-safety
    boundary: implement
    identity: origin/main 8f43d45c0
    proof_refs:
      - docs/changes/2026-12-23-k23-fix-source-ref-projection-safety-for-web-captures.md
      - 'deploy 51260814179'
    rollback_ref: revert 8f43d45c0
    disposition: 'proved live: newly loaded Autopaper Texture revisions read fallback=0 and write no new choir.source_ref rows'
  - id: K23-A
    boundary: implement
    identity: origin/main 1eca905b4
    proof_refs:
      - docs/changes/2026-12-23-k23-a-retire-actor-wake-outbox.md
      - 'deploy 51279928600'
    rollback_ref: stop emitting the retire op and keep its decoder for replay
    disposition: 'proved live on 09668398b: 110,000+ aged wake rows (Oct 13-26) retired in 70 minutes, 0 OOMs, 0 alerts; the one-time index build took 8m49s at boot'
  - id: K23-B1
    boundary: implement
    identity: origin/main 09668398b
    proof_refs:
      - docs/changes/2026-12-23-k23-b1-v2-source-set-reader.md
      - 'deploy 51279928600'
    rollback_ref: revert only while no version 2 marker has been written
    disposition: 'live on the Paper with LIVE PAPER HEALTH: OK'
  - id: K23-B2
    boundary: implement
    identity: origin/main 14d829f50
    proof_refs:
      - docs/changes/2026-12-23-k23-b2-retire-texture-source-sets.md
      - 'CI 51294595594 and main deploy 51298007807 success'
    rollback_ref: stop emitting the retire op and keep its decoder and the K23-B1 reader
    disposition: 'deployed, Paper on 14d829f50 at 2026-12-23T09:49Z; rows retired and disk effect not yet observed'
---

# K23: Delivery and Paper substrate

Standing: governing | kind: decided | settled-by: AGENTS.md P0 Live Paper Health Gate, owner 2026-12-21; the mission boundary is an orchestrator proposal of 2026-12-22 awaiting the owner

Mission **K23** of [the campaign](choir-campaign.md). Keep the deployment
pipeline, the rollback safety net (`ring-walk.json`), self-development on the
site-placed drill computer (`node-a`, `d@e`), CI SBOM acceptance, and the Paper
VM's SQLite and persistent disk solid, so feature waves ship
with fast and accurate rollback targets.

Run with `/goal docs/definitions/choir-delivery-and-paper-substrate-2026-12-22.md`.

## Landed and proved on 2026-12-22

- **Ring walk (`54937272d`).** Home observes site-placed computers. The rollback
  baseline left 2026-12-07 and advanced four times that day:
  `8bc99ebd7491` to `e1d4d29e8f6b`, `526415f21781`, `bcca62ac9b85` and, when
  the walk closed clean at 17:12Z, `d0ae2c171aad`
  ([problem](../problems/ring-walk-r0-skips-site-placed-dae-freezing-rollback-baseline-2026-12-22.md)).
- **Paper health (`e5b97601c`).** `runningMu` split from the lifecycle lock and
  `/health`'s `statfs` bounded (claim `20261222T0810Z`, true).
- **Slice A (`63ff976ce`, red, `security_epoch` 128 to 129).** Write conditions
  re-checked inside the append, read-pool pre-flight, `AllowTombstone` CAS,
  bounded 60s capture batch retry. The `capture batch ingest ... context
  deadline exceeded` line, every 15 to 30 s from 14:54 to 14:56Z, did not
  appear on `e67d355b4` or any later boot.
- **Slice B (`526415f21`, red).** Site route-projection refusal self-heal and
  the run-scoped SBOM baseline artifact. `Accept Differential SBOMs` passed on
  main run `51097842140`. After one operation from before this slice was
  cleared by hand, `d@e` refreshed unaided on `bcca62ac9` and `d0ae2c171`. The
  refusal path itself was not seen to fire.
- **Paper disk relief (`ae6e46e72`).** Deployed and retiring, but on its own it
  did not move the disk: it rose to 88.7% and claim `20261222T0756Z` settled
  false.

## Restored the same day (December 22)

The morning's healthy reading did not establish continued progress: captures
kept arriving while the event layer and Capture Router stopped routing.
`207fb20c0` armed the flush timer once, bounded the loads and hardened the
health check, and its first boot still stalled (claim `20261222T1832Z`, false).
`e2f03a868` replaced an unindexed membership scan, which held the router guard
for over seven minutes, with a primary-key read. On `b1dca877d`, 21 minutes
after boot, the check read 19 routing progress lines. `256391c14` runs vacuum
between retirement batches; the disk read 86.5% at 01:28Z on December 23, down
from 88.7%. `d@e` refreshed unaided on six consecutive deploys, `aaca5015e`
through `6d7410ff0`, so the three-deploy check is met.

Keep requiring `scripts/check-live-paper-health` to pass after deployment and
after the minute-seven sweep.

## Landed on 2026-12-23

`0e13f3b08` resumes derived-key validation across restarts. `8f43d45c0` lets
new Paper revisions use the `source_set` marker, so they write no
`choir.source_ref` rows. `1eca905b4` retires delivered wake rows older than 7
days (110,000+ retired live). `09668398b` reads the authoritative version 2
marker, and `14d829f50` retires verified historical `choir.source_ref` rows and
their derived keys, leaving `choir.source_entity`. That last drain is deployed
and not yet observed. Disk read 86.2% at 09:49Z (claim
`20261223T0945Z-paper-disk-below-85-after-k23-a-and-b2`).

## The cost of another revision

December 29 design direction. Use a long-lived Texture as the unit of the
storage workload. Replay a growing conversation, a repeatedly revised story
and an edition transcluding that story. Measure additional bytes and writes
per meaningful revision, restore reads, and the cost of rendering an old
edition after its children change. Account separately for shared content,
program changes and references. Check the old resolved revisions, evidence,
forecasts and decisions survive recovery. A compact current interpretation
must leave the earlier judgment inspectable. Keep the sealed baseline and
restore gates below.

## December 29 implementation and recovery

SR starts from the [storage design](../design/storage-redesign-first-slice-2026-12-27.md).
Draft #115 closed. Its three patches have equivalents on main. At 7233599a9e
a merge simulation against e39b6f81a8 found 23 conflicting paths. Preserve
the original branch, reconcile each conflict with main’s later refusal tests
and record what was retained or replaced. Review the whole integrated change
before PR readiness. Keep distinct protected changes separately reviewable.

S0 completes the measurement still owed under SD. Record page attribution,
logical payload, reader permissions, restore classes, read amplification,
RSS, backlog and p95 update latency. Freeze budgets before comparing candidates.
For SH trace a capture through matching, snapshot access, forecast, settlement
and publication. Compare ordinary work at increasing history sizes with a
fixed active set. Investigate the 90-second load failures independently of
the disk target. A green health gate alone cannot close SH.

SAH checks missing, forbidden and corrupt history and rebuilds lost indexes.
SJ tests crash boundaries, prior schema readers and exact revision identity.
S1 runs the [K27 recovery matrix](choir-persistent-newsroom-2026-12-27.md#joint-storage-contract)
on d@e, including a restored snapshot plus tail. Record the accepted commit
and proof in both missions. No retention change follows automatically.

## Reduce the hot database fivefold, with tenfold as a stretch goal

[K27, the persistent newsroom](choir-persistent-newsroom-2026-12-27.md)
consumes this station’s sealed measurement and reader inventory. Include
beat and front trajectories, subscriptions, incident links and editions.
Before changing storage, compare incremental and rebuilt editorial outputs
at the same head and clock. A successful restore that changes the lead or
loses an outstanding prediction fails K27. Keep editorial policy in K27.

The later December 22 reading put `state.db` at **99.46 GiB**, 94.7% of guest
files. The volume was **88.72% used**, only **1.61 GiB** below the 90% gate.
Tape and raw captures already live outside the guest in Corpus and S3.
Moving those again would leave the database untouched.

1. **Continuous reclamation (landed, `256391c14`; still measuring).** SQLite already has
   `auto_vacuum=INCREMENTAL`. Retirement freed 503 MiB inside the database,
   but vacuum waited behind backlog passes lasting 4.2 hours. Run bounded
   incremental steps throughout each pass. Measure actual file shrinkage
   and free disk space separately from reusable database pages.
2. **Measure in isolation.** Restore a sealed snapshot away from live Paper.
   Use SQLite `dbstat` to rank tables and indexes by bytes before choosing
   what to move. Row counts alone cannot establish savings.
3. **Retire completed wakes.** The [wake backlog](../problems/paper-actor-wake-outbox-backlog-and-slow-projection-scan-2026-12-22.md)
   reached 768,990 rows in `actor_wake_outbox`. Fix the derived-key query
   that scanned about three rows per second. Preserve outstanding wakes and
   compare restored projections before and after retirement.
4. **Move cold records through the host.** Use encrypted storage through
   Corpus and S3. Keep S3 credentials off the guest. Prove reads and recovery
   from the sealed copy before reclaiming local records. Aim for about
   **20 GiB** hot, then **10 GiB** if replay and read latency permit.
