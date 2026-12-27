---
id: 20261227T0911Z-exact3-public-widget-mount
recorded: 2026-12-27T09:11Z
who: lead
kind: experiment
p: 0.35
settle_by: 2027-01-04T12:00Z
evidence_source: Clean pinned module builds, package diagnostics and physical iOS and Android sessions against the port fixture
status: settled
settled: 2026-12-27T09:55Z
outcome: true
evidence: Physical Moto and owner-observed iPhone both showed 360, offline 840 and 770 after B. See docs/evidence/exact3-port-texture.md. This sequence excludes corrupt frames.
brier: 0.4225
---
At f120c7b3c7 one application-owned view module using the public provider
interfaces can host the upstream X3WD renderer on both devices, show 360,
recalculate 840 disconnected and accept B on refetch without modifying Exact,
duplicating the calculation in native code or replacing the app shell.
A reproducible provider or linkage refusal with a working ordinary module
control on the same target falsifies this path. Missing signing, devices or
time alone leave it inconclusive.
