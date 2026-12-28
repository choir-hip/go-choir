# Snapshot age alone cannot establish replay risk

At 12:45 UTC status-storage flagged a 32.7-hour root and 7.2 GiB of host
free space lost in six hours. Host free space was 177898 MiB. The producer
normally uses event distance with a weekly fallback. At 12:46 the control
database showed head 19217532 and root sequence 19006823, a 210709-event
tail. The production due point is 540000 and the recovery limit 720000.
Corpus health reported zero overdue, unrecoverable and ahead snapshots.

Belief: preserve the independent age alarm but include the signed head
difference so a reader can distinguish age from distance. A missing head
is unknown. Never turn an ahead root into a zero tail. Disk drain still
requires observation. This sample cannot establish restore success.

## A due capture was interrupted by a host connection refusal

Correction to the age analysis above. The event ceiling and weekly interval
are independent of the earlier replay-time trigger. At 13:23:41 UTC the
guest reported 214450 events, assumed 113 events/s, estimated replay 1898 s,
bound 240 s, due, no floor limit. Control health alone cannot tell that.

At 13:21:52–53 systemd stopped and started corpusd. The guest began a passive
checkpoint at 13:21:54 that took 38.972 s. At 13:22:33 the producer logged
a refused TCP connection asking which chunks were held after reading
22118977 of 23161066 pages (18m12s). The retry was due no earlier than
13:42:33. This timing fits a service replacement. It does not prove the
precise time of the dial. At 13:22:55 and 13:23:31 state.db allocation
remained 95149563904 bytes and WAL allocation moved from 4455088128 to
4493500416 bytes. A nominal journal size limit applies on WAL restart.

The stream already retries identical sealed PUTs. A single refused lookup
drops the whole stream. Test one delayed repeat of this same inventory
request on a refused connection only. Keep the original cancellation and
disk guards, fail on any other error and never infer a held chunk.

At 13:47 UTC the producer reported an evaluation at 13:43:41 and last
outcome backoff at 13:33:41, with the next attempt eligible at 13:42:33.
That describes the previous decision, not whether a capture is running.
The producer already tracks the interval covering Take through the cost
record to protect planned restarts. Expose that same boolean in the
existing status. It cannot prove progress, completion or restore safety.

## Scheduled retry completed on the unchanged guest

At 14:03:10 UTC, Paper guest 583eee8e7299 recorded a successful capture
started at 13:43:41. Head 19226563, 23,196,326 pages, 95,012,151,296
bytes, 1,168.872 seconds. Of 22,653 chunks, 20,421 were uploaded
(14,459,317,125 sealed bytes), 2,232 already held and zero probe errors.
The pin lasted 18m37.591s and the WAL grew 1,160,568,768 bytes during it.
The resulting producer observation showed 2,743 tail events, zero
consecutive refusals, due false and 24.27 seconds estimated replay at the
assumed 113 events per second. This verifies ordinary retry recovery,
neither a restore nor execution of the proposed transport change.

### Capture churn and free space

At 14:30 UTC status-storage still raised the fast drain flag. Between
13:00:30 and 14:00:01 the meter recorded a 30.79 GiB free-space drop.
Guest releases grew 9.71 GiB in real bytes while the Nix store shrank
6.55 GiB and the Paper image shrank 2.16 GiB. The hourly samples skipped
the heavy chunk walk. Do not add the overlapping release counters.

[File time groups](../evidence/paper-chunk-windows-20261228.log) separate
creation from claims, which update modification time. Files born in the
first capture window occupied 13.32 GiB. Of those, 882 were touched in
the second window. Another 1,350 touched then predated both. Together
these match all 2,232 held chunks. Second-window births match the
20,421 uploaded chunks and 14,459,317,125 sealed bytes exactly. Their
allocated size was 13.50 GiB. These windows include three minutes after
the hourly reading and allocated blocks need not equal exclusive space.
They explain substantial churn without fully reconciling free space.

The 19,294 first-window files with no later touch are not proved garbage.
Keep the root checks and 24-hour grace. Compare a later sweep after
December 29 13:23 UTC. No production data was removed.

### How much of Paper's snapshot data is shared?

At 16:00 UTC on December 28 the five registered roots referred to
112,896 distinct chunks. All were present by name in the Paper chunk
directory. Their logical sizes totalled 70.57 GiB, of which 69.42 GiB
(98.4%) appeared in just one of these roots. The measured allocation was
70.78 GiB before accounting for possible shared extents. This is a subset
of the current directory, so the earlier daily 62.8 GiB sample cannot be
used as its current size. See the [counts](../evidence/paper-root-overlap-20261228.log)
and [read-only probe](../evidence/paper-root-overlap-20261228.sh.txt).

The newest root shared 1,350 chunks with the previous root and no
additional chunks with older roots. Its 21,303 unique chunks totalled
14,975,461,315 bytes. This agrees exactly with 20,421 new uploads plus
882 files born during the interrupted capture and reused on retry, both
by count and by logical bytes. The held set therefore measures more than
reuse between registered snapshots. These totals do not prove which
individual files crossed the boundary.

The three oldest roots alone name 41.63 GiB unique to those individual
roots. They protect the restore window. Do not shorten the chain or count
these bytes as reclaimable. Measure changed page ranges in an isolated
copy before attributing churn to the database layout or chunk boundaries.
This metadata walk verifies neither contents nor restorability, and does
not measure references from other namespaces or explain all filesystem
growth. No production data changed.
