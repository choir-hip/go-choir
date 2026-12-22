---
date: 2026-12-22
title: Research-gap forecasts from settled outcomes, and the Texture and Research track record
class: orange
---
What: a Texture's Research-gap forecast now takes its probability and expected
quality gain from the computer's settled `research-outcome:*` learning records,
not a fixed 0.5 and 0.5. The probability is (2 + supported) / (4 + casts). The
gain is the same posterior with a supported cast worth a half, plus a quarter
for up to two new claims and a quarter for an independent origin. The unit is
the Cast: its interim and final Reports are one outcome (the largest claim and
origin counts, never their sum). The counts join the router's learning fold,
read once from the ledger and then kept up to date. Texture and Research runs
get a "Research track record:" user turn after their history, once per
activation when it changed, with counts, averages per cast and one line of
guidance; none on a computer with no settled cast. `GET /api/calibration` adds
`research_gap`, with the Brier score of the settled forecasts (-1 until one has
settled). Nothing is capped or refused, and Engineering's digest and its A/B
split are unchanged.

Why: on the live Paper, Research was the largest user of wall time (3,420 s
over 215 runs, 23 compile errors, from the run traces), every gap forecast said
0.5, and calibration feedback reached only Engineering.

Proof: not proved on staging. Local `-race` tests in
`internal/agentcore/research_gap_learning_test.go` failed on the old code and
pass. Not measured: whether either desk casts or verifies differently. The note
is not behind an A/B split, so its effect has no control. `choir.Pack()` does
not carry it.

Replaced: the hardcoded `Probability: 0.5, ExpectedQualityGain: 0.5`.

Undo: revert the commit. Forecast records already written keep their numbers.
