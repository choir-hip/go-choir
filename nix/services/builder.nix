# The builder service VM (station BV3, re-aimed at a GitHub Actions just-in-time runner;
# docs/design/builder-jit-runner-2026-12-09.md): a guest that runs ONE CI job of the repository's
# workflows and powers off. It is a self-hosted runner of the org's runner group, registered with a
# single-use JIT config the HOST mints before the boot (nix/builder-jit.nix, cmd/builder-jit) and
# the site puts on the secrets drive as /run/choir-secrets/jit-config. The GitHub App's private key
# is a host secret and never enters this guest; the guest holds only that one registration, which
# GitHub accepts once. The result is ADVISORY until a workflow says otherwise.
#
#   - choir-builder-runner.service (user `runner`, never root): the runner program,
#     `Runner.Listener run --jitconfig <config>`, with the config read from the unit's credentials
#     directory (LoadCredential of the drive's file; the drive itself is hidden from the unit). The
#     runner takes one job (the JIT runner is ephemeral) and exits; SuccessAction and FailureAction
#     power the guest off, so a boot is one job and the next job is a fresh boot. RuntimeMaxSec
#     bounds a boot that never gets a job or a job that never ends (GitHub's own job limit is 6 h).
#   - The job's code is the adversary: it runs as `runner` inside this disposable guest, which holds
#     no key, no deploy credential and no other registration. Everything it writes (its work folder,
#     home, /tmp, the Go caches) is wiped at the start of every boot; only the nix store outlives a
#     boot, and a job writes it only through the daemon, as an untrusted user, with the sandbox on.
#
# THE WRITABLE NIX STORE (UNPROVED). The service base gives an erofs read-only store.
# microvm.writableStoreOverlay mounts /nix/store as an overlay over it, with its upper layer on the data
# disk. The data disk is the launch's second drive, so a path inside it (not a volume of its own) is used,
# which needs /mnt/persistent mounted in the initrd (neededForBoot, below). NixOS itself makes the two
# directories (its rw-sysroot-nix-store unit, which requires the mounts of both paths: read from the
# evaluated initrd, not booted). The first boot on Node A settles it.
#
# Memory: the guest's root is a memory-backed filesystem, sized at half of RAM. Nix builds (the daemon's
# TMPDIR) and the job's /tmp are on the data disk, so the 8 GiB of the declaration are for processes and
# the page cache. Nothing here holds a host name, an address or a secret value.
{ config, lib, pkgs, ... }:
let
  chosen = import ./lib/choir-go.nix;
  choirGo = chosen pkgs;
  runnerPkg = pkgs.github-runner;
  buildTmp = "/var/lib/nix-build-tmp";
  stateDir = "/var/lib/builder";
  toolPath = lib.makeBinPath [ pkgs.coreutils ];
  # What a job finds on its PATH: the toolchain, nix, git, PostgreSQL 17 for the database tests (the tests
  # start their own cluster with initdb as the job's user), and the tools scripts/gates calls.
  jobPath = lib.makeBinPath [
    choirGo pkgs.git pkgs.nix pkgs.postgresql_17 pkgs.bash pkgs.coreutils pkgs.findutils pkgs.gnugrep
    pkgs.gnused pkgs.gawk pkgs.gnutar pkgs.gzip pkgs.xz pkgs.diffutils pkgs.gnumake pkgs.gcc pkgs.curl
    pkgs.python3 pkgs.jq pkgs.nodejs pkgs.util-linux pkgs.procps pkgs.cacert pkgs.openssh
  ];
  # At every boot: nothing of an earlier job survives (the data disk outlives the guest).
  wipe = pkgs.writeShellScript "builder-wipe" ''
    export PATH=${toolPath}
    set -eu
    rm -rf ${stateDir}
    mkdir -p -m 0700 ${stateDir}/runner ${stateDir}/home
    mkdir -p -m 0755 ${stateDir}/tmp
    chmod 1777 ${stateDir}/tmp
    chown -R runner:runner ${stateDir}/runner ${stateDir}/home
    chown root:root ${stateDir}
    chmod 0755 ${stateDir}
  '';
  # The config is read from the credentials directory and handed to the runner program as its
  # argument; it is single-use and already spent once the runner has connected.
  start = pkgs.writeShellScript "builder-runner-start" ''
    set -eu
    cfg="$(cat "$CREDENTIALS_DIRECTORY/jit-config")"
    exec ${runnerPkg}/bin/Runner.Listener run --startuptype service --jitconfig "$cfg"
  '';
in
{
  choirService = {
    workloadUnit = "choir-builder-runner.service";
    secrets = [ "jit-config" ];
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

  users.users.runner = { uid = 3811; group = "runner"; isSystemUser = true; home = "${stateDir}/home"; description = "the builder's runner and its jobs"; };
  users.groups.runner.gid = 3811;

  # --- the runner: one job, then the guest powers off
  systemd.services.choir-builder-runner = {
    description = "GitHub Actions JIT runner (one job)";
    wantedBy = [ "multi-user.target" ];
    wants = [ "network-online.target" ];
    after = [ "network-online.target" "run-choir\\x2dsecrets.mount" "nix-daemon.socket" "var-lib.mount" ];
    requires = [ "var-lib.mount" ];
    unitConfig = {
      SuccessAction = "poweroff";
      FailureAction = "poweroff";
    };
    environment = {
      HOME = "${stateDir}/home";
      RUNNER_ROOT = "${stateDir}/runner";
      PATH = lib.mkForce jobPath;
      TMPDIR = "/tmp";
      GOCACHE = "${stateDir}/runner/.gocache";
      GOMODCACHE = "${stateDir}/runner/.gomodcache";
      DOTNET_SYSTEM_GLOBALIZATION_INVARIANT = "1";
      SSL_CERT_FILE = "${pkgs.cacert}/etc/ssl/certs/ca-bundle.crt";
      NIX_SSL_CERT_FILE = "${pkgs.cacert}/etc/ssl/certs/ca-bundle.crt";
      NIX_CONFIG = "experimental-features = nix-command flakes";
    };
    serviceConfig = {
      Type = "simple";
      User = "runner";
      Group = "runner";
      LoadCredential = "jit-config:/run/choir-secrets/jit-config";
      ExecStartPre = "+${wipe}";
      ExecStart = "${start}";
      WorkingDirectory = "-${stateDir}/runner";
      Restart = "no";
      RuntimeMaxSec = "23400s"; # a job's own limit is 6 h; this is that and a half hour of start
      TimeoutStopSec = "30s";
      KillMode = "control-group";
      SendSIGKILL = true;
      # /tmp is on the data disk, wiped each boot (a PrivateTmp would be tmpfs-sized by the root)
      BindPaths = [ "${stateDir}/tmp:/tmp" "${stateDir}/tmp:/var/tmp" ];
      NoNewPrivileges = true;
      ProtectSystem = "strict";
      ReadWritePaths = [ stateDir ];
      ProtectHome = true;
      PrivateDevices = true;
      ProtectKernelTunables = true;
      ProtectKernelModules = true;
      ProtectControlGroups = true;
      LockPersonality = true;
      # the drive that holds the registration is the credential's source, not the job's
      InaccessiblePaths = [ "/run/choir-secrets" ];
      TasksMax = 16384;
      LimitNOFILE = 1048576;
    };
  };
}
