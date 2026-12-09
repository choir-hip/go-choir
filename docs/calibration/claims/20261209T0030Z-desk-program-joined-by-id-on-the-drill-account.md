---
id: 20261209T0030Z-desk-program-joined-by-id-on-the-drill-account
recorded: 2026-12-09T00:30Z
who: builder k7-desk-programs
kind: deploy
p: 0.7
settle_by: 2026-12-12T00:00Z
evidence_source: on the drill account, after the deploy that carries lane k7-desk-programs, someone other than the author runs a desk turn with a cell, then reads from the tape (not the working store) the cell's tool.result, desk.cell line and cell_fate by call id, the loop.progress that names the id in tool_call_ids, the system prompt text by that line's system_sha256 and the serving model on it, and counts the tape ops of kind choir.system_prompt over a second turn (zero) with the interface's tape op counters
status: open
---

After the deploy that carries lane `k7-desk-programs`, on the drill account
(never the paper), a desk turn with one cell is joined by id from the tape: the
cell's `call_id` reaches its `tool.result`, its `desk.cell` line, its
`cell_fate` (`cell:<run>:<call>`) and the `loop.progress` whose `tool_call_ids`
names it; that line's `system_sha256` reaches a `choir.system_prompt` object
holding the text the model was sent, byte for byte; and the line names the
serving provider and model. A second turn of the same desk writes no
`choir.system_prompt` op (`tape_ops_by_object_kind`).

False if any of the five joins fails on the deployed computer, the second turn
writes the prompt again, or the reader (not the author) cannot do it from the
tape alone. The local test passing is not the evidence: a prompt that varies on
a real computer (an owner-edited role prompt, a setting, a skills root the test
did not have) would write a row per variation, and that count is the outcome.
