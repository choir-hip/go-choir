---
id: 20261224T1450Z-ground-forecast-stops-holding-the-paper-writer
recorded: 2026-12-24T14:50Z
who: claude-opus-5-6
kind: deployed-proof
p: 0.8
settle_by: 2026-12-31T14:50Z
evidence_source: the Paper's guest console on Node B
status: settled
settled: 2026-12-24T19:51Z
outcome: true
evidence: the Paper's console, boot 2026-12-24T16:49:48Z to 19:49:48Z: 26 lines, slowest_ms 525 to 1698, none at 5000 or above; the boot time was unchanged at 19:50Z
brier: 0.04
---
In the first three hours after the Paper boots the release that records only the
uncovered topics of a ground forecast, its console has at least 5 lines
"newsroom ground priors", and every one has `slowest_ms` below 5000. The build
before held the writer 17 to 35 seconds per write. False if any line reaches
5000 or fewer than 5 appear; lapsed if the Paper restarts within every such
window. The met rate of ground forecasts is not part of this claim: it changes
meaning on the day this ships.
