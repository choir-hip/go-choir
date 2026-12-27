---
id: 20261227T1015Z-exact3-autoradio-structure
recorded: 2026-12-27T10:15Z
who: lead
kind: experiment
p: 0.55
settle_by: 2026-12-30T12:00Z
evidence_source: Physical Android showcase process ID, screenshot or accessibility capture, Rust push session log
status: settled
settled: 2026-12-27T10:18Z
outcome: true
evidence: Moto showcase PID 21990 received a reordered note and queue without refresh. K26draft survived, focus did not. See docs/evidence/exact3-port-texture.md.
brier: 0.2025
---
A disposable Autoradio layout file can change the visible structure of a
mounted Exact 3 first-party screen over the live stream without tapping
Refresh, restarting or rebuilding the client. Require a changed hierarchy
or visible ordering, one Playing Next list with unchanged item order, and
a retained scratchpad edit. This tests layout delivery only, without audio.
