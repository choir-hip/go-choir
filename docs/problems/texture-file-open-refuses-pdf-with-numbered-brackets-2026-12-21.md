# `POST /api/texture/files/open` answers HTTP 500 on PDFs containing `[1]` or `Source:` and leaks orphan documents (2026-12-21)

Status: fixed-and-proved (RED fix landed at `dd75ac0e3`, Main CI `50744024136`,
proved live on staging 2026-12-21T07:00Z: `POST /api/texture/files/open` for
`Imported documents/Overnight Campaign Briefing 2026-12-20 2.pdf` returned HTTP
201 `created=true` and HTTP 200 `created=false` on reopen; claim
`20261221T0615Z-pdf-file-open-owner-literal` settled true). Mutation class of this record: green (docs). Recorded
with the fix ([docs/memo-problem-documentation-first.md](../memo-problem-documentation-first.md)).

## Problem

Opening an imported PDF or plain-text file from Files / Imported documents via
`POST /api/texture/files/open` fails with HTTP 500 `failed to create aliased
initial revision` whenever the extracted text contains ordinary bracketed
numbers (`[1]`, `[1] [1]`), `Source:` lines, or `{{source:` markers. Because
`HandleTextureOpenFile` calls `CreateDocument` before `CreateRevision`, every
failed open also leaks an orphan empty Texture document in the object graph
without creating a file alias, so every retry creates another orphan document
and fails again.

## Evidence

- Owner diagnostic report `autoradio-diag-20261221T060255Z.json` (Build 24
  `1.1 (510101)` and Build 23 on owner's iPhone): 16 consecutive HTTP 500
  responses on `POST /api/texture/files/open` (`seq=186, 432, 433, 505, 506,
  531, 532, 538, 539, 542, 543, 552, 556, 558, 618, 620, 643, 644`).
- Guest console log of owner's computer
  `computer-03335285269bdba4f94377e56879f9e6` on Node A
  (`/var/lib/go-choir/vm-state/candidate-fleet-e15cb89f25d963c220319b7b/console.log`)
  recorded the exact failure 16 times while opening
  `Imported documents/Overnight Campaign Briefing 2026-12-20 2.pdf` (whose
  prose mentions the Kobo `[1] [1]` citation fix):
  `texture api: create aliased initial revision: invalid texture revision:
  doc.content.paragraph.content[268] contains legacy unresolved numbered
  citation syntax; use a source_ref node`.
- `The Simplex as Applied Art 2026-12-20.pdf` opened normally from the same
  folder because its prose contained no `[N]` bracket tokens.

## Cause (read from code)

1. `internal/store/texture.go` (`createRevision`) unconditionally calls
   `prepareTextureRevisionV2(rev)` (`ownerInput = false`), ignoring
   `ownerLiteralHead(ctx)`. Unlike `StartLifecycle` and
   `CommitLifecycleArtifactHeadWithSourceGraph` (fixed in
   [prompt-bar-refuses-bracketed-index-as-server-error-2026-10-22.md](prompt-bar-refuses-bracketed-index-as-server-error-2026-10-22.md)),
   non-lifecycle `CreateRevision` had no owner-literal path for plain-text
   user revisions.
2. `internal/textureowner/texture.go` (`HandleTextureOpenFile`) calls
   `h.Store.CreateDocument` before `h.Store.CreateRevision` and passes neither
   `store.WithOwnerLiteralHead` nor a pre-write validation check, and maps
   `store.ErrInvalidTextureRevision` to HTTP 500 instead of HTTP 400.
3. Subsequent plain-text owner edits (`internal/textureowner/revise_edit.go`,
   `createRebasedUserRevision` in `internal/textureowner/texture.go`) on an
   owner-literal document (`store.IsOwnerLiteralRevision(parentRev)`) did not
   propagate `store.WithOwnerLiteralHead`, so editing an opened file with `[1]`
   would also be refused.

## Belief and fix

An owner's imported PDF or file is the owner's literal text, not an agent
forgetting to author `source_ref` nodes.

- Add `prepareTextureRevisionForContext(ctx, rev)` in
  `internal/store/texture_structured_revision.go` so `ownerLiteralHead(ctx) &&
  !strictInitialText(ctx)` uses `prepareOwnerInputTextureRevisionV2(rev)`
  (which still requires `AuthorKind == AuthorUser`, empty `BodyDoc`, empty
  `SourceEntities`, and zero legacy citation/metadata sidecars). Wire both
  `createRevision` (`internal/store/texture.go`) and lifecycle head commits
  (`internal/store/lifecycle.go`) through it, and export
  `store.ValidateCreateRevision(ctx, rev)`.
- In `HandleTextureOpenFile`, pass `ownerTextContext` and set
  `store.WithOwnerLiteralHead` only when `strings.TrimSpace(r.RemoteAddr) != ""`
  (preserving strict validation for in-process callers), validate via
  `store.ValidateCreateRevision` before `ensureTextureOriginalContentItem` and
  `CreateDocument`, and return HTTP 400 on `store.ErrInvalidTextureRevision`.
- In `handleTextureCreateRevision`, `commitOwnerBodyEdit`, and
  `createRebasedUserRevision`, preserve `ownerTextContext` and propagate
  `store.WithOwnerLiteralHead` only for plain-text edits (`len(BodyDoc) == 0`)
  whose parent/head satisfies `store.IsOwnerLiteralRevision`. Structured
  documents (such as agent-authored docs with `source_ref` nodes) remain
  strictly validated so citation projections cannot be flattened into text.

## Remaining error / residual

- Existing orphan empty Texture documents leaked by earlier failed PDF opens
  prior to this fix are not retroactively deleted; they have no file alias and
  do not block opening the file cleanly once this fix deploys.
- `Imported documents` in Autoradio briefly renders `0 documents` while the
  initial `GET /api/files/Imported%20documents` request is in flight (client
  UI loading-state polish, separate from this server fix).
