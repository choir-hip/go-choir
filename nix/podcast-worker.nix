# The podcast worker as a service: cmd/podcast-worker serve, which polls the
# operator's feed list, transcribes the episodes that have no transcript with
# parakeet.cpp (Parakeet TDT-CTC 110M, 8-bit, plus the Silero VAD) and posts the
# timed transcripts to the platform through the operator routes
# (docs/design/podcast-clips-2026-11-15.md section 3.1).
#
# One module, two uses. It is a plain NixOS module that reads nothing of the
# host's: Node B's machine imports it (nix/node-b.nix) so the worker runs there
# now, and a service VM's guest configuration can import it unchanged. What it
# needs of whatever imports it: the `choirGo` module argument (the repo's Go,
# as the other modules receive it), a key file at `apiKeyFile`, and the public
# internet on 80 and 443.
#
# Imported means on: there is no enable option (CLAUDE.md, "no switches").
#
# What it runs
#   - the worker, from nix/podcast-worker-packages.nix (built from this repo's
#     source with the repo's Go; NOT COMPILED when this was written);
#   - parakeet-cli (parakeet.cpp 2eac2e7, a portable CPU build, AVX2 on);
#   - ffmpeg-headless, for the audio the worker downloads.
#
# The models are fetched when the unit starts, by SHA-256, from one Hub
# revision of mudler/parakeet-cpp-gguf (as nix/embedder.nix does); a file whose
# hash differs is deleted and the unit fails and retries. Hashes are the LFS
# object ids the Hub reports for that revision (X-Linked-ETag on the resolve
# URL, and the model API's lfs.sha256), read 2026-12-06. The weights are NVIDIA's
# Parakeet-TDT-CTC-110M, CC-BY-4.0, and Silero VAD (MIT).
#
# Hardening, and the things to read twice.
#   Network. The unit reaches the public site, the feeds and enclosures the
#   feeds name, the Hub at start, and its resolver, and nothing local:
#   IPAddressDeny names loopback, link-local, multicast, 0.0.0.0/8, ::/128, the
#   RFC 1918 and carrier-grade NAT ranges and fc00::/7 (systemd's own keywords
#   and generic ranges: no address of any host is written here). The machine's
#   OWN public addresses, and tap and tunnel addresses, are not a fixed list
#   that this repository can hold; `networkInterfaces` closes them without one:
#   RestrictNetworkInterfaces allows traffic on the named uplink only, and a
#   packet to an address the machine owns leaves on `lo`, which is not named
#   (a live test is in the change entry; evaluation cannot prove it). A
#   machine with no restriction leaves it null and keeps only the deny list.
#   Resolver. The unit's name lookups go to what /etc/resolv.conf names; the
#   worker is a pure-Go build, so it reads that file itself and uses UDP and TCP
#   on port 53, and needs no unix socket. A resolver on loopback or a private
#   range (a stub on 127.0.0.53, a guest's gateway) must be listed in
#   `dnsAddresses` (IPAddressAllow, by address and not by port: systemd cannot
#   say port 53, so the whole address is open) and, with networkInterfaces set,
#   `lo` or the private interface must be among them. Node B's resolvers are
#   public addresses (checked by the lead on the host, 2026-12-06), so Node B
#   lists none.
#   Unix sockets. AF_UNIX is not allowed (nothing the unit runs needs it: the
#   worker and curl resolve over the network, the journal's stdout is an
#   inherited descriptor), so PostgreSQL's socket and every other /run socket,
#   abstract ones included, are unreachable. It is allowed only when this
#   machine runs systemd-resolved, whose nss module talks to it over a socket.
#   The worker also refuses non-public addresses itself (internal/podcastworker/
#   netguard.go: public unicast only, ports 80 and 443); this is the second wall.
#   What is NOT separated, and why this is a stopgap: ffmpeg and parakeet-cli
#   are children of the worker, in the same user and mount namespace, so a
#   decoder exploit reads $CREDENTIALS_DIRECTORY/podcast-api-key. The worker
#   execs them with its whole environment (transcribe.go) and holds the key
#   only in memory, but the credential file stays, readable by the same
#   uid, on a read-only ramfs the unit cannot unlink; a user namespace, setpriv
#   or a second unit is not available under CapabilityBoundingSet= and
#   RestrictNamespaces=. What that key can do is in
#   docs/problems/podcast-worker-decoders-share-the-key-2026-12-06.md. The
#   destination is a service VM, where the host holds no secret that the decoder
#   can reach.
#   Disk. Storage is bounded by the worker's own accounting (transcribe.go: one
#   episode at a time, a download over 600 MiB is refused, the work directory's
#   own bytes are capped, leftovers are swept at start, tracks pruned by age,
#   the min-free floor) and LimitFSIZE caps any single file; nothing bounds the
#   total against a worker that ignores its own accounting, because the
#   filesystem is btrfs where the standby design forbids qgroups and a loop
#   image is a host mutation. Stated as a residual.
#   Kills. The worker keeps a marker while it transcribes an episode
#   (serve.go KillMarkerPath): a run killed at MemoryMax leaves it and the
#   next start skips that episode for a growing time, so a deterministic
#   out-of-memory kill does not repeat at every restart.
#
# A deploy must never be failed or stalled by this unit. NixOS's switch-to-
# configuration starts a new unit with a start job and waits for the job
# (switch-to-configuration-ng, main.rs: it tracks each job's result and exits 4
# when a start job ends "failed", "timeout" or "dependency"; nixos-ci-deploy
# retries once and then exits, so a failed start fails the deploy). So:
#   - the start job is a Type=simple fork: there is no ExecStartPre, the model
#     fetch is the first thing the unit's own process does, and the job is done
#     as soon as that process exists (a 30 minute fetch would have held the
#     switch for 30 minutes);
#   - a missing key file is a Condition, not a credential failure:
#     ConditionPathExists skips the start (a skipped job is "done", not
#     "failed") and a path unit starts the service when the file appears;
#   - a failure after the start (the fetch, the CPU check, the worker) is
#     the process exiting, which is not part of any job: the unit restarts
#     every five minutes with no start limit (not hot: twelve a Hub outage's
#     worth an hour; the fetch is retried by curl first), as nix/embedder.nix
#     does. A CPU without AVX2 exits 78 and is not restarted.
# Rollback: remove the import in nix/node-b.nix and deploy. /var/lib/go-choir-
# podcast-worker (models, match state, fingerprint tracks) is left in place.
{ config, lib, pkgs, choirGo, ... }:
let
  cfg = config.choirPodcastWorker;
  built = import ./podcast-worker-packages.nix { inherit pkgs choirGo; repoRoot = ../.; };

  name = "go-choir-podcast-worker";
  stateDir = "/var/lib/${name}";
  # match-state.json, in-flight.json and fp-tracks/ live in the work directory's
  # PARENT (DefaultMatchStatePath, DefaultTrackDir), so the work directory is a
  # subdirectory of the state directory and everything is in the one state
  # directory.
  workDir = "${stateDir}/work";
  modelDir = "${stateDir}/models";

  hub = "https://huggingface.co/mudler/parakeet-cpp-gguf/resolve/07a08a3a405d20c5434b9a1442f6e6cf571f57ad";
  models = [
    {
      file = "tdt_ctc-110m-q8_0.gguf";
      sha256 = "614feee3a990cf0e672b0314f4da0c80ae8da9094507f5ccb7c42e43b5fc5a12"; # 177796224 bytes
    }
    {
      file = "silero-vad-f16.gguf";
      sha256 = "8160489282352accc0e95925c2f6bf3d76fb8f7bccdce5c7e46808cb15e8443c"; # 1264928 bytes
    }
  ];

  workerArgs = [
    "--server" cfg.server
    "--api-key-file" "\"$CREDENTIALS_DIRECTORY/podcast-api-key\""
    "--feeds" "${cfg.feedsFile}"
    "--ffmpeg" "${pkgs.ffmpeg-headless}/bin/ffmpeg"
    "--parakeet" "${built.parakeet}/bin/parakeet-cli"
    "--model" "${modelDir}/tdt_ctc-110m-q8_0.gguf"
    "--vad-model" "${modelDir}/silero-vad-f16.gguf"
    "--threads" (toString cfg.threads)
    "--min-free-gb" (toString cfg.minFreeGiB)
    "--work-dir" workDir
    "--match-state" "${stateDir}/match-state.json"
    "--track-dir" "${stateDir}/fp-tracks"
  ];
  # The credential argument is the one word left to the shell; every other
  # word is quoted.
  quoteArg = a: if lib.hasPrefix "\"" a then a else lib.escapeShellArg a;

  # The unit's one process. It does everything that can fail after the start
  # job is done: the CPU check, the model fetch (timeouts: a connect limit, a
  # speed floor and an overall bound; a partial file is removed whatever
  # ends the script), then the worker.
  startScript = pkgs.writeShellScript "${name}-start" ''
    set -euo pipefail
    export PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.curl pkgs.gnugrep ]}
    ${lib.optionalString pkgs.stdenv.hostPlatform.isx86_64 ''
    # parakeet-cli is built for AVX2 (nix/podcast-worker-packages.nix); a CPU
    # without it would die on an illegal instruction. 78 is not restarted.
    for flag in avx2 fma f16c bmi2; do
      if ! grep -qw "$flag" /proc/cpuinfo; then
        echo "podcast worker: this CPU lacks $flag; parakeet-cli is built for AVX2, FMA, F16C and BMI2. Not starting." >&2
        exit 78
      fi
    done
    ''}
    trap 'rm -f ${modelDir}/*.part' EXIT
    trap 'exit 143' TERM INT
    mkdir -p ${modelDir} ${workDir}
    ${lib.concatMapStrings (m: ''
      f=${modelDir}/${m.file}
      want=${m.sha256}
      if ! { [ -f "$f" ] && [ "$(sha256sum "$f" | cut -d' ' -f1)" = "$want" ]; }; then
        rm -f "$f" "$f.part"
        echo "podcast worker: fetching ${m.file}"
        curl --fail --location --silent --show-error --retry 5 --retry-delay 10 \
          --connect-timeout 30 --speed-limit 10240 --speed-time 60 --max-time 3600 \
          --output "$f.part" ${lib.escapeShellArg "${hub}/${m.file}"}
        got="$(sha256sum "$f.part" | cut -d' ' -f1)"
        if [ "$got" != "$want" ]; then
          echo "podcast worker: sha256 mismatch for ${m.file} (got $got), file removed" >&2
          rm -f "$f.part"
          exit 1
        fi
        mv "$f.part" "$f"
        echo "podcast worker: ${m.file} verified"
      fi
    '') models}
    exec ${built.worker}/bin/podcast-worker serve ${lib.concatMapStringsSep " " quoteArg workerArgs}
  '';

  # No address of any host is written here. localhost, link-local and
  # multicast are systemd's keywords (127.0.0.0/8 and ::1; 169.254.0.0/16 and
  # fe80::/10; 224.0.0.0/4 and ff00::/8).
  deniedRanges = [
    "localhost" "link-local" "multicast"
    "0.0.0.0/8" "::/128"
    "10.0.0.0/8" "172.16.0.0/12" "192.168.0.0/16" "100.64.0.0/10" "fc00::/7"
  ];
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
      description = "Absolute path of the operator API key file, placed by the host's owner and never in the store. No default: the importer names it. Read by systemd (LoadCredential, as root, before the sandbox), not by the unit's user. The worker trims surrounding whitespace. While the file is absent the unit is skipped, not failed, and starts when the file appears.";
    };
    threads = lib.mkOption {
      type = lib.types.ints.between 1 4;
      default = 4;
      description = "Model threads; the worker lowers anything above four (the benchmark: eight give nothing over four).";
    };
    minFreeGiB = lib.mkOption {
      type = lib.types.ints.positive;
      default = 60;
      description = "The worker refuses to start a download with less free space than this on the work directory's filesystem.";
    };
    dnsAddresses = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      example = [ "127.0.0.53/32" ];
      description = "Resolver addresses on loopback or a private range that the unit may reach (IPAddressAllow; by address, not by port). Public resolvers need none.";
    };
    networkInterfaces = lib.mkOption {
      type = lib.types.nullOr (lib.types.listOf lib.types.str);
      default = null;
      example = [ "eno1" ];
      description = "The only interfaces the unit's traffic may use (RestrictNetworkInterfaces). Traffic to an address the machine itself owns leaves on `lo`, so naming only the uplink closes the machine's own public, tap and tunnel addresses without writing them down. null: no restriction (only the deny list applies).";
    };
    feedsFile = lib.mkOption {
      type = lib.types.path;
      default = ../config/podcast-feeds.json;
      description = "The operator's feed list; the default is the repository's, in the store (not secret).";
    };
  };

  config = {
    assertions = [
      {
        assertion = lib.hasPrefix "/" cfg.apiKeyFile && !(lib.hasPrefix "/nix/store/" cfg.apiKeyFile);
        message = "choirPodcastWorker.apiKeyFile must be an absolute path outside the Nix store (the key is a host-placed file, never in the store)";
      }
      {
        assertion = cfg.networkInterfaces == null || lib.elem "lo" cfg.networkInterfaces
          || !(lib.any (a: lib.hasPrefix "127." a || lib.hasPrefix "::1" a) cfg.dnsAddresses);
        message = "choirPodcastWorker: a loopback resolver in dnsAddresses is unreachable under networkInterfaces unless `lo` is named there (which also opens every loopback service to the unit)";
      }
    ];

    systemd.services.${name} = {
      description = "go-choir podcast worker: transcribes news episodes for the paper's clips";
      wantedBy = [ "multi-user.target" ];
      after = [ "network-online.target" ];
      wants = [ "network-online.target" ];
      # ffmpeg is passed by flag; ionice is looked up by name (polite_unix.go).
      path = [ pkgs.util-linux ];
      # Skipped, not failed, until the owner places the key (see the header).
      unitConfig.ConditionPathExists = cfg.apiKeyFile;
      # Never gives up: a start limit would leave the unit failed after a long
      # Hub outage, for an operator to reset.
      startLimitIntervalSec = 0;
      serviceConfig = {
        Type = "simple";
        DynamicUser = true;
        StateDirectory = name;
        StateDirectoryMode = "0700";
        WorkingDirectory = stateDir;
        LoadCredential = "podcast-api-key:${cfg.apiKeyFile}";
        ExecStart = startScript;
        Restart = "on-failure";
        RestartSec = 300;
        RestartPreventExitStatus = 78;
        TimeoutStopSec = 30;

        # Manners: the lowest weight on every axis, so guests and the host's
        # services win (not a limit on model calls: the worker makes none).
        # MemoryHigh makes the kernel reclaim and throttle before the hard stop.
        Nice = 19;
        IOSchedulingClass = "idle";
        CPUWeight = 1;
        IOWeight = 1;
        MemoryHigh = "1700M";
        MemoryMax = "2G";
        OOMScoreAdjust = 500;
        LimitFSIZE = "1G";
        TasksMax = 512;

        # Sandbox.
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
        # ProtectProc hides other users' processes. ProcSubset=pid is not set:
        # the start script reads /proc/cpuinfo for the AVX2 check.
        ProtectProc = "invisible";
        LockPersonality = true;
        RestrictNamespaces = true;
        RestrictRealtime = true;
        RestrictSUIDSGID = true;
        RemoveIPC = true;
        UMask = "0077";
        CapabilityBoundingSet = "";
        AmbientCapabilities = "";
        SystemCallArchitectures = "native";
        SystemCallFilter = [ "@system-service" "~@privileged" "~@mount" "~@debug" ];
        SystemCallErrorNumber = "EPERM";
        # No AF_UNIX unless systemd-resolved is here (see the header).
        RestrictAddressFamilies = [ "AF_INET" "AF_INET6" ] ++ lib.optional config.services.resolved.enable "AF_UNIX";
        # No reach to anything local; only the resolver (dnsAddresses) is let back in.
        IPAddressDeny = deniedRanges;
        IPAddressAllow = cfg.dnsAddresses;
        # Reads nothing of the host's secrets (the key arrives as a credential).
        InaccessiblePaths = [ "-/var/lib/go-choir/secrets" "-/var/lib/go-choir/unit-env" ];
      } // lib.optionalAttrs (cfg.networkInterfaces != null) {
        RestrictNetworkInterfaces = cfg.networkInterfaces;
      };
    };

    # Starts the service when the key file appears (and at boot when it is
    # there); the service itself is skipped while it is absent.
    systemd.paths.${name} = {
      description = "go-choir podcast worker: the operator key file";
      wantedBy = [ "multi-user.target" ];
      pathConfig.PathExists = cfg.apiKeyFile;
    };
  };
}
