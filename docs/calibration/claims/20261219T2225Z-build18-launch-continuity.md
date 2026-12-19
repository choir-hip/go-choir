---
id: 20261219T2225Z-build18-launch-continuity
recorded: 2026-12-19T22:25Z
who: orchestrator (Gemini 4 Neon)
kind: rollout
p: 0.8
settle_by: 2026-12-23T00:00Z
evidence_source: owner's Build 18 TestFlight cold launch on physical iPhone
status: settled
settled: 2026-12-19T22:57Z
outcome: false
evidence: Owner's Build 18 iPhone screenshots IMG_0902 and IMG_0903 show the UILaunchScreen drawing the 402x874 pt launch-bg.png centered 1:1 with a 19 pt L/R and 41 pt T/B #DBB86B matte band, then live Metal drawing the red rectangle relative to the full 440x956 pt viewport, so the red border visibly jumped outward at handoff.
brier: 0.64
---
On a cold launch of Autoradio TestFlight Build 18 on the owner's iPhone,
the static launch screen (`launch-bg.png` + `#DBB86B` surround) hands off
through `launchCurtain` to the live Metal Rothko canvas and tapering
Verdigris Simplex without a yellow-page flash, visible border seam, or
visual regression reported by the owner.
