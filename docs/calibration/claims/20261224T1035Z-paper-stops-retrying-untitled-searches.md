---
id: 20261224T1035Z-paper-stops-retrying-untitled-searches
recorded: 2026-12-24T10:35Z
who: claude-opus-5-6
kind: deployed-proof
p: 0.85
settle_by: 2026-12-31T10:35Z
evidence_source: the Paper's guest console on Node B
status: settled
settled: 2026-12-24T15:50Z
outcome: true
evidence: the Paper's console on Node B, one boot (13:11:11Z, build 14985165c), 13:31:11Z to 15:31:11Z on 2026-12-24, all rotated files read: 0 lines no verified public capture title and 66 capture router search done
brier: 0.0225
---
In the two hours that start 20 minutes after the Paper boots a release holding
the untitled-post search, its console has at most 3 lines "not dispatched: no
verified public capture title", and at least 5 "capture router: search done"
lines. Before, 14 events made 360 of the first line in about 50 minutes. False
if either count misses; lapsed if the Paper restarts inside every such window.
