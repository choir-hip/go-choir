---
id: 20261205T1335Z-the-owners-computer-moves-after-the-boot-epoch-fix
recorded: 2026-12-05T13:35Z
who: lead
kind: experiment
p: 0.6
settle_by: 2026-12-06T06:00Z
evidence_source: the move receipt on home (outcome, hashes, epochs), home's credential records for the computer at the start (one issuance under the moving placement epoch, one consumption), and a request with the owner's key through the public staging address answered by the computer on the site
status: settled
settled: 2026-12-05T15:32Z
outcome: false
evidence: the claim said no further landing. The boot epoch fix (ef8d4c5df) deployed and the retry at 14:30:44 UTC was refused at its first step - home's controller reaches its manager through an adapter that did not forward the new read, so the status was an error; nothing changed. A second landing (6ffc7df68, the read made part of the manager interface) was needed. After it, move 7ef7c791ca45 ran 15:20:59 to 15:30:15 with no resume - epochs 3 to 4, hashes equal over 34,359,738,368 bytes, start 14.5 s healthy at boot epoch 2071. Home's credential records show five envelopes issued and never consumed for epochs 2066 to 2070 (the always-on policy's refused tries during the hold), then one issued at 15:30:00 under the key ending placement-4 for epoch 2071 and consumed at 15:30:09. With the owner's key through the public staging address the computer answered 200 from Node A (census 1.6 MB, the sheet 160 KB).
brier: 0.36
---

With the boot epoch fix deployed and Node A on the same commit, the owner's primary account's computer moves from Node B to Node A and answers through the public staging address from there, needing at most `resume`. False if it needs another landing, a host change or an abandon. The cause of the first failure is read from home's credential records, not guessed; what else an always-on computer in real use does differently during a move is not known.
