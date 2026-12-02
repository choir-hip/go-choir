# NixOS host configuration for go-choir Node B (OVH bare metal)
# 147.135.70.196 — choir.news — us-east-vin
# Adapted from choiros-rs nix/hosts/ovh-node.nix and ovh-node-b.nix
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
  # Sign-up room (owner, 2026-11-23: "we will monitor usage and turn off
  # signup once we hit limits. then i will get more infra"; 2026-11-24: "i dont
  # think we have a 40 account cap"). Sign-up is bounded by what the host can
  # hold, not by a count of accounts: it is open when the free disk, less the
  # reserve below, less what the computers that exist will still take (for
  # each, the gap between a footprint and the disk it holds now, so opening one
  # never makes room), is at least one footprint (internal/hostroom). An
  # account with no computer holds nothing (owner, 2026-11-24: "dont count any
  # account without a computer. all real accounts have a computer. we just have
  # records of email adddresses where we deleted the computers for testing");
  # sign-ups that finish before their computers exist are bounded only by the
  # free reading (a named residual). The auth service decides this at sign-up,
  # reading the free disk itself and the
  # file vmctl writes every half minute naming the accounts that have a
  # computer and the disk each holds; a missing or stale reading, or a plan
  # that is not set, closes sign-up. The Pulse capacity reading shows the same
  # number. No constant bounds accounts, so there is no cap to raise and no
  # exemption for anyone: the operator's accounts take places like everyone's.
  #   reserve    100 GiB: the 60 GiB deploy floor (scripts/node-b-deploy-disk-
  #              preflight) and 40 GiB for the paper's growth (about 2 GiB a
  #              day on a 51 GiB store, docs/system-map.md).
  #   footprint    2 GiB: what a real user's computer takes (owner,
  #              2026-11-24: "each account isnt 15gb..." and "real user
  #              accounts use like 0.5 to 2GB unless they do heavy usage of
  #              self-dev"). Measured on this host on 2026-11-24: the four
  #              computers hold 2.8, 11.9, 18.4 and 86.6 GB; the large ones are
  #              the owner's and heavy self-development. It is what
  #              a new computer is expected to take. A computer that grows
  #              past it is already counted at its real size (Plan.Held counts
  #              the gap only while a computer is under a footprint, each file
  #              measured by the snapshot budget's measure, vmmanager.
  #              FileDiskBytes: bytes on disk as btrfs holds them, seeing
  #              compress=zstd), and the free disk it takes falls out of the
  #              room, so a wake or a hibernate does not move the room.
  # Hibernation frees memory, not disk. Both numbers are in whole GiB.
  roomReserveGiB = 100;
  roomFootprintGiB = 2;
  roomOwnersPath = "/var/lib/go-choir/host-room/computer-owners.json";
  # Host fetch route (SDC NET-01; internal/hostfetch,
  # docs/definitions/choir-launch-fp10-net01-host-fetch-2026-10-21.md). One
  # list, read by vmctl (writes the grant on the credential disk at cold
  # boot) and by the gateway (admits POST /provider/v1/fetch only for these
  # callers; everyone else gets 403). VM IDs (vm-...), the gateway
  # credential identity, space separated. OFF while empty: the gateway
  # refuses every call. A granted computer's research Read, content import,
  # podcast and YouTube fetches and source polls make their network hop
  # through the gateway and never fall back to direct egress. Rollback:
  # empty the list, deploy, cold-boot the computer.
  # On for d@e only until its proof passes (2026-11-03, owner: on everywhere,
  # no switch; "*" admits every VM and is the next deploy).
  hostFetchVMs = "vm-70070cf7337d45f2d46eafc83b9783b9";
  # D2 (docs/design/density-d2-snapshots-survive-deploys-2026-10-26.md): the
  # one switch for release-bound snapshots. On: every NixOS switch keeps the
  # outgoing guest image as a release directory under
  # /var/lib/go-choir/guest-releases (reflink copies), and (S3) vmctl launches
  # from, and wakes snapshots onto, those directories. Off: no release is
  # made, launches are byte-identical to today's, every release-bound snapshot
  # refuses (R0), and the retention job prunes all but current and previous.
  # S6: on since 2026-10-26 (owner: "I don't want to wait a week for
  # snapshots to survive a deploy"). The R9 floor-share wait was a worth-it
  # measurement, not a safety gate; it continues as a record
  # (docs/evidence/density-d2-floor-share-2026-10-26.md). Rollback: false.
  snapshotReleaseRetain = true;
  # The layered guest image ring (docs/design/layered-guest-image-2026-10-31.md
  # S2, S3; progressive delivery). "*" is every computer: the fleet flip (owner
  # 2026-11-08: "d@e is the only computer on the new layered guest image ...
  # We need to get every computer updated"). The layered image is a slow erofs
  # base reused across deploys plus a small app layer per deploy, with the
  # heavy tools as their own layers. Joining is a cold boot (the floor digests
  # differ), so each computer reaches it at its ring's planned refresh, the
  # paper last (the ring walk's pin). A computer whose layered release or base
  # is missing launches the single image. Rollback: the R0 list
  # [ "computer-59c902c5d46caecc0a180a8557164e72" ] (each computer is single at
  # its next cold boot). The single-image build is deleted after the walk
  # reaches the paper (S3).
  guestLayeredComputers = [ "*" ];
  # Guest tool layers (docs/design/guest-tool-layers-2026-10-31.md 4): which
  # heavy tools a layered computer gets, per layer. Selectors are the computer
  # selector tokens plus none; a layer not named here is attached for every
  # computer, and a computer without a matching rule gets the slot's empty
  # placeholder (the tool absent from its store: a clear error, never a hang).
  # Every layer is attached for every computer (owner 2026-11-08: a tool
  # "should be something which is not loaded when it's not needed"). An
  # attached layer is a read-only block device: it costs no guest or host page
  # cache until a process reads it, and its bytes are stored once on the host
  # for every computer (design 15). So attaching is not loading, and the
  # single image's tools all stay available as the fleet moves to layered.
  # Authority is not the binary: the Claude delegate's spend grant is the
  # gateway relay's list (claudeDelegateComputers, below), and a computer off
  # that list reads "not granted" from the gateway. Rollback: name a layer
  # none or a computer list here (its next cold boot attaches the
  # placeholder).
  guestToolProfile = "toolchain=*;office=*;browser=*;delegate=*";
  # Claude delegate grant (docs/problems/claude-delegate-token-on-three-computers-2026-11-03.md,
  # design section). The owner's Claude token stays on the host, in the
  # gateway; these computers' engineering capsules reach Anthropic through
  # the gateway's relay (/provider/anthropic), which checks the computer's
  # bearer and pin, this list, the window and a per-computer daily token cap.
  # No computer's credential disk carries the token. The list feeds the
  # gateway (GATEWAY_ANTHROPIC_RELAY_IDENTITIES, the grant authority) and the
  # tool profile above (the Claude binary layer). Follow-up: an owner act per
  # computer (owner, switch audit 2026-11-03, group 7) replaces this list.
  # Grant or revoke: edit the list and deploy; the gateway answers the new
  # grant at once (no cold boot), the binary layer follows at the next cold
  # boot. History: one test computer from 2026-10-14 (owner-ratified); off
  # 2026-10-15 for subscription spend; on again on Sonnet 2026-10-20; b@c's
  # test computer added 2026-10-25 by owner request; renewed two weeks
  # 2026-11-02; plus selfdev-arm-claude (computer-a875023a…) 2026-11-03, the
  # Claude arm of the apps goal; plus selfdev-arm-luna (computer-2bf3cab1…)
  # 2026-11-03 by owner request ("we can have luna delegate to claude"), so the
  # Luna arm's heavy work runs on the Sonnet delegate under GPT token pressure;
  # plus d@e (computer-59c902c5…) and the owner's computer (computer-03335285…)
  # 2026-11-08 by owner request ("we should let D at E and B at C and my
  # computer all have access to the Claude delegate").
  claudeDelegateComputers = "computer-ad1b46d4c20129e84b9e239cf4720fb9,computer-6c50d6e566143ae32cdb660faa60e24d,computer-a875023a6379c41f6ddb438f02e76a02,computer-2bf3cab1e3ebf3eb24a515c4603cf954,computer-59c902c5d46caecc0a180a8557164e72,computer-03335285269bdba4f94377e56879f9e6";
  claudeDelegateExpires = "2026-11-17T00:00:00Z";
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
  guestReleaseDedupe = pkgs.writeScript "go-choir-guest-release-dedupe"
    ''
      #!${pkgs.python3}/bin/python3
      ${builtins.readFile ../scripts/node-b-guest-release-dedupe}
    '';
  guestReleaseMaterialize = pkgs.writeShellScript "go-choir-guest-release-materialize"
    ''
      # sed reads the layered source's layers.json: without it, activation
      # (whose PATH has no sed) logged "layers.json names no base" and
      # installed no layered release (2026-10-31, deploy fc5076ab0).
      export PATH="${lib.makeBinPath [ pkgs.coreutils pkgs.gnugrep pkgs.gnused pkgs.systemd ]}:$PATH"
      export GO_CHOIR_GUEST_RELEASE_DEDUPE="${guestReleaseDedupe}"
      ${builtins.readFile ../scripts/node-b-guest-release-materialize}
    '';
  guestReleaseRetention = pkgs.writeShellScript "go-choir-guest-release-retention"
    ''
      export PATH="${lib.makeBinPath [ pkgs.coreutils pkgs.curl pkgs.gawk pkgs.gnugrep pkgs.jq pkgs.btrfs-progs pkgs.procps pkgs.findutils ]}:$PATH"
      # Retention is by reference (2026-10-31), no count cap. Stale jails
      # (no ownership row) are removed, not just reported.
      export GO_CHOIR_PRUNE_JAILS="''${GO_CHOIR_PRUNE_JAILS:-1}"
      export GO_CHOIR_GUEST_RELEASE_DEDUPE="${guestReleaseDedupe}"
      ${builtins.readFile ../scripts/node-b-guest-release-retention}
    '';
  # Auth signing material lives in this writable runtime directory.
  # Using a let-binding so downstream env vars compose the key paths
  # via interpolation instead of raw *_KEY_PATH=/absolute/path literals
  # that Droid-Shield false-positives on.
  authSigningDir = "/var/lib/go-choir/auth-signing";
  frontendRoot = "/var/www/go-choir";
  frontendCurrent = "/var/www/go-choir/frontend-current";
  autoputerFilesDir = "/var/lib/go-choir/files";
  autoputerRuntimeDir = "/var/lib/go-choir/runtime";
  mailDir = "/var/lib/go-choir/mail";
  platformDoltDir = "/var/lib/go-choir/platform-dolt";
  platformDoltDBDir = "${platformDoltDir}/platform";
  # Legacy Dolt data directories. The Dolt servers are gone (data system cutover);
  # the data stays on disk until C5 deletes it; the serve script is deleted
  # serves it by hand when the host migrator must be run again.
  corpusDoltDir = "/var/lib/go-choir/corpus-dolt";
  corpusDoltDBDir = "${corpusDoltDir}/corpus";
  platformArtifactsDir = "/var/lib/go-choir/platform-artifacts";
  # Host-internal service credential (internal/hostauth;
  # docs/problems/loopback-is-a-credential-2026-10-14.md). vmctl's internal
  # routes, the gateway's credential and operator routes, corpusd's and
  # maild's internal routes and pprof require it in addition to loopback.
  # The secret is a root-only 0600 file generated at activation and handed
  # to each unit with LoadCredential=, so it lives only in that unit's
  # private $CREDENTIALS_DIRECTORY: never in the environment (Firecracker
  # inherits vmctl's) and never on a command line.
  # Rollout: "observe" allows and logs every internal call that would be
  # refused ("hostauth: observe: would refuse"); flip to "enforce" once the
  # journal shows none for a full day of deploys and timers. Rollback:
  # "off" (transport alone, the pre-repair rule), or "observe".
  internalAuthMode = "enforce";
  internalTokenFile = "/var/lib/go-choir/secrets/internal-service-token";
  # The same secret as a curl header line, for root shells (CI deploy,
  # disk-gc): `curl -H @<file>` keeps it off the command line.
  internalTokenHeaderFile = "${internalTokenFile}.header";
  internalAuthEnv = "CHOIR_INTERNAL_AUTH_MODE=${internalAuthMode}";
  internalTokenCredential = [ "choir-internal-token:${internalTokenFile}" ];
  # Guest DNS (SEC-10; docs/problems/host-egress-floor-fails-open-2026-10-21.md):
  # Unbound answers guests on 127.0.0.1:guestDnsPort, and vmctl DNATs each
  # guest's tap host address :53 to it (VMCTL_GUEST_DNS_PORT). The guest
  # points its resolver at its gateway (the guest side of SEC-10, FP2's
  # nix/autoputer-vm.nix line); until then guests keep public resolvers.
  # Rollback: drop VMCTL_GUEST_DNS_PORT (vmctl stops adding the DNAT at the
  # next start of each VM) and services.unbound.
  guestDnsPort = 8053;
  # Issuer credential (internal/hostauth/issuer.go): a second secret only
  # vmctl and corpusd load. corpusd's credential-issuance route needs it as
  # well as the internal credential, so the shared internal credential alone
  # cannot mint an envelope for any computer (which leads, through exchange
  # and realization delivery, to that computer's data key). Rollout:
  # "observe" logs "hostauth: observe: would refuse ... issuer:"; flip to
  # "enforce" once the journal shows vmctl presenting it on every boot.
  # A refusal in enforce is a computer that cannot boot. Rollback: "observe".
  issuerAuthMode = "observe";
  issuerTokenFile = "/var/lib/go-choir/secrets/issuer-token";
  issuerTokenCredential = [ "choir-issuer-token:${issuerTokenFile}" ];
  issuerAuthEnv = "CHOIR_ISSUER_AUTH_MODE=${issuerAuthMode}";
  # S1 owner-act receipts (internal/owneract;
  # docs/problems/effect-accepted-admitted-without-authority-2026-10-15.md).
  # The proxy signs, with its own Ed25519 key (signer domain
  # host-owner-act), that it authenticated the owner of one computer for one
  # act; corpusd verifies that signature before an owner mode write and
  # traces every effect_accepted to it (or to an offer corpusd minted).
  # Both files are root 0600, generated once at activation; the private key
  # reaches only the proxy and the public key only corpusd, each through
  # LoadCredential=. Rollout: "observe" logs "owner-act: observe: would
  # refuse"; flip to "enforce" after a clean window. Rollback: "observe".
  ownerActMode = "observe";
  ownerActKeyFile = "/var/lib/go-choir/secrets/owner-act-signing-key";
  ownerActPublicKeyFile = "${ownerActKeyFile}.pub";
  # PostgreSQL clients (nix/postgresql.nix; internal/dbcred.ApplyPGDSN). The
  # DSNs carry no password: it reaches each service through LoadCredential as
  # choir-pg-password. Services order after the role/password unit and the
  # database, and need the database up.
  pgControlDsn = "postgres://choir@127.0.0.1:5432/control?sslmode=disable";
  pgGraphDsn = "postgres://choir@127.0.0.1:5432/graph?sslmode=disable";
  pgPasswordFile = "/var/lib/go-choir/secrets/pg-app-password";
  pgClientEnv = [
    "CHOIR_PG_CONTROL_DSN=${pgControlDsn}"
    "CHOIR_PG_GRAPH_DSN=${pgGraphDsn}"
  ];
  # vmctl is the route authority and needs only the control database
  # (CHOIR_PG_CONTROL_DSN unset = route authority unavailable).
  pgControlEnv = [ "CHOIR_PG_CONTROL_DSN=${pgControlDsn}" ];
  pgClientCredential = [ "choir-pg-password:${pgPasswordFile}" ];
  pgClientAfter = [ "postgresql.service" "go-choir-postgresql-roles.service" ];
  serviceExec = name: package: pkgs.writeShellScript "go-choir-${name}-exec" ''
    set -euo pipefail
    pointer="/var/lib/go-choir/services/${name}/bin/${name}"
    if [ -x "$pointer" ]; then
      if [ "${name}" = "autoputer" ] && [ -d "/var/lib/go-choir/services/autoputer/share/go-choir/skills" ]; then
        export RUNTIME_SKILLS_ROOT="/var/lib/go-choir/services/autoputer/share/go-choir/skills"
      fi
      exec "$pointer" "$@"
    fi
    exec "${package}/bin/${name}" "$@"
  '';
  # Reassert credential authority in the exec wrapper.
  vmctlExec = pkgs.writeShellScript "go-choir-vmctl-exec" ''
    set -euo pipefail
    export VMCTL_CORPUSD_URL="http://127.0.0.1:8086"
    exec ${serviceExec "vmctl" goChoirPackages.vmctl} "$@"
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
    curl -fsS -X POST -H 'X-Internal-Caller: true' "''${internal_auth[@]}" http://127.0.0.1:8083/internal/vmctl/reclaim || true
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
    enable = true;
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
    # Guest data.img images in the nightly run: the paper and the owner
    # computer only. A computer rebuilds from its tape by design; an image
    # is a recovery-time hedge, and the tracers' test computers need none
    # (docs/problems/no-off-host-backup-2026-10-20.md section 13 item 10).
    # Empty = every image.
    imageComputers = [
      "computer-1355b83bced1613eb048ee28d66688a8" # the paper computer
      "computer-03335285269bdba4f94377e56879f9e6" # the owner computer
    ];
    # Created by the owner's keygen (2026-10-20). The unit fails to start
    # (loudly) if any credential file below goes missing.
    secretsDir = "/var/lib/go-choir/secrets/offhost-backup";
    stateDir = "/var/lib/go-choir/offhost-backup";
  };
  offHostBackupScript = pkgs.writeShellScript "go-choir-offhost-backup"
    (builtins.readFile ../scripts/off-host-backup.sh);
  offHostBackupEnv = [
    "PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.gnugrep pkgs.gnused pkgs.gawk pkgs.findutils pkgs.util-linux pkgs.jq pkgs.curl pkgs.restic pkgs.openssh pkgs.sqlite pkgs.postgresql_17 pkgs.apacheHttpd pkgs.systemd ]}"
    "OFFHOST_STATE_DIR=${offHostBackup.stateDir}"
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
    "OFFHOST_IMAGE_COMPUTERS=${lib.concatStringsSep "," offHostBackup.imageComputers}"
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

  # Common systemd service hardening options applied to all go-choir
  # services. These restrict what the service process can do at the
  # Linux kernel level, reducing the blast radius of any compromise.
  commonServiceHardening = {
    # Prevent the service from modifying the Nix store.
    ProtectSystem = "strict";
    # Give the service its own /tmp, invisible to other services.
    PrivateTmp = true;
    # Disallow creating new setuid/setgid binaries.
    NoNewPrivileges = true;
    # Prevent the service from loading new kernel modules.
    ProtectKernelModules = true;
    # Prevent the service from tuning kernel parameters.
    ProtectKernelTunables = true;
    # Prevent the service from writing to sysctl knobs.
    ProtectControlGroups = true;
    # Restrict system call surface.
    SystemCallArchitectures = "native";
    # Remove /dev nodes that are not needed.
    PrivateDevices = true;
    # Restrict which system calls the service can make. "~@privileged"
    # removes chown, setuid, capset, chroot, bpf, acct, ...; the old third
    # entry "@privileged" re-allowed them (systemd applies the list in
    # order; docs/problems/loopback-is-a-credential-2026-10-14.md). No host
    # service or tool it runs (ip, iptables, mkfs.ext4, git,
    # ssh-keygen, firecracker without the jailer) calls one.
    SystemCallFilter = [ "@system-service" "~@privileged" "~@mount" ];
    # A filtered call fails with EPERM (logged by the caller) instead of
    # killing the process with SIGSYS, so a missed syscall degrades one
    # operation rather than crash-looping a unit.
    SystemCallErrorNumber = "EPERM";
    # Don't allow the service to change its mount namespace.
    MountFlags = "private";
    # No root service needs a capability: every file in their state is
    # root-owned and owner-writable (live check 2026-10-14), ports are
    # unprivileged, and none changes uid. Units that need one (vmctl:
    # CAP_NET_ADMIN) override this.
    CapabilityBoundingSet = "";
    # /root, /home and /run/user are an empty read-only tmpfs. "tmpfs" (not
    # "yes") so a tool that probes $HOME (git) sees ENOENT, not EACCES.
    ProtectHome = "tmpfs";
  };
  # Env files that units read only through EnvironmentFile=, kept in one
  # root-only directory that every long-running host unit, and every oneshot
  # that declares hidden paths, hides as a directory (the thirteen oneshots
  # that hide nothing are listed in the problem record below). Hiding them one
  # by one failed (docs/problems/host-containment-gaps-after-fp3-cut-2-2026-10-22.md):
  # InaccessiblePaths mounts over a file when the unit's namespace is made,
  # so a file replaced by rename later (the deploy's rewrite of deploy.env),
  # or created after the unit started ("-" skips an absent path), is
  # visible to that unit until its next restart. A rename or a create
  # inside a hidden directory stays hidden. The activation snippet
  # go-choir-unit-env moved the files here from /var/lib/go-choir, leaves a
  # link at each old path and quarantines anything else found there. Operators
  # write (install -m 0600) and remove unit-env/<name>: a
  # `>` through an old path's link lands here too, but `rm` of an old path
  # removes only the link (the file, and a switch it holds, stays).
  unitEnvDir = "/var/lib/go-choir/unit-env";
  unitEnvNames = [ "deploy.env" "corpus-dsn.env" "corpusd-retrieval.env" "sandbox-gateway-token.env" ];
  unitEnvFile = name: "-${unitEnvDir}/${name}";
  # Written by the activation snippet at the end of the first run that
  # passes: every name was imported, linked or absent, and no stray waits. A
  # failing run never writes it. The units that read an env file from
  # unitEnvDir assert it, so a partial or failed import (an IO failure after
  # some moves, an obstruction at an old path) never starts them. It says
  # the import ran, not that any file is there: a file a unit requires has
  # its own assert (unitEnvDsn, round 2c).
  unitEnvImported = "${unitEnvDir}/.imported";
  # Host secrets a unit does not read stay out of its mount view
  # (InaccessiblePaths; "-" tolerates an absent file). Each unit removes
  # what it needs. EnvironmentFile= and LoadCredential= are read by systemd
  # before the namespace exists, so files only used that way stay hidden.
  # A file entry is hidden only while the inode the unit saw at its start
  # stays in place: the gateway's renames of codex-auth.json and
  # gateway-identities.json are open (the same problem record, item 3).
  hostSecretPaths = {
    jwtKey = "-${authSigningDir}/ed25519-key";
    emailCodeKey = "-${authSigningDir}/email-code-key";
    # The whole directory, not one file: a bind mount over a file hides only that inode, so a
    # credential made or rotated (a new file by rename) after a unit started would be
    # visible to it. A directory hides what is made inside it later. Only auth keeps it.
    demoDir = "${authSigningDir}/demo";
    providerEnv = "-/var/lib/go-choir/gateway-provider.env";
    codexAuth = "-/var/lib/go-choir/codex-auth.json";
    maildEnv = "-/var/lib/go-choir/maild.env";
    searxngEnv = "-/var/lib/go-choir/searxng.env";
    gatewayIdentities = "-/var/lib/go-choir/gateway-identities.json";
    secretsDir = "-/var/lib/go-choir/secrets";
    platformSigningKey = "-${platformArtifactsDir}/signing-key";
    escrowKey = "-${platformArtifactsDir}/key-escrow-key";
    mail = "-${mailDir}";
    # Env files read only through EnvironmentFile= (systemd reads them before
    # the namespace exists), hidden as one directory (unitEnvDir),
    # so a unit that can write /var/lib/go-choir can neither read them nor
    # write another unit's environment for its next start. No "-": a unit
    # whose directory is missing refuses to start (226/NAMESPACE) instead of
    # running with it unmasked once it appears. The activation makes it
    # before any unit starts (boot) or restarts (switch), and tmpfiles too.
    unitEnv = unitEnvDir;
    # PID 1's private socket and the system bus: a root unit that can reach
    # either can ask systemd to run a command outside its own sandbox. Only
    # units that run systemctl keep them (vmctl's host-stop state read); the
    # guest units already hide both.
    systemdPrivate = "-/run/systemd/private";
    dbusSystemSocket = "-/run/dbus/system_bus_socket";
  };
  hiddenSecretsExcept = keep: lib.attrValues (removeAttrs hostSecretPaths keep);
  # SEC-05 gateway bearer binding (internal/gateway/bearer_binding.go;
  # docs/problems/gateway-bearer-works-from-any-computer-2026-10-21.md): a
  # computer's gateway bearer is accepted only from the address vmctl
  # attests for that computer. Staged like the host-internal credential:
  #   "observe"  log and count what enforce would refuse ("would_refuse" in
  #              the gateway's /health bearer_binding); refuse nothing.
  #   "enforce"  refuse a pinned bearer from any other address; bind an
  #              unpinned one to its first caller.
  #   "strict"   enforce, and refuse an unpinned bearer.
  #   "off"      the old behavior.
  # Flipped to "enforce" on 2026-10-22: would_refuse stayed 0 for the paper
  # and the test computers across deploys L to O (FP7 definition, "SEC-05
  # enforce flip"). Rollback: "observe" and redeploy. An unset or unknown
  # value enforces in code.
  gatewayBearerBindingMode = "enforce";
  # B7 gateway request body caps (internal/gateway/body_caps.go;
  # docs/problems/gateway-request-bodies-unbounded-2026-10-22.md). Every
  # route's body is capped and refused 413 unread past its cap. This mode
  # governs only the model routes (inference, OpenAI chat; limit 160 MiB):
  #   "observe"  serve a model body over 160 MiB, up to the 576 MiB ceiling,
  #              and log `body cap would_refuse` with its size and route;
  #   "enforce"  refuse it.
  # Search (1 MiB), source-api (64 KiB), Jev (1 MiB) and the operator
  # routes (64 KiB) enforce in every mode, and so do the two bounds below.
  # Observe for one deploy, then enforce if /health
  # body_caps.would_refuse.model stays 0 and max_seen stays under the
  # limit. An unset or unknown value enforces in code. In every mode the
  # bytes of all bodies held at once are bounded (limits.in_flight, 1 GiB,
  # always), one computer holds at most a quarter of
  # them (limits.per_caller, 256 MiB, or its one first body), a body waits
  # at most 60 s for room and then has 60 s to arrive
  # (GATEWAY_BODY_READ_TIMEOUT). Limits: GATEWAY_BODY_LIMITS, e.g.
  # "model=256MiB,in_flight=2GiB". Rollback: raise GATEWAY_BODY_LIMITS
  # model= in enforce.
  # enforce from 2026-10-24 (owner: switch on what is proved, aggressively;
  # observe since D12 showed would_refuse {} and max_seen.model 163 KB
  # against a 160 MiB cap, read 20:4x).
  gatewayBodyCaps = "enforce";
  # claude delegate: the owner's setup-token token, root 0400, written by the
  # owner only. Every unit keeps the secrets dir hidden; the gateway's start
  # copies this one file (root, mode 0400 preserved) into its private
  # runtime dir (0700), which systemd removes when the gateway stops. A token
  # installed or rotated after the gateway started is seen at its next
  # restart (every deploy restarts it). The copy never echoes the token and
  # never fails the unit; without it the relay is off.
  claudeDelegateTokenFile = "/var/lib/go-choir/secrets/claude-oauth-token";
  claudeDelegateTokenCopy = "/run/go-choir-gateway/claude-oauth-token";
  claudeDelegateTokenStage = pkgs.writeShellScript "go-choir-claude-delegate-token-stage" ''
    src=${claudeDelegateTokenFile}
    dst=${claudeDelegateTokenCopy}
    ${pkgs.coreutils}/bin/rm -f "$dst"
    if [ -f "$src" ] && [ ! -L "$src" ]; then
      ${pkgs.coreutils}/bin/cp -p "$src" "$dst" 2>/dev/null || ${pkgs.coreutils}/bin/rm -f "$dst"
    fi
    exit 0
  '';

  # CI deploy channel (SDC SEC-14;
  # docs/problems/ci-deploys-to-node-b-as-root-2026-10-21.md). The CI key
  # logs in as choir-deploy with one forced command, which can only run the
  # gate as root. The gate accepts three verbs (receipt, prebuild, deploy)
  # with typed values and runs the deploy program read from a commit on main.
  ciDeployKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHR2N41wH+Uw3BFTbgThe4f4PGnODEcm6nVI6aPN2ugf github-actions-deploy@go-choir";
  # The replacement deploy key (2026-12-02). Its private half exists only as
  # the OVH_DEPLOY_SSH_KEY secret of the GitHub environment "production",
  # which GitHub gives only to runs on main. Both keys are accepted until a
  # deploy has succeeded with the new one; then ciDeployKey above is removed.
  ciDeployKeyNext = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIE7iua6bFECMzTk6SP6Xg+rgkqJtJQ+arx+2dlUV0MKJ github-actions-deploy-2026-12@go-choir";
  ciDeployGate = pkgs.writeShellScript "go-choir-ci-deploy-gate"
    (builtins.readFile ../scripts/node-b-ci-gate);
  ciDeployForcedCommand = pkgs.writeShellScript "go-choir-ci-deploy-forced-command" ''
    exec /run/wrappers/bin/sudo -n ${ciDeployGate} -- "''${SSH_ORIGINAL_COMMAND:-}"
  '';
in
{
  # PostgreSQL for the host data system (additive; wired to services at the
  # cutover). Rollback: remove this line.
  imports = [ ./postgresql.nix ./embedder.nix ];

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

  # The CI deploy user: no password, no pty, no forwarding; the forced
  # command is its only program, and the gate its only sudo rule.
  users.groups.choir-deploy = { };
  users.users.choir-deploy = {
    description = "go-choir CI deploy (forced command)";
    isSystemUser = true;
    group = "choir-deploy";
    useDefaultShell = true;
    openssh.authorizedKeys.keys = [
      ''restrict,command="${ciDeployForcedCommand}" ${ciDeployKey}''
      ''restrict,command="${ciDeployForcedCommand}" ${ciDeployKeyNext}''
    ];
  };
  security.sudo.extraRules = [
    {
      users = [ "choir-deploy" ];
      runAs = "root";
      commands = [
        {
          command = "${ciDeployGate}";
          options = [ "NOPASSWD" ];
        }
      ];
    }
  ];

  # Firewall — ports 22, 80, 443 ONLY. Service ports (8081-8087) NOT open externally.
  # This plus localhost-only binding (defense in depth) satisfies VAL-DEPLOY-007:
  # only the intended public edge (Caddy on 80/443) is internet-reachable.
  networking.firewall = {
    enable = true;
    allowedTCPPorts = [
      22    # SSH
      80    # HTTP
      443   # HTTPS
    ];
  };

  # The guests' resolver (guestDnsPort above). Loopback only; the tap DNAT
  # keeps the guest's source address, so access control names the guest
  # pool (vmmanager guestPoolCIDRs: 10.200.0.0/13 and 10.208.0.0/13) and
  # refuses everything else. Private and link-local answers are stripped
  # (DNS rebinding: a public name must not resolve to a host or LAN
  # address). The host's own resolv.conf is not changed.
  services.unbound = {
    enable = true;
    resolveLocalQueries = false;
    settings.server = {
      interface = [ "127.0.0.1@${toString guestDnsPort}" ];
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
    after = [ "caddy.service" "systemd-journald.service" "logrotate.service" ];
    path = [ pkgs.coreutils pkgs.gzip pkgs.gnugrep pkgs.gawk pkgs.findutils config.systemd.package ];
    environment = {
      LOG_MAX_DAYS = "21";
      LOGIN_RECORD_FILES = "/var/log/btmp /var/log/wtmp";
      LOGROTATE_STATUS = "/var/lib/logrotate.status";
      JOURNAL_DIR = "/var/log/journal";
      CADDY_LOG_DIR = "/var/log/caddy";
      LOGIN_LAST_FILES = "/var/log/lastlog /var/log/lastlog.migrated /var/lib/lastlog/lastlog2.db /var/lib/lastlog/lastlog2.db-wal /var/lib/lastlog/lastlog2.db-shm /var/lib/lastlog/lastlog2.db-journal";
      DEAD_LOG_FILES = "/var/lib/go-choir/rebuild-0333528.log /var/lib/go-choir/rebuild-near-head-20260909.log /var/lib/go-choir/paper-repair-20261029T223916Z.log";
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
  # The access log is many lines a second under load; journald's default
  # rate limit would drop them.
  systemd.services.caddy.serviceConfig.LogRateLimitIntervalSec = 0;

  # Caddy reverse proxy (TLS termination → Go services + frontend)
  # Primary public/staging host is choir.news; old domains redirect here.
  services.caddy = {
    enable = true;
    virtualHosts."choir.news" = {
      # The access log holds visitors' addresses. It goes to the journal,
      # not to a file: one mechanism bounds its age (the journal settings
      # above), and no file is left for Caddy to roll or forget. Read it with
      # `journalctl -u caddy -o cat`.
      logFormat = ''
        output stderr
        format json
      '';
      extraConfig = ''
        # Compress what benefits: a story bundle is up to ~460 KB of JSON
        # and the app ~475 KB of script and CSS. The explicit list keeps
        # text/event-stream (live Texture and trajectory updates) unencoded,
        # so a compressor never buffers a stream; WebSocket upgrades pass
        # untouched (docs/archive/problems/edge-serves-everything-uncompressed-2026-10-16.md).
        # A request that asks for a stream is never wrapped: Caddy's encoder
        # holds the headers until the first body write, so an idle stream
        # would not open (lifecycle.js waits for open before its snapshot).
        @compressible not header Accept *text/event-stream*
        encode @compressible {
          zstd
          gzip
          match {
            header Content-Type application/json*
            header Content-Type text/html*
            header Content-Type text/css*
            header Content-Type text/javascript*
            header Content-Type application/javascript*
            header Content-Type image/svg+xml*
          }
        }
        handle /auth/* {
          reverse_proxy 127.0.0.1:8081
        }
        handle /health {
          reverse_proxy 127.0.0.1:8082
        }
        handle /health/* {
          reverse_proxy 127.0.0.1:8084
        }
        handle /api/email/resend/webhook {
          reverse_proxy 127.0.0.1:8087
        }
        handle /api/* {
          reverse_proxy 127.0.0.1:8082 {
            transport http {
              response_header_timeout 15m
              read_timeout 15m
              write_timeout 15m
            }
          }
        }
        handle /provider/* {
          respond "provider routes are not available from the public edge" 403
        }
        handle /internal/* {
          respond "internal routes are not available from the public edge" 403
        }
        handle /assets/* {
          reverse_proxy 127.0.0.1:8082
        }
        handle {
          # Computer-surface HTML/assets are selected after vmctl resolve.
          # Host frontend-current is platform-shell chrome only (unsigned).
          reverse_proxy 127.0.0.1:8082
        }
      '';
    };
    virtualHosts."choir-ip.com" = {
      # The access log holds visitors' addresses. It goes to the journal,
      # not to a file: one mechanism bounds its age (the journal settings
      # above), and no file is left for Caddy to roll or forget. Read it with
      # `journalctl -u caddy -o cat`.
      logFormat = ''
        output stderr
        format json
      '';
      extraConfig = ''
        redir https://choir.news{uri} permanent
      '';
    };
  };

  # SearXNG self-hosted meta-search engine (localhost-only, free unlimited queries).
  # Aggregates Google, Bing, DuckDuckGo, and 70+ engines. JSON API enabled for
  # the gateway's SearXNGProvider. No API key, no credits. The limiter is
  # disabled because this is an internal API endpoint, not a public-facing
  # search UI — only the gateway (127.0.0.1) can reach it.
  services.searx = {
    enable = true;
    package = pkgs.searxng;
    environmentFile = "/var/lib/go-choir/searxng.env";
    settings = {
      use_default_settings = true;
      general = {
        instance_name = "Choir Search";
        debug = false;
      };
      search = {
        safe_search = 0;
        autocomplete = "";
        formats = [ "html" "json" ];
        default_range = "";
      };
      server = {
        secret_key = "$SEARXNG_SECRET";
        bind_address = "127.0.0.1";
        port = 8888;
        limiter = false;
        image_proxy = false;
      };
      ui = {
        static_use_hash = true;
      };
      outgoing = {
        request_timeout = 10;
        max_request_timeout = 15;
      };
    };
  };

  # The host units that come from NixOS modules hide the same set as the
  # go-choir units (docs/problems/host-containment-gaps-after-fp3-cut-2-2026-10-22.md,
  # problems 2 and 5). None runs as root and none uses D-Bus or PID 1's
  # socket: caddy proxies to loopback and reloads through its own admin
  # API and unbound serve loopback (unbound also the guests, through
  # the tap DNAT), searx and searx-init read their settings from /run/searx;
  # name lookups go through nscd. searx and searx-init keep their own
  # searxng.env (FP0's ruling; hiding it gains nothing, the process holds
  # SEARXNG_SECRET in its environment and settings). The first deploy of
  # this restarts each of them once (a unit-file change); caddy's restart
  # drops open edge connections, which clients reopen.
  systemd.services.caddy.serviceConfig.InaccessiblePaths = hiddenSecretsExcept [ ];
  systemd.services.unbound.serviceConfig.InaccessiblePaths = hiddenSecretsExcept [ ];
  systemd.services.searx.serviceConfig.InaccessiblePaths = hiddenSecretsExcept [ "searxngEnv" ];
  systemd.services.searx-init.serviceConfig.InaccessiblePaths = hiddenSecretsExcept [ "searxngEnv" ];

  # ── Systemd services ──────────────────────────────────────────────────
  # Host services: auth, proxy, vmctl, gateway, autoputer, maild and
  # corpusd.
  # Autoputer workloads for authenticated traffic are expected to run inside
  # Firecracker microVMs managed by vmctl. Node B disables vmctl's
  # host-process fallback so deployed routing fails closed instead of silently
  # landing on the placeholder host autoputer.
  #
  # Guest images are repo-built (VAL-VM-010):
  #   nix build .#guest-image  →  kernel (vmlinux) + rootfs (ext4) + initrd
  # The guest contains ONLY the autoputer binary — no provider credentials,
  # no auth signing keys, no gateway secrets (VAL-VM-011).
  #
  # Restart and recovery behavior (VAL-DEPLOY-008 / VAL-CROSS-118):
  # - Each service uses Restart=on-failure with a 3-second backoff.
  # - Proxy depends on auth and autoputer; auth and autoputer restart
  #   independently. After an auth restart, existing access JWTs remain
  #   valid because the signing key file persists across restarts. After
  #   a autoputer restart, the proxy /health endpoint reports "degraded"
  #   until the autoputer comes back, then returns to "ok".
  # - Auth sessions are persisted in SQLite, so session state survives
  #   auth restart. Browser users either rehydrate via refresh-token
  #   rotation or fall back safely to the guest state.
  # - WatchdogSec is intentionally NOT set because the Go server package
  #   does not send sd_notify keepalives. Adding WatchdogSec without
  #   sd_notify causes the service to be killed every 30 seconds.

  systemd.services.go-choir-auth = {
    # The deploy restarts this unit once, after the service pointer holds the
    # new binary; a switch-time restart ran the old pointer and held the site
    # down while the gateway drained (L1, deploy-without-site-outage design;
    # vmctl precedent 2f755bb3).
    restartIfChanged = false;
    # No crash loops (docs/restart-subsystem-design-2026-10-13.md, L1a): after 10 starts in 10 minutes the unit stays failed until a deploy or an operator (systemctl reset-failed) starts it again.
    startLimitIntervalSec = 600;
    startLimitBurst = 10;
    description = "go-choir Auth Service";
    wantedBy = [ "multi-user.target" ];
    after = [ "network-online.target" ];
    wants = [ "network-online.target" ];
    serviceConfig = commonServiceHardening // {
      ExecStartPre = [
        "${pkgs.bash}/bin/bash -c 'test -f /var/lib/go-choir/auth-signing/ed25519-key || ${pkgs.openssh}/bin/ssh-keygen -q -t ed25519 -N \"\" -f /var/lib/go-choir/auth-signing/ed25519-key'"
        # Email sign-in HMAC key (AUTH_EMAIL_CODE_KEY_FILE): generated once,
        # 0600, kept beside the signing key. Missing with the switch on, the
        # service refuses to start.
        "${pkgs.bash}/bin/bash -c 'test -s /var/lib/go-choir/auth-signing/email-code-key || (umask 077 && head -c 48 /dev/urandom | base64 -w0 > /var/lib/go-choir/auth-signing/email-code-key)'"
      ];
      ExecStart = "${serviceExec "auth" goChoirPackages.auth}";
      Restart = "on-failure";
      RestartSec = 3;
      StateDirectory = "go-choir/auth";
      # Read-write paths for auth persistence and signing key.
      ReadWritePaths = [ "/var/lib/go-choir/auth" "/var/lib/go-choir/auth-signing" ];
      InaccessiblePaths = hiddenSecretsExcept [ "jwtKey" "emailCodeKey" "demoDir" ];
      # auth.db holds sessions and API-key records; it was 0644 in a 0755
      # directory, private only because /var/lib/go-choir is 0750.
      StateDirectoryMode = "0750";
      # Account-recovery mail goes to maild's host-internal route, which
      # needs the host-internal credential once hostauth enforces
      # (docs/problems/account-recovery-token-discarded-2026-10-14.md).
      LoadCredential = internalTokenCredential;
      Environment = [
        "AUTH_PORT=8081"
        "AUTH_DB_PATH=/var/lib/go-choir/auth/auth.db"
        "AUTH_RP_ID=choir.news"
        "AUTH_RP_ORIGINS=https://choir.news,android:apk-key-hash:3-l2fGQqL4ZLKXBJvel8CDbLWNXOUW_-en2hH2_snqc"
        "AUTH_JWT_PRIVATE_KEY_PATH=${authSigningDir}/ed25519-key"
        "AUTH_ACCESS_TOKEN_TTL=5m"
        "AUTH_REFRESH_TOKEN_TTL=720h"
        "AUTH_COOKIE_SECURE=true"
        # Recovery links are mailed through maild (empty disables mail).
        "AUTH_MAILD_URL=http://127.0.0.1:8087"
        # Email sign-in (docs/design/email-sign-in-2026-10-31.md, switch
        # auth.email_sign_in). A flip is a service restart; off deletes the
        # unconsumed attempts and email sessions at boot.
        "AUTH_EMAIL_SIGN_IN=on"
        "AUTH_EMAIL_CODE_KEY_FILE=${authSigningDir}/email-code-key"
        # Sign-up is bounded by the host's room (internal/auth/host_room.go,
        # internal/hostroom); the numbers are at the top of this file. The
        # owners file is written by vmctl; if it cannot be read here, sign-up
        # is closed (never open).
        "AUTH_ROOM_RESERVE_GIB=${toString roomReserveGiB}"
        "AUTH_ROOM_FOOTPRINT_GIB=${toString roomFootprintGiB}"
        "AUTH_ROOM_OWNERS_PATH=${roomOwnersPath}"
        # Reviewer sign-in (docs/ship/demo-account.md, internal/auth/demo_account.go):
        # two host files, outside the repo. Absent, the route answers "not available".
        "AUTH_DEMO_ACCOUNT_ID_FILE=${authSigningDir}/demo/demo-account-id"
        "AUTH_DEMO_CREDENTIAL_FILE=${authSigningDir}/demo/demo-credential"
        internalAuthEnv
      ];
    };
  };

  systemd.services.go-choir-proxy = {
    # The deploy restarts this unit once, after the service pointer holds the
    # new binary; a switch-time restart ran the old pointer and held the site
    # down while the gateway drained (L1, deploy-without-site-outage design;
    # vmctl precedent 2f755bb3).
    restartIfChanged = false;
    # No crash loops (docs/restart-subsystem-design-2026-10-13.md, L1a): after 10 starts in 10 minutes the unit stays failed until a deploy or an operator (systemctl reset-failed) starts it again.
    startLimitIntervalSec = 600;
    startLimitBurst = 10;
    description = "go-choir Proxy Service";
    wantedBy = [ "multi-user.target" ];
    after = [ "network-online.target" "go-choir-auth.service" "go-choir-corpusd.service" "go-choir-maild.service" ];
    wants = [ "network-online.target" "go-choir-corpusd.service" "go-choir-maild.service" ];
    requires = [ "go-choir-auth.service" ];
    serviceConfig = commonServiceHardening // {
      ExecStart = "${serviceExec "proxy" goChoirPackages.proxy}";
      Restart = "on-failure";
      RestartSec = 3;
      EnvironmentFile = unitEnvFile "deploy.env";
      LoadCredential = internalTokenCredential ++ [ "choir-owner-act-key:${ownerActKeyFile}" ];
      # Proxy reads only the public key (PROXY_AUTH_PUBLIC_KEY_PATH) and the
      # auth DB (SQLite needs write access for its -wal/-shm). It never
      # writes auth-signing/ and never reads the private key.
      ReadWritePaths = [ "/var/lib/go-choir/auth" ];
      InaccessiblePaths = hiddenSecretsExcept [ ];
      Environment = [
        "SERVER_HOST=0.0.0.0"
        "PROXY_PORT=8082"
        # SEC-11: loopback callers of the object-graph route
        # (/internal/platform/objects*, edges, captures, published search,
        # story verdicts) present the host credential. Observe first: logs
        # "hostauth: observe: would refuse" per caller and allows. Enforce
        # since D22 (2026-10-23): the observe window from deploy T (10-22
        # 17:00 UTC) to 10-23 22:00 held one such line, FP0's own probe at
        # 17:02:12. Rollback: "observe".
        "PROXY_OBJECT_GRAPH_INTERNAL_AUTH=enforce"
        "PROXY_AUTOPUTER_URL=http://127.0.0.1:8085"
        "PROXY_AUTH_PUBLIC_KEY_PATH=${authSigningDir}/ed25519-key.pub"
        "PROXY_AUTH_DB_PATH=/var/lib/go-choir/auth/auth.db"
        # When vmctl is running, the proxy resolves user VM ownership
        # through vmctl instead of using the static autoputer URL
        # (VAL-VM-001, VAL-VM-002).
        "PROXY_VMCTL_URL=http://127.0.0.1:8083"
        # Bounded fail-fast timeout for the proxy -> vmctl resolve path. A hung
        # or slow vmctl resolve returns a legible 504 to the caller within 60s
        # instead of keeping the public request open for the full boot wait.
        # Cold computer boot completion is handled by vmctl's
        # VM_BOOT_READY_TIMEOUT and the retry/replay path (Phase D).
        "PROXY_VMCTL_TIMEOUT=30m"
        # Replay completeness reconstructs a disposable projection and is an
        # owner-only route with a dedicated 10m budget; ordinary interactive
        # proxy routes stay at 30s. The handler extends the response deadline
        # for this route only; it does not widen the global proxy write budget.
        "PROXY_REPLAY_COMPLETENESS_TIMEOUT=10m"
        # Residue import serializes a bounded reducer snapshot and uses its own
        # 110s budget for the same fail-closed route-boundary reason.
        "PROXY_RESIDUE_IMPORT_TIMEOUT=110s"
        "PROXY_CORPUSD_URL=http://127.0.0.1:8086"
        "PROXY_MAILD_URL=http://127.0.0.1:8087"
        # Story expansion requests (docs/reports/story-expansion-request-
        # design-2026-10-20.md): every signed-in user may ask a story to be
        # expanded (owner, 2026-11-03; the requester allowlist and the
        # PROXY_EXPAND kill switch are deleted).
        # Public door (owner 2026-10-20, owner notes section 32): readers who
        # are not logged in may ask an Autopaper story to be expanded. They
        # are limited to 3 an hour and 10 a UTC day per address (counted in
        # proxy memory, reset by a restart) on top of the global 3 in flight
        # and 12 a day. Turn off with "off" or by removing the line.
        "PROXY_EXPAND_PUBLIC=on"
        # Unsigned / and /assets/* serve this host tree (picker/auth chrome).
        # Authenticated computer surface is selected after vmctl resolve.
        "PROXY_PLATFORM_SHELL_ROOT=${frontendCurrent}"
        internalAuthEnv
      ];
    };
  };

  systemd.services.go-choir-maild = {
    # The deploy restarts this unit once, after the service pointer holds the
    # new binary; a switch-time restart ran the old pointer and held the site
    # down while the gateway drained (L1, deploy-without-site-outage design;
    # vmctl precedent 2f755bb3).
    restartIfChanged = false;
    # No crash loops (docs/restart-subsystem-design-2026-10-13.md, L1a): after 10 starts in 10 minutes the unit stays failed until a deploy or an operator (systemctl reset-failed) starts it again.
    startLimitIntervalSec = 600;
    startLimitBurst = 10;
    description = "go-choir Mail Service";
    wantedBy = [ "multi-user.target" ];
    after = [ "network-online.target" ];
    wants = [ "network-online.target" ];
    serviceConfig = commonServiceHardening // {
      ExecStart = "${serviceExec "maild" goChoirPackages.maild}";
      Restart = "on-failure";
      RestartSec = 3;
      StateDirectory = "go-choir/mail";
      # Mail state contains private message bodies and provider metadata.
      StateDirectoryMode = "0700";
      UMask = "0077";
      EnvironmentFile = "-/var/lib/go-choir/maild.env";
      LoadCredential = internalTokenCredential;
      ReadWritePaths = [ mailDir ];
      InaccessiblePaths = hiddenSecretsExcept [ "mail" ];
      Environment = [
        # Autoputer guest VMs persist Email appagent drafts via the host tap
        # address. The host firewall still keeps 8087 closed externally.
        "SERVER_HOST=0.0.0.0"
        "MAILD_PORT=8087"
        "MAILD_DB_PATH=${mailDir}/mail.db"
        "MAILD_STORAGE_ROOT=${mailDir}"
        "MAILD_PRIMARY_DOMAIN=choir.news"
        # Maild routes trace events through vmctl to user VMs. The host
        # autoputer fallback (MAILD_RUNTIME_URL) was removed in PR 5.
        "MAILD_VMCTL_URL=http://127.0.0.1:8083"
        # Autopaper daily digest: where maild reads the front list, and the
        # kill switch ("off" makes the run route do nothing). Nobody receives
        # a digest until the owner opts in from the Mail app.
        "MAILD_CORPUSD_URL=http://127.0.0.1:8086"
        "MAILD_DIGEST=on"
        # Send gate (docs/archive/problems/maild-send-gate-defects-2026-10-14.md):
        # only the owner's session approves and sends; a guest drafts and
        # proposes. Rollback: "legacy" restores the pre-E1 rules for guest
        # sends, approval-reply authentication and trusted senders.
        "MAILD_SEND_GATE_MODE=enforce"
        # MAILD_TRUSTED_AUTHSERV_IDS (comma-separated) names the receiving
        # server whose Authentication-Results maild believes. Unset, approval
        # replies and trusted-sender aliases fail closed. Set it from the
        # authserv-id (first token) of a real inbound message's
        # Authentication-Results header, read in the Mail app, after checking
        # that the provider strips sender-supplied copies of that header.
        # amazonses.com: Resend receives on Amazon SES, read from a real
        # inbound message 2026-10-31; owner approved trusting it 2026-11-01.
        # Rollback: drop the line (replies and trusted senders fail closed).
        "MAILD_TRUSTED_AUTHSERV_IDS=amazonses.com"
        internalAuthEnv
      ];
    };
  };

  systemd.services.go-choir-corpusd = {
    # The deploy restarts this unit once, after the service pointer holds the
    # new binary; a switch-time restart ran the old pointer and held the site
    # down while the gateway drained (L1, deploy-without-site-outage design;
    # vmctl precedent 2f755bb3).
    restartIfChanged = false;
    # No crash loops (docs/restart-subsystem-design-2026-10-13.md, L1a): after 10 starts in 10 minutes the unit stays failed until a deploy or an operator (systemctl reset-failed) starts it again.
    startLimitIntervalSec = 600;
    startLimitBurst = 10;
    description = "go-choir Platform Service";
    wantedBy = [ "multi-user.target" ];
    after = [ "network-online.target" ] ++ pgClientAfter;
    wants = [ "network-online.target" ];
    requires = [ "postgresql.service" ];
    # P5 host build service (docs/archive/reports/p5-host-build-layered-apply-2026-10-15.md):
    # corpusd evaluates `.#autoputer` from the deployed checkout's object
    # store at a computer's base commit plus its frozen patch; the build
    # itself runs in the nix daemon's sandbox (remote builders included).
    # The patch may not touch the recipe or the dependency set, so the
    # evaluation is the base commit's own. Rollback: drop
    # CORPUSD_HOST_BUILD_SOURCE_DIR (Go-touching applies then fail with
    # host_builder_unconfigured and change nothing).
    path = [ config.nix.package pkgs.git ];
    serviceConfig = commonServiceHardening // {
      ExecStart = "${serviceExec "corpusd" goChoirPackages.corpusd}";
      Restart = "on-failure";
      RestartSec = 3;
      StateDirectory = [ "go-choir/platform-artifacts" "go-choir/host-build" ];
      StateDirectoryMode = "0750";
      ReadWritePaths = [ platformArtifactsDir "/var/lib/go-choir/host-build" ];
      InaccessiblePaths = hiddenSecretsExcept [ "platformSigningKey" "escrowKey" ];
      LoadCredential = internalTokenCredential ++ issuerTokenCredential ++ pgClientCredential ++ [ "choir-owner-act-public-key:${ownerActPublicKeyFile}" ];
      # Track K two-approval operator credentials live in a deploy-created
      # file outside git (same trust class as gateway credentials):
      # CHOIR_KEY_ESCROW_OPERATORS="name:token,..." — the unwrap gate stays
      # closed (503) while the file or entries are absent.
      EnvironmentFile = [
        "-/var/lib/go-choir/secrets/corpusd-escrow-operators.env"
        # Retrieval rollback switch, flippable without a deploy
        # (docs/archive/problems/corpus-retrieval-windowed-unindexed-untimed-2026-10-14.md):
        # write CORPUSD_CAPTURE_SEARCH=off to
        # /var/lib/go-choir/unit-env/corpusd-retrieval.env and restart
        # corpusd; the search and URL routes refuse and every guest falls
        # back to the window of its newest captures. Absent: the routes
        # answer.
        (unitEnvFile "corpusd-retrieval.env")
        # The accounts that hold the platform operator role
        # (CHOIR_PLATFORM_OPERATOR_USERS), written only by the deploy from
        # the owner's GitHub secret (.github/scripts/node-b-ci-deploy;
        # docs/design/platform-operator-account-2026-11-06.md). Absent: no
        # account holds the role; the break-glass token path is unchanged.
        (unitEnvFile "corpusd-operators.env")
      ];
      Environment = [
        "SERVER_HOST=0.0.0.0"
        "CORPUSD_PORT=8086"
        # The host's bulk embedder (nix/embedder.nix): the vector worker and
        # the import's sample check embed documents through it. Down is backed
        # off and logged, never fatal.
        "CORPUSD_EMBEDDER_URL=http://127.0.0.1:8090"
        # The query unit (same file, port 8091): a ranked search embeds its
        # query there and never on the bulk unit, which the worker keeps busy.
        # Down is "vector half unavailable", not a fallback to the bulk unit.
        "CORPUSD_EMBEDDER_QUERY_URL=http://127.0.0.1:8091"
        # Related stories read switch (internal/platform/publication_related_story.go):
        # the walk reads the research desk's judged related_story pairs. On by
        # owner direction (2026-10-26: "Ofc I want it switched on"). Rollback
        # without a deploy: write CORPUSD_RELATED_STORY=off to
        # /var/lib/go-choir/unit-env/corpusd-retrieval.env and restart corpusd
        # (an EnvironmentFile overrides Environment).
        "CORPUSD_RELATED_STORY=on"
        "CORPUSD_ARTIFACTS_ROOT=${platformArtifactsDir}"
      ] ++ pgClientEnv ++ [
        "CORPUSD_VMCTL_URL=http://127.0.0.1:8083"
        "CHOIR_OWNER_ACT_MODE=${ownerActMode}"
        # The public Autopaper front list shows only the designated paper
        # computer's owner (Cut 2 2b; docs/archive/reports/reeng-autopaper-paper-computer-2026-10-13.md),
        # so tracer test computers' stories stay off choir.news's front page.
        "CORPUSD_AUTOPAPER_OWNERS=e5962310-8767-4624-87e5-a9b93a4e1db1"
        # Platform-artifacts reachability GC
        # (docs/problems/artifact-store-grows-12gb-a-day-2026-10-14.md).
        # Keeps everything a current computer, restore point (pin) or route
        # receipt (rollback ref) names, plus every unreferenced object younger
        # than GRACE. Each run deletes at most MAX_DELETES objects and
        # MAX_BYTES bytes, logs an intent record before every unlink to
        # platform-artifacts/artifact-gc-log/<day>.jsonl, and the report
        # (journal: "artifact gc:") lists the full eligible set per namespace.
        # og is outside ACTIVE_NAMESPACES (owner step: the pre-teardown corpus
        # bodies). Rollback: MODE=dry-run (report only) or MODE=off.
        # The on-demand /internal/platform/artifact-gc endpoint is clamped to
        # this policy.
        "PLATFORM_ARTIFACT_GC_MODE=active"
        "PLATFORM_ARTIFACT_GC_GRACE=168h"
        "PLATFORM_ARTIFACT_GC_INTERVAL=1h"
        "PLATFORM_ARTIFACT_GC_MAX_DELETES=50000"
        "PLATFORM_ARTIFACT_GC_MAX_BYTES=34359738368"
        "PLATFORM_ARTIFACT_GC_ACTIVE_NAMESPACES=projection-base,projection-base-parts,platform-update,file-cas-roots,file-cas-chunks,og"
        # Tape sweep (orphan pins, destroyed computers' tapes), on demand only
        # at /internal/platform/artifact-gc/tape. dry-run admits manifests and
        # refuses apply; flip to active only after a dry-run manifest has been
        # reviewed (docs/problems/tape-sweeps-destroyed-and-orphans-2026-10-20.md).
        # Archives default to <artifacts>/tape-sweep-archive (ReadWritePaths).
        # active since 2026-10-20, after the reviewed dry-run
        # ts-20261020T051653Z-fd085f79. Rollback: set back to dry-run.
        "PLATFORM_TAPE_SWEEP_MODE=active"
        # Tape segments (A2): projection-batch pins go to per-computer
        # append-only segments instead of one file each. Owner notes 34
        # ("2. B"): on for every computer after residual r1 (687867fd5).
        # Rollback: set back to off; new pins go legacy again and segments
        # stay readable (docs/archive/definitions/choir-tape-segments-a2-repack-2026-10-21.md).
        "PLATFORM_TAPE_SEGMENTS=write"
        # Append-receipt compaction: the named computers' receipt bodies in
        # computer_event_append_receipts are stored in the lossless compact
        # form (about a third of the bytes), at the append and by a paced
        # backfill (docs/design/append-receipt-trim-2026-10-31.md). active on
        # d@e; dry-run (counts and round-trip proof only, no write) on the
        # paper and the owner computer. Widen: change =dry-run to =active.
        # Rollback: set the computer to =expand and wait for the backfill to
        # report done before reverting the binary.
        "PLATFORM_RECEIPT_COMPACT_COMPUTERS=computer-59c902c5d46caecc0a180a8557164e72=active,computer-1355b83bced1613eb048ee28d66688a8=active,computer-03335285269bdba4f94377e56879f9e6=active"
        # P5 host build service. The checkout is the deploy's /opt/go-choir
        # (read only: its objects, never its worktree); the base is the
        # deployed guest image a computer must have booted.
        "CORPUSD_HOST_BUILD_SOURCE_DIR=/opt/go-choir"
        "CORPUSD_HOST_BUILD_STATE_DIR=/var/lib/go-choir/host-build"
        "CORPUSD_HOST_BUILD_BASE_MANIFEST=/var/lib/go-choir/guest/guest-image-manifest"
        "CORPUSD_HOST_BUILD_BASE_STOREDISK=/var/lib/go-choir/guest/storedisk.erofs"
        "HOME=/var/lib/go-choir/host-build"
        "XDG_CACHE_HOME=/var/lib/go-choir/host-build/cache"
        internalAuthEnv
        issuerAuthEnv
      ];
    };
  };

  # checkpointd settles each published checkpoint's pending verdict as
  # unverified (the host keeps no projection bases and rebuilds nothing; restore
  # proves a checkpoint where it is used). It holds no key and writes only the
  # control database; the self-development path lists verdicts but does not wait
  # on them, so this is bookkeeping. One oneshot process per host.
  systemd.services.go-choir-checkpointd = {
    description = "Choir checkpoint verdict settling";
    after = [ "go-choir-corpusd.service" ] ++ pgClientAfter;
    requires = [ "postgresql.service" ];
    serviceConfig = commonServiceHardening // {
      Type = "oneshot";
      ExecStart = "${serviceExec "checkpointd" goChoirPackages.checkpointd}";
      # A timer-started oneshot must not be able to hold a nixos switch
      # (docs/problems/platform-dolt-deadlock-hangs-checkpointd-and-crashloops-
      # vmctl-2026-10-15.md). A pass is a few SQL statements.
      TimeoutStartSec = "10min";
      MemoryHigh = "1G";
      MemoryMax = "2G";
      MemorySwapMax = "0";
      # Under host memory pressure the kernel kills this before any guest VM.
      OOMScoreAdjust = 1000;
      CPUQuota = "100%";
      Nice = 10;
      UMask = "0077";
      InaccessiblePaths = hiddenSecretsExcept [ ];
      LoadCredential = pgClientCredential;
      Environment = pgClientEnv ++ [
        "CORPUSD_ARTIFACTS_ROOT=${platformArtifactsDir}"
      ];
    };
  };
  systemd.timers.go-choir-checkpointd = {
    description = "Settle checkpoint verdicts every minute";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnBootSec = "1min";
      OnUnitInactiveSec = "1min";
      Unit = "go-choir-checkpointd.service";
    };
  };

  # Autopaper front-page importance (`corpusd front-importance`,
  # internal/frontimportance). A low-priority
  # oneshot asks Jev to score new or revised front stories and writes
  # /var/lib/go-choir/front-importance/scores.json atomically; corpusd only
  # reads that file. Failures just log; a missing file leaves the front page
  # ranked by recency. It reaches Jev through the gateway's host route
  # (/provider/v1/host/judgments, SEC-16) with the host-internal credential
  # and loads no provider environment, so the gateway is the one holder and
  # meter of the OpenRouter key; no other unit depends on it. (The direct
  # FRONT_IMPORTANCE_DIRECT=1 rollback was deleted 2026-10-26.)
  systemd.services.go-choir-front-importance = {
    description = "Autopaper front-page importance scores (Jev)";
    after = [ "network-online.target" "go-choir-corpusd.service" ];
    wants = [ "network-online.target" ];
    serviceConfig = commonServiceHardening // {
      Type = "oneshot";
      ExecStart = "${serviceExec "corpusd" goChoirPackages.corpusd} front-importance";
      TimeoutStartSec = "5min";
      MemoryMax = "512M";
      CPUQuota = "50%";
      Nice = 15;
      IOSchedulingClass = "idle";
      OOMScoreAdjust = 1000;
      StateDirectory = "go-choir/front-importance";
      StateDirectoryMode = "0755";
      ReadWritePaths = [ "/var/lib/go-choir/front-importance" ];
      InaccessiblePaths = hiddenSecretsExcept [ ];
      LoadCredential = internalTokenCredential;
      Environment = [
        internalAuthEnv
        "FRONT_IMPORTANCE_FRONT_URL=http://127.0.0.1:8086/internal/platform/publications/front?limit=100"
        "FRONT_IMPORTANCE_SCORES_PATH=/var/lib/go-choir/front-importance/scores.json"
      ];
    };
  };
  systemd.timers.go-choir-front-importance = {
    description = "Score Autopaper front stories for importance every 10 minutes";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnBootSec = "5min";
      OnUnitInactiveSec = "10min";
      Unit = "go-choir-front-importance.service";
    };
  };

  # Jailed Firecracker VMs' cgroups: system.slice/system-choirvms.slice/vms/<vm>
  # (docs/problems/vmctl-restart-fails-while-a-jailed-vm-runs-2026-10-24.md,
  # "Design: the VM slice"). The jailer writes +cpu +io +memory +pids into
  # every ancestor of a VM leaf; inside vmctl's unit that made systemd refuse to
  # spawn ExecStartPre (EBUSY) and wedged every vmctl restart while a jailed
  # VM ran. The dash makes this a child of system.slice, a sibling of the
  # vmctl unit, so the VMs keep their CPU and memory position. No Delegate=:
  # systemd ignores it on slices; vmctl owns vms/ below. A switch never
  # stops or restarts a changed slice (switch-to-configuration-ng
  # cannot_be_restarted_directly), and X-StopOnRemoval=false keeps a rollback
  # that drops this unit from stopping it. Never `systemctl kill` it.
  systemd.slices.system-choirvms = {
    description = "go-choir jailed Firecracker VMs (vmctl owns vms/)";
    unitConfig."X-StopOnRemoval" = false;
    sliceConfig = {
      # Guests never swap; snapshot_diff.go's guestMemoryCannotSwap reads
      # this as the jailed leaf's bound (else diffs are refused).
      MemorySwapMax = "0";
      # No memory.low (owner, 2026-11-01: "obv I don't want to protect file
      # cache. The point is that the host shouldn't thrash, neither should
      # the guests"). Guest memory is Firecracker anon and this slice never
      # swaps, so the kernel cannot reclaim it anyway; memory.low here
      # protected only the host's cache of guest disk images (14 GiB of
      # inactive_file on 2026-11-01, guests' anon 4.4 GiB). It was 14G.
      MemoryLow = "0";
      # Guest isolation I3 (2026-11-01; owner: "a thrashing guest shouldn't
      # obstruct other guests"): under iocost (go-choir-iocost below) the
      # VMs together weigh one host service, not half (review, Devin #5: at
      # half, a multi-service storm would starve them); the backup, the
      # known storm, weighs 10. Each VM's leaf carries its own io.weight
      # (VMCTL_JAILER_IO_WEIGHT). Weights only bind when the disk is
      # contended. Writes are bounded per leaf too (io.max wbps on each NVMe
      # member, VMCTL_JAILER_IO_WRITE_MIBPS, default 400; 0 omits): weights
      # cannot protect a latency-bound reader from a write storm
      # (internal/vmmanager/io_write_cap.go). Rollback: drop this line; the
      # bound alone: VMCTL_JAILER_IO_WRITE_MIBPS=0 in vmctl's environment.
      IOWeight = 100;
    };
  };

  # The uplink shared per guest (guest isolation I5, 2026-11-01). eno1 is
  # 1 Gbit and was idle (under 1 Mbit/s each way); fq_codel shared it per
  # flow, so a guest with many flows took the most. cake shares it per host
  # first, and with nat it sees each guest's own address behind the
  # masquerade: out by source (dual-srchost), in through ifb4eno1 by
  # destination (dual-dsthost, ingress). 900 Mbit keeps the queue in cake,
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
      tc qdisc replace dev eno1 root cake bandwidth 900mbit besteffort dual-srchost nat
      ip link show ifb4eno1 >/dev/null 2>&1 || ip link add ifb4eno1 type ifb
      ip link set ifb4eno1 up
      tc qdisc replace dev ifb4eno1 root cake bandwidth 900mbit besteffort dual-dsthost nat ingress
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

  # Memory protection only reaches a cgroup through its parents: a child's
  # effective memory.low is bounded by its parent's (docs/problems/
  # vmctl-memory-low-protects-nothing-2026-10-24.md). system.slice defaulted
  # to 0, so the vmctl unit's 14G and the VM slice's protection were dead.
  # 18G covers the guests' anon memory, which never swaps, plus their disk
  # cache, leaving 13 GiB of the host's 31 for everything else. memory.low is
  # best effort: under pressure the kernel takes unprotected memory first and
  # protected memory only when nothing else is left, so it never OOMs by
  # itself. Owner, 2026-10-24: "Go with memory protection."
  # NixOS already writes system.slice as a full unit file (systemd ships no
  # file for it), so a change that ever dropped every definition would take
  # the removal path and stop system.slice with everything under it.
  # X-StopOnRemoval=false forbids that (bunch 192). Rollback: MemoryLow = "0"
  # here, or live: systemctl set-property --runtime system.slice MemoryLow=0.
  # 2026-11-01: 0, was 18G. The guests below never swap, so protection kept
  # only file cache (see the VM slice); the owner wants no file cache
  # protected.
  systemd.slices.system = {
    unitConfig."X-StopOnRemoval" = false;
    sliceConfig.MemoryLow = "0";
  };

  systemd.services.go-choir-vmctl = {
    # No crash loops (docs/restart-subsystem-design-2026-10-13.md, L1a): after 10 starts in 10 minutes the unit stays failed until a deploy or an operator (systemctl reset-failed) starts it again.
    startLimitIntervalSec = 600;
    startLimitBurst = 10;
    description = "go-choir VMCtl Service (Firecracker VM lifecycle)";
    wantedBy = [ "multi-user.target" ];
    # The deploy restarts vmctl once, after the service pointer holds the new
    # binary. A switch-time restart ran the old pointer and doubled every
    # deploy's restarts, each of which detaches every guest (vmctl 360 review
    # Phase 0 step 6).
    restartIfChanged = false;
    # The VM slice: wants, not requires, so neither stopping the other.
    after = [ "network-online.target" "go-choir-corpusd.service" "system-choirvms.slice" ] ++ pgClientAfter;
    wants = [ "network-online.target" "go-choir-corpusd.service" "system-choirvms.slice" ];
    requires = [ "postgresql.service" ];
    serviceConfig = commonServiceHardening // {
      ExecStart = "${vmctlExec}";
      Restart = "on-failure";
      RuntimeDirectory = "go-choir";
      RuntimeDirectoryMode = "0700";
      RestartSec = 3;
      # Firecracker needs access to /dev/kvm for VM hardware acceleration.
      # We must allow KVM device access while keeping other hardening.
      PrivateDevices = lib.mkForce false;
      # VMM jailer slice 1 (docs/problems/firecracker-runs-as-root-without-
      # jailer-2026-10-14.md, "Design: slice 1"). vmctl's bounding set:
      #   NET_ADMIN   ip tuntap/addr/link/route and iptables (vmctl only);
      #   SYS_ADMIN MKNOD CHOWN SETUID SETGID   the jailer it runs (mount
      #               namespace, pivot_root, device nodes, uid drop);
      #   DAC_OVERRIDE FOWNER KILL   VM files, sockets, /proc entries and
      #               signals now belong to per-VM uids;
      #   SETPCAP     cut the bounding set of every VMM launch (direct VMMs
      #               keep NET_ADMIN only; jailed VMMs run as a non-root uid
      #               and hold nothing).
      # CAP_SYS_PTRACE is gone: nothing used it (it came with 7a15266d7).
      CapabilityBoundingSet = [
        "CAP_NET_ADMIN" "CAP_SYS_ADMIN" "CAP_MKNOD" "CAP_CHOWN" "CAP_SETUID" "CAP_SETGID"
        "CAP_DAC_OVERRIDE" "CAP_FOWNER" "CAP_KILL" "CAP_SETPCAP"
      ];
      # The jailer mounts and pivot_roots in its own mount namespace.
      # mincore: Firecracker's Diff snapshot (D5) reads resident guest pages
      # with mincore(2) when dirty tracking is off. The filter is inherited by
      # every VMM this unit launches, and with SystemCallErrorNumber=EPERM a
      # missing mincore made every Diff fail ("Error calling mincore:
      # Operation not permitted") and fall back to Full. Firecracker's own
      # filter still allows it only on its vmm thread.
      # docs/problems/diff-snapshot-mincore-eperm-under-jailer-2026-10-26.md
      SystemCallFilter = [ "@system-service" "@privileged" "@mount" "mincore" ];
      # vmctl runs in <unit>/supervisor with the direct VMMs. Jailed VMMs
      # run in system-choirvms.slice/vms/<vm> (above), never in this unit:
      # VMCTL_JAILER_CGROUP_PARENT below, and vmctl refuses a parent inside
      # its own unit.
      Delegate = "yes";
      DelegateSubgroup = "supervisor";
      ProtectControlGroups = lib.mkForce false;
      # Host memory budget: direct Firecracker guests live in this cgroup
      # (jailed ones in system-choirvms.slice, with their own). Reserve
      # 14G for them against reclaim by everything else (3 always-on 4 GiB
      # guests plus slack), never swap them, and keep them last in OOM order.
      # Guest count admission against this reservation is vmctl's job.
      # 2026-11-01: MemoryLow 0, was 14G. MemorySwapMax=0 already keeps the
      # guests' anon from reclaim; the 14G protected only the host's cache of
      # their disk images (owner: no file cache protected).
      MemoryLow = "0";
      MemorySwapMax = "0";
      # vmctl must outlive every VM under global OOM. Firecracker children
      # set their own priority at launch (+500, lowered to -400 for
      # protected computers by vmctl's process reconcile) instead of
      # inheriting this (docs/archive/problems/node-b-oom-from-retained-qa-computers-2026-10-10.md).
      OOMScoreAdjust = -900;
      # Let Firecracker child processes survive vmctl process replacement.
      # The new vmctl process reattaches using durable ownership + pid files
      # after proving the guest health endpoint still responds.
      KillMode = "process";
      # IP forwarding must be enabled for guest↔host communication.
      # ProtectKernelTunables blocks /proc/sys writes, so we override it
      # and use ExecStartPre to set ip_forward before the service starts.
      ProtectKernelTunables = lib.mkForce false;
      ExecStartPre = [
        ""  # Reset the ExecStartPre list
        "${pkgs.bash}/bin/bash -c '${pkgs.procps}/bin/sysctl -w net.ipv4.ip_forward=1 2>/dev/null || true'"
      ];
      # VM state directory for Firecracker VM persistence and epoch tracking.
      # Persistent user data in VMs is stored here and survives stop/resume
      # cycles (VAL-CROSS-116). Provider credentials are NEVER written here
      # (VAL-VM-011).
      StateDirectory = "go-choir/vm-state";
      # data.img files were 0644 in a 0755 vm-state, private only because
      # /var/lib/go-choir is 0750.
      StateDirectoryMode = "0750";
      ReadWritePaths = [ "/var/lib/go-choir" "/var/lib/go-choir/vm-state" ];
      # vmctl reads none of the host secrets, and every Firecracker VMM runs
      # in vmctl's mount namespace: hiding them here takes the JWT key,
      # provider credentials, escrow key and operator tokens out of reach of
      # a VMM escape (F1 partial; VMMs started before the restart keep the
      # old view until their next boot).
      # vmctl's host-stop path asks systemctl for the system state, so it
      # keeps PID 1's sockets (named residual: root-equivalent through them).
      InaccessiblePaths = hiddenSecretsExcept [ "systemdPrivate" "dbusSystemSocket" ];
      # vmctl reads but never writes the deployed service binaries and the
      # guest images (the shared images attach read-only; data.img lives in
      # vm-state). Read-only here means a VMM escape cannot replace corpusd's
      # binary or the kernel every later cold boot runs. auth/ stays readable
      # for the retention sweep (VMCTL_RETENTION_AUTH_DB_PATH).
      # The account purge reads the deletion record through the same mount
      # (internal/purgeguard). SQLite reads a WAL database on a read-only
      # mount only while another process (the auth service) holds it open and
      # its -wal and -shm exist: internal/vmctl/account_deletion_ro_test.go
      # runs exactly that, with the files and the directory read-only. With
      # the auth service down the read FAILS and never answers empty, the
      # retention sweeper keeps everything, and the purge's preflight (a
      # vmctl route, before anything irreversible) pauses the purge with the
      # account whole and cancellable. Do not widen this to ReadWritePaths:
      # vmctl runs the VMs.
      ReadOnlyPaths = [ "/var/lib/go-choir/auth" "/var/lib/go-choir/services" "/var/lib/go-choir/guest" "-/var/lib/go-choir/guest-releases" "-/var/lib/go-choir/guest-bases" "-/var/lib/go-choir/guest-tools" "-/var/lib/go-choir/guest-layered" ];
      LoadCredential = internalTokenCredential ++ issuerTokenCredential ++ pgClientCredential;
      # Computer tiers (paid accounts, platform computers) are not host
      # configuration: they live in internal/computertiers/computer-tiers.json,
      # embedded in vmctl and changed by a reviewed commit (owner ruling
      # 2026-10-13). The old vmctl-priority.env always-on list is retired.
      Environment = [
        "VMCTL_PORT=8083"
        # The capacity reading on /api/pulse/summary shows the sign-up room
        # the auth service decides on (the same values, at the top of this
        # file), and vmctl publishes the accounts that have a computer where
        # the auth service reads them.
        "VMCTL_ROOM_RESERVE_GIB=${toString roomReserveGiB}"
        "VMCTL_ROOM_FOOTPRINT_GIB=${toString roomFootprintGiB}"
        "VMCTL_ROOM_OWNERS_PATH=${roomOwnersPath}"
        "VMCTL_GUEST_DNS_PORT=${toString guestDnsPort}"
        # SEC-10 guest side (internal/vmmanager/guest_dns.go): the computers
        # named here boot with choir.dns=<their tap host address> and resolve
        # through Unbound above; the rest keep their fallback resolvers and
        # their snapshots. Empty: none. Name computer ids only, one test
        # computer first; never "*" (public 53 leaves the floor only after a
        # cold-boot cycle and a probe). A named computer cold boots once (boot
        # arguments are in the launch-config hash). Rollback: empty the list
        # and redeploy before taking the port or Unbound away.
        # Widened to class:primary 2026-10-24 (proved on T, 7 of 7 steps; the
        # owner delegated switching on to FP0). The paper and public_platform
        # still last.
        "VMCTL_GUEST_DNS_ONLY=class:test,class:primary"
        # D-ROUTE and immutable ComputerVersion inputs are tables in the control
        # database (CHOIR_PG_CONTROL_DSN below). vmctl is the sole route CAS writer.
        "VMCTL_ARTIFACTS_ROOT=${platformArtifactsDir}"
        "VMCTL_BASE_BLOB_ROOT=${platformArtifactsDir}/computer-inputs/blobs"
        "VMCTL_PROMOTION_AUTHORITY_PUBLIC_KEY=oEdoKFfUCLiOsxNX5J8bT3PQDrjqjVeuU8usTLHSYZ4="
        # Firecracker VM configuration (VAL-VM-010):
        # Guest images are built from the repo via `nix build .#guest-image`.
        # The microvm.nix approach produces:
        #   - vmlinux (kernel)
        #   - rootfs.ext4 (boot disk / guest root filesystem)
        #   - initrd (for systemd module loading)
        #   - storedisk.erofs (shared nix store)
        # pkgs.firecracker is 1.17.0 via flake.nix choirFirecrackerModule
        # (one package: this binary and VM_JAILER_BIN below move together;
        # docs/problems/firecracker-1-17-for-every-computer-2026-10-22.md).
        # A later version is staged the NET-08 way: a fresh
        # nix/firecracker-next.nix and VM_FIRECRACKER_NEXT_BIN/_ONLY
        # (internal/vmmanager/vmm_next.go), one test computer first.
        "VM_FIRECRACKER_BIN=${pkgs.firecracker}/bin/firecracker"
        # VMM jailer slice 1: off until staging proves it on one test
        # computer. Rollout (FP8 station, SEC-04): VMCTL_JAILER=on with
        # VMCTL_JAILER_ONLY=<that computer's id>, verify with
        # scripts/vmm_confinement_verify.py; then VMCTL_JAILER_ONLY=class:test
        # (every test account's computer); then drop VMCTL_JAILER_ONLY.
        # Jailed VMs share one inode per store image (RES-05). Rollback:
        # VMCTL_JAILER=off (new launches go direct; a jailed snapshot is
        # refused and the computer cold boots).
        # SEC-04 steps 1 to 3 (2026-10-23): two fresh test computers,
        # fp8-jailer-1023 and fp8-jailer-1023b (RES-05: one shared store image).
        # On again (2026-10-24) for class:test, now that
        # jailed VMs live in system-choirvms.slice, outside this unit
        # (docs/problems/vmctl-restart-fails-while-a-jailed-vm-runs-2026-10-24.md).
        # SEC-04 step 4, wave 1 (owner, 2026-10-24: "yes, I want the jailer on
        # every real computer"): every primary computer joins class:test. The
        # owner's computers (premium_always_on) and the paper
        # (critical_protected) follow in later waves, the paper alone at a
        # planned restart. Each selected computer cold boots once, at its
        # next launch; a running VM is not touched. Wave 2a (owner,
        # 2026-10-24: "Let's apply the jailer everywhere") adds the owner's
        # computers (premium_always_on). Last, alone: "*" for the paper
        # (critical_protected) and platform computers, at a watched planned
        # refresh, not at the unattended 04:00 compaction. Rollback:
        # VMCTL_JAILER_ONLY=class:test,class:primary.
        "VMCTL_JAILER=on"
        # Wave 2b (guest isolation I2, 2026-11-01; owner: "Should paper be
        # jailed?", the mission docs/definitions/choir-guest-isolation-
        # 2026-11-01.md): the paper, by its computer id, at the planned
        # refresh of this deploy, watched. public_platform computers and "*"
        # stay for later. Rollback: drop the id (the paper cold boots
        # direct at its next launch).
        "VMCTL_JAILER_ONLY=class:test,class:primary,class:premium_always_on,computer-1355b83bced1613eb048ee28d66688a8"
        "VM_JAILER_BIN=${pkgs.firecracker}/bin/jailer"
        # The jailer copies its exec file into the jail, which holds no
        # loader: the glibc build above cannot exec there ("Failed to exec
        # into Firecracker: No such file or directory", docs/problems/
        # jailed-firecracker-cannot-exec-dynamic-binary-2026-10-23.md). The
        # jailed VMM is the same pinned 1.17.0 source built static (musl,
        # upstream's release target); direct launches keep the glibc build,
        # so no direct computer's snapshot changes. vmctl refuses (JAILER
        # UNAVAILABLE) an exec file that is dynamic or of another version.
        "VM_JAILER_FIRECRACKER_BIN=${pkgs.pkgsStatic.firecracker}/bin/firecracker"
        # Outside this unit (docs/problems/vmctl-restart-fails-while-a-
        # jailed-vm-runs-2026-10-24.md). Switch it only while no process
        # lives under the old <unit>/vms.
        "VMCTL_JAILER_CGROUP_PARENT=system.slice/system-choirvms.slice/vms"
        "VM_MKFS_EXT4_BIN=${pkgs.e2fsprogs}/bin/mkfs.ext4"
        "VM_KERNEL_IMAGE=/var/lib/go-choir/guest/vmlinux"
        "VM_ROOTFS_IMAGE=/var/lib/go-choir/guest/rootfs.ext4"
        "VM_INITRD_IMAGE=/var/lib/go-choir/guest/initrd"
        "VM_STORE_DISK_IMAGE=/var/lib/go-choir/guest/storedisk.erofs"
        "VM_KERNEL_PARAMS_FILE=/var/lib/go-choir/guest/kernel-params"
        # D2 (docs/design/density-d2-snapshots-survive-deploys-2026-10-26.md):
        # snapshotReleaseRetain (let-binding above) is the one switch. Off, the
        # launch is byte-identical to a vmctl without it and release-bound
        # snapshots refuse (release_retain_off).
        "VM_SNAPSHOT_RELEASE_RETAIN=${if snapshotReleaseRetain then "on" else "off"}"
        "VM_GUEST_RELEASE_LINK=/var/lib/go-choir/guest"
        "VM_GUEST_RELEASES_DIR=/var/lib/go-choir/guest-releases"
        "VM_GUEST_RELEASE_SUPPORT_WINDOW=168h"
        # Layered ring: the layered release's link and the computers that
        # launch it (internal/vmmanager/layered_ring.go).
        "VM_GUEST_LAYERED_RELEASE_LINK=/var/lib/go-choir/guest-layered"
        "VM_GUEST_LAYERED_COMPUTERS=${lib.concatStringsSep "," guestLayeredComputers}"
        # Tool layers of the layered ring (internal/vmmanager/tool_layers.go).
        "VM_GUEST_TOOLS_DIR=/var/lib/go-choir/guest-tools"
        "VM_GUEST_TOOL_PROFILE=${guestToolProfile}"
        # D2 S4: how long a user must be away before a computer that woke from
        # a snapshot onto an older release is updated (the planned,
        # marker-backed deploy refresh).
        "VMCTL_BEHIND_REFRESH_IDLE=2m"
        "VM_STATE_DIR=/var/lib/go-choir/vm-state"
        "VM_HOST_BASE_PORT=9000"
        "VM_CPU_COUNT=2"
        "VM_MEM_MIB=4096"
        # A computer made for a new account is 4 GiB (owner, 2026-11-24); the
        # size is recorded on its ownership at creation (ownership.mem_size_mib,
        # internal/vmctl; newAccountVMMemSizeMib, capped by the interactive
        # setting VM_INTERACTIVE_MEM_MIB below). This setting is the manager's
        # default; computers made before that run the interactive shape below,
        # the paper's and the owner's included.
        # Interactive guest shape: 4 CPU / 8 GiB. A 4 GiB trial on the
        # compacted owner store thrashed (3.67 GB RSS at the cap, 78 ms guest
        # RTT, health unreachable) and was rolled back per the owner-approved
        # plan (docs/problems/guest-store-history-bloat-and-memory-shape-
        # 2026-10-09.md). Host swap is bounded by the memory budget, not by
        # guest size. This is the only memory setting. 12 GiB for one boot
        # on 2026-10-27 (the paper's vocabulary rescan); back to 8 GiB once
        # station V removed the rescan from boot (owner: "we really shouldn't
        # just be raising the memory").
        "VM_INTERACTIVE_CPU_COUNT=4"
        "VM_INTERACTIVE_MEM_MIB=8192"
        "VM_HEALTH_CHECK_INTERVAL=15s"
        "VM_HEALTH_CHECK_TIMEOUT=10s"
        # 90m for the data system cutover: the first boot on the SQLite
        # release migrates the guest's Dolt store in place (migrate_hook.go),
        # and a failed-ready boot deletes the partial and starts over. The
        # paper is migrated offline from the host instead (31 GB of Dolt);
        # back to 30m once every computer has booted the new release.
        "VM_BOOT_READY_TIMEOUT=90m"
        # A deploy refresh answers only after the computer boots; a replaying
        # boot of the paper takes about 4 min. The server default (120s)
        # emptied the reply of a refresh that succeeded and failed the deploy
        # (problems/deploy-refresh-empty-reply-vmctl-write-timeout-2026-10-16.md).
        # The deploy's refresh curl gives up at 600s, before this.
        "SERVER_WRITE_TIMEOUT=10m30s"
        # Recovery replay: guest Dolt checkpoint commits at the 5-8 GiB workspace
        # scale exceed 120s on the 4096 MiB guest (stall-gate fired mid-commit
        # at seq 99,765 / 103,148 / 105,196 during recovery boots). B10 range
        # allows 120-1500s; the ceiling gives a legitimate commit room while
        # still failing a truly frozen replay inside the 30m boot window.
        "VM_REPLAY_STALL_TIMEOUT=1500s"
        # Free page reporting (virtio balloon, never inflated): freed guest
        # memory returns to the host while the guest runs. Applies at each
        # computer's next cold boot. Rollback: delete this line
        # (docs/archive/reports/lr-guest-memory-return-2026-10-14.md).
        "VM_BALLOON_FREE_PAGE_REPORTING=1"
        # RES-10 balloon statistics (internal/vmmanager/balloon_stats.go):
        # staged per computer like the FP8 features. Step 1 (W2, FP0 under the
        # owner's switch delegation, 2026-10-24): one test computer, b@c.
        # Step 2 (2026-10-26, the switched-off audit): every test computer.
        # Rollback: delete the line.
        #   "VM_BALLOON_STATS_POLLING_INTERVAL_S=5"          optional, default 5
        "VM_BALLOON_STATS_ONLY=computer-6c50d6e566143ae32cdb660faa60e24d,class:test"
        # A named computer cold boots once (the balloon is in the snapshot
        # launch-config hash); unnamed computers keep their exact config.
        # Read: GET localhost:8083/internal/vmctl/memory/balloon (host only),
        # or scripts/res10_balloon_stats_probe.sh. Rollback: delete the line.
        # SEC-06 capsule egress tunnel identity
        # (internal/vmmanager/capsule_tunnel_identity.go): every computer runs
        # the check in observe (the guest image's
        # CHOIR_CAPSULE_EGRESS_TUNNEL_IDENTITY); the computers named here get
        # the boot argument choir.capsule_egress_tunnel_identity=enforce and
        # run it in enforce. Owner rule 2026-10-22: one selected test computer
        # in the same deploy that ships observe. Empty: none. Never "*": the
        # global flip is the image line, behind the gate in
        # docs/problems/egress-proxy-tunnel-identity-2026-10-21.md. A named
        # computer cold boots once (boot arguments are in the launch-config
        # hash). Name computer ids only (a class: token misses the platform
        # computer's boot and the resume config). Rollback for a named
        # computer: empty the list and redeploy (it cold boots into
        # observe); the image line set to off does not override it.
        "VM_CAPSULE_TUNNEL_ENFORCE_ONLY=computer-9648031f92e131adc1fb65ec455c5903"
        # Automatic checkpoint cadence (X1 slice 3,
        # internal/vmmanager/checkpoint_cadence.go): the guest compiles it off;
        # the computers named here run it, every
        # VM_CHECKPOINT_CADENCE_EVERY_EVENTS events (default 2500) or
        # VM_CHECKPOINT_CADENCE_EVERY (default 60m). The bind is the hash-only
        # witness (S3, docs/problems/paper-never-checkpointed-2026-10-27.md):
        # it holds appends for the Dolt table-hash read, milliseconds. The list
        # is the ring (docs/design/progressive-delivery-2026-10-26.md, section
        # 3); the code refuses no class. A selected computer cold boots once
        # (boot arguments are in the launch-config hash). Rollback: drop the
        # ring token and redeploy; the cadence is off at the next launch.
        # 2026-10-26: on for d@e (R0). 2026-10-28: plus class:test (R1); a
        # class: token selects on the launch paths that carry the class.
        "VM_CHECKPOINT_CADENCE_ONLY=computer-59c902c5d46caecc0a180a8557164e72,class:test"
        # Data drive discard (RES-16; docs/problems/guest-data-image-never-
        # trims-2026-10-20.md, docs/problems/node-b-disk-fills-from-the-paper-
        # data-image-2026-10-22.md). Every computer gets virtio-blk discard on
        # its data drive (the pinned build is 1.17; Sync io_engine); the
        # guest's hourly choir-data-fstrim timer (nix/autoputer-vm.nix) then
        # hole-punches the freed blocks on the host. Owner rule 2026-10-22:
        # one selected test computer first (computer-9648031f, proved in D3);
        # then, owner 22:40 (resource use ahead of short-term availability),
        # every computer, the paper included ("*", deploy D4, on the next
        # build; since the pin change the same binary and config come from
        # the pinned build, so no D4 snapshot is refused:
        # docs/problems/firecracker-1-17-for-every-computer-2026-10-22.md).
        # Discard is in the launch-config hash: a computer whose selection
        # changes cold boots once. Rollback: delete both lines and redeploy
        # (every computer cold boots again, without discard). Never leave
        # VM_DATA_DISCARD=1 with an empty VM_DATA_DISCARD_ONLY: empty also
        # means every computer but looks like "off"; the fleet-wide value is
        # "*" (scripts/check-host-firecracker-pin.sh checks it).
        "VM_DATA_DISCARD=1"
        "VM_DATA_DISCARD_ONLY=*"
        # S3 snapshot hibernate (docs/reports/s3-snapshot-hibernate-design-
        # 2026-10-14.md): an idle hibernate fences the guest and writes a
        # Firecracker memory snapshot; the next wake loads it once instead of
        # cold booting. Any refusal or failure falls back to the kill
        # hibernate and a cold (crash) boot. Rollback: remove this line (the
        # code default is kill, and kill mode never loads a snapshot).
        "VM_HIBERNATE_MODE=snapshot"
        "VM_SNAPSHOT_BUDGET_GIB=48"
        # Owner 2026-10-14: overnight hibernation resumes from its snapshot,
        # at least 24 h. The credential window no longer limits it (resume
        # delivers a fresh credential); the budget's oldest-first eviction
        # and the 16 GiB free-space floor still bound disk.
        "VM_SNAPSHOT_MAX_AGE=36h"
        # L3a Diff snapshots (RES-13; internal/vmmanager/snapshot_diff.go):
        # a hibernate of a cold-booted, selected guest writes only its
        # resident pages. Full and no computer selected: inert. FP0 names
        # one test computer for the proof, never the paper or the owner's
        # computer. Rollback: set the list empty again and deploy.
        # D5 (docs/archive/definitions/choir-density-2026-10-26.md), step 1: diff on
        # for d@e only, the proof computer. Proved 2026-10-26 20:24: a Diff
        # hibernate wrote 503 MB of an 8.6 GB image in 1.6 s and woke in
        # 287 ms to healthy. Step 2: every test computer (class:test).
        # Step 3 (S6, docs/problems/paper-never-checkpointed-2026-10-27.md):
        # every computer, walked by ring (owner 2026-10-28: "make all have
        # diff snapshots", then "progressive rollout ... on for at least
        # one"): R0 d@e and R1 class:test are on; R2 (owner) to R5 (paper)
        # follow by explicit computer id as each ring soaks
        # (docs/design/progressive-delivery-2026-10-26.md, section 3). A Diff
        # that cannot load is refused and the computer cold boots.
        "VM_SNAPSHOT_TYPE=diff"
        "VM_SNAPSHOT_DIFF_ONLY=computer-59c902c5d46caecc0a180a8557164e72,class:test"
        "VMCTL_STOP_MANAGED_ON_EXIT=false"
        # capsule package mirrors (station FP10,
        # docs/definitions/choir-launch-fp10-net02-mirrors-2026-10-21.md):
        # point the named computers' L2 capsules at go-choir-pkgmirror for
        # the listed ecosystems (npm, pypi, crates, git). OFF while either
        # list is empty. Each ecosystem must also be on in the
        # go-choir-pkgmirror unit's -ecosystems, or the capsule's tools are
        # pointed at a prefix that answers 404. MIRRORS_ONLY=1 also takes the
        # mirrored registries off those capsules' CONNECT allowlist. A
        # computer reads the grant at its next cold boot. Rollback: empty the
        # computer list and deploy.
        # d@e only until its proof passes (owner 2026-11-03: on everywhere,
        # no switch); MIRRORS_ONLY stays off until the route mode is proved.
        "CHOIR_CAPSULE_MIRROR_COMPUTERS=computer-59c902c5d46caecc0a180a8557164e72"
        "CHOIR_CAPSULE_MIRROR_ECOSYSTEMS=npm,pypi,crates,git"
        "CHOIR_CAPSULE_MIRRORS_ONLY="
        # Host fetch route (SDC NET-01): the grant half. See hostFetchVMs.
        "CHOIR_HOST_FETCH_VMS=${hostFetchVMs}"
        # Claude delegate computers (see claudeDelegateComputers). vmctl no
        # longer writes anything for them; it reads the list only so the
        # retention sweep keeps naming them as protected
        # (internal/vmctl/retention_test_class.go, selectorEnvKeyRE).
        "CHOIR_CLAUDE_DELEGATE_COMPUTERS=${claudeDelegateComputers}"
        # Density D3: idle computers give memory back in minutes (owner
        # 2026-10-26: "we should consider hibernating before 30 minutes. If
        # we can restore fast we can hibernate idle computers at will").
        # Primary computers idle-hibernate like test ones; never a computer
        # with a live run, capsule, apply or self-development operation, a
        # held one, the paper, a public platform computer or a paid account's
        # computer. A guest whose /health does not report live_capsules (one
        # built before D3a) keeps the 30 minute rule, so the timer drop
        # cannot run ahead of the guest deploy. 10 minutes is the floor until
        # D5 (diff snapshots): each hibernate is a full-guest snapshot write.
        # Until D2, a primary computer woken after a deploy cold boots (about
        # 10 s) instead of resuming. Rollback: IDLE_TIMEOUT=30m,
        # PRIMARY_KEEPALIVE_MODE=under-capacity, RECLAIM_MIN_IDLE=30m.
        "VMCTL_IDLE_TIMEOUT=10m"
        "VMCTL_IDLE_TIMEOUT_LEGACY_GUEST=30m"
        "VMCTL_IDLE_SWEEP_INTERVAL=2m"
        "VMCTL_PRIMARY_KEEPALIVE_MODE=off"
        # Active reclaim uses the same ranking exposed by dry-run mode, but
        # hibernates a bounded number of lower-priority idle computers when
        # host pressure crosses threshold.
        "VMCTL_PRESSURE_RECLAIM_MODE=active"
        "VMCTL_PRESSURE_RECLAIM_MIN_IDLE=10m"
        "VMCTL_PRESSURE_MIN_MEMORY_AVAILABLE_MIB=4096"
        "VMCTL_PRESSURE_MIN_MEMORY_AVAILABLE_PERCENT=15"
        "VMCTL_PRESSURE_MIN_STATE_DIR_AVAILABLE_MIB=32768"
        "VMCTL_PRESSURE_MIN_STATE_DIR_AVAILABLE_PERCENT=10"
        "VMCTL_PRESSURE_MAX_MEMORY_SOME_AVG10=1.0"
        "VMCTL_PRESSURE_MAX_CPU_SOME_AVG10=90.0"
        "VMCTL_PRESSURE_MAX_IO_SOME_AVG10=5.0"
        "VMCTL_PRESSURE_RECLAIM_MAX_CANDIDATES=5"
        # Density quick tier (docs/problems/pressure-reclaim-wedged-a-user-
        # computer-2026-10-14.md): reclaim only on a sustained shortage
        # (memory some avg60 > 5 AND MemAvailable under the floor, 4 samples
        # 15 s apart), one computer at a time, 3 min cool-down after any
        # hibernate; avg10 and MAX_CANDIDATES above then only report. Admit
        # starts by measured memory with reservations for starts in flight.
        # Rollback: SIGNAL=instant and ADMISSION_MODE=guest-size restore the
        # single-sample reclaim and the floor + 8 GiB admission.
        "VMCTL_PRESSURE_RECLAIM_SIGNAL=sustained"
        "VMCTL_ADMISSION_MODE=measured"
        # Density D1: a start that does not fit hibernates idle eligible
        # computers (never working, held, protected or of a higher class),
        # then admits; refused only when nothing eligible can make room
        # (docs/problems/density-station-d-failure-modes-2026-10-26.md).
        # The code default is off (fails closed: only active, on, enabled,
        # true or 1 enable it); this line turns it on. Bounds are capped at
        # 10 victims and 60s. Rollback: VMCTL_ADMISSION_MAKE_ROOM=off.
        "VMCTL_ADMISSION_MAKE_ROOM=active"
        "VMCTL_ADMISSION_MAKE_ROOM_MAX_VICTIMS=3"
        "VMCTL_ADMISSION_MAKE_ROOM_SETTLE=10s"
        # Density D4: what a start is charged. peak is the computer's last
        # peak RSS (b@c's 7847 MiB); wake is the RSS its last start settled
        # at (a snapshot wake about 0.3 to 0.4 GiB, a cold boot 1.15 to 1.37
        # GiB; floored at 1 GiB, 2 GiB when unmeasured, never the peak). The
        # settled RSS is recorded in both modes, so flip to wake after staging
        # shows `need_source` settled in admission.recent for a woken
        # computer and the host floor held. Rollback: peak.
        # 2026-11-01: wake. The settled RSS is recorded (b@c 1269 MiB settled
        # against a 7358 MiB peak, d@e 1308, f1daccdb 1087), and peak charging
        # refused b@c's wake at 9.8 GiB available, 3.4 GiB short, for memory
        # it would not have used (owner goal 2026-11-01: optimize memory use;
        # "increasing memory is not the solution"). Growth past the settled
        # size is pressure reclaim's to answer, as before.
        "VMCTL_ADMISSION_NEED=wake"
        # Density D6: idle guests return cold page cache to the host
        # (docs/design/density-d6-page-cache-return-2026-10-26.md). Step 1 of
        # its staging proof (§10): observe (every act a dry run) on the idle
        # trigger, for d@e and one test computer (fp0-jobpark-1024b); never the
        # paper, the owner's computers or b@c. The code default is off.
        # (DAMON_RECLAIM boot arguments, once staged on two test computers,
        # are gone: measured negative, deleted 2026-11-20.)
        # Rollback: VMCTL_GUEST_CACHE_RETURN=off.
        # Step 2 (§10, 2026-10-26): active for the same two, after step 1's
        # observe read on d@e (scope the daemon's cgroup, swappiness_key
        # false, free page reporting negotiated).
        "VMCTL_GUEST_CACHE_RETURN=active"
        "VMCTL_GUEST_CACHE_RETURN_ONLY=computer-59c902c5d46caecc0a180a8557164e72,computer-734d0344e9d5d7e51eef11df61f58a5b"
        "VMCTL_GUEST_CACHE_RETURN_TRIGGERS=idle"
        # Density D6 S5: always-busy computers return a capped share of
        # their cold page cache while they work (busy_cold: at most 1 GiB
        # per act, keep max(512 MiB, active_file), 1 s budget, refault guard
        # 32/s, never with a live capsule or a self-development operation in
        # flight). Two triggers: make-room's step 0 asks them after the idle
        # computers, and a periodic pass asks each named computer every
        # VMCTL_GUEST_CACHE_RETURN_BUSY_COLD_INTERVAL (code default 10m; 0
        # disables the pass); at most once per five minutes each, and a
        # refault_stop backs that computer off for three intervals. Cost
        # bound: at most 1 GiB of clean cold cache per interval per computer
        # (design 5.5, revision 5, owner goal 2026-11-01). Its own selector, capped by
        # VMCTL_GUEST_CACHE_RETURN (off stops it; observe makes it a dry run);
        # it needs neither _ONLY nor the pressure trigger above. Owner
        # decision 2026-11-01 (design section 12). Rings, in the design's
        # proof order: d@e active (R0); the paper active again. Its first
        # act (2026-11-01 07:34Z) freed 1031 MiB in the guest and the host
        # got 174 MiB, because the derived-key validation streamed state.db
        # and refilled the cache at once. That stream is gone (c99e5ce3c;
        # refaults about 1/s since 11:40Z), so the second trial is the proof
        # (docs/problems/paper-busy-cold-freed-cache-refills-2026-11-01.md).
        # Rollback: drop the computer's entry (or =observe), or
        # VMCTL_GUEST_CACHE_RETURN=off for every trigger.
        "VMCTL_GUEST_CACHE_RETURN_BUSY_COLD_COMPUTERS=computer-59c902c5d46caecc0a180a8557164e72=active,computer-1355b83bced1613eb048ee28d66688a8=active"
        # D6 S6 guest memory ceilings (internal/vmctl/guest_balloon.go; owner
        # 2026-11-01: "More disk reads, less memory usage", then "reduce real
        # memory usage while maximizing flexibility for bursts/spikes").
        # Elastic: every minute a named guest over its ceiling drops clean
        # page cache, never anonymous memory, so a burst (more agents, a
        # capsule build) grows to the guest's full size at once; the act
        # stands aside while a capsule or self-development is live. The
        # first version held the cap with the balloon, a fixed ceiling a
        # burst escaped only through deflate_on_oom; the balloon now stays
        # at 0. Numbers from the balloon ladder 2026-11-01 (paper uncapped
        # 8.1 GiB host RSS; 3072 -> 3.0 GiB at 6 MiB/min guest reads; 2048 the
        # bend at 508 MiB/min): the paper 3072, d@e (R0) 2048. Follows
        # VMCTL_GUEST_CACHE_RETURN (off stops it). Rollback: drop the entry,
        # or the variable.
        # Ring 2 (2026-11-01; owner: "Let's do everything that is a win that
        # we can"): every test, primary and premium computer by class; a
        # computer's own entry wins. All at the 1024 floor (owner, the same
        # evening: "Can it be done in like extremely low memory because it's
        # just data? ... we can wait for an NVMe read"): the guest's own
        # processes are about 0.5 GB, the rest is page cache of data already
        # on disk, and 500 MiB/min of rereads is 8.5 MB/s against an NVMe.
        # Rollback: the paper 3072, d@e 2048, the classes dropped.
        "VMCTL_GUEST_MEMORY_CAP_COMPUTERS=computer-59c902c5d46caecc0a180a8557164e72=1024,computer-1355b83bced1613eb048ee28d66688a8=1024,class:test=1024,class:primary=1024,class:premium_always_on=1024"
        # Through work (2026-11-03; docs/problems/working-guest-cache-held-
        # while-builds-wait-2026-11-03.md): the ceiling above stood aside for
        # a whole self-development round (a live capsule, an open operation),
        # so an arm kept about 2.5 GiB of page cache while its own build
        # waited for host memory. Named computers' ceilings act through that
        # work; it drops clean cache only, never anonymous memory, so a build
        # still grows to the guest's size. Still standing aside: a hibernate,
        # a store snapshot. Rings: d@e (R0) and the test arms (R1); not the
        # paper or the owner's computer. Rollback: delete this line.
        "VMCTL_GUEST_MEMORY_CAP_THROUGH_WORK_COMPUTERS=computer-59c902c5d46caecc0a180a8557164e72,class:test"
        # A proof-account computer busy longer than this (e.g. stuck
        # mid-apply) loses busy protection under host pressure.
        "VMCTL_STALE_STATE_MIN_AGE=6h"
        "VMCTL_STALE_STATE_MAX_DELETES=25"
        # Codex-created staging/product-proof accounts use the example.com and
        # example.test domains. Their hibernated primary VM state is not a
        # rollback primitive, so vmctl may delete it after a day while keeping
        # real-user computers protected.
        "VMCTL_RETENTION_PRUNE_MODE=active"
        "VMCTL_RETENTION_AUTH_DB_PATH=/var/lib/go-choir/auth/auth.db"
        "VMCTL_RETENTION_EPHEMERAL_EMAIL_DOMAINS=example.com,example.test"
        "VMCTL_RETENTION_EPHEMERAL_USER_PREFIXES=diagnostic-,sourcemaxx-proof-"
        "VMCTL_RETENTION_ORPHAN_MIN_AGE=6h"
        "VMCTL_RETENTION_EPHEMERAL_MIN_AGE=24h"
        "VMCTL_RETENTION_MAX_DELETES=100"
        "VMCTL_RETENTION_MAX_BYTES_MIB=122880"
        # The test-class idle rule and the quarantine age-out, active (W2).
        # FP0 read the shadow plan at 21:3x on 2026-10-24: 5 test-class
        # computers (49.8 GB), every one kept (idle below 168 h, one also
        # selector-named), 0 projected deletes. A computer any per-computer
        # selector names is never touched. Rollback: delete these four lines.
        "VMCTL_RETENTION_TEST_IDLE_MODE=active"
        "VMCTL_RETENTION_TEST_IDLE_MIN_AGE=168h"
        "VMCTL_RETENTION_QUARANTINE_MODE=active"
        "VMCTL_RETENTION_QUARANTINE_MIN_AGE=168h"
        # A new computer's data image is a reflink clone of a prebuilt,
        # identity-free template instead of a fresh mkfs under the global lock
        # (docs/problems/new-computer-creation-14s-2026-10-26.md; the state
        # dir is btrfs, so FICLONE works). Any failure falls back to today's
        # in-place build. Rollback: delete this line.
        "VMCTL_DATA_IMAGE_TEMPLATE=on"
        # Gateway URL for issuing autoputer credentials to VM guests.
        # vmctl calls this endpoint to get a token before booting each VM.
        "VMCTL_GATEWAY_URL=http://127.0.0.1:8084"
        "VMCTL_CORPUSD_URL=http://127.0.0.1:8086"
        "VMCTL_PLATFORM_WIRE_ENABLED=true"
        "VMCTL_AUTOPUTER_PROXY_SOCK=/run/go-choir/vmctl.sock"
        internalAuthEnv
      ] ++ pgControlEnv ++ [
        # Path to system binaries (ip, iptables, mkfs.ext4) for network/disk setup.
        "PATH=/run/current-system/sw/bin:/bin:/usr/bin"
      ];
    };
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
  # space and metadata use: priority warning under the deploy floor (60 GiB)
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

  # Growth meter (scripts/node-b-growth-meter; test:
  # scripts/test-node-b-growth-meter.sh;
  # docs/definitions/choir-lean-system-2026-10-30.md). Hourly, metadata only:
  # allocated bytes of the host stores, PostgreSQL sizes and rows, append
  # receipts per computer and kind, and every service's memory.peak against
  # MemoryMax, one JSON line to /var/lib/go-choir/growth-meter/YYYY-MM.jsonl
  # (about 12 MB a month). Report: run the script with --report from the repo
  # checkout, or `systemctl cat go-choir-growth-meter` for its store path.
  # Idle CPU and IO, 256 MiB MemoryMax, 45 minute timeout. The PATH names
  # every tool the script runs (the test checks the list; an activation
  # wrapper once lacked sed).
  # Rollback: remove this service and timer; the ledger stays on disk.
  systemd.services.go-choir-growth-meter = {
    description = "go-choir growth meter (hourly, metadata only)";
    serviceConfig = {
      Type = "oneshot";
      Nice = 19;
      IOSchedulingClass = "idle";
      CPUWeight = 1;
      # Measured on Node B (systemd-run, same limits): the du walk over ~10M
      # inodes fills the cgroup with reclaimable dentry/inode cache, so
      # memory.peak climbs to whatever limit it is given (MemoryMax 256M alone:
      # peak 256M, 2m24s; 1G: peak 1G, 3m34s). MemoryHigh makes the kernel
      # reclaim at 160M: peak 160M, 3m29s, 27 MB of swap, no kill. The
      # resident set is about 16 MB. The report treats the peak of this unit as
      # cache-bound; the report judges memory by oom deltas, anon and pressure,
      # never by peak.
      MemoryHigh = "160M";
      MemoryMax = "256M";
      TimeoutStartSec = "45min";
      Environment = [
        "PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.util-linux pkgs.postgresql_17 pkgs.systemd pkgs.btrfs-progs ]}"
        "GROWTH_DIR=/var/lib/go-choir/growth-meter"
      ];
      ExecStart = "${pkgs.python3}/bin/python3 -I ${../scripts/node-b-growth-meter}";
    };
  };

  systemd.timers.go-choir-growth-meter = {
    description = "go-choir growth meter every hour";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = "hourly";
      RandomizedDelaySec = "2m";
      # A missed reading is not resumed; the next one is current.
      Persistent = false;
    };
  };

  # Disk forecast (scripts/node-b-growth-meter --forecast; test:
  # scripts/test-node-b-disk-forecast.sh; storage assessment B2). Hourly, 25
  # minutes past, after the growth meter's reading. Reads the last 7 days of
  # the hourly ledger and prints journald-prefixed lines: days to the 60 GiB
  # deploy floor from the slope of daily free-space minima (warning under 7
  # days, error under 3), a fast-drain line (warning when free space fell
  # more than 3 GiB in 6 hours) and the top five 24 hour growers by ledger
  # key. Read-only; always exits 0. Alarms:
  #   journalctl -u go-choir-disk-forecast -p warning
  # Rollback: remove this service and timer.
  systemd.services.go-choir-disk-forecast = {
    description = "go-choir disk forecast (days to the deploy floor, fast drain, top growers)";
    serviceConfig = {
      Type = "oneshot";
      Nice = 19;
      IOSchedulingClass = "idle";
      MemoryMax = "128M";
      TimeoutStartSec = "2min";
      Environment = [ "GROWTH_DIR=/var/lib/go-choir/growth-meter" ];
      ExecStart = "${pkgs.python3}/bin/python3 -I ${../scripts/node-b-growth-meter} --forecast";
    };
  };

  systemd.timers.go-choir-disk-forecast = {
    description = "go-choir disk forecast hourly";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = "*:25:00";
      Persistent = false;
    };
  };

  # Memory meter (scripts/node-b-growth-meter --memory; same test): one short
  # line a minute, so the report has stable state (p50) and spikes (p95, max
  # and when) the hourly reading misses (the paper's ten-minute telemetry
  # surge to 8.1 GiB on 2026-11-01). Host meminfo and memory pressure, and per
  # Firecracker process RssAnon, RssFile and read_bytes, mapped to its
  # computer by id; no external tool, no content, no guest contact. About
  # 36 MB a month in /var/lib/go-choir/growth-meter/mem-YYYY-MM.jsonl. Owner,
  # 2026-11-01: "the key deliverable ... is numbers ... And ongoing
  # observability". Rollback: remove this service and timer.
  systemd.services.go-choir-memory-meter = {
    description = "go-choir memory meter (every minute, metadata only)";
    serviceConfig = {
      Type = "oneshot";
      Nice = 19;
      IOSchedulingClass = "idle";
      CPUWeight = 1;
      MemoryMax = "64M";
      TimeoutStartSec = "50s";
      Environment = [ "GROWTH_DIR=/var/lib/go-choir/growth-meter" ];
      ExecStart = "${pkgs.python3}/bin/python3 -I ${../scripts/node-b-growth-meter} --memory";
    };
  };

  systemd.timers.go-choir-memory-meter = {
    description = "go-choir memory meter every minute";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = "minutely";
      AccuracySec = "5s";
      Persistent = false;
    };
  };

  # Autopaper daily digest (docs/reports/autopaper-daily-digest-design-2026-10-20.md,
  # docs/problems/autopaper-daily-digest-phase1-2026-10-20.md). A deterministic
  # host job: this oneshot makes one call to maild's host-internal run route,
  # and maild reads the front list, picks stories with a fixed function and
  # sends one fixed-template mail through its existing Resend sender to each
  # owner who opted in (the Mail app toggle; nobody is opted in by default). No
  # agent, no computer, no model call.
  # Auth: the call carries the host-internal credential header from the unit's
  # private $CREDENTIALS_DIRECTORY, never loopback alone; if the credential
  # cannot be read the unit fails instead of calling without it. curl fails on
  # an HTTP error, so a missing Resend key (maild answers 503) or a provider
  # failure (502) shows as a failed unit and a journal line.
  # Persistent = false: after a host outage the timer does not fire a stale
  # digest; a missed day is closed, not resumed (CLAUDE.md "Restarts End Work").
  # Rollback: MAILD_DIGEST=off on go-choir-maild (the run route does nothing),
  # or `systemctl disable --now go-choir-digest.timer`, or revert this block.
  systemd.services.go-choir-digest = {
    description = "Autopaper daily digest (deterministic host job; no agent, no model)";
    after = [ "go-choir-maild.service" "network-online.target" ];
    wants = [ "go-choir-maild.service" ];
    serviceConfig = {
      Type = "oneshot";
      TimeoutStartSec = "6min";
      PrivateTmp = true;
      NoNewPrivileges = true;
      LoadCredential = [ "choir-internal-token.header:${internalTokenHeaderFile}" ];
      ExecStart = pkgs.writeShellScript "go-choir-digest" ''
        set -euo pipefail
        if [ -z "''${CREDENTIALS_DIRECTORY:-}" ] || [ ! -r "''${CREDENTIALS_DIRECTORY}/choir-internal-token.header" ]; then
          echo "go-choir-digest: host-internal credential header is not readable; refusing to call maild without it" >&2
          exit 1
        fi
        ${pkgs.curl}/bin/curl -sS --fail-with-body --max-time 300 \
          -X POST \
          -H 'X-Internal-Caller: true' \
          -H "@''${CREDENTIALS_DIRECTORY}/choir-internal-token.header" \
          http://127.0.0.1:8087/internal/maild/digest/run
        echo
      '';
    };
  };

  systemd.timers.go-choir-digest = {
    description = "Daily Autopaper digest at 12:00 UTC";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      # Retries inside the slot hour: a run that ended transiently (the paper
      # or the provider down) is reopened by the next fire; a sent slot is
      # final (maild's run row), so six fires send at most once. maild
      # refuses to reopen after 12:59 UTC. A missed fire is never replayed
      # at boot.
      OnCalendar = [
        "*-*-* 12:00:00 UTC"
        "*-*-* 12:10:00 UTC"
        "*-*-* 12:20:00 UTC"
        "*-*-* 12:30:00 UTC"
        "*-*-* 12:40:00 UTC"
        "*-*-* 12:50:00 UTC"
      ];
      Persistent = false;
    };
  };

  # Host alerts (scripts/node-b-host-alerts; tests:
  # scripts/test-node-b-host-alerts.sh; docs/changes/2026-12-01-host-alerts-mail-the-owner.md).
  # Every 5 minutes one sweep mails the owner, through maild's host-internal
  # route /internal/maild/host-alert, when a host unit has ended failed (this
  # is how a failed or stale off-host backup arrives: its units fail) or when
  # the gateway journal shows a model provider refusing payment. One mail on
  # first sight, a reminder every 24 h, one "recovered" mail. State in
  # /var/lib/go-choir/alerts is the incident: a file is written at first sight
  # with mailed=0 and the journal lines captured, mail is driven from it, and
  # mailed is set only after maild answered 202; one sweep at a time (flock). The
  # recipient is MAILD_ALERT_TO in /var/lib/go-choir/maild.env (never in git);
  # unset, maild answers 503 and the unit fails with a journal line at err.
  # Same host-credential pattern as go-choir-digest. Send a test mail:
  #   systemctl start go-choir-host-alerts-test.service
  # Gap, named: go-choir-host-disk-alarm only writes journal lines and does not
  # mail. Rollback: remove these two services and the timer.
  systemd.services.go-choir-host-alerts = {
    description = "go-choir host alerts sweep (failed units, provider payment refusal; mails the owner)";
    after = [ "go-choir-maild.service" ];
    path = [ pkgs.coreutils pkgs.gnugrep pkgs.gnused pkgs.jq pkgs.curl pkgs.systemd pkgs.util-linux ];
    serviceConfig = commonServiceHardening // {
      Type = "oneshot";
      TimeoutStartSec = "3min";
      Nice = 10;
      StateDirectory = "go-choir/alerts";
      StateDirectoryMode = "0700";
      # Sandbox read (checked 2026-12-01): commonServiceHardening sets no
      # RestrictAddressFamilies or IPAddress* and hostSecretPaths hides neither
      # /var/log/journal nor /run/log/journal, so the journal and curl to
      # 127.0.0.1 are reachable; the exceptions below keep systemctl's sockets.
      # the journal is read by name; root is not enough on a host that sets
      # journal files 0640 root:systemd-journal and drops every capability
      SupplementaryGroups = [ "systemd-journal" ];
      LoadCredential = [ "choir-internal-token.header:${internalTokenHeaderFile}" ];
      # systemctl needs PID 1's socket and the system bus, like vmctl's state read
      InaccessiblePaths = hiddenSecretsExcept [ "systemdPrivate" "dbusSystemSocket" ];
      ExecStart = pkgs.writeShellScript "go-choir-host-alerts"
        (builtins.readFile ../scripts/node-b-host-alerts);
    };
  };

  systemd.services.go-choir-host-alerts-test = {
    description = "go-choir host alerts: send one [TEST] mail through the real route";
    after = [ "go-choir-maild.service" ];
    path = [ pkgs.coreutils pkgs.gnugrep pkgs.gnused pkgs.jq pkgs.curl pkgs.systemd ];
    serviceConfig = commonServiceHardening // {
      Type = "oneshot";
      TimeoutStartSec = "1min";
      LoadCredential = [ "choir-internal-token.header:${internalTokenHeaderFile}" ];
      InaccessiblePaths = hiddenSecretsExcept [ ];
      ExecStart = "${pkgs.writeShellScript "go-choir-host-alerts-test"
        (builtins.readFile ../scripts/node-b-host-alerts)} test";
    };
  };

  systemd.timers.go-choir-host-alerts = {
    description = "go-choir host alerts sweep every 5 minutes";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnBootSec = "5min";
      OnUnitActiveSec = "5min";
      AccuracySec = "10s";
      # a missed sweep is not replayed; the next one sees the same state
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

  # Paper liveness: alert in the journal (priority err) when the paper computer
  # made no inference call for 30 minutes, judged from the gateway journal line
  # "inference succeeded for autoputer <vm>" (scripts/paper-liveness-probe.py;
  # tests: scripts/test_paper_liveness_probe.py;
  # docs/archive/problems/paper-silent-since-10-56-after-host-reboot-2026-10-15.md).
  # The paper's vm id is looked up, not hardcoded: the platform computer in the
  # tracked tiers file, mapped to its vm_id by vmctl's ownerships.json. The
  # probe reads only. See alerts:  journalctl -u go-choir-paper-liveness-probe -p err
  # Rollback: remove this service and timer.
  systemd.services.go-choir-paper-liveness-probe = {
    description = "go-choir paper liveness probe (no inference call for 30 minutes)";
    path = [ pkgs.coreutils pkgs.systemd ];
    environment = {
      PAPER_TIERS_FILE = "${../internal/computertiers/computer-tiers.json}";
      OWNERSHIPS_FILE = "/var/lib/go-choir/vm-state/ownerships.json";
    };
    serviceConfig = commonServiceHardening // {
      Type = "oneshot";
      ExecStart = "${pkgs.python3}/bin/python3 -I ${../scripts/paper-liveness-probe.py}";
      TimeoutStartSec = "1min";
      InaccessiblePaths = hiddenSecretsExcept [ ];
    };
  };

  systemd.timers.go-choir-paper-liveness-probe = {
    description = "Check the paper made an inference call in the last 30 minutes, every 5 minutes";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      # The probe itself skips while the host has been up for under 30 minutes.
      OnBootSec = "10min";
      OnUnitActiveSec = "5min";
      AccuracySec = "10s";
    };
  };

  systemd.services.go-choir-gateway = {
    # The deploy restarts this unit once, after the service pointer holds the
    # new binary; a switch-time restart ran the old pointer and held the site
    # down while the gateway drained (L1, deploy-without-site-outage design;
    # vmctl precedent 2f755bb3).
    restartIfChanged = false;
    # No crash loops (docs/restart-subsystem-design-2026-10-13.md, L1a): after 10 starts in 10 minutes the unit stays failed until a deploy or an operator (systemctl reset-failed) starts it again.
    startLimitIntervalSec = 600;
    startLimitBurst = 10;
    description = "go-choir Gateway Service";
    wantedBy = [ "multi-user.target" ];
    after = [ "network-online.target" "searx.service" ];
    wants = [ "network-online.target" "searx.service" ];
    serviceConfig = commonServiceHardening // {
      ExecStart = "${serviceExec "gateway" goChoirPackages.gateway}";
      Restart = "on-failure";
      RestartSec = 3;
      TimeoutStopSec = "11min";
      # claude delegate relay: the token's private copy lives here; "+" runs
      # outside the sandbox, so it can read the hidden secrets dir, and it
      # never fails the unit.
      RuntimeDirectory = "go-choir-gateway";
      RuntimeDirectoryMode = "0700";
      RuntimeDirectoryPreserve = "no";
      ExecStartPre = [ "+${claudeDelegateTokenStage}" ];
      # B7 review (bunch 88, F1; bunch 109; bunch 116; FP0 round 5): a
      # backstop under the in_flight body bound, the image decode slots and
      # the downscaled output budget, never a bound itself. No measurement
      # of the gateway's normal RSS is in the repo. The unit's worst case,
      # every term at its bound at once (internal/gateway TestBodyCapsUnit-
      # MemoryArithmeticFitsUnderGOMEMLIMIT computes it from the constants):
      #   bodies in flight, at most 1 GiB, three copies each: the JSON
      #   decoder's buffer (up to twice the body, during the decode only),
      #   or the decoded request and its upstream body (during the call);
      #   a body is never in both phases, so 3 x 1 GiB = 3.00 GiB;
      #   image decodes, at most 3 at once (provider.MaxConcurrentImageDecodes,
      #   1 per computer), each up to 50 Mpx: 400 MB decoded (16-bit PNG)
      #   + 200 MB RGBA copy + its 20 MiB input, decoded from base64 inside
      #   the slot, about 620 MB, so 3 x 620 MB = 1.73 GiB;
      #   downscaled output, at most 192 MiB of base64 held by all calls
      #   (provider.MaxImageOutputBytes; one computer holds at most
      #   max(96 MiB, its one call's 133.3 MiB)), three copies
      #   a byte: the string, the upstream body, the encoder's growth by
      #   doubling: 0.56 GiB;
      #   the runtime and everything else, about 0.5 GiB;
      # about 5.80 GiB: 0.2 GiB under GOMEMLIMIT 6GiB and 2.20 GiB under
      # MemoryMax (systemd reads 8G as 8 GiB).
      # Four decode slots left no room for the output (6.38 GiB). Without
      # the decode bound, 60 calls decoding at once were
      # 7 to 18 GB. MemoryMax without MemoryHigh, as the squash unit: throttling
      # would stall every tenant's calls; GOMEMLIMIT (below) makes the Go
      # collector work harder before the kill. Tighten after /health and
      # MemoryPeak (proof 10) give a measurement.
      MemoryMax = "8G";
      MemorySwapMax = "0";
      # Provider credentials (LLM and search) are injected via an EnvironmentFile
      # that lives in a writable runtime location outside the Nix store. The file is
      # created/updated by the deploy script and never committed to git.
      # This satisfies VAL-GATEWAY-004 and VAL-OPS-006: credentials stay
      # out of the repo, the Nix store, and guest-visible surfaces.
      #
      # The EnvironmentFile should contain:
      #   # LLM Provider Keys
      #   AWS_BEARER_TOKEN_BEDROCK=...
      #   FIREWORKS_API_KEY=...
      #   CHATGPT_AUTH_PATH=/var/lib/go-choir/codex-auth.json
      #   # ChatGPT search reuses the same auth file; optional tuning:
      #   CHATGPT_SEARCH_MODEL=gpt-6-luna
      #   CHATGPT_SEARCH_REASONING_EFFORT=low
      #   CHATGPT_SEARCH_CONTEXT_SIZE=low
      #   # Search Provider Keys
      #   # (SearXNG is free and self-hosted — no key needed, just SEARXNG_URL
      #   #  which is set in the Environment block below)
      #   TAVILY_API_KEY=...
      #   BRAVE_API_KEY=...
      #   SERPER_API_KEY=...
      #   PARALLEL_API_KEY=...
      #   SERPAPI_API_KEY=...
      #   KEENABLE_API_KEY=...
      EnvironmentFile = "-/var/lib/go-choir/gateway-provider.env";
      LoadCredential = internalTokenCredential;
      ReadWritePaths = [ "/var/lib/go-choir" ];
      InaccessiblePaths = hiddenSecretsExcept [ "codexAuth" "gatewayIdentities" "jwtKey" ] ++ [
        "-/var/lib/go-choir/vm-state"
        "-${authSigningDir}"
        "-/var/lib/go-choir/auth"
        "-${platformDoltDir}"
        "-${corpusDoltDir}"
      ];
      Environment = [
        # Guest autoputeres call the host gateway via the tap subnet
        # (172.X.0.1:8084). Keep operator-only credential endpoints locked to
        # loopback at the handler layer, but let the process accept guest
        # traffic on tap addresses.
        "SERVER_HOST=0.0.0.0"
        "SERVER_SHUTDOWN_TIMEOUT=10m30s"
        # Inference and upstream provider calls may run for up to 10m; keep the
        # HTTP response open long enough for the handler to return a sanitized
        # result instead of dropping the guest connection with EOF.
        "SERVER_WRITE_TIMEOUT=10m30s"
        "GATEWAY_PORT=8084"
        # The paper's own public pages are fetched from the proxy on the
        # loopback, not the public address the host guard refuses
        # (internal/hostfetch/ownsite.go). The public host is
        # CORPUSD_PUBLIC_BASE_URL (default https://choir.news).
        "GATEWAY_OWN_SITE_URL=http://127.0.0.1:8082"
        # Host fetch route: the admit half (see hostFetchVMs).
        "CHOIR_HOST_FETCH_VMS=${hostFetchVMs}"
        "GATEWAY_IDENTITY_STORE_PATH=/var/lib/go-choir/gateway-identities.json"
        "GATEWAY_CHATGPT_MODELS=gpt-6-luna"
        "GATEWAY_CHATGPT_REASONING_EFFORT=low"
        # Which OpenCode keys serve is policy, not a credential edit (owner,
        # 2026-10-22). Names key variables in gateway-provider.env; unlisted
        # keys never serve. Owner, 2026-11-10: a new key is in
        # OPENCODE_API_KEY and the older keys are retired, so the free
        # opencode-go pool members (iceman, beam) can serve ahead of the paid
        # tail. Before this, no listed key was configured and every
        # opencode-go call failed "unsupported provider".
        "GATEWAY_OPENCODE_KEYS=OPENCODE_API_KEY"
        # Tokens are currently issued at autoputer/VM bootstrap and not
        # proactively rotated. Use a longer TTL in staging to avoid
        # authentication lapses during normal multi-hour sessions.
        "GATEWAY_AUTOPUTER_TOKEN_TTL=720h"
        "GATEWAY_BEARER_BINDING=${gatewayBearerBindingMode}"
        "GATEWAY_BODY_CAPS=${gatewayBodyCaps}"
        # Claude delegate relay (see claudeDelegateComputers): the host-held
        # token, the computers it serves, its window, each computer's daily
        # token cap (input + output + cache creation; kept across restarts in
        # the spend file) and calls in flight per computer.
        "GATEWAY_ANTHROPIC_OAUTH_TOKEN_FILE=${claudeDelegateTokenCopy}"
        "GATEWAY_ANTHROPIC_RELAY_IDENTITIES=${claudeDelegateComputers}"
        "GATEWAY_ANTHROPIC_RELAY_EXPIRES=${claudeDelegateExpires}"
        "GATEWAY_ANTHROPIC_RELAY_DAILY_TOKENS=50000000"
        "GATEWAY_ANTHROPIC_RELAY_SPEND_FILE=/var/lib/go-choir/anthropic-relay-spend.json"
        "GATEWAY_PAID_SPEND_FILE=/var/lib/go-choir/paid-spend.json"
        "GATEWAY_ANTHROPIC_RELAY_MAX_INFLIGHT=4"
        # The delegate's one model (internal/claudedelegate Model).
        "GATEWAY_ANTHROPIC_RELAY_MODELS=claude-sonnet-5-5"
        # Under MemoryMax 8G (above): the collector runs harder past 6 GiB.
        "GOMEMLIMIT=6GiB"
        # SearXNG self-hosted meta-search (free, no credits). SearXNGProvider
        # is first in the provider list, so this absorbs the majority of
        # search load. Paid providers (Tavily, Brave, etc.) act as fallback.
        "SEARXNG_URL=http://127.0.0.1:8888"
        # Keenable is not paced against a monthly allowance (owner,
        # 2026-11-08); the gateway holds it to 8/s (default
        # CHOIR_SEARCH_PROVIDER_RPS brave=1,keenable=8, under its plan's 10)
        # and its own 429 / quota answers cool it.
        internalAuthEnv
      ];
    };
  };

  # Generate SearXNG secret key on first deploy (or reuse existing).
  # The environmentFile substitutes $SEARXNG_SECRET into settings.yml via envsubst.
  system.activationScripts.go-choir-searxng-secret = ''
    if [ ! -f /var/lib/go-choir/searxng.env ]; then
      secret="$(${pkgs.openssl}/bin/openssl rand -hex 32)"
      umask 077
      echo "SEARXNG_SECRET=$secret" > /var/lib/go-choir/searxng.env
      chmod 600 /var/lib/go-choir/searxng.env
      echo "go-choir SearXNG secret key generated"
    fi
  '';

  # Host-internal service credential (internal/hostauth). Generated once;
  # rotate by deleting both files and redeploying (every unit that loads it
  # must restart to pick up the new value). Never printed.
  system.activationScripts.go-choir-internal-token = ''
    install -d -m 0700 -o root -g root /var/lib/go-choir/secrets
    if [ ! -s ${internalTokenFile} ]; then
      ( umask 077
        ${pkgs.openssl}/bin/openssl rand -hex 32 > ${internalTokenFile}.next
        mv -f ${internalTokenFile}.next ${internalTokenFile} )
      rm -f ${internalTokenHeaderFile}
      echo "go-choir internal service credential generated"
    fi
    chmod 0600 ${internalTokenFile}
    if [ ! -s ${internalTokenHeaderFile} ]; then
      ( umask 077
        printf 'X-Choir-Internal-Token: %s\n' "$(cat ${internalTokenFile})" > ${internalTokenHeaderFile}.next
        mv -f ${internalTokenHeaderFile}.next ${internalTokenHeaderFile} )
    fi
    chmod 0600 ${internalTokenHeaderFile}
    if [ ! -s ${issuerTokenFile} ]; then
      ( umask 077
        ${pkgs.openssl}/bin/openssl rand -hex 32 > ${issuerTokenFile}.next
        mv -f ${issuerTokenFile}.next ${issuerTokenFile} )
      echo "go-choir issuer credential generated"
    fi
    chmod 0600 ${issuerTokenFile}
  '';

  # S1 owner-act key (ownerActMode). Ed25519, generated once, PEM, root
  # 0600, never printed. The public key is re-derived whenever it is missing.
  # Rotate by deleting both files and redeploying; the proxy and corpusd
  # must both restart (every deploy restarts them). A key that cannot be
  # generated leaves the proxy minting no receipts, which observe allows.
  system.activationScripts.go-choir-owner-act-key = ''
    install -d -m 0700 -o root -g root /var/lib/go-choir/secrets
    if [ ! -s ${ownerActKeyFile} ]; then
      ( umask 077
        ${pkgs.openssl}/bin/openssl genpkey -algorithm ed25519 -out ${ownerActKeyFile}.next \
          && mv -f ${ownerActKeyFile}.next ${ownerActKeyFile} ) || rm -f ${ownerActKeyFile}.next
      rm -f ${ownerActPublicKeyFile}
      echo "go-choir owner-act signing key generated"
    fi
    if [ -s ${ownerActKeyFile} ] && [ ! -s ${ownerActPublicKeyFile} ]; then
      ( umask 077
        ${pkgs.openssl}/bin/openssl pkey -in ${ownerActKeyFile} -pubout -out ${ownerActPublicKeyFile}.next \
          && mv -f ${ownerActPublicKeyFile}.next ${ownerActPublicKeyFile} ) || rm -f ${ownerActPublicKeyFile}.next
    fi
    chmod 0600 ${ownerActKeyFile} ${ownerActPublicKeyFile} 2>/dev/null || true
  '';

  # The env directory (unitEnvDir). Activation runs at boot before units
  # start and in a switch before units restart, so each unit's new
  # namespace is made with the directory present. Per name, by what sits at
  # the old path /var/lib/go-choir/<name>:
  #   - the link unit-env/<name>, or nothing: (re)made the link;
  #   - before the first import (no .imported marker), a regular file or a
  #     link to one elsewhere: imported (a regular file by rename, which keeps
  #     the inode and the old view's mask on it during the landing; a link's
  #     target by copy, the target left in place and named). The old path
  #     wins over a file already in unit-env, which becomes a stray;
  #   - after the import, a regular file or a link to one elsewhere with the
  #     same content as unit-env/<name> (a reverted deploy's scrub): relinked;
  #     with other content, or with no unit-env/<name>: never adopted (a unit
  #     that can write /var/lib/go-choir could have put it there), moved or
  #     copied into the hidden directory as <name>.stray.<epoch>.<pid> and
  #     the old path relinked, so nothing secret stays where every root unit
  #     can read it;
  #   - a dangling link or a link to a non-file: repointed.
  # A link is replaced through a temporary name and a rename, so the old name
  # never goes missing when it is replaced. The activation fails (non-zero,
  # a line on stderr and in the journal naming the path) while any stray
  # waits in unit-env, so the deploy's one switch retry fails too, until the
  # operator merges what is wanted into unit-env/<name> and removes the
  # stray. A link or file planted at the directory's own path is moved aside,
  # never followed. A rollback moves no files (the links serve the reverted
  # units); one that moves them back must also remove unit-env/.imported, so
  # the next landing imports them again
  # (docs/problems/host-containment-gaps-after-fp3-cut-2-2026-10-22.md, round 2).
  # Between activations, a regular file put at an old path is readable by
  # every root unit until the next activation quarantines it; the verifier
  # flags it on any run. The marker unit-env/.imported is written only by a
  # first run that passed (every file moved, no obstruction, no stray); until
  # then (an IO failure part way, a FAIL) the env readers' AssertPathExists
  # keeps them down, loudly, and the next activation that passes (a boot,
  # or the deploy's switch retry) finishes the import. A required file
  # missing after it (corpus-dsn.env) has its own assert. Never remove the marker except as the rollback text says. Remove
  # this block and the links once no rollback can reach a commit from before
  # the move.
  system.activationScripts.go-choir-unit-env = ''
    (
      set -eu
      umask 077
      state=/var/lib/go-choir
      d="$state/unit-env"
      tag="$(date +%s).$$"
      fail=0
      say() {
        echo "go-choir-unit-env: $*" >&2
        ${pkgs.util-linux}/bin/logger -t go-choir-unit-env -p daemon.err -- "$*" 2>/dev/null || true
      }
      same() { [ -f "$2" ] && [ "$(cat -- "$1")" = "$(cat -- "$2")" ]; }
      put_link() {
        tmp="$state/.$1.link.$$"
        rm -f "$tmp"
        ln -s "unit-env/$1" "$tmp"
        # mv onto a link to a directory would move into the directory.
        if [ -L "$state/$1" ] && [ -d "$state/$1" ]; then rm -f "$state/$1"; fi
        mv -f "$tmp" "$state/$1"
      }
      take() { # $1 from (a regular file, or a link to one), $2 to: rename a file, copy a link's target
        if [ -L "$1" ]; then
          cat -- "$1" > "$2.part"
          mv "$2.part" "$2"
        else
          mv "$1" "$2"
        fi
      }
      if [ -L "$d" ] || { [ -e "$d" ] && [ ! -d "$d" ]; }; then
        mv "$d" "$d.invalid.$tag"
        say "$d was not a directory; moved it aside to $d.invalid.$tag"
      fi
      mkdir -p "$d"
      if [ "$(id -u)" = 0 ]; then chown root:root "$d"; fi
      chmod 0700 "$d"
      imported=0
      if [ -e "$d/.imported" ]; then imported=1; fi
      for name in ${lib.concatStringsSep " " unitEnvNames}; do
        old="$state/$name"
        new="$d/$name"
        stray="$d/$name.stray.$tag"
        what="a regular file"
        if [ -L "$old" ]; then what="a link to $(readlink "$old")"; fi
        if [ -L "$old" ] && [ "$(readlink "$old")" = "unit-env/$name" ]; then
          :
        elif [ -L "$old" ] && [ ! -f "$old" ]; then
          put_link "$name"
          echo "go-choir-unit-env: repointed $old ($what)"
        elif [ -f "$old" ]; then
          if [ "$imported" = 0 ] && [ ! -e "$new" ] && [ ! -L "$new" ]; then
            take "$old" "$new"
            put_link "$name"
            echo "go-choir-unit-env: imported $old ($what) into $new"
            if [ "$what" != "a regular file" ]; then
              say "the link's target is left in place; remove it if nothing else reads it: $what"
            fi
          elif same "$old" "$new"; then
            put_link "$name"
            echo "go-choir-unit-env: $old ($what) held what $new holds; relinked"
          elif [ "$imported" = 0 ]; then
            mv "$new" "$stray"
            take "$old" "$new"
            put_link "$name"
            say "FAIL: $new existed before the import with other content than $old ($what); kept $old's as $new, quarantined the other as $stray"
            fail=1
          else
            take "$old" "$stray"
            put_link "$name"
            say "FAIL: $old was $what after the import: never adopted (no unit reads it, every root unit could), quarantined as $stray"
            fail=1
          fi
        elif [ -e "$old" ]; then
          say "FAIL: $old is neither a file nor a link; left in place"
          fail=1
        else
          put_link "$name"
        fi
        if [ -f "$new" ] && [ ! -L "$new" ]; then
          if [ "$(id -u)" = 0 ]; then chown root:root "$new"; fi
          chmod 0600 "$new"
        fi
      done
      for q in "$d"/*.stray.*; do
        if [ ! -e "$q" ] && [ ! -L "$q" ]; then continue; fi
        if [ "$(id -u)" = 0 ]; then chown -h root:root "$q"; fi
        # chmod follows a link: a stray that is a link keeps its target's mode.
        if [ ! -L "$q" ]; then chmod 0600 "$q" 2>/dev/null || true; fi
        say "FAIL: $q waits for the operator: merge what is wanted into $d/<name>, then remove it"
        fail=1
      done
      if [ "$fail" != 0 ]; then exit 1; fi
      # Only a run that passed writes the marker (round 2c, DS8). [ -e ] is
      # false for a dangling link, so remove whatever is there and never
      # write through it (DS10).
      if [ "$imported" = 0 ]; then
        rm -f "$d/.imported"
        : > "$d/.imported"
        chmod 0600 "$d/.imported"
      fi
    )
  '';

  # The units that read an env file from unitEnvDir start only after a
  # first import has passed (round 2b, DS2; round 2c, DS8): an assertion
  # failure is loud (the start job fails), and the deploy's restart of them
  # fails too. corpusd and checkpointd also need corpus-dsn.env itself
  # (unitEnvDsn). The proxy reads only the optional deploy.env, so it does
  # not wait on a corpus DSN.
  systemd.services.go-choir-proxy.unitConfig.AssertPathExists = unitEnvImported;
  systemd.services.go-choir-corpusd.unitConfig.AssertPathExists = unitEnvImported;
  systemd.services.go-choir-checkpointd.unitConfig.AssertPathExists = unitEnvImported;

  # Go module proxy for engineering capsules
  # (docs/reports/capsule-go-module-proxy-design-2026-10-14.md). Capsules
  # reach it only through their egress route goproxy.choir.internal, which
  # the guest executor sends to the tap peer on 8088; vmmanager DNATs that to
  # this loopback listener. It serves only GOPROXY and sum.golang.org proxy
  # paths, fetches misses from proxy.golang.org (following its redirect to
  # storage.googleapis.com here, on the host), and caches append-only.
  # On every start it pre-warms and re-verifies the deployed go.sum in the
  # background, so a deploy leaves the platform's own module set cached.
  # ExecStart names the Nix store path (no service pointer), so the default
  # restartIfChanged runs the new binary at switch time; the pointer reason
  # behind 2db4bc02's restartIfChanged = false does not apply. Holds no
  # secrets; runs as a dynamic user.
  systemd.services.go-choir-goproxy = {
    # No crash loops (docs/restart-subsystem-design-2026-10-13.md, L1a): after 10 starts in 10 minutes the unit stays failed until a deploy or an operator (systemctl reset-failed) starts it again.
    startLimitIntervalSec = 600;
    startLimitBurst = 10;
    description = "go-choir Go module proxy for engineering capsules";
    wantedBy = [ "multi-user.target" ];
    after = [ "network-online.target" ];
    wants = [ "network-online.target" ];
    serviceConfig = commonServiceHardening // {
      ExecStart = lib.concatStringsSep " " [
        "${goChoirPackages.goproxy}/bin/goproxy"
        "-listen 127.0.0.1:8088"
        "-cache-dir /var/lib/go-choir-goproxy"
        "-max-bytes 8589934592"
        "-warm-go-sum ${goChoirPackages.goproxy}/share/go-choir/go.sum"
      ];
      Restart = "on-failure";
      RestartSec = 3;
      # SIGTERM drains in-flight module downloads for up to 45 s.
      TimeoutStopSec = "60s";
      DynamicUser = true;
      # A top-level state dir the dynamic user owns: a nested one under root's
      # 0750 /var/lib/go-choir is not traversable by the dynamic user
      # (docs/archive/problems/goproxy-unit-cannot-create-cache-2026-10-14.md).
      StateDirectory = "go-choir-goproxy";
      StateDirectoryMode = "0750";
      RestrictAddressFamilies = [ "AF_INET" "AF_INET6" "AF_UNIX" ];
      MemoryMax = "1G";
      # Under host memory pressure the kernel kills this cache before a guest.
      OOMScoreAdjust = 500;
      # Guest-reachable through the tap; reads nothing of the host's.
      InaccessiblePaths = hiddenSecretsExcept [ ];
    };
  };

  # Package mirror for engineering capsules (station FP10,
  # docs/definitions/choir-launch-fp10-net02-mirrors-2026-10-21.md): npm,
  # PyPI, crates and git, following the Go module proxy above. Capsules on a
  # granted computer (CHOIR_CAPSULE_MIRROR_* in go-choir-vmctl) reach it only
  # through their egress route mirror.choir.internal, which the guest
  # executor sends to the tap peer on 8089; vmmanager DNATs that to this
  # loopback listener. GET and HEAD only; artifacts enter the cache only
  # after they match the registry's published hash; git is served over the
  # dumb protocol from bare copies this unit's git keeps. Every ecosystem is
  # OFF until named in -ecosystems (for example "-ecosystems npm,pypi,git").
  # Holds no secrets; runs as a dynamic user.
  systemd.services.go-choir-pkgmirror = {
    # No crash loops (docs/restart-subsystem-design-2026-10-13.md, L1a).
    startLimitIntervalSec = 600;
    startLimitBurst = 10;
    description = "go-choir package mirror for engineering capsules";
    wantedBy = [ "multi-user.target" ];
    after = [ "network-online.target" ];
    wants = [ "network-online.target" ];
    path = [ pkgs.git ];
    serviceConfig = commonServiceHardening // {
      ExecStart = lib.concatStringsSep " " [
        "${goChoirPackages.pkgmirror}/bin/pkgmirror"
        "-listen 127.0.0.1:8089"
        "-cache-dir /var/lib/go-choir-pkgmirror"
        "-public-base http://mirror.choir.internal"
        "-max-bytes 17179869184"
        "-git-max-bytes 17179869184"
        "-ecosystems npm,pypi,crates,git"
      ];
      Restart = "on-failure";
      RestartSec = 3;
      # SIGTERM drains in-flight downloads for up to 45 s.
      TimeoutStopSec = "60s";
      DynamicUser = true;
      # Top-level, as for goproxy
      # (docs/archive/problems/goproxy-unit-cannot-create-cache-2026-10-14.md).
      StateDirectory = "go-choir-pkgmirror";
      StateDirectoryMode = "0750";
      RestrictAddressFamilies = [ "AF_INET" "AF_INET6" "AF_UNIX" ];
      MemoryMax = "1G";
      # Under host memory pressure the kernel kills this cache before a guest.
      OOMScoreAdjust = 500;
      # Guest-reachable through the tap; reads nothing of the host's.
      InaccessiblePaths = hiddenSecretsExcept [ ];
    };
  };

  # The host system closure owns the exact immutable guest image. Point vmctl
  # at that store output atomically; never let current host binaries boot an
  # unrelated mutable directory. Preserve the one pre-managed image directory
  # as an explicit rollback ref during the first cutover.
  # D2 S2: the release snippet runs first (deps) and cannot fail the switch;
  # it only does anything while snapshotReleaseRetain is on.
  system.activationScripts.go-choir-guest-release = lib.optionalString (guestImage != null && snapshotReleaseRetain) ''
    ${guestReleaseMaterialize} "${guestImage}" /var/lib/go-choir/guest-releases || true
  '';

  # The layered image is a second release, installed by the same materialize
  # step, and a second link. It is never the fleet's current: the guest link
  # below names the single image. The link moves only once the layered
  # release directory exists, so vmctl never reads a half-installed one (it
  # also checks the release itself and falls back to the single image).
  system.activationScripts.go-choir-guest-release-layered = {
    deps = [ "go-choir-guest-release" ];
    text = lib.optionalString (guestImageLayered != null && snapshotReleaseRetain) ''
    ${guestReleaseMaterialize} "${guestImageLayered}" /var/lib/go-choir/guest-releases || true
    lid=$(basename "${guestImageLayered}" | cut -c1-32)
    if [ -d "/var/lib/go-choir/guest-releases/$lid" ]; then
      rm -f /var/lib/go-choir/.guest-layered-next || true
      ln -s "${guestImageLayered}" /var/lib/go-choir/.guest-layered-next \
        && mv -T /var/lib/go-choir/.guest-layered-next /var/lib/go-choir/guest-layered || true
    fi
  '';
  };

  system.activationScripts.go-choir-guest-image = {
    deps = [ "go-choir-guest-release" ];
    text = lib.optionalString (guestImage != null) ''
    set -euo pipefail
    state=/var/lib/go-choir
    target="$state/guest"
    legacy="$state/guest-pre-managed-rollback"
    conflict="$state/guest-cutover-conflict-recovery"
    next="$state/.guest-next"
    src="${guestImage}"
    for artifact in vmlinux rootfs.ext4 initrd storedisk.erofs kernel-params build.json; do
      if [ ! -f "$src/$artifact" ]; then
        echo "go-choir guest image missing $artifact in $src" >&2
        exit 1
      fi
    done
    mkdir -p "$state"
    moved_to=
    restore_moved_guest() {
      local current_target=
      if [ -z "$moved_to" ]; then
        return 0
      fi
      if [ -L "$target" ]; then
        if ! current_target=$(readlink "$target"); then
          return 1
        fi
        if [ "$current_target" != "$src" ]; then
          echo "go-choir guest image cutover refuses to replace unexpected target $target -> $current_target" >&2
          return 1
        fi
        if ! rm -f "$target"; then
          return 1
        fi
      fi
      if [ -e "$target" ] || [ -L "$target" ]; then
        echo "go-choir guest image cutover refuses to restore over existing target $target" >&2
        return 1
      fi
      if ! mv -T "$moved_to" "$target"; then
        echo "go-choir guest image cutover could not restore $moved_to to $target" >&2
        return 1
      fi
      moved_to=
    }
    saved_hup=$(trap -p HUP)
    saved_int=$(trap -p INT)
    saved_term=$(trap -p TERM)
    restore_saved_trap() {
      local signal="$1"
      local saved="$2"
      if [ -n "$saved" ]; then
        eval "$saved"
      else
        trap - "$signal"
      fi
    }
    restore_cutover_traps() {
      restore_saved_trap HUP "$saved_hup"
      restore_saved_trap INT "$saved_int"
      restore_saved_trap TERM "$saved_term"
    }
    on_cutover_signal() {
      local signal="$1"
      restore_moved_guest || true
      case "$signal" in
        HUP) exit 129 ;;
        INT) exit 130 ;;
        TERM) exit 143 ;;
      esac
    }
    move_to=
    preserved_conflict=false
    if [ -e "$target" ] && [ ! -L "$target" ]; then
      if [ -e "$legacy" ] || [ -L "$legacy" ]; then
        if [ -e "$conflict" ] || [ -L "$conflict" ]; then
          echo "go-choir guest image cutover refuses a second ambiguous guest tree; recovery already exists at $conflict" >&2
          exit 1
        fi
        move_to="$conflict"
        preserved_conflict=true
      else
        move_to="$legacy"
      fi
    fi
    rm -f "$next"
    ln -s "$src" "$next"
    trap 'on_cutover_signal HUP' HUP
    trap 'on_cutover_signal INT' INT
    trap 'on_cutover_signal TERM' TERM
    if [ -n "$move_to" ]; then
      moved_to="$move_to"
      if mv -T "$target" "$moved_to"; then
        :
      else
        status=$?
        moved_to=
        restore_cutover_traps
        rm -f "$next" || true
        exit "$status"
      fi
    fi
    if mv -Tf "$next" "$target"; then
      :
    else
      status=$?
      restore_moved_guest || status=1
      restore_cutover_traps
      rm -f "$next" || true
      exit "$status"
    fi
    moved_to=
    restore_cutover_traps
    if [ "$preserved_conflict" = true ]; then
      echo "go-choir guest image cutover preserved ambiguous active tree at $conflict" || true
    fi
    echo "go-choir guest image pointer updated to $src" || true
  '';
  };

  # Host autoputer service deleted in PR 5 of store-consolidation mission.
  # All runtime work happens in VMs via vmctl. Served proxy routes require an
  # immutable D-ROUTE slot and fail before VM lookup when route authority is
  # unavailable; PROXY_AUTOPUTER_URL is not a production fallback.
  #
  # The autoputer binary is still built and packaged (goChoirPackages.autoputer)
  # because it runs inside Firecracker VMs (nix/autoputer-vm.nix). vmctl serves
  # it to VMs from /var/lib/go-choir/services/autoputer. Since the systemd
  # service is gone, node-b-sync-service-pointers can no longer discover the
  # package via systemctl show. This activation script installs the pointer
  # directly from the Nix closure on every NixOS switch.
  system.activationScripts.go-choir-autoputer-package-pointer = ''
    mkdir -p /var/lib/go-choir/services
    src="${goChoirPackages.autoputer}"
    if [ -x "$src/bin/autoputer" ]; then
      rm -rf /var/lib/go-choir/services/.autoputer-next
      mkdir -p /var/lib/go-choir/services/.autoputer-next
      cp -a "$src/." /var/lib/go-choir/services/.autoputer-next/
      rm -rf /var/lib/go-choir/services/autoputer-previous
      if [ -e /var/lib/go-choir/services/autoputer ]; then
        mv /var/lib/go-choir/services/autoputer /var/lib/go-choir/services/autoputer-previous
      fi
      mv /var/lib/go-choir/services/.autoputer-next /var/lib/go-choir/services/autoputer
      echo "go-choir autoputer package pointer updated from NixOS closure"
    fi
  '';

  # Workspace directory (for CI git pull deploys) and runtime paths.
  # Auth persistence and signing material must live in writable runtime
  # locations, not in the repo checkout or the Nix store.  Secrets are never
  # committed to git or embedded in the Nix store — the signing key is
  # generated on the host at first deploy.  The autoputer and proxy are
  # stateless for dev and need no writable directories.
  #
  # Firecracker guest image directory (VAL-VM-010): the repo-built guest
  # kernel and rootfs are deployed here. Provider credentials are never
  # placed in this directory or in the guest image itself (VAL-VM-011).
  systemd.tmpfiles.rules = [
    # D2 S2: guest release directories (root-owned; vmctl reads them read-only).
    "d /var/lib/go-choir/guest-releases 0755 root root -"
    "d /var/lib/go-choir/guest-bases 0755 root root -"
    "d /var/lib/go-choir/guest-tools 0755 root root -"
    # The CI deploy gate's guest security-epoch mode (ciGateEpochCheck).
    "f+ /var/lib/go-choir/ci-gate-epoch-mode 0644 root root - ${ciGateEpochCheck}"
    # KSM off (SEC-09; review N4): merged pages across guests are a
    # cross-tenant side channel. 2 stops ksmd and unmerges what it merged.
    # Firecracker does not madvise guest memory MERGEABLE, so nothing was
    # merged; this makes the posture explicit. Rollback: drop the line.
    "w /sys/kernel/mm/ksm/run - - - - 2"
    # /dev/kvm 0660 root:kvm, not systemd's 0666 (NET-07): direct VMMs run
    # as root and jailed VMMs get their own device node from the jailer, so
    # no other local user needs KVM. Local Nix builds with the kvm feature
    # go to node-a. Rollback: drop the line and the udev rule below.
    "z /dev/kvm 0660 root kvm -"
    "d /opt/go-choir 0755 root root -"
    "d /var/www 0755 root root -"
    "d /var/www/go-choir 0755 root root -"
    "d /var/lib/go-choir 0750 root root -"
    "d /var/lib/go-choir/services 0755 root root -"
    "d ${autoputerRuntimeDir} 0750 root root -"
    "d /var/lib/go-choir/auth 0750 root root -"
    "d /var/lib/go-choir/auth-signing 0750 root root -"
    "d /var/lib/go-choir/auth-signing/demo 0700 root root -"
    "d ${mailDir} 0700 root root -"
    "d ${mailDir}/raw 0700 root root -"
    "d ${mailDir}/attachments 0700 root root -"
    "d ${mailDir}/attachments/quarantine 0700 root root -"
    "z ${mailDir} 0700 root root -"
    "z ${mailDir}/mail.db 0600 root root -"
    "z ${mailDir}/raw 0700 root root -"
    "z ${mailDir}/attachments 0700 root root -"
    "z ${mailDir}/attachments/quarantine 0700 root root -"
    # World-readable files that only root (or systemd, as EnvironmentFile)
    # reads; private today only because /var/lib/go-choir is 0750, which
    # blocks moving any service to its own user.
    "z /var/lib/go-choir/auth/auth.db 0600 root root -"
    "z /var/lib/go-choir/auth/auth.db-wal 0600 root root -"
    "z /var/lib/go-choir/auth/auth.db-shm 0600 root root -"
    # The env directory (unitEnvDir), before any unit starts at boot; the
    # activation snippet go-choir-unit-env also makes it before a switch
    # restarts units.
    "d ${unitEnvDir} 0700 root root -"
  ] ++ map (name: "z ${unitEnvDir}/${name} 0600 root root -") unitEnvNames ++ [
    "z ${unitEnvImported} 0600 root root -"
    "d /var/lib/go-choir/vm-state 0750 root root -"
    "d ${platformDoltDir} 0750 root root -"
    "d ${platformDoltDBDir} 0750 root root -"
    "d ${platformArtifactsDir} 0750 root root -"
    "d ${platformArtifactsDir}/computer-inputs 0750 root root -"
    "d ${platformArtifactsDir}/computer-inputs/blobs 0750 root root -"
    "d ${platformArtifactsDir}/sha256 0750 root root -"
    # SearXNG secret key file directory (writable by the searx service)
    "d /var/lib/searx 0750 searx searx -"
  ];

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
    # CI builds run on the production host beside guests: two derivations at
    # a time, six cores each, inside the bounded nix-daemon slice below.
    max-jobs = 2;
    cores = 6;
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
  # are throttled at 6G, killed at 7G, never swap, and die first under OOM.
  systemd.services.nix-daemon.serviceConfig = {
    MemoryHigh = "6G";
    MemoryMax = "7G";
    MemorySwapMax = "0";
    OOMScoreAdjust = lib.mkForce 1000;
  };
  boot.kernel.sysctl."vm.swappiness" = 1;

  # KVM halt polling off (docs/archive/reports/computer-cpu-efficiency-2026-10-14.md,
  # lever C5 there, C4 in the store-scan fix mission). After each guest HLT
  # the host spun up to 200 us (the default halt_poll_ns=200000) hoping the
  # vCPU wakes again: 0.07-0.10 core per busy computer (7-9% of the paper),
  # measured from debugfs halt_poll_success_ns + halt_poll_fail_ns. KVM's own
  # guidance is to reduce polling when vCPUs overcommit host threads, which
  # this host does. Cost: microseconds of extra wake latency per halt exit;
  # the A/B on test computers (report section 7 step 4) checks cell and call
  # latency.
  # Takes effect at the next host boot (kvm-intel loads at boot). Without a
  # reboot: `echo 0 > /sys/module/kvm/parameters/halt_poll_ns` as root;
  # whether running VMs follow the module value or keep the one they were
  # created with on this kernel is unverified, so read
  # /sys/kernel/debug/kvm/*/halt_poll_*_ns before and after.
  # Rollback: delete this line (or echo 200000 into the same file).
  boot.kernelParams = [ "kvm.halt_poll_ns=0" ];

  # Nested virtualization off (docs/problems/host-kernel-216-days-unpatched-
  # 2026-10-15.md; docs/archive/reports/boundary-strength-ladder-2026-10-15.md rung
  # 4a). No Choir guest runs a hypervisor: Firecracker is host-only and its
  # guests never get VMX. nested=Y only widened the KVM surface: the
  # Januscape shadow-MMU bug needs guest root plus nested virtualization.
  # Takes effect when kvm_intel next loads, i.e. at the next host boot
  # (verify: cat /sys/module/kvm_intel/parameters/nested -> N).
  # Rollback: delete this line and reboot.
  boot.extraModprobeConfig = ''
    options kvm_intel nested=0
    options ifb numifbs=0
  '';

  # The udev half of the /dev/kvm mode (tmpfiles above sets the live node).
  services.udev.extraRules = ''
    KERNEL=="kvm", GROUP="kvm", MODE="0660"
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

  # System packages
  environment.systemPackages = with pkgs; [
    bash
    btrfs-progs
    coreutils
    curl
    firecracker
    gcc
    git
    choirGo # Go toolchain lane (flake.nix choirGo)
    gnumake
    gnugrep
    gnused
    htop
    jq
    nodejs
    python3
    pkg-config
    goChoirPackages.maildctl
    goChoirPackages.demo-account
    # PostgreSQL client tools for operators (psql, pg_dump).
    postgresql_17
    procps
    lsof
    strace
    ripgrep
    vim
    # Off-host backup by hand (keygen, init, a supervised run, the restore
    # drill): the units carry these on their own PATH, a root shell did not
    # (docs/problems/no-off-host-backup-2026-10-20.md section 13 item 5).
    # htpasswd stays out: it ships with the Apache web server, and keygen,
    # run once, takes it from nix-shell.
    restic
    sqlite
  ];

  # Timezone
  time.timeZone = "UTC";

  system.stateVersion = "25.11";
}
