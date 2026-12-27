# Go toolchain 1.26.10 and go-json-experiment/json pre-1.27 pins are behind upstream (2026-12-27)

Status: documented; isolated local upgrade commit prepared, not pushed, not deployed.
Class: orange (dependency/toolchain versions change every Choir Go binary's runtime).

## Problem

On base `e3d2065996`, every Choir-owned Go build is pinned to Go 1.26.10 while
the current Go stable release line is 1.27.5:

- `flake.nix` `choirGoRelease` and `nix/services/lib/choir-go.nix`: `1.26.10`,
  overriding the locked nixpkgs `go_1_26` recipe (1.26.8).
- `go.mod`: `go 1.26.2`, `toolchain go1.26.10` (language floor 1.26.2).
- `.github/workflows/ci.yml`: four explicit `go-version: '1.26.10'` pins.
- `go.mod` requires `github.com/go-json-experiment/json` at the pre-1.27
  pseudo-version `v0.0.0-20260213210345-44df1a37e875` (indirect, through
  chromedp); `cmd/desktop/go.sum` still lists an older pseudo-version
  `v0.0.0-20251027170946-4849db3c2f7e`.

The repository's Go 1.27 notes already require one cleanup after the
toolchain moves: `scripts/fuzz-broker-protocol.sh` carries the pre-1.27
`deadline_race_only` workaround for go.dev/issue/75804, with the instruction
"Remove it when go.mod's toolchain is 1.27 or newer."

Upstream facts verified 2026-12-27:

- `https://go.dev/dl/?mode=json`: go1.27.5 is current, source archive
  `go1.27.5.src.tar.gz` SHA-256
  `72b8bac669666b1a72706f0703babf8936f316183afd4cdc479adb2a59b34779`
  (Nix SRI `sha256-cri6xmlmaxpycG8HA7q/iTbzFhg6/UzcR5rbKlmzR3k=`); the 1.26
  line is at go1.26.12.
- `https://go.dev/doc/go1.27`: generic methods; `encoding/json/v2` and
  `encoding/json/jsontext` new, with `encoding/json` v1 backed by v2 (exact
  error text may differ); `go test` enables the `stdversion` vet check by
  default; `go mod tidy` merges require blocks only for `go 1.27+`; `gofmt`
  alignment changes for a few files; `compress/flate` output changes;
  `net/http` Response.Body drains unread content up to a limit on Close;
  `asynctimerchan` and several TLS GODEBUG settings are removed permanently;
  `crypto/mldsa`, ML-DSA in x509/TLS, and FIPS module v1.26.0 (in 1.27.5).
- `https://proxy.golang.org/github.com/go-json-experiment/json/@v/v1.27.2.info`,
  `.mod`, `@latest`: v1.27.2 published 2026-11-07T00:08:11Z at commit
  `80f111315733828cb0b56b691d27079ee9adc84b`, `go 1.26` directive (so the
  repository's `go 1.26.2` language floor can stay), module sum
  `h1:rZIyqYh+Qq+nEa+Y5iwohr8h7G/MfLJqu2CD4/ZONqM=`, go.mod sum
  `h1:tphK2c80bpPhMOI4v6bIc2xWywPfbqi1Z06+RcrMkDg=`.
- Locked nixpkgs `fe13242281a67641c0102cdb1087f0ebe586c7df` has a
  `pkgs/development/compilers/go/1.27.nix` recipe (attribute `go_1_27`,
  version 1.27.2, hash `sha256-A0ldorpkiU1A9cSZLklFT6eLUGkGBP+Stq//UIG3bmI=`,
  built with `bootstrap124.nix` for `GOROOT_BOOTSTRAP`). Upstream
  `NixOS/nixpkgs` `nixos-unstable` at
  `cdaea047fcab9e534ffff5011e32872ec500665d` (2026-12-24) has Go 1.27.5 with
  hash `sha256-cri6xmlmaxpycG8HA7q/iTbzFhg6/UzcR5rbKlmzR3k=` and the same
  bootstrap124 (`generic.nix`); the hash equals the go.dev source hash above.

## Failure list (written before implementation; expected red on base)

Preregistered claim: `20261227T0244Z-go-1-27-5-and-go-json-v1-27-2`.

- F1: `flake.nix` `choirGoRelease` is `1.27.5` with the verified upstream
  source hash, `mkChoirGo` uses the `go_1_27` recipe, and `choirGo.version`
  evaluates to `1.27.5`.
- F2: `nix/services/lib/choir-go.nix` is byte-for-textual equal (comments and
  whitespace apart) to flake.nix's release and function; its selftest in
  `scripts/check-service-worker-image-inputs` covers `go_1_27`, and that
  check now also refuses a module `toolchain` or CI `go-version` pin that
  disagrees with flake.nix.
- F3: `go.mod` has `toolchain go1.27.5`, keeps `go 1.26.2`, and requires
  `github.com/go-json-experiment/json v1.27.2` with its sums in `go.sum`;
  `cmd/desktop/go.mod` keeps its `go 1.26.2` language floor and uses the same
  toolchain (after the later Wails v3.2.0 desktop integration tidied against
  the combined root, desktop `go.sum` no longer carries the go-json sum); no
  other dependency is upgraded by this commit.
- F4: every explicit CI Go pin in `.github/workflows/ci.yml` is `1.27.5`;
  `setup-go-build-cache` still reads `go.mod`.
- F5: `commonGoArgs.vendorHash` in `flake.nix` matches the new module set,
  computed by `scripts/cutover/vendor-hash.sh` with the flake's own source
  filter (the method reproduced the base hash exactly before the change); the
  service images (`nix/services/lib/choir-go.nix`, podcast worker and builder)
  read the same recipe and vendor hash.
- F6: dev shells, host, guest tool layer and CI all resolve the same compiler
  through flake.nix's `mkChoirGo`/`choirGo`; `nix/node-b.nix` and
  `nix/autoputer-vm.nix`/`nix/guest-tools.nix` need no second pin.
- F7: `scripts/fuzz-broker-protocol.sh` drops the pre-1.27 deadline-race
  workaround and still runs every fuzz target with a failing exit status.
- F8: lightweight gates pass; no fabricated `Security-Effect-Reviewed-By`
  trailer is written. The real review for the `.github/workflows/ci.yml` gate
  change was completed by DeepSeek in review 1.

## Red surfaces

No red-class source decision is edited: no canonical Texture write, tape,
checkpoint/route projection, auth/session code, vmctl/gateway provider call,
run acceptance, deploy routing or schema change. The orange dependency change
does rebuild every Go service and guest binary on deploy, including those
that enforce red surfaces (auth, vmctl, gateway, corpusd, maild, checkpointd,
receipt signer, capsule broker, updater, guest commands), so the proof plan
below runs the whole Go suite in lane CI and the Nix evaluation gates.
`.github/workflows/ci.yml` is a protected gate file (guest-security-epoch
rule 6): the commit carries `Security-Effect: gate change; ...` and needs a
real independent non-author review trailer before landing. DeepSeek review 1 approved the gate change. Commit fb5589d72e carries the receipt. No path in
`nix/guest-security-surfaces.txt` is touched. `flake.nix`, `go.mod`,
`go.sum` and `nix/` are on the guest floor/content digest, so the guest floor
digest moves with the Go 1.27.5 recipe and older release-bound snapshots
refuse at wake without raising `security_epoch`.

## Rollback

Revert the single local commit. That restores Go 1.26.10 in flake.nix, the
service-image copy, go.mod's toolchain, the four CI pins, the 1.26.10
`vendorHash`, the pre-1.27 fuzz workaround, and the old go-json pseudo-version
with its sums. The next deploy rebuilds every Go service and guest image on
1.26.10; no data, schema, key or host state is migrated. Reverting this commit
also reverts the docs/problem/change/claim files; the claim remains open or
settles against the reverted CI state as recorded.

## Belief and remaining error

The pins, source hash and module sums are checked against primary upstream
sources; the Nix recipe is the locked nixpkgs `go_1_27` recipe with only
version and hash overridden, matching upstream 1.27.5's hash, and the locked
recipe's bootstrap is `bootstrap124.nix` (1.24.13) as upstream. Not yet proved:
a Nix build of the compiled Go toolchain and services on Linux (forbidden
locally by the task's no-heavy-build/no-mobile-build rule), the full Go test
suite under 1.27.5 (lane CI is the first run), and staging deploy/live Paper
health after landing. Risks to watch in lane CI: `encoding/json` v1 error-text
or strictness changes, new `stdversion`/printf vet findings, `compress/flate`
golden bytes, `net/http` body draining, and yaegi behavior on 1.27.5.
