---
id: 20261216T2245Z-k11-disk-reclamation-s3-tiering-and-restore-drill-pass
recorded: 2026-12-16T22:45Z
who: lead
kind: experiment
p: 0.80
settle_by: 2026-12-19T23:59Z
evidence_source: Live host statfs/df readings on node-b, node-a, and /Volumes/ChoirArchive; GitHub Actions deploy run 49899357473 and scripts/proofs/matrix-federation.sh output; live S3 restic check and timed d@e restore drill output; staging read-through proofs after local eviction of tiered tape-seg and capture-bodies; and go-choir-disk-forecast / go-choir-growth-meter readings
status: open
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
