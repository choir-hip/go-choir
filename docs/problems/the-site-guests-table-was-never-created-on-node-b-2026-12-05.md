# The site guests table was never created on Node B, and what the first real move's two failures share (2026-12-05)

Standing: governing | kind: happened | settled-by: the table present in Node B's control database after the deploy, and the drill move reaching `moved`

## Problem

After the stopped-entry fix deployed, the operator's abandon of the stuck
drill move was refused: `relation "site_guests" does not exist`. Home's
control database has `sites` and `placements` and no `site_guests`. Every act
that binds, forgets or reads a relayed guest's address would fail the same
way: an abandon, a move's bind step, the relay's identity check.

## Evidence

- Node B, 09:24 UTC: `POST .../move/abandon` answered 409 with that error;
  the catalog of the control database lists `sites` and `placements` only.
- `internal/placement/store.go`, `EnsureSchema`: the CREATE statements run
  only when `sites`, `placements` or the `placements_site` index is missing.
  `site_guests` was added to the schema text later and not to that read, so a
  database that already had the first three never got it.
- Every test makes its database fresh, where all the CREATEs run.
- New test: drop `site_guests`, run the schema step; the table was not
  restored before the fix.

## Clustering assessment (two defects in the mover in one morning)

Both failures of the first real move have one shape: **the tests ran against
a world newer or simpler than production.** The fake VM manager forgot a VM
on stop where the real one keeps it; the test database was always fresh where
Node B's is old. Neither is a flaw in the mover's logic, and both refused
safely. What follows from that, before more fixes:

- The remaining risk is concentrated in the steps no real host has yet run:
  the image copy over the tunnel, the start on the site, the bind, the guest's
  first calls home through the relay, the verify.
- The drill on the test account is the right instrument and should be
  expected to find more. Each stop is safe by construction (the row says
  stuck, nothing is undone), so the cost is a landing per defect.
- Cheaper than a landing per defect: before the next attempt, read each
  remaining step's real dependencies against the two hosts (done for the
  schema below; listed in "Remaining error" for the rest).

## Belief

The fix makes the schema step name every object it creates. The table
appears at the next start of a service that runs the step.

## Remaining error

- Not yet proved on Node B.
- Other tables added to an existing schema text elsewhere may have the same
  gap; only this store was read.
- The drill computer was restarted by the deploy's refresh while its row was
  marked stuck at the hold (the row admits a wake; the image was never put
  aside). It runs on Node B; its row still says `failed@hold`.
