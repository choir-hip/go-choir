---
date: 2026-12-30
title: P0 unblock subbeat Research publishing (orphan round reclaim, ThreeCast string shorthand, evidence brief queries)
class: red
---

Why: Live Paper triggered P0 `paper:publish_stale` (98.3 min since last publish) despite 240 `investigate` events routed to subbeat Research desks. Live traces revealed three compounding defects: (1) `research:subbeat:news round 17` remained stuck open for 2+ hours across planned deploy restarts with no active run and `cursor == head`, blocking 108+ subsequent `news` events with `ErrSubbeatResearchAssignmentOpen`; (2) 8 subbeat Research runs (`gpt-6-luna`) repeatedly failed `choir.ReportPacket` schema validation (`out_bytes=675`) and ended without a final Report because `CastFactor` rejected plain-string `pastcast`/`nowcast` and `reportPacketShape` omitted the `recommendation`/`three_cast` JSON shape; (3) subbeat Research corpus-brief searches queried the constant A6 host objective (`"Investigate this corroborated event..."`) instead of the event's `EvidencePacket` headline and capture titles.

What:
- `internal/agentcore/research_subbeat.go`: When `AssignSubbeatResearch` sees `state.Open`, check active run and inbox `head > cur`; reclaim provably orphaned rounds (no active run AND `head <= cur`) via a deterministic `NewRoundClosureRecord` (`orphaned_round_reclaimed`), nudge actor wake when `head > cur` without an active run, and clarify the exact nested `three_cast`/`recommendation` JSON shape in `subbeatResearchInboxPrompt`.
- `internal/types/threecast.go`, `internal/yaegikernel/report_packet.go`, `internal/yaegikernel/choir.go`: Add strict `CastFactor.UnmarshalJSON` accepting either full objects (preserving `DisallowUnknownFields`) or plain string shorthand (`CastFactor{Summary: s}`), default omitted `recommendation.schema_version`/`three_cast.schema_version`, and include `subbeatRecommendationShape` in `checkReportPacket` refusal hints.
- `internal/agentcore/research_brief.go`: Derive subbeat Research corpus-brief search threads from `EvidencePacket.Headline`, `ResearchSubbeat.Questions`, and `EvidencePacket.Captures[].Title` instead of the constant A6 boilerplate `Directive.Objective`.
- `nix/guest-release-policy.json`: Raised `security_epoch` 133 -> 134 for the guest-security surface change in `internal/agentcore/`.

Replaced: Unreclaimable orphaned open rounds on subbeat Research desks, rigid object-only `CastFactor` decoding without recommendation hints, and boilerplate-objective corpus brief searches.

Proof: Local uncached Nix Go 1.26.10 tests (`./internal/types`, `./internal/yaegikernel`, targeted `./internal/agentcore` + `-race`), `deskprotocol-lock`, and repo gates; live Paper publish recovery and `scripts/check-live-paper-health` exit 0 to be proved after deploy.

Undo: Revert this commit while preserving `security_epoch >= 134` in `nix/guest-release-policy.json`. Zero SQL DDL or wire-format breakage.
