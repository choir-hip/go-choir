---
date: 2026-12-30
title: Live K27 Research-first subbeat network, host decision applier, and cross-subbeat four-stroke coordination
class: red
---

What: Wired Capture Router (`captureRouteResearch`) to route corroborated new
events and material story deltas to persistent per-subbeat Research desks
(`research:subbeat:<slug>`, falling back to `research:subbeat:offbeats`) before
any Texture story is opened or fed; added a durable actor-driven host inbox
applier (`HandleSubbeatResearchHostInbox` wired into `actorruntime/handler.go`
for `research-host:<slug>`) that applies validated, sourced final Research
recommendations (`new`, `existing`, `hold`) idempotently with live-verified
`EvidencePacket`/label filtering, live-story target verification, transient vs.
permanent capture-read separation, and auto-publish capture resolution;
introduced the unified 3-cast contract (`types.ThreeCast` / `choir.three_cast.v1`:
`pastcast`, `nowcast`, `forecast`) carried across subbeat wakes in the opening
brief and individually retrievable by factor across desks via the new REPL verb
`choir.ReadDeskCast(deskID, factor, revisionRef...)` (`desk.cast.read` grant
with strict IFC fail-closed boundaries and `world_untrusted` tainting);
recorded the ratified architecture and Choir Desk app audit in
`docs/design/unified-three-cast-desk-network-2026-12-30.md`; and enabled peer
cross-subbeat four-stroke `Cast`/`ReportPacket` coordination
(`research:subbeat:<A>` ↔ `research:subbeat:<B>`, hop-depth 1, authoritative
cycle guard, 3 peer Casts per host round) while keeping `texture:*`,
`management:*`, legacy `research:<doc>`, self-addressing, and foreign host
inboxes strictly refused.

Why: Capture was making editorial story-open and story-feed decisions before
Research investigated. Routing verified captures to persistent subbeat Research
desks puts Research quality control upstream of Texture, gives every desk the
same uniform `pastcast`/`nowcast`/`forecast` 3-cast structure with individual
cross-desk REPL factor retrieval, and lets subbeat Research desks coordinate
via the four-stroke protocol without widening guest story-write grants.

Replaced: Direct `captureRouteOpen` → `openStoryFromRouter` and
`captureRouteFeed` → `feedStoryFromRouter` bypasses in `capture_router.go`.

Proof: Local uncached Go 1.26.10 tests pass across `internal/types`,
`internal/deskmanifest`, `internal/deskprotocol/...`, `cmd/deskprotocol-lock`,
`internal/yaegikernel`, `internal/actorruntime`, `internal/store`, and
`internal/agentcore` (Capture Router, Subbeat Research, ReadDeskCast, Story
Clustering, Corroboration, Research brief/cell, Publish auto-admission, MA66
disclosure sinks), plus `scripts/check-guest-security-epoch` and repo doc gates.
Full Linux CI on `lane/k27-live-research-desks` and Tier-2 review pending.

Undo: Revert this commit (`git revert <sha>`). No SQL schema DDL; older binaries
resume prior direct Capture Router dispatch.
