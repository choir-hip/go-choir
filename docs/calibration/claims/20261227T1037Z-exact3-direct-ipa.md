---
id: 20261227T1037Z-exact3-direct-ipa
recorded: 2026-12-27T10:37Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-30T12:00Z
evidence_source: Pinned mobile worker package inspection and physical iPhone receipt
status: settled
settled: 2026-12-27T10:42Z
outcome: true
evidence: Port Live build 2 matched framework bytes before signing, passed strict deep verification and restored 240 and 630 then 360 and 630 in PID 14198 after 14171. See docs/evidence/exact3-port-texture.md.
brier: 0.1225
---
Supply the two-widget renderer before running ios-payload. Require matching
unsigned framework executable bytes in the IPA, strict signing verification,
and a fresh Port Live process restoring both previously saved widgets at
240 and 630 and changing the first to 360. No post-build binary replacement.
