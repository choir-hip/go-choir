---
id: 20261203T1426Z-floor-50-deploys-the-fence
recorded: 2026-12-03T14:26Z
who: claude
kind: landing
p: 0.7
settle_by: 2026-12-03T19:00Z
evidence_source: the main CI run for the floor change and staging's served commit
status: open
---

The deploy floor change (60 to 50 GiB) lands on main and its deploy passes
the disk preflight on the first attempt, so staging serves a commit that
contains the epoch fence (ff7412d4e) by the settle time. False if the
preflight refuses, the deploy fails or rolls back, or staging still serves
14066c053.
