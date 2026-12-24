---
date: 2026-12-24
title: corroboration picks same-event search results, widens Paper lanes, and adds throughput evaluator
class: orange
---
What:
1. `internal/agentcore/corroboration_pick.go`, `capture_router.go`, and
   `capture_router_worker.go`: before reading a corroboration search's results,
   filter out Choir-owned/non-strict hosts and outlets the event already holds,
   then ask Jev once (`corroboration_pick` via `newJevJob`/`judgeJevJob`, 8 s
   timeout) whether each remaining result is `same`, `copy`, or `other`. Read
   only `same` results with probability `>= eventTentativeP` (0.5), highest
   first; read nothing if none match; fall back to search order only when Jev
   fails or answers nothing.
2. `internal/actorruntime/adapter.go`: raise `sourcePollLane` 4→12 and the
   dedicated Texture lane `MaxConcurrent` 8→16.
3. `internal/agentcore/capture_router_worker.go`: raise
   `corroborationSearchWorkers` 4→12 and `corroborationCompletionMax` 32→48.
4. `internal/researchtools/poll_source.go`: pass `pollCtx` (90 s
   `pollSourceTimeout`) instead of unbounded `ctx` to `WriteCaptures` so a
   stalled host write cannot pin a source poll lane slot indefinitely.
5. `scripts/status-paper-throughput`: read-only Paper funnel, boot/restart
   window, dispatcher wait, token/call-per-story, and paid-budget ceiling
   evaluator (`--hours`, `--boot`, `--json`, `--selftest`).

Why: On `c334b1aff` the Paper published 82 distinct stories/day (7.0/hr steady
12–22Z) while using ~2.5% of estimated paid/subscription token capacity
(17.8 calls/story, 354k in / 302k cached / 52k uncached / 9.8k out, $0/$55
paid). Upstream corroboration stopped at the first other-outlet result even
when about a different story (~35–50% conversion to open), and 4-slot source
and search lanes already queued 22 sources for over 2 minutes ahead of Wave T2
RSS/official expansion
(`docs/problems/paper-corroboration-reads-the-wrong-page-2026-12-24.md`).

Proof: not yet proved on staging. Local unit tests and `scripts/check-jev-entry`
cover selection, empty-match skip, fallback on failure/next-highest `same`,
private-member exclusion, `pollCtx` write bounding, and evaluator selftest.
Claim: `docs/calibration/claims/20261224T2241Z-corroboration-pick-raises-open-rate.md`.

Replaced: reading search results in raw engine order (stopping at the first
other-outlet result regardless of event match), 4-slot source/search caps,
8-slot Texture lane cap, and unbounded `ctx` on `WriteCaptures`.

Undo: revert the commit.
