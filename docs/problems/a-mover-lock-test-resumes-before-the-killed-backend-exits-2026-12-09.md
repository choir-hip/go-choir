# A mover lock test resumes before the killed backend has exited (2026-12-09)

Standing: governing | kind: happened | settled-by: the race shard passing TestAnActWhoseLockConnectionIsLostStopsAndWritesNothingMore with the waiting terminate, and no failure of it in the lane and main runs of the following week

## Problem

Lane run 48379821076 (lane k7-alert-cut, head 97eff65c5) failed vmctl race shard 0 in `TestAnActWhoseLockConnectionIsLostStopsAndWritesNothingMore`, after 1.56 s. The lane touches only `scripts/node-b-host-alerts`, its tests and docs. The failure was "a dead connection still holds the lock: a move act is running for this computer" (`internal/vmctl/mover_review2_test.go:142`). It blocked a landing.

## Evidence

- The test kills the act's lock connection with `SELECT pg_terminate_backend(pid)` (`mover_review2_test.go:126`). It then expects a second act's `Resume` not to be refused with `ErrMoveBusy`.
- The act's lock is a session advisory lock on a dedicated connection (`internal/vmctl/cold_move.go:696-710`). PostgreSQL frees a session advisory lock when its backend exits.
- `pg_terminate_backend(pid)` with one argument returns as soon as the signal is sent. With a timeout it "waits until the process is actually terminated or until the given time has passed" (PostgreSQL 14 and later, server signalling functions). So the `Resume` can run while the dying backend still holds the lock, and `LockComputer`'s try-lock then answers busy. Under the race detector the gap is wider.
- How often: the 80 most recent failed runs (2026-12-08 02:35Z to 2026-12-09 15:31Z, main and lanes) were scanned with `gh run view --log-failed`. None failed this test. Run 48379821076 is the one seen, so about once in 36 hours of runs. It is rare, which fits a window of a few milliseconds.

## Belief

This is a flake in the test, not a window in production. In production an act whose connection died has already stopped, and the only effect is that another act refused in the milliseconds before the backend exits is told "busy", the retryable answer. Confidence high: the mechanism is the documented signalling behaviour, and the test asserts on the lock's state with no wait for the condition that frees it.

## Fix

The test terminates with `pg_terminate_backend(pid, 5000)` and requires true. It waits on the real condition, the backend's exit, not on a longer sleep. The other tests that kill the lock connection (`mover_handshake_test.go:153`, `mover_review3_test.go:247,263`, `mover_review4_test.go:303`) do not take the lock again afterwards, so they are unchanged.

## Remaining error

The race shard has to show the flake is gone. A 40-run local loop under `-race` is not that proof.
