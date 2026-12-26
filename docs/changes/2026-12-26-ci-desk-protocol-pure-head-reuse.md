---
date: 2026-12-26
title: A reused main run skips the desk protocol tests, its fuzz and the boot prune test
class: red
---
What: on a main push that reuses a green run, Desk Protocol Lock skips two steps, "Contract tests, golden corpus and extractor" and "Broker protocol fuzz (fixed time)", on the same condition that skips the five Go jobs (`reuse_pr_run`). The job itself still runs on every Go push, and its lock-history base, base-checker and head-checker steps have no condition. Boot Prune Unit Ordering is skipped only when the reused run ran it and it succeeded, and nothing changed since selects `guest_unit` (`reuse_guest_unit`, the same proof as `reuse_mobile` and `reuse_sbom`); `check` accepts the skip only with that proof.

Why: the reused run had already run them on the same inputs. On main run 51889187932 the two desk steps took 262s; on run 51899962554 they took 210s and the boot prune job 248s.

The two desk steps read the Go module's sources, embedded files, `testdata`, the locks and `scripts/fuzz-broker-protocol.sh`. A change to any of them makes the classifier report `go`, which forbids both reuse rules, so no new output was needed for them. A run that skipped them also skipped the Go jobs, which a proving run must have run, so it can never prove a later reuse.

Proof: local contract and self tests only (claim in `docs/calibration/claims/`, `ci-desk-protocol-reuse`). Not proved: any live Actions run.

Replaced: "Desk Protocol Lock is never reused" in the [CI and landing gates speedup](2026-12-26-ci-workflow-gates-speedup.md): that still holds for the job and its lock checks, not for these two steps.

What is given up: a reused main push no longer spends another 15s per target of random fuzzing, and main's `desk-protocol` Go cache no longer gains the test and fuzz objects or corpus from those runs, so a lane may compile more. The boot prune proof is only as good as the `guest_unit` path list: a change to a file a nix module reads from outside that list (for example `scripts/guest-signer-state-migrate`) since the tested commit does not select the job, as it would not on a push of that change alone.

Undo: revert the commit.
