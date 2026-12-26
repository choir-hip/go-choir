---
id: 20261226T1127Z-exact3-desktop-r9-conditional-save
recorded: 2026-12-26T11:27Z
who: lead
kind: landing
p: 0.70
settle_by: 2026-12-28T11:27Z
evidence_source: lane CI run on the Round 9 corrective SHA plus a fresh independent RED review
status: open
---
Round 9 corrective lane for Exact 3 Web desktop sync closes B1 (atomic conditional desktop save at the authoritative server boundary with no conflict side effects), B2 (durable owner-tagged offline edits before projection, provisional owner for tagged caches, flush before commit), and B3 (monotonic staged desktopLoad token order plus cached-restore re-read guard), with targeted Bun tests and staged-runtime tests green and no R6–R8 regression. The claim is settled by the lane CI run on the pushed corrective SHA and the independent RED review verdict, not by the author's local run.
