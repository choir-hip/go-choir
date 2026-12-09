---
id: 20261209T0002Z-h1-tuned-cells-beat-the-prompted-base
recorded: 2026-12-09T00:02Z
who: lead
kind: experiment
p: 0.55
settle_by: 2027-01-31T23:59Z
evidence_source: the output of the offline Yaegi cell grader (a Go test) on the frozen, hashed 150-task held-out file of experiment H1, run by an agent that did not train the model
status: open
---
In experiment H1 of the post-training program (docs/definitions/choir-posttraining-program-2026-12-08.md, station P4), a LoRA-tuned model with no examples in its prompt stages exactly the expected intents on the 150 held-out desk-cell tasks at a rate at least 10 percentage points above the same base model prompted with three worked examples (arm A0), and not below the base with retrieved examples (arm A1). Test: the grader's per-task results for the three arms on the held-out file whose SHA-256 is recorded before training; paired bootstrap over tasks. False if the experiment has not run by the settle-by time for a reason within the program's control; lapsed if the owner has not opened the account.
