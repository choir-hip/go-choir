# PostgreSQL for the host data system (docs/design/data-system-build-sheet-2026-10-30.md,
# decision 11). One cluster, two databases (control, graph), one application
# role (choir) whose password lives in /var/lib/go-choir/secrets/pg-app-password
# and reaches services through systemd LoadCredential (internal/dbcred.ApplyPGDSN).
#
# This module is self-contained and additive: it installs and configures
# PostgreSQL and the role, and nothing else depends on it. The Go services
# are wired to it (CHOIR_PG_CONTROL_DSN / CHOIR_PG_GRAPH_DSN, LoadCredential,
# After=) in nix/node-b.nix at the cutover, not here.
#
# Rollback: remove the import line in node-b.nix and deploy. The data
# directory (/var/lib/postgresql) is left in place.
#
# The database for a peer host (streaming replication over the tunnel) is
# declared in nix/choir-site-seam.nix, which owns the tunnel's addresses,
# interface and fences (choirSeam.databasePeer). This file only offers it
# the four places that were fixed here: the listen addresses, the
# authentication lines, the replication role's password file and the
# run-time standby guard. With nothing set they add nothing, and the
# evaluated unit and configuration are byte for byte what they were.
{ config, lib, pkgs, ... }:
let
  cfg = config.choirPostgres;
  pg = pkgs.postgresql_17;
  appUser = "choir";
  databases = [ "control" "graph" ];
  # Databases that hold vectors. CREATE EXTENSION vector needs a superuser
  # (pgvector is not a trusted extension), so it is made here, as postgres;
  # corpusd's migration only checks it is there.
  vectorDatabases = [ "graph" ];
  secretsDir = "/var/lib/go-choir/secrets";
  passwordFile = "${secretsDir}/pg-app-password";
in
{
  imports = [ ./choir-postgres-options.nix ];

  # A home runs it (choirSite.isHome, nix/choir-site.nix); a host in its site
  # form runs it only as the standby of home's database (choirPostgres.onSite,
  # which the seam sets from choirSeam.databasePeer.role). Otherwise importing this file defines nothing.
  config = lib.mkIf (config.choirSite.isHome || config.choirPostgres.onSite) {
  services.postgresql = {
    enable = true;
    package = pg;
    # Loopback TCP for the services (password, scram) plus the unix socket
    # for local maintenance as the postgres OS user.
    enableTCPIP = true;
    settings = {
      listen_addresses = lib.mkForce (lib.concatStringsSep "," ([ "127.0.0.1" ] ++ cfg.extraListenAddresses));
      port = 5432;
      unix_socket_directories = "/run/postgresql";
      max_connections = 200;
      # 512 MB, not 1 GB (2026-11-01): shared buffers are pinned shmem that
      # double-caches the OS page cache, which is reclaimable and already
      # serves most reads of the 18 GB control database (89% buffer hits).
      shared_buffers = "512MB";
      wal_compression = "on";
      # Durability first: a committed event survives a power cut.
      synchronous_commit = "on";
      password_encryption = "scram-sha-256";
    };
    authentication = lib.mkForce (''
      # TYPE  DATABASE  USER      ADDRESS        METHOD
      local   all       postgres                 peer
      local   all       all                      peer
      host    all       ${appUser}  127.0.0.1/32 scram-sha-256
      host    all       ${appUser}  ::1/128      scram-sha-256
    '' + cfg.extraAuthentication);
    # pgvector for corpusd's vectors (docs/reference/EMBEDDINGGEMMA.md,
    # "The server"). The package change restarts PostgreSQL once on the
    # deploy that adds it.
    extensions = ps: [ ps.pgvector ];
    ensureDatabases = databases;
    ensureUsers = [{ name = appUser; }];
  };

  # A cgroup's memory limit counts the page cache of the files it reads (cgroup
  # v2, memory.stat "file"), so this is also how much of the databases may stay
  # in memory. At 4 GiB on Node B primary (choirSite.isHome), with 35 GB of
  # databases, the kernel dropped and read again 71 MB/s mean (106 TB refaulted
  # in 15 days) while 20 GiB of the host was free for cache
  # (docs/problems/postgres-page-cache-is-capped-at-4-gib-2026-12-25.md).
  # MemoryHigh=8G starts reclaiming PostgreSQL's cache before competing with
  # guests or hitting vmctl's admission floor; MemoryMax=12G caps a runaway.
  # Standby sites (choirPostgres.onSite, e.g. Node A shared 31 GiB host running
  # WAL replay only) stay at 4G unchanged.
  systemd.services.postgresql.serviceConfig =
    if config.choirSite.isHome then {
      MemoryHigh = "8G";
      MemoryMax = "12G";
    } else {
      MemoryMax = "4G";
    };

  # The application password and the role/database setup, idempotent on every
  # start. The password is generated once (hex, 0600, never printed) and set
  # through stdin, never a command line. Databases are created and owned here
  # as well, so the result does not depend on the order of the module's own
  # ensure* steps.
  systemd.services.go-choir-postgresql-roles = {
    description = "go-choir PostgreSQL application role, password and databases";
    wantedBy = [ "multi-user.target" ];
    after = [ "postgresql.service" "postgresql-setup.service" ];
    requires = [ "postgresql.service" ];
    path = [ pkgs.coreutils pkgs.openssl pkgs.util-linux pg ];
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      User = "root";
    };
    script = ''
      set -euo pipefail${lib.optionalString cfg.guardRecovery ''

      # A standby is read-only: the password, the role and the databases were
      # replicated from the primary, and every statement below would fail the
      # unit. The server's own answer decides, never a file: the query is a
      # statement of its own, so under set -e any failure of runuser or psql
      # fails the unit with its message (it is not read as "in recovery"). A
      # promoted server answers f, so the unit then behaves as on a primary; it
      # does not run by itself on promotion, the operator restarts it.
      state="$(runuser -u postgres -- psql -X -At -h /run/postgresql -d postgres -c 'SELECT pg_is_in_recovery()')"
      case "$state" in
        t) echo "go-choir-postgresql-roles: this server is in recovery (a standby): nothing to do"; exit 0 ;;
        f) ;;
        *) echo "go-choir-postgresql-roles: pg_is_in_recovery() answered '$state', not t or f" >&2; exit 1 ;;
      esac''}
      install -d -m 0700 -o root -g root ${secretsDir}
      if [ ! -s ${passwordFile} ]; then
        ( umask 077
          openssl rand -hex 32 > ${passwordFile}.next
          mv -f ${passwordFile}.next ${passwordFile} )
        echo "go-choir PostgreSQL application password generated"
      fi
      chmod 0600 ${passwordFile}
      pw="$(cat ${passwordFile})"
      case "$pw" in ""|*[!A-Za-z0-9]*) echo "pg-app-password is empty or not alphanumeric" >&2; exit 1 ;; esac
      runuser -u postgres -- psql -X -q -v ON_ERROR_STOP=1 -h /run/postgresql -d postgres <<EOF >/dev/null
      SELECT 'CREATE ROLE ${appUser} LOGIN' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '${appUser}') \gexec
      ALTER ROLE ${appUser} WITH LOGIN PASSWORD '$pw';
      ${lib.concatMapStringsSep "\n" (db: ''
      SELECT 'CREATE DATABASE ${db} OWNER ${appUser}' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = '${db}') \gexec
      ALTER DATABASE ${db} OWNER TO ${appUser};
      '') databases}
      EOF
      ${lib.concatMapStringsSep "\n" (db: ''
      # An optional extension never fails the switch or the unit: a failure is
      # logged loudly (the journal; corpusd reports the missing extension and
      # backs off, and scripts/status-vectors shows it) and the unit goes on.
      if ! runuser -u postgres -- psql -X -q -v ON_ERROR_STOP=1 -h /run/postgresql -d ${db} -c 'CREATE EXTENSION IF NOT EXISTS vector' >/dev/null; then
        echo "go-choir-postgresql-roles: CREATE EXTENSION vector FAILED in ${db}: vectors stay off until it succeeds (is pgvector in the running server's package?)" >&2
      fi
      '') vectorDatabases}${lib.optionalString (cfg.replicationPasswordFile != null) ("\n" + ''
      # The one role the peer's standby connects as; hba admits it to the
      # replication pseudo-database only, from the peer's tunnel address only.
      rpw_file=${lib.escapeShellArg cfg.replicationPasswordFile}
      if [ ! -s "$rpw_file" ]; then
        echo "go-choir-postgresql-roles: $rpw_file is missing or empty: the replication role is not made" >&2
        exit 1
      fi
      rpw="$(cat "$rpw_file")"
      case "$rpw" in ""|*[!A-Za-z0-9]*) echo "go-choir-postgresql-roles: the replication password is empty or not alphanumeric" >&2; exit 1 ;; esac
      runuser -u postgres -- psql -X -q -v ON_ERROR_STOP=1 -h /run/postgresql -d postgres <<EOF >/dev/null
      SELECT 'CREATE ROLE replicator LOGIN REPLICATION' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'replicator') \gexec
      ALTER ROLE replicator WITH LOGIN REPLICATION PASSWORD '$rpw';
      EOF
      '')}
      echo "go-choir PostgreSQL role ${appUser} and databases ${lib.concatStringsSep ", " databases} ensured"
    '';
  };
  };
}
