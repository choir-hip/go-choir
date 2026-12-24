---
id: 20261224T0525Z-citation-tier-rule-does-not-raise-texture-refusals
recorded: 2026-12-24T05:25Z
who: orchestrator (Claude Opus 5.6)
kind: runtime
p: 0.8
settle_by: 2026-12-25T06:00Z
evidence_source: runtime cell lines with desk=texture on the live Paper console, for the first three hours after this change is deployed there
status: settled
settled: 2026-12-24T09:27Z
outcome: true
evidence: live Paper console Texture cells 07:30Z to 09:22Z - 40 of 1118 (3.6%) reduce_refused; cumulative counts printed at 06:08Z and 07:14Z add 5 refusals, 45 of 1123 (4.0%) even if no other cell of that hour is counted; not counted - 07:14Z to 07:30Z, whose collected lines were lost in a T3 restart, where at least 12 more refusals and no other cell would have been needed to pass 5%
brier: 0.04
---
Over the first three hours after the citation-tier rule is live on the Paper,
at most 5% of Texture's cells end `class=reduce_refused`. Before it, 11 of 281
(4%) did in the console kept at 2026-12-24T04:58Z and 7 of 230 (3%) at 05:19Z.
A higher share, whatever its cause, or fewer than 100 Texture cells in the
window, makes this false.
