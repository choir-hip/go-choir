---
date: 2026-12-05
title: the proxy drops a cached route after a transport error
class: orange
---
What: the reverse proxy's error handler in `internal/proxy/handlers.go` now reads the request context with the same keys `setResolvedRouteContext` writes, so a transport failure against a cached computer address deletes every cache entry resolving to that address and the next request resolves again.
Why: `NewHandler` declared the key type and both keys a second time as locals; a second type never matches, so the drop had never run and a stale address was used until the entry expired ([problem record](../problems/proxy-route-invalidation-on-transport-error-never-fires-2026-12-05.md)).
Proof: `TestATransportErrorDropsTheCachedRoute` failed before the change and passes after; the proxy package's suite passes. Seat 2 accepted. Not proved: the deployed proxy re-resolving after a real transport error.
Replaced: two shadowing declarations.
Undo: revert.
