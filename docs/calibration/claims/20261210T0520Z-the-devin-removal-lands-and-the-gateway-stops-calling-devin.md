---
id: 20261210T0520Z-the-devin-removal-lands-and-the-gateway-stops-calling-devin
recorded: 2026-12-10T05:20Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-10T20:00Z
evidence_source: the first GitHub Actions run of lane devin-lane-out; main's CI run and the staging deploy for the landed commit; the staging gateway's journal after the deploy
status: open
---
Lane devin-lane-out removes Devin as a model provider. By the settle time:
the lane's first CI run is green; it lands on main with main's CI run and the
staging deploy green; and the staging gateway's journal, from its first start
on the landed commit, has "provider: resolved" lines for other providers,
none for devin, and no line naming provider devin in the hour after.

False if the lane's first CI run fails, if the landing needs more than one
attempt, if the deploy is red, if it has not landed by the settle time, or
if the journal shows Devin registered or called after the deploy.

Known: the staging gateway logged "provider: resolved devin" at its start of
2026-12-10 01:22 and 53 failed Devin requests in the day before. 58 percent
of this ledger's landing claims have settled true.
