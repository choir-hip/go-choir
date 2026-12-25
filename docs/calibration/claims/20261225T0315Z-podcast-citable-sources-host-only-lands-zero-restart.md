---
id: 20261225T0315Z-podcast-citable-sources-host-only-lands-zero-restart
recorded: 2026-12-25T03:15Z
who: antigravity
kind: runtime
p: 0.85
settle_by: 2026-12-25T12:00Z
evidence_source: "Lane CI run for lane/podcast-citable-sources (attempt 1 green), staging deploy SHA matching the landed commit, `scripts/check-live-paper-health` showing unchanged Paper VM boot timestamp (zero restart), and a live staging GET to `/internal/platform/published/podcast` returning 400 on missing selector (or 200 on an active featured clip) and 405 on POST"
status: open
---
Wave V-Host-2a (`lane/podcast-citable-sources`) lands cleanly on `origin/main`
after `c7d3da757`, passes staging deploy and `check-live-paper-health` with zero
Paper VM restart (zero touched files in `nix/guest-floor-paths.txt`), and serves
`/internal/platform/published/podcast` on staging without leaking private feeds
or full transcripts.
