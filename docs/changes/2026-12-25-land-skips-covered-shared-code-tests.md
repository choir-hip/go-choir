---
date: 2026-12-25
title: scripts/land skips local shared-code tests when covered by a green lane run
class: yellow
---
What: `scripts/check-shared-code-tests` gains `--covered-by-lane-run`, using the same authority as `scripts/gates --covered-by-lane-run`: it asks the sibling `scripts/lane-run-green --step-ok "Autoradio Shared-Code Tests" "Shared-code tests" <HEAD>` whether attempt 1 of the exact lane push commit succeeded on GitHub Actions, and refuses (running locally) when `lane-run-green` returns non-zero, is missing, or when the commit changes any file listed in `scripts/gates-self-certifying.txt` (including `check-shared-code-tests`, newly added to that list, or if the list is unreadable). `scripts/land` passes `--covered-by-lane-run` only when `DIRECT=1 && DOCS=0 && VERIFY=actions` (unchanged single lane on top of `origin/main`), prints `check-shared-code-tests:` narrowing/non-narrowing lines, and now also surfaces `gates:` narrowing/non-narrowing lines that were previously swallowed by `tail -n1`.

Why: `~/.cache/go-choir/land-timings.tsv` showed `shared-code tests` consumed 86%–90% of local wall time on every green-lane landing touching mobile/frontend/Texture/Rothko paths (`3d3bfc2a`: `437s` of `509s`, `gates: 16s`; `20a978f1`: `657s` of `726s`, `gates: 18s`; `6b8692c7`: `480s` of `539s`, `gates: 18s`; `e4fe1189`: `1s`, not needed; `06659176`: `431s`, with `gates: 1905s` because `4bf0eb633` touched self-certifying `scripts/land` — a reason `scripts/land` previously swallowed). CI's `Autoradio Shared-Code Tests` job runs the identical pinned `bun@1.4.2`, `@exact/passkeys` stub, `bun install --frozen-lockfile`, and `bun test`.

Proof: local only (selftest, not yet measured on a real landing). Passed `python3 -I scripts/check-shared-code-tests --selftest`, `bash scripts/selftest-gates-covered`, `bash scripts/selftest-lane-run-green`, `bash scripts/land.test.sh`, `scripts/check-gates-cover-ci`, `check-entries`, `check-doc-standing`, `check-goal-files`, and `check-guest-security-epoch`.

Replaced: unconditional local `check-shared-code-tests` runs on green-lane fast-forward landings; `tail -n1` hiding `gates: not narrowed:` lines in `scripts/land`.

Undo: `git revert` the landing commit.
