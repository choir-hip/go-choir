---
id: 20261208T0500Z-the-paper-gets-a-snapshot-from-the-streaming-capture
recorded: 2026-12-08T05:00Z
who: lead
kind: landing
p: 0.45
settle_by: 2026-12-09T05:00Z
evidence_source: the lander's log; main's CI run and the staging deploy; then home's control database: a row in computer_snapshot_roots for the paper created after the deploy, with a head within 540,000 events of its tape head
status: open
---

The streaming snapshot (lane `stream-snapshot`) lands within two attempts,
deploys, and within twelve hours of the paper's guest running the new release
the paper has a new snapshot root whose head is within 540,000 events of its
tape head.

False if the landing needs a third attempt, or the paper's capture is
refused, aborts on its log bound, or runs out its budget without a root in
that time. The paper's store is logging stalls and its read pool is full,
which is why this is under even odds.
