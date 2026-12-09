# Problem: the programme route's podcast-clip lookup is refused with 403 on a computer on the second site

Recorded 2026-12-09 with the fix. Repo read at main 081f8fadc.

## Problem
Commit 081f8fadc made the Autoradio programme handler look up podcast clips with one GET of `<cfg.ProxyURL>/api/platform/podcast-clips`
(`internal/agentcore/api_autoradio_programme_serverclips.go`). On a computer placed on the second site, the guest's port 8082 is the
site relay, which carries one route; every other path is refused at `internal/siterelay/ingress.go:145-148` with 403 `service_restricted`
(the allow-list is `internal/siterelay/routes.go`). So no programme on such a computer carries a clip.

## Evidence
- Staging, drill computer on 081f8fadc, 2026-12-09 20:34:12Z, request `m32-clips-8f594dfa`: the guest logged
  "podcast clips skipped after 3 ms: the paper answered 403". Three milliseconds is a refusal at the door, not a slow read.
- The relay row for corpusd (8086) is `prefix("/internal/platform/published", "GET")` (routes.go), which already carries
  `/internal/platform/published/ask`; the clips read was on neither port's list for a guest.
- The sibling read (the paper search) uses `cfg.CorpusdURL` and works on both sites, because a guest reaches corpusd directly
  (`docs/problems/published-search-refuses-every-guest-2026-11-09.md`).
- The corpusd clips route (`/internal/platform/podcast-clips`) admits only a host-internal caller (`podcastRefuse`), so a guest could not use it either.
- Investigation reports: M32-clips-proof and M33-clips-403 (orchestrator scratch, not in the repo).

## Belief
The cause is the route, not the deadline or the answer: the lookup went to a port whose door does not carry it. Unit tests of 081f8fadc used a
fake proxy and so could not see the door. Fix: one GET route `/internal/platform/published/podcast-clips` on corpusd, admitted by
`admitPublishedRead` (a host-internal caller or a guest vmctl binds to a live computer), served by the same read with the same parameters,
caps and answer as the public route; the lookup points at `cfg.CorpusdURL`. No relay row is added (the published prefix carries it) and the
public `/api` route is untouched. A parity row and a relay test now fail if the relay and the route drift apart.

## Remaining error
- Not yet proved on staging after the fix (claim 20261209T2100Z-clips-lookup-reaches-corpusd).
- A computer on the first site was never shown to work or fail on 081f8fadc; the fix reaches corpusd directly, as the paper search does, so it should work on both.
- The 1.5 s deadline is still the paper search's, not measured for up to 40 routes.
