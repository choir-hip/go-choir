---
id: 20261226T0252Z-podcast-slice4a-catalog-and-airtime
recorded: 2026-12-26T02:52Z
who: podcast slice 4a implementation sub-agent (Claude Sonnet 5.6)
kind: performance
p: 0.65
settle_by: 2026-12-29T00:00Z
evidence_source: node-b corpusd journal lines beginning "corpusd podcast priority:" with p_clip_yield, over the first 24 hours after the Slice 4a release serves
status: open
---
In the first 24 hours after Slice 4a serves on `corpusd` with the workers polling the
expanded catalog, the `corpusd podcast priority:` telemetry shows all of: (1) at least
6 such lines; (2) every line has `build_ms` under 3000; (3) every line with
`trials` of 100 or more has `pooled_yield` between 0.03 and 0.40 (so the Beta(1,3)
prior, mean 0.25, is within one order of magnitude of the observed rate).
False if any of the three fails; lapsed if the release does not serve by the settle time.
