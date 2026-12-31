{
  lib,
  fetchurl,
  rustPlatform,
  python3,
  evaluatorSrc ? ../internal/deskprogram/evaluator/main.rs,
}:

let
  # Pinned Exact 3 commit for the host desk evaluator (kept beside hash and
  # desk-evaluator.Cargo.lock so host Nix evaluation does not depend on mobile/).
  rev = "f8b8fc9bf6c00d2e971b358615c5aef7e4431920";
  manifest = ../internal/deskprogram/evaluator/Cargo.toml.in;
  # On a pin change, seed this standalone crate with Exact's root Cargo.lock,
  # then run cargo metadata to retain only the evaluator's dependency graph.
  lockFile = ./desk-evaluator.Cargo.lock;
in
rustPlatform.buildRustPackage {
  pname = "choir-rank";
  version = "0.1.0-unstable-${builtins.substring 0 10 rev}";

  src = fetchurl {
    url = "https://codeload.github.com/expo/exact/tar.gz/${rev}";
    hash = "sha256-MIoceTC3Bib7nqMO02f7au4rLBWWuDP73Qu3/gVgd4M=";
  };

  # Keep the binary outside Exact's workspace. Its path dependencies still
  # inherit upstream workspace settings, without building the other members.
  sourceRoot = "source";
  unpackPhase = ''
    runHook preUnpack
    mkdir -p source/{exact,src}
    tar -xzf "$src" --strip-components=1 -C source/exact
    substitute ${manifest} source/Cargo.toml --replace-fail '@EXACT@' exact
    cp ${evaluatorSrc} source/src/main.rs
    cp ${lockFile} source/Cargo.lock
    runHook postUnpack
  '';

  cargoLock = { inherit lockFile; };
  cargoBuildFlags = [ "--locked" ];
  cargoTestFlags = [ "--locked" ];

  # stdenv runs cd "$sourceRoot" after unpackPhase, including custom ones.
  # Run the installed binary against the actual release contract.
  doInstallCheck = true;
  installCheckPhase = ''
    runHook preInstallCheck
    ${python3}/bin/python3 - "$out/bin/choir-rank" ${../internal/deskprogram/desk.contract} <<'PYTHON'
import json, subprocess, sys
rows = [dict(publication=f"p{i:03d}", revision="r", beat="world",
             rank=i%30+1, prominence=.8, weight=1, allowed=True)
        for i in range(300)]
surface = dict(rows=rows, cutoff=1, clock=2, fingerprint="input", lead="", until=0)
with open(sys.argv[2]) as source:
    payload = json.dumps([source.read(), json.dumps(surface)])
result = json.loads(subprocess.check_output([sys.argv[1]], input=payload, text=True))
assert result["observed"] == 1 and result["digest"] == "input"
assert len(set(result["ids"])) == 300 and result["slots"] == result["ids"][:30]
PYTHON
    runHook postInstallCheck
  '';

  meta = {
    mainProgram = "choir-rank";
    platforms = lib.platforms.linux;
  };
}
