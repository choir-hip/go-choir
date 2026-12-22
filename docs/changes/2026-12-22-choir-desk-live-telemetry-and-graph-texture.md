---
date: 2026-12-22
title: Choir Desk Live telemetry tab and declarative graph Exact Texture component
class: orange
---
What: adds the shared Exact `choir.telemetry.v0` validator, staleness and public/owner tier fence, the owner-only live read with fail-closed public snapshot fallback, the Choir Desk Live tab (Health, Computers, Activity, source availability) and a declarative `graph` model/layout with `ChoirGraphView` rendered in the Architecture tab over the snapshot's after-consolidation pipeline. No Swift or Kotlin changed; the Live tab and graph use only shared Exact code and UI primitives.

Why: the 2026-12-22 Choir Desk design asks for one shared Exact Live tab across choir.news and Autoradio 1 that absorbs Pulse, Compute Monitor and Changelog while keeping public and owner tiers separate, and makes declarative graph diagrams the Exact Texture staging ground (K24).

Proof: `cd mobile/AutoradioLab && bun test` -> 3,064 pass, 4 skip, 0 fail across 150 files (43,750 expect() calls), including choir-desk-telemetry.test.ts, choir-desk-graph.test.ts, choir-desk.test.ts, contract design/typography, sign-rule and session-guard tests. Not proved: browser/device rendering of the new Live tab and graph, any server `/api/desk/choir/telemetry` route (none exists), and `bun exact.mjs contract build` (no `.exact-src` checkout in this lane).

Replaced: nothing; extends the Choir Desk v0 page's five views with Live and its Architecture tab with the graph.

Undo: revert the commit.
