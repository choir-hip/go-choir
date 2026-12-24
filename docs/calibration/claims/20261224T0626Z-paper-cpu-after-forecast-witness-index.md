---
id: 20261224T0626Z-paper-cpu-after-forecast-witness-index
recorded: 2026-12-24T06:26Z
who: lead (Opus 5.6, resource efficiency)
kind: performance
p: 0.8
settle_by: 2026-12-25T12:00Z
evidence_source: a 60 s pprof CPU profile of the live Paper autoputer, taken 40 to 120 minutes after the boot that first runs this change
status: open
---
In that profile `worldmachine.checkForecastIndexed` and
`worldmachine.BeatLifecycle` together hold under 5% of the samples (71% on
2026-12-24 at 06:17Z), and total samples are under 200% of one core (327%
then). Either number missed is false.
