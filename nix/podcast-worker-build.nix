# Build the podcast worker's packages by hand, without touching flake.nix:
#
#   nix build --impure -f nix/podcast-worker-build.nix parakeet worker
#
# run in a git checkout (the flake is read from it) on x86_64-linux, or pass
# --argstr system x86_64-linux from another system with a Linux builder.
# nixpkgs and the Go toolchain are the flake's own, so this builds what the
# module would.
{ system ? "x86_64-linux", flake ? builtins.getFlake (toString ../.) }:
import ./podcast-worker-packages.nix {
  pkgs = flake.inputs.nixpkgs.legacyPackages.${system};
  choirGo = flake.packages.${system}.choir-go;
  repoRoot = ../.;
}
