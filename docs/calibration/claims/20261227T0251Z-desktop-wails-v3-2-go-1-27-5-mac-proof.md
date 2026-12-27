---
id: 20261227T0251Z-desktop-wails-v3-2-go-1-27-5-mac-proof
recorded: 2026-12-27T02:51Z
who: builder (DeepSeek v4.1 Flash via OpenCode)
kind: landing
p: 0.9
settle_by: 2026-12-30T06:00Z
evidence_source: the lead's isolated Mac validation log on the upgraded cmd/desktop commit (cmd/desktop/build.sh test, a clean cmd/desktop/build.sh package/sign, and a signed launch that renders the server page)
status: open
---
On the lead's isolated Mac validation of the lane commit, Go 1.27.5 builds
`cmd/desktop` against Wails v3.2.0 with the pinned indirect modules: `go vet`
and every `cmd/desktop` test pass, `cmd/desktop/build.sh` produces an ad-hoc
signed `Choir.app` whose binary has no `/nix/store` linkage, and the app
launches and loads a backend document with `/__choir_desktop/bridge.js`
injected rather than crashing before the window. The local root replacement
stays `github.com/yusefmosiah/go-choir => ../..`; the root `go.mod`/`go.sum`
remain untouched by this lane. Settled by the lead's recorded Mac run, not by
this author's local unit run.
