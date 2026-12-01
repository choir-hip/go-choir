---
id: 20261201T1840Z-host-alerts-land-and-the-drill-mails-once
recorded: 2026-12-01T18:40Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-02T12:00Z
evidence_source: scripts/land-queue --wait-staging host-alerts (exit code, CI, deployed commit); then on Node B the journal of go-choir-host-alerts-test.service (the line "accepted") and of go-choir-host-alerts.service across a drill with a transient failing unit
status: open
---
Lane `host-alerts` lands on its first run, and on Node B, with the recipient set, the test unit's mail is accepted by maild, and a drill with one deliberately failing unit produces exactly one alert on the first sweep, nothing on the second, and one recovery mail after the unit is cleared, with the sweep's unit itself ending active each time. It fails if the landing needs a second run, if the unit's sandbox cannot read the journal, the unit list or the credential, or if the script behaves differently under the host's tools than under the selftest's fakes.
