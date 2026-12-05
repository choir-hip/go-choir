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

## Remaining error

- When the last snapshot completed is not established.
- What depends on a recent snapshot (a restore's base, a checkpoint) is not
  established.
- Nothing was changed. A read-only investigation is running; its findings
  will be added here.
