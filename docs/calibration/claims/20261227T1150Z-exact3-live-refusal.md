---
id: 20261227T1150Z-exact3-live-refusal
recorded: 2026-12-27T11:50Z
who: lead
kind: experiment
p: 0.6
settle_by: 2026-12-30T12:00Z
evidence_source: Pinned native host FFI mount, input returns and full projected scene after refusal
status: settled
settled: 2026-12-27T11:52Z
outcome: true
evidence: Refused -4 then -6. Subsequent events projected 720 and 810, sibling unchanged at 270. See docs/evidence/exact3-port-texture.md.
brier: 0.16
---
On a single host and arena after A then B at seven days, submitting the
first 36 bytes of B under a distinct content hash will be refused but
input eight will still succeed and project 720 with Revised days.
A second arena must remain at 270. Verify recovery and retry separately.
