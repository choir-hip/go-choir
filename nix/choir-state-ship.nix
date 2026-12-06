# State shipping (docs/design/multi-host-2026-12-02.md, "The standby: one state
# subvolume, shipped as snapshots"; operator page docs/reference/STATE-SHIP.md;
# program internal/stateship, cmd/stateship).
#
# Importing this module defines options and nothing else. A host that sets
# choirStateShip.role to "source" or "replica" gets the machinery below; with
# role "none" (the default) the host's evaluated system is what it was. No host
# in this repository sets a role yet: the host that does so does it together with
# moving its state into the subvolume.
#
# SOURCE (home): an unprivileged account, "stateship", whose three ssh keys
# are each restricted to one command, admitted from the peer's tunnel address
# only; the reaper timer; the lock lives in the snapshots directory. The
# account is not root: btrfs send and snapshot need root, so each forced
# command is `sudo -n <program> -config <file> <subcommand>`, and the sudo
# rule names exactly those three command lines (sudo matches arguments
# exactly when a rule names them), and keeps one environment variable,
# SSH_ORIGINAL_COMMAND, which the program parses with an exact grammar and
# which never reaches a shell (sshd runs the account's shell on the fixed
# command string; the argument is only in the environment). The alternative,
# root with forced commands, would turn on key login for root; this keeps
# sshd's root policy as it is, and a stolen key can run these three commands
# and no others. The ssh port is opened on the tunnel interface for the peer
# alone (choirSeam.extraPeerTcpPorts).
#
# REPLICA: the pull timer (every 15 minutes after the last pass ended, one at
# a time, no start timeout: a full send takes hours), the daily rehearsal, and
# a once-a-minute check unit that FAILS while a reading is bad (no progress
# in a send, the newest complete snapshot older than 45 minutes when none is
# in progress, a key manifest mismatch, a failed rehearsal). A failed unit is
# what the host alert sweep (scripts/node-b-host-alerts) mails; that sweep is
# part of Node B's configuration, not of choir-site.nix, so a replica host that
# does not run it needs it before these units can reach the owner.
{ config, options, lib, pkgs, ... }:
let
  cfg = config.choirStateShip;
  src = cfg.source;
  rep = cfg.replica;
  isSource = cfg.role == "source";
  isReplica = cfg.role == "replica";

  stateship = (pkgs.buildGoModule.override { go = config.choirSeam.go; }) {
    pname = "choir-stateship";
    version = "0.1.0";
    src = lib.cleanSourceWith {
      src = ../.;
      filter = path: type:
        let rel = lib.removePrefix (toString ../. + "/") (toString path);
        in
        (type == "directory" && (rel == "cmd" || rel == "internal" || lib.hasPrefix "cmd/stateship" rel || lib.hasPrefix "internal/" rel))
        || rel == "go.mod" || rel == "go.sum"
        || (type != "directory" && !(lib.hasSuffix "_test.go" rel)
          && (lib.hasPrefix "cmd/stateship/" rel || lib.hasPrefix "internal/" rel));
    };
    subPackages = [ "cmd/stateship" ];
    vendorHash = config.choirSeam.vendorHash;
    env.CGO_ENABLED = "0";
    doCheck = false; # tests run in CI (internal/stateship)
  };

  program = "${cfg.package}/bin/stateship";

  # The file the program reads: seconds and whole GiB (internal/stateship/config.go).
  configText = builtins.toJSON ({
    key_dirs = cfg.keyDirs;
    peer = cfg.peerAddress;
    ssh_port = cfg.sshPort;
    btrfs_bin = "${pkgs.btrfs-progs}/bin/btrfs";
    systemctl_bin = "${config.systemd.package}/bin/systemctl";
  } // lib.optionalAttrs isSource {
    state_path = cfg.statePath;
    snapshots_path = src.snapshotsPath;
    floor_gib = src.floorGiB;
    reap_margin_gib = src.reapMarginGiB;
    rate_mib_per_sec = src.rateMiBPerSec;
    confirmed_alert_hours = src.confirmedAlertHours;
    send_idle_minutes = src.sendIdleMinutes;
  } // lib.optionalAttrs isReplica {
    replica_root = rep.root;
    ssh_user = src.account;
    send_key = rep.sendKeyFile;
    confirm_key = rep.confirmKeyFile;
    manifest_key = rep.manifestKeyFile;
    known_hosts = rep.knownHostsFile;
    floor_gib = rep.floorGiB;
    full_send_gib = rep.fullSendGiB;
    keep_four_hourly = rep.keepFourHourly;
    keep_daily = rep.keepDaily;
    stall_minutes = rep.stallMinutes;
    stale_minutes = rep.staleMinutes;
    no_progress_minutes = rep.noProgressMinutes;
    pg_data_rel = rep.pg.dataRel;
    pg_port = rep.pg.port;
    pg_uid = rep.pg.uid;
    pg_gid = rep.pg.gid;
    pg_bin = "${rep.pg.package}/bin";
    pg_superuser = rep.pg.superuser;
    artifacts_rel = rep.artifactsRel;
    sqlite_dirs = rep.sqliteDirs;
    recovery_minutes = rep.recoveryMinutes;
    structure_minutes = rep.structureMinutes;
    tape_sample = rep.tapeSample;
    rehearsal_max_age_hours = rep.rehearsalMaxAgeHours;
    max_send_hours = rep.maxSendHours;
    netns_name = rep.netnsName;
    ssh_bin = "${pkgs.openssh}/bin/ssh";
    ip_bin = "${pkgs.iproute2}/bin/ip";
    setpriv_bin = "${pkgs.util-linux}/bin/setpriv";
  });
  configFile = pkgs.writeText "stateship.json" configText;

  forced = sub: "${program} -config ${configFile} ${sub}";
  sudo = "/run/wrappers/bin/sudo";
  keyOk = k: builtins.match "ssh-ed25519 [A-Za-z0-9+/]+={0,2}( [A-Za-z0-9@._-]+)?" k != null;
  entry = sub: key: ''restrict,from="${cfg.peerAddress}",command="${sudo} -n ${forced sub}" ${key}'';
  v4 = a: builtins.match "([0-9]{1,3})\\.([0-9]{1,3})\\.([0-9]{1,3})\\.([0-9]{1,3})" a != null;
  abs = p: p != null && lib.hasPrefix "/" p;
  within = dir: p: p == dir || lib.hasPrefix (dir + "/") p;
  sshPort = cfg.sshPort;
in
{
  options.choirStateShip = {
    role = lib.mkOption {
      type = lib.types.enum [ "none" "source" "replica" ];
      default = "none";
      description = "none: this module adds nothing. source: home, which holds the state subvolume. replica: the host that receives it.";
    };
    package = lib.mkOption {
      type = lib.types.package;
      default = stateship;
      defaultText = lib.literalExpression "built from cmd/stateship with choirSeam.go and choirSeam.vendorHash";
      description = "The stateship program.";
    };
    configFile = lib.mkOption {
      type = lib.types.path;
      readOnly = true;
      internal = true;
      default = configFile;
      description = "The generated configuration (for the evaluation test).";
    };
    configText = lib.mkOption {
      type = lib.types.str;
      readOnly = true;
      internal = true;
      default = configText;
      description = "The generated configuration's text (for the evaluation test).";
    };
    statePath = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      description = "Source: the state subvolume's mount point (absolute).";
    };
    keyDirs = lib.mkOption {
      type = lib.types.attrsOf lib.types.str;
      default = { };
      description = "Label to directory of this host's key files, compared between the two hosts by name, checksum, numeric owner and mode (never content). The labels are the same on both hosts.";
    };
    sshPort = lib.mkOption {
      type = lib.types.port;
      default = lib.head (config.services.openssh.ports ++ [ 22 ]);
      defaultText = lib.literalExpression "the first of services.openssh.ports, else 22";
      description = "The source's sshd port: opened to the peer on the tunnel on a source, and dialled by the replica.";
    };
    peerAddress = lib.mkOption {
      type = lib.types.str;
      default = if config.choirSite.isHome then config.choirSeam.siteAddress else config.choirSeam.homeAddress;
      defaultText = lib.literalExpression "the other end of the tunnel (choirSeam.siteAddress on home, homeAddress on a site)";
      description = "The peer's tunnel address: the only address the source's keys are admitted from, and the address the replica connects to.";
    };
    source = {
      account = lib.mkOption { type = lib.types.str; default = "stateship"; description = "The unprivileged account the replica's keys log in as."; };
      snapshotsPath = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        description = "Directory for the snapshots (absolute), on the state subvolume's filesystem and outside the subvolume.";
      };
      floorGiB = lib.mkOption { type = lib.types.ints.positive; default = 60; description = "Free space below which a send is refused."; };
      reapMarginGiB = lib.mkOption { type = lib.types.ints.positive; default = 40; description = "The reaper drops the confirmed snapshot when free space is below the floor plus this."; };
      rateMiBPerSec = lib.mkOption { type = lib.types.ints.unsigned; default = 64; description = "Rate limit of the send stream in MiB per second (0: none)."; };
      sendIdleMinutes = lib.mkOption { type = lib.types.ints.positive; default = 15; description = "A send stream with no completed write for this long is killed (the peer stopped reading)."; };
      confirmedAlertHours = lib.mkOption { type = lib.types.ints.positive; default = 24; description = "The reaper unit fails when no pass has been confirmed for this long."; };
      authorizedKeys = {
        send = lib.mkOption { type = lib.types.str; description = "Public half (ssh-ed25519) of the replica's send key. No default."; };
        confirm = lib.mkOption { type = lib.types.str; description = "Public half of the replica's confirm key. No default."; };
        manifest = lib.mkOption { type = lib.types.str; description = "Public half of the replica's manifest key. No default."; };
      };
    };
    replica = {
      root = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        description = "Directory (on a btrfs filesystem) holding staging/, complete/, rehearsal/ and the status file.";
      };
      sendKeyFile = lib.mkOption { type = lib.types.str; default = "/var/lib/go-choir/secrets/stateship/send"; description = "Private key for the send command, generated on the replica."; };
      confirmKeyFile = lib.mkOption { type = lib.types.str; default = "/var/lib/go-choir/secrets/stateship/confirm"; description = "Private key for the confirm command."; };
      manifestKeyFile = lib.mkOption { type = lib.types.str; default = "/var/lib/go-choir/secrets/stateship/manifest"; description = "Private key for the manifest command."; };
      knownHostsFile = lib.mkOption { type = lib.types.str; default = "/var/lib/go-choir/secrets/stateship/known_hosts"; description = "The source's host key, checked strictly."; };
      fullSendGiB = lib.mkOption { type = lib.types.ints.positive; default = 320; description = "Free space a full send needs in staging (the state's size with headroom)."; };
      floorGiB = lib.mkOption { type = lib.types.ints.positive; default = 60; description = "Free space kept after a full send."; };
      keepFourHourly = lib.mkOption { type = lib.types.ints.positive; default = 6; description = "Four-hourly snapshots kept."; };
      keepDaily = lib.mkOption { type = lib.types.ints.positive; default = 3; description = "Daily snapshots kept."; };
      stallMinutes = lib.mkOption { type = lib.types.ints.positive; default = 15; description = "A transfer with no byte for this long is killed (there is no wall-clock limit)."; };
      staleMinutes = lib.mkOption { type = lib.types.ints.positive; default = 45; description = "With no send in progress, the newest complete snapshot older than this is alerted."; };
      noProgressMinutes = lib.mkOption { type = lib.types.ints.positive; default = 30; description = "A send in progress with no progress for this long is alerted."; };
      pg = {
        package = lib.mkOption { type = lib.types.package; default = pkgs.postgresql_17; defaultText = lib.literalExpression "pkgs.postgresql_17"; description = "PostgreSQL for the rehearsal: the same major version and the same extensions (pgvector) as the source."; };
        dataRel = lib.mkOption { type = lib.types.str; default = "postgresql/17"; description = "The data directory, relative to a snapshot's root."; };
        port = lib.mkOption { type = lib.types.port; default = 54329; description = "The rehearsal's port (inside a network namespace with no route out)."; };
        uid = lib.mkOption { type = lib.types.ints.unsigned; description = "Numeric owner of the data directory, the same on both hosts. No default."; };
        gid = lib.mkOption { type = lib.types.ints.unsigned; description = "Numeric group of the data directory. No default."; };
        superuser = lib.mkOption { type = lib.types.str; default = "postgres"; description = "The cluster's superuser."; };
      };
      artifactsRel = lib.mkOption { type = lib.types.str; default = "platform-artifacts"; description = "The file store, relative to a snapshot's root."; };
      sqliteDirs = lib.mkOption { type = lib.types.listOf lib.types.str; default = [ ]; description = "Directories (relative to a snapshot's root) searched for *.db files to integrity-check."; };
      recoveryMinutes = lib.mkOption { type = lib.types.ints.positive; default = 30; description = "Time box for the rehearsal's crash recovery."; };
      structureMinutes = lib.mkOption { type = lib.types.ints.positive; default = 120; description = "Time box for the structure check (a timeout is inconclusive, not a failure)."; };
      tapeSample = lib.mkOption { type = lib.types.ints.unsigned; default = 3; description = "Computers whose tape is read in full by the rehearsal."; };
      rehearsalMaxAgeHours = lib.mkOption { type = lib.types.ints.positive; default = 36; description = "No rehearsal finished in this long (or none since the first pass) is alerted."; };
      maxSendHours = lib.mkOption { type = lib.types.ints.positive; default = 24; description = "A pass in progress longer than this, or no complete snapshot for this long however the passes ended, is alerted."; };
      netnsName = lib.mkOption { type = lib.types.str; default = "stateship-rehearse"; description = "The rehearsal's network namespace."; };
      alertService = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        description = ''
          The systemd service (without .service) that mails the owner when a unit fails
          (go-choir-host-alerts on Node B). Required on a replica: the pull, the
          rehearsal and the check are started-on-failure into it, and the module is
          refused unless that service exists on the host, so a replica cannot be
          enabled where a failed unit reaches no one. No default.
        '';
      };
      rehearsalSchedule = lib.mkOption { type = lib.types.str; default = "*-*-* 04:30:00"; description = "OnCalendar of the daily rehearsal."; };
    };
  };

  config = lib.mkIf (cfg.role != "none") (lib.mkMerge [
    {
      assertions = [
        { assertion = cfg.keyDirs != { }; message = "choirStateShip.keyDirs must name at least one key directory: the manifest has nothing to compare otherwise."; }
        { assertion = v4 cfg.peerAddress; message = "choirStateShip.peerAddress must be a bare IPv4 address."; }
        { assertion = lib.all abs (lib.attrValues cfg.keyDirs); message = "choirStateShip.keyDirs paths must be absolute."; }
      ];
    }
    (lib.mkIf isSource ({
      assertions = [
        { assertion = abs cfg.statePath && abs src.snapshotsPath; message = "choirStateShip.statePath and source.snapshotsPath must be absolute paths."; }
        { assertion = !(abs cfg.statePath && abs src.snapshotsPath) || !(within cfg.statePath src.snapshotsPath || within src.snapshotsPath cfg.statePath); message = "choirStateShip: the snapshots directory must be outside the state subvolume (and not contain it)."; }
        { assertion = config.services.openssh.enable; message = "choirStateShip source: services.openssh must be enabled."; }
        { assertion = builtins.elem cfg.sshPort config.services.openssh.ports; message = "choirStateShip.sshPort must be one of services.openssh.ports on a source."; }
        { assertion = lib.all keyOk (with src.authorizedKeys; [ send confirm manifest ]); message = "choirStateShip.source.authorizedKeys: each must be one ssh-ed25519 public key, with at most a simple comment."; }
        { assertion = src.authorizedKeys.send != src.authorizedKeys.confirm && src.authorizedKeys.send != src.authorizedKeys.manifest && src.authorizedKeys.confirm != src.authorizedKeys.manifest; message = "choirStateShip.source.authorizedKeys: the three keys must differ (each is bound to one command)."; }
        { assertion = src.reapMarginGiB > 0 && src.floorGiB > 0; message = "choirStateShip.source: the floor and the reaper's margin must be positive."; }
      ];
      users.groups.${src.account} = { };
      users.users.${src.account} = {
        isSystemUser = true;
        group = src.account;
        description = "state shipping forced commands";
        home = "/var/empty";
        shell = pkgs.bash;
        openssh.authorizedKeys.keys = [
          (entry "send" src.authorizedKeys.send)
          (entry "confirm" src.authorizedKeys.confirm)
          (entry "manifest" src.authorizedKeys.manifest)
        ];
      };
      security.sudo.extraRules = [{
        users = [ src.account ];
        runAs = "root";
        commands = map (sub: { command = forced sub; options = [ "NOPASSWD" ]; }) [ "send" "confirm" "manifest" ];
      }];
      security.sudo.extraConfig = ''
        Defaults:${src.account} env_keep += "SSH_ORIGINAL_COMMAND"
      '';
      systemd.tmpfiles.rules = [ "d ${src.snapshotsPath} 0700 root root -" ];
      systemd.services.stateship-reap = {
        description = "state shipping: drop a confirmed snapshot near the free-space floor; fail when no pass has been confirmed for a day";
        serviceConfig = {
          Type = "oneshot";
          ExecStart = forced "reap";
          TimeoutStartSec = "10min";
          Nice = 10;
          PrivateTmp = true;
        };
      };
      systemd.timers.stateship-reap = {
        description = "state shipping reaper every 15 minutes";
        wantedBy = [ "timers.target" ];
        timerConfig = { OnBootSec = "10min"; OnUnitInactiveSec = "15min"; AccuracySec = "10s"; Persistent = false; };
      };
    } // lib.optionalAttrs (options ? choirSeam) {
      choirSeam.extraPeerTcpPorts = [ sshPort ];
    }))
    (lib.mkIf isReplica {
      assertions = [
        { assertion = abs rep.root; message = "choirStateShip.replica.root must be an absolute path."; }
        { assertion = rep.keepFourHourly >= 1 && rep.keepDaily >= 1; message = "choirStateShip.replica: retention must keep at least one of each."; }
        { assertion = rep.staleMinutes > 15; message = "choirStateShip.replica.staleMinutes must exceed the 15-minute pass interval."; }
        { assertion = rep.stallMinutes < rep.noProgressMinutes; message = "choirStateShip.replica: the stall detector (stallMinutes) must act before the no-progress alert (noProgressMinutes)."; }
        { assertion = lib.all abs [ rep.sendKeyFile rep.confirmKeyFile rep.manifestKeyFile rep.knownHostsFile ]; message = "choirStateShip.replica: key and known-hosts paths must be absolute."; }
        { assertion = rep.alertService != null && config.systemd.services ? ${rep.alertService}; message = "choirStateShip.replica.alertService must name a service that exists on this host (the one that mails a failed unit): a replica whose failures reach no one is refused."; }
        { assertion = rep.sqliteDirs != [ ]; message = "choirStateShip.replica.sqliteDirs must list the directories to integrity-check: a rehearsal that checks no database is not one."; }
        { assertion = lib.length (lib.unique [ rep.sendKeyFile rep.confirmKeyFile rep.manifestKeyFile ]) == 3; message = "choirStateShip.replica: the three key files must differ."; }
      ];
      systemd.tmpfiles.rules = [ "d ${rep.root} 0700 root root -" ];
      systemd.services.stateship-pull = {
        onFailure = lib.optional (rep.alertService != null) "${rep.alertService}.service";
        description = "state shipping: one pass (receive the newest snapshot, confirm, compare keys, prune)";
        after = [ "network-online.target" ];
        wants = [ "network-online.target" ];
        serviceConfig = {
          Type = "oneshot";
          ExecStart = forced "pull";
          # A full send takes hours; the stall detector, not a clock, ends a dead transfer.
          TimeoutStartSec = "infinity";
          Nice = 10;
        };
      };
      systemd.timers.stateship-pull = {
        description = "state shipping pass, 15 minutes after the last one ended";
        wantedBy = [ "timers.target" ];
        timerConfig = { OnBootSec = "5min"; OnUnitInactiveSec = "15min"; AccuracySec = "10s"; Persistent = false; };
      };
      systemd.services.stateship-rehearse = {
        onFailure = lib.optional (rep.alertService != null) "${rep.alertService}.service";
        description = "state shipping: prove the newest complete snapshot (recover PostgreSQL on a copy, integrity checks, references)";
        serviceConfig = {
          Type = "oneshot";
          ExecStart = forced "rehearse";
          TimeoutStartSec = "12h";
          # SIGTERM runs the rehearsal's own cleanup (it stops PostgreSQL, deletes the writable snapshot)
          TimeoutStopSec = "10min";
          Nice = 15;
          IOSchedulingClass = "idle";
          PrivateTmp = true;
        };
      };
      systemd.timers.stateship-rehearse = {
        description = "state shipping rehearsal, daily";
        wantedBy = [ "timers.target" ];
        timerConfig = { OnCalendar = rep.rehearsalSchedule; RandomizedDelaySec = "10min"; Persistent = true; };
      };
      # The readings: this unit fails while one is bad and succeeds when it
      # clears, so the host alert sweep mails a failure and then a recovery.
      systemd.services.stateship-check = {
        onFailure = lib.optional (rep.alertService != null) "${rep.alertService}.service";
        description = "state shipping readings (fails on no progress, an old snapshot, a key mismatch, a failed rehearsal)";
        serviceConfig = {
          Type = "oneshot";
          ExecStart = forced "check";
          TimeoutStartSec = "30s";
          Nice = 19;
        };
      };
      systemd.timers.stateship-check = {
        description = "state shipping readings every minute";
        wantedBy = [ "timers.target" ];
        timerConfig = { OnBootSec = "30min"; OnUnitActiveSec = "1min"; AccuracySec = "10s"; Persistent = false; };
      };
    })
  ]);
}
