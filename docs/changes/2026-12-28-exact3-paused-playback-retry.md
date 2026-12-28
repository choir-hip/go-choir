---
date: 2026-12-28
title: Surface and retry paused pending playback failures in clean Exact 3
class: orange
---
What: A failed clip excerpt or narrated summary now becomes `Failed` even when
it resolves while paused, and Play or Retry starts a fresh cut with elapsed and
duration cleared. A successful pending cut still stays paused and resumes its
verified audio. Superseded cut or narration work reports a selection change
rather than a load failure; the cut source accepts an injected briefing for
unit tests.
Why: The failure gate required `playing`, so pausing during a pending cut or
narration swallowed the refusal and cached the empty result under the same
playback key. Play then failed without re-requesting audio, and only a second
action could reach Retry. See the
[problem record](../problems/exact3-paused-pending-playback-failure-2026-12-28.md).
Proof: Local `bun test mobile/Autoradio3` passed 13 tests across 4 files (61
expectations), including the new narration supersession/retry and contract
lifecycle checks. The offline Chromium harness gained paused pending cut
success, paused clip refusal with Retry, and paused narration failure with
Retry scenarios. The integrated Exact Web build passed with 120 warnings.
All 47 offline Chromium checks passed, including rate retention and seeks. No
live host, device, Safari or authenticated proof.
Replaced: The playing-only cut failure gate, its paused no-retry path and the
misleading superseded failure reason in the off-route prototype only.
Undo: Revert this commit; no live routing, accounts or server state changed.
