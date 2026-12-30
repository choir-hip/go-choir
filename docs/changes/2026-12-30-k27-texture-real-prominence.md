---
date: 2026-12-30
title: Remove synthetic 0.5 prominence default ladder and pin revision-exact Texture prominence
class: orange
---

What: Stopped `wmBuildProminenceItems` / `wmRecordTextureProminence` in
`internal/agentcore/wm_bundle.go` from fabricating a synthetic 4-horizon `0.5`
(`ProminenceValueDefault`) ladder when a Texture write omits
`prominence_horizons`; updated `internal/worldmachine/prominence.go` to exclude
historical `ProminenceValueDefault` events while preserving genuine
writer-declared `0.5` forecasts (`ProminenceValueDeclared`); added
`StoryRevisionProminenceScore` (`internal/worldmachine/prominence.go` and
`internal/agentcore/wm_prominence_story.go`) and wired
`internal/textureowner/texture.go` (`storyProminence`) to query prominence
strictly for the published revision so newer revisions omitting declarations
never silently inherit older revision scores; bumped
`internal/textureprompts/texture.yaml` to v13 and updated the `choir.Write`
example in `internal/yaegikernel/surface.go` so Texture explicitly passes
calibrated 4-horizon `prominence_horizons` (1, 24, 168, 720h) on every story
write.

Why: Live Paper showed 100% of stories pinned at identical synthetic `0.5`
prominence because Texture writes omitted `prominence_horizons` and the host
silently synthesized a flat `0.5` default ladder. Removing the synthetic
default ensures only real model-authored multi-horizon forecasts enter
world-machine prominence scoring and front-page publication metadata.

Replaced: Synthetic 4-horizon `0.5` default ladder generation in
`wmBuildProminenceItems` and doc-wide `StoryProminenceScore` fallback in
`textureowner.Handler.storyProminence`.

Proof: Local uncached Go 1.26.10 tests pass across `internal/worldmachine`,
`internal/textureowner`, `internal/textureprompts`, `internal/yaegikernel`,
and `internal/agentcore` (`TestWMProminence*`, `TestWMLive*`, `TestWMBundle*`).
Full Linux CI queued on `lane/k27-texture-real-prominence`; staging deploy and
live Paper non-0.5 prominence proof pending.

Undo: `git revert <sha>`. No SQL schema DDL or wire-format changes; older
binaries resume prior behavior cleanly.
