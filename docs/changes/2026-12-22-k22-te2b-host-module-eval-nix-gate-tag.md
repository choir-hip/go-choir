---
date: 2026-12-22
title: K22 TE2b, test-host-module-eval.py runs in the Nix Evaluation Gates lane job
class: yellow
---
What: `scripts/gates` tags `scripts/test-host-module-eval.py` as `gate_tag nix`
(keeping `gate_tag serial`) instead of `gate_tag local`,
`scripts/selftest-gates-runner` N1/N2 extended its nix-call scan to catch
Python subprocess list calls such as `["nix", "eval", ...]`, and
`scripts/test-podcast-worker-eval.py` P8 now checks directly that none of the
podcast worker's nix files appear in `guest-content-digest --list HEAD` rather
than failing whenever an unrelated guest nix file (such as raising
`nix/guest-release-policy.json`'s `security_epoch`) legitimately changes.

Why: the `local` tag was an outdated comment from before the `Nix Evaluation
Gates` CI job existed. It kept the host-module evaluation out of CI's `--nix`
job and made every Mac `scripts/land` run it locally (~24 minutes, 1,450s)
even when the lane CI run was green. `selftest-gates-runner` missed it because
its regex matched shell `nix eval` syntax only, not Python list calls. Separately,
`test-podcast-worker-eval.py` P8 compared every `nix/` file in
`guest-content-digest` against `origin/main`, causing false failures on any
commit that legitimately raises `nix/guest-release-policy.json` `security_epoch`.

Proof: failure-first run of `./scripts/selftest-gates-runner` with the extended
scanner and the old tag: `FAIL N2 every check that calls nix is tagged nix`
named `scripts/test-host-module-eval.py` (55 passed, 1 failed). After the tag
change: `./scripts/selftest-gates-runner` 56 passed, 0 failed;
`./scripts/selftest-gates-covered` 101 passed, 0 failed;
`./scripts/selftest-gates-cover-ci` all passed;
`./scripts/check-gates-cover-ci` ok (29 jobs, 76 programs, 31 exempt);
`./scripts/check-entries --base origin/main`, `./scripts/check-doc-standing
--base origin/main` and `./scripts/check-guest-security-epoch --base
origin/main` pass. CI not run yet (not pushed). The four remaining
`gate_tag local` checks (`check-gates-cover-ci`, `check-app-compiles
--selftest`, `check-shared-code-tests --selftest`, `test-node-b-log-age.sh`)
were checked and call no nix command, so only `test-host-module-eval.py`
moves.

Replaced: `gate_tag local` on `scripts/test-host-module-eval.py` in
`scripts/gates` and the shell-only nix-call scan in
`scripts/selftest-gates-runner`.

Undo: revert the commit; the check is local-only again and the N1/N2 scanner
ignores Python list calls again.
