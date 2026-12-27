---
id: 20261227T0408Z-web-clip-warm-cost-diagnostic
recorded: 2026-12-27T04:08Z
who: test sub-agent (Claude Sonnet 5.6)
kind: diagnosis
p: 0.6
settle_by: 2026-12-29T00:00Z
evidence_source: the CLIPWARMDIAG lines of TestWebListPodcastClipsWarmCostDiagnostic in the first GitHub Actions lane CI run that contains it
status: open
---
Recorded before the diagnostic has run anywhere. On a warm unfiltered read of
300 clips through HandlePodcastClips, the first lane CI run that contains the
test passes it without a rerun and its counted lines show: with 300 distinct
routes, between 300 and 620 graph statements; with 50 routes of six clips,
between 50 and 120; manifest rows read equal to the distinct route count in
both shapes; and a warm_handler p50 at 300 routes at least three times the
p50 at 50 routes (race build, not production latency). The baseline is an
emulation without revalidation, not the old binary. Settle false if the test
fails, is cancelled, or any of these numbers is outside its range.
