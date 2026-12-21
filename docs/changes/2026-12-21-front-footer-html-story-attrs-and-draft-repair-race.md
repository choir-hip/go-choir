---
date: 2026-12-21
title: Public front-page Privacy/Terms footer, HTML story-ref data attributes, and distribution draft repair race fix
class: orange
---
What: Added a subtle `Privacy · Terms` footer (`data-autopaper-footer`) to `frontend/src/packages/autopaper/App.svelte`; added additive `data-kind="story|source"` and `data-route="/pub/..."` attributes on `<a class="texture-source-ref">` and `<li id="source-...">` in `internal/platform/export_html.go`; fixed the concurrent `EditDraft` conflict race in `createDistributionDraftFromResolvedSource` (`internal/platform/distribution.go`) by reloading the latest draft via `GetDraft` on `distribution.ErrConflict`; recorded the unified `TextureTarget` / `texture_ref` / `BlockTransclusion` design addendum in `docs/design/textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md`.
Why: Google OAuth verification for project `choir-409623` expects a visible Privacy Policy link on `https://choir.news`; Kobo Newspaper Mode V1 benefits from explicit story-vs-source metadata on HTML export citations without URL heuristics; `TestDistributionTextureStoryDraftRepairsImageWhenReady` flaked ~50% of runs when background `queueDistributionFromPublication` raced `createDraft`'s `EditDraft`.
Proof: `TestRenderPublicationHTMLSourceRefStoryAndSourceDataAttrs` failed before the change and passes after; `TestDistributionTextureStoryDraftRepairsImageWhenReady` passes 10/10 times consecutively with `-race`; frontend build and Choir gates pass locally; Lane CI and staging proof pending.
Replaced: Missing legal links on the public Autopaper sheet, unattributed HTML export source refs, and silent stale-draft return on `EditDraft` `ErrConflict`.
Undo: `git revert` the landing commit.
