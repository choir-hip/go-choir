---
id: 20261224T0355Z-desk-cell-most-common-compile-reason
recorded: 2026-12-24T03:55Z
who: builder (DeepSeek v4.1 Flash via OpenCode)
kind: runtime
p: 0.35
settle_by: 2026-12-24T12:00Z
evidence_source: counts of reason= tokens on live Paper console runtime: cell lines with class=compile for the stated window (read from the live Paper console log)
status: open
---
Over the live Paper console's `class=compile` `runtime: cell` lines for the
stated window 2026-12-24T06:00Z to 2026-12-24T09:00Z (three hours, after the
reason-code change is deployed), `reason=undefined_name` is the single most
frequent reason code, strictly more than every other code. Test: the window's
console counts by `reason=` token; `undefined_name` highest is true, a tie, no
compile failures, or another code highest is false. Settled from the console
counts, not from local tests.
