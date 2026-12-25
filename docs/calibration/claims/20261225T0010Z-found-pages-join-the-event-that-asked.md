---
id: 20261225T0010Z-found-pages-join-the-event-that-asked
recorded: 2026-12-25T00:10Z
who: claude
kind: runtime
p: 0.75
settle_by: 2026-12-26T12:00Z
evidence_source: the "event layer: resolved" lines in the live Paper VM console on Node B, first boot that runs the commit adding `eventInput.AskedBy`
status: open
---
Found pages join the event that asked for them. Baseline: in the flush of
2026-12-25T00:02:46Z, 62 found pages gave joined=2, minted=60. Test: over the
flushes with `queued` equal to `research_reads` in the first three hours of that
boot, `joined` is at least 60% of `queued`, with at least 30 captures. Fewer
captures, or a boot shorter than three hours, lapses the claim.
