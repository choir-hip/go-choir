# The builder service VM (station BV3 of docs/design/builder-service-vm-2026-12-08.md): a guest that
# runs queued jobs of unreviewed lane code for the owner's agents. The result is ADVISORY, never landing
# evidence. The job's code is the adversary; the runner holds the key and starts every job in a unit
# of its own.
#
#   - go-choir-builder-runner.service  (user `builder`, never root) cmd/builder-runner `run`. It claims one
#     job at a time through the platform's public name over 443 with the service:builder key, which
#     arrives as the one file /run/choir-secrets/builder-api-key and reaches the process only through
#     LoadCredential. It starts builder-job@<id>.service (a polkit rule lets uid `builder` start, stop
#     and reset-failed exactly that template and nothing else), heartbeats, and posts the result.
#   - builder-job@.service  (the template) one job, as the fixed user `job` (one job at a time and a cgroup
#     kill leave nothing of the last job for it to meet; `job` is not a trusted nix user), bound to the
#     runner unit (it stops when the runner does), a private /tmp and /dev, ProtectSystem=strict,
#     NoNewPrivileges, one writable path: its workspace, a 40 GiB ext4 image on the data disk, loop-mounted
#     by a privileged ExecStartPre and unmounted and deleted by a privileged ExecStopPost, so every end of
#     the unit (result, lease_gone, cancel, deadline, the runner's stop) removes it. The whole cgroup is
#     killed on stop. At its own start the runner sweeps every image and stops every leftover job unit, and
#     it claims only when no job unit is live and the disk holds an image plus 20 GiB.
#     The unit's environment is its own: the runner's environment and credentials directory never reach
#     it. It fetches the pushed commit itself with hooks, submodules and LFS off (cmd/builder-runner `job`).
#   - No shared Go caches: GOCACHE and GOMODCACHE are inside the workspace, wiped per job. The nix store
#     is kept; jobs write it only through the daemon, as an untrusted user (the sandbox is on, the
#     substituters are the fixed default and their keys).
#
# THE WRITABLE NIX STORE (UNPROVED, U1 of the design). The service base gives an erofs read-only store.
# microvm.writableStoreOverlay mounts /nix/store as an overlay over it, with its upper layer on the data
# disk. The data disk is the launch's second drive, so a path inside it (not a volume of its own) is used,
# which needs /mnt/persistent mounted in the initrd (neededForBoot, below). NixOS itself makes the two
# directories (its rw-sysroot-nix-store unit, which requires the mounts of both paths: read from the
# evaluated initrd, not booted). The first boot on Node A settles it (BV4's proof).
#
# Memory: the guest's root is a memory-backed filesystem, sized at half of RAM. Nix builds (the daemon's
# TMPDIR) and every job's /tmp and /var/tmp (bind-mounted from the job's workspace image) are on the data
# disk, so the 8 GiB of the declaration are for processes and the page cache. The runner's own /tmp is
# the unit's private one and holds nothing.
# Nothing here holds a host name, an address or a secret value; the platform's name is the public one
# the podcast worker also uses.
{ config, lib, pkgs, ... }:
let
  chosen = import ./lib/choir-go.nix;
  choirGo = chosen pkgs;
  sourceDirs = lib.filter (l: l != "")
    (map (l: lib.trim (builtins.head (lib.splitString "#" l)))
      (lib.splitString "\n" (builtins.readFile ./builder-go-dirs.txt)));

  # The runner, built with the repo's Go and the repo's vendor hash (read from flake.nix by the podcast
  # worker's packages file; only that attribute is forced, so nothing of the worker is built). The source
  # is the command and the listed directories; the vendor step sees the wide source, so the shared hash holds.
  repoRoot = ../..;
  vendorHash = (import ../podcast-worker-packages.nix { inherit pkgs choirGo repoRoot; sourceDirs = null; }).vendorHash;
  rootStr = toString repoRoot;
  rel = path: lib.removePrefix (rootStr + "/") (toString path);
  cmdDir = "cmd/builder-runner";
  mkSrc = internalFilter: lib.cleanSourceWith {
    src = repoRoot;
    filter = path: type:
      let
        r = rel path;
        isProduction = !(lib.hasSuffix "_test.go" path);
        inCmd = r == cmdDir || lib.hasPrefix (cmdDir + "/") r;
      in
      (type == "directory" && (toString path == rootStr || r == "cmd" || inCmd || r == "internal" || internalFilter r)) ||
      r == "go.mod" || r == "go.sum" ||
      (type != "directory" && inCmd && isProduction) ||
      (type != "directory" && lib.hasPrefix "internal/" r && isProduction && internalFilter r);
  };
  under = dirs: r: lib.any (d: r == d || lib.hasPrefix (d + "/") r) dirs;
  runner = (pkgs.buildGoModule.override { go = choirGo; }) {
    pname = "builder-runner";
    version = "0-unstable";
    src = mkSrc (under sourceDirs);
    inherit vendorHash;
    subPackages = [ cmdDir ];
    env.CGO_ENABLED = "0";
    doCheck = false; # tests run in CI
    overrideModAttrs = _: { src = mkSrc (r: lib.hasPrefix "internal/" r); };
    meta.mainProgram = "builder-runner";
  };

  server = "https://choir.news";
  repoUrl = "https://github.com/yusefmosiah/go-choir.git";
  jobsDir = "/var/lib/builder-runner/jobs";
  buildTmp = "/var/lib/nix-build-tmp";
  # What a job finds on its PATH: the toolchain, nix, git, PostgreSQL 17 for the database tests (the tests
  # start their own cluster with initdb as the job's user), and the tools scripts/gates calls. The unit's
  # own environment, set here and nowhere else.
  jobPath = lib.makeBinPath [
    choirGo pkgs.git pkgs.nix pkgs.postgresql_17 pkgs.bash pkgs.coreutils pkgs.findutils pkgs.gnugrep
    pkgs.gnused pkgs.gawk pkgs.gnutar pkgs.gzip pkgs.xz pkgs.diffutils pkgs.gnumake pkgs.gcc pkgs.curl
    pkgs.python3 pkgs.jq pkgs.nodejs pkgs.util-linux pkgs.procps pkgs.cacert
  ];
  imageGiB = 40; # the job's workspace image; internal/builderrunner JobImageBytes says the same
  imageDir = "/var/lib/builder-images";
  workDir = "/var/lib/builder-work";
  toolPath = lib.makeBinPath [ pkgs.coreutils pkgs.util-linux pkgs.e2fsprogs ];
  # One job, one workspace: a fixed-size ext4 image, loop-mounted, owned by `job`, deleted when the unit ends
  # (the podcast spool's pattern). Run as root before the job's command (ExecStartPre=+).
  prep = pkgs.writeShellScript "builder-job-prep" ''
    set -euo pipefail
    export PATH=${toolPath}
    id="$1"
    case "$id" in *[!0-9a-f]* | "") echo "builder-job-prep: bad id" >&2; exit 1 ;; esac
    img=${imageDir}/$id.img; mnt=${workDir}/$id
    mkdir -p ${imageDir} ${workDir}
    trap 'umount -l "$mnt" 2>/dev/null || true; rm -f "$img"' ERR
    : > "$img"
    chattr +C "$img" 2>/dev/null || true
    fallocate -l ${toString imageGiB}G "$img"
    mkfs.ext4 -q -F -m 0 -L builder-job "$img"
    mkdir -p "$mnt"
    mount -o loop,nodev,nosuid "$img" "$mnt"
    mkdir -p "$mnt/tmp"
    chown job:job "$mnt" "$mnt/tmp"
    chmod 0700 "$mnt"
    chmod 1777 "$mnt/tmp"
  '';
  # Removes the image and its mount: after the command ends, after a failed start, after a stop (ExecStopPost=+).
  clean = pkgs.writeShellScript "builder-job-clean" ''
    export PATH=${toolPath}
    id="$1"
    case "$id" in *[!0-9a-f]* | "") exit 0 ;; esac
    umount -l ${workDir}/$id 2>/dev/null
    rm -f ${imageDir}/$id.img
    rmdir ${workDir}/$id 2>/dev/null
    exit 0
  '';
  # At the runner's start: no image or mount of an earlier run survives (the data disk outlives the guest).
  # The runner then stops every job unit it finds (Startup).
  sweep = pkgs.writeShellScript "builder-sweep" ''
    export PATH=${toolPath}
    for m in ${workDir}/*; do [ -d "$m" ] && { umount -l "$m" 2>/dev/null; rmdir "$m" 2>/dev/null; }; done
    rm -f ${imageDir}/*.img
    mkdir -p ${jobsDir}
    rm -rf ${jobsDir}/*
    chown builder:builder ${jobsDir}
    exit 0
  '';
  # the unit's own environment never carries the runner's: PATH, the CA bundle and Nix's settings are set here
  jobEnvironment = [
    "PATH=${jobPath}"
    "SSL_CERT_FILE=${pkgs.cacert}/etc/ssl/certs/ca-bundle.crt"
    "NIX_SSL_CERT_FILE=${pkgs.cacert}/etc/ssl/certs/ca-bundle.crt"
    "NIX_CONFIG=experimental-features = nix-command flakes"
  ];
in
{
  # the list, for the evaluation test to read
  system.build.builderSourceDirs = sourceDirs;

  choirService = {
    workloadUnit = "go-choir-builder-runner.service";
    secrets = [ "builder-api-key" ];
    reachProgram = pkgs.writeShellScript "builder-reach" ''
      export PATH="${lib.makeBinPath [ pkgs.coreutils pkgs.gnugrep pkgs.glibc.bin pkgs.bash ]}:$PATH"
      ${builtins.readFile ./probe-reach.sh}
    '';
  };

  # --- the writable store, on the data disk (unproved; see the head of this file)
  microvm.writableStoreOverlay = "/mnt/persistent/nix-rw";
  fileSystems."/mnt/persistent".neededForBoot = true;

  nix.settings = {
    experimental-features = [ "nix-command" "flakes" ];
    sandbox = true;
    max-jobs = 4;
    # no one but root may name a substituter, a key or a sandbox path
    trusted-users = [ "root" ];
    allowed-users = [ "*" ];
  };
  nix.gc.automatic = false;
  systemd.services.nix-daemon.environment.TMPDIR = buildTmp;

  # /var/lib on the data disk (as the worker's image: the guest's root is memory).
  systemd.services.choir-var-lib-source = {
    description = "Make the data disk's /var/lib";
    unitConfig = { DefaultDependencies = false; RequiresMountsFor = "/mnt/persistent"; };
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
  systemd.tmpfiles.rules = [ "d ${buildTmp} 1777 root root -" ];

  networking.nameservers = [ "1.1.1.1" "9.9.9.9" ];
  services.resolved.enable = false;

  users.users.builder = { uid = 3811; group = "builder"; isSystemUser = true; description = "the builder's job runner"; };
  users.groups.builder.gid = 3811;
  # the one user every job runs as (one job at a time and a cgroup kill leave nothing of the last job for it to meet)
  users.users.job = { uid = 3812; group = "job"; isSystemUser = true; description = "the builder's job user"; };
  users.groups.job.gid = 3812;

  # --- the runner: the only unit that holds the key
  systemd.services.go-choir-builder-runner = {
    description = "Builder job runner";
    wantedBy = [ "multi-user.target" ];
    wants = [ "network-online.target" ];
    after = [ "network-online.target" "run-choir\\x2dsecrets.mount" "nix-daemon.socket" "var-lib.mount" "dbus.service" ];
    requires = [ "var-lib.mount" ];
    serviceConfig = {
      User = "builder";
      Group = "builder";
      LoadCredential = "builder-api-key:/run/choir-secrets/builder-api-key";
      StateDirectory = "builder-runner";
      StateDirectoryMode = "0755";
      ExecStartPre = "+${sweep}";
      ExecStart = lib.concatStringsSep " " [
        "${runner}/bin/builder-runner" "run"
        "--server" server
        "--api-key-file" "%d/builder-api-key"
        "--repo" repoUrl
        "--jobs-dir" jobsDir
        "--systemctl" "${config.systemd.package}/bin/systemctl"
        "--nix-collect-garbage" "${pkgs.nix}/bin/nix-collect-garbage"
        "--free-space-dir" "/mnt/persistent"
      ];
      Restart = "always";
      RestartSec = "5s";
      NoNewPrivileges = true;
      ProtectSystem = "strict";
      ReadWritePaths = [ "/var/lib/builder-runner" ];
      ProtectHome = true;
      PrivateTmp = true;
      PrivateDevices = true;
      ProtectKernelTunables = true;
      ProtectKernelModules = true;
      ProtectControlGroups = true;
      RestrictAddressFamilies = [ "AF_INET" "AF_INET6" "AF_UNIX" ];
      LockPersonality = true;
      MemoryDenyWriteExecute = true;
    };
  };

  # --- one job
  systemd.services."builder-job@" = {
    description = "Builder job %i";
    # started and stopped by the runner only; nothing wants it. It stops when the runner does.
    bindsTo = [ "go-choir-builder-runner.service" ];
    after = [ "go-choir-builder-runner.service" ];
    serviceConfig = {
      Type = "exec";
      RemainAfterExit = true;
      User = "job";
      Group = "job";
      ExecStartPre = "+${prep} %i";
      ExecStart = "${runner}/bin/builder-runner job";
      ExecStopPost = "+${clean} %i";
      # the spec is a credential: a job sees its own and no other job's
      LoadCredential = "spec:${jobsDir}/%i/spec.json";
      # the workspace is made by ExecStartPre; the main process's namespace and directory are set up
      # after it, and the "-" keeps the privileged steps from needing it earlier
      WorkingDirectory = "-${workDir}/%i";
      ReadWritePaths = [ "${workDir}/%i" ];
      # /tmp and /var/tmp are the workspace's, on the data disk, not the guest's memory-backed root
      # (a PrivateTmp would be tmpfs-sized by the root); private to the job because the workspace is
      BindPaths = [ "${workDir}/%i/tmp:/tmp" "${workDir}/%i/tmp:/var/tmp" ];
      StandardOutput = "append:${jobsDir}/%i/log";
      StandardError = "inherit";
      Environment = jobEnvironment ++ [ "BUILDER_WORKSPACE=${workDir}/%i" ];
      PrivateDevices = true;
      ProtectSystem = "strict";
      ProtectHome = true;
      ProtectKernelTunables = true;
      ProtectKernelModules = true;
      ProtectControlGroups = true;
      NoNewPrivileges = true;
      RestrictSUIDSGID = true;
      LockPersonality = true;
      # the runner's state and the key's drive are not the job's
      TemporaryFileSystem = [ "/var/lib/builder-runner:ro" ];
      InaccessiblePaths = [ "/run/choir-secrets" ];
      KillMode = "control-group";
      SendSIGKILL = true;
      TimeoutStopSec = "30s";
      TasksMax = 16384;
      LimitNOFILE = 1048576;
    };
  };

  # --- uid builder may start, stop and reset-failed builder-job@<32 hex>.service, and nothing else
  security.polkit.enable = true;
  security.polkit.extraConfig = ''
    polkit.addRule(function(action, subject) {
      if (action.id == "org.freedesktop.systemd1.manage-units" &&
          subject.user == "builder" &&
          /^builder-job@[0-9a-f]{32}\.service$/.test(action.lookup("unit")) &&
          (action.lookup("verb") == "start" || action.lookup("verb") == "stop" || action.lookup("verb") == "reset-failed")) {
        return polkit.Result.YES;
      }
    });
  '';
}
