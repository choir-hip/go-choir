---
date: 2026-12-02
title: Sites and placements, and vmctl starts only what is placed on its host
class: red
---
What: vmctl creates two tables in `control` (`sites`, `placements`) at start, places every computer in its ownership registry on `node-b` at epoch 1 (idempotent; an existing row is never touched), places each new computer in the step that creates it, and tombstones the row when the computer is removed (a computer created again under the same id takes the next epoch). vmctl boots, wakes, recovers, refreshes or resumes a computer only if its placement names this host (`VMCTL_SITE_ID`, default `node-b`); the check sits in `spawnClaimed` plus the two first boots. A missing row, a row naming another site, or an unreadable control database refuses the start, and the last is retriable. Writes are compare-and-swap on `epoch`. New operator routes: `GET /internal/vmctl/placements`, `POST /internal/vmctl/sites/{id}/state` (needs `expected_epoch`; only a vmctl whose own site has the home role writes). If the tables or the backfill cannot be made at start, vmctl retries with backoff and does not serve, so its health stays down and the deploy's 180 s health check fails, instead of starting with every computer unbootable.
Why: station P1 of `docs/design/multi-host-2026-12-02.md`: the record that says which site may run a computer, before a second host exists.
Proof: not proved on staging. `internal/placement` and `internal/vmctl` placement tests ran against PostgreSQL (missing row, other site, restart, deploy refresh, two writers at one epoch, backfill, removal, database down); the staging proof is listed in the lane report.
Replaced: nothing; vmctl had no notion of a host. Nothing but vmctl reads the tables until station P2.
Undo: revert this commit; the tables stay in `control` and are ignored.
