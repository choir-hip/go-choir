---
id: 20261209T0714Z-g1-sameness-drill-meets-its-bars
recorded: 2026-12-09T07:14Z
who: G1 sameness design author
kind: deploy
p: 0.40
settle_by: 2027-01-15T23:59Z
evidence_source: the first run of scripts/proofs/graph-event-sameness-deployed.sh on the drill account after the sameness design's step S2 deploys, as read by the lead
status: open
---
On the two-computer drill after the event-sameness design (docs/design/graph-event-sameness-2026-12-09.md) lands, the first run of its proof script meets all four bars of its section 11: at least 17 of 20 concurrent same-occurrence pairs end as one event or one counted component with corroboration of at least 2; zero counted links among the 20 near-miss pairs; calls per flush equal the previous build's baseline on every flush; both computers' next flush offers one candidate per pair with the same component name. False if any bar fails, the script fails, or the design is not built by the settle-by time (then lapsed).
