---
date: 2026-12-30
title: Global public event projections in Store B
class: red
---
What: The bound Paper computer can POST an owner_id, computer_id and projection to /internal/platform/event-projections. A first write has no predecessor. Updates name the last projection_id as predecessor_id. GET /api/platform/events returns events in event ID order, with beat, event_id, limit and cursor query parameters. Follow next_cursor even on an empty page. Each page examines up to 100 heads and defaults to 30 results.

Why: Public readers need a stable event view while the Paper is offline. Admission locks live capture and story objects, policy edges and public policies. Reads check them again in one snapshot. A reference must name a Store B canonical object with a direct public policy. Missing capture policies block publication.

Proof: Not proved on staging. Local tests cover authority, stale writes, replay, paging, retention and policy revocation. Independent guest security review remains required.

Replaced: No existing route. Global revisions and heads share the registered choir.event_projection kind with owner graph identities under separate keys. Only global records survive account graph purge.

Undo: Revert the change. No schema migration is required. Retained revisions stay in og_objects.
