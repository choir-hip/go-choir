---
id: 20261225T0740Z-choir-desk-public-live-health
recorded: 2026-12-25T07:40Z
who: antigravity
kind: runtime
p: 0.90
settle_by: 2026-12-25T20:00Z
evidence_source: "GET https://choir.news/api/desk/choir/public-telemetry returns 200 tier=public health.status=ok with zero owner diagnostics, GET https://choir.news/api/desk/choir/telemetry still returns 401 unsigned, /exact/ Choir Desk renders live healthy (or Unmeasured/stale when offline) rather than broken from a stale snapshot, and zero Paper VM restart occurs on deploy"
status: settled
settled: 2026-12-26T05:33Z
outcome: false
evidence: two precommitted clauses did not hold. GET public-telemetry answered 200 tier=public with health.status=degraded, not ok (Paper disk 81.3% warning at the live proof read; re-read 2026-12-26T05:15Z, still degraded), and the change landed in the slot5-textures-train with guest-runtime changes, not host-only with zero Paper VM restart. Held: zero owner diagnostics, /api/desk/choir/telemetry 401 unsigned, and the Chromium and WebKit /exact/ smoke saw the stale-snapshot guard and public/owner fence.
brier: 0.81
---
Coarse public Choir Desk telemetry (`GET/HEAD /api/desk/choir/public-telemetry`)
and the stale-snapshot guard land host-only with zero Paper VM restart, serve
coarse live paper health to signed-out `/exact/` callers with zero owner
diagnostics, keep `/api/desk/choir/telemetry` returning 401 unsigned, and stop
Choir Desk from displaying `Paper health: broken` from stale shipped snapshots.
