# Service VM images (station S4 of docs/design/service-vm-build-plan-2026-12-06.md,
# section (c) and appendix A). One image per nix/services/<name>.nix, built from
# the revisions flake.lock pins, fetched by narHash: no flake.nix edit (it is on
# the guest floor, so an edit would move every computer's floor digest) and no
# host nixpkgs anywhere. The final assembly uses the PINNED nixpkgs, never a
# host's pkgs, or Node A and Node B would compute different release ids for one
# commit. The image carries no commit stamp, so an unrelated commit does not
# change a service's id.
#
#   import ./service-images.nix { }   =>  { <name> = { name, image, id, toplevel, facts }; ... }
#
# `id` is the release id: the first 32 characters of the image's store path
# name, the same name a computer release has. It is computed from the path
# alone, without a build.
#
# Host-only for the content digest and the classifiers (scripts/
# guest-content-digest excluded_services).
{ lockFile ? ../flake.lock, system ? "x86_64-linux", extraModules ? [ ] }:
let
  lock = builtins.fromJSON (builtins.readFile lockFile);
  pin = input:
    let l = lock.nodes.${lock.nodes.root.inputs.${input}}.locked;
    in builtins.fetchTree { type = "github"; owner = l.owner; repo = l.repo; rev = l.rev; narHash = l.narHash; };
  nixpkgs = pin "nixpkgs";
  nixpkgsKernel = pin "nixpkgs-kernel";
  microvm = pin "microvm";

  # The expression of flake.nix mkChoirKernelPackages.
  kernelPackages = (import nixpkgsKernel { inherit system; }).linuxPackages_6_18;
  pinned = import nixpkgs { inherit system; };
  lib = pinned.lib;

  files = builtins.readDir ./services;
  names = map (f: lib.removeSuffix ".nix" f)
    (lib.filter (f: files.${f} == "regular" && lib.hasSuffix ".nix" f) (builtins.attrNames files));

  build = name:
    let
      sys = import (nixpkgs + "/nixos/lib/eval-config.nix") {
        inherit system;
        modules = [
          (microvm + "/nixos-modules/microvm")
          ./service-guest.nix
          (./services + "/${name}.nix")
          { boot.kernelPackages = kernelPackages; choirService.name = name; }
        ] ++ extraModules;
      };
      cfg = sys.config;
      initrdFile = cfg.system.boot.loader.initrdFile;
      # kernel-params names the toplevel by store path; its closure is already
      # inside storedisk.erofs, so the image keeps the text and no reference.
      kernelParams = builtins.unsafeDiscardStringContext (builtins.concatStringsSep " " cfg.microvm.kernelParams);
      # The text files of the image, one place: the build writes them, and
      # scripts/render-service-fixtures renders the same texts for the Go tests
      # that read them through the manager's own validation.
      texts = {
        "kernel-params" = kernelParams + "\n";
        "service.json" = builtins.toJSON { schema = 1; inherit name; } + "\n";
        "release.json" = builtins.toJSON { schema = 1; floor_digest = "service-image"; security_epoch = 0; guest_abi = 0; guest_abi_min = 0; build_commit = ""; } + "\n";
        "build.json" = builtins.toJSON { schema_version = 1; artifact = "choir-service-image-${name}"; } + "\n";
        "guest-image-manifest" = cfg.environment.etc."choir-service-image".text;
      };
      image = pinned.runCommand "choir-service-image-${name}" { } ''
        mkdir -p $out
        cp ${cfg.boot.kernelPackages.kernel.dev}/vmlinux $out/vmlinux
        cp ${cfg.system.build.initialRamdisk}/${initrdFile} $out/initrd
        cp ${cfg.microvm.storeDisk} $out/storedisk.erofs
        cp ${cfg.microvm.bootDisk} $out/rootfs.ext4
        ${lib.concatStringsSep "\n        " (lib.mapAttrsToList (f: t: "cp ${pinned.writeText "service-image-${name}-${f}" t} $out/${f}") texts)}
      '';
    in {
      inherit name image texts;
      # The id is a plain string: with the image's string context it would make
      # home's catalog (which names the id and runs nothing) build-depend on the
      # image. The site that runs the image depends on it through its activation
      # snippet, which interpolates the image itself.
      id = builtins.unsafeDiscardStringContext (builtins.substring 0 32 (builtins.baseNameOf (toString image)));
      toplevel = cfg.system.build.toplevel;
      # the evaluated guest, for the evaluation tests (nothing builds it)
      config = cfg;
      # what the guest's own options rendered (the evaluation tests read it; nothing builds it)
      guest = {
        mounts = map (m: { inherit (m) what where type options; mountConfig = m.mountConfig or { }; }) cfg.systemd.mounts;
        healthEnvironment = cfg.systemd.services.choir-service-health.environment;
        failedAssertions = map (a: a.message) (lib.filter (a: !a.assertion) cfg.assertions);
        healthServiceConfig = cfg.systemd.services.choir-service-health.serviceConfig;
      };
      facts = {
        kernelVersion = cfg.boot.kernelPackages.kernel.version;
        kernelParams = kernelParams;
        workloadUnit = cfg.choirService.workloadUnit;
        healthUnit = cfg.systemd.services.choir-service-health.script;
        interfaces = cfg.microvm.interfaces;
        storeDiskType = cfg.microvm.storeDiskType;
      };
    };
in
lib.genAttrs names build
