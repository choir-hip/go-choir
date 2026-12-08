---
id: 20261208T0922Z-the-witness-definition-lands-and-deploys
recorded: 2026-12-08T09:22Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-09T12:00Z
evidence_source: the lander's log for lane c1-witness; main's CI run and its staging deploy; the deploy log's refresh plan
status: open
---

The witness definition (lane `c1-witness`: the witness's own flake under
`witness/`, its prober and its append-only record) lands on the lander's
first attempt without the lane being set aside, deploys green, and
refreshes no computer, because it adds no guest content.

False if the lander sets the lane aside, the deploy is not green, or the
deploy refreshes a computer.
