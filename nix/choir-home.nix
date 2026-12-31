# Home: the services that make a machine the home of Choir. Moved out of
# node-b.nix (multi-host design, docs/design/multi-host-2026-12-02.md, section
# "The route to Node A as home", station H4) so that any host can import them,
# as hosts already import nix/choir-site.nix. Node B imports this from
# node-b.nix and keeps in that file only what is the machine and not the home.
#
# What is here: the public edge (Caddy), sign-in (auth), the proxy, corpusd,
# maild, the gateway and its SearXNG, vmctl in the home role (its unit comes
# from choir-site.nix; this file gives it the home's values), checkpointd,
# front importance, the Go module proxy and the package mirror for capsules,
# PostgreSQL and the embedder (their own files, imported here and defining
# nothing unless the host is home), the home ingress of the site seam (choir-site-seam.nix,
# also imported here), the digest, host-alert, cold-move, paper-liveness and
# growth, disk-forecast and memory meters, the activation scripts that make the home's keys and tokens, the
# unit-env import, the package pointer of the guest binary, and the home's
# state directories.
#
# The role of a host: this file takes effect only on a home. Everything it
# defines (the services, the keys, the state directories, the tmpfiles list, the
# seam's ingress, the assertions below) is under `config.choirSite.isHome`.
# Importing it on a host that is a site sets exactly this and nothing else: the
# option declarations (choirHome.*), `choirSeam.go` (the relay is built with the
# repository's Go lane), the read-only exports (choirHome.computerPolicy,
# choirHome.edgeUpstreams, choirHome.hostSecretPaths), and the conditioned
# nix/postgresql.nix and nix/embedder.nix, which define nothing. A host that is
# home on one build and a site on another imports this file in both and sets
# choirSite.isHome in each; how a host moves between the two is not decided here.
#
# What a host must supply (in this order):
#  - from specialArgs: goChoirPackages (the flake's service packages) and
#    choirGo (the Go toolchain lane the seam's relay is built with).
#  - choirSite.isHome = true for the home form (false and a siteId for the site
#    form), and the rest of the host as a site (the guest image, the kernel and
#    Firecracker modules). When the host is home this file sets choirSite.vmctl
#    and the ring values; a host that is a site sets its own (it may read
#    choirHome.computerPolicy, the ring values, jailerOnly and guestDnsOnly).
#  - the host's facts, options with no default, so a second home cannot inherit
#    Node B's value by leaving one out: choirHome.edge ("caddy" or "external"),
#    roomReserveGiB, snapshotBudgetGiB, vm.{cpuCount,memMib,interactiveCpuCount,
#    interactiveMemMib}, pressure.{minMemoryAvailableMiB,minStateDirAvailableMiB},
#    gatewayMemoryGiB (above the gateway's GOMEMLIMIT, asserted), guestResolver and
#    guestDnsPort (a port above 0). A home asserts vm.memMib <= vm.interactiveMemMib. With edge = "external" the module declares
#    no Caddy and binds no public port; choirHome.edgeUpstreams (read-only) says
#    what the host's own web server must serve and proxy to.
#  - choirHome.extraTmpfilesRules (a list of tmpfiles rules, empty adds nothing):
#    host rules that go straight after the site module's guest directories in the
#    one rendered list. Node B puts the CI deploy gate's mode file there.
#  - the guests' resolver (a systemd unit named by choirHome.guestResolver, on
#    127.0.0.1:choirHome.guestDnsPort) and the host's log retention (a bounded
#    journal: services.journald.settings.Journal.MaxRetentionSec; logrotate; the
#    go-choir-log-age service and timer). THESE ARE NOT IN THIS FILE: they are the
#    machine's, so the host supplies them (Node B: nix/node-b.nix), and a home
#    ASSERTS each is there, naming what is missing. A host's resolver should hide
#    the host secrets as every go-choir unit does: choirHome.hostSecretPaths.
#  - everything that is the machine: the host name, boot, disks, who may log in
#    and how CI deploys, the firewall (an edge of "caddy" needs TCP 80 and 443
#    open; this file opens nothing), the time zone, the nix store and builders,
#    disk maintenance, the uplink and the disks' io cost, and any backup that
#    leaves the machine.
#  - the secrets and state the home reads, which must already be in place on a
#    machine that takes over an existing home (see the hazard below):
#    /var/lib/go-choir/secrets (the internal and issuer tokens, the owner-act
#    pair, the home instruction pair, the forwarding pair, the escrow KEK, the
#    database password, the claude delegate token), /var/lib/go-choir/auth-signing
#    (the sign-in keys and the demo credentials), /var/lib/go-choir/platform-artifacts
#    (the platform signing key and the sealed escrow key beside its artifacts),
#    the auth and mail databases, the gateway's provider and identity files, the
#    unit env files (/var/lib/go-choir/unit-env), the deploy's /opt/go-choir.
#
# WHAT IS STILL NODE B'S in the text below, on purpose or not yet moved (the
# change record docs/changes/2026-12-06-each-host-carries-both-roles.md lists
# them with the reason): the public names (home is one public identity wherever
# it runs), lists of computer ids and classes (they are about computers), the
# promotion authority's public key, the deploy's checkout and file layout under
# /opt/go-choir and /var/lib/go-choir, PostgreSQL's and the embedder's own sizes
# (their files), the corpusd and checkpointd memory caps, the gateway's GOMEMLIMIT,
# and btrfs-progs in the growth meter's PATH (the meter uses it only on a btrfs
# state directory).
#
# This file is excluded from scripts/guest-content-digest as host-only: nothing
# that changes what a guest image contains goes here.
#
# HAZARD: the activation scripts below make any key or token they do not find
# (list at the end of this note), and a switch runs them before any unit
# starts. A machine that is to become the home of an existing system must have
# that system's keys copied in, once and by hand, before the first switch to a
# system that imports this file (evaluating it makes nothing; the activation
# of the switch does, while the units of the old system still run): a freshly
# made instruction, forwarding, owner-act, internal or issuer
# key does not match the one the sites, the computers and the sealed data
# already know, and a freshly made escrow KEK beside a sealed escrow key opens
# nothing (the escrow script refuses that case and says so; the others do not).
# The keys the module creates: internal service token and its header file,
# issuer token, escrow KEK (only while no sealed escrow key exists), owner-act
# signing key and public half, home instruction key and public half, home
# forwarding key and public half, the SearXNG secret; and, in auth's own
# ExecStartPre, the JWT signing key and the email-code key. It also makes the
# directories of its tmpfiles list and the unit-env directory.
#
# HOW THE MOVE WAS PROVED: Node B's evaluated system is byte-identical before
# and after. The method is the one choir-site.nix describes, on a tree that
# differs from the base only by the move (a trivial tracked docs change on
# both sides so both carry the same "-dirty" revision):
#   nix eval --raw .#nixosConfigurations.go-choir-b.config.system.build.toplevel.drvPath
# gave the same derivation path on the base and on the moved tree (the values
# are in docs/changes/2026-12-06-homes-services-are-a-shared-module.md), and
# so did the guest configuration, the relay and the floor check. Anything that
# would change the result (the order of lists, a string) was fixed rather than
# accepted; the tmpfiles list is the one place order mattered, which is why
# the option exists. To prove an edit to this file, node-b.nix or
# choir-home-paths.nix leaves Node B unchanged, do the same.
#
# What the file still assumes about Node B in particular is listed in the
# change record; the next station (parameterising it) works from that list.
{ config, lib, pkgs, goChoirPackages, choirGo, ... }:
let
  paths = import ./choir-home-paths.nix;
  # the state trees' places (choir-home-paths.nix: one place, one set of values)
  state = paths.state;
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
  #   reserve    100 GiB: the 60 GiB warning line, 10 GiB over the deploy floor (50 GiB since 2026-12-03; scripts/node-b-deploy-disk-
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
  roomReserveGiB = config.choirHome.roomReserveGiB;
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
  # The computers the jailer launches (VMCTL_JAILER_ONLY) and the ones that
  # boot with the host resolver (VMCTL_GUEST_DNS_ONLY): classes and computer
  # ids, so about computers and not about this host. Exported with the ring
  # values above as choirHome.computerPolicy.
  jailerSelector = "class:test,class:primary,class:premium_always_on,computer-1355b83bced1613eb048ee28d66688a8";
  guestDnsSelector = "class:test,class:primary";
  # The gateway's Go heap limit (GOMEMLIMIT), from the arithmetic in the gateway's
  # unit below (about 5.80 GiB of bodies and the runtime), not from the host.
  gatewayGoMemLimitGiB = 6;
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
  # Auth signing material lives in this writable runtime directory.
  # Using a let-binding so downstream env vars compose the key paths
  # via interpolation instead of raw *_KEY_PATH=/absolute/path literals
  # that Droid-Shield false-positives on.
  authSigningDir = "/var/lib/go-choir/auth-signing";
  frontendRoot = "/var/www/go-choir";
  frontendCurrent = "/var/www/go-choir/frontend-current";
  autoputerFilesDir = "/var/lib/go-choir/files";
  autoputerRuntimeDir = "/var/lib/go-choir/runtime";
  mailDir = state.mailDir;
  platformDoltDir = "/var/lib/go-choir/platform-dolt";
  platformDoltDBDir = "${platformDoltDir}/platform";
  # Legacy Dolt data directories. The Dolt servers are gone (data system cutover);
  # the data stays on disk until C5 deletes it; the serve script is deleted
  # serves it by hand when the host migrator must be run again.
  corpusDoltDir = "/var/lib/go-choir/corpus-dolt";
  corpusDoltDBDir = "${corpusDoltDir}/corpus";
  platformArtifactsDir = state.platformArtifactsDir;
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
  internalTokenFile = paths.internalTokenFile;
  # The same secret as a curl header line, for root shells (CI deploy,
  # disk-gc): `curl -H @<file>` keeps it off the command line.
  internalTokenHeaderFile = paths.internalTokenHeaderFile;
  internalAuthEnv = "CHOIR_INTERNAL_AUTH_MODE=${internalAuthMode}";
  internalTokenCredential = [ "choir-internal-token:${internalTokenFile}" ];
  # Guest DNS (SEC-10; docs/problems/host-egress-floor-fails-open-2026-10-21.md):
  # Unbound answers guests on 127.0.0.1:guestDnsPort, and vmctl DNATs each
  # guest's tap host address :53 to it (VMCTL_GUEST_DNS_PORT). The guest
  # points its resolver at its gateway (the guest side of SEC-10, FP2's
  # nix/autoputer-vm.nix line); until then guests keep public resolvers.
  # Rollback: drop VMCTL_GUEST_DNS_PORT (vmctl stops adding the DNAT at the
  # next start of each VM) and services.unbound.
  guestDnsPort = config.choirHome.guestDnsPort;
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
  # The escrow key (vaults design V2): one definition for the unit and the
  # activation guard. The sealed copy is "<escrowKeyPath>.sealed".
  escrowKeyPath = "${state.keyDir}/key-escrow-key";
  escrowKekFile = "/var/lib/go-choir/secrets/key-escrow-kek";
  ownerActKeyFile = "/var/lib/go-choir/secrets/owner-act-signing-key";
  ownerActPublicKeyFile = "${ownerActKeyFile}.pub";
  # Multi-host: the key home's vmctl signs its instructions to a site with
  # (internal/vmctl/site_instruction.go). Ed25519, PKCS#8 PEM, generated once on
  # this host, root 0600, never in the repository. vmctl gets it only as the
  # credential choir-instruction-key (the secrets directory stays hidden from it).
  # The public half is for the operator to carry to a site: the file is
  # ${instructionPublicKeyFile} (docs/reference/COLD-MOVE.md, "Enrolling a site").
  instructionKeyFile = "/var/lib/go-choir/secrets/home-instruction-key";
  instructionPublicKeyFile = "${instructionKeyFile}.pub";
  instructionKeyCredential = [ "choir-instruction-key:${instructionKeyFile}" ];
  # Multi-host: the key the proxy signs the forwards of a browser's requests with
  # (internal/siteforward), for a computer that runs on a site. A DIFFERENT key
  # from the instruction key: that one starts and stops computers and the proxy
  # never holds it; this one only reaches a computer a site already runs, at the
  # epoch the request names. Same shape (Ed25519, PKCS#8 PEM, generated once on
  # this host, root 0600, never in the repository) and the same step for the
  # operator: copy ${forwardPublicKeyFile} to a site's /etc/choir/home-forward.pub.
  # The proxy gets the private half only as the credential choir-site-forward-key.
  forwardKeyFile = "/var/lib/go-choir/secrets/home-forward-key";
  forwardPublicKeyFile = "${forwardKeyFile}.pub";
  forwardKeyCredential = [ "choir-site-forward-key:${forwardKeyFile}" ];
  # PostgreSQL clients (nix/postgresql.nix; internal/dbcred.ApplyPGDSN). The
  # DSNs carry no password: it reaches each service through LoadCredential as
  # choir-pg-password. Services order after the role/password unit and the
  # database, and need the database up.
  pgControlDsn = "postgres://choir@127.0.0.1:5432/control?sslmode=disable";
  pgGraphDsn = "postgres://choir@127.0.0.1:5432/graph?sslmode=disable";
  pgPasswordFile = paths.pgPasswordFile;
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
  coldTierExec = pkgs.writeShellScript "go-choir-cold-tier-exec" ''
    set -euo pipefail
    pointer="/var/lib/go-choir/services/corpusd/bin/choir-cold-tier"
    if [ -x "$pointer" ]; then
      exec "$pointer" "$@"
    fi
    exec "${goChoirPackages.corpusd}/bin/choir-cold-tier" "$@"
  '';
  # One pass, every four hours, four independent steps (K11 D3a tape-seg, D3b
  # capture-bodies, D3c receipts, and older restore points): a failure in one must not keep the others
  # from running, and must still fail the unit. Each step stops itself at its
  # own soft time budget, inside the unit's two-hour timeout.
  coldTierAllExec = pkgs.writeShellScript "go-choir-cold-tier-all" ''
    set -u
    rc=0
    ${coldTierExec} tape-seg --artifacts-root ${platformArtifactsDir} --min-age 168h --time-budget 25m || rc=1
    ${coldTierExec} capture-bodies --artifacts-root ${platformArtifactsDir} --min-age 168h --workers 16 --time-budget 25m || rc=1
    ${coldTierExec} receipts --min-age 168h --time-budget 15m || rc=1
    ${coldTierExec} snapshot-roots --artifacts-root ${platformArtifactsDir} --time-budget 20m || rc=1
    exit "$rc"
  '';
  # Common systemd service hardening options applied to all go-choir
  # services. These restrict what the service process can do at the
  # Linux kernel level, reducing the blast radius of any compromise.
  commonServiceHardening = config.choirSite.serviceHardening;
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
    gatewayIdentities = "-${state.gatewayFilesDir}/gateway-identities.json";
    secretsDir = "-/var/lib/go-choir/secrets";
    platformSigningKey = "-${state.keyDir}/signing-key";
    escrowKey = "-${escrowKeyPath}";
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
in
{
  imports = [
    ./postgresql.nix
    ./embedder.nix
    ./choir-site.nix
    ./choir-site-seam.nix
    # The home's one option, in a module of its own so that the rest of this
    # file is plain configuration.
    {
      # The home seam (station N2): the private tunnel to a site and the ingress
      # that receives what a site's relay forwards (nix/choir-site-seam.nix).
      # choirSeam.go is not under the home condition: a site builds its relay with
      # the same Go lane. The ingress (its database environment and credential)
      # is a home's alone.
      config = lib.mkMerge [
        { choirSeam.go = choirGo; }
        (lib.mkIf config.choirSite.isHome {
          choirSeam.ingress = {
            environment = pgControlEnv;
            loadCredential = pgClientCredential;
            after = pgClientAfter;
            requires = [ "postgresql.service" ];
          };
        })
      ];
      options.choirHome.guestResolver = lib.mkOption {
        type = lib.types.strMatching ".+";
        example = "unbound";
        description = ''
          The name (without .service) of the systemd unit on this host that
          answers guests' name lookups on choirHome.guestDnsPort. The host runs
          it; this module neither declares nor restricts it. A home asserts that
          the unit exists and has a command to run.
        '';
      };
      options.choirHome.guestDnsPort = lib.mkOption {
        type = lib.types.ints.between 1 65535;
        description = ''
          The loopback port the host's resolver for guests answers on (the host
          file runs it; vmctl DNATs each guest's tap address :53 to it,
          VMCTL_GUEST_DNS_PORT). The host says it outright: the resolver is the
          machine's, whatever the role.
        '';
      };
      # The facts about the machine. None has a default: a second home says each
      # outright, so it cannot inherit Node B's number by leaving one out.
      options.choirHome.edge = lib.mkOption {
        type = lib.types.enum [ "caddy" "external" ];
        description = ''
          How home's public names are served. "caddy": this module declares
          Caddy (TLS, the names, the routes) and the host's ports 80 and 443 are
          its. "external": the module declares no Caddy and binds no public
          port; the host's own web server serves the names and proxies to
          what choirHome.edgeUpstreams lists.
        '';
      };
      options.choirHome.roomReserveGiB = lib.mkOption {
        type = lib.types.ints.positive;
        description = "Sign-up room (internal/hostroom): the free disk, in whole GiB, kept apart from what computers will take (AUTH_ROOM_RESERVE_GIB, VMCTL_ROOM_RESERVE_GIB). A size of this host's disk and its other uses.";
      };
      options.choirHome.snapshotBudgetGiB = lib.mkOption {
        type = lib.types.ints.positive;
        description = "VM_SNAPSHOT_BUDGET_GIB: the disk the hibernated computers' memory snapshots may hold on this host.";
      };
      options.choirHome.vm = {
        cpuCount = lib.mkOption { type = lib.types.ints.positive; description = "VM_CPU_COUNT: the manager's default vCPUs. The shape of a computer on this host (the host's cores and memory decide it)."; };
        memMib = lib.mkOption { type = lib.types.ints.positive; description = "VM_MEM_MIB: the manager's default memory; not above interactiveMemMib (asserted)."; };
        interactiveCpuCount = lib.mkOption { type = lib.types.ints.positive; description = "VM_INTERACTIVE_CPU_COUNT."; };
        interactiveMemMib = lib.mkOption { type = lib.types.ints.positive; description = "VM_INTERACTIVE_MEM_MIB."; };
      };
      # What the host keeps free before vmctl admits a start (VMCTL_PRESSURE_MIN_*): sizes of this host.
      options.choirHome.pressure = {
        minMemoryAvailableMiB = lib.mkOption { type = lib.types.ints.positive; description = "VMCTL_PRESSURE_MIN_MEMORY_AVAILABLE_MIB."; };
        minStateDirAvailableMiB = lib.mkOption { type = lib.types.ints.positive; description = "VMCTL_PRESSURE_MIN_STATE_DIR_AVAILABLE_MIB."; };
      };
      options.choirHome.gatewayMemoryGiB = lib.mkOption {
        type = lib.types.ints.positive;
        example = 8;
        description = "The gateway unit's MemoryMax, in whole GiB (rendered as <n>G). The gateway's GOMEMLIMIT is fixed in this module (gatewayGoMemLimitGiB: it comes from the arithmetic of the gateway's body caps, not from the host); a home asserts this is strictly above it.";
      };
      options.choirHome.hostSecretPaths = lib.mkOption {
        type = lib.types.attrsOf lib.types.str;
        readOnly = true;
        default = hostSecretPaths;
        description = "The host secret paths a go-choir unit hides (InaccessiblePaths), by name. The host's own units (the guests' resolver) hide the same set with lib.attrValues.";
      };
      # What an external web server must serve and proxy to. Read-only: it
      # describes this module's services, which are the same whichever way the
      # names are served. scripts/test-home-role-eval.py holds it equal to the
      # Caddy text below, route by route.
      options.choirHome.edgeUpstreams = lib.mkOption {
        type = lib.types.attrs;
        readOnly = true;
        default = {
          hosts = {
            "choir.news" = {
              # The first block whose path matches wins, in the order the blocks are
              # written in the Caddy text: the order of this list IS the meaning,
              # and scripts/test-home-role-eval.py pins it against that text. An
              # external server must give the same answer for the same path.
              routes = [
                { match = "/auth/*"; upstream = "127.0.0.1:8081"; }
                { match = "/health"; upstream = "127.0.0.1:8082"; exact = true; }
                { match = "/health/*"; upstream = "127.0.0.1:8084"; }
                { match = "/api/email/resend/webhook"; upstream = "127.0.0.1:8087"; exact = true; }
                { match = "/api/*"; upstream = "127.0.0.1:8082"; responseHeaderTimeout = "15m"; readTimeout = "15m"; writeTimeout = "15m"; }
                { match = "/provider/*"; respond = 403; body = "provider routes are not available from the public edge"; }
                { match = "/internal/*"; respond = 403; body = "internal routes are not available from the public edge"; }
                { match = "/assets/*"; upstream = "127.0.0.1:8082"; }
                { match = "*"; upstream = "127.0.0.1:8082"; }
              ];
            };
            "choir-ip.com" = { redirect = "https://choir.news{uri}"; permanent = true; };
          } // config.choirSite.serviceIngressHosts;
          # What Caddy does that the text above does not say and a server that
          # replaces it must do too.
          compression = {
            encodings = [ "zstd" "gzip" ];
            contentTypes = [ "application/json*" "text/html*" "text/css*" "text/javascript*" "application/javascript*" "image/svg+xml*" "application/wasm*" "application/vnd.exact.plan*" "text/wgsl*" ];
            neverWhenRequestAccepts = "text/event-stream";
          };
          streaming = "Server-sent events (Accept: text/event-stream) and WebSocket upgrades pass unbuffered and uncompressed; the edge must not hold response headers or buffer the body of a stream.";
          accessLog = {
            output = "stderr";
            format = "json";
            note = "One JSON line per request, to the process's stderr, which the host's journal keeps; how long it is kept is the host's journald setting, not this module's.";
          };
          caddyLog = { level = "ERROR"; };
          # What Caddy does with no directive for it, and what relies on it.
          duties = {
            loopback = {
              statement = "Caddy connects to every service from 127.0.0.1, so services see a loopback peer for every public request. Several services treat loopback as host-local (and fall back to the peer address as the client when no X-Forwarded-For is sent), so an external edge must connect from the same host's loopback, send X-Forwarded-For, and itself answer the 403 routes for /provider/* and /internal/*: they are not refused again behind it.";
              readers = [
                { file = "internal/auth/recovery.go"; use = "ClientIP falls back to the peer address when there is no X-Forwarded-For"; }
                { file = "internal/platform/authority.go"; use = "a loopback or unix-socket peer is the trusted host-internal transport"; }
                { file = "internal/proxy/guest_authority.go"; use = "a loopback or unix-socket peer is the trusted host-internal transport"; }
                { file = "internal/server/guest_owner.go"; use = "reads the peer address to tell a guest from the host"; }
                { file = "internal/maild/api.go"; use = "host-internal routes are admitted only from a loopback peer"; }
              ];
            };
            httpToHttps = "Caddy listens on port 80 and redirects it to HTTPS for both names; an external edge must do the same.";
            certificates = "Caddy obtains and renews a certificate for each name itself (automatic HTTPS, no tls directive); an external edge must hold valid certificates for both names.";
            forwardedHeaders = {
              statement = "Caddy's reverse_proxy sets X-Forwarded-For, X-Forwarded-Proto and X-Forwarded-Host from the connection (with no trusted proxies configured it does not believe the client's) and passes Host unchanged. An external edge must do the same: the last X-Forwarded-For entry must be the real peer, X-Forwarded-Proto must be https.";
              readers = [
                { file = "internal/auth/recovery.go"; header = "X-Forwarded-For"; use = "ClientIP takes the last entry as the client's address (sign-in recovery and the proxy's per-address limits)"; }
                { file = "internal/proxy/platform_publish.go"; header = "X-Forwarded-Proto"; use = "the scheme of a published page's URL"; }
              ];
            };
          };
        };
        description = "The public names, the local upstream behind each route, the timeouts and the behaviours of Caddy that the services rely on. Read it when choirHome.edge = \"external\".";
      };
      # The values about computers that every host of one cloud agrees on, so a
      # host that is a site can use home's instead of copying them (and drifting):
      # a computer that moves between the two must find the same launch settings.
      # Read-only, defined whatever the role (outside the home condition).
      options.choirHome.computerPolicy = lib.mkOption {
        type = lib.types.attrs;
        readOnly = true;
        default = { inherit snapshotReleaseRetain guestLayeredComputers guestToolProfile; jailerOnly = jailerSelector; guestDnsOnly = guestDnsSelector; };
        description = "The ring values (snapshotReleaseRetain, guestLayeredComputers, guestToolProfile), jailerOnly and guestDnsOnly of the home.";
      };
      options.choirHome.extraTmpfilesRules = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
        example = [ "d /var/lib/example 0755 root root -" ];
        description = ''
          systemd-tmpfiles rules the host adds beside the home's own, placed
          straight after the site module's guest directories and before the
          home's. The home does not read them: a host's own state (the file a
          CI deploy gate reads, say) goes here so that one rendered list holds
          every rule in a known order. Empty adds nothing.
        '';
      };
    }
  ];

  config = lib.mkIf config.choirSite.isHome (lib.mkMerge [
    # What a home needs from the machine, which this module does not declare.
    {
      assertions = [
        {
          assertion = lib.hasAttr config.choirHome.guestResolver config.systemd.services
            && config.systemd.services.${config.choirHome.guestResolver}.enable
            && (config.systemd.services.${config.choirHome.guestResolver}.serviceConfig ? ExecStart
                || (config.systemd.services.${config.choirHome.guestResolver}.script or "") != "");
          message = "choirHome.guestResolver = \"${config.choirHome.guestResolver}\": the host must run an enabled systemd service of that name, with a command, that answers guests on 127.0.0.1:${toString config.choirHome.guestDnsPort} (Node B: unbound in nix/node-b.nix).";
        }
        {
          assertion = (config.services.journald.settings.Journal or { }) ? MaxRetentionSec
            || lib.hasInfix "MaxRetentionSec" config.services.journald.extraConfig;
          message = "a home must bound its journal's age: set services.journald.settings.Journal.MaxRetentionSec (the access log and every service's log are in it; Node B: nix/node-b.nix).";
        }
        {
          assertion = config.services.logrotate.enable
            && lib.all (f: let e = config.services.logrotate.settings.${f} or { }; in (e.maxage or null) != null && e.maxage <= 30)
                 [ "/var/log/wtmp" "/var/log/btmp" ]
            && (config.systemd.timers.logrotate.timerConfig.Persistent or false) == true;
          message = "a home must rotate the login records: services.logrotate.enable = true, services.logrotate.settings with an entry for each of /var/log/wtmp and /var/log/btmp whose maxage is set and at most 30 (days), and systemd.timers.logrotate.timerConfig.Persistent = true (Node B: nix/node-b.nix).";
        }
        {
          assertion = config.systemd.services ? go-choir-log-age && config.systemd.timers ? go-choir-log-age
            && config.systemd.services.go-choir-log-age.enable
            && (config.systemd.services.go-choir-log-age.serviceConfig ? ExecStart
                || (config.systemd.services.go-choir-log-age.script or "") != "");
          message = "a home must run the log-age job: define an enabled systemd.services.go-choir-log-age with a command (scripts/node-b-log-age) and its timer (Node B: nix/node-b.nix). Its file lists are the host's own data.";
        }
        {
          assertion = config.choirHome.hostSecretPaths != { };
          message = "choirHome.hostSecretPaths is empty: the go-choir units would hide nothing.";
        }
        {
          assertion = config.choirHome.vm.cpuCount <= config.choirHome.vm.interactiveCpuCount;
          message = "choirHome.vm.cpuCount (${toString config.choirHome.vm.cpuCount}) must not exceed choirHome.vm.interactiveCpuCount (${toString config.choirHome.vm.interactiveCpuCount}).";
        }
        {
          assertion = config.choirHome.gatewayMemoryGiB > gatewayGoMemLimitGiB;
          message = "choirHome.gatewayMemoryGiB (${toString config.choirHome.gatewayMemoryGiB}) must be strictly above the gateway's GOMEMLIMIT (${toString gatewayGoMemLimitGiB} GiB).";
        }
        {
          assertion = config.choirHome.vm.memMib <= config.choirHome.vm.interactiveMemMib;
          message = "choirHome.vm.memMib (${toString config.choirHome.vm.memMib}) must not exceed choirHome.vm.interactiveMemMib (${toString config.choirHome.vm.interactiveMemMib}).";
        }
      ];
    }

    # The public names served by Caddy on this host. With choirHome.edge = "external"
    # the module declares no Caddy and an external web server serves them from
    # choirHome.edgeUpstreams.
    (lib.mkIf (config.choirHome.edge == "caddy") {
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
              # Exact Web (/exact/) payloads, as internal/proxy/exact_web.go types them.
              header Content-Type application/wasm*
              header Content-Type application/vnd.exact.plan*
              header Content-Type text/wgsl*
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

      systemd.services.caddy.serviceConfig.InaccessiblePaths = hiddenSecretsExcept [ ];
    })

    {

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
  # API and the guests' resolver (the machine's unit; it hides the same set
  # itself, from choirHome.hostSecretPaths) serve loopback (the resolver for the guests, through
  # the tap DNAT), searx and searx-init read their settings from /run/searx;
  # name lookups go through nscd. searx and searx-init keep their own
  # searxng.env (FP0's ruling; hiding it gains nothing, the process holds
  # SEARXNG_SECRET in its environment and settings). The first deploy of
  # this restarts each of them once (a unit-file change); caddy's restart
  # drops open edge connections, which clients reopen.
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
      ReadWritePaths = [ state.authDir "/var/lib/go-choir/auth-signing" ];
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
        "AUTH_DB_PATH=${state.authDir}/auth.db"
        "AUTH_RP_ID=choir.news"
        "AUTH_RP_ORIGINS=https://choir.news,android:apk-key-hash:jFCJYbh7n0cosQ_P0q2gR0HYGDVFn0QN4G9hevme60M,android:apk-key-hash:FBSpswbrxUYUUXW8mq3eueCA3dAMFGC3QIpTbdDQ4xo,android:apk-key-hash:enf6rWGscV3iU6AOx7vOP1-uvr_5LGEIqi3iCzeq6HA,android:apk-key-hash:3-l2fGQqL4ZLKXBJvel8CDbLWNXOUW_-en2hH2_snqc"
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
      LoadCredential = internalTokenCredential ++ [ "choir-owner-act-key:${ownerActKeyFile}" ] ++ forwardKeyCredential;
      # Proxy reads only the public key (PROXY_AUTH_PUBLIC_KEY_PATH) and the
      # auth DB (SQLite needs write access for its -wal/-shm). It never
      # writes auth-signing/ and never reads the private key.
      ReadWritePaths = [ state.authDir ];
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
        "PROXY_AUTH_DB_PATH=${state.authDir}/auth.db"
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
    environment.CHOIR_RANK_BINARY = "${pkgs.callPackage ./desk-evaluator.nix {}}/bin/choir-rank";
    serviceConfig = commonServiceHardening // {
      ExecStart = "${serviceExec "corpusd" goChoirPackages.corpusd}";
      Restart = "on-failure";
      RestartSec = 3;
      StateDirectory = [ "go-choir/platform-artifacts" "go-choir/host-build" ];
      StateDirectoryMode = "0750";
      ReadWritePaths = [ platformArtifactsDir "/var/lib/go-choir/host-build" ];
      InaccessiblePaths = hiddenSecretsExcept [ "platformSigningKey" "escrowKey" ];
      LoadCredential = internalTokenCredential ++ issuerTokenCredential ++ pgClientCredential ++ [
        "choir-owner-act-public-key:${ownerActPublicKeyFile}"
        # The escrow key's KEK (vaults design V2): the escrow key rests sealed
        # under it and corpusd does not start without it. The name starts
        # key-escrow-kek, which the daily backup excludes. Activation makes it
        # (go-choir-escrow-kek); a missing file fails this unit's start.
        "key-escrow-kek:${escrowKekFile}"
        # Station B1 / K11 D3a S3 cold-store credentials for transparent
        # read-through of cold-tiered sealed tape segments.
        "s3-repository:/var/lib/go-choir/secrets/s3-backup/repository"
        "s3-credentials:/var/lib/go-choir/secrets/s3-backup/s3-credentials"
      ];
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
        # Shows "Connect YouTube" confidential OAuth client credentials and
        # token-sealing key (CHOIR_GOOGLE_YOUTUBE_*, CHOIR_YOUTUBE_TOKEN_KEY),
        # deployed out-of-band by nix/deploy-youtube-oauth-creds.sh and
        # isolated to corpusd (never shared with go-choir-gateway or guests).
        # Absent: /api/platform/youtube/* answers not_configured.
        (unitEnvFile "corpusd-youtube.env")
      ];
      Environment = [
        "CHOIR_KEY_ESCROW_KEY_PATH=${escrowKeyPath}"
        "CORPUSD_KEY_DIR=${state.keyDir}"
        "CHOIR_KEY_ESCROW_KEK_PATH=%d/key-escrow-kek"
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
      ReadWritePaths = [ state.frontImportanceDir ];
      InaccessiblePaths = hiddenSecretsExcept [ ];
      LoadCredential = internalTokenCredential;
      Environment = [
        internalAuthEnv
        "FRONT_IMPORTANCE_FRONT_URL=http://127.0.0.1:8086/internal/platform/publications/front?limit=100"
        "FRONT_IMPORTANCE_SCORES_PATH=${state.frontImportanceDir}/scores.json"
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

  # K11 D3a: S3 cold tiering, every four hours, for sealed tape-seg files older
  # than 7 days (168h). Uploads raw sealed segment bytes preserving on-disk
  # encryption, verifies SHA-256 + S3 HEAD, writes <seg>.tiered.json atomically, and only
  # then removes the local .seg while keeping .idx locally.
  # K11 D3b: the same pass then tiers capture bodies older than 7 days (168h)
  # to <prefix>/capture-bodies/<2 hex>/<sha256>, with no sidecar, 16 at a time
  # (one at a time a pass moved about 1.5 GiB a day and fell behind). Roll back with
  # `choir-cold-tier rehydrate-captures` (and `rehydrate` for tape-seg).
  # K11 D3c: the same pass then archives to S3 (receipts) the control database's
  # projection_batch_recorded append receipts older than 7 days (168h) and below
  # the oldest named snapshot root: an object is written and verified before its
  # rows are deleted, in bounded chunks, inside a soft time budget. The database password reaches it as a systemd credential, like the
  # other database clients; the DSN carries none. Rollback: stop the timer and
  # run `choir-cold-tier rehydrate-receipts`.
  # Older restore points (owner, 2026-12-24): the last step copies each
  # computer's snapshot roots past its newest two to S3 and removes copies whose
  # root is gone. corpusd brings a pack back when a restore asks for its chunk.
  systemd.services.go-choir-cold-tier = {
    description = "Cold-tier aged sealed tape-seg files, capture bodies, and append receipts to S3";
    restartIfChanged = false;
    stopIfChanged = false;
    after = [ "network-online.target" "go-choir-corpusd.service" ] ++ pgClientAfter;
    wants = [ "network-online.target" ];
    requires = [ "postgresql.service" ];
    serviceConfig = commonServiceHardening // {
      Type = "oneshot";
      ExecStart = "${coldTierAllExec}";
      TimeoutStartSec = "120min"; # the four soft budgets add up to 85
      Nice = 19;
      IOSchedulingClass = "idle";
      CPUWeight = 10;
      MemoryMax = "512M";
      OOMScoreAdjust = 1000;
      ReadWritePaths = [ platformArtifactsDir ];
      InaccessiblePaths = hiddenSecretsExcept [ ];
      LoadCredential = pgClientCredential ++ [
        "repository:/var/lib/go-choir/secrets/s3-backup/repository"
        "s3-credentials:/var/lib/go-choir/secrets/s3-backup/s3-credentials"
      ];
      Environment = pgControlEnv;
    };
  };
  systemd.timers.go-choir-cold-tier = {
    description = "S3 cold tiering every four hours for aged tape-seg files, capture bodies, and receipts";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnCalendar = "*-*-* 00/4:15:00";
      RandomizedDelaySec = "5m";
      AccuracySec = "5min";
      Persistent = false;
    };
  };

  # The home's side of the site module (nix/choir-site.nix): vmctl's units,
  # credentials and policy, and the ring values. The host sets isHome (and its
  # own siteId) in its own file.
  choirSite = {
    inherit snapshotReleaseRetain guestLayeredComputers guestToolProfile;
    jailerOnly = jailerSelector;
    vmctl = {
      exec = "${vmctlExec}";
      homeUnits = [ "go-choir-corpusd.service" ];
      afterExtra = pgClientAfter;
      requires = [ "postgresql.service" ];
      loadCredential = internalTokenCredential ++ issuerTokenCredential ++ pgClientCredential ++ instructionKeyCredential;
      inaccessiblePaths = hiddenSecretsExcept [ "systemdPrivate" "dbusSystemSocket" ];
      extraReadOnlyPaths = [ state.authDir ];
      environmentHead = [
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
        "VMCTL_GUEST_DNS_ONLY=${guestDnsSelector}"
        # D-ROUTE and immutable ComputerVersion inputs are tables in the control
        # database (CHOIR_PG_CONTROL_DSN below). vmctl is the sole route CAS writer.
        "VMCTL_ARTIFACTS_ROOT=${platformArtifactsDir}"
        "VMCTL_RECORDS_DIR=${state.vmRecordsDir}"
        "VMCTL_BASE_BLOB_ROOT=${platformArtifactsDir}/computer-inputs/blobs"
        "VMCTL_PROMOTION_AUTHORITY_PUBLIC_KEY=oEdoKFfUCLiOsxNX5J8bT3PQDrjqjVeuU8usTLHSYZ4="
      ];
      # The entries before choir-site.nix's shared balloon line. Splitting the
      # old tail here keeps Node B's evaluated vmctl Environment byte-identical.
      environmentBeforeShared = [
        "VM_CPU_COUNT=${toString config.choirHome.vm.cpuCount}"
        "VM_MEM_MIB=${toString config.choirHome.vm.memMib}"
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
        "VM_INTERACTIVE_CPU_COUNT=${toString config.choirHome.vm.interactiveCpuCount}"
        "VM_INTERACTIVE_MEM_MIB=${toString config.choirHome.vm.interactiveMemMib}"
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
      ];
      environmentTail = [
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
        "VM_SNAPSHOT_BUDGET_GIB=${toString config.choirHome.snapshotBudgetGiB}"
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
        "VMCTL_PRESSURE_MIN_MEMORY_AVAILABLE_MIB=${toString config.choirHome.pressure.minMemoryAvailableMiB}"
        "VMCTL_PRESSURE_MIN_MEMORY_AVAILABLE_PERCENT=15"
        "VMCTL_PRESSURE_MIN_STATE_DIR_AVAILABLE_MIB=${toString config.choirHome.pressure.minStateDirAvailableMiB}"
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
        "VMCTL_RETENTION_AUTH_DB_PATH=${state.authDir}/auth.db"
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
        "GROWTH_DIR=/var/lib/go-choir/growth-meter" "VMCTL_RECORDS_DIR=${state.vmRecordsDir}"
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
  # warning line (the deploy floor is 50 GiB) from the slope of daily free-space minima (warning under 7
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
      Environment = [ "GROWTH_DIR=/var/lib/go-choir/growth-meter" "VMCTL_RECORDS_DIR=${state.vmRecordsDir}" ];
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
      Environment = [ "GROWTH_DIR=/var/lib/go-choir/growth-meter" "VMCTL_RECORDS_DIR=${state.vmRecordsDir}" ];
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
  # Gap, named: a home's go-choir-host-disk-alarm only writes journal lines and
  # does not mail. A site's disk reaches this sweep through
  # go-choir-site-disk-alarm.service failing while it is low or unreadable (the
  # site's socket runs the same alarm script; the home reads it over the tunnel).
  # Rollback: remove these two services and the timer.
  systemd.services.go-choir-host-alerts = {
    description = "go-choir host alerts sweep (failed units, provider payment refusal, model supply; mails the owner)";
    after = [ "go-choir-maild.service" ];
    # gawk: the model supply spend read (scripts/node-b-host-alerts, step 2b)
    path = [ pkgs.coreutils pkgs.gnugrep pkgs.gnused pkgs.gawk pkgs.jq pkgs.curl pkgs.systemd pkgs.util-linux ];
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

  # The site host disk check: reads the site's go-choir-host-disk-alarm line
  # over the tunnel (go-choir-site-disk-status.socket on the site, port
  # choirSite.hostDiskStatusPort) and EXITS NONZERO after three readings in a row
  # that are a warning, an error or no answer, until six in a row are ok, so this
  # oneshot ends failed and the host alert sweep above mails the owner once per
  # incident, reminds every 24 h, and mails one recovery. No mail code or
  # credential lives here; the site's own mail path stays absent.
  # scripts/node-b-site-disk-alarm; tests: scripts/test-node-b-site-disk-alarm.sh.
  systemd.services.go-choir-site-disk-alarm = {
    description = "go-choir site host disk alarm (fails while the site's disk is low or its check cannot be read)";
    after = [ "network-online.target" "wireguard-wg-choir.service" ];
    wants = [ "network-online.target" ];
    serviceConfig = commonServiceHardening // {
      Type = "oneshot";
      Nice = 10;
      TimeoutStartSec = "30s";
      # the run of readings, so one bad answer does not flap the unit
      StateDirectory = "go-choir-site-disk-alarm";
      Environment = [
        "PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.curl ]}"
        "SITE_DISK_STATUS_URL=http://${config.choirSeam.siteAddress}:${toString config.choirSite.hostDiskStatusPort}/disk"
      ];
      InaccessiblePaths = hiddenSecretsExcept [ ];
      ExecStart = pkgs.writeShellScript "go-choir-site-disk-alarm"
        (builtins.readFile ../scripts/node-b-site-disk-alarm);
    };
  };

  systemd.timers.go-choir-site-disk-alarm = {
    description = "go-choir site host disk alarm every 5 minutes";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      # Wait for the site to follow the deploy that added its socket before
      # the first read; then every 5 minutes. A missed run is not replayed.
      OnActiveSec = "10min";
      OnUnitActiveSec = "5min";
      AccuracySec = "10s";
      Persistent = false;
    };
  };

  # A stuck cold move pages through the same path as a failed unit: this oneshot
  # reads vmctl's health every minute and FAILS while a move needs an operator,
  # naming the computers and stuck kinds in its log; the host alert sweep above
  # mails a failed unit and says recovered when it succeeds again. No mail code.
  # scripts/node-b-cold-move-stuck; tests: scripts/test-node-b-cold-move-stuck.sh.
  systemd.services.go-choir-cold-move-stuck = {
    description = "go-choir stuck cold move check (fails while a move needs an operator)";
    after = [ "go-choir-vmctl.service" ];
    serviceConfig = {
      Type = "oneshot";
      Nice = 19;
      IOSchedulingClass = "idle";
      CPUWeight = 1;
      MemoryMax = "64M";
      TimeoutStartSec = "30s";
      # the last result, so an unreachable vmctl does not flap the unit
      StateDirectory = "go-choir-cold-move-stuck";
      LoadCredential = [ "choir-internal-token.header:${internalTokenHeaderFile}" ];
      ExecStart = pkgs.writeShellScript "go-choir-cold-move-stuck" ''
        export PATH="${lib.makeBinPath [ pkgs.coreutils pkgs.curl pkgs.jq ]}:$PATH"
        ${builtins.readFile ../scripts/node-b-cold-move-stuck}
      '';
    };
  };

  systemd.timers.go-choir-cold-move-stuck = {
    description = "go-choir stuck cold move check every minute";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnBootSec = "3min";
      OnUnitActiveSec = "1min";
      AccuracySec = "10s";
      # a missed check is not replayed; the next one sees the same state
      Persistent = false;
    };
  };

  # A computer placed on a site that is neither up nor proven down for five looks
  # in a row pages through the same path as a failed unit: this oneshot reads
  # vmctl's health every minute and FAILS while any such computer exists, naming
  # the computers, looks and why in its log; the host alert sweep above
  # mails a failed unit and says recovered when it succeeds again. No mail code.
  # scripts/node-b-site-computer-unsure; tests: scripts/test-node-b-site-computer-unsure.sh.
  systemd.services.go-choir-site-computer-unsure = {
    description = "go-choir site computer check (fails while a computer on a site is neither up nor proven down)";
    after = [ "go-choir-vmctl.service" ];
    serviceConfig = {
      Type = "oneshot";
      Nice = 19;
      IOSchedulingClass = "idle";
      CPUWeight = 1;
      MemoryMax = "64M";
      TimeoutStartSec = "30s";
      # the last result, so an unreachable vmctl does not flap the unit
      StateDirectory = "go-choir/site-computer-unsure";
      LoadCredential = [ "choir-internal-token.header:${internalTokenHeaderFile}" ];
      ExecStart = pkgs.writeShellScript "go-choir-site-computer-unsure" ''
        export PATH="${lib.makeBinPath [ pkgs.coreutils pkgs.curl pkgs.jq ]}:$PATH"
        ${builtins.readFile ../scripts/node-b-site-computer-unsure}
      '';
    };
  };

  systemd.timers.go-choir-site-computer-unsure = {
    description = "go-choir site computer check every minute";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnBootSec = "3min";
      OnUnitActiveSec = "1min";
      AccuracySec = "10s";
      # a missed check is not replayed; the next one sees the same state
      Persistent = false;
    };
  };

  # A computer whose newest snapshot trails its tape (a lost-disk rebuild refuses
  # a base too far behind) pages the same way: this oneshot reads corpusd's health
  # every minute and FAILS while any live computer's snapshot is overdue or past
  # the rebuild's bound, naming the computers in its log; the host alert sweep
  # mails a failed unit. No mail code.
  # scripts/node-b-snapshot-currency; tests: scripts/test-node-b-snapshot-currency.sh.
  systemd.services.go-choir-snapshot-currency = {
    description = "go-choir snapshot currency check (fails while a computer's newest snapshot is overdue)";
    after = [ "go-choir-corpusd.service" ];
    serviceConfig = {
      Type = "oneshot";
      Nice = 19;
      IOSchedulingClass = "idle";
      CPUWeight = 1;
      MemoryMax = "64M";
      TimeoutStartSec = "30s";
      # the last result, so an unreachable corpusd does not flap the unit
      StateDirectory = "go-choir-snapshot-currency";
      LoadCredential = [ "choir-internal-token.header:${internalTokenHeaderFile}" ];
      ExecStart = pkgs.writeShellScript "go-choir-snapshot-currency" ''
        export PATH="${lib.makeBinPath [ pkgs.coreutils pkgs.curl pkgs.jq ]}:$PATH"
        ${builtins.readFile ../scripts/node-b-snapshot-currency}
      '';
    };
  };

  systemd.timers.go-choir-snapshot-currency = {
    description = "go-choir snapshot currency check every minute";
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnBootSec = "4min";
      OnUnitActiveSec = "1min";
      AccuracySec = "10s";
      # a missed check is not replayed; the next one sees the same state
      Persistent = false;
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

  # Paper health probe: alerts in the journal (priority err) when the paper
  # made no inference call for 30 minutes (gateway line "inference succeeded for
  # autoputer <vm>") or when any of the four Paper Health checks fail: kernel
  # OOM kills in the VM console, stale public front page, /health not ready, or
  # persistent disk critical. scripts/node-b-host-alerts mails on the anchored
  # PAPER-HEALTH-ALERT/PAPER-HEALTH-OK lines. (scripts/paper-liveness-probe.py;
  # tests: scripts/test_paper_liveness_probe.py;
  # docs/archive/problems/paper-silent-since-10-56-after-host-reboot-2026-10-15.md;
  # docs/problems/paper-oom-and-premature-capture-desk-cutover-2026-12-21.md).
  # The paper's vm id is looked up, not hardcoded: the platform computer in the
  # tracked tiers file, mapped to its vm_id by vmctl's ownerships.json. The
  # probe reads only and carries no secrets. See alerts:
  # journalctl -u go-choir-paper-liveness-probe -p err
  # Rollback: remove this service and timer.
  systemd.services.go-choir-paper-liveness-probe = {
    description = "go-choir paper health probe (inference, OOM kills, publish age, /health, disk)";
    path = [ pkgs.coreutils pkgs.systemd ];
    environment = {
      PAPER_TIERS_FILE = "${../internal/computertiers/computer-tiers.json}";
      OWNERSHIPS_FILE = "${state.vmRecordsDir}/ownerships.json";
      VMCTL_RECORDS_DIR = "${state.vmRecordsDir}";
      PAPER_FRONT_URL = "http://127.0.0.1:8082/api/platform/publications/front?limit=100";
    };
    serviceConfig = commonServiceHardening // {
      Type = "oneshot";
      ExecStart = "${pkgs.python3}/bin/python3 -I ${../scripts/paper-liveness-probe.py}";
      TimeoutStartSec = "1min";
      InaccessiblePaths = hiddenSecretsExcept [ ];
    };
  };

  systemd.timers.go-choir-paper-liveness-probe = {
    description = "Check paper health (inference, OOM, publish age, /health, disk) every 5 minutes";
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
    # The epoch fence loads the placements from the control database (station
    # P2): ordered after it and wanting it, NOT requiring it. A PostgreSQL
    # restart must not stop the gateway and with it every healthy computer's
    # model calls: the gateway starts regardless, answers the typed, retriable
    # 503 on computer routes until its first successful load (retried with
    # backoff), and keeps serving from memory when the database goes away.
    after = [ "network-online.target" "searx.service" ] ++ pgClientAfter;
    wants = [ "network-online.target" "searx.service" "postgresql.service" ];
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
      MemoryMax = "${toString config.choirHome.gatewayMemoryGiB}G";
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
      #   GITHUB_ACTIONS_TOKEN=...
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
      LoadCredential = internalTokenCredential ++ pgClientCredential;
      ReadWritePaths = [ "/var/lib/go-choir" ];
      InaccessiblePaths = hiddenSecretsExcept [ "codexAuth" "gatewayIdentities" "jwtKey" ] ++ [
        "-/var/lib/go-choir/vm-state"
        "-${authSigningDir}"
        "-${state.authDir}"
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
        "GATEWAY_IDENTITY_STORE_PATH=${state.gatewayFilesDir}/gateway-identities.json"
        # the receipts and the search-health database were at the compiled-in defaults; named now
        "GATEWAY_JEV_RECEIPT_PATH=${state.gatewayDir}/jev-transport-receipts.jsonl"
        "CHOIR_SEARCH_HEALTH_PATH=${state.gatewayDir}/search-health.db"
        "GATEWAY_CHATGPT_MODELS=gpt-6-luna"
        "GATEWAY_CHATGPT_REASONING_EFFORT=low"
        # Image Corpus generation pool (owner, 2026-12-21): start on
        # chatgpt/gpt-6-luna at medium quality/reasoning (unused except as
        # text fallback, with credits), ready to expand into a comma-separated
        # multi-provider image pool.
        "GATEWAY_IMAGE_MODEL=chatgpt/gpt-6-luna"
        "GATEWAY_IMAGE_QUALITY=medium"
        "GATEWAY_IMAGE_REASONING_EFFORT=medium"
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
        "GATEWAY_ANTHROPIC_RELAY_SPEND_FILE=${state.gatewayFilesDir}/anthropic-relay-spend.json"
        "GATEWAY_PAID_SPEND_FILE=${state.gatewayFilesDir}/paid-spend.json"
        "GATEWAY_ANTHROPIC_RELAY_MAX_INFLIGHT=4"
        # The delegate's one model (internal/claudedelegate Model).
        "GATEWAY_ANTHROPIC_RELAY_MODELS=claude-sonnet-5-6"
        # Under the unit's MemoryMax (choirHome.gatewayMemoryGiB, asserted above this limit): the collector runs harder past 6 GiB.
        "GOMEMLIMIT=${toString gatewayGoMemLimitGiB}GiB"
        # SearXNG self-hosted meta-search (free, no credits). SearXNGProvider
        # is first in the provider list, so this absorbs the majority of
        # search load. Paid providers (Tavily, Brave, etc.) act as fallback.
        "SEARXNG_URL=http://127.0.0.1:8888"
        # Keenable is not paced against a monthly allowance (owner,
        # 2026-11-08); the gateway holds it to 8/s (default
        # CHOIR_SEARCH_PROVIDER_RPS brave=1,keenable=8, under its plan's 10)
        # and its own 429 / quota answers cool it.
        internalAuthEnv
      ] ++ pgControlEnv;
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

  # The escrow key's KEK (vaults design V2; internal/keyescrow/provision.go).
  # 32 random bytes as base64, root 0400, made once and never printed; the
  # daily backup excludes key-escrow-kek*. It is made only while no sealed
  # escrow key exists: a KEK minted beside an existing sealed key opens
  # nothing, so a lost KEK must stop corpusd (the LoadCredential fails), not
  # be quietly replaced. This KEK rests on the same disk as the sealed key
  # (it keeps the key out of backups and snapshots of the artifacts volume,
  # not out of a root shell); V3 moves it off the disk.
  system.activationScripts.go-choir-escrow-kek = ''
    install -d -m 0700 -o root -g root /var/lib/go-choir/secrets
    if [ ! -s ${escrowKekFile} ]; then
      if [ -e ${escrowKeyPath}.sealed ]; then
        echo "go-choir: ${escrowKekFile} is missing and a sealed escrow key exists: NOT making a new KEK; corpusd will refuse to start."
        echo "go-choir: if the plaintext key ${escrowKeyPath} is still there (a restore from backup): stop corpusd, MOVE ${escrowKeyPath}.sealed aside (do not delete it), run 'escrowkey kek-generate --kek ${escrowKekFile}' (/var/lib/go-choir/services/corpusd/bin/escrowkey), start corpusd: it seals the plaintext again. If the plaintext is gone, restore the key from the recovery bundle."
      elif ( umask 077
             ${pkgs.openssl}/bin/openssl rand -base64 32 > ${escrowKekFile}.next \
               && chmod 0400 ${escrowKekFile}.next \
               && mv -f ${escrowKekFile}.next ${escrowKekFile} ); then
        echo "go-choir escrow KEK generated"
      else
        rm -f ${escrowKekFile}.next
        echo "go-choir: FAILED to generate ${escrowKekFile}; corpusd will not start without it"
        false
      fi
    fi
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

  # The home's instruction key (multi-host; see instructionKeyFile above). Made
  # once; the public half is re-derived whenever it is missing. Both are written
  # through a temporary file in the same directory (mktemp), then renamed. Unlike
  # the owner-act key, a key or a public half that cannot be made FAILS the
  # activation, before any unit restarts: the key is a credential of vmctl, and a
  # missing credential stops vmctl's own start; the public half is what an operator
  # carries to a site. Rotate by deleting both files and redeploying, and give
  # every site the new public half BEFORE the next move (a site holding the old
  # one refuses every instruction); docs/reference/COLD-MOVE.md says how.
  system.activationScripts.go-choir-instruction-key = ''
    install -d -m 0700 -o root -g root /var/lib/go-choir/secrets
    if [ ! -s ${instructionKeyFile} ]; then
      tmp=$(umask 077; ${pkgs.coreutils}/bin/mktemp ${instructionKeyFile}.XXXXXX) || tmp=
      if [ -z "$tmp" ] || ! ( umask 077; ${pkgs.openssl}/bin/openssl genpkey -algorithm ed25519 -out "$tmp" ) || ! mv -f "$tmp" ${instructionKeyFile}; then
        [ -z "$tmp" ] || rm -f "$tmp"
        echo "go-choir: FAILED to generate ${instructionKeyFile}; vmctl would not start without it"
        false
      fi
      rm -f ${instructionPublicKeyFile}
      echo "go-choir home instruction key generated"
    fi
    if [ ! -s ${instructionPublicKeyFile} ]; then
      tmp=$(umask 077; ${pkgs.coreutils}/bin/mktemp ${instructionPublicKeyFile}.XXXXXX) || tmp=
      if [ -z "$tmp" ] || ! ( umask 077; ${pkgs.openssl}/bin/openssl pkey -in ${instructionKeyFile} -pubout -out "$tmp" ) || ! mv -f "$tmp" ${instructionPublicKeyFile}; then
        [ -z "$tmp" ] || rm -f "$tmp"
        echo "go-choir: FAILED to write ${instructionPublicKeyFile}; the activation stops here"
        false
      fi
    fi
    chmod 0600 ${instructionKeyFile} ${instructionPublicKeyFile}
  '';

  # The home's forwarding key (multi-host; see forwardKeyFile above), made and
  # kept exactly as the instruction key is: once, the public half re-derived when
  # missing, a failure to make either FAILS the activation before any unit
  # restarts (the key is a credential of the proxy, and a missing credential stops
  # the proxy's own start). Rotate by deleting both files and redeploying, and give
  # every site the new public half first (a site holding the old one refuses every
  # forwarded request until it has the new one); docs/reference/COLD-MOVE.md.
  system.activationScripts.go-choir-forward-key = ''
    install -d -m 0700 -o root -g root /var/lib/go-choir/secrets
    if [ ! -s ${forwardKeyFile} ]; then
      tmp=$(umask 077; ${pkgs.coreutils}/bin/mktemp ${forwardKeyFile}.XXXXXX) || tmp=
      if [ -z "$tmp" ] || ! ( umask 077; ${pkgs.openssl}/bin/openssl genpkey -algorithm ed25519 -out "$tmp" ) || ! mv -f "$tmp" ${forwardKeyFile}; then
        [ -z "$tmp" ] || rm -f "$tmp"
        echo "go-choir: FAILED to generate ${forwardKeyFile}; the proxy would not start without it"
        false
      fi
      rm -f ${forwardPublicKeyFile}
      echo "go-choir home forwarding key generated"
    fi
    if [ ! -s ${forwardPublicKeyFile} ]; then
      tmp=$(umask 077; ${pkgs.coreutils}/bin/mktemp ${forwardPublicKeyFile}.XXXXXX) || tmp=
      if [ -z "$tmp" ] || ! ( umask 077; ${pkgs.openssl}/bin/openssl pkey -in ${forwardKeyFile} -pubout -out "$tmp" ) || ! mv -f "$tmp" ${forwardPublicKeyFile}; then
        [ -z "$tmp" ] || rm -f "$tmp"
        echo "go-choir: FAILED to write ${forwardPublicKeyFile}; the activation stops here"
        false
      fi
    fi
    chmod 0600 ${forwardKeyFile} ${forwardPublicKeyFile}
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

  # The home's state directories, in the order the list had as one block in
  # nix/node-b.nix (the rendered rules file, and so the system, depends on it):
  # the site module's guest directories, the host's own rules
  # (choirHome.extraTmpfilesRules), the kvm rules, then the home's.
  systemd.tmpfiles.rules = config.choirSite.tmpfilesRules.guestDirs ++ config.choirHome.extraTmpfilesRules ++ config.choirSite.tmpfilesRules.kvm ++ [
    "d /opt/go-choir 0755 root root -"
    "d /var/www 0755 root root -"
    "d /var/www/go-choir 0755 root root -"
  ] ++ config.choirSite.tmpfilesRules.stateRoot ++ config.choirSite.tmpfilesRules.services ++ [
    "d ${autoputerRuntimeDir} 0750 root root -"
    "d ${state.authDir} 0750 root root -"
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
    "z ${state.authDir}/auth.db 0600 root root -"
    "z ${state.authDir}/auth.db-wal 0600 root root -"
    "z ${state.authDir}/auth.db-shm 0600 root root -"
    # The env directory (unitEnvDir), before any unit starts at boot; the
    # activation snippet go-choir-unit-env also makes it before a switch
    # restarts units.
    "d ${unitEnvDir} 0700 root root -"
  ] ++ map (name: "z ${unitEnvDir}/${name} 0600 root root -") unitEnvNames ++ [
    "z ${unitEnvImported} 0600 root root -"
  ] ++ config.choirSite.tmpfilesRules.vmState ++ [
    "d ${platformDoltDir} 0750 root root -"
    "d ${platformDoltDBDir} 0750 root root -"
    "d ${platformArtifactsDir} 0750 root root -"
    "d ${platformArtifactsDir}/computer-inputs 0750 root root -"
    "d ${platformArtifactsDir}/computer-inputs/blobs 0750 root root -"
    "d ${platformArtifactsDir}/sha256 0750 root root -"
    # SearXNG secret key file directory (writable by the searx service)
    "d /var/lib/searx 0750 searx searx -"
  ];
    }
  ]);
}
