---
id: 20261128T1708Z-the-clone-in-apply-costs-more-than-the-save
recorded: 2026-11-28T17:08Z
who: lead
kind: diagnosis
p: 0.5
settle_by: 2026-11-29T02:00Z
evidence_source: the gaps between consecutive lap lines in the simulator's log stream (real timestamps) of a signed-in run of mobile/scripts/proof-real.sh on main 989af51d5
status: open
---
In the app's engine, over the sheet ops of one run, the median gap from "op: before apply" to "op: after apply" (the op applied to a clone of the whole sheet) is larger than the median gap from "save: before stringify" to "save: after stringify" (the whole sheet serialised). Bun measured the clone at about three times the stringify; Hermes may reverse it, since its JSON is native code and its object copying is interpreted, or may not. The answer picks the fix: a cheaper apply, or a smaller saved sheet.
