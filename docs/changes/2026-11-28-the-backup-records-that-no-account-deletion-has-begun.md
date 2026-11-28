---
date: 2026-11-28
title: The backup records that no account deletion has begun
class: red
---
What: when the host has no account-deletion ledger, the nightly backup (`scripts/off-host-backup.sh`) asks its own copy of `auth.db` how many deletions it records. At zero it stages a marker file, `account-deletion-ledger.none`, which travels in the snapshot. The restore drill's deletions piece (`scripts/off-host-restore-drill.sh`) passes on that marker and prints it. A ledger that is gone while `auth.db` counts deletions, or while an earlier run's copy is still in staging, makes the run partial with no marker. When `auth.db` cannot be asked there is no marker and the drill fails as before.

Why: the drill of 2026-11-28 failed its deletions piece on a host that has never deleted an account. It could not tell "none has begun" from "the ledger was lost", so its one failure was a false alarm, and a drill that cries wolf stops being read.

Proof: `scripts/off-host-backup-ledger-test.sh` and `scripts/off-host-restore-drill-deletions-test.sh`, new cases seen failing first. Read-only on Node B: the staged `auth.db` answers 0 to the same query. Not proved until a nightly run has written the marker and the drill's deletions piece has passed on that snapshot.

Replaced: a drill that failed whenever no ledger existed.

Undo: revert the commit. The marker files already in snapshots are inert.
