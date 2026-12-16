---
id: 20261216T0858Z-k9-wm1-fixed-lane-ci-and-re-review-pass
recorded: 2026-12-16T08:58Z
who: lead
kind: landing
p: 0.80
settle_by: 2026-12-17T23:59Z
evidence_source: GitHub Actions CI run on updated lane/k9-wm1-hypergraph plus fresh Seat 1 (Hydrogen) and Seat 2 (Sonnet 5.5) red review verdicts
status: settled
settled: 2026-12-16T09:12Z
outcome: false
brier: 0.64
evidence: Both rev3 red review seats (Hydrogen and Sonnet 5.5) returned BLOCK on 4b7621bb6 for 4 real defects (Split/Merge stale LoadObject hash re-read causing 1-11% TestF13 failures, Cite clobbering supersession slot in Snapshot.Citations, Cite missing author check, and non-Call writers able to mint StrokeForecast).
---
After moving raw objectgraph reads into `internal/objectgraph/wm_backend.go`
(clearing `scripts/check-store-handles`), fixing all three Seat 1 blocking
findings (Law L9 citation-kind filter, Law L8 removal of the
`ScoreTextureVsCapture` carve-out, and cross-`Store` `PutBatchConditional`
atomicity in `Call`/`Split`/`SettleAtHorizon`), and rebasing onto `origin/main`
`9db44c572`, every required GitHub Actions CI job passes green and both red
review seats return CLEAR.
