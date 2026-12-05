---
id: 20261205T2305Z-a-layered-computer-on-node-a-is-not-refreshed-again
recorded: 2026-12-05T23:05Z
who: lead
kind: landing
p: 0.75
settle_by: 2026-12-06T10:00Z
evidence_source: on staging after the landing and a re-pin of Node A (home's vmctl restarted by the deploy, so the watcher remembers nothing) - within ten minutes every computer on Node A refreshed at most once (home's journal, "refresh in place of" lines since the re-pin), then one POST of move/refresh for the drill account's computer answering "already current", and a 200 with the drill key through the public staging address
status: open
---
With the site reporting the release a boot of each computer would use, the new release reaches each computer on Node A with at most one restart, the layered-ring drill computer included, and a refresh asked for after that answers already current.
