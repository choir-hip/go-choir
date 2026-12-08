# The third place: restic on both servers, alike (station B1 of
# docs/definitions/choir-durable-hosts-2026-12-08.md; owner, 2026-12-08: "Node A
# should have the same configuration as Node B").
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
#     it runs only an allowlist of read verbs (snapshots,
#     check, ls, stats, cat, find, diff) and refuses every option that redirects the
#     repository or the password, so no snapshot, pack, index or key in S3 is
#     changed or deleted through it (restic's own lock files aside);
#   go-choir-s3-backup-check, a oneshot on a timer that proves from THIS server
#     that the repository opens (`restic cat config`, bounded by a timeout) and
#     FAILS otherwise. A failed oneshot is what the host alert sweep mails
#     (scripts/node-b-host-alerts, `systemctl list-units --failed`), where the
#     sweep runs: today only on a home (nix/choir-home.nix). On a host that is
#     not home the failure is seen by `systemctl --failed` and the journal only:
#     a named residual of B1 (a site alert is station A2's).
#
# What it does not do: back anything up. Station B2 adds what is backed up, to
# this module. Nor has a restore from the repository been drilled (station B3).
# The existing nightly backup to the other server's append-only rest-server
# (nix/node-b.nix, offHostBackup) is unchanged and independent.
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

  wrapper = pkgs.writeShellScriptBin "choir-s3-restic" ''
    export PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.gnugrep ]}
    export CHOIR_S3_RESTIC_BIN=${pkgs.restic}/bin/restic
    ${builtins.readFile ../scripts/choir-s3-restic}
  '';
  check = pkgs.writeShellScript "go-choir-s3-backup-check" ''
    set -eu
    export CHOIR_S3_SECRETS_DIR="$CREDENTIALS_DIRECTORY"
    exec ${wrapper}/bin/choir-s3-restic --probe
  '';
in
{
  environment.systemPackages = [ pkgs.restic wrapper ];

  systemd.services.go-choir-s3-backup-check = {
    description = "go-choir S3 repository check (fails when this server cannot open the third place)";
    # A deploy must not cut a check in flight, and a check is never resumed.
    restartIfChanged = false;
    stopIfChanged = false;
    after = [ "network-online.target" ];
    wants = [ "network-online.target" ];
    serviceConfig = {
      Type = "oneshot";
      ExecStart = "${check}";
      # restic is given 90 s by the wrapper (then killed 5 s later); this is the
      # unit's own line above that.
      TimeoutStartSec = "3min";
      LoadCredential = [
        "repository:${secretsDir}/repository"
        "s3-credentials:${secretsDir}/s3-credentials"
        "restic-password:${secretsDir}/restic-password"
      ];
      Nice = 19;
      IOSchedulingClass = "idle";
      CPUWeight = 10;
      MemoryMax = "512M";
      # The off-host backup unit's hardening (nix/node-b.nix, offHostBackupUnit).
      PrivateTmp = true;
      NoNewPrivileges = true;
      ProtectHome = "tmpfs";
      ProtectSystem = "strict";
      ProtectKernelModules = true;
      ProtectKernelTunables = true;
      ProtectControlGroups = true;
      # Added for a root process that talks to the network and needs nothing else
      # (seat 1 of the B1 review). No system-call filter: not provable here.
      PrivateDevices = true;
      ProtectKernelLogs = true;
      CapabilityBoundingSet = "";
      RestrictAddressFamilies = [ "AF_INET" "AF_INET6" "AF_UNIX" ];
      LockPersonality = true;
      RestrictNamespaces = true;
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
}
