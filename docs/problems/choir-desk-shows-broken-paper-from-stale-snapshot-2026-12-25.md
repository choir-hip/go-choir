# Choir Desk shows `Paper health: broken` from a stale shipped snapshot (2026-12-25)

Standing: governing | kind: happened | settled-by: `GET /api/desk/choir/public-telemetry` returning 200 `tier: "public"` `health.status: "ok"` on staging with zero owner diagnostics, `/api/desk/choir/telemetry` still returning 401 unsigned, and signed-out Choir Desk rendering live coarse health (or `Unmeasured` / `stale (unmeasured)` when offline).

Mutation class: red.

## Problem

On 2026-12-25 the owner opened the Choir Desk page in Exact Web (`/exact/`) and saw
`Paper health: broken` even though live Paper health was `LIVE PAPER HEALTH: OK`
(`0` OOMs, `0` open paper alerts, newest story `< 1 min`).

## Evidence

- `mobile/AutoradioLab/choir-desk-snapshot.json` was generated `2026-12-22T09:00:44Z`
  (`repoHead: "4bb3d9ca5"`) with
  `paper: { measured: true, healthStatus: "broken", httpStatus: -1, newestStoryMin: 0.9, reasons: [] }`.
- Signed-out `/exact/` callers never call the owner-only `GET /api/desk/choir/telemetry`
  (which answers `401` unsigned), so both Overview (`deskKpis`) and Live
  (`telemetryFromSnapshot`) fell back to the 3-day-old snapshot.
- `deskKpis` ignored `meta.generatedAt` completely, and `telemetryFromSnapshot` +
  `healthWordOf`/`healthToneOf` preserved `status: "broken"` and `tone: "bad"` even
  when `stale === true`.
- `scripts/build-exact-web` shipped the committed snapshot verbatim without
  refreshing repo metadata or clearing stale paper health.

## Belief

1. Choir Desk needs a coarse, unauthenticated, cached `GET/HEAD /api/desk/choir/public-telemetry`
   route (`tier: "public"`, `health.status`, rounded `newestStoryMin`, zero owner
   diagnostics, zero build commits, zero computer/VM/owner IDs, zero internal error strings).
2. A stale shipped snapshot (`> 10 min` old, missing/unparseable timestamp, or no
   usable clock) must fail closed to `unknown` / `Unmeasured` / `stale (unmeasured)`
   in neutral tone on both Overview and Live tabs — never `Broken` or `Healthy`.
3. `scripts/build-exact-web` should refresh the snapshot copy offline (carrying
   forward valid `liveFront` fallback stories while setting `paper.measured = false`),
   and the committed snapshot should be regenerated against healthy live Paper.

## Remaining error

- Owner-tier `GET /api/desk/choir/telemetry` remains unproved with a live owner
  session on staging.
- Exact Web `/exact/` must still be republished after this change lands on `main`.
