---
id: 20261128T1708Z-the-clone-in-apply-costs-more-than-the-save
recorded: 2026-11-28T17:08Z
who: lead
kind: diagnosis
p: 0.5
settle_by: 2026-11-29T02:00Z
evidence_source: the gaps between consecutive lap lines in the simulator's log stream (real timestamps) of a signed-in run of mobile/scripts/proof-real.sh on main 989af51d5
status: settled
settled: 2026-11-28T17:55Z
outcome: false
evidence: run 1128j of proof-real.sh on main 989af51d5; in the log stream, 21 gaps from "op: before apply" to "op: after apply" read 0 ms twenty times and 1 ms once, and 19 gaps across the stringify read 0 ms eighteen times and 1 ms once, for saved sheets of 1.5 to 73.5 thousand characters; the medians are equal, so the first is not larger; neither step is where the time goes
brier: 0.25
---
In the app's engine, over the sheet ops of one run, the median gap from "op: before apply" to "op: after apply" (the op applied to a clone of the whole sheet) is larger than the median gap from "save: before stringify" to "save: after stringify" (the whole sheet serialised). Bun measured the clone at about three times the stringify; Hermes may reverse it, since its JSON is native code and its object copying is interpreted, or may not. The answer picks the fix: a cheaper apply, or a smaller saved sheet.
