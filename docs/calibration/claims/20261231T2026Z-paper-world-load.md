---
id: 20261231T2026Z-paper-world-load
recorded: 2026-12-31T20:26Z
who: lead
kind: landing
p: 0.65
settle_by: 2027-01-01T20:26Z
evidence_source: Paper aggregate scope body scan result and boot health after deploying the streaming reader
status: open
---
On the first Paper boot with the streaming world snapshot reader, the first
full scan will report success for over 1.5 million rows in less than five
minutes without an OOM. A successful scan alone does not prove Front freshness.

Before deployment at 20:37 UTC the budget was tightened from fifteen to
five minutes to match the retained production deadline. Probability unchanged.
