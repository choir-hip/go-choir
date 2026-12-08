---
id: 20261208T2310Z-restructure-passes-checks-and-review
recorded: 2026-12-08T23:10Z
who: orchestrator
kind: ready
p: 0.6
settle_by: 2026-12-09T12:00Z
evidence_source: the output of scripts/check-goal-files, scripts/check-entries and scripts/check-doc-standing on the lane's final commit, and the review seat's verdicts for each round
status: settled
settled: 2026-12-08T23:24Z
outcome: true
brier: 0.16
evidence: round 1 (a Sonnet seat that did not write the lane) returned one blocking finding, a missing dependency of the second paper computer on the prerequisites, and four non-blocking; the author answered in 0d21284ef; round 2 (a fresh Sonnet seat) returned accept with three non-blocking wording findings, answered in the commit that carries this settlement. Both seats saw the three checks pass on the lane (80 goal files pass; check-entries ok; 316 Standing lines ok). Settled by the orchestrator from the seats' verdicts; the claim and its settlement reach main together, so the record of its entry before the evidence is the orchestrator's ledger and not main.
---

The restructure lane (k7-restructure: the two paper-track missions redrawn as
the graph mission and the newsroom mission) passes scripts/check-goal-files,
scripts/check-entries and scripts/check-doc-standing, and its review seat
accepts it with no open blocking finding within two review rounds.

The orchestrator entered this claim at 2026-12-08T23:10Z in its own ledger,
before any evidence; the lane carries it as a file and keeps that time. The
lane's author does not settle it.
