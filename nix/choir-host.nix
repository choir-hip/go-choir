# What a host says about itself, and what follows from which site is home
# (station B3 of the retired multi-host mission; the planned switch of home it
# was designed with was retired on 2026-12-08, see docs/changes/2026-12-08-the-shipping-code-is-removed.md).
#
# Imported by Node B (nix/node-b.nix). Node A's own configuration (private; by
# path from the go-choir input) imports only nix/choir-site.nix, nix/choir-site-
# pins.nix and nix/choir-site-seam.nix, NOT this file (read on the host,
# 2026-12-08): what Node A must share with Node B belongs in choir-site.nix. The
# host says who it is (choirHost.name); nix/home.nix says who is home; this
# module sets choirSite.isHome from the two and adds what the role needs:
#
#   a home      the CI deploy channel (the choir-deploy user, its forced
#               command and its one sudo rule), and, when its web server is
#               not choir-home.nix's own Caddy (choirHome.edge = "external"),
#               the blocks that serve home's names in the host's Caddy.
#   a site      the follow channel (the choir-follow user and its forced
#               command, which runs scripts/choir-follow-home) and the site's
#               own facts: its id, its controller (reached over the tunnel),
#               the ring values of home's computer policy.
#
# Both channels' programs refuse while /var/lib/choir-role/freeze exists
# (scripts/node-b-ci-gate, scripts/choir-follow-home), and refuse when they
# cannot tell. The directory /var/lib/choir-role (root, 0755) is made here, on
# either side, because the freeze file lives in it.
#
# Nothing here is a switch: which side a host is on is a function of one
# line in nix/home.nix. A host fact with no default (the follow channel's
# address and build program, the site's controller port) fails evaluation,
# naming the option, only on the side that needs it.
#
# HOW TO PROVE "NODE B UNCHANGED" while nix/home.nix names node-b: see
# nix/choir-site.nix's header (the toplevel drvPath, before and after).
{ config, lib, pkgs, ... }:
let
  cfg = config.choirHost;
  roleDirRule = "d /var/lib/choir-role 0755 root root -";
  homeSite = (import ./home.nix).site;
  isHome = homeSite == cfg.name;

  # CI deploy channel (SDC SEC-14;
  # docs/problems/ci-deploys-to-node-b-as-root-2026-10-21.md). The CI key
  # logs in as choir-deploy with one forced command, which can only run the
  # gate as root. The gate accepts four verbs (receipt, prebuild, deploy, exactweb)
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

  # The follow channel. The program (scripts/choir-follow-home) runs as a
  # systemd oneshot unit, so a dropped ssh session or the switch itself cannot
  # kill it; the key's forced command only starts the unit and reads its
  # journal (scripts/choir-follow-command). Both are the script with the
  # tools they need on a PATH of their own: nothing is looked up in a profile
  # a host may not have.
  followTools = [ pkgs.curl pkgs.gawk pkgs.coreutils pkgs.findutils pkgs.gnugrep pkgs.nix pkgs.git pkgs.systemd ];
  followProgram = pkgs.writeShellScript "choir-follow-home" ''
    export PATH=${lib.makeBinPath followTools}
    ${builtins.readFile ../scripts/choir-follow-home}
  '';
  followUnit = "choir-follow-home.service";
  followKeyLines = map (k: ''restrict,command="${followForcedCommand}" ${k}'') (if cfg.follow.authorizedKeys == null then [ ] else cfg.follow.authorizedKeys);
  # The journal reader runs as root and takes no argument (scripts/choir-follow-journal).
  followJournal = pkgs.writeShellScript "choir-follow-journal" ''
    export PATH=${lib.makeBinPath [ pkgs.coreutils pkgs.gnugrep ]}
    export CHOIR_FOLLOW_UNIT=${followUnit}
    export CHOIR_FOLLOW_SYSTEMCTL=${pkgs.systemd}/bin/systemctl
    export CHOIR_FOLLOW_JOURNALCTL=${pkgs.systemd}/bin/journalctl
    ${builtins.readFile ../scripts/choir-follow-journal}
  '';
  followForcedCommand = pkgs.writeShellScript "choir-follow-forced-command" ''
    export PATH=${lib.makeBinPath [ pkgs.coreutils ]}
    export CHOIR_FOLLOW_UNIT=${followUnit}
    export CHOIR_FOLLOW_SUDO=/run/wrappers/bin/sudo
    export CHOIR_FOLLOW_SYSTEMCTL=${pkgs.systemd}/bin/systemctl
    export CHOIR_FOLLOW_JOURNAL=${followJournal}
    ${builtins.readFile ../scripts/choir-follow-command}
  '';
  followStart = "${pkgs.systemd}/bin/systemctl start ${followUnit}";

  # The site's controller: the same program as home's, without home's
  # credentials and units (choirSite.vmctl).
  siteVmctlExec = pkgs.writeShellScript "go-choir-vmctl-site-exec" ''
    set -euo pipefail
    exec ${config.choirHost.site.vmctlPackage}/bin/vmctl "$@"
  '';

  # Home's route table (choir-home.nix, choirHome.edgeUpstreams) as Caddy
  # text, for a host whose Caddy is its own. scripts/test-host-module-eval.py
  # holds the result equal to the text choir-home.nix writes for itself
  # (comments aside), so the table and both texts cannot drift.
  upstreams = config.choirHome.edgeUpstreams;
  routeText = r:
    if r ? respond then ''
      handle ${r.match} {
        respond "${r.body}" ${toString r.respond}
      }
    '' else if r.match == "*" then ''
      handle {
        reverse_proxy ${r.upstream}
      }
    '' else if r ? readTimeout then ''
      handle ${r.match} {
        reverse_proxy ${r.upstream} {
          transport http {
            response_header_timeout ${r.responseHeaderTimeout}
            read_timeout ${r.readTimeout}
            write_timeout ${r.writeTimeout}
          }
        }
      }
    '' else ''
      handle ${r.match} {
        reverse_proxy ${r.upstream}
      }
    '';
  compression = upstreams.compression;
  mainHostText = routes: ''
    @compressible not header Accept *${compression.neverWhenRequestAccepts}*
    encode @compressible {
      ${lib.concatStringsSep "\n  " compression.encodings}
      match {
        ${lib.concatMapStringsSep "\n    " (t: "header Content-Type ${t}") compression.contentTypes}
      }
    }
    ${lib.concatMapStrings routeText routes}'';
  hostBlock = name: h:
    {
      logFormat = ''
        output ${upstreams.accessLog.output}
        format ${upstreams.accessLog.format}
      '';
      extraConfig =
        if h ? redirect then ''
          redir ${h.redirect}${lib.optionalString h.permanent " permanent"}
        ''
        else if h ? extraConfig then h.extraConfig
        else mainHostText h.routes;
    };
in
{
  # choir-home.nix brings the site and seam modules with it (and does nothing
  # on a host that is not home); a host that imports this file needs no other.
  # A host that also imports choir-home.nix itself gets it once.
  imports = [ ./choir-home.nix ];

  options.choirHost = {
    name = lib.mkOption {
      type = lib.types.enum [ "node-a" "node-b" ];
      description = ''
        Which host this is: the site id the sites table holds for it. Home is
        the host whose name equals nix/home.nix's `site`. No default: a host
        that does not say who it is has no role.
      '';
    };
    ciKeys = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      readOnly = true;
      default = [ ciDeployKey ciDeployKeyNext ];
      description = "The CI deploy key pair (public halves), for a host that lets CI's key follow too.";
    };
    isHome = lib.mkOption {
      type = lib.types.bool;
      readOnly = true;
      default = isHome;
      description = "Whether this host is home (nix/home.nix names it). choirSite.isHome is set from this.";
    };
    follow = {
      homeUrl = lib.mkOption {
        type = lib.types.str;
        default = "";
        description = ''
          Not a home: home's public address, whose X-Choir-Build-Commit header
          names the commit home runs. Required on a site (an assertion names
          it); a home has no follow channel.
        '';
      };
      build = lib.mkOption {
        type = lib.types.nullOr (lib.types.either lib.types.path lib.types.package);
        default = null;
        description = ''
          Not a home: a program that takes two arguments, a commit of go-choir
          and an out-link path, builds this host's system from that commit and
          leaves it at the out-link (the GC root). It is the host's own (Node
          A's flake is private). The follow program bounds it (14 minutes).
          Required on a site.
        '';
      };
      authorizedKeys = lib.mkOption {
        type = lib.types.nullOr (lib.types.listOf lib.types.str);
        default = null;
        description = ''
          Not a home: the public keys that may start the follow unit through the
          forced command, each as `ssh-ed25519 AAAA… comment`. No default: a
          site says outright whose keys they are (`config.choirHost.ciKeys` is
          the CI deploy pair). Required on a site (an assertion names it).
        '';
      };
      statePath = lib.mkOption {
        type = lib.types.str;
        default = "/var/lib/go-choir/site-follows-commit";
        description = "The record of the last commit followed and the system that was running after it.";
      };
      restartUnits = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ "go-choir-vmctl.service" ];
        description = "Units the follow command restarts after a switch (the site's controller).";
      };
    };
    site = {
      id = lib.mkOption {
        type = lib.types.str;
        default = cfg.name;
        defaultText = lib.literalExpression "config.choirHost.name";
        description = "The site id this host has while it is not home (choirSite.siteId). Home's own id is whatever its host sets.";
      };
      vmctlPort = lib.mkOption {
        type = lib.types.nullOr lib.types.port;
        default = null;
        description = ''
          Not a home: the TCP port the site's controller listens on at the
          tunnel address (choirSeam.vmctlPort). It is recorded in the site's
          row when the site is enrolled, so home reaches it there. Required
          on a site (an assertion names it).
        '';
      };
      vmctlPackage = lib.mkOption {
        type = lib.types.package;
        description = "The package holding bin/vmctl that a site runs (the host passes goChoirPackages.vmctl).";
      };
    };
    edge.caddy.enable = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = ''
        Home with choirHome.edge = "external" only: the host's Caddy
        (services.caddy, which this host already runs for its other names)
        serves home's names from choirHome.edgeUpstreams. This is the host's
        statement that its web server is NixOS's Caddy; a host whose web
        server is something else sets it false and must write its own blocks.
        Without effect on any other host.
      '';
    };
  };

  config = lib.mkMerge [
    {
      choirSite.isHome = isHome;
      assertions = [
        {
          assertion = lib.elem homeSite [ "node-a" "node-b" ];
          message = "nix/home.nix names site \"${homeSite}\", which is neither node-a nor node-b.";
        }
      ];
    }

    # A home: its site id (S5b: home can host service VMs too) and the CI deploy channel.
    (lib.mkIf isHome {
      choirSite.siteId = lib.mkDefault cfg.site.id;
      # After the host's own rules (the order of the rendered list is part of
      # its evaluated system).
      choirHome.extraTmpfilesRules = lib.mkAfter [ roleDirRule ];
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
    })

    # A home whose web server is the host's own Caddy.
    (lib.mkIf (isHome && config.choirHome.edge == "external" && cfg.edge.caddy.enable) {
      services.caddy.enable = true;
      services.caddy.virtualHosts = lib.mapAttrs hostBlock upstreams.hosts;
      systemd.services.caddy.serviceConfig.LogRateLimitIntervalSec = 0;
      systemd.services.caddy.serviceConfig.InaccessiblePaths = lib.attrValues config.choirHome.hostSecretPaths;
    })

    # A site: the follow channel and the site's own facts.
    (lib.mkIf (!isHome) {
      assertions = [
        {
          assertion = cfg.follow.homeUrl != "";
          message = "choirHost.follow.homeUrl is not set: a site follows home, and needs home's public address.";
        }
        {
          assertion = cfg.follow.build != null;
          message = "choirHost.follow.build is not set: a site follows home, and needs the program that builds its system from a commit.";
        }
        {
          assertion = cfg.follow.authorizedKeys != null && cfg.follow.authorizedKeys != [ ];
          message = "choirHost.follow.authorizedKeys is not set: a site says outright which keys may start its follow unit (config.choirHost.ciKeys is the CI pair).";
        }
        {
          # A second definition of the follow user (Node A's own, before it drops it) merges
          # silently into the module's; refuse every field it could add. The whole user is the
          # module's: keys, key files, groups, shell, home, group, no password.
          assertion =
            let u = config.users.users.choir-follow; in
            u.openssh.authorizedKeys.keys == followKeyLines
            && u.openssh.authorizedKeys.keyFiles == [ ]
            && u.openssh.authorizedPrincipals == [ ]
            && u.extraGroups == [ ]
            && u.group == "choir-follow"
            && u.isSystemUser
            && u.shell == config.users.defaultUserShell
            && u.home == "/var/empty"
            && u.hashedPassword == null && u.password == null && u.hashedPasswordFile == null && u.initialPassword == null;
          message = "users.users.choir-follow is defined twice or differently: the host module's follow user is the only definition (drop the host's own choir-follow user: keys, keyFiles, groups, shell, home).";
        }
        {
          # The same for the unit: its program, environment and every hook are the module's.
          assertion =
            let
              s = config.systemd.services.choir-follow-home;
              asList = x: if builtins.isList x then x else [ x ];
            in
            map toString (asList s.serviceConfig.ExecStart) == [ (toString followProgram) ]
            && lib.subtractLists [ "ExecStart" "RuntimeDirectory" "TimeoutStartSec" "Type" ] (lib.attrNames s.serviceConfig) == [ ]
            && lib.subtractLists [ "CHOIR_FOLLOW_BUILD" "CHOIR_FOLLOW_HEALTH_URL" "CHOIR_FOLLOW_HOME_URL" "CHOIR_FOLLOW_RESTART" "CHOIR_FOLLOW_STATE" "PATH" "LOCALE_ARCHIVE" "TZDIR" ] (lib.attrNames s.environment) == [ ]
            && s.wantedBy == [ ] && s.requiredBy == [ ] && s.after == [ ] && s.wants == [ ] && s.requires == [ ]
            && s.script == "" && s.preStart == "" && s.postStart == "" && s.preStop == "" && s.postStop == ""
            && s.restartIfChanged == false && s.stopIfChanged == false;
          message = "systemd.services.choir-follow-home is defined twice or differently: the host module's follow unit is the only definition (drop the host's own choir-follow-home unit).";
        }
        {
          assertion = lib.length (lib.filter (r: lib.elem "choir-follow" (r.users or [ ])) config.security.sudo.extraRules) == 1;
          message = "security.sudo.extraRules names choir-follow more than once: the host module's rule is the only one (drop the host's own choir-follow sudo rule).";
        }
        {
          assertion = cfg.site.vmctlPort != null;
          message = "choirHost.site.vmctlPort is not set: a site's controller listens on the tunnel at a port the host names.";
        }
      ];
      systemd.tmpfiles.rules = [ roleDirRule ];
      systemd.services.choir-follow-home = {
        description = "Put this Choir host on the go-choir commit home is deployed on";
        # A switch this unit performs must not stop or restart the unit itself.
        restartIfChanged = false;
        stopIfChanged = false;
        unitConfig.X-StopOnRemoval = false;
        environment = {
          CHOIR_FOLLOW_HOME_URL = cfg.follow.homeUrl;
          CHOIR_FOLLOW_BUILD = toString cfg.follow.build;
          CHOIR_FOLLOW_RESTART = lib.concatStringsSep " " cfg.follow.restartUnits;
          CHOIR_FOLLOW_STATE = cfg.follow.statePath;
          # The controller's own health route, on the address it binds.
          CHOIR_FOLLOW_HEALTH_URL = "http://${config.choirSeam.siteAddress}:${toString cfg.site.vmctlPort}/health";
        };
        serviceConfig = {
          Type = "oneshot";
          ExecStart = followProgram;
          RuntimeDirectory = "choir-follow-home";
          # Far above the build's 14 minutes: a switch is never cut short by it.
          TimeoutStartSec = "60min";
        };
      };
      users.groups.choir-follow = { };
      users.users.choir-follow = {
        description = "go-choir follow (forced command)";
        isSystemUser = true;
        group = "choir-follow";
        useDefaultShell = true;
        openssh.authorizedKeys.keys = followKeyLines;
      };
      security.sudo.extraRules = [
        {
          users = [ "choir-follow" ];
          runAs = "root";
          commands = [
            { command = followStart; options = [ "NOPASSWD" ]; }
            { command = "${followJournal}"; options = [ "NOPASSWD" ]; }
          ];
        }
      ];

      choirSite = {
        siteId = cfg.site.id;
        inherit (config.choirHome.computerPolicy) snapshotReleaseRetain guestLayeredComputers guestToolProfile jailerOnly;
        vmctl = {
          exec = "${siteVmctlExec}";
          environmentHead = [ ];
          environmentTail = [
            "VM_CPU_COUNT=${toString config.choirHome.vm.cpuCount}"
            "VM_MEM_MIB=${toString config.choirHome.vm.memMib}"
            "VM_INTERACTIVE_CPU_COUNT=${toString config.choirHome.vm.interactiveCpuCount}"
            "VM_INTERACTIVE_MEM_MIB=${toString config.choirHome.vm.interactiveMemMib}"
            "VMCTL_PRESSURE_MIN_MEMORY_AVAILABLE_MIB=${toString config.choirHome.pressure.minMemoryAvailableMiB}"
            "VMCTL_PRESSURE_MIN_STATE_DIR_AVAILABLE_MIB=${toString config.choirHome.pressure.minStateDirAvailableMiB}"
            "VMCTL_GUEST_DNS_PORT=${toString config.choirHome.guestDnsPort}"
          ];
        };
      };
      choirSeam.vmctlOverTunnel = true;
      choirSeam.vmctlPort = cfg.site.vmctlPort;
    })
  ];
}
