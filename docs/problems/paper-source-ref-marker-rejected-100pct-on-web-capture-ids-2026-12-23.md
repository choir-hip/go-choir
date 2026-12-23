# Autopaper source-ref rows grew 4.33x because the source-set marker rejected every web_capture id (2026-12-23)

Standing: governing | kind: happened | settled-by: a deployed build marks Autopaper turn revisions with `source_set` and `choir.source_ref` / `choir.source_entity` row growth returns to the owner-editor and legacy-update baseline on the paper

## Problem

On the live Paper VM, `choir.source_ref` grew from 884,781 to 3,831,239
rows in 29 days — 4.33x, about 16 to 20 GiB — even though the projected
source-set writer landed on 2026-12-09 in `internal/store/texture_turn.go:459`
specifically to stop writing `choir.source_ref` and `choir.source_entity` rows
for every Texture revision by stamping `textureSourceSetMarkerKey` on the
revision object.

## Evidence

- Live Paper VM measurements on 2026-12-23: `choir.source_ref` 3,831,239
  rows (up from 884,781 on 2026-11-24), roughly 16–20 GiB of the store.
- `internal/store/texture_source_set_safety.go:66` (before this fix):
  `textureSourceLeafReplaySafe` returned false for any leaf containing
  `obj:` or `edge:`:
  `if strings.Contains(v, "obj:") || strings.Contains(v, "edge:") { return false }`.
- Every Autopaper Texture revision's `SourceEntities` carries canonical
  capture IDs of the form `obj:choir.web_capture:<b64 owner>:key-<sha256>`
  (`internal/sourcegraph/captures.go` mints them as
  `BuildCanonicalID(WebCaptureObjectKind, ownerID, StableSuffixFromKey("autopaper:capture:"+URL+"#"+docHash))`;
  `internal/texturewrite/apply.go` puts the capture ID in
  `SourceEntity.Target.ID` and target metadata). Because those IDs contain
  `obj:`, `textureSourceSetReplaySafe` returned false on about 100% of
  Autopaper revisions, so `ApplyTextureTurnWithSourceGraph` took the
  `!projected` fallback at `texture_turn.go:491` and called
  `lifecycleSourceGraphBatch`, writing roughly 28 `choir.source_ref` /
  `choir.source_entity` rows per revision.
- `strings.Contains(v, "edge:")` also matched ordinary English prose and
  identifiers such as `knowledge:` and `pledge:`, which are not edge tokens.

### Replay and alias-ledger rules that decide the real safety class

- `internal/store/vocab_upcast_deposit.go` rewrites leaves during replay only
  through `ogLeafMigrate` and the alias ledger. The ledger records old→new
  identities only for objects/edges whose canonical ID replay re-derived
  (`ogRekey`): content-hash-suffixed IDs (`sha256-...`) whenever any leaf or
  embedded ref changes; key-suffixed IDs (`key-...`) only for frozen kinds
  with an identity formula in `ogIdentityFormulas` whose identity fields
  migrated.
- `choir.web_capture` is frozen in `vocabmigrate.frozenOGObjectKinds` and is
  absent from `ogIdentityFormulas`. A key-suffixed
  `obj:choir.web_capture:<owner>:key-<hex>` therefore keeps its canonical ID
  in `ogRekey` (or the migration refuses loudly if an identity-shaped leaf
  migrated); it can never enter the alias ledger. Content-hash-suffixed
  capture IDs, kinds with identity formulas, unknown kinds and well-formed
  `edge:<kind>:<suffix>` tokens remain unsafe and fail closed.
- `rewriteLeafRefs` looks up whole-leaf ids and URL-safe token substrings by
  exact ledger key; `planOGMigration`'s seed pass replaces only old alias-id
  substrings in leaves mentioning `obj:`/`edge:`. `knowledge:` / `pledge:`
  have nothing after `edge:`, so they match no edge token and are unchanged.
- Latent unrelated finding: `depositRefTokenEnd` in
  `vocab_upcast_deposit.go:509` accepts only `[A-Za-z0-9_-]` segments, so a
  dotted kind (`choir.web_capture`) is not parsed there for embedded-token
  rewrites; whole-leaf `lookupAlias` and `planOGMigration`'s seed pass still
  resolve old IDs. Not changed in this fix; recorded as residual.

### Other non-turn source-row writers (unchanged here)

Autopaper's Texture turns go through `ApplyTextureTurnWithSourceGraph`. Four
other writers still call `lifecycleSourceGraphBatch` unconditionally and can
write source rows outside the projected path:

- `CommitLifecycleArtifactHeadWithSourceGraph` (`internal/store/lifecycle.go:4575`)
  for lifecycle artifact-head commits (owner-editor / manual path).
- `commitUnboundTextureArtifactHead` (`internal/store/lifecycle.go:4683`) for
  post-terminal unbound artifact head commits.
- `applyLifecycleUpdate` with `includeSourceGraph` (`internal/store/lifecycle.go:4993`)
  for update incorporation with an attached source graph.
- `createRevision` / `CreateRevisionWithSourceGraph` (`internal/store/texture.go:583`)
  for legacy non-lifecycle Texture revisions.

They were intentionally not rewritten in this change; their live share of the
3.83M rows still needs measurement on a sealed copy.

## Belief

The over-broad `obj:`/`edge:` substring rejection in
`textureSourceLeafReplaySafe` disabled the 2026-12-09 projected marker on
Autopaper turn revisions and drove the turn-path share of the 4.33x growth
(the non-turn writers' exact share of the 3.83M rows is not yet measured).
Replacing the substring check with an exact predicate tied to the replay
alias-ledger and `ogRekey` rules lets Autopaper turn revisions stamp the
marker and skip writing source rows, while still refusing genuinely
rewritable legacy `obj:`/`edge:` tokens (including tokens glued onto a
capture id or carrying spaces in their kind) and preserving tape replay
equivalence.

## Remaining error

- Not yet proved on staging: deployed Paper VM row growth after the fix and
  whether existing 3.83M rows need a one-time cleanup (separate task).
- The share of existing rows written by the four non-turn writers above is
  not yet measured.
- The `depositRefTokenEnd` dot-in-kind tokenizer gap remains latent for
  embedded-token alias rewrites; `planOGMigration` substring seeding still
  covers replay equivalence.
- Safety is pinned against today's frozen vocabulary and identity formulas;
  a future rule that renames `choir.web_capture` or adds a formula for it
  must update the safety pin and projection version deliberately.
