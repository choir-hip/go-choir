---
id: 20261208T0922Z-the-witness-definition-lands-and-deploys
recorded: 2026-12-08T09:22Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-09T12:00Z
evidence_source: the lander's log for lane c1-witness; main's CI run and its staging deploy; the deploy log's refresh plan
status: settled
settled: 2026-12-08T09:49Z
outcome: false
evidence: the lander set lane c1-witness aside on attempt 1 at the gates step: scripts/selftest-gates-runner N3 'the tag scan sees the nine nix-tagged run lines' failed (the lane adds a nix-tagged check); its lane CI run 48028802425 had failed Landing Gates on the same check
brier: 0.25
---

The witness definition (lane `c1-witness`: the witness's own flake under
`witness/`, its prober and its append-only record) lands on the lander's
first attempt without the lane being set aside, deploys green, and
refreshes no computer, because it adds no guest content.

False if the lander sets the lane aside, the deploy is not green, or the
deploy refreshes a computer.
