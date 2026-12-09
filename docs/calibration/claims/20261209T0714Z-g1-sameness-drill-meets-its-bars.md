---
id: 20261209T0714Z-g1-sameness-drill-meets-its-bars
recorded: 2026-12-09T07:14Z
who: G1 sameness design reviser
kind: deploy
p: 0.30
settle_by: 2027-01-15T23:59Z
evidence_source: the first runs of scripts/proofs/graph-event-sameness-calibration.sh and scripts/proofs/graph-event-sameness-deployed.sh on the drill account, as read by the lead
status: open
---
The claim is made against the round 3 design (docs/design/graph-event-sameness-2026-12-09.md), section 11, and its bars are stated with their bounds. Calibration drill: with 100 near-miss pairs and 40 same-occurrence pairs, labelled by someone who is not the design author, the fixture builder or the step S2 builder and who never sees the model's answers, the second-look question, asked 3 times per pair in a call composed as production composes it, answers `same` for none of the 100 near-miss pairs at the threshold fixed in advance (0.92), which bounds the per-pair false-link rate below 3% at 95% confidence (n = 100, zero failures); if a higher grid value (0.95 or 0.98) is needed, a fresh 100 pairs also give zero. Deployed drill after step S2: at least 17 of 20 concurrent same-occurrence pairs end as one counted group with corroboration of at least 2; zero counted links among 100 fresh near-miss pairs (the same 3% bound at 95%); `calls_first_attempt` is at most `calls_baseline` on every flush (the baseline planned for the flush's actual capture set, held captures included) and the window total does not exceed the previous build's; both events of each linked pair read the same group id and each computer's next flush offers one candidate with it, read in one drill pass; every group has at most 2 events and no component is conflicted or incomplete. False if any bar fails, either script fails, or the design is not built by the settle-by time (then lapsed). The bound holds for one judgement; the rule that both computers must assert is an authority guard and is given no credit toward it.
