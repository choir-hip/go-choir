# The HOST side of the builder service VM (docs/design/builder-jit-runner-2026-12-09.md): a root unit that
# mints the builder's single-use GitHub Actions JIT runner config and puts it where the site's secrets
# disk reads it (/var/lib/go-choir/service-secrets/builder/jit-config, root, 0400, in a 0700 directory).
#
# The GitHub App's private key is a HOST secret: a root 0400 file in a 0700 directory, placed by the owner,
# read by this unit only. It is never in the Nix store (the option is a path STRING, not a path value), never
# in a guest and never in a log: only the minted config, one registration GitHub accepts once, goes to the
# guest, and only on the guest's secrets disk.
#
# Trigger (the design explains it): the unit runs `builder-jit --if-absent`, so it is idempotent and costs
# no API call while a config waits. It runs at boot, on every change of the config's directory (a consumed
# config's removal is such a change) and on a minute timer, which is also the retry after a refusal. A
# refusal fails the unit loudly and writes nothing.
#
# NOT IMPORTED by any host yet. It is imported with the builder's declaration in nix/choir-site.nix, which waits
# for the one-shot service contract (the design's section 4).
{ config, lib, pkgs, ... }:
let
  cfg = config.choirBuilderJit;
  dir = "/var/lib/go-choir/service-secrets/builder";
  out = "${dir}/jit-config";
  exe = lib.getExe cfg.package;
in
{
  options.choirBuilderJit = {
    package = lib.mkOption {
      type = lib.types.package;
      description = "cmd/builder-jit (nix/builder-jit-package.nix).";
    };
    org = lib.mkOption { type = lib.types.str; description = "The GitHub organization that owns the runner group."; };
    appId = lib.mkOption { type = lib.types.ints.positive; description = "The GitHub App's id (not a secret)."; };
    runnerGroupId = lib.mkOption { type = lib.types.ints.positive; description = "The org runner group's id: the config names it."; };
    labels = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ "self-hosted" "linux" "x64" "choir-builder" ];
      description = "The runner's labels; a workflow targets them.";
    };
    keyFile = lib.mkOption {
      type = lib.types.strMatching "/.*";
      default = "/var/lib/go-choir/secrets/github-runner-app/app-key.pem";
      description = "The App's private key. A string, never a path value: it must not be copied into the store. Placed by the owner, root:root 0400 in a 0700 directory.";
    };
  };

  config = {
    # The key must never be copied into the world-readable store: a string made from a path value
    # ("${./key.pem}") keeps its store context, and the unit that names it would then pull the key in.
    assertions = [{
      assertion = !(builtins.hasContext cfg.keyFile);
      message = "choirBuilderJit.keyFile carries a store path (a path value was interpolated): the App key would be copied into the Nix store. Give a plain string path to a file the owner places.";
    }];

    systemd.tmpfiles.rules = [ "d ${dir} 0700 root root -" ];

    systemd.services.choir-builder-jit = {
      description = "Mint the builder's JIT runner config (a host secret goes in; one registration comes out)";
      wantedBy = [ "multi-user.target" ];
      wants = [ "network-online.target" ];
      after = [ "network-online.target" "systemd-tmpfiles-setup.service" ];
      serviceConfig = {
        Type = "oneshot";
        User = "root";
        ExecStart = lib.concatStringsSep " " [
          exe
          "--org" (lib.escapeShellArg cfg.org)
          "--app-id" (toString cfg.appId)
          "--runner-group-id" (toString cfg.runnerGroupId)
          "--labels" (lib.escapeShellArg (lib.concatStringsSep "," cfg.labels))
          "--key-file" (lib.escapeShellArg cfg.keyFile)
          "--out" out
          "--if-absent"
        ];
        UMask = "0077";
        LimitCORE = 0; # the key is in this process's memory: no core file
        NoNewPrivileges = true;
        ProtectSystem = "strict";
        ReadWritePaths = [ dir ];
        ProtectHome = true;
        PrivateTmp = true;
        PrivateDevices = true;
        ProtectKernelTunables = true;
        ProtectKernelModules = true;
        ProtectControlGroups = true;
        RestrictAddressFamilies = [ "AF_INET" "AF_INET6" ];
        CapabilityBoundingSet = "";
        LockPersonality = true;
        MemoryDenyWriteExecute = true;
        SystemCallArchitectures = "native";
        # the program prints no secret; nothing else may either
        StandardOutput = "journal";
        StandardError = "journal";
      };
    };
    systemd.paths.choir-builder-jit = {
      wantedBy = [ "multi-user.target" ];
      pathConfig = { PathChanged = dir; Unit = "choir-builder-jit.service"; };
    };
    systemd.timers.choir-builder-jit = {
      wantedBy = [ "timers.target" ];
      timerConfig = { OnBootSec = "20s"; OnUnitInactiveSec = "60s"; Unit = "choir-builder-jit.service"; };
    };
  };
}
