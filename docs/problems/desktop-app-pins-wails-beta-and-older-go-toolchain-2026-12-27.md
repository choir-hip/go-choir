# The desktop app pins a Wails pre-release and an older Go toolchain (2026-12-27)

Standing: governing | kind: exists | settled-by: an isolated Mac validation of the upgraded `cmd/desktop` module on the lane commit (`build.sh test`, a clean signed `build.sh`, and a launch that renders the server surface)

## Problem

At base `e3d2065996`, `cmd/desktop` is a standalone Go module pinned to
`github.com/wailsapp/wails/v3 v3.0.0-beta.26` (released 2026-09-25) and
`go 1.26.2`. Its README still requires "Go 1.25+" and describes Wails v3 as a
pre-release line on weekly betas. The module is not built by Node B deploy or
guest CI, so the normal vulnerability and update gates did not force it onto
the stable Wails release or the latest stable Go patch. The desktop client
therefore misses upstream fixes and security repairs and its documented
toolchain requirement does not match any of its own pins.

## Evidence (read 2026-12-27)

- `cmd/desktop/go.mod`: `go 1.26.2`, `github.com/wailsapp/wails/v3 v3.0.0-beta.26`,
  indirect `github.com/klauspost/compress v1.18.7`, `github.com/adrg/xdg v0.5.3`,
  `github.com/mattn/go-colorable v0.1.14` (and its `go.sum` still carries
  `github.com/go-json-experiment/json` from the beta graph). The local root
  replacement is `replace github.com/yusefmosiah/go-choir => ../..`.
- `cmd/desktop/README.md`: the requirements line says Go 1.25+; the Wails
  version section names `v3.0.0-beta.26 (2026-09-25)` and weekly betas.
- `cmd/desktop/build.sh`: no Go or Wails literal; it uses `go` from PATH and
  pins `min_macos="12.0"` in `MACOSX_DEPLOYMENT_TARGET`, cgo and external
  linker flags. `build/config.yml` (`minimum_version: "12.0"`) and
  `build/darwin/Info.plist` (`LSMinimumSystemVersion` 12.0) agree with it.

  **Go 1.27 raises the floor (found while implementing this upgrade).**
  Go 1.27 release notes: "Go 1.27 requires macOS 13 Ventura or later; support
  for previous versions has been discontinued" (Go 1.26 was the last release
  on macOS 12); the 1.27 linker defaults to macOS 13.0 and a 12.0 target
  produced `object file ... was built for newer 'macOS' version (13.0) than
  being linked (12.0)` in a local test link. Wails v3.2.0's installation doc
  still says its generated build tasks target macOS 12.0. Moving the shared
  toolchain to Go 1.27.5 (language floor kept at `go 1.26.2`) therefore moves
  `build.sh`'s `min_macos`, `build/config.yml`, `build/darwin/Info.plist` and
  the README requirement from 12.0/macOS 12+ to 13.0/macOS 13+ together.
- Upstream primary sources: GitHub release `v3.2.0` was published
  2026-12-23T20:25:10Z, is not a prerelease, and is the highest stable tag
  (`git ls-remote --tags`; `go list -m -versions github.com/wailsapp/wails/v3`
  also lists `v3.2.0`); the highest tag overall is
  `v3.3.0-nightly.20261226`, a pre-release. Wails' release policy selects
  `@latest` from stable releases and pins exact tags; its tag object points at
  upstream commit `4dadd11894d3d9e8f865f5aa26a73a785c938175`. The v3.2.0
  release notes include the updater redirect credential fix (#6715), the
  macOS 26 blank/stale WKWebView painting fix (#6758), large-event loss fix
  (#6766), and runtime panic rejection (#6716). Its `go.mod` declares
  `go 1.26.0`, `toolchain go1.26.10`, and requires `github.com/ebitengine/purego
  v0.11.3`, `golang.org/x/sys v0.48.0`, `golang.org/x/term v0.46.0`, and
  `modernc.org/sqlite v1.44.3` (the last is overridden by the combined root
  graph's v1.64.0).
- Local toolchain: `go version go1.27.5 darwin/arm64`; the go.dev stable JSON
  reported `go1.27.5` (Patch Watch change
  `docs/changes/2026-12-27-patch-watch-go-and-module-updates.md`, commit
  `399b2a221f`, read-only run also named Wails `v3.0.0-beta.26 -> v3.2.0` and
  116 available updates in `cmd/desktop` without editing module files).
- The root module's `go.mod` at base (`go 1.26.2`, `toolchain go1.26.10`, and
  the `github.com/go-json-experiment/json` indirect) is upgraded by separate
  lanes and is not part of the pre-integration desktop module change.

**Integrated state on the combined tree (2026-12-27).** The combined root
(`d5a487adf1`, `docs/changes/2026-12-27-combined-go-upgrade-candidate.md`)
carries `go 1.26.2` / `toolchain go1.27.5` and
`github.com/go-json-experiment/json v1.27.2`. Integrating the desktop changes
on top crosses `cmd/desktop` to Wails stable `v3.2.0` while retaining the same
shared `go 1.26.2` language floor and explicit `toolchain go1.27.5`, which
`scripts/check-service-worker-image-inputs` requires to equal flake.nix's
`choirGoRelease`. Tidy against the combined root resolves the desktop
indirects to the root MVS selections (`compress` v1.21.0, `x/term` v0.49.0,
`purego` v0.11.3, `sqlite` v1.64.0, `pgx` v5.14.1 and the rest), omits the
beta-only `adrg/xdg`, `mattn/go-colorable` and `go-json-experiment/json`
requirements, and keeps the macOS 13 deployment pins. The pin tests now test
that shared module pin, the exact Wails v3.2.0 tag and local replace, and
presence of the Wails dependency module paths rather than incidental
transitive versions that valid future upgrades may raise.

## Belief

The Wails API used by the desktop app (`application.New`, `Options`, `Service`,
`AssetOptions.Handler`, `ApplicationShouldTerminateAfterLastWindowClosed`,
`Window.NewWithOptions`, `WebviewWindowOptions` with `MacWindow`/`MacTitleBar`,
`SystemTray.New`, `NewMenu`, `InvokeAsync`, `OnApplicationEvent`, and
`NativeWindow`) remains available in v3.2.0. Moving `cmd/desktop`'s toolchain
to Go 1.27.5 (language floor `go 1.26.2`), Wails v3.2.0, and the indirect
graph `go mod tidy` resolves against the combined root should need no source
changes; the direct compile and the existing proxy/auth/email tests must
confirm it, while the menu-tray label refresh and the rendered WKWebView still
need a Mac launch check by the lead.

## Remaining error

- No app build, signing or launch is run in this isolated checkout (task rule:
  no heavy builds, no app launch); `cmd/desktop` tests, the `build.sh`
  package/sign path and the live window must be validated on the Mac after
  this change.
- Wails v3.2.0 is still a webview shell; the known WebSocket live-channel gap
  in `cmd/desktop/README.md` is unchanged and is not addressed here.
- Root and desktop now share `go 1.26.2` / `toolchain go1.27.5` on the combined
  tree; a later Go toolchain change must update both modules, flake.nix and
  the pin test together. Desktop tests and `go mod tidy` still need a final
  run in the lead's isolated Mac validation.
