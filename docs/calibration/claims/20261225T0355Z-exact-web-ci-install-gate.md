---
id: 20261225T0355Z-exact-web-ci-install-gate
recorded: 2026-12-25T03:55Z
who: exact-web orchestrator (Gemini 4 Neon)
kind: landing
p: 0.85
settle_by: 2026-12-27T20:00Z
evidence_source: green CI run on the exact-web-ci commit after two RED reviews, plus Node B deploy receipt showing scripts/node-b-ci-gate updated and node-b-ci-gate-test passing in CI
status: open
---
Phase 1 of C3 (`exactweb` verb in `scripts/node-b-ci-gate` and `.github/scripts/node-b-ci-exactweb`) passes both RED review seats and CI with zero blocking security regressions, deploys cleanly to Node B (host OS activation only, no guest refresh), and leaves `exact-current`, `frontend-current`, and running services intact.
