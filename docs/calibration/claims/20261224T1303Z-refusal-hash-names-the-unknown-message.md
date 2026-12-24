---
id: 20261224T1303Z-refusal-hash-names-the-unknown-message
recorded: 2026-12-24T13:03Z
who: lead (Claude Opus 5.6)
kind: runtime
p: 0.8
settle_by: 2026-12-26T12:00Z
evidence_source: sig= tokens on live Paper console runtime: cell lines with desk=texture class=reduce_refused reason=other out_bytes=161, and what scripts/match-cell-sig prints for them
status: settled
settled: 2026-12-24T18:37Z
outcome: false
evidence: live Paper console, run 86033867, three desk=texture class=reduce_refused reason=other out_bytes=161 lines at 18:26:55Z, 18:27:22Z and 18:27:53Z, all sig=01f4f8.15f9af.b446a8, the first since the hashes went live at 15:35:56Z; scripts/match-cell-sig prints nothing for it (exit 1). Settled before the six hours end because the last sentence below makes such a line false
brier: 0.64
---
In the first six hours after refusal hashes are live on the Paper, at least one
161-byte Texture refusal is logged with a `sig=`, and `scripts/match-cell-sig`
names a place in `internal/` for it whose message, with its ids filled in, is
161 bytes long. No such line in six hours extends the window to the first one. A
line with no sig, or a sig that matches nothing or only messages of another
length, is false.
