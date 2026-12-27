---
id: 20261227T1001Z-exact3-ios-recovery
recorded: 2026-12-27T10:01Z
who: lead
kind: experiment
p: 0.7
settle_by: 2026-12-30T12:00Z
evidence_source: Device app container receipt from the iPhone Port Live diagnostic and LAN frame log
status: settled
settled: 2026-12-27T10:04Z
outcome: true
evidence: Port Live iPhone device receipt showed 0, -4, -6, slider 8 with 720, then 0 with 960. See docs/evidence/exact3-port-texture.md.
brier: 0.09
---
Keep message ID stable and key quarantine by received content. After a valid
220-byte frame on the iPhone, twice offer the first 195 bytes of the 196-byte
revision. Expect two rejections, the second quarantined, a working slider
at eight days showing 720 and the intact 196-byte revision showing 960 in
the same mounted view. A synthetic UIControl action tests the event path
only. Missing device access leaves this unproved.
