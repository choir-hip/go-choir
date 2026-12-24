---
id: 20261224T0626Z-paper-cpu-after-forecast-witness-index
recorded: 2026-12-24T06:26Z
who: lead (Opus 5.6, resource efficiency)
kind: performance
p: 0.8
settle_by: 2026-12-25T12:00Z
evidence_source: a 60 s pprof CPU profile of the live Paper autoputer, taken 40 to 120 minutes after the boot that first runs this change
status: settled
settled: 2026-12-24T09:42Z
outcome: true
evidence: 60 s pprof profile of the live Paper from 09:37:34Z on 70f48c9d3, 42 minutes after boot. Total 71.36 s, 118.9% of one core. checkForecastIndexed held 0.73% and BeatLifecycle was under the report's 0.5% cut. buildNewsroomIndex, which the claim does not name, held 6.07%. check-live-paper-health exited 0 in the same minute.
brier: 0.04
---
In that profile `worldmachine.checkForecastIndexed` and
`worldmachine.BeatLifecycle` together hold under 5% of the samples (71% on
2026-12-24 at 06:17Z), and total samples are under 200% of one core (327%
then). Either number missed is false.
