---
id: 20261201T1840Z-host-alerts-land-and-the-drill-mails-once
recorded: 2026-12-01T18:40Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-02T12:00Z
evidence_source: scripts/land-queue --wait-staging host-alerts (exit code, CI, deployed commit); then on Node B the journal of go-choir-host-alerts-test.service (the line "accepted") and of go-choir-host-alerts.service across a drill with a transient failing unit
status: settled
settled: 2026-12-01T19:16Z
outcome: true
evidence: scripts/land-queue exited 0 on attempt 1 (bccbdad10, CI green, staging served it); Node B journal 19:09:29Z "host-alerts: test mail accepted by maild"; drill with unit alert-drill-two, maild send count 1 after the first sweep, 1 after the second while the unit stayed failed, 2 after the third once cleared, no state file left, the sweep unit never failed. A first attempt at the drill was spoiled by the lead (a wrong path, then five starts in ten seconds tripping the unit's start limit, which the lead reset); it is not counted.
brier: 0.25
---
Lane `host-alerts` lands on its first run, and on Node B, with the recipient set, the test unit's mail is accepted by maild, and a drill with one deliberately failing unit produces exactly one alert on the first sweep, nothing on the second, and one recovery mail after the unit is cleared, with the sweep's unit itself ending active each time. It fails if the landing needs a second run, if the unit's sandbox cannot read the journal, the unit list or the credential, or if the script behaves differently under the host's tools than under the selftest's fakes.
