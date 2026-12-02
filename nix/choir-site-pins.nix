# The kernel and Firecracker pins, for a host that imports choir-site.nix and
# is not Node B (multi-host design, station N1). A warm move of a computer
# between hosts needs both hosts on the same kernel and the same Firecracker
# (a Firecracker version change voids every hibernate snapshot,
# docs/problems/firecracker-1-17-for-every-computer-2026-10-22.md), so a
# second host takes them from go-choir's own inputs, not from its own
# nixpkgs: the kernel from nixpkgs-kernel, Firecracker (and its static build
# for the jailer) from the base nixpkgs go-choir pins, with the same 1.17.0
# recipe. The host's own nixpkgs stays as it is.
#
# Node B does not import this file. Its pins are the let bindings of
# flake.nix (choirKernelModule, choirFirecrackerModule), which is on the
# guest floor (nix/guest-floor-paths.txt): editing flake.nix moves the floor
# digest, and every computer cold boots once. So the values are repeated here,
# and the assertions at the end make a host that imports this file fail to
# evaluate if flake.nix says anything else. When flake.nix next changes for
# another reason, it should import these values from here, so there is one.
#
# Arguments, from the importing flake's specialArgs:
#   choirNixpkgsKernel  go-choir's input nixpkgs-kernel
#   choirNixpkgsBase    go-choir's input nixpkgs
{ lib, pkgs, choirNixpkgsKernel, choirNixpkgsBase, ... }:
let
  system = pkgs.stdenv.hostPlatform.system;
  flakeText = builtins.readFile ../flake.nix;

  floor =
    let f = lib.fileContents ./kernel-security-floor;
    in if builtins.match "[0-9]+\\.[0-9]+\\.[0-9]+" f != null then f
    else throw "nix/kernel-security-floor must be exactly MAJOR.MINOR.PATCH (one line), got \"${f}\"";
  kernelPackages = (import choirNixpkgsKernel { inherit system; }).linuxPackages_6_18;

  release = {
    version = "1.17.0";
    hash = "sha256-1HL13XL8CvwGTcm8uIJxgW31hUXXLZ8F2+jV7FEgxEY=";
    cargoHash = "sha256-rqKOD/4cqOLAOIRAdHvxurMB7JPQktWb6fr9KTs84RI=";
  };
  below = "1.18";
  base = import choirNixpkgsBase { inherit system; };
  mk = p:
    if p.firecracker.version == release.version then p.firecracker
    else p.firecracker.overrideAttrs (finalAttrs: _: {
      inherit (release) version;
      src = p.fetchFromGitHub {
        owner = "firecracker-microvm";
        repo = "firecracker";
        tag = "v${release.version}";
        inherit (release) hash;
      };
      cargoDeps = p.rustPlatform.fetchCargoVendor {
        inherit (finalAttrs) src;
        name = "firecracker-${release.version}-vendor";
        hash = release.cargoHash;
      };
    });
in
{
  boot.kernelPackages = kernelPackages;

  # Both builds come from go-choir's base nixpkgs, the one Node B builds
  # them from, so the store paths are the same as Node B's.
  nixpkgs.overlays = [
    (final: prev: {
      firecracker = mk base;
      pkgsStatic = prev.pkgsStatic // { firecracker = mk base.pkgsStatic; };
    })
  ];

  assertions = [
    {
      assertion = lib.versionAtLeast kernelPackages.kernel.version floor;
      message = "choir kernel ${kernelPackages.kernel.version} is below the ${floor} security floor (nix/kernel-security-floor)";
    }
    {
      assertion = lib.hasInfix "(import nixpkgs-kernel { system = sys; }).linuxPackages_6_18" flakeText;
      message = "flake.nix no longer pins the host kernel to linuxPackages_6_18 from nixpkgs-kernel: nix/choir-site-pins.nix must follow it, or the two hosts diverge.";
    }
    {
      assertion = lib.all (s: lib.hasInfix s flakeText) [
        ''version = "${release.version}";''
        ''hash = "${release.hash}";''
        ''cargoHash = "${release.cargoHash}";''
        ''choirFirecrackerBelow = "${below}";''
      ];
      message = "flake.nix pins another Firecracker than nix/choir-site-pins.nix (${release.version}, below ${below}): the two hosts must run the same VMM; change both.";
    }
    {
      assertion = pkgs.firecracker.version == release.version && pkgs.pkgsStatic.firecracker.version == release.version;
      message = "the host Firecracker (${pkgs.firecracker.version}) and the static jailer build (${pkgs.pkgsStatic.firecracker.version}) must both be ${release.version}.";
    }
    {
      assertion = lib.versionOlder pkgs.firecracker.version below;
      message = "host Firecracker ${pkgs.firecracker.version} is not below ${below}.";
    }
  ];
}
