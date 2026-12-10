---
id: 20261210T1803Z-the-pacing-and-dead-model-removal-lands-and-calls-keep-flowing
recorded: 2026-12-10T18:03Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-11T06:00Z
evidence_source: the first GitHub Actions run of lane pacing-out; the lander's log; main's CI run and the staging deploy for the landed commit; the staging gateway's journal for the hour after its first start on that commit
status: open
---
Lane pacing-out removes the gateway's Devin pacing code with its shed fields
on the wire, removes the two models the catalogue marks dead (beam-free and
recursive/flint-v1.0:free) from the default pool and the catalogue, and
removes Devin from the published privacy policy. By the settle time: the
lane's first CI run is green; the lander lands it on its first attempt;
main's CI run and the staging deploy are green; and in the hour after the
staging gateway's first start on the landed commit its journal has at least
100 "inference succeeded" lines and no line saying "unsupported provider" or
"unsupported model".

False if the lane's first CI run fails, the lander needs a second attempt,
main's CI or the deploy is red, it has not landed by the settle time, or the
journal shows fewer than 100 successes or any such refusal in that hour.
Review send-backs do not count; they are named in the settlement.

Known: in the hour after the gateway's start of 2026-12-10T07:02:40Z it
logged 1,166 successes and no such refusal. The journal cannot show the
pool change itself: in the eight hours to 18:02Z it named neither dead
model once, because computers hold a member that refuses hard. The pool and
the remap of stored selections are shown by tests only. 59 percent of this
ledger's settled landing claims are true.
