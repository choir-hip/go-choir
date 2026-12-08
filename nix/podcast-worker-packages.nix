# The packages of the podcast worker (cmd/podcast-worker): the speech
# recogniser it runs, parakeet.cpp's CLI, and the worker itself. Plain
# functions of a package set and the Go toolchain, so that the module
# (nix/podcast-worker.nix) and a build by hand (nix/podcast-worker-build.nix)
# use the same text. Read by nix/podcast-worker.nix, which a service VM's guest
# configuration imports (no host does; no computer's guest image does).
#
# Built on Node B on 2026-12-06: parakeet.cpp with this derivation's patch step
# and flags, and the three binaries of lane commit 6748f8136 (podcast-worker,
# podcast-feeds, podcast-decode). Not built there yet: podcast-spoolcheck and
# everything after 6748f8136; only evaluated here.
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

  # parakeet.cpp (github.com/mudler/parakeet.cpp, MIT) at master commit 2eac2e7,
  # 2026-10-30: the commit the x86 benchmark ran (docs/evidence/asr-x86-bench-
  # 2026-11-10.md). It carries what the worker's command line needs:
  # `transcribe --model --input --vad --vad-model --threads --timestamps --json`
  # (examples/cli/main.cpp at that commit). The v0.5.0 release does not carry
  # the VAD commands. The source is fetched with submodules (ggml, ced.cpp,
  # voice-detect.cpp); the hash is that of nix-prefetch-git --fetch-submodules.
  parakeetRev = "2eac2e77d9c7ef8899f7a86a46e693ac5ac1a5cd";

  # Which instruction sets are on. The build is portable: it is made on one
  # machine and run on another, so GGML_NATIVE (-march=native) is OFF, and the
  # sets are named instead of left to ggml's default (with NATIVE off ggml's own
  # default turns them on when it is not cross-compiling, and off when it is, so
  # the default is not relied on). On: SSE4.2, AVX, AVX2, FMA, F16C, BMI2 (every
  # x86_64 machine since Haswell, 2013, and the benchmark machine and Node B's
  # Xeon E-2236). Off: AVX-512 (the E-2236 has none), AVX-VNNI. A machine
  # without AVX2 gets an illegal instruction, not a slow run.
  parakeet = pkgs.stdenv.mkDerivation {
    pname = "parakeet-cpp";
    version = "unstable-2026-10-30";
    src = pkgs.fetchFromGitHub {
      owner = "mudler";
      repo = "parakeet.cpp";
      rev = parakeetRev;
      fetchSubmodules = true;
      hash = "sha256-JH0Ga6Yzn8GNzYnsRXhJzG04Yu2OO7xcJEFjwGyFfv0=";
    };
    nativeBuildInputs = [ pkgs.cmake ];
    # Upstream applies third_party/ggml-patches at configure time with `git
    # apply` inside the submodule; a Nix source has no .git, so that step
    # would only warn and apply nothing. Apply them here, in filename order
    # (0001 is the CPU one, a faster sgemm dispatch; 0002 to 0004 are Metal
    # and CUDA and change nothing in a CPU build), then make the configure
    # step a no-op so it cannot fight them.
    postPatch = ''
      shopt -s nullglob
      for p in third_party/ggml-patches/*.patch; do
        echo "applying $p"
        patch -p1 -d third_party/ggml < "$p"
      done
      printf '#!/bin/sh\nexit 0\n' > scripts/apply_ggml_patches.sh
      chmod +x scripts/apply_ggml_patches.sh
    '';
    cmakeFlags = [
      "-DCMAKE_BUILD_TYPE=Release"
      # One static executable: no libggml*.so to find at run time.
      "-DBUILD_SHARED_LIBS=OFF"
      "-DPARAKEET_SHARED=OFF"
      "-DPARAKEET_BUILD_CLI=ON"
      "-DPARAKEET_BUILD_SERVER=OFF"
      "-DPARAKEET_BUILD_TESTS=OFF"
      "-DPARAKEET_WITH_CED=OFF"
      "-DPARAKEET_WITH_VOICEDETECT=OFF"
      "-DPARAKEET_GGML_CUDA=OFF"
      "-DPARAKEET_GGML_METAL=OFF"
      "-DPARAKEET_GGML_VULKAN=OFF"
      "-DPARAKEET_GGML_HIP=OFF"
      "-DGGML_NATIVE=OFF"
      "-DGGML_LLAMAFILE=ON"
      "-DGGML_BLAS=OFF"
    ] ++ lib.optionals pkgs.stdenv.hostPlatform.isx86_64 [
      # x86_64 only: on another architecture these options do not exist and
      # ggml picks its own (NEON). The module checks /proc/cpuinfo for them
      # at start and refuses with a clear line instead of dying on SIGILL.
      "-DGGML_SSE42=ON"
      "-DGGML_AVX=ON"
      "-DGGML_AVX2=ON"
      "-DGGML_FMA=ON"
      "-DGGML_F16C=ON"
      "-DGGML_BMI2=ON"
      "-DGGML_AVX512=OFF"
      "-DGGML_AVX_VNNI=OFF"
    ];
    # upstream installs no CLI; the build tree holds it.
    installPhase = ''
      runHook preInstall
      install -Dm755 examples/cli/parakeet-cli $out/bin/parakeet-cli
      runHook postInstall
    '';
    meta = {
      description = "parakeet.cpp speech recogniser CLI (CPU, portable x86_64)";
      license = lib.licenses.mit;
      mainProgram = "parakeet-cli";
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
{ inherit parakeet worker vendorHashFrom parakeetRev; vendorHash = vendorHashUsed; }
