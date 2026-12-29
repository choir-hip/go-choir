---
date: 2026-12-29
title: Require wire completion before accepting streamed answers
class: red
---
What: Protect provider completion, attempt evidence and gateway task results. Require a protocol terminal and reject malformed or explicit errors. Chat accepts finish_reason or [DONE], Messages accepts message_stop or [DONE], and Responses requires response.completed or response.incomplete. Gateway tasks release deltas in order after [DONE], increasing time to first visible task output. Voice remains incremental and cannot retract earlier audio.

Why: At ce7a2d9109 EOF can commit partial answers. Failure cases include a missing terminal, a malformed error followed by a valid stop, lost error-event model or counts, zeroed cumulative snapshots and task deltas escaping before failure. Valid stops, streaming voice and existing paid spend policy must survive.

Proof: Not proved on staging. Claim 20261229T1518Z-stream-terminals reproduced premature EOF in both packages. Offline go test -count=1 ./internal/provider ./internal/gatewayruntime passed after the fix. Synthetic's 429 fixture now returns SSE on the next request and asserts the answer. No live billing proof.

Replaced: A clean transport close alone no longer establishes completion. Failed usage remains evidence only. No change to authority, paid billing or retries.

Undo: Revert this patch to restore permissive EOF handling.
