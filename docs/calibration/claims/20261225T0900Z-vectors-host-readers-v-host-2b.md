---
id: 20261225T0900Z-vectors-host-readers-v-host-2b
recorded: 2026-12-25T09:00Z
who: antigravity
kind: runtime
p: 0.85
settle_by: 2026-12-26T00:00Z
evidence_source: "Attempt-1 lane CI run green across all required jobs, staging host-only corpusd deploy with zero Paper VM restart, scripts/check-live-paper-health exiting 0, and live corpusd probes showing semantic results on published/search, additive takes/featured-podcast fields on published/ask (0 private feeds, 0 publisher keys), related featured podcasts with 0 embedder calls, and retrieval/search returning newest-first empty-query results and public owner-mode Textures with 0 private/unlisted leaks"
status: open
---
Wave V-Host-2b (`lane/vectors-host-readers`, host-only vector reader integrations
in `internal/platform/` built on `V-Host-1a`) passes two-seat RED review and
attempt-1 CI, deploys to host `corpusd` with zero Paper VM restart, passes
`scripts/check-live-paper-health`, and returns semantically fused stories,
takes, and featured-only podcasts without leaking owner-mode rows into default
readers, publisher keys, or private podcast feeds (and enforces
blocked/reported take filtering inside `AskPublishedFor` in Go tests; live HTTP
routes still pass an empty `callerKey`).
