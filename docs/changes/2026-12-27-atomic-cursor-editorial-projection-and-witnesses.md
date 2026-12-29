---
date: 2026-12-27
title: Atomic cursor incremental editorial replay and fixed-head clock witnesses
class: orange
---
What: Added `internal/editorial`, a SQLite editorial projection whose Apply commits events, affected story states and cursor in one transaction, recomputes out-of-order arrivals in canonical order, handles identical/conflicting duplicate delivery, corrections, supersession and withdrawal, distinguishes explicit zero from absent scores and forecasts, binds forecasts to exact revision IDs, evaluates expiry at an explicit clock, sorts ties deterministically and renders historical refs. Witnesses are fixed to the exact applied head/clock/calibration/eligibility, stale/future heads are refused, and a lost projection rebuilds from the event log.
Why: Incremental editorial read models can move authority out of the hot store only if incremental results exactly equal full reconstruction at the same head and clock and never leak a later forecast to an older revision.
Proof: Local `go test ./internal/editorial` passes incremental versus full witness equality including out-of-order arrivals, atomic injected mid-apply rollback, conflicting duplicate refusal, expiry boundary, explicit zero versus absent, forecast binding, ties, corrections/supersession/withdrawal, stale/future head refusal and rebuild parity. Not wired to production beats/front and not deployed.
Replaced: Nothing runtime; additive package; no production read model or ranking change.
Undo: Revert the commit; package is additive and unwired.
