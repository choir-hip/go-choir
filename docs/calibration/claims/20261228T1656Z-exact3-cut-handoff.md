---
id: 20261228T1656Z-exact3-cut-handoff
recorded: 2026-12-28T16:56Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-29T16:56Z
evidence_source: Swift probe with the pinned player URL resolver and shifted-fixture.ts
status: open
---
On the Mac the existing Swift locator will accept the same synthetic
MP3 as Web, find the 7.3 second shift within 0.3 seconds and provide a
30 second cut within 0.3 seconds via app:/tmp/. The player resolver
will refuse the raw file URL and the discarded app address.
