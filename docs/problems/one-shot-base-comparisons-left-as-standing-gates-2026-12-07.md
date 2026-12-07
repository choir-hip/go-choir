# One-shot comparisons with the base were left in scripts/gates as standing gates (2026-12-07)

Standing: governing | kind: exists | settled-by: a check in scripts/gates that compares with the base states its invariant absolutely or builds its own variant of HEAD, as scripts/test-state-paths-eval.py S5 and scripts/test-service-image-eval.py E3 do

## Problem

Some evaluation checks compare the tree with `origin/main` (the base) and assert
"nothing changed except X". They were written as the proof of one landing and then
left in `scripts/gates`. Once that landing is on main, the base contains X. The check
then fails for every later change, or forbids changes it has no business forbidding.

## Evidence

Three instances on 2026-12-07:

1. `scripts/test-state-paths-eval.py` S5 (guest derivation equals base plus head's Go
   files) failed when a test data file was added under `cmd/`. Widened that morning.
   Cost: the first train's first landing attempt failed, 41 minutes.
2. The same script's S4 "tmpfiles rules unchanged" and S1/S2 "every changed unit differs
   only by the named settings" removed two station S4 values (the service-releases
   rule and vmctl's read-only path) from HEAD before comparing with a base that lacked
   them. The base has them now, so head minus the values differs from base. They failed
   on a change that touches no nix file. Cost: the second train's first attempt, 19 minutes.
3. `scripts/test-service-image-eval.py` E1 (guest drvPaths equal the base's) failed for
   any Go change, and E5 ("the new etc file", "the one new tmpfiles rule", "the new
   read-only path") failed because the base already had all three, so nothing was new.
   Same attempt.

No lane run saw them: these checks were tagged local and CI did not run them. The change
`docs/changes/2026-12-07-the-nix-evaluation-checks-run-in-a-lane-job.md` moves them to a
CI job.

## Belief and the rule

The checks were right when written and wrong as standing gates. Rule: a check that
compares with the base states its invariant absolutely or builds its own variant of
HEAD; a proof of one landing is run for that landing and is not added to scripts/gates.

## What replaced each assertion

- State paths S1/S2 "changed unit differs only by named settings" and S3 "gained":
  deleted. They reduce to "no unit changed", which passes trivially on non-nix changes
  and would block every future nix change to those units. Replaced by absolute S1 (a
  named setting is set once), S2 (each named setting has its code default value, the
  unit exists) and the existing source-quoting S2/S3 checks.
- S4 allowance (the two-value filter): deleted. S4 tmpfiles/hidden paths/firewall/timers
  "unchanged" and "no unit appears or goes": deleted, no absolute invariant exists; S4
  now says no tmpfiles rule is written twice. A reviewer reads those in the diff.
- S5 kept as the one guard that a change reaches the guest only through Go source, now
  also for `.#guest-image`.
- Service image E1: deleted as a duplicate of S5. E2 (flake.nix and flake.lock not
  edited): deleted, it blocked every flake edit. E4 still proves one image id across
  host nixpkgs. E3 already uses variants of HEAD and stays.
- E5: rewritten absolute (`host_ok`, with a `--selftest` that mutates a missing or
  doubled rule, a missing read-only path, a missing catalog file, a site unit on home).
  "vmctl's environment and the firewall unchanged": deleted, no absolute form.

## Remaining

Base-relative assertions not changed: `scripts/test-site-seam-eval.sh` (A1, A2, A3, A5
compare Node B with the base) is not in `scripts/gates`, so it does not gate; it has the
same defect if it is ever added. Other eval tests in the gates (`test-home-role-eval.py`,
`test-guest-digest-closure-eval.sh`, `test-home-instruction-eval.sh`,
`test-state-ship-eval.sh`) mention origin/main only in comments or compare with an
unmodified HEAD. Not run against mutations: the state paths script's new S1 to S4 were
run on HEAD only.
