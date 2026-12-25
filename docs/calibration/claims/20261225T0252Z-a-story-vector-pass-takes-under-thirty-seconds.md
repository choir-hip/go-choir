---
id: 20261225T0252Z-a-story-vector-pass-takes-under-thirty-seconds
recorded: 2026-12-25T02:52Z
who: claude
kind: runtime
p: 0.75
settle_by: 2026-12-26T12:00Z
evidence_source: corpusd's journal on Node B, "op=vector_sweep shape=both" lines and the "op=embed_gap shape=stories ... rows=0" line that follows each, after the deploy of the commit that adds this file
status: open
---
The worker finds new stories in seconds. Baseline: the sweep took 31 to 34 s and
the first `embed_gap shape=stories` line came 52 to 56 s after the pass's walk
began. Test: over the first ten such pairs, starting ten minutes after corpusd
restarts, the median sweep is under 12 s and the median `ms` of the first stories
line is under 12 s.
