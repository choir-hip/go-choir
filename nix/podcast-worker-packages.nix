# The packages of the podcast worker (cmd/podcast-worker): the speech
# recogniser it runs, tstt's CLI, and the worker itself. Plain
# functions of a package set and the Go toolchain, so that the module
# (nix/podcast-worker.nix) and a build by hand (nix/podcast-worker-build.nix)
# use the same text. Read by nix/podcast-worker.nix, which a service VM's guest
# configuration imports (no host does; no computer's guest image does).
#
# Built on Node B on 2026-12-06: the Go binaries of lane commit 6748f8136
# (podcast-worker, podcast-feeds, podcast-decode). The tstt derivation has not
# been built on a Linux machine by hand; the lane's CI run builds it.
#
# vendorHash: pass it in (the flake's specialArgs is the clean way, and needs a
# flake.nix edit that refreshes every computer, so it is not done). Without it
# the hash is read from flake.nix by vendorHashFrom, which stops evaluation
# with a message unless there is exactly one definition, in commonGoArgs.
#
# sourceDirs (station W3, design D-W9): null, the default, builds from every production file of
# internal/ (a host that imports the module, if one ever did). A list of repository-relative
# directories builds from go.mod, go.sum, the worker's commands and exactly those directories, so
# that an unrelated Go commit does not move the worker's output path (and so a service image's id).
# The vendor derivation keeps the wide source (overrideModAttrs), so the shared vendorHash holds.
# The module does not pass it (nix/podcast-worker.nix is not edited by the image station): a
# service image gives it as the package set's `choirPodcastWorkerSourceDirs` (an overlay in
# nix/services/podcast-worker.nix), and scripts/check-service-worker-image-inputs compares the list
# with `go list -deps`.
{ pkgs, choirGo, repoRoot ? ../., vendorHash ? null, sourceDirs ? (pkgs.choirPodcastWorkerSourceDirs or null) }:
let
  inherit (pkgs) lib;

  # tstt (github.com/spelabs-ai/tstt, MIT; docs/reference/tstt.md) at the commit the
  # benchmark ran (v0.2.0's successor, db11cbe), plus one patch, the word
  # timestamps (`--json`: {"text", "words":[{"w","start","end"}]}), which is the
  # fork branch word-timestamps' one commit 074c78b over that commit (the owner
  # sends it upstream; nix/services/patches/tstt-word-timestamps.patch is its diff).
  # It lives under nix/services/ on purpose: that directory is already left out of
  # the guest content digest, the guest fileset (nix/guest-content-paths.txt) and
  # the classifier's refresh paths, so a change to the patch refreshes no computer.
  # (A file under nix/ elsewhere moves a guest image's content_digest, proved by
  # scripts/test-guest-digest-closure-eval.sh.)
  #
  # The build is portable: it is made on one machine and run on another, and
  # there is no -march flag. tstt's Makefile compiles src/kernels.c once for the
  # baseline x86-64, once with -mavx2 -mfma and once with -mavxvnni, and
  # src/dispatch.c picks a table from the CPU's features at load, so an old CPU
  # runs the baseline kernels (slower, not an illegal instruction) and Node A's
  # Xeon E-2236 (AVX2, no AVX-512, no AVX-VNNI) runs the AVX2 one. `-O3` and
  # `-std=c99` are the Makefile's own; CC is gcc as in the benchmark. The tarball
  # has no .git, so the version string is given.
  tsttRev = "db11cbe26a9dab8fa2aa15af8bd40fcccc312a0c";
  tstt = pkgs.stdenv.mkDerivation {
    pname = "tstt";
    version = "0.2.0-word-timestamps";
    src = pkgs.fetchFromGitHub {
      owner = "spelabs-ai";
      repo = "tstt";
      rev = tsttRev;
      hash = "sha256-zCPaABlJSUtqqplfOTIoa3k53e5JNygsDiEdsCcLknU=";
    };
    patches = [ ./services/patches/tstt-word-timestamps.patch ];
    enableParallelBuilding = true;
    makeFlags = [ "CC=${pkgs.stdenv.cc.targetPrefix}cc" "VERSION=v0.2.0-word-timestamps" ];
    buildFlags = [ "build/tstt" ];
    installPhase = ''
      runHook preInstall
      install -Dm755 build/tstt $out/bin/tstt
      runHook postInstall
    '';
    meta = {
      description = "tstt speech recogniser CLI (CPU, x86-64 with runtime kernel dispatch)";
      license = lib.licenses.mit;
      mainProgram = "tstt";
    };
  };

  # The worker. It is not one of the flake's Go service packages and the flake
  # is not edited for it, so it is built here with the repo's own Go
  # (choirGo, passed in) and the repo's own vendor hash, read from flake.nix
  # (commonGoArgs.vendorHash) so that there is no second copy to forget. The
  # source set is what goServicesSrc is, with cmd/podcast-worker instead of the
  # service commands: go.mod, go.sum, that command and every production file of
  # internal/. What the vendor derivation depends on: nixpkgs' buildGoModule
  # runs `go mod vendor` on the source with go.mod and go.sum, so the output is
  # the modules go.mod requires (modules.txt) plus the packages that the
  # non-test packages of the source import. The worker's set is a subset of
  # the services' as long as every external package a service command imports
  # is also imported by something under internal/ or by this command; that is
  # checked by scripts/test-podcast-worker-eval.py (P9), and a mismatch would
  # fail the Node B build step (before any switch) with the right hash printed.
  # Built on Node B from commit d2f4dd6f9 with the shared hash: exit 0.
  # The one definition: commonGoArgs' first attribute in flake.nix. The text
  # must hold exactly one `vendorHash = "sha256-..."` assignment and it must
  # follow `commonGoArgs = {` directly; anything else (none, two, another
  # place, the attribute moved) stops evaluation with a message that says what
  # to do, instead of building with a wrong hash. A comment that mentions the
  # word is not an assignment.
  vendorHashFrom = text:
    let
      assignments = builtins.filter builtins.isList
        (builtins.split ''vendorHash = "(sha256-[A-Za-z0-9+/=]+)";'' text);
      anchored = builtins.match ''.*commonGoArgs = \{[[:space:]]*vendorHash = "(sha256-[A-Za-z0-9+/=]+)";.*'' text;
    in
    if builtins.length assignments != 1
    then throw "nix/podcast-worker-packages.nix: flake.nix must hold exactly one vendorHash assignment, found ${toString (builtins.length assignments)}; point vendorHashFrom at the new definition (or pass vendorHash in specialArgs)"
    else if anchored == null
    then throw "nix/podcast-worker-packages.nix: the one vendorHash in flake.nix is no longer the first attribute of commonGoArgs; update vendorHashFrom"
    else builtins.head anchored;
  vendorHashUsed = if vendorHash != null then vendorHash else vendorHashFrom (builtins.readFile (repoRoot + "/flake.nix"));
  rootStr = toString repoRoot;
  rel = path: lib.removePrefix (rootStr + "/") (toString path);
  # podcast-spoolcheck is the host proof's feeds-side helper (the podcast worker host proof script (scripts/proofs)); nothing runs it as a service
  workerCmds = [ "cmd/podcast-worker" "cmd/podcast-feeds" "cmd/podcast-decode" "cmd/podcast-spoolcheck" ];
  under = dirs: r: lib.any (d: r == d || lib.hasPrefix (d + "/") r) dirs;
  mkSrc = internalFilter: lib.cleanSourceWith {
    src = repoRoot;
    filter = path: type:
      let
        r = rel path;
        isProductionFile = !(lib.hasSuffix "_test.go" path);
        inCmd = lib.any (c: r == c || lib.hasPrefix (c + "/") r) workerCmds;
      in
      (type == "directory" && (toString path == rootStr || r == "cmd" || inCmd || r == "internal" || internalFilter r)) ||
      r == "go.mod" || r == "go.sum" ||
      (type != "directory" && inCmd && isProductionFile) ||
      (type != "directory" && lib.hasPrefix "internal/" r && isProductionFile && internalFilter r);
  };
  workerSrc = mkSrc (r: lib.hasPrefix "internal/" r);
  narrowSrc = mkSrc (under (if sourceDirs == null then [ ] else sourceDirs));
  worker = (pkgs.buildGoModule.override { go = choirGo; }) ({
    pname = "podcast-worker";
    version = "0-unstable";
    src = if sourceDirs == null then workerSrc else narrowSrc;
    vendorHash = vendorHashUsed;
    subPackages = workerCmds;
    env.CGO_ENABLED = "0";
    doCheck = false; # tests run in CI
    meta.mainProgram = "podcast-worker";
  } // lib.optionalAttrs (sourceDirs != null) {
    # the vendor step sees the wide source whatever the build sees (design W-U3)
    overrideModAttrs = _: { src = workerSrc; };
  });
in
{ inherit tstt worker vendorHashFrom tsttRev; vendorHash = vendorHashUsed; }
