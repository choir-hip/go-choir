---
id: 20261227T1325Z-exact2-live-polish-ci
recorded: 2026-12-27T13:25Z
who: implementation subagent
kind: experiment
p: 0.85
settle_by: 2026-12-30T12:00Z
evidence_source: Pushed lane exact2-live-polish GitHub Actions CI run conclusion and job list
status: settled
settled: 2026-12-27T14:10Z
outcome: true
evidence: GitHub Actions CI run 52119709441 on 968b4afa301f796669f7f0a8b4522cb9923d8be6 concluded success (Landing Gates, Docs Truth Check, Vocabulary Gates, Package Modularity, Autoradio Shared-Code Tests, Build Frontend, Heresy Detector, 4/4 Nix Evaluation Gates); Exact Web run 52119709221 on the same SHA concluded success; the 40 targeted contract tests passed locally on the same tree.
brier: 0.0225
---
The pushed lane `exact2-live-polish` ran green on its own push (every required
job including Autoradio Shared-Code Tests and Build Frontend, landing gates
and package modularity), and the exact head SHA's contract tests pass for the
new wide Autopaper layout, universal/RADIO close behavior, hidden minimized
tray, and the Svelte landing Play at the top without the department explainer.
Settle from the Actions run read with `gh run view` and the contract job
output, not from local test output.
