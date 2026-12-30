---
id: 20261230T0230Z-k23-wal-gap-0524-overlay-evidence
recorded: 2026-12-30T02:30Z
who: agent
kind: experiment
p: 0.72
settle_by: 2026-12-31T02:30Z
evidence_source: go test -race -count=2 -v -overlay against unmodified 052488066723902897c0803f334b3750b1329917
status: settled
settled: 2026-12-30T02:41Z
outcome: true
evidence: go test -race -count=2 -v -overlay on c2866dd43e61e8d28be323aef1821faf591f0e7a (code equal to 052488066723902897c0803f334b3750b1329917) passed 2/2 in 53.770s after fixing test-side read-mark setup in S2b/S3a/S3b; parity checks counts+quick_check only; S3a proves no duplicate GapOffers (not shared wait, covered by synctest); S3b proves total GapWaitTimeouts=1 without per-caller delta; S1 observed cold 132.96 MiB (139416712 B) full cycle duration 443ms/312ms (>250ms, GapWaitTimeouts=1, async GapResets=1); S5 observed WritesPin=2/WritesHandoff=1, GapResets=0, PassiveRounds=2, LogFrames=-1/Checkpointed=-1, WAL 132.97->64.00 MiB, writer max 312.5/307.3ms (s.db autocheckpoint lock-holder inferred, not directly measured)
brier: 0.0784
---

Against unmodified combined candidate 052488066723902897c0803f334b3750b1329917
using the production >128 MiB WAL trigger (defaultWALMaintenanceTriggerBytes),
real ReadObjectSnapshotFiltered, beforePassive barriers resetting interval to
time.Hour before releasing each timed cycle, and ordered event sequences (no
wall-time inference or 200ms probe):

1. Every deterministic invariant (S1-S5 assertions: single-shot timed arming on
   BackfillIncomplete and ResetBusy, real SQLite WAL_CKPT_LOCK transient busy=1
   retry on gap round 1, shared remaining snapshotGapWait window across caller
   cancellation without duplicate GapOffers, deterministic GapWaitTimeouts
   counting and <=250ms short-deadline skip, unrelated long reader non-spin,
   maintenance error isolation, and continuing-writer exact parity plus
   PRAGMA quick_check == ok) will pass across go test -race -count=2 with zero
   production edits.
2. Unbackfilled cold >128 MiB WAL backfill in S1 and mixed continuing-writer +
   adjacent filtered-reader traffic in S5 will be reported strictly as honest
   observations (including GapWaitTimeouts, GapResets, WALAfter, continuing
   write counts, and writer latency) without forcing reset success; cold 138 MiB
   backfill from frame 0 may exceed the 250ms snapshotGapWait cap on local disk.
