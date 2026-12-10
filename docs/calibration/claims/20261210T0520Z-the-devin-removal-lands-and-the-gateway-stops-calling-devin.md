---
id: 20261210T0520Z-the-devin-removal-lands-and-the-gateway-stops-calling-devin
recorded: 2026-12-10T05:20Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-10T20:00Z
evidence_source: the first GitHub Actions run of lane devin-lane-out; main's CI run and the staging deploy for the landed commit; the staging gateway's journal after the deploy
status: settled
settled: 2026-12-10T08:04Z
outcome: true
evidence: the lane's first CI run 48479549477 (c1bbc63ab) was green; review seat 2 then sent the change back twice and accepted the third version, and lane run 48488374696 on ce9b2b026 was green; the lander landed ce9b2b026 on its first attempt; main CI run 48490831355 green with Deploy to Staging (Node B) success; staging serves ce9b2b026; the staging gateway started at 2026-12-10T07:02:40Z with seven provider: resolved lines and none for devin, and its journal read at 08:04:29Z has 5,345 lines since that start, none naming devin and none saying unsupported provider. True by the claim's terms; the two review send-backs are not among them
brier: 0.25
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
