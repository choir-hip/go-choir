---
id: 20261227T0106Z-front-prominence-is-the-default
recorded: 2026-12-27T01:06Z
who: research sub-agent
kind: diagnosis
p: 0.65
settle_by: 2026-12-28T01:00Z
evidence_source: public GETs of https://choir.news/api/platform/publications/front, first page at limit=100 and one next_cursor page
status: settled
settled: 2026-12-27T01:06Z
outcome: true
evidence: two public front GETs, 199 of 199 present values in {0.5, 0.475}, the one 0.475 row at latest_revision 4, first-page top 30 overlap 30 of 30; part 2 was vacuous (all 200 rows at revision 2 or more)
brier: 0.1225
---
All three hold on the next read. (1) At least 95% of present `prominence`
values on the two pages are exactly 0.5 or 0.475. (2) Every row at 0.475 has
`latest_revision` of 2 or more. (3) On the first page, the front page's rank
(prominence x depth x 24-hour half-life, lead rule applied, no section habit)
has at least 29 of its top 30 in common with the same rank computed with every
present value replaced by 0.5. The first page's value counts were already seen
by the lead; the second page, the revision numbers and the rank comparison were
not.
