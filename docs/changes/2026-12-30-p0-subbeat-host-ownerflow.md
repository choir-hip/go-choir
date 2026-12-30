---
date: 2026-12-30
title: Allow OwnerFlow for matching subbeat research to scoped research-host inbox (P0)
class: red
---

Why: On live Paper (`cf6aabde9f`), persistent `research:subbeat:*` desks woke cleanly after the learning cold-load fix, investigated live corroborated events, and were then refused when calling `choir.ReportPacket` back to `research-host:<slug>` (`class=reduce_refused reason=disclosure_refused`). Every web capture carries the standard `owner_private:capture` floor; `ownerDeskPair` covered `research <-> texture` and `research <-> management`, but did not recognize the new K27 `research:subbeat:<slug> -> research-host:<slug>` host applier inbox, blocking all subbeat recommendations from opening or feeding Texture stories and keeping P0 alert `paper:publish_stale` open.

What: Added `ownerSubbeatHostPair(fromRole, senderAgentID, target)` in `internal/agentcore/disclosure_gate.go` and wired it into `disclosureFacts` (`OwnerDesks`), matching strictly when the built-in `research` desk's `research:subbeat:<slug>` reports to its exact matching `research-host:<slug>` inbox. Provenance labels remain intact, `Deny` is never lifted, non-`ownerFlowAtoms` (e.g. `owner_private:mail`) still ask, mismatched slugs and non-research roles still ask, and `HandleSubbeatResearchHostInbox` continues to verify every cited capture is public and non-revoked before opening or feeding any story. Bumped `security_epoch` from `131` to `132` in `nix/guest-release-policy.json`. Added `TestSubbeatResearchHostInboxOwnerFlow` in `internal/agentcore/disclosure_gate_test.go`.

Replaced: Treating `research:subbeat:<slug> -> research-host:<slug>` as an unlisted desk-message target under `OwnerFlow`.

Proof: Local uncached Nix Go 1.26.10 tests (`TestSubbeatResearchHostInboxOwnerFlow`, `TestOwnerCapturesFlowBetweenTextureAndResearchWithoutAnAsk`, `TestSubbeatResearch*`) and repo gates (`check-guest-security-epoch`, `check-entries`, `check-doc-standing`, `check-heresies`). Live Paper recovery (`scripts/check-live-paper-health` exit 0, `paper:publish_stale` cleared, live subbeat reports opening Texture stories) to be proved after deploy.

Undo: Revert this commit while preserving monotonic `security_epoch` (`>= 132`) in `nix/guest-release-policy.json`.
