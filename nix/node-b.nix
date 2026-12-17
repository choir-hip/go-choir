# NixOS host configuration for go-choir Node B (OVH bare metal)
# 147.135.70.196 — choir.news — us-east-vin
# Adapted from choiros-rs nix/hosts/ovh-node.nix and ovh-node-b.nix
#
# This file is the machine. The services of home (the edge, auth, the proxy,
# corpusd, maild, the gateway, vmctl's home values, their keys, timers and
# state directories) are nix/choir-home.nix, imported below, so another host
# can import them too; what is left here is what only this machine is: boot,
# network, who logs in, the CI deploy channel, the off-host backup, the nix
# store and its builders, disk maintenance, the uplink and the disks' io cost.
# The notes below describe the whole system and now mostly live in that file.
#
# Service hardening notes (VAL-DEPLOY-007 / VAL-DEPLOY-008 / VAL-CROSS-118):
# - All Go services bind to 127.0.0.1 only (localhost-only, defense in depth)
# - Firewall allows only ports 22, 80, 443 externally
# - Caddy is the sole public edge; internal service ports are never exposed
# - Each service has Restart=on-failure with a backoff, plus a watchdog
# - Proxy depends on both auth and autoputer; if either restarts, proxy
#   re-verifies health on the next request and returns degraded state
#   through /health while the upstream recovers
# - Auth persists sessions in SQLite, so sessions survive auth restarts
# - Auth reuses the same signing key file across restarts, so existing
#   access JWTs remain valid after auth restarts (VAL-CROSS-118)
{ config, lib, pkgs, goChoirPackages, choirGo, guestImage ? null, guestImageLayered ? null, sourceRepoRemote ? "https://github.com/choir-hip/go-choir.git", buildCommit ? "local", ... }:
let
  paths = import ./choir-home-paths.nix;
  inherit (paths) internalTokenHeaderFile pgPasswordFile;
  # The guest security-epoch gate in the CI deploy gate (scripts/node-b-ci-gate,
  # epoch_gate): off | observe | enforce. The deploy gate runs the deployed
  # commit's copy of scripts/check-guest-security-epoch over deployed..target,
  # a control the target commit cannot edit (the in-repo CI step can be
  # skipped by the commit it judges; review 331). Observe from 2026-10-26
  # with D2 on; enforce after one deploy that observes no false refusal.
  # Enforce from 2026-10-27: trains 28 (f6bd05924) and 29 (cba66873b) both
  # observed PASS, with reviewed trailers recognized. Rollback: "observe".
  ciGateEpochCheck = "enforce";
  # Release materialization and retention (scripts/node-b-guest-release-*;
  # tests: scripts/test-node-b-guest-release-retention.sh).
  # Dedupe (FIDEDUPERANGE, bounded memory; see the script header).
  # Where this host's controller answers the host's own units (disk sweep,
  # release retention). On a home it is loopback 8083, as it always was; on a
  # site the relay owns 127.0.0.1:8083 and the controller is on the tunnel
  # address (choirSeam.vmctlOverTunnel), so the units must say so.
  vmctlUrl =
    if config.choirSite.isHome then "http://127.0.0.1:8083"
    else "http://${config.choirSeam.siteAddress}:${toString config.choirSeam.vmctlPort}";
  guestReleaseDedupe = config.choirSite.guestReleaseDedupe;
  guestReleaseMaterialize = config.choirSite.guestReleaseMaterialize;
  guestReleaseRetention = pkgs.writeShellScript "go-choir-guest-release-retention"
    ''
      export PATH="${lib.makeBinPath [ pkgs.coreutils pkgs.curl pkgs.gawk pkgs.gnugrep pkgs.jq pkgs.btrfs-progs pkgs.procps pkgs.findutils ]}:$PATH"
      # Retention is by reference (2026-10-31), no count cap. Stale jails
      # (no ownership row) are removed, not just reported.
      export GO_CHOIR_PRUNE_JAILS="''${GO_CHOIR_PRUNE_JAILS:-1}"
      export GO_CHOIR_GUEST_RELEASE_DEDUPE="${guestReleaseDedupe}"${lib.optionalString (!config.choirSite.isHome) "\n      export GO_CHOIR_VMCTL_URL=\"${vmctlUrl}\""}
      ${builtins.readFile ../scripts/node-b-guest-release-retention}
    '';
  # Store retention, the one place that decides which system generations and
  # builder-release GC roots stay (scripts/node-b-nix-retention; tests:
  # scripts/test-node-b-nix-retention.sh;
  # docs/problems/node-b-nix-store-and-host-disk-policy-2026-10-22.md).
  # Called by go-choir-nix-gc, the disk-gc sweep and the deploy preflight;
  # each runs `nix store gc` after it. Enforce (owner, 2026-10-23) keeps the
  # newest 2 system generations and unroots builder-release roots past the
  # newest 2 and 7 days; the observe mode (the legacy +4, logging only) is
  # the rollback.
  nixRetention = pkgs.writeShellScript "go-choir-nix-retention"
    (builtins.readFile ../scripts/node-b-nix-retention);
  diskRetentionSweep = pkgs.writeShellScript "go-choir-disk-retention-sweep" ''
    set -euo pipefail
    export PATH="${lib.makeBinPath [ pkgs.coreutils pkgs.curl pkgs.gawk pkgs.gnugrep pkgs.gnused pkgs.nix pkgs.systemd ]}:$PATH"

    emergency_min_free_kib="''${GO_CHOIR_DISK_GC_MIN_FREE_KIB:-125829120}"
    target_free_kib="''${GO_CHOIR_DISK_GC_TARGET_FREE_KIB:-188743680}"
    avail_kib="$(df --output=avail -k / | tail -n 1 | tr -d ' ')"
    echo "go-choir disk retention: root_available_kib=''${avail_kib} emergency_min_free_kib=''${emergency_min_free_kib} target_free_kib=''${target_free_kib}"
    df -h / /var/lib/go-choir 2>/dev/null || df -h /

    internal_auth=()
    if [ -n "''${CREDENTIALS_DIRECTORY:-}" ] && [ -r "''${CREDENTIALS_DIRECTORY}/choir-internal-token.header" ]; then
      internal_auth=(-H "@''${CREDENTIALS_DIRECTORY}/choir-internal-token.header")
    fi
    curl -fsS -X POST -H 'X-Internal-Caller: true' "''${internal_auth[@]}" ${vmctlUrl}/internal/vmctl/reclaim || true
    # By time, never by size: a size trim at this volume keeps under a day
    # (docs/problems/host-logs-kept-a-day-or-for-ever-2026-11-24.md).
    journalctl --vacuum-time=21d || true
    ${nixRetention} || true
    ${guestReleaseRetention} || true

    avail_kib="$(df --output=avail -k / | tail -n 1 | tr -d ' ')"
    if [ -z "''${avail_kib}" ] || [ "''${avail_kib}" -lt "''${emergency_min_free_kib}" ]; then
      echo "go-choir disk retention: below emergency headroom after generation pruning; running nix store gc"
      nix store gc || true
    elif [ "''${avail_kib}" -lt "''${target_free_kib}" ]; then
      echo "go-choir disk retention: below target headroom; running nix store gc for routine maintenance"
      nix store gc || true
    else
      echo "go-choir disk retention: preserving warm Nix cache because target headroom is satisfied"
    fi

    df -h / /var/lib/go-choir 2>/dev/null || df -h /
  '';
  # Off-host backup stopgap (owner ruling 2026-10-14, owner-notes section 27
  # item 17; design and residual risks: docs/problems/no-off-host-backup-
  # 2026-10-20.md). restic encrypts on this host with a repository password
  # that exists only here and in the owner's offline copy; node-a holds
  # ciphertext in an append-only rest-server reached through a restricted SSH
  # port forward (nix/node-a-choir-backup-target.nix, applied by node-a's own
  # agent, never by us). The units below exist only while `enable` is true.
  #
  # PostgreSQL replaced Dolt in this backup at the data system cutover (phase
  # 2 item I7): before restic runs, the script pg_dumps the `control` and
  # `graph` databases (custom format, role choir on 127.0.0.1, password via the
  # pg-app-password credential) into the staging area and proves each dump with
  # `pg_restore --list`; a failed dump ends the run partial (status 3). The
  # 15:17 2026-10-30 manual pg_dump took about 8 minutes and was 2.4 GB
  # (control) and 312 MB (graph) compressed. The Dolt sections, their
  # credential and the Dolt tools are deleted.
  #
  # Enable procedure (all of it before flipping `enable`; mutation class red,
  # so it then goes through the Landing Loop):
  #   1. node-a's agent applies nix/node-a-choir-backup-target.nix and returns
  #      its SSH host key (docs/reports/node-a-backup-handover-2026-10-20.md).
  #   2. Owner, on Node B as root, in a terminal: scripts/off-host-backup.sh
  #      keygen. It creates secretsDir (0700) and, inside it, restic-password
  #      (printed once to the terminal; copy it to the offline medium),
  #      rest-password and ssh-key; it prints the ssh public key and the
  #      htpasswd line to hand to node-a's agent. Place known-hosts (node-a's
  #      host key, verified out of band) there by hand.
  #   3. scripts/off-host-backup.sh init (creates the daily and archive repos),
  #      then confirm the offline copy opens the repo (`restic key list`).
  #   4. Temporarily set enable = true on a staging build or `systemd-run` the
  #      script by hand; one supervised `backup` run; measure wall time, RSS,
  #      bytes, free disk. Then the restore drill in the problem record.
  #   5. Flip enable = true here and deploy.
  # Rollback: enable = false. Nothing on node-a is touched by that.
  offHostBackup = {
    # On 2026-10-20 after two supervised runs and a passing restore drill
    # (docs/reports/off-host-restore-drill-2026-10-20.md); owner approved
    # node-a as the target the same day. Off during the data system cutover
    # (owner, 2026-10-30) while the Dolt sections were retired; on again with
    # the PostgreSQL dumps (phase 2 item I7). Rollback: false (the units
    # disappear; nothing on node-a is touched).
    # With the role: a host that is not home has no state to back up (the
    # switch design's D5; after the switch the copy is the shipped one).
    # RETIRED 2026-12-17 (owner ruling D7, Mission K11 Station D2b): the live
    # encrypted S3 restic backups (go-choir-s3-backup on Node B and Node A),
    # go-choir-s3-backup-verify and the timed d@e restore drill
    # (choir-s3-restore-drill) passed on staging, so Node A can reclaim the
    # 215 GiB /srv/choir-backup/nodeb repo. Rollback: flip back to
    # `enable = config.choirSite.isHome;` (or git revert); scripts/off-host-backup.sh
    # and nix/node-a-choir-backup-target.nix are kept, nothing is deleted.
    enable = false;
    host = "51.81.93.94"; # node-a (docs/node-a-shared-host.md)
    sshPort = 22;
    sshUser = "choir-backup";
    remoteRestPort = 8000; # rest-server, loopback on node-a
    localPort = 18000; # the forward's end on this host, loopback only
    restUser = "nodeb";
    quotaGiB = 450; # must match the node-a module's quotaGiB
    uploadLimitKiB = 25000; # about 200 Mbit/s; 0 = unlimited
    # Disk guard. The staging area holds the PostgreSQL dumps and the
    # reflink image clones, which pin copy-on-write extents while the run
    # lasts. The dumps are uncompressed now (-Z 0, so restic deduplicates
    # them across nights): about 12-17 GB at 2026-10-31 (estimate from the
    # 18.7 GB and 2.5 GB databases), growing; removed after each run. 45 GiB
    # is about twice that plus the restic cache (2 GB) and pinned extents,
    # against 164 GiB free. Raise it as the dumps grow.
    minFreeGiB = 45;
    # Guest data.img images in the nightly run: discovered dynamically per host
    # when OFFHOST_IMAGE_COMPUTERS is unset and OFFHOST_SITE_ID is set, from
    # control.placements or local regular data.img files, never failing on 0500
    # placeholders of computers moved to another site.
    # Created by the owner's keygen (2026-10-20). The unit fails to start
    # (loudly) if any credential file below goes missing.
    secretsDir = "/var/lib/go-choir/secrets/offhost-backup";
    stateDir = "/var/lib/go-choir/offhost-backup";
  };
  offHostBackupScript = pkgs.writeShellScript "go-choir-offhost-backup"
    (builtins.readFile ../scripts/off-host-backup.sh);
  offHostBackupEnv = [
    "PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.gnugrep pkgs.gnused pkgs.gawk pkgs.findutils pkgs.util-linux pkgs.jq pkgs.curl pkgs.restic pkgs.openssh pkgs.sqlite pkgs.postgresql_17 pkgs.pgbackrest pkgs.apacheHttpd pkgs.systemd ]}"
    "OFFHOST_STATE_DIR=${offHostBackup.stateDir}"
    # where the state trees are (nix/choir-home-paths.nix: one place)
    "OFFHOST_ARTIFACTS_DIR=${paths.state.platformArtifactsDir}"
    "OFFHOST_KEY_DIR=${paths.state.keyDir}"
    "OFFHOST_AUTH_DIR=${paths.state.authDir}"
    "OFFHOST_MAIL_DIR=${paths.state.mailDir}"
    "OFFHOST_GATEWAY_FILES_DIR=${paths.state.gatewayFilesDir}"
    "OFFHOST_RECORDS_DIR=${paths.state.vmRecordsDir}"
    "OFFHOST_SECRETS_DIR=${offHostBackup.secretsDir}"
    "OFFHOST_HOST=${offHostBackup.host}"
    "OFFHOST_SSH_PORT=${toString offHostBackup.sshPort}"
    "OFFHOST_SSH_USER=${offHostBackup.sshUser}"
    "OFFHOST_REMOTE_REST_PORT=${toString offHostBackup.remoteRestPort}"
    "OFFHOST_LOCAL_PORT=${toString offHostBackup.localPort}"
    "OFFHOST_REST_USER=${offHostBackup.restUser}"
    "OFFHOST_QUOTA_GIB=${toString offHostBackup.quotaGiB}"
    "OFFHOST_UPLOAD_LIMIT_KIB=${toString offHostBackup.uploadLimitKiB}"
    "OFFHOST_MIN_FREE_GIB=${toString offHostBackup.minFreeGiB}"
    "OFFHOST_SITE_ID=${config.choirHost.name}"
    "OFFHOST_PGBACKREST_CONF=/run/choir-pgbackrest/pgbackrest.conf"
    "OFFHOST_PGBACKREST_STANZA=choir"
    # Go runtime soft limit for restic, 2 GiB under MemoryHigh: the
    # collector runs harder near it instead of letting GOGC slack grow
    # past the unit's line (docs/problems/offhost-backup-reads-terabytes-
    # and-needs-swap-2026-10-22.md, option 1).
    "GOMEMLIMIT=8GiB"
  ];
  offHostBackupCredentials = [
    "restic-password:${offHostBackup.secretsDir}/restic-password"
    "rest-password:${offHostBackup.secretsDir}/rest-password"
    "ssh-key:${offHostBackup.secretsDir}/ssh-key"
    "known-hosts:${offHostBackup.secretsDir}/known-hosts"
  ];
  offHostBackupUnit = description: sub: extra: {
    inherit description;
    # A deploy must not kill a run in flight; a run cut off leaves only
    # unreferenced packs and the next tick continues. Never resumed at boot.
    restartIfChanged = false;
    stopIfChanged = false;
    after = [ "network-online.target" ];
    wants = [ "network-online.target" ];
    serviceConfig = {
      Type = "oneshot";
      ExecStart = "${offHostBackupScript} ${sub}";
      Environment = offHostBackupEnv;
      Nice = 19;
      IOSchedulingClass = "idle";
      # The idle class is inert under scheduler none; under iocost (guest
      # isolation I3) this weight is what yields the disk to the guests.
      IOWeight = 10;
      CPUWeight = 10;
      # restic holds the tree of a 9.5M-file tape in memory: about 13 GB
      # with no GOMEMLIMIT (docs/problems/no-off-host-backup-2026-10-20.md
      # section 13 item 8), and every run filled its 4G of swap, reading
      # terabytes. No swap now (docs/problems/offhost-backup-reads-
      # terabytes-and-needs-swap-2026-10-22.md): the Go heap is held under
      # GOMEMLIMIT (offHostBackupEnv), the unit throttles at 10G and is
      # killed inside its own cgroup at 12G, loudly. OOMPolicy=continue: an
      # OOM kill of restic is left to the script, which records it in
      # status.json, instead of systemd stopping the unit around it. The
      # backup and verify units add OOMScoreAdjust (below).
      MemoryHigh = "10G";
      MemoryMax = "12G";
      MemorySwapMax = "0";
      OOMPolicy = "continue";
      TimeoutStartSec = "12h";
      # Creates ${offHostBackup.stateDir} (status.json, restic cache, staging)
      # and keeps it writable under ProtectSystem=strict.
      StateDirectory = "go-choir/offhost-backup";
      StateDirectoryMode = "0700";
      PrivateTmp = true;
      NoNewPrivileges = true;
      ProtectHome = "tmpfs";
      ProtectSystem = "strict";
      ProtectKernelModules = true;
      ProtectKernelTunables = true;
      ProtectControlGroups = true;
      ReadWritePaths = [ "-${offHostBackup.stateDir}" ];
    } // extra;
  };
in
{
  imports = [ ./choir-home.nix ./choir-host.nix ];

  # Who this host is. Home is whichever host nix/home.nix names; the host
  # module (nix/choir-host.nix) sets choirSite.isHome from the two, gives a
  # home the CI deploy channel, and a site the follow channel.
  choirHost.name = "node-b";
  # Node B's facts for the day it is a site (the switch commit moves home to
  # Node A). Not used while Node B is home.
  # - home's public address, which names the commit home runs;
  # - the program that builds this host's system from that commit: the
  #   repository's own flake at that revision, so the system's identity is
  #   the commit's (nothing of Node B's is private);
  # - the port of the site's controller on the tunnel. It is recorded in the
  #   site's row when the site is enrolled, so home reaches it there; it is
  #   none of the relay's ports and none of the ingress's.
  choirHost.follow.homeUrl = "https://choir.news";
  choirHost.follow.build = pkgs.writeShellScript "go-choir-follow-build" ''
    set -euo pipefail
    export PATH="${lib.makeBinPath [ pkgs.nix pkgs.git pkgs.coreutils ]}:$PATH"
    commit="$1"
    nix build --out-link "$2" \
      "git+https://github.com/choir-hip/go-choir.git?rev=$commit#nixosConfigurations.go-choir-b.config.system.build.toplevel"
  '';
  choirHost.follow.authorizedKeys = config.choirHost.ciKeys;
  choirHost.site.vmctlPort = 8093;
  choirHost.site.vmctlPackage = goChoirPackages.vmctl;


  # Boot
  boot.loader.efi.canTouchEfiVariables = true;
  boot.loader.efi.efiSysMountPoint = "/boot/efi";
  boot.loader.grub = {
    enable = true;
    efiSupport = true;
    devices = [ "nodev" ];
  };

  # Network
  networking.useDHCP = true;
  networking.hostName = "go-choir-b";

  # SSH access
  services.openssh = {
    enable = true;
    openFirewall = true;
    settings = {
      PermitRootLogin = "prohibit-password";
      PasswordAuthentication = false;
      KbdInteractiveAuthentication = false;
      # The last-login record (an address per account) is deleted daily
      # (go-choir-log-age), so there is nothing to print.
      PrintLastLog = false;
    };
  };

  # SSH authorized keys — copied EXACTLY from choiros-rs nix/hosts/ovh-node.nix
  users.users.root.openssh.authorizedKeys.keys = [
    "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAILN3IIn6TzBBExWiJTJ7aDlA/LlEMXvjFlSfkKkV02TZ wiz@choiros-ovh"
    # The CI deploy key logs in only as choir-deploy (SEC-14).
  ];

  # Firewall — ports 22, 80, 443 ONLY. Service ports (8081-8087) NOT open externally.
  # This plus localhost-only binding (defense in depth) satisfies VAL-DEPLOY-007:
  # only the intended public edge (Caddy on 80/443) is internet-reachable.
  networking.firewall = {
    enable = true;
    # A site has no public edge: Caddy and the names are home's.
    allowedTCPPorts = [
      22    # SSH
    ] ++ lib.optionals config.choirSite.isHome [
      80    # HTTP
      443   # HTTPS
    ];
  };

  # The uplink shared per guest (guest isolation I5, 2026-11-01). eno1 is
  # 1 Gbit and was idle (under 1 Mbit/s each way); fq_codel shared it per
  # flow, so a guest with many flows took the most. cake shares it per host
  # first, and with nat it sees each guest's own address behind the
  # masquerade: out by source (dual-srchost), in through ifb4eno1 by
  # destination (dual-dsthost, ingress). 900 Mbit (nine tenths of the uplink,
  # choirHostProfile's derived uplink.shapeMbps) keeps the queue in cake,
  # not the NIC. No guest is capped: a guest alone gets all of it. Trial
  # 2026-11-01 21:50Z (each side under a timed revert): the site answered
  # 0.19 s, ssh held. Rollback: stop the unit (ExecStop removes both).
  # (ifb's numifbs=0 is in boot.extraModprobeConfig below, so the module
  # makes no ifb0/ifb1 of its own.)
  boot.kernelModules = [ "sch_cake" "ifb" ];
  systemd.services.go-choir-uplink-cake = {
    description = "go-choir uplink shared per guest with cake (guest isolation I5)";
    wantedBy = [ "multi-user.target" ];
    after = [ "network-online.target" ];
    wants = [ "network-online.target" ];
    path = [ pkgs.iproute2 pkgs.kmod ];
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      ExecStop = "${pkgs.bash}/bin/bash -c '${pkgs.iproute2}/bin/tc qdisc del dev eno1 root; ${pkgs.iproute2}/bin/tc qdisc del dev eno1 ingress; ${pkgs.iproute2}/bin/ip link del ifb4eno1; true'";
    };
    script = ''
      set -eu
      modprobe sch_cake
      modprobe ifb numifbs=0
      tc qdisc replace dev eno1 root cake bandwidth ${toString config.choirHostProfile.derived.uplink.shapeMbps}mbit besteffort dual-srchost nat
      ip link show ifb4eno1 >/dev/null 2>&1 || ip link add ifb4eno1 type ifb
      ip link set ifb4eno1 up
      tc qdisc replace dev ifb4eno1 root cake bandwidth ${toString config.choirHostProfile.derived.uplink.shapeMbps}mbit besteffort dual-dsthost nat ingress
      tc qdisc del dev eno1 ingress 2>/dev/null || true
      tc qdisc add dev eno1 handle ffff: ingress
      tc filter add dev eno1 parent ffff: matchall action mirred egress redirect dev ifb4eno1
      tc qdisc show dev eno1 | head -1
      tc qdisc show dev ifb4eno1
    '';
  };

  # iocost on the NVMe members of md127 (guest isolation I3). The scheduler
  # is none, so io.weight is inert without a controller; iocost is the one
  # that works under none, and only on a request-based device, so it goes on
  # nvme0n1 and nvme1n1, not on md127 (md's clones carry the bio's cgroup).
  # The model is the kernel's auto (linear, from the device). The qos is not
  # auto: auto has no latency target (rpct=0), so iocost never saw the disk
  # saturated and never applied a weight. The drill (2026-11-01, an O_DIRECT
  # observer against one cgroup of 16 readers, 20 s): auto, the observer got
  # 143 MB/s (p50 7.6 ms), the same as iocost off; p95 reads within 3 ms and
  # writes within 10 ms, 513 MB/s (p50 1.6 ms, p99 8.6 ms), while a lone
  # reader still got 1.48 GB/s against 1.37 with iocost off.
  # Minor numbers are dynamic, so the unit reads them at boot. Rollback, on
  # the running host: write "MAJ:MIN enable=0" into io.cost.qos for each
  # member (dropping the unit only stops the next boot's enable).
  systemd.services.go-choir-iocost = {
    description = "go-choir iocost on the NVMe members (guest isolation I3)";
    wantedBy = [ "multi-user.target" ];
    after = [ "local-fs.target" ];
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
    };
    script = ''
      set -eu
      # md127's members only (review, Devin #2), each as its whole disk:
      # a member is a partition, and iocost sits on the disk's queue.
      for s in /sys/block/md127/slaves/*; do
        d=$(dirname "$(readlink -f "/sys/class/block/$(basename "$s")")")
        [ -r "$d/dev" ] || continue
        dev=$(cat "$d/dev")
        echo "$dev enable=1 ctrl=user rpct=95 rlat=3000 wpct=95 wlat=10000 min=25 max=10000" > /sys/fs/cgroup/io.cost.qos
        echo "iocost on $(basename "$d") ($dev)"
      done
      cat /sys/fs/cgroup/io.cost.qos
    '';
  };

  systemd.services.go-choir-disk-gc = {
    description = "go-choir bounded disk retention sweep";
    after = [ "go-choir-vmctl.service" ];
    wants = [ "go-choir-vmctl.service" ];
    serviceConfig = {
      Type = "oneshot";
      ExecStart = diskRetentionSweep;
      LoadCredential = [ "choir-internal-token.header:${internalTokenHeaderFile}" ];
      Environment = [
        # Emergency floor remains the lower bound. The higher target runs
        # routine Nix GC before storage pressure reaches recovery territory.
        "GO_CHOIR_DISK_GC_MIN_FREE_KIB=125829120"
        "GO_CHOIR_DISK_GC_TARGET_FREE_KIB=188743680"
        "GO_CHOIR_NIX_RETENTION_MODE=enforce"
      ];
    };
  };

  # Guest release retention (D2 S2): keeps current, previous, young and in-use
  # release directories, prunes the rest (scripts/node-b-guest-release-
  # retention). Only files under /var/lib/go-choir/guest-releases are touched;
  # with snapshotReleaseRetain off it prunes to current and previous.
  systemd.services.go-choir-guest-release-retention = {
    description = "go-choir guest release retention";
    after = [ "go-choir-vmctl.service" ];
    serviceConfig = {
      Type = "oneshot";
      Nice = 19;
      IOSchedulingClass = "idle";
      CPUWeight = 1;
      # The dedupe catch-up scans two 3.4 GB images; the tool holds about
      # 20 MB (up to ~130 MB at its index cap) and drops read pages as it goes.
      MemoryMax = "384M";
      LoadCredential = [ "choir-internal-token.header:${internalTokenHeaderFile}" ];
      Environment = [ "VMCTL_RECORDS_DIR=${paths.state.vmRecordsDir}" ];
      ExecStart = guestReleaseRetention;
    };
  };

  systemd.timers.go-choir-guest-release-retention = {
    description = "go-choir guest release retention every 30 minutes";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = "*:0/30";
      RandomizedDelaySec = "2m";
      Persistent = true;
    };
  };

  systemd.timers.go-choir-disk-gc = {
    description = "Daily go-choir disk retention sweep";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = "daily";
      RandomizedDelaySec = "1h";
      Persistent = true;
    };
  };

  # Nix store retention between the daily sweeps. Every deploy adds a system
  # generation whose closure roots a new 3.26 GB guest image; at ~20 deploys a
  # day the daily sweep let 25 generations (~80 GB of images) pile up
  # (docs/problems/artifact-store-grows-12gb-a-day-2026-10-14.md). Which
  # generations and builder-release roots stay is nixRetention's (above);
  # this unit runs it and collects unrooted paths every 4 hours. Prebuild
  # and deploy out-links stay GC roots. Only Nix state is touched: no VM,
  # journal or vmctl work. Rollback: remove this unit and timer (the daily
  # sweep remains).
  systemd.services.go-choir-nix-gc = {
    description = "go-choir Nix generation and store retention";
    serviceConfig = {
      Type = "oneshot";
      Nice = 19;
      IOSchedulingClass = "idle";
      Environment = [ "GO_CHOIR_NIX_RETENTION_MODE=enforce" ];
      ExecStart = pkgs.writeShellScript "go-choir-nix-gc" ''
        set -euo pipefail
        export PATH="${lib.makeBinPath [ pkgs.coreutils pkgs.gawk pkgs.gnused pkgs.nix ]}:$PATH"
        df -h /
        ${nixRetention}
        nix store gc
        df -h /
      '';
    };
  };

  # Each deploy is a system generation that roots its own 3.7 GB guest image,
  # and deploys come faster than the 4-hour timer: on 2026-10-31 eleven
  # generations (1636-1646) rooted eleven images, about 40 GB, and one GC
  # freed 52 GiB of store. So every activation schedules the same retention
  # ten minutes later (after the deploy's own health checks). A pending
  # schedule from a deploy minutes earlier makes systemd-run fail, which is
  # fine: that one runs. Rollback: remove this script (the timer remains).
  system.activationScripts.go-choir-nix-gc-after-deploy = ''
    ${pkgs.systemd}/bin/systemd-run --no-block --on-active=10min \
      --unit=go-choir-nix-gc-after-deploy \
      ${pkgs.systemd}/bin/systemctl start --no-block go-choir-nix-gc.service \
      >/dev/null 2>&1 || true
  '';

  systemd.timers.go-choir-nix-gc = {
    description = "go-choir Nix generation and store retention every 4 hours";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = "*-*-* 00/4:30:00";
      RandomizedDelaySec = "15m";
      Persistent = true;
    };
  };

  # btrfs chunk headroom for metadata. The platform artifact store writes
  # millions of small files, which btrfs keeps inline in metadata; when every
  # chunk is allocated to data, metadata cannot grow and writes fail with
  # ENOSPC while df shows 135 GB free
  # (docs/problems/node-b-btrfs-metadata-exhausted-small-artifact-files-2026-10-16.md).
  # Once a day (scripts/node-b-btrfs-headroom; test:
  # scripts/test-node-b-btrfs-headroom.sh): if unallocated space is under 30
  # GiB, relocate at most 20 data chunks that are at most 20% used; and if
  # metadata Size is over three times metadata Used, relocate at most 10
  # metadata chunks that are at most 40% used (38 GiB sat stranded in empty
  # metadata chunks, storage assessment B1). Bounded and online; no file
  # content changes.
  # Rollback: revert (the metadata balance), or remove this unit and timer.
  systemd.services.go-choir-btrfs-headroom = {
    description = "go-choir btrfs unallocated-space headroom for metadata";
    serviceConfig = {
      Type = "oneshot";
      Nice = 19;
      IOSchedulingClass = "idle";
      Environment = [
        "PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.gawk pkgs.btrfs-progs ]}"
      ];
      ExecStart = pkgs.writeShellScript "go-choir-btrfs-headroom"
        (builtins.readFile ../scripts/node-b-btrfs-headroom);
    };
  };

  systemd.timers.go-choir-btrfs-headroom = {
    description = "Daily go-choir btrfs metadata headroom check";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = "daily";
      RandomizedDelaySec = "1h";
      Persistent = true;
    };
  };

  # Host disk alarm (scripts/node-b-host-disk-alarm; tests:
  # scripts/test-node-b-host-disk-alarm.sh;
  # docs/problems/node-b-nix-store-and-host-disk-policy-2026-10-22.md). Every
  # 15 minutes, one journal line with root free space, btrfs unallocated
  # space and metadata use: priority warning under 60 GiB free (10 GiB above the 50 GiB deploy floor)
  # or 20 GiB unallocated (go-choir-btrfs-headroom balances under 30), error
  # under nix min-free (24 GiB) or 10 GiB unallocated, or when a reading
  # fails. Read-only; always exits 0. See alarms:
  #   journalctl -u go-choir-host-disk-alarm -p warning
  # Rollback: remove this service and timer.
  systemd.services.go-choir-host-disk-alarm = {
    description = "go-choir host disk alarm (free space, btrfs unallocated)";
    serviceConfig = {
      Type = "oneshot";
      Nice = 19;
      IOSchedulingClass = "idle";
      TimeoutStartSec = "1min";
      Environment = [
        "PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.gawk pkgs.btrfs-progs ]}"
        "HOST_DISK_WARN_FREE_GIB=60"
        "HOST_DISK_WARN_UNALLOC_GIB=20"
        "HOST_DISK_ERR_FREE_GIB=24"
        "HOST_DISK_ERR_UNALLOC_GIB=10"
      ];
      ExecStart = pkgs.writeShellScript "go-choir-host-disk-alarm"
        (builtins.readFile ../scripts/node-b-host-disk-alarm);
    };
  };

  systemd.timers.go-choir-host-disk-alarm = {
    description = "go-choir host disk alarm every 15 minutes";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = "*:0/15";
      # A missed reading is not resumed; the next one is current.
      Persistent = false;
    };
  };

  # Off-host backup to node-a (see offHostBackup in the let block). Every
  # attribute below is behind offHostBackup.enable. The daily job is append-only on the remote and
  # cannot delete backups; pruning is a supervised monthly act (design,
  # section 5). Persistent = false on every timer: a missed run is never
  # replayed at boot (CLAUDE.md, "Restarts End Work").
  systemd.services.go-choir-offhost-backup = lib.mkIf offHostBackup.enable (offHostBackupUnit
    "go-choir daily encrypted backup to node-a (restic, append-only)" "backup" {
      # In a host OOM the backup dies before any guest. At +1000 it ties
      # only with nix-daemon builds, checkpointd and front-importance, and
      # outscores them by size.
      OOMScoreAdjust = 1000;
      # The daily run is one restic process again: the 11M loose tape files
      # it once had to shard (MemoryPeak 10G on 2026-10-30 and -31, a host
      # OOM kill at 7.2 GB on 2026-10-30; the shard parents thrashed at 4G on
      # 2026-11-01) were moved into tape segments and deleted on 2026-11-01,
      # so the walk is about 0.25M files (11.1M on 2026-10-31 less the 10.86M). Lines for that: reclaim pressure at 4G
      # (the cache of the 100 GB+ images counts here and is reclaimable),
      # Go heap soft limit 1 GiB under it, a cgroup kill at 6G, well before
      # the host runs short beside ~8 GB of paper guest. Verify keeps the
      # shared 10G/12G: `restic check` reads trees of old, unsplit snapshots.
      MemoryHigh = "4G";
      MemoryMax = "6G";
      Environment = offHostBackupEnv ++ [ "GOMEMLIMIT=3GiB" ]; # later wins over the shared 8GiB
      # pg_dump's password (the application role) goes to the daily run only,
      # from the file the services' credential also names.
      LoadCredential = offHostBackupCredentials ++ [ "pg-app-password:${pgPasswordFile}" ];
    } // {
      after = [ "network-online.target" ];
      wants = [ "network-online.target" ];
    });

  systemd.timers.go-choir-offhost-backup = lib.mkIf offHostBackup.enable {
    description = "Daily encrypted backup to node-a";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = "*-*-* 02:30:00 UTC";
      RandomizedDelaySec = "15m";
      Persistent = false;
    };
  };

  # Weekly: re-read and re-hash a rotating tenth of the repository.
  systemd.services.go-choir-offhost-backup-verify = lib.mkIf offHostBackup.enable
    (offHostBackupUnit "go-choir weekly off-host backup verification (restic check, rotating subset)" "verify" {
      OOMScoreAdjust = 1000;
      # Fewer tree loaders in `restic check` (connections + GOMAXPROCS + 1,
      # each holding a decoded tree; the script sets two connections): its
      # 10.3 GB plus 4 GB of swap (no-off-host-backup record, section 13
      # item 18) has no swap to go to now.
      Environment = offHostBackupEnv ++ [ "GOMAXPROCS=2" ];
      LoadCredential = offHostBackupCredentials;
    } // {
      # Waits for a prune in flight: prune takes the repository's exclusive lock.
      after = [ "network-online.target" "go-choir-offhost-backup-prune.service" ];
      wants = [ "network-online.target" ];
    });

  systemd.timers.go-choir-offhost-backup-verify = lib.mkIf offHostBackup.enable {
    description = "Weekly off-host backup verification";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = "Sun *-*-* 06:00:00 UTC";
      RandomizedDelaySec = "30m";
      Persistent = false;
    };
  };

  # Weekly prune (owner, 2026-10-31: one solid backup, the last 2 daily
  # snapshot sets; Node B holds delete access for it). node-a's timer starts
  # its prune rest-server at 05:00 UTC Sunday for 2 h
  # (docs/design/offhost-weekly-prune-node-a.patch); this unit follows at
  # 05:05 with its own SSH key and delete password (off-host-backup.sh
  # prune-keygen). Ordered after the nightly backup and before the weekly
  # verify, so a long backup delays it and it delays the verify instead of
  # colliding on the repository lock. The runtime cap sits under the
  # server's 2 h window. Measured by hand on 2026-10-31: prune peak 7.5 GB,
  # repack 6.9 GB at 426 GiB; the repository is 114 GiB after that prune.
  # The Go heap stays under GOMEMLIMIT, the unit throttles at 7G and dies at
  # 9G inside its own cgroup. Never run in the weekly backup's memory line.
  systemd.services.go-choir-offhost-backup-prune = lib.mkIf offHostBackup.enable
    (offHostBackupUnit "go-choir weekly off-host backup prune (restic forget + prune, keeps the last 2 snapshot sets)" "prune" {
      OOMScoreAdjust = 1000;
      MemoryHigh = "7G";
      MemoryMax = "9G";
      TimeoutStartSec = "100min";
      Environment = offHostBackupEnv ++ [ "GOMEMLIMIT=6GiB" ];
      LoadCredential = offHostBackupCredentials ++ [
        "prune-ssh-key:${offHostBackup.secretsDir}/prune-ssh-key"
        "prune-rest-password:${offHostBackup.secretsDir}/prune-rest-password"
      ];
    } // {
      after = [ "network-online.target" "go-choir-offhost-backup.service" ];
      wants = [ "network-online.target" ];
    });

  systemd.timers.go-choir-offhost-backup-prune = lib.mkIf offHostBackup.enable {
    description = "Weekly off-host backup prune";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = "Sun *-*-* 05:05:00 UTC";
      Persistent = false;
    };
  };

  # Every 6 h: the unit FAILS when the last good backup is older than 36 h,
  # the last run was partial, no verify passed in 10 days, or the repository
  # is over 80% of the node-a quota. Failure is visible in `systemctl
  # --failed` and the journal; paging is still a named gap.
  systemd.services.go-choir-offhost-backup-freshness = lib.mkIf offHostBackup.enable
    (offHostBackupUnit "go-choir off-host backup freshness check" "freshness" { });

  systemd.timers.go-choir-offhost-backup-freshness = lib.mkIf offHostBackup.enable {
    description = "Off-host backup freshness check every 6 hours";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnBootSec = "2h";
      OnUnitActiveSec = "6h";
      Persistent = false;
    };
  };

  # The CI deploy gate's guest security-epoch mode (ciGateEpochCheck). The rest
  # of the tmpfiles list is nix/choir-home.nix's; this rule goes into it,
  # straight after the site module's guest directories.
  choirHome.extraTmpfilesRules = [
    "f+ /var/lib/go-choir/ci-gate-epoch-mode 0644 root root - ${ciGateEpochCheck}"
  ];

  # This host's side of the site module (nix/choir-site.nix): choirSite.isHome
  # and, while it is a site, choirSite.siteId come from nix/choir-host.nix. The
  # rest of the home's side is nix/choir-home.nix. A home's site id stays null
  # until the sites table names it; naming it here would change its evaluated
  # system.

  # The guests' resolver and the retention of the host's logs. They are the
  # machine's, not home's (moved here from nix/choir-home.nix on 2026-12-06 so
  # that they do not depend on this host being home, while choir-home.nix
  # defines nothing unless the host is home). The facts of this
  # machine that were in the module's text are literals here.
  choirHome.guestDnsPort = 8053;
  # The unit that serves guests on that port (defined just below).
  choirHome.guestResolver = "unbound";

  # Node B's facts the home module does not hold (nix/choir-home.nix, options
  # without defaults). The numbers were in the module's text; they are this
  # host's (the E-2236: 6 cores, 12 threads, on a btrfs disk).
  choirHome = {
    # Caddy answers the public names on this host's 80 and 443.
    edge = "caddy";
    roomReserveGiB = 100;
    snapshotBudgetGiB = 48;
    vm = {
      cpuCount = 2;
      memMib = 4096;
      interactiveCpuCount = 4;
      interactiveMemMib = 8192;
    };
    # From the hardware (choirHostProfile below): 4096 and 32768 on this host.
    pressure = config.choirHostProfile.derived.pressure;
    gatewayMemoryGiB = 8;
  };

  # The guests' resolver (choirHome.guestDnsPort above). Loopback only; the tap DNAT
  # keeps the guest's source address, so access control names the guest
  # pool (vmmanager guestPoolCIDRs: 10.200.0.0/13 and 10.208.0.0/13) and
  # refuses everything else. Private and link-local answers are stripped
  # (DNS rebinding: a public name must not resolve to a host or LAN
  # address). The host's own resolv.conf is not changed.
  services.unbound = {
    enable = true;
    resolveLocalQueries = false;
    settings.server = {
      interface = [ "127.0.0.1@${toString config.choirHome.guestDnsPort}" ];
      access-control = [
        "0.0.0.0/0 refuse"
        "::/0 refuse"
        "127.0.0.0/8 allow"
        "10.200.0.0/13 allow"
        "10.208.0.0/13 allow"
      ];
      private-address = [
        "0.0.0.0/8" "10.0.0.0/8" "100.64.0.0/10" "127.0.0.0/8" "169.254.0.0/16"
        "172.16.0.0/12" "192.168.0.0/16" "fc00::/7" "fe80::/10" "::ffff:0:0/96"
      ];
      hide-identity = true;
      hide-version = true;
    };
  };
  # The resolver keeps the host secrets out of its mount view, as every go-choir
  # unit does (the home module's choirHome.hostSecretPaths, all of them).
  systemd.services.unbound.serviceConfig.InaccessiblePaths = lib.attrValues config.choirHome.hostSecretPaths;

  # No host log entry is kept longer than 30 days
  # (docs/problems/host-logs-kept-a-day-or-for-ever-2026-11-24.md). That is
  # an UPPER bound only: a nearly full disk may delete sooner. The limits are
  # 21 days, so the worst case leaves margin; scripts/test-node-b-log-retention.sh
  # computes it from these settings and fails over 30.
  #
  # Every deletion goes by a file's OLDEST entry, so the worst age of an
  # entry is: the limit (21 days) + the wait for the daily job (1 day) + one
  # missed run (1 day) = 23 days, which leaves a week for a host that is off
  # (the timers are Persistent: the job runs when the host comes back).
  #
  # Journal: every service's log, and the web access log (Caddy writes to the
  # journal, below). journald names a closed file by its first entry's time
  # and deletes by that. The daily job closes the open file whether or not
  # anything was written, then trims. The ceiling is sized from the measured
  # volume (about 280 MB a day on 2026-11-24 plus about 100 MB of access
  # log: about 8 GB for 21 days); past it, the journal keeps fewer days.
  services.journald.settings.Journal = {
    MaxRetentionSec = "21day";
    MaxFileSec = "1day";
    SystemMaxUse = "12G";
  };
  # Failed and successful login records hold remote addresses. Daily files,
  # 21 of them, and none older than 21 days; rotated when empty too, so an
  # idle file's old records do not wait for a new one. Worst case: a day in
  # one file + 21 days + a day to the next run + a missed run = 24 days.
  services.logrotate.settings = lib.genAttrs [ "/var/log/btmp" "/var/log/wtmp" ] (_: {
    frequency = lib.mkForce "daily";
    rotate = lib.mkForce 21;
    minsize = lib.mkForce null;
    maxage = 21;
    # `ifempty` in the file's block overrides the module's global
    # `notifempty`. Do NOT write `notifempty = false`: the module renders
    # it as `nonotifempty`, which logrotate does not know.
    ifempty = true;
  });
  # logrotate also runs two minutes after every boot and makes up a missed
  # hour: a host that was off does not wait for the next hour mark.
  systemd.timers.logrotate.timerConfig = {
    Persistent = true;
    OnBootSec = "2min";
  };
  # The age job (scripts/node-b-log-age says what it does and why): daily,
  # and two minutes after every boot, so a host that was off is trimmed
  # before it has been up long. It removes the last-login records every run:
  # sshd is told not to show them (PrintLastLog, above); pam_lastlog2 in the
  # login and su stacks writes a new one at the next console login. The dead
  # files are three one-off operator outputs from August to October 2026
  # that no program or document names.
  #
  # The lists go in `environment`, which NixOS writes quoted. A list in
  # serviceConfig.Environment is written raw and systemd keeps only its
  # first word (the gate reads the rendered unit for this reason).
  systemd.services.go-choir-log-age = {
    description = "go-choir: host logs older than 21 days are deleted";
    # logrotate runs first, so the job judges today's rotation record.
    wants = [ "logrotate.service" ];
    after = lib.optional (config.choirHome.edge == "caddy") "caddy.service" ++ [ "systemd-journald.service" "logrotate.service" ];
    path = [ pkgs.coreutils pkgs.gzip pkgs.gnugrep pkgs.gawk pkgs.findutils config.systemd.package ];
    environment = {
      LOG_MAX_DAYS = "21";
      LOGIN_RECORD_FILES = "/var/log/btmp /var/log/wtmp";
      LOGROTATE_STATUS = "/var/lib/logrotate.status";
      JOURNAL_DIR = "/var/log/journal";
      LOGIN_LAST_FILES = "/var/log/lastlog /var/log/lastlog.migrated /var/lib/lastlog/lastlog2.db /var/lib/lastlog/lastlog2.db-wal /var/lib/lastlog/lastlog2.db-shm /var/lib/lastlog/lastlog2.db-journal";
      DEAD_LOG_FILES = "/var/lib/go-choir/rebuild-0333528.log /var/lib/go-choir/rebuild-near-head-20260909.log /var/lib/go-choir/paper-repair-20261029T223916Z.log";
    } // lib.optionalAttrs (config.choirHome.edge == "caddy") {
      CADDY_LOG_DIR = "/var/log/caddy";
    };
    serviceConfig = {
      Type = "oneshot";
      ExecStart = pkgs.writeShellScript "go-choir-log-age" (builtins.readFile ../scripts/node-b-log-age);
    };
  };
  systemd.timers.go-choir-log-age = {
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = "daily";
      OnBootSec = "2min";
      Persistent = true;
    };
  };

  # Nix settings
  nix.settings = {
    experimental-features = [ "nix-command" "flakes" ];
    # Hard-link each new store path's files as it is added instead of
    # waiting for the weekly nix.optimise below (docs/problems/node-b-nix-
    # store-and-host-disk-policy-2026-10-22.md item 1). Costs a hash of each
    # new file at build or substitution time.
    auto-optimise-store = true;
    # nix GCs inside a build when free space falls under min-free, up to
    # max-free, and that GC deletes the build's own not-yet-rooted inputs
    # (2026-09-17: min-free above the deploy floor looped a deploy). So the
    # deploy floor in scripts/node-b-deploy-disk-preflight sits above this
    # band by a deploy's footprint, a guest store compaction and the paper's
    # regrowth (scripts/test_node_b_disk_policy.py checks the inequality),
    # and the preflight also reads the live min-free from /etc/nix/nix.conf
    # and never takes a floor under it plus 10 GiB. Rollback: 80 GiB /
    # 100 GiB (85899345920 / 107374182400); the preflight's guard raises its
    # floor back to 90 GiB on its own at the next deploy.
    min-free = 25769803776;
    max-free = 42949672960;
    # CI builds run on the production host beside guests: max-jobs and cores
    # come from the hardware (choirHostProfile below; two derivations at a
    # time, six cores each, on this host), inside the bounded nix-daemon slice.
    # Remote builders fetch their inputs from cache.nixos.org themselves
    # instead of receiving them over SSH from this host.
    builders-use-substitutes = true;
  };

  # Builds go to node-a (12 cores, 31 GiB; 0.5 ms away) so CI compiles stop
  # competing with guests for this host's memory and CPU
  # (docs/problems/ci-deploy-latency-per-service-go-builds-2026-10-09.md,
  # proposal item 3). The key is node-b-local (/root/.ssh, not in the repo);
  # node-a restricts it to `nix-daemon --stdio`. If node-a is unreachable,
  # Nix builds locally under the budget above.
  # node-a also runs the agents VM (about 10.5 GB resident) and Mike's
  # staging and its container builds, with no memory limits. With 8 jobs a
  # host build plus a Mike build ran node-a out of memory and its OOM
  # killer took the agents VM (2026-10-22 17:35;
  # docs/problems/node-a-oom-kills-agents-vm-during-node-b-builds-2026-10-22.md).
  # 3 jobs keeps a host build's Go compiles to a few GiB.
  nix.distributedBuilds = true;
  nix.buildMachines = [{
    hostName = "node-a-builder";
    protocol = "ssh-ng";
    sshUser = "root";
    sshKey = "/root/.ssh/nix-builder-node-a";
    system = "x86_64-linux";
    maxJobs = 3;
    speedFactor = 10;
    supportedFeatures = [ "benchmark" "big-parallel" "kvm" "nixos-test" ];
  }];
  programs.ssh.knownHosts."node-a-builder" = {
    hostNames = [ "node-a-builder" "51.81.93.94" ];
    publicKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKYpptwKiBVbvuEzT2fE/NfaGDO5CfDBOveEy6UlC/XJ";
  };
  programs.ssh.extraConfig = ''
    Host node-a-builder
      HostName 51.81.93.94
      ConnectTimeout 5
      ServerAliveInterval 15
      ServerAliveCountMax 4
  '';

  # Host memory budget (docs/problems/node-b-memory-overcommitted-swap-
  # 2026-10-09.md, owner direction: swapping is service degradation). Builds
  # are throttled at 6G, killed at 7G, never swap, and die first under OOM:
  # nix-daemon's bounds come from the hardware (nix/choir-site-profile.nix).
  #
  # This server's hardware (OVH SYS-1: Xeon E-2236, 6 cores / 12 threads,
  # 32 GB, two NVMe in an md mirror under btrfs, 476 GiB; nix/hardware.nix and
  # nix/disks.nix). Every host knob that depends on hardware is derived from
  # these lines, never written for this host by name.
  choirHostProfile.hardware = {
    system = "x86_64-linux";
    cpu = { cores = 6; threads = 12; };
    memoryMiB = 32768;
    storage = { tier = "nvme"; usableGiB = 476; };
    bandwidthMbps = 1000;
  };
  # Service VM memory budget on Node B: overrides the profile default (4096 MiB)
  # to run matrix-synapse (1088 MiB) + podcast-worker-b (4672 MiB) = 5760 MiB
  # inside 6144 MiB while preserving >13 GiB free RAM headroom on this 32 GiB host.
  # One-time host secret for podcast-worker-b (mode 0600, root:root):
  #   /var/lib/go-choir/service-secrets/podcast-worker-b/podcast-api-key
  choirSite.serviceBudget.memMiB = 6144;
  boot.kernel.sysctl."vm.swappiness" = 1;


  # Nested virtualization off (kvm_intel nested=0) is in nix/choir-site.nix.
  # ifb: no ifb0/ifb1 of its own (the cake unit makes ifb4eno1).
  boot.extraModprobeConfig = ''
    options ifb numifbs=0
  '';


  # SMT (hyperthreading): left ON by owner ruling (NET-07, DEC-06: until
  # outside users share the host; owner notes, around line 330). The E-2236 is
  # Coffee Lake; L1TF, MDS and VMScape cross-tenant leaks need SMT off for
  # full protection. Cost: 6 cores / 12 threads -> 6 threads, i.e. half the
  # vCPU-schedulable threads for computers (density analysis in the problem
  # doc above). To turn it off, uncomment and reboot:
  # boot.kernelParams = [ "nosmt=force" ];

  # Weekly whole-store optimise. With auto-optimise-store on it only catches
  # what the per-path optimise missed; kept as the backstop.
  nix.optimise = {
    automatic = true;
    dates = [ "Sun 03:30" ];
    randomizedDelaySec = "45min";
    persistent = true;
  };

  # System packages. The operator toolset every server carries is in
  # nix/choir-site-tools.nix (imported by choir-site.nix); only what home alone
  # uses is here.
  environment.systemPackages = with pkgs; [
    # The build toolchain: work done on the host itself; a site compiles nothing.
    gcc
    choirGo # Go toolchain lane (flake.nix choirGo)
    gnumake
    nodejs
    pkg-config
    # Host commands that open home's own databases (mail, auth).
    goChoirPackages.maildctl
    goChoirPackages.demo-account
  ];

  # Timezone
  time.timeZone = "UTC";

  system.stateVersion = "25.11";
}
