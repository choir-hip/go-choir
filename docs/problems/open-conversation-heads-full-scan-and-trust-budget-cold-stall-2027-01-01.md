# Paper cell reads and cold Texture budgets hold dispatcher slots

The supplied Paper goroutine profiles on 32c561540545 from 07:29–07:31 UTC
on January 1 showed six calls in openConversationHeads through
ListObjectsByKindOwnerWhere with an unlimited header read. Each desk_go_eval
can reach it through rlmReductionForDeskCall, loadCellRecords, outstandingRecords,
PendingRounds and OpenRoundsAddressedTo. A row ID of 515,162 indicates scale,
but does not measure the number of closed heads scanned. Two Texture slots
waited in buildTextureFrame → textureCaptureTrustBudget → AcquireSharedSnapshot
during a reported 14.5 minute cold load on the roughly 60 GiB database.

We expect a sparse open set and the existing bounded snapshot reader to
remove these waits. Initial validation still reads historical bodies. Only a
deployed profile can establish its cost and the effect on throughput.

## Failure list before implementation

- Body-dependent validation fails on either page or repair reads, omits malformed
  bodies, trusts stale keys, or disagrees with rehydration on nonmembers.
- Reads scan history, count twice, lose reader checks, cross owners or computers,
  return tombstones, reorder results or disagree with inbox filters.
- Closing, reopening or tombstoning leaves the wrong membership. A stale hit
  fails to withdraw trust or to retry the original read.
- A blocked snapshot holds the dispatcher, reports false trust, loses the
  raw-read floor or prevents calibration after warmup.

The first race suite also failed TestBodyCodec because conversation heads
were eligible for zstd. A compressed closed body appears malformed to SQLite
and would remain a candidate. Keep new heads plain, including in compaction.
Existing compressed heads must still decode and filter correctly. Their
frequency on Paper is unknown, so the cost of those extra hits remains open.
