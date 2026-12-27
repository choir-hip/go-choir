# Patch Watch reports vulnerability status, not latest stable Go or available module updates (2026-12-27)

Standing: governing | kind: exists | settled-by: a Patch Watch workflow run on main whose step summary reports the latest stable Go toolchain and the available module updates for the repository root and cmd/desktop, with incomplete checks named instead of read as zero updates

## Problem

Patch Watch (`.github/workflows/patch-watch.yml`) compares declared kernel,
Firecracker, Go and npm versions against vulnerability feeds and prints the
declared production Go version, but it does not report whether that Go
toolchain is the latest stable release or whether `go.mod` files have newer
available module versions. Routine version tracking therefore depended on a
person noticing a release. The owner approved routine tracking of the latest
stable Go toolchain and dependency versions, kept distinct from vulnerability
status and without automatic upgrades or weaker gates.

## Evidence

- **The workflow's report sections, before this change.** Patch Watch writes
  four report areas: declared kernel and KEV state, Firecracker releases and
  advisories, `govulncheck` reachable findings for the declared production Go,
  and `npm audit` runtime advisories (`.github/workflows/patch-watch.yml`).
  The evaluated Go version only labels the vulnerability section; no step
  fetches Go's stable release list or runs a module update query.
- **The declared Go version is already behind.** `flake.nix` `choirGoRelease`
  declares production Go `1.26.10`; `go.dev/dl/?mode=json` on 2026-12-27
  reported latest stable `go1.27.5` (and `go1.26.12` as the previous stable
  line). This is version lag, not a vulnerability finding.
- **Available module updates exist in both Go modules.** `go list -m -u -json
  all` read-only on this checkout on 2026-12-27 reported updates for 71
  modules in the root module (16 direct) and 117 in `cmd/desktop` including
  the local replace pseudo-version; excluding the local `replace ../..` module
  leaves 116 update records there (1 direct, Wails v3 beta to v3.2.0; 115
  indirect).
- **The source contracts were read before wiring them.** `go.dev/dl/?mode=json`
  returns a JSON array of releases with `version` and `stable` fields, newest
  stable lines first; `go list -m -u -json all` emits a stream of JSON Module
  objects (not one array), with an `Update` object only when a newer version is
  available. A module replaced by a local path (`../..`) still prints an
  `Update` to an upstream pseudo-version, which is not an upgrade target for
  this checkout.

## Belief

Patch Watch is the right report-only owner: it already runs daily with read
access, publishes its report to the workflow step summary, and opens
`patch-sla` issues for security findings. Adding a report-only availability
section there keeps vulnerability alerts unchanged, makes version lag visible,
and avoids auto-upgrades that would bypass the toolchain and dependency
review. `cmd/desktop` is a separate Go module and must be included when its
`go.mod` is present; it is a local Mac app, not deployed by CI.

## Remaining error

No scheduled or dispatched Patch Watch run on main has been observed with the
new section yet; local fixture tests and lightweight local source-contract
checks are the proof until a run on main. The report depends on go.dev and
the module proxy being reachable; those failures must be shown as explicit
incomplete errors and must not read as "no updates". The Go toolchain lag is
reported but not upgraded here; upgrading `flake.nix`, `go.mod` toolchain and
CI pins remains a separate reviewed change. `cmd/desktop` upgrades still need
a Mac build and launch check outside Linux CI.

### Landing runner compatibility

At 004b6bddc9 the fixture passed directly but failed Bash syntax checking at
line 17. The landing runner invokes every GitHub test with Bash. Keep Python
fixtures behind a Bash entry point and exercise that invocation in gates.
The complete fallback landing suite remains unverified.

### Fixture side effects

On a clean archive of 86c2ab8015, the CI glob passed because Bash parses
only its first argument as a script. After the fixture imported the version
reporter, the new __pycache__ directory sorted first under C collation and
the same command exited 126. This reproduced locally across commands.
The plan job does not itself run this fixture. Prevent bytecode writes in
the wrapper. The existing glob still provides incomplete syntax coverage.
