# The witness: a small rented machine outside both servers (station C1 of
# docs/definitions/choir-durable-hosts-2026-12-08.md). DEFINED, NOT DEPLOYED.
# Imported by witness/flake.nix, a flake of its own outside the guest digests.
#
# It runs these things and nothing else:
#   (a) a prober: once a minute it reads both servers' public health, whose URLs
#       are in a file ON THE MACHINE (targetsFile, one URL per line; the
#       repository names no address), and records what it saw;
#   (b) a witness: the append-only record of those looks, which an operator
#       reads when a promotion is asked for ("what did the machine outside both
#       servers see at time T?"). It decides nothing, promotes nothing, signs
#       nothing. Format: scripts/choir-witness-probe;
# NOT BUILT: a receiver for a third copy of the sign-in and mail data. Design
# revision 5 has the witness as a watcher that holds no copy by default (Litestream
# keeps one replica per database); whether it holds one is the owner's decision D9.
# Its design is kept in docs/reference/WITNESS.md.
#
# It does NOT: run any Choir service; carry or route any traffic for people
# (the owner said "a micro aws box for routing"; the lead's recorded reading is
# that the witness does not carry traffic, and C1 follows that reading until the
# owner says otherwise); hold any key that signs (no tape key, no epoch key);
# hold any S3 credential or be able to delete anything in S3. Its only open port
# is ssh. docs/reference/WITNESS.md has the install steps and what is unproved.
#
# Files the OPERATOR puts on the machine before the first switch (none is in the
# repository, none is a secret except where noted):
#   /var/lib/choir-witness/targets                 health URLs, one per line
#   /var/lib/choir-witness/keys/operator           public keys that may log in as root
# The module makes the directories, the record and the prober's account.
{ config, lib, pkgs, ... }:
let
  cfg = config.services.choirWitness;
  inherit (lib) mkOption types;

  base = "/var/lib/choir-witness";
  recordDir = "${base}/record";
  recordFile = "${recordDir}/witness.jsonl";

  hardening = {
    ProtectSystem = "strict";
    ProtectHome = true;
    PrivateTmp = true;
    PrivateDevices = true;
    NoNewPrivileges = true;
    ProtectKernelModules = true;
    ProtectKernelTunables = true;
    ProtectKernelLogs = true;
    ProtectControlGroups = true;
    ProtectClock = true;
    ProtectHostname = true;
    ProtectProc = "invisible";
    ProcSubset = "pid";
    RestrictNamespaces = true;
    RestrictRealtime = true;
    RestrictSUIDSGID = true;
    LockPersonality = true;
    MemoryDenyWriteExecute = true;
    SystemCallArchitectures = "native";
    SystemCallFilter = [ "@system-service" "~@privileged" "~@mount" ];
    SystemCallErrorNumber = "EPERM";
    CapabilityBoundingSet = "";
    UMask = "0027";
  };

  probe = pkgs.writeShellScript "choir-witness-probe" ''
    export PATH="${lib.makeBinPath [ pkgs.coreutils pkgs.curl pkgs.jq ]}"
    export WITNESS_TARGETS=${lib.escapeShellArg cfg.targetsFile}
    export WITNESS_RECORD=${lib.escapeShellArg recordFile}
    export WITNESS_TIMEOUT=${toString cfg.lookTimeoutSeconds}
    ${builtins.readFile ../scripts/choir-witness-probe}
  '';

in
{
  options.services.choirWitness = {
    targetsFile = mkOption {
      type = types.str;
      default = "${base}/targets";
      description = "A file on the machine, one health URL per line, put there by the operator. The repository holds no address.";
    };
    operatorKeysFile = mkOption {
      type = types.str;
      default = "${base}/keys/operator";
      description = "Public keys, on the machine, that may log in as root. Supplied at install time, outside the repository.";
    };
    lookTimeoutSeconds = mkOption {
      type = types.ints.between 1 30;
      default = 10;
      description = "The bound of one look at one target.";
    };
  };

  config = {
    networking.hostName = "choir-witness";
    system.stateVersion = "25.11";

    # ---- access: ssh only, keys only --------------------------------------
    services.openssh = {
      enable = true;
      openFirewall = true; # the only open port
      allowSFTP = false;
      authorizedKeysFiles = [ cfg.operatorKeysFile ];
      settings = {
        PermitRootLogin = lib.mkForce "prohibit-password";
        AllowTcpForwarding = false;
        AllowAgentForwarding = false;
        X11Forwarding = false;
        PermitTunnel = false;
        PasswordAuthentication = false;
        KbdInteractiveAuthentication = false;
        AllowUsers = [ "root" ];
        PrintLastLog = false;
      };
    };
    networking.firewall.enable = true;
    networking.firewall.allowedTCPPorts = [ 22 ];

    # The AWS image enables a remote command agent and a boot-time rebuild from
    # instance user data. Both are other ways in; the witness has neither.
    services.amazon-ssm-agent.enable = lib.mkForce false;
    virtualisation.amazon-init.enable = lib.mkForce false;

    # ---- accounts ---------------------------------------------------------
    users.users.choir-witness = {
      isSystemUser = true;
      group = "choir-witness";
      description = "the witness prober";
    };
    users.groups.choir-witness = { };

    systemd.tmpfiles.rules = [
      "d ${base} 0755 root root -"
      "d ${base}/keys 0755 root root -"
      "d ${recordDir} 0755 root root -"
    ];

    # ---- (a) and (b): the prober and the record ----------------------------
    systemd.services.choir-witness-probe = {
      description = "choir witness: look at both servers' health and record it";
      after = [ "network-online.target" ];
      wants = [ "network-online.target" ];
      serviceConfig = hardening // {
        Type = "oneshot";
        User = "choir-witness";
        Group = "choir-witness";
        TimeoutStartSec = "120s";
        Nice = 10;
        MemoryMax = "128M";
        # The record directory is root-owned and the file is root:choir-witness 0660
        # with the append-only attribute (chattr +a), set as root before each look:
        # the prober's user can append and read it, and cannot truncate, rewrite,
        # rename or unlink it. Every line is chained to the one before (seq, prev;
        # scripts/choir-witness-verify). Root on the machine can still undo all of
        # it, and a chattr that fails fails the unit before any line is written (the
        # journal and systemctl --failed show it; the record shows a gap).
        ExecStartPre = "+${pkgs.writeShellScript "choir-witness-record-init" ''
          set -eu
          f=${recordFile}
          [ -e "$f" ] || { ${pkgs.coreutils}/bin/install -m 0660 -o root -g choir-witness /dev/null "$f"; }
          ${pkgs.e2fsprogs}/bin/chattr +a "$f"
        ''}";
        ExecStart = probe;
        ReadWritePaths = [ recordDir ];
        # AF_UNIX and AF_NETLINK are allowed so name resolution works however the image
        # resolves (a local resolver socket, nscd, an interface query): without them
        # every look could read as a failure. A name that still does not resolve is
        # recorded "unresolvable", never "unreachable".
        RestrictAddressFamilies = [ "AF_INET" "AF_INET6" "AF_UNIX" "AF_NETLINK" ];
      };
    };
    systemd.timers.choir-witness-probe = {
      description = "choir witness: a look every minute";
      wantedBy = [ "timers.target" ];
      timerConfig = {
        OnBootSec = "1min";
        OnUnitActiveSec = "1min";
        AccuracySec = "5s";
        Persistent = false; # a missed look is not replayed; the record shows the gap
      };
    };

    nix.gc = {
      automatic = true;
      dates = "weekly";
      options = "--delete-older-than 30d";
    };
    nix.settings.experimental-features = [ "nix-command" "flakes" ];
  };
}
