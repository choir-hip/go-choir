---
id: 20261227T0251Z-desktop-wails-v3-2-go-1-27-5-mac-proof
recorded: 2026-12-27T02:51Z
who: builder (DeepSeek v4.1 Flash via OpenCode)
kind: landing
p: 0.9
settle_by: 2026-12-30T06:00Z
evidence_source: the lead's isolated Mac validation log on the upgraded cmd/desktop commit (cmd/desktop/build.sh test, a clean cmd/desktop/build.sh package/sign, and a signed launch that renders the server page)
status: settled
settled: 2026-12-27T03:14Z
outcome: true
evidence: Lead Mac validation on 6a6f2b41a5 (macOS 27.4 arm64) passed cmd/desktop/build.sh test, packaging and codesign --verify --strict. Binary metadata confirmed Go 1.27.5 and Wails v3.2.0, minos 13.0 and zero /nix/store links. Isolated launch logged bridge injection and HTTP 200 for /__choir_desktop/bridge.js. The WKWebView snapshot showed the signed-out Choir homepage.
brier: 0.01
---
On the lead's isolated Mac validation of the integrated commit on the combined
root, the shared `toolchain go1.27.5` (language floor `go 1.26.2`) builds
`cmd/desktop` against Wails v3.2.0 with the indirect modules tidied against
that root: `go vet` and every `cmd/desktop` test pass, `cmd/desktop/build.sh`
produces an ad-hoc signed `Choir.app` whose binary has no `/nix/store`
linkage, and the app launches and loads a backend document with
`/__choir_desktop/bridge.js` injected rather than crashing before the window.
The local root replacement stays `github.com/yusefmosiah/go-choir => ../..`;
the desktop commits leave root `go.mod`/`go.sum` untouched, and the root pins
(`go 1.26.2`, `toolchain go1.27.5`, `go-json-experiment/json v1.27.2`) come
from the combined candidate. Settled by the lead's recorded Mac run, not by
this author's local unit run.
