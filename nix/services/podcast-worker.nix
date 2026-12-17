# The podcast worker's service VM (station W3 of docs/design/service-vm-worker-slice-2026-12-07.md,
# section 8): the guest configuration that imports nix/podcast-worker.nix unchanged and gives it what
# a service VM has and a host has not. Nothing here holds an address, a host name or a secret: the
# operator key is a file the SITE puts on the secrets drive (choirService.secrets), at
# /run/choir-secrets/podcast-api-key.
#
#   - the Go toolchain (`choirGo`): nix/services/lib/choir-go.nix, a copy of flake.nix's, kept equal
#     by scripts/check-service-worker-image-inputs;
#   - the worker's Go source set (D-W9): nix/services/podcast-worker-go-dirs.txt, given to
#     nix/podcast-worker-packages.nix as the package set's `choirPodcastWorkerSourceDirs`, so that an
#     unrelated Go commit does not move the image's id (compare the output path, never the .drv);
#   - the data disk: the guest's root is memory, so /var/lib is a bind mount of /mnt/persistent/var-lib
#     (the module's models, spool image and feeds state are all under /var/lib);
#   - DNS: two public resolvers in a static /etc/resolv.conf, no resolved (design D-W2: `dns` reach
#     is port 53 forwarded to public addresses, and the module's note on AF_UNIX then holds);
#   - fixed uids and gids for the module's users, because /var/lib/nixos (the uid map) is shadowed by
#     the bind mount and a disk that outlives an image must not see its files change owner.
# Health: the workload unit is the decode unit, which starts only after both models verify, so the
# first boot is not healthy until the download finishes (W-U5).
{ config, lib, pkgs, ... }:
let
  chosen = import ./lib/choir-go.nix;
  sourceDirs = lib.filter (l: l != "")
    (map (l: lib.trim (builtins.head (lib.splitString "#" l)))
      (lib.splitString "\n" (builtins.readFile ./podcast-worker-go-dirs.txt)));
in
{
  imports = [ ../podcast-worker.nix ];

  _module.args.choirGo = chosen pkgs;
  nixpkgs.overlays = [ (_: _: { choirPodcastWorkerSourceDirs = sourceDirs; }) ];
  # the same list, for the evaluation test to read (the overlays are merged with the microvm module's)
  system.build.podcastWorkerSourceDirs = sourceDirs;

  choirPodcastWorker = {
    apiKeyFile = "/run/choir-secrets/podcast-api-key";
    # seven tstt jobs at once, one thread each, on Node A's eight vCPUs (docs/reference/tstt.md):
    # decode MemoryHigh = 300 + 450*7 = 3450 MiB (max 3800 MiB), feeds MemoryMax 1 GiB (1024 MiB);
    # together 4824 MiB inside this VM's 6144 MiB (1320 MiB left for kernel/systemd/page cache).
    jobs = 7;
    workerId = "podcast-worker";
    maxEpisodes = 150;
    # Both Node A (podcast-worker) and Node B (podcast-worker-b) match only
    # episodes whose fingerprint tracks live on their own persistent disk so
    # neither worker writes unfingerprinted clips for the other's episodes.
    localTracksOnly = true;
    spoolGiB = 4;
    spoolFloorGiB = 1;
    ownAddressTcpPorts = [ ];
  };

  choirService = {
    workloadUnit = "go-choir-podcast-decode.service";
    secrets = [ "podcast-api-key" ];
    # the feeds unit reads the key (LoadCredential); the workload (decode) unit has none, by design
    secretUnits = [ "go-choir-podcast-worker.service" ];
    # the probe's reach script: the deployed proof asks this guest, over the health port only the host
    # can reach, what it can reach; the caller names every target (nix/services/probe-reach.sh)
    reachProgram = pkgs.writeShellScript "podcast-worker-reach" ''
      export PATH="${lib.makeBinPath [ pkgs.coreutils pkgs.gnugrep pkgs.glibc.bin pkgs.bash ]}:$PATH"
      ${builtins.readFile ./probe-reach.sh}
    '';
  };

  # /var/lib on the data disk. The source directory is made before the mount, with no default
  # dependencies (the default ones would order it after the mount it precedes).
  systemd.services.choir-var-lib-source = {
    description = "Make the data disk's /var/lib";
    unitConfig = {
      DefaultDependencies = false;
      RequiresMountsFor = "/mnt/persistent";
    };
    before = [ "var-lib.mount" ];
    conflicts = [ "shutdown.target" ];
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      ExecStart = "${pkgs.coreutils}/bin/mkdir -p -m 0755 /mnt/persistent/var-lib";
    };
  };
  systemd.mounts = [{
    what = "/mnt/persistent/var-lib";
    where = "/var/lib";
    type = "none";
    options = "bind";
    requires = [ "choir-var-lib-source.service" ];
    after = [ "choir-var-lib-source.service" ];
    unitConfig.RequiresMountsFor = "/mnt/persistent";
    wantedBy = [ "local-fs.target" ];
  }];

  # The feeds unit reads the key from the secrets mount; start after it when it is there.
  systemd.services.go-choir-podcast-worker.after = [ "run-choir\\x2dsecrets.mount" ];

  networking.nameservers = [ "1.1.1.1" "9.9.9.9" ];
  services.resolved.enable = false;

  users.users.go-choir-podcast-worker.uid = 3801;
  users.users.go-choir-podcast-decode.uid = 3802;
  users.users.go-choir-podcast-models.uid = 3803;
  users.groups.go-choir-podcast-worker.gid = 3801;
  users.groups.go-choir-podcast-decode.gid = 3802;
  users.groups.go-choir-podcast-models.gid = 3803;
  users.groups.go-choir-podcast-spool.gid = 3804;
}
