---
id: 20261208T0500Z-the-paper-gets-a-snapshot-from-the-streaming-capture
recorded: 2026-12-08T05:00Z
who: lead
kind: landing
p: 0.45
settle_by: 2026-12-09T05:00Z
evidence_source: the lander's log; main's CI run and the staging deploy; then home's control database: a row in computer_snapshot_roots for the paper created after the deploy, with a head within 540,000 events of its tape head
status: settled
settled: 2026-12-08T05:01Z
outcome: true
evidence: landed first attempt as 2a7d6aadf; main CI run 47984961954 green; staging deploy success; the paper was refreshed onto the release at 04:26Z and home's control database shows a new snapshot root for it created 04:42:37Z at head 16,603,504 with the tape head 1,272 events past it at 04:44:50Z (tail was 2,110,965 before); 20,968 chunks, 17,918 uploaded, 0 probe errors; no abort, refusal or log-bound line; stall lines no more frequent during the capture; the paper kept publishing. The lead wrote this claim's recorded time about seventy minutes ahead of the clock by mistake; the claim was on main (1d84a8e5b) before the landing started, and the evidence arrived at 04:42Z
brier: 0.3025
---

The streaming snapshot (lane `stream-snapshot`) lands within two attempts,
deploys, and within twelve hours of the paper's guest running the new release
the paper has a new snapshot root whose head is within 540,000 events of its
tape head.

False if the landing needs a third attempt, or the paper's capture is
refused, aborts on its log bound, or runs out its budget without a root in
that time. The paper's store is logging stalls and its read pool is full,
which is why this is under even odds.
