---
id: 20261216T2245Z-k11-disk-reclamation-s3-tiering-and-restore-drill-pass
recorded: 2026-12-16T22:45Z
who: lead
kind: experiment
p: 0.80
settle_by: 2026-12-19T23:59Z
evidence_source: Live host statfs/df readings on node-b, node-a, and /Volumes/ChoirArchive; GitHub Actions deploy run 49899357473 and scripts/proofs/matrix-federation.sh output; live S3 restic check and timed d@e restore drill output; staging read-through proofs after local eviction of tiered tape-seg and capture-bodies; and go-choir-disk-forecast / go-choir-growth-meter readings
status: settled
settled: 2026-12-17T03:22Z
outcome: false
evidence: All functional and durability goals passed 100% on staging with zero data loss and +510.7 GiB total reclaimed across 3 tiers (Node A 185.23->428.79 GiB free / 55% used after D1 98 GiB + D2b 232 GiB /srv/choir-backup/nodeb; ChoirArchive 8.9->156 GiB free / 66% used; deploy 49899357473 unblocked & matrix-federation.sh passed; D2b live S3 backups + 45s timed d@e restore drill + verify passed on 0ce75c45d / CI 49934856546; D2a/D2c/D3a deployed on aadefbffa / CI 49946675834 with 5,066 tape-seg files = 136.43 GB tiered and live corpusd read-through verified; D3b/D3c deployed on 689496f28 / CI 49956013926 with 38,845 capture-bodies = 2.56 GB tiered + read-through verified and 16,347,311 receipts archived to S3 shrinking computer_event_append_receipts 30 GB->4,059 MB; Node B offhost push retired on c17026300 / CI 49963730109). Settled false strictly because the two Node B quantitative free-space thresholds in the conjunctive claim missed: D1 immediate Node B free reached 77 GiB (vs >130 GiB) because btrfs compression meant 85 GiB apparent deleted freed 28 GiB physical, and final Node B free is 169.18 GiB / 64% used (vs >220 GiB / <50%), trending ~195-200 GiB as remaining ~23.4 GiB >30d capture-bodies and 8.8 GiB pg_wal drain (hot working set floor is ~260 GiB: live Autopaper 106 GiB VM + 7-day active file-cas-chunks 51 GiB + graph PG 26 GiB + /nix/store 27 GiB).
brier: 0.64
---
Executing K11 (`docs/definitions/choir-tiered-storage-and-s3-cold-archive-2026-12-16.md`)
through stations D1, D2a-D2c, and D3a-D3c will: (1) reclaim disk immediately to
>130 GiB free on node-b, >280 GiB free on node-a, and >140 GiB free on
`/Volumes/ChoirArchive`, unblocking staging deploy `49899357473` and passing
`scripts/proofs/matrix-federation.sh`; (2) fix `go-choir-offhost-backup`, land
live S3 restic backups with a passing `restic check` and timed `d@e` restore
drill, and deploy an automated fail-closed superseded-image reaper; and (3)
deploy S3 cold-tiering with verified read-through for sealed `tape-seg` and
`capture-bodies` plus bounded hot footprint for `computer_event_append_receipts`
and `file-cas-chunks` so Node B holds >220 GiB free (<50% used) with no active
data loss.
