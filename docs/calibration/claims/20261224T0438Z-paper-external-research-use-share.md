---
id: 20261224T0438Z-paper-external-research-use-share
recorded: 2026-12-24T04:38Z
who: builder
kind: runtime
p: 0.55
settle_by: 2026-12-27T04:00Z
evidence_source: GET /api/calibration research_gap.used and .unused on the live Paper (authenticated owner request to https://choir.news/api/calibration) on the first boot that runs the commit adding docs/changes/2026-12-23-research-casts-scored-by-texture-citations.md; count used / (used + unused) and require at least 10 externally settled casts.
status: open
---
On the live Paper, from the first boot carrying the external Research
outcome through 2026-12-27T04:00Z, at least 30% of externally settled
Research Casts are marked `used` by Texture's committed revision (used /
(used + unused) >= 0.30 with used + unused >= 10). If fewer than 10 Casts
are externally settled by 2026-12-27T04:00Z the claim lapses. The outcome is
the live computer's own `research_gap` counts from committed citations; the
author cannot write them except through real Texture revisions after a
Report, and the self-score is not part of the ratio.
