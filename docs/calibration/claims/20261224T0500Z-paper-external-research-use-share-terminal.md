---
id: 20261224T0500Z-paper-external-research-use-share-terminal
recorded: 2026-12-24T05:00Z
who: builder
kind: runtime
p: 0.5
settle_by: 2026-12-27T04:00Z
evidence_source: GET /api/calibration research_gap.used and .unused on the live Paper (authenticated owner request to https://choir.news/api/calibration) on the first boot that runs the commit adding docs/changes/2026-12-23-research-casts-scored-by-texture-citations.md; count used / (used + unused) and require at least 10 terminally settled casts.
status: open
---
On the live Paper, from the first boot carrying the terminal external Research
outcome through 2026-12-27T04:00Z, at least 30% of terminally settled
Research Casts are marked `used` (used / (used + unused) >= 0.30 with
used + unused >= 10). The verdict walks the story's parent chain from the head
(at most 128 point reads) to the stop revision at or before the Cast's first
Report (or the root); the baseline is that stop revision's sources plus the
Cast's own captures. Each Report source is timed from the first Report of the
Cast that brought it. A Cast is `used` when a later ordinary Texture-authored
committed revision introduces such a source relative to its own parent and
outside the baseline; it is `unused` only from the Cast's final Report, after
three eligible ordinary Texture-authored revisions without such an
introduction. Host-written evidence embeds and owner edits/reverts neither
count as use nor toward the count. Neither a revision nor its run durably
records what the frame had read, so the first ordinary Texture revision after
the final Report may have been framed before it and the count starts from the
second later revision (four after the final Report, not three). A Cast with no
final Report never settles `unused` and stays open; such Casts, Casts left open
by failed capture URL lookups that could change the answer, full inbox windows
that may hide an earlier Report or the Cast, or unparseable Report packets
while other Reports do not decide them, are excluded from used + unused and
may bias the rate. The terminal record is written once and later citations do
not change it; self verdict comes from Report packets, and a missing forecast
record invents no probability and is left out of Brier while still counting
used/unused. If fewer than 10 Casts are terminally settled by
2026-12-27T04:00Z the claim lapses. The outcome is the live computer's own
`research_gap` counts from committed citations; the author cannot write them
except through real Texture revisions after a Report, and the self-score is
not part of the ratio.
