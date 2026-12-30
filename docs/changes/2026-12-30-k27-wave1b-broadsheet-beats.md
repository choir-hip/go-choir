---
date: 2026-12-30
title: Broadsheet editions for the Front and visible beats
class: red
---
What: Beat and Front desks can order 30 pins. Each section has its own Store B head. The Svelte views, Exact 3 and the public render record retain committed order. The switcher includes published single-segment Beats before scores arrive. Nested beats and Offbeats keep their local indexes.
Why: Paper eb45275bc2e3 reported “resolve subbeat: load worldmachine scope: objectgraph sql: scan body: context deadline exceeded”. Routing needs desk hierarchy, Beat forecast joins and lifecycle evidence. The full snapshot also loaded unrelated events. Six transclusions constrained editorial coverage and clients could override desk order.
Proof: Live latency and publication are not proved. Local uncached Go tests and client tests passed. Regression cases cover unrelated event bodies, dormant children, overflow beyond six pins, cross-section cursors and head collisions, client reordering and pre-upgrade revision collisions. The local shared-code archive now includes the legal parser and policy documents required by the existing app staging test. Daily email and the legacy Exact 2 layout are outside this change.
Replaced: Full snapshot routing for subbeat assignment, one transclusion per story and scores-only section reads. Uncommitted sections retain their previous fallback.
Undo: Revert the change. Section heads remain stored and older readers ignore them.
