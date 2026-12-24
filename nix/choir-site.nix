# The lines that make a host able to RUN computers: Firecracker and its
# jailer, the VM slice, vmctl's unit, the guest image and kernel of the
# current release, the guest-release directories, KVM's posture. Factored out
# of node-b.nix (multi-host design, docs/design/multi-host-2026-12-02.md
# sections 1 and 7.1, station N1) so Node B and Node A import the same lines.
#
# Node B imports this from node-b.nix. Node A imports it by path from the
# go-choir flake input, together with nix/choir-site-pins.nix (the kernel and
# Firecracker pins; flake.nix is on the guest floor and is not edited for
# this). A warm move of a computer between hosts needs both hosts on the
# same kernel and the same Firecracker.
#
# What the two hosts truly differ in is a parameter below; nothing else is.
# The options without a default are the ones Node B must say outright, so a
# later change here cannot change Node B without an error or a diff.
#
# HOW TO PROVE "NODE B UNCHANGED" for any edit to this file, node-b.nix or
# choir-site-pins.nix (a recorded value would change with every commit, so
# there is no gate for it; the reviewer runs this, in the lane, on a tree
# that differs from the base only by the edit under review, with a trivial
# tracked change in docs/ on the base side so both sides carry the same
# "-dirty" revision, which the guest release files embed):
#   nix develop -c bash -c 'nix eval --raw \
#     .#nixosConfigurations.go-choir-b.config.system.build.toplevel.drvPath'
# on the base, then the same on the edited tree; the two lines must be
# identical. If they differ: nix shell nixpkgs#nix-diff -c nix-diff <a> <b>.
#
# Arguments, from specialArgs: guestImage and guestImageLayered, the host
# system's guest images (null leaves the release steps out).
# Memoize the zero-argument service-images import at module-file scope so
# repeated extendModules / nixosSystem evaluations in a single nix eval share
# one lazy evaluation of flake.lock's pinned service images instead of
# re-importing nixpkgs and re-evaluating every service VM per module instance.
let
  defaultServiceImages = import ./service-images.nix { };
in
{ config, lib, pkgs, guestImage ? null, guestImageLayered ? null, ... }:
let
  cfg = config.choirSite;
  paths = import ./choir-home-paths.nix;
  internalTokenHeaderFile = paths.internalTokenHeaderFile;

  # Where this host's controller answers the host's own units (disk sweep,
  # release retention). On home it is loopback 8083, as it always was; on a
  # site the relay owns 127.0.0.1:8083 and the controller is on the tunnel
  # address (choirSeam.vmctlOverTunnel), so the units must say so. A site
  # stand-in with no tunnel controller port named keeps loopback explicitly in
  # GO_CHOIR_VMCTL_URL rather than failing evaluation.
  vmctlUrl =
    if cfg.isHome then "http://127.0.0.1:8083"
    else if config.choirSeam.vmctlPort == null then "http://127.0.0.1:8083"
    else "http://${config.choirSeam.siteAddress}:${toString config.choirSeam.vmctlPort}";

  # The host-local, root-only unix socket a site's own units use for the
  # read-only guest-releases route. systemd makes its directory 0700
  # (RuntimeDirectory=go-choir-vmctl on the non-home vmctl unit), vmctl creates
  # the socket 0600 inside it, and the socket is never part of the tunnel mux.
  # Home does not set it: its retention unit reads loopback 8083 as before.
  siteLocalSocket = "/run/go-choir-vmctl/local.sock";

  # A host that is not home generates its own secrets (below). vmctl gets
  # what it needs by LoadCredential, read-only, as on Node B (systemd reads
  # the file outside the unit's mount namespace), and the directories are
  # hidden from the unit and from every VMM it starts. The site signing key
  # is for the relay of station N2, not for vmctl: vmctl never sees it.
  # With no guest image the activation script never makes the guest link,
  # and a ReadOnlyPaths entry for a missing path fails the unit's namespace
  # setup: optional ("-") then. With an image the entry stays as it always
  # was (Node B's unit is byte-identical).
  guestLinkOptional = lib.optionalString (guestImage == null) "-";

  # vmctl's lines from the hardware profile (empty when none is stated, and on
  # an NVMe or SSD home: Node B's unit is byte-identical).
  profile = config.choirHostProfile.derived;
  profileEnv = lib.optionals (profile != null) (
    lib.optional (profile.guestWriteMiBps != null) "VMCTL_JAILER_IO_WRITE_MIBPS=${toString profile.guestWriteMiBps}"
    ++ lib.optionals (!cfg.isHome) [
      "VMCTL_PRESSURE_MIN_MEMORY_AVAILABLE_MIB=${toString profile.pressure.minMemoryAvailableMiB}"
      "VMCTL_PRESSURE_MIN_STATE_DIR_AVAILABLE_MIB=${toString profile.pressure.minStateDirAvailableMiB}"
    ]);
  siteSecretsUnit = lib.optionals (!cfg.isHome) [ "go-choir-site-secrets.service" "go-choir-site-key.service" ];
  siteCredential = lib.optional (!cfg.isHome) "choir-internal-token:/var/lib/go-choir/secrets/internal-service-token";
  siteHidden = lib.optionals (!cfg.isHome) [ "/var/lib/go-choir/secrets" "/var/lib/go-choir/site" ];

  # Release materialization (scripts/node-b-guest-release-*; tests:
  # scripts/test-node-b-guest-release-retention.sh).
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
      export GO_CHOIR_GUEST_RELEASE_DEDUPE="${guestReleaseDedupe}"${lib.optionalString (!cfg.isHome) "\n      export GO_CHOIR_VMCTL_UNIX_SOCKET=\"${siteLocalSocket}\""}
      ${builtins.readFile ../scripts/node-b-guest-release-retention}
    '';
  # Store retention, the one place that decides which system generations and
  # builder-release GC roots stay (scripts/node-b-nix-retention; tests:
  # scripts/test-node-b-nix-retention.sh;
  # docs/problems/node-b-nix-store-and-host-disk-policy-2026-10-22.md).
  # Called by go-choir-nix-gc, node-b.nix's disk-gc sweep and the deploy
  # preflight; each runs `nix store gc` after it. Enforce (owner, 2026-10-23)
  # keeps the newest 2 system generations and unroots builder-release roots
  # past the newest 2 and 7 days; the observe mode (the legacy +4, logging
  # only) is the rollback.
  nixRetention = pkgs.writeShellScript "go-choir-nix-retention"
    (builtins.readFile ../scripts/node-b-nix-retention);

  # Host disk alarm, shared by both servers (scripts/node-b-host-disk-alarm;
  # tests: scripts/test-node-b-host-disk-alarm.sh). Node B's 476 GiB state
  # disk keeps its 60/20 GiB warning and 24/10 GiB error lines (10 GiB above
  # the 50 GiB deploy floor, nix min-free 24, go-choir-btrfs-headroom 30).
  # A site's root is 953 GiB (Node A on 2026-12-23; 863 GiB of unpruned guest
  # releases at 17 GiB free before it filled), so the same fractions of disk
  # are 120/40 and 48/20 GiB: the warning fires about a day and a half before
  # full at the ~65 GiB/day the 3.26 GiB release-per-deploy leak grew, and
  # the error still leaves time for the 30-minute release retention and a
  # deploy. The thresholds are environment values, never script copies.
  hostDiskThresholds = if cfg.isHome then [
    "HOST_DISK_WARN_FREE_GIB=60"
    "HOST_DISK_WARN_UNALLOC_GIB=20"
    "HOST_DISK_ERR_FREE_GIB=24"
    "HOST_DISK_ERR_UNALLOC_GIB=10"
  ] else [
    "HOST_DISK_WARN_FREE_GIB=120"
    "HOST_DISK_WARN_UNALLOC_GIB=40"
    "HOST_DISK_ERR_FREE_GIB=48"
    "HOST_DISK_ERR_UNALLOC_GIB=20"
  ];
  hostDiskToolsPath = lib.makeBinPath [ pkgs.coreutils pkgs.gawk pkgs.btrfs-progs ];
  hostDiskAlarmScript = pkgs.writeShellScript "go-choir-host-disk-alarm"
    (builtins.readFile ../scripts/node-b-host-disk-alarm);
  hostDiskAlarmEnvironment = [ "PATH=${hostDiskToolsPath}" ] ++ hostDiskThresholds;
  siteDiskStatusScript = pkgs.writeShellScript "go-choir-site-disk-status"
    (builtins.readFile ../scripts/node-b-host-disk-status);

  # Service VMs (station S4, docs/design/service-vm-build-plan-2026-12-06.md).
  # The images are built from the revisions flake.lock pins (nix/service-images.nix),
  # never from this host's nixpkgs, so every host computes one release id per
  # image. The set is forced only when a service is declared.
  serviceImages = defaultServiceImages;
  declared = cfg.services;
  # The services this host runs: the ones whose site is this site.
  onThisSite = lib.filterAttrs (_: s: cfg.siteId != null && s.site == cfg.siteId) declared;
  imageId = name: serviceImages.${name}.id;
  maxOf = v: m: if m == null then v else m;
  # The reach of a declaration as the contract's JSON (internal/servicecontract
  # ServiceReach, revision 7): only what is asked, ports sorted and unique, and
  # {} for none. One declaration renders home's catalog row and the site's
  # ceiling alike, so the two cannot disagree.
  reachOf = s:
    lib.optionalAttrs s.reach.dns { dns = true; }
    // lib.optionalAttrs (s.reach.publicTcp != [ ]) { public_tcp = lib.unique (lib.sort builtins.lessThan s.reach.publicTcp); }
    // lib.optionalAttrs (s.reach.hostTcp != [ ]) { host_tcp = lib.unique (lib.sort builtins.lessThan s.reach.hostTcp); };
  httpIngressOf = s:
    if s.httpIngress == null then null else {
      guest_port = s.httpIngress.guestPort;
      host_port = s.httpIngress.hostPort;
    };
  # Services on this host that also declare a public Caddy virtual host.
  onThisSitePublicIngress = lib.filterAttrs (_: s: s.httpIngress != null && s.httpIngress.publicHost != null) onThisSite;
  renderServiceWellKnown = path: body: ''
    handle /.well-known/${path} {
      header Content-Type application/json
      header Access-Control-Allow-Origin *
      respond `${body}` 200
    }
  '';
  renderServiceDenyPath = path: ''
    handle ${path} {
      respond "forbidden" 403
    }
  '';
  renderServiceAllowPath = hostPort: path: ''
    handle ${path} {
      reverse_proxy 127.0.0.1:${toString hostPort}
    }
  '';
  renderServiceCaddyExtra = s:
    let
      ing = s.httpIngress;
      wkKeys = lib.sort builtins.lessThan (builtins.attrNames ing.wellKnown);
      wkBlocks = lib.concatMapStrings (k: renderServiceWellKnown k ing.wellKnown.${k}) wkKeys;
      denyBlocks = lib.concatMapStrings renderServiceDenyPath ing.denyPaths;
      extra = lib.optionalString (ing.extraConfig != "") (ing.extraConfig + "\n");
      allowBlocks = lib.concatMapStrings (renderServiceAllowPath ing.hostPort) ing.allowPaths;
      fallback =
        if ing.allowPaths == [ ] then ''
          handle {
            reverse_proxy 127.0.0.1:${toString ing.hostPort}
          }
        '' else ''
          handle {
            respond "not found" 404
          }
        '';
    in ''
      ${wkBlocks}${denyBlocks}${extra}${allowBlocks}${fallback}
    '';
  serviceIngressVhosts = lib.listToAttrs (lib.mapAttrsToList (_: s: {
    name = s.httpIngress.publicHost;
    value = {
      logFormat = ''
        output stderr
        format json
      '';
      extraConfig = renderServiceCaddyExtra s;
    };
  }) onThisSitePublicIngress);
  serviceIngressEdgeHosts = lib.listToAttrs (lib.mapAttrsToList (name: s: {
    name = s.httpIngress.publicHost;
    value = {
      service = name;
      upstream = "127.0.0.1:${toString s.httpIngress.hostPort}";
      denyPaths = s.httpIngress.denyPaths;
      allowPaths = s.httpIngress.allowPaths;
      wellKnown = s.httpIngress.wellKnown;
      extraConfig = renderServiceCaddyExtra s;
    };
  }) onThisSitePublicIngress);
  # The site's own ceiling file (VMCTL_SERVICE_CEILING, default
  # /etc/choir/service-ceiling.json; internal/servicecontract.ServiceCeilingFile),
  # rendered from the option set home's catalog is rendered from.
  ceilingFile = builtins.toJSON {
    schema = 1;
    budget = {
      mem_mib = cfg.serviceBudget.memMiB;
      disk_gib = cfg.serviceBudget.diskGiB;
      min_free_disk_gib = cfg.serviceBudget.minFreeDiskGiB;
      min_free_mem_mib = cfg.serviceBudget.minFreeMemMiB;
    };
    services = lib.mapAttrs (name: s: {
      image = imageId name;
      max_vcpu = maxOf s.vcpu s.maxVcpu;
      max_mem_mib = maxOf s.memMiB s.maxMemMiB;
      max_disk_gib = maxOf s.diskGiB s.maxDiskGiB;
    }
    # Omitted when empty: the file of a site that declares only the probe is
    # byte for byte what it was before revision 7.
    // lib.optionalAttrs (reachOf s != { }) { reach = reachOf s; }
    // lib.optionalAttrs (s.secrets != [ ]) { secrets = lib.unique (lib.sort builtins.lessThan s.secrets); }
    // lib.optionalAttrs (httpIngressOf s != null) { http_ingress = httpIngressOf s; }) onThisSite;
  };
  # Home's catalog (internal/servicecontract.CatalogFile): every field is
  # required in every row.
  catalogFile = builtins.toJSON {
    schema = 1;
    services = lib.mapAttrsToList (name: s: {
      inherit name;
      image = imageId name;
      inherit (s) site;
      vcpu = s.vcpu;
      mem_mib = s.memMiB;
      disk_gib = s.diskGiB;
      guest_port = s.guestPort;
      persistence = "cache";
      reach = reachOf s;
      desired = "running";
    } // lib.optionalAttrs (httpIngressOf s != null) { http_ingress = httpIngressOf s; }) declared;
  };
  serviceReleaseRetention = pkgs.writeShellScript "go-choir-service-release-retention"
    ''
      export PATH="${lib.makeBinPath [ pkgs.coreutils pkgs.gnugrep pkgs.jq pkgs.findutils ]}:$PATH"
      ${builtins.readFile ../scripts/node-b-service-release-retention}
    '';

  # Common systemd service hardening, shared with node-b.nix's other units
  # through cfg.serviceHardening.
  serviceHardening = {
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
  # State directories and the KVM node, in groups (cfg.tmpfilesRules).
  tmpfilesRules = {
    # D2 S2: guest release directories (root-owned; vmctl reads them read-only).
    guestDirs = [
      "d /var/lib/go-choir/guest-releases 0755 root root -"
      "d /var/lib/go-choir/guest-bases 0755 root root -"
      "d /var/lib/go-choir/guest-tools 0755 root root -"
      # Service VM images (station S4): beside, never inside, guest-releases, on
      # the same filesystem (the materialize script copies by reflink).
      "d /var/lib/go-choir/service-releases 0755 root root -"
      # The site's own service secrets (station W2, design 6.1): put there by the
      # owner, read by vmctl alone (read-only), never in the repository.
      "d /var/lib/go-choir/service-secrets 0700 root root -"
    ];
    # KSM off (SEC-09; review N4): merged pages across guests are a
    # cross-tenant side channel. 2 stops ksmd and unmerges what it merged.
    # Firecracker does not madvise guest memory MERGEABLE, so nothing was
    # merged; this makes the posture explicit. Rollback: drop the line.
    # /dev/kvm 0660 root:kvm, not systemd's 0666 (NET-07): direct VMMs run
    # as root and jailed VMMs get their own device node from the jailer, so
    # no other local user needs KVM. Rollback: drop the line and the udev
    # rule in this module.
    kvm = [
      "w /sys/kernel/mm/ksm/run - - - - 2"
      "z /dev/kvm 0660 root kvm -"
    ];
    stateRoot = [ "d /var/lib/go-choir 0750 root root -" ];
    services = [ "d /var/lib/go-choir/services 0755 root root -" ];
    vmState = [ "d /var/lib/go-choir/vm-state 0750 root root -" ];
  };
in
{
  # The S3 repository check: the same restic, wrapper and unit on every host that
  # imports this file, which both servers do (station B1); and PostgreSQL's standby and WAL archive (station P1).
  # and the hardware profile: what the server is made of, and the build, admission and disk knobs
  # computed from it (nix/choir-site-profile.nix).
  imports = [ ./choir-site-tools.nix ./choir-site-s3-backup.nix ./choir-site-pg-replication.nix ./choir-site-profile.nix ];

  options.choirSite = {
    isHome = lib.mkOption {
      type = lib.types.bool;
      description = ''
        Whether this host is also home: the host that holds the cloud's
        control database, tape, sessions and gateway. A home host lays out
        its own state directories and secrets (node-b.nix does, in its own
        order); a site that is not home gets them from this module.
      '';
    };
    siteId = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      description = ''
        The site's name (node-a). Null leaves the host unnamed, which is Node
        B until the sites table (station P1) names it; naming it here would
        change its evaluated system. When set: vmctl gets VMCTL_SITE_ID, the
        host writes /etc/choir/site-id, and a site signing key is generated
        on the host at first boot (never in the repository or the store).
      '';
    };
    services = lib.mkOption {
      default = { };
      description = ''
        The service VMs this cloud declares (station S4). One declaration
        renders both home's catalog (/etc/choir/service-catalog.json, on home)
        and the ceiling file of the site that runs the service (/etc/choir/
        service-ceiling.json, with the id of the image this commit builds for
        it), so the two cannot disagree. A service declared is a service run:
        home places it on its site and starts it. The attribute name must be
        a file nix/services/<name>.nix, which defines the image.
      '';
      type = lib.types.attrsOf (lib.types.submodule {
        options = {
          site = lib.mkOption { type = lib.types.strMatching ".+"; description = "The id of the site that runs it (choirSite.siteId there)."; };
          vcpu = lib.mkOption { type = lib.types.ints.between 1 8; default = 1; };
          memMiB = lib.mkOption { type = lib.types.ints.between 128 8192; default = 256; };
          diskGiB = lib.mkOption { type = lib.types.ints.between 1 256; default = 1; };
          guestPort = lib.mkOption { type = lib.types.ints.between 1024 65535; default = 8085; };
          maxVcpu = lib.mkOption { type = lib.types.nullOr (lib.types.ints.between 1 8); default = null; description = "The site's ceiling; null is vcpu."; };
          maxMemMiB = lib.mkOption { type = lib.types.nullOr (lib.types.ints.between 128 8192); default = null; description = "The site's ceiling; null is memMiB."; };
          maxDiskGiB = lib.mkOption { type = lib.types.nullOr (lib.types.ints.between 1 256); default = null; description = "The site's ceiling; null is diskGiB."; };
          reach = {
            dns = lib.mkOption { type = lib.types.bool; default = false; description = "TCP and UDP port 53 forwarded to public addresses (contract revision 7). Rendered into the catalog row and, as the ceiling, into the site's file."; };
            publicTcp = lib.mkOption { type = lib.types.listOf (lib.types.enum [ 80 443 ]); default = [ ]; description = "Public TCP ports the service may reach: only 80 and 443 in revision 7 (internal/servicecontract ServiceReach.Validate)."; };
            hostTcp = lib.mkOption { type = lib.types.listOf (lib.types.enum [ 8082 ]); default = [ ]; description = "Host loopback TCP ports this service may reach via its tap's /30 host address DNAT: only 8082 (the home proxy, for services running on home that cannot hairpin to choir.news:443)."; };
          };
          secrets = lib.mkOption {
            type = lib.types.listOf (lib.types.strMatching "[a-z][a-z0-9-]{1,30}");
            default = [ ];
            description = ''
              Names of the secrets the SITE holds for this service, under
              /var/lib/go-choir/service-secrets/<service>/<name> (design 6.1).
              Names only: rendered into the site's ceiling file and never into
              home's catalog, and never a value.
            '';
          };
          httpIngress = lib.mkOption {
            default = null;
            description = ''
              Optional inbound HTTP ingress for this service VM (station S7).
              Distinct from guestPort (the health responder): the host opens its
              per-tap firewall only to guestPort (TCP), binds a stable loopback
              listener at 127.0.0.1:<hostPort>, and optionally emits a Caddy
              virtual host for publicHost reverse-proxying to 127.0.0.1:<hostPort>.
            '';
            type = lib.types.nullOr (lib.types.submodule {
              options = {
                guestPort = lib.mkOption {
                  type = lib.types.ints.between 1024 65535;
                  description = "TCP port inside the service VM serving HTTP traffic (must differ from the service's health guestPort).";
                };
                hostPort = lib.mkOption {
                  type = lib.types.ints.between 1024 65535;
                  description = "Loopback TCP port on the host (127.0.0.1:<hostPort>) forwarded to <guestIP>:<guestPort>. Unique per site.";
                };
                publicHost = lib.mkOption {
                  type = lib.types.nullOr (lib.types.strMatching "[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+");
                  default = null;
                  description = "Optional public hostname for which Caddy reverse-proxies to 127.0.0.1:<hostPort> on whichever host runs this service.";
                };
                denyPaths = lib.mkOption {
                  type = lib.types.listOf (lib.types.strMatching "/[^ \t\n\r{}\"]*");
                  default = [ ];
                  description = "Optional path patterns (e.g. /_synapse/admin/*) answered 403 before reverse_proxy on publicHost.";
                };
                allowPaths = lib.mkOption {
                  type = lib.types.listOf (lib.types.strMatching "/[^ \t\n\r{}\"]*");
                  default = [ ];
                  description = "Optional path patterns (e.g. /_matrix/*) forwarded to 127.0.0.1:<hostPort> on publicHost; when non-empty, all other unmatched paths answer 404.";
                };
                wellKnown = lib.mkOption {
                  type = lib.types.attrsOf lib.types.str;
                  default = { };
                  description = "Optional /.well-known/<key> static JSON responses (e.g. matrix/server, matrix/client) served directly by Caddy on publicHost with CORS.";
                };
                extraConfig = lib.mkOption {
                  type = lib.types.lines;
                  default = "";
                  description = "Optional additional Caddy directives placed before the default reverse_proxy handle on publicHost.";
                };
              };
            });
          };
        };
      });
    };
    serviceIngressHosts = lib.mkOption {
      type = lib.types.attrs;
      readOnly = true;
      default = serviceIngressEdgeHosts;
      description = "Read-only map of publicHost -> ingress metadata for services running on this host that declare httpIngress.publicHost.";
    };
    hostDiskStatusPort = lib.mkOption {
      type = lib.types.port;
      readOnly = true;
      default = 8095;
      description = ''
        The TCP port on a site's tunnel address where it answers the home's
        host disk status read (go-choir-site-disk-status). One constant so the
        site's socket, the site's tunnel firewall rule and the home's poll URL
        cannot disagree; never a relay, ingress or vmctl port. Node B's home
        poll reads it over the tunnel; a site's own units never call it.
      '';
    };
    serviceBudget = {
      memMiB = lib.mkOption { type = lib.types.ints.positive; default = 8192; description = "The sum of MemMiB plus the VMM overhead over starting and running services."; };
      diskGiB = lib.mkOption { type = lib.types.ints.positive; default = 64; description = "The sum of the virtual data disks."; };
      minFreeDiskGiB = lib.mkOption { type = lib.types.ints.unsigned; default = 20; description = "Free space the state filesystem keeps after a start."; };
      minFreeMemMiB = lib.mkOption { type = lib.types.ints.unsigned; default = 4096; description = "MemAvailable kept after a start."; };
    };
    snapshotReleaseRetain = lib.mkOption {
      type = lib.types.bool;
      description = "D2: keep the outgoing guest image as a release directory at every switch (node-b.nix has the rationale).";
    };
    guestLayeredComputers = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      description = "The computers that launch the layered guest image (VM_GUEST_LAYERED_COMPUTERS).";
    };
    guestToolProfile = lib.mkOption {
      type = lib.types.str;
      description = "Which tool layers a layered computer gets (VM_GUEST_TOOL_PROFILE).";
    };
    jailerOnly = lib.mkOption {
      type = lib.types.str;
      description = "The computers the jailer launches (VMCTL_JAILER_ONLY). Node B names its classes and the paper; a site names its own (no default: say it).";
    };
    vmctl = {
      exec = lib.mkOption {
        type = lib.types.str;
        description = "vmctl's ExecStart: the program that runs vmctl.";
      };
      homeUnits = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
        description = "Units on the same host that vmctl wants and starts after (corpusd, on the home).";
      };
      afterExtra = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
        description = "More units vmctl starts after (the control database, on the home).";
      };
      requires = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
        description = "Units vmctl requires.";
      };
      loadCredential = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
        description = "vmctl's LoadCredential entries.";
      };
      inaccessiblePaths = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
        description = "Paths hidden from vmctl and every VMM it starts (host secrets).";
      };
      extraReadOnlyPaths = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
        description = "Read-only paths vmctl has beside the guest and service directories (the home's auth directory).";
      };
      environmentHead = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        description = "vmctl's environment before this module's site block.";
      };
      environmentTail = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        description = "vmctl's environment after this module's site block (the host's own policy).";
      };
      environmentBeforeShared = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
        description = "vmctl's environment entries placed just before this module's shared tail entry (Node B's memory and health settings, so Node B's unit stays byte-identical).";
      };
    };
    serviceHardening = lib.mkOption {
      type = lib.types.attrs;
      readOnly = true;
      internal = true;
      default = serviceHardening;
      description = "The hardening node-b.nix applies to every go-choir unit.";
    };
    guestReleaseDedupe = lib.mkOption {
      type = lib.types.package;
      readOnly = true;
      internal = true;
      default = guestReleaseDedupe;
      description = "The release dedupe program (the release retention unit runs it too).";
    };
    guestReleaseMaterialize = lib.mkOption {
      type = lib.types.package;
      readOnly = true;
      internal = true;
      default = guestReleaseMaterialize;
      description = "The release materialize program.";
    };
    guestReleaseRetention = lib.mkOption {
      type = lib.types.package;
      readOnly = true;
      internal = true;
      default = guestReleaseRetention;
      description = "The guest release retention program (the retention unit and node-b.nix's disk sweep run it).";
    };
    nixRetention = lib.mkOption {
      type = lib.types.package;
      readOnly = true;
      internal = true;
      default = nixRetention;
      description = "The Nix store and generation retention program (the nix-gc unit, node-b.nix's disk sweep and the deploy preflight run it).";
    };
    vmctlUrl = lib.mkOption {
      type = lib.types.str;
      readOnly = true;
      internal = true;
      default = vmctlUrl;
      description = "This host's controller URL for its own units (loopback on home, the tunnel address on a site).";
    };
    tmpfilesRules = lib.mkOption {
      type = lib.types.attrsOf (lib.types.listOf lib.types.str);
      readOnly = true;
      internal = true;
      default = tmpfilesRules;
      description = ''
        The state directories and the KVM node, in groups. node-b.nix places
        each group where its own list has always had it (the order of that
        list is part of Node B's evaluated system); a site that is not home
        gets them all from this module.
      '';
    };
  };

  config = lib.mkMerge [
    # The probe service (station S6 of docs/design/service-vm-build-plan-
    # 2026-12-06.md): a workload that does nothing, so the service VM kind is
    # proved on staging without a tenant. It is declared HERE because this file
    # is the one both hosts import: Node B from node-b.nix and Node A, by path
    # from the go-choir input, together with nix/choir-site-pins.nix and
    # nix/choir-site-seam.nix (Node A's own configuration is private and does
    # not import nix/choir-host.nix). One declaration renders home's catalog
    # (on home) and the site's ceiling and image (on node-a), so the two cannot
    # disagree and Node A's configuration needs no edit. Transcription waits on
    # the service VM working (owner, 2026-12-08). node-a is a site while
    # nix/home.nix names node-b; a home runs no service yet (S5b).
    { choirSite.services.probe = { site = "node-a"; }; }
    # Matrix homeserver service VMs (Scripta cross-node federation):
    #   - matrix-tuwunel on node-a (matrix-a.choir-ip.com): 2 vCPU, 512 MiB, 4 GiB disk.
    #     Fits Node A's default 8192 MiB service budget alongside probe (320) and
    #     podcast-worker (6208): 320 + 576 + 6208 = 7104 MiB; disk 1 + 4 + 8 = 13 of 64 GiB.
    #   - matrix-synapse on node-b (matrix-b.choir-ip.com): 2 vCPU, 1024 MiB, 8 GiB disk
    #     (local PostgreSQL 17 + Synapse). Fits Node B's 6144 MiB budget alongside
    #     podcast-worker-b (4672): 1088 + 4672 = 5760 MiB; disk 8 + 8 = 16 of 64 GiB.
    # Both use 443-only federation via .well-known, distinct health guestPorts (8090 / 8091)
    # from httpIngress.guestPort (8008), block /_synapse/admin/* publicly (403), proxy only
    # /_matrix/*, return 404 on unrelated root paths, and read runtime secrets from
    # /var/lib/go-choir/service-secrets/<service>/{login-jwt-pub,registration-shared-secret}.
    # Declared BEFORE the podcast worker block so scripts/test-podcast-worker-eval.py's
    # slice between "# The podcast worker (station W4" and "assertions = [{" removes only
    # podcast-worker when checking Node B invariance.
    {
      choirSite.services.matrix-tuwunel = {
        site = "node-a";
        vcpu = 2;
        memMiB = 512;
        diskGiB = 4;
        guestPort = 8090;
        reach = { dns = true; publicTcp = [ 80 443 ]; };
        secrets = [ "login-jwt-pub" "registration-shared-secret" ];
        httpIngress = {
          guestPort = 8008;
          hostPort = 18008;
          publicHost = "matrix-a.choir-ip.com";
          denyPaths = [ "/_synapse/admin/*" ];
          allowPaths = [ "/_matrix/*" ];
          wellKnown = {
            "matrix/server" = ''{"m.server":"matrix-a.choir-ip.com:443"}'';
            "matrix/client" = ''{"m.homeserver":{"base_url":"https://matrix-a.choir-ip.com"}}'';
          };
        };
      };
      choirSite.services.matrix-synapse = {
        site = "node-b";
        vcpu = 2;
        memMiB = 1024;
        diskGiB = 8;
        guestPort = 8091;
        reach = { dns = true; publicTcp = [ 80 443 ]; };
        secrets = [ "login-jwt-pub" "registration-shared-secret" ];
        httpIngress = {
          guestPort = 8008;
          hostPort = 18009;
          publicHost = "matrix-b.choir-ip.com";
          denyPaths = [ "/_synapse/admin/*" ];
          allowPaths = [ "/_matrix/*" ];
          wellKnown = {
            "matrix/server" = ''{"m.server":"matrix-b.choir-ip.com:443"}'';
            "matrix/client" = ''{"m.homeserver":{"base_url":"https://matrix-b.choir-ip.com"}}'';
          };
        };
      };
    }
    # The podcast worker (station W4 of docs/design/service-vm-worker-slice-2026-12-07.md,
    # sections 8 and 9): declared HERE for the same reason as the probe, so home's catalog
    # rows and each site's ceiling and image come from this one block and cannot disagree.
    # Primary on node-a (nix/services/podcast-worker.nix): scaled 2026-12-17 Phase 2 to
    # 8 vCPU, 6144 MiB (7 concurrent tstt jobs), 8 GiB data disk (ceiling 8 vCPU, 6656 MiB,
    # 8 GiB); owns RSS feed intake for the 500-feed catalog and fingerprint repair.
    # Charges against Node A's default 8192 MiB budget: probe 320 + matrix-tuwunel 576 +
    # podcast-worker 6208 = 7104 MiB, 13 of 64 GiB disk.
    # Secondary on node-b (nix/services/podcast-worker-b.nix): 6 vCPU, 4608 MiB (5 concurrent
    # tstt jobs), 8 GiB data disk (ceiling 6 vCPU, 5120 MiB, 8 GiB); divides transcription
    # with node-a via server-side episode leases and skips redundant RSS intake/repair.
    # Charges against Node B's 6144 MiB service budget: matrix-synapse 1088 +
    # podcast-worker-b 4672 = 5760 MiB, 16 of 64 GiB disk.
    # Host secrets (never in the repo or store, mode 0600 root:root):
    #   node-a: /var/lib/go-choir/service-secrets/podcast-worker/podcast-api-key
    #   node-b: /var/lib/go-choir/service-secrets/podcast-worker-b/podcast-api-key
    {
      choirSite.services.podcast-worker = {
        site = "node-a";
        vcpu = 8;
        memMiB = 6144;
        diskGiB = 8;
        maxVcpu = 8;
        maxMemMiB = 6656;
        maxDiskGiB = 8;
        reach = { dns = true; publicTcp = [ 80 443 ]; };
        secrets = [ "podcast-api-key" ];
      };
      choirSite.services.podcast-worker-b = {
        site = "node-b";
        vcpu = 6;
        memMiB = 4608;
        diskGiB = 8;
        maxVcpu = 6;
        maxMemMiB = 5120;
        maxDiskGiB = 8;
        reach = { dns = true; publicTcp = [ 80 443 ]; hostTcp = [ 8082 ]; };
        secrets = [ "podcast-api-key" ];
      };
    }
    {
      assertions = [{
        assertion = cfg.isHome || cfg.siteId != null;
        message = "choirSite: a host that is not home must name its site (choirSite.siteId); without it vmctl gets no site id and no site key is made.";
      }];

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
    after = [ "network-online.target" ] ++ cfg.vmctl.homeUnits ++ [ "system-choirvms.slice" ] ++ cfg.vmctl.afterExtra ++ siteSecretsUnit;
    wants = [ "network-online.target" ] ++ cfg.vmctl.homeUnits ++ [ "system-choirvms.slice" ];
    requires = cfg.vmctl.requires ++ siteSecretsUnit;
    serviceConfig = serviceHardening // {
      ExecStart = cfg.vmctl.exec;
      Restart = "on-failure";
      RuntimeDirectory = if cfg.isHome then "go-choir" else "go-choir-vmctl";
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
      InaccessiblePaths = cfg.vmctl.inaccessiblePaths ++ siteHidden;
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
      ReadOnlyPaths = cfg.vmctl.extraReadOnlyPaths ++ [ "/var/lib/go-choir/services" "${guestLinkOptional}/var/lib/go-choir/guest" "-/var/lib/go-choir/guest-releases" "-/var/lib/go-choir/service-releases" "-/var/lib/go-choir/service-secrets" "-/var/lib/go-choir/guest-bases" "-/var/lib/go-choir/guest-tools" "-/var/lib/go-choir/guest-layered" ];
      LoadCredential = cfg.vmctl.loadCredential ++ siteCredential;
      # Computer tiers (paid accounts, platform computers) are not host
      # configuration: they live in internal/computertiers/computer-tiers.json,
      # embedded in vmctl and changed by a reviewed commit (owner ruling
      # 2026-10-13). The old vmctl-priority.env always-on list is retired.
      # The environment is three parts: the host's head, this module's site block (Firecracker, the jailer, the guest images, the state directory) and the host's tail.
      Environment = cfg.vmctl.environmentHead ++ [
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
        "VMCTL_JAILER_ONLY=${cfg.jailerOnly}"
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
        "VM_SNAPSHOT_RELEASE_RETAIN=${if cfg.snapshotReleaseRetain then "on" else "off"}"
        "VM_GUEST_RELEASE_LINK=/var/lib/go-choir/guest"
        "VM_GUEST_RELEASES_DIR=/var/lib/go-choir/guest-releases"
        "VM_GUEST_RELEASE_SUPPORT_WINDOW=168h"
        # Layered ring: the layered release's link and the computers that
        # launch it (internal/vmmanager/layered_ring.go).
        "VM_GUEST_LAYERED_RELEASE_LINK=/var/lib/go-choir/guest-layered"
        "VM_GUEST_LAYERED_COMPUTERS=${lib.concatStringsSep "," cfg.guestLayeredComputers}"
        # Tool layers of the layered ring (internal/vmmanager/tool_layers.go).
        "VM_GUEST_TOOLS_DIR=/var/lib/go-choir/guest-tools"
        "VM_GUEST_TOOL_PROFILE=${cfg.guestToolProfile}"
        # D2 S4: how long a user must be away before a computer that woke from
        # a snapshot onto an older release is updated (the planned,
        # marker-backed deploy refresh).
        "VMCTL_BEHIND_REFRESH_IDLE=2m"
        "VM_STATE_DIR=/var/lib/go-choir/vm-state"
        "VM_HOST_BASE_PORT=9000"
        # Which site this is, when it is named.
      ] ++ [ "VMCTL_ROLE=${if cfg.isHome then "home" else "site"}" ]
      # On a site the host-local read-only socket (guest-releases for the
      # retention unit) and enforced host internal token auth (the local
      # route fails closed unless hostauth.Enforcing() is true); home has no
      # such socket and reads loopback 8083.
      ++ lib.optionals (!cfg.isHome) [
        "VMCTL_LOCAL_SOCKET=${siteLocalSocket}"
        "CHOIR_INTERNAL_AUTH_MODE=enforce"
      ]
      # Home reads its catalog at start from this variable and from nowhere else
      # (cmd/vmctl/service_home.go; unset is an empty catalog, "status=unset"),
      # and nothing set it, so a catalog on disk was never read. A site reads
      # its ceiling from a default path at every request and needs no variable.
      ++ lib.optional cfg.isHome "VMCTL_SERVICE_CATALOG=/etc/choir/service-catalog.json"
      ++ [ "VMCTL_SERVICE_CEILING=/etc/choir/service-ceiling.json" ]
      ++ lib.optional (cfg.siteId != null) "VMCTL_SITE_ID=${cfg.siteId}"
      # What follows from the hardware (nix/choir-site-profile.nix): the write
      # bound on a spinning disk, and on a site the admission floors (home
      # renders its own from choirHome.pressure, which node-b.nix takes from the
      # same derivation). Before the tail, so a host's own line still wins.
      ++ profileEnv
      ++ cfg.vmctl.environmentBeforeShared
      # Free page reporting (virtio balloon, never inflated): freed guest
      # memory returns to the host while the guest runs. Applies at each
      # computer's next cold boot. This is in the shared module so home and
      # every site get it; before, only choir-home.nix set it and site VMs
      # had no balloon. It sits before the host tail so a host's own line
      # still wins; Node B's environmentBeforeShared keeps its evaluated unit
      # byte-identical. Rollback: delete this line
      # (docs/changes/2026-12-24-site-free-page-reporting.md).
      ++ [ "VM_BALLOON_FREE_PAGE_REPORTING=1" ]
      ++ cfg.vmctl.environmentTail;
    };
  };

  # The host system closure owns the exact immutable guest image. Point vmctl
  # at that store output atomically; never let current host binaries boot an
  # unrelated mutable directory. Preserve the one pre-managed image directory
  # as an explicit rollback ref during the first cutover.
  # D2 S2: the release snippet runs first (deps) and cannot fail the switch;
  # it only does anything while snapshotReleaseRetain is on.
  system.activationScripts.go-choir-guest-release = lib.optionalString (guestImage != null && cfg.snapshotReleaseRetain) ''
    ${guestReleaseMaterialize} "${guestImage}" /var/lib/go-choir/guest-releases || true
  '';

  # The layered image is a second release, installed by the same materialize
  # step, and a second link. It is never the fleet's current: the guest link
  # below names the single image. The link moves only once the layered
  # release directory exists, so vmctl never reads a half-installed one (it
  # also checks the release itself and falls back to the single image).
  system.activationScripts.go-choir-guest-release-layered = {
    deps = [ "go-choir-guest-release" ];
    text = lib.optionalString (guestImageLayered != null && cfg.snapshotReleaseRetain) ''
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

  # KVM halt polling off (docs/archive/reports/computer-cpu-efficiency-2026-10-14.md,
  # lever C5 there, C4 in the store-scan fix mission). After each guest HLT
  # the host spun up to 200 us (the default halt_poll_ns=200000) hoping the
  # vCPU wakes again; KVM's own guidance is to reduce polling when vCPUs
  # overcommit host threads. Takes effect at the next host boot. Rollback:
  # delete this line (or echo 200000 into /sys/module/kvm/parameters/halt_poll_ns).
  boot.kernelParams = [ "kvm.halt_poll_ns=0" ];

  # Nested virtualization off (docs/problems/host-kernel-216-days-unpatched-
  # 2026-10-15.md; docs/archive/reports/boundary-strength-ladder-2026-10-15.md rung
  # 4a). No Choir guest runs a hypervisor: Firecracker is host-only and its
  # guests never get VMX. nested=Y only widened the KVM surface: the
  # Januscape shadow-MMU bug needs guest root plus nested virtualization.
  # Takes effect when kvm_intel next loads, i.e. at the next host boot
  # (verify: cat /sys/module/kvm_intel/parameters/nested -> N).
  # Rollback: delete this line and reboot. (node-b.nix adds its own ifb line.)
  boot.extraModprobeConfig = lib.mkBefore "options kvm_intel nested=0";

  # The udev half of the /dev/kvm mode (the tmpfiles rule sets the live node).
  services.udev.extraRules = ''
    KERNEL=="kvm", GROUP="kvm", MODE="0660"
  '';
    }

    (lib.mkIf (!cfg.isHome) {
      # A site answers the home's disk check on its tunnel address only. The
      # request runs the shared alarm script (HOST_DISK_ALARM with the site's
      # thresholds); it carries no credential and writes nothing. The seam's
      # firewall admits this one extra port from the home's tunnel address and
      # from no other interface; a guest packet to the tunnel address is
      # dropped by the seam's guard (choirSeam.extraPeerTcpPorts).
      choirSeam.extraPeerTcpPorts = [ cfg.hostDiskStatusPort ];
      systemd.sockets.go-choir-site-disk-status = {
        description = "go-choir site host disk status socket (tunnel address only)";
        wantedBy = [ "sockets.target" ];
        # Not ordered after the tunnel: an ordinary service starts after
        # sockets.target, so that would be a cycle at boot. FreeBind lets the
        # socket bind the tunnel address before the interface has it.
        socketConfig = {
          FreeBind = true;
          ListenStream = "${config.choirSeam.siteAddress}:${toString cfg.hostDiskStatusPort}";
          Accept = true;
        };
      };
      systemd.services."go-choir-site-disk-status@" = {
        description = "go-choir site host disk status responder (one request)";
        unitConfig.CollectMode = "inactive-or-failed";
        serviceConfig = {
          Type = "oneshot";
          StandardInput = "socket";
          StandardOutput = "socket";
          TimeoutStartSec = "10s";
          Environment = hostDiskAlarmEnvironment ++ [ "HOST_DISK_ALARM=${hostDiskAlarmScript}" ];
          ExecStart = siteDiskStatusScript;
          NoNewPrivileges = true;
          ProtectSystem = "strict";
          ProtectHome = "tmpfs";
          PrivateTmp = true;
          ProtectKernelModules = true;
          ProtectKernelTunables = true;
          ProtectControlGroups = true;
          CapabilityBoundingSet = "";
          InaccessiblePaths = [ "-/var/lib/go-choir" "-/etc/wireguard" ];
        };
      };
    })

    # A site that is not home has no node-b.nix to lay its state out, nor to
    # generate its secrets. Generated on the host, never in the repository
    # or the store; root 0600.
    (lib.mkIf (!cfg.isHome) {
      systemd.tmpfiles.rules = lib.concatLists (lib.attrValues tmpfilesRules) ++ [
        "d /var/lib/go-choir/secrets 0700 root root -"
        "d /var/lib/go-choir/site 0700 root root -"
      ];
      # vmctl's host-internal credential (internal/hostauth), the same file
      # name node-b.nix uses, so the same vmctl reads it the same way.
      systemd.services.go-choir-site-secrets = {
        description = "go-choir site secrets (generated on the host at first boot)";
        wantedBy = [ "multi-user.target" ];
        before = [ "go-choir-vmctl.service" ];
        unitConfig.RequiresMountsFor = "/var/lib/go-choir";
        serviceConfig = serviceHardening // {
          Type = "oneshot";
          RemainAfterExit = true;
          ReadWritePaths = [ "/var/lib/go-choir/secrets" ];
        };
        script = ''
          set -eu
          umask 077
          d=/var/lib/go-choir/secrets
          mkdir -p "$d"
          if [ ! -s "$d/internal-service-token" ]; then
            ${pkgs.openssl}/bin/openssl rand -hex 32 > "$d/internal-service-token.next"
            mv -f "$d/internal-service-token.next" "$d/internal-service-token"
          fi
          chmod 0600 "$d/internal-service-token"
          # The header form of the same token, which the host's own units send
          # to this host's controller (disk sweep, release retention) as home's
          # do: written from the token every start, so a rotated token never
          # leaves a stale header.
          printf 'X-Choir-Internal-Token: %s\n' "$(cat "$d/internal-service-token")" > "$d/internal-service-token.header.next"
          chmod 0600 "$d/internal-service-token.header.next"
          mv -f "$d/internal-service-token.header.next" "$d/internal-service-token.header"
        '';
      };
    })

    (lib.mkIf (cfg.siteId != null) {
      environment.etc."choir/site-id".text = cfg.siteId + "\n";
    })

    (lib.mkIf (!cfg.isHome && cfg.siteId != null) {
      # The site's signing key (design section 5 and station N2: the relay
      # adds the site's signature). Ed25519, PEM, generated once at first
      # boot like Node B's owner-act key; the public half is derived beside
      # it. Never leaves the host.
      systemd.services.go-choir-site-key = {
        description = "go-choir site signing key (generated on the host at first boot)";
        wantedBy = [ "multi-user.target" ];
        before = [ "go-choir-vmctl.service" ];
        unitConfig.RequiresMountsFor = "/var/lib/go-choir";
        serviceConfig = serviceHardening // {
          Type = "oneshot";
          RemainAfterExit = true;
          ReadWritePaths = [ "/var/lib/go-choir/site" ];
        };
        script = ''
          set -eu
          umask 077
          d=/var/lib/go-choir/site
          mkdir -p "$d"
          key="$d/site-signing-key"
          if [ ! -s "$key" ]; then
            ${pkgs.openssl}/bin/openssl genpkey -algorithm ed25519 -out "$key.next"
            mv -f "$key.next" "$key"
          fi
          if [ ! -s "$key.pub" ]; then
            ${pkgs.openssl}/bin/openssl pkey -in "$key" -pubout -out "$key.pub.next"
            mv -f "$key.pub.next" "$key.pub"
          fi
          chmod 0600 "$key" "$key.pub"
        '';
      };
    })

    (lib.mkIf (declared != { }) {
      assertions = lib.mapAttrsToList (name: _: {
        assertion = builtins.match "[a-z][a-z0-9-]{1,30}" name != null;
        message = "choirSite.services.${name}: a service name is 2 to 31 characters of a-z, 0-9 and hyphen, starting with a letter (internal/servicecontract ServiceNameRE).";
      }) declared ++ lib.mapAttrsToList (name: s: {
        # The names the sites table holds (nix/home.nix and choirHost.name use the same two). A
        # typo here renders a catalog row no site's ceiling will ever name. Whether the real
        # Node A calls itself node-a is checked on the host: scripts/proofs/service-vm.sh
        # compares /etc/choir/site-id with the catalog row and reads home's sites table.
        assertion = lib.elem s.site [ "node-a" "node-b" ];
        message = "choirSite.services.${name}: site ${s.site} is not a known site (node-a or node-b, the ids of the sites table).";
      }) declared ++ lib.mapAttrsToList (name: s: {
        assertion = s.vcpu <= maxOf s.vcpu s.maxVcpu && s.memMiB <= maxOf s.memMiB s.maxMemMiB && s.diskGiB <= maxOf s.diskGiB s.maxDiskGiB;
        message = "choirSite.services.${name}: vcpu, memMiB and diskGiB must each be at most the matching max (the site's ceiling).";
      }) declared ++ lib.mapAttrsToList (name: _: {
        assertion = serviceImages ? ${name};
        message = "choirSite.services.${name}: there is no nix/services/${name}.nix, so there is no image to run.";
      }) declared ++ lib.mapAttrsToList (name: s: {
        assertion = s.httpIngress == null || s.httpIngress.guestPort != s.guestPort;
        message = "choirSite.services.${name}: httpIngress.guestPort (${toString (if s.httpIngress == null then 0 else s.httpIngress.guestPort)}) must differ from health guestPort (${toString s.guestPort}).";
      }) declared ++ lib.mapAttrsToList (name: s: {
        assertion = s.httpIngress == null || s.httpIngress.publicHost == null || !(lib.elem s.httpIngress.publicHost [ "choir.news" "choir-ip.com" ]);
        message = "choirSite.services.${name}: httpIngress.publicHost must not collide with home's reserved hosts (choir.news, choir-ip.com).";
      }) declared ++ lib.concatLists (lib.mapAttrsToList (name: s:
        if s.httpIngress == null then [ ] else
        lib.mapAttrsToList (k: v: {
          assertion = builtins.match "[A-Za-z0-9/_.-]+" k != null && !(lib.hasPrefix "/" k) && !(lib.hasInfix ".." k) && !(lib.hasInfix "`" v);
          message = "choirSite.services.${name}: httpIngress.wellKnown.${k} has an invalid path key or contains a backtick in its body.";
        }) s.httpIngress.wellKnown
      ) declared) ++ (
        let
          withIngress = lib.mapAttrsToList (name: s: { inherit name; site = s.site; hostPort = s.httpIngress.hostPort; publicHost = s.httpIngress.publicHost; })
            (lib.filterAttrs (_: s: s.httpIngress != null) declared);
          sites = lib.unique (map (x: x.site) withIngress);
        in lib.concatMap (site:
          let
            onS = lib.filter (x: x.site == site) withIngress;
            ports = map (x: x.hostPort) onS;
            pubHosts = map (x: x.publicHost) (lib.filter (x: x.publicHost != null) onS);
          in [
            {
              assertion = lib.length ports == lib.length (lib.unique ports);
              message = "choirSite.services on site ${site}: httpIngress.hostPort values must be unique per site.";
            }
            {
              assertion = lib.length pubHosts == lib.length (lib.unique pubHosts);
              message = "choirSite.services on site ${site}: httpIngress.publicHost values must be unique per site.";
            }
          ]
        ) sites
      );
    })

    # Home renders the catalog of all declared services across the fleet.
    (lib.mkIf cfg.isHome {
      environment.etc."choir/service-catalog.json".text = catalogFile + "\n";
    })

    # Every host (home and site alike, station S5b) renders its own ceiling file
    # (empty when it declares none: a missing file means no service may start),
    # materializes the images placed on it, and prunes the service-releases directory.
    {
      environment.etc."choir/service-ceiling.json".text = ceilingFile + "\n";

      # Before vmctl restarts into the new ceiling, and like the computer
      # release it cannot fail the switch (the script exits 0 on any failure).
      system.activationScripts.go-choir-service-release = lib.mkIf (onThisSite != { }) (
        lib.concatStringsSep "\n" (lib.mapAttrsToList (name: _: ''
          ${guestReleaseMaterialize} "${serviceImages.${name}.image}" /var/lib/go-choir/service-releases || true
        '') onThisSite));

      systemd.services.go-choir-service-release-retention = {
        description = "go-choir service image retention";
        # The file's serviceHardening, whole: the script reads /etc/choir and
        # the vm-state directory (read-only under ProtectSystem=strict) and
        # removes only below service-releases, which is the one writable path.
        # rm of root-owned read-only trees needs only the owner's rights (the
        # script chmods u+w first), so the empty capability set stays. Not run
        # under systemd on this machine: the first run on a site is the proof.
        serviceConfig = serviceHardening // {
          Type = "oneshot";
          Nice = 19;
          IOSchedulingClass = "idle";
          CPUWeight = 1;
          ReadWritePaths = [ "-/var/lib/go-choir/service-releases" ];
          ExecStart = serviceReleaseRetention;
        };
      };
      systemd.timers.go-choir-service-release-retention = {
        description = "go-choir service image retention every 30 minutes";
        wantedBy = [ "timers.target" ];
        timerConfig = {
          OnCalendar = "*:0/30";
          RandomizedDelaySec = "2m";
          Persistent = true;
        };
      };
    }

    # Host disk alarm on every host that runs computers: one journal line
    # every 15 minutes with root free space, btrfs unallocated space and
    # metadata use (scripts/node-b-host-disk-alarm, read-only, always exits
    # 0). On home this is the same unit as before; a site's thresholds are
    # hostDiskThresholds above.
    {
      systemd.services.go-choir-host-disk-alarm = {
        description = "go-choir host disk alarm (free space, btrfs unallocated)";
        serviceConfig = {
          Type = "oneshot";
          Nice = 19;
          IOSchedulingClass = "idle";
          TimeoutStartSec = "1min";
          Environment = hostDiskAlarmEnvironment;
          ExecStart = hostDiskAlarmScript;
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
    }

    # Disk retention on every host that runs computers, not only home. Both
    # Node B and Node A accumulate guest release directories and NixOS system
    # generations (each generation roots a guest image); Node A reached 99%
    # root disk on 2026-12-23 with 863 GiB of unpruned releases and 159
    # generations when these units lived only in node-b.nix. On home every
    # field evaluates as it did; on a site the controller URL is the tunnel
    # address and the release unit waits for the site's token header.
    {
      # Guest release retention (D2 S2): keeps current, previous, young and
      # in-use release directories, prunes the rest (scripts/node-b-guest-release-
      # retention). Only files under /var/lib/go-choir/guest-releases are touched;
      # with snapshotReleaseRetain off it prunes to current and previous.
      systemd.services.go-choir-guest-release-retention =
        {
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
        } // lib.optionalAttrs (!cfg.isHome) {
          # On a site the header form of the internal token is made by
          # go-choir-site-secrets.service (node-b.nix's home does it in the
          # secrets unit it already has); wait for it before LoadCredential.
          after = [ "go-choir-vmctl.service" "go-choir-site-secrets.service" ];
          wants = [ "go-choir-site-secrets.service" ];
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
    }

    # Services running on this host with a declared httpIngress.publicHost get a
    # Caddy virtual host reverse-proxying to 127.0.0.1:<hostPort>. When home uses
    # an external edge, choir-host.nix / choirHome.edgeUpstreams owns the vhosts.
    (lib.mkIf (onThisSitePublicIngress != { } && (!cfg.isHome || (config.choirHome.edge or "caddy") == "caddy")) {
      services.caddy.enable = lib.mkDefault true;
      # On non-home sites (e.g. node-a, which loads a manual wildcard Cloudflare
      # Origin CA cert for *.choir-ip.com), ensure Caddy still obtains public ACME
      # certs for service-ingress vhosts while leaving home's modeled Caddy global
      # options (F12) untouched.
      services.caddy.globalConfig = lib.mkIf (!cfg.isHome) (lib.mkAfter ''
        auto_https ignore_loaded_certs
      '');
      services.caddy.virtualHosts = serviceIngressVhosts;
    })
  ];
}
