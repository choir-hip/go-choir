---
date: 2026-12-23
title: corroboration workers no longer wait for the router guard, and a full pool costs no writes
class: red
---
What: `Standing: built`. A corroboration worker frees its slot as soon as its
search and page fetches end and puts the result on the owner's
pending-completion queue. A dispatch reserves a unit of an owner's 32
unfinished searches (searching, queued or applying) with its slot and keeps it
until the result is applied, so the queue never holds more; at 32 nothing is
reserved and nothing is dropped. The next router pass applies the queue under
the guard before it looks at any candidate; the worker's own goroutine applies
it otherwise. The router reserves before the visibility check and the durable
forecast; refused, it writes nothing for any search candidate, queues them all
without counting a try, and routes the pass's other actions. A completion that
holds captures and cannot read the event view tries 3 times.

One origin per capture: search, event membership, the EvidencePacket and the
publish gate read a wire origin from the stored capture's title and its first
running text (headings skipped, so the publish gate now sees an opening
"AP -" after a headline). A search snippet decides nothing. The EvidencePacket
keeps a membership's wire origin when the stored text names none.

The `paper funnel` line gains `first_published`, `corroboration_deferred`,
`_deferred_distinct`, `_completion_queued`, `_pending`, `_net_ms`,
`_guard_wait_ms` and `_requeued_on_read_err`. `first_published` counts a
publication that superseded no earlier version, read from the platform's publish
answer (revision 1 is the unpublished seed). Still 4 workers. See
[the problem](../problems/paper-corroboration-worker-convoy-2026-12-23.md).

Why: 452 of 486 search dispatch attempts in 2.25 h on the live paper were
deferred as workers busy.

Proof: `internal/agentcore/capture_router_convoy_test.go`, run with `-race` in
the lane. Not proved on staging: it needs a deploy and a funnel line from the
paper ([claim](../calibration/claims/20261223T1515Z-paper-wave-p1-corroboration-convoy-doubles-throughput.md)).

Conjecture delta: the workers were held by the guard, not by the network, and
saturation was paid for in store writes; untested on the live paper.

Protected surfaces: corroboration claim, receipt and outcome records on the
tape; Capture Router forecasts; the external search dispatch (at-most-once,
unchanged); which captures count as an independent origin, including at the publish gate;
the story publisher's answer; shutdown.

Evidence class: local tests only.

Heresy delta: repairs two readings of one capture's origin. Adds no switch; one
runtime field is set by tests only. The bound of 32 unfinished searches is an
in-memory bound we chose, not a provider limit.

Residuals: a search is still dispatched only by a router pass, which needs the
guard, so a long flush still delays the next dispatch. The queue is memory only:
a crash leaves the claim without a receipt, as before. corpusd's ready-list
lead keeps headings, so a membership made from that answer alone can miss an
opening "AP -" that the EvidencePacket and publish gate then count. A view that
stays unreadable still ends with the captures not handed to the event layer;
they remain in the capture store.

Replaced: the slot held across the guard wait and the forecast written before
the slot.

Undo: revert the commit. No stored shape changes.
