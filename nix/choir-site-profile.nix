# What a server is made of, and every host knob that follows from it
# (docs/design/heterogeneous-hosts-and-edge-2026-12-10.md).
#
# Owner ruling R13 (2026-12-09): "we should be converging towards Node A and
# Node B are identical." The servers differ in hardware, and only there. So a
# server states its hardware once (choirHostProfile.hardware) and the knobs
# that depend on it are computed here, never written per host name:
#
#   build      nix's max-jobs and cores, and nix-daemon's memory bounds
#   admission  the free memory and free state-disk floors vmctl keeps before a
#              start (VMCTL_PRESSURE_MIN_*), and the service VM budget of a site
#   disk       the per-guest write bound and the block scheduler on a
#              spinning disk
#   uplink     the rate cake shapes the guests' shared uplink at
#
# What is NOT here, on purpose: the shape of a computer (VM_CPU_COUNT,
# VM_MEM_MIB and the interactive shape). A computer is the same computer on
# every server; a warm move needs the same shape on both sides. Hardware
# decides how many computers fit, never what one is.
#
# Imported by nix/choir-site.nix, so it reaches Node B (node-b.nix) and every
# site that imports choir-site.nix (Node A's private configuration). A host
# that states no hardware evaluates as it did before this file (hardware =
# null derives nothing): Node A's private configuration is not in this
# repository and must keep evaluating until it adds its six lines.
#
# Tested by scripts/test-host-profile-eval.py: Node B's values equal the
# literals it carried before; stand-in Node C (4c/8t, 32 GiB, 2x4 TB HDD) and
# Node D (a large NVMe box) evaluate from the hardware lines alone.
{ config, lib, pkgs, ... }:
let
  hw = config.choirHostProfile.hardware;
  inherit (lib) max min;

  derive = hw:
    let
      memGiB = hw.memoryMiB / 1024;
      hdd = hw.storage.tier == "hdd";
      # nix builds: one derivation per three cores, all cores to each. On a
      # spinning disk one at a time: two builds' random reads and fsyncs on one
      # spindle pair cost more than the second build saves. Node B: 6 cores,
      # 2 jobs, 6 cores (the literals node-b.nix carried before this file).
      buildJobs = if hdd then 1 else max 1 (hw.cpu.cores / 3);
      # nix-daemon's hard bound: 7 GiB of every 32 (Node B's measured budget,
      # docs/problems/node-b-memory-overcommitted-swap-2026-10-09.md), at least
      # 2; throttled 1 GiB below it.
      buildMemoryMaxGiB = max 2 (memGiB * 7 / 32);
    in
    {
      build = {
        maxJobs = buildJobs;
        cores = hw.cpu.cores;
        memoryHighGiB = buildMemoryMaxGiB - 1;
        memoryMaxGiB = buildMemoryMaxGiB;
      };
      pressure = {
        # An eighth of the memory, at least 2 GiB: 4096 on 32 GiB (Node B).
        minMemoryAvailableMiB = max 2048 (hw.memoryMiB / 8);
        # A hundredth of the state disk, at least 32 GiB: 32768 on Node B's
        # 476 GiB; about 37 GiB on a 3.6 TiB mirror.
        minStateDirAvailableMiB = max 32768 (hw.storage.usableGiB * 1024 / 100);
      };
      # cake's shaped rate: nine tenths of the uplink keeps the queue in cake,
      # not the NIC (node-b.nix, guest isolation I5: 900 on 1 Gbit).
      uplink.shapeMbps = hw.bandwidthMbps * 9 / 10;
      serviceBudget = {
        memMiB = hw.memoryMiB / 8;
        diskGiB = max 64 (hw.storage.usableGiB / 16);
        minFreeDiskGiB = 20;
        minFreeMemMiB = max 2048 (hw.memoryMiB / 8);
      };
      # The per-guest write bound (internal/vmmanager/io_write_cap.go). Its
      # code default, 400 MiB/s, was measured on Node B's NVMe mirror. A SATA
      # spindle writes about 150 to 200 MiB/s sequentially and far less at
      # random, so one guest at 400 would hold the mirror alone. 40 is a
      # starting bound of a quarter of one spindle; Node C's bring-up measures
      # the mirror (fio) and replaces it with the measurement (design, section
      # "Node C"). Null leaves the code default.
      guestWriteMiBps = if hdd then 40 else null;
      # Which block scheduler the state disk's members run. Every io.weight in
      # this repository (the VM slice's 100, each guest leaf's, the idle
      # units' 10) binds only through a weight-aware controller. Node B has
      # iocost on its NVMe members (node-b.nix, go-choir-iocost). A spinning
      # disk gets BFQ, which honours io.weight per cgroup and keeps one
      # reader's latency bounded behind another's writes; mq-deadline, the
      # kernel's default for a SATA disk, ignores weights. Null leaves the
      # kernel's choice.
      rotationalScheduler = if hdd then "bfq" else null;
    };
in
{
  options.choirHostProfile = {
    hardware = lib.mkOption {
      default = null;
      description = ''
        What this server is made of. Null derives nothing (a host whose
        configuration has not stated it yet). Every value is a physical fact
        read from the machine or its order sheet, never a tuning knob.
      '';
      type = lib.types.nullOr (lib.types.submodule {
        options = {
          system = lib.mkOption {
            type = lib.types.enum [ "x86_64-linux" "aarch64-linux" ];
            description = "The nix system the host runs (asserted equal to the evaluated system).";
          };
          cpu = {
            cores = lib.mkOption { type = lib.types.ints.positive; description = "Physical cores."; };
            threads = lib.mkOption { type = lib.types.ints.positive; description = "Hardware threads (cores with SMT)."; };
          };
          memoryMiB = lib.mkOption { type = lib.types.ints.positive; description = "Installed memory, MiB (32 GB is 32768)."; };
          storage = {
            tier = lib.mkOption {
              type = lib.types.enum [ "nvme" "ssd" "hdd" ];
              description = "What the state filesystem (/var/lib/go-choir) sits on.";
            };
            usableGiB = lib.mkOption { type = lib.types.ints.positive; description = "The state filesystem's size after RAID, GiB."; };
          };
          bandwidthMbps = lib.mkOption { type = lib.types.ints.positive; description = "The uplink, Mbit/s (the guests' shared uplink is shaped at nine tenths of it)."; };
        };
      });
    };
    derived = lib.mkOption {
      readOnly = true;
      type = lib.types.nullOr lib.types.attrs;
      description = "The knobs computed from hardware (null when no hardware is stated). Read by nix/choir-site.nix and node-b.nix.";
    };
  };

  config = lib.mkMerge [
    { choirHostProfile.derived = if hw == null then null else derive hw; }
    (lib.mkIf (hw != null) {
      assertions = [
        {
          assertion = hw.system == pkgs.stdenv.hostPlatform.system;
          message = "choirHostProfile.hardware.system is ${hw.system} but this host evaluates as ${pkgs.stdenv.hostPlatform.system}.";
        }
        {
          assertion = hw.cpu.threads >= hw.cpu.cores;
          message = "choirHostProfile.hardware.cpu: threads (${toString hw.cpu.threads}) below cores (${toString hw.cpu.cores}).";
        }
      ];

      # Builds (station SD1, docs/design/self-development-on-a-site-2026-12-09.md
      # section 5): the daemon forks every builder, so its cgroup bounds them.
      # mkDefault: a shared host (Node A, docs/node-a-shared-host.md rule 4)
      # whose daemon is not Choir's alone may still say its own.
      nix.settings.max-jobs = lib.mkDefault config.choirHostProfile.derived.build.maxJobs;
      nix.settings.cores = lib.mkDefault config.choirHostProfile.derived.build.cores;
      systemd.services.nix-daemon.serviceConfig = {
        MemoryHigh = lib.mkDefault "${toString config.choirHostProfile.derived.build.memoryHighGiB}G";
        MemoryMax = lib.mkDefault "${toString config.choirHostProfile.derived.build.memoryMaxGiB}G";
        # Builds never swap (owner direction: swapping is service degradation).
        MemorySwapMax = "0";
        # Builds die first under OOM. mkForce: the NixOS nix module sets its own.
        OOMScoreAdjust = lib.mkForce 1000;
      };

      # Each key named: mkIf pushes its content down by key, and a mapAttrs over
      # derived would force it on a host that states no hardware.
      # The scheduler on every rotational disk (members of an md mirror
      # included: md passes each bio's cgroup to its members).
      boot.kernelModules = lib.optional (config.choirHostProfile.derived.rotationalScheduler != null) config.choirHostProfile.derived.rotationalScheduler;
      # mkIf, not optionalString: an empty definition still adds a line to the
      # merged rules and changes Node B's udev unit.
      services.udev.extraRules = lib.mkIf (config.choirHostProfile.derived.rotationalScheduler != null) ''
        ACTION=="add|change", KERNEL=="sd[a-z]*", ATTR{queue/rotational}=="1", ATTR{queue/scheduler}="${config.choirHostProfile.derived.rotationalScheduler}"
      '';

      choirSite.serviceBudget = {
        memMiB = lib.mkDefault config.choirHostProfile.derived.serviceBudget.memMiB;
        diskGiB = lib.mkDefault config.choirHostProfile.derived.serviceBudget.diskGiB;
        minFreeDiskGiB = lib.mkDefault config.choirHostProfile.derived.serviceBudget.minFreeDiskGiB;
        minFreeMemMiB = lib.mkDefault config.choirHostProfile.derived.serviceBudget.minFreeMemMiB;
      };
    })
  ];
}
