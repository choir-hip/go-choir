# U1F probe guest: a plain NixOS guest (no Choir module) with the same kernel
# pin, initrd shape and store-disk shape the platform's launch code expects.
# Developer-side, not deployed (station U1F of the service VM build plan);
# nix/services/probe-guest.nix is station S4 and does not exist yet.
#
# Pure: every input is the revision flake.lock pins, fetched by narHash, as
# appendix A of the plan does. No flake.nix edit, no flake.
#
#   nix --extra-experimental-features 'nix-command flakes' build --no-link \
#     --print-out-paths -f scripts/u1/probe.nix image
#
# Attributes: image (the directory run-under-jailer.sh boots), toplevel,
# kernel (the kernel derivation, for the equal-drvPath proof), plan facts.
{ lockFile ? ../../flake.lock }:
let
  lock = builtins.fromJSON (builtins.readFile lockFile);
  pin = n: let l = lock.nodes.${n}.locked; in builtins.fetchTree {
    type = "github"; owner = l.owner; repo = l.repo; rev = l.rev; narHash = l.narHash;
  };
  nixpkgs = pin "nixpkgs";
  nixpkgsKernel = pin "nixpkgs-kernel";
  microvm = pin "microvm";
  system = "x86_64-linux";

  # The exact expression of flake.nix mkChoirKernelPackages (:65).
  kernelPackages = (import nixpkgsKernel { inherit system; }).linuxPackages_6_18;

  sys = import (nixpkgs + "/nixos/lib/eval-config.nix") {
    inherit system;
    modules = [
      (microvm + "/nixos-modules/microvm")
      ({ lib, pkgs, ... }: {
        boot.kernelPackages = kernelPackages;
        networking.hostName = "u1probe";
        system.stateVersion = "26.11";

        # No network at all: no interface (microvm.interfaces = []), no
        # DHCP client, no networkd, and no wait-online unit (the only thing
        # in a NixOS boot that blocks on a link). The kernel command line the
        # kit passes carries no ip= parameter, so the initrd waits for no
        # device either. The attribute `facts` below reports the three
        # settings, so an evaluation shows them.
        networking.useDHCP = false;
        networking.dhcpcd.enable = false;
        networking.useNetworkd = false;
        systemd.network.enable = false;
        systemd.services.systemd-networkd-wait-online.enable = false;
        networking.firewall.enable = false;

        # Same disk contract as nix/autoputer-vm.nix:340-393 (erofs store disk
        # first, data disk second, no shares), sized small.
        microvm = {
          hypervisor = "firecracker";
          vcpu = 1;
          mem = 256;
          interfaces = [ ];
          shares = [ ];
          storeOnDisk = true;
          storeDiskType = "erofs";
          storeDiskErofsFlags = [ "-zlz4" ];
          volumes = [{ image = "data.img"; mountPoint = "/mnt/persistent"; size = 64; }];
        };

        # The probe unit: after multi-user, print the marker on the serial
        # console, then reboot. reboot=k on the command line (the launch
        # code's own argument) makes a guest reboot reset through the i8042
        # controller, which makes Firecracker exit; a poweroff has no ACPI
        # to act on under Firecracker x86 and would hang.
        systemd.services.u1-ok = {
          description = "U1F probe: report and stop";
          wantedBy = [ "multi-user.target" ];
          after = [ "multi-user.target" ];
          serviceConfig = { Type = "oneshot"; StandardOutput = "journal+console"; };
          script = ''
            echo "U1-OK $(uname -r) $(cut -d' ' -f1 /proc/uptime)" > /dev/console
            echo "U1-CMDLINE $(cat /proc/cmdline)" > /dev/console
            echo "U1-MOUNTS $(grep -E ' /nix/store | /mnt/persistent ' /proc/mounts | tr '\n' ';')" > /dev/console
            sync
            systemctl --no-block reboot
          '';
        };
      })
    ];
  };

  cfg = sys.config;
  # The final assembly uses the PINNED nixpkgs, never a host's pkgs (plan
  # section (c), determinism rule).
  pinned = import nixpkgs { inherit system; };
  initrdFile = cfg.system.boot.loader.initrdFile;

  # The text of kernel-params names the toplevel by store path. Discarding the
  # string context keeps the image's closure to its own files (the toplevel's
  # bytes are already in storedisk.erofs); the text is unchanged.
  kernelParams = builtins.unsafeDiscardStringContext (builtins.concatStringsSep " " cfg.microvm.kernelParams);

  # The files mkGuestImage writes (flake.nix:816-847) that the launch uses.
  image = pinned.runCommand "u1f-probe-image" { } ''
    mkdir -p $out
    cp ${cfg.boot.kernelPackages.kernel.dev}/vmlinux $out/vmlinux
    cp ${cfg.system.build.initialRamdisk}/${initrdFile} $out/initrd
    cp ${cfg.microvm.storeDisk} $out/storedisk.erofs
    cp ${cfg.microvm.bootDisk} $out/rootfs.ext4
    cat > $out/kernel-params <<'EOP'
    ${kernelParams}
    EOP
    echo ${cfg.boot.kernelPackages.kernel.version} > $out/kernel-version
  '';
in
{
  inherit image;
  toplevel = cfg.system.build.toplevel;
  kernel = cfg.boot.kernelPackages.kernel;
  storeDisk = cfg.microvm.storeDisk;
  initrd = cfg.system.build.initialRamdisk;
  facts = {
    kernelVersion = cfg.boot.kernelPackages.kernel.version;
    kernelParams = kernelParams;
    initrdFile = initrdFile;
    storeDiskType = cfg.microvm.storeDiskType;
    networkdEnabled = cfg.systemd.network.enable;
    dhcpcdEnabled = cfg.networking.dhcpcd.enable;
    waitOnlineEnabled = cfg.systemd.services.systemd-networkd-wait-online.enable;
    interfaces = cfg.microvm.interfaces;
    volumes = map (v: { inherit (v) image mountPoint size; }) cfg.microvm.volumes;
  };
}
