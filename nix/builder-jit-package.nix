# cmd/builder-jit (the builder VM's JIT config minter, docs/design/builder-jit-runner-2026-12-09.md) as a
# package, from a narrow source: go.mod, go.sum, the command and internal/builderjit, so an unrelated Go
# commit does not move its output path. The vendor step sees the wide source, so the repo's one vendor hash
# holds (read from flake.nix by nix/podcast-worker-packages.nix; only that attribute is forced, so nothing of
# the worker is built). The package imports the standard library only (internal/builderjit's own test).
{ pkgs, choirGo, repoRoot ? ../. }:
let
  lib = pkgs.lib;
  vendorHash = (import ./podcast-worker-packages.nix { inherit pkgs choirGo repoRoot; sourceDirs = null; }).vendorHash;
  rootStr = toString repoRoot;
  rel = path: lib.removePrefix (rootStr + "/") (toString path);
  cmdDir = "cmd/builder-jit";
  pkgDir = "internal/builderjit";
  under = d: r: r == d || lib.hasPrefix (d + "/") r;
  mkSrc = internalFilter: lib.cleanSourceWith {
    src = repoRoot;
    filter = path: type:
      let r = rel path; isProduction = !(lib.hasSuffix "_test.go" path);
      in
      (type == "directory" && (toString path == rootStr || r == "cmd" || under cmdDir r || r == "internal" || internalFilter r)) ||
      r == "go.mod" || r == "go.sum" ||
      (type != "directory" && under cmdDir r && isProduction) ||
      (type != "directory" && lib.hasPrefix "internal/" r && isProduction && internalFilter r);
  };
in
(pkgs.buildGoModule.override { go = choirGo; }) {
  pname = "builder-jit";
  version = "0-unstable";
  src = mkSrc (under pkgDir);
  inherit vendorHash;
  subPackages = [ cmdDir ];
  env.CGO_ENABLED = "0";
  doCheck = false; # tests run in CI
  overrideModAttrs = _: { src = mkSrc (r: lib.hasPrefix "internal/" r); };
  meta.mainProgram = "builder-jit";
}
