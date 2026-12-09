# PostgreSQL on the second server and in the third place (station P1 of
# docs/definitions/choir-durable-hosts-2026-12-08.md; the design and the choice of pgBackRest are in
# docs/design/postgres-standby-and-wal-archive-2026-12-08.md; owner, 2026-12-08, D2 and D8).
#
# Imported by nix/choir-site.nix, the one file both servers import (Node A's private configuration imports
# only choir-site.nix, choir-site-pins.nix and choir-site-seam.nix). It has no option: which half a host gets
# is its role: a home is the primary (mkDefault); a site is the standby only when its host imports nix/postgresql.nix and sets
# choirSeam.databasePeer.role = "standby" (Node A's private configuration). It does nothing on
# a host that does not import the seam (options ? choirSeam), because the seam owns the tunnel, nor on a host that
# runs no PostgreSQL (services.postgresql.enable is false: a site that is not a standby, or does not import
# nix/postgresql.nix). A site is the standby when its host sets choirSeam.databasePeer.role = "standby".
#
# Both roles: pgBackRest on the system path; `choir-pgbackrest` (the wrapper that names the config and the
# stanza); a unit that renders the pgBackRest config into /run from the B1 secrets before PostgreSQL (the
# credentials never enter the store); the replication check (scripts/choir-pg-replication-check) as a oneshot
# on a timer, which FAILS on lag, a missing slot, a failing archive or an old backup, and which the host alert
# sweep mails where the sweep runs (a home; a site has none yet: station A2's residual).
#
# Home (primary): the replication password
# generated on the host if absent; the stanza made once; a backup on a timer (a full on Sundays, an
# incremental otherwise); the seam's own settings (nix/choir-site-seam.nix) then open the tunnel to the peer.
# Site (standby): primary_conninfo over the seam with the password from a pgpass file rendered into /run from
# the copied replication password file; primary_slot_name; restore_command = pgbackrest archive-get (the
# fallback when the slot is gone); archive_mode is on here too but archives nothing while in recovery.
# PostgreSQL does not start on a site until the seed has FINISHED: ConditionPathExists is standby.signal, which
# the seed writes last (pg_basebackup writes PG_VERSION early, so a half copy would start as a primary). The seed
# (`choir-pg-standby-seed`, a lead's act, never run by activation) makes it. A promotion removes standby.signal, so
# a promoted site does not restart PostgreSQL by itself after a reboot until the next rebuild makes it the primary
# (the role flips with choirSite.isHome): promotion is the operator's act and this is its seam. Nothing here promotes.
{ config, lib, options, pkgs, ... }:
let
  site = config.choirSite;
  isHome = site.isHome;
  secretsDir = "/var/lib/go-choir/secrets";
  s3Dir = "${secretsDir}/s3-backup";
  replPwFile = "${secretsDir}/pg-replication-password";
  stanza = "choir";
  repoPath = "/choir-pgbackrest";
  drillBase = "/choir-pgbackrest-drill";
  confDir = "/run/choir-pgbackrest";
  lockDir = "/run/choir-pgbackrest-lock";
  stateDir = "/var/lib/choir-pgbackrest";
  gapFile = "${stateDir}/archive-gap";
  archiveLimit = 1024; # segments of 16 MiB: the archive backlog is bounded at 16 GiB of pg_wal (the slot's own bound is max_slot_wal_keep_size, 32 GiB)
  conf = "${confDir}/pgbackrest.conf";
  pgDir = "/run/choir-pg";
  pgpass = "${pgDir}/pgpass";
  slot = "choir_standby";
  pg = config.services.postgresql.package;
  dataDir = config.services.postgresql.dataDir;
  sockDir = "/run/postgresql";
  # Bounds of the alarm. Judgements, not measurements (the WAL rate and the loss window are measured at the
  # deployed proof, owner's D1): 256 MiB of WAL behind, 5 minutes of replay lag, 1 hour without an archived
  # segment (archive_timeout forces one every 5 minutes while there is WAL), 36 hours since a backup.
  lagBytes = 268435456;
  lagSeconds = 300;
  archiveMaxAge = 3600;
  backupMaxAge = 129600;
  # Disk the seed needs on the standby: 51 GB of databases is 48 GiB; 5 GiB of growth since it was measured;
  # up to 8 GiB of WAL streamed while the copy runs (the primary's wal_keep_size); then 20 GiB of margin.
  seedNeedGiB = 61;
  seedMarginGiB = 20;

  # The store name contains "pgbackrest" on purpose: with archive-check on (the default), pgBackRest 2.58
  # refuses a backup whose archive_command does not contain its binary name
  # (src/command/check/common.c:30, checkArchiveCommand), and the first full on home failed with
  # "ERROR: [068]: archive_command ... must contain pgbackrest". The wrapper does call pgbackrest's archive-push.
  archivePush = pkgs.writeShellScript "choir-pgbackrest-archive-push" ''
    export PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.findutils ]}
    export CHOIR_PGB_BIN=${pkgs.pgbackrest}/bin/pgbackrest CHOIR_PGB_CONF=${conf} CHOIR_PGB_STANZA=${stanza}
    export CHOIR_ARCHIVE_GAP_FILE=${gapFile} CHOIR_ARCHIVE_LIMIT=${toString archiveLimit}
    ${builtins.readFile ../scripts/choir-archive-push}
  '';
  pgb = pkgs.writeShellScriptBin "choir-pgbackrest" ''
    exec ${pkgs.pgbackrest}/bin/pgbackrest --config=${conf} --stanza=${stanza} "$@"
  '';
  renderer = pkgs.writeShellScript "choir-pgbackrest-conf" ''
    export PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.gnugrep ]}
    ${builtins.readFile ../scripts/choir-pgbackrest-conf}
  '';
  backupScript = pkgs.writeShellScript "go-choir-pgbackrest-backup" ''
    export PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.jq ]}
    export CHOIR_PGB=${pgb}/bin/choir-pgbackrest CHOIR_GAP_FILE=${gapFile}
    ${builtins.readFile ../scripts/choir-pgbackrest-backup}
  '';
  check = role: pkgs.writeShellScript "go-choir-pg-replication-check" ''
    export PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.gnugrep pkgs.jq pg ]}
    export CHOIR_PG_CHECK_ROLE=${role}
    export CHOIR_PG_PSQL='${pg}/bin/psql -X -At -F | -h ${sockDir} -d postgres'
    export CHOIR_PGB=${pgb}/bin/choir-pgbackrest
    export READY_MAX=64 GAP_FILE=${gapFile}
    export LAG_MAX_BYTES=${toString lagBytes} LAG_MAX_SECONDS=${toString lagSeconds}
    export ARCHIVE_MAX_AGE=${toString archiveMaxAge} BACKUP_MAX_AGE=${toString backupMaxAge} SLOT=${slot}
    ${builtins.readFile ../scripts/choir-pg-replication-check}
  '';
  drill = pkgs.writeShellScriptBin "choir-pg-restore-drill" ''
    export PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.gnugrep pkgs.gawk pkgs.util-linux pg pkgs.pgbackrest ]}
    export CHOIR_S3_SECRETS_DIR=${s3Dir} CHOIR_PGB_CONF_SCRIPT=${renderer}
    export CHOIR_PG_DRILL_REPO_BASE=${drillBase} CHOIR_PG_DRILL_PRODUCTION_PATH=${repoPath}
    ${builtins.readFile ../scripts/choir-pg-restore-drill}
  '';
  probe = pkgs.writeShellScriptBin "choir-pg-latency-probe" ''
    export PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.gnugrep pkgs.gnused pkgs.util-linux pkgs.iputils pg ]}
    export CHOIR_PROBE_PEER=${config.choirSeam.siteAddress}
    ${builtins.readFile ../scripts/choir-pg-latency-probe}
  '';
  seed = pkgs.writeShellScriptBin "choir-pg-standby-seed" ''
    export PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.gawk pkgs.util-linux pkgs.systemd pg ]}
    export CHOIR_PG_SEED_DATADIR=${dataDir} CHOIR_PG_SEED_HOST=${config.choirSeam.homeAddress} CHOIR_PG_SEED_PGPASS=${pgpass}
    export CHOIR_PG_SEED_SLOT=${slot} CHOIR_PG_SEED_NEED_GIB=${toString seedNeedGiB} CHOIR_PG_SEED_MARGIN_GIB=${toString seedMarginGiB}
    ${builtins.readFile ../scripts/choir-pg-standby-seed}
  '';

  # A root oneshot that renders the pgBackRest config into /run (readable by the postgres group only).
  confUnit = {
    description = "go-choir pgBackRest configuration (rendered into /run from the S3 secrets; nothing in the store)";
    wantedBy = [ "multi-user.target" ];
    before = [ "postgresql.service" ];
    unitConfig.RequiresMountsFor = "/var/lib/go-choir";
    # Bounded retry (B1): a secret that is not there at the first deploy (the owner's pgbackrest-cipher-pass, a region)
    # fails the render; it is tried again every 30 s for fifteen minutes, so a secret made in that time is picked up
    # with no act. After that the unit stays failed (the host alert sweep mails it) until a person has made the
    # secret and run `systemctl restart go-choir-pgbackrest-conf go-choir-pgbackrest-stanza`.
    startLimitIntervalSec = 3600;
    startLimitBurst = 30;
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      Restart = "on-failure";
      RestartSec = 30;
      User = "root";
      ExecStart = "${renderer} ${conf} ${repoPath} ${stanza} ${dataDir} ${sockDir} postgres";
      Environment = [ "CHOIR_S3_SECRETS_DIR=${s3Dir}" "CHOIR_PGB_LOCK_PATH=${lockDir}" ];
      ReadWritePaths = [ confDir ];
      ProtectSystem = "strict";
      PrivateTmp = true;
      NoNewPrivileges = true;
    };
  };
  # A postgres-user oneshot, idle priority.
  pgUser = {
    User = "postgres";
    Nice = 19;
    IOSchedulingClass = "idle";
    NoNewPrivileges = true;
    PrivateTmp = true;
    ProtectHome = true;
    ProtectSystem = "strict";
    ReadWritePaths = [ dataDir sockDir lockDir stateDir ];
  };
  checkUnits = role: cond: {
    systemd.services.go-choir-pg-replication-check = {
      description = "go-choir PostgreSQL replication and archive check (${role}; fails on lag, a lost slot, a failing archive or an old backup)";
      restartIfChanged = false;
      stopIfChanged = false;
      after = [ "postgresql.service" ];
      unitConfig = lib.optionalAttrs (cond != null) { ConditionPathExists = cond; };
      serviceConfig = pgUser // {
        Type = "oneshot";
        ExecStart = "${check role}";
        TimeoutStartSec = "2min";
        MemoryMax = "256M";
      };
    };
    systemd.timers.go-choir-pg-replication-check = {
      description = "go-choir PostgreSQL replication and archive check, every 2 minutes";
      wantedBy = [ "timers.target" ];
      timerConfig = { OnBootSec = "5min"; OnUnitInactiveSec = "2min"; AccuracySec = "10s"; Persistent = false; };
    };
  };
in
{
  config = lib.mkMerge [
    # The role default is its own piece, under the role's own condition: the seam derives choirPostgres.onSite
    # from the role, so the condition of everything else (which reads the server's enable, set from onSite) must
    # not guard the definition of the role (infinite recursion). Only a home is given a role: a site is a
    # standby when its host says so (choirSeam.databasePeer.role = "standby" and nix/postgresql.nix imported).
    (lib.mkIf (options ? choirSeam && isHome) {
      choirSeam.databasePeer.role = lib.mkDefault "primary";
    })
    (lib.mkIf (options ? choirSeam && config.services.postgresql.enable) (lib.mkMerge [
    {
      environment.systemPackages = [ pkgs.pgbackrest pgb drill ];
      # Both roles: archive_mode on archives only while the server is NOT in recovery, so the standby archives nothing
      # until it is promoted, and then straight away into the same stanza (one cluster, one system id). wal_log_hints
      # lets pg_rewind bring an old primary back as a standby (hosts-as-peers revision 8). Both need a restart of
      # PostgreSQL, the one the deploy already makes on home for archive_mode and max_wal_senders; a site has no
      # running PostgreSQL before the seed, so it restarts nothing.
      services.postgresql.settings = {
        archive_mode = "on";
        archive_timeout = 300;
        archive_command = "${archivePush} %p";
        wal_log_hints = "on";
      };
      systemd.tmpfiles.rules = [
        "d ${confDir} 0750 root postgres -"
        "d ${lockDir} 0770 postgres postgres -"
        "d ${stateDir} 0750 postgres postgres -"
      ];
      systemd.services.go-choir-pgbackrest-conf = confUnit;
      # PostgreSQL wants the config and does not require it: a missing secret must not stop the database
      # (the check then fails loudly, and archive_command fails visibly until the file exists).
      systemd.services.postgresql = {
        # archive_command runs inside this unit and writes the lock files and the gap latch.
        serviceConfig.ReadWritePaths = [ "-${lockDir}" "-${stateDir}" ];
        after = [ "go-choir-pgbackrest-conf.service" ];
        wants = [ "go-choir-pgbackrest-conf.service" ];
      };
    }

    # Home: the primary.
    (lib.mkIf isHome (lib.mkMerge [
      {
        choirSeam.databasePeer.replicationPasswordFile = lib.mkDefault replPwFile;
        # The replication password is made on this host, once, and never leaves it except by the operator's
        # copy to the standby. The roles unit (nix/postgresql.nix) refuses to run without the file.
        systemd.services.go-choir-pg-replication-password = {
          description = "go-choir PostgreSQL replication password (generated on the host if absent)";
          wantedBy = [ "multi-user.target" ];
          before = [ "go-choir-postgresql-roles.service" ];
          unitConfig.RequiresMountsFor = "/var/lib/go-choir";
          path = [ pkgs.coreutils pkgs.openssl ];
          serviceConfig = { Type = "oneshot"; RemainAfterExit = true; User = "root"; };
          script = ''
            set -eu
            umask 077
            install -d -m 0700 ${secretsDir}
            if [ ! -s ${replPwFile} ]; then
              openssl rand -hex 32 > ${replPwFile}.next
              mv -f ${replPwFile}.next ${replPwFile}
              echo "go-choir PostgreSQL replication password generated"
            fi
            chmod 0600 ${replPwFile}
          '';
        };
        systemd.services.go-choir-postgresql-roles = {
          after = [ "go-choir-pg-replication-password.service" ];
          wants = [ "go-choir-pg-replication-password.service" ];
        };
        # The stanza, once (idempotent): without it archive_command fails.
        systemd.services.go-choir-pgbackrest-stanza = {
          description = "go-choir pgBackRest stanza (created once; fails when S3 cannot be reached)";
          wantedBy = [ "multi-user.target" ];
          after = [ "postgresql.service" "go-choir-pgbackrest-conf.service" "network-online.target" ];
          # The config unit is wanted, not required (B1): a failed render must not keep this unit from starting
          # and retrying. Without the config the stanza-create fails by itself, and is tried again.
          wants = [ "network-online.target" "go-choir-pgbackrest-conf.service" ];
          requires = [ "postgresql.service" ];
          # Bounded retry: S3 or the secrets may not be ready at the first deploy. Ten tries a minute apart, then it
          # stays failed (the host alert sweep mails it) until a person acts.
          startLimitIntervalSec = 3600;
          startLimitBurst = 10;
          serviceConfig = pgUser // {
            Type = "oneshot";
            RemainAfterExit = true;
            Restart = "on-failure";
            RestartSec = 60;
            ExecStart = "${pgb}/bin/choir-pgbackrest stanza-create";
            TimeoutStartSec = "5min";
          };
        };
        systemd.services.go-choir-pgbackrest-backup = {
          description = "go-choir pgBackRest backup to S3 (a full when the stanza has none, on Sundays and after an archive gap; an incremental otherwise)";
          restartIfChanged = false;
          stopIfChanged = false;
          after = [ "go-choir-pgbackrest-stanza.service" ];
          requires = [ "go-choir-pgbackrest-stanza.service" ];
          serviceConfig = pgUser // {
            Type = "oneshot";
            ExecStart = "${backupScript}";
            TimeoutStartSec = "12h";
            MemoryMax = "1G";
            CPUWeight = 10;
          };
        };
        systemd.timers.go-choir-pgbackrest-backup = {
          description = "go-choir pgBackRest backup, daily";
          wantedBy = [ "timers.target" ];
          timerConfig = { OnCalendar = "*-*-* 03:30:00"; RandomizedDelaySec = "20min"; Persistent = false; };
        };
      }
      { environment.systemPackages = [ probe ]; }
      (checkUnits "primary" null)
    ]))

    # A site: the standby.
    (lib.mkIf (!isHome) (lib.mkMerge [
      {
        services.postgresql.settings = {
          primary_conninfo = "host=${config.choirSeam.homeAddress} port=5432 user=replicator passfile=${pgpass} application_name=${slot} sslmode=disable connect_timeout=10";
          primary_slot_name = slot;
          restore_command = ''${pgb}/bin/choir-pgbackrest archive-get %f "%p"'';
        };
        environment.systemPackages = [ seed ];
        systemd.tmpfiles.rules = [ "d ${pgDir} 0750 root postgres -" ];
        # No cluster of its own at activation: PostgreSQL waits for the seed to make the data directory.
        systemd.services.postgresql.unitConfig.ConditionPathExists = "${dataDir}/standby.signal";
        systemd.services.go-choir-postgresql-roles.unitConfig.ConditionPathExists = "${dataDir}/standby.signal";
        systemd.services.postgresql-setup.unitConfig.ConditionPathExists = "${dataDir}/standby.signal";
        # The password file is the primary's, copied here once by the operator; the pgpass is rendered from it
        # into /run for the postgres user.
        systemd.services.go-choir-pg-replication-pgpass = {
          description = "go-choir PostgreSQL replication pgpass (rendered into /run from the copied password file)";
          wantedBy = [ "multi-user.target" ];
          before = [ "postgresql.service" ];
          unitConfig.RequiresMountsFor = "/var/lib/go-choir";
          path = [ pkgs.coreutils ];
          serviceConfig = { Type = "oneshot"; RemainAfterExit = true; User = "root"; };
          script = ''
            set -eu
            [ -s ${replPwFile} ] || { echo "go-choir-pg-replication-pgpass: ${replPwFile} is missing or empty: copy the primary's replication password file here" >&2; exit 1; }
            pw="$(cat ${replPwFile})"
            case "$pw" in ""|*[!A-Za-z0-9]*) echo "go-choir-pg-replication-pgpass: the replication password is empty or not alphanumeric" >&2; exit 1 ;; esac
            umask 077
            printf '%s:5432:replication:replicator:%s\n' ${config.choirSeam.homeAddress} "$pw" > ${pgpass}.next
            chown postgres:postgres ${pgpass}.next
            mv -f ${pgpass}.next ${pgpass}
          '';
        };
        systemd.services.postgresql = {
          after = [ "go-choir-pg-replication-pgpass.service" ];
          wants = [ "go-choir-pg-replication-pgpass.service" ];
        };
      }
      (checkUnits "standby" "${dataDir}/standby.signal")
    ]))
  ]))
  ];
}
