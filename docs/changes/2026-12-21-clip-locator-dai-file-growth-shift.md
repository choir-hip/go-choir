---
date: 2026-12-21
title: Podcast clip locator shifts its window on DAI file-size drift
class: orange
---

What: `ClipLocator.swift` now reads the live total file size from the HTTP `Content-Range` header (`bytes lo-hi/total` on 206 and `bytes */total` on 416) via `ClipURLReporting.totalBytes(for:)` (default nil for test doubles), removes the stale `rec.fileBytes` upper clamp on the initial window, and when pass 1 misses after a total-size drift of at least 64 KiB retries once with the window shifted by `liveTotalBytes - rec.fileBytes` (bounded by the live total and `maxWindowBytes`, with `from` derived from the shifted byte offset). The shifted retry shares the overall fetch deadline and logs `shifted_delta_bytes=<delta>` on the `AUTORADIO clip locate` line. `ClipFingerprintRecord.seconds(atByte:)` is the inverse of `byte(at:)`. Tests cover growth past `rec.fileBytes` and margin, growth within margin succeeding on pass 1, shrinkage (416 and 206) shifting backward, unchanged/unknown/sub-64 KiB drift issuing no retry, and the `Content-Range` parser.

Why: Triton Digital DAI ad insertion grew the live Bloomberg Tech MP3 (`clip-d86e3b228d7160a674e05932`, `fingerprint.file_bytes = 52,043,791`, live `Content-Range` total = `56,769,653`, `+4,725,862 bytes ≈ +295.4 s` at 128 kbps) past the fingerprint record's file size and the locator's margin. Clamping `hi` to `rec.fileBytes - 1` truncated 3.5 MB before the clip appeared in the served file, and without a shift the clip lay outside the record-timestamp window. Shrunk files (ads expired) could answer 416 before the earlier clip.

Proof: `/usr/bin/lockf -k -t 7200 ~/.cache/autoradio-mac-build.lock sh -c 'cd mobile/AutoradioKit && swift test --filter ClipLocator'` executed 19 tests with 0 failures; `--filter 'ClipFetcherTests|ClipJointRuleTests'` executed 10 tests with 0 failures; `python3 -I scripts/check-autoradio-native-boundary` reported `native boundary holds`; `scripts/check-entries`, `scripts/check-doc-standing --base origin/main` and `scripts/check-guest-security-epoch --base origin/main` passed. Not proved on a live device or staging deploy (no push in this lane).

Replaced: The stale `rec.fileBytes` upper bound on the initial window and the single unshifted lookup that refused clips shifted by live DAI drift.

Undo: Revert this commit (orange; rollback: revert). The `ClipURLReporting.totalBytes(for:)` default returns nil for fetchers that do not report a total.
