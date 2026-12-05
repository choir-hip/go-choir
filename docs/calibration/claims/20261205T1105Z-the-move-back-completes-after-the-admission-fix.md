---
id: 20261205T1105Z-the-move-back-completes-after-the-admission-fix
recorded: 2026-12-05T11:05Z
who: lead
kind: experiment
p: 0.45
settle_by: 2026-12-05T20:00Z
evidence_source: the move receipt on home for the drill account's computer moving from the site to home (outcome, image hashes, epochs, steps), the placement row, home's stuck count
status: open
---

With the admission and boot epoch fix deployed, a fresh move of the drill account's computer from Node A to Node B reaches `moved` with equal image hashes, needing at most `resume` (no code change, no host change, no abandon). False if it stops for a reason that needs a landing or a host change, or has to be abandoned. Three of three first runs of a mover path on real hosts have stopped on a defect; the steps after home's start (verify, complete, supersede on the site) have never run on real hosts.
