# The podcast worker as services: it polls the operator's feed list,
# transcribes the episodes that have no transcript with tstt (Parakeet
# TDT-CTC 110M, 8-bit, in tstt's own format; docs/reference/tstt.md), N episodes
# at once on one thread each, and posts the timed transcripts and
# clips to the platform through the operator routes
# (docs/design/podcast-clips-2026-11-15.md section 3.1).
#
# TWO PROCESSES, because one process must not hold both the operator API key
# and a native parser of untrusted audio (two reviews, 2026-12-06; the
# problem record is docs/problems/podcast-worker-decoders-share-the-key-2026-
# 12-06.md):
#
#   go-choir-podcast-worker  "feeds"   cmd/podcast-feeds. Go only: its import graph
#       has no os/exec (internal/podcastworker TestFeedsBinaryCannotStartADecoder),
#       so no decoder can be started by it. Holds the key (LoadCredential),
#       polls the feeds, downloads enclosures into the spool, posts results.
#       Network: tcp 80 and 443 and port 53, nothing else, and of this
#       machine's own addresses tcp 443 only (the fence below).
#   go-choir-podcast-decode  "decode"  cmd/podcast-decode. Runs ffmpeg and
#       tstt. A different fixed user, PrivateNetwork=yes (no network at
#       all), no credential, no access to the feeds unit's state, models
#       read-only. It takes jobs as files from the spool and writes transcript
#       JSON back as files, which the feeds side reads as untrusted input
#       (internal/podcastworker/spool.go: size cap, strict schema, no path,
#       an id the feeds side made up, late results swept).
#
# The spool is a fixed-size ext4 image (`spoolGiB`, default 8) mounted at
# /var/lib/go-choir-podcast-spool by go-choir-podcast-spool.service, so
# neither process, an exploited decoder included, can fill any other
# filesystem: when the image is full the feeds side backs off (ErrLowDisk),
# never the host's disk. Changing spoolGiB needs the image file removed (it is
# not resized). The feeds unit's own state (match state, fingerprint tracks,
# the in-flight marker) is small and is bounded by the worker's own pruning.
#
# AN IMPORTING GUEST MUST SET `spoolFloorGiB` (the default, 60, is Node B's: its database
# lives on /var/lib; a small service VM disk needs a lower floor or the spool is refused),
# `dnsAddresses` (the default, none, assumes public resolvers as on Node B; a tap host's
# resolver is private and must be listed), and may set `ownAddressTcpPorts` (the default,
# 443, assumes the site's name resolves to the machine's own address, as on Node B).
#
# WHERE IT IS IMPORTED. By a NixOS configuration that runs the worker: a service
# VM's guest configuration (station W3 of the service VM worker slice imports it
# unchanged) and nothing else. No host imports it: not Node B's and not Node A's
# (nix/node-b.nix does not name it), and a host that ran the worker would be a
# second worker to remove. Its three nix files stay excluded from the guest content
# digest (scripts/guest-content-digest, the classifier's host-only list): a change to
# them does not refresh any computer's guest; it reaches a service VM only through
# the service supervisor's own image path, never a computer's refresh.
# scripts/test-guest-digest-closure-eval.sh derives its excluded set from the digest
# script and fails when a computer's guest closure reads any of the names.
# What the importer must give: the `choirGo` module argument (the repo's Go; flake.nix
# passes it to its guest and service builders), a key
# file at `apiKeyFile`, loop mounts and nf_tables in the kernel, and the public internet
# on 80 and 443. Imported means on: no enable option. Later paragraphs say "Node B" where
# the module was first proved on that machine (2026-12-06) or where a number is its
# own (its resolvers, its Caddy); the module does not depend on that host.
#
# A full spool: the decode side keeps a 4 MiB reserve in work/ and frees it when
# a write fails for lack of space, so a result (an error one, flagged low_disk)
# can always be written; the feeds side maps it to a back-off at once. The decode
# side also writes a heartbeat; with none (the unit is not running) the feeds side downloads nothing and waits, instead of
# filling the spool and waiting out a three hour job timeout.
#
# THE KEY. The key carries today the scopes read:runtime and write:runtime
# (internal/proxy requiredAPIKeyScope: every route outside /api/precommit/,
# /api/base/ and /api/texture/ asks for those two by method). The proxy's
# authorizePlatformOperator lets such a key (not bound to a computer, of an
# account on the platform operator roster) reach the operator routes: the four
# podcast routes this worker uses, the capacity read, the operator status, the
# platform computers' acts and guest routes, and the take yank; and the same
# scopes open the account's generic /api/* runtime routes. No narrower scope
# exists; changing auth is a red change of its own and is not done here. After
# this split only the feeds process holds the key: a bug in Go's HTTP or XML
# handling, or in the reading of the decode side's JSON, would be the way to it.
#
# The models are fetched by go-choir-podcast-models.service (an unprivileged
# fixed user, hardened, a long-running loop that never fails the deploy) by
# SHA-256 from one tagged release of spelabs-ai/tstt into
# /var/lib/go-choir-podcast-models, and re-verified every 15 minutes (a damaged or
# deleted file is fetched again); decode can only read that directory, and
# verifies the hash before it starts, waiting at most an hour and saying so. The
# hash is that of the release asset v0.2.0/accurate.q8.tstt, computed on the
# downloaded file 2026-12-09 and equal to the release's own SHA256SUMS. The
# weights are NVIDIA's Parakeet-TDT-CTC-110M, CC-BY-4.0 (converted by the tstt
# project, MIT; the release carries NVIDIA's notice as MODELS-LICENSE.txt). The
# parakeet.cpp model and the Silero VAD of the earlier engine are removed from the
# directory when this unit runs.
#
# A DEPLOY MUST NEVER BE FAILED OR STALLED BY THESE UNITS. NixOS's switch-to-
# configuration starts a new unit with a start job and waits for it
# (switch-to-configuration-ng, main.rs: it tracks every job's result, whoever
# started it, and exits 4 when one ends "failed", "timeout" or "dependency";
# nixos-ci-deploy retries once and then exits, and no host rollback exists).
# So: the feeds and decode units are Type=simple with no ExecStartPre (the job
# is done when the process exists); a missing key file is a ConditionPathExists
# (skipped, not failed) with a path unit that starts the feeds unit when the
# file appears; the three units that prepare the environment (spool, fence,
# models) never end in failure: the spool and fence oneshots log what went
# wrong and exit 0, the models unit is a retry loop; and the feeds and decode
# processes refuse to run without what they need (the spool mounted, the fence
# loaded, the models verified), by exiting, which is not part of any job.
# Failures after the start restart every five minutes with no start limit.
#
# THE FENCE keeps the feeds process, which holds the key and talks to the
# public internet, from reaching anything local but the public edge. IPAddress-
# Deny names localhost, link-local, multicast, 0.0.0.0/8, ::/128, the RFC 1918
# and carrier-grade NAT ranges and fc00::/7 (systemd's keywords and generic
# ranges; no address of any host is written here). The machine's OWN public
# address is in none of them; it is the fence's: an nftables table
# `choir-podcast-worker` with an output chain, default-deny for the feeds
# user. Traffic to any address the machine owns leaves on `lo`; of it tcp
# `ownAddressTcpPorts` (443: the site's name resolves to the machine's own
# address on Node B, so the API path IS the machine's own port 443) and the
# resolvers in `dnsAddresses` (port 53) are accepted and the rest rejected.
# Traffic that leaves on another interface is accepted for tcp 80 and 443 and
# for port 53 (the resolvers are the machine's, unknown here: they are
# whatever /etc/resolv.conf names) and rejected otherwise. The fence is keyed
# on the user, not the cgroup: an nft cgroup match stores the id read at load
# time and a restart makes a new cgroup, so it would go stale; the uid does
# not change. It is a table of its own, beside the iptables-nft rules the host
# and vmctl keep (internal/vmmanager/hostfirewall.go only adds, lists and
# deletes in chains of its own); the module REFUSES a host whose nftables
# manager is on, because that manager flushes tables it does not own. Its
# absence is detected, not assumed: the fence oneshot writes a flag file only
# when the table loaded, the feeds process will not start without it and is BoundTo the fence
# and the spool (a stop or restart of either stops it), and a timer checks the
# table every 5 s and stops the feeds unit when it is gone (the second line).
# Resolver: the worker is a pure-Go build and reads /etc/resolv.conf itself;
# a resolver on loopback or a private range must be listed in `dnsAddresses`
# (IPAddressAllow, by address and not by port, and the fence accepts only port
# 53 to it). Node B's resolvers are public addresses (checked by the lead).
# The feeds unit's address families are exactly AF_INET and AF_INET6 (no AF_UNIX); the
# evaluation test pins that (Q1). `dnsAddresses` lists a loopback or private resolver.
#
# Every local listener on tcp 443 is reachable by the feeds user (the fence
# accepts 443 on every address the machine owns); no other local 443 listener is
# assumed to exist than the public edge (Caddy on Node B). The import-graph test
# (TestFeedsBinaryCannotStartADecoder) proves only that the feeds BINARY, as
# built, has no code path that starts a process and no decoder hook installed;
# it is not a boundary against an RCE in that process, which can use raw
# syscalls. The boundaries are the user, the namespace, the network and the
# modes below, each enforced by systemd or the filesystem for the life of the
# process.
#
# Residuals, stated plainly: the key's scope is broad (above); an RCE in the
# feeds process (Go HTTP or XML, or the decode JSON) yields it; the decode
# unit can write anything within the spool (bounded) and read what the group
# can; MemoryDenyWriteExecute is on for both (tstt maps its model read-only and makes no code).
#
# N JOBS AT ONCE. `jobs` episodes are in flight on each side, each tstt on one thread
# (docs/reference/tstt.md: one thread is the efficient point, four threads give 3.2 times the
# speed for 4 times the CPU, so several episodes beat several threads on one). The jobs
# share the decode user; each has its own mode 0700 work directory in the spool, which keeps
# one job's code path from naming another's files and claims no more. The decode unit's
# memory limits are computed from `jobs` (below).
#
# Rollback: remove the import from the importer's configuration. The spool image and
# /var/lib/go-choir-podcast-worker (match state, tracks), and the models, are
# left in place.
{ config, lib, pkgs, choirGo, ... }:
let
  cfg = config.choirPodcastWorker;
  built = import ./podcast-worker-packages.nix { inherit pkgs choirGo; repoRoot = ../.; };

  feedsName = "go-choir-podcast-worker";
  decodeName = "go-choir-podcast-decode";
  spoolGroup = "go-choir-podcast-spool";
  stateDir = "/var/lib/${feedsName}";
  spoolDir = "/var/lib/go-choir-podcast-spool";
  spoolImage = "/var/lib/go-choir-podcast-spool.img";
  modelDir = "/var/lib/go-choir-podcast-models";
  fenceName = "${feedsName}-fence";
  fenceTable = "choir-podcast-worker";
  fenceFlag = "/run/go-choir-podcast-fence.ok";

  hub = "https://github.com/spelabs-ai/tstt/releases/download/v0.2.0";
  models = [
    {
      file = "accurate.q8.tstt";
      sha256 = "2a817b96d9c9e134d413fbab0d6815bc95dd320a9bafb75f8d03434f04bfbc70"; # 116518407 bytes
    }
  ];
  # the earlier engine's files, removed by the models unit
  retiredModels = [ "tdt_ctc-110m-q8_0.gguf" "silero-vad-f16.gguf" ];
  # The decode unit's memory, from `jobs`: a base for the process and ffmpeg's
  # buffers, and per job the tstt call (0.25 to 0.35 GB measured, 30 minute
  # pieces) and an ffmpeg decode. MemoryMax is MemoryHigh plus a margin.
  decodeHighMiB = 300 + 450 * cfg.jobs;
  decodeMaxMiB = decodeHighMiB + 350;
  verifyModels = ''
    ${lib.concatMapStrings (m: ''
      [ -f ${modelDir}/${m.file} ] && [ "$(sha256sum ${modelDir}/${m.file} | cut -d' ' -f1)" = ${m.sha256} ] || return 1
    '') models}
    return 0
  '';

  # ---- the fence (feeds user only)
  isV6 = a: lib.hasInfix ":" a;
  dnsRules = lib.concatMapStrings (a: ''
    meta skuid "${feedsName}" oifname "lo" ${if isV6 a then "ip6" else "ip"} daddr ${a} meta l4proto { tcp, udp } th dport 53 accept
  '') cfg.dnsAddresses;
  # An empty port list renders no accept line: `tcp dport {  }` is a syntax error
  # to nft, the whole ruleset would not load, and feeds would never start. With
  # none, every lo packet of the feeds user is rejected (the resolvers above stay).
  ownRule = lib.optionalString (cfg.ownAddressTcpPorts != [ ])
    "meta skuid \"${feedsName}\" oifname \"lo\" tcp dport { ${lib.concatMapStringsSep ", " toString cfg.ownAddressTcpPorts} } accept\n    ";
  # One atomic transaction: declare, delete, define (idempotent, and a stale
  # table of an earlier start is replaced).
  fenceText = ''
    table inet ${fenceTable}
    delete table inet ${fenceTable}
    table inet ${fenceTable} {
      chain output {
        type filter hook output priority filter; policy accept;
        ${dnsRules}
        ${ownRule}meta skuid "${feedsName}" oifname "lo" reject
        meta skuid "${feedsName}" tcp dport { 80, 443 } accept
        meta skuid "${feedsName}" meta l4proto { tcp, udp } th dport 53 accept
        meta skuid "${feedsName}" reject
      }
    }
  '';
  fenceRules = pkgs.writeText "${fenceName}.nft" fenceText;

  deniedRanges = [
    "localhost" "link-local" "multicast"
    "0.0.0.0/8" "::/128"
    "10.0.0.0/8" "172.16.0.0/12" "192.168.0.0/16" "100.64.0.0/10" "fc00::/7"
  ];

  tmpfsCaps = [ "/tmp:size=64M,mode=1777,nosuid,nodev,noexec" "/var/tmp:size=64M,mode=1777,nosuid,nodev,noexec" ];

  # Hardening common to the two processes; each adds its own.
  commonSandbox = {
    Type = "simple";
    ProtectSystem = "strict";
    ProtectHome = true;
    # /tmp and /var/tmp are capped tmpfs mounts, not PrivateTmp (a private
    # directory on the host's disk, unbounded): scratch is in the spool's work
    # directory, and these only need to exist.
    TemporaryFileSystem = tmpfsCaps;
    PrivateDevices = true;
    # No shared /dev/shm or SysV IPC with the host's other units (PrivateDevices
    # alone leaves the host's /dev/shm, a tmpfs of up to half the RAM, in place).
    PrivateIPC = true;
    # a unit that is over its memory limit is killed, not pushed into the host's swap
    MemorySwapMax = "0";
    NoNewPrivileges = true;
    ProtectKernelModules = true;
    ProtectKernelTunables = true;
    ProtectKernelLogs = true;
    ProtectControlGroups = true;
    ProtectClock = true;
    ProtectHostname = true;
    ProtectProc = "invisible";
    LockPersonality = true;
    # the decoders ran normally under it (parakeet-cli on Node B, 2026-12-06; tstt
    # maps the model read-only and generates no code).
    MemoryDenyWriteExecute = true;
    RestrictNamespaces = true;
    RestrictRealtime = true;
    RestrictSUIDSGID = true;
    RemoveIPC = true;
    # files are group-readable at most (the spool's two users share by group);
    # who may write where is the spool's directory modes, not this umask
    UMask = "0027";
    CapabilityBoundingSet = "";
    AmbientCapabilities = "";
    SystemCallArchitectures = "native";
    SystemCallFilter = [ "@system-service" "~@privileged" "~@mount" "~@debug" ];
    SystemCallErrorNumber = "EPERM";
    Restart = "on-failure";
    RestartSec = 300;
    RestartPreventExitStatus = 78;
    TimeoutStopSec = 30;
    # Manners: the lowest weight on every axis, so guests and the host's
    # services win (not a limit on model calls: the worker makes none).
    Nice = 19;
    IOSchedulingClass = "idle";
    CPUWeight = 1;
    IOWeight = 1;
    OOMScoreAdjust = 500;
    LimitFSIZE = "1G";
    TasksMax = 512;
    # Reads nothing of the host's secrets.
    InaccessiblePaths = [ "-/var/lib/go-choir/secrets" "-/var/lib/go-choir/unit-env" ];
  };

  # ---- the feeds process
  waitSpool = ''
    mountpoint -q ${spoolDir} || { echo "podcast worker: the spool ${spoolDir} is not mounted (go-choir-podcast-spool.service); not starting" >&2; exit 1; }
  '';
  feedsArgs = [
    "--server" cfg.server
    "--api-key-file" "\"$CREDENTIALS_DIRECTORY/podcast-api-key\""
    "--feeds" "${cfg.feedsFile}"
    "--spool-dir" spoolDir
    "--state-dir" stateDir
    "--jobs" (toString cfg.jobs)
  ]
  ++ lib.optionals (cfg.maxEpisodes != null) [ "--max-episodes" (toString cfg.maxEpisodes) ]
  ++ lib.optionals (cfg.workerId != "") [ "--worker-id" cfg.workerId ]
  ++ lib.optionals (!cfg.enableIntake) [ "--no-intake" ]
  ++ lib.optionals cfg.localTracksOnly [ "--local-tracks-only" ]
  ++ lib.optionals (!cfg.enableRepair) [ "--no-repair" ];
  quoteArg = a: if lib.hasPrefix "\"" a then a else lib.escapeShellArg a;
  feedsScript = pkgs.writeShellScript "${feedsName}-start" ''
    set -euo pipefail
    export PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.util-linux ]}
    ${waitSpool}
    [ -f ${fenceFlag} ] || { echo "podcast worker: the fence is not loaded (${fenceName}.service); not starting" >&2; exit 1; }
    exec ${built.worker}/bin/podcast-feeds ${lib.concatMapStringsSep " " quoteArg feedsArgs}
  '';

  # ---- the decode process
  decodeScript = pkgs.writeShellScript "${decodeName}-start" ''
    set -euo pipefail
    export PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.gnugrep pkgs.util-linux ]}
    ${waitSpool}
    verify() {
      ${verifyModels}
    }
    # Bounded and visible: waits up to an hour for the models (the models unit
    # fetches and re-verifies them), saying so every five minutes, then exits 1
    # (the unit shows the failure and restarts in five minutes).
    waited=0
    until verify; do
      [ $((waited % 300)) -eq 0 ] && echo "podcast decode: waiting for the models in ${modelDir} (go-choir-podcast-models.service), $waited s so far" >&2
      if [ "$waited" -ge 3600 ]; then
        echo "podcast decode: the models are still not verified after an hour; exiting (restart in five minutes)" >&2
        exit 1
      fi
      sleep 10; waited=$((waited + 10))
    done
    exec ${built.worker}/bin/podcast-decode \
      --spool-dir ${spoolDir} \
      --ffmpeg ${pkgs.ffmpeg-headless}/bin/ffmpeg \
      --tstt ${built.tstt}/bin/tstt \
      --model ${modelDir}/accurate.q8.tstt \
      --jobs ${toString cfg.jobs}
  '';

  # ---- the environment units (never fail the switch)
  spoolUpText = ''
    set -euo pipefail
    export PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.util-linux pkgs.e2fsprogs ]}
    mkdir -p ${spoolDir}
    if mountpoint -q ${spoolDir}; then exit 0; fi
    # a failed or interrupted creation never strands a half-made image
    trap 'rm -f ${spoolImage}.new' EXIT
    if [ ! -f ${spoolImage} ]; then
      # Preallocated, never sparse, so the spool's bound is reserved once and its
      # writes can never take the host's disk to ENOSPC; and refused when the
      # backing filesystem would be left under the floor (in MiB, so that a
      # rounding up cannot let 67.1 GiB pass a 68 GiB check).
      avail=$(df --output=avail -B1M /var/lib | tail -n 1 | tr -d ' ')
      if [ "$avail" -lt $(( (${toString cfg.spoolGiB} + ${toString cfg.spoolFloorGiB}) * 1024 )) ]; then
        echo "podcast spool: ${toString cfg.spoolGiB} GiB would leave the backing filesystem under its floor of ${toString cfg.spoolFloorGiB} GiB ($avail MiB free); not created" >&2
        exit 1
      fi
      # no copy-on-write under a loop image on btrfs (best effort: not every filesystem has it)
      : > ${spoolImage}.new
      chattr +C ${spoolImage}.new 2>/dev/null || true
      fallocate -l ${toString cfg.spoolGiB}G ${spoolImage}.new
      mkfs.ext4 -q -F -m 0 -L podcast-spool ${spoolImage}.new
      mv ${spoolImage}.new ${spoolImage}
    fi
    chmod 0600 ${spoolImage}
    mount -o loop,nodev,nosuid,noexec ${spoolImage} ${spoolDir}
    # in/ is the feeds user's (decode reads, cannot create, rename or delete there);
    # out/ and work/ are decode's (feeds reads out/, cannot write it, never sees work/).
    chown root:${spoolGroup} ${spoolDir}
    chmod 2750 ${spoolDir}
    mkdir -p ${spoolDir}/in ${spoolDir}/out ${spoolDir}/work
    chown ${feedsName}:${spoolGroup} ${spoolDir}/in
    chmod 2750 ${spoolDir}/in
    chown ${decodeName}:${spoolGroup} ${spoolDir}/out
    chmod 2750 ${spoolDir}/out
    chown ${decodeName}:${spoolGroup} ${spoolDir}/work
    chmod 2700 ${spoolDir}/work
  '';
  spoolUp = pkgs.writeShellScript "go-choir-podcast-spool-mount" spoolUpText;
  # Best effort and loud: a failure here must not fail the deploy's switch; the
  # feeds and decode processes refuse to start without a mounted spool.
  spoolScript = pkgs.writeShellScript "go-choir-podcast-spool-up" ''
    if ! ${spoolUp}; then
      echo "podcast spool: could not set up ${spoolDir} from ${spoolImage}; the podcast worker will not start" >&2
    fi
    exit 0
  '';
  fenceScript = pkgs.writeShellScript "${fenceName}-up" ''
    export PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.nftables ]}
    rm -f ${fenceFlag}
    if nft -f ${fenceRules}; then
      touch ${fenceFlag}
    else
      echo "podcast worker fence: the ruleset did not load; the feeds unit will not start" >&2
    fi
    exit 0
  '';
  # The second line, not the first: the manager's BindsTo/PartOf is the boundary.
  # This catches what the manager cannot see (the table flushed by hand while the
  # fence unit still reads "active"), every 5 s with 1 s accuracy, so the gap is
  # a few seconds; and it heals a transient failure of the spool or fence oneshot
  # (they end "active (exited)" even when they failed, so a retry has to be asked
  # for) once a minute, then starts feeds if it is inactive.
  fenceWatch = pkgs.writeShellScript "${fenceName}-watch" ''
    export PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.nftables pkgs.util-linux config.systemd.package ]}
    if systemctl is-active --quiet ${feedsName}.service; then
      if ! nft list table inet ${fenceTable} >/dev/null 2>&1; then
        echo "podcast worker fence: table ${fenceTable} is gone while ${feedsName} runs; stopping it" >&2
        rm -f ${fenceFlag}
        systemctl stop ${feedsName}.service
      fi
    fi
    if [ -e ${cfg.apiKeyFile} ]; then
      stamp=/run/go-choir-podcast-heal
      now=$(date +%s)
      last=$(stat -c %Y "$stamp" 2>/dev/null || echo 0)
      if [ $((now - last)) -ge 60 ]; then
        touch "$stamp"
        mountpoint -q ${spoolDir} || { echo "podcast worker: the spool is not mounted; retrying it" >&2; systemctl restart go-choir-podcast-spool.service; }
        { [ -f ${fenceFlag} ] && nft list table inet ${fenceTable} >/dev/null 2>&1; } || { echo "podcast worker: the fence is not loaded; retrying it" >&2; systemctl restart ${fenceName}.service; }
        if [ "$(systemctl is-active ${feedsName}.service)" = inactive ] && [ -f ${fenceFlag} ] && mountpoint -q ${spoolDir}; then
          systemctl start ${feedsName}.service
        fi
      fi
    fi
    exit 0
  '';
  modelsScript = pkgs.writeShellScript "go-choir-podcast-models-fetch" ''
    export PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.curl ]}
    trap 'rm -f ${modelDir}/*.part' EXIT
    trap 'exit 143' TERM INT
    mkdir -p ${modelDir}
    rm -f ${lib.concatMapStringsSep " " (f: "${modelDir}/${f}") retiredModels}
    verify() {
      ${verifyModels}
    }
    while true; do
    while ! verify; do
      ${lib.concatMapStrings (m: ''
        f=${modelDir}/${m.file}
        if ! { [ -f "$f" ] && [ "$(sha256sum "$f" | cut -d' ' -f1)" = ${m.sha256} ]; }; then
          rm -f "$f" "$f.part"
          echo "podcast models: fetching ${m.file}"
          if curl --fail --location --silent --show-error --retry 5 --retry-delay 10 \
              --connect-timeout 30 --speed-limit 10240 --speed-time 60 --max-time 3600 \
              --output "$f.part" ${lib.escapeShellArg "${hub}/${m.file}"}; then
            got="$(sha256sum "$f.part" | cut -d' ' -f1)"
            if [ "$got" = ${m.sha256} ]; then
              mv "$f.part" "$f"
              echo "podcast models: ${m.file} verified"
            else
              echo "podcast models: sha256 mismatch for ${m.file} (got $got), file removed" >&2
              rm -f "$f.part"
            fi
          else
            echo "podcast models: fetching ${m.file} failed; will try again" >&2
            rm -f "$f.part"
          fi
        fi
      '') models}
      verify || sleep 300
    done
    # re-verified every 15 minutes: a damaged or deleted file is fetched again
    sleep 900
    done
  '';
in
{
  options.choirPodcastWorker = {
    server = lib.mkOption {
      type = lib.types.str;
      default = "https://choir.news";
      description = "The platform's public site (the operator routes are under /api/platform/operator/podcasts/). The key is never sent over cleartext to a non-local host.";
    };
    apiKeyFile = lib.mkOption {
      type = lib.types.str;
      example = "/var/lib/go-choir/secrets/podcast-worker-api-key";
      description = ''
        Absolute path of the operator API key file, placed by the host's owner and never in the store. No default: the importer names it. Read by systemd (LoadCredential, as root, before the sandbox) and held by the FEEDS process only; the decode process has no access to it. The key is read once at start and trimmed of surrounding whitespace (a trailing newline or CRLF is fine); an empty file is refused with a clear error and the unit restarts in five minutes (internal/podcastworker TestD17). While the file is absent the unit is skipped, not failed, and starts when the file appears.
        The key's scopes today are read:runtime and write:runtime, which the proxy accepts on the operator routes (the four podcast routes, the capacity read, the operator status, the platform computers' acts and guest routes, the take yank) and on the account's generic /api/* runtime routes; no narrower scope exists (docs/problems/podcast-worker-decoders-share-the-key-2026-12-06.md).
      '';
    };
    jobs = lib.mkOption {
      type = lib.types.ints.between 1 8;
      default = 2;
      description = "Episodes decoded at once, on both sides (feeds --jobs, decode --jobs). Each runs tstt on ONE thread. Keep it under the machine's vCPUs by at least one (ffmpeg, the feeds process and the system need one); the decode unit's MemoryHigh is 300 MiB plus 450 MiB a job. Node A's podcast-worker sets 7 jobs on 8 vCPUs / 6144 MiB (decode 3450 high / 3800 max, feeds 1024 max, 4824 max inside 6144 MiB); Node B's podcast-worker-b sets 5 jobs on 6 vCPUs / 4608 MiB (decode 2550 high / 2900 max, feeds 1024 max, 3924 max inside 4608 MiB); the default 2 is for a smaller host. Docs: docs/reference/tstt.md.";
    };
    spoolGiB = lib.mkOption {
      type = lib.types.ints.positive;
      default = 8;
      description = "Size of the spool, a sparse ext4 image mounted at /var/lib/go-choir-podcast-spool: the most that the two processes can write together outside their own state. An episode needs up to 0.6 GiB of audio and a few hundred MB of decoded audio at a time. The image is made once and not resized (remove it to change the size).";
    };
    spoolFloorGiB = lib.mkOption {
      type = lib.types.ints.unsigned;
      default = 60;
      description = "The spool image is created only if /var/lib would keep at least this many GiB free after the preallocation (Node B's database lives there; the default is the worker's old min-free floor).";
    };
    dnsAddresses = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      example = [ "127.0.0.53/32" ];
      description = "Resolver addresses on loopback or a private range that the feeds unit may reach (IPAddressAllow, by address and not by port; the fence accepts only port 53 to them). Public resolvers need none.";
    };
    ownAddressTcpPorts = lib.mkOption {
      type = lib.types.listOf lib.types.port;
      default = [ 443 ];
      description = "The tcp ports of this machine's OWN addresses that the feeds unit may reach (the fence). 443 because the site's name resolves to the machine's own public address on the host that serves it; every other port of every local address is refused.";
    };
    spoolScript = lib.mkOption {
      type = lib.types.str;
      readOnly = true;
      internal = true;
      default = spoolUpText;
      description = "The text of the script that makes and mounts the spool (read by the evaluation test).";
    };
    fenceRules = lib.mkOption {
      type = lib.types.str;
      readOnly = true;
      internal = true;
      default = fenceText;
      description = "The text of the fence's nftables table (read by the evaluation test).";
    };
    feedsFile = lib.mkOption {
      type = lib.types.path;
      default = ../config/podcast-feeds.json;
      description = "The operator's feed list; the default is the repository's, in the store (not secret).";
    };
    workerId = lib.mkOption {
      type = lib.types.str;
      default = "";
      description = "Optional worker identity prefix (--worker-id) for server-side multi-worker episode leases. Empty omits the flag.";
    };
    maxEpisodes = lib.mkOption {
      type = lib.types.nullOr lib.types.ints.positive;
      default = null;
      description = "Optional --max-episodes override for pending-episode polling. Null keeps podcast-feeds's built-in default.";
    };
    enableIntake = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = "Whether this worker polls RSS feeds. Secondary workers set false (--no-intake) so only the primary polls the 500-feed catalog.";
    };
    localTracksOnly = lib.mkOption {
      type = lib.types.bool;
      default = false;
      description = "When true (--local-tracks-only), match clips only for episodes whose fingerprint tracks are stored locally on this worker.";
    };
    enableRepair = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = "Whether this worker runs the fingerprint repair pass. Secondary workers set false (--no-repair) so only the primary repairs.";
    };
    homeProxyPort = lib.mkOption {
      type = lib.types.nullOr lib.types.port;
      default = null;
      description = "Optional loopback TCP port inside a home-hosted service VM (e.g. podcast-worker-b on Node B) where a zero-credential systemd-socket-proxyd forwards 127.0.0.1:<port> to the tap gateway's port 8082 (home proxy), because CHOIR-GUEST-EGRESS drops hairpins to the home host's public IP by design (SEC-03). Null omits the proxy units.";
    };
  };

  config = {
    assertions = [
      {
        assertion = lib.hasPrefix "/" cfg.apiKeyFile && !(lib.hasPrefix "/nix/store/" cfg.apiKeyFile);
        message = "choirPodcastWorker.apiKeyFile must be an absolute path outside the Nix store (the key is a host-placed file, never in the store)";
      }
      {
        assertion = !config.networking.nftables.enable;
        message = "choirPodcastWorker: the fence is a table of its own, and the host's nftables manager (networking.nftables.enable) flushes tables it does not own, which would drop the fence while the unit runs; declare the fence through that manager before enabling it here";
      }
      {
        assertion = cfg.homeProxyPort == null || builtins.elem cfg.homeProxyPort cfg.ownAddressTcpPorts;
        message = "choirPodcastWorker: homeProxyPort must be listed in ownAddressTcpPorts so the feeds nftables fence admits the loopback forwarder";
      }
    ];

    # Fixed users, not DynamicUser: the fence is keyed on the feeds user (a
    # cgroup match goes stale at the first restart), and the two share the
    # spool through a group, not an identity.
    users.users.${feedsName} = {
      isSystemUser = true;
      group = feedsName;
      extraGroups = [ spoolGroup ];
      description = "go-choir podcast worker, feeds (holds the operator key)";
    };
    users.users.${decodeName} = {
      isSystemUser = true;
      group = decodeName;
      extraGroups = [ spoolGroup ];
      description = "go-choir podcast worker, decode (ffmpeg and tstt; no key, no network)";
    };
    users.users.go-choir-podcast-models = {
      isSystemUser = true;
      group = "go-choir-podcast-models";
      description = "go-choir podcast worker, model fetcher (owns a directory decode can only read)";
    };
    users.groups.go-choir-podcast-models = { };
    users.groups.${feedsName} = { };
    users.groups.${decodeName} = { };
    users.groups.${spoolGroup} = { };

    systemd.services.go-choir-podcast-spool = {
      description = "go-choir podcast worker spool: a fixed-size image mounted for the two processes";
      before = [ "${feedsName}.service" "${decodeName}.service" ];
      path = [ pkgs.util-linux ];
      serviceConfig = {
        Type = "oneshot";
        RemainAfterExit = true;
        TimeoutStartSec = 120;
        ExecStart = spoolScript;
        # a stop unmounts; a spool in use stays (the processes stop first)
        ExecStop = "-${pkgs.util-linux}/bin/umount ${spoolDir}";
      };
    };

    systemd.services.${fenceName} = {
      description = "go-choir podcast worker fence: the feeds user reaches tcp 443 of the machine's own addresses and nothing else local";
      before = [ "${feedsName}.service" ];
      serviceConfig = {
        Type = "oneshot";
        RemainAfterExit = true;
        TimeoutStartSec = 30;
        ExecStart = fenceScript;
        ExecStop = [ "-${pkgs.coreutils}/bin/rm -f ${fenceFlag}" "-${pkgs.nftables}/bin/nft delete table inet ${fenceTable}" ];
      };
    };
    systemd.services."${fenceName}-watch" = {
      description = "go-choir podcast worker fence: stop feeds if the table is gone, and heal a failed spool or fence setup";
      serviceConfig = {
        Type = "oneshot";
        ExecStart = fenceWatch;
      };
    };
    systemd.timers."${fenceName}-watch" = {
      wantedBy = [ "timers.target" ];
      timerConfig = {
        OnBootSec = "10s";
        OnUnitActiveSec = "5s";
        AccuracySec = "1s";
      };
    };

    systemd.services.go-choir-podcast-models = {
      description = "go-choir podcast worker models: fetched by SHA-256 from one tagged release";
      wantedBy = [ "multi-user.target" ];
      after = [ "network-online.target" ];
      wants = [ "network-online.target" ];
      # Never gives up, never fails a start job: the script retries.
      startLimitIntervalSec = 0;
      serviceConfig = {
        Type = "simple";
        RemainAfterExit = true;
        ExecStart = modelsScript;
        User = "go-choir-podcast-models";
        Group = "go-choir-podcast-models";
        StateDirectory = "go-choir-podcast-models";
        StateDirectoryMode = "0755";
        UMask = "0022";
        Restart = "on-failure";
        RestartSec = 300;
        Nice = 19;
        IOSchedulingClass = "idle";
        CPUWeight = 1;
        IOWeight = 1;
        ProtectSystem = "strict";
        ProtectHome = true;
        TemporaryFileSystem = tmpfsCaps;
        PrivateDevices = true;
        PrivateIPC = true;
        NoNewPrivileges = true;
        ProtectKernelModules = true;
        ProtectKernelTunables = true;
        ProtectControlGroups = true;
        CapabilityBoundingSet = "";
        RestrictAddressFamilies = [ "AF_INET" "AF_INET6" ];
        RestrictNamespaces = true;
        LockPersonality = true;
        MemoryDenyWriteExecute = true;
        SystemCallFilter = [ "@system-service" "~@privileged" "~@mount" ];
        IPAddressDeny = deniedRanges;
        IPAddressAllow = cfg.dnsAddresses;
        InaccessiblePaths = [ "-/var/lib/go-choir/secrets" "-/var/lib/go-choir/unit-env" ];
      };
    };

    systemd.sockets = lib.mkIf (cfg.homeProxyPort != null) {
      go-choir-podcast-api-proxy = {
        description = "go-choir podcast worker home API loopback proxy socket";
        wantedBy = [ "sockets.target" ];
        socketConfig = {
          ListenStream = "127.0.0.1:${toString cfg.homeProxyPort}";
          BindIPv6Only = "both";
        };
      };
    };

    systemd.services.go-choir-podcast-api-proxy = lib.mkIf (cfg.homeProxyPort != null) {
      description = "go-choir podcast worker home API loopback forwarder (zero credentials; reaches tap gateway :8082 only)";
      requires = [ "go-choir-podcast-api-proxy.socket" ];
      after = [ "network-online.target" "go-choir-podcast-api-proxy.socket" ];
      wants = [ "network-online.target" ];
      serviceConfig = {
        Type = "simple";
        DynamicUser = true;
        ExecStart = pkgs.writeShellScript "go-choir-podcast-api-proxy-start" ''
          set -euo pipefail
          gw=$(${pkgs.iproute2}/bin/ip -4 -o route show default | ${pkgs.gawk}/bin/awk '{for (i=1;i<=NF;i++) if ($i=="via") {print $(i+1); exit}}')
          [ -n "$gw" ] || { echo "podcast api proxy: no default gateway found" >&2; exit 1; }
          exec ${config.systemd.package}/lib/systemd/systemd-socket-proxyd --exit-idle-time=infinity "$gw:8082"
        '';
        ProtectSystem = "strict";
        ProtectHome = true;
        TemporaryFileSystem = tmpfsCaps;
        PrivateDevices = true;
        PrivateIPC = true;
        NoNewPrivileges = true;
        ProtectKernelModules = true;
        ProtectKernelTunables = true;
        ProtectKernelLogs = true;
        ProtectControlGroups = true;
        ProtectClock = true;
        ProtectHostname = true;
        ProtectProc = "invisible";
        LockPersonality = true;
        MemoryDenyWriteExecute = true;
        RestrictNamespaces = true;
        RestrictRealtime = true;
        RestrictSUIDSGID = true;
        RemoveIPC = true;
        CapabilityBoundingSet = "";
        AmbientCapabilities = "";
        SystemCallArchitectures = "native";
        SystemCallFilter = [ "@system-service" "~@privileged" "~@mount" "~@debug" ];
        SystemCallErrorNumber = "EPERM";
        RestrictAddressFamilies = [ "AF_INET" ];
        IPAddressDeny = [ "any" ];
        IPAddressAllow = [ "127.0.0.1/32" "10.0.0.0/8" ];
        InaccessiblePaths = [ "-/run/choir-secrets" "-${stateDir}" "-${spoolDir}" "-/var/lib/go-choir/secrets" "-/var/lib/go-choir/unit-env" ];
        MemoryMax = "64M";
        MemorySwapMax = "0";
      };
    };

    # ---- feeds: holds the key, talks to the public internet, starts no decoder
    systemd.services.${feedsName} = {
      description = "go-choir podcast worker, feeds: polls the feeds, downloads, posts transcripts (holds the operator key; starts no decoder)";
      wantedBy = [ "multi-user.target" ];
      after = [ "network-online.target" "go-choir-podcast-spool.service" "${fenceName}.service" ]
        ++ lib.optional (cfg.homeProxyPort != null) "go-choir-podcast-api-proxy.socket";
      wants = [ "network-online.target" ]
        ++ lib.optional (cfg.homeProxyPort != null) "go-choir-podcast-api-proxy.socket";
      # A boundary the manager enforces, not a check made once at start: if the
      # fence or the spool is stopped or restarted (a deploy, a hand, the watch)
      # this process is stopped or restarted with it, so it never runs unfenced
      # or on the host's disk. Both oneshots exit 0 on failure, so a failed
      # setup cannot fail a start job (and so a deploy); it leaves no flag and
      # no mount, and the start script refuses.
      bindsTo = [ "go-choir-podcast-spool.service" "${fenceName}.service" ];
      partOf = [ "go-choir-podcast-spool.service" "${fenceName}.service" ];
      # Skipped, not failed, until the owner places the key (see the header).
      unitConfig.ConditionPathExists = cfg.apiKeyFile;
      # Never gives up: a start limit would leave the unit failed after a long outage.
      startLimitIntervalSec = 0;
      serviceConfig = commonSandbox // {
        User = feedsName;
        Group = feedsName;
        SupplementaryGroups = [ spoolGroup ];
        StateDirectory = feedsName;
        StateDirectoryMode = "0700";
        WorkingDirectory = stateDir;
        ReadWritePaths = [ "-${spoolDir}" ];
        LoadCredential = "podcast-api-key:${cfg.apiKeyFile}";
        ExecStart = feedsScript;
        MemoryHigh = "800M";
        MemoryMax = "1G";
        ProcSubset = "pid";
        # Exactly these two families (pinned by the evaluation test, Q1).
        RestrictAddressFamilies = [ "AF_INET" "AF_INET6" ];
        # No reach to anything local; only the resolver (dnsAddresses) and, on
        # a home-hosted worker, the loopback homeProxyPort (further pinned to
        # that single TCP port by the nftables fence) are let back in.
        IPAddressDeny = deniedRanges;
        IPAddressAllow = cfg.dnsAddresses ++ lib.optional (cfg.homeProxyPort != null) "127.0.0.1/32";
      };
    };

    # Starts the feeds unit when the key file appears (and at boot when it is
    # there); the unit itself is skipped while it is absent.
    systemd.paths.${feedsName} = {
      description = "go-choir podcast worker: the operator key file";
      wantedBy = [ "multi-user.target" ];
      pathConfig.PathExists = cfg.apiKeyFile;
    };

    # ---- decode: runs the native decoders over untrusted audio; no key, no network
    systemd.services.${decodeName} = {
      description = "go-choir podcast worker, decode: ffmpeg and tstt over downloaded audio (no key, no network)";
      wantedBy = [ "multi-user.target" ];
      after = [ "go-choir-podcast-spool.service" "go-choir-podcast-models.service" ];
      wants = [ "go-choir-podcast-models.service" ];
      bindsTo = [ "go-choir-podcast-spool.service" ];
      partOf = [ "go-choir-podcast-spool.service" ];
      startLimitIntervalSec = 0;
      serviceConfig = commonSandbox // {
        User = decodeName;
        Group = decodeName;
        SupplementaryGroups = [ spoolGroup ];
        ReadWritePaths = [ "-${spoolDir}" ];
        ExecStart = decodeScript;
        MemoryHigh = "${toString decodeHighMiB}M";
        MemoryMax = "${toString decodeMaxMiB}M";
        # No network at all: a network namespace with nothing in it, and no
        # socket family a decoder could use to reach a host socket.
        PrivateNetwork = true;
        # A deny list of the families named here; the network boundary is PrivateNetwork, not this
        # list (it omits AF_TIPC, AF_XDP, AF_CAN, AF_NFC; the evaluation test, Q2, pins both facts).
        RestrictAddressFamilies = "~AF_UNIX AF_INET AF_INET6 AF_NETLINK AF_PACKET AF_VSOCK AF_BLUETOOTH AF_ALG AF_KEY";
        # Not the feeds unit's state or credentials (also unreadable by uid).
        InaccessiblePaths = commonSandbox.InaccessiblePaths ++ [ "-${stateDir}" "-/run/credentials" ];
      };
    };
  };
}
