# The proxy never drops a cached route after a transport error (2026-12-05)

Standing: governing | kind: happened | settled-by: a test that fails on main and passes with the fix, then the deployed proxy re-resolving after a transport error

## Problem

The proxy caches the address a computer resolves to. A transport failure
against a cached address is meant to drop the entry at once, so the next
request resolves again. The drop never runs: after a computer's address
changes, requests go to the dead address until the entry expires by itself.

## Evidence

- `internal/proxy/handlers.go:262-267` declares the type `proxyContextKey`
  and the keys `resolvedAutoputerURLContextKey` and
  `routeInvalidatorContextKey` at package level.
- `NewHandler` declares the same type and the same two keys again as locals
  (`handlers.go:291-296`). The reverse proxy's `ErrorHandler`, a closure
  inside `NewHandler` (`handlers.go:302-307`), reads the request context with
  the local keys.
- `setResolvedRouteContext` (`handlers.go:1849-1858`) is a method outside
  `NewHandler` and writes with the package-level keys.
- Two types declared in different scopes are different types in Go, and a
  context value is found only by a key of the same type and value. So the
  read at line 303 never finds the address and the invalidator is never
  called.
- First noticed by the builder of the placement router on 2026-12-02 and
  left alone as out of scope. Confirmed by reading the code today. No test
  covers the invalidation.

## Belief

Every transport error leaves the stale entry in place for its full lifetime.
The effect so far is small because a computer's address changes only at a
boot. It matters more once computers move between hosts: a moved computer's
old address is exactly a transport failure against a cached entry.

## Remaining error

- Not reproduced on the deployed proxy; read from code only.
- The fix (delete the local declarations) is a runtime change to routing
  and needs a deploy, which Node B's disk refuses today. A lane with a
  failing test and the fix is prepared, not landed.
