# The cold move went back three times: a structural assessment

Standing: governing | kind: happened | settled-by: both review seats accepting the cold move after the changes below, or a fourth send-back that names an interleaving these rules do not cover

## Problem

Station M5 (the cold move of a computer between hosts, lane
`mh-m5-cold-move`) was read three times by two seats on 2026-12-03. Each
round the builder fixed every finding and the next reading found new ones of
the same kinds. Round 3: seat 1 accepted the whole change; seat 2 accepted
the site half and sent back the mover and the home endpoint. Three rounds
without convergence is the contract's line for stopping the patches.

## Evidence

The findings, by round, fall into five families:

1. **Home and site are two implementations of one job.** Round 1: home as a
   target skipped the image check the site enforces. Round 2: home proved a
   VM down from its registry only, the site from the process table as well.
   Round 3: home has no stop floor and no stop-waits-for-start barrier, the
   site has both. The same asymmetry three times.
2. **Acting before claiming.** Round 1: the rollback restarted the source
   without the target proven down. Round 2: a failed completion rolled back
   a healthy target. Round 3: the rollback stops the target and only then
   tries its write, so it can stop a target whose completion had committed.
3. **A late start can write the old local image.** The credential fence
   stops a stale copy's calls to home; it does not stop a VM writing its own
   disk. Rounds 1 to 3 each found another path by which a start admitted
   before the move resumes after the proof of down.
4. **The stuck state lives in a receipt file, not the row.** Round 2: stuck
   was silent. Round 3: a crash or a failed save between the row write and
   the receipt leaves a computer down with nothing that knows it.
5. **Rollback does not ask the tape.** The target holds valid credentials
   at the moving epoch, so it can append before a rollback; the head read
   before the move is never compared.

## Belief

The procedure is safe only if every interleaving has been listed, and
reviewers keep finding unlisted ones. The fix is not a fourth list. Five
rules, each closing a family by construction:

1. **One endpoint.** Home runs the same host-side code as a site for stop,
   proof of down, the stop floor, the per-computer lock, start and the image
   store. The home endpoint is an adapter over it with no logic of its own.
2. **Claim, then act.** Every destructive act (stopping a target, restarting
   a source) follows a committed compare-and-swap on the placement row that
   grants it. The rollback writes the row first (placed on the source at a
   higher epoch, which fences the target and makes a completion impossible),
   then stops the target, then restarts the source. A lost race changes
   nothing on any host.
3. **The image is absent while it moves.** After the source is proven down,
   its image is renamed out of the name every start path opens, before the
   checksum. No start, however late, finds a disk. The rollback renames it
   back; completion marks it superseded under the moved name. The proof of
   down is then needed once, not continuously.
4. **Stuck is a fact in the row.** The row carries the stuck kind; the
   resolver, the health count and the alert read rows only. A receipt is a
   report, never state.
5. **The tape decides the direction.** A rollback is allowed only while the
   tape head equals the head read before the move. If the target appended,
   the move goes forward or stays stuck with the target as the copy.

## Remaining error

- These rules are the lead's reading of three rounds, not a reviewed design.
  The fourth reading tests them.
- Rule 3 changes what a crash leaves on disk; recovery has to find a moved
  image by the row, and that path is new.
- Nothing here has run against a real VM, a site restart, the relay or the
  tunnel.
