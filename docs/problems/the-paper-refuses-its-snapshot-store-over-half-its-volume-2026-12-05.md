# The paper refuses its own snapshot: the store is larger than half its volume (2026-12-05)

Standing: governing | kind: happened | settled-by: the paper's console showing a completed snapshot capture, or the owner's ruling on how the paper is snapshotted

## Problem

The paper's runtime refuses its snapshot capture every ten minutes. The
capture copies the whole store to a scratch file on the same data volume
first. The store is 80 GB and the volume has 44 GB free, so the copy cannot
fit, and it will not fit again while the store keeps growing inside a 128 GiB
image.

## Evidence

- Paper console on Node B, 2026-12-05 06:30:55 UTC: "runtime: snapshot
  refused (retry in 10m0s): free space 43876470784 bytes on the data volume
  is under the 82258726912 bytes this capture needs: the store's 80111243264
  bytes for the scratch copy plus the 2147483648-byte floor".
- The same line 27 times between 02:10 and 06:30 UTC. The console files
  rotate about hourly and five are kept, so 02:10 is only the oldest line
  still on disk, not the first refusal.
- The store was 51 GiB on 2026-11-22
  (compact-copy-staged-on-a-51-gib-store-holds-node-b-under-the-deploy-floor-2026-11-22.md).
- Host side: the paper's data image holds 82 GiB of Node B's disk and grew
  2.8 GiB in the last 24 hours (the host's disk forecast, 06:25 UTC).

## Belief

Any store-sized copy on the paper's own volume stopped fitting when the
store passed about 63 GiB. The snapshot is the first to say so; the compact
copy has the same shape. Not yet read from the code: whether another path
can snapshot a store this size, and what a restore loses without a recent
snapshot.

## Findings of the read-only investigation (2026-12-05)

Full report: docs/evidence/node-b-disk-relief-options-2026-12-05.md.

- The paper's last completed snapshot is 2026-11-26 16:41 UTC, at event
  14,492,539 (the control database's `computer_snapshot_roots`). The tape
  head is 16,143,792. The tail is 1.65 million events; the recovery bound
  is 720,000 (`MaxRecoveryTailEvents`).
- So a rebuild of the paper onto an empty disk is refused today, and has
  been since about 2026-11-30. Ordinary boots, refreshes and deploys resume
  from the store itself and are not affected.
- The paper's only current off-host protection is the nightly backup, which
  copies its data image.
- No code on main can snapshot a store larger than half its volume: every
  capture copies (`internal/agentcore/snapshot_producer.go`). The one-pass
  capture is on the unmerged branch `lane/snapshot-capture-s3`.
- Enlarging the image is not a fix on Node B: the scratch copy would be
  written on the host's disk.
- The store is 74.6 GiB and grows about 3 GiB a day; nothing in it is ever
  superseded or deleted.

## Remaining error

- The date the refusals began is an estimate (2026-11-26 to 11-28).
- What the store is made of today is not known; the last reading by kind is
  from 2026-11-23.
- Nothing was changed for the paper. Landing the one-pass capture, or moving
  the paper to the larger host, is the owner's decision.
