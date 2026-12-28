# Paused pending playback failure is dropped in clean Exact 3

When the listener starts a clip excerpt or narrated summary and pauses before
the cut resolves, the failure path required `playing` to stay true. A later
refusal therefore left the status at "Paused" with the refused result cached:
Play reused that result, reported the failure only after a second tap, and
never requested the cut or narration again without explicit Retry. Retrying
from Play also kept the previous elapsed and duration until the next media
event.

The cut source also reported a superseded summary or excerpt as a load failure
even when its abort came from a newer selection. Late bytes were already
dropped by the ownership check; the reason was misleading.

## Evidence

- `mobile/Autoradio3/app.contract`: `cutFailure` and `refuseCut` gated on
  `playing`; `togglePlay` only started a new `playSeq` for status `Failed`, not
  for a failed pending cut while paused, and did not reset elapsed/duration.
- `mobile/Autoradio3/regressions.mjs` now holds scenarios for pausing a
  pending clip (successful resume reuses the verified cut), pausing a pending
  clip refusal and retrying, and pausing pending narration whose voice asset
  fails before retry.
- `mobile/Autoradio3/cut.test.ts` covers aborted narration, late resolution and
  retry after a failed summary; `mobile/Autoradio3/playback.test.ts` pins the
  contract's failure/retry boundary.

## Belief and remaining error

Belief: a cut or narration failure belongs to the selected `audioKey` even when
playback is paused; surfacing `Failed` lets Play or Retry start a fresh request
while a successful pending cut stays reusable across Pause and Play.

Remaining error: the browser regression harness and Exact static Web build
were not run in this change; no live host, physical phone, Safari or
authenticated queue proof exists yet.
