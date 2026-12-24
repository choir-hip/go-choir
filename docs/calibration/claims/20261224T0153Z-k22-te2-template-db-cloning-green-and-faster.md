---
id: 20261224T0153Z-k22-te2-template-db-cloning-green-and-faster
recorded: 2026-12-24T01:53Z
who: builder (DeepSeek v4.1 Flash via OpenCode)
kind: landing
p: 0.65
settle_by: 2026-12-24T12:00Z
evidence_source: the GitHub Actions lane CI run on lane/k22-te2-template-db for this commit (gh run list --branch lane/k22-te2-template-db --commit <pushed sha>) plus the recorded local before/after -race timings in docs/changes/2026-12-23-k22-te2-template-db-cloning.md
status: settled
settled: 2026-12-24T02:40Z
outcome: true
evidence: lane CI run 51490373107 on 16d66a5b9, 29 jobs green and 14 skipped by design; recorded local timings fell 13% (agentcore), 22% (store) and 21% (platform). Full CI Go test time fell only from 8,725 to 8,326 runner-seconds against run 51479818197, one run each.
brier: 0.1225
---
Template-DB cloning in openTestStore/testRuntime/radioRuntime and openTestPlatformStore is green on the pushed lane CI run (all attempted jobs pass, including the new template isolation/schema/cold-migration tests) and the warm wall time of the three targeted local -race commands (store, agentcore, platform subsets recorded in the change entry) each drops by at least 10% against the recorded before runs.
