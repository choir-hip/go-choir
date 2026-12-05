---
id: 20261205T1335Z-the-owners-computer-moves-after-the-boot-epoch-fix
recorded: 2026-12-05T13:35Z
who: lead
kind: experiment
p: 0.6
settle_by: 2026-12-06T06:00Z
evidence_source: the move receipt on home (outcome, hashes, epochs), home's credential records for the computer at the start (one issuance under the moving placement epoch, one consumption), and a request with the owner's key through the public staging address answered by the computer on the site
status: open
---

With the boot epoch fix deployed and Node A on the same commit, the owner's primary account's computer moves from Node B to Node A and answers through the public staging address from there, needing at most `resume`. False if it needs another landing, a host change or an abandon. The cause of the first failure is read from home's credential records, not guessed; what else an always-on computer in real use does differently during a move is not known.
