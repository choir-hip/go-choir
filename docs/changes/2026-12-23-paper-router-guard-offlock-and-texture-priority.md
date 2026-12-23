---
date: 2026-12-23
title: router guard free across Jev and vector calls, cell deadline disarm, first publishes first
class: red
---
What: A live event flush now holds a per-computer resolve lock end to end and
takes the router guard only to commit memberships and to route, so finished
corroboration searches are applied while Jev or corpusd answers. Recovery
skips a computer that holds either lock. Lock order: resolve lock, router
guard, event index lock. A cell that records its terminal fate disarms the
`cell_terminal_deadline` wake it armed (dropped from the activation's emission
buffer, or marked processed). In one routing pass, events that would open a
first story (two outlets, no story yet) are dispatched before the rest, most
origins first, then longest waiting; "would open" is the router's own
decision. A queued retry view is replaced by the index's current one before it
is routed, so a completion that drains the queue between two Jev chunks cannot
act on a superseded generation. The disarm write is bounded at 5 s.

Why: live 3301736e49d1, 3.33 h: a corroboration search took 2.8 s of network
and then waited 81.8 s on average for the router guard; completed cells left
timer wakes firing minutes later; first publications ran at 7.5 an hour.

Proof: `-race` tests in `router_guard_offlock_test.go`,
`cell_deadline_disarm_test.go` (agentcore and actorruntime) and
`emissions_discard_test.go`. Not proved: not deployed; no live guard-wait or
first-published numbers. Still under the guard: the routing pass itself, with
its capture reads, and the whole of a recovery tick. The first-publish order
is the order of one pass; a wake already queued in Texture's lane stays ahead.
Also seen, not changed: a cell deadline armed inside an activation is buffered
with that activation's emissions, so it is not durable until the activation
ends and a process crash before then loses it.

Replaced: the guard held across the whole resolution; deadline wakes that
always fired; dispatch in event-id order.

Undo: revert the commit.
