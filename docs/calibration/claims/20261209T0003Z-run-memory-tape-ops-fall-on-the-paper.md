---
id: 20261209T0003Z-run-memory-tape-ops-fall-on-the-paper
recorded: 2026-12-09T00:03Z
who: builder k7-run-memory
kind: deploy
p: 0.55
settle_by: 2026-12-24T00:00Z
evidence_source: the paper guest's observability counters (tape_ops_by_family.run_memory and run_memory_carry), read by someone other than the author on the last boot before the deploy of the writer and again at least 24 hours into the boot after it
status: open
---
Once the writer of the batched run-memory op is deployed to the paper (after its reader is on every build that can replay the tape), the run-memory tape ops a day (tape_ops_by_family.run_memory, per 24 hours of one boot) fall by at least 25 percent against the boot before it (the reading of 2026-12-08 was about 233,000 message rows a day), while run_memory_ops_by_kind (entries) stays within 15 percent of the old rate for the same tape-event count. What falls is only the entries that were already written together (a run's opening, a rewarmed run's carried conversation, injections at one moment); a tool call and its result stay two ops. The reduction is therefore the carried and opening share of the 233,000 rows, which the paper's run_memory_carry counters (carried_messages against new_messages) give directly; if that share is under 30 percent the claim is false by construction and is the finding. Test: the two counter readings with their boot ids.
