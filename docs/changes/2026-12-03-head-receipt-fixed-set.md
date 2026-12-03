---
date: 2026-12-03
title: The head receipt keeps its twelve fields; the receipts the fence wrote with fourteen still verify
class: red
---
What: corpusd no longer adds `placement_epoch` and `site` to the EventHeadReceipt it signs for an append. The guest's replay verifier and the bundle scanner accept the fixed twelve fields, or the twelve plus exactly those two, through one function (`computerevent.RequireEventHeadFields`). The fence's refusal of a stale epoch is unchanged.
Why: the epoch fence added the two fields, and every guest verifies a head receipt with an exact field count at the append and at every boot. From the fence's deploy (2026-12-03 about 15:24 UTC) three computers each held one receipt their own code refused, and could not append or boot. See docs/problems/fence-added-fields-to-the-head-receipt-2026-12-03.md.
Proof: `go test ./internal/computerevent ./internal/bundle` and the platform fence tests pass; deployed proof (the three computers boot and append) not proved at the time of writing.
Replaced: the two added receipt fields from "Home refuses a stale placement epoch" (the fence itself stays).
Undo: revert; but a verifier without the tolerated variant cannot read the three tapes, so do not revert the verifier half.
