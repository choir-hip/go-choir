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
