---
id: 20261202T2000Z-second-deploy-key-lands-by-the-lane-shortcut
recorded: 2026-12-02T20:00Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-03T12:00Z
evidence_source: the lane run for lane/deploy-key-2; scripts/land-queue --wait-staging deploy-key-2 (its log: whether the lane's own run was used with no candidate branch); main's CI run and the deployed commit; on Node B, two keys in /etc/ssh/authorized_keys.d/choir-deploy
status: settled
settled: 2026-12-02T20:20Z
outcome: false
evidence: attempt 1 of scripts/land-queue was set aside at gates (the lead's change entry had no front matter); attempt 2 landed 06c1e3d19 by the lane shortcut ("lane push run 46956815643 already covers 06c1e3d19f; no candidate"), main green, staging serves it, Node B lists two keys. False on the first-attempt term only; the shortcut is proved.
brier: 0.25
---

The change that makes Node B accept a second deploy key lands on its first
attempt through the lane shortcut (the lander uses the lane's own green
run and pushes no candidate branch), main's run is green, staging serves
the commit, and Node B then lists two keys for choir-deploy. False if a
candidate run is needed, on a second attempt, or if the deploy fails.
Review: both seats accepted (review 1).
