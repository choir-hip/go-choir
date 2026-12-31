---
date: 2026-12-31
title: Front and Beat can revise their working three-cast without an edition
class: red
---
What: An editor may close its host round with a working_cast report. The
reducer and host compare prior_belief_ref with the last accepted report.
Only the same editor can retrieve that update through ReadDeskCast.
Peer reads, nominations and edition predecessors still use decisions.
A withdrawal changes the Beat outlook and leaves its section receipt intact.

Why: A change in evidence can warrant a new forecast while every published
pin stays put. The original report retains the prior reference, evidence,
commit time, probabilities, horizons, falsifiers and settlement rules.
Working forecasts remain outside shared world-machine events. Future
settlement must join independent outcomes to accepted report IDs and
forecast positions under the same visibility rules.

Proof: Local tests in TestWorkingCastPacket, TestWorkingCastAuthority,
TestWorkingCastBeforeEdition and TestLiveNewsroom cover packet shape,
authority, replay and cold worker reads. TestWorkingCastTwentyPins passed
locally for both desks. A warm worker and its replacement each read the
new nowcast and all 20 ordered sources in the same cell. After one pin
changed, the replacement saw the new order with 19 sources retained. The deployed
drill in claim 20261231T1720Z-k27-desk-continuity remains unproved.

Replaced: A single decision lookup for both the editor and its peers.
The protected surfaces are report acceptance, commitment history and
cast visibility. No additional grants, store or wake-time cast injection.

Undo: Revert this lane before integration. After deployment retain the
additive wire fields for historical decoding and revert the new writer,
prompt and self-read selection. Preserve the original reports.

Integration with the editor workspace uses newsEditions for both Front
and Beat ReadDoc. Only an accepted report with pins supplies a document.
The assignment's stored hypothesis and objective stay byte-compatible
with earlier producers. The cell view explains the separate working reply.
Protocol 32.4.0 adds WorkingCast on top of the 32.3.0 Front program.
Read-time rejections remain visible at reducer preflight. A subsequent
host rejection is recorded in the host inbox and lacks a desk-side retry.
