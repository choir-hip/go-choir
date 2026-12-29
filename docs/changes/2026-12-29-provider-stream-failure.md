---
date: 2026-12-29
title: Preserve attempt evidence on failed provider streams
class: red
---
What: Protect provider completion and gateway attempt accounting. Return only provider, model and usage metadata alongside stream errors.

Why: At a6edccdaab95 Chat ignores error payloads, Messages logs errors and continues, Responses drops failed response metadata, and read errors discard accumulated usage. Failure list for all three includes false completion, lost usage or served model, disclosure of error content and publication of a partial result. A failure must never trigger a new provider dispatch or a second spend record.

Proof: Not proved on staging. On the pinned archive, 12 offline metadata cases and one two-key HTTP stub failed before the fix. The uncached provider suite passed after it. See claim 20261229T1504Z-stream-failures. Already forwarded deltas cannot be recalled. Clean EOF without an explicit failure retains the existing behavior. Gateway client handling of the error envelope needs separate verification.

Replaced: The conjecture that HTTP success and parsed deltas establish completion gives way to explicit stream errors taking precedence. No new billing source, retry policy or exception to doctrine.

Undo: Revert this provider patch. Failed streams may again appear successful or lose usage.

The runtime now recognizes the gateway's error envelope after streamed text
and refuses to finalize the partial run. The journal clears its healthy result
when a late offer arrives during or after close, and acknowledges opening only
after writing the inventory. The new tests reproduced both failures before
the fix. Focused gateway and runtime race tests and uncached runtime, exporter
and provider suites passed locally. A persisted sidecar alone cannot witness
future late offers. No staging proof. Revert before activation.
