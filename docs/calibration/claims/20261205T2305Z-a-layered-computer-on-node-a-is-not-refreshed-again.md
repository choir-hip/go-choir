---
id: 20261205T2305Z-a-layered-computer-on-node-a-is-not-refreshed-again
recorded: 2026-12-05T23:05Z
who: lead
kind: landing
p: 0.75
settle_by: 2026-12-06T10:00Z
evidence_source: on staging after the landing and a re-pin of Node A (home's vmctl restarted by the deploy, so the watcher remembers nothing) - within ten minutes every computer on Node A refreshed at most once (home's journal, "refresh in place of" lines since the re-pin), then one POST of move/refresh for the drill account's computer answering "already current", and a 200 with the drill key through the public staging address
status: settled
settled: 2026-12-06T02:14Z
outcome: true
evidence: home's journal after the re-pin of 23:06 UTC shows one "refreshed" line for each of four computers on Node A (23:07:20 to 23:07:55) and none again until the next release at 01:01. The drill account's computer, which boots the layered release, was deferred as busy for three hours by a stalled engineering run (docs/problems/an-engineering-run-stalled-for-three-hours-on-the-drill-computer-2026-12-06.md); at 02:13:00 the operator's POST of move/refresh with allow_busy answered "refreshed", the next POST without it answered "already current" (move fafb341458c7), and a request with the drill key through the public staging address answered 200. Not as forecast - the drill computer's one refresh came by the operator's override, not from the watcher within ten minutes.
brier: 0.063
---
With the site reporting the release a boot of each computer would use, the new release reaches each computer on Node A with at most one restart, the layered-ring drill computer included, and a refresh asked for after that answers already current.
