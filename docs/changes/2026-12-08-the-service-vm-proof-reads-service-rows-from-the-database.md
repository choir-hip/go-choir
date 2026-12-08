---
date: 2026-12-08
title: the service VM proof reads service rows from the control database
class: yellow
---
What: step 1 of `scripts/proofs/service-vm.sh --full` failed on staging with "home has not placed it yet" while home held the row `service:probe|node-a|placed` and the probe ran healthy. The script read service placements from `GET /internal/vmctl/placements`, which calls `placement.Store.List`, and `List` reads only `kind = 'computer'` rows by design. So step 1 could never pass, and `observe.stale`, which looked for `kind == "service"` rows in the same answer, was hollow: it always saw none and always passed, whatever home held. Both now read one constant SELECT (`computer_id, site_id, state, epoch` from `placements` where `kind = 'service'`) through `PROOF_HOME_SQL`, the read-only channel `held_row` uses, with the same guards (a `SELECT ` prefix, one plain command, no operator, quote or newline). Step 1 needs the probe's row `placed` at the catalog's site and takes the epoch from it. `observe.stale` fails on any other row that is not `removed`. With `PROOF_HOME_SQL` unset, refused, or the read failing, both FAIL as "unreadable"; neither passes without the read. No route was added.
Why: the deployed service VM proof could not pass step 1 (lead, staging, 2026-12-08).
Proof: `scripts/proofs/service-vm.sh --selftest` cases `row-present`, `row-absent`, `row-sql-unset-step1`, `row-sql-fails-step1`, `stale-service-row`, `stale-unreadable`, `stale-removed-row-ok`; `sql-operator` now stops at step 1. Not run against a host.
Replaced: the placements-route read of service rows in step 1 and `observe.stale`.
Undo: revert the commit.
