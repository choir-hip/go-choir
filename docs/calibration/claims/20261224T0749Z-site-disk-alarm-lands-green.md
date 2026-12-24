---
id: 20261224T0749Z-site-disk-alarm-lands-green
recorded: 2026-12-24T07:49Z
who: builder (DeepSeek v4.1 Flash via OpenCode)
kind: landing
p: 0.85
settle_by: 2026-12-26T12:00Z
evidence_source: the GitHub Actions lane CI run on lane/site-disk-alarm for the pushed commit (gh run list --branch lane/site-disk-alarm --commit <pushed sha>, its job conclusions, and the shell and Nix Evaluation Gates jobs running the new site-disk tests)
status: settled
settled: 2026-12-24T09:10Z
outcome: false
evidence: lane CI run 51545094315 on ad7cc4256; job Nix Evaluation Gates failed, five checks of scripts/test-home-instruction-eval.sh that pinned a site with no peer port. The change's own tests passed; the suite was not in its local check list.
brier: 0.7225
---
The pushed lane/site-disk-alarm commit's GitHub Actions lane CI run is green:
every attempted job passes, including `scripts/test-node-b-host-disk-status.sh`,
`scripts/test-node-b-site-disk-alarm.sh`, `scripts/test-site-disk-alarm-eval.py`,
`scripts/test_node_b_disk_policy.py`, and the host-module/home-role evaluation
checks. Any failed job, or a new site-disk test that did not run, makes this
false. This is a lane landing claim, not a deployed proof on Node A or Node B.
