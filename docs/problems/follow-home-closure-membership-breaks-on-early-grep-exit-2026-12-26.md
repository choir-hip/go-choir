# Follow-home closure membership breaks on early grep exit (2026-12-26)

Standing: governing | kind: happened | settled-by: the new closure-membership regression cases in `scripts/test-choir-follow-home.sh` failing on the base and passing fixed, and a green Landing Gates lane CI run

## Problem

`scripts/choir-follow-home` runs under `set -euo pipefail`. Its `binaries_in`
function checks whether each controller process's store path is a line of the
system's Nix closure with:

```bash
printf '%s\n' "$closure" | grep -Fxq -- "$root" || return 1
```

`grep -q` exits as soon as it finds the first matching line. If `printf` is
still writing the rest of a large closure, its write gets `SIGPIPE` / `EPIPE`
and exits nonzero; with `pipefail` the pipeline is nonzero even though the
root matched exactly. `binaries_in` then returns 1, `controller_up` fails, and
a verified controller is wrongly refused: the follow reports `CONTROLLER NOT
UP` and leaves the switch intent (or refuses an operator's system). The same
race can hit a tiny closure when the scheduler lets `grep` exit before
`printf` finishes its write.

## Evidence

- **GitHub Actions failure, run 51933020984, attempt 1, job 160566131868.**
  Repository `choir-hip/go-choir`, head `dec39933ebd6e9244159b02836609fd8ad4c3d89`
  on branch `lane/shows-latest-clips-shelf`, workflow run
  <https://github.com/choir-hip/go-choir/actions/runs/51933020984>, job
  <https://github.com/choir-hip/go-choir/actions/runs/51933020984/job/160566131868>
  (Landing Gates, started 2026-12-26T10:14:29Z, completed 2026-12-26T10:17:26Z,
  failure). The raw job log was captured outside the repo at
  `/Users/wiz/.cache/choir-evidence/51933020984-attempt1-job-160566131868.log`
  (sha256 `38570209575155f0100af9722791e1f316f4db6fc0927d0acea2ec9908998e49`);
  its sanitized excerpt (no environment or key material) is at
  `/Users/wiz/.cache/choir-evidence/51933020984-attempt1-job-160566131868-excerpt-sanitized.txt`.
  Exact failing lines:

  ```text
  FAIL: bash scripts/test-choir-follow-home.sh
  test-choir-follow-home: FAIL: 23 row P!=V R!=V I (kill after the switch): status 1, want 0 (follow-home: an interrupted switch (intent /tmp/tmp.KQ6l9hEyth/store/new); going to the verified system /tmp/tmp.KQ6l9hEyth/store/old
  /home/runner/work/go-choir/go-choir/scripts/choir-follow-home: line 144: printf: write error: Broken pipe
  follow-home: back on the verified system, CONTROLLER NOT UP; the intent stays)
  GATES FAILED
  ```

  The test's fake closure has two lines, one of them the matching root
  `${store}ctl-old`; the failure is the scheduling race, not a missing path.
  The same script's line 144 is the `printf` in `binaries_in`.
- **Deterministic local reproduction before the fix (large multiline
  closure matching early).** A bash `set -euo pipefail` snippet with a
  closure of one matching first line `target` plus 20,000 filler lines run
  through the same `printf '%s\n' "$closure" | grep -Fxq -- target` exits
  141 (SIGPIPE) before the fix.
- **Fixture closure size.** `scripts/test-choir-follow-home.sh` uses two-line
  closures, which is why the bug appeared intermittently in CI and not in
  the ordinary test run.

## Belief

Early exit by `grep -q` closes the pipe reader before the writer has written
the whole closure; `pipefail` turns the writer's `EPIPE` into a failed
membership test. The membership answer itself is correct (`root` is present
as an exact line). No controller binary check or closure authority is wrong;
only the shell plumbing that asks the question.

## Fix

`binaries_in` now checks exact whole-line membership in the shell with a
newline-delimited `case` match, with no pipe to an early-exiting consumer:

```bash
case $'\n'"$closure"$'\n' in
  *$'\n'"$root"$'\n'*) ;;
  *) return 1 ;;
esac
```

All fail-closed refusals are unchanged: a failed `nix-store --query --requisites`
still returns 1 before membership, a non-numeric PID or non-store executable
still returns 1, and an absent exact line still returns 1. No authority,
switch-intent or recovery path changed. Local proof:
`bash scripts/test-choir-follow-home.sh` failed before the fix on the new
case 26 (`26 a large closure matching early on verified recovery: status 1,
want 0`) and passed after (`test-choir-follow-home: ok`), including the large
early/late matches, near matches (prefix, suffix, longer name, binary path,
leading/trailing space, trailing slash, empty closure), and a failed
`nix-store` query that printed a matching line. Claim
`20261226T1026Z-follow-home-closure-membership` is open for lane CI proof.

## Remaining error

- Whether any other pipeline in `scripts/choir-follow-home` can see the same
  early-exit `SIGPIPE` under `pipefail` was not swept beyond the membership
  line this record concerns; the other pipelines do not use an early-exiting
  `grep -q` on a potentially large stream.
- The original CI failure was on a two-line closure, so no exact schedule that
  reproduces the tiny-input race is pinned; the large-closure case reproduces
  the mechanism deterministically.
- Lane CI and staging follow proof are pending; no push or deploy was done in
  this lane.
