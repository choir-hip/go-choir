---
id: 20261224T0355Z-desk-cell-most-common-compile-reason
recorded: 2026-12-24T03:55Z
who: builder (DeepSeek v4.1 Flash via OpenCode)
kind: runtime
p: 0.35
settle_by: 2026-12-24T12:00Z
evidence_source: counts of reason= tokens on live Paper console runtime: cell lines with class=compile for the stated window (read from the live Paper console log)
status: settled
settled: 2026-12-24T09:27Z
outcome: false
evidence: live Paper console compile lines 07:30Z to 09:00Z - syntax_error 19, undefined_name 17, wrong_result_count 16, wrong_type 11, unterminated_string 11, wrong_arg_count 3, definition_loop 1; cumulative counts printed at 06:08Z and 07:14Z add syntax_error 2 and undefined_name 0; not counted - 06:00Z to 06:08Z and 07:14Z to 07:30Z, whose collected lines were lost in a T3 restart, where undefined_name would have needed at least 5 more than syntax_error
brier: 0.1225
---
Over the live Paper console's `class=compile` `runtime: cell` lines for the
stated window 2026-12-24T06:00Z to 2026-12-24T09:00Z (three hours, after the
reason-code change is deployed), `reason=undefined_name` is the single most
frequent reason code, strictly more than every other code. Test: the window's
console counts by `reason=` token; `undefined_name` highest is true, a tie, no
compile failures, or another code highest is false. Settled from the console
counts, not from local tests.
