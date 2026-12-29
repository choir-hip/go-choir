---
date: 2026-12-29
title: Reconcile the storage journal candidate with offline replay v2
class: red
---
What: Recover e39b6f81a8 on 7233599a9e. Resolve citations and lessons
against the active guest transaction. Validate adapter editions against
committed captures and clocks across reopen, after checking exact retries.
Why: The two branches introduced overlapping offline readers. Main added
evidence refusal, private identity checks, stable trust receipts and report
reconciliation. The guest branch added durable staging and recovery.
Proof: Local disposable fixtures only. The initial merge lacked durable
state and shared-body accounting. The combined crash test then panicked at
a citation and adapter replay refused its first edition. A separate stale
clock regression accepted a repeated timestamp. See the recovery problem
and calibration record. Deployment, capacity and live recovery are unproved.
Replaced: Separate implementations of the shared replay and measurement
paths. Kept main's command, scenario v2, migration path handling, physical
page reconciliation and test fixtures. Reapplied durable and logical-body
changes against their common source versions.
Undo: Discard the unpublished candidate or revert the merge against its
first parent before activation. Never downgrade a migrated store in place.

## Mechanism inventory

- Offline measurement and lifecycle declarations remain on main's baseline.
  Shared-body logical bytes have separate parity tests. Sealed Paper page
  attribution, growth and the fivefold saving remain unmeasured here.
- historycatalog, historyarchive and historyread implement verified lookup,
  catch-up and refusal. Runtime callers cover events, memory, carry and
  cursors. Lifecycle transactions, retirement selection, cursor cache and
  handler fallbacks still require hot data. retirementplan and retentiondeps
  evaluate holds only. No retirement is authorized.
- contentmanifest and store round-trip shared Texture bodies. versionfence,
  storeschema, updater and restore journals check compatibility and swap
  recovery. Physical power loss, real cold storage and rollback on a restored
  computer still require independent drills.
- editorial and frontoverlay compare fixed-head ranking. The newsroom
  adapter journals guest batches and rebuilds a separate projection. The
  two commits are distinct. Live bounded corpus queries, active-set costs,
  historical rendering and K27 editorial acceptance remain open.

Protected surfaces include evidence, canonical Texture reads and writes,
snapshot replacement, version floors, runtime history, guest transactions
and recovery authorities. No change to tape authority or doctrine. The
candidate is for independent review only.
