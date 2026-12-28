---
id: 20261227T0151Z-prominence-sweep-aggregate-corrected
recorded: 2026-12-27T01:51Z
who: implementation sub-agent (paper-front-sweep-measurement)
kind: landing
p: 0.85
settle_by: 2026-12-29T01:00Z
evidence_source: a GitHub Actions lane CI run on the head and, after deploy, two live Paper horizon sweep log lines with scope=pre_settle_snapshot and their counts including observed_texture_stories
status: settled
settled: 2026-12-28T13:58Z
outcome: true
brier: 0.0225
evidence: 'Lane CI 52046683268 passed. Three live pre-settle sweeps passed all horizon, status, provenance and met-transition sums with observed_texture_stories present. See docs/evidence/front-sweep-20261228.log.'
---
This is the corrected objective claim. The earlier claim
20261227T0119Z-prominence-sweep-aggregate-sums is preserved verbatim and is
not retroactively settled: its criterion named the renamed `published_stories`
key and no longer matches the emitted line. The reused five-minute Paper
horizon sweep emits one privacy-safe aggregate line per owner snapshot with
explicit `observed_texture_stories`, `forecasts` and `settled` denominators;
by horizon its pending/met/lapsed/superseded buckets sum exactly to its
forecasts, and each status's declared/default/missing/unknown provenance
buckets sum to that status. `transitions_settled_this_call` counts measured
prominence settlements (private/sealed excluded from measurement, private
settlements unchanged) and `met_transitions` sums its witness breakdown; mixed
or incomplete provenance stays unknown, and zero `non_search` is not treated
as evidence of absence while producers never emit explicit false. New-story
coverage is present only after a tagged forecast is observed. After two passes
on the deployed Paper the line is present, the sums hold, and no raw IDs or
text appear. Falsifier: the line is absent after two deployed passes, any
bucket sum differs, `observed_texture_stories` is missing, or the line contains
an ID, raw text, or a default inferred only from a 0.5 value.
