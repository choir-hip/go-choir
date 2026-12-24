---
id: 20261224T0153Z-k22-te2-template-db-cloning-green-and-faster
recorded: 2026-12-24T01:53Z
who: builder (DeepSeek v4.1 Flash via OpenCode)
kind: landing
p: 0.65
settle_by: 2026-12-24T12:00Z
evidence_source: the GitHub Actions lane CI run on lane/k22-te2-template-db for this commit (gh run list --branch lane/k22-te2-template-db --commit <pushed sha>) plus the recorded local before/after -race timings in docs/changes/2026-12-23-k22-te2-template-db-cloning.md
status: open
---
Template-DB cloning in openTestStore/testRuntime/radioRuntime and openTestPlatformStore is green on the pushed lane CI run (all attempted jobs pass, including the new template isolation/schema/cold-migration tests) and the warm wall time of the three targeted local -race commands (store, agentcore, platform subsets recorded in the change entry) each drops by at least 10% against the recorded before runs.
