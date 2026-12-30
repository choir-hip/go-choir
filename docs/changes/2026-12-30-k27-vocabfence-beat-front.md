---
date: 2026-12-30
title: Admit beat and front desk roles in V2 serving vocabulary fence
class: orange
---

Why: After K27 Slice 2b-2 landed and live Paper (`a6a9cbe3d7`) resumed publishing stories, `assignPublication` logged `newsroom assignment ... v2: vocab write guard: vocabfence: og:choir.agent:metadata.profile="beat" not in v2 vocabulary`. Like the earlier S2a `management_task` miss, `beat` and `front` were registered in `deskmanifest` and `agentprofile` but omitted from `v2LiveSet` in `internal/vocabmigrate/fence.go`, blocking live Beat and Front persistent desk creation on post-cutover stores.

What: Added `registeredLiveProfile` in `internal/vocabmigrate/fence.go` consulting `deskmanifest.Lookup` (`d.Profile && (KindSystem || KindRole)`) and wired it into both `VerifyServingVocabulary` (V2 only, keeping V1 refusal strict) and `NormalizeHistoricProfile` in `internal/vocabmigrate/families.go` without adding hard-coded desk names. Extended `TestV2LiveSetMatchesNormalizeHistoricProfile` and `TestVocabWriteGuardAcceptsEveryRegisteredRoleAfterCutover` to cover every `KindSystem` and `KindRole` profile in `deskmanifest.ProfileNames()` under both the write guard and `NormalizeHistoricProfile`.

Replaced: Hard-coded `v2LiveSet` missing `beat` and `front` and a static test list that missed newly registered `deskmanifest` system desks.

Proof: Local uncached Nix Go 1.26.10 tests (`./internal/vocabmigrate`, `TestVocabWriteGuardAcceptsEveryRegisteredRoleAfterCutover` in `./internal/store`) and repo gates (`check-entries`, `check-doc-standing`, `check-heresies.sh`). Live Beat/Front desk creation and Store B edition commit to be proved on staging/Paper after deploy.

Undo: Revert this commit (`git revert <sha>`). No SQL DDL, wire format, or security surface changed.
