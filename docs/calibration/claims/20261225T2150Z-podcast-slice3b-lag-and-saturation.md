---
id: 20261225T2150Z-podcast-slice3b-lag-and-saturation
recorded: 2026-12-25T21:50Z
who: performance orchestrator (Gemini 4 Neon)
kind: performance
p: 0.80
settle_by: 2026-12-26T12:00Z
evidence_source: post-deploy node-b corpusd logs (transcript lag_s, 24h newly transcribed episodes via scripts/status-podcast-density) and podcast-worker intake logs showing Tier-1 fast polls and 304 Not Modified responses after Slice 3b rolls out to corpusd and both podcast workers
status: open
---
After Podcast Slice 3b (tiered 10m/30m/2h conditional-GET polling, value-prioritized transcription queue, and the 500 -> 952 live-verified feed catalog) deploys to `corpusd` and both podcast worker service VMs, within 12 hours of steady-state operation: (1) `24h` newly transcribed episodes rise from the `233/24h` baseline to at least `350/24h` (`>= 1.5x`), and (2) `service-podcast-worker` logs show `intake featured:` lines with `not_modified > 0` and `fast > 0` on 10-minute intervals.