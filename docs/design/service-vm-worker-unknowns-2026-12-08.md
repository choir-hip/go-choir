# The transcription worker's host-free unknowns (W-U1, W-U2, W-U3)

Station W0 of `docs/design/service-vm-worker-slice-2026-12-07.md` (on branch `svc-worker-design`), section 14. Observed 2026-12-08 on the Mac, no host, no Linux build.

## W-U1: does the proxy take a bearer operator key from a guest's tap address?

**Method.** `internal/proxy/worker_unknowns_test.go`: `TestWU1OperatorKeyFromAGuestTapAddressIsServed` sends the worker's six routes with a key holding only `operator:podcasts`, `RemoteAddr` inside `guestident.GuestPools`, once on `HandleAPI` and once behind `guestident.Middleware` (the wrapper every service sits behind). `TestWU1GuestAddressGrantsNothingAndForgedHeadersAreRefused`: no key and a bad key are 401; the relay's identity headers from a guest address are 403 even with a valid key.

**Answer.** Yes, it is served: 200, one backend call per route, wrapped and unwrapped. The guest-identity layer takes no part in `/api/` routes: `guest_authority.go:64-78` (`boundProxyGuest`) is reached only from `/internal/platform` and the guest feed routes. The address is no credential; it neither helps nor hurts. A mutation (a 403 for peers starting `172.` at the head of `HandleAPI`) made both tests fail.

**Changes.** Q1 (run on home): the proxy side costs nothing. What stays is E3, the hairpin drop on home, which is a firewall question and not this one (R7/W1 design, unchanged). W1 must not rely on a guest address to refuse or admit: nothing in the proxy does.

## W-U2: are the worker's four public reads refused to a key without `read:runtime`?

**Method.** `TestWU2PublicReadsDoNotNeedReadRuntime` (same file): `publications/front`, `publications/export`, `podcast-clips`, `podcast-transcript`, with a key holding only `operator:podcasts` and with one holding only `read:base`. K1 (already on main) has `TestPublicPodcastReadsServeAKeyHoldingOnlyThePodcastScope` for front, export, clips, popular.

**Answer.** No. Front, export and clips are public and never ask for a scope: 200 with either key. The transcript read is admitted by `operator:podcasts` (`podcastWorkerKeyRoutes`) and refused (403) to a key with only `read:base`.

**Changes.** K1 needs no client change; the client keeps sending the one header on every call.

## W-U3: vendor hash under a narrow source, and a stable image

**Method (nix).** `w-u3.nix` below, evaluated with `nix eval --impure --json --expr 'import ./w-u3.nix { repo = <tree>; }'` on a tree made of main plus the `podcast-service` lane's `cmd/podcast-*` and `internal/podcast{exec,worker}` files, in four states (base; one unrelated Go file edited, `internal/proxy/handlers.go`; a docs file edited; a listed file edited, under `internal/podcastmatch`). "wide" is the source as `podcast-service:nix/podcast-worker-packages.nix` writes it (all production files of `internal/`); "narrow" is `go.mod`, `go.sum`, the four commands and the four directories `go list -deps` gives (`internal/podcastexec`, `podcastfp`, `podcastmatch`, `podcastworker`), with `overrideModAttrs = _: { src = wideSrc; }`.

**Method (vendor content).** `go mod vendor` on three trees: the flake's `goServicesSrc` (23 service commands), the wide worker source, the narrow worker source; compared by `diff -r` and file hash.

**Observed.**

| | unrelated Go edit | docs edit | listed-dir edit |
|---|---|---|---|
| narrow `.drv` | differs | same | differs |
| narrow output path | **same** | same | differs |
| wide output path | differs | same | differs |
| vendor output path (both) | same | same | same |

- Narrow with `overrideModAttrs` and wide have the *same* vendor derivation (`goModules.drvPath` equal at base): the vendor step sees the wide source either way.
- `go mod vendor` of the flake's services and of the wide worker source give byte-identical trees (3704 files, `diff -r` clean, identical `modules.txt`). The narrow source alone vendors one file (`modules.txt`): the four commands import no third-party package. So the shared hash is valid only because of the override; without it a narrow build fails the hash check.
- The narrow `.drv` path still moves with an unrelated Go commit, because the vendor derivation (a fixed-output derivation whose *input* is the wide source) is an input of it. Its output path does not move, since a fixed-output derivation's output depends on its hash, not its inputs. The wide build's output path moves (E4 confirmed).

**Changes.** W3 and its failure list: W3-1 must compare the worker's **output path**, never `.drv`. A gate on `.drv` would fail on every Go commit; on output path it holds. The image is a function of output paths, so it is stable. W3 needs the override (D-W9 as written is right) and the listed directories come from `go list -deps` (the gate of W3-2, as written). Not covered: an actual build.

**UNVERIFIED.** No Linux builder was used: that the narrow build compiles and that the vendor FOD builds under the shared hash is inferred from identical `go mod vendor` output and an identical vendor derivation, not seen. W3's first build on a builder settles it.

## `w-u3.nix`

```nix
# W-U3: does overrideModAttrs keep the shared vendor hash valid under a narrow
# build source, and is the worker's derivation then stable across an unrelated
# Go commit? Evaluates, for the tree at `repo`, the worker built two ways.
{ repo }:
let
  lock = builtins.fromJSON (builtins.readFile (repo + "/flake.lock"));
  pkgs = import (builtins.fetchTree lock.nodes.nixpkgs.locked) { system = "x86_64-linux"; };
  lib = pkgs.lib;
  # flake.nix's choirGoRelease and mkChoirGo, verbatim.
  choirGoRelease = { version = "1.26.10"; hash = "sha256-/WPog7ovK/ypPBZGsx6+9j4rHk0rMXyXidl2po2B828="; };
  choirGo =
    if lib.versionAtLeast pkgs.go_1_26.version choirGoRelease.version then pkgs.go_1_26
    else pkgs.go_1_26.overrideAttrs (_: {
      inherit (choirGoRelease) version;
      src = pkgs.fetchurl { url = "https://go.dev/dl/go${choirGoRelease.version}.src.tar.gz"; inherit (choirGoRelease) hash; };
    });
  flakeText = builtins.readFile (repo + "/flake.nix");
  vendorHash = builtins.head (builtins.match ''.*commonGoArgs = \{[[:space:]]*vendorHash = "(sha256-[A-Za-z0-9+/=]+)";.*'' flakeText);
  rootStr = toString repo;
  rel = path: lib.removePrefix (rootStr + "/") (toString path);
  workerCmds = [ "cmd/podcast-worker" "cmd/podcast-feeds" "cmd/podcast-decode" "cmd/podcast-spoolcheck" ];
  narrowDirs = [ "internal/podcastexec" "internal/podcastfp" "internal/podcastmatch" "internal/podcastworker" ];
  under = dirs: r: lib.any (d: r == d || lib.hasPrefix (d + "/") r) dirs;
  mkSrc = internalFilter: lib.cleanSourceWith {
    src = repo;
    filter = path: type:
      let r = rel path; prod = !(lib.hasSuffix "_test.go" path); inCmd = under workerCmds r; in
      (type == "directory" && (toString path == rootStr || r == "cmd" || inCmd || r == "internal" || internalFilter r)) ||
      r == "go.mod" || r == "go.sum" ||
      (type != "directory" && inCmd && prod) ||
      (type != "directory" && lib.hasPrefix "internal/" r && prod && internalFilter r);
  };
  wideSrc = mkSrc (r: lib.hasPrefix "internal/" r);
  narrowSrc = mkSrc (r: under narrowDirs r);
  build = go: attrs: (pkgs.buildGoModule.override { inherit go; }) ({
    pname = "podcast-worker"; version = "0-unstable"; inherit vendorHash;
    subPackages = workerCmds; env.CGO_ENABLED = "0"; doCheck = false;
  } // attrs);
  wide = build choirGo { src = wideSrc; };
  narrow = build choirGo { src = narrowSrc; overrideModAttrs = _: { src = wideSrc; }; };
  show = w: { drv = w.drvPath; out = w.outPath; vendorDrv = w.goModules.drvPath; vendorOut = w.goModules.outPath; };
in { wide = show wide; narrow = show narrow; }
```
