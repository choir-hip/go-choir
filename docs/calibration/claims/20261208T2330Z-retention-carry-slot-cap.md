---
id: 20261208T2330Z-retention-carry-slot-cap
recorded: 2026-12-08T23:30Z
who: builder-n3
kind: deploy
p: 0.7
settle_by: 2026-12-18T00:00Z
evidence_source: the paper's observability after the first full daily retirement wake following the deploy of lane k7-retention: the run_memory_retirement census (kept_carry_source_over_30d), and a store composition reading (store_composition=start) with the event kinds split out; read by the orchestrator, not the author
status: open
---

Within three full daily retirement wakes on the paper after the deploy of this
change (a wake appends at most 5,000 runs a pass, so one wake may not finish a
backlog): (a) the run-memory census's three kept-as-carry-source lines
(`kept_carry_source_7_30d`, `kept_carry_source_over_30d`,
`kept_carry_source_older_run_stays`; all by entry age: the second counts only
undated-record slots now, because a dated slot past the cap is released unless an
older run pins it) together read under 1,600,000 entries, down from 2,123,703
(1,539,241 + 584,462) on 2026-12-07; the pinned share is unknown until the first
read, and this is the number to learn; and (b) the count of `choir.commitment_record`
objects is not smaller than its count in a reading taken before the deploy (it
may be larger: new records are written), and the counts of `choir.event.loop.delta`,
`loop.retry`, `loop.compaction.*` and `model.served` rows are not smaller than before
(this change retires no event kind it did not before).

True only if both hold. False if (a) fails, or if (b) shows one
commitment record fewer, whatever the cause. Lapsed if fewer than three wakes with a census have
run by the settle time. This claim is about row counts, not file size: the file
is not expected to shrink.

The effect on the daily store growth (2.4 GiB a day before) is a separate
claim: 20261208T2331Z-retention-daily-growth.
