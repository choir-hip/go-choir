---
date: 2026-12-23
title: K23 source-set projection safety accepts Autopaper web_capture ids and prose
class: red
---
What: `internal/store/texture_source_set_safety.go` replaces the substring
test `strings.Contains(v, "obj:") || strings.Contains(v, "edge:")` with a
canonical-token scan tied to the replay alias ledger and `ogRekey` rules.
`textureSourceLeafReplaySafe` still refuses any leaf `ogLeafMigrate` changes,
any content-hash-suffixed object id (`sha256-...`), any key-suffixed object
id of a frozen kind that has an identity formula in `ogIdentityFormulas`,
any unknown or non-frozen kind, and every well-formed
`edge:<kind>:<suffix>` token. It accepts a key-suffixed canonical id of a
frozen kind with no identity formula — the Autopaper capture shape
`obj:choir.web_capture:<owner>:key-<sha256>` — and ordinary prose such as
`knowledge:` or `pledge:` that contains `edge:` inside a word without an
edge token. `TestReplayLeafSourceSetSafetyRuleIsPinned` pins the safe and
unsafe classes; `TestTextureSourceSetWebCaptureProjectionReplaysExactly`
commits a Texture turn citing two key-suffixed `choir.web_capture` capture
ids and prose containing `knowledge:`, asserts the marker is stamped with
zero `choir.source_ref` / `choir.source_entity` rows, replays the committed
tape into a fresh SQLite store and asserts field-for-field equality of the
derived set, refs, entities, citation lookup, document and revision reads,
and the full store witness; `TestTextureSourceSetRewritableLegacyRefsStillWriteRows`
pins the conservative row path for a legacy `obj:choir.agent:...` id and a
well-formed `edge:` token.

Why: live Paper VM measurements on 2026-12-23 showed `choir.source_ref` grew
4.33x in 29 days (884,781 to 3,831,239 rows, about 16–20 GiB) despite the
projected source-set marker landing on 2026-12-09. Every Autopaper Texture
revision carries canonical capture ids containing `obj:` in
`SourceEntities`, so the old substring check rejected about 100% of turn
revisions and fell back to writing about 28 source rows per revision; the
`edge:` substring also matched prose like `knowledge:`. Record:
[paper-source-ref-marker-rejected-100pct-on-web-capture-ids-2026-12-23.md](../problems/paper-source-ref-marker-rejected-100pct-on-web-capture-ids-2026-12-23.md).
Claim `20261208T2330Z-source-rows-per-revision-drop-on-the-paper` settled
false.

Proof: Local only; not proved on staging. `go build ./...`; `go test -race
./internal/store -run 'TestTextureSource|TestReplayLeaf|TestVocab|TestApplyTextureTurn'`
passes, including the new projection/replay/witness test and safety pins;
existing writer, marker and reader tests (`TestWriterMarksOnlyReplaySafeRevisions`,
`TestReplaySafetyOfEveryInput`, `TestEveryMarkerTheWriterEmitsIsReadable`,
`TestMarkedRevision*`) pass; `scripts/check-entries`, `scripts/check-doc-standing`
and `scripts/check-guest-security-epoch` pass locally. Not proved: post-deploy
Autopaper row growth on the paper and the share of existing rows written by
non-turn writers (`lifecycle.go:4575,4683,4993`, `texture.go:583`), which were
left unchanged here.

Conjecture delta: the marker was assumed to be rejected because some
revisions carried genuine legacy refs; the live evidence changes that — the
marker was rejected on nearly all Autopaper revisions by the capture id
shape itself, so repairing the leaf safety predicate should restore the
projected path without touching tape format, replay rules or readers.

Protected surfaces: Texture canonical writes (revision object `source_set`
marker and derived source set), tape replay equivalence and the vocabulary
deposit alias ledger (read-only dependency; no ledger or replay format
change). Non-turn source-row writers remain unchanged.

Evidence class: local unit tests and an end-to-end tape replay into a fresh
SQLite store with full witness equality; no deployed proof yet.

Heresy delta: discovered — `texture_source_set_safety.go` treated
`obj:`/`edge:` substrings as always replay-rewritable, silently disabling the
2026-12-09 marker on Autopaper; also found (not changed) that
`vocab_upcast_deposit.go`'s `depositRefTokenEnd` rejects dots in kind names
for embedded-token rewrites. Introduced — a stricter token parser than the
old substring check must keep failing closed for any canonical ref shape it
does not explicitly prove immutable. Repaired — key-suffixed
`choir.web_capture` ids and prose with `edge:` inside a word no longer block
the projected path.

Replaced: the substring safety rule in `textureSourceLeafReplaySafe`
(`internal/store/texture_source_set_safety.go`), which rejected every `obj:`
or `edge:` occurrence.

Undo: revert the commit; turn revisions carrying `obj:` capture ids return
to writing source rows and no marker. Rows already written by the old path
stay; existing marked revisions remain readable because version 1
projection and readers are unchanged. Rollback is a plain revert with no
schema or tape migration.
