---
id: 20261224T1035Z-paper-stops-retrying-untitled-searches
recorded: 2026-12-24T10:35Z
who: claude-opus-5-6
kind: deployed-proof
p: 0.85
settle_by: 2026-12-31T10:35Z
evidence_source: the Paper's guest console on Node B
status: open
---
In the two hours that start 20 minutes after the Paper boots a release holding
the untitled-post search, its console has at most 3 lines "not dispatched: no
verified public capture title", and at least 5 "capture router: search done"
lines. Before, 14 events made 360 of the first line in about 50 minutes. False
if either count misses; lapsed if the Paper restarts inside every such window.
