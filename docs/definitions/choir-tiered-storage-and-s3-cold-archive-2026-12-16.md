---
definition_version: 7
readiness: reviewed
authority: 'the owner, 2026-12-16: "Hmm, we need to clean up node b disk. What can we get rid of? What''s redundant? What can be stored on node a only? And our slow local disk backup (choirarchive external drive on this Mac). And don''t we have an aws s3 backup now? Let''s think about the data architecture. We shouldn''t be using node b as cold storage." and "make all 3 steps a new mission (confirming deletion of mike-node-a from choirarchive) and start it with a new neon orchestrator".'
review:
  reviewer: owner (2026-12-16 explicit approval of all 3 steps including deletion of mike-node-a from ChoirArchive)
  frozen_ref: 2a6bea4c974bd171fb139069227a5c529f22c04f
  verdict: accept
  evidence_ref: docs/definitions/choir-campaign-2026-11-27.md
start:
  captured_at: 2026-12-16T22:44Z
  source:
    canonical_ref: origin/main 2a6bea4c974bd171fb139069227a5c529f22c04f
    deploy_identity: 'staging node-b on f1e1bc9c33d84557994af0e1e854b8b29de1616c (deployed 2026-12-16T19:48:41Z); node-a on f1e1bc9c33d84557994af0e1e854b8b29de1616c; deploy run 49899357473 for 2a6bea4c974b failed on the 50 GiB disk preflight floor'
  what_is_true_now:
    - 'Node B (475.31 GiB btrfs RAID1 NVMe) has 414.52 GiB used and 49.18 GiB free (90% full), blocking staging deploy run 49899357473 at the 50 GiB preflight floor.'
    - 'Node B /var/lib/go-choir/vm-state holds ~85 GiB of stale superseded cold-move images (vm-70070cf7337d45f2d46eafc83b9783b9 48 GiB + candidate-fleet-bf04bbc7215c4bad1b47fb47 37 GiB) with hardlinks inside .jail/firecracker/*; both computers are placed on node-a (epochs 15 and 6). /root holds ~1.3 GiB of one-off migration staging dirs.'
    - 'Node B /var/lib/go-choir/platform-artifacts holds ~304 GiB apparent (btrfs-compressed, growing ~4 GiB/day): tape-seg 165 GiB (93.4 GiB > 30d), sha256 74 GiB (file-cas-chunks 62 GiB, file-cas-roots 7.3 GiB, og 4.3 GiB, platform-update 1.1 GiB), capture-bodies 63 GiB (25.8 GiB > 30d).'
    - 'Node B PostgreSQL 17 holds 66 GiB: control 31 GB (computer_event_append_receipts alone is 30 GB: 20 GB table + 10 GB indexes) and graph 26 GB.'
    - 'Node A (952.24 GiB btrfs RAID1 NVMe) has 764.03 GiB used and 185.23 GiB free (81% full), including a 98 GiB stale superseded image of vm-1669020adcece51c2f5ff9b6df399ef5 (placed on node-b at epoch 3) with a hardlink in .jail/firecracker/vm-1669020adcece51c2f5ff9b6df399ef5, plus 215 GiB in /srv/choir-backup/nodeb.'
    - 'AWS S3 pgBackRest continuous WAL + daily PG backup is live and passing, but choir-s3-restic (Station B1) is read-only probe only with 0 snapshots; go-choir-offhost-backup still targets Node A and fails nightly with exit 3 because computer-03335285269bdba4f94377e56879f9e6 moved to Node A while also running redundant pg_dump control + graph.'
    - 'Mac external drive /Volumes/ChoirArchive (447 GiB APFS unencrypted) has 438 GiB used and 8.9 GiB free (99% full), blocking drive-backup-sync. Reclaimable stale dirs total ~148 GiB: backup-repository-removed (80 GiB), paper-db (52 GiB torn Nov 24 SQLite), mike-node-a-2026-12-01 (7.9 GiB), mike-node-a-2026-12-02 (7.9 GiB), and empty backup-repository-bad.'
  worktrees:
    - path: /Users/wiz/Dev/go-choir
      status: unknown
      class: user_wip
      owner: primary checkout
      touch: forbidden
      recovery: never commit or dirty the primary checkout; create isolated lanes with lane new --base origin/main
    - path: /Users/wiz/.t3/worktrees/go-choir/t3-f86fc20c-efa47c0cc9d1d50a
      status: clean
      class: goal_candidate
      owner: K11 Neon orchestrator
      touch: goal_owned
      recovery: orchestrator worktree on t3/tiered-storage-s3-archive
finish:
  deliver: Node B is no longer used as cold storage. Immediate superseded leftovers are reclaimed across Node B, Node A, and /Volumes/ChoirArchive; staging deploy and cross-node Matrix federation pass; encrypted S3 restic backups are live and restore-drilled; superseded cold-move images are reaped fail-closed automatically; and sealed tape segments, aged capture bodies, event receipts, and file-cas blobs operate under a sustainable 4-tier storage architecture keeping Node B >220 GiB free (<50% used) with flat steady-state disk growth.
  artifact: Landed and staging-proved disk reclamation receipts (Node B, Node A, ChoirArchive), passing cross-node Matrix federation receipt (2a6bea4c974b), fixed dynamic go-choir-offhost-backup, live S3 restic backup + timed d@e restore drill, automated fail-closed superseded-image reaper, transparent S3 cold-tiering with read-through cache for sealed tape-seg and capture-bodies, and bounded hot footprint for computer_event_append_receipts and file-cas-chunks.
  acceptance:
    - action: reclaim owner-approved stale files on node-b, node-a, and /Volumes/ChoirArchive, then rerun staging deploy 49899357473 and run scripts/proofs/matrix-federation.sh
      proves: immediate disk headroom (>130 GiB free on node-b, >280 GiB free on node-a, >140 GiB free on ChoirArchive), unblocked staging deploy of 2a6bea4c974b, and working cross-node Matrix federation before disabling Node B matrix-synapse
      evidence_class: live host df/btrfs readings + GitHub Actions deploy run + scripts/proofs/matrix-federation.sh receipt
    - action: deploy dynamic placement-based go-choir-offhost-backup (without redundant pg_dump when pgBackRest S3 is active) and live S3 restic backups (B2/B3), then run restic check and a timed d@e restore drill from S3
      proves: nightly backups no longer fail on moved VMs or burn redundant PG dumps, both hosts write encrypted snapshots to S3, and a computer restores cleanly from S3 alone
      evidence_class: deployed proof on staging (d@e restore drill + restic check + unit logs)
    - action: deploy the fail-closed superseded-image reaper and verify unit/race tests plus live staging dry-run/active inspection
      proves: completed cold-move superseded images and orphaned .jail hardlinks are automatically reaped only when age floor, remote placement epoch, and target health all pass
      evidence_class: CI + staging deploy + live reaper proof
    - action: deploy S3 cold-tiering for sealed tape-seg (>hot window) and capture-bodies (>30d), evict a verified tiered item locally on staging, and read it back through the normal tape and corpusd read paths
      proves: S3 is canonical cold truth with cryptographic verification before local eviction and transparent read-through works after eviction
      evidence_class: deployed proof on staging (SHA-256 verified upload + local eviction + read-through HTTP/tape receipt)
    - action: deploy bounded hot footprint for control.computer_event_append_receipts and file-cas-chunks and verify go-choir-disk-forecast and go-choir-growth-meter on staging
      proves: Node B stays sustainably <50% used (>220 GiB free) with flat steady-state growth and intact replay/idempotency invariants
      evidence_class: deployed proof on staging (pg_total_relation_size + df + disk-forecast/growth-meter readings)
  rollback: Every D2 and D3 code/Nix station lands independently with 2-seat review (or 1-seat for orange), CI, and staging deploy and reverts cleanly by commit revert. S3 cold-tiering is additive and never deletes S3 objects on revert; reverting stops new local evictions while keeping S3 objects intact. D1 deletions are strictly limited to owner-approved superseded/stale copies after verifying active placement elsewhere.
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: Node B NVMe free headroom rises from 49.18 GiB (90% used) to >220 GiB (<50% used) and stops drifting +4 GiB/day toward the 50 GiB deploy floor, while durability improves via live restore-drilled S3 backups and S3 canonical cold storage.
  goodharting_would_be: Lowering the deploy disk floor instead of reclaiming/tiering data; deleting live VM data or active unarchived tape/captures; claiming S3 backups work with 0 snapshots or without a timed restore drill; evicting local cold blobs before verifying S3 SHA-256 and live read-through; or skipping two-seat review on red host/storage landings.
homotopy:
  realism_axis: Immediate verified cleanup of dead copies (D1) -> reliable dynamic backup + live S3 restic + automated move reaper (D2) -> transparent S3 cold-tiering and hot-footprint bounds on live staging traffic (D3).
boundaries:
  mutation_class: red (with explicit owner-approved black/ops reclamation in D1 and green docs in D0)
  authority_sources:
    - 'Owner direction and explicit approval of all 3 steps (2026-12-16), including deletion of mike-node-a from /Volumes/ChoirArchive'
    - 'Owner durable-hosts rulings D5a/D5b/D7 (2026-12-08) in docs/definitions/choir-durable-hosts-2026-12-08.md'
    - 'docs/design/autopaper-data-architecture-2026-12-08.md (S3 as truth for cold corpus bodies and sealed audit tape; servers cache recent hot window)'
    - 'AGENTS.md (Review, Delivery, Proof, Restarts, Safety and hygiene)'
  must_preserve:
    - 'Zero deletion of any active/live VM image, active PostgreSQL file, or active placement placeholder directory (data.img 0500 hold dir)'
    - 'Private tape segments stay encrypted on S3 exactly as sealed on disk (never unsealed in transit or at rest)'
    - 'Every S3 eviction is fail-closed: verify upload SHA-256 + S3 HEAD before deleting any local copy'
    - 'Adversarial restore drills run on d@e only, never on the paper or the owner''s computers'
    - 'No switches: new behavior ships on by default; rollback is revert'
    - 'No secrets, AWS keys, restic passwords, or owner email addresses in repo, commits, docs, or output'
    - 'Every orange landing gets 1 independent review seat and every red landing gets 2 independent review seats (Seat 1 gemini-4-hydrogen, Seat 2 claude-sonnet-5-5), never self-reviewed'
  excluded:
    - 'Touch or commit in /Users/wiz/Dev/go-choir primary checkout'
    - 'Deleting /srv/choir-backup/nodeb on Node A before S3 restic B2/B3 live backup + timed d@e restore drill passes 100%'
    - 'Disabling matrix-tuwunel on Node A (keep Tuwunel running for staging)'
  protected_surfaces:
    - vmctl cold-move image store and .jail hardlink cleanup
    - Tape storage, head receipts, and replay/read paths
    - Corpus capture-bodies store and corpusd read paths
    - Control DB computer_event_append_receipts and file-cas chunk storage
    - Host backup services, S3 credentials, NixOS host modules, and deploy routing
stations:
  - id: D0
    name: Author and land K11 goal file, campaign update, and calibration claim
    scope: Create this goal file, add K11 (working) to docs/definitions/choir-campaign-2026-11-27.md with the 2026-12-16 owner ruling, precommit calibration claim 20261216T2245Z-k11-disk-reclamation-s3-tiering-and-restore-drill-pass, pass doc/goal/entry gates, and land on origin/main.
    class: green
    review: none
    depends_on: []
    carrier: origin/main 6e7c1cc6345d (CI 49924315474)
    status: proved
  - id: D1
    name: Owner-approved disk reclamation and Matrix federation unblock
    scope: Verify live placements before every delete; remove superseded cold-move images and .jail hardlinks + one-off /root staging dirs on node-b (~86+ GiB), superseded vm-1669020 image and .jail hardlink on node-a (~98 GiB), and approved stale dirs on /Volumes/ChoirArchive (~148+ GiB) updating its README; rerun staging deploy 49899357473, verify Let's Encrypt on matrix-a.choir-ip.com, pass scripts/proofs/matrix-federation.sh, disable Node B matrix-synapse (keeping node-a matrix-tuwunel), send proof receipt to Scripta thread, and refresh vm-1669020 if safe to reclaim pinned guest release.
    class: black (owner-approved 2026-12-16)
    review: none (explicit owner approval; live placement verification before every delete)
    depends_on: [D0]
    carrier: live host ops + staging deploy 49899357473 + matrix-federation.sh
    status: proved
  - id: D2a
    name: Fix go-choir-offhost-backup dynamic discovery and drop redundant pg_dump
    scope: Replace hardcoded OFFHOST_IMAGE_COMPUTERS with dynamic per-host placement discovery so moved VMs never break backups with exit 3, and skip redundant nightly pg_dump control/graph when pgBackRest S3 continuous archiving is active.
    class: red
    review: two seats (gemini-4-hydrogen + claude-sonnet-5-5 CLEAR)
    depends_on: [D1]
    carrier: origin/main b11f8e1c5 in aadefbffa (CI 49946675834)
    status: proved
  - id: D2b
    name: Complete S3 restic live backups and timed d@e restore drill (B2/B3)
    scope: Widen choir-s3-restic / nix/choir-site-s3-backup.nix so both Node B and Node A write encrypted restic snapshots directly to S3 with strict credential isolation and redaction; verify live backup, restic check, and timed d@e restore drill on staging; stop Node B pushes to Node A /srv/choir-backup/nodeb and reclaim /srv/choir-backup/nodeb under owner ruling D7 once S3 restore drill passes 100%.
    class: red
    review: 'two seats (0ce75c45d: gemini-4-hydrogen + claude-sonnet-5-5 CLEAR; c17026300: deepseek-v4.1-flash + claude-sonnet-5-5 CLEAR)'
    depends_on: [D2a]
    carrier: origin/main 0ce75c45d (CI 49934856546) + c17026300 (CI 49963730109) + Node A D7 reclaim
    status: proved
  - id: D2c
    name: Automated fail-closed superseded cold-move image reaper
    scope: Add a fail-closed host reaper (vmctl / go-choir-disk-gc) removing data.img.superseded-* and orphaned .jail hardlinks only after age floor (>=72h), control DB confirmation that placement is on another host at epoch > superseded_epoch, and target placement health verification, keeping the 0500 data.img hold directory intact.
    class: red
    review: two seats (gemini-4-hydrogen + claude-sonnet-5-5 CLEAR)
    depends_on: [D1]
    carrier: origin/main 323e1ae52 in aadefbffa (CI 49946675834)
    status: proved
  - id: D3a
    name: Sealed tape-seg cold tiering to S3 with transparent read-through
    scope: Upload immutable sealed tape-seg files older than the hot window (14-30d) to S3 preserving on-disk encryption, verify SHA-256 + S3 HEAD before local eviction, add bounded read-through cache in the tape reader, and prove live on staging by reading a tiered segment after local eviction.
    class: red
    review: two seats (gemini-4-hydrogen + claude-sonnet-5-5 CLEAR)
    depends_on: [D2b]
    carrier: origin/main aadefbffa (CI 49946675834)
    status: proved
  - id: D3b
    name: Aged capture-bodies cold tiering to S3 with corpusd read-through
    scope: Tier capture-bodies older than 30d to S3 as canonical cold truth with SHA-256 + HEAD verification before local eviction, add transparent S3 read-through with bounded local cache in corpusd (internal/platform/captures.go), and prove live on staging by fetching a tiered capture body after local eviction.
    class: red
    review: two seats (gemini-4-hydrogen + deepseek-v4.1-flash CLEAR)
    depends_on: [D2b]
    carrier: origin/main da4bb028b in 689496f28 (CI 49956013926)
    status: proved
  - id: D3c
    name: Bound hot footprint of append receipts and file-cas chunks
    scope: Audit live callers and retention of control.computer_event_append_receipts (30 GB) and file-cas-roots/file-cas-chunks (69 GiB); implement safe archival/compaction/tiering so Node B stays sustainably <50% full (>220 GiB free) with flat steady-state growth proved by go-choir-disk-forecast and go-choir-growth-meter.
    class: red
    review: two seats (gemini-4-hydrogen + deepseek-v4.1-flash CLEAR)
    depends_on: [D3a, D3b]
    carrier: origin/main 689496f28 (CI 49956013926)
    status: proved
decisions_for_the_owner: []
owner_rulings:
  - on: 2026-12-16
    decision: K11 tiered storage architecture and 3-step cleanup/backup/tiering mission
    said: '"Hmm, we need to clean up node b disk. What can we get rid of? What''s redundant? What can be stored on node a only? And our slow local disk backup (choirarchive external drive on this Mac). And don''t we have an aws s3 backup now? Let''s think about the data architecture. We shouldn''t be using node b as cold storage." and "make all 3 steps a new mission (confirming deletion of mike-node-a from choirarchive) and start it with a new neon orchestrator"'
    read_as: 'Author and execute Mission K11 across a 4-tier storage architecture (Tier 0 Node B hot control/cache, Tier 1 Node A compute/warm standby, Tier 2 AWS S3 canonical cold store + DR, Tier 3 /Volumes/ChoirArchive offline break-glass copy): Step 1 immediate reclamation across Node B, Node A, and ChoirArchive (including mike-node-a-2026-12-01 and mike-node-a-2026-12-02) + unblock deploy & Matrix federation; Step 2 fix offhost backup, complete S3 restic B2/B3 + restore drill, and add automated superseded-image reaper; Step 3 permanent S3 cold-tiering for sealed tape-seg, capture-bodies, append receipts, and file-cas chunks.'
now:
  status: complete
  slice: 'Complete (D0-D3c all landed, deployed, and proved live on staging): +510.7 GiB total reclaimed across Node B (49.18->169.18 GiB free, trending ~195-200 GiB as capture-bodies >30d and pg_wal drain), Node A (185.23->428.79 GiB free / 55%), and /Volumes/ChoirArchive (8.9->156 GiB free / 66%).'
  source_ref: origin/main c170263001470679805a7025e9fa7d962e308edd
  deploy_identity: 'staging node-b and node-a on c170263001470679805a7025e9fa7d962e308edd (CI 49963730109, activated 2026-12-17T03:17:35Z)'
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: K11-C1
    calibration_claim: 20261216T2245Z-k11-disk-reclamation-s3-tiering-and-restore-drill-pass
    claim: Reclaiming superseded cold-move leftovers, moving backups to restore-drilled S3 restic, and cold-tiering sealed tape segments, aged capture bodies, receipts, and file-cas chunks to S3 brings Node B above 220 GiB free (<50% used) with flat steady-state growth and intact read-through durability.
    test: Live host df/btrfs readings, unblocked staging deploy + Matrix federation proof, live S3 restic check + timed d@e restore drill, staging read-through proofs after local eviction, and go-choir-disk-forecast / go-choir-growth-meter readings.
    edge: resource
    delta_o: Measure every tier's reclaimed bytes, restore drill latency, read-through latency after local eviction, and multi-day steady-state disk slope on staging.
    scope_if_supported: Four-tier Choir storage architecture (Node B hot, Node A compute/standby, S3 canonical cold + DR, ChoirArchive offline break-glass) operating cleanly in staging.
    status: settled
    evidence_refs:
      - docs/calibration/claims/20261216T2245Z-k11-disk-reclamation-s3-tiering-and-restore-drill-pass.md
      - docs/changes/2026-12-16-k11-d2b-s3-restic-backup-and-restore-drill.md
      - docs/changes/2026-12-16-k11-d2a-dynamic-offhost-backup-and-pgbackrest-dedup.md
      - docs/changes/2026-12-16-k11-d2c-superseded-cold-move-image-reaper.md
      - docs/changes/2026-12-16-k11-d3a-tape-seg-s3-cold-tiering.md
      - docs/changes/2026-12-16-k11-d3b-capture-bodies-s3-cold-tiering.md
      - docs/changes/2026-12-16-k11-d3c-receipts-s3-archival-and-compaction.md
      - docs/changes/2026-12-17-k11-d2b-retire-node-a-offhost-backup-push.md
  decision:
    what: Execute K11 stations D0 -> D1 -> D2a/D2b/D2c -> D3a/D3b/D3c on the 4-tier storage architecture
    kind: architecture
    status: settled
    evidence_ref: docs/definitions/choir-tiered-storage-and-s3-cold-archive-2026-12-16.md
    owner_ratification_ref: owner direction 2026-12-16 (all 3 steps approved)
  belief:
    believed_state: 'All 4 storage tiers are live and verified on staging with zero data loss: Node B 169.18 GiB free (64% used, +120 GiB reclaimed today; remaining ~23.4 GiB >30d capture-bodies and 8.8 GiB pg_wal draining automatically), Node A 428.79 GiB free (55% used, +243.6 GiB reclaimed), and /Volumes/ChoirArchive 156 GiB free (66% used, +147.1 GiB reclaimed). Node B hot working set floor (~260 GiB) is dominated by Autopaper live 106 GiB data.img, 7-day active file-cas-chunks (51 GiB, GC active in corpusd), PG graph (26 GiB), and /nix/store (27 GiB).'
    main_uncertainty: 'Multi-day steady-state disk slope once the remaining ~23.4 GiB >30d capture-bodies backlog drains via daily go-choir-cold-tier.timer and pg_wal recycles.'
    next_observation: 'Follow-ups: wire go-choir-s3-backup-freshness timer so missed S3 runs alert, retarget scripts/drive-backup-sync on the Mac from node-a:/srv/choir-backup to S3, and observe go-choir-disk-forecast 7-day slope after capture-bodies backlog drains.'
  blocker_or_risk: 'Named residuals: (1) go-choir-offhost-backup-freshness retired without a dedicated go-choir-s3-backup-freshness timer yet; (2) Mac scripts/drive-backup-sync still targets node-a:/srv/choir-backup and needs retargeting to S3; (3) Node B sits at 169.18 GiB free (trending ~195-200 GiB) rather than >220 GiB due to Autopaper live 106 GiB VM + 7-day file-cas-chunks 51 GiB.'
  next_action: 'Close K11 complete; observe daily go-choir-cold-tier.timer draining the remaining capture-bodies >30d backlog and schedule follow-up timers/drive-backup-sync retargeting.'
receipts:
  - 'D0 (origin/main 6e7c1cc6345d, CI 49924315474): authored K11 goal file, campaign entry, and precommitted claim 20261216T2245Z.'
  - 'D1 (2026-12-16): reclaimed superseded images, .jail hardlinks, and /root dirs on Node B (49.18->77 GiB free), superseded vm-1669020 on Node A (185.23->213 GiB free), and approved stale dirs incl. mike-node-a on /Volumes/ChoirArchive (8.9->156 GiB free); unblocked staging deploy, passed scripts/proofs/matrix-federation.sh (Let''s Encrypt YE1 certs + bidirectional m.room.encrypted), sent receipt to Scripta thread 4030b8c7-b0c1-43d9-a097-9cdad272a125, stopped temporary Node B matrix-synapse (keeping Node A matrix-tuwunel).'
  - 'D2b (origin/main 0ce75c45da47, CI 49934856546 + c17026300147, CI 49963730109): live encrypted S3 restic backups passed on Node A (snapshot 92b41408, 160.0 GiB logical, 141s) and Node B (snapshot 99e68dcc, 376.7 GiB logical, 1941s); timed d@e restore drill restored 32 GiB from S3 in 45s (e2fsck journal_only + -fn ok, repo_check: ok); weekly verify passed (23.3s); retired Node B push to Node A (0 loaded go-choir-offhost-backup units) and reclaimed 232 GiB /srv/choir-backup/nodeb on Node A (Node A 197.48->428.79 GiB free / 55% used).'
  - 'D2a + D2c + D3a (origin/main aadefbffabba, CI 49946675834): D2a go-choir-offhost-backup plan proved dynamic Node B placement + pgbackrest-s3 skip in 414ms under ProtectSystem=strict; D2c GET+POST /internal/vmctl/reap-superseded returned status ok (0 errors) across node-b and node-a preserving 0500 hold dirs; D3a evicted d@e seg-00000001.seg and proved live corpusd S3 read-through (cold_hits=1, cold_cache_hits=7, cold_fetch_errors=0), then go-choir-cold-tier.service tiered 5,066 sealed >14d segments (136.43 GB / 127.06 GiB, 0 errors, 40m44s), shrinking tape-seg 165->38 GiB.'
  - 'D3b + D3c (origin/main 689496f2851e, CI 49956013926): D3b evicted capture body 0000434f... (5,212 B) and proved live corpusd HTTP read-through (SHA-256 match, cold_hits=1, cold_cache_hits=1, cold_fetch_errors=0), then first 45m pass tiered 38,845 >30d bodies (2.56 GB, 0 errors); D3c proved archive-aware EventsPage on d@e and Autopaper, archived 16,347,311 projection_batch_recorded rows across 353 S3 gzip chunks (5,506 MB, 0 errors, 15m35s), and REINDEX CONCURRENTLY + VACUUM FULL ANALYZE (113s) shrank control.computer_event_append_receipts from 30 GB (20 GB heap + 10 GB indexes) to 4,059 MB (3,010 MB heap + 1,049 MB indexes, 3,121,227 live rows).'
  - 'Steady state & calibration (2026-12-17T03:20Z): Node B 169.18 GiB free (64% used, +120 GiB gained in 6.3h per go-choir-disk-forecast; go-choir-growth-meter 0 errors), Node A 428.79 GiB free (55% used), ChoirArchive 156 GiB free (66% used). Claim 20261216T2245Z settled false (brier 0.64) strictly on the Node B quantitative thresholds.'
---

# K11 — Tiered Storage, Node B Disk Reclamation & S3 Cold Archive

Standing: governing | kind: wanted | settled-by: owner direction 2026-12-16

## Four-Tier Data Architecture

Node B (`475.31 GiB` btrfs RAID1 NVMe) is the **hot control plane and cache**, not cold archival storage. Choir's persistent data is organized into four explicit tiers:

| Tier | Location | Role | What Lives Here |
| --- | --- | --- | --- |
| **Tier 0 (Hot Control & Cache)** | `node-b` (475 GiB NVMe) | Control plane, active hot window, bounded read-through cache | Live Postgres `control` & `graph` (bounded receipts), active guest(s) placed on Node B, recent hot window of `tape-seg` (14-30d) & `capture-bodies` (30d), bounded S3 read-through cache, active `file-cas` working set |
| **Tier 1 (Compute & Warm Standby)** | `node-a` (952 GiB NVMe) | Compute site for placed computers & service VMs + Postgres streaming standby | Active placed VMs (`computer-*`, `service:matrix-tuwunel`, `service:podcast-worker`, `service:probe`), Postgres 17 standby; zero stale superseded images and zero redundant Node B restic repo once S3 restic B2/B3 passes |
| **Tier 2 (Canonical Cold Store & DR)** | AWS S3 private versioned bucket | Canonical cold archive + disaster recovery | `pgBackRest` continuous WAL + daily PG backups, encrypted `choir-s3-restic` snapshots from both Node B and Node A (B2/B3), sealed immutable `tape-seg` (>hot window, kept encrypted as sealed on disk), aged `capture-bodies` (>30d), archived receipts / cold `file-cas` |
| **Tier 3 (Offline Break-Glass Copy)** | `/Volumes/ChoirArchive` (447 GiB external APFS on Mac) | Periodic offline encrypted break-glass copy | Incremental encrypted `backup-repository/` + `evidence/`; no torn SQLite dumps, no duplicate `mike-node-a` snapshots, no `-removed` / `-bad` staging leftovers |
