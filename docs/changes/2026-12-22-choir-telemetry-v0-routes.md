---
date: 2026-12-22
title: live Choir-in-Choir telemetry v0 guest compact route and owner-only host aggregate
class: orange
---
What: The guest serves `GET/HEAD /api/runtime/telemetry`, a fixed-schema compact reading (`measured_at`, `commit`, `status`, `last_flush_at`, `pending_routes`, `disk_used_pct`, `wal_mib`, `wm_queue`) built from in-memory counters and cheap O(1) cursor, disk and WAL reads; the event layer stamps `last_flush_at` when a flush completes. The proxy serves `GET/HEAD /api/desk/choir/telemetry`, a `choir.telemetry.v0` owner-tier aggregate behind the existing platform-operator gate: signed-out callers get 401 and non-operators get 403, both with `Cache-Control: no-store` and no operational figures. The aggregate combines bounded readings from the proxy build, the Paper guest, the vmctl computer inventory and the public front page, with per-source status and measurement time. An unreachable, timed-out or non-200 Paper guest is `paper_guest.status = "unavailable"`, unmeasured numbers are `-1`, and overall `health.status` is never `ok`.
Why: The Choir Desk Live tab needs live Choir-in-Choir figures on Exact Web and Autoradio 1 without a new native surface, without loading the guest's event history, and without exposing owner operational data to signed-out or non-owner callers.
Proof: Failure-first tests `internal/agentcore/telemetry_compact_test.go` and `internal/proxy/choir_telemetry_test.go` failed before the handlers existed and pass with `-race`; they cover auth 401, non-owner 403, the exact compact fields and safety tokens, the healthy owner aggregate shape, and unavailable/non-200 guest fail-closed health. Not proved: CI, deploy, and a live Paper VM reading; Seat 2 review of the guarded guest and guest-reach surfaces is still pending.
Replaced: Nothing; this adds the first server routes for the proposed `choir.telemetry.v0` shape.
Undo: `git revert` the landing commit.
