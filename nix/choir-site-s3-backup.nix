# The third place: restic on both servers, alike (stations B1/B2/B3 of
# docs/definitions/choir-durable-hosts-2026-12-08.md and K11 D2b; owner,
# 2026-12-08: "Node A should have the same configuration as Node B").
#
# ONE module for both servers. It is imported by nix/choir-site.nix, the one file
# both servers import (Node B through nix/node-b.nix and nix/choir-home.nix; Node
# A's private configuration imports exactly choir-site.nix, choir-site-pins.nix
# and choir-site-seam.nix, read on the host 2026-12-08, and NOT choir-host.nix),
# so neither host can carry a copy of its own. The file's name matches
# nix/choir-site*.nix, which the guest content digest and the deploy classifier
# both treat as a host-only site module. It has no
# option and no condition: a host that imports it has all of it, as a home and as
# a site. Evaluated for both by scripts/test-s3-backup-eval.py.
#
# What it gives each server:
#   restic on the system path;
#   `choir-s3-restic`, the wrapper (scripts/choir-s3-restic) that loads the S3
#     repository, the credentials and the password from the secrets directory
#     below and runs restic against that repository, never printing a secret;
#     it runs only an allowlist of read, backup, restore, and stale-lock verbs
#     (snapshots, check, ls, stats, find, diff, backup, restore, unlock without
#     --remove-all, and `cat config`) and refuses every option that redirects
#     the repository, password, TLS, or options;
#   `choir-s3-backup` (scripts/choir-s3-backup) and `choir-s3-restore-drill`
#     (scripts/choir-s3-restore-drill), both driving `choir-s3-restic`;
#   go-choir-s3-backup-check, a oneshot on a 6h timer that proves from THIS
#     server that the repository opens (`restic --no-lock --no-cache cat config`);
#   go-choir-s3-backup, a daily oneshot backing up local VM data.img reflink
#     clones (excluding service VMs and moved-VM placeholders), SQLite .backup
#     copies + deletion ledger (when present), and host state trees to S3;
#   go-choir-s3-backup-verify, a weekly oneshot running `choir-s3-backup verify`
#     (`choir-s3-restic check --read-data-subset=1%`);
#   go-choir-s3-backup-freshness, a oneshot on a 6h timer that fails when
#     status.json is missing, stale (last good backup over 36 h old), or its
#     last run failed, so a missed Persistent=false backup becomes a failed
#     unit the host alert sweep mails.
#
# The existing nightly backup to the other server's append-only rest-server
# (nix/node-b.nix, offHostBackup) stays in place until B2/B3 restore drill is
# verified green on staging (K11 rollback & owner ruling D7).
#
# The secrets (outside git; made by the owner, the same on both servers):
#   /var/lib/go-choir/secrets/s3-backup/{repository,s3-credentials,restic-password}
# (three files, root only, the same on both servers; there is no `bucket` file)
# The format the wrapper assumes of them is written in one place, the header of
# scripts/choir-s3-restic. They are read at run time through the unit's
# LoadCredential; nothing of them is ever in the store.
{ config, lib, pkgs, ... }:
let
  secretsDir = "/var/lib/go-choir/secrets/s3-backup";
  stateDir = "/var/lib/go-choir/s3-backup";
  s3Credentials = [
    "repository:${secretsDir}/repository"
    "s3-credentials:${secretsDir}/s3-credentials"
    "restic-password:${secretsDir}/restic-password"
  ];

  wrapper = pkgs.writeShellScriptBin "choir-s3-restic" ''
    export PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.gnugrep ]}
    export CHOIR_S3_RESTIC_BIN=${pkgs.restic}/bin/restic
    ${builtins.readFile ../scripts/choir-s3-restic}
  '';
  backupTool = pkgs.writeShellScriptBin "choir-s3-backup" ''
    export PATH=${lib.makeBinPath [ wrapper pkgs.coreutils pkgs.gnugrep pkgs.gnused pkgs.gawk pkgs.findutils pkgs.util-linux pkgs.jq pkgs.sqlite pkgs.systemd pkgs.inetutils ]}
    ${builtins.readFile ../scripts/choir-s3-backup}
  '';
  drillTool = pkgs.writeShellScriptBin "choir-s3-restore-drill" ''
    export PATH=${lib.makeBinPath [ wrapper pkgs.coreutils pkgs.findutils pkgs.jq pkgs.e2fsprogs ]}
    ${builtins.readFile ../scripts/choir-s3-restore-drill}
  '';
  check = pkgs.writeShellScript "go-choir-s3-backup-check" ''
    set -eu
    export CHOIR_S3_SECRETS_DIR="$CREDENTIALS_DIRECTORY"
    exec ${wrapper}/bin/choir-s3-restic --probe
  '';

  unitHardening = {
    PrivateTmp = true;
    NoNewPrivileges = true;
    ProtectHome = "tmpfs";
    ProtectSystem = "strict";
    ProtectKernelModules = true;
    ProtectKernelTunables = true;
    ProtectControlGroups = true;
    PrivateDevices = true;
    ProtectKernelLogs = true;
    CapabilityBoundingSet = "";
    RestrictAddressFamilies = [ "AF_INET" "AF_INET6" "AF_UNIX" ];
    LockPersonality = true;
    RestrictNamespaces = true;
  };
in
{
  environment.systemPackages = [ pkgs.restic wrapper backupTool drillTool ];

  systemd.services.go-choir-s3-backup-check = {
    description = "go-choir S3 repository check (fails when this server cannot open the third place)";
    # A deploy must not cut a check in flight, and a check is never resumed.
    restartIfChanged = false;
    stopIfChanged = false;
    after = [ "network-online.target" ];
    wants = [ "network-online.target" ];
    serviceConfig = unitHardening // {
      Type = "oneshot";
      ExecStart = "${check}";
      # restic is given 90 s by the wrapper (then killed 5 s later); this is the
      # unit's own line above that.
      TimeoutStartSec = "3min";
      LoadCredential = s3Credentials;
      Nice = 19;
      IOSchedulingClass = "idle";
      CPUWeight = 10;
      MemoryMax = "512M";
    };
  };

  systemd.timers.go-choir-s3-backup-check = {
    description = "go-choir S3 repository check, every 6 hours";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnBootSec = "15min";
      OnUnitActiveSec = "6h";
      AccuracySec = "1min";
      # A missed check is not replayed at boot (CLAUDE.md, Restarts); the next one is current.
      Persistent = false;
    };
  };

  systemd.services.go-choir-s3-backup = {
    description = "go-choir daily encrypted backup to S3 (restic, append-only)";
    restartIfChanged = false;
    stopIfChanged = false;
    after = [ "network-online.target" ];
    wants = [ "network-online.target" ];
    serviceConfig = unitHardening // {
      # Override CapabilityBoundingSet from "" because jailed VM data.img files
      # are owned by per-VM UIDs (900xxx:900xxx, mode 0600) and service DBs/artifacts
      # are owned by service UIDs; root needs CAP_DAC_READ_SEARCH/CAP_DAC_OVERRIDE
      # to read and reflink-clone them while keeping all other hardening intact.
      CapabilityBoundingSet = [ "CAP_DAC_READ_SEARCH" "CAP_DAC_OVERRIDE" ];
      Type = "oneshot";
      ExecStart = "${backupTool}/bin/choir-s3-backup backup";
      TimeoutStartSec = "8h";
      LoadCredential = s3Credentials;
      StateDirectory = "go-choir/s3-backup";
      StateDirectoryMode = "0700";
      ReadWritePaths = [ "-${stateDir}" ];
      Nice = 19;
      IOSchedulingClass = "idle";
      CPUWeight = 10;
      IOWeight = 10;
      MemoryHigh = "8G";
      MemoryMax = "10G";
      MemorySwapMax = "0";
      OOMScoreAdjust = 1000;
      OOMPolicy = "continue";
      Environment = [ "GOMEMLIMIT=7GiB" "GOGC=50" ];
    };
  };

  systemd.timers.go-choir-s3-backup = {
    description = "Daily encrypted S3 backup";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = "*-*-* 03:30:00 UTC";
      RandomizedDelaySec = "15m";
      Persistent = false;
    };
  };

  systemd.services.go-choir-s3-backup-verify = {
    description = "go-choir weekly S3 backup verification (restic check --read-data-subset=1%)";
    restartIfChanged = false;
    stopIfChanged = false;
    after = [ "network-online.target" ];
    wants = [ "network-online.target" ];
    serviceConfig = unitHardening // {
      Type = "oneshot";
      ExecStart = "${backupTool}/bin/choir-s3-backup verify";
      TimeoutStartSec = "8h";
      LoadCredential = s3Credentials;
      StateDirectory = "go-choir/s3-backup";
      StateDirectoryMode = "0700";
      ReadWritePaths = [ "-${stateDir}" ];
      Nice = 19;
      IOSchedulingClass = "idle";
      CPUWeight = 10;
      IOWeight = 10;
      MemoryHigh = "8G";
      MemoryMax = "10G";
      MemorySwapMax = "0";
      OOMScoreAdjust = 1000;
      OOMPolicy = "continue";
      Environment = [ "GOMEMLIMIT=7GiB" "GOGC=50" "GOMAXPROCS=2" ];
    };
  };

  systemd.timers.go-choir-s3-backup-verify = {
    description = "Weekly S3 backup verification";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = "Sun *-*-* 07:00:00 UTC";
      RandomizedDelaySec = "30m";
      Persistent = false;
    };
  };

  systemd.services.go-choir-s3-backup-freshness = {
    description = "go-choir S3 backup freshness check (fails when the last good backup is stale or the last run failed)";
    restartIfChanged = false;
    stopIfChanged = false;
    after = [ "network-online.target" ];
    wants = [ "network-online.target" ];
    serviceConfig = unitHardening // {
      Type = "oneshot";
      ExecStart = "${backupTool}/bin/choir-s3-backup freshness";
      TimeoutStartSec = "1min";
      # Least privilege: freshness reads local status.json only and never calls restic or S3.
      StateDirectory = "go-choir/s3-backup";
      StateDirectoryMode = "0700";
      ReadWritePaths = [ "-${stateDir}" ];
      Nice = 19;
      IOSchedulingClass = "idle";
      CPUWeight = 10;
    };
  };

  systemd.timers.go-choir-s3-backup-freshness = {
    description = "go-choir S3 backup freshness check, every 6 hours";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnBootSec = "20min";
      OnUnitActiveSec = "6h";
      Persistent = false;
    };
  };
}
