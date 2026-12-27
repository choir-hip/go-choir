---
id: 20261227T1120Z-exact3-web-cycle
recorded: 2026-12-27T11:20Z
who: lead
kind: experiment
p: 0.6
settle_by: 2026-12-30T12:00Z
evidence_source: Chromium DOM, chart pixels and fixture requests through pinned mountWidgetSurface
status: settled
settled: 2026-12-27T11:21Z
outcome: true
evidence: Chromium rendered two SVG plots. Four binary GETs, identical screenshots at 630/270 across reload, then keyboard input gave 720/270. See docs/evidence/exact3-port-texture.md.
brier: 0.16
---
With a diagnostic snapshot wrapper the pinned Web mount will show two
plots and 360/270, retain 840 on transport failure, accept B at 630,
reject truncated B, restore 630/270 with the frame source unavailable
and allow 720/270 after reload without copying the formula.
