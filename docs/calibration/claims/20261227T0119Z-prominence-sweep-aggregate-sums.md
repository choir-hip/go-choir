---
id: 20261227T0119Z-prominence-sweep-aggregate-sums
recorded: 2026-12-27T01:19Z
who: implementation sub-agent (paper-front-sweep-measurement)
kind: landing
p: 0.85
settle_by: 2026-12-29T01:00Z
evidence_source: a GitHub Actions lane CI run on the head and, after deploy, two live Paper horizon sweep log lines with scope=pre_settle_snapshot and their counts
status: settled
settled: 2026-12-28T13:58Z
outcome: false
brier: 0.7225
evidence: 'The deployed lines omit the forecast published_stories denominator. The renamed denominator is evaluated separately under 0151. See docs/evidence/front-sweep-20261228.log.'
---
The reused five-minute Paper horizon sweep emits one privacy-safe aggregate
line per owner snapshot with explicit `published_stories`, `forecasts` and
`settled` denominators; by horizon its pending/met/lapsed/superseded buckets
sum exactly to its forecasts, and each status's declared/default/missing/unknown
provenance buckets sum to that status. Value provenance is read only from
emitted tags (never inferred from 0.5); mixed or incomplete witness provenance
falls in unknown; new-story coverage is present only after a tagged forecast is
observed. After two passes on the deployed Paper the line is present, the
sums hold, and no raw IDs or text appear. Falsifier: the line is absent after
two deployed passes, any bucket sum differs, or the line contains an ID, raw
text, or a default inferred only from a 0.5 value.
