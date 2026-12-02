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
{ config, lib, pkgs, choirNixpkgsKernel, choirNixpkgsBase, ... }:
let
  system = pkgs.stdenv.hostPlatform.system;
  # Exact lines of flake.nix, whole and trimmed: a comment or a substring of
  # another binding does not match.
  flakeLines = map lib.trim (lib.splitString "\n" (builtins.readFile ../flake.nix));
  flakeHasLine = l: lib.elem l flakeLines;
  # The revisions go-choir's own flake.lock pins, read from the lock file.
  lock = builtins.fromJSON (builtins.readFile ../flake.lock);
  lockedRev = input: lock.nodes.${lock.nodes.root.inputs.${input}}.locked.rev;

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
      assertion = lib.all flakeHasLine [
        "mkChoirKernelPackages = sys: (import nixpkgs-kernel { system = sys; }).linuxPackages_6_18;"
        ''version = "${release.version}";''
        ''hash = "${release.hash}";''
        ''cargoHash = "${release.cargoHash}";''
        ''choirFirecrackerBelow = "${below}";''
        "if p.lib.versionAtLeast p.firecracker.version choirFirecrackerRelease.version then p.firecracker"
      ];
      message = "flake.nix no longer has the exact kernel and Firecracker binding lines nix/choir-site-pins.nix repeats (linuxPackages_6_18 from nixpkgs-kernel; Firecracker ${release.version}, its hashes, below ${below}): the two hosts must run the same kernel and VMM; change both.";
    }
    {
      assertion = lockedRev "nixpkgs-kernel" == choirNixpkgsKernel.rev && lockedRev "nixpkgs" == choirNixpkgsBase.rev;
      message = "the nixpkgs-kernel or nixpkgs this host was given (${choirNixpkgsKernel.rev}, ${choirNixpkgsBase.rev}) is not the one go-choir's flake.lock pins (${lockedRev "nixpkgs-kernel"}, ${lockedRev "nixpkgs"}): the host would get another kernel or Firecracker than Node B.";
    }
    {
      # The effective packages are the intended ones, not merely ones of the
      # same version: an overlay, patch, mkForce or different-hash override
      # anywhere else on the importing host changes the store path.
      assertion = config.boot.kernelPackages.kernel.outPath == kernelPackages.kernel.outPath
        && pkgs.firecracker.outPath == (mk base).outPath
        && pkgs.pkgsStatic.firecracker.outPath == (mk base.pkgsStatic).outPath
        && pkgs.firecracker.src.outputHash == release.hash;
      message = "the effective kernel or Firecracker (kernel ${config.boot.kernelPackages.kernel.version}, VMM ${pkgs.firecracker.version}, source hash ${pkgs.firecracker.src.outputHash or "none"}) is not the one nix/choir-site-pins.nix pins (kernel ${kernelPackages.kernel.version}, VMM ${release.version}, source hash ${release.hash}): another module, overlay, patch or override has replaced it, and a warm move between hosts would break.";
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

  # What these assertions still cannot check: that the flake.nix lines they
  # find are live code rather than a dead line (a binding flake.nix never
  # uses would satisfy them); that flake.nix's modules apply nothing else to
  # Node B's kernel or VMM (an extra overlay, a patch, a config option, a
  # same-version different-hash override on Node B's side: the checks above
  # compare this host's packages to this file's recipe, and this file's
  # recipe to flake.nix's text, never Node B's built packages); that a build
  # of the importing host's nixpkgs accepts a 6.18 kernel (the build does, or
  # does not). A reviewer of any change to flake.nix's kernel or Firecracker
  # lines reads this file too, and compares the two store paths printed by
  # `nix eval .#nixosConfigurations.go-choir-b.pkgs.firecracker.outPath`
  # (go-choir) and the same attribute of the importing host.
}
