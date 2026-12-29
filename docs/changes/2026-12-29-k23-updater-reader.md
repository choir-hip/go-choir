---
date: 2026-12-29
title: Check release readers against shared store markers
class: red
---
What: Apply and automatic recovery check the target reader against the
feature floor derived from the validated SQLite markers. A resumed
recovery checks again before publishing an outstanding restart.
Why: A restored workspace may lack the floor needed by its database.
Proof: Local SQLite fixtures only. Claim 20261229T1443Z-k23-updater-reader
records the pinned failure. Run go test -count=1 ./internal/updater
./internal/versionfence ./internal/storeschema. No live proof.
Replaced: The updater previously checked markers only against its own
registry and checked the target against the sidecar alone.
Undo: Discard the unpublished patch. Retain compatible binaries and every
durable floor. Reverting the check reopens the downgrade gap.

Protected surfaces are release staging, pointer selection and recovery
restart. The conjecture is that a target must independently meet the
feature floor before it can run. No doctrine exception, migration, new
persistent state, baseline policy change or floor write.
