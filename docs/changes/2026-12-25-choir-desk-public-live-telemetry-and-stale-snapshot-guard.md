---
date: 2026-12-25
title: public live coarse paper telemetry and stale snapshot guard for Choir Desk
class: red
---
What: Added unauthenticated coarse `GET/HEAD /api/desk/choir/public-telemetry` in `internal/proxy/choir_telemetry.go` and `internal/proxy/handlers.go` (returning `choir.telemetry.v0` `tier: "public"` with `health.status`, rounded `newestStoryMin`, fixed public source details, zero owner diagnostics, zero commits/VM/computer/owner IDs, zero internal error codes, `Cache-Control: public, max-age=15` on GET/HEAD and `no-store` on 405, a panic-safe 15 s singleflight cache bounding fan-out, and stale guest timestamp rejection; owner-only `/api/desk/choir/telemetry` unchanged at 401/403). Updated `mobile/AutoradioLab/choir-desk-telemetry.ts`, `choir-desk.ts`, and `choir-desk.contract` so signed-out and fenced (`401`/`403`/`404`) readers fetch `/api/desk/choir/public-telemetry` (rejecting non-public tiers fail-closed), Overview shows `Paper, live` when fresh live telemetry is available, and stale snapshots (`> 10 min`, missing/unparseable timestamp, or unusable clock) fail closed to `unknown` / `Unmeasured` / `stale (unmeasured)` with neutral tone and never display `Broken` or `Healthy`. Added `--preserve-front-from` to `scripts/choir-desk-snapshot.py`, classified it in `.github/scripts/ci-docs-like-paths`, wired offline snapshot refresh into `scripts/build-exact-web` (`/usr/bin/python3 -I`), added `/api/desk/choir/public-telemetry` to `scripts/exact-web-local`, regenerated `mobile/AutoradioLab/choir-desk-snapshot.json` against live healthy Paper, and updated `docs/current-architecture.md` plus `docs/problems/choir-desk-shows-broken-paper-from-stale-snapshot-2026-12-25.md`.

Why: The owner saw `Paper health: broken` on signed-out Choir Desk (`/exact/`) from the 2026-12-22 shipped snapshot (`4bb3d9ca5`) while live Paper was healthy (`LIVE PAPER HEALTH: OK`).

Proof: Not proved live yet. Local verification: `go test -race ./internal/proxy`, `bun test choir-desk.test.ts choir-desk-telemetry.test.ts session-guard.test.ts`, `scripts/choir-desk-snapshot.py --selftest`, `bun exact.mjs contract build app.contract`, and `bun exact.mjs test web choir-desk.test.contract`.

Replaced: Signed-out Choir Desk previously relied solely on the shipped snapshot with no stale-snapshot guard on `Paper health: broken`.

Undo: Revert the commit and republish `/exact/`. No guest runtime or stored schema changes; zero Paper VM restart.
