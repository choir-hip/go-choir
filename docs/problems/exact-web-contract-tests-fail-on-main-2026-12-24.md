# 25 Exact web contract tests fail on main (2026-12-24)

Standing: undecided | kind: happened | settled-by: every `mobile/AutoradioLab/*.test.contract` file passing under `bun exact.mjs test web`

## Seen

`bun exact.mjs test web <file>` over all 31 contract files, run one file at a
time: 24 files pass and 7 have failures.

| File | Failed | First message |
| --- | --- | --- |
| signin | 8 | no view matches `signedout-signin` |
| paper | 6 | `pfront.status` is "empty" where the test expects "ready" or "error" |
| consent | 5 | no view matches `bar-send` or `bar-mic` |
| chat | 2 (C2, C3) | not read closely |
| unfolding-transclusion | 2 (U2, U4) | not read closely |
| activity | 1 | not read closely |
| pages-perf | 1 | not read closely |

The same tests fail on `0e3cb142c`, before the Exact Web parity landing of
2026-12-24 (`420e80815`), and in the Android speech lane after it.

## Believed

Not investigated. The signin and consent tests look for controls the signed-out
page does not show, so either the tests were left behind by a page change or the
controls were lost; the traces do not say which. The paper tests never see a
story from their stubbed fetch.

## Remaining error

Until these are sorted, a real break in sign-in, the front page or chat would
hide among failures already there.
