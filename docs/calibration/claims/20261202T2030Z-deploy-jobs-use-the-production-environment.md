---
id: 20261202T2030Z-deploy-jobs-use-the-production-environment
recorded: 2026-12-02T20:30Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-03T12:00Z
evidence_source: scripts/land-queue --wait-staging deploy-env (exit code); main's CI run for the landed commit (the three deploy jobs' conclusions); the deployed commit on staging
status: settled
settled: 2026-12-02T21:30Z
outcome: false
evidence: three attempts were set aside at the local gates (a different check each time, each passing alone; other lanes were running gates at once) before the fourth landed 9b993030b by the lane shortcut; main run green; the deploy jobs were skipped because the change needs no deploy, so the deploy itself is not yet shown. Node B sshd logged one choir-deploy login with the new key (fingerprint hOaJ...) from the planning job of that run, so the environment secret works.
brier: 0.36
---

The change that puts the three deploy jobs in the GitHub environment
"production" lands on its first attempt, and main's run for it deploys to
staging with the new key (deploy-impact, prebuild and deploy all succeed,
staging serves the commit). False on a second attempt or a failed deploy
job. The gates were run on the lane before this forecast, which the last
one lacked. Review: both seats accepted (review 1).
